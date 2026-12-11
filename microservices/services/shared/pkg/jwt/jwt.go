package jwt

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	jwtlib "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
)

// ParsePreviousSecrets splits a comma-separated list of previous JWT signing secrets.
func ParsePreviousSecrets(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}


// JWTConfig 供 SetConfig 注入（替代各服务 config.Cfg.JWT）。
type JWTConfig struct {
	Secret               string
	PreviousSecrets      []string
	Issuer               string
	AccessTokenExpire    int
	RefreshTokenExpire   int
	RefreshTokenRotation bool
}

var (
	jwtCfgMu sync.RWMutex
	jwtCfg   = JWTConfig{Secret: "replace-with-at-least-32-random-chars", Issuer: "go-admin-kit", AccessTokenExpire: 3600, RefreshTokenExpire: 86400}
)

// SetConfig 注入 JWT 配置（各服务启动时调用）。
func SetConfig(cfg JWTConfig) func() {
	jwtCfgMu.Lock()
	previous := jwtCfg
	if cfg.Secret != "" {
		next := cfg
		if len(cfg.PreviousSecrets) > 0 {
			cleaned := make([]string, 0, len(cfg.PreviousSecrets))
			seen := map[string]struct{}{cfg.Secret: {}}
			for _, sec := range cfg.PreviousSecrets {
				if sec == "" {
					continue
				}
				if _, dup := seen[sec]; dup {
					continue
				}
				seen[sec] = struct{}{}
				cleaned = append(cleaned, sec)
			}
			next.PreviousSecrets = cleaned
		} else {
			next.PreviousSecrets = nil
		}
		jwtCfg = next
	}
	jwtCfgMu.Unlock()
	return func() { jwtCfgMu.Lock(); jwtCfg = previous; jwtCfgMu.Unlock() }
}

func currentJWTConfig() JWTConfig {
	jwtCfgMu.RLock()
	cfg := jwtCfg
	jwtCfgMu.RUnlock()
	return cfg
}

var (
	ErrInvalidToken   = errors.New("invalid token")
	ErrExpiredToken   = errors.New("token expired")
	ErrTokenNotFound  = errors.New("token not found")
	ErrRevokedToken   = errors.New("token revoked")
	ErrWrongTokenType = errors.New("wrong token type")
)

const (
	AccessTokenType          = "access"
	RefreshTokenType         = "refresh"
	TOTPChallengeTokenType   = "totp_challenge"
	WebSocketTicketTokenType = "ws_ticket"
)

// TokenBlacklistStore stores revoked JWT token IDs.
type TokenBlacklistStore interface {
	SetTokenID(ctx context.Context, tokenID string, expireTime time.Duration) error
	HasTokenID(ctx context.Context, tokenID string) (bool, error)
}

type tokenIDConsumer interface {
	ConsumeTokenID(ctx context.Context, tokenID string, expireTime time.Duration) (bool, error)
}

var (
	tokenBlacklistStoreMu sync.RWMutex
	tokenBlacklistStore   TokenBlacklistStore
)

type redisTokenBlacklistStore struct{ client goredis.Cmdable }

var (
	redisClientMu sync.RWMutex
	redisClient   goredis.Cmdable
)

// SetRedis 注入 redis 客户端（各服务启动时调用），供默认黑名单 store 使用。
func SetRedis(client goredis.Cmdable) {
	redisClientMu.Lock()
	redisClient = client
	redisClientMu.Unlock()
	ResetBlacklistL1()
}

func currentRedis() goredis.Cmdable {
	redisClientMu.RLock()
	client := redisClient
	redisClientMu.RUnlock()
	return client
}

type Claims struct {
	UserID        uint   `json:"user_id"`
	Username      string `json:"username"`
	TenantID      uint   `json:"tenant_id"`
	PlatformAdmin bool   `json:"platform_admin"`
	TokenType     string `json:"token_type"`
	FamilyID      string `json:"fid,omitempty"`
	jwtlib.RegisteredClaims
}

func familyBlacklistID(familyID string) string {
	return "fid:" + familyID
}

// RevokeFamilyContext revokes every token (access and refresh) minted under familyID.
func RevokeFamilyContext(ctx context.Context, familyID string, expireTime time.Duration) error {
	if familyID == "" {
		return ErrInvalidToken
	}
	if expireTime <= 0 {
		expireTime = DefaultRefreshTTL()
	}
	return blacklistTokenIDWithBase(ctx, familyBlacklistID(familyID), expireTime)
}

// DefaultRefreshTTL returns the configured refresh token TTL (falling back to 24h).
func DefaultRefreshTTL() time.Duration {
	cfg := currentJWTConfig()
	ttl := time.Duration(cfg.RefreshTokenExpire) * time.Second
	if ttl <= 0 {
		return 24 * time.Hour
	}
	return ttl
}

// RevokeRefreshFamilyOnReplayContext checks whether refreshToken is a valid-signature,
// unexpired refresh token whose JTI was already rotated/revoked. When refresh token
// rotation is enabled, it revokes the entire token family and returns (claims, true).
func RevokeRefreshFamilyOnReplayContext(ctx context.Context, refreshToken string) (*Claims, bool) {
	cfg := currentJWTConfig()
	if ctx == nil {
		ctx = context.Background()
	}
	claims, err := parseToken(ctx, refreshToken, false)
	if err != nil || claims.TokenType != RefreshTokenType {
		return nil, false
	}
	familyID := claims.FamilyID
	if familyID == "" {
		familyID = claims.ID
	}
	if familyID == "" {
		return claims, false
	}
	if !IsTokenIDBlacklistedContext(ctx, claims.ID) {
		return claims, false
	}
	if cfg.RefreshTokenRotation {
		familyTTL := DefaultRefreshTTL()
		if claims.ExpiresAt != nil {
			if rem := time.Until(claims.ExpiresAt.Time); rem > familyTTL {
				familyTTL = rem
			}
		}
		_ = blacklistTokenIDWithBase(ctx, familyBlacklistID(familyID), familyTTL)
	}
	return claims, true
}

// NormalizeTenantID maps zero/empty tenant to default tenant (id=1).
func NormalizeTenantID(id uint) uint {
	if id == 0 {
		return 1
	}
	return id
}

// SetTokenBlacklistStore replaces the package-level blacklist store and returns a restore function.
func SetTokenBlacklistStore(store TokenBlacklistStore) func() {
	tokenBlacklistStoreMu.Lock()
	previous := tokenBlacklistStore
	if store == nil {
		tokenBlacklistStore = redisTokenBlacklistStore{}
	} else {
		tokenBlacklistStore = store
	}
	tokenBlacklistStoreMu.Unlock()
	ResetBlacklistL1()

	return func() {
		tokenBlacklistStoreMu.Lock()
		tokenBlacklistStore = previous
		tokenBlacklistStoreMu.Unlock()
		ResetBlacklistL1()
	}
}

func GenerateToken(userID uint, username string) (accessToken, refreshToken string, err error) {
	cfg := currentJWTConfig()
	return GenerateTokenWithTenantAndAccessTTL(userID, username, 1, time.Duration(cfg.AccessTokenExpire)*time.Second)
}

func GenerateTokenWithAccessTTL(userID uint, username string, accessTTL time.Duration) (accessToken, refreshToken string, err error) {
	return GenerateTokenWithTenantAndAccessTTL(userID, username, 1, accessTTL)
}

// GenerateTokenWithTenant mints access+refresh for a tenant-scoped user.
func GenerateTokenWithTenant(userID uint, username string, tenantID uint) (accessToken, refreshToken string, err error) {
	cfg := currentJWTConfig()
	return GenerateTokenWithTenantAndAccessTTL(userID, username, tenantID, time.Duration(cfg.AccessTokenExpire)*time.Second)
}

func GenerateTokenWithTenantAndAccessTTL(userID uint, username string, tenantID uint, accessTTL time.Duration) (accessToken, refreshToken string, err error) {
	return GenerateTokenWithTenantPlatformAndAccessTTL(userID, username, tenantID, false, accessTTL)
}

// GenerateTokenWithTenantPlatformAndAccessTTL mints tokens including platform operator flag (M4).
func GenerateTokenWithTenantPlatformAndAccessTTL(userID uint, username string, tenantID uint, platformAdmin bool, accessTTL time.Duration) (accessToken, refreshToken string, err error) {
	cfg := currentJWTConfig()
	now := time.Now()
	tenantID = NormalizeTenantID(tenantID)
	if accessTTL <= 0 {
		accessTTL = time.Duration(cfg.AccessTokenExpire) * time.Second
	}

	familyID := uuid.NewString()
	accessClaims := Claims{
		UserID:        userID,
		Username:      username,
		TenantID:      tenantID,
		PlatformAdmin: platformAdmin,
		TokenType:     AccessTokenType,
		FamilyID:      familyID,
		RegisteredClaims: jwtlib.RegisteredClaims{
			ExpiresAt: jwtlib.NewNumericDate(now.Add(accessTTL)),
			IssuedAt:  jwtlib.NewNumericDate(now),
			NotBefore: jwtlib.NewNumericDate(now),
			Issuer:    cfg.Issuer,
			Subject:   fmt.Sprintf("%d", userID),
			ID:        uuid.NewString(),
		},
	}

	accessToken, err = jwtlib.NewWithClaims(jwtlib.SigningMethodHS256, accessClaims).SignedString([]byte(cfg.Secret))
	if err != nil {
		return "", "", err
	}

	refreshClaims := Claims{
		UserID:        userID,
		Username:      username,
		TenantID:      tenantID,
		PlatformAdmin: platformAdmin,
		TokenType:     RefreshTokenType,
		FamilyID:      familyID,
		RegisteredClaims: jwtlib.RegisteredClaims{
			ExpiresAt: jwtlib.NewNumericDate(now.Add(time.Duration(cfg.RefreshTokenExpire) * time.Second)),
			IssuedAt:  jwtlib.NewNumericDate(now),
			NotBefore: jwtlib.NewNumericDate(now),
			Issuer:    cfg.Issuer,
			Subject:   fmt.Sprintf("%d", userID),
			ID:        uuid.NewString(),
		},
	}

	refreshToken, err = jwtlib.NewWithClaims(jwtlib.SigningMethodHS256, refreshClaims).SignedString([]byte(cfg.Secret))
	if err != nil {
		return "", "", err
	}

	return accessToken, refreshToken, nil
}

func GenerateTOTPChallenge(userID uint, username string, ttl time.Duration) (string, error) {
	return GenerateTOTPChallengeWithTenant(userID, username, 1, ttl)
}

func GenerateTOTPChallengeWithTenant(userID uint, username string, tenantID uint, ttl time.Duration) (string, error) {
	return generateSinglePurposeToken(userID, username, tenantID, TOTPChallengeTokenType, ttl, 5*time.Minute)
}

func GenerateWebSocketTicketWithTenant(userID uint, username string, tenantID uint, ttl time.Duration) (string, error) {
	return generateSinglePurposeToken(userID, username, tenantID, WebSocketTicketTokenType, ttl, time.Minute)
}

func GenerateWebSocketTicket(userID uint, username string, ttl time.Duration) (string, error) {
	return generateSinglePurposeToken(userID, username, 1, WebSocketTicketTokenType, ttl, time.Minute)
}

func generateSinglePurposeToken(userID uint, username string, tenantID uint, tokenType string, ttl, defaultTTL time.Duration) (string, error) {
	cfg := currentJWTConfig()
	now := time.Now()
	tenantID = NormalizeTenantID(tenantID)
	if ttl <= 0 {
		ttl = defaultTTL
	}

	claims := Claims{
		UserID:        userID,
		Username:      username,
		TenantID:      tenantID,
		PlatformAdmin: false,
		TokenType:     tokenType,
		RegisteredClaims: jwtlib.RegisteredClaims{
			ExpiresAt: jwtlib.NewNumericDate(now.Add(ttl)),
			IssuedAt:  jwtlib.NewNumericDate(now),
			NotBefore: jwtlib.NewNumericDate(now),
			Issuer:    cfg.Issuer,
			Subject:   fmt.Sprintf("%d", userID),
			ID:        uuid.NewString(),
		},
	}

	return jwtlib.NewWithClaims(jwtlib.SigningMethodHS256, claims).SignedString([]byte(cfg.Secret))
}

func ParseTOTPChallenge(tokenString string) (*Claims, error) {
	claims, err := parseToken(context.Background(), tokenString, true)
	if err != nil {
		return nil, err
	}
	if claims.TokenType != TOTPChallengeTokenType {
		return nil, ErrWrongTokenType
	}
	return claims, nil
}

func ParseWebSocketTicket(tokenString string) (*Claims, error) {
	claims, err := parseToken(context.Background(), tokenString, true)
	if err != nil {
		return nil, err
	}
	if claims.TokenType != WebSocketTicketTokenType {
		return nil, ErrWrongTokenType
	}
	return claims, nil
}

func ParseTokenContext(ctx context.Context, tokenString string) (*Claims, error) {
	return parseToken(ctx, tokenString, true)
}

// ParseRefreshClaimsContext validates a refresh token's signature/revocation
// and returns its claims (including tenant_id). Errors if the token is not a
// refresh token. Used to read the actor's tenant before rotation.
func ParseRefreshClaimsContext(ctx context.Context, tokenString string) (*Claims, error) {
	claims, err := parseToken(ctx, tokenString, true)
	if err != nil {
		return nil, err
	}
	if claims.TokenType != RefreshTokenType {
		return nil, ErrWrongTokenType
	}
	return claims, nil
}

func TokenID(tokenString string) (string, error) {
	claims, err := parseToken(context.Background(), tokenString, false)
	if err != nil || claims.ID == "" {
		return "", ErrInvalidToken
	}
	return claims.ID, nil
}

func parseTokenWithSecrets(tokenString string, secrets []string) (*Claims, error) {
	var lastErr error
	for _, sec := range secrets {
		if sec == "" {
			continue
		}
		token, err := jwtlib.ParseWithClaims(tokenString, &Claims{}, func(token *jwtlib.Token) (any, error) {
			if _, ok := token.Method.(*jwtlib.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
			}
			return []byte(sec), nil
		})
		if err == nil {
			claims, ok := token.Claims.(*Claims)
			if !ok || !token.Valid {
				return nil, ErrInvalidToken
			}
			return claims, nil
		}
		lastErr = err
		// Only fall back to previous keys when signature validation failed.
		if !errors.Is(err, jwtlib.ErrTokenSignatureInvalid) {
			break
		}
	}
	if lastErr != nil && (errors.Is(lastErr, jwtlib.ErrTokenExpired) || lastErr.Error() == "token is expired") {
		return nil, ErrExpiredToken
	}
	return nil, ErrInvalidToken
}

func parseToken(ctx context.Context, tokenString string, checkRevocation bool) (*Claims, error) {
	cfg := currentJWTConfig()
	if ctx == nil {
		ctx = context.Background()
	}

	secrets := make([]string, 0, 1+len(cfg.PreviousSecrets))
	secrets = append(secrets, cfg.Secret)
	secrets = append(secrets, cfg.PreviousSecrets...)

	claims, err := parseTokenWithSecrets(tokenString, secrets)
	if err != nil {
		return nil, err
	}
	if checkRevocation {
		if IsTokenIDBlacklistedContext(ctx, claims.ID) {
			return nil, ErrRevokedToken
		}
		if claims.FamilyID != "" && IsTokenIDBlacklistedContext(ctx, familyBlacklistID(claims.FamilyID)) {
			return nil, ErrRevokedToken
		}
	}
	return claims, nil
}

func RefreshToken(refreshToken string) (accessToken, newRefreshToken string, err error) {
	return refreshTokenWithBase(context.Background(), refreshToken)
}

func RefreshTokenContext(ctx context.Context, refreshToken string) (accessToken, newRefreshToken string, err error) {
	return refreshTokenWithBase(ctx, refreshToken)
}

func refreshTokenWithBase(ctx context.Context, refreshToken string) (accessToken, newRefreshToken string, err error) {
	cfg := currentJWTConfig()
	if ctx == nil {
		ctx = context.Background()
	}

	// Validate signature, expiry and token type first so we can distinguish a
	// rotated-token replay from a forged/expired token and revoke the entire family.
	claims, err := parseToken(ctx, refreshToken, false)
	if err != nil {
		return "", "", err
	}
	if claims.TokenType != RefreshTokenType {
		return "", "", ErrWrongTokenType
	}

	familyID := claims.FamilyID
	if familyID == "" {
		familyID = claims.ID
	}
	familyTTL := DefaultRefreshTTL()
	if claims.ExpiresAt != nil {
		if rem := time.Until(claims.ExpiresAt.Time); rem > familyTTL {
			familyTTL = rem
		}
	}
	if familyID != "" && IsTokenIDBlacklistedContext(ctx, familyBlacklistID(familyID)) {
		return "", "", ErrRevokedToken
	}
	if IsTokenIDBlacklistedContext(ctx, claims.ID) {
		// Replay of an already-rotated/revoked refresh token: revoke the entire token
		// family so both the attacker's rotated pair and any sibling tokens are invalidated.
		if cfg.RefreshTokenRotation && familyID != "" {
			_ = blacklistTokenIDWithBase(ctx, familyBlacklistID(familyID), familyTTL)
		}
		return "", "", ErrRevokedToken
	}

	now := time.Now()
	newAccessClaims := Claims{
		UserID:        claims.UserID,
		Username:      claims.Username,
		TenantID:      NormalizeTenantID(claims.TenantID),
		PlatformAdmin: claims.PlatformAdmin,
		TokenType:     AccessTokenType,
		FamilyID:      familyID,
		RegisteredClaims: jwtlib.RegisteredClaims{
			ExpiresAt: jwtlib.NewNumericDate(now.Add(time.Duration(cfg.AccessTokenExpire) * time.Second)),
			IssuedAt:  jwtlib.NewNumericDate(now),
			NotBefore: jwtlib.NewNumericDate(now),
			Issuer:    cfg.Issuer,
			Subject:   fmt.Sprintf("%d", claims.UserID),
			ID:        uuid.NewString(),
		},
	}

	accessToken, err = jwtlib.NewWithClaims(jwtlib.SigningMethodHS256, newAccessClaims).SignedString([]byte(cfg.Secret))
	if err != nil {
		return "", "", err
	}

	if !cfg.RefreshTokenRotation {
		return accessToken, refreshToken, nil
	}

	now = time.Now()
	newRefreshClaims := Claims{
		UserID:        claims.UserID,
		Username:      claims.Username,
		TenantID:      NormalizeTenantID(claims.TenantID),
		PlatformAdmin: claims.PlatformAdmin,
		TokenType:     RefreshTokenType,
		FamilyID:      familyID,
		RegisteredClaims: jwtlib.RegisteredClaims{
			ExpiresAt: jwtlib.NewNumericDate(now.Add(time.Duration(cfg.RefreshTokenExpire) * time.Second)),
			IssuedAt:  jwtlib.NewNumericDate(now),
			NotBefore: jwtlib.NewNumericDate(now),
			Issuer:    cfg.Issuer,
			Subject:   fmt.Sprintf("%d", claims.UserID),
			ID:        uuid.NewString(),
		},
	}

	newRefreshToken, err = jwtlib.NewWithClaims(jwtlib.SigningMethodHS256, newRefreshClaims).SignedString([]byte(cfg.Secret))
	if err != nil {
		return "", "", err
	}

	// Atomically claim the old refresh token. A concurrent request may have
	// passed the revocation read above before this point; SETNX-backed consume
	// ensures only one of them can mint a rotated pair successfully, and any
	// concurrent replay invalidates the whole session family.
	expireTime := time.Until(claims.ExpiresAt.Time)
	consumed, err := ConsumeTokenID(ctx, claims.ID, expireTime)
	if err != nil {
		return "", "", err
	}
	if !consumed {
		if familyID != "" {
			_ = blacklistTokenIDWithBase(ctx, familyBlacklistID(familyID), familyTTL)
		}
		return "", "", ErrRevokedToken
	}

	return accessToken, newRefreshToken, nil
}

func BlacklistToken(tokenString string, expireTime time.Duration) error {
	return blacklistTokenWithBase(context.Background(), tokenString, expireTime)
}

func BlacklistTokenContext(ctx context.Context, tokenString string, expireTime time.Duration) error {
	return blacklistTokenWithBase(ctx, tokenString, expireTime)
}

func blacklistTokenWithBase(ctx context.Context, tokenString string, expireTime time.Duration) error {
	claims, err := parseToken(ctx, tokenString, false)
	if err != nil || claims.ID == "" {
		return ErrInvalidToken
	}
	return blacklistTokenIDWithBase(ctx, claims.ID, expireTime)
}

func BlacklistTokenID(tokenID string, expireTime time.Duration) error {
	return blacklistTokenIDWithBase(context.Background(), tokenID, expireTime)
}

func BlacklistTokenIDContext(ctx context.Context, tokenID string, expireTime time.Duration) error {
	return blacklistTokenIDWithBase(ctx, tokenID, expireTime)
}

func blacklistTokenIDWithBase(ctx context.Context, tokenID string, expireTime time.Duration) error {
	if tokenID == "" {
		return ErrInvalidToken
	}
	if expireTime <= 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return currentTokenBlacklistStore().SetTokenID(ctx, tokenID, expireTime)
}

func ConsumeTokenID(ctx context.Context, tokenID string, expireTime time.Duration) (bool, error) {
	if tokenID == "" {
		return false, ErrInvalidToken
	}
	if expireTime <= 0 {
		return false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	store := currentTokenBlacklistStore()
	if consumer, ok := store.(tokenIDConsumer); ok {
		return consumer.ConsumeTokenID(ctx, tokenID, expireTime)
	}

	used, err := store.HasTokenID(ctx, tokenID)
	if err != nil {
		return false, err
	}
	if used {
		return false, nil
	}
	if err := store.SetTokenID(ctx, tokenID, expireTime); err != nil {
		return false, err
	}
	return true, nil
}

func RevokeToken(tokenString string, claims *Claims) error {
	return revokeTokenWithBase(context.Background(), tokenString, claims)
}

func RevokeTokenContext(ctx context.Context, tokenString string, claims *Claims) error {
	return revokeTokenWithBase(ctx, tokenString, claims)
}

func revokeTokenWithBase(ctx context.Context, tokenString string, claims *Claims) error {
	if claims == nil || claims.ExpiresAt == nil {
		return ErrInvalidToken
	}
	if ctx == nil {
		ctx = context.Background()
	}
	expireTime := time.Until(claims.ExpiresAt.Time)
	if expireTime <= 0 {
		return nil
	}
	tokenID := claims.ID
	if tokenID == "" {
		parsed, err := parseToken(ctx, tokenString, false)
		if err != nil || parsed.ID == "" {
			return ErrInvalidToken
		}
		tokenID = parsed.ID
	}
	return blacklistTokenIDWithBase(ctx, tokenID, expireTime)
}

func IsTokenBlacklistedContext(ctx context.Context, tokenString string) bool {
	claims, err := parseToken(ctx, tokenString, false)
	if err != nil || claims.ID == "" {
		return false
	}
	return IsTokenIDBlacklistedContext(ctx, claims.ID)
}

func IsTokenIDBlacklistedContext(ctx context.Context, tokenID string) bool {
	if tokenID == "" {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ok, err := currentTokenBlacklistStore().HasTokenID(ctx, tokenID)
	return err == nil && ok
}

func blacklistKey(tokenID string) string {
	return fmt.Sprintf("jwt:blacklist:%s", tokenID)
}

func currentTokenBlacklistStore() TokenBlacklistStore {
	tokenBlacklistStoreMu.RLock()
	store := tokenBlacklistStore
	tokenBlacklistStoreMu.RUnlock()
	if store == nil {
		return redisTokenBlacklistStore{client: currentRedis()}
	}
	return store
}

func (s redisTokenBlacklistStore) SetTokenID(ctx context.Context, tokenID string, expireTime time.Duration) error {
	if s.client == nil {
		return errors.New("redis client is not configured")
	}
	if err := s.client.Set(ctx, blacklistKey(tokenID), "1", expireTime).Err(); err != nil {
		return err
	}
	MarkTokenIDBlacklistedL1(tokenID, expireTime)
	publishTokenRevoked(ctx, s.client, tokenID)
	return nil
}

func (s redisTokenBlacklistStore) HasTokenID(ctx context.Context, tokenID string) (bool, error) {
	if s.client == nil {
		return false, nil
	}
	if blacklisted, ok := defaultBlacklistL1.get(tokenID); ok {
		return blacklisted, nil
	}
	result, err := s.client.Get(ctx, blacklistKey(tokenID)).Result()
	if err == nil {
		isBlacklisted := result == "1"
		if isBlacklisted {
			defaultBlacklistL1.set(tokenID, true, blacklistL1MaxPositiveTTL)
		} else {
			defaultBlacklistL1.set(tokenID, false, blacklistL1NegativeTTL)
		}
		return isBlacklisted, nil
	}
	if errors.Is(err, goredis.Nil) {
		defaultBlacklistL1.set(tokenID, false, blacklistL1NegativeTTL)
		return false, nil
	}
	return false, nil
}

func (s redisTokenBlacklistStore) ConsumeTokenID(ctx context.Context, tokenID string, expireTime time.Duration) (bool, error) {
	if s.client == nil {
		return false, errors.New("redis client is not configured")
	}
	ok, err := s.client.SetNX(ctx, blacklistKey(tokenID), "1", expireTime).Result()
	if err == nil && ok {
		MarkTokenIDBlacklistedL1(tokenID, expireTime)
		publishTokenRevoked(ctx, s.client, tokenID)
	}
	return ok, err
}
