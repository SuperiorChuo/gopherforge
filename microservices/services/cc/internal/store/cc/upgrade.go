package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ---------- 话后小结（Call Wrap-Up） ----------

type CallWrapUpInput struct {
	Disposition string
	WrapUpNote  string
	Tags        []string
	CallbackAt  *time.Time
	OperatorID  uint64
}

func (s *Store) SaveCallWrapUp(ctx context.Context, tenantID uint64, callID string, in CallWrapUpInput) (*Call, error) {
	var call Call
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Where("tenant_id = ? AND call_id = ?", tenantID, callID).First(&call).Error; err != nil {
		return nil, err
	}
	cleanTags := make([]string, 0, len(in.Tags))
	seen := make(map[string]struct{}, len(in.Tags))
	for _, raw := range in.Tags {
		t := strings.TrimSpace(raw)
		if t == "" || len(cleanTags) >= 12 {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		cleanTags = append(cleanTags, TruncateRunes(t, 32))
	}
	tagsBytes, _ := json.Marshal(cleanTags)
	now := time.Now()
	updates := map[string]any{
		"disposition":  strings.TrimSpace(in.Disposition),
		"wrap_up_note": TruncateRunes(strings.TrimSpace(in.WrapUpNote), 2000),
		"tags_json":    string(tagsBytes),
		"callback_at":  in.CallbackAt,
		"wrap_up_by":   in.OperatorID,
		"wrap_up_at":   now,
		"updated_at":   now,
	}
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&Call{}).Where("id = ?", call.ID).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).First(&call, call.ID).Error; err != nil {
		return nil, err
	}
	return &call, nil
}

// ---------- 质检人工复核打分卡 & 坐席申诉 ----------

type QcReviewInput struct {
	ManualScore   *int
	ScorecardJSON string
	ReviewComment string
	ReviewStatus  string // confirmed | adjusted
	ReviewerID    uint64
}

func (s *Store) ReviewQcResult(ctx context.Context, tenantID uint64, callID string, in QcReviewInput) (*CCQcResult, error) {
	var res CCQcResult
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Where("tenant_id = ? AND call_id = ?", tenantID, callID).First(&res).Error; err != nil {
		return nil, err
	}
	sc := strings.TrimSpace(in.ScorecardJSON)
	if sc == "" {
		sc = "{}"
	}
	status := strings.TrimSpace(in.ReviewStatus)
	if status != "confirmed" && status != "adjusted" {
		if in.ManualScore != nil && *in.ManualScore != res.Score {
			status = "adjusted"
		} else {
			status = "confirmed"
		}
	}
	now := time.Now()
	updates := map[string]any{
		"review_status":  status,
		"scorecard_json": sc,
		"review_comment": TruncateRunes(strings.TrimSpace(in.ReviewComment), 2000),
		"reviewed_by":    in.ReviewerID,
		"reviewed_at":    now,
	}
	if in.ManualScore != nil {
		score := *in.ManualScore
		if score < 0 {
			score = 0
		}
		if score > 100 {
			score = 100
		}
		updates["manual_score"] = score
		updates["score"] = score
	}
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&CCQcResult{}).Where("id = ?", res.ID).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).First(&res, res.ID).Error; err != nil {
		return nil, err
	}
	return &res, nil
}

func (s *Store) AppealQcResult(ctx context.Context, tenantID uint64, callID string, userID uint64, reason string) (*CCQcResult, error) {
	var res CCQcResult
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Where("tenant_id = ? AND call_id = ?", tenantID, callID).First(&res).Error; err != nil {
		return nil, err
	}
	now := time.Now()
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&CCQcResult{}).Where("id = ?", res.ID).Updates(map[string]any{
		"review_status": "appealed",
		"appeal_reason": TruncateRunes(strings.TrimSpace(reason), 1000),
		"appealed_by":   userID,
		"appealed_at":   now,
	}).Error; err != nil {
		return nil, err
	}
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).First(&res, res.ID).Error; err != nil {
		return nil, err
	}
	return &res, nil
}

// ---------- 外呼任务批次与名单拨号池 ----------

type CCCampaign struct {
	ID                 uint64    `gorm:"primaryKey" json:"id"`
	TenantID           uint64    `gorm:"not null;default:1;index" json:"tenant_id"`
	Name               string    `gorm:"size:128;not null" json:"name"`
	Description        string    `gorm:"size:255;not null;default:''" json:"description"`
	Script             string    `gorm:"type:text;not null;default:''" json:"script"`
	CallerExt          string    `gorm:"size:32;not null;default:''" json:"caller_ext"`
	Status             string    `gorm:"size:16;not null;default:'draft'" json:"status"` // draft | running | paused | completed
	TotalLeads         int       `gorm:"not null;default:0" json:"total_leads"`
	DialedCount        int       `gorm:"not null;default:0" json:"dialed_count"`
	ConnectedCount     int       `gorm:"not null;default:0" json:"connected_count"`
	DialMode           string    `gorm:"size:24;not null;default:'preview'" json:"dial_mode"` // preview | progressive | predictive
	ACDQueueID         uint64    `gorm:"column:acd_queue_id;not null;default:0" json:"acd_queue_id"`
	MaxConcurrency     int       `gorm:"not null;default:10" json:"max_concurrency"`
	PacingRatio        float64   `gorm:"not null;default:1.5" json:"pacing_ratio"`
	TargetAbandonRate  float64   `gorm:"not null;default:3.0" json:"target_abandon_rate"`
	EnableAMD          bool      `gorm:"column:enable_amd;not null;default:false" json:"enable_amd"`
	CallWindowStart    string    `gorm:"size:8;not null;default:''" json:"call_window_start"`
	CallWindowEnd      string    `gorm:"size:8;not null;default:''" json:"call_window_end"`
	MaxAttemptsPerLead int       `gorm:"not null;default:3" json:"max_attempts_per_lead"`
	RetryIntervalMin   int       `gorm:"not null;default:30" json:"retry_interval_min"`
	DialerRunning      bool      `gorm:"not null;default:false" json:"dialer_running"`
	CreatedBy          uint64    `gorm:"not null;default:0" json:"created_by"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func (CCCampaign) TableName() string { return "cc_campaigns" }

type CCCampaignLead struct {
	ID             uint64     `gorm:"primaryKey" json:"id"`
	TenantID       uint64     `gorm:"not null;default:1;index" json:"tenant_id"`
	CampaignID     uint64     `gorm:"not null;uniqueIndex:ux_cc_campaign_leads_camp_phone;index" json:"campaign_id"`
	Phone          string     `gorm:"size:64;not null;uniqueIndex:ux_cc_campaign_leads_camp_phone" json:"phone"`
	CustomerName   string     `gorm:"size:128;not null;default:''" json:"customer_name"`
	ExtraNote      string     `gorm:"size:255;not null;default:''" json:"extra_note"`
	Status         string     `gorm:"size:16;not null;default:'pending';index" json:"status"` // pending | dialing | connected | no_answer | busy | failed | skipped
	Disposition    string     `gorm:"size:32;not null;default:''" json:"disposition"`
	Attempts       int        `gorm:"not null;default:0" json:"attempts"`
	AssignedExt    string     `gorm:"size:32;not null;default:''" json:"assigned_ext"`
	AssignedUserID uint64     `gorm:"not null;default:0" json:"assigned_user_id"`
	LastCallID     string     `gorm:"size:64;not null;default:''" json:"last_call_id"`
	LastDialedAt   *time.Time `json:"last_dialed_at,omitempty"`
	Remark         string     `gorm:"type:text;not null;default:''" json:"remark"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (CCCampaignLead) TableName() string { return "cc_campaign_leads" }

var (
	ErrNoPendingLeads    = errors.New("该外呼批次暂无待呼号码")
	ErrCampaignNotActive = errors.New("请先启动该外呼批次后再领号外呼")
)

func (s *Store) ListCampaigns(ctx context.Context, tenantID uint64, status string, page, pageSize int) ([]CCCampaign, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	q := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&CCCampaign{}).Where("tenant_id = ?", tenantID)
	if st := strings.TrimSpace(status); st != "" {
		q = q.Where("status = ?", st)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []CCCampaign
	err := q.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error
	return list, total, err
}

func (s *Store) GetCampaign(ctx context.Context, tenantID, id uint64) (*CCCampaign, error) {
	var c CCCampaign
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Where("tenant_id = ? AND id = ?", tenantID, id).First(&c).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

// GetCampaignWorker loads a campaign by tenant and ID under dbscope.Worker for background dialer callbacks.
func (s *Store) GetCampaignWorker(ctx context.Context, tenantID, id uint64) (*CCCampaign, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var c CCCampaign
	if err := dbscope.Worker(s.db.WithContext(ctx)).Where("tenant_id = ? AND id = ?", tenantID, id).First(&c).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) CreateCampaign(ctx context.Context, c *CCCampaign) error {
	if c == nil || c.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	if c.Status == "" {
		c.Status = "draft"
	}
	if strings.TrimSpace(c.DialMode) == "" {
		c.DialMode = "preview"
	}
	if c.MaxConcurrency <= 0 {
		c.MaxConcurrency = 10
	}
	if c.PacingRatio <= 0 {
		c.PacingRatio = 1.5
	}
	if c.TargetAbandonRate <= 0 {
		c.TargetAbandonRate = 3.0
	}
	if c.MaxAttemptsPerLead <= 0 {
		c.MaxAttemptsPerLead = 3
	}
	if c.RetryIntervalMin <= 0 {
		c.RetryIntervalMin = 30
	}
	return dbscope.Tenant(s.db.WithContext(ctx), c.TenantID).Create(c).Error
}

// SetCampaignDialerRunning starts or pauses automatic outbound dialing for a campaign.
func (s *Store) SetCampaignDialerRunning(ctx context.Context, tenantID, id uint64, running bool) (*CCCampaign, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	camp, err := s.GetCampaign(ctx, tenantID, id)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{
		"dialer_running": running,
		"updated_at":     time.Now(),
	}
	if running && (camp.Status == "draft" || camp.Status == "paused") {
		updates["status"] = "running"
	}
	if !running && camp.Status == "running" {
		updates["status"] = "paused"
	}
	return s.UpdateCampaign(ctx, tenantID, id, updates)
}

// ListRunningDialerCampaigns lists all campaigns with dialer_running=true across tenants for the background worker.
func (s *Store) ListRunningDialerCampaigns(ctx context.Context) ([]CCCampaign, error) {
	return fullread.All[CCCampaign](dbscope.Worker(s.db.WithContext(ctx)).
		Where("dialer_running = ? AND status = ?", true, "running").
		Order("tenant_id ASC, id ASC"))
}

// ListTenantActiveDialerCampaigns lists running/dialer-active campaigns for a tenant (for wallboard telemetry).
func (s *Store) ListTenantActiveDialerCampaigns(ctx context.Context, tenantID uint64) ([]CCCampaign, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	return fullread.All[CCCampaign](dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND (dialer_running = ? OR (status = ? AND dial_mode <> ?))", tenantID, true, "running", "preview").
		Order("id DESC"))
}

// ClaimNextDialerLead atomically claims the next eligible lead for progressive/predictive auto-dialing,
// respecting max_attempts_per_lead and retry_interval_min.
func (s *Store) ClaimNextDialerLead(ctx context.Context, tenantID, campaignID uint64, maxAttempts, retryIntervalMin int, now time.Time) (*CCCampaignLead, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if now.IsZero() {
		now = time.Now()
	}
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	if retryIntervalMin < 0 {
		retryIntervalMin = 0
	}
	retryCutoff := now.Add(-time.Duration(retryIntervalMin) * time.Minute)
	var claimed CCCampaignLead
	err := dbscope.Worker(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		q := tx.Where("tenant_id = ? AND campaign_id = ? AND status = ? AND attempts < ?",
			tenantID, campaignID, "pending", maxAttempts).
			Where("(attempts = 0 OR last_dialed_at IS NULL OR last_dialed_at <= ?)", retryCutoff).
			Order("id ASC").Limit(1)
		if tx.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
		}
		var rows []CCCampaignLead
		if err := q.Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return ErrNoPendingLeads
		}
		lead := rows[0]
		res := tx.Model(&CCCampaignLead{}).
			Where("id = ? AND status = ?", lead.ID, "pending").
			Updates(map[string]any{
				"status":         "dialing",
				"attempts":       gorm.Expr("attempts + 1"),
				"last_dialed_at": now,
				"updated_at":     now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNoPendingLeads
		}
		return tx.First(&claimed, lead.ID).Error
	})
	if err != nil {
		return nil, err
	}
	return &claimed, nil
}

// UpdateDialerLeadCallID stores the originated call UUID on a dialing lead.
func (s *Store) UpdateDialerLeadCallID(ctx context.Context, tenantID, leadID uint64, callID string) error {
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	return dbscope.Worker(s.db.WithContext(ctx)).
		Model(&CCCampaignLead{}).
		Where("tenant_id = ? AND id = ?", tenantID, leadID).
		Updates(map[string]any{
			"last_call_id": TruncateRunes(strings.TrimSpace(callID), 64),
			"updated_at":   time.Now(),
		}).Error
}

// CompleteOrRetryDialerLead records a dialer call outcome on a lead; retryable outcomes
// (no_answer/busy/failed) below maxAttempts return the lead to pending for later retry.
func (s *Store) CompleteOrRetryDialerLead(ctx context.Context, tenantID, campaignID, leadID uint64, outcomeStatus, disposition, callID string, maxAttempts int, now time.Time) (*CCCampaignLead, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if now.IsZero() {
		now = time.Now()
	}
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	var lead CCCampaignLead
	err := dbscope.Worker(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND campaign_id = ? AND id = ?", tenantID, campaignID, leadID).First(&lead).Error; err != nil {
			return err
		}
		nextStatus := outcomeStatus
		switch outcomeStatus {
		case "no_answer", "busy", "failed":
			if lead.Attempts < maxAttempts {
				nextStatus = "pending"
			}
		}
		updates := map[string]any{
			"status":         nextStatus,
			"disposition":    TruncateRunes(strings.TrimSpace(disposition), 32),
			"last_dialed_at": now,
			"updated_at":     now,
		}
		if cid := strings.TrimSpace(callID); cid != "" {
			updates["last_call_id"] = TruncateRunes(cid, 64)
		}
		if err := tx.Model(&CCCampaignLead{}).Where("id = ?", lead.ID).Updates(updates).Error; err != nil {
			return err
		}
		if err := tx.First(&lead, lead.ID).Error; err != nil {
			return err
		}
		return s.recalcCampaignCountersTx(tx, tenantID, campaignID)
	})
	if err != nil {
		return nil, err
	}
	return &lead, nil
}

// CampaignLeadProgress returns pending and completed lead counts via SQL GROUP BY.
func (s *Store) CampaignLeadProgress(ctx context.Context, tenantID, campaignID uint64) (pending int, completed int, err error) {
	if tenantID == 0 {
		return 0, 0, dbscope.ErrTenantRequired
	}
	type row struct {
		Status string
		Cnt    int64
	}
	var rows []row
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Table("cc_campaign_leads").
		Select("status, COUNT(*) AS cnt").
		Where("tenant_id = ? AND campaign_id = ?", tenantID, campaignID).
		Group("status").
		Limit(20).
		Scan(&rows).Error; err != nil {
		return 0, 0, err
	}
	for _, r := range rows {
		switch r.Status {
		case "pending":
			pending += int(r.Cnt)
		case "dialing":
			// in-flight, counted separately in active_dials
		default:
			completed += int(r.Cnt)
		}
	}
	return pending, completed, nil
}

func (s *Store) UpdateCampaign(ctx context.Context, tenantID, id uint64, updates map[string]any) (*CCCampaign, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	updates["updated_at"] = time.Now()
	res := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&CCCampaign{}).Where("tenant_id = ? AND id = ?", tenantID, id).Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return s.GetCampaign(ctx, tenantID, id)
}

func (s *Store) DeleteCampaign(ctx context.Context, tenantID, id uint64) error {
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	return dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND campaign_id = ?", tenantID, id).Delete(&CCCampaignLead{}).Error; err != nil {
			return err
		}
		res := tx.Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&CCCampaign{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

func (s *Store) ListCampaignLeads(ctx context.Context, tenantID, campaignID uint64, status string, page, pageSize int) ([]CCCampaignLead, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	q := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&CCCampaignLead{}).
		Where("tenant_id = ? AND campaign_id = ?", tenantID, campaignID)
	if st := strings.TrimSpace(status); st != "" {
		q = q.Where("status = ?", st)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []CCCampaignLead
	err := q.Order("id ASC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&list).Error
	return list, total, err
}

type ImportLeadItem struct {
	Phone        string `json:"phone"`
	CustomerName string `json:"customer_name"`
	ExtraNote    string `json:"extra_note"`
}

// ImportCampaignLeads 批量导入外呼名单（同批次内按 phone 自动去重），并刷新批次 total_leads。
func (s *Store) ImportCampaignLeads(ctx context.Context, tenantID, campaignID uint64, items []ImportLeadItem) (inserted int, skipped int, err error) {
	if tenantID == 0 {
		return 0, 0, dbscope.ErrTenantRequired
	}
	if _, err = s.GetCampaign(ctx, tenantID, campaignID); err != nil {
		return 0, 0, err
	}
	seen := make(map[string]struct{}, len(items))
	err = dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		for _, item := range items {
			phone := strings.TrimSpace(item.Phone)
			if phone == "" {
				skipped++
				continue
			}
			if _, dup := seen[phone]; dup {
				skipped++
				continue
			}
			seen[phone] = struct{}{}
			lead := CCCampaignLead{
				TenantID:     tenantID,
				CampaignID:   campaignID,
				Phone:        TruncateRunes(phone, 64),
				CustomerName: TruncateRunes(strings.TrimSpace(item.CustomerName), 128),
				ExtraNote:    TruncateRunes(strings.TrimSpace(item.ExtraNote), 255),
				Status:       "pending",
			}
			res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&lead)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected > 0 {
				inserted++
			} else {
				skipped++
			}
		}
		return s.recalcCampaignCountersTx(tx, tenantID, campaignID)
	})
	return inserted, skipped, err
}

// ClaimNextCampaignLead 原子领取外呼批次下一条 pending 名单（支持 PG SKIP LOCKED + 乐观条件更新）。
func (s *Store) ClaimNextCampaignLead(ctx context.Context, tenantID, campaignID, userID uint64, ext string) (*CCCampaign, *CCCampaignLead, error) {
	if tenantID == 0 {
		return nil, nil, dbscope.ErrTenantRequired
	}
	camp, err := s.GetCampaign(ctx, tenantID, campaignID)
	if err != nil {
		return nil, nil, err
	}
	if camp.Status != "running" {
		return nil, nil, ErrCampaignNotActive
	}
	var claimed CCCampaignLead
	err = dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		q := tx.Where("tenant_id = ? AND campaign_id = ? AND status = ?", tenantID, campaignID, "pending").
			Order("id ASC").Limit(1)
		if tx.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
		}
		var rows []CCCampaignLead
		if err := q.Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return ErrNoPendingLeads
		}
		lead := rows[0]
		now := time.Now()
		res := tx.Model(&CCCampaignLead{}).
			Where("id = ? AND status = ?", lead.ID, "pending").
			Updates(map[string]any{
				"status":           "dialing",
				"attempts":         gorm.Expr("attempts + 1"),
				"assigned_ext":     strings.TrimSpace(ext),
				"assigned_user_id": userID,
				"last_dialed_at":   now,
				"updated_at":       now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNoPendingLeads
		}
		return tx.First(&claimed, lead.ID).Error
	})
	if err != nil {
		return nil, nil, err
	}
	return camp, &claimed, nil
}

type LeadOutcomeInput struct {
	Status      string // connected | no_answer | busy | failed | skipped | pending
	Disposition string
	Remark      string
	CallID      string
}

// RecordCampaignLeadOutcome 回写外呼线索结果并刷新批次进度（无剩余 pending/dialing 时自动完结批次）。
func (s *Store) RecordCampaignLeadOutcome(ctx context.Context, tenantID, campaignID, leadID uint64, in LeadOutcomeInput) (*CCCampaignLead, *CCCampaign, error) {
	if tenantID == 0 {
		return nil, nil, dbscope.ErrTenantRequired
	}
	var lead CCCampaignLead
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND campaign_id = ? AND id = ?", tenantID, campaignID, leadID).First(&lead).Error; err != nil {
			return err
		}
		now := time.Now()
		updates := map[string]any{
			"status":      in.Status,
			"disposition": strings.TrimSpace(in.Disposition),
			"remark":      TruncateRunes(strings.TrimSpace(in.Remark), 1000),
			"updated_at":  now,
		}
		if cid := strings.TrimSpace(in.CallID); cid != "" {
			updates["last_call_id"] = TruncateRunes(cid, 64)
		}
		if err := tx.Model(&CCCampaignLead{}).Where("id = ?", lead.ID).Updates(updates).Error; err != nil {
			return err
		}
		if err := tx.First(&lead, lead.ID).Error; err != nil {
			return err
		}
		return s.recalcCampaignCountersTx(tx, tenantID, campaignID)
	})
	if err != nil {
		return nil, nil, err
	}
	camp, err := s.GetCampaign(ctx, tenantID, campaignID)
	return &lead, camp, err
}

func (s *Store) recalcCampaignCountersTx(tx *gorm.DB, tenantID, campaignID uint64) error {
	var total, dialed, connected, remaining int64
	base := tx.Model(&CCCampaignLead{}).Where("tenant_id = ? AND campaign_id = ?", tenantID, campaignID)
	if err := base.Count(&total).Error; err != nil {
		return err
	}
	_ = tx.Model(&CCCampaignLead{}).
		Where("tenant_id = ? AND campaign_id = ? AND status NOT IN ?", tenantID, campaignID, []string{"pending", "dialing"}).
		Count(&dialed).Error
	_ = tx.Model(&CCCampaignLead{}).
		Where("tenant_id = ? AND campaign_id = ? AND status = ?", tenantID, campaignID, "connected").
		Count(&connected).Error
	_ = tx.Model(&CCCampaignLead{}).
		Where("tenant_id = ? AND campaign_id = ? AND status IN ?", tenantID, campaignID, []string{"pending", "dialing"}).
		Count(&remaining).Error

	updates := map[string]any{
		"total_leads":     int(total),
		"dialed_count":    int(dialed),
		"connected_count": int(connected),
		"updated_at":      time.Now(),
	}
	if total > 0 && remaining == 0 {
		var camp CCCampaign
		if err := tx.Select("status").Where("id = ?", campaignID).First(&camp).Error; err == nil && camp.Status == "running" {
			updates["status"] = "completed"
			updates["dialer_running"] = false
		}
	}
	return tx.Model(&CCCampaign{}).Where("tenant_id = ? AND id = ?", tenantID, campaignID).Updates(updates).Error
}

// ---------- 坐席状态时长流水（签入/示忙/签出） ----------

type CCAgentStatusLog struct {
	ID          uint64     `gorm:"primaryKey" json:"id"`
	TenantID    uint64     `gorm:"not null;default:1;index" json:"tenant_id"`
	AgentExt    string     `gorm:"size:32;not null;index" json:"agent_ext"`
	UserID      uint64     `gorm:"not null;default:0" json:"user_id"`
	Status      string     `gorm:"size:24;not null" json:"status"` // available | on-break | logged-out
	StartedAt   time.Time  `gorm:"not null;index" json:"started_at"`
	EndedAt     *time.Time `json:"ended_at,omitempty"`
	DurationSec int        `gorm:"not null;default:0" json:"duration_sec"`
	CreatedAt   time.Time  `json:"created_at"`
}

func (CCAgentStatusLog) TableName() string { return "cc_agent_status_logs" }

// RecordAgentStatus 关闭该分机上一条未封口的状态记录，并开启新状态时段。
func (s *Store) RecordAgentStatus(ctx context.Context, tenantID uint64, ext string, userID uint64, status string) (*CCAgentStatusLog, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	ext = strings.TrimSpace(ext)
	status = strings.ToLower(strings.TrimSpace(status))
	if ext == "" || status == "" {
		return nil, errors.New("ext and status required")
	}
	now := time.Now()
	var created CCAgentStatusLog
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		var prev CCAgentStatusLog
		err := tx.Where("tenant_id = ? AND agent_ext = ? AND ended_at IS NULL", tenantID, ext).
			Order("id DESC").First(&prev).Error
		if err == nil {
			dur := int(now.Sub(prev.StartedAt).Seconds())
			if dur < 0 {
				dur = 0
			}
			if err := tx.Model(&CCAgentStatusLog{}).Where("id = ?", prev.ID).Updates(map[string]any{
				"ended_at":     now,
				"duration_sec": dur,
			}).Error; err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		created = CCAgentStatusLog{
			TenantID:  tenantID,
			AgentExt:  ext,
			UserID:    userID,
			Status:    status,
			StartedAt: now,
		}
		return tx.Create(&created).Error
	})
	return &created, err
}
