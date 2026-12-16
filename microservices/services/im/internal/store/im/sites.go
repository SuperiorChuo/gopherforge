package store

import (
	"context"
	"errors"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"strings"
)

func (s *Store) GetSiteByAppKey(appKey string) (*model.Site, error) {
	var site model.Site
	err := s.withSystem(s.db).db.Where("app_key = ? AND status = 1", appKey).First(&site).Error
	if err != nil {
		return nil, err
	}
	return &site, nil
}

func (s *Store) ListSites(tenantID uint64) ([]model.Site, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	var list []model.Site
	err := s.db.Where("tenant_id = ?", tenantID).Order("id ASC").Limit(adminListLimit).Find(&list).Error
	return list, err
}

func (s *Store) GetSite(id uint64) (*model.Site, error) {
	var site model.Site
	if err := preserveOrSystem(s.db).First(&site, id).Error; err != nil {
		return nil, err
	}
	return &site, nil
}

// GetSiteForTenant 仅在站点属于 tenantID 时返回。
func (s *Store) GetSiteForTenant(id, tenantID uint64) (*model.Site, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	var site model.Site
	if err := s.db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&site).Error; err != nil {
		return nil, err
	}
	return &site, nil
}

type SiteCreate struct {
	Name                  string
	WelcomeText           string
	AllowedOrigins        string // JSON 数组字符串
	DefaultSkillGroupID   *uint64
	BotEnabled            *bool // nil = 默认开启
	BotKBEnabled          *bool // nil = 默认开启知识库
	BotModelID            *uint64
	KBCollectionID        *uint64
	AutoTransferMissCount *int
	BotToolsEnabled       *bool
	IntentRoutingRules    string
	SLAQueueSeconds       *int
	SLAReplySeconds       *int
	AutoQAEnabled         *bool
	HMACSecretEnabled     *bool
	BotSystemPrompt       string
	WidgetConfig          string
}

// CreateSite 用生成的 app_key/app_secret 创建租户站点。
func (s *Store) CreateSite(ctx context.Context, tenantID uint64, in SiteCreate) (*model.Site, error) {
	s = s.withTenant(s.db.WithContext(ctx), tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, errors.New("name is required")
	}
	if in.DefaultSkillGroupID != nil && *in.DefaultSkillGroupID > 0 {
		if _, err := s.GetSkillGroupForTenant(*in.DefaultSkillGroupID, tenantID); err != nil {
			return nil, errors.New("default skill group not found in tenant")
		}
	} else {
		in.DefaultSkillGroupID = nil
	}
	botEnabled := true
	if in.BotEnabled != nil {
		botEnabled = *in.BotEnabled
	}
	botKB := true
	if in.BotKBEnabled != nil {
		botKB = *in.BotKBEnabled
	}
	autoMiss := 3
	if in.AutoTransferMissCount != nil && *in.AutoTransferMissCount >= 0 {
		autoMiss = *in.AutoTransferMissCount
	}
	botTools := false
	if in.BotToolsEnabled != nil {
		botTools = *in.BotToolsEnabled
	}
	slaQueue := 60
	if in.SLAQueueSeconds != nil && *in.SLAQueueSeconds >= 0 {
		slaQueue = *in.SLAQueueSeconds
	}
	slaReply := 90
	if in.SLAReplySeconds != nil && *in.SLAReplySeconds >= 0 {
		slaReply = *in.SLAReplySeconds
	}
	autoQA := true
	if in.AutoQAEnabled != nil {
		autoQA = *in.AutoQAEnabled
	}
	hmacOn := false
	if in.HMACSecretEnabled != nil {
		hmacOn = *in.HMACSecretEnabled
	}
	if in.BotModelID != nil && *in.BotModelID == 0 {
		in.BotModelID = nil
	}
	if in.KBCollectionID != nil && *in.KBCollectionID == 0 {
		in.KBCollectionID = nil
	}
	site := model.Site{
		TenantID: tenantID,
		// uuid 去连字符：app_key 进埋码脚本 URL，短一点；secret 仅服务端可见
		AppKey:                strings.ReplaceAll(uuid.NewString(), "-", ""),
		AppSecret:             strings.ReplaceAll(uuid.NewString(), "-", "") + strings.ReplaceAll(uuid.NewString(), "-", ""),
		Name:                  name,
		WelcomeText:           in.WelcomeText,
		AllowedOrigins:        in.AllowedOrigins,
		Status:                1,
		BotEnabled:            botEnabled,
		BotKBEnabled:          botKB,
		BotModelID:            in.BotModelID,
		KBCollectionID:        in.KBCollectionID,
		AutoTransferMissCount: autoMiss,
		BotToolsEnabled:       botTools,
		IntentRoutingRules:    strings.TrimSpace(in.IntentRoutingRules),
		SLAQueueSeconds:       slaQueue,
		SLAReplySeconds:       slaReply,
		AutoQAEnabled:         autoQA,
		HMACSecretEnabled:     hmacOn,
		BotSystemPrompt:       in.BotSystemPrompt,
		DefaultSkillGroupID:   in.DefaultSkillGroupID,
		WidgetConfig:          in.WidgetConfig,
	}
	if err := s.db.Create(&site).Error; err != nil {
		return nil, err
	}
	// gorm 把 false/0 当零值跳过、落成列默认，插入后补一笔显式更新
	if !botEnabled {
		if err := s.db.Model(&site).Update("bot_enabled", false).Error; err != nil {
			return nil, err
		}
	}
	if !botKB {
		if err := s.db.Model(&site).Update("bot_kb_enabled", false).Error; err != nil {
			return nil, err
		}
	}
	if autoMiss == 0 {
		_ = s.db.Model(&site).Update("auto_transfer_miss_count", 0).Error
	}
	if !autoQA {
		_ = s.db.Model(&site).Update("auto_qa_enabled", false).Error
	}
	return &site, nil
}

type SiteUpdate struct {
	Name                  *string
	WelcomeText           *string
	AllowedOrigins        *string
	Status                *int16
	DefaultSkillGroupID   *uint64
	BotEnabled            *bool
	BotKBEnabled          *bool
	BotModelID            *uint64
	KBCollectionID        *uint64
	AutoTransferMissCount *int
	BotToolsEnabled       *bool
	IntentRoutingRules    *string
	SLAQueueSeconds       *int
	SLAReplySeconds       *int
	AutoQAEnabled         *bool
	HMACSecretEnabled     *bool
	BotSystemPrompt       *string
	BusinessHours         *string
	WidgetConfig          *string
}

func (s *Store) UpdateSite(ctx context.Context, id, tenantID uint64, u SiteUpdate) (*model.Site, error) {
	s = s.withTenant(s.db.WithContext(ctx), tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	site, err := s.GetSiteForTenant(id, tenantID)
	if err != nil {
		return nil, err
	}
	if u.Name != nil {
		site.Name = *u.Name
	}
	if u.WelcomeText != nil {
		site.WelcomeText = *u.WelcomeText
	}
	if u.AllowedOrigins != nil {
		site.AllowedOrigins = *u.AllowedOrigins
	}
	if u.Status != nil {
		site.Status = *u.Status
	}
	if u.DefaultSkillGroupID != nil {
		if *u.DefaultSkillGroupID == 0 {
			site.DefaultSkillGroupID = nil
		} else {
			// 技能组必须属于同一租户
			if _, err := s.GetSkillGroupForTenant(*u.DefaultSkillGroupID, tenantID); err != nil {
				return nil, errors.New("default skill group not found in tenant")
			}
			site.DefaultSkillGroupID = u.DefaultSkillGroupID
		}
	}
	if u.BotEnabled != nil {
		site.BotEnabled = *u.BotEnabled
	}
	if u.BotKBEnabled != nil {
		site.BotKBEnabled = *u.BotKBEnabled
	}
	if u.BotModelID != nil {
		if *u.BotModelID == 0 {
			site.BotModelID = nil
		} else {
			v := *u.BotModelID
			site.BotModelID = &v
		}
	}
	if u.KBCollectionID != nil {
		if *u.KBCollectionID == 0 {
			site.KBCollectionID = nil
		} else {
			v := *u.KBCollectionID
			site.KBCollectionID = &v
		}
	}
	if u.AutoTransferMissCount != nil {
		v := *u.AutoTransferMissCount
		if v < 0 {
			v = 0
		}
		if v > 20 {
			v = 20
		}
		site.AutoTransferMissCount = v
	}
	if u.BotToolsEnabled != nil {
		site.BotToolsEnabled = *u.BotToolsEnabled
	}
	if u.IntentRoutingRules != nil {
		site.IntentRoutingRules = strings.TrimSpace(*u.IntentRoutingRules)
	}
	if u.SLAQueueSeconds != nil {
		v := *u.SLAQueueSeconds
		if v < 0 {
			v = 0
		}
		if v > 3600 {
			v = 3600
		}
		site.SLAQueueSeconds = v
	}
	if u.SLAReplySeconds != nil {
		v := *u.SLAReplySeconds
		if v < 0 {
			v = 0
		}
		if v > 3600 {
			v = 3600
		}
		site.SLAReplySeconds = v
	}
	if u.AutoQAEnabled != nil {
		site.AutoQAEnabled = *u.AutoQAEnabled
	}
	if u.HMACSecretEnabled != nil {
		site.HMACSecretEnabled = *u.HMACSecretEnabled
	}
	if u.BotSystemPrompt != nil {
		site.BotSystemPrompt = *u.BotSystemPrompt
	}
	if u.BusinessHours != nil {
		site.BusinessHours = *u.BusinessHours
	}
	if u.WidgetConfig != nil {
		site.WidgetConfig = *u.WidgetConfig
	}
	if err := s.db.Save(site).Error; err != nil {
		return nil, err
	}
	// false/0 零值 Save 可能被跳过，显式补写
	if u.BotKBEnabled != nil && !*u.BotKBEnabled {
		_ = s.db.Model(site).Update("bot_kb_enabled", false).Error
	}
	if u.BotEnabled != nil && !*u.BotEnabled {
		_ = s.db.Model(site).Update("bot_enabled", false).Error
	}
	if u.BotToolsEnabled != nil && !*u.BotToolsEnabled {
		_ = s.db.Model(site).Update("bot_tools_enabled", false).Error
	}
	if u.AutoTransferMissCount != nil && *u.AutoTransferMissCount == 0 {
		_ = s.db.Model(site).Update("auto_transfer_miss_count", 0).Error
	}
	if u.AutoQAEnabled != nil && !*u.AutoQAEnabled {
		_ = s.db.Model(site).Update("auto_qa_enabled", false).Error
	}
	if u.HMACSecretEnabled != nil && !*u.HMACSecretEnabled {
		_ = s.db.Model(site).Update("hmac_secret_enabled", false).Error
	}
	return site, nil
}

// IsOriginAllowedAcrossSites 校验 WS 握手 Origin 是否命中任意启用站点的白名单。
func (s *Store) IsOriginAllowedAcrossSites(origin string) bool {
	var sites []model.Site
	if err := s.withSystem(s.db).db.Select("id, allowed_origins").Where("status = 1").Limit(adminListLimit).Find(&sites).Error; err != nil {
		return false
	}
	for _, st := range sites {
		if OriginAllowed(st.AllowedOrigins, origin) {
			return true
		}
	}
	return false
}

func (s *Store) ListQuickReplies(tenantID uint64) ([]model.QuickReply, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	var list []model.QuickReply
	err := s.db.Where("tenant_id = ?", tenantID).Order("sort ASC, id ASC").Limit(adminListLimit).Find(&list).Error
	return list, err
}

// ListQuickRepliesForAgent 返回租户共享（team）及当前坐席个人（personal）话术。
func (s *Store) ListQuickRepliesForAgent(tenantID, agentUserID uint64) ([]model.QuickReply, error) {
	s = s.withTenant(s.db, tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	var list []model.QuickReply
	q := s.db.Where("tenant_id = ?", tenantID)
	if agentUserID > 0 {
		q = q.Where("(scope = '' OR scope = 'team' OR (scope = 'personal' AND created_by = ?))", agentUserID)
	}
	err := q.Order("sort ASC, id ASC").Limit(adminListLimit).Find(&list).Error
	return list, err
}

func (s *Store) CreateQuickReply(ctx context.Context, tenantID, createdBy uint64, title, content string) (*model.QuickReply, error) {
	return s.CreateQuickReplyWithMeta(ctx, tenantID, createdBy, title, content, "", "team")
}

func (s *Store) CreateQuickReplyWithMeta(ctx context.Context, tenantID, createdBy uint64, title, content, category, scope string) (*model.QuickReply, error) {
	s = s.withTenant(s.db.WithContext(ctx), tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	title = strings.TrimSpace(title)
	content = strings.TrimSpace(content)
	category = strings.TrimSpace(category)
	if len([]rune(category)) > 64 {
		category = string([]rune(category)[:64])
	}
	scope = normalizeQuickReplyScope(scope)
	if title == "" || content == "" {
		return nil, errors.New("title and content are required")
	}
	qr := model.QuickReply{
		TenantID:  tenantID,
		Title:     title,
		Content:   content,
		Category:  category,
		Scope:     scope,
		CreatedBy: createdBy,
	}
	if err := s.db.Create(&qr).Error; err != nil {
		return nil, err
	}
	return &qr, nil
}

func (s *Store) UpdateQuickReply(ctx context.Context, id, tenantID uint64, title, content *string, sort *int) (*model.QuickReply, error) {
	return s.UpdateQuickReplyWithMeta(ctx, id, tenantID, title, content, sort, nil, nil)
}

func (s *Store) UpdateQuickReplyWithMeta(ctx context.Context, id, tenantID uint64, title, content *string, sort *int, category, scope *string) (*model.QuickReply, error) {
	s = s.withTenant(s.db.WithContext(ctx), tenantID)
	if s.db.Error != nil {
		return nil, s.db.Error
	}
	var qr model.QuickReply
	if err := s.db.Where("id = ? AND tenant_id = ?", id, tenantID).First(&qr).Error; err != nil {
		return nil, err
	}
	if title != nil {
		if strings.TrimSpace(*title) == "" {
			return nil, errors.New("title is required")
		}
		qr.Title = strings.TrimSpace(*title)
	}
	if content != nil {
		if strings.TrimSpace(*content) == "" {
			return nil, errors.New("content is required")
		}
		qr.Content = strings.TrimSpace(*content)
	}
	if sort != nil {
		qr.Sort = *sort
	}
	if category != nil {
		c := strings.TrimSpace(*category)
		if len([]rune(c)) > 64 {
			c = string([]rune(c)[:64])
		}
		qr.Category = c
	}
	if scope != nil {
		qr.Scope = normalizeQuickReplyScope(*scope)
	}
	if err := s.db.Save(&qr).Error; err != nil {
		return nil, err
	}
	return &qr, nil
}

func normalizeQuickReplyScope(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "personal":
		return "personal"
	default:
		return "team"
	}
}

func (s *Store) DeleteQuickReply(ctx context.Context, id, tenantID uint64) error {
	s = s.withTenant(s.db.WithContext(ctx), tenantID)
	if s.db.Error != nil {
		return s.db.Error
	}
	res := s.db.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&model.QuickReply{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
