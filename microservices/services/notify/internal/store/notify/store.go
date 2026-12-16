package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-admin-kit/services/notify/internal/channel"
	"github.com/go-admin-kit/services/notify/internal/model"
	connpool "github.com/go-admin-kit/services/shared/pkg/connpool"
	"github.com/go-admin-kit/services/shared/pkg/dbschema"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"github.com/go-admin-kit/services/shared/pkg/grpcx"
	"github.com/go-admin-kit/services/shared/pkg/resilience"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Store struct {
	db                    *gorm.DB
	defaultChannels       string
	identityAPIBase       string
	identityInternalToken string
	identityResolver      *grpcx.Resolver     // Phase 3：Consul 解析器（缓存，勿每调新建）
	identityPool          *grpcx.ConnPool     // Phase 4 收尾：identity gRPC 连接复用
	identityBreaker       *resilience.Breaker // Phase 4：identity gRPC 路径熔断器
}

// ErrUserNotInTenant 表示收件人不属于请求声明的租户（跨租户投递被拒）。
// InternalSend 批量 fan-out 场景据此跳过单个错误用户而不中断整批。
var ErrUserNotInTenant = errors.New("user not in tenant")

// ErrStoreUnavailable distinguishes persistence failures from invalid send input.
var ErrStoreUnavailable = errors.New("notification store unavailable")

// SetIdentity 设置 identity owner API 配置（Phase 2C）。
func (s *Store) SetIdentity(apiBase, internalToken string) {
	s.identityAPIBase = apiBase
	s.identityInternalToken = internalToken
}

func Open(dsn string, defaultChannels string) (*Store, error) {
	db, err := dbscope.Open(dsn)
	if err != nil {
		return nil, err
	}
	connpool.Apply(db)
	return NewWithDB(db, defaultChannels)
}

func NewWithDB(db *gorm.DB, defaultChannels string) (*Store, error) {
	return NewWithDBAndIdentity(db, defaultChannels, "", "")
}

// NewWithDBAndIdentity 构造 store；发送前必须通过 identity owner API 校验收件人。
func NewWithDBAndIdentity(db *gorm.DB, defaultChannels, identityAPIBase, identityInternalToken string) (*Store, error) {
	if strings.TrimSpace(defaultChannels) == "" {
		defaultChannels = "inbox"
	}
	// identityResolver 懒建缓存（失败留 nil，调用侧走软读降级）。
	var resolver *grpcx.Resolver
	if r, err := grpcx.NewResolver(""); err == nil {
		resolver = r
	}
	s := &Store{
		db: db, defaultChannels: defaultChannels,
		identityAPIBase: identityAPIBase, identityInternalToken: identityInternalToken,
		identityResolver: resolver,
		identityPool:     grpcx.NewConnPool(resolver, "identity-service"),
		identityBreaker:  resilience.NewBreaker(5, 10*time.Second),
	}
	configure, err := dbschema.StartupDDL(db)
	if err != nil {
		return nil, err
	}
	if configure {
		if err := db.AutoMigrate(&model.Template{}, &model.Message{}, &model.DeliveryLog{}, &model.OutboxJob{}, &model.UserPreference{}); err != nil {
			return nil, err
		}
		if err := s.ensureIndexes(); err != nil {
			return nil, err
		}
	}
	if err := s.seedTemplates(); err != nil {
		return nil, err
	}
	s.backfillChannels()
	s.backfillDefaultTemplateLinks()
	return s, nil
}

func (s *Store) DB() *gorm.DB { return s.db }

// ensureIndexes 补 gorm tag 表达不了的组合索引（AutoMigrate 系服务，全部
// CREATE INDEX IF NOT EXISTS 幂等，同时兼容 PostgreSQL 与 SQLite），并在 PG 上
// 清掉被组合索引取代的旧单列索引。
func (s *Store) ensureIndexes() error {
	for _, stmt := range indexStatements() {
		if err := s.db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("ensure index (%s): %w", stmt, err)
		}
	}
	if s.db.Name() == "postgres" {
		for _, stmt := range legacyDropIndexStatements() {
			if err := s.db.Exec(stmt).Error; err != nil {
				return fmt.Errorf("ensure index (%s): %w", stmt, err)
			}
		}
	}
	return nil
}

func indexStatements() []string {
	return []string{
		// fan-out 去重：tenant+user+ref(+template_code) + 24h 时间窗，
		// 批量化后是 user_id IN (...) 的单次扫描，这条索引直接支撑它。
		`CREATE INDEX IF NOT EXISTS idx_notify_messages_dedupe ON notify_messages (tenant_id, user_id, ref_type, ref_id, created_at)`,
		// retention 清理按 created_at 扫全表。
		`CREATE INDEX IF NOT EXISTS idx_notify_messages_created_at ON notify_messages (created_at)`,
		// 站内信列表 / 未读数：tenant+user 过滤 + id DESC 排序分页。
		`CREATE INDEX IF NOT EXISTS idx_notify_messages_list ON notify_messages (tenant_id, user_id, id DESC)`,
		// 持久化外发 outbox 抢单扫描：status + next_at + id。
		`CREATE INDEX IF NOT EXISTS idx_notify_outbox_jobs_claim ON notify_outbox_jobs (status, next_at, id)`,
		// 投递日志时间窗统计与通道/状态聚合查询。
		`CREATE INDEX IF NOT EXISTS idx_notify_delivery_logs_tenant_created ON notify_delivery_logs (tenant_id, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_notify_delivery_logs_tenant_ch_status_created ON notify_delivery_logs (tenant_id, channel, status, created_at DESC)`,
	}
}

func legacyDropIndexStatements() []string {
	return []string{
		// 被上面组合索引取代的旧单列索引。
		`DROP INDEX IF EXISTS idx_notify_messages_tenant_id`,
		`DROP INDEX IF EXISTS idx_notify_messages_user_id`,
		`DROP INDEX IF EXISTS idx_notify_messages_ref_type`,
		`DROP INDEX IF EXISTS idx_notify_messages_ref_id`,
	}
}

func defaultTemplatesForTenant(tenantID uint64) []model.Template {
	if tenantID == 0 {
		tenantID = 1
	}
	return []model.Template{
		{
			TenantID: tenantID, Code: "ticket.overdue", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "工单超时：{{ticket_no}}",
			BodyTpl:  "工单「{{title}}」已超过截止时间，请尽快处理。",
			LinkTpl:  "/ticket?id={{ticket_id}}",
		},
		{
			TenantID: tenantID, Code: "ticket.assigned", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "工单指派：{{ticket_no}}",
			BodyTpl:  "您被指派处理工单「{{title}}」。",
			LinkTpl:  "/ticket?id={{ticket_id}}",
		},
		{
			TenantID: tenantID, Code: "im.transfer_human", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "IM 转人工待接入",
			BodyTpl:  "会话 {{public_id}} 已转人工（{{reason}}），请及时接入。",
			LinkTpl:  "/im/desk?cid={{public_id}}",
		},
		{
			TenantID: tenantID, Code: "ticket.comment", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "工单新评论：{{ticket_no}}",
			BodyTpl:  "工单「{{title}}」有新评论：{{snippet}}",
			LinkTpl:  "/ticket?id={{ticket_id}}",
		},
		{
			TenantID: tenantID, Code: "im.low_rating", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "访客低分评价 ★{{score}}",
			BodyTpl:  "会话 {{public_id}} 获评 {{score}} 星：{{snippet}}",
			LinkTpl:  "/im/low-ratings",
		},
		{
			TenantID: tenantID, Code: "ticket.sla_warning", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "工单即将超时：{{ticket_no}}",
			BodyTpl:  "工单「{{title}}」将在 {{hours_left}} 小时内到期，请尽快处理。",
			LinkTpl:  "/ticket?id={{ticket_id}}",
		},
		{
			TenantID: tenantID, Code: "bpm.task_assigned", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "新的审批待办：{{instance_title}}",
			BodyTpl:  "节点「{{node_name}}」等待你审批。",
			LinkTpl:  "/bpm/tasks?taskId={{task_id}}",
		},
		{
			TenantID: tenantID, Code: "bpm.task_timeout", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "审批超时提醒：{{instance_title}}",
			BodyTpl:  "节点「{{node_name}}」的待办已超过 {{hours}} 小时未处理，请尽快审批。",
			LinkTpl:  "/bpm/tasks?taskId={{task_id}}",
		},
		{
			TenantID: tenantID, Code: "bpm.cc", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "审批抄送：{{instance_title}}",
			BodyTpl:  "流程「{{instance_title}}」在节点「{{node_name}}」抄送给你。",
			LinkTpl:  "/bpm/instances?id={{instance_id}}",
		},
		{
			TenantID: tenantID, Code: "bpm.result", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "审批结果：{{instance_title}}",
			BodyTpl:  "你发起的流程「{{instance_title}}」{{result_text}}。",
			LinkTpl:  "/bpm/instances?id={{instance_id}}",
		},
		{
			TenantID: tenantID, Code: "ops_alert", Channel: "inbox", Channels: "inbox", Enabled: true,
			TitleTpl: "{{alertname}} 告警（{{severity}}）",
			BodyTpl:  "告警 {{status}}：{{summary}}",
			LinkTpl:  "/monitor/alerts",
		},
	}
}

func (s *Store) seedTemplates() error {
	return s.EnsureTenantTemplates(1)
}

// EnsureTenantTemplates seeds default notification templates idempotently for a tenant.
func (s *Store) EnsureTenantTemplates(tenantID uint64) error {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return s.db.Error
	}
	for _, t := range defaultTemplatesForTenant(tenantID) {
		var n int64
		if err := s.db.Model(&model.Template{}).Where("tenant_id = ? AND code = ?", t.TenantID, t.Code).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			if err := s.db.Create(&t).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// backfillChannels copies legacy channel → channels when empty.
func (s *Store) backfillChannels() {
	_ = s.withSystem(s.db).db.Exec(`UPDATE notify_templates SET channels = channel WHERE channels IS NULL OR channels = ''`).Error
}

// backfillDefaultTemplateLinks upgrades unmodified legacy default links to deep links.
func (s *Store) backfillDefaultTemplateLinks() {
	_ = s.withSystem(s.db).db.Exec(`UPDATE notify_templates SET link_tpl = '/im/desk?cid={{public_id}}' WHERE code = 'im.transfer_human' AND link_tpl = '/im/desk'`).Error
}

// TypeForTemplateCode maps a notification template code to its canonical category.
func TypeForTemplateCode(code string) string {
	c := strings.ToLower(strings.TrimSpace(code))
	switch {
	case strings.HasPrefix(c, "ticket."):
		return "ticket"
	case strings.HasPrefix(c, "im."):
		return "im"
	case strings.HasPrefix(c, "bpm."):
		return "bpm"
	case c == "ops_alert" || strings.HasPrefix(c, "ops_alert.") || strings.HasPrefix(c, "alert."):
		return "ops_alert"
	case strings.HasPrefix(c, "cc.") || strings.HasPrefix(c, "cc_"):
		return "cc"
	case strings.HasPrefix(c, "system.") || strings.HasPrefix(c, "sys.") || c == "login_alert" || c == "security_alert":
		return "system"
	default:
		return "notice"
	}
}

// NormalizeMessageType resolves an explicit or template-derived notification category.
func NormalizeMessageType(rawType, templateCode string) string {
	t := strings.ToLower(strings.TrimSpace(rawType))
	switch {
	case t == "":
		return TypeForTemplateCode(templateCode)
	case t == "notice":
		if inferred := TypeForTemplateCode(templateCode); inferred != "notice" {
			return inferred
		}
		return "notice"
	case t == "bpm" || strings.HasPrefix(t, "bpm.") || strings.HasPrefix(t, "bpm_"):
		return "bpm"
	case t == "ops_alert" || t == "alert" || strings.HasPrefix(t, "ops_alert.") || strings.HasPrefix(t, "alert."):
		return "ops_alert"
	case t == "cc" || strings.HasPrefix(t, "cc.") || strings.HasPrefix(t, "cc_"):
		return "cc"
	case t == "ticket" || strings.HasPrefix(t, "ticket.") || strings.HasPrefix(t, "ticket_"):
		return "ticket"
	case t == "im" || strings.HasPrefix(t, "im.") || strings.HasPrefix(t, "im_"):
		return "im"
	case t == "system" || t == "security" || strings.HasPrefix(t, "system.") || strings.HasPrefix(t, "sys."):
		return "system"
	default:
		return t
	}
}

func render(tpl string, vars map[string]string) string {
	out := tpl
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	return out
}

type SendInput struct {
	TenantID     uint64
	UserID       uint64
	TemplateCode string
	Type         string
	RefType      string
	RefID        string
	Vars         map[string]string
	// Direct fields when no template
	Title   string
	Content string
	Link    string
	// Channels override template (optional csv or list via API)
	Channels []string
}

type SendResult struct {
	Message  *model.Message `json:"message,omitempty"`
	Skipped  bool           `json:"skipped,omitempty"`
	Title    string         `json:"title,omitempty"`
	Content  string         `json:"content,omitempty"`
	Link     string         `json:"link,omitempty"`
	Code     string         `json:"code,omitempty"`
	Type     string         `json:"type,omitempty"`
	Channels []string       `json:"channels,omitempty"`
}

// Rendered is content + resolved channels after template apply.
type Rendered struct {
	Title    string
	Content  string
	Link     string
	Type     string
	Code     string
	Channels []string
}

func (s *Store) resolveTemplate(ctx context.Context, in SendInput) (Rendered, error) {
	title, content, link := in.Title, in.Content, in.Link
	code := strings.TrimSpace(in.TemplateCode)
	chs := in.Channels
	msgType := in.Type
	if code != "" {
		var tpl model.Template
		db := s.withTenant(s.db.WithContext(ctx), in.TenantID).db
		err := db.Where("tenant_id = ? AND code = ?", in.TenantID, code).First(&tpl).Error
		// Only an absent tenant template permits platform fallback. Disabled
		// templates and database failures must not silently enable delivery.
		if errors.Is(err, gorm.ErrRecordNotFound) && in.TenantID != 1 {
			err = platformTemplates(db).Where("code = ?", code).First(&tpl).Error
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return Rendered{}, fmt.Errorf("%w: template lookup: %w", ErrStoreUnavailable, err)
		}
		if err == nil {
			if !tpl.Enabled {
				return Rendered{}, errors.New("template disabled")
			}
			vars := in.Vars
			if vars == nil {
				vars = map[string]string{}
			}
			title = render(tpl.TitleTpl, vars)
			content = render(tpl.BodyTpl, vars)
			if tpl.LinkTpl != "" {
				link = render(tpl.LinkTpl, vars)
			}
			if len(chs) == 0 {
				raw := tpl.Channels
				if raw == "" {
					raw = tpl.Channel
				}
				if raw == "" {
					raw = s.defaultChannels
				}
				chs = channel.ParseChannels(raw)
			}
		}
	}
	if len(chs) == 0 {
		chs = channel.ParseChannels(s.defaultChannels)
	}
	msgType = NormalizeMessageType(msgType, code)
	return Rendered{Title: title, Content: content, Link: link, Type: msgType, Code: code, Channels: chs}, nil
}

// userInTenant distinguishes an authoritative rejection from identity failure.
func (s *Store) userInTenant(ctx context.Context, tenantID, userID uint64) (bool, error) {
	allowed, _, err := s.userContacts(ctx, tenantID, []uint64{userID})
	return allowed[userID], err
}

// Send creates inbox (if channel includes inbox) and returns rendered payload for fan-out.
// Dedupes recent same (user, template, ref) within 24h on inbox path.
// 收件人必须属于 in.TenantID，否则返回 ErrUserNotInTenant（防跨租户投递）。
func (s *Store) Send(ctx context.Context, in SendInput) (*SendResult, error) {
	if in.UserID == 0 {
		return nil, errors.New("user_id required")
	}
	s = s.withTenant(s.db.WithContext(ctx), in.TenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	allowed, err := s.userInTenant(ctx, in.TenantID, in.UserID)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrUserNotInTenant
	}
	r, err := s.resolveTemplate(ctx, in)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(r.Title) == "" {
		return nil, errors.New("title required")
	}

	// dedupe (shared across channels for same template+ref)。无模板的直发
	// （title/content）同样按 ref 去重——运维告警/余额预警这类直发依赖它，
	// 否则 Alertmanager repeat_interval / 小时级扫描会刷屏。
	if in.RefID != "" && in.RefType != "" {
		since := time.Now().Add(-24 * time.Hour)
		q := s.db.Model(&model.Message{}).
			Where("tenant_id = ? AND user_id = ? AND ref_type = ? AND ref_id = ? AND created_at > ?",
				in.TenantID, in.UserID, in.RefType, in.RefID, since)
		if r.Code != "" {
			q = q.Where("template_code = ?", r.Code)
		}
		var n int64
		if err := q.Count(&n).Error; err != nil {
			return nil, fmt.Errorf("%w: dedupe lookup: %w", ErrStoreUnavailable, err)
		}
		if n > 0 {
			return &SendResult{
				Skipped: true, Channels: r.Channels,
				Title: r.Title, Content: r.Content, Link: r.Link, Code: r.Code, Type: r.Type,
			}, errors.New("duplicate suppressed")
		}
	}

	out := &SendResult{
		Channels: r.Channels,
		Title:    r.Title, Content: r.Content, Link: r.Link, Code: r.Code, Type: r.Type,
	}
	if channel.Has(r.Channels, "inbox") {
		m := &model.Message{
			TenantID:     in.TenantID,
			UserID:       in.UserID,
			TemplateCode: r.Code,
			Title:        r.Title,
			Content:      r.Content,
			Link:         r.Link,
			Type:         r.Type,
			RefType:      in.RefType,
			RefID:        in.RefID,
		}
		if err := s.db.Create(m).Error; err != nil {
			// GORM's rollback error may otherwise hide the cancellation cause.
			return nil, fmt.Errorf("%w: create message: %w", ErrStoreUnavailable, errors.Join(err, ctx.Err()))
		}
		out.Message = m
	}
	return out, nil
}

// GetUserContact reads email/phone from identity owner API（Phase 2C，不再直查共享 users 表）。
// 带租户条件：用户不属于该租户时返回空联系方式（防跨租户取 email/phone 外发）。
func (s *Store) GetUserContact(ctx context.Context, tenantID, userID uint64) channel.Contact {
	c := channel.Contact{UserID: userID}
	if userID == 0 || tenantID == 0 {
		return c
	}
	_, contacts, err := s.userContacts(ctx, tenantID, []uint64{userID})
	if err != nil {
		return c
	}
	if ct, ok := contacts[userID]; ok {
		return ct
	}
	return c
}

// SaveDeliveryLogs 一次外发结果的日志（一条批量 INSERT，原为逐条 Create）。
func (s *Store) SaveDeliveryLogs(tenantID, userID, messageID uint64, code, refType, refID string, results []channel.Result) {
	s.withTenant(s.db, tenantID).SaveDeliveryLogsBatch(BuildDeliveryLogs(tenantID, userID, messageID, code, refType, refID, results))
}

func truncate(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

type ListFilter struct {
	UnreadOnly bool
	Type       string
	Page       int
	PageSize   int
}

func (s *Store) ListMessages(tenantID, userID uint64, f ListFilter) ([]model.Message, int64, error) {
	s = s.withTenant(s.db, tenantID)
	q := s.db.Model(&model.Message{}).Where("tenant_id = ? AND user_id = ?", tenantID, userID)
	if f.UnreadOnly {
		q = q.Where("read_at IS NULL")
	}
	if t := strings.TrimSpace(f.Type); t != "" {
		q = q.Where("type = ?", t)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, ps := f.Page, f.PageSize
	if page <= 0 {
		page = 1
	}
	if ps <= 0 || ps > 50 {
		ps = 20
	}
	var list []model.Message
	err := q.Order("id DESC").Offset((page - 1) * ps).Limit(ps).Find(&list).Error
	return list, total, err
}

func (s *Store) UnreadCount(tenantID, userID uint64) (int64, error) {
	s = s.withTenant(s.db, tenantID)
	var n int64
	err := s.db.Model(&model.Message{}).
		Where("tenant_id = ? AND user_id = ? AND read_at IS NULL", tenantID, userID).
		Count(&n).Error
	return n, err
}

func (s *Store) MarkRead(tenantID, userID, id uint64) error {
	s = s.withTenant(s.db, tenantID)
	now := time.Now()
	res := s.db.Model(&model.Message{}).
		Where("id = ? AND tenant_id = ? AND user_id = ? AND read_at IS NULL", id, tenantID, userID).
		Update("read_at", now)
	return res.Error
}

func (s *Store) MarkAllRead(tenantID, userID uint64) (int64, error) {
	s = s.withTenant(s.db, tenantID)
	now := time.Now()
	res := s.db.Model(&model.Message{}).
		Where("tenant_id = ? AND user_id = ? AND read_at IS NULL", tenantID, userID).
		Update("read_at", now)
	return res.RowsAffected, res.Error
}

// ListTemplates ensures default templates exist for tenantID and returns the tenant's templates
// using bounded batch fetches so large template sets never perform unbounded reads.
func (s *Store) ListTemplates(tenantID uint64) ([]model.Template, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	var owned int64
	if err := s.db.Model(&model.Template{}).Where("tenant_id = ?", tenantID).Count(&owned).Error; err == nil && owned == 0 {
		_ = s.EnsureTenantTemplates(tenantID)
	}
	return fullread.All[model.Template](s.db.Where("tenant_id = ?", tenantID).Order("id ASC"))
}

func sanitizeNotifyChannels(raw string) ([]string, string) {
	chs := channel.ParseChannels(raw)
	allowed := map[string]bool{
		"inbox": true, "email": true, "sms": true, "voice": true,
		"feishu": true, "wecom": true, "dingtalk": true, "slack": true, "webhook": true,
	}
	clean := make([]string, 0, len(chs))
	for _, c := range chs {
		if allowed[c] {
			clean = append(clean, c)
		}
	}
	if len(clean) == 0 {
		clean = []string{"inbox"}
	}
	return clean, strings.Join(clean, ",")
}

// TemplateCreate defines fields for creating a custom notification template.
type TemplateCreate struct {
	Code     string
	TitleTpl string
	BodyTpl  string
	LinkTpl  string
	Channels string
	Enabled  bool
}

func (s *Store) CreateTemplate(ctx context.Context, tenantID uint64, in TemplateCreate) (*model.Template, error) {
	s = s.withTenant(s.db.WithContext(ctx), tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	code := strings.TrimSpace(in.Code)
	if code == "" || len(code) > 64 {
		return nil, errors.New("code is required (1-64 chars)")
	}
	title := strings.TrimSpace(in.TitleTpl)
	if title == "" {
		return nil, errors.New("title_tpl required")
	}
	body := strings.TrimSpace(in.BodyTpl)
	if body == "" {
		return nil, errors.New("body_tpl required")
	}
	var dup int64
	if err := s.db.Model(&model.Template{}).Where("tenant_id = ? AND code = ?", tenantID, code).Count(&dup).Error; err != nil {
		return nil, err
	}
	if dup > 0 {
		return nil, errors.New("template code already exists")
	}
	clean, csv := sanitizeNotifyChannels(in.Channels)
	t := &model.Template{
		TenantID: tenantID,
		Code:     code,
		TitleTpl: truncate(title, 256),
		BodyTpl:  body,
		LinkTpl:  truncate(strings.TrimSpace(in.LinkTpl), 512),
		Channel:  clean[0],
		Channels: csv,
		Enabled:  in.Enabled,
	}
	if err := s.db.Create(t).Error; err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Store) DeleteTemplate(ctx context.Context, id, tenantID uint64) error {
	s = s.withTenant(s.db.WithContext(ctx), tenantID)
	if s.db.Error != nil {
		return s.db.Error
	}
	res := s.db.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&model.Template{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// BatchMarkRead marks the specified inbox messages as read for a user.
func (s *Store) BatchMarkRead(tenantID, userID uint64, ids []uint64) (int64, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return 0, s.db.Error
	}
	if len(ids) == 0 {
		return 0, nil
	}
	now := time.Now()
	res := s.db.Model(&model.Message{}).
		Where("tenant_id = ? AND user_id = ? AND id IN ? AND read_at IS NULL", tenantID, userID, ids).
		Update("read_at", now)
	return res.RowsAffected, res.Error
}

// BatchDeleteMessages deletes the specified inbox messages owned by a user.
func (s *Store) BatchDeleteMessages(tenantID, userID uint64, ids []uint64) (int64, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return 0, s.db.Error
	}
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.Where("tenant_id = ? AND user_id = ? AND id IN ?", tenantID, userID, ids).
		Delete(&model.Message{})
	return res.RowsAffected, res.Error
}

func (s *Store) GetTemplate(id, tenantID uint64) (*model.Template, error) {
	var t model.Template
	// tenant template first, then system tenant=1
	db := s.withTenant(s.db, tenantID).db
	if db.Error != nil {
		return nil, db.Error
	}
	err := db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) && tenantID != 1 {
		err = platformTemplates(db).Where("id = ?", id).First(&t).Error
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// Shared defaults are deliberately readable by other tenants. Use an isolated SELECT
// scope restricted to tenant 1, including on connections with database row policies.
func platformTemplates(db *gorm.DB) *gorm.DB {
	return db.WithContext(tenant.WithContext(db.Statement.Context, 1)).Where("tenant_id = 1")
}

// TemplateUpdate is a partial update for ops console.
type TemplateUpdate struct {
	TitleTpl *string
	BodyTpl  *string
	LinkTpl  *string
	Channels *string
	Enabled  *bool
}

func (s *Store) UpdateTemplate(ctx context.Context, id, tenantID uint64, in TemplateUpdate) (*model.Template, error) {
	s = s.withTenant(s.db.WithContext(ctx), tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	var t model.Template
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// Shared defaults are readable, not writable by other tenants. Lock
		// the owned row before applying a partial edit to avoid stale Save.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND tenant_id = ?", id, tenantID).First(&t).Error; err != nil {
			return err
		}
		if in.TitleTpl != nil {
			v := strings.TrimSpace(*in.TitleTpl)
			if v == "" {
				return errors.New("title_tpl required")
			}
			t.TitleTpl = truncate(v, 256)
		}
		if in.BodyTpl != nil {
			v := strings.TrimSpace(*in.BodyTpl)
			if v == "" {
				return errors.New("body_tpl required")
			}
			t.BodyTpl = v
		}
		if in.LinkTpl != nil {
			t.LinkTpl = truncate(strings.TrimSpace(*in.LinkTpl), 512)
		}
		if in.Channels != nil {
			clean, csv := sanitizeNotifyChannels(*in.Channels)
			t.Channels = csv
			t.Channel = clean[0]
		}
		if in.Enabled != nil {
			t.Enabled = *in.Enabled
		}
		return tx.Save(&t).Error
	})
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// PreviewTemplate renders title/body/link with vars (no send).
func (s *Store) PreviewTemplate(id, tenantID uint64, vars map[string]string) (title, body, link string, tpl *model.Template, err error) {
	tpl, err = s.GetTemplate(id, tenantID)
	if err != nil {
		return "", "", "", nil, err
	}
	if vars == nil {
		vars = map[string]string{}
	}
	title = render(tpl.TitleTpl, vars)
	body = render(tpl.BodyTpl, vars)
	link = render(tpl.LinkTpl, vars)
	return title, body, link, tpl, nil
}

// ListAllDeliveryLogs 租户内全部发送日志（管理视图，分页 + 筛选；邮件管理面，
// 路线图第 12 项）。channel/status 空=不过滤，keyword 匹配 target/template_code。
func (s *Store) ListAllDeliveryLogs(tenantID uint64, channelName, status, keyword string, page, pageSize int) ([]model.DeliveryLog, int64, error) {
	s = s.withTenant(s.db, tenantID)
	q := s.db.Model(&model.DeliveryLog{}).Where("tenant_id = ?", tenantID)
	if channelName != "" {
		q = q.Where("channel = ?", channelName)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("target LIKE ? OR template_code LIKE ?", like, like)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	var list []model.DeliveryLog
	err := q.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error
	return list, total, err
}

func (s *Store) ListDeliveryLogs(tenantID, userID uint64, limit int) ([]model.DeliveryLog, error) {
	s = s.withTenant(s.db, tenantID)
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	q := s.db.Model(&model.DeliveryLog{}).Where("tenant_id = ?", tenantID)
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	var list []model.DeliveryLog
	err := q.Order("id DESC").Limit(limit).Find(&list).Error
	return list, err
}
