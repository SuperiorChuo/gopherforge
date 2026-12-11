package localmodel

import "time"

// UserWebAuthnCredential persists a user's registered Passkey / FIDO2 credential.
// CredentialID is base64url-encoded without padding for portable index lookup.
type UserWebAuthnCredential struct {
	ID              uint       `gorm:"primaryKey" json:"id"`
	TenantID        uint       `gorm:"not null;default:1;index" json:"tenant_id"`
	UserID          uint       `gorm:"not null;index" json:"user_id"`
	CredentialID    string     `gorm:"size:512;not null;uniqueIndex" json:"credential_id"`
	PublicKey       []byte     `gorm:"not null" json:"-"`
	AttestationType string     `gorm:"size:64;not null;default:''" json:"attestation_type"`
	AAGUID          string     `gorm:"column:aaguid;size:64;not null;default:''" json:"aaguid"`
	SignCount       uint32     `gorm:"not null;default:0" json:"sign_count"`
	CloneWarning    bool       `gorm:"not null;default:false" json:"clone_warning"`
	Transports      string     `gorm:"type:text;not null;default:'[]'" json:"transports"`
	BackupEligible  bool       `gorm:"not null;default:false" json:"backup_eligible"`
	BackupState     bool       `gorm:"not null;default:false" json:"backup_state"`
	Name            string     `gorm:"size:128;not null;default:''" json:"name"`
	LastUsedAt      *time.Time `json:"last_used_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (UserWebAuthnCredential) TableName() string { return "user_webauthn_credentials" }
