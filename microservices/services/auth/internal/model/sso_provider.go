package localmodel

import "time"

// Supported external SSO identity provider types.
const (
	SSOProviderOIDC     = "oidc"
	SSOProviderWeCom    = "wecom"
	SSOProviderFeishu   = "feishu"
	SSOProviderDingTalk = "dingtalk"
	SSOProviderGitHub   = "github"
	SSOProviderGoogle   = "google"
	SSOProviderKeycloak = "keycloak"
	SSOProviderOkta     = "okta"
)

// AuthIdentityProvider stores a tenant-scoped external OIDC/OAuth2 Identity Provider.
// ClientSecretEnc is encrypted at rest via authsecret and never returned in API JSON.
type AuthIdentityProvider struct {
	ID              uint            `gorm:"primaryKey" json:"id"`
	TenantID        uint            `gorm:"not null;default:1;index;uniqueIndex:ux_auth_identity_providers_tenant_slug,priority:1" json:"tenant_id"`
	Slug            string          `gorm:"size:64;not null;uniqueIndex:ux_auth_identity_providers_tenant_slug,priority:2" json:"slug"`
	Name            string          `gorm:"size:128;not null" json:"name"`
	ProviderType    string          `gorm:"size:32;not null;default:'oidc'" json:"provider_type"`
	Enabled         bool            `gorm:"not null;default:true" json:"enabled"`
	IssuerURL       string          `gorm:"size:512;not null;default:''" json:"issuer_url"`
	AuthURL         string          `gorm:"size:512;not null;default:''" json:"auth_url"`
	TokenURL        string          `gorm:"size:512;not null;default:''" json:"token_url"`
	UserinfoURL     string          `gorm:"size:512;not null;default:''" json:"userinfo_url"`
	JWKSURL         string          `gorm:"size:512;not null;default:''" json:"jwks_url"`
	ClientID        string          `gorm:"size:255;not null;default:''" json:"client_id"`
	ClientSecretEnc string          `gorm:"type:text;not null;default:''" json:"-"`
	Scopes          string          `gorm:"type:text;not null;default:'openid profile email'" json:"scopes"`
	JITEnabled      bool            `gorm:"not null;default:false" json:"jit_enabled"`
	DefaultRoleID   uint            `gorm:"not null;default:0" json:"default_role_id"`
	RoleMappingJSON map[string]uint `gorm:"type:jsonb;serializer:json" json:"role_mapping_json"`
	Icon            string          `gorm:"size:128;not null;default:''" json:"icon"`
	SortOrder       int             `gorm:"not null;default:0" json:"sort_order"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

func (AuthIdentityProvider) TableName() string { return "auth_identity_providers" }
