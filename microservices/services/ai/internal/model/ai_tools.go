package localmodel

import "time"

// MCPToolCacheItem caches one tool discovered from a remote MCP server via tools/list,
// including optional MCP ToolAnnotations hints for read-only / approval classification.
type MCPToolCacheItem struct {
	Name            string         `json:"name"`
	ToolKey         string         `json:"tool_key"`
	Description     string         `json:"description"`
	InputSchema     map[string]any `json:"input_schema"`
	ReadOnlyHint    bool           `json:"read_only_hint,omitempty"`
	DestructiveHint *bool          `json:"destructive_hint,omitempty"`
	IdempotentHint  bool           `json:"idempotent_hint,omitempty"`
	OpenWorldHint   *bool          `json:"open_world_hint,omitempty"`
}

// AIMCPServer stores a tenant's external MCP (Model Context Protocol) server configuration.
type AIMCPServer struct {
	ID           uint               `gorm:"primaryKey" json:"id"`
	TenantID     uint               `gorm:"not null;default:1;index" json:"tenant_id"`
	Name         string             `gorm:"size:120;not null" json:"name"`
	Transport    string             `gorm:"size:32;not null;default:'streamable_http'" json:"transport"`
	Endpoint     string             `gorm:"type:text;not null" json:"endpoint"`
	HeadersJSON  string             `gorm:"type:text;not null;default:'{}'" json:"headers_json"`
	AuthToken    string             `gorm:"type:text;not null;default:''" json:"auth_token,omitempty"`
	AuthTokenIV  string             `gorm:"size:32;not null;default:''" json:"-"`
	Enabled      bool               `gorm:"not null;default:true" json:"enabled"`
	CachedTools  []MCPToolCacheItem `gorm:"type:json;serializer:json" json:"cached_tools"`
	LastSyncedAt *time.Time         `json:"last_synced_at,omitempty"`
	LastError    string             `gorm:"type:text;not null;default:''" json:"last_error,omitempty"`
	CreatedBy    uint               `gorm:"default:0" json:"created_by"`
	CreatedAt    time.Time          `json:"created_at"`
	UpdatedAt    time.Time          `json:"updated_at"`
}

// TableName maps AIMCPServer onto ai_mcp_servers.
func (AIMCPServer) TableName() string {
	return "ai_mcp_servers"
}

// AICustomTool stores a tenant-defined HTTP/Webhook tool callable by Agents
// under SSRF protection and HITL approval rules.
type AICustomTool struct {
	ID               uint           `gorm:"primaryKey" json:"id"`
	TenantID         uint           `gorm:"not null;default:1;index" json:"tenant_id"`
	Name             string         `gorm:"size:64;not null" json:"name"`
	Description      string         `gorm:"type:text;not null;default:''" json:"description"`
	Method           string         `gorm:"size:16;not null;default:'POST'" json:"method"`
	Endpoint         string         `gorm:"type:text;not null" json:"endpoint"`
	HeadersJSON      string         `gorm:"type:text;not null;default:'{}'" json:"headers_json"`
	InputSchema      map[string]any `gorm:"type:json;serializer:json" json:"input_schema"`
	TimeoutSec       int            `gorm:"not null;default:15" json:"timeout_sec"`
	RequiresApproval bool           `gorm:"not null" json:"requires_approval"`
	Enabled          bool           `gorm:"not null" json:"enabled"`
	CreatedBy        uint           `gorm:"default:0" json:"created_by"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

// TableName maps AICustomTool onto ai_custom_tools.
func (AICustomTool) TableName() string {
	return "ai_custom_tools"
}
