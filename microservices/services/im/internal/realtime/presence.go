package realtime

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
)

const (
	defaultAgentConnPrefix = "gak:im:agent:conns:"
	defaultAgentConnTTL    = 90 * time.Second
)

var (
	agentConnTouchScript = goredis.NewScript(`
redis.call("ZREMRANGEBYSCORE", KEYS[1], "-inf", ARGV[1])
redis.call("ZADD", KEYS[1], ARGV[2], ARGV[3])
redis.call("PEXPIRE", KEYS[1], ARGV[4])
return redis.call("ZCARD", KEYS[1])
`)
	agentConnRemoveScript = goredis.NewScript(`
redis.call("ZREM", KEYS[1], ARGV[2])
redis.call("ZREMRANGEBYSCORE", KEYS[1], "-inf", ARGV[1])
local n = redis.call("ZCARD", KEYS[1])
if n == 0 then
  redis.call("DEL", KEYS[1])
end
return n
`)
	agentConnCountScript = goredis.NewScript(`
redis.call("ZREMRANGEBYSCORE", KEYS[1], "-inf", ARGV[1])
return redis.call("ZCARD", KEYS[1])
`)
)

// AgentConnTracker tracks active WebSocket connections per agent across replicas.
// In multi-replica mode (Redis configured), connections are tracked in a Redis ZSET
// scored by expiry timestamp so SIGKILLed replicas automatically self-heal and closing
// one tab on Replica A does not mark an agent offline while tab 2 is open on Replica B.
// Without Redis (or on transient Redis error), it degrades cleanly to an in-memory map.
type AgentConnTracker struct {
	redis     goredis.UniversalClient
	keyPrefix string
	ttl       time.Duration
	now       func() time.Time

	mu    sync.Mutex
	local map[uint64]map[string]struct{}
}

// NewAgentConnTracker creates a connection tracker backed by Redis when client != nil,
// or an in-process tracker when client == nil.
func NewAgentConnTracker(client goredis.UniversalClient, keyPrefix string, ttl time.Duration) *AgentConnTracker {
	prefix := strings.TrimSpace(keyPrefix)
	if prefix == "" {
		prefix = defaultAgentConnPrefix
	}
	if ttl <= 0 {
		ttl = defaultAgentConnTTL
	}
	return &AgentConnTracker{
		redis:     client,
		keyPrefix: prefix,
		ttl:       ttl,
		now:       time.Now,
		local:     make(map[uint64]map[string]struct{}),
	}
}

// UsesRedis reports whether this tracker is backed by a shared Redis instance.
func (t *AgentConnTracker) UsesRedis() bool {
	return t != nil && t.redis != nil
}

func (t *AgentConnTracker) key(agentID uint64) string {
	return t.keyPrefix + strconv.FormatUint(agentID, 10)
}

func (t *AgentConnTracker) nowMs() int64 {
	if t != nil && t.now != nil {
		return t.now().UnixMilli()
	}
	return time.Now().UnixMilli()
}

// Connect registers a new WS connection for agentID and returns its unique connID and
// the current total active connection count across all replicas.
func (t *AgentConnTracker) Connect(ctx context.Context, agentID uint64) (string, int64) {
	if t == nil || agentID == 0 {
		return "", 0
	}
	connID := uuid.NewString()
	return connID, t.ConnectWithID(ctx, agentID, connID)
}

// ConnectWithID registers a connection with a caller-supplied deterministic ID
// (used by Centrifugo connect/disconnect proxies keyed by Centrifugo client ID).
func (t *AgentConnTracker) ConnectWithID(ctx context.Context, agentID uint64, connID string) int64 {
	if t == nil || agentID == 0 || connID == "" {
		return 0
	}
	t.addLocal(agentID, connID)

	if t.redis != nil {
		nowMs := t.nowMs()
		expMs := nowMs + t.ttl.Milliseconds()
		keyTTLMs := t.ttl.Milliseconds() * 2
		rctx, cancel := context.WithTimeout(backgroundIfNil(ctx), 2*time.Second)
		n, err := agentConnTouchScript.Run(rctx, t.redis, []string{t.key(agentID)}, nowMs, expMs, connID, keyTTLMs).Int64()
		cancel()
		if err == nil {
			return n
		}
	}
	return t.localCount(agentID)
}

// Heartbeat extends the liveness lease of connID for agentID.
func (t *AgentConnTracker) Heartbeat(ctx context.Context, agentID uint64, connID string) {
	if t == nil || agentID == 0 || connID == "" || t.redis == nil {
		return
	}
	nowMs := t.nowMs()
	expMs := nowMs + t.ttl.Milliseconds()
	keyTTLMs := t.ttl.Milliseconds() * 2
	rctx, cancel := context.WithTimeout(backgroundIfNil(ctx), 2*time.Second)
	_, _ = agentConnTouchScript.Run(rctx, t.redis, []string{t.key(agentID)}, nowMs, expMs, connID, keyTTLMs).Result()
	cancel()
}

// Disconnect removes connID and reports whether this was the agent's last live connection
// across all replicas.
func (t *AgentConnTracker) Disconnect(ctx context.Context, agentID uint64, connID string) bool {
	if t == nil || agentID == 0 {
		return false
	}
	localEmpty := t.removeLocal(agentID, connID)

	if t.redis != nil && connID != "" {
		nowMs := t.nowMs()
		rctx, cancel := context.WithTimeout(backgroundIfNil(ctx), 2*time.Second)
		remaining, err := agentConnRemoveScript.Run(rctx, t.redis, []string{t.key(agentID)}, nowMs, connID).Int64()
		cancel()
		if err == nil {
			return remaining == 0
		}
	}
	return localEmpty
}

// ActiveCount returns the current number of active connections for agentID across all replicas.
func (t *AgentConnTracker) ActiveCount(ctx context.Context, agentID uint64) int64 {
	if t == nil || agentID == 0 {
		return 0
	}
	if t.redis != nil {
		nowMs := t.nowMs()
		rctx, cancel := context.WithTimeout(backgroundIfNil(ctx), 2*time.Second)
		n, err := agentConnCountScript.Run(rctx, t.redis, []string{t.key(agentID)}, nowMs).Int64()
		cancel()
		if err == nil {
			return n
		}
	}
	return t.localCount(agentID)
}

func (t *AgentConnTracker) addLocal(agentID uint64, connID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.local == nil {
		t.local = make(map[uint64]map[string]struct{})
	}
	if t.local[agentID] == nil {
		t.local[agentID] = make(map[string]struct{})
	}
	t.local[agentID][connID] = struct{}{}
}

func (t *AgentConnTracker) removeLocal(agentID uint64, connID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	set := t.local[agentID]
	if set == nil {
		return false
	}
	if connID != "" {
		delete(set, connID)
	}
	if len(set) == 0 {
		delete(t.local, agentID)
		return true
	}
	return false
}

func (t *AgentConnTracker) localCount(agentID uint64) int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return int64(len(t.local[agentID]))
}

func backgroundIfNil(ctx context.Context) context.Context {
	if ctx != nil {
		return ctx
	}
	return context.Background()
}
