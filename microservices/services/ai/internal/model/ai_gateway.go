package localmodel

import "time"

// AIApiKey represents a tenant-scoped external API key (sk-gf-*) for the
// OpenAI-compatible AI Gateway and programmatic Agent Run API.
type AIApiKey struct {
	ID             uint64     `gorm:"primaryKey" json:"id"`
	TenantID       uint       `gorm:"column:tenant_id;not null;default:1;index:idx_ai_api_keys_tenant" json:"tenant_id"`
	UserID         uint       `gorm:"column:user_id;not null;default:0" json:"user_id"`
	Name           string     `gorm:"column:name;size:120;not null" json:"name"`
	KeyPrefix      string     `gorm:"column:key_prefix;size:24;not null" json:"key_prefix"`
	KeyHash        string     `gorm:"column:key_hash;size:64;not null;uniqueIndex:uk_ai_api_keys_hash" json:"-"`
	Scopes         string     `gorm:"column:scopes;type:text;not null;default:'chat,embeddings,models,agents'" json:"scopes"`
	AllowedModels  []string   `gorm:"column:allowed_models;type:json;serializer:json" json:"allowed_models"`
	AllowedAgents  []uint64   `gorm:"column:allowed_agents;type:json;serializer:json" json:"allowed_agents"`
	RPMLimit       int        `gorm:"column:rpm_limit;not null;default:60" json:"rpm_limit"`
	TPMLimit       int        `gorm:"column:tpm_limit;not null;default:0" json:"tpm_limit"`
	MonthlyBudget  float64    `gorm:"column:monthly_budget;type:decimal(10,2);not null;default:0" json:"monthly_budget"`
	SpentThisMonth float64    `gorm:"column:spent_this_month;type:decimal(10,4);not null;default:0" json:"spent_this_month"`
	SpentMonth     string     `gorm:"column:spent_month;size:7;not null;default:''" json:"spent_month"`
	WebhookURL     string     `gorm:"column:webhook_url;type:text;not null;default:''" json:"webhook_url,omitempty"`
	WebhookSecret  string     `gorm:"column:webhook_secret;type:text;not null;default:''" json:"-"`
	ExpiresAt      *time.Time `gorm:"column:expires_at" json:"expires_at,omitempty"`
	LastUsedAt     *time.Time `gorm:"column:last_used_at" json:"last_used_at,omitempty"`
	RevokedAt      *time.Time `gorm:"column:revoked_at" json:"revoked_at,omitempty"`
	CreatedAt      time.Time  `gorm:"column:created_at" json:"created_at"`
	UpdatedAt      time.Time  `gorm:"column:updated_at" json:"updated_at"`
}

func (AIApiKey) TableName() string { return "ai_api_keys" }
