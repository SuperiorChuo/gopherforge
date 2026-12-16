// Package authjwt validates auth-service access tokens for admin endpoints,
// mirroring im-service's convention (gateway headers preferred, JWT fallback).
package authjwt

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/observability"
	"github.com/golang-jwt/jwt/v5"
)

type AgentClaims struct {
	UserID        uint64 `json:"user_id"`
	Username      string `json:"username"`
	TenantID      uint64 `json:"tenant_id"`
	PlatformAdmin bool   `json:"platform_admin"`
	TokenType     string `json:"token_type"`
	jwt.RegisteredClaims
}

// NormalizeTenantID maps zero/empty tenant to default tenant (id=1).
func NormalizeTenantID(id uint64) uint64 {
	if id == 0 {
		return 1
	}
	return id
}

// ParseAgent parses auth-service access tokens (user_id claim).
// Non-access token types (refresh, totp_challenge, ws_ticket) are explicitly rejected.
func ParseAgent(secret, token string) (*AgentClaims, error) {
	t, err := jwt.ParseWithClaims(token, &AgentClaims{}, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	c, ok := t.Claims.(*AgentClaims)
	if !ok || !t.Valid || c.UserID == 0 {
		return nil, errors.New("invalid agent token")
	}
	if c.TokenType != "" && c.TokenType != "access" {
		return nil, errors.New("invalid agent token type")
	}
	c.TenantID = NormalizeTenantID(c.TenantID)
	return c, nil
}

// Verifier calls auth-service GET /internal/verify so non-ForwardAuth entrypoints
// (such as legacy /api/v1/cc/ws?token=) enforce token revocation and RBAC permissions.
type Verifier struct {
	base   string
	client *http.Client
}

// NewVerifier creates an auth-service /internal/verify client. Empty base returns nil.
func NewVerifier(base string, client *http.Client) *Verifier {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return nil
	}
	if client == nil {
		client = &http.Client{
			Timeout:   5 * time.Second,
			Transport: observability.WrapHTTPTransport(nil),
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &Verifier{base: base, client: client}
}

var (
	ErrUnauthorized   = errors.New("unauthorized")
	ErrForbidden      = errors.New("insufficient permissions")
	ErrVerifyUpstream = errors.New("auth verifier unavailable")
)

// VerifyCCAgent verifies a Bearer access token via auth-service /internal/verify and
// requires either cc:read or cc:write permission.
func (v *Verifier) VerifyCCAgent(ctx context.Context, token string) (*AgentClaims, error) {
	if v == nil || strings.TrimSpace(token) == "" {
		return nil, ErrUnauthorized
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.base+"/internal/verify", nil)
	if err != nil {
		return nil, ErrVerifyUpstream
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	return v.doVerify(req)
}

// VerifyCCAgentCookie verifies a console session cookie via auth-service /internal/verify
// (enforcing console session revocation and cc:read/cc:write RBAC permissions).
func (v *Verifier) VerifyCCAgentCookie(ctx context.Context, cookieValue string) (*AgentClaims, error) {
	if v == nil || strings.TrimSpace(cookieValue) == "" {
		return nil, ErrUnauthorized
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.base+"/internal/verify", nil)
	if err != nil {
		return nil, ErrVerifyUpstream
	}
	req.AddCookie(&http.Cookie{Name: consoleauth.SessionCookieName, Value: strings.TrimSpace(cookieValue)})
	return v.doVerify(req)
}

func (v *Verifier) doVerify(req *http.Request) (*AgentClaims, error) {
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrVerifyUpstream, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrUnauthorized
	}
	if resp.StatusCode == http.StatusForbidden {
		return nil, ErrForbidden
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrVerifyUpstream, resp.StatusCode)
	}

	rawUID := strings.TrimSpace(resp.Header.Get(gatewayauth.HeaderUserID))
	uid, err := strconv.ParseUint(rawUID, 10, 64)
	if err != nil || uid == 0 {
		return nil, ErrUnauthorized
	}
	if allowed, _ := gatewayauth.HasAnyPermission(resp.Header.Get(gatewayauth.HeaderPermissions), "cc:read", "cc:write"); !allowed {
		return nil, ErrForbidden
	}
	tid := uint64(1)
	if rawTID := strings.TrimSpace(resp.Header.Get(gatewayauth.HeaderTenantID)); rawTID != "" {
		if parsed, err := strconv.ParseUint(rawTID, 10, 64); err == nil && parsed > 0 {
			tid = parsed
		}
	}
	rawPlatform := strings.TrimSpace(resp.Header.Get(gatewayauth.HeaderPlatformAdmin))
	return &AgentClaims{
		UserID:        uid,
		Username:      strings.TrimSpace(resp.Header.Get(gatewayauth.HeaderUsername)),
		TenantID:      NormalizeTenantID(tid),
		PlatformAdmin: rawPlatform == "1" || strings.EqualFold(rawPlatform, "true"),
		TokenType:     "access",
	}, nil
}
