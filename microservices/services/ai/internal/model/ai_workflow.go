package localmodel

import (
	"encoding/json"
	"time"
)

const (
	WorkflowStatusDraft     = "draft"
	WorkflowStatusPublished = "published"
	WorkflowStatusArchived  = "archived"

	WorkflowNodeStart     = "start"
	WorkflowNodeAgent     = "agent"
	WorkflowNodeTool      = "tool"
	WorkflowNodeCondition = "condition"
	WorkflowNodeHITL      = "hitl"
	WorkflowNodeSubflow   = "subflow"
	WorkflowNodeEnd       = "end"

	WorkflowRunRunning     = "running"
	WorkflowRunWaitingHITL = "waiting_hitl"
	WorkflowRunSucceeded   = "succeeded"
	WorkflowRunFailed      = "failed"
	WorkflowRunCancelled   = "cancelled"
)

// WorkflowNode defines one vertex in an AI DAG workflow graph.
type WorkflowNode struct {
	ID     string         `json:"id"`
	Type   string         `json:"type"` // start | agent | tool | condition | hitl | subflow | end
	Label  string         `json:"label"`
	X      float64        `json:"x"`
	Y      float64        `json:"y"`
	Config map[string]any `json:"config,omitempty"`
}

// WorkflowEdge connects two vertices with an optional branch condition label
// (e.g. "true", "false", "approved", "rejected", or empty for default).
type WorkflowEdge struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Target string `json:"target"`
	Label  string `json:"label,omitempty"`
}

// AIWorkflow stores a reusable, tenant-scoped AI DAG workflow definition.
type AIWorkflow struct {
	ID          uint64         `gorm:"primaryKey" json:"id"`
	TenantID    uint           `gorm:"not null;default:1;index" json:"tenant_id"`
	Name        string         `gorm:"size:120;not null" json:"name"`
	Description string         `gorm:"type:text;not null;default:''" json:"description"`
	Status      string         `gorm:"size:24;not null;default:'draft'" json:"status"`
	Version     int            `gorm:"not null;default:1" json:"version"`
	NodesJSON   string         `gorm:"column:nodes_json;type:text;not null;default:'[]'" json:"-"`
	EdgesJSON   string         `gorm:"column:edges_json;type:text;not null;default:'[]'" json:"-"`
	Nodes       []WorkflowNode `gorm:"-" json:"nodes"`
	Edges       []WorkflowEdge `gorm:"-" json:"edges"`
	CreatedBy   uint64         `gorm:"not null;default:0" json:"created_by"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

func (AIWorkflow) TableName() string { return "ai_workflows" }

func (w *AIWorkflow) HydrateGraph() {
	w.Nodes = []WorkflowNode{}
	w.Edges = []WorkflowEdge{}
	if w.NodesJSON != "" {
		var nodes []WorkflowNode
		if err := json.Unmarshal([]byte(w.NodesJSON), &nodes); err == nil && nodes != nil {
			w.Nodes = nodes
		}
	}
	if w.EdgesJSON != "" {
		var edges []WorkflowEdge
		if err := json.Unmarshal([]byte(w.EdgesJSON), &edges); err == nil && edges != nil {
			w.Edges = edges
		}
	}
}

// WorkflowNodeTrace captures per-node execution telemetry inside an AIWorkflowRun.
type WorkflowNodeTrace struct {
	NodeID     string     `json:"node_id"`
	NodeType   string     `json:"node_type"`
	Label      string     `json:"label,omitempty"`
	Status     string     `json:"status"` // running | waiting_hitl | succeeded | failed
	Input      string     `json:"input,omitempty"`
	Output     string     `json:"output,omitempty"`
	Error      string     `json:"error,omitempty"`
	AgentRunID uint64     `json:"agent_run_id,omitempty"`
	DurationMs int64      `json:"duration_ms"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// AIWorkflowRun persists the execution state, HITL pause point, and node trace
// ledger for one AI DAG workflow execution.
type AIWorkflowRun struct {
	ID              uint64              `gorm:"primaryKey" json:"id"`
	TenantID        uint                `gorm:"not null;default:1;index" json:"tenant_id"`
	WorkflowID      uint64              `gorm:"not null;index" json:"workflow_id"`
	WorkflowVersion int                 `gorm:"not null;default:1" json:"workflow_version"`
	Status          string              `gorm:"size:24;not null;default:'running'" json:"status"`
	InputJSON       string              `gorm:"column:input_json;type:text;not null;default:'{}'" json:"input_json"`
	ContextJSON     string              `gorm:"column:context_json;type:text;not null;default:'{}'" json:"context_json"`
	CurrentNodeID   string              `gorm:"size:64;not null;default:''" json:"current_node_id,omitempty"`
	NodeTracesJSON  string              `gorm:"column:node_traces_json;type:text;not null;default:'[]'" json:"-"`
	NodeTraces      []WorkflowNodeTrace `gorm:"-" json:"node_traces"`
	Output          string              `gorm:"type:text;not null;default:''" json:"output"`
	ErrorMsg        string              `gorm:"type:text;not null;default:''" json:"error_msg,omitempty"`
	CreatedBy       uint64              `gorm:"not null;default:0" json:"created_by"`
	StartedAt       time.Time           `json:"started_at"`
	FinishedAt      *time.Time          `json:"finished_at,omitempty"`
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
}

func (AIWorkflowRun) TableName() string { return "ai_workflow_runs" }

func (r *AIWorkflowRun) HydrateTraces() {
	r.NodeTraces = []WorkflowNodeTrace{}
	if r.NodeTracesJSON != "" {
		var traces []WorkflowNodeTrace
		if err := json.Unmarshal([]byte(r.NodeTracesJSON), &traces); err == nil && traces != nil {
			r.NodeTraces = traces
		}
	}
}
