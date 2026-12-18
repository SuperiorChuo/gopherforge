// Package acd implements the distributed Go + Redis Automatic Call Distributor
// with omnichannel unified agent capacity, skill/sticky/longest-idle/round-robin
// routing, overflow handling, and post-call wrap-up lifecycle.
package acd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const (
	queueScoreBaseMS  int64 = 1_700_000_000_000
	maxPriorityClamp        = 2000
	vipPriorityBoost        = 1000
	callMetadataTTL         = 4 * time.Hour
	presenceHashTTL         = 24 * time.Hour
)

// WaitingCall represents a caller parked in an ACD queue waiting for an agent.
type WaitingCall struct {
	CallID           string    `json:"call_id"`
	TenantID         uint64    `json:"tenant_id"`
	QueueID          uint64    `json:"queue_id"`
	CallerNumber     string    `json:"caller_number"`
	Priority         int       `json:"priority"`
	VIP              bool      `json:"vip"`
	RequiredSkillIDs []uint64  `json:"required_skill_ids,omitempty"`
	EnteredAt        time.Time `json:"entered_at"`
	Score            float64   `json:"score"`
}

// AgentPresence caches an agent's live omnichannel state in Redis or memory.
type AgentPresence struct {
	TenantID         uint64     `json:"tenant_id"`
	UserID           uint64     `json:"user_id"`
	Extension        string     `json:"extension"`
	State            string     `json:"state"`
	MaxVoiceSlots    int        `json:"max_voice_slots"`
	ActiveVoiceSlots int        `json:"active_voice_slots"`
	MaxIMSlots       int        `json:"max_im_slots"`
	ActiveIMSlots    int        `json:"active_im_slots"`
	VoiceBlocksIM    bool       `json:"voice_blocks_im"`
	StateChangedAt   time.Time  `json:"state_changed_at"`
	LastCallEndedAt  *time.Time `json:"last_call_ended_at,omitempty"`
	WrapUpUntil      *time.Time `json:"wrap_up_until,omitempty"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// StateBackend abstracts distributed queue storage, agent presence, round-robin cursors,
// and leader election across Redis (multi-instance) and in-memory (tests / dev) modes.
type StateBackend interface {
	EnqueueCall(ctx context.Context, call WaitingCall) (int, error)
	RemoveCall(ctx context.Context, tenantID, queueID uint64, callID string) (*WaitingCall, bool, error)
	ClaimCall(ctx context.Context, tenantID, queueID uint64, callID string) (*WaitingCall, bool, error)
	PeekCalls(ctx context.Context, tenantID, queueID uint64, limit int) ([]WaitingCall, error)
	QueueLength(ctx context.Context, tenantID, queueID uint64) (int, error)
	FindWaitingCall(ctx context.Context, callID string) (*WaitingCall, bool, error)
	SetAgentPresence(ctx context.Context, p AgentPresence) error
	GetAgentPresence(ctx context.Context, tenantID, userID uint64) (*AgentPresence, bool, error)
	ListAgentPresence(ctx context.Context, tenantID uint64) ([]AgentPresence, error)
	NextRoundRobin(ctx context.Context, tenantID, queueID uint64) (uint64, error)
	TryAcquireLeader(ctx context.Context, lockKey, instanceID string, ttl time.Duration) (bool, error)
	ReleaseLeader(ctx context.Context, lockKey, instanceID string) error
}

// NewStateBackend returns a Redis-backed StateBackend when client is non-nil,
// or an in-memory StateBackend otherwise.
func NewStateBackend(client *goredis.Client) StateBackend {
	if client != nil {
		return NewRedisStateBackend(client)
	}
	return NewMemoryStateBackend()
}

// computeQueueScore produces a deterministic ZSet score where lower scores dequeue first:
// higher effective priority (including VIP boost) precedes lower priority, and earlier
// EnteredAt precedes later EnteredAt with exact millisecond fidelity inside float64.
func computeQueueScore(call WaitingCall) float64 {
	eff := call.Priority
	if call.VIP {
		eff += vipPriorityBoost
	}
	if eff < 0 {
		eff = 0
	}
	if eff > maxPriorityClamp {
		eff = maxPriorityClamp
	}
	relMS := call.EnteredAt.UnixMilli() - queueScoreBaseMS
	if relMS < 0 {
		relMS = 0
	}
	if relMS >= 1_000_000_000_000 {
		relMS = 999_999_999_999
	}
	return float64(maxPriorityClamp-eff)*1e12 + float64(relMS)
}

func queueZSetKey(tenantID, queueID uint64) string {
	return fmt.Sprintf("cc:acd:q:%d:%d", tenantID, queueID)
}

func callMetaKey(callID string) string {
	return "cc:acd:call:" + callID
}

func agentPresenceKey(tenantID uint64) string {
	return fmt.Sprintf("cc:acd:agents:%d", tenantID)
}

func rrCounterKey(tenantID, queueID uint64) string {
	return fmt.Sprintf("cc:acd:rr:%d:%d", tenantID, queueID)
}

func leaderLeaseKey(lockKey string) string {
	return "cc:acd:leader:" + lockKey
}

// ---------- Redis StateBackend ----------

var (
	redisLeaderAcquireScript = goredis.NewScript(`
local cur = redis.call("GET", KEYS[1])
if (not cur) or (cur == ARGV[1]) then
  redis.call("SET", KEYS[1], ARGV[1], "PX", ARGV[2])
  return 1
end
return 0
`)
	redisLeaderReleaseScript = goredis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
end
return 0
`)
)

// RedisStateBackend stores ACD queues in Redis ZSets, agent presence in Hashes,
// and leader leases via atomic SET NX PX / compare-and-renew Lua scripts.
type RedisStateBackend struct {
	client *goredis.Client
}

// NewRedisStateBackend constructs a Redis-backed ACD StateBackend.
func NewRedisStateBackend(client *goredis.Client) *RedisStateBackend {
	return &RedisStateBackend{client: client}
}

func (r *RedisStateBackend) EnqueueCall(ctx context.Context, call WaitingCall) (int, error) {
	if call.CallID == "" || call.TenantID == 0 || call.QueueID == 0 {
		return 0, errors.New("acd: call_id, tenant_id, and queue_id required")
	}
	if call.EnteredAt.IsZero() {
		call.EnteredAt = time.Now().UTC()
	}
	call.Score = computeQueueScore(call)
	raw, err := json.Marshal(call)
	if err != nil {
		return 0, err
	}
	qKey := queueZSetKey(call.TenantID, call.QueueID)
	pipe := r.client.TxPipeline()
	pipe.Set(ctx, callMetaKey(call.CallID), raw, callMetadataTTL)
	pipe.ZAdd(ctx, qKey, goredis.Z{Score: call.Score, Member: call.CallID})
	rankCmd := pipe.ZRank(ctx, qKey, call.CallID)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	return int(rankCmd.Val()) + 1, nil
}

func (r *RedisStateBackend) RemoveCall(ctx context.Context, tenantID, queueID uint64, callID string) (*WaitingCall, bool, error) {
	return r.ClaimCall(ctx, tenantID, queueID, callID)
}

func (r *RedisStateBackend) ClaimCall(ctx context.Context, tenantID, queueID uint64, callID string) (*WaitingCall, bool, error) {
	if callID == "" {
		return nil, false, nil
	}
	qKey := queueZSetKey(tenantID, queueID)
	removed, err := r.client.ZRem(ctx, qKey, callID).Result()
	if err != nil {
		return nil, false, err
	}
	if removed == 0 {
		return nil, false, nil
	}
	raw, err := r.client.Get(ctx, callMetaKey(callID)).Bytes()
	_ = r.client.Del(ctx, callMetaKey(callID)).Err()
	if err != nil && !errors.Is(err, goredis.Nil) {
		return nil, true, err
	}
	if len(raw) == 0 {
		return &WaitingCall{CallID: callID, TenantID: tenantID, QueueID: queueID}, true, nil
	}
	var call WaitingCall
	if uerr := json.Unmarshal(raw, &call); uerr != nil {
		return &WaitingCall{CallID: callID, TenantID: tenantID, QueueID: queueID}, true, nil
	}
	return &call, true, nil
}

func (r *RedisStateBackend) PeekCalls(ctx context.Context, tenantID, queueID uint64, limit int) ([]WaitingCall, error) {
	if limit <= 0 {
		limit = 50
	}
	qKey := queueZSetKey(tenantID, queueID)
	members, err := r.client.ZRange(ctx, qKey, 0, int64(limit-1)).Result()
	if err != nil {
		return nil, err
	}
	if len(members) == 0 {
		return []WaitingCall{}, nil
	}
	keys := make([]string, len(members))
	for i, id := range members {
		keys[i] = callMetaKey(id)
	}
	vals, err := r.client.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}
	out := make([]WaitingCall, 0, len(members))
	for i, v := range vals {
		if v == nil {
			// Stale ZSet member whose metadata expired: clean up lazily.
			_ = r.client.ZRem(ctx, qKey, members[i]).Err()
			continue
		}
		str, ok := v.(string)
		if !ok {
			continue
		}
		var call WaitingCall
		if err := json.Unmarshal([]byte(str), &call); err != nil {
			continue
		}
		out = append(out, call)
	}
	return out, nil
}

func (r *RedisStateBackend) QueueLength(ctx context.Context, tenantID, queueID uint64) (int, error) {
	n, err := r.client.ZCard(ctx, queueZSetKey(tenantID, queueID)).Result()
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

func (r *RedisStateBackend) FindWaitingCall(ctx context.Context, callID string) (*WaitingCall, bool, error) {
	if callID == "" {
		return nil, false, nil
	}
	raw, err := r.client.Get(ctx, callMetaKey(callID)).Bytes()
	if errors.Is(err, goredis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var call WaitingCall
	if err := json.Unmarshal(raw, &call); err != nil {
		return nil, false, err
	}
	return &call, true, nil
}

func (r *RedisStateBackend) SetAgentPresence(ctx context.Context, p AgentPresence) error {
	if p.TenantID == 0 || p.UserID == 0 {
		return errors.New("acd: tenant_id and user_id required")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	key := agentPresenceKey(p.TenantID)
	pipe := r.client.TxPipeline()
	pipe.HSet(ctx, key, strconv.FormatUint(p.UserID, 10), raw)
	pipe.Expire(ctx, key, presenceHashTTL)
	_, err = pipe.Exec(ctx)
	return err
}

func (r *RedisStateBackend) GetAgentPresence(ctx context.Context, tenantID, userID uint64) (*AgentPresence, bool, error) {
	raw, err := r.client.HGet(ctx, agentPresenceKey(tenantID), strconv.FormatUint(userID, 10)).Bytes()
	if errors.Is(err, goredis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var p AgentPresence
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, false, err
	}
	return &p, true, nil
}

func (r *RedisStateBackend) ListAgentPresence(ctx context.Context, tenantID uint64) ([]AgentPresence, error) {
	all, err := r.client.HGetAll(ctx, agentPresenceKey(tenantID)).Result()
	if err != nil {
		return nil, err
	}
	out := make([]AgentPresence, 0, len(all))
	for _, raw := range all {
		var p AgentPresence
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UserID < out[j].UserID })
	return out, nil
}

func (r *RedisStateBackend) NextRoundRobin(ctx context.Context, tenantID, queueID uint64) (uint64, error) {
	v, err := r.client.Incr(ctx, rrCounterKey(tenantID, queueID)).Result()
	if err != nil {
		return 0, err
	}
	if v <= 0 {
		return 0, nil
	}
	return uint64(v - 1), nil
}

func (r *RedisStateBackend) TryAcquireLeader(ctx context.Context, lockKey, instanceID string, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	res, err := redisLeaderAcquireScript.Run(ctx, r.client, []string{leaderLeaseKey(lockKey)}, instanceID, ttl.Milliseconds()).Int()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}

func (r *RedisStateBackend) ReleaseLeader(ctx context.Context, lockKey, instanceID string) error {
	return redisLeaderReleaseScript.Run(ctx, r.client, []string{leaderLeaseKey(lockKey)}, instanceID).Err()
}

// ---------- In-Memory StateBackend ----------

type memLease struct {
	owner     string
	expiresAt time.Time
}

// MemoryStateBackend is a goroutine-safe in-memory implementation of StateBackend
// used automatically when Redis is not configured (unit tests and single-node dev).
type MemoryStateBackend struct {
	mu       sync.RWMutex
	queues   map[string]map[string]WaitingCall // queueKey -> callID -> call
	byCallID map[string]WaitingCall
	presence map[uint64]map[uint64]AgentPresence // tenantID -> userID -> presence
	rr       map[string]uint64
	leases   map[string]memLease
	nowFn    func() time.Time
}

// NewMemoryStateBackend creates an in-memory StateBackend.
func NewMemoryStateBackend() *MemoryStateBackend {
	return &MemoryStateBackend{
		queues:   make(map[string]map[string]WaitingCall),
		byCallID: make(map[string]WaitingCall),
		presence: make(map[uint64]map[uint64]AgentPresence),
		rr:       make(map[string]uint64),
		leases:   make(map[string]memLease),
		nowFn:    time.Now,
	}
}

func (m *MemoryStateBackend) EnqueueCall(_ context.Context, call WaitingCall) (int, error) {
	if call.CallID == "" || call.TenantID == 0 || call.QueueID == 0 {
		return 0, errors.New("acd: call_id, tenant_id, and queue_id required")
	}
	if call.EnteredAt.IsZero() {
		call.EnteredAt = m.nowFn().UTC()
	}
	call.Score = computeQueueScore(call)
	qKey := queueZSetKey(call.TenantID, call.QueueID)

	m.mu.Lock()
	defer m.mu.Unlock()

	// Remove from previous queue if re-enqueued (e.g. queue overflow).
	if prev, exists := m.byCallID[call.CallID]; exists {
		prevKey := queueZSetKey(prev.TenantID, prev.QueueID)
		if qm, ok := m.queues[prevKey]; ok {
			delete(qm, call.CallID)
		}
	}
	if m.queues[qKey] == nil {
		m.queues[qKey] = make(map[string]WaitingCall)
	}
	m.queues[qKey][call.CallID] = call
	m.byCallID[call.CallID] = call

	ordered := m.sortedCallsLocked(qKey)
	for idx, item := range ordered {
		if item.CallID == call.CallID {
			return idx + 1, nil
		}
	}
	return len(ordered), nil
}

func (m *MemoryStateBackend) RemoveCall(ctx context.Context, tenantID, queueID uint64, callID string) (*WaitingCall, bool, error) {
	return m.ClaimCall(ctx, tenantID, queueID, callID)
}

func (m *MemoryStateBackend) ClaimCall(_ context.Context, tenantID, queueID uint64, callID string) (*WaitingCall, bool, error) {
	qKey := queueZSetKey(tenantID, queueID)
	m.mu.Lock()
	defer m.mu.Unlock()
	qm := m.queues[qKey]
	if qm == nil {
		return nil, false, nil
	}
	call, ok := qm[callID]
	if !ok {
		return nil, false, nil
	}
	delete(qm, callID)
	delete(m.byCallID, callID)
	return &call, true, nil
}

func (m *MemoryStateBackend) PeekCalls(_ context.Context, tenantID, queueID uint64, limit int) ([]WaitingCall, error) {
	if limit <= 0 {
		limit = 50
	}
	qKey := queueZSetKey(tenantID, queueID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	ordered := m.sortedCallsLocked(qKey)
	if len(ordered) > limit {
		ordered = ordered[:limit]
	}
	return ordered, nil
}

func (m *MemoryStateBackend) QueueLength(_ context.Context, tenantID, queueID uint64) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.queues[queueZSetKey(tenantID, queueID)]), nil
}

func (m *MemoryStateBackend) FindWaitingCall(_ context.Context, callID string) (*WaitingCall, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	call, ok := m.byCallID[callID]
	if !ok {
		return nil, false, nil
	}
	return &call, true, nil
}

func (m *MemoryStateBackend) SetAgentPresence(_ context.Context, p AgentPresence) error {
	if p.TenantID == 0 || p.UserID == 0 {
		return errors.New("acd: tenant_id and user_id required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.presence[p.TenantID] == nil {
		m.presence[p.TenantID] = make(map[uint64]AgentPresence)
	}
	m.presence[p.TenantID][p.UserID] = p
	return nil
}

func (m *MemoryStateBackend) GetAgentPresence(_ context.Context, tenantID, userID uint64) (*AgentPresence, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tm := m.presence[tenantID]
	if tm == nil {
		return nil, false, nil
	}
	p, ok := tm[userID]
	if !ok {
		return nil, false, nil
	}
	return &p, true, nil
}

func (m *MemoryStateBackend) ListAgentPresence(_ context.Context, tenantID uint64) ([]AgentPresence, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tm := m.presence[tenantID]
	out := make([]AgentPresence, 0, len(tm))
	for _, p := range tm {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UserID < out[j].UserID })
	return out, nil
}

func (m *MemoryStateBackend) NextRoundRobin(_ context.Context, tenantID, queueID uint64) (uint64, error) {
	key := rrCounterKey(tenantID, queueID)
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.rr[key]
	m.rr[key] = v + 1
	return v, nil
}

func (m *MemoryStateBackend) TryAcquireLeader(_ context.Context, lockKey, instanceID string, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	now := m.nowFn()
	m.mu.Lock()
	defer m.mu.Unlock()
	key := leaderLeaseKey(lockKey)
	cur, ok := m.leases[key]
	if !ok || !now.Before(cur.expiresAt) || cur.owner == instanceID {
		m.leases[key] = memLease{owner: instanceID, expiresAt: now.Add(ttl)}
		return true, nil
	}
	return false, nil
}

func (m *MemoryStateBackend) ReleaseLeader(_ context.Context, lockKey, instanceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := leaderLeaseKey(lockKey)
	if cur, ok := m.leases[key]; ok && cur.owner == instanceID {
		delete(m.leases, key)
	}
	return nil
}

func (m *MemoryStateBackend) sortedCallsLocked(qKey string) []WaitingCall {
	qm := m.queues[qKey]
	if len(qm) == 0 {
		return []WaitingCall{}
	}
	out := make([]WaitingCall, 0, len(qm))
	for _, c := range qm {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score < out[j].Score
		}
		if !out[i].EnteredAt.Equal(out[j].EnteredAt) {
			return out[i].EnteredAt.Before(out[j].EnteredAt)
		}
		return out[i].CallID < out[j].CallID
	})
	return out
}
