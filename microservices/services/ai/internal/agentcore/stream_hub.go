package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
)

const (
	// StreamFrameDelta carries an ephemeral text delta from an in-flight model step.
	StreamFrameDelta = "delta"
	// StreamFrameNotify wakes subscribed SSE handlers to poll newly committed DB events.
	StreamFrameNotify = "notify"

	// RunStreamFrame EventType constants for durable run lifecycle notifications.
	EventRunStarted         = "run.started"
	EventStepStarted        = "step.started"
	EventStepCompleted      = "step.completed"
	EventRunCompleted       = "run.completed"
	EventRunSucceeded       = "run.succeeded"
	EventRunFailed          = "run.failed"
	EventRunCancelled       = "run.cancelled"
	EventRunWaitingApproval = "run.waiting_approval"
	EventRunWaitingSubAgent = "run.waiting_subagent"

	redisStreamChannelPrefix = "ai:agent:stream:"
	redisStreamPattern       = "ai:agent:stream:*"
)

// RunStreamFrame is one ephemeral notification delivered by RunStreamHub.
type RunStreamFrame struct {
	Kind        string
	RunID       uint64
	StepOrdinal int
	Delta       string
	EventType   string
}

// IsTerminalEvalEvent reports whether this notification represents a terminal
// run state or human-approval pause that unblocks eval runners immediately.
func (f RunStreamFrame) IsTerminalEvalEvent() bool {
	switch f.EventType {
	case EventRunCompleted, EventRunSucceeded, EventRunFailed, EventRunCancelled, EventRunWaitingApproval:
		return true
	default:
		return false
	}
}

type redisStreamEnvelope struct {
	Origin      string `json:"o"`
	TenantID    uint   `json:"t"`
	RunID       uint64 `json:"r"`
	Kind        string `json:"k"`
	StepOrdinal int    `json:"s,omitempty"`
	Delta       string `json:"d,omitempty"`
	EventType   string `json:"e,omitempty"`
}

type runStreamKey struct {
	tenantID uint
	runID    uint64
}

type runStreamSub struct {
	ch chan RunStreamFrame
}

// RunStreamHub fans out ephemeral live model deltas and durable-event wakeup
// signals from the Worker to connected SSE clients without writing per-token
// rows to PostgreSQL. Sends are strictly non-blocking so slow clients can
// never stall worker progress.
//
// When configured with a Redis client via NewRunStreamHubWithRedis, frames are
// also relayed across replicas over Redis Pub/Sub so an SSE client on replica B
// receives live tokens and wakeups produced by a worker on replica A.
type RunStreamHub struct {
	mu         sync.RWMutex
	subs       map[runStreamKey]map[*runStreamSub]struct{}
	rdb        *goredis.Client
	instanceID string
	pubCh      chan redisStreamEnvelope
}

func NewRunStreamHub() *RunStreamHub {
	return &RunStreamHub{
		subs:       make(map[runStreamKey]map[*runStreamSub]struct{}),
		instanceID: uuid.NewString(),
	}
}

// NewRunStreamHubWithRedis creates a RunStreamHub that fans out locally AND
// relays frames across replicas using Redis Pub/Sub until ctx is cancelled.
// If rdb is nil, it behaves identically to NewRunStreamHub.
func NewRunStreamHubWithRedis(ctx context.Context, rdb *goredis.Client) *RunStreamHub {
	h := NewRunStreamHub()
	if rdb == nil {
		return h
	}
	if ctx == nil {
		ctx = context.Background()
	}
	h.rdb = rdb
	h.pubCh = make(chan redisStreamEnvelope, 2048)
	go h.runRedisPublisher(ctx)
	go h.runRedisSubscriber(ctx)
	return h
}

func (h *RunStreamHub) runRedisPublisher(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case env := <-h.pubCh:
			raw, err := json.Marshal(env)
			if err != nil {
				continue
			}
			pubCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			channel := fmt.Sprintf("%s%d:%d", redisStreamChannelPrefix, env.TenantID, env.RunID)
			_ = h.rdb.Publish(pubCtx, channel, raw).Err()
			cancel()
		}
	}
}

func (h *RunStreamHub) runRedisSubscriber(ctx context.Context) {
	backoff := 200 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return
		}
		ps := h.rdb.PSubscribe(ctx, redisStreamPattern)
		if _, err := ps.Receive(ctx); err != nil {
			_ = ps.Close()
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 5*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = 200 * time.Millisecond
		msgCh := ps.Channel(goredis.WithChannelSize(256))
		closed := false
		for !closed {
			select {
			case <-ctx.Done():
				_ = ps.Close()
				return
			case msg, ok := <-msgCh:
				if !ok {
					closed = true
					break
				}
				h.handleRedisPayload(msg.Payload)
			}
		}
		_ = ps.Close()
	}
}

func (h *RunStreamHub) handleRedisPayload(payload string) {
	var env redisStreamEnvelope
	if err := json.Unmarshal([]byte(payload), &env); err != nil {
		return
	}
	if env.Origin == h.instanceID || env.TenantID == 0 || env.RunID == 0 {
		return
	}
	h.broadcastLocal(runStreamKey{tenantID: env.TenantID, runID: env.RunID}, RunStreamFrame{
		Kind:        env.Kind,
		RunID:       env.RunID,
		StepOrdinal: env.StepOrdinal,
		Delta:       env.Delta,
		EventType:   env.EventType,
	})
}

func (h *RunStreamHub) Subscribe(tenantID uint, runID uint64) (<-chan RunStreamFrame, func()) {
	if h == nil || tenantID == 0 || runID == 0 {
		return nil, func() {}
	}
	sub := &runStreamSub{ch: make(chan RunStreamFrame, 128)}
	key := runStreamKey{tenantID: tenantID, runID: runID}
	h.mu.Lock()
	group := h.subs[key]
	if group == nil {
		group = make(map[*runStreamSub]struct{})
		h.subs[key] = group
	}
	group[sub] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			if group := h.subs[key]; group != nil {
				delete(group, sub)
				if len(group) == 0 {
					delete(h.subs, key)
				}
			}
			h.mu.Unlock()
		})
	}
	return sub.ch, unsubscribe
}

func (h *RunStreamHub) PublishDelta(tenantID uint, runID uint64, stepOrdinal int, delta string) {
	if h == nil || delta == "" || tenantID == 0 || runID == 0 {
		return
	}
	frame := RunStreamFrame{
		Kind:        StreamFrameDelta,
		RunID:       runID,
		StepOrdinal: stepOrdinal,
		Delta:       delta,
	}
	h.broadcast(runStreamKey{tenantID: tenantID, runID: runID}, frame)
}

func (h *RunStreamHub) Notify(tenantID uint, runID uint64) {
	h.NotifyEvent(tenantID, runID, "")
}

func (h *RunStreamHub) NotifyEvent(tenantID uint, runID uint64, eventType string) {
	if h == nil || tenantID == 0 || runID == 0 {
		return
	}
	frame := RunStreamFrame{
		Kind:      StreamFrameNotify,
		RunID:     runID,
		EventType: eventType,
	}
	h.broadcast(runStreamKey{tenantID: tenantID, runID: runID}, frame)
}

func (h *RunStreamHub) broadcast(key runStreamKey, frame RunStreamFrame) {
	h.broadcastLocal(key, frame)
	if h.pubCh != nil {
		env := redisStreamEnvelope{
			Origin:      h.instanceID,
			TenantID:    key.tenantID,
			RunID:       key.runID,
			Kind:        frame.Kind,
			StepOrdinal: frame.StepOrdinal,
			Delta:       frame.Delta,
			EventType:   frame.EventType,
		}
		select {
		case h.pubCh <- env:
		default:
			// Drop if Redis relay buffer is saturated; durable DB events guarantee correctness.
		}
	}
}

func (h *RunStreamHub) broadcastLocal(key runStreamKey, frame RunStreamFrame) {
	h.mu.RLock()
	group := h.subs[key]
	if len(group) == 0 {
		h.mu.RUnlock()
		return
	}
	for sub := range group {
		select {
		case sub.ch <- frame:
		default:
			// Drop when subscriber buffer is saturated; authoritative state is
			// always persisted in PostgreSQL and replayed on step completion.
		}
	}
	h.mu.RUnlock()
}

// ActiveSubscriptions returns the current number of active RunStreamHub subscribers.
func (h *RunStreamHub) ActiveSubscriptions() int {
	return h.activeSubscriptions()
}

func (h *RunStreamHub) activeSubscriptions() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	total := 0
	for _, group := range h.subs {
		total += len(group)
	}
	return total
}
