package model

import "time"

// PersonalAccessToken stores SHA-256 hashed user API tokens (`gf_pat_*`).
type PersonalAccessToken struct {
	ID          uint64     `gorm:"primaryKey;autoIncrement" json:"id"`
	TenantID    uint       `gorm:"not null;default:1;index:idx_pat_user_active" json:"tenant_id"`
	UserID      uint       `gorm:"not null;index:idx_pat_user_active" json:"user_id"`
	Name        string     `gorm:"type:varchar(100);not null" json:"name"`
	TokenPrefix string     `gorm:"type:varchar(24);not null" json:"token_prefix"`
	TokenHash   string     `gorm:"type:varchar(64);not null;uniqueIndex" json:"-"`
	Scopes      string     `gorm:"type:text;not null;default:'*'" json:"scopes"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	LastUsedIP  string     `gorm:"type:varchar(64);not null;default:''" json:"last_used_ip"`
	RevokedAt   *time.Time `gorm:"index:idx_pat_user_active" json:"revoked_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func (PersonalAccessToken) TableName() string {
	return "personal_access_tokens"
}
