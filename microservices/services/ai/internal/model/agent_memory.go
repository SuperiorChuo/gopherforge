package localmodel

import "time"

// AgentMemory scopes for long-term durable Agent memory.
const (
	AgentMemoryScopeUser   = "user"
	AgentMemoryScopeAgent  = "agent"
	AgentMemoryScopeTenant = "tenant"
)

// AgentMemory stores durable long-term facts, preferences, and procedures
// scoped to user, agent, or tenant for semantic + lexical recall across runs.
type AgentMemory struct {
	ID                uint64    `gorm:"primaryKey" json:"id"`
	TenantID          uint      `gorm:"column:tenant_id;not null;index:idx_agent_mem_scope" json:"tenant_id"`
	Scope             string    `gorm:"column:scope;size:16;not null;index:idx_agent_mem_scope" json:"scope"`
	UserID            uint64    `gorm:"column:user_id;not null;default:0;index:idx_agent_mem_scope" json:"user_id"`
	AgentDefinitionID uint64    `gorm:"column:agent_definition_id;not null;default:0;index:idx_agent_mem_scope" json:"agent_definition_id"`
	Category          string    `gorm:"column:category;size:32;not null;default:'fact'" json:"category"`
	Content           string    `gorm:"column:content;type:text;not null" json:"content"`
	Importance        int       `gorm:"column:importance;not null;default:5" json:"importance"`
	SourceRunID       *uint64   `gorm:"column:source_run_id" json:"source_run_id,omitempty"`
	EmbeddingJSON     []float32 `gorm:"column:embedding_json;type:json;serializer:json" json:"-"`
	CreatedAt         time.Time `gorm:"column:created_at" json:"created_at"`
	UpdatedAt         time.Time `gorm:"column:updated_at" json:"updated_at"`
}

func (AgentMemory) TableName() string { return "agent_memories" }
