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

const (
	RoleGuest = "im_guest"
	RoleAgent = "im_agent" // 仅在我们签发时使用；坐席访问令牌使用来自 auth-service 的 user_id 声明
)

type GuestClaims struct {
	Role      string `json:"role"`
	VisitorID uint64 `json:"visitor_id"`
	SiteID    uint64 `json:"site_id"`
	GuestKey  string `json:"guest_key"`
	jwt.RegisteredClaims
}

type AgentClaims struct {
	UserID        uint64 `json:"user_id"`
	Username      string `json:"username"`
	TenantID      uint64 `json:"tenant_id"`
	PlatformAdmin bool   `json:"platform_admin"`
	IsSupervisor  bool   `json:"-"`
	TokenType     string `json:"token_type"`
	jwt.RegisteredClaims
}

// NormalizeTenantID 将零值/空 tenant 归一化为默认租户（id=1）。
func NormalizeTenantID(id uint64) uint64 {
	if id == 0 {
		return 1
	}
	return id
}

func MintGuest(secret string, visitorID, siteID uint64, guestKey string, ttl time.Duration) (string, error) {
	claims := GuestClaims{
		Role:      RoleGuest,
		VisitorID: visitorID,
		SiteID:    siteID,
		GuestKey:  guestKey,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(ttl)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Subject:   fmt.Sprintf("guest:%d", visitorID),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

func ParseGuest(secret, token string) (*GuestClaims, error) {
	t, err := jwt.ParseWithClaims(token, &GuestClaims{}, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	c, ok := t.Claims.(*GuestClaims)
	if !ok || !t.Valid || c.Role != RoleGuest || c.VisitorID == 0 {
		return nil, errors.New("invalid guest token")
	}
	return c, nil
}

// ParseAgent 解析 auth-service 的访问令牌（user_id 声明）。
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

// Verifier 调用 auth-service GET /internal/verify，确保非 ForwardAuth 入口
// （如 /im/ws?token= 与 im-open 会话消息端点）实时强制校验 JWT 吊销与 IM 坐席权限。
type Verifier struct {
	base   string
	client *http.Client
}

// NewVerifier 创建 auth-service /internal/verify 客户端；base 为空时返回 nil。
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

// VerifyIMAgent 经由 auth-service /internal/verify 核验 Bearer Access JWT 的吊销状态
// 并要求调用方具备 im:agent:access 或 im:admin:manage（或平台管理员）权限。
func (v *Verifier) VerifyIMAgent(ctx context.Context, token string) (*AgentClaims, error) {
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

// VerifyIMAgentCookie 经由 auth-service /internal/verify 核验控制台会话 Cookie 的吊销状态与 IM 坐席权限。
func (v *Verifier) VerifyIMAgentCookie(ctx context.Context, cookieValue string) (*AgentClaims, error) {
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
	permHeader := resp.Header.Get(gatewayauth.HeaderPermissions)
	allowed, wildcard := gatewayauth.HasAnyPermission(permHeader, "im:agent:access", "im:admin:manage")
	rawPlatform := strings.TrimSpace(resp.Header.Get(gatewayauth.HeaderPlatformAdmin))
	platformAdmin := rawPlatform == "1" || strings.EqualFold(rawPlatform, "true")
	tokenType := strings.ToLower(strings.TrimSpace(resp.Header.Get(gatewayauth.HeaderTokenType)))
	if tokenType == gatewayauth.TokenTypePAT && !wildcard {
		platformAdmin = false
	}
	if !allowed && !platformAdmin {
		return nil, ErrForbidden
	}
	tid := uint64(1)
	if rawTID := strings.TrimSpace(resp.Header.Get(gatewayauth.HeaderTenantID)); rawTID != "" {
		if parsed, parseErr := strconv.ParseUint(rawTID, 10, 64); parseErr == nil && parsed > 0 {
			tid = parsed
		}
	}
	isAdmin, _ := gatewayauth.HasAnyPermission(permHeader, "im:admin:manage")
	return &AgentClaims{
		UserID:        uid,
		Username:      strings.TrimSpace(resp.Header.Get(gatewayauth.HeaderUsername)),
		TenantID:      NormalizeTenantID(tid),
		PlatformAdmin: platformAdmin,
		IsSupervisor:  isAdmin || platformAdmin,
		TokenType:     "access",
	}, nil
}
