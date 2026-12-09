package cache

import (
	"context"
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

type authL1Shard struct {
	mu          sync.RWMutex
	permHeaders map[uint]permHeaderL1Entry
	roles       map[uint]rolesL1Entry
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

// ResetL1AuthCache flushes all in-process permission header and role code entries.
func ResetL1AuthCache() {
	for i := range defaultAuthL1.shards {
		sh := &defaultAuthL1.shards[i]
		sh.mu.Lock()
		clear(sh.permHeaders)
		clear(sh.roles)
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
	if payload == "" {
		return
	}
	if pub, ok := s.redisClient().(redisPublisher); ok && pub != nil {
		_ = pub.Publish(ctx, jwtpkg.AuthInvalidateChannel, payload).Err()
	}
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
