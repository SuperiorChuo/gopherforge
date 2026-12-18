// Package enterprise implements Milestone 5 enterprise hardening primitives for
// million-scale IM clusters:
//   - Multi-tenant message-rate and concurrent-connection quotas (Redis Lua + local fallback)
//   - Tenant Cell routing directory for mega-tenant isolation & geo-affinity
//   - 1-second coalesced supervisor telemetry publisher (preventing dashboard fan-out storms)
package enterprise

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/metrics"
	goredis "github.com/redis/go-redis/v9"
)

const (
	QuotaKindMessage    = "message"
	QuotaKindConnection = "connection"
)

// TenantQuota defines per-tenant throughput and concurrency caps.
// Zero values mean unlimited (preserving single-host dev & S-tier simplicity).
type TenantQuota struct {
	MaxMsgPerSec   int `json:"max_msg_per_sec"`
	MaxConnections int `json:"max_connections"`
}

// QuotaConfig configures QuotaManager.
type QuotaConfig struct {
	Redis        *goredis.Client
	KeyPrefix    string
	DefaultQuota TenantQuota
	Overrides    map[uint64]TenantQuota
	ConnTTL      time.Duration
	Now          func() time.Time
}

// ParseTenantQuotasJSON parses IM_TENANT_QUOTAS_JSON (map of tenant_id string -> TenantQuota).
func ParseTenantQuotasJSON(raw string) (map[uint64]TenantQuota, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	var rawMap map[string]TenantQuota
	if err := json.Unmarshal([]byte(trimmed), &rawMap); err != nil {
		return nil, fmt.Errorf("parse IM_TENANT_QUOTAS_JSON: %w", err)
	}
	out := make(map[uint64]TenantQuota, len(rawMap))
	for k, q := range rawMap {
		tid, err := strconv.ParseUint(strings.TrimSpace(k), 10, 64)
		if err != nil || tid == 0 {
			continue
		}
		out[tid] = q
	}
	return out, nil
}

var (
	quotaMsgScript = goredis.NewScript(`
local cur = redis.call('INCR', KEYS[1])
if cur == 1 then
  redis.call('EXPIRE', KEYS[1], 2)
end
if cur > tonumber(ARGV[1]) then
  return 0
end
return 1
`)
	quotaConnAcquireScript = goredis.NewScript(`
local key = KEYS[1]
local now = tonumber(ARGV[1])
local cutoff = tonumber(ARGV[2])
local limit = tonumber(ARGV[3])
local connId = ARGV[4]
local ttlMs = tonumber(ARGV[5])
redis.call('ZREMRANGEBYSCORE', key, '-inf', cutoff)
if redis.call('ZSCORE', key, connId) then
  redis.call('ZADD', key, now, connId)
  redis.call('PEXPIRE', key, ttlMs)
  return 1
end
local count = redis.call('ZCARD', key)
if count >= limit then
  return 0
end
redis.call('ZADD', key, now, connId)
redis.call('PEXPIRE', key, ttlMs)
return 1
`)
)

type localMsgWindow struct {
	sec   int64
	count int
}

// QuotaManager enforces multi-tenant message rate limits and concurrent connection caps
// across replicas (via Redis Lua) with graceful in-memory fallback when Redis is absent.
type QuotaManager struct {
	redis     *goredis.Client
	keyPrefix string
	connTTL   time.Duration
	now       func() time.Time

	mu           sync.RWMutex
	defaultQuota TenantQuota
	overrides    map[uint64]TenantQuota
	localMsg     map[uint64]*localMsgWindow
	localConns   map[uint64]map[string]struct{}

	// Bounded-cardinality Prometheus counters (kind=message|connection)
	rejectedMsg  atomic.Uint64
	rejectedConn atomic.Uint64
	activeConns  atomic.Int64

	// Per-tenant diagnostic counters (in-process)
	tenantRejects sync.Map // string("tid:kind") -> *atomic.Uint64

	// Optional hook invoked on rejection (e.g. SupervisorAggregator).
	OnRejected func(tenantID uint64, kind string)
}

// NewQuotaManager creates a new multi-tenant quota guard.
func NewQuotaManager(cfg QuotaConfig) *QuotaManager {
	prefix := strings.TrimSpace(cfg.KeyPrefix)
	if prefix == "" {
		prefix = "gak:im:quota:"
	}
	ttl := cfg.ConnTTL
	if ttl <= 0 {
		ttl = 120 * time.Second
	}
	overrides := make(map[uint64]TenantQuota, len(cfg.Overrides))
	for k, v := range cfg.Overrides {
		overrides[k] = v
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &QuotaManager{
		redis:        cfg.Redis,
		keyPrefix:    prefix,
		connTTL:      ttl,
		now:          nowFn,
		defaultQuota: cfg.DefaultQuota,
		overrides:    overrides,
		localMsg:     make(map[uint64]*localMsgWindow),
		localConns:   make(map[uint64]map[string]struct{}),
	}
}

// SetTenantQuota dynamically overrides the quota for a tenant.
func (q *QuotaManager) SetTenantQuota(tenantID uint64, quota TenantQuota) {
	if q == nil || tenantID == 0 {
		return
	}
	q.mu.Lock()
	if q.overrides == nil {
		q.overrides = make(map[uint64]TenantQuota)
	}
	q.overrides[tenantID] = quota
	q.mu.Unlock()
}

// QuotaFor returns the effective quota for tenantID.
func (q *QuotaManager) QuotaFor(tenantID uint64) TenantQuota {
	if q == nil {
		return TenantQuota{}
	}
	q.mu.RLock()
	defer q.mu.RUnlock()
	if over, ok := q.overrides[tenantID]; ok {
		return over
	}
	return q.defaultQuota
}

// AllowMessage enforces per-tenant messages-per-second quota.
func (q *QuotaManager) AllowMessage(ctx context.Context, tenantID uint64) bool {
	if q == nil {
		return true
	}
	if tenantID == 0 {
		tenantID = 1
	}
	limit := q.QuotaFor(tenantID).MaxMsgPerSec
	if limit <= 0 {
		return true
	}
	nowSec := q.now().Unix()
	if q.redis != nil {
		key := fmt.Sprintf("%smsg:%d:%d", q.keyPrefix, tenantID, nowSec)
		res, err := quotaMsgScript.Run(ctx, q.redis, []string{key}, limit).Int()
		if err == nil {
			if res == 1 {
				return true
			}
			q.recordReject(tenantID, QuotaKindMessage)
			return false
		}
		// Redis transient error: degrade gracefully to local counter
	}
	q.mu.Lock()
	w, ok := q.localMsg[tenantID]
	if !ok || w.sec != nowSec {
		w = &localMsgWindow{sec: nowSec}
		q.localMsg[tenantID] = w
	}
	allowed := w.count < limit
	if allowed {
		w.count++
	}
	q.mu.Unlock()
	if !allowed {
		q.recordReject(tenantID, QuotaKindMessage)
	}
	return allowed
}

// AcquireConnection reserves one concurrent connection slot for tenantID.
// Returns true if allowed (or when MaxConnections == 0).
func (q *QuotaManager) AcquireConnection(ctx context.Context, tenantID uint64, connID string) bool {
	if q == nil {
		return true
	}
	if tenantID == 0 {
		tenantID = 1
	}
	if connID == "" {
		connID = fmt.Sprintf("c_%d", time.Now().UnixNano())
	}
	limit := q.QuotaFor(tenantID).MaxConnections
	if limit <= 0 {
		q.activeConns.Add(1)
		return true
	}
	if q.redis != nil {
		nowMs := q.now().UnixMilli()
		cutoffMs := nowMs - q.connTTL.Milliseconds()
		key := fmt.Sprintf("%sconns:%d", q.keyPrefix, tenantID)
		res, err := quotaConnAcquireScript.Run(
			ctx, q.redis, []string{key}, nowMs, cutoffMs, limit, connID, q.connTTL.Milliseconds()*2,
		).Int()
		if err == nil {
			if res == 1 {
				q.activeConns.Add(1)
				return true
			}
			q.recordReject(tenantID, QuotaKindConnection)
			return false
		}
	}
	q.mu.Lock()
	set := q.localConns[tenantID]
	if set == nil {
		set = make(map[string]struct{})
		q.localConns[tenantID] = set
	}
	if _, exists := set[connID]; exists {
		q.mu.Unlock()
		return true
	}
	if len(set) >= limit {
		q.mu.Unlock()
		q.recordReject(tenantID, QuotaKindConnection)
		return false
	}
	set[connID] = struct{}{}
	q.mu.Unlock()
	q.activeConns.Add(1)
	return true
}

// HeartbeatConnection refreshes a connection's TTL in Redis so long-lived sockets stay counted.
func (q *QuotaManager) HeartbeatConnection(ctx context.Context, tenantID uint64, connID string) {
	if q == nil || q.redis == nil || connID == "" {
		return
	}
	if tenantID == 0 {
		tenantID = 1
	}
	if q.QuotaFor(tenantID).MaxConnections <= 0 {
		return
	}
	key := fmt.Sprintf("%sconns:%d", q.keyPrefix, tenantID)
	nowMs := float64(q.now().UnixMilli())
	_ = q.redis.ZAdd(ctx, key, goredis.Z{Score: nowMs, Member: connID}).Err()
	_ = q.redis.PExpire(ctx, key, q.connTTL*2).Err()
}

// ReleaseConnection releases a previously acquired connection slot.
func (q *QuotaManager) ReleaseConnection(ctx context.Context, tenantID uint64, connID string) {
	if q == nil {
		return
	}
	if tenantID == 0 {
		tenantID = 1
	}
	if q.activeConns.Add(-1) < 0 {
		q.activeConns.Store(0)
	}
	if connID == "" {
		return
	}
	if q.redis != nil {
		key := fmt.Sprintf("%sconns:%d", q.keyPrefix, tenantID)
		_ = q.redis.ZRem(ctx, key, connID).Err()
	}
	q.mu.Lock()
	if set := q.localConns[tenantID]; set != nil {
		delete(set, connID)
		if len(set) == 0 {
			delete(q.localConns, tenantID)
		}
	}
	q.mu.Unlock()
}

func (q *QuotaManager) recordReject(tenantID uint64, kind string) {
	switch kind {
	case QuotaKindMessage:
		q.rejectedMsg.Add(1)
	case QuotaKindConnection:
		q.rejectedConn.Add(1)
	}
	key := fmt.Sprintf("%d:%s", tenantID, kind)
	if v, ok := q.tenantRejects.Load(key); ok {
		v.(*atomic.Uint64).Add(1)
	} else {
		c := &atomic.Uint64{}
		c.Store(1)
		if actual, loaded := q.tenantRejects.LoadOrStore(key, c); loaded {
			actual.(*atomic.Uint64).Add(1)
		}
	}
	if q.OnRejected != nil {
		q.OnRejected(tenantID, kind)
	}
}

// RejectedCount returns total rejections for a quota kind ("message" | "connection").
func (q *QuotaManager) RejectedCount(kind string) uint64 {
	if q == nil {
		return 0
	}
	switch kind {
	case QuotaKindMessage:
		return q.rejectedMsg.Load()
	case QuotaKindConnection:
		return q.rejectedConn.Load()
	default:
		return 0
	}
}

// TenantRejected returns in-process rejection count for a specific tenant and kind.
func (q *QuotaManager) TenantRejected(tenantID uint64, kind string) uint64 {
	if q == nil {
		return 0
	}
	key := fmt.Sprintf("%d:%s", tenantID, kind)
	if v, ok := q.tenantRejects.Load(key); ok {
		return v.(*atomic.Uint64).Load()
	}
	return 0
}

// WritePrometheus emits bounded-cardinality quota telemetry on /metrics.
func (q *QuotaManager) WritePrometheus(b *strings.Builder) {
	if q == nil {
		return
	}
	b.WriteString("# HELP go_admin_kit_im_tenant_quota_rejected_total IM requests or connections rejected by multi-tenant quotas.\n")
	b.WriteString("# TYPE go_admin_kit_im_tenant_quota_rejected_total counter\n")
	fmt.Fprintf(b, "go_admin_kit_im_tenant_quota_rejected_total{kind=\"message\"} %d\n", q.rejectedMsg.Load())
	fmt.Fprintf(b, "go_admin_kit_im_tenant_quota_rejected_total{kind=\"connection\"} %d\n", q.rejectedConn.Load())
}

// RegisterMetrics hooks quota metrics into the shared /metrics collector.
func (q *QuotaManager) RegisterMetrics() {
	if q == nil {
		return
	}
	metrics.RegisterCollector("im_tenant_quota", func(b *strings.Builder) {
		q.WritePrometheus(b)
	})
}
