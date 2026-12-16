// Package store persists tickets. AutoMigrate experimental track (same as im/crm).
// All queries force tenant_id isolation.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	connpool "github.com/go-admin-kit/services/shared/pkg/connpool"
	"github.com/go-admin-kit/services/shared/pkg/dbschema"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"github.com/go-admin-kit/services/ticket/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInvalidStatus         = errors.New("非法状态")
	ErrInvalidPriority       = errors.New("非法优先级")
	ErrInvalidSource         = errors.New("非法来源")
	ErrBadTransition         = errors.New("不允许的状态流转")
	ErrEmptyTitle            = errors.New("标题不能为空")
	ErrNotificationLeaseLost = errors.New("notification lease lost")
)

type Store struct {
	db *gorm.DB
}

func Open(dsn string) (*Store, error) {
	db, err := dbscope.Open(dsn)
	if err != nil {
		return nil, err
	}
	connpool.Apply(db)
	return NewWithDB(db)
}

// NewWithDB wraps an existing gorm.DB (tests inject sqlite in-memory).
func NewWithDB(db *gorm.DB) (*Store, error) {
	s := &Store{db: db}
	configure, err := dbschema.StartupDDL(db)
	if err != nil {
		return nil, err
	}
	if !configure {
		return s, nil
	}
	if err := db.AutoMigrate(
		&model.Ticket{},
		&model.TicketEvent{},
		&model.NotificationJob{},
		&model.TicketSLAPolicy{},
		&model.TicketRoutingRule{},
		&model.TicketTemplate{},
		&model.TicketMacro{},
	); err != nil {
		return nil, err
	}
	if err := s.ensureIndexes(); err != nil {
		return nil, err
	}
	return s, nil
}

// ensureIndexes creates idempotent composite and partial indexes covering hot
// ticket list, SLA escalation/warning cron, analytics, and event timeline paths.
// All DDL statements are compatible with both PostgreSQL and SQLite.
func (s *Store) ensureIndexes() error {
	for _, stmt := range indexStatements() {
		if err := s.db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("ensure index (%s): %w", stmt, err)
		}
	}
	return nil
}

func indexStatements() []string {
	return []string{
		// Hot SLA/overdue queries and dashboard stats per tenant.
		`CREATE INDEX IF NOT EXISTS idx_ticket_tickets_tenant_status_due ON ticket_tickets (tenant_id, status, due_at)`,
		// Agent queue / scope=mine / unassigned filters.
		`CREATE INDEX IF NOT EXISTS idx_ticket_tickets_tenant_assignee_status ON ticket_tickets (tenant_id, assignee_user_id, status)`,
		// Time-window analytics & breakdowns per tenant.
		`CREATE INDEX IF NOT EXISTS idx_ticket_tickets_tenant_created ON ticket_tickets (tenant_id, created_at)`,
		// Default ticket list excluding merged tickets with optional status filter.
		`CREATE INDEX IF NOT EXISTS idx_ticket_tickets_tenant_merged_status ON ticket_tickets (tenant_id, merged_into_id, status)`,
		// Default newest-first list pagination per tenant (and with status filter).
		`CREATE INDEX IF NOT EXISTS idx_ticket_tickets_tenant_id_desc ON ticket_tickets (tenant_id, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_ticket_tickets_tenant_status_id_desc ON ticket_tickets (tenant_id, status, id DESC)`,
		// Cross-tenant 2-minute SLA warning & escalation worker scans.
		`CREATE INDEX IF NOT EXISTS idx_ticket_tickets_active_due ON ticket_tickets (due_at) WHERE status IN ('open', 'in_progress') AND due_at IS NOT NULL`,
		// Event timeline replay per ticket.
		`CREATE INDEX IF NOT EXISTS idx_ticket_events_tenant_ticket_id ON ticket_events (tenant_id, ticket_id, id)`,
	}
}

func (s *Store) EnqueueNotification(tenantID, userID uint64, templateCode, refType, refID string, vars map[string]string) error {
	payload, err := json.Marshal(vars)
	if err != nil {
		return err
	}
	key := strings.Join([]string{fmt.Sprint(tenantID), templateCode, refType, refID, fmt.Sprint(userID)}, ":")
	job := model.NotificationJob{TenantID: tenantID, DedupeKey: key, UserID: userID,
		TemplateCode: templateCode, RefType: refType, RefID: refID, VarsJSON: payload,
		Status: "pending", NextAt: time.Now()}
	return dbscope.Tenant(s.db, tenantID).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "dedupe_key"}}, DoNothing: true}).Create(&job).Error
}

func (s *Store) ClaimNotificationJobs(limit int, lease time.Duration) ([]model.NotificationJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var jobs []model.NotificationJob
	if lease <= 0 {
		lease = time.Minute
	}
	// PostgreSQL timestamps have microsecond precision. The persisted deadline
	// doubles as a fencing token, so return exactly the value written to DB.
	now := time.Now().Truncate(time.Microsecond)
	err := dbscope.Worker(s.db).Transaction(func(tx *gorm.DB) error {
		q := tx.Where("status = ? AND next_at <= ?", "pending", now).Order("id").Limit(limit)
		if tx.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
		}
		if err := q.Find(&jobs).Error; err != nil || len(jobs) == 0 {
			return err
		}
		ids := make([]uint64, len(jobs))
		for i := range jobs {
			ids[i] = jobs[i].ID
			jobs[i].NextAt = now.Add(lease).Truncate(time.Microsecond)
		}
		return tx.Model(&model.NotificationJob{}).Where("id IN ?", ids).Update("next_at", jobs[0].NextAt).Error
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

func notificationResult(result *gorm.DB) error {
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrNotificationLeaseLost
	}
	return nil
}

func (s *Store) FinishNotificationJob(job model.NotificationJob) error {
	return notificationResult(dbscope.Worker(s.db).Where("id = ? AND status = ? AND next_at = ?", job.ID, "pending", job.NextAt).
		Delete(&model.NotificationJob{}))
}

func (s *Store) RetryNotificationJob(job model.NotificationJob, maxAttempts int, lastErr string) error {
	attempts := job.Attempts + 1
	if runes := []rune(lastErr); len(runes) > 480 {
		lastErr = string(runes[:480])
	}
	updates := map[string]any{"attempts": attempts, "last_error": lastErr}
	if attempts >= maxAttempts {
		updates["status"] = "dead"
	} else {
		shift := attempts - 1
		if shift < 0 {
			shift = 0
		}
		if shift > 6 {
			shift = 6
		}
		updates["next_at"] = time.Now().Add(time.Duration(1<<uint(shift)) * time.Minute)
	}
	return notificationResult(dbscope.Worker(s.db).Model(&model.NotificationJob{}).
		Where("id = ? AND status = ? AND next_at = ?", job.ID, "pending", job.NextAt).Updates(updates))
}

func (s *Store) DB() *gorm.DB { return s.db }

func tenantQ(db *gorm.DB, tenantID uint64) *gorm.DB {
	return db.Where("tenant_id = ?", tenantID)
}

type Page struct {
	Page     int
	PageSize int
}

func (p Page) clamp() (offset, limit int) {
	if p.Page <= 0 {
		p.Page = 1
	}
	if p.PageSize <= 0 || p.PageSize > 100 {
		p.PageSize = 20
	}
	return (p.Page - 1) * p.PageSize, p.PageSize
}

// ---------- validation helpers ----------

func NormalizeStatus(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return model.StatusOpen, nil
	}
	switch s {
	case model.StatusOpen, model.StatusInProgress, model.StatusResolved, model.StatusClosed:
		return s, nil
	default:
		return "", ErrInvalidStatus
	}
}

func NormalizePriority(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return model.PriorityNormal, nil
	}
	switch p {
	case model.PriorityLow, model.PriorityNormal, model.PriorityHigh, model.PriorityUrgent:
		return p, nil
	default:
		return "", ErrInvalidPriority
	}
}

func NormalizeSource(src string) (string, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return model.SourceManual, nil
	}
	switch src {
	case model.SourceManual, model.SourceIM, model.SourceCall, model.SourceOther:
		return src, nil
	default:
		return "", ErrInvalidSource
	}
}

// CanTransition returns whether from → to is allowed.
func CanTransition(from, to string) bool {
	if from == to {
		return true
	}
	switch from {
	case model.StatusOpen:
		return to == model.StatusInProgress || to == model.StatusResolved || to == model.StatusClosed
	case model.StatusInProgress:
		return to == model.StatusOpen || to == model.StatusResolved || to == model.StatusClosed
	case model.StatusResolved:
		return to == model.StatusClosed || to == model.StatusInProgress
	case model.StatusClosed:
		return to == model.StatusOpen // reopen
	default:
		return false
	}
}

// ---------- filters ----------

type TicketFilter struct {
	Status             string
	Priority           string
	Category           string
	Tag                string
	Source             string
	AssigneeUserID     uint64
	CreatorUserID      uint64
	CustomerID         uint64
	ParentTicketID     uint64
	ConversationPublic string
	Keyword            string
	// Scope: all | mine | unassigned
	Scope string
	Me    uint64
	// OverdueOnly: open/in_progress past DueAt
	OverdueOnly bool
	// IncludeMerged: false hides tickets already merged into another ticket
	IncludeMerged bool
	Page
}

func (s *Store) applyTicketFilter(q *gorm.DB, f TicketFilter) *gorm.DB {
	if f.Status != "" {
		q = q.Where("status = ?", f.Status)
	}
	if f.Priority != "" {
		q = q.Where("priority = ?", f.Priority)
	}
	if cat := strings.TrimSpace(f.Category); cat != "" {
		q = q.Where("category = ?", cat)
	}
	if tag := strings.TrimSpace(f.Tag); tag != "" {
		q = q.Where("tags_json LIKE ?", `%"`+tag+`"%`)
	}
	if f.Source != "" {
		q = q.Where("source = ?", f.Source)
	}
	if f.AssigneeUserID > 0 {
		q = q.Where("assignee_user_id = ?", f.AssigneeUserID)
	}
	if f.CreatorUserID > 0 {
		q = q.Where("creator_user_id = ?", f.CreatorUserID)
	}
	if f.CustomerID > 0 {
		q = q.Where("customer_id = ?", f.CustomerID)
	}
	if f.ParentTicketID > 0 {
		q = q.Where("parent_ticket_id = ?", f.ParentTicketID)
	}
	if f.ConversationPublic != "" {
		q = q.Where("conversation_public_id = ?", f.ConversationPublic)
	}
	if !f.IncludeMerged && f.Status != model.StatusClosed {
		q = q.Where("merged_into_id = 0")
	}
	switch f.Scope {
	case "mine":
		q = q.Where("assignee_user_id = ?", f.Me)
	case "unassigned":
		q = q.Where("assignee_user_id = 0")
	}
	if f.OverdueOnly {
		now := time.Now()
		q = q.Where("due_at IS NOT NULL AND due_at < ? AND status IN ?", now,
			[]string{model.StatusOpen, model.StatusInProgress})
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := "%" + kw + "%"
		if s.db.Name() == "postgres" {
			q = q.Where(
				"ticket_no ILIKE ? OR title ILIKE ? OR contact_name ILIKE ? OR contact_phone ILIKE ? OR description ILIKE ? OR tags_json ILIKE ?",
				like, like, like, like, like, like,
			)
		} else {
			q = q.Where(
				"ticket_no LIKE ? OR title LIKE ? OR contact_name LIKE ? OR contact_phone LIKE ? OR description LIKE ? OR tags_json LIKE ?",
				like, like, like, like, like, like,
			)
		}
	}
	return q
}

func (s *Store) ListTickets(tenantID uint64, f TicketFilter) ([]model.Ticket, int64, error) {
	q := s.applyTicketFilter(tenantQ(dbscope.Tenant(s.db, tenantID).Model(&model.Ticket{}), tenantID), f)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	offset, limit := f.clamp()
	var list []model.Ticket
	err := q.Order("id DESC").Offset(offset).Limit(limit).Find(&list).Error
	return list, total, err
}

func (s *Store) GetTicket(id, tenantID uint64) (*model.Ticket, error) {
	var t model.Ticket
	err := tenantQ(dbscope.Tenant(s.db, tenantID), tenantID).Where("id = ?", id).First(&t).Error
	if err != nil {
		return nil, err
	}
	return &t, nil
}

type CreateTicketInput struct {
	Title                string
	Description          string
	Status               string
	Priority             string
	Category             string
	Tags                 []string
	Source               string
	CreatorUserID        uint64
	AssigneeUserID       uint64
	CustomerID           uint64
	ParentTicketID       uint64
	ConversationPublicID string
	IMVisitorID          uint64
	ContactName          string
	ContactPhone         string
	DueAt                *time.Time
}

func (s *Store) CreateTicket(ctx context.Context, tenantID uint64, in CreateTicketInput) (*model.Ticket, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, ErrEmptyTitle
	}
	status, err := NormalizeStatus(in.Status)
	if err != nil {
		return nil, err
	}
	priority, err := NormalizePriority(in.Priority)
	if err != nil {
		return nil, err
	}
	source, err := NormalizeSource(in.Source)
	if err != nil {
		return nil, err
	}
	// 保留 0 表示未指派，使新建工单可进入「待认领」池由客服/运维主动认领或指派。
	assignee := in.AssigneeUserID

	// Wave 3：优先读取租户 DB SLA 策略（含首次响应 FRT 与工作日历），未配置时回落 env 默认值。
	now := time.Now()
	slaPol := s.EffectiveSLAPolicy(tenantID, priority)
	dueAt := in.DueAt
	var frtDueAt *time.Time
	slaApplied := false
	if dueAt == nil && slaPol.Enabled && slaPol.ResolutionMinutes > 0 {
		d := AddBusinessMinutes(now, slaPol.ResolutionMinutes, slaPol.BusinessHoursOnly)
		dueAt = &d
		slaApplied = true
	}
	if slaPol.Enabled && slaPol.FRTMinutes > 0 {
		fd := AddBusinessMinutes(now, slaPol.FRTMinutes, slaPol.BusinessHoursOnly)
		frtDueAt = &fd
	}

	if in.ParentTicketID > 0 {
		if _, perr := s.GetTicket(in.ParentTicketID, tenantID); perr != nil {
			return nil, errors.New("关联父工单不存在")
		}
	}
	normTags := model.NormalizeTags(in.Tags)
	t := &model.Ticket{
		TenantID:             tenantID,
		TicketNo:             "pending",
		Title:                title,
		Description:          strings.TrimSpace(in.Description),
		Status:               status,
		Priority:             priority,
		Category:             strings.TrimSpace(in.Category),
		TagsJSON:             model.EncodeTagsJSON(normTags),
		Tags:                 normTags,
		Source:               source,
		CreatorUserID:        in.CreatorUserID,
		AssigneeUserID:       assignee,
		CustomerID:           in.CustomerID,
		ParentTicketID:       in.ParentTicketID,
		ConversationPublicID: strings.TrimSpace(in.ConversationPublicID),
		IMVisitorID:          in.IMVisitorID,
		ContactName:          strings.TrimSpace(in.ContactName),
		ContactPhone:         strings.TrimSpace(in.ContactPhone),
		DueAt:                dueAt,
		FirstResponseDueAt:   frtDueAt,
	}

	err = dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		var matchedRule *model.TicketRoutingRule
		if t.AssigneeUserID == 0 {
			if rule := matchRoutingRuleTx(tx, tenantID, t); rule != nil {
				matchedRule = rule
				t.AssigneeUserID = rule.AssignUserID
				if t.Status == model.StatusOpen {
					t.Status = model.StatusInProgress
				}
			}
		}
		if err := tx.Create(t).Error; err != nil {
			return err
		}
		t.TicketNo = fmt.Sprintf("TK-%d", t.ID)
		if err := tx.Model(t).Update("ticket_no", t.TicketNo).Error; err != nil {
			return err
		}
		content := "创建工单"
		if slaApplied && t.DueAt != nil {
			content = fmt.Sprintf("创建工单（SLA 截止 %s）", t.DueAt.Format("2006-01-02 15:04"))
		}
		ev := model.TicketEvent{
			TenantID: tenantID,
			TicketID: t.ID,
			Kind:     model.EventCreated,
			Content:  content,
			ToStatus: t.Status,
			ByUserID: in.CreatorUserID,
		}
		if err := tx.Create(&ev).Error; err != nil {
			return err
		}
		if matchedRule != nil {
			routeEv := model.TicketEvent{
				TenantID: tenantID,
				TicketID: t.ID,
				Kind:     model.EventAssign,
				Content:  fmt.Sprintf("命中自动分单规则「%s」，指派给用户 #%d", matchedRule.Name, matchedRule.AssignUserID),
				ByUserID: 0,
			}
			if err := tx.Create(&routeEv).Error; err != nil {
				return err
			}
		}
		return enqueueTicketNotification(tx, t, &ev)
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

type UpdateTicketInput struct {
	Title        *string
	Description  *string
	Priority     *string
	Category     *string
	Tags         *[]string
	CustomerID   *uint64
	ContactName  *string
	ContactPhone *string
	DueAt        **time.Time // pointer to pointer: nil=no change; &nil=clear; &time=set
	ByUserID     uint64
}

// withLockedTicket keeps the read, transition validation, write and events in
// one transaction. Reading before BEGIN lets a stale Save overwrite another
// editor's status/assignment. PostgreSQL serializes writers on this tenant row.
func (s *Store) withLockedTicket(ctx context.Context, id, tenantID uint64, mutate func(*gorm.DB, *model.Ticket) error) (*model.Ticket, error) {
	var t model.Ticket
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		if err := tenantQ(tx, tenantID).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&t).Error; err != nil {
			return err
		}
		return mutate(tx, &t)
	})
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Store) UpdateTicket(ctx context.Context, id, tenantID uint64, in UpdateTicketInput) (*model.Ticket, error) {
	return s.withLockedTicket(ctx, id, tenantID, func(tx *gorm.DB, t *model.Ticket) error {
		changed := []string{}
		if in.Title != nil {
			title := strings.TrimSpace(*in.Title)
			if title == "" {
				return ErrEmptyTitle
			}
			if title != t.Title {
				t.Title = title
				changed = append(changed, "标题")
			}
		}
		if in.Description != nil {
			t.Description = strings.TrimSpace(*in.Description)
			changed = append(changed, "描述")
		}
		if in.Priority != nil {
			p, err := NormalizePriority(*in.Priority)
			if err != nil {
				return err
			}
			if p != t.Priority {
				t.Priority = p
				changed = append(changed, "优先级→"+p)
				// 优先级变更且调用方未显式覆写截止时间时，按租户 SLA 策略重算截止时间。
				if in.DueAt == nil {
					base := t.CreatedAt
					if base.IsZero() {
						base = time.Now()
					}
					pol := s.EffectiveSLAPolicy(tenantID, p)
					if pol.Enabled && pol.ResolutionMinutes > 0 {
						d := AddBusinessMinutes(base, pol.ResolutionMinutes, pol.BusinessHoursOnly)
						t.DueAt = &d
					} else {
						t.DueAt = nil
					}
					changed = append(changed, "SLA截止时间")
				}
			}
		}
		if in.Category != nil {
			cat := strings.TrimSpace(*in.Category)
			if cat != t.Category {
				t.Category = cat
				changed = append(changed, "分类")
			}
		}
		if in.Tags != nil {
			norm := model.NormalizeTags(*in.Tags)
			encoded := model.EncodeTagsJSON(norm)
			if encoded != t.TagsJSON {
				t.TagsJSON = encoded
				t.Tags = norm
				changed = append(changed, "标签")
			}
		}
		if in.CustomerID != nil {
			t.CustomerID = *in.CustomerID
			changed = append(changed, "客户")
		}
		if in.ContactName != nil {
			t.ContactName = strings.TrimSpace(*in.ContactName)
			changed = append(changed, "联系人")
		}
		if in.ContactPhone != nil {
			t.ContactPhone = strings.TrimSpace(*in.ContactPhone)
			changed = append(changed, "电话")
		}
		if in.DueAt != nil {
			t.DueAt = *in.DueAt
			changed = append(changed, "截止时间")
		}
		if len(changed) == 0 {
			return nil
		}
		if err := tx.Save(t).Error; err != nil {
			return err
		}
		return tx.Create(&model.TicketEvent{
			TenantID: tenantID, TicketID: t.ID, Kind: model.EventUpdate,
			Content: "更新：" + strings.Join(changed, "、"), ByUserID: in.ByUserID,
		}).Error
	})
}

func (s *Store) ChangeStatus(ctx context.Context, id, tenantID, byUserID uint64, toStatus, note string) (*model.Ticket, error) {
	to, err := NormalizeStatus(toStatus)
	if err != nil {
		return nil, err
	}
	return s.withLockedTicket(ctx, id, tenantID, func(tx *gorm.DB, t *model.Ticket) error {
		if !CanTransition(t.Status, to) {
			return fmt.Errorf("%w: %s → %s", ErrBadTransition, t.Status, to)
		}
		from := t.Status
		if from == to {
			return nil
		}
		now := time.Now()
		t.Status = to
		note = strings.TrimSpace(note)
		if to == model.StatusResolved {
			t.ResolvedAt = &now
			if note != "" {
				t.ResolveNote = note
			}
		}
		if to == model.StatusClosed {
			t.ClosedAt = &now
			if note != "" {
				t.ResolveNote = note
			}
		}
		if (to == model.StatusOpen || to == model.StatusInProgress) && (from == model.StatusClosed || from == model.StatusResolved) {
			t.ClosedAt = nil
		}
		if err := tx.Save(t).Error; err != nil {
			return err
		}
		content := fmt.Sprintf("%s → %s", from, to)
		if note != "" {
			content += "：" + note
		}
		return tx.Create(&model.TicketEvent{
			TenantID: tenantID, TicketID: t.ID, Kind: model.EventStatus,
			Content: content, FromStatus: from, ToStatus: to, ByUserID: byUserID,
		}).Error
	})
}

func (s *Store) Assign(ctx context.Context, id, tenantID, byUserID, assigneeUserID uint64) (*model.Ticket, error) {
	return s.withLockedTicket(ctx, id, tenantID, func(tx *gorm.DB, t *model.Ticket) error {
		from := t.AssigneeUserID
		if from == assigneeUserID {
			return nil
		}
		t.AssigneeUserID = assigneeUserID
		fromStatus := t.Status
		if t.Status == model.StatusOpen && assigneeUserID > 0 {
			t.Status = model.StatusInProgress
		}
		if err := tx.Save(t).Error; err != nil {
			return err
		}
		ev := model.TicketEvent{
			TenantID: tenantID, TicketID: t.ID, Kind: model.EventAssign,
			Content: fmt.Sprintf("指派 %d → %d", from, assigneeUserID), ByUserID: byUserID,
		}
		if err := tx.Create(&ev).Error; err != nil {
			return err
		}
		if fromStatus != t.Status {
			if err := tx.Create(&model.TicketEvent{
				TenantID: tenantID, TicketID: t.ID, Kind: model.EventStatus,
				Content:    fmt.Sprintf("%s → %s（指派自动推进）", fromStatus, t.Status),
				FromStatus: fromStatus, ToStatus: t.Status, ByUserID: byUserID,
			}).Error; err != nil {
				return err
			}
		}
		return enqueueTicketNotification(tx, t, &ev)
	})
}

func (s *Store) AddComment(ctx context.Context, id, tenantID, byUserID uint64, content string) (*model.TicketEvent, error) {
	return s.AddCommentWithOptions(ctx, id, tenantID, byUserID, content, false, nil)
}

// AddCommentWithOptions adds either a public reply (recording FirstResponseAt
// on first public response) or an internal team note, with optional attachments.
func (s *Store) AddCommentWithOptions(
	ctx context.Context,
	id, tenantID, byUserID uint64,
	content string,
	isInternal bool,
	attachments []model.TicketAttachment,
) (*model.TicketEvent, error) {
	content = strings.TrimSpace(content)
	if content == "" && len(attachments) == 0 {
		return nil, errors.New("评论或附件不能同时为空")
	}
	cleaned := make([]model.TicketAttachment, 0, len(attachments))
	for _, a := range attachments {
		if strings.TrimSpace(a.URL) == "" {
			continue
		}
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = "attachment"
		}
		cleaned = append(cleaned, model.TicketAttachment{
			Name:        name,
			URL:         strings.TrimSpace(a.URL),
			Size:        a.Size,
			ContentType: strings.TrimSpace(a.ContentType),
		})
	}
	attBytes, _ := json.Marshal(cleaned)
	ev := &model.TicketEvent{
		TenantID:        tenantID,
		TicketID:        id,
		Kind:            model.EventComment,
		Content:         content,
		IsInternal:      isInternal,
		AttachmentsJSON: string(attBytes),
		ByUserID:        byUserID,
	}
	_, err := s.withLockedTicket(ctx, id, tenantID, func(tx *gorm.DB, t *model.Ticket) error {
		if !isInternal && t.FirstResponseAt == nil {
			now := time.Now()
			t.FirstResponseAt = &now
			if err := tx.Model(t).Update("first_response_at", now).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(ev).Error; err != nil {
			return err
		}
		return enqueueTicketNotification(tx, t, ev)
	})
	if err != nil {
		return nil, err
	}
	return ev, nil
}

// The outbox row commits with its ticket/event, never in an HTTP afterthought.
// Event identity distinguishes A→B→A assignments; transport retries retain it.
func enqueueTicketNotification(tx *gorm.DB, t *model.Ticket, ev *model.TicketEvent) error {
	if t.AssigneeUserID == 0 || t.AssigneeUserID == ev.ByUserID {
		return nil
	}
	vars := map[string]string{"ticket_id": fmt.Sprint(t.ID), "ticket_no": t.TicketNo, "title": t.Title}
	template, refType := "ticket.assigned", "ticket_assignment"
	if ev.Kind == model.EventComment {
		template, refType = "ticket.comment", "ticket_comment"
		snippet := []rune(ev.Content)
		if len(snippet) > 80 {
			vars["snippet"] = string(snippet[:80]) + "…"
		} else {
			vars["snippet"] = ev.Content
		}
	}
	return (&Store{db: tx}).EnqueueNotification(t.TenantID, t.AssigneeUserID, template, refType, fmt.Sprint(ev.ID), vars)
}

func (s *Store) ListEvents(ticketID, tenantID uint64) ([]model.TicketEvent, error) {
	return fullread.All[model.TicketEvent](tenantQ(dbscope.Tenant(s.db, tenantID).Model(&model.TicketEvent{}), tenantID).
		Where("ticket_id = ?", ticketID).
		Order("id ASC"))
}

// ListOverdueForNotify returns open/in_progress tickets past due_at (for inbox push).
// limit caps scan size per cron tick.
func (s *Store) ListOverdueForNotify(limit int) ([]model.Ticket, error) {
	if limit <= 0 {
		limit = 100
	}
	now := time.Now()
	var list []model.Ticket
	err := dbscope.Worker(s.db).Where(
		"due_at IS NOT NULL AND due_at < ? AND status IN ?",
		now, []string{model.StatusOpen, model.StatusInProgress},
	).Order("due_at ASC").Limit(limit).Find(&list).Error
	return list, err
}

// ListDueSoonForNotify returns open/in_progress tickets whose due_at is within
// the next withinHours (not yet overdue). Used for SLA pre-warning.
func (s *Store) ListDueSoonForNotify(withinHours, limit int) ([]model.Ticket, error) {
	if withinHours <= 0 {
		withinHours = 4
	}
	if limit <= 0 {
		limit = 100
	}
	now := time.Now()
	until := now.Add(time.Duration(withinHours) * time.Hour)
	var list []model.Ticket
	err := dbscope.Worker(s.db).Where(
		"due_at IS NOT NULL AND due_at > ? AND due_at <= ? AND status IN ?",
		now, until, []string{model.StatusOpen, model.StatusInProgress},
	).Order("due_at ASC").Limit(limit).Find(&list).Error
	return list, err
}

// Stats returns open-ish counters for dashboard widgets / global badge.
type Stats struct {
	Open        int64    `json:"open"`
	InProgress  int64    `json:"in_progress"`
	Resolved    int64    `json:"resolved"`
	Closed      int64    `json:"closed"`
	Overdue     int64    `json:"overdue"`
	Unassigned  int64    `json:"unassigned"`
	MineOpen    int64    `json:"mine_open"`
	MineOverdue int64    `json:"mine_overdue"`
	RatedCount  int64    `json:"rated_count"`
	AvgRating   *float64 `json:"avg_rating,omitempty"`
}

func (s *Store) Stats(tenantID, me uint64) (Stats, error) {
	var st Stats
	base := tenantQ(dbscope.Tenant(s.db, tenantID).Model(&model.Ticket{}), tenantID)
	count := func(dest *int64, conds ...any) error {
		q := base.Session(&gorm.Session{})
		if len(conds) > 0 {
			q = q.Where(conds[0], conds[1:]...)
		}
		return q.Count(dest).Error
	}
	if err := count(&st.Open, "status = ?", model.StatusOpen); err != nil {
		return st, err
	}
	if err := count(&st.InProgress, "status = ?", model.StatusInProgress); err != nil {
		return st, err
	}
	if err := count(&st.Resolved, "status = ?", model.StatusResolved); err != nil {
		return st, err
	}
	if err := count(&st.Closed, "status = ?", model.StatusClosed); err != nil {
		return st, err
	}
	now := time.Now()
	openish := []string{model.StatusOpen, model.StatusInProgress}
	if err := count(&st.Overdue,
		"due_at IS NOT NULL AND due_at < ? AND status IN ?",
		now, openish); err != nil {
		return st, err
	}
	_ = count(&st.Unassigned, "assignee_user_id = 0 AND status IN ?", openish)
	var agg struct {
		Cnt int64
		Avg *float64
	}
	if err := base.Session(&gorm.Session{}).
		Select("COUNT(rating_score) AS cnt, AVG(rating_score) AS avg").
		Where("rating_score IS NOT NULL").
		Scan(&agg).Error; err == nil {
		st.RatedCount = agg.Cnt
		st.AvgRating = agg.Avg
	}
	if me > 0 {
		if err := count(&st.MineOpen,
			"assignee_user_id = ? AND status IN ?",
			me, openish); err != nil {
			return st, err
		}
		if err := count(&st.MineOverdue,
			"assignee_user_id = ? AND due_at IS NOT NULL AND due_at < ? AND status IN ?",
			me, now, openish); err != nil {
			return st, err
		}
	}
	return st, nil
}
