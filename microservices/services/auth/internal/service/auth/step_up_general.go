package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	authdao "github.com/go-admin-kit/services/auth/internal/dao/auth"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const (
	// StepUpTokenHeader carries a single-use short-lived Step-Up verification token.
	StepUpTokenHeader = "X-Step-Up-Token"

	StepUpTokenTTL = 120 * time.Second

	StepUpScopeEdgeCertExport        = "edge-cert-export"
	StepUpScopeTOTPDisable           = "totp.disable"
	StepUpScopeOAuth2ClientRotateSec = "oauth2.client.rotate_secret"
	StepUpScopePATCreatePrivileged   = "pat.create.privileged"
	StepUpScopeSSOProviderManage     = "sso.provider.manage"

	stepUpTokenKeyPrefix = "auth:stepup:token:v1:"
	stepUpRateKeyPrefix  = "auth:stepup:rl:v1:"
)

var allowedStepUpScopes = map[string]bool{
	StepUpScopeEdgeCertExport:        true,
	StepUpScopeTOTPDisable:           true,
	StepUpScopeOAuth2ClientRotateSec: true,
	StepUpScopePATCreatePrivileged:   true,
	StepUpScopeSSOProviderManage:     true,
}

var (
	ErrStepUpScopeInvalid = errors.New("unsupported step-up scope")
	ErrStepUpTokenInvalid = errors.New("step-up verification token is missing, invalid, or expired")
)

// StepUpMethodsResponse reports available fresh-verification factors for the current user.
type StepUpMethodsResponse struct {
	HasPasskey  bool     `json:"has_passkey"`
	HasTOTP     bool     `json:"has_totp"`
	HasPassword bool     `json:"has_password"`
	Methods     []string `json:"methods"`
}

// StepUpVerifyRequest verifies password (+ TOTP when enabled) for a named scope.
type StepUpVerifyRequest struct {
	Scope           string `json:"scope" binding:"required"`
	CurrentPassword string `json:"current_password" binding:"required"`
	TOTPCode        string `json:"totp_code,omitempty"`
}

// StepUpTokenResponse is returned upon successful password/TOTP or Passkey Step-Up verification.
type StepUpTokenResponse struct {
	StepUpToken string `json:"step_up_token"`
	Scope       string `json:"scope"`
	Method      string `json:"method"`
	ExpiresIn   int    `json:"expires_in"`
}

type stepUpTokenRecord struct {
	UserID    uint   `json:"user_id"`
	TenantID  uint   `json:"tenant_id"`
	Scope     string `json:"scope"`
	Method    string `json:"method"`
	JTI       string `json:"jti"`
	IssuedAt  int64  `json:"issued_at"`
	ExpiresAt int64  `json:"expires_at"`
}

type memStepUpEntry struct {
	raw       string
	expiresAt time.Time
}

type memStepUpCounter struct {
	count     int
	expiresAt time.Time
}

// StepUpService provides generalized platform-wide fresh-factor verification
// (Password + optional TOTP, or one-tap Passkey) issuing single-use 120s tokens
// bound to (user_id, tenant_id, scope, jti).
type StepUpService struct {
	userDAO  *authdao.UserDAO
	webauthn *WebAuthnService
	redis    goredis.Cmdable
	now      func() time.Time

	memMu       sync.Mutex
	memTokens   map[string]memStepUpEntry
	memCounters map[string]memStepUpCounter
}

func NewStepUpServiceWithDB(db *gorm.DB, redis goredis.Cmdable, wa *WebAuthnService) *StepUpService {
	if wa == nil && db != nil {
		wa = NewWebAuthnServiceWithDB(db, redis)
	}
	return &StepUpService{
		userDAO:     authdao.NewUserDAO(db),
		webauthn:    wa,
		redis:       redis,
		now:         time.Now,
		memTokens:   make(map[string]memStepUpEntry),
		memCounters: make(map[string]memStepUpCounter),
	}
}

func (s *StepUpService) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func IsValidStepUpScope(scope string) bool {
	return allowedStepUpScopes[strings.TrimSpace(scope)]
}

// GetMethodsContext inspects which fresh verification methods userID can use.
func (s *StepUpService) GetMethodsContext(ctx context.Context, userID uint) (*StepUpMethodsResponse, error) {
	if s == nil || s.userDAO == nil || userID == 0 {
		return nil, ErrStepUpUnavailable
	}
	user, err := s.userDAO.GetUserByIDContext(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}
	hasPasskey := s.webauthn != nil && s.webauthn.HasPasskeysContext(ctx, userID)
	hasTOTP := user.TOTPEnabled && user.TOTPSecret != ""
	hasPassword := strings.TrimSpace(user.Password) != ""

	methods := make([]string, 0, 3)
	if hasPasskey {
		methods = append(methods, "passkey")
	}
	if hasPassword {
		if hasTOTP {
			methods = append(methods, "password_totp")
		} else {
			methods = append(methods, "password")
		}
	}
	return &StepUpMethodsResponse{
		HasPasskey:  hasPasskey,
		HasTOTP:     hasTOTP,
		HasPassword: hasPassword,
		Methods:     methods,
	}, nil
}

// VerifyPasswordContext verifies the user's current password (plus TOTP if enabled)
// and issues a single-use short-lived Step-Up token bound to (userID, tenantID, scope).
func (s *StepUpService) VerifyPasswordContext(ctx context.Context, userID, tenantID uint, req StepUpVerifyRequest) (*StepUpTokenResponse, error) {
	scope := strings.TrimSpace(req.Scope)
	if !IsValidStepUpScope(scope) {
		return nil, ErrStepUpScopeInvalid
	}
	if userID == 0 || strings.TrimSpace(req.CurrentPassword) == "" {
		return nil, ErrStepUpVerificationFailed
	}
	if err := s.checkAttemptLimit(ctx, userID); err != nil {
		return nil, err
	}
	user, err := s.userDAO.GetUserByIDContext(ctx, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrStepUpVerificationFailed
		}
		return nil, ErrStepUpUnavailable
	}
	if user.Status != 1 {
		return nil, ErrStepUpVerificationFailed
	}
	if verifyCurrentPasswordHash(user.Password, req.CurrentPassword) != nil {
		return nil, ErrStepUpVerificationFailed
	}
	method := "password"
	if user.TOTPEnabled && user.TOTPSecret != "" {
		if !validateUserTOTPCodeContext(ctx, userID, req.TOTPCode, user.TOTPSecret, s.redis) {
			return nil, ErrStepUpVerificationFailed
		}
		method = "password_totp"
	}
	if tenantID == 0 {
		tenantID = user.TenantID
	}
	if tenantID == 0 {
		tenantID = 1
	}
	return s.issueToken(ctx, userID, tenantID, scope, method)
}

// BeginPasskeyStepUpContext initiates a WebAuthn assertion ceremony bound to scope.
func (s *StepUpService) BeginPasskeyStepUpContext(ctx context.Context, userID, tenantID uint, scope string) (*PasskeyBeginLoginResult, error) {
	scope = strings.TrimSpace(scope)
	if !IsValidStepUpScope(scope) {
		return nil, ErrStepUpScopeInvalid
	}
	if s == nil || s.webauthn == nil {
		return nil, ErrStepUpUnavailable
	}
	if err := s.checkAttemptLimit(ctx, userID); err != nil {
		return nil, err
	}
	return s.webauthn.BeginStepUpContext(ctx, userID, tenantID, scope)
}

// FinishPasskeyStepUpContext verifies the Passkey assertion (including SignCount clone check)
// and issues a single-use short-lived Step-Up token for the ceremony's bound scope.
func (s *StepUpService) FinishPasskeyStepUpContext(ctx context.Context, userID, tenantID uint, ceremonyID string, rawCredential []byte) (*StepUpTokenResponse, error) {
	if s == nil || s.webauthn == nil {
		return nil, ErrStepUpUnavailable
	}
	res, err := s.webauthn.FinishStepUpContext(ctx, userID, ceremonyID, rawCredential)
	if err != nil {
		return nil, err
	}
	if tenantID == 0 && res.User != nil {
		tenantID = res.User.TenantID
	}
	if tenantID == 0 {
		tenantID = 1
	}
	return s.issueToken(ctx, userID, tenantID, res.Scope, "passkey")
}

// ConsumeTokenContext atomically consumes a Step-Up token and validates its (userID, tenantID, scope) binding.
// Any failed validation still burns the token so attackers cannot probe or replay it.
func (s *StepUpService) ConsumeTokenContext(ctx context.Context, rawToken string, userID, tenantID uint, expectedScope string) error {
	rawToken = strings.TrimSpace(rawToken)
	expectedScope = strings.TrimSpace(expectedScope)
	if s == nil || rawToken == "" || userID == 0 || !IsValidStepUpScope(expectedScope) {
		return ErrStepUpTokenInvalid
	}
	key := stepUpTokenRedisKey(rawToken)
	var raw string
	if isUsableRedis(s.redis) {
		if val, err := s.redis.GetDel(ctx, key).Result(); err == nil && val != "" {
			raw = val
		}
	}
	if raw == "" {
		s.memMu.Lock()
		entry, ok := s.memTokens[key]
		if ok {
			delete(s.memTokens, key)
		}
		s.memMu.Unlock()
		if !ok || s.currentTime().After(entry.expiresAt) {
			return ErrStepUpTokenInvalid
		}
		raw = entry.raw
	}

	var rec stepUpTokenRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return ErrStepUpTokenInvalid
	}
	if rec.UserID != userID || rec.Scope != expectedScope {
		return ErrStepUpTokenInvalid
	}
	if tenantID > 0 && rec.TenantID > 0 && rec.TenantID != tenantID {
		return ErrStepUpTokenInvalid
	}
	if rec.ExpiresAt > 0 && s.currentTime().Unix() > rec.ExpiresAt {
		return ErrStepUpTokenInvalid
	}
	return nil
}

func (s *StepUpService) issueToken(ctx context.Context, userID, tenantID uint, scope, method string) (*StepUpTokenResponse, error) {
	rawRand, err := randomBase64URL(32)
	if err != nil {
		return nil, ErrStepUpUnavailable
	}
	jti, err := randomBase64URL(12)
	if err != nil {
		return nil, ErrStepUpUnavailable
	}
	token := "stepup_" + rawRand
	now := s.currentTime()
	rec := stepUpTokenRecord{
		UserID:    userID,
		TenantID:  tenantID,
		Scope:     scope,
		Method:    method,
		JTI:       jti,
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(StepUpTokenTTL).Unix(),
	}
	payload, err := json.Marshal(rec)
	if err != nil {
		return nil, ErrStepUpUnavailable
	}
	key := stepUpTokenRedisKey(token)
	storedInRedis := false
	if isUsableRedis(s.redis) {
		if err := s.redis.Set(ctx, key, string(payload), StepUpTokenTTL).Err(); err == nil {
			storedInRedis = true
		}
	}
	if !storedInRedis {
		s.memMu.Lock()
		if s.memTokens == nil {
			s.memTokens = make(map[string]memStepUpEntry)
		}
		for k, v := range s.memTokens {
			if now.After(v.expiresAt) {
				delete(s.memTokens, k)
			}
		}
		s.memTokens[key] = memStepUpEntry{
			raw:       string(payload),
			expiresAt: now.Add(StepUpTokenTTL),
		}
		s.memMu.Unlock()
	}
	return &StepUpTokenResponse{
		StepUpToken: token,
		Scope:       scope,
		Method:      method,
		ExpiresIn:   int(StepUpTokenTTL.Seconds()),
	}, nil
}

func (s *StepUpService) checkAttemptLimit(ctx context.Context, userID uint) error {
	key := fmt.Sprintf("%s%d", stepUpRateKeyPrefix, userID)
	if isUsableRedis(s.redis) {
		count, err := stepUpRateLimitScript.Run(ctx, s.redis, []string{key}, int64(StepUpRateLimitWindow.Seconds())).Int64()
		if err == nil {
			if count > StepUpRateLimitAttempts {
				return ErrStepUpRateLimited
			}
			return nil
		}
	}
	s.memMu.Lock()
	defer s.memMu.Unlock()
	if s.memCounters == nil {
		s.memCounters = make(map[string]memStepUpCounter)
	}
	now := s.currentTime()
	entry := s.memCounters[key]
	if now.After(entry.expiresAt) {
		entry = memStepUpCounter{count: 0, expiresAt: now.Add(StepUpRateLimitWindow)}
	}
	entry.count++
	s.memCounters[key] = entry
	if entry.count > StepUpRateLimitAttempts {
		return ErrStepUpRateLimited
	}
	return nil
}

func stepUpTokenRedisKey(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return stepUpTokenKeyPrefix + hex.EncodeToString(sum[:])
}

// IsPrivilegedPATScopes determines whether creating a PAT with the requested
// scopes requires fresh Step-Up verification (`pat.create.privileged`).
// Scopes are normalized first so empty or blank-only lists (which default to
// "*") are always treated as privileged, along with wildcards, admin/system/
// auth/ai:model namespaces, and mutating/elevated action scopes.
func IsPrivilegedPATScopes(scopes []string) bool {
	normalized := NormalizePATScopes(scopes)
	for _, raw := range normalized {
		sc := strings.ToLower(raw)
		if sc == "*" || sc == "*:*" || sc == "*:*:*" ||
			strings.Contains(sc, "*") ||
			strings.HasPrefix(sc, "admin:") ||
			strings.HasPrefix(sc, "system:") ||
			strings.HasPrefix(sc, "auth:") ||
			strings.HasPrefix(sc, "ai:model:") ||
			strings.HasSuffix(sc, ":create") ||
			strings.HasSuffix(sc, ":update") ||
			strings.HasSuffix(sc, ":write") ||
			strings.HasSuffix(sc, ":delete") ||
			strings.HasSuffix(sc, ":manage") ||
			strings.HasSuffix(sc, ":admin") ||
			strings.HasSuffix(sc, ":export") ||
			strings.HasSuffix(sc, ":reset") ||
			strings.HasSuffix(sc, ":publish") ||
			strings.HasSuffix(sc, ":approve") ||
			strings.HasSuffix(sc, ":run") ||
			strings.HasSuffix(sc, ".write") ||
			strings.HasSuffix(sc, ".manage") ||
			strings.HasSuffix(sc, ".admin") ||
			strings.HasSuffix(sc, ".delete") {
			return true
		}
	}
	return false
}
