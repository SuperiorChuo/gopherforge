package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ---------- Distributed ACD & Caller-ID Pool Models ----------

// CCACDQueue configures one distributed ACD routing queue scoped to a tenant.
type CCACDQueue struct {
	ID              uint64    `gorm:"primaryKey" json:"id"`
	TenantID        uint64    `gorm:"not null;default:1;uniqueIndex:ux_cc_acd_queues_tenant_code;index" json:"tenant_id"`
	Name            string    `gorm:"size:128;not null" json:"name"`
	Code            string    `gorm:"size:64;not null;uniqueIndex:ux_cc_acd_queues_tenant_code" json:"code"`
	Strategy        string    `gorm:"size:32;not null;default:'longest_idle'" json:"strategy"` // longest_idle | skill_weighted | round_robin | sticky_first
	ServiceLevelSec int       `gorm:"not null;default:20" json:"service_level_sec"`
	MaxWaitSec      int       `gorm:"not null;default:180" json:"max_wait_sec"`
	RingTimeoutSec  int       `gorm:"not null;default:25" json:"ring_timeout_sec"`
	WrapUpSec       int       `gorm:"not null;default:15" json:"wrap_up_sec"`
	StickyAgentDays int       `gorm:"not null;default:7" json:"sticky_agent_days"`
	OverflowAction  string    `gorm:"size:32;not null;default:'voicemail'" json:"overflow_action"` // voicemail | callback | im | queue | hangup
	OverflowTarget  string    `gorm:"size:128;not null;default:''" json:"overflow_target"`
	MOHPrompt       string    `gorm:"column:moh_prompt;size:256;not null;default:'local_stream://moh'" json:"moh_prompt"`
	Enabled         bool      `gorm:"not null;default:true" json:"enabled"`
	Description     string    `gorm:"size:255;not null;default:''" json:"description"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (CCACDQueue) TableName() string { return "cc_acd_queues" }

// CCACDSkill defines a routing skill tag scoped to a tenant.
type CCACDSkill struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	TenantID    uint64    `gorm:"not null;default:1;uniqueIndex:ux_cc_acd_skills_tenant_code;index" json:"tenant_id"`
	Name        string    `gorm:"size:128;not null" json:"name"`
	Code        string    `gorm:"size:64;not null;uniqueIndex:ux_cc_acd_skills_tenant_code" json:"code"`
	Description string    `gorm:"size:255;not null;default:''" json:"description"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (CCACDSkill) TableName() string { return "cc_acd_skills" }

// CCACDAgentSkill binds an agent user to a skill (optionally scoped to a queue) with proficiency & priority.
type CCACDAgentSkill struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	TenantID    uint64    `gorm:"not null;default:1;uniqueIndex:ux_cc_acd_agent_skills_unique;index" json:"tenant_id"`
	UserID      uint64    `gorm:"not null;uniqueIndex:ux_cc_acd_agent_skills_unique" json:"user_id"`
	SkillID     uint64    `gorm:"not null;uniqueIndex:ux_cc_acd_agent_skills_unique" json:"skill_id"`
	Proficiency int       `gorm:"not null;default:5" json:"proficiency"`
	QueueID     uint64    `gorm:"not null;default:0;uniqueIndex:ux_cc_acd_agent_skills_unique" json:"queue_id"`
	Priority    int       `gorm:"not null;default:10" json:"priority"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (CCACDAgentSkill) TableName() string { return "cc_acd_agent_skills" }

// CCACDAgentCapacity holds unified omnichannel (voice + IM) availability and slot state per agent.
type CCACDAgentCapacity struct {
	ID               uint64     `gorm:"primaryKey" json:"id"`
	TenantID         uint64     `gorm:"not null;default:1;uniqueIndex:ux_cc_acd_agent_capacity_tenant_user;index" json:"tenant_id"`
	UserID           uint64     `gorm:"not null;uniqueIndex:ux_cc_acd_agent_capacity_tenant_user" json:"user_id"`
	Extension        string     `gorm:"size:32;not null;default:''" json:"extension"`
	State            string     `gorm:"size:24;not null;default:'offline';index" json:"state"` // ready | busy | wrap_up | break | offline
	MaxVoiceSlots    int        `gorm:"not null;default:1" json:"max_voice_slots"`
	ActiveVoiceSlots int        `gorm:"not null;default:0" json:"active_voice_slots"`
	MaxIMSlots       int        `gorm:"column:max_im_slots;not null;default:3" json:"max_im_slots"`
	ActiveIMSlots    int        `gorm:"column:active_im_slots;not null;default:0" json:"active_im_slots"`
	VoiceBlocksIM    bool       `gorm:"column:voice_blocks_im;not null;default:true" json:"voice_blocks_im"`
	StateChangedAt   time.Time  `gorm:"not null" json:"state_changed_at"`
	LastCallEndedAt  *time.Time `json:"last_call_ended_at,omitempty"`
	WrapUpUntil      *time.Time `json:"wrap_up_until,omitempty"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

func (CCACDAgentCapacity) TableName() string { return "cc_acd_agent_capacity" }

// CCACDQueueEvent logs every answered, abandoned, or overflowed queue disposition for SL/abandon analytics.
type CCACDQueueEvent struct {
	ID             uint64    `gorm:"primaryKey" json:"id"`
	TenantID       uint64    `gorm:"not null;default:1;index" json:"tenant_id"`
	QueueID        uint64    `gorm:"not null;index" json:"queue_id"`
	CallID         string    `gorm:"size:128;not null;index" json:"call_id"`
	CallerNumber   string    `gorm:"size:64;not null;default:'';index" json:"caller_number"`
	AgentUserID    uint64    `gorm:"not null;default:0" json:"agent_user_id"`
	AgentExt       string    `gorm:"size:32;not null;default:''" json:"agent_ext"`
	Outcome        string    `gorm:"size:24;not null" json:"outcome"` // answered | abandoned | overflow
	WaitMS         int       `gorm:"column:wait_ms;not null;default:0" json:"wait_ms"`
	WithinSL       bool      `gorm:"column:within_sl;not null;default:false" json:"within_sl"`
	OverflowAction string    `gorm:"size:32;not null;default:''" json:"overflow_action"`
	CreatedAt      time.Time `gorm:"not null;index" json:"created_at"`
}

func (CCACDQueueEvent) TableName() string { return "cc_acd_queue_events" }

// CCCallerIDPool stores outbound caller-ID numbers with daily limits, cooldowns, and weights.
type CCCallerIDPool struct {
	ID          uint64     `gorm:"primaryKey" json:"id"`
	TenantID    uint64     `gorm:"not null;default:1;uniqueIndex:ux_cc_caller_id_pool_tenant_number;index" json:"tenant_id"`
	Number      string     `gorm:"size:64;not null;uniqueIndex:ux_cc_caller_id_pool_tenant_number" json:"number"`
	Label       string     `gorm:"size:128;not null;default:''" json:"label"`
	GatewayName string     `gorm:"size:128;not null;default:''" json:"gateway_name"`
	DailyLimit  int        `gorm:"not null;default:500" json:"daily_limit"`
	UsedToday   int        `gorm:"not null;default:0" json:"used_today"`
	UsedDate    string     `gorm:"size:10;not null;default:''" json:"used_date"`
	CooldownSec int        `gorm:"not null;default:60" json:"cooldown_sec"`
	Weight      int        `gorm:"not null;default:10" json:"weight"`
	Enabled     bool       `gorm:"not null;default:true" json:"enabled"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func (CCCallerIDPool) TableName() string { return "cc_caller_id_pool" }

// ACDQueueEventAggregate holds SQL GROUP BY telemetry per queue.
type ACDQueueEventAggregate struct {
	QueueID           uint64
	TotalOffered      int64
	AnsweredCount     int64
	AbandonedCount    int64
	OverflowCount     int64
	WithinSLCount     int64
	TotalAnswerWaitMS int64
}

// AgentSkillInput defines one skill assignment item in SetAgentSkills.
type AgentSkillInput struct {
	SkillID     uint64 `json:"skill_id"`
	Proficiency int    `json:"proficiency"`
	QueueID     uint64 `json:"queue_id"`
	Priority    int    `json:"priority"`
}

// AgentCapacityUpdate updates state and/or slot configuration for an agent.
type AgentCapacityUpdate struct {
	State         string
	MaxVoiceSlots *int
	MaxIMSlots    *int
	VoiceBlocksIM *bool
}

var (
	// ErrSlotConflict indicates an omnichannel slot request violates capacity or voice_blocks_im.
	ErrSlotConflict = errors.New("omnichannel slot conflict")
	// ErrSlotCapacityExceeded indicates active slots are already at max capacity.
	ErrSlotCapacityExceeded = fmt.Errorf("%w: slot capacity exceeded", ErrSlotConflict)
	// ErrVoiceBlocksIM indicates concurrent voice and IM are mutually blocked by voice_blocks_im.
	ErrVoiceBlocksIM = fmt.Errorf("%w: voice_blocks_im policy prevents concurrent voice and IM", ErrSlotConflict)

	slugCleanRe = regexp.MustCompile(`[^a-z0-9_-]+`)
)

// DeriveCode builds a safe ASCII code when a caller omits explicit code.
func DeriveCode(name, prefix string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = slugCleanRe.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_-")
	if s == "" {
		s = fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano()%1000000)
	}
	return TruncateRunes(s, 64)
}

// NormalizeACDStrategy normalizes and validates ACD queue routing strategies.
func NormalizeACDStrategy(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "longest_idle":
		return "longest_idle", true
	case "skill_weighted":
		return "skill_weighted", true
	case "round_robin":
		return "round_robin", true
	case "sticky_first", "sticky":
		return "sticky_first", true
	default:
		return "", false
	}
}

// NormalizeACDOverflowAction normalizes and validates ACD queue overflow actions.
func NormalizeACDOverflowAction(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "voicemail":
		return "voicemail", true
	case "callback", "im", "queue", "hangup":
		return strings.ToLower(strings.TrimSpace(raw)), true
	default:
		return "", false
	}
}

// ValidACDAgentState reports whether state is an accepted omnichannel agent state.
func ValidACDAgentState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "ready", "busy", "wrap_up", "break", "offline":
		return true
	default:
		return false
	}
}

// ---------- ACD Queues CRUD ----------

func (s *Store) ListACDQueues(ctx context.Context, tenantID uint64) ([]CCACDQueue, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	return fullread.All[CCACDQueue](dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ?", tenantID).
		Order("id DESC"))
}

// ListAllEnabledACDQueues lists enabled queues across all tenants for the background ACD dispatcher.
func (s *Store) ListAllEnabledACDQueues(ctx context.Context) ([]CCACDQueue, error) {
	return fullread.All[CCACDQueue](dbscope.Worker(s.db.WithContext(ctx)).
		Where("enabled = ?", true).
		Order("tenant_id ASC, id ASC"))
}

func (s *Store) GetACDQueue(ctx context.Context, tenantID, id uint64) (*CCACDQueue, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var q CCACDQueue
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		First(&q).Error; err != nil {
		return nil, err
	}
	return &q, nil
}

func (s *Store) GetACDQueueByCode(ctx context.Context, tenantID uint64, code string) (*CCACDQueue, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var q CCACDQueue
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND code = ?", tenantID, strings.TrimSpace(code)).
		First(&q).Error; err != nil {
		return nil, err
	}
	return &q, nil
}

func (s *Store) CreateACDQueue(ctx context.Context, q *CCACDQueue) error {
	if q == nil || q.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	q.Name = TruncateRunes(strings.TrimSpace(q.Name), 128)
	if strings.TrimSpace(q.Code) == "" {
		q.Code = DeriveCode(q.Name, "queue")
	} else {
		q.Code = TruncateRunes(strings.TrimSpace(q.Code), 64)
	}
	strategy, ok := NormalizeACDStrategy(q.Strategy)
	if !ok {
		return errors.New("invalid acd strategy")
	}
	q.Strategy = strategy
	act, ok := NormalizeACDOverflowAction(q.OverflowAction)
	if !ok {
		return errors.New("invalid overflow action")
	}
	q.OverflowAction = act
	if q.ServiceLevelSec <= 0 {
		q.ServiceLevelSec = 20
	}
	if q.MaxWaitSec <= 0 {
		q.MaxWaitSec = 180
	}
	if q.RingTimeoutSec <= 0 {
		q.RingTimeoutSec = 25
	}
	if q.WrapUpSec < 0 {
		q.WrapUpSec = 0
	}
	if q.StickyAgentDays < 0 {
		q.StickyAgentDays = 0
	}
	if strings.TrimSpace(q.MOHPrompt) == "" {
		q.MOHPrompt = "local_stream://moh"
	} else {
		q.MOHPrompt = TruncateRunes(strings.TrimSpace(q.MOHPrompt), 256)
	}
	q.OverflowTarget = TruncateRunes(strings.TrimSpace(q.OverflowTarget), 128)
	q.Description = TruncateRunes(strings.TrimSpace(q.Description), 255)
	return dbscope.Tenant(s.db.WithContext(ctx), q.TenantID).Create(q).Error
}

func (s *Store) UpdateACDQueue(ctx context.Context, tenantID, id uint64, updates map[string]any) (*CCACDQueue, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	updates["updated_at"] = time.Now()
	res := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Model(&CCACDQueue{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return s.GetACDQueue(ctx, tenantID, id)
}

func (s *Store) DeleteACDQueue(ctx context.Context, tenantID, id uint64) error {
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	return dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND queue_id = ?", tenantID, id).Delete(&CCACDAgentSkill{}).Error; err != nil {
			return err
		}
		res := tx.Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&CCACDQueue{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

// ---------- ACD Skills & Agent Skill Matrix ----------

func (s *Store) ListACDSkills(ctx context.Context, tenantID uint64) ([]CCACDSkill, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	return fullread.All[CCACDSkill](dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ?", tenantID).
		Order("id DESC"))
}

func (s *Store) CreateACDSkill(ctx context.Context, sk *CCACDSkill) error {
	if sk == nil || sk.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	sk.Name = TruncateRunes(strings.TrimSpace(sk.Name), 128)
	if strings.TrimSpace(sk.Code) == "" {
		sk.Code = DeriveCode(sk.Name, "skill")
	} else {
		sk.Code = TruncateRunes(strings.TrimSpace(sk.Code), 64)
	}
	sk.Description = TruncateRunes(strings.TrimSpace(sk.Description), 255)
	return dbscope.Tenant(s.db.WithContext(ctx), sk.TenantID).Create(sk).Error
}

func (s *Store) DeleteACDSkill(ctx context.Context, tenantID, id uint64) error {
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	return dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND skill_id = ?", tenantID, id).Delete(&CCACDAgentSkill{}).Error; err != nil {
			return err
		}
		res := tx.Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&CCACDSkill{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

func (s *Store) ListACDAgentSkills(ctx context.Context, tenantID, userID, queueID uint64) ([]CCACDAgentSkill, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	q := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Where("tenant_id = ?", tenantID)
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	if queueID > 0 {
		q = q.Where("queue_id = ?", queueID)
	}
	return fullread.All[CCACDAgentSkill](q.Order("user_id ASC, priority ASC, id ASC"))
}

// ListACDAgentSkillsWorker loads all agent skill bindings for tenantID inside a background worker.
func (s *Store) ListACDAgentSkillsWorker(ctx context.Context, tenantID uint64) ([]CCACDAgentSkill, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	return fullread.All[CCACDAgentSkill](dbscope.Worker(s.db.WithContext(ctx)).
		Where("tenant_id = ?", tenantID).
		Order("user_id ASC, priority ASC, id ASC"))
}

// SetACDAgentSkills atomically replaces all skill assignments for (tenantID, userID).
func (s *Store) SetACDAgentSkills(ctx context.Context, tenantID, userID uint64, items []AgentSkillInput) ([]CCACDAgentSkill, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if userID == 0 {
		return nil, errors.New("user_id required")
	}
	// Deduplicate by (skill_id, queue_id) and validate skill ownership within tenantID.
	type key struct {
		skillID uint64
		queueID uint64
	}
	seen := make(map[key]struct{}, len(items))
	skillIDs := make([]uint64, 0, len(items))
	clean := make([]AgentSkillInput, 0, len(items))
	for _, it := range items {
		if it.SkillID == 0 {
			continue
		}
		k := key{skillID: it.SkillID, queueID: it.QueueID}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		prof := it.Proficiency
		if prof <= 0 {
			prof = 5
		}
		if prof > 10 {
			prof = 10
		}
		prio := it.Priority
		if prio < 0 {
			prio = 0
		}
		if prio == 0 {
			prio = 10
		}
		clean = append(clean, AgentSkillInput{
			SkillID:     it.SkillID,
			Proficiency: prof,
			QueueID:     it.QueueID,
			Priority:    prio,
		})
		skillIDs = append(skillIDs, it.SkillID)
	}

	var out []CCACDAgentSkill
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		if len(skillIDs) > 0 {
			var validCount int64
			uniqSkill := make(map[uint64]struct{}, len(skillIDs))
			uniqList := make([]uint64, 0, len(skillIDs))
			for _, id := range skillIDs {
				if _, ok := uniqSkill[id]; !ok {
					uniqSkill[id] = struct{}{}
					uniqList = append(uniqList, id)
				}
			}
			if err := tx.Model(&CCACDSkill{}).
				Where("tenant_id = ? AND id IN ?", tenantID, uniqList).
				Count(&validCount).Error; err != nil {
				return err
			}
			if int(validCount) != len(uniqList) {
				return gorm.ErrRecordNotFound
			}
		}
		if err := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).Delete(&CCACDAgentSkill{}).Error; err != nil {
			return err
		}
		now := time.Now()
		for _, it := range clean {
			row := CCACDAgentSkill{
				TenantID:    tenantID,
				UserID:      userID,
				SkillID:     it.SkillID,
				Proficiency: it.Proficiency,
				QueueID:     it.QueueID,
				Priority:    it.Priority,
				CreatedAt:   now,
				UpdatedAt:   now,
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			out = append(out, row)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []CCACDAgentSkill{}
	}
	return out, nil
}

// ---------- Omnichannel Agent Capacity & State ----------

func (s *Store) ListACDAgentCapacities(ctx context.Context, tenantID uint64) ([]CCACDAgentCapacity, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	return s.listAgentCapacities(dbscope.Tenant(s.db.WithContext(ctx), tenantID), tenantID)
}

// ListACDAgentCapacitiesWorker loads all agent capacities (enriched with extensions) for background workers.
func (s *Store) ListACDAgentCapacitiesWorker(ctx context.Context, tenantID uint64) ([]CCACDAgentCapacity, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	return s.listAgentCapacities(dbscope.Worker(s.db.WithContext(ctx)), tenantID)
}

func (s *Store) listAgentCapacities(scopedDB *gorm.DB, tenantID uint64) ([]CCACDAgentCapacity, error) {
	caps, err := fullread.All[CCACDAgentCapacity](scopedDB.
		Where("tenant_id = ?", tenantID).
		Order("user_id ASC"))
	if err != nil {
		return nil, err
	}
	agents, err := fullread.All[Agent](scopedDB.
		Where("tenant_id = ?", tenantID).
		Order("user_id ASC"))
	if err != nil {
		return nil, err
	}
	extByUser := make(map[uint64]string, len(agents))
	for _, a := range agents {
		extByUser[a.UserID] = a.Extension
	}
	seen := make(map[uint64]struct{}, len(caps))
	for i := range caps {
		seen[caps[i].UserID] = struct{}{}
		if ext, ok := extByUser[caps[i].UserID]; ok && ext != "" {
			caps[i].Extension = ext
		}
	}
	now := time.Now()
	for _, a := range agents {
		if _, ok := seen[a.UserID]; ok {
			continue
		}
		caps = append(caps, CCACDAgentCapacity{
			TenantID:      tenantID,
			UserID:        a.UserID,
			Extension:     a.Extension,
			State:         "offline",
			MaxVoiceSlots: 1,
			MaxIMSlots:    3,
			VoiceBlocksIM: true,
			StateChangedAt: now,
			UpdatedAt:     now,
		})
	}
	return caps, nil
}

func (s *Store) GetACDAgentCapacity(ctx context.Context, tenantID, userID uint64) (*CCACDAgentCapacity, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var c CCACDAgentCapacity
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND user_id = ?", tenantID, userID).
		First(&c).Error; err != nil {
		return nil, err
	}
	if c.Extension == "" {
		if a, err := s.GetAgentByUser(ctx, tenantID, userID); err == nil && a != nil {
			c.Extension = a.Extension
		}
	}
	return &c, nil
}

// UpsertACDAgentState updates or creates an agent's omnichannel state and capacity limits.
func (s *Store) UpsertACDAgentState(ctx context.Context, tenantID, userID uint64, in AgentCapacityUpdate) (*CCACDAgentCapacity, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if userID == 0 {
		return nil, errors.New("user_id required")
	}
	state := strings.ToLower(strings.TrimSpace(in.State))
	if state != "" && !ValidACDAgentState(state) {
		return nil, errors.New("invalid agent state")
	}
	ext := ""
	if bound, err := s.GetAgentByUser(ctx, tenantID, userID); err == nil && bound != nil {
		ext = bound.Extension
	}
	now := time.Now()
	var out CCACDAgentCapacity
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Transaction(func(tx *gorm.DB) error {
		var existing CCACDAgentCapacity
		err := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if state == "" {
				state = "offline"
			}
			maxVoice := 1
			if in.MaxVoiceSlots != nil && *in.MaxVoiceSlots >= 0 {
				maxVoice = *in.MaxVoiceSlots
			}
			maxIM := 3
			if in.MaxIMSlots != nil && *in.MaxIMSlots >= 0 {
				maxIM = *in.MaxIMSlots
			}
			voiceBlocksIM := true
			if in.VoiceBlocksIM != nil {
				voiceBlocksIM = *in.VoiceBlocksIM
			}
			existing = CCACDAgentCapacity{
				TenantID:       tenantID,
				UserID:         userID,
				Extension:      ext,
				State:          state,
				MaxVoiceSlots:  maxVoice,
				MaxIMSlots:     maxIM,
				VoiceBlocksIM:  voiceBlocksIM,
				StateChangedAt: now,
				UpdatedAt:      now,
			}
			if cerr := tx.Create(&existing).Error; cerr != nil {
				return cerr
			}
			out = existing
			return nil
		}
		if err != nil {
			return err
		}
		updates := map[string]any{"updated_at": now}
		if ext != "" && existing.Extension != ext {
			updates["extension"] = ext
		}
		if state != "" && state != existing.State {
			updates["state"] = state
			updates["state_changed_at"] = now
			if state != "wrap_up" {
				updates["wrap_up_until"] = nil
			}
		}
		if in.MaxVoiceSlots != nil && *in.MaxVoiceSlots >= 0 {
			updates["max_voice_slots"] = *in.MaxVoiceSlots
		}
		if in.MaxIMSlots != nil && *in.MaxIMSlots >= 0 {
			updates["max_im_slots"] = *in.MaxIMSlots
		}
		if in.VoiceBlocksIM != nil {
			updates["voice_blocks_im"] = *in.VoiceBlocksIM
		}
		if err := tx.Model(&CCACDAgentCapacity{}).Where("id = ?", existing.ID).Updates(updates).Error; err != nil {
			return err
		}
		return tx.First(&out, existing.ID).Error
	})
	if err != nil {
		return nil, err
	}
	if ext != "" {
		out.Extension = ext
	}
	return &out, nil
}

// AdjustAgentSlot atomically acquires (delta=+1) or releases (delta=-1) a voice or IM slot.
// Returns ErrSlotCapacityExceeded or ErrVoiceBlocksIM (both wrapping ErrSlotConflict) on policy violation.
func (s *Store) AdjustAgentSlot(ctx context.Context, tenantID, userID uint64, channel string, delta int) (*CCACDAgentCapacity, error) {
	return s.adjustAgentSlot(dbscope.Tenant(s.db.WithContext(ctx), tenantID), tenantID, userID, channel, delta)
}

// AdjustAgentSlotWorker executes AdjustAgentSlot under dbscope.Worker for background ACD dispatch.
func (s *Store) AdjustAgentSlotWorker(ctx context.Context, tenantID, userID uint64, channel string, delta int) (*CCACDAgentCapacity, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	return s.adjustAgentSlot(dbscope.Worker(s.db.WithContext(ctx)), tenantID, userID, channel, delta)
}

func (s *Store) adjustAgentSlot(scopedDB *gorm.DB, tenantID, userID uint64, channel string, delta int) (*CCACDAgentCapacity, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if userID == 0 {
		return nil, errors.New("user_id required")
	}
	ch := strings.ToLower(strings.TrimSpace(channel))
	if ch != "voice" && ch != "im" {
		return nil, errors.New("channel must be voice or im")
	}
	if delta != 1 && delta != -1 {
		return nil, errors.New("delta must be 1 or -1")
	}

	now := time.Now()
	var out CCACDAgentCapacity
	err := scopedDB.Transaction(func(tx *gorm.DB) error {
		q := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID)
		if tx.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		var capRow CCACDAgentCapacity
		err := q.First(&capRow).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			var bound Agent
			ext := ""
			if aerr := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID).First(&bound).Error; aerr == nil {
				ext = bound.Extension
			}
			capRow = CCACDAgentCapacity{
				TenantID:       tenantID,
				UserID:         userID,
				Extension:      ext,
				State:          "ready",
				MaxVoiceSlots:  1,
				MaxIMSlots:     3,
				VoiceBlocksIM:  true,
				StateChangedAt: now,
				UpdatedAt:      now,
			}
			if cerr := tx.Create(&capRow).Error; cerr != nil {
				return cerr
			}
		} else if err != nil {
			return err
		}

		if delta == 1 {
			switch ch {
			case "voice":
				if capRow.VoiceBlocksIM && capRow.ActiveIMSlots > 0 {
					return ErrVoiceBlocksIM
				}
				if capRow.MaxVoiceSlots <= 0 || capRow.ActiveVoiceSlots+1 > capRow.MaxVoiceSlots {
					return ErrSlotCapacityExceeded
				}
				capRow.ActiveVoiceSlots++
				if capRow.State == "ready" {
					capRow.State = "busy"
					capRow.StateChangedAt = now
				}
			case "im":
				if capRow.VoiceBlocksIM && capRow.ActiveVoiceSlots > 0 {
					return ErrVoiceBlocksIM
				}
				if capRow.MaxIMSlots <= 0 || capRow.ActiveIMSlots+1 > capRow.MaxIMSlots {
					return ErrSlotCapacityExceeded
				}
				capRow.ActiveIMSlots++
			}
		} else {
			switch ch {
			case "voice":
				if capRow.ActiveVoiceSlots > 0 {
					capRow.ActiveVoiceSlots--
				}
				if capRow.ActiveVoiceSlots == 0 && capRow.State == "busy" {
					capRow.State = "ready"
					capRow.StateChangedAt = now
				}
			case "im":
				if capRow.ActiveIMSlots > 0 {
					capRow.ActiveIMSlots--
				}
			}
		}
		capRow.UpdatedAt = now
		if err := tx.Model(&CCACDAgentCapacity{}).Where("id = ?", capRow.ID).Updates(map[string]any{
			"active_voice_slots": capRow.ActiveVoiceSlots,
			"active_im_slots":    capRow.ActiveIMSlots,
			"state":              capRow.State,
			"state_changed_at":   capRow.StateChangedAt,
			"updated_at":         capRow.UpdatedAt,
		}).Error; err != nil {
			return err
		}
		out = capRow
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// CompleteVoiceCallWithWrapUp releases one voice slot and transitions the agent to wrap_up (or ready if wrapUpSec <= 0).
func (s *Store) CompleteVoiceCallWithWrapUp(ctx context.Context, tenantID, userID uint64, wrapUpSec int, now time.Time) (*CCACDAgentCapacity, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if userID == 0 {
		return nil, errors.New("user_id required")
	}
	if now.IsZero() {
		now = time.Now()
	}
	var out CCACDAgentCapacity
	err := dbscope.Worker(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		q := tx.Where("tenant_id = ? AND user_id = ?", tenantID, userID)
		if tx.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		var capRow CCACDAgentCapacity
		if err := q.First(&capRow).Error; err != nil {
			return err
		}
		if capRow.ActiveVoiceSlots > 0 {
			capRow.ActiveVoiceSlots--
		}
		capRow.LastCallEndedAt = &now
		capRow.UpdatedAt = now
		if capRow.ActiveVoiceSlots == 0 {
			if wrapUpSec > 0 && (capRow.State == "busy" || capRow.State == "ready") {
				until := now.Add(time.Duration(wrapUpSec) * time.Second)
				capRow.State = "wrap_up"
				capRow.StateChangedAt = now
				capRow.WrapUpUntil = &until
			} else if capRow.State == "busy" {
				capRow.State = "ready"
				capRow.StateChangedAt = now
				capRow.WrapUpUntil = nil
			}
		}
		if err := tx.Model(&CCACDAgentCapacity{}).Where("id = ?", capRow.ID).Updates(map[string]any{
			"active_voice_slots": capRow.ActiveVoiceSlots,
			"state":              capRow.State,
			"state_changed_at":   capRow.StateChangedAt,
			"last_call_ended_at": capRow.LastCallEndedAt,
			"wrap_up_until":      capRow.WrapUpUntil,
			"updated_at":         capRow.UpdatedAt,
		}).Error; err != nil {
			return err
		}
		out = capRow
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ReleaseExpiredWrapUpAgents transitions agents whose wrap_up_until <= now back to ready.
func (s *Store) ReleaseExpiredWrapUpAgents(ctx context.Context, now time.Time) ([]CCACDAgentCapacity, error) {
	if now.IsZero() {
		now = time.Now()
	}
	var expired []CCACDAgentCapacity
	if err := dbscope.Worker(s.db.WithContext(ctx)).
		Where("state = ? AND wrap_up_until IS NOT NULL AND wrap_up_until <= ?", "wrap_up", now).
		Order("id ASC").
		Limit(200).
		Find(&expired).Error; err != nil {
		return nil, err
	}
	if len(expired) == 0 {
		return nil, nil
	}
	transitioned := make([]CCACDAgentCapacity, 0, len(expired))
	for _, row := range expired {
		res := dbscope.Worker(s.db.WithContext(ctx)).
			Model(&CCACDAgentCapacity{}).
			Where("id = ? AND state = ?", row.ID, "wrap_up").
			Updates(map[string]any{
				"state":            "ready",
				"state_changed_at": now,
				"wrap_up_until":    nil,
				"updated_at":       now,
			})
		if res.Error != nil {
			return transitioned, res.Error
		}
		if res.RowsAffected > 0 {
			row.State = "ready"
			row.StateChangedAt = now
			row.WrapUpUntil = nil
			row.UpdatedAt = now
			transitioned = append(transitioned, row)
		}
	}
	return transitioned, nil
}

// ---------- ACD Queue Events & SQL GROUP BY Stats ----------

func (s *Store) RecordACDQueueEvent(ctx context.Context, ev *CCACDQueueEvent) error {
	if ev == nil || ev.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	ev.CallID = TruncateRunes(strings.TrimSpace(ev.CallID), 128)
	ev.CallerNumber = TruncateRunes(strings.TrimSpace(ev.CallerNumber), 64)
	ev.AgentExt = TruncateRunes(strings.TrimSpace(ev.AgentExt), 32)
	ev.Outcome = TruncateRunes(strings.TrimSpace(ev.Outcome), 24)
	ev.OverflowAction = TruncateRunes(strings.TrimSpace(ev.OverflowAction), 32)
	if ev.WaitMS < 0 {
		ev.WaitMS = 0
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now()
	}
	return dbscope.Worker(s.db.WithContext(ctx)).Create(ev).Error
}

// FindStickyAgent finds the last agent user who answered callerNumber within stickyDays.
func (s *Store) FindStickyAgent(ctx context.Context, tenantID uint64, callerNumber string, stickyDays int, now time.Time) (uint64, error) {
	if tenantID == 0 {
		return 0, dbscope.ErrTenantRequired
	}
	callerNumber = strings.TrimSpace(callerNumber)
	if callerNumber == "" || stickyDays <= 0 {
		return 0, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Add(-time.Duration(stickyDays) * 24 * time.Hour)
	var ev CCACDQueueEvent
	err := dbscope.Worker(s.db.WithContext(ctx)).
		Where("tenant_id = ? AND caller_number = ? AND outcome = ? AND agent_user_id > 0 AND created_at >= ?",
			tenantID, callerNumber, "answered", cutoff).
		Order("created_at DESC, id DESC").
		First(&ev).Error
	if err == nil {
		return ev.AgentUserID, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, err
	}
	// Fall back to recent answered cc_calls for this caller.
	var call Call
	err = dbscope.Worker(s.db.WithContext(ctx)).
		Where("tenant_id = ? AND caller = ? AND agent_user_id IS NOT NULL AND answered_at IS NOT NULL AND created_at >= ?",
			tenantID, callerNumber, cutoff).
		Order("id DESC").
		First(&call).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if call.AgentUserID != nil {
		return *call.AgentUserID, nil
	}
	return 0, nil
}

// AggregateACDQueueEvents runs SQL GROUP BY statistics over cc_acd_queue_events for one or all tenant queues.
func (s *Store) AggregateACDQueueEvents(ctx context.Context, tenantID, queueID uint64, since time.Time) (map[uint64]ACDQueueEventAggregate, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	q := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Table("cc_acd_queue_events").
		Select(`queue_id,
			COUNT(*) AS total_offered,
			COALESCE(SUM(CASE WHEN outcome = 'answered' THEN 1 ELSE 0 END), 0) AS answered_count,
			COALESCE(SUM(CASE WHEN outcome = 'abandoned' THEN 1 ELSE 0 END), 0) AS abandoned_count,
			COALESCE(SUM(CASE WHEN outcome = 'overflow' THEN 1 ELSE 0 END), 0) AS overflow_count,
			COALESCE(SUM(CASE WHEN outcome = 'answered' AND within_sl = ? THEN 1 ELSE 0 END), 0) AS within_sl_count,
			COALESCE(SUM(CASE WHEN outcome = 'answered' THEN wait_ms ELSE 0 END), 0) AS total_answer_wait_ms`, true).
		Where("tenant_id = ? AND created_at >= ?", tenantID, since)
	if queueID > 0 {
		q = q.Where("queue_id = ?", queueID)
	}
	var rows []ACDQueueEventAggregate
	if err := q.Group("queue_id").Limit(500).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uint64]ACDQueueEventAggregate, len(rows))
	for _, r := range rows {
		out[r.QueueID] = r
	}
	return out, nil
}

// ---------- Outbound Caller-ID Pool CRUD & Atomic Consumption ----------

func (s *Store) ListCallerIDs(ctx context.Context, tenantID uint64) ([]CCCallerIDPool, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	return fullread.All[CCCallerIDPool](dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ?", tenantID).
		Order("weight DESC, id DESC"))
}

// ListCallerIDsWorker loads all enabled caller-ID pool rows for tenantID inside the background dialer.
func (s *Store) ListCallerIDsWorker(ctx context.Context, tenantID uint64) ([]CCCallerIDPool, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	return fullread.All[CCCallerIDPool](dbscope.Worker(s.db.WithContext(ctx)).
		Where("tenant_id = ? AND enabled = ?", tenantID, true).
		Order("weight DESC, id ASC"))
}

func (s *Store) GetCallerID(ctx context.Context, tenantID, id uint64) (*CCCallerIDPool, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var row CCCallerIDPool
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		First(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *Store) CreateCallerID(ctx context.Context, row *CCCallerIDPool) error {
	if row == nil || row.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	row.Number = TruncateRunes(strings.TrimSpace(row.Number), 64)
	if row.Number == "" {
		return errors.New("number required")
	}
	row.Label = TruncateRunes(strings.TrimSpace(row.Label), 128)
	row.GatewayName = TruncateRunes(strings.TrimSpace(row.GatewayName), 128)
	if row.DailyLimit < 0 {
		row.DailyLimit = 0
	}
	if row.CooldownSec < 0 {
		row.CooldownSec = 0
	}
	if row.Weight <= 0 {
		row.Weight = 10
	}
	return dbscope.Tenant(s.db.WithContext(ctx), row.TenantID).Create(row).Error
}

func (s *Store) UpdateCallerID(ctx context.Context, tenantID, id uint64, updates map[string]any) (*CCCallerIDPool, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	updates["updated_at"] = time.Now()
	res := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Model(&CCCallerIDPool{}).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return s.GetCallerID(ctx, tenantID, id)
}

func (s *Store) DeleteCallerID(ctx context.Context, tenantID, id uint64) error {
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	res := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Delete(&CCCallerIDPool{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ConsumeCallerID increments used_today (resetting on date change) and updates last_used_at.
func (s *Store) ConsumeCallerID(ctx context.Context, tenantID, id uint64, now time.Time) (*CCCallerIDPool, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if now.IsZero() {
		now = time.Now()
	}
	today := now.In(AsiaShanghai()).Format("2006-01-02")
	var out CCCallerIDPool
	err := dbscope.Worker(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		q := tx.Where("tenant_id = ? AND id = ?", tenantID, id)
		if tx.Name() == "postgres" {
			q = q.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		var row CCCallerIDPool
		if err := q.First(&row).Error; err != nil {
			return err
		}
		if row.UsedDate != today {
			row.UsedDate = today
			row.UsedToday = 1
		} else {
			row.UsedToday++
		}
		row.LastUsedAt = &now
		row.UpdatedAt = now
		if err := tx.Model(&CCCallerIDPool{}).Where("id = ?", row.ID).Updates(map[string]any{
			"used_date":    row.UsedDate,
			"used_today":   row.UsedToday,
			"last_used_at": row.LastUsedAt,
			"updated_at":   row.UpdatedAt,
		}).Error; err != nil {
			return err
		}
		out = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Round2 rounds a float64 to 2 decimal places safely.
func Round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}
