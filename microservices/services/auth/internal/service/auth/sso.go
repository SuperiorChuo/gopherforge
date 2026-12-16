package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/auth/internal/config"
	authdao "github.com/go-admin-kit/services/auth/internal/dao/auth"
	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/observability"
	gojwt "github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgconn"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const (
	ssoStateTTL             = 10 * time.Minute
	ssoStateKeyPrefix       = "sso:state:"
	ssoHTTPMaxBodyBytes     = 1 << 20 // 1 MiB cap for discovery/token/userinfo/JWKS responses
	ssoHTTPTimeout          = 10 * time.Second
	ssoMaxRedirects         = 3
)

var (
	ErrSSOProviderNotFound  = errors.New("sso identity provider not found")
	ErrSSOProviderDisabled  = errors.New("sso identity provider is disabled")
	ErrSSOProviderDuplicate = errors.New("sso provider slug already exists in tenant")
	ErrSSOStateInvalid      = errors.New("sso state is invalid or expired")
	ErrSSOJITDisabled       = errors.New("account not found and automatic user provisioning (JIT) is disabled")
	ErrSSOUnsafeURL         = errors.New("external URL blocked by SSRF security policy")
	ErrSSOTokenExchange     = errors.New("failed to exchange authorization code with identity provider")
	ErrSSOIdentityInvalid   = errors.New("identity provider returned incomplete or invalid user identity")
)

var ssoSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,47}$`)

// SSOValidationError represents a user-facing validation failure on SSO configuration or login.
type SSOValidationError struct {
	Message string
}

func (e SSOValidationError) Error() string { return e.Message }

// SSOProviderPreset describes pre-populated defaults for common enterprise IdPs.
type SSOProviderPreset struct {
	ProviderType string `json:"provider_type"`
	Label        string `json:"label"`
	IssuerURL    string `json:"issuer_url"`
	AuthURL      string `json:"auth_url"`
	TokenURL     string `json:"token_url"`
	UserinfoURL  string `json:"userinfo_url"`
	JWKSURL      string `json:"jwks_url"`
	Scopes       string `json:"scopes"`
	Icon         string `json:"icon"`
	SupportsOIDC bool   `json:"supports_oidc"`
}

// SSOProviderPresets returns built-in IdP templates.
func SSOProviderPresets() []SSOProviderPreset {
	return []SSOProviderPreset{
		{
			ProviderType: localmodel.SSOProviderOIDC,
			Label:        "通用 OIDC / OAuth2",
			Scopes:       "openid profile email",
			Icon:         "safety",
			SupportsOIDC: true,
		},
		{
			ProviderType: localmodel.SSOProviderWeCom,
			Label:        "企业微信",
			AuthURL:      "https://login.work.weixin.qq.com/wwlogin/sso/login",
			TokenURL:     "https://qyapi.weixin.qq.com/cgi-bin/gettoken",
			UserinfoURL:  "https://qyapi.weixin.qq.com/cgi-bin/auth/getuserinfo",
			Scopes:       "snsapi_base",
			Icon:         "wechat",
		},
		{
			ProviderType: localmodel.SSOProviderFeishu,
			Label:        "飞书",
			AuthURL:      "https://open.feishu.cn/open-apis/authen/v1/authorize",
			TokenURL:     "https://open.feishu.cn/open-apis/authen/v2/oauth/token",
			UserinfoURL:  "https://open.feishu.cn/open-apis/authen/v1/user_info",
			Scopes:       "contact:user.email:readonly",
			Icon:         "send",
		},
		{
			ProviderType: localmodel.SSOProviderDingTalk,
			Label:        "钉钉",
			AuthURL:      "https://login.dingtalk.com/oauth2/auth",
			TokenURL:     "https://api.dingtalk.com/v1.0/oauth2/userAccessToken",
			UserinfoURL:  "https://api.dingtalk.com/v1.0/contact/users/me",
			Scopes:       "openid corpid",
			Icon:         "message",
		},
		{
			ProviderType: localmodel.SSOProviderGitHub,
			Label:        "GitHub",
			AuthURL:      "https://github.com/login/oauth/authorize",
			TokenURL:     "https://github.com/login/oauth/access_token",
			UserinfoURL:  "https://api.github.com/user",
			Scopes:       "read:user user:email",
			Icon:         "github",
		},
		{
			ProviderType: localmodel.SSOProviderGoogle,
			Label:        "Google",
			IssuerURL:    "https://accounts.google.com",
			AuthURL:      "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:     "https://oauth2.googleapis.com/token",
			UserinfoURL:  "https://openidconnect.googleapis.com/v1/userinfo",
			JWKSURL:      "https://www.googleapis.com/oauth2/v3/certs",
			Scopes:       "openid profile email",
			Icon:         "global",
			SupportsOIDC: true,
		},
		{
			ProviderType: localmodel.SSOProviderKeycloak,
			Label:        "Keycloak",
			Scopes:       "openid profile email",
			Icon:         "secured",
			SupportsOIDC: true,
		},
		{
			ProviderType: localmodel.SSOProviderOkta,
			Label:        "Okta",
			Scopes:       "openid profile email",
			Icon:         "safety",
			SupportsOIDC: true,
		},
	}
}

var allowedSSOProviderTypes = map[string]bool{
	localmodel.SSOProviderOIDC:     true,
	localmodel.SSOProviderWeCom:    true,
	localmodel.SSOProviderFeishu:   true,
	localmodel.SSOProviderDingTalk: true,
	localmodel.SSOProviderGitHub:   true,
	localmodel.SSOProviderGoogle:   true,
	localmodel.SSOProviderKeycloak: true,
	localmodel.SSOProviderOkta:     true,
}

// SSOProviderMutation carries admin create/update inputs.
type SSOProviderMutation struct {
	Slug              string          `json:"slug"`
	Name              string          `json:"name"`
	ProviderType      string          `json:"provider_type"`
	Enabled           *bool           `json:"enabled"`
	IssuerURL         string          `json:"issuer_url"`
	AuthURL           string          `json:"auth_url"`
	TokenURL          string          `json:"token_url"`
	UserinfoURL       string          `json:"userinfo_url"`
	JWKSURL           string          `json:"jwks_url"`
	ClientID          string          `json:"client_id"`
	ClientSecret      string          `json:"client_secret"`
	ClearClientSecret bool            `json:"clear_client_secret"`
	Scopes            string          `json:"scopes"`
	JITEnabled        bool            `json:"jit_enabled"`
	DefaultRoleID     uint            `json:"default_role_id"`
	RoleMappingJSON   map[string]uint `json:"role_mapping_json"`
	Icon              string          `json:"icon"`
	SortOrder         int             `json:"sort_order"`
}

// SSOProviderView is the sanitized admin response (never exposes client_secret).
type SSOProviderView struct {
	ID              uint            `json:"id"`
	TenantID        uint            `json:"tenant_id"`
	Slug            string          `json:"slug"`
	Name            string          `json:"name"`
	ProviderType    string          `json:"provider_type"`
	Enabled         bool            `json:"enabled"`
	IssuerURL       string          `json:"issuer_url"`
	AuthURL         string          `json:"auth_url"`
	TokenURL        string          `json:"token_url"`
	UserinfoURL     string          `json:"userinfo_url"`
	JWKSURL         string          `json:"jwks_url"`
	ClientID        string          `json:"client_id"`
	HasClientSecret bool            `json:"has_client_secret"`
	Scopes          string          `json:"scopes"`
	JITEnabled      bool            `json:"jit_enabled"`
	DefaultRoleID   uint            `json:"default_role_id"`
	RoleMappingJSON map[string]uint `json:"role_mapping_json"`
	Icon            string          `json:"icon"`
	SortOrder       int             `json:"sort_order"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

// PublicSSOProvider is returned to unauthenticated login screens.
type PublicSSOProvider struct {
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	ProviderType  string `json:"provider_type"`
	Icon          string `json:"icon"`
	AuthorizePath string `json:"authorize_path"`
	Legacy        bool   `json:"legacy,omitempty"`
}

// OIDCDiscoveryResult carries endpoints parsed from /.well-known/openid-configuration.
type OIDCDiscoveryResult struct {
	IssuerURL       string   `json:"issuer_url"`
	AuthURL         string   `json:"auth_url"`
	TokenURL        string   `json:"token_url"`
	UserinfoURL     string   `json:"userinfo_url"`
	JWKSURL         string   `json:"jwks_url"`
	ScopesSupported []string `json:"scopes_supported"`
}

// SSOAuthorizeResult is returned by BuildAuthorizeURLContext.
type SSOAuthorizeResult struct {
	AuthorizeURL string `json:"authorize_url"`
	State        string `json:"state"`
}

// SSOCallbackResult mirrors LoginResponse with provider context.
type SSOCallbackResult struct {
	User            model.User `json:"user"`
	AccessToken     string     `json:"access_token"`
	RefreshToken    string     `json:"refresh_token"`
	RequiresTOTP    bool       `json:"requires_totp"`
	TOTPChallengeID string     `json:"totp_challenge_id,omitempty"`
	ProviderSlug    string     `json:"provider_slug"`
	ProviderType    string     `json:"provider_type"`
	JITCreated      bool       `json:"jit_created,omitempty"`
}

type ssoStatePayload struct {
	TenantID     uint   `json:"tenant_id"`
	Slug         string `json:"slug"`
	CodeVerifier string `json:"code_verifier"`
	Nonce        string `json:"nonce"`
	CallbackURL  string `json:"callback_url"`
	CreatedAt    int64  `json:"created_at"`
}

type ssoMemoryStateEntry struct {
	payload   string
	expiresAt time.Time
}

// SSOService manages tenant external IdPs, OIDC Discovery, and SSO login callbacks.
type SSOService struct {
	providers    authdao.SSOProviderDAO
	userDAO      *authdao.UserDAO
	bindingDAO   authdao.OAuthBindingDAO
	inviteDAO    *authdao.InviteDAO
	redis        goredis.Cmdable
	httpClient   *http.Client // optional override for tests; nil uses strict SSRF-safe client
	allowPrivate bool         // test-only bypass for httptest loopback servers
	now          func() time.Time

	memMu     sync.Mutex
	memStates map[string]ssoMemoryStateEntry
}

func NewSSOServiceWithDB(db *gorm.DB, redis goredis.Cmdable) *SSOService {
	svc := &SSOService{
		providers:  authdao.NewSSOProviderDAO(db),
		userDAO:    authdao.NewUserDAO(db),
		bindingDAO: authdao.NewOAuthBindingDAO(db),
		inviteDAO:  authdao.NewInviteDAO(db),
		redis:      redis,
		now:        time.Now,
		memStates:  make(map[string]ssoMemoryStateEntry),
	}
	return svc
}

// WithHTTPClientForTest injects a custom HTTP client (and allows loopback/private
// addresses) strictly for unit tests using httptest.NewServer.
func (s *SSOService) WithHTTPClientForTest(client *http.Client) *SSOService {
	if s != nil {
		s.httpClient = client
		s.allowPrivate = true
	}
	return s
}

func (s *SSOService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func toSSOProviderView(p *localmodel.AuthIdentityProvider) SSOProviderView {
	roleMap := p.RoleMappingJSON
	if roleMap == nil {
		roleMap = map[string]uint{}
	}
	return SSOProviderView{
		ID:              p.ID,
		TenantID:        p.TenantID,
		Slug:            p.Slug,
		Name:            p.Name,
		ProviderType:    p.ProviderType,
		Enabled:         p.Enabled,
		IssuerURL:       p.IssuerURL,
		AuthURL:         p.AuthURL,
		TokenURL:        p.TokenURL,
		UserinfoURL:     p.UserinfoURL,
		JWKSURL:         p.JWKSURL,
		ClientID:        p.ClientID,
		HasClientSecret: strings.TrimSpace(p.ClientSecretEnc) != "",
		Scopes:          p.Scopes,
		JITEnabled:      p.JITEnabled,
		DefaultRoleID:   p.DefaultRoleID,
		RoleMappingJSON: roleMap,
		Icon:            p.Icon,
		SortOrder:       p.SortOrder,
		CreatedAt:       p.CreatedAt,
		UpdatedAt:       p.UpdatedAt,
	}
}

// ---------- Admin CRUD ----------

func (s *SSOService) ListAdminContext(ctx context.Context, keyword string, page, pageSize int) ([]SSOProviderView, int64, error) {
	items, total, err := s.providers.ListContext(ctx, strings.TrimSpace(keyword), page, pageSize)
	if err != nil {
		return nil, 0, err
	}
	out := make([]SSOProviderView, 0, len(items))
	for i := range items {
		out = append(out, toSSOProviderView(&items[i]))
	}
	return out, total, nil
}

func (s *SSOService) GetAdminContext(ctx context.Context, id uint) (*SSOProviderView, error) {
	item, err := s.providers.GetByIDContext(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrSSOProviderNotFound
	}
	if err != nil {
		return nil, err
	}
	view := toSSOProviderView(item)
	return &view, nil
}

func (s *SSOService) CreateContext(ctx context.Context, tenantID uint, m SSOProviderMutation) (*SSOProviderView, error) {
	if tenantID == 0 {
		tenantID = 1
	}
	if err := validateSSOMutation(&m, true); err != nil {
		return nil, err
	}
	var secretEnc string
	if strings.TrimSpace(m.ClientSecret) != "" {
		sealed, err := authsecret.SealProviderSecret(tenantID, m.Slug, strings.TrimSpace(m.ClientSecret))
		if err != nil {
			return nil, err
		}
		secretEnc = sealed
	}
	enabled := true
	if m.Enabled != nil {
		enabled = *m.Enabled
	}
	roleMapping := m.RoleMappingJSON
	if roleMapping == nil {
		roleMapping = map[string]uint{}
	}
	p := &localmodel.AuthIdentityProvider{
		TenantID:        tenantID,
		Slug:            m.Slug,
		Name:            m.Name,
		ProviderType:    m.ProviderType,
		Enabled:         enabled,
		IssuerURL:       m.IssuerURL,
		AuthURL:         m.AuthURL,
		TokenURL:        m.TokenURL,
		UserinfoURL:     m.UserinfoURL,
		JWKSURL:         m.JWKSURL,
		ClientID:        m.ClientID,
		ClientSecretEnc: secretEnc,
		Scopes:          m.Scopes,
		JITEnabled:      m.JITEnabled,
		DefaultRoleID:   m.DefaultRoleID,
		RoleMappingJSON: roleMapping,
		Icon:            m.Icon,
		SortOrder:       m.SortOrder,
	}
	if err := s.providers.CreateContext(ctx, p); err != nil {
		return nil, mapSSOCreateError(err)
	}
	view := toSSOProviderView(p)
	return &view, nil
}

func (s *SSOService) UpdateContext(ctx context.Context, id uint, m SSOProviderMutation) (*SSOProviderView, error) {
	existing, err := s.providers.GetByIDContext(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrSSOProviderNotFound
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(m.Slug) == "" {
		m.Slug = existing.Slug
	}
	if strings.TrimSpace(m.ProviderType) == "" {
		m.ProviderType = existing.ProviderType
	}
	if err := validateSSOMutation(&m, false); err != nil {
		return nil, err
	}

	// If slug changed and secret wasn't replaced, re-seal existing secret under the new slug AAD.
	if m.ClearClientSecret {
		existing.ClientSecretEnc = ""
	} else if strings.TrimSpace(m.ClientSecret) != "" {
		sealed, sealErr := authsecret.SealProviderSecret(existing.TenantID, m.Slug, strings.TrimSpace(m.ClientSecret))
		if sealErr != nil {
			return nil, sealErr
		}
		existing.ClientSecretEnc = sealed
	} else if m.Slug != existing.Slug && existing.ClientSecretEnc != "" {
		plain, openErr := authsecret.OpenProviderSecret(existing.TenantID, existing.Slug, existing.ClientSecretEnc)
		if openErr != nil {
			return nil, openErr
		}
		reSealed, sealErr := authsecret.SealProviderSecret(existing.TenantID, m.Slug, plain)
		if sealErr != nil {
			return nil, sealErr
		}
		existing.ClientSecretEnc = reSealed
	}

	existing.Slug = m.Slug
	existing.Name = m.Name
	existing.ProviderType = m.ProviderType
	if m.Enabled != nil {
		existing.Enabled = *m.Enabled
	}
	existing.IssuerURL = m.IssuerURL
	existing.AuthURL = m.AuthURL
	existing.TokenURL = m.TokenURL
	existing.UserinfoURL = m.UserinfoURL
	existing.JWKSURL = m.JWKSURL
	existing.ClientID = m.ClientID
	existing.Scopes = m.Scopes
	existing.JITEnabled = m.JITEnabled
	existing.DefaultRoleID = m.DefaultRoleID
	if m.RoleMappingJSON != nil {
		existing.RoleMappingJSON = m.RoleMappingJSON
	} else if existing.RoleMappingJSON == nil {
		existing.RoleMappingJSON = map[string]uint{}
	}
	existing.Icon = m.Icon
	existing.SortOrder = m.SortOrder

	if err := s.providers.UpdateContext(ctx, existing); err != nil {
		return nil, mapSSOCreateError(err)
	}
	view := toSSOProviderView(existing)
	return &view, nil
}

func (s *SSOService) DeleteContext(ctx context.Context, id uint) error {
	rows, err := s.providers.DeleteContext(ctx, id)
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrSSOProviderNotFound
	}
	return nil
}

func validateSSOMutation(m *SSOProviderMutation, isCreate bool) error {
	m.Slug = strings.ToLower(strings.TrimSpace(m.Slug))
	m.Name = strings.TrimSpace(m.Name)
	m.ProviderType = strings.ToLower(strings.TrimSpace(m.ProviderType))
	m.IssuerURL = strings.TrimSpace(m.IssuerURL)
	m.AuthURL = strings.TrimSpace(m.AuthURL)
	m.TokenURL = strings.TrimSpace(m.TokenURL)
	m.UserinfoURL = strings.TrimSpace(m.UserinfoURL)
	m.JWKSURL = strings.TrimSpace(m.JWKSURL)
	m.ClientID = strings.TrimSpace(m.ClientID)
	m.Scopes = strings.TrimSpace(m.Scopes)
	m.Icon = strings.TrimSpace(m.Icon)

	if m.ProviderType == "" {
		m.ProviderType = localmodel.SSOProviderOIDC
	}
	if !allowedSSOProviderTypes[m.ProviderType] {
		return SSOValidationError{Message: "unsupported provider_type: " + m.ProviderType}
	}
	if !ssoSlugPattern.MatchString(m.Slug) {
		return SSOValidationError{Message: "slug must be 2-48 lowercase letters, digits, hyphens, or underscores"}
	}
	if m.Name == "" || len([]rune(m.Name)) > 128 {
		return SSOValidationError{Message: "name is required and must be at most 128 characters"}
	}
	if m.ClientID == "" {
		return SSOValidationError{Message: "client_id is required"}
	}
	if m.AuthURL == "" {
		return SSOValidationError{Message: "auth_url is required"}
	}
	if m.TokenURL == "" {
		return SSOValidationError{Message: "token_url is required"}
	}
	for field, raw := range map[string]string{
		"issuer_url":   m.IssuerURL,
		"auth_url":     m.AuthURL,
		"token_url":    m.TokenURL,
		"userinfo_url": m.UserinfoURL,
		"jwks_url":     m.JWKSURL,
	} {
		if raw == "" {
			continue
		}
		if err := validateHTTPURLSyntax(raw); err != nil {
			return SSOValidationError{Message: field + ": " + err.Error()}
		}
	}
	if m.Scopes == "" {
		m.Scopes = "openid profile email"
	}
	_ = isCreate
	return nil
}

func validateHTTPURLSyntax(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Host == "" {
		return errors.New("must be an absolute http(s) URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return errors.New("only http and https schemes are allowed")
	}
	return nil
}

func mapSSOCreateError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrSSOProviderDuplicate
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "unique constraint") || strings.Contains(lower, "duplicate key") {
		return ErrSSOProviderDuplicate
	}
	return err
}

// ---------- OIDC Discovery with Strict SSRF Protection ----------

// DiscoverOIDCContext fetches and parses <issuer>/.well-known/openid-configuration
// through an SSRF-hardened HTTP client that rejects private/loopback/link-local/metadata IPs.
func (s *SSOService) DiscoverOIDCContext(ctx context.Context, rawIssuerURL string) (*OIDCDiscoveryResult, error) {
	rawIssuerURL = strings.TrimSpace(rawIssuerURL)
	if err := validateHTTPURLSyntax(rawIssuerURL); err != nil {
		return nil, SSOValidationError{Message: "issuer_url: " + err.Error()}
	}
	endpoint := strings.TrimRight(rawIssuerURL, "/")
	if !strings.HasSuffix(endpoint, "/.well-known/openid-configuration") {
		endpoint += "/.well-known/openid-configuration"
	}
	if !s.allowPrivate {
		if err := validateExternalURLSSRF(ctx, endpoint); err != nil {
			return nil, err
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, SSOValidationError{Message: "invalid discovery URL"}
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.outboundClient().Do(req)
	if err != nil {
		if errors.Is(err, ErrSSOUnsafeURL) {
			return nil, ErrSSOUnsafeURL
		}
		return nil, fmt.Errorf("oidc discovery request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc discovery returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, ssoHTTPMaxBodyBytes))
	if err != nil {
		return nil, err
	}
	var doc struct {
		Issuer                string   `json:"issuer"`
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		UserinfoEndpoint      string   `json:"userinfo_endpoint"`
		JWKSURI               string   `json:"jwks_uri"`
		ScopesSupported       []string `json:"scopes_supported"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, SSOValidationError{Message: "discovery response is not valid JSON"}
	}
	if strings.TrimSpace(doc.AuthorizationEndpoint) == "" || strings.TrimSpace(doc.TokenEndpoint) == "" {
		return nil, SSOValidationError{Message: "discovery document missing authorization_endpoint or token_endpoint"}
	}
	for _, u := range []string{doc.Issuer, doc.AuthorizationEndpoint, doc.TokenEndpoint, doc.UserinfoEndpoint, doc.JWKSURI} {
		if strings.TrimSpace(u) != "" {
			if err := validateHTTPURLSyntax(u); err != nil {
				return nil, SSOValidationError{Message: "discovery document contains invalid endpoint URL"}
			}
		}
	}
	issuer := strings.TrimSpace(doc.Issuer)
	if issuer == "" {
		issuer = strings.TrimSuffix(endpoint, "/.well-known/openid-configuration")
	}
	return &OIDCDiscoveryResult{
		IssuerURL:       issuer,
		AuthURL:         strings.TrimSpace(doc.AuthorizationEndpoint),
		TokenURL:        strings.TrimSpace(doc.TokenEndpoint),
		UserinfoURL:     strings.TrimSpace(doc.UserinfoEndpoint),
		JWKSURL:         strings.TrimSpace(doc.JWKSURI),
		ScopesSupported: doc.ScopesSupported,
	}, nil
}

var (
	ssoDefaultTransportOnce sync.Once
	ssoDefaultTransport     http.RoundTripper
	ssoDefaultClientOnce    sync.Once
	ssoDefaultClient        *http.Client
)

func (s *SSOService) outboundClient() *http.Client {
	if s != nil && s.httpClient != nil {
		return s.httpClient
	}
	return defaultSSRFSafeHTTPClient()
}

func defaultSSRFSafeTransport() http.RoundTripper {
	ssoDefaultTransportOnce.Do(func() {
		dialer := &net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}
		ssoDefaultTransport = observability.WrapHTTPTransport(&http.Transport{
			Proxy:               nil, // never route through an ambient proxy that could bypass IP checks
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        32,
			MaxIdleConnsPerHost: 16,
			IdleConnTimeout:     60 * time.Second,
			TLSHandshakeTimeout: 5 * time.Second,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, fmt.Errorf("%w: invalid address", ErrSSOUnsafeURL)
				}
				ips, err := resolveAndValidatePublicIPs(ctx, host)
				if err != nil {
					return nil, err
				}
				var lastErr error
				for _, ip := range ips {
					conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
					if dialErr == nil {
						return conn, nil
					}
					lastErr = dialErr
				}
				return nil, lastErr
			},
		})
	})
	return ssoDefaultTransport
}

func defaultSSRFSafeHTTPClient() *http.Client {
	ssoDefaultClientOnce.Do(func() {
		ssoDefaultClient = newSSRFSafeHTTPClient()
	})
	return ssoDefaultClient
}

func newSSRFSafeHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   ssoHTTPTimeout,
		Transport: defaultSSRFSafeTransport(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= ssoMaxRedirects {
				return errors.New("too many redirects")
			}
			if err := validateHTTPURLSyntax(req.URL.String()); err != nil {
				return fmt.Errorf("%w: %v", ErrSSOUnsafeURL, err)
			}
			return validateExternalURLSSRF(req.Context(), req.URL.String())
		},
	}
}

func validateExternalURLSSRF(ctx context.Context, rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil || !u.IsAbs() {
		return fmt.Errorf("%w: invalid URL", ErrSSOUnsafeURL)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%w: disallowed scheme %q", ErrSSOUnsafeURL, scheme)
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return fmt.Errorf("%w: empty host", ErrSSOUnsafeURL)
	}
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") || strings.HasSuffix(lowerHost, ".local") || strings.HasSuffix(lowerHost, ".internal") {
		return fmt.Errorf("%w: loopback or internal hostname blocked", ErrSSOUnsafeURL)
	}
	_, err = resolveAndValidatePublicIPs(ctx, host)
	return err
}

func resolveAndValidatePublicIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		if !isPublicRoutableAddr(addr) {
			return nil, fmt.Errorf("%w: private or reserved IP %s blocked", ErrSSOUnsafeURL, addr.String())
		}
		return []netip.Addr{addr.Unmap()}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(resolved) == 0 {
		return nil, fmt.Errorf("%w: failed to resolve host %s", ErrSSOUnsafeURL, host)
	}
	out := make([]netip.Addr, 0, len(resolved))
	for _, r := range resolved {
		addr, ok := netip.AddrFromSlice(r.IP)
		if !ok {
			return nil, fmt.Errorf("%w: malformed IP", ErrSSOUnsafeURL)
		}
		if !isPublicRoutableAddr(addr) {
			return nil, fmt.Errorf("%w: host %s resolved to non-public IP %s", ErrSSOUnsafeURL, host, addr.String())
		}
		out = append(out, addr.Unmap())
	}
	return out, nil
}

var (
	prefixCGNAT      = netip.MustParsePrefix("100.64.0.0/10")   // RFC 6598 + Alibaba metadata 100.100.100.200
	prefixBenchmark  = netip.MustParsePrefix("198.18.0.0/15")   // RFC 2544
	prefixTestNet1   = netip.MustParsePrefix("192.0.2.0/24")    // RFC 5737
	prefixTestNet2   = netip.MustParsePrefix("198.51.100.0/24") // RFC 5737
	prefixTestNet3   = netip.MustParsePrefix("203.0.113.0/24")  // RFC 5737
	prefixReservedV4 = netip.MustParsePrefix("240.0.0.0/4")     // RFC 1112
	prefixDocV6      = netip.MustParsePrefix("2001:db8::/32")
)

func isPublicRoutableAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() {
		return false
	}
	if addr.Is4() {
		if prefixCGNAT.Contains(addr) ||
			prefixBenchmark.Contains(addr) ||
			prefixTestNet1.Contains(addr) ||
			prefixTestNet2.Contains(addr) ||
			prefixTestNet3.Contains(addr) ||
			prefixReservedV4.Contains(addr) {
			return false
		}
	} else if prefixDocV6.Contains(addr) {
		return false
	}
	return true
}

// ---------- Public Login & Callback Flow ----------

func (s *SSOService) resolveTenantIDContext(ctx context.Context, tenantID uint, tenantCode string) (uint, error) {
	if tenantID > 0 {
		if s.userDAO != nil {
			if t, err := s.userDAO.GetTenantByIDContext(ctx, tenantID); err == nil && t != nil && t.Status != 1 {
				return 0, ErrTenantDisabled
			}
		}
		return tenantID, nil
	}
	code := strings.TrimSpace(tenantCode)
	if code == "" {
		code = "default"
	}
	if s.userDAO != nil {
		if t, err := s.userDAO.GetTenantByCodeContext(ctx, code); err == nil && t != nil {
			if t.Status != 1 {
				return 0, ErrTenantDisabled
			}
			return t.ID, nil
		} else if code != "default" {
			return 0, ErrSSOProviderNotFound
		}
	}
	return 1, nil
}

// ListPublicProvidersContext returns enabled SSO providers for a tenant's login page,
// seamlessly merging legacy env-based GitHub/WeChat providers when configured.
func (s *SSOService) ListPublicProvidersContext(ctx context.Context, tenantID uint, tenantCode string) ([]PublicSSOProvider, error) {
	tid, err := s.resolveTenantIDContext(ctx, tenantID, tenantCode)
	if err != nil {
		return nil, err
	}
	rows, err := s.providers.ListEnabledByTenantContext(ctx, tid)
	if err != nil {
		return nil, err
	}
	out := make([]PublicSSOProvider, 0, len(rows)+2)
	seenSlugs := make(map[string]bool, len(rows))
	for _, p := range rows {
		seenSlugs[p.Slug] = true
		out = append(out, PublicSSOProvider{
			Slug:          p.Slug,
			Name:          p.Name,
			ProviderType:  p.ProviderType,
			Icon:          p.Icon,
			AuthorizePath: "/api/v1/auth/sso/" + url.PathEscape(p.Slug) + "/authorize",
		})
	}
	// Merge legacy env-configured GitHub/WeChat providers if no tenant-level slug overrides them.
	if config.Cfg.OAuth.Github.Ready() && !seenSlugs["github"] {
		out = append(out, PublicSSOProvider{
			Slug:          "github",
			Name:          "GitHub",
			ProviderType:  localmodel.SSOProviderGitHub,
			Icon:          "github",
			AuthorizePath: "/api/v1/oauth/github/login",
			Legacy:        true,
		})
	}
	if config.Cfg.OAuth.Wechat.Ready() && !seenSlugs["wechat"] {
		out = append(out, PublicSSOProvider{
			Slug:          "wechat",
			Name:          "微信",
			ProviderType:  localmodel.SSOProviderWeCom,
			Icon:          "wechat",
			AuthorizePath: "/api/v1/oauth/wechat/login",
			Legacy:        true,
		})
	}
	return out, nil
}

// BuildAuthorizeURLContext prepares a one-time state + PKCE S256 verifier + nonce and builds
// the redirect URL to the tenant's external identity provider.
func (s *SSOService) BuildAuthorizeURLContext(ctx context.Context, tenantID uint, tenantCode, slug, callbackURL string) (*SSOAuthorizeResult, error) {
	tid, err := s.resolveTenantIDContext(ctx, tenantID, tenantCode)
	if err != nil {
		return nil, err
	}
	slug = strings.ToLower(strings.TrimSpace(slug))
	provider, err := s.providers.GetByTenantSlugContext(ctx, tid, slug)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrSSOProviderNotFound
	}
	if err != nil {
		return nil, err
	}
	if !provider.Enabled {
		return nil, ErrSSOProviderDisabled
	}

	state, err := randomBase64URL(32)
	if err != nil {
		return nil, err
	}
	verifier, err := randomBase64URL(32)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBase64URL(16)
	if err != nil {
		return nil, err
	}
	if err := s.storeState(ctx, state, ssoStatePayload{
		TenantID:     provider.TenantID,
		Slug:         provider.Slug,
		CodeVerifier: verifier,
		Nonce:        nonce,
		CallbackURL:  callbackURL,
		CreatedAt:    s.currentTime().Unix(),
	}); err != nil {
		return nil, err
	}

	authURL, err := url.Parse(provider.AuthURL)
	if err != nil || !authURL.IsAbs() {
		return nil, SSOValidationError{Message: "provider auth_url is malformed"}
	}
	q := authURL.Query()
	if provider.ProviderType == localmodel.SSOProviderWeCom && strings.Contains(authURL.Host, "weixin.qq.com") {
		q.Set("appid", provider.ClientID)
	} else {
		q.Set("client_id", provider.ClientID)
	}
	q.Set("redirect_uri", callbackURL)
	q.Set("response_type", "code")
	if scopes := strings.TrimSpace(provider.Scopes); scopes != "" {
		q.Set("scope", scopes)
	}
	q.Set("state", state)
	q.Set("code_challenge", codeChallengeS256(verifier))
	q.Set("code_challenge_method", "S256")
	if strings.Contains(provider.Scopes, "openid") || provider.ProviderType == localmodel.SSOProviderOIDC ||
		provider.ProviderType == localmodel.SSOProviderGoogle || provider.ProviderType == localmodel.SSOProviderKeycloak ||
		provider.ProviderType == localmodel.SSOProviderOkta {
		q.Set("nonce", nonce)
	}
	authURL.RawQuery = q.Encode()

	return &SSOAuthorizeResult{
		AuthorizeURL: authURL.String(),
		State:        state,
	}, nil
}

// HandleCallbackContext validates the one-time state, exchanges the code with PKCE,
// verifies/extracts external identity claims, matches or JIT-provisions the user in the
// provider's tenant, and mints standard console JWT/refresh tokens (or TOTP challenge).
func (s *SSOService) HandleCallbackContext(ctx context.Context, slug, code, state string) (*SSOCallbackResult, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	code = strings.TrimSpace(code)
	state = strings.TrimSpace(state)
	if code == "" {
		return nil, SSOValidationError{Message: "authorization code is required"}
	}
	if state == "" {
		return nil, ErrSSOStateInvalid
	}

	st, err := s.consumeState(ctx, state)
	if err != nil {
		return nil, ErrSSOStateInvalid
	}
	if st.Slug != slug {
		return nil, ErrSSOStateInvalid
	}

	// Ensure tenant is still active.
	if _, err := s.resolveTenantIDContext(ctx, st.TenantID, ""); err != nil {
		return nil, err
	}

	provider, err := s.providers.GetByTenantSlugContext(ctx, st.TenantID, slug)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrSSOProviderNotFound
	}
	if err != nil {
		return nil, err
	}
	if !provider.Enabled {
		return nil, ErrSSOProviderDisabled
	}

	clientSecret := ""
	if provider.ClientSecretEnc != "" {
		plain, openErr := authsecret.OpenProviderSecret(provider.TenantID, provider.Slug, provider.ClientSecretEnc)
		if openErr != nil {
			return nil, fmt.Errorf("failed to decrypt provider client secret: %w", openErr)
		}
		clientSecret = plain
	}

	tokResp, err := s.exchangeCode(ctx, provider, clientSecret, code, st.CallbackURL, st.CodeVerifier)
	if err != nil {
		return nil, err
	}

	extUser, err := s.resolveExternalIdentity(ctx, provider, tokResp, st.Nonce)
	if err != nil {
		return nil, err
	}

	user, jitCreated, err := s.matchOrProvisionUser(ctx, provider, extUser)
	if err != nil {
		return nil, err
	}
	if user.Status != 1 {
		return nil, ErrUserDisabled
	}

	tenantID := user.TenantID
	if tenantID == 0 {
		tenantID = provider.TenantID
	}
	ctx = sharedaudit.WithTenantID(sharedaudit.WithActor(ctx, "user", user.Username), tenantID)

	if userWithRoles, loadErr := s.userDAO.GetUserWithRolesAndPermissionsContext(ctx, user.ID); loadErr == nil {
		user = userWithRoles
	}

	if user.TOTPEnabled {
		challengeID, chErr := jwt.GenerateTOTPChallengeWithTenant(user.ID, user.Username, tenantID, 5*time.Minute)
		if chErr != nil {
			return nil, chErr
		}
		return &SSOCallbackResult{
			User:            *user,
			RequiresTOTP:    true,
			TOTPChallengeID: challengeID,
			ProviderSlug:    provider.Slug,
			ProviderType:    provider.ProviderType,
			JITCreated:      jitCreated,
		}, nil
	}

	accessToken, refreshToken, err := jwt.GenerateTokenWithTenantPlatformAndAccessTTL(
		user.ID, user.Username, tenantID, user.IsPlatformAdmin, 0,
	)
	if err != nil {
		return nil, err
	}
	return &SSOCallbackResult{
		User:         *user,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ProviderSlug: provider.Slug,
		ProviderType: provider.ProviderType,
		JITCreated:   jitCreated,
	}, nil
}

type ssoTokenResponse struct {
	AccessToken string `json:"access_token"`
	IDToken     string `json:"id_token"`
	TokenType   string `json:"token_type"`
	Error       string `json:"error"`
	ErrorDesc   string `json:"error_description"`
}

func (s *SSOService) exchangeCode(ctx context.Context, provider *localmodel.AuthIdentityProvider, clientSecret, code, redirectURI, codeVerifier string) (*ssoTokenResponse, error) {
	if !s.allowPrivate {
		if err := validateExternalURLSSRF(ctx, provider.TokenURL); err != nil {
			return nil, err
		}
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {provider.ClientID},
		"code_verifier": {codeVerifier},
	}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, ErrSSOTokenExchange
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := s.outboundClient().Do(req)
	if err != nil {
		if errors.Is(err, ErrSSOUnsafeURL) {
			return nil, ErrSSOUnsafeURL
		}
		return nil, fmt.Errorf("%w: %v", ErrSSOTokenExchange, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, ssoHTTPMaxBodyBytes))
	if err != nil {
		return nil, ErrSSOTokenExchange
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w (HTTP %d)", ErrSSOTokenExchange, resp.StatusCode)
	}

	var parsed ssoTokenResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		// Fallback for URL-encoded responses (e.g. GitHub without JSON Accept negotiation).
		vals, qErr := url.ParseQuery(string(body))
		if qErr != nil {
			return nil, ErrSSOTokenExchange
		}
		parsed.AccessToken = vals.Get("access_token")
		parsed.IDToken = vals.Get("id_token")
		parsed.TokenType = vals.Get("token_type")
		parsed.Error = vals.Get("error")
		parsed.ErrorDesc = vals.Get("error_description")
	}
	if parsed.Error != "" {
		return nil, fmt.Errorf("%w: %s", ErrSSOTokenExchange, parsed.Error)
	}
	if parsed.AccessToken == "" && parsed.IDToken == "" {
		return nil, ErrSSOTokenExchange
	}
	return &parsed, nil
}

type externalIdentity struct {
	Subject       string
	Username      string
	Nickname      string
	Email         string
	EmailVerified bool
	Avatar        string
	Groups        []string
}

func extractBoolClaimTrue(claims map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := claims[k]; ok {
			if b, isBool := v.(bool); isBool {
				return b
			}
		}
	}
	return false
}

func (s *SSOService) resolveExternalIdentity(ctx context.Context, provider *localmodel.AuthIdentityProvider, tok *ssoTokenResponse, expectedNonce string) (*externalIdentity, error) {
	merged := map[string]any{}

	// 1. Fetch userinfo first (lower precedence for `sub` than cryptographically verified id_token).
	if strings.TrimSpace(provider.UserinfoURL) != "" && tok.AccessToken != "" {
		if !s.allowPrivate {
			if err := validateExternalURLSSRF(ctx, provider.UserinfoURL); err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, provider.UserinfoURL, nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
			req.Header.Set("Accept", "application/json")
			if resp, doErr := s.outboundClient().Do(req); doErr == nil {
				body, readErr := io.ReadAll(io.LimitReader(resp.Body, ssoHTTPMaxBodyBytes))
				_ = resp.Body.Close()
				if readErr == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
					var ui map[string]any
					if json.Unmarshal(body, &ui) == nil {
						// Some providers (e.g. Feishu) wrap claims inside {"data": {...}}.
						if dataMap, ok := ui["data"].(map[string]any); ok {
							for k, v := range dataMap {
								merged[k] = v
							}
						}
						for k, v := range ui {
							if k != "data" {
								merged[k] = v
							}
						}
					}
				}
			}
		}
	}

	// 2. Verify and extract ID token claims when present.
	if tok.IDToken != "" {
		idClaims, err := s.verifyOrParseIDToken(ctx, provider, tok.IDToken, expectedNonce)
		if err != nil {
			return nil, err
		}
		_, idHasEmail := idClaims["email"]
		_, idHasEntEmail := idClaims["enterprise_email"]
		_, idHasVerified := idClaims["email_verified"]
		if (idHasEmail || idHasEntEmail) && !idHasVerified {
			delete(merged, "email_verified")
		}
		for k, v := range idClaims {
			merged[k] = v
		}
	}

	sub := firstNonEmptyClaim(merged, "sub", "open_id", "union_id", "userid", "UserId", "id")
	if sub == "" {
		return nil, ErrSSOIdentityInvalid
	}
	email := strings.ToLower(strings.TrimSpace(firstNonEmptyClaim(merged, "email", "enterprise_email")))
	emailVerified := extractBoolClaimTrue(merged, "email_verified")
	username := firstNonEmptyClaim(merged, "preferred_username", "login", "username", "en_name")
	nickname := firstNonEmptyClaim(merged, "name", "nickname", "display_name", "preferred_username", "login")
	avatar := firstNonEmptyClaim(merged, "picture", "avatar_url", "avatar")
	groups := extractStringSliceClaims(merged, "groups", "roles", "realm_roles")

	return &externalIdentity{
		Subject:       sub,
		Username:      username,
		Nickname:      nickname,
		Email:         email,
		EmailVerified: emailVerified,
		Avatar:        avatar,
		Groups:        groups,
	}, nil
}

func (s *SSOService) verifyOrParseIDToken(ctx context.Context, provider *localmodel.AuthIdentityProvider, rawIDToken, expectedNonce string) (gojwt.MapClaims, error) {
	if strings.TrimSpace(provider.JWKSURL) != "" {
		keys, err := s.fetchJWKS(ctx, provider.JWKSURL)
		if err != nil {
			return nil, fmt.Errorf("%w: failed to fetch JWKS: %v", ErrSSOIdentityInvalid, err)
		}
		parsed, err := gojwt.Parse(rawIDToken, func(token *gojwt.Token) (any, error) {
			alg := token.Method.Alg()
			if !strings.HasPrefix(alg, "RS") && !strings.HasPrefix(alg, "ES") {
				return nil, fmt.Errorf("unexpected id_token alg: %s", alg)
			}
			kid, _ := token.Header["kid"].(string)
			if kid != "" {
				if key, ok := keys[kid]; ok {
					return key, nil
				}
				return nil, fmt.Errorf("unknown id_token kid: %s", kid)
			}
			if len(keys) == 1 {
				for _, k := range keys {
					return k, nil
				}
			}
			return nil, errors.New("missing kid in id_token header")
		}, gojwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512"}))
		if err != nil || !parsed.Valid {
			return nil, fmt.Errorf("%w: id_token signature verification failed", ErrSSOIdentityInvalid)
		}
		claims, ok := parsed.Claims.(gojwt.MapClaims)
		if !ok {
			return nil, ErrSSOIdentityInvalid
		}
		if err := validateIDTokenClaims(claims, provider, expectedNonce); err != nil {
			return nil, err
		}
		return claims, nil
	}

	// If provider has no JWKS URL configured, only trust claims obtained directly from a
	// TLS-authenticated HTTPS token endpoint response, still enforcing exp/aud/iss/nonce.
	if !s.allowPrivate {
		tokenURL, uErr := url.Parse(strings.TrimSpace(provider.TokenURL))
		if uErr != nil || !strings.EqualFold(tokenURL.Scheme, "https") {
			return nil, fmt.Errorf("%w: id_token without JWKS requires HTTPS token_url", ErrSSOIdentityInvalid)
		}
	}
	parser := gojwt.NewParser()
	parsed, _, err := parser.ParseUnverified(rawIDToken, gojwt.MapClaims{})
	if err != nil {
		return nil, fmt.Errorf("%w: malformed id_token", ErrSSOIdentityInvalid)
	}
	claims, ok := parsed.Claims.(gojwt.MapClaims)
	if !ok {
		return nil, ErrSSOIdentityInvalid
	}
	if err := validateIDTokenClaims(claims, provider, expectedNonce); err != nil {
		return nil, err
	}
	return claims, nil
}

func validateIDTokenClaims(claims gojwt.MapClaims, provider *localmodel.AuthIdentityProvider, expectedNonce string) error {
	expVal, err := claims.GetExpirationTime()
	if err != nil || expVal == nil {
		return fmt.Errorf("%w: id_token missing exp", ErrSSOIdentityInvalid)
	}
	if time.Now().After(expVal.Add(30 * time.Second)) {
		return fmt.Errorf("%w: id_token expired", ErrSSOIdentityInvalid)
	}
	if provider.IssuerURL != "" {
		iss, issErr := claims.GetIssuer()
		if issErr != nil || strings.TrimRight(iss, "/") != strings.TrimRight(provider.IssuerURL, "/") {
			return fmt.Errorf("%w: id_token issuer mismatch", ErrSSOIdentityInvalid)
		}
	}
	audList, audErr := claims.GetAudience()
	if audErr != nil || len(audList) == 0 {
		return fmt.Errorf("%w: id_token missing aud", ErrSSOIdentityInvalid)
	}
	matched := false
	for _, a := range audList {
		if a == provider.ClientID {
			matched = true
			break
		}
	}
	if !matched {
		return fmt.Errorf("%w: id_token audience mismatch", ErrSSOIdentityInvalid)
	}
	if expectedNonce != "" {
		nonce, ok := claims["nonce"].(string)
		if !ok || nonce == "" || nonce != expectedNonce {
			return fmt.Errorf("%w: id_token nonce mismatch", ErrSSOIdentityInvalid)
		}
	}
	return nil
}

func (s *SSOService) fetchJWKS(ctx context.Context, jwksURL string) (map[string]any, error) {
	if !s.allowPrivate {
		if err := validateExternalURLSSRF(ctx, jwksURL); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.outboundClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, ssoHTTPMaxBodyBytes))
	if err != nil {
		return nil, err
	}
	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
			Crv string `json:"crv"`
			X   string `json:"x"`
			Y   string `json:"y"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(doc.Keys))
	for _, k := range doc.Keys {
		switch k.Kty {
		case "RSA":
			nBytes, err1 := base64.RawURLEncoding.DecodeString(k.N)
			eBytes, err2 := base64.RawURLEncoding.DecodeString(k.E)
			if err1 != nil || err2 != nil || len(nBytes) == 0 || len(eBytes) == 0 {
				continue
			}
			eVal := 0
			for _, b := range eBytes {
				eVal = (eVal << 8) | int(b)
			}
			if eVal <= 0 {
				continue
			}
			out[k.Kid] = &rsa.PublicKey{
				N: new(big.Int).SetBytes(nBytes),
				E: eVal,
			}
		case "EC":
			var curve elliptic.Curve
			switch k.Crv {
			case "P-256":
				curve = elliptic.P256()
			case "P-384":
				curve = elliptic.P384()
			case "P-521":
				curve = elliptic.P521()
			default:
				continue
			}
			xBytes, err1 := base64.RawURLEncoding.DecodeString(k.X)
			yBytes, err2 := base64.RawURLEncoding.DecodeString(k.Y)
			coordLen := (curve.Params().BitSize + 7) / 8
			if err1 != nil || err2 != nil || len(xBytes) == 0 || len(yBytes) == 0 || len(xBytes) > coordLen || len(yBytes) > coordLen {
				continue
			}
			point := make([]byte, 1+2*coordLen)
			point[0] = 0x04
			copy(point[1+coordLen-len(xBytes):1+coordLen], xBytes)
			copy(point[1+2*coordLen-len(yBytes):], yBytes)
			pub, err := ecdsa.ParseUncompressedPublicKey(curve, point)
			if err != nil {
				continue
			}
			out[k.Kid] = pub
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no usable keys in JWKS")
	}
	return out, nil
}

func bindingProviderKey(tenantID uint, slug string) string {
	return fmt.Sprintf("sso:%d:%s", tenantID, slug)
}

func (s *SSOService) matchOrProvisionUser(ctx context.Context, provider *localmodel.AuthIdentityProvider, ext *externalIdentity) (*model.User, bool, error) {
	provKey := bindingProviderKey(provider.TenantID, provider.Slug)

	// 1. Existing explicit SSO binding.
	if binding, err := s.bindingDAO.GetByProviderUserContext(ctx, provKey, ext.Subject); err == nil && binding != nil {
		user, uErr := s.userDAO.GetUserByIDContext(ctx, binding.UserID)
		if uErr != nil {
			return nil, false, uErr
		}
		if user.TenantID != 0 && user.TenantID != provider.TenantID {
			return nil, false, ErrUserNotFound
		}
		return user, false, nil
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}

	// 2. Match existing user inside the same tenant ONLY when the external IdP explicitly verified the email.
	if ext.Email != "" && ext.EmailVerified {
		if existing, err := s.userDAO.GetUserByTenantEmailContext(ctx, provider.TenantID, ext.Email); err == nil && existing != nil {
			_ = s.bindingDAO.CreateContext(ctx, &model.OAuthBinding{
				UserID:         existing.ID,
				Provider:       provKey,
				ProviderUserID: ext.Subject,
			})
			return existing, false, nil
		}
	}

	// 3. JIT provisioning.
	if !provider.JITEnabled {
		return nil, false, ErrSSOJITDisabled
	}

	username := s.allocateJITUsername(ctx, provider.TenantID, provider.Slug, ext)
	now := s.currentTime()
	nickname := ext.Nickname
	if nickname == "" {
		nickname = username
	}
	if len([]rune(nickname)) > 50 {
		nickname = string([]rune(nickname)[:50])
	}

	jitEmail := ext.Email
	if jitEmail != "" && !ext.EmailVerified {
		// Do not copy an unverified email onto a JIT account if it already belongs to an existing tenant user.
		if existing, err := s.userDAO.GetUserByTenantEmailContext(ctx, provider.TenantID, jitEmail); err == nil && existing != nil {
			jitEmail = ""
		}
	}

	newUser := &model.User{
		TenantID:          provider.TenantID,
		Username:          username,
		Password:          generateRandomPassword(),
		Nickname:          nickname,
		Email:             jitEmail,
		Avatar:            ext.Avatar,
		Status:            1,
		PasswordChangedAt: &now,
	}
	createCtx := sharedaudit.WithTenantID(
		sharedaudit.WithActor(ctx, "system", "sso-"+provider.Slug+"-jit"),
		provider.TenantID,
	)
	if err := s.userDAO.CreateUserContext(createCtx, newUser); err != nil {
		return nil, false, err
	}

	if err := s.bindingDAO.CreateContext(createCtx, &model.OAuthBinding{
		UserID:         newUser.ID,
		Provider:       provKey,
		ProviderUserID: ext.Subject,
	}); err != nil {
		return nil, false, err
	}

	// Assign roles from role_mapping_json (matching external groups/roles) or fallback default_role_id.
	roleIDs := resolveMappedRoleIDs(provider.RoleMappingJSON, ext.Groups, provider.DefaultRoleID)
	for _, rid := range roleIDs {
		if s.inviteDAO != nil {
			_ = s.inviteDAO.AssignRoleContext(createCtx, newUser.ID, rid, provider.TenantID)
		}
	}

	return newUser, true, nil
}

func resolveMappedRoleIDs(mapping map[string]uint, groups []string, defaultRoleID uint) []uint {
	seen := make(map[uint]struct{})
	for _, g := range groups {
		if rid, ok := mapping[g]; ok && rid > 0 {
			seen[rid] = struct{}{}
		}
		if rid, ok := mapping[strings.ToLower(g)]; ok && rid > 0 {
			seen[rid] = struct{}{}
		}
	}
	if len(seen) == 0 && defaultRoleID > 0 {
		seen[defaultRoleID] = struct{}{}
	}
	out := make([]uint, 0, len(seen))
	for rid := range seen {
		out = append(out, rid)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (s *SSOService) allocateJITUsername(ctx context.Context, tenantID uint, slug string, ext *externalIdentity) string {
	base := strings.TrimSpace(ext.Username)
	if base == "" && ext.Email != "" {
		if idx := strings.IndexByte(ext.Email, '@'); idx > 0 {
			base = ext.Email[:idx]
		}
	}
	base = sanitizeUsername(base)
	if base == "" {
		sum := sha256.Sum256([]byte(slug + ":" + ext.Subject))
		base = "sso_" + hex.EncodeToString(sum[:4])
	}
	if len(base) > 40 {
		base = base[:40]
	}
	candidate := base
	for i := 0; i < 10; i++ {
		if _, err := s.userDAO.GetUserByTenantUsernameContext(ctx, tenantID, candidate); errors.Is(err, gorm.ErrRecordNotFound) {
			return candidate
		}
		suffix, _ := randomBase64URL(4)
		candidate = fmt.Sprintf("%s_%s", base, strings.ToLower(sanitizeUsername(suffix)))
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s:%s:%d", tenantID, slug, ext.Subject, time.Now().UnixNano())))
	return "sso_" + hex.EncodeToString(sum[:6])
}

func sanitizeUsername(in string) string {
	var b strings.Builder
	for _, r := range in {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func firstNonEmptyClaim(m map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch typed := v.(type) {
		case string:
			if trimmed := strings.TrimSpace(typed); trimmed != "" {
				return trimmed
			}
		case float64:
			return fmt.Sprintf("%.0f", typed)
		case int64:
			return fmt.Sprintf("%d", typed)
		}
	}
	return ""
}

func extractStringSliceClaims(m map[string]any, keys ...string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, k := range keys {
		raw, ok := m[k]
		if !ok || raw == nil {
			continue
		}
		switch typed := raw.(type) {
		case []any:
			for _, item := range typed {
				if str, ok := item.(string); ok {
					str = strings.TrimSpace(str)
					if str != "" {
						if _, dup := seen[str]; !dup {
							seen[str] = struct{}{}
							out = append(out, str)
						}
					}
				}
			}
		case []string:
			for _, str := range typed {
				str = strings.TrimSpace(str)
				if str != "" {
					if _, dup := seen[str]; !dup {
						seen[str] = struct{}{}
						out = append(out, str)
					}
				}
			}
		case string:
			for _, part := range strings.Split(typed, ",") {
				part = strings.TrimSpace(part)
				if part != "" {
					if _, dup := seen[part]; !dup {
						seen[part] = struct{}{}
						out = append(out, part)
					}
				}
			}
		}
	}
	return out
}

// ---------- State Store (Redis with In-Memory Fallback) ----------

func (s *SSOService) storeState(ctx context.Context, state string, payload ssoStatePayload) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if isUsableRedis(s.redis) {
		if err := s.redis.Set(ctx, ssoStateKeyPrefix+state, string(raw), ssoStateTTL).Err(); err == nil {
			return nil
		}
	}
	s.memMu.Lock()
	defer s.memMu.Unlock()
	if s.memStates == nil {
		s.memStates = make(map[string]ssoMemoryStateEntry)
	}
	now := s.currentTime()
	for k, v := range s.memStates {
		if now.After(v.expiresAt) {
			delete(s.memStates, k)
		}
	}
	s.memStates[state] = ssoMemoryStateEntry{
		payload:   string(raw),
		expiresAt: now.Add(ssoStateTTL),
	}
	return nil
}

func (s *SSOService) consumeState(ctx context.Context, state string) (*ssoStatePayload, error) {
	if isUsableRedis(s.redis) {
		val, err := s.redis.GetDel(ctx, ssoStateKeyPrefix+state).Result()
		if err == nil && val != "" {
			var p ssoStatePayload
			if json.Unmarshal([]byte(val), &p) == nil {
				return &p, nil
			}
		}
	}
	s.memMu.Lock()
	defer s.memMu.Unlock()
	entry, ok := s.memStates[state]
	if !ok {
		return nil, ErrSSOStateInvalid
	}
	delete(s.memStates, state)
	if s.currentTime().After(entry.expiresAt) {
		return nil, ErrSSOStateInvalid
	}
	var p ssoStatePayload
	if err := json.Unmarshal([]byte(entry.payload), &p); err != nil {
		return nil, ErrSSOStateInvalid
	}
	return &p, nil
}
