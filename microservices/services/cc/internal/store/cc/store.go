// Package store persists call records pushed by freeswitch-cc webhooks.
// Tables are AutoMigrated like im-service (experimental line); they move to
// goose when the CC feature graduates.
package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	connpool "github.com/go-admin-kit/services/shared/pkg/connpool"
	"github.com/go-admin-kit/services/shared/pkg/dbschema"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Call mirrors freeswitch-cc's cc_calls shape plus tenant scoping. call.* 事件
// 按 call_id 幂等 upsert：乱序/重放的 webhook 不会产生重复行。
type Call struct {
	SettlementVersion int16  `gorm:"not null;default:0" json:"-"`
	ID                uint64 `gorm:"primaryKey" json:"id"`
	TenantID          uint64 `gorm:"not null;default:1;index" json:"tenant_id"`
	CallID            string `gorm:"size:64;uniqueIndex" json:"call_id"`
	Direction         string `gorm:"size:16" json:"direction"`
	Caller            string `gorm:"size:64;index" json:"caller"`
	Callee            string `gorm:"size:64" json:"callee"`
	AgentExt          string `gorm:"size:32;index" json:"agent_ext"`
	// AgentUserID 由 webhook 侧按 cc_agents 绑定归因（分机 → 用户），可空。
	AgentUserID *uint64 `gorm:"index" json:"agent_user_id,omitempty"`
	Queue       string  `gorm:"size:64" json:"queue"`
	Status      string  `gorm:"size:32;index" json:"status"`
	HangupCause string  `gorm:"size:64" json:"hangup_cause"`
	// HangupClass 信令原因归类：ok/empty/busy/noanswer/unavailable/rejected/local/other。
	HangupClass string `gorm:"size:16" json:"hangup_class"`
	DurationSec int    `json:"duration_sec"`
	Recording   string `gorm:"size:512" json:"recording"`
	// CollectedDigits 是 IVR 收号（play_and_get_digits 存 cc_collected）随 CDR
	// variables 带出的按键串，可空。
	CollectedDigits string `gorm:"size:64" json:"collected_digits"`
	// 话后小结（Call Wrap-Up）：坐席通话结束后记录处理结果、标签、备注与回访时间
	Disposition string     `gorm:"size:32;not null;default:''" json:"disposition,omitempty"`
	WrapUpNote  string     `gorm:"type:text;not null;default:''" json:"wrap_up_note,omitempty"`
	TagsJSON    string     `gorm:"type:text;not null;default:'[]'" json:"tags_json,omitempty"`
	CallbackAt  *time.Time `json:"callback_at,omitempty"`
	WrapUpBy    uint64     `gorm:"not null;default:0" json:"wrap_up_by,omitempty"`
	WrapUpAt    *time.Time `json:"wrap_up_at,omitempty"`
	// 通话质量（RTP MOS/抖动/丢包/PDD/挂断方/中继网关）与录音合规归档字段
	MOS                 *float64   `gorm:"column:mos" json:"mos,omitempty"`
	JitterMS            *float64   `gorm:"column:jitter_ms" json:"jitter_ms,omitempty"`
	PacketLossPct       *float64   `gorm:"column:packet_loss_pct" json:"packet_loss_pct,omitempty"`
	PDDMS               *int       `gorm:"column:pdd_ms" json:"pdd_ms,omitempty"`
	HangupDisposition   string     `gorm:"column:hangup_disposition;size:64;not null;default:''" json:"hangup_disposition,omitempty"`
	GatewayName         string     `gorm:"column:gateway_name;size:128;not null;default:''" json:"gateway_name,omitempty"`
	RecordingStorageKey string     `gorm:"column:recording_storage_key;size:512;not null;default:''" json:"recording_storage_key,omitempty"`
	RecordingSHA256     string     `gorm:"column:recording_sha256;size:64;not null;default:''" json:"recording_sha256,omitempty"`
	RecordingSizeBytes  int64      `gorm:"column:recording_size_bytes;not null;default:0" json:"recording_size_bytes,omitempty"`
	RecordingPaused     bool       `gorm:"column:recording_paused;not null;default:false" json:"recording_paused,omitempty"`
	RecordingExpiresAt  *time.Time `gorm:"column:recording_expires_at" json:"recording_expires_at,omitempty"`
	// Real-time voice AI fields: streaming AMD classification and live assist/alert counts
	AMDResult      string     `gorm:"column:amd_result;size:32;not null;default:''" json:"amd_result,omitempty"`
	AMDLatencyMS   int        `gorm:"column:amd_latency_ms;not null;default:0" json:"amd_latency_ms,omitempty"`
	AIAssistCount  int        `gorm:"column:ai_assist_count;not null;default:0" json:"ai_assist_count,omitempty"`
	LiveAlertCount int        `gorm:"column:live_alert_count;not null;default:0" json:"live_alert_count,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	AnsweredAt          *time.Time `json:"answered_at,omitempty"`
	EndedAt             *time.Time `json:"ended_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func (Call) TableName() string { return "cc_calls" }

// WebhookLog keeps the raw envelope for troubleshooting and replay audits.
type WebhookLog struct {
	ID        uint64    `gorm:"primaryKey" json:"id"`
	Event     string    `gorm:"size:64;index" json:"event"`
	CallID    string    `gorm:"size:64;index" json:"call_id"`
	Body      string    `gorm:"type:text" json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

func (WebhookLog) TableName() string { return "cc_webhook_logs" }

type Store struct {
	db *gorm.DB
}

func Open(dsn string) (*Store, error) {
	db, err := dbscope.Open(dsn)
	if err != nil {
		return nil, err
	}
	connpool.Apply(db)
	s := &Store{db: db}
	configure, err := dbschema.StartupDDL(db)
	if err != nil {
		return nil, err
	}
	if !configure {
		return s, nil
	}
	if err := db.AutoMigrate(&Call{}, &WebhookLog{}, &Agent{}, &Contact{},
		&CCPrepaidHold{}, &CCRateVersion{}, &CCSettlement{}, &CCRate{}, &CCBillingAccount{}, &CCCallCharge{}, &CCAccountTxn{}, &CCBill{},
		&CCTranscript{}, &CCQcKeyword{}, &CCQcResult{}, &CCTranscribeJob{},
		&CCRiskPolicy{}, &CCRiskListEntry{}, &CCRiskAttempt{}, &CCVoiceNotify{},
		&CCCampaign{}, &CCCampaignLead{}, &CCAgentStatusLog{},
		&CCLiveTranscriptSegment{}, &CCLiveAlert{},
		&CCACDQueue{}, &CCACDSkill{}, &CCACDAgentSkill{}, &CCACDAgentCapacity{},
		&CCACDQueueEvent{}, &CCCallerIDPool{},
		&Voicebot{}, &VoicebotSession{},
		&SipDomain{}, &FsNode{}); err != nil {
		return nil, err
	}
	if err := s.EnsureIndexes(); err != nil {
		return nil, err
	}
	return s, nil
}

// EnsureIndexes 维护 gorm tag 表达不了的复合/降序索引（口径同 im-service）：
// 列表查询清一色 WHERE tenant_id=? [AND status=?] ORDER BY id DESC，单列
// tenant_id 索引只能过滤不能供序，PG 仍要排序全部命中行。全部 IF NOT EXISTS
// 幂等，仅 PG 执行（单测注入 sqlite 时直接跳过）。
func (s *Store) EnsureIndexes() error {
	if s.db.Name() != "postgres" {
		return nil
	}
	for _, stmt := range ensureIndexStatements() {
		if err := s.db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("ensure index (%s): %w", stmt, err)
		}
	}
	return nil
}

func ensureIndexStatements() []string {
	return []string{
		// 话单列表：tenant + id DESC 供序；带 status 过滤的走三列索引
		`CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_id_desc ON cc_calls (tenant_id, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_status_id ON cc_calls (tenant_id, status, id DESC)`,
		// 报表按时间范围拉行（started_at 为空回落 created_at）
		`CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_started ON cc_calls (tenant_id, started_at)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_created ON cc_calls (tenant_id, created_at)`,
		// 话费流水列表 / 账单明细导出（tenant + created_at 范围 + id 序）
		`CREATE INDEX IF NOT EXISTS idx_cc_call_charges_tenant_id_desc ON cc_call_charges (tenant_id, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_call_charges_tenant_created ON cc_call_charges (tenant_id, created_at)`,
		// 资金流水列表
		`CREATE INDEX IF NOT EXISTS idx_cc_account_txns_tenant_id_desc ON cc_account_txns (tenant_id, id DESC)`,
		// 质检结果列表
		`CREATE INDEX IF NOT EXISTS idx_cc_qc_results_tenant_id_desc ON cc_qc_results (tenant_id, id DESC)`,
		// 转写任务：worker 取 pending（status + id ASC）、前端按 tenant+call 查
		`CREATE INDEX IF NOT EXISTS idx_cc_transcribe_jobs_status_id ON cc_transcribe_jobs (status, id)`,
		// 余额预警扫描：可用额 ≤ 阈值且未冻结
		`CREATE INDEX IF NOT EXISTS idx_cc_billing_accounts_status_tenant ON cc_billing_accounts (status, tenant_id)`,
		// webhook 日志按时间清理
		`CREATE INDEX IF NOT EXISTS idx_cc_webhook_logs_created ON cc_webhook_logs (created_at)`,
		// 外呼风控：名单列表、尝试频次三个滚动窗口
		`CREATE INDEX IF NOT EXISTS idx_cc_risk_lists_tenant_id_desc ON cc_risk_list_entries (tenant_id, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_risk_attempts_tenant_created ON cc_risk_attempts (tenant_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_risk_attempts_tenant_callee_created ON cc_risk_attempts (tenant_id, callee, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_risk_attempts_tenant_ext_created ON cc_risk_attempts (tenant_id, from_ext, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_voice_notifies_tenant_id_desc ON cc_voice_notifies (tenant_id, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_voice_notifies_status_id ON cc_voice_notifies (status, id)`,
		// 被上面复合索引取代的单列索引
		`DROP INDEX IF EXISTS idx_cc_calls_tenant_id`,
		`DROP INDEX IF EXISTS idx_cc_calls_status`,
		`DROP INDEX IF EXISTS idx_cc_call_charges_tenant_id`,
		`DROP INDEX IF EXISTS idx_cc_call_charges_created_at`,
		`DROP INDEX IF EXISTS idx_cc_account_txns_tenant_id`,
		`DROP INDEX IF EXISTS idx_cc_qc_results_tenant_id`,
		`DROP INDEX IF EXISTS idx_cc_transcribe_jobs_status`,
		// 旧版单列 word 唯一索引升级为 (tenant_id, word) 复合唯一索引
		`DROP INDEX IF EXISTS idx_cc_qc_keywords_word`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_cc_qc_keyword_tenant_word ON cc_qc_keywords (tenant_id, word)`,
		// cc_agents.extension 升级为全局唯一（FreeSWITCH 分机空间全局共享）
		`DROP INDEX IF EXISTS ux_cc_agents_tenant_ext`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_agents_extension ON cc_agents (extension)`,
		// Phase 4：话后小结 / 质检人工复核 / 外呼批次 / 坐席状态流水
		`CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_disposition ON cc_calls (tenant_id, disposition) WHERE disposition <> ''`,
		`CREATE INDEX IF NOT EXISTS idx_cc_calls_tenant_gw_started ON cc_calls (tenant_id, gateway_name, started_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_qc_results_tenant_review ON cc_qc_results (tenant_id, review_status, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_qc_results_tenant_created ON cc_qc_results (tenant_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_campaigns_tenant_id_desc ON cc_campaigns (tenant_id, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_campaign_leads_claim ON cc_campaign_leads (tenant_id, campaign_id, status, id ASC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_agent_status_logs_lookup ON cc_agent_status_logs (tenant_id, agent_ext, started_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_agent_status_logs_tenant_started ON cc_agent_status_logs (tenant_id, started_at)`,
		// Phase 1 real-time voice AI live transcript & compliance alerts
		`CREATE INDEX IF NOT EXISTS idx_cc_live_transcript_tenant_call_seq ON cc_live_transcript_segments (tenant_id, call_id, seq)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_live_alerts_tenant_call_created ON cc_live_alerts (tenant_id, call_id, created_at DESC)`,
		// Phase 2 distributed ACD, omnichannel capacity, caller-ID pool & predictive dialer
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_acd_queues_tenant_code ON cc_acd_queues (tenant_id, code)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_acd_queues_tenant_enabled ON cc_acd_queues (tenant_id, enabled, id DESC)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_acd_skills_tenant_code ON cc_acd_skills (tenant_id, code)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_acd_agent_skills_unique ON cc_acd_agent_skills (tenant_id, user_id, skill_id, queue_id)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_acd_agent_skills_tenant_queue ON cc_acd_agent_skills (tenant_id, queue_id, skill_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_acd_agent_capacity_tenant_user ON cc_acd_agent_capacity (tenant_id, user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_acd_agent_capacity_tenant_state ON cc_acd_agent_capacity (tenant_id, state)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_acd_queue_events_tenant_queue_created ON cc_acd_queue_events (tenant_id, queue_id, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_acd_queue_events_tenant_caller ON cc_acd_queue_events (tenant_id, caller_number, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_acd_queue_events_tenant_call ON cc_acd_queue_events (tenant_id, call_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_caller_id_pool_tenant_number ON cc_caller_id_pool (tenant_id, number)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_caller_id_pool_tenant_enabled ON cc_caller_id_pool (tenant_id, enabled, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_campaigns_dialer_running ON cc_campaigns (dialer_running, status, tenant_id)`,
		// Phase 4 AI Voicebot profiles and sessions
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_voicebots_tenant_code ON cc_voicebots (tenant_id, code)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_voicebots_tenant_enabled ON cc_voicebots (tenant_id, enabled, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_voicebot_sessions_tenant_call ON cc_voicebot_sessions (tenant_id, call_id)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_voicebot_sessions_tenant_bot_started ON cc_voicebot_sessions (tenant_id, bot_id, started_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_voicebot_sessions_tenant_status ON cc_voicebot_sessions (tenant_id, status, id DESC)`,
		// Phase 3 Multi-Node FreeSWITCH Cluster & Multi-Tenant SIP Domain Isolation
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_sip_domains_tenant ON cc_sip_domains (tenant_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_sip_domains_domain ON cc_sip_domains (domain)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_sip_domains_tenant_enabled ON cc_sip_domains (tenant_id, enabled)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_cc_fs_nodes_name ON cc_fs_nodes (name)`,
		`CREATE INDEX IF NOT EXISTS idx_cc_fs_nodes_status_weight ON cc_fs_nodes (status, weight DESC)`,
	}
}

// NewWithDB wraps an existing connection (tests use in-memory sqlite).
func NewWithDB(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) DB() *gorm.DB { return s.db }

// ApplyEvent merges an event into the call row without regressing state:
// a late call.ringing must not clear answered/ended fields already written.
// Handles concurrent unique-constraint conflicts (e.g. call.hangup + cdr.json
// racing for the same call_id) by retrying lookup & merge cleanly.
func (s *Store) ApplyEvent(ctx context.Context, event string, in *Call) (*Call, error) {
	sysDB := dbscope.System(s.db.WithContext(ctx))
	for attempt := 0; attempt < 3; attempt++ {
		var existing Call
		err := sysDB.Where("call_id = ?", in.CallID).First(&existing).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			toCreate := *in
			toCreate.ID = 0
			toCreate.SettlementVersion = 1
			if toCreate.HangupCause != "" && toCreate.HangupClass == "" {
				toCreate.HangupClass = ClassifyHangup(toCreate.HangupCause)
			}
			switch event {
			case "recording.paused":
				toCreate.RecordingPaused = true
			case "recording.resumed":
				toCreate.RecordingPaused = false
			}
			created := sysDB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "call_id"}}, DoNothing: true}).Create(&toCreate)
			if created.Error != nil {
				return nil, created.Error
			}
			if created.RowsAffected > 0 {
				*in = toCreate
				return &toCreate, nil
			}
			continue
		case err != nil:
			return nil, err
		}

		updates := map[string]any{"updated_at": time.Now()}
		if existing.SettlementVersion == 0 && existing.Status != "hangup" && existing.EndedAt == nil {
			updates["settlement_version"] = 1
		}
		setIf := func(col string, v string) {
			if v != "" {
				updates[col] = v
			}
		}
		setIf("direction", in.Direction)
		setIf("caller", in.Caller)
		setIf("callee", in.Callee)
		setIf("agent_ext", in.AgentExt)
		if in.AgentUserID != nil && existing.AgentUserID == nil {
			updates["agent_user_id"] = in.AgentUserID
		}
		// 租户归属只前进不后退：incoming 明确（>1）而 existing 仍是默认值（1）时更新。
		if in.TenantID > 1 && existing.TenantID == 1 {
			updates["tenant_id"] = in.TenantID
		}
		setIf("queue", in.Queue)
		setIf("recording", in.Recording)
		setIf("hangup_cause", in.HangupCause)
		if in.HangupClass != "" {
			updates["hangup_class"] = in.HangupClass
		} else if in.HangupCause != "" && existing.HangupClass == "" {
			// 早媒体提示音分类比后续本端 CALL_REJECTED 更精确，不覆盖。
			updates["hangup_class"] = ClassifyHangup(in.HangupCause)
		}
		setIf("collected_digits", in.CollectedDigits)
		setIf("hangup_disposition", in.HangupDisposition)
		setIf("gateway_name", in.GatewayName)
		setIf("recording_storage_key", in.RecordingStorageKey)
		setIf("recording_sha256", in.RecordingSHA256)
		if in.RecordingSizeBytes > 0 {
			updates["recording_size_bytes"] = in.RecordingSizeBytes
		}
		if in.RecordingExpiresAt != nil {
			updates["recording_expires_at"] = in.RecordingExpiresAt
		}
		if in.MOS != nil {
			updates["mos"] = *in.MOS
		}
		if in.JitterMS != nil {
			updates["jitter_ms"] = *in.JitterMS
		}
		if in.PacketLossPct != nil {
			updates["packet_loss_pct"] = *in.PacketLossPct
		}
		if in.PDDMS != nil {
			updates["pdd_ms"] = *in.PDDMS
		}
		if in.AMDResult != "" && existing.AMDResult == "" {
			updates["amd_result"] = TruncateRunes(in.AMDResult, 32)
			if in.AMDLatencyMS > 0 {
				updates["amd_latency_ms"] = in.AMDLatencyMS
			}
		}
		switch event {
		case "recording.paused":
			updates["recording_paused"] = true
		case "recording.resumed":
			updates["recording_paused"] = false
		}
		if in.DurationSec > 0 {
			updates["duration_sec"] = in.DurationSec
		}
		if in.StartedAt != nil && existing.StartedAt == nil {
			updates["started_at"] = in.StartedAt
		}
		if in.AnsweredAt != nil && existing.AnsweredAt == nil {
			updates["answered_at"] = in.AnsweredAt
		}
		if in.EndedAt != nil && existing.EndedAt == nil {
			updates["ended_at"] = in.EndedAt
		}
		// 状态只前进不后退：ringing < answered < hangup；recording_ready 不覆盖 hangup
		if statusRank(in.Status) > statusRank(existing.Status) {
			updates["status"] = in.Status
		}
		if err := sysDB.Model(&Call{}).Where("id = ?", existing.ID).Updates(updates).Error; err != nil {
			return nil, err
		}
		var out Call
		if err := sysDB.First(&out, existing.ID).Error; err != nil {
			return nil, err
		}
		return &out, nil
	}
	return nil, fmt.Errorf("apply call event %s: concurrent conflict retry exhausted", in.CallID)
}

func statusRank(status string) int {
	switch status {
	case "ringing":
		return 1
	case "answered":
		return 2
	case "hangup":
		return 3
	default:
		return 0
	}
}

func (s *Store) LogWebhook(ctx context.Context, event, callID, body string) error {
	return dbscope.System(s.db.WithContext(ctx)).Create(&WebhookLog{Event: event, CallID: callID, Body: body}).Error
}

// PurgeWebhookLogs 删除 before 之前的原始事件留档（cc_webhook_logs 只进不出会
// 成为库里涨得最快的表；话单事实已在 cc_calls，留档只服务近期排障）。
func (s *Store) PurgeWebhookLogs(ctx context.Context, before time.Time) (int64, error) {
	res := dbscope.Worker(s.db.WithContext(ctx)).Where("created_at < ?", before).Delete(&WebhookLog{})
	return res.RowsAffected, res.Error
}

// GetCall 按 call_id 查话单（转写质检拉录音用）。未命中返回 gorm.ErrRecordNotFound。
func (s *Store) GetCall(ctx context.Context, tenantID uint64, callID string) (*Call, error) {
	var call Call
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Where("tenant_id = ? AND call_id = ?", tenantID, callID).First(&call).Error; err != nil {
		return nil, err
	}
	return &call, nil
}

// GetCallAny 跨租户按 call_id 查话单（仅限 webhook 事件租户归属解析与平台管理员操控）。
func (s *Store) GetCallAny(ctx context.Context, callID string) (*Call, error) {
	var call Call
	if err := dbscope.System(s.db.WithContext(ctx)).Where("call_id = ?", callID).First(&call).Error; err != nil {
		return nil, err
	}
	return &call, nil
}

// SetCallRecordingPaused 更新指定租户话单的隐私暂停录音标记（严格租户隔离）。
func (s *Store) SetCallRecordingPaused(ctx context.Context, tenantID uint64, callID string, paused bool) (*Call, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	now := time.Now()
	db := dbscope.Tenant(s.db.WithContext(ctx), tenantID)
	res := db.Model(&Call{}).Where("tenant_id = ? AND call_id = ?", tenantID, callID).
		Updates(map[string]any{"recording_paused": paused, "updated_at": now})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var call Call
	if err := db.Where("tenant_id = ? AND call_id = ?", tenantID, callID).First(&call).Error; err != nil {
		return nil, err
	}
	return &call, nil
}

// UpdateCallRecordingArchive 持久化录音 S3/MinIO 归档元数据（key、SHA-256、字节数、到期时间）。
func (s *Store) UpdateCallRecordingArchive(ctx context.Context, tenantID uint64, callID, storageKey, sha256Hex string, sizeBytes int64, expiresAt *time.Time) error {
	if tenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	updates := map[string]any{
		"recording_storage_key": TruncateRunes(strings.TrimSpace(storageKey), 512),
		"recording_sha256":      TruncateRunes(strings.TrimSpace(sha256Hex), 64),
		"recording_size_bytes":  sizeBytes,
		"recording_expires_at":  expiresAt,
		"updated_at":            time.Now(),
	}
	res := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&Call{}).
		Where("tenant_id = ? AND call_id = ?", tenantID, callID).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// FindCallByRecording 按录音文件名查本租户话单（recording 存完整路径，按等值或
// “/文件名”结尾匹配），录音下载的归属校验用。file 里的 LIKE 通配符（_）已转义。
// 未命中返回 gorm.ErrRecordNotFound。
func (s *Store) FindCallByRecording(ctx context.Context, tenantID uint64, file string) (*Call, error) {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(file)
	var call Call
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND (recording = ? OR recording LIKE ? ESCAPE '\\')", tenantID, file, "%/"+escaped).
		First(&call).Error; err != nil {
		return nil, err
	}
	return &call, nil
}

// FindCallByRecordingAny 跨租户按录音文件名查话单（仅限平台管理员从归档存储读取录音）。
func (s *Store) FindCallByRecordingAny(ctx context.Context, file string) (*Call, error) {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(file)
	var call Call
	if err := dbscope.System(s.db.WithContext(ctx)).
		Where("recording = ? OR recording LIKE ? ESCAPE '\\'", file, "%/"+escaped).
		First(&call).Error; err != nil {
		return nil, err
	}
	return &call, nil
}

type ListCallsQuery struct {
	TenantID    uint64
	Status      string
	Caller      string
	AgentExt    string
	Disposition string
	// Number 号码双向匹配（caller 或 callee），CRM 客户通话记录用。
	Number   string
	Page     int
	PageSize int
}

func (s *Store) ListCalls(ctx context.Context, q ListCallsQuery) ([]Call, int64, error) {
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.PageSize <= 0 || q.PageSize > 200 {
		q.PageSize = 20
	}
	db := dbscope.Tenant(s.db.WithContext(ctx), q.TenantID).Model(&Call{}).Where("tenant_id = ?", q.TenantID)
	if q.Status != "" {
		db = db.Where("status = ?", q.Status)
	}
	if q.Disposition != "" {
		db = db.Where("disposition = ?", q.Disposition)
	}
	if q.Caller != "" {
		db = db.Where("caller LIKE ?", "%"+q.Caller+"%")
	}
	if q.AgentExt != "" {
		db = db.Where("agent_ext = ?", q.AgentExt)
	}
	if q.Number != "" {
		like := "%" + q.Number + "%"
		db = db.Where("caller LIKE ? OR callee LIKE ?", like, like)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var list []Call
	err := db.Order("id DESC").Offset((q.Page - 1) * q.PageSize).Limit(q.PageSize).Find(&list).Error
	return list, total, err
}

// EnsureTenant maps zero to the default tenant, matching im-service semantics.
func EnsureTenant(id uint64) uint64 {
	if id == 0 {
		return 1
	}
	return id
}

// TruncateRunes truncates s to at most max Unicode runes without splitting multi-byte UTF-8 sequences.
func TruncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	count := 0
	for i := range s {
		if count == max {
			return s[:i]
		}
		count++
	}
	return s
}

// ---- 录音转写质检 ----

// CCTranscript 录音 ASR 转写结果（按 call_id 唯一）。Segments 存整段 JSON
// （分段/时间戳，可空），Text 是纯文本；Status pending|done|failed。
type CCTranscript struct {
	ID        uint64    `gorm:"primaryKey" json:"id"`
	TenantID  uint64    `gorm:"not null;default:1;index" json:"tenant_id"`
	CallID    string    `gorm:"size:64;uniqueIndex" json:"call_id"`
	Text      string    `gorm:"type:text" json:"text"`
	Segments  string    `gorm:"type:jsonb" json:"segments,omitempty"`
	Status    string    `gorm:"size:16" json:"status"`
	Error     string    `gorm:"size:512" json:"error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (CCTranscript) TableName() string { return "cc_transcripts" }

// BeforeSave normalizes empty jsonb Segments to "[]" so PostgreSQL never rejects "" with 22P02.
func (t *CCTranscript) BeforeSave(_ *gorm.DB) error {
	if strings.TrimSpace(t.Segments) == "" {
		t.Segments = "[]"
	}
	return nil
}

// CCQcKeyword 质检关键词库。Type "forbidden"（违禁词，命中扣分）或
// "required"（必说话术，缺失扣分）。(tenant_id, word) 租户内唯一。
type CCQcKeyword struct {
	ID        uint64    `gorm:"primaryKey" json:"id"`
	TenantID  uint64    `gorm:"not null;default:1;index;uniqueIndex:uk_cc_qc_keyword_tenant_word" json:"tenant_id"`
	Word      string    `gorm:"size:128;uniqueIndex:uk_cc_qc_keyword_tenant_word" json:"word"`
	Type      string    `gorm:"size:16" json:"type"`
	Remark    string    `gorm:"size:256" json:"remark"`
	CreatedAt time.Time `json:"created_at"`
}

func (CCQcKeyword) TableName() string { return "cc_qc_keywords" }

// CCQcResult 一通电话的质检结论（按 call_id 唯一）。Hits 存命中明细 JSON
// 数组 [{word,type,count}]；支持可选 LLM 语义质检与话者分离分析。
type CCQcResult struct {
	ID                  uint64 `gorm:"primaryKey" json:"id"`
	TenantID            uint64 `gorm:"not null;default:1;index" json:"tenant_id"`
	CallID              string `gorm:"size:64;uniqueIndex" json:"call_id"`
	Score               int    `json:"score"`
	Hits                string `gorm:"type:jsonb" json:"hits"`
	QcMode              string `gorm:"size:32;default:'keyword'" json:"qc_mode"`
	LLMScore            *int   `json:"llm_score,omitempty"`
	LLMSummary          string `gorm:"type:text" json:"llm_summary,omitempty"`
	SpeakerAnalysisJSON string `gorm:"type:jsonb" json:"speaker_analysis,omitempty"`
	// 人工复核打分卡 & 坐席申诉闭环
	ReviewStatus  string     `gorm:"size:16;not null;default:'unreviewed'" json:"review_status"`
	ManualScore   *int       `json:"manual_score,omitempty"`
	ScorecardJSON string     `gorm:"type:jsonb;not null;default:'{}'" json:"scorecard,omitempty"`
	ReviewComment string     `gorm:"type:text;not null;default:''" json:"review_comment,omitempty"`
	ReviewedBy    uint64     `gorm:"not null;default:0" json:"reviewed_by,omitempty"`
	ReviewedAt    *time.Time `json:"reviewed_at,omitempty"`
	AppealReason  string     `gorm:"type:text;not null;default:''" json:"appeal_reason,omitempty"`
	AppealedBy    uint64     `gorm:"not null;default:0" json:"appealed_by,omitempty"`
	AppealedAt    *time.Time `json:"appealed_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

func (CCQcResult) TableName() string { return "cc_qc_results" }

// BeforeSave normalizes empty jsonb columns so PostgreSQL never rejects "" with 22P02.
func (r *CCQcResult) BeforeSave(_ *gorm.DB) error {
	if strings.TrimSpace(r.Hits) == "" {
		r.Hits = "[]"
	}
	if strings.TrimSpace(r.SpeakerAnalysisJSON) == "" {
		r.SpeakerAnalysisJSON = "{}"
	}
	if strings.TrimSpace(r.ScorecardJSON) == "" {
		r.ScorecardJSON = "{}"
	}
	if strings.TrimSpace(r.ReviewStatus) == "" {
		r.ReviewStatus = "unreviewed"
	}
	return nil
}

// UpsertTranscript 按 call_id 幂等写入转写（重跑覆盖旧结果；并发唯一冲突自动重试）。
func (s *Store) UpsertTranscript(ctx context.Context, t *CCTranscript) error {
	if strings.TrimSpace(t.Segments) == "" {
		t.Segments = "[]"
	}
	for attempt := 0; attempt < 3; attempt++ {
		var existing CCTranscript
		err := dbscope.Tenant(s.db.WithContext(ctx), t.TenantID).Where("call_id = ?", t.CallID).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			t.ID = 0
			cerr := dbscope.Tenant(s.db.WithContext(ctx), t.TenantID).Create(t).Error
			if cerr == nil {
				return nil
			}
			if isUniqueViolation(cerr) {
				continue
			}
			return cerr
		}
		if err != nil {
			return err
		}
		t.ID = existing.ID
		t.CreatedAt = existing.CreatedAt
		return dbscope.Tenant(s.db.WithContext(ctx), t.TenantID).Save(t).Error
	}
	return fmt.Errorf("upsert transcript %s: concurrent conflict retry exhausted", t.CallID)
}

// GetTranscript 单查转写（未命中返回 gorm.ErrRecordNotFound）。
func (s *Store) GetTranscript(ctx context.Context, tenantID uint64, callID string) (*CCTranscript, error) {
	var t CCTranscript
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Where("tenant_id = ? AND call_id = ?", tenantID, callID).First(&t).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

// ListKeywords 列关键词库（按类型、创建时间）。
func (s *Store) ListKeywords(ctx context.Context, tenantID uint64) ([]CCQcKeyword, error) {
	var list []CCQcKeyword
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Where("tenant_id = ?", tenantID).
		Order("type ASC, id DESC").Limit(500).Find(&list).Error
	return list, err
}

func (s *Store) CreateKeyword(ctx context.Context, k *CCQcKeyword) error {
	return dbscope.Tenant(s.db.WithContext(ctx), k.TenantID).Create(k).Error
}

func (s *Store) DeleteKeyword(ctx context.Context, tenantID, id uint64) error {
	res := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&CCQcKeyword{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpsertQcResult 按 call_id 幂等写入质检结论（并发唯一冲突自动重试）。
func (s *Store) UpsertQcResult(ctx context.Context, r *CCQcResult) error {
	if strings.TrimSpace(r.Hits) == "" {
		r.Hits = "[]"
	}
	if strings.TrimSpace(r.SpeakerAnalysisJSON) == "" {
		r.SpeakerAnalysisJSON = "{}"
	}
	for attempt := 0; attempt < 3; attempt++ {
		var existing CCQcResult
		err := dbscope.Tenant(s.db.WithContext(ctx), r.TenantID).Where("call_id = ?", r.CallID).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			r.ID = 0
			cerr := dbscope.Tenant(s.db.WithContext(ctx), r.TenantID).Create(r).Error
			if cerr == nil {
				return nil
			}
			if isUniqueViolation(cerr) {
				continue
			}
			return cerr
		}
		if err != nil {
			return err
		}
		r.ID = existing.ID
		r.CreatedAt = existing.CreatedAt
		return dbscope.Tenant(s.db.WithContext(ctx), r.TenantID).Save(r).Error
	}
	return fmt.Errorf("upsert qc result %s: concurrent conflict retry exhausted", r.CallID)
}

// GetQcResult 单查质检结论（异步任务完成后回传得分/命中用）。
// 未命中返回 gorm.ErrRecordNotFound。
func (s *Store) GetQcResult(ctx context.Context, tenantID uint64, callID string) (*CCQcResult, error) {
	var r CCQcResult
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ? AND call_id = ?", tenantID, callID).First(&r).Error; err != nil {
		return nil, err
	}
	return &r, nil
}

// QcResultRow 联表带出对应通话的基本字段，供质检结果列表展示与录音试听。
type QcResultRow struct {
	CCQcResult
	Caller      string `json:"caller"`
	Callee      string `json:"callee"`
	AgentExt    string `json:"agent_ext"`
	Recording   string `json:"recording"`
	DurationSec int    `json:"duration_sec"`
}

// QcResultFilter 质检结果列表筛选条件。
type QcResultFilter struct {
	Keyword      string
	MinScore     *int
	MaxScore     *int
	QcMode       string
	ReviewStatus string
	Page         int
	PageSize     int
}

// ListQcResults 分页列质检结果，联 cc_calls 带主叫/被叫/坐席。
func (s *Store) ListQcResults(ctx context.Context, tenantID uint64, page, pageSize int) ([]QcResultRow, int64, error) {
	return s.ListQcResultsFiltered(ctx, tenantID, QcResultFilter{Page: page, PageSize: pageSize})
}

// ListQcResultsFiltered 支持按关键词、评分区间与模式筛选质检结果。
func (s *Store) ListQcResultsFiltered(ctx context.Context, tenantID uint64, f QcResultFilter) ([]QcResultRow, int64, error) {
	if f.Page <= 0 {
		f.Page = 1
	}
	if f.PageSize <= 0 || f.PageSize > 200 {
		f.PageSize = 20
	}
	q := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Table("cc_qc_results").
		Joins("LEFT JOIN cc_calls ON cc_calls.call_id = cc_qc_results.call_id").
		Where("cc_qc_results.tenant_id = ?", tenantID)
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("(cc_qc_results.call_id LIKE ? OR cc_calls.caller LIKE ? OR cc_calls.callee LIKE ? OR cc_calls.agent_ext LIKE ? OR cc_qc_results.llm_summary LIKE ?)",
			like, like, like, like, like)
	}
	if f.MinScore != nil {
		q = q.Where("cc_qc_results.score >= ?", *f.MinScore)
	}
	if f.MaxScore != nil {
		q = q.Where("cc_qc_results.score <= ?", *f.MaxScore)
	}
	if mode := strings.TrimSpace(f.QcMode); mode != "" {
		q = q.Where("cc_qc_results.qc_mode = ?", mode)
	}
	if rs := strings.TrimSpace(f.ReviewStatus); rs != "" {
		q = q.Where("cc_qc_results.review_status = ?", rs)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []QcResultRow
	err := q.
		Select("cc_qc_results.*, cc_calls.caller AS caller, cc_calls.callee AS callee, cc_calls.agent_ext AS agent_ext, cc_calls.recording AS recording, cc_calls.duration_sec AS duration_sec").
		Order("cc_qc_results.id DESC").
		Offset((f.Page - 1) * f.PageSize).Limit(f.PageSize).
		Scan(&rows).Error
	return rows, total, err
}

// FilterTenantRecordingFiles 从给定的候选录音文件名集合中筛选出归属指定租户的文件名。
// 按批次（每批 ≤50）在 cc_calls 上做有界精确/后缀匹配，打破单次拉取 1000 行上限，
// 租户拥有任意量级历史话单时仍能准确校验并隔离录音列表。
func (s *Store) FilterTenantRecordingFiles(ctx context.Context, tenantID uint64, names []string) (map[string]bool, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	out := make(map[string]bool)
	if len(names) == 0 {
		return out, nil
	}
	uniq := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, n := range names {
		base := filepath.Base(strings.TrimSpace(n))
		if base == "" || base == "." || seen[base] {
			continue
		}
		seen[base] = true
		uniq = append(uniq, base)
	}
	const chunkSize = 50
	escaper := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	for i := 0; i < len(uniq); i += chunkSize {
		end := i + chunkSize
		if end > len(uniq) {
			end = len(uniq)
		}
		chunk := uniq[i:end]
		conds := make([]string, 0, len(chunk))
		args := make([]any, 0, len(chunk)*2)
		for _, name := range chunk {
			conds = append(conds, "(recording = ? OR recording LIKE ? ESCAPE '\\')")
			args = append(args, name, "%/"+escaper.Replace(name))
		}
		var matched []string
		err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
			Model(&Call{}).
			Where("tenant_id = ? AND recording <> ''", tenantID).
			Where(strings.Join(conds, " OR "), args...).
			Limit(len(chunk)*4).
			Pluck("recording", &matched).Error
		if err != nil {
			return nil, err
		}
		for _, r := range matched {
			if base := filepath.Base(strings.TrimSpace(r)); base != "" && base != "." {
				out[base] = true
			}
		}
	}
	return out, nil
}

// ListTenantRecordingFiles 返回指定租户话单中出现过的录音文件 basename 集合（用于租户级录音列表隔离）。
func (s *Store) ListTenantRecordingFiles(ctx context.Context, tenantID uint64, limit int) (map[string]bool, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	var recs []string
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Model(&Call{}).
		Where("tenant_id = ? AND recording <> ''", tenantID).
		Order("id DESC").
		Limit(limit).
		Pluck("recording", &recs).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(recs))
	for _, r := range recs {
		if base := filepath.Base(strings.TrimSpace(r)); base != "" && base != "." {
			out[base] = true
		}
	}
	return out, nil
}

// ListTenantRecentCallIDs 返回指定租户最近通话的 call_id 集合（用于租户级实时通道过滤）。
func (s *Store) ListTenantRecentCallIDs(ctx context.Context, tenantID uint64, limit int) (map[string]bool, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var ids []string
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Model(&Call{}).
		Where("tenant_id = ?", tenantID).
		Order("id DESC").
		Limit(limit).
		Pluck("call_id", &ids).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			out[id] = true
		}
	}
	return out, nil
}
