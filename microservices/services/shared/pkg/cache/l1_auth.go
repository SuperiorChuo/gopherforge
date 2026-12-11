package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	jwtpkg "github.com/go-admin-kit/services/shared/pkg/jwt"
	goredis "github.com/redis/go-redis/v9"
)

const (
	authL1Shards      = 16
	authL1MaxPerShard = 512
	authL1TTL         = 30 * time.Second
)

type permHeaderL1Entry struct {
	header    string
	expiresAt int64
}

type rolesL1Entry struct {
	roles     []string
	expiresAt int64
}

// PATAuthL1Entry caches a validated Personal Access Token identity in the
// process-local L1 cache and Redis L2 cache (invalidated immediately across
// replicas via Pub/Sub).
type PATAuthL1Entry struct {
	UserID        uint     `json:"user_id"`
	Username      string   `json:"username"`
	TenantID      uint     `json:"tenant_id"`
	PlatformAdmin bool     `json:"platform_admin"`
	Scopes        []string `json:"scopes"`
	TokenID       uint64   `json:"token_id"`
	TokenExpiry   int64    `json:"token_expiry,omitempty"` // unix nanos, 0 means no token expiry
	expiresAt     int64    // cache entry expiry (unix nanos)
}

type authL1Shard struct {
	mu          sync.RWMutex
	permHeaders map[uint]permHeaderL1Entry
	roles       map[uint]rolesL1Entry
	pats        map[string]PATAuthL1Entry
}

type authL1Cache struct {
	enabled atomic.Bool
	shards  [authL1Shards]authL1Shard
}

var defaultAuthL1 = newAuthL1Cache()

func newAuthL1Cache() *authL1Cache {
	c := &authL1Cache{}
	for i := range c.shards {
		c.shards[i].permHeaders = make(map[uint]permHeaderL1Entry, 64)
		c.shards[i].roles = make(map[uint]rolesL1Entry, 64)
		c.shards[i].pats = make(map[string]PATAuthL1Entry, 64)
	}
	return c
}

// EnableL1AuthCache toggles the in-process L1 cache for permission headers and role codes.
// Disabling flushes all existing entries.
func EnableL1AuthCache(enabled bool) {
	defaultAuthL1.enabled.Store(enabled)
	if !enabled {
		ResetL1AuthCache()
	}
}

// L1AuthCacheEnabled reports whether the in-process auth L1 cache is active.
func L1AuthCacheEnabled() bool {
	return defaultAuthL1.enabled.Load()
}

// ResetL1AuthCache flushes all in-process permission header, role code, and PAT entries.
func ResetL1AuthCache() {
	for i := range defaultAuthL1.shards {
		sh := &defaultAuthL1.shards[i]
		sh.mu.Lock()
		clear(sh.permHeaders)
		clear(sh.roles)
		clear(sh.pats)
		sh.mu.Unlock()
	}
}

func (c *authL1Cache) patShardFor(tokenHash string) *authL1Shard {
	h := fnv.New32a()
	_, _ = h.Write([]byte(tokenHash))
	return &c.shards[h.Sum32()&(authL1Shards-1)]
}

// GetPATAuthL1 returns a cached PAT authentication result if active and unexpired.
func GetPATAuthL1(tokenHash string) (PATAuthL1Entry, bool) {
	if tokenHash == "" || !defaultAuthL1.enabled.Load() {
		return PATAuthL1Entry{}, false
	}
	now := time.Now().UnixNano()
	sh := defaultAuthL1.patShardFor(tokenHash)
	sh.mu.RLock()
	e, ok := sh.pats[tokenHash]
	sh.mu.RUnlock()
	if !ok || now >= e.expiresAt || (e.TokenExpiry > 0 && now >= e.TokenExpiry) {
		return PATAuthL1Entry{}, false
	}
	if len(e.Scopes) > 0 {
		cp := make([]string, len(e.Scopes))
		copy(cp, e.Scopes)
		e.Scopes = cp
	}
	return e, true
}

// SetPATAuthL1 stores a validated PAT identity in the local L1 cache.
func SetPATAuthL1(tokenHash string, entry PATAuthL1Entry) {
	if tokenHash == "" || !defaultAuthL1.enabled.Load() {
		return
	}
	now := time.Now().UnixNano()
	exp := now + int64(authL1TTL)
	if entry.TokenExpiry > 0 && entry.TokenExpiry < exp {
		exp = entry.TokenExpiry
	}
	if exp <= now {
		return
	}
	entry.expiresAt = exp
	if len(entry.Scopes) > 0 {
		cp := make([]string, len(entry.Scopes))
		copy(cp, entry.Scopes)
		entry.Scopes = cp
	}
	sh := defaultAuthL1.patShardFor(tokenHash)
	sh.mu.Lock()
	if len(sh.pats) >= authL1MaxPerShard {
		for k, v := range sh.pats {
			if now >= v.expiresAt {
				delete(sh.pats, k)
			}
		}
		if len(sh.pats) >= authL1MaxPerShard {
			clear(sh.pats)
		}
	}
	sh.pats[tokenHash] = entry
	sh.mu.Unlock()
}

// EvictPATAuthL1 removes one PAT hash from the local L1 cache.
func EvictPATAuthL1(tokenHash string) {
	if tokenHash == "" {
		return
	}
	sh := defaultAuthL1.patShardFor(tokenHash)
	sh.mu.Lock()
	delete(sh.pats, tokenHash)
	sh.mu.Unlock()
}

// EvictUserPATAuthL1 removes all cached PAT entries owned by userID.
func EvictUserPATAuthL1(userID uint) {
	if userID == 0 {
		return
	}
	for i := range defaultAuthL1.shards {
		sh := &defaultAuthL1.shards[i]
		sh.mu.Lock()
		for k, v := range sh.pats {
			if v.UserID == userID {
				delete(sh.pats, k)
			}
		}
		sh.mu.Unlock()
	}
}

func (c *authL1Cache) shardFor(userID uint) *authL1Shard {
	return &c.shards[userID&(authL1Shards-1)]
}

func (c *authL1Cache) getPermHeader(userID uint) (string, bool) {
	if !c.enabled.Load() {
		return "", false
	}
	now := time.Now().UnixNano()
	sh := c.shardFor(userID)
	sh.mu.RLock()
	e, ok := sh.permHeaders[userID]
	sh.mu.RUnlock()
	if !ok || now >= e.expiresAt {
		return "", false
	}
	return e.header, true
}

func (c *authL1Cache) setPermHeader(userID uint, header string) {
	if !c.enabled.Load() {
		return
	}
	now := time.Now().UnixNano()
	exp := now + int64(authL1TTL)
	sh := c.shardFor(userID)
	sh.mu.Lock()
	if len(sh.permHeaders) >= authL1MaxPerShard {
		for k, v := range sh.permHeaders {
			if now >= v.expiresAt {
				delete(sh.permHeaders, k)
			}
		}
		if len(sh.permHeaders) >= authL1MaxPerShard {
			clear(sh.permHeaders)
		}
	}
	sh.permHeaders[userID] = permHeaderL1Entry{header: header, expiresAt: exp}
	sh.mu.Unlock()
}

func (c *authL1Cache) getRoles(userID uint) ([]string, bool) {
	if !c.enabled.Load() {
		return nil, false
	}
	now := time.Now().UnixNano()
	sh := c.shardFor(userID)
	sh.mu.RLock()
	e, ok := sh.roles[userID]
	sh.mu.RUnlock()
	if !ok || now >= e.expiresAt {
		return nil, false
	}
	out := make([]string, len(e.roles))
	copy(out, e.roles)
	return out, true
}

func (c *authL1Cache) setRoles(userID uint, roles []string) {
	if !c.enabled.Load() {
		return
	}
	now := time.Now().UnixNano()
	exp := now + int64(authL1TTL)
	cp := make([]string, len(roles))
	copy(cp, roles)
	sh := c.shardFor(userID)
	sh.mu.Lock()
	if len(sh.roles) >= authL1MaxPerShard {
		for k, v := range sh.roles {
			if now >= v.expiresAt {
				delete(sh.roles, k)
			}
		}
		if len(sh.roles) >= authL1MaxPerShard {
			clear(sh.roles)
		}
	}
	sh.roles[userID] = rolesL1Entry{roles: cp, expiresAt: exp}
	sh.mu.Unlock()
}

func (c *authL1Cache) evictUser(userID uint) {
	sh := c.shardFor(userID)
	sh.mu.Lock()
	delete(sh.permHeaders, userID)
	delete(sh.roles, userID)
	sh.mu.Unlock()
}

type redisPublisher interface {
	Publish(ctx context.Context, channel string, message any) *goredis.IntCmd
}

func (s *CacheService) publishAuthInvalidate(ctx context.Context, payload string) {
	if s == nil || payload == "" {
		return
	}
	client := s.redisClient()
	if client == nil {
		return
	}
	if pub, ok := client.(redisPublisher); ok && pub != nil {
		_ = pub.Publish(ctx, jwtpkg.AuthInvalidateChannel, payload).Err()
	}
}

// GetPATAuthContext looks up a validated PAT identity in L1 cache first, then Redis L2.
func (s *CacheService) GetPATAuthContext(ctx context.Context, tokenHash string) (PATAuthL1Entry, bool) {
	if tokenHash == "" {
		return PATAuthL1Entry{}, false
	}
	if s.useDefaultL1() {
		if entry, ok := GetPATAuthL1(tokenHash); ok {
			return entry, true
		}
	}
	client := s.redisClient()
	if client == nil {
		return PATAuthL1Entry{}, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := client.Get(ctx, fmt.Sprintf(KeyPATAuth, tokenHash)).Result()
	if err != nil {
		return PATAuthL1Entry{}, false
	}
	var entry PATAuthL1Entry
	if err := json.Unmarshal([]byte(raw), &entry); err != nil || entry.UserID == 0 {
		return PATAuthL1Entry{}, false
	}
	if entry.TokenExpiry > 0 && time.Now().UnixNano() >= entry.TokenExpiry {
		return PATAuthL1Entry{}, false
	}
	if s.useDefaultL1() {
		SetPATAuthL1(tokenHash, entry)
	}
	return entry, true
}

// SetPATAuthContext writes a validated PAT identity to L1 and Redis L2 with a
// bounded per-user index so banning or disabling a user evicts all their PATs.
func (s *CacheService) SetPATAuthContext(ctx context.Context, tokenHash string, entry PATAuthL1Entry) error {
	if tokenHash == "" || entry.UserID == 0 {
		return nil
	}
	ttl := PATAuthExpire
	if entry.TokenExpiry > 0 {
		rem := time.Until(time.Unix(0, entry.TokenExpiry))
		if rem <= 0 {
			return nil
		}
		if rem < ttl {
			ttl = rem
		}
	}
	if s.useDefaultL1() {
		SetPATAuthL1(tokenHash, entry)
	}
	client := s.redisClient()
	if client == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	payload, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	key := fmt.Sprintf(KeyPATAuth, tokenHash)
	userIndexKey := fmt.Sprintf(KeyPATUserIndex, entry.UserID)
	pipe := client.TxPipeline()
	pipe.Set(ctx, key, payload, ttl)
	pipe.SAdd(ctx, userIndexKey, key)
	maintainCacheIndex(ctx, pipe, userIndexKey, PATAuthExpire+cacheIndexGrace, false)
	_, err = pipe.Exec(ctx)
	return err
}

// InvalidatePATContext evicts a single PAT from local L1 and Redis L2 and
// broadcasts invalidation to all replicas.
func (s *CacheService) InvalidatePATContext(ctx context.Context, tokenHash string) {
	if tokenHash == "" {
		return
	}
	EvictPATAuthL1(tokenHash)
	if s == nil {
		return
	}
	if client := s.redisClient(); client != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		_ = client.Del(ctx, fmt.Sprintf(KeyPATAuth, tokenHash)).Err()
	}
	s.publishAuthInvalidate(ctx, "pat:"+tokenHash)
}

// InvalidateUserPATsContext evicts all PATs owned by userID from local L1 and
// Redis L2 and broadcasts invalidation to all replicas.
func (s *CacheService) InvalidateUserPATsContext(ctx context.Context, userID uint) {
	if userID == 0 {
		return
	}
	EvictUserPATAuthL1(userID)
	if s == nil {
		return
	}
	if client := s.redisClient(); client != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		_ = invalidateCacheIndex(ctx, client, fmt.Sprintf(KeyPATUserIndex, userID))
	}
	s.publishAuthInvalidate(ctx, "pat-user:"+strconv.FormatUint(uint64(userID), 10))
}

func applyAuthInvalidationMessage(payload string) {
	switch {
	case payload == "clear":
		ResetL1AuthCache()
		jwtpkg.ResetBlacklistL1()
	case payload == "perm-all":
		ResetL1AuthCache()
	case strings.HasPrefix(payload, "perm:"):
		if uid, err := strconv.ParseUint(strings.TrimPrefix(payload, "perm:"), 10, 64); err == nil && uid > 0 {
			defaultAuthL1.evictUser(uint(uid))
			EvictUserPATAuthL1(uint(uid))
		}
	case strings.HasPrefix(payload, "pat:"):
		EvictPATAuthL1(strings.TrimPrefix(payload, "pat:"))
	case strings.HasPrefix(payload, "pat-user:"):
		if uid, err := strconv.ParseUint(strings.TrimPrefix(payload, "pat-user:"), 10, 64); err == nil && uid > 0 {
			EvictUserPATAuthL1(uint(uid))
		}
	case strings.HasPrefix(payload, "jti:"):
		jwtpkg.MarkTokenIDBlacklistedL1(strings.TrimPrefix(payload, "jti:"), 5*time.Minute)
	case strings.HasPrefix(payload, "jti-del:"):
		jwtpkg.EvictTokenIDL1(strings.TrimPrefix(payload, "jti-del:"))
	}
}

// StartAuthCacheInvalidationSubscriber enables both the JWT revocation L1 cache
// and the permission/role L1 cache, then subscribes to Redis Pub/Sub channel
// gak:auth:invalidate so revocations and RBAC changes propagate to every replica
// within milliseconds. On any subscription drop/reconnect, all L1 caches flush
// immediately so stale entries cannot survive a transient Redis disconnect.
func StartAuthCacheInvalidationSubscriber(ctx context.Context, client *goredis.Client) (func() error, error) {
	if client == nil {
		return func() error { return nil }, nil
	}
	subCtx, cancel := context.WithCancel(ctx)

	ps := client.Subscribe(subCtx, jwtpkg.AuthInvalidateChannel)
	if _, err := ps.Receive(subCtx); err != nil {
		_ = ps.Close()
		cancel()
		return nil, err
	}

	EnableL1AuthCache(true)
	jwtpkg.EnableBlacklistL1(true)

	var closeOnce sync.Once
	var mu sync.Mutex
	currentPS := ps

	go func() {
		defer func() {
			EnableL1AuthCache(false)
			jwtpkg.EnableBlacklistL1(false)
		}()
		for {
			mu.Lock()
			activePS := currentPS
			mu.Unlock()
			ch := activePS.Channel()
			for {
				select {
				case <-subCtx.Done():
					_ = activePS.Close()
					return
				case msg, ok := <-ch:
					if !ok {
						goto reconnect
					}
					if msg != nil {
						applyAuthInvalidationMessage(msg.Payload)
					}
				}
			}
		reconnect:
			// Connection dropped: flush all L1 entries immediately and disable L1 until re-subscribed.
			EnableL1AuthCache(false)
			jwtpkg.EnableBlacklistL1(false)
			_ = activePS.Close()

			backoff := 500 * time.Millisecond
			for {
				select {
				case <-subCtx.Done():
					return
				case <-time.After(backoff):
				}
				nextPS := client.Subscribe(subCtx, jwtpkg.AuthInvalidateChannel)
				if _, err := nextPS.Receive(subCtx); err != nil {
					_ = nextPS.Close()
					if backoff < 10*time.Second {
						backoff *= 2
					}
					continue
				}
				mu.Lock()
				currentPS = nextPS
				mu.Unlock()
				EnableL1AuthCache(true)
				jwtpkg.EnableBlacklistL1(true)
				break
			}
		}
	}()

	stop := func() error {
		var closeErr error
		closeOnce.Do(func() {
			cancel()
			EnableL1AuthCache(false)
			jwtpkg.EnableBlacklistL1(false)
			mu.Lock()
			activePS := currentPS
			mu.Unlock()
			if activePS != nil {
				closeErr = activePS.Close()
			}
		})
		return closeErr
	}
	return stop, nil
}
