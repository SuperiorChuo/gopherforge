package system

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/jwt"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	goredis "github.com/redis/go-redis/v9"
)

type OnlineUser struct {
	// TenantID scopes the session. Sessions written before this field existed
	// decode as 0 and, per this codebase's 0-means-default convention, are
	// attributed to the default tenant rather than hidden outright. On a
	// multi-tenant deployment that briefly shows pre-upgrade sessions to the
	// default tenant's operators; the window closes as those tokens expire.
	TenantID             uint      `json:"tenant_id"`
	UserID               uint      `json:"user_id"`
	Username             string    `json:"username"`
	Nickname             string    `json:"nickname"`
	IP                   string    `json:"ip"`
	Location             string    `json:"location"`
	Browser              string    `json:"browser"`
	OS                   string    `json:"os"`
	LoginTime            time.Time `json:"login_time"`
	TokenID              string    `json:"token_id"`
	FamilyID             string    `json:"family_id,omitempty"`
	AccessTokenExpiresAt time.Time `json:"access_token_expires_at,omitempty"`
}

// OnlineUserRedisClient is the Redis command subset used by OnlineUserService.
type OnlineUserRedisClient interface {
	Get(ctx context.Context, key string) *goredis.StringCmd
	ZRange(ctx context.Context, key string, start, stop int64) *goredis.StringSliceCmd
	MGet(ctx context.Context, keys ...string) *goredis.SliceCmd
	Exists(ctx context.Context, keys ...string) *goredis.IntCmd
	ZRem(ctx context.Context, key string, members ...any) *goredis.IntCmd
	ZCard(ctx context.Context, key string) *goredis.IntCmd
	ZRemRangeByScore(ctx context.Context, key, min, max string) *goredis.IntCmd
	TxPipeline() goredis.Pipeliner
}

type OnlineUserService struct {
	client OnlineUserRedisClient
}

// NewOnlineUserService creates a service backed by the package Redis client.
func NewOnlineUserService() *OnlineUserService {
	return &OnlineUserService{}
}

// NewOnlineUserServiceWithClient creates a service backed by the provided Redis client.
func NewOnlineUserServiceWithClient(client OnlineUserRedisClient) *OnlineUserService {
	return &OnlineUserService{client: client}
}

const (
	onlineUserPrefix = "online_user:"
	// Legacy global index key retained only for best-effort ZREM cleanup of
	// pre-upgrade sessions. New writes never populate this key because all
	// readers use tenant-scoped or user-scoped indexes and an unpruned global
	// ZSet leaks unboundedly under Redis noeviction.
	onlineUserIndexKey        = "online_users"
	onlineUserUserIndexPrefix = "online_users:user:"
	// Per-tenant index consumed by system-service's console. auth-service is the
	// only writer of sessions, so if this bookkeeping is missing here the console
	// reads an index nothing ever fills and shows an empty list.
	onlineUserTenantIndexPrefix = "online_users:tenant:"
)

func (s *OnlineUserService) SetOnlineUserContext(ctx context.Context, user OnlineUser, expiration time.Duration) error {
	data, err := json.Marshal(user)
	if err != nil {
		return err
	}

	score := onlineUserExpiryScore(expiration, user.AccessTokenExpiresAt)
	indexTTL := onlineUserIndexTTL(expiration, user.AccessTokenExpiresAt)
	now := strconv.FormatInt(time.Now().Unix(), 10)
	userIndexKey := onlineUserUserIndexKey(user.UserID)
	tenantIndexKey := onlineUserTenantIndexKey(tenant.Normalize(user.TenantID))

	pipe := s.redisClient().TxPipeline()
	pipe.Set(ctx, onlineUserKey(user.TokenID), data, expiration)
	// Prune already-expired members on write so continuously active users or
	// tenants cannot accumulate stale tokens even if nobody reads the console,
	// and apply a sliding TTL (NX then GT) so idle index keys expire cleanly
	// under Redis noeviction without ever cutting a longer-lived member short.
	pipe.ZRemRangeByScore(ctx, userIndexKey, "-inf", now)
	pipe.ZAdd(ctx, userIndexKey, goredis.Z{
		Score:  score,
		Member: user.TokenID,
	})
	if indexTTL > 0 {
		pipe.ExpireNX(ctx, userIndexKey, indexTTL)
		pipe.ExpireGT(ctx, userIndexKey, indexTTL)
	}
	pipe.ZRemRangeByScore(ctx, tenantIndexKey, "-inf", now)
	pipe.ZAdd(ctx, tenantIndexKey, goredis.Z{
		Score:  score,
		Member: user.TokenID,
	})
	if indexTTL > 0 {
		pipe.ExpireNX(ctx, tenantIndexKey, indexTTL)
		pipe.ExpireGT(ctx, tenantIndexKey, indexTTL)
	}
	_, err = pipe.Exec(ctx)
	return err
}

func (s *OnlineUserService) RemoveOnlineUserContext(ctx context.Context, tokenID string) error {
	var userIndexKey, tenantIndexKey string
	client := s.redisClient()
	if client == nil {
		return nil
	}
	if data, err := client.Get(ctx, onlineUserKey(tokenID)).Result(); err == nil {
		var user OnlineUser
		if json.Unmarshal([]byte(data), &user) == nil {
			userIndexKey = onlineUserUserIndexKey(user.UserID)
			tenantIndexKey = onlineUserTenantIndexKey(tenant.Normalize(user.TenantID))
		}
	} else if err != goredis.Nil {
		return err
	}

	pipe := client.TxPipeline()
	pipe.Del(ctx, onlineUserKey(tokenID))
	pipe.ZRem(ctx, onlineUserIndexKey, tokenID)
	if userIndexKey != "" {
		pipe.ZRem(ctx, userIndexKey, tokenID)
	}
	if tenantIndexKey != "" {
		pipe.ZRem(ctx, tenantIndexKey, tokenID)
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (s *OnlineUserService) GetOnlineUsersContext(ctx context.Context) ([]OnlineUser, error) {
	return s.getIndexedOnlineUsers(ctx, onlineUserTenantIndexKey(tenant.FromContextOrDefault(ctx)))
}

func (s *OnlineUserService) GetOnlineUserCountContext(ctx context.Context) (int64, error) {
	tenantIndexKey := onlineUserTenantIndexKey(tenant.FromContextOrDefault(ctx))
	if err := s.pruneExpiredIndex(ctx, tenantIndexKey); err != nil {
		return 0, err
	}
	return s.redisClient().ZCard(ctx, tenantIndexKey).Result()
}

func (s *OnlineUserService) ForceLogoutContext(ctx context.Context, tokenID string) error {
	data, err := s.redisClient().Get(ctx, onlineUserKey(tokenID)).Result()
	var targetUserID uint
	if err == nil {
		var user OnlineUser
		if json.Unmarshal([]byte(data), &user) == nil {
			targetUserID = user.UserID
			s.revokeOnlineUserToken(ctx, user, "")
		}
	}
	if targetUserID != 0 {
		_ = s.revokeUserOnlineTokensContext(ctx, targetUserID, "")
	}
	return s.RemoveOnlineUserContext(ctx, tokenID)
}

// RevokeUserTokensContext blacklists every live access token belonging to
// userID and drops their online-session entries.
func (s *OnlineUserService) RevokeUserTokensContext(ctx context.Context, userID uint) error {
	return s.RevokeUserTokensExceptContext(ctx, userID, "")
}

// RevokeUserTokensExceptContext blacklists every live access token belonging to
// userID except exceptTokenID (when non-empty). Safe no-op when Redis is unset.
func (s *OnlineUserService) RevokeUserTokensExceptContext(ctx context.Context, userID uint, exceptTokenID string) error {
	if s == nil || userID == 0 || s.redisClient() == nil {
		return nil
	}
	return s.revokeUserOnlineTokensContext(ctx, userID, exceptTokenID)
}

func (s *OnlineUserService) revokeUserOnlineTokensContext(ctx context.Context, userID uint, exceptTokenID string) error {
	userIndexKey := onlineUserUserIndexKey(userID)
	if err := s.pruneExpiredUserOnlineUsers(ctx, userID); err != nil {
		return err
	}

	client := s.redisClient()
	tokenIDs, err := client.ZRange(ctx, userIndexKey, 0, -1).Result()
	if err != nil {
		return err
	}
	if len(tokenIDs) == 0 {
		return nil
	}

	keys := make([]string, 0, len(tokenIDs))
	for _, tokenID := range tokenIDs {
		keys = append(keys, onlineUserKey(tokenID))
	}
	values, err := client.MGet(ctx, keys...).Result()
	if err != nil {
		return err
	}

	// Resolve the caller's token family so revoking other sessions also revokes
	// their refresh token families without killing the caller's active family.
	exceptFamilyID := ""
	if exceptTokenID != "" {
		for i, value := range values {
			if tokenIDs[i] != exceptTokenID || value == nil {
				continue
			}
			data, ok := value.(string)
			if !ok {
				data = fmt.Sprint(value)
			}
			var current OnlineUser
			if json.Unmarshal([]byte(data), &current) == nil {
				exceptFamilyID = current.FamilyID
			}
			break
		}
	}

	pipe := client.TxPipeline()
	for i, value := range values {
		tokenID := tokenIDs[i]
		if exceptTokenID != "" && tokenID == exceptTokenID {
			continue
		}
		if value == nil {
			pipe.ZRem(ctx, onlineUserIndexKey, tokenID)
			pipe.ZRem(ctx, userIndexKey, tokenID)
			continue
		}

		data, ok := value.(string)
		if !ok {
			data = fmt.Sprint(value)
		}

		var user OnlineUser
		if err := json.Unmarshal([]byte(data), &user); err != nil {
			pipe.ZRem(ctx, onlineUserIndexKey, tokenID)
			pipe.ZRem(ctx, userIndexKey, tokenID)
			continue
		}
		if user.TokenID == "" {
			user.TokenID = tokenID
		}
		if user.UserID != userID {
			pipe.ZRem(ctx, userIndexKey, tokenID)
			continue
		}

		s.revokeOnlineUserToken(ctx, user, exceptFamilyID)
		pipe.Del(ctx, onlineUserKey(tokenID))
		pipe.ZRem(ctx, onlineUserIndexKey, tokenID)
		pipe.ZRem(ctx, userIndexKey, tokenID)
		pipe.ZRem(ctx, onlineUserTenantIndexKey(tenant.Normalize(user.TenantID)), tokenID)
	}
	_, err = pipe.Exec(ctx)
	return err
}

// GetUserOnlineSessionsContext returns active Redis-tracked sessions for a specific user.
func (s *OnlineUserService) GetUserOnlineSessionsContext(ctx context.Context, userID uint) ([]OnlineUser, error) {
	if userID == 0 {
		return nil, nil
	}
	client := s.redisClient()
	if client == nil {
		return nil, nil
	}
	userIndexKey := onlineUserUserIndexKey(userID)
	if err := s.pruneExpiredUserOnlineUsers(ctx, userID); err != nil {
		return nil, err
	}
	tokenIDs, err := client.ZRange(ctx, userIndexKey, 0, -1).Result()
	if err != nil {
		return nil, err
	}
	if len(tokenIDs) == 0 {
		return []OnlineUser{}, nil
	}
	keys := make([]string, len(tokenIDs))
	for i, tid := range tokenIDs {
		keys[i] = onlineUserKey(tid)
	}
	values, err := client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}
	sessions := make([]OnlineUser, 0, len(values))
	stale := make([]any, 0)
	for i, value := range values {
		if value == nil {
			stale = append(stale, tokenIDs[i])
			continue
		}
		data, ok := value.(string)
		if !ok {
			data = fmt.Sprint(value)
		}
		var u OnlineUser
		if err := json.Unmarshal([]byte(data), &u); err != nil {
			stale = append(stale, tokenIDs[i])
			continue
		}
		if u.TokenID == "" {
			u.TokenID = tokenIDs[i]
		}
		if u.UserID != userID {
			stale = append(stale, tokenIDs[i])
			continue
		}
		sessions = append(sessions, u)
	}
	if len(stale) > 0 {
		_ = client.ZRem(ctx, userIndexKey, stale...).Err()
	}
	return sessions, nil
}

// RevokeUserTokenContext revokes a single session owned by userID.
func (s *OnlineUserService) RevokeUserTokenContext(ctx context.Context, userID uint, tokenID string) (bool, error) {
	if userID == 0 || strings.TrimSpace(tokenID) == "" {
		return false, nil
	}
	client := s.redisClient()
	if client == nil {
		return false, nil
	}
	data, err := client.Get(ctx, onlineUserKey(tokenID)).Result()
	if err == goredis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var user OnlineUser
	if err := json.Unmarshal([]byte(data), &user); err != nil {
		return false, nil
	}
	if user.UserID != userID {
		return false, nil
	}
	if user.TokenID == "" {
		user.TokenID = tokenID
	}
	s.revokeOnlineUserToken(ctx, user, "")
	pipe := client.TxPipeline()
	pipe.Del(ctx, onlineUserKey(tokenID))
	pipe.ZRem(ctx, onlineUserIndexKey, tokenID)
	pipe.ZRem(ctx, onlineUserUserIndexKey(userID), tokenID)
	pipe.ZRem(ctx, onlineUserTenantIndexKey(tenant.Normalize(user.TenantID)), tokenID)
	_, err = pipe.Exec(ctx)
	return err == nil, err
}

func (s *OnlineUserService) revokeOnlineUserToken(ctx context.Context, user OnlineUser, exceptFamilyID string) {
	if user.TokenID != "" && !user.AccessTokenExpiresAt.IsZero() {
		if ttl := time.Until(user.AccessTokenExpiresAt); ttl > 0 {
			_ = jwt.BlacklistTokenIDContext(ctx, user.TokenID, ttl)
		}
	}
	if user.FamilyID != "" && (exceptFamilyID == "" || user.FamilyID != exceptFamilyID) {
		_ = jwt.RevokeFamilyContext(ctx, user.FamilyID, jwt.DefaultRefreshTTL())
	}
}

func (s *OnlineUserService) IsUserOnlineContext(ctx context.Context, tokenID string) bool {
	client := s.redisClient()
	exists, err := client.Exists(ctx, onlineUserKey(tokenID)).Result()
	if err != nil {
		return false
	}
	if exists > 0 {
		return true
	}
	_ = client.ZRem(ctx, onlineUserIndexKey, tokenID).Err()
	return false
}

func (s *OnlineUserService) getIndexedOnlineUsers(ctx context.Context, indexKey string) ([]OnlineUser, error) {
	if err := s.pruneExpiredIndex(ctx, indexKey); err != nil {
		return nil, err
	}

	client := s.redisClient()
	tokenIDs, err := client.ZRange(ctx, indexKey, 0, -1).Result()
	if err != nil {
		return nil, err
	}
	if len(tokenIDs) == 0 {
		return nil, nil
	}

	keys := make([]string, 0, len(tokenIDs))
	for _, tokenID := range tokenIDs {
		keys = append(keys, onlineUserKey(tokenID))
	}
	values, err := client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}

	users := make([]OnlineUser, 0, len(values))
	staleTokenIDs := make([]any, 0)
	for i, value := range values {
		if value == nil {
			staleTokenIDs = append(staleTokenIDs, tokenIDs[i])
			continue
		}

		data, ok := value.(string)
		if !ok {
			data = fmt.Sprint(value)
		}

		var user OnlineUser
		if err := json.Unmarshal([]byte(data), &user); err != nil {
			staleTokenIDs = append(staleTokenIDs, tokenIDs[i])
			continue
		}
		if user.TokenID == "" {
			user.TokenID = tokenIDs[i]
		}
		users = append(users, user)
	}
	if len(staleTokenIDs) > 0 {
		_ = client.ZRem(ctx, indexKey, staleTokenIDs...).Err()
	}
	return users, nil
}

func onlineUserKey(tokenID string) string {
	return onlineUserPrefix + tokenID
}

func onlineUserTenantIndexKey(tenantID uint) string {
	return onlineUserTenantIndexPrefix + strconv.FormatUint(uint64(tenantID), 10)
}

func onlineUserUserIndexKey(userID uint) string {
	return onlineUserUserIndexPrefix + strconv.FormatUint(uint64(userID), 10)
}

func onlineUserExpiryScore(expiration time.Duration, expiresAt time.Time) float64 {
	if !expiresAt.IsZero() {
		return float64(expiresAt.Unix())
	}
	if expiration <= 0 {
		return float64(time.Now().Unix())
	}
	return float64(time.Now().Add(expiration).Unix())
}

func onlineUserIndexTTL(expiration time.Duration, expiresAt time.Time) time.Duration {
	ttl := expiration
	if !expiresAt.IsZero() {
		if remaining := time.Until(expiresAt); remaining > ttl {
			ttl = remaining
		}
	}
	if ttl <= 0 {
		return 0
	}
	if ttl < time.Second {
		return time.Second
	}
	return ttl
}

func (s *OnlineUserService) pruneExpiredIndex(ctx context.Context, indexKey string) error {
	now := strconv.FormatInt(time.Now().Unix(), 10)
	return s.redisClient().ZRemRangeByScore(ctx, indexKey, "-inf", now).Err()
}

func (s *OnlineUserService) pruneExpiredUserOnlineUsers(ctx context.Context, userID uint) error {
	return s.pruneExpiredIndex(ctx, onlineUserUserIndexKey(userID))
}

func (s *OnlineUserService) redisClient() OnlineUserRedisClient {
	if s != nil && s.client != nil {
		if c, ok := s.client.(*goredis.Client); ok && c == nil {
			return nil
		}
		return s.client
	}
	if redisstore.Client == nil {
		return nil
	}
	return redisstore.Client
}

func ParseUserAgent(userAgent string) (browser, os string) {
	ua := strings.ToLower(userAgent)

	// iOS 上所有浏览器都套 WebKit，UA 一律含 "safari"，靠各自前缀区分：
	// Chrome=CriOS、Firefox=FxiOS、Edge=EdgiOS，都必须排在 safari 之前。
	// 另注意现代 Edge 的标记是 "Edg/" 而非 "edge"——按 "edge" 匹配会让
	// Edge 全部落进 Chrome 分支。
	switch {
	case strings.Contains(ua, "crios"):
		browser = "Chrome"
	case strings.Contains(ua, "fxios"):
		browser = "Firefox"
	case strings.Contains(ua, "edg"): // 覆盖桌面 Edg/ 与 iOS EdgiOS/
		browser = "Edge"
	case strings.Contains(ua, "opera") || strings.Contains(ua, "opr"):
		browser = "Opera"
	case strings.Contains(ua, "chrome"):
		browser = "Chrome"
	case strings.Contains(ua, "firefox"):
		browser = "Firefox"
	case strings.Contains(ua, "safari"):
		browser = "Safari"
	case strings.Contains(ua, "msie") || strings.Contains(ua, "trident"):
		browser = "IE"
	default:
		browser = "Unknown Browser"
	}

	// 移动端必须先判：iOS 的 UA 含 "like Mac OS X"，Android 的含 "Linux"，
	// 桌面关键字在前会把手机全部吞成 macOS / Linux。
	switch {
	case strings.Contains(ua, "iphone") || strings.Contains(ua, "ipad") || strings.Contains(ua, "ipod"):
		os = "iOS"
	case strings.Contains(ua, "android"):
		os = "Android"
	case strings.Contains(ua, "windows"):
		os = "Windows"
	case strings.Contains(ua, "mac os") || strings.Contains(ua, "macos"):
		os = "macOS"
	case strings.Contains(ua, "linux"):
		os = "Linux"
	default:
		os = "Unknown OS"
	}

	return browser, os
}
