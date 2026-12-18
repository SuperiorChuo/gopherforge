package store

import (
	"context"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
)

// CCLiveTranscriptSegment stores one finalized real-time ASR utterance for a call.
type CCLiveTranscriptSegment struct {
	ID         uint64    `gorm:"primaryKey" json:"id"`
	TenantID   uint64    `gorm:"column:tenant_id;not null;index:idx_cc_live_transcript_tenant_call_seq,priority:1" json:"tenant_id,omitempty"`
	CallID     string    `gorm:"column:call_id;size:128;not null;index:idx_cc_live_transcript_tenant_call_seq,priority:2" json:"call_id"`
	Seq        int       `gorm:"column:seq;not null;index:idx_cc_live_transcript_tenant_call_seq,priority:3" json:"seq"`
	Speaker    string    `gorm:"column:speaker;size:16;not null;default:'unknown'" json:"speaker"`
	Text       string    `gorm:"column:text;type:text;not null" json:"text"`
	IsFinal    bool      `gorm:"column:is_final;not null;default:true" json:"is_final"`
	Confidence float64   `gorm:"column:confidence;not null;default:0" json:"confidence"`
	StartedMS  int       `gorm:"column:started_ms;not null;default:0" json:"started_ms"`
	EndedMS    int       `gorm:"column:ended_ms;not null;default:0" json:"ended_ms"`
	CreatedAt  time.Time `gorm:"column:created_at;not null" json:"created_at"`
}

func (CCLiveTranscriptSegment) TableName() string { return "cc_live_transcript_segments" }

// CCLiveAlert stores a real-time compliance, sentiment, or AMD alert raised during a call.
type CCLiveAlert struct {
	ID             uint64    `gorm:"primaryKey" json:"id"`
	TenantID       uint64    `gorm:"column:tenant_id;not null;index:idx_cc_live_alerts_tenant_call_created,priority:1" json:"tenant_id,omitempty"`
	CallID         string    `gorm:"column:call_id;size:128;not null;index:idx_cc_live_alerts_tenant_call_created,priority:2" json:"call_id"`
	Kind           string    `gorm:"column:kind;size:32;not null" json:"kind"`
	Severity       string    `gorm:"column:severity;size:16;not null;default:'warn'" json:"severity"`
	RuleName       string    `gorm:"column:rule_name;size:128;not null;default:''" json:"rule_name"`
	MatchedText    string    `gorm:"column:matched_text;type:text;not null;default:''" json:"matched_text"`
	Speaker        string    `gorm:"column:speaker;size:16;not null;default:''" json:"speaker,omitempty"`
	Acknowledged   bool      `gorm:"column:acknowledged;not null;default:false" json:"acknowledged"`
	AcknowledgedBy uint64    `gorm:"column:acknowledged_by;not null;default:0" json:"acknowledged_by,omitempty"`
	CreatedAt      time.Time `gorm:"column:created_at;not null" json:"created_at"`
}

func (CCLiveAlert) TableName() string { return "cc_live_alerts" }

// ListLiveAlertsQuery filters paginated live compliance/sentiment alerts for one tenant.
type ListLiveAlertsQuery struct {
	TenantID     uint64
	CallID       string
	Acknowledged *bool
	Page         int
	PageSize     int
}

// AppendLiveTranscriptSegment persists one real-time transcript segment scoped strictly to tenantID.
func (s *Store) AppendLiveTranscriptSegment(ctx context.Context, seg *CCLiveTranscriptSegment) error {
	if seg == nil || seg.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	seg.CallID = TruncateRunes(strings.TrimSpace(seg.CallID), 128)
	seg.Speaker = normalizeSpeaker(seg.Speaker)
	seg.Text = strings.TrimSpace(seg.Text)
	if seg.CreatedAt.IsZero() {
		seg.CreatedAt = time.Now()
	}
	return dbscope.Tenant(s.db.WithContext(ctx), seg.TenantID).Create(seg).Error
}

// ListLiveTranscriptSegments returns bounded transcript segments for a call ordered by seq ASC.
func (s *Store) ListLiveTranscriptSegments(ctx context.Context, tenantID uint64, callID string, limit int) ([]CCLiveTranscriptSegment, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	var list []CCLiveTranscriptSegment
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND call_id = ?", tenantID, strings.TrimSpace(callID)).
		Order("seq ASC, id ASC").
		Limit(limit).
		Find(&list).Error
	if list == nil {
		list = []CCLiveTranscriptSegment{}
	}
	return list, err
}

// CreateLiveAlert persists one real-time compliance/sentiment/AMD alert scoped strictly to tenantID.
func (s *Store) CreateLiveAlert(ctx context.Context, alert *CCLiveAlert) error {
	if alert == nil || alert.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	alert.CallID = TruncateRunes(strings.TrimSpace(alert.CallID), 128)
	alert.Kind = TruncateRunes(strings.TrimSpace(alert.Kind), 32)
	if alert.Severity = TruncateRunes(strings.TrimSpace(alert.Severity), 16); alert.Severity == "" {
		alert.Severity = "warn"
	}
	alert.RuleName = TruncateRunes(strings.TrimSpace(alert.RuleName), 128)
	alert.MatchedText = TruncateRunes(strings.TrimSpace(alert.MatchedText), 512)
	alert.Speaker = TruncateRunes(strings.TrimSpace(alert.Speaker), 16)
	if alert.CreatedAt.IsZero() {
		alert.CreatedAt = time.Now()
	}
	return dbscope.Tenant(s.db.WithContext(ctx), alert.TenantID).Create(alert).Error
}

// ListLiveAlerts lists paginated alerts for one tenant, newest first.
func (s *Store) ListLiveAlerts(ctx context.Context, q ListLiveAlertsQuery) ([]CCLiveAlert, int64, error) {
	if q.TenantID == 0 {
		return nil, 0, dbscope.ErrTenantRequired
	}
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.PageSize <= 0 || q.PageSize > 200 {
		q.PageSize = 20
	}
	db := dbscope.Tenant(s.db.WithContext(ctx), q.TenantID).
		Model(&CCLiveAlert{}).
		Where("tenant_id = ?", q.TenantID)
	if callID := strings.TrimSpace(q.CallID); callID != "" {
		db = db.Where("call_id = ?", callID)
	}
	if q.Acknowledged != nil {
		db = db.Where("acknowledged = ?", *q.Acknowledged)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []CCLiveAlert
	err := db.Order("created_at DESC, id DESC").
		Offset((q.Page - 1) * q.PageSize).
		Limit(q.PageSize).
		Find(&list).Error
	if list == nil {
		list = []CCLiveAlert{}
	}
	return list, total, err
}

// AckLiveAlert marks an alert as acknowledged within tenantID, returning ErrRecordNotFound across tenants.
func (s *Store) AckLiveAlert(ctx context.Context, tenantID, alertID, actorID uint64) (*CCLiveAlert, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	db := dbscope.Tenant(s.db.WithContext(ctx), tenantID)
	res := db.Model(&CCLiveAlert{}).
		Where("tenant_id = ? AND id = ?", tenantID, alertID).
		Updates(map[string]any{
			"acknowledged":    true,
			"acknowledged_by": actorID,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var alert CCLiveAlert
	if err := db.Where("tenant_id = ? AND id = ?", tenantID, alertID).First(&alert).Error; err != nil {
		return nil, err
	}
	return &alert, nil
}

// UpdateCallAMD records streaming AMD classification and latency on cc_calls within tenantID.
func (s *Store) UpdateCallAMD(ctx context.Context, tenantID uint64, callID, amdResult string, latencyMS int) error {
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	if latencyMS < 0 {
		latencyMS = 0
	}
	return dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Model(&Call{}).
		Where("tenant_id = ? AND call_id = ?", tenantID, strings.TrimSpace(callID)).
		Updates(map[string]any{
			"amd_result":     TruncateRunes(strings.TrimSpace(amdResult), 32),
			"amd_latency_ms": latencyMS,
			"updated_at":     time.Now(),
		}).Error
}

// IncrementCallAIAssistCount atomically increments ai_assist_count on cc_calls within tenantID.
func (s *Store) IncrementCallAIAssistCount(ctx context.Context, tenantID uint64, callID string) error {
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	return dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Model(&Call{}).
		Where("tenant_id = ? AND call_id = ?", tenantID, strings.TrimSpace(callID)).
		Updates(map[string]any{
			"ai_assist_count": gorm.Expr("ai_assist_count + 1"),
			"updated_at":      time.Now(),
		}).Error
}

// IncrementCallLiveAlertCount atomically increments live_alert_count on cc_calls within tenantID.
func (s *Store) IncrementCallLiveAlertCount(ctx context.Context, tenantID uint64, callID string) error {
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	return dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Model(&Call{}).
		Where("tenant_id = ? AND call_id = ?", tenantID, strings.TrimSpace(callID)).
		Updates(map[string]any{
			"live_alert_count": gorm.Expr("live_alert_count + 1"),
			"updated_at":       time.Now(),
		}).Error
}

func normalizeSpeaker(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "customer", "agent":
		return strings.ToLower(strings.TrimSpace(s))
	default:
		return "unknown"
	}
}
