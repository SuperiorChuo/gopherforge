package localmodel

import (
	"encoding/json"
	"time"
)

const (
	AgentTriggerSchedule = "schedule"
	AgentTriggerCron     = "cron"
	AgentTriggerWebhook  = "webhook"
	AgentTriggerEvent    = "event"

	AgentEvalRunQueued    = "queued"
	AgentEvalRunRunning   = "running"
	AgentEvalRunCompleted = "completed"
	AgentEvalRunFailed    = "failed"
)

// AIAgentTrigger configures an automated schedule or webhook trigger that
// enqueues runs for a published Agent Kernel definition.
type AIAgentTrigger struct {
	ID              uint64     `gorm:"primaryKey" json:"id"`
	TenantID        uint       `gorm:"not null;default:1;index" json:"tenant_id"`
	AgentID         uint64     `gorm:"not null;index" json:"agent_id"`
	Name            string     `gorm:"size:120;not null" json:"name"`
	Description     string     `gorm:"size:255;not null;default:''" json:"description"`
	TriggerType     string     `gorm:"size:24;not null;default:'schedule'" json:"trigger_type"` // schedule | cron | webhook | event
	IntervalMinutes int        `gorm:"not null;default:60" json:"interval_minutes"`
	CronExpr        string     `gorm:"size:64;not null;default:''" json:"cron_expr,omitempty"`
	EventSource     string     `gorm:"size:64;not null;default:'';index" json:"event_source,omitempty"`
	PinnedVersionID *uint64    `json:"pinned_version_id,omitempty"`
	WebhookToken    string     `gorm:"size:96;not null;default:'';index" json:"webhook_token,omitempty"`
	InputTemplate   string     `gorm:"type:text;not null;default:''" json:"input_template"`
	Enabled         bool       `gorm:"not null;default:true" json:"enabled"`
	LastTriggeredAt *time.Time `json:"last_triggered_at,omitempty"`
	NextRunAt       *time.Time `json:"next_run_at,omitempty"`
	LastRunID       uint64     `gorm:"not null;default:0" json:"last_run_id,omitempty"`
	TriggerCount    int64      `gorm:"not null;default:0" json:"trigger_count"`
	CreatedBy       uint64     `gorm:"not null;default:0" json:"created_by"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (AIAgentTrigger) TableName() string { return "ai_agent_triggers" }

// AgentEvalCase is a single test case inside an Agent evaluation suite.
type AgentEvalCase struct {
	ID                string   `json:"id"`
	Name              string   `json:"name,omitempty"`
	Input             string   `json:"input"`
	ExpectedKeywords  []string `json:"expected_keywords,omitempty"`
	ForbiddenKeywords []string `json:"forbidden_keywords,omitempty"`
	ExpectedTools     []string `json:"expected_tools,omitempty"`
	ReferenceAnswer   string   `json:"reference_answer,omitempty"`
}

// AIAgentEvalSuite stores a reusable regression evaluation dataset for an Agent.
type AIAgentEvalSuite struct {
	ID          uint64          `gorm:"primaryKey" json:"id"`
	TenantID    uint            `gorm:"not null;default:1;index" json:"tenant_id"`
	AgentID     uint64          `gorm:"not null;index" json:"agent_id"`
	Name        string          `gorm:"size:120;not null" json:"name"`
	Description string          `gorm:"type:text;not null;default:''" json:"description"`
	CasesJSON         string          `gorm:"column:cases_json;type:text;not null;default:'[]'" json:"-"`
	Cases             []AgentEvalCase `gorm:"-" json:"cases"`
	PinnedVersionID   *uint64         `json:"pinned_version_id,omitempty"`
	DryRunSideEffects bool            `gorm:"not null;default:true" json:"dry_run_side_effects"`
	UseLLMJudge       bool            `gorm:"not null;default:false" json:"use_llm_judge"`
	CreatedBy         uint64          `gorm:"not null;default:0" json:"created_by"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

func (AIAgentEvalSuite) TableName() string { return "ai_agent_eval_suites" }

func (s *AIAgentEvalSuite) HydrateCases() {
	if s.CasesJSON == "" {
		s.Cases = []AgentEvalCase{}
		return
	}
	var cases []AgentEvalCase
	if err := json.Unmarshal([]byte(s.CasesJSON), &cases); err != nil || cases == nil {
		s.Cases = []AgentEvalCase{}
		return
	}
	s.Cases = cases
}

// AgentEvalCaseResult records the graded outcome of one eval case execution.
type AgentEvalCaseResult struct {
	CaseID           string   `json:"case_id"`
	CaseName         string   `json:"case_name,omitempty"`
	RunID            uint64   `json:"run_id,omitempty"`
	Input            string   `json:"input"`
	Output           string   `json:"output"`
	Passed           bool     `json:"passed"`
	Score            int      `json:"score"` // 0-100
	LatencyMs        int64    `json:"latency_ms"`
	TotalTokens      int64    `json:"total_tokens"`
	MatchedKeywords  []string `json:"matched_keywords,omitempty"`
	MissingKeywords  []string `json:"missing_keywords,omitempty"`
	HitForbidden     []string `json:"hit_forbidden,omitempty"`
	UsedTools        []string `json:"used_tools,omitempty"`
	MissingTools     []string `json:"missing_tools,omitempty"`
	JudgeScore       int      `json:"judge_score,omitempty"`
	JudgeReason      string   `json:"judge_reason,omitempty"`
	JudgeMode        string   `json:"judge_mode,omitempty"`
	Error            string   `json:"error,omitempty"`
}

// AIAgentEvalRun stores one batch regression evaluation run and its per-case report.
type AIAgentEvalRun struct {
	ID           uint64                `gorm:"primaryKey" json:"id"`
	TenantID     uint                  `gorm:"not null;default:1;index" json:"tenant_id"`
	SuiteID      uint64                `gorm:"not null;index" json:"suite_id"`
	AgentID      uint64                `gorm:"not null;index" json:"agent_id"`
	VersionID    uint64                `gorm:"not null;default:0" json:"version_id"`
	Status       string                `gorm:"size:24;not null;default:'running'" json:"status"`
	TotalCases   int                   `gorm:"not null;default:0" json:"total_cases"`
	PassedCases  int                   `gorm:"not null;default:0" json:"passed_cases"`
	PassRate     float64               `gorm:"not null;default:0" json:"pass_rate"`
	AvgLatencyMs   int64                 `gorm:"not null;default:0" json:"avg_latency_ms"`
	TotalTokens    int64                 `gorm:"not null;default:0" json:"total_tokens"`
	DryRun         bool                  `gorm:"not null;default:false" json:"dry_run"`
	AvgJudgeScore  float64               `gorm:"not null;default:0" json:"avg_judge_score,omitempty"`
	LeaseOwner     string                `gorm:"size:128;not null;default:''" json:"-"`
	LeaseExpiresAt *time.Time            `json:"lease_expires_at,omitempty"`
	Attempt        int                   `gorm:"not null;default:0" json:"attempt,omitempty"`
	ResultsJSON    string                `gorm:"column:results_json;type:text;not null;default:'[]'" json:"-"`
	Results      []AgentEvalCaseResult `gorm:"-" json:"results"`
	ErrorMsg     string                `gorm:"type:text;not null;default:''" json:"error_msg,omitempty"`
	CreatedBy    uint64                `gorm:"not null;default:0" json:"created_by"`
	StartedAt    time.Time             `json:"started_at"`
	FinishedAt   *time.Time            `json:"finished_at,omitempty"`
	CreatedAt    time.Time             `json:"created_at"`
}

func (AIAgentEvalRun) TableName() string { return "ai_agent_eval_runs" }

func (r *AIAgentEvalRun) HydrateResults() {
	if r.ResultsJSON == "" {
		r.Results = []AgentEvalCaseResult{}
		return
	}
	var res []AgentEvalCaseResult
	if err := json.Unmarshal([]byte(r.ResultsJSON), &res); err != nil || res == nil {
		r.Results = []AgentEvalCaseResult{}
		return
	}
	r.Results = res
}
