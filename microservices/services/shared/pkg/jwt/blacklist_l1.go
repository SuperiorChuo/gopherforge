package jwt

import (
	"context"
	"hash/fnv"
	"sync"
	"sync/atomic"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// AuthInvalidateChannel is the Redis Pub/Sub channel used to broadcast instant
// auth L1 cache invalidations (token revocations and permission/role updates)
// across all replicas.
const AuthInvalidateChannel = "gak:auth:invalidate"

const (
	blacklistL1Shards        = 16
	blacklistL1MaxPerShard   = 1024
	blacklistL1NegativeTTL   = 15 * time.Second
	blacklistL1MaxPositiveTTL = 5 * time.Minute
)

type blacklistL1Entry struct {
	blacklisted bool
	expiresAt   int64 // unix nanos
}

type blacklistL1Shard struct {
	mu      sync.RWMutex
	entries map[string]blacklistL1Entry
}

type blacklistL1Cache struct {
	enabled atomic.Bool
	shards  [blacklistL1Shards]blacklistL1Shard
}

var defaultBlacklistL1 = newBlacklistL1Cache()

func newBlacklistL1Cache() *blacklistL1Cache {
	c := &blacklistL1Cache{}
	for i := range c.shards {
		c.shards[i].entries = make(map[string]blacklistL1Entry, 64)
	}
	return c
}

// EnableBlacklistL1 toggles the in-process L1 cache for JWT revocation checks.
// Calling EnableBlacklistL1(false) also flushes existing entries.
func EnableBlacklistL1(enabled bool) {
	defaultBlacklistL1.enabled.Store(enabled)
	if !enabled {
		ResetBlacklistL1()
	}
}

// BlacklistL1Enabled reports whether the in-process JWT revocation L1 cache is active.
func BlacklistL1Enabled() bool {
	return defaultBlacklistL1.enabled.Load()
}

// ResetBlacklistL1 clears all cached JWT revocation entries.
func ResetBlacklistL1() {
	for i := range defaultBlacklistL1.shards {
		sh := &defaultBlacklistL1.shards[i]
		sh.mu.Lock()
		clear(sh.entries)
		sh.mu.Unlock()
	}
}

// MarkTokenIDBlacklistedL1 records a revoked token ID in the local L1 cache.
func MarkTokenIDBlacklistedL1(tokenID string, ttl time.Duration) {
	if tokenID == "" || !defaultBlacklistL1.enabled.Load() {
		return
	}
	if ttl <= 0 || ttl > blacklistL1MaxPositiveTTL {
		ttl = blacklistL1MaxPositiveTTL
	}
	defaultBlacklistL1.set(tokenID, true, ttl)
}

// EvictTokenIDL1 removes a single token ID from the local L1 cache.
func EvictTokenIDL1(tokenID string) {
	if tokenID == "" {
		return
	}
	sh := defaultBlacklistL1.shardFor(tokenID)
	sh.mu.Lock()
	delete(sh.entries, tokenID)
	sh.mu.Unlock()
}

func (c *blacklistL1Cache) shardFor(key string) *blacklistL1Shard {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return &c.shards[h.Sum32()&(blacklistL1Shards-1)]
}

func (c *blacklistL1Cache) get(tokenID string) (blacklisted bool, hit bool) {
	if !c.enabled.Load() {
		return false, false
	}
	now := time.Now().UnixNano()
	sh := c.shardFor(tokenID)
	sh.mu.RLock()
	e, ok := sh.entries[tokenID]
	sh.mu.RUnlock()
	if !ok || now >= e.expiresAt {
		return false, false
	}
	return e.blacklisted, true
}

func (c *blacklistL1Cache) set(tokenID string, blacklisted bool, ttl time.Duration) {
	if !c.enabled.Load() || ttl <= 0 {
		return
	}
	now := time.Now().UnixNano()
	exp := now + int64(ttl)
	sh := c.shardFor(tokenID)
	sh.mu.Lock()
	if len(sh.entries) >= blacklistL1MaxPerShard {
		// Evict expired entries first; if still full, reset shard to stay strictly bounded.
		for k, v := range sh.entries {
			if now >= v.expiresAt {
				delete(sh.entries, k)
			}
		}
		if len(sh.entries) >= blacklistL1MaxPerShard {
			clear(sh.entries)
		}
	}
	sh.entries[tokenID] = blacklistL1Entry{
		blacklisted: blacklisted,
		expiresAt:   exp,
	}
	sh.mu.Unlock()
}

func publishTokenRevoked(ctx context.Context, client goredis.Cmdable, tokenID string) {
	if client == nil || tokenID == "" {
		return
	}
	_ = client.Publish(ctx, AuthInvalidateChannel, "jti:"+tokenID).Err()
}
