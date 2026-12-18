package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"gorm.io/gorm"
)

// DefaultVoicebotHandoffKeywords combines Chinese and English default escalation phrases.
const DefaultVoicebotHandoffKeywords = "转人工,人工客服,人工,agent,human,operator,representative"

// Voicebot configures one tenant-scoped AI Voicebot profile.
type Voicebot struct {
	ID               uint64    `gorm:"primaryKey" json:"id"`
	TenantID         uint64    `gorm:"not null;default:1;uniqueIndex:ux_cc_voicebots_tenant_code;index" json:"tenant_id"`
	Code             string    `gorm:"size:64;not null;uniqueIndex:ux_cc_voicebots_tenant_code" json:"code"`
	Name             string    `gorm:"size:128;not null" json:"name"`
	AgentID          uint64    `gorm:"not null;default:0" json:"agent_id"`
	ModelID          uint64    `gorm:"not null;default:0" json:"model_id"`
	CollectionID     uint64    `gorm:"not null;default:0" json:"collection_id"`
	SystemPrompt     string    `gorm:"type:text;not null;default:''" json:"system_prompt"`
	Greeting         string    `gorm:"type:text;not null;default:''" json:"greeting"`
	VoiceName        string    `gorm:"size:64;not null;default:''" json:"voice_name"`
	TTSModel         string    `gorm:"column:tts_model;size:64;not null;default:''" json:"tts_model"`
	ASRProvider      string    `gorm:"column:asr_provider;size:32;not null;default:'chunked_http'" json:"asr_provider"`
	EnableTools      bool      `gorm:"not null;default:true" json:"enable_tools"`
	MaxTurns         int       `gorm:"not null;default:12" json:"max_turns"`
	SilenceTimeoutMS int       `gorm:"column:silence_timeout_ms;not null;default:1200" json:"silence_timeout_ms"`
	BargeInEnabled   bool      `gorm:"not null;default:true" json:"barge_in_enabled"`
	HandoffQueueID   uint64    `gorm:"not null;default:0" json:"handoff_queue_id"`
	HandoffKeywords  string    `gorm:"type:text;not null;default:'human,agent,operator,representative'" json:"handoff_keywords"`
	AutoCreateTicket bool      `gorm:"not null;default:true" json:"auto_create_ticket"`
	Enabled          bool      `gorm:"not null;default:true" json:"enabled"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (Voicebot) TableName() string { return "cc_voicebots" }

// VoicebotToolCall records one Agent Kernel tool invocation during a voicebot session.
type VoicebotToolCall struct {
	Name       string `json:"name"`
	Arguments  string `json:"arguments,omitempty"`
	Result     string `json:"result,omitempty"`
	Status     string `json:"status,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

// VoicebotTurn records one customer or assistant utterance during a voicebot session.
type VoicebotTurn struct {
	Role      string `json:"role"`
	Text      string `json:"text"`
	Timestamp string `json:"timestamp,omitempty"`
	BargeIn   bool   `json:"barge_in,omitempty"`
}

// VoicebotSession persists one call's AI voicebot runtime transcript, tool calls, and handoff outcome.
type VoicebotSession struct {
	ID             uint64             `gorm:"primaryKey" json:"id"`
	TenantID       uint64             `gorm:"not null;default:1;index" json:"tenant_id"`
	CallID         string             `gorm:"size:128;not null;index" json:"call_id"`
	BotID          uint64             `gorm:"not null;index" json:"bot_id"`
	BotName        string             `gorm:"size:128;not null;default:''" json:"bot_name"`
	AgentID        uint64             `gorm:"not null;default:0" json:"agent_id"`
	CallerNumber   string             `gorm:"size:64;not null;default:''" json:"caller_number"`
	Status         string             `gorm:"size:32;not null;default:'active';index" json:"status"` // active | completed | handed_off | failed
	TurnCount      int                `gorm:"not null;default:0" json:"turn_count"`
	BargeInCount   int                `gorm:"not null;default:0" json:"barge_in_count"`
	ToolCallsJSON  string             `gorm:"column:tool_calls_json;type:text;not null;default:'[]'" json:"-"`
	TurnsJSON      string             `gorm:"column:turns_json;type:text;not null;default:'[]'" json:"-"`
	ToolCalls      []VoicebotToolCall `gorm:"-" json:"tool_calls"`
	Turns          []VoicebotTurn     `gorm:"-" json:"turns"`
	Summary        string             `gorm:"type:text;not null;default:''" json:"summary"`
	HandoffReason  string             `gorm:"size:128;not null;default:''" json:"handoff_reason"`
	HandoffQueueID uint64             `gorm:"not null;default:0" json:"handoff_queue_id"`
	TicketID       uint64             `gorm:"not null;default:0" json:"ticket_id"`
	StartedAt      time.Time          `gorm:"not null" json:"started_at"`
	EndedAt        *time.Time         `json:"ended_at,omitempty"`
	CreatedAt      time.Time          `json:"created_at"`
	UpdatedAt      time.Time          `json:"updated_at"`
}

func (VoicebotSession) TableName() string { return "cc_voicebot_sessions" }

// SyncJSON marshals non-nil ToolCalls/Turns slices into their persisted JSON text columns.
func (s *VoicebotSession) SyncJSON() {
	if s == nil {
		return
	}
	if s.ToolCalls != nil {
		if raw, err := json.Marshal(s.ToolCalls); err == nil {
			s.ToolCallsJSON = string(raw)
		}
	} else if strings.TrimSpace(s.ToolCallsJSON) == "" {
		s.ToolCallsJSON = "[]"
	}
	if s.Turns != nil {
		if raw, err := json.Marshal(s.Turns); err == nil {
			s.TurnsJSON = string(raw)
		}
	} else if strings.TrimSpace(s.TurnsJSON) == "" {
		s.TurnsJSON = "[]"
	}
}

// Hydrate populates non-nil ToolCalls and Turns slices from persisted JSON text columns.
func (s *VoicebotSession) Hydrate() {
	if s == nil {
		return
	}
	var tc []VoicebotToolCall
	if raw := strings.TrimSpace(s.ToolCallsJSON); raw != "" {
		_ = json.Unmarshal([]byte(raw), &tc)
	}
	if tc == nil {
		tc = []VoicebotToolCall{}
	}
	s.ToolCalls = tc

	var turns []VoicebotTurn
	if raw := strings.TrimSpace(s.TurnsJSON); raw != "" {
		_ = json.Unmarshal([]byte(raw), &turns)
	}
	if turns == nil {
		turns = []VoicebotTurn{}
	}
	s.Turns = turns
}

// BeforeSave ensures persisted JSON columns are valid JSON arrays.
func (s *VoicebotSession) BeforeSave(_ *gorm.DB) error {
	s.SyncJSON()
	return nil
}

// AfterFind hydrates ToolCalls and Turns slices automatically on GORM reads.
func (s *VoicebotSession) AfterFind(_ *gorm.DB) error {
	s.Hydrate()
	return nil
}

// NormalizeVoicebotASRProvider validates and normalizes the voicebot streaming ASR provider.
func NormalizeVoicebotASRProvider(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "chunked_http":
		return "chunked_http", true
	case "funasr", "openai_realtime":
		return strings.ToLower(strings.TrimSpace(raw)), true
	default:
		return "", false
	}
}

// ---------- Voicebot CRUD ----------

func (s *Store) ListVoicebots(ctx context.Context, tenantID uint64) ([]Voicebot, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	items, err := fullread.All[Voicebot](dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ?", tenantID).
		Order("id DESC"))
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []Voicebot{}
	}
	return items, nil
}

func (s *Store) GetVoicebot(ctx context.Context, tenantID, id uint64) (*Voicebot, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var bot Voicebot
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		First(&bot).Error; err != nil {
		return nil, err
	}
	return &bot, nil
}

func (s *Store) GetVoicebotByCode(ctx context.Context, tenantID uint64, code string) (*Voicebot, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var bot Voicebot
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND code = ?", tenantID, strings.TrimSpace(code)).
		First(&bot).Error; err != nil {
		return nil, err
	}
	return &bot, nil
}

func (s *Store) CreateVoicebot(ctx context.Context, bot *Voicebot) error {
	if bot == nil || bot.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	bot.Name = TruncateRunes(strings.TrimSpace(bot.Name), 128)
	bot.Code = TruncateRunes(strings.TrimSpace(bot.Code), 64)
	if bot.Code == "" {
		bot.Code = DeriveCode(bot.Name, "voicebot")
	}
	if asr, ok := NormalizeVoicebotASRProvider(bot.ASRProvider); ok {
		bot.ASRProvider = asr
	} else {
		bot.ASRProvider = "chunked_http"
	}
	bot.VoiceName = TruncateRunes(strings.TrimSpace(bot.VoiceName), 64)
	bot.TTSModel = TruncateRunes(strings.TrimSpace(bot.TTSModel), 64)
	if bot.MaxTurns <= 0 {
		bot.MaxTurns = 12
	}
	if bot.MaxTurns > 100 {
		bot.MaxTurns = 100
	}
	if bot.SilenceTimeoutMS <= 0 {
		bot.SilenceTimeoutMS = 1200
	}
	if bot.SilenceTimeoutMS < 200 {
		bot.SilenceTimeoutMS = 200
	}
	if bot.SilenceTimeoutMS > 15000 {
		bot.SilenceTimeoutMS = 15000
	}
	if strings.TrimSpace(bot.HandoffKeywords) == "" {
		bot.HandoffKeywords = DefaultVoicebotHandoffKeywords
	}
	return dbscope.Tenant(s.db.WithContext(ctx), bot.TenantID).Create(bot).Error
}

func (s *Store) UpdateVoicebot(ctx context.Context, tenantID, id uint64, updates map[string]any) (*Voicebot, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if len(updates) == 0 {
		return s.GetVoicebot(ctx, tenantID, id)
	}
	updates["updated_at"] = time.Now()
	db := dbscope.Tenant(s.db.WithContext(ctx), tenantID)
	res := db.Model(&Voicebot{}).Where("tenant_id = ? AND id = ?", tenantID, id).Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var out Voicebot
	if err := db.Where("tenant_id = ? AND id = ?", tenantID, id).First(&out).Error; err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Store) DeleteVoicebot(ctx context.Context, tenantID, id uint64) error {
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	res := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Delete(&Voicebot{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ---------- Voicebot Sessions CRUD ----------

// ListVoicebotSessionsQuery filters paginated voicebot sessions for one tenant.
type ListVoicebotSessionsQuery struct {
	TenantID uint64
	BotID    uint64
	Status   string
	CallID   string
	Page     int
	PageSize int
}

func (s *Store) CreateVoicebotSession(ctx context.Context, sess *VoicebotSession) error {
	if sess == nil || sess.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	sess.CallID = TruncateRunes(strings.TrimSpace(sess.CallID), 128)
	sess.BotName = TruncateRunes(strings.TrimSpace(sess.BotName), 128)
	sess.CallerNumber = TruncateRunes(strings.TrimSpace(sess.CallerNumber), 64)
	if strings.TrimSpace(sess.Status) == "" {
		sess.Status = "active"
	}
	sess.HandoffReason = TruncateRunes(strings.TrimSpace(sess.HandoffReason), 128)
	if sess.StartedAt.IsZero() {
		sess.StartedAt = time.Now().UTC()
	}
	sess.SyncJSON()
	if err := dbscope.Tenant(s.db.WithContext(ctx), sess.TenantID).Create(sess).Error; err != nil {
		return err
	}
	sess.Hydrate()
	return nil
}

func (s *Store) GetVoicebotSession(ctx context.Context, tenantID, id uint64) (*VoicebotSession, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var sess VoicebotSession
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		First(&sess).Error; err != nil {
		return nil, err
	}
	sess.Hydrate()
	return &sess, nil
}

func (s *Store) GetVoicebotSessionByCallID(ctx context.Context, tenantID uint64, callID string) (*VoicebotSession, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var sess VoicebotSession
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND call_id = ?", tenantID, strings.TrimSpace(callID)).
		Order("id DESC").
		First(&sess).Error; err != nil {
		return nil, err
	}
	sess.Hydrate()
	return &sess, nil
}

func (s *Store) UpdateVoicebotSession(ctx context.Context, tenantID, id uint64, updates map[string]any) (*VoicebotSession, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if len(updates) == 0 {
		return s.GetVoicebotSession(ctx, tenantID, id)
	}
	updates["updated_at"] = time.Now().UTC()
	db := dbscope.Tenant(s.db.WithContext(ctx), tenantID)
	res := db.Model(&VoicebotSession{}).Where("tenant_id = ? AND id = ?", tenantID, id).Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var out VoicebotSession
	if err := db.Where("tenant_id = ? AND id = ?", tenantID, id).First(&out).Error; err != nil {
		return nil, err
	}
	out.Hydrate()
	return &out, nil
}

func (s *Store) ListVoicebotSessions(ctx context.Context, q ListVoicebotSessionsQuery) ([]VoicebotSession, int64, error) {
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
		Model(&VoicebotSession{}).
		Where("tenant_id = ?", q.TenantID)
	if q.BotID > 0 {
		db = db.Where("bot_id = ?", q.BotID)
	}
	if status := strings.TrimSpace(q.Status); status != "" {
		db = db.Where("status = ?", status)
	}
	if callID := strings.TrimSpace(q.CallID); callID != "" {
		db = db.Where("call_id = ?", callID)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []VoicebotSession
	err := db.Order("started_at DESC, id DESC").
		Offset((q.Page - 1) * q.PageSize).
		Limit(q.PageSize).
		Find(&items).Error
	if err != nil {
		return nil, 0, err
	}
	if items == nil {
		items = []VoicebotSession{}
	}
	for i := range items {
		items[i].Hydrate()
	}
	return items, total, nil
}
