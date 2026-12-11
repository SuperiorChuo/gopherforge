package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	jwtpkg "github.com/go-admin-kit/services/shared/pkg/jwt"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	goredis "github.com/redis/go-redis/v9"
)

// RedisClient is the Redis command subset used by CacheService.
type RedisClient interface {
	Set(ctx context.Context, key string, value any, expiration time.Duration) *goredis.StatusCmd
	SetNX(ctx context.Context, key string, value any, expiration time.Duration) *goredis.BoolCmd
	Get(ctx context.Context, key string) *goredis.StringCmd
	GetDel(ctx context.Context, key string) *goredis.StringCmd
	Del(ctx context.Context, keys ...string) *goredis.IntCmd
	SMembers(ctx context.Context, key string) *goredis.StringSliceCmd
	TxPipeline() goredis.Pipeliner
}

// CacheService provides Redis-backed cache operations.
type CacheService struct {
	client RedisClient
}

// defaultCacheService is the package-level instance shared by callers that use
// the package Redis client. CacheService holds no per-request state, so the auth
// middlewares can reuse one value instead of allocating per request.
var defaultCacheService = &CacheService{}

// NewCacheService returns the shared CacheService backed by the package Redis
// client. It is safe for concurrent use and allocates nothing.
func NewCacheService() *CacheService {
	return defaultCacheService
}

// NewCacheServiceWithClient creates a CacheService backed by the provided Redis client.
func NewCacheServiceWithClient(client RedisClient) *CacheService {
	return &CacheService{client: client}
}

// Cache key templates.
const (
	KeyJWTBlacklist         = "jwt:blacklist:%s"
	KeyLoginCaptcha         = "login:captcha:%s"
	KeyOAuthState           = "oauth:state:%s"
	KeyUserInfo             = "user:info:%d"
	KeyUserPermissions      = "user:permissions:%d"
	KeyUserPermissionsIndex = "user:permissions:index"
	KeyUserRoles            = "user:roles:%d"
	KeyUserRolesIndex       = "user:roles:index"
	// KeyUserPermHeader stores the normalized X-Auth-Permissions header string
	// produced by the ForwardAuth verify handler ("*" / "" / "a,b,c").
	KeyUserPermHeader      = "user:permheader:%d"
	KeyUserPermHeaderIndex = "user:permheader:index"
	// KeyPATAuth caches a validated Personal Access Token identity by SHA-256 hash.
	KeyPATAuth      = "pat:auth:%s"
	KeyPATUserIndex = "pat:user:%d"
)

// Cache expiration durations.
const (
	JWTBlacklistExpire    = 24 * time.Hour
	LoginCaptchaExpire    = 5 * time.Minute
	OAuthStateExpire      = 10 * time.Minute
	UserInfoExpire        = 1 * time.Hour
	UserPermissionsExpire = 1 * time.Hour
	UserRolesExpire       = 1 * time.Hour
	UserPermHeaderExpire  = 1 * time.Hour
	PATAuthExpire         = 5 * time.Minute
)

var (
	ErrOAuthStateNotFound      = errors.New("oauth state not found")
	ErrOAuthStateAlreadyExists = errors.New("oauth state already exists")
	ErrCacheUnavailable        = errors.New("redis cache unavailable")
)

func (s *CacheService) AddJWTToBlacklistContext(ctx context.Context, token string, expire time.Duration) error {
	tokenID, err := tokenIDFromJWT(token)
	if err != nil {
		return err
	}
	key := fmt.Sprintf(KeyJWTBlacklist, tokenID)
	if err := s.redisClient().Set(ctx, key, "1", expire).Err(); err != nil {
		return err
	}
	if s.useDefaultL1() {
		jwtpkg.MarkTokenIDBlacklistedL1(tokenID, expire)
	}
	s.publishAuthInvalidate(ctx, "jti:"+tokenID)
	return nil
}

func (s *CacheService) IsJWTInBlacklistContext(ctx context.Context, token string) bool {
	tokenID, err := tokenIDFromJWT(token)
	if err != nil {
		return false
	}
	key := fmt.Sprintf(KeyJWTBlacklist, tokenID)
	result, err := s.redisClient().Get(ctx, key).Result()
	return err == nil && result == "1"
}

func (s *CacheService) RemoveJWTFromBlacklistContext(ctx context.Context, token string) error {
	tokenID, err := tokenIDFromJWT(token)
	if err != nil {
		return err
	}
	key := fmt.Sprintf(KeyJWTBlacklist, tokenID)
	if err := s.redisClient().Del(ctx, key).Err(); err != nil {
		return err
	}
	if s.useDefaultL1() {
		jwtpkg.EvictTokenIDL1(tokenID)
	}
	s.publishAuthInvalidate(ctx, "jti-del:"+tokenID)
	return nil
}

func (s *CacheService) AddTokenToBlacklistUntilExpiryContext(ctx context.Context, token string, expiresAt time.Time) error {
	expire := time.Until(expiresAt)
	if expire <= 0 {
		return nil
	}
	return s.AddJWTToBlacklistContext(ctx, token, expire)
}

func tokenIDFromJWT(token string) (string, error) {
	tokenID, err := jwtpkg.TokenID(token)
	if err != nil {
		return "", jwtpkg.ErrInvalidToken
	}
	return tokenID, nil
}

func (s *CacheService) SetLoginCaptchaContext(ctx context.Context, key string, captcha string) error {
	cacheKey := fmt.Sprintf(KeyLoginCaptcha, key)
	return s.redisClient().Set(ctx, cacheKey, captcha, LoginCaptchaExpire).Err()
}

func (s *CacheService) GetLoginCaptchaContext(ctx context.Context, key string) (string, error) {
	cacheKey := fmt.Sprintf(KeyLoginCaptcha, key)
	return s.redisClient().Get(ctx, cacheKey).Result()
}

func (s *CacheService) DelLoginCaptchaContext(ctx context.Context, key string) error {
	cacheKey := fmt.Sprintf(KeyLoginCaptcha, key)
	return s.redisClient().Del(ctx, cacheKey).Err()
}

func (s *CacheService) SetOAuthStateContext(ctx context.Context, state, verifier string, expire time.Duration) error {
	cacheKey := fmt.Sprintf(KeyOAuthState, state)
	if expire <= 0 {
		expire = OAuthStateExpire
	}
	client := s.redisClient()
	if client == nil {
		return ErrCacheUnavailable
	}
	stored, err := client.SetNX(ctx, cacheKey, verifier, expire).Result()
	if err != nil {
		return err
	}
	if !stored {
		return ErrOAuthStateAlreadyExists
	}
	return nil
}

func (s *CacheService) StoreOAuthStateContext(ctx context.Context, state, verifier string, expire time.Duration) error {
	return s.SetOAuthStateContext(ctx, state, verifier, expire)
}

func (s *CacheService) ConsumeOAuthStateContext(ctx context.Context, state string) (string, error) {
	cacheKey := fmt.Sprintf(KeyOAuthState, state)
	client := s.redisClient()
	if client == nil {
		return "", ErrCacheUnavailable
	}
	verifier, err := client.GetDel(ctx, cacheKey).Result()
	if errors.Is(err, goredis.Nil) {
		return "", ErrOAuthStateNotFound
	}
	return verifier, err
}

func (s *CacheService) SetUserInfoContext(ctx context.Context, user *model.User) error {
	key := fmt.Sprintf(KeyUserInfo, user.ID)
	return s.redisClient().Set(ctx, key, user, UserInfoExpire).Err()
}

func (s *CacheService) GetUserInfoContext(ctx context.Context, userID uint) (*model.User, error) {
	key := fmt.Sprintf(KeyUserInfo, userID)
	var user model.User
	err := s.redisClient().Get(ctx, key).Scan(&user)
	return &user, err
}

func (s *CacheService) DelUserInfoContext(ctx context.Context, userID uint) error {
	key := fmt.Sprintf(KeyUserInfo, userID)
	return s.redisClient().Del(ctx, key).Err()
}

func (s *CacheService) SetUserPermissionsContext(ctx context.Context, userID uint, permissions []string) error {
	key := fmt.Sprintf(KeyUserPermissions, userID)
	pipe := s.redisClient().TxPipeline()
	pipe.Del(ctx, key)
	if len(permissions) > 0 {
		pipe.SAdd(ctx, key, stringsToAny(permissions)...)
		pipe.Expire(ctx, key, UserPermissionsExpire)
		pipe.SAdd(ctx, KeyUserPermissionsIndex, key)
		maintainCacheIndex(ctx, pipe, KeyUserPermissionsIndex, UserPermissionsExpire+cacheIndexGrace, true)
	} else {
		pipe.SRem(ctx, KeyUserPermissionsIndex, key)
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (s *CacheService) GetUserPermissionsContext(ctx context.Context, userID uint) ([]string, error) {
	key := fmt.Sprintf(KeyUserPermissions, userID)
	return s.redisClient().SMembers(ctx, key).Result()
}

func (s *CacheService) DelUserPermissionsContext(ctx context.Context, userID uint) error {
	key := fmt.Sprintf(KeyUserPermissions, userID)
	pipe := s.redisClient().TxPipeline()
	pipe.Del(ctx, key)
	pipe.SRem(ctx, KeyUserPermissionsIndex, key)
	_, err := pipe.Exec(ctx)
	return err
}

func (s *CacheService) DelUserPermissionsBatchContext(ctx context.Context, userIDs []uint) error {
	if len(userIDs) == 0 {
		return nil
	}

	keys := make([]string, 0, len(userIDs))
	for _, userID := range userIDs {
		keys = append(keys, fmt.Sprintf(KeyUserPermissions, userID))
	}
	pipe := s.redisClient().TxPipeline()
	pipe.Del(ctx, keys...)
	pipe.SRem(ctx, KeyUserPermissionsIndex, stringsToAny(keys)...)
	_, err := pipe.Exec(ctx)
	return err
}

func (s *CacheService) GetUserPermHeaderContext(ctx context.Context, userID uint) (string, bool) {
	if s.useDefaultL1() {
		if header, ok := defaultAuthL1.getPermHeader(userID); ok {
			return header, true
		}
	}
	key := fmt.Sprintf(KeyUserPermHeader, userID)
	value, err := s.redisClient().Get(ctx, key).Result()
	if err != nil {
		return "", false
	}
	if s.useDefaultL1() {
		defaultAuthL1.setPermHeader(userID, value)
	}
	return value, true
}

func (s *CacheService) SetUserPermHeaderContext(ctx context.Context, userID uint, header string) error {
	key := fmt.Sprintf(KeyUserPermHeader, userID)
	pipe := s.redisClient().TxPipeline()
	pipe.Set(ctx, key, header, UserPermHeaderExpire)
	pipe.SAdd(ctx, KeyUserPermHeaderIndex, key)
	maintainCacheIndex(ctx, pipe, KeyUserPermHeaderIndex, UserPermHeaderExpire+cacheIndexGrace, true)
	_, err := pipe.Exec(ctx)
	if err == nil && s.useDefaultL1() {
		defaultAuthL1.setPermHeader(userID, header)
	}
	return err
}

func (s *CacheService) DelUserPermHeaderBatchContext(ctx context.Context, userIDs []uint) error {
	if len(userIDs) == 0 {
		return nil
	}

	keys := make([]string, 0, len(userIDs))
	for _, userID := range userIDs {
		keys = append(keys, fmt.Sprintf(KeyUserPermHeader, userID))
	}
	pipe := s.redisClient().TxPipeline()
	pipe.Del(ctx, keys...)
	pipe.SRem(ctx, KeyUserPermHeaderIndex, stringsToAny(keys)...)
	_, err := pipe.Exec(ctx)
	if err == nil {
		for _, userID := range userIDs {
			if s.useDefaultL1() {
				defaultAuthL1.evictUser(userID)
			}
			s.publishAuthInvalidate(ctx, fmt.Sprintf("perm:%d", userID))
		}
	}
	return err
}

func (s *CacheService) DelAllUserPermHeadersContext(ctx context.Context) error {
	err := invalidateCacheIndex(ctx, s.redisClient(), KeyUserPermHeaderIndex)
	if err == nil {
		if s.useDefaultL1() {
			ResetL1AuthCache()
		}
		s.publishAuthInvalidate(ctx, "perm-all")
	}
	return err
}

func (s *CacheService) DelAllUserPermissionsContext(ctx context.Context) error {
	err := invalidateCacheIndex(ctx, s.redisClient(), KeyUserPermissionsIndex)
	if err == nil {
		if s.useDefaultL1() {
			ResetL1AuthCache()
		}
		s.publishAuthInvalidate(ctx, "perm-all")
	}
	return err
}

// Role-code cache: same lifetime and same invalidation points as the permission
// cache (see service/system/cache.go). PermissionMiddleware probes super_admin on
// every permission-checked request, so leaving roles uncached defeats the
// permission cache — the request path still queries users plus preloaded roles.
func (s *CacheService) SetUserRolesContext(ctx context.Context, userID uint, roleCodes []string) error {
	key := fmt.Sprintf(KeyUserRoles, userID)
	pipe := s.redisClient().TxPipeline()
	pipe.Del(ctx, key)
	if len(roleCodes) > 0 {
		pipe.SAdd(ctx, key, stringsToAny(roleCodes)...)
		pipe.Expire(ctx, key, UserRolesExpire)
		pipe.SAdd(ctx, KeyUserRolesIndex, key)
		maintainCacheIndex(ctx, pipe, KeyUserRolesIndex, UserRolesExpire+cacheIndexGrace, true)
	} else {
		pipe.SRem(ctx, KeyUserRolesIndex, key)
	}
	_, err := pipe.Exec(ctx)
	if err == nil && s.useDefaultL1() {
		if len(roleCodes) > 0 {
			defaultAuthL1.setRoles(userID, roleCodes)
		} else {
			defaultAuthL1.evictUser(userID)
		}
	}
	return err
}

func (s *CacheService) GetUserRolesContext(ctx context.Context, userID uint) ([]string, error) {
	if s.useDefaultL1() {
		if roles, ok := defaultAuthL1.getRoles(userID); ok {
			return roles, nil
		}
	}
	key := fmt.Sprintf(KeyUserRoles, userID)
	roles, err := s.redisClient().SMembers(ctx, key).Result()
	if err == nil && len(roles) > 0 && s.useDefaultL1() {
		defaultAuthL1.setRoles(userID, roles)
	}
	return roles, err
}

func (s *CacheService) DelUserRolesContext(ctx context.Context, userID uint) error {
	key := fmt.Sprintf(KeyUserRoles, userID)
	pipe := s.redisClient().TxPipeline()
	pipe.Del(ctx, key)
	pipe.SRem(ctx, KeyUserRolesIndex, key)
	_, err := pipe.Exec(ctx)
	if err == nil {
		if s.useDefaultL1() {
			defaultAuthL1.evictUser(userID)
		}
		s.publishAuthInvalidate(ctx, fmt.Sprintf("perm:%d", userID))
	}
	return err
}

func (s *CacheService) DelUserRolesBatchContext(ctx context.Context, userIDs []uint) error {
	if len(userIDs) == 0 {
		return nil
	}

	keys := make([]string, 0, len(userIDs))
	for _, userID := range userIDs {
		keys = append(keys, fmt.Sprintf(KeyUserRoles, userID))
	}
	pipe := s.redisClient().TxPipeline()
	pipe.Del(ctx, keys...)
	pipe.SRem(ctx, KeyUserRolesIndex, stringsToAny(keys)...)
	_, err := pipe.Exec(ctx)
	if err == nil {
		for _, userID := range userIDs {
			if s.useDefaultL1() {
				defaultAuthL1.evictUser(userID)
			}
			s.publishAuthInvalidate(ctx, fmt.Sprintf("perm:%d", userID))
		}
	}
	return err
}

func (s *CacheService) DelAllUserRolesContext(ctx context.Context) error {
	err := invalidateCacheIndex(ctx, s.redisClient(), KeyUserRolesIndex)
	if err == nil {
		if s.useDefaultL1() {
			ResetL1AuthCache()
		}
		s.publishAuthInvalidate(ctx, "perm-all")
	}
	return err
}

func (s *CacheService) useDefaultL1() bool {
	if !defaultAuthL1.enabled.Load() {
		return false
	}
	if s == nil || s.client == nil {
		return true
	}
	return redisstore.Client != nil && s.client == RedisClient(redisstore.Client)
}

func (s *CacheService) redisClient() RedisClient {
	if s != nil && s.client != nil {
		if rc, ok := s.client.(*goredis.Client); ok && rc == nil {
			return nil
		}
		return s.client
	}
	if redisstore.Client == nil {
		return nil
	}
	return redisstore.Client
}

func stringsToAny(values []string) []any {
	items := make([]any, 0, len(values))
	for _, value := range values {
		items = append(items, value)
	}
	return items
}
