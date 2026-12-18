package acd

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/google/uuid"
)

const (
	defaultDispatcherInterval = 500 * time.Millisecond
	defaultLeaderTTL          = 5 * time.Second
	dispatcherLeaderKey       = "dispatcher"
	statsLookbackWindow       = 24 * time.Hour
)

// FSClient abstracts the FreeSWITCH control-api ACD primitives used by Engine.
type FSClient interface {
	Enabled() bool
	ParkCallWithMOH(ctx context.Context, callUUID string, req fsclient.ParkMOHRequest) (map[string]any, error)
	BroadcastCall(ctx context.Context, callUUID string, req fsclient.BroadcastRequest) (map[string]any, error)
	BridgeAgent(ctx context.Context, callUUID string, req fsclient.BridgeAgentRequest) (map[string]any, error)
	Hangup(ctx context.Context, callUUID string) (map[string]any, error)
}

// EngineConfig wires dependencies for the distributed ACD engine.
type EngineConfig struct {
	Store           *store.Store
	State           StateBackend
	FS              FSClient
	Hub             *hub.Hub
	InstanceID      string
	TickInterval    time.Duration
	LeaderTTL       time.Duration
	NowFn           func() time.Time
	OnCallAbandoned func(ctx context.Context, tenantID uint64, callID string)
}

// EnqueueInput describes a caller entering a distributed ACD queue.
type EnqueueInput struct {
	TenantID         uint64
	CallID           string
	QueueID          uint64
	CallerNumber     string
	Priority         int
	VIP              bool
	RequiredSkillIDs []uint64
}

// EnqueueResult is returned when a call is placed into an ACD queue.
type EnqueueResult struct {
	CallID    string    `json:"call_id"`
	QueueID   uint64    `json:"queue_id"`
	Position  int       `json:"position"`
	EnteredAt time.Time `json:"entered_at"`
}

// AcdQueueStats combines real-time queue wait state with 24h SQL GROUP BY SL/abandon metrics.
type AcdQueueStats struct {
	QueueID            uint64  `json:"queue_id"`
	QueueName          string  `json:"queue_name"`
	QueueCode          string  `json:"queue_code"`
	WaitingCount       int     `json:"waiting_count"`
	MaxWaitMS          int64   `json:"max_wait_ms"`
	ReadyAgents        int     `json:"ready_agents"`
	BusyAgents         int     `json:"busy_agents"`
	WrapUpAgents       int     `json:"wrap_up_agents"`
	TotalOffered       int64   `json:"total_offered"`
	AnsweredCount      int64   `json:"answered_count"`
	AbandonedCount     int64   `json:"abandoned_count"`
	OverflowCount      int64   `json:"overflow_count"`
	ServiceLevelPct    float64 `json:"service_level_pct"`
	AbandonRatePct     float64 `json:"abandon_rate_pct"`
	AvgSpeedOfAnswerMS int64   `json:"avg_speed_of_answer_ms"`
}

// WallboardSummary summarizes queue wait, agent state, and overall SL/abandon percentages.
type WallboardSummary struct {
	TotalWaiting      int     `json:"total_waiting"`
	ReadyAgents       int     `json:"ready_agents"`
	BusyAgents        int     `json:"busy_agents"`
	OverallSLPct      float64 `json:"overall_sl_pct"`
	OverallAbandonPct float64 `json:"overall_abandon_pct"`
}

type activeAssignment struct {
	TenantID        uint64
	QueueID         uint64
	QueueName       string
	CallerNumber    string
	AgentUserID     uint64
	AgentExt        string
	EnteredAt       time.Time
	AssignedAt      time.Time
	WrapUpSec       int
	ServiceLevelSec int
	AnsweredLogged  bool
}

// Engine executes distributed ACD queueing, overflow, leader-elected dispatch,
// wrap-up transitions, live telemetry, and Prometheus metrics export.
type Engine struct {
	store           *store.Store
	state           StateBackend
	fs              FSClient
	hub             *hub.Hub
	instanceID      string
	tickInterval    time.Duration
	leaderTTL       time.Duration
	nowFn           func() time.Time
	onCallAbandoned func(ctx context.Context, tenantID uint64, callID string)

	activeMu    sync.RWMutex
	activeCalls map[string]*activeAssignment

	waitingCallsGauge atomic.Int64
	maxWaitMS         atomic.Int64
	dispatchesTotal   atomic.Uint64
	overflowsTotal    atomic.Uint64
	abandonedTotal    atomic.Uint64
	offeredTotal      atomic.Uint64
}

// NewEngine constructs a distributed ACD Engine.
func NewEngine(cfg EngineConfig) *Engine {
	st := cfg.State
	if st == nil {
		st = NewMemoryStateBackend()
	}
	inst := strings.TrimSpace(cfg.InstanceID)
	if inst == "" {
		inst = "cc-acd-" + uuid.NewString()[:8]
	}
	tick := cfg.TickInterval
	if tick <= 0 {
		tick = defaultDispatcherInterval
	}
	ttl := cfg.LeaderTTL
	if ttl <= 0 {
		ttl = defaultLeaderTTL
	}
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Engine{
		store:           cfg.Store,
		state:           st,
		fs:              cfg.FS,
		hub:             cfg.Hub,
		instanceID:      inst,
		tickInterval:    tick,
		leaderTTL:       ttl,
		nowFn:           nowFn,
		onCallAbandoned: cfg.OnCallAbandoned,
		activeCalls:     make(map[string]*activeAssignment),
	}
}

// State exposes the underlying StateBackend for tests or sibling workers (e.g. dialer leader election).
func (e *Engine) State() StateBackend { return e.state }

// SetOnCallAbandoned registers a hook invoked when a waiting call abandons before bridge.
func (e *Engine) SetOnCallAbandoned(fn func(ctx context.Context, tenantID uint64, callID string)) {
	e.activeMu.Lock()
	e.onCallAbandoned = fn
	e.activeMu.Unlock()
}

// Start runs the leader-elected ACD dispatcher loop until ctx is canceled.
func (e *Engine) Start(ctx context.Context) {
	if e == nil {
		return
	}
	ticker := time.NewTicker(e.tickInterval)
	defer ticker.Stop()
	defer func() {
		relCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = e.state.ReleaseLeader(relCtx, dispatcherLeaderKey, e.instanceID)
	}()

	for {
		e.RunTick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Enqueue parks a call in the distributed queue, invokes FreeSWITCH ParkCallWithMOH if configured,
// and broadcasts acd.queue.updated over the WebSocket hub.
func (e *Engine) Enqueue(ctx context.Context, in EnqueueInput) (*EnqueueResult, error) {
	if e == nil || e.store == nil {
		return nil, errors.New("acd engine not initialized")
	}
	in.CallID = strings.TrimSpace(in.CallID)
	if in.CallID == "" {
		return nil, errors.New("call_id is required")
	}
	queue, err := e.store.GetACDQueue(ctx, in.TenantID, in.QueueID)
	if err != nil {
		return nil, err
	}
	if !queue.Enabled {
		return nil, errors.New("acd queue is disabled")
	}

	now := e.nowFn().UTC()
	wc := WaitingCall{
		CallID:           in.CallID,
		TenantID:         queue.TenantID,
		QueueID:          queue.ID,
		CallerNumber:     strings.TrimSpace(in.CallerNumber),
		Priority:         in.Priority,
		VIP:              in.VIP,
		RequiredSkillIDs: in.RequiredSkillIDs,
		EnteredAt:        now,
	}
	pos, err := e.state.EnqueueCall(ctx, wc)
	if err != nil {
		return nil, err
	}
	e.waitingCallsGauge.Add(1)

	if e.fs != nil && e.fs.Enabled() {
		if _, err := e.fs.ParkCallWithMOH(ctx, in.CallID, fsclient.ParkMOHRequest{
			MOHPath: queue.MOHPrompt,
		}); err != nil {
			log.Printf("acd park-moh call=%s queue=%d: %v", in.CallID, queue.ID, err)
		}
	}

	e.broadcastQueueUpdated(ctx, queue.TenantID, queue.ID)
	return &EnqueueResult{
		CallID:    in.CallID,
		QueueID:   queue.ID,
		Position:  pos,
		EnteredAt: now,
	}, nil
}

// MarkAbandoned removes a waiting call on caller hangup, records an abandoned queue event,
// updates Prometheus metrics, and broadcasts acd.queue.updated. Returns true if the call was waiting.
func (e *Engine) MarkAbandoned(ctx context.Context, callID string) (bool, error) {
	if e == nil || strings.TrimSpace(callID) == "" {
		return false, nil
	}
	found, ok, err := e.state.FindWaitingCall(ctx, strings.TrimSpace(callID))
	if err != nil || !ok || found == nil {
		return false, err
	}
	removed, wasPresent, err := e.state.RemoveCall(ctx, found.TenantID, found.QueueID, found.CallID)
	if err != nil || !wasPresent || removed == nil {
		return false, err
	}
	e.decrementWaitingGauge()

	now := e.nowFn()
	waitMS := int(now.Sub(removed.EnteredAt).Milliseconds())
	if waitMS < 0 {
		waitMS = 0
	}
	e.abandonedTotal.Add(1)
	e.offeredTotal.Add(1)

	if e.store != nil {
		_ = e.store.RecordACDQueueEvent(ctx, &store.CCACDQueueEvent{
			TenantID:     removed.TenantID,
			QueueID:      removed.QueueID,
			CallID:       removed.CallID,
			CallerNumber: removed.CallerNumber,
			Outcome:      "abandoned",
			WaitMS:       waitMS,
			WithinSL:     false,
			CreatedAt:    now,
		})
	}
	e.activeMu.RLock()
	abandonHook := e.onCallAbandoned
	e.activeMu.RUnlock()
	if abandonHook != nil {
		abandonHook(ctx, removed.TenantID, removed.CallID)
	}
	e.broadcastQueueUpdated(ctx, removed.TenantID, removed.QueueID)
	return true, nil
}

// OnCallAnswered reconciles a call.answered webhook with any waiting or assigned ACD call.
func (e *Engine) OnCallAnswered(ctx context.Context, tenantID uint64, callID, agentExt string) {
	if e == nil || strings.TrimSpace(callID) == "" {
		return
	}
	callID = strings.TrimSpace(callID)
	// If the call is still queued (e.g. answered externally), remove from wait queue and log answered.
	if found, ok, err := e.state.FindWaitingCall(ctx, callID); err == nil && ok && found != nil {
		if removed, claimed, rerr := e.state.ClaimCall(ctx, found.TenantID, found.QueueID, callID); rerr == nil && claimed && removed != nil {
			e.decrementWaitingGauge()
			now := e.nowFn()
			waitMS := int(now.Sub(removed.EnteredAt).Milliseconds())
			if waitMS < 0 {
				waitMS = 0
			}
			var agentUserID uint64
			var slSec int
			if e.store != nil {
				if q, qerr := e.store.GetACDQueue(ctx, removed.TenantID, removed.QueueID); qerr == nil && q != nil {
					slSec = q.ServiceLevelSec
				}
				if agentExt != "" {
					if ag, aerr := e.store.GetAgentByExtension(ctx, removed.TenantID, agentExt); aerr == nil && ag != nil {
						agentUserID = ag.UserID
					}
				}
				_ = e.store.RecordACDQueueEvent(ctx, &store.CCACDQueueEvent{
					TenantID:     removed.TenantID,
					QueueID:      removed.QueueID,
					CallID:       callID,
					CallerNumber: removed.CallerNumber,
					AgentUserID:  agentUserID,
					AgentExt:     agentExt,
					Outcome:      "answered",
					WaitMS:       waitMS,
					WithinSL:     slSec > 0 && waitMS <= slSec*1000,
					CreatedAt:    now,
				})
			}
			e.offeredTotal.Add(1)
			e.broadcastQueueUpdated(ctx, removed.TenantID, removed.QueueID)
		}
		return
	}

	e.activeMu.Lock()
	asgn := e.activeCalls[callID]
	if asgn != nil && !asgn.AnsweredLogged {
		asgn.AnsweredLogged = true
	}
	e.activeMu.Unlock()
	_ = tenantID
}

// OnCallHangup handles caller abandonment (if still waiting) or agent voice-slot release
// with post-call wrap_up transition (if previously bridged to an agent).
func (e *Engine) OnCallHangup(ctx context.Context, tenantID uint64, callID, agentExt string) {
	if e == nil || strings.TrimSpace(callID) == "" {
		return
	}
	callID = strings.TrimSpace(callID)

	// Case 1: Caller hung up while still waiting in queue -> abandon.
	if abandoned, err := e.MarkAbandoned(ctx, callID); err == nil && abandoned {
		return
	}

	// Case 2: Call was dispatched to an agent -> release voice slot and enter wrap_up.
	e.activeMu.Lock()
	asgn := e.activeCalls[callID]
	delete(e.activeCalls, callID)
	e.activeMu.Unlock()

	if asgn != nil && e.store != nil {
		updated, err := e.store.CompleteVoiceCallWithWrapUp(ctx, asgn.TenantID, asgn.AgentUserID, asgn.WrapUpSec, e.nowFn())
		if err != nil {
			log.Printf("acd hangup wrap-up call=%s agent=%d: %v", callID, asgn.AgentUserID, err)
			return
		}
		e.SyncAgentPresence(ctx, *updated)
		e.BroadcastAgentState(*updated)
		e.broadcastQueueUpdated(ctx, asgn.TenantID, asgn.QueueID)
		return
	}

	// Fallback if process restarted mid-call: resolve agent by extension if provided.
	if e.store != nil && tenantID > 0 && strings.TrimSpace(agentExt) != "" {
		if ag, err := e.store.GetAgentByExtension(ctx, tenantID, agentExt); err == nil && ag != nil {
			if updated, err := e.store.CompleteVoiceCallWithWrapUp(ctx, tenantID, ag.UserID, 15, e.nowFn()); err == nil && updated != nil {
				e.SyncAgentPresence(ctx, *updated)
				e.BroadcastAgentState(*updated)
			}
		}
	}
}

// RunTick performs one leader-elected dispatcher cycle:
//  1. Releases agents whose wrap_up timer has expired.
//  2. Evaluates overflow timers on waiting calls across enabled queues.
//  3. Dispatches waiting calls to best matching ready agents via BridgeAgent.
func (e *Engine) RunTick(ctx context.Context) {
	if e == nil || e.store == nil || ctx.Err() != nil {
		return
	}
	leader, err := e.state.TryAcquireLeader(ctx, dispatcherLeaderKey, e.instanceID, e.leaderTTL)
	if err != nil || !leader {
		return
	}

	now := e.nowFn()

	// 1. Auto-return expired wrap_up agents to ready.
	if released, err := e.store.ReleaseExpiredWrapUpAgents(ctx, now); err == nil {
		for _, capRow := range released {
			e.SyncAgentPresence(ctx, capRow)
			e.BroadcastAgentState(capRow)
		}
	}

	// 2. Load enabled queues across all tenants.
	queues, err := e.store.ListAllEnabledACDQueues(ctx)
	if err != nil || len(queues) == 0 {
		e.waitingCallsGauge.Store(0)
		e.maxWaitMS.Store(0)
		return
	}

	// Group queues by tenant so we load agent capacities & skills once per tenant per tick.
	byTenant := make(map[uint64][]store.CCACDQueue)
	for _, q := range queues {
		byTenant[q.TenantID] = append(byTenant[q.TenantID], q)
	}

	var totalWaiting int64
	var globalMaxWaitMS int64

	for tenantID, tenantQueues := range byTenant {
		caps, err := e.store.ListACDAgentCapacitiesWorker(ctx, tenantID)
		if err != nil {
			continue
		}
		skills, err := e.store.ListACDAgentSkillsWorker(ctx, tenantID)
		if err != nil {
			continue
		}
		candidates := buildCandidates(caps, skills)

		for _, q := range tenantQueues {
			waiting, err := e.state.PeekCalls(ctx, tenantID, q.ID, 50)
			if err != nil || len(waiting) == 0 {
				continue
			}

			queueChanged := false

			// 2a. Overflow checks.
			remaining := make([]WaitingCall, 0, len(waiting))
			for _, wc := range waiting {
				waitMS := now.Sub(wc.EnteredAt).Milliseconds()
				if waitMS < 0 {
					waitMS = 0
				}
				if q.MaxWaitSec > 0 && waitMS >= int64(q.MaxWaitSec)*1000 {
					if e.handleOverflow(ctx, q, wc, waitMS, now) {
						queueChanged = true
						continue
					}
				}
				remaining = append(remaining, wc)
			}

			// 2b. Dispatch waiting calls to eligible agents.
			stillWaiting := make([]WaitingCall, 0, len(remaining))
			for _, wc := range remaining {
				var stickyUserID uint64
				if q.StickyAgentDays > 0 && wc.CallerNumber != "" {
					if sid, serr := e.store.FindStickyAgent(ctx, tenantID, wc.CallerNumber, q.StickyAgentDays, now); serr == nil {
						stickyUserID = sid
					}
				}
				var rrCursor uint64
				if q.Strategy == "round_robin" {
					rrCursor, _ = e.state.NextRoundRobin(ctx, tenantID, q.ID)
				}
				picked, _ := SelectAgent(RouteInput{
					Queue:             q,
					Call:              wc,
					Candidates:        candidates,
					StickyAgentUserID: stickyUserID,
					RoundRobinCursor:  rrCursor,
					Now:               now,
				})
				if picked == nil {
					stillWaiting = append(stillWaiting, wc)
					continue
				}

				if e.dispatchCall(ctx, q, wc, picked.Capacity, now) {
					queueChanged = true
					// Update in-memory candidate snapshot so this agent isn't double-picked in the same tick.
					for i := range candidates {
						if candidates[i].Capacity.UserID == picked.Capacity.UserID {
							candidates[i].Capacity.ActiveVoiceSlots++
							candidates[i].Capacity.State = "busy"
						}
					}
				} else {
					stillWaiting = append(stillWaiting, wc)
				}
			}

			for _, wc := range stillWaiting {
				totalWaiting++
				wms := now.Sub(wc.EnteredAt).Milliseconds()
				if wms > globalMaxWaitMS {
					globalMaxWaitMS = wms
				}
			}

			if queueChanged {
				e.broadcastQueueUpdated(ctx, tenantID, q.ID)
			}
		}
	}

	e.waitingCallsGauge.Store(totalWaiting)
	e.maxWaitMS.Store(globalMaxWaitMS)
}

func (e *Engine) handleOverflow(ctx context.Context, q store.CCACDQueue, wc WaitingCall, waitMS int64, now time.Time) bool {
	removed, claimed, err := e.state.ClaimCall(ctx, q.TenantID, q.ID, wc.CallID)
	if err != nil || !claimed || removed == nil {
		return false
	}
	e.overflowsTotal.Add(1)
	e.offeredTotal.Add(1)

	action := strings.ToLower(strings.TrimSpace(q.OverflowAction))
	if action == "" {
		action = "voicemail"
	}

	switch action {
	case "queue":
		target := strings.TrimSpace(q.OverflowTarget)
		if target != "" {
			var targetQ *store.CCACDQueue
			if tid, perr := strconv.ParseUint(target, 10, 64); perr == nil && tid > 0 {
				targetQ, _ = e.store.GetACDQueue(ctx, q.TenantID, tid)
			} else {
				targetQ, _ = e.store.GetACDQueueByCode(ctx, q.TenantID, target)
			}
			if targetQ != nil && targetQ.Enabled && targetQ.ID != q.ID {
				nextCall := *removed
				nextCall.QueueID = targetQ.ID
				nextCall.EnteredAt = now.UTC()
				if _, eerr := e.state.EnqueueCall(ctx, nextCall); eerr == nil {
					e.broadcastQueueUpdated(ctx, q.TenantID, targetQ.ID)
				}
			}
		}
	case "hangup":
		if e.fs != nil && e.fs.Enabled() {
			if _, herr := e.fs.Hangup(ctx, removed.CallID); herr != nil {
				log.Printf("acd overflow hangup call=%s: %v", removed.CallID, herr)
			}
		}
	case "voicemail", "callback", "im":
		if e.fs != nil && e.fs.Enabled() && strings.TrimSpace(q.OverflowTarget) != "" &&
			(strings.HasPrefix(q.OverflowTarget, "prompts/") || strings.HasPrefix(q.OverflowTarget, "local_stream://")) {
			_, _ = e.fs.BroadcastCall(ctx, removed.CallID, fsclient.BroadcastRequest{
				MediaPath: q.OverflowTarget,
				Leg:       "aleg",
			})
		}
	}

	_ = e.store.RecordACDQueueEvent(ctx, &store.CCACDQueueEvent{
		TenantID:       q.TenantID,
		QueueID:        q.ID,
		CallID:         removed.CallID,
		CallerNumber:   removed.CallerNumber,
		Outcome:        "overflow",
		WaitMS:         int(waitMS),
		WithinSL:       false,
		OverflowAction: action,
		CreatedAt:      now,
	})
	return true
}

func (e *Engine) dispatchCall(ctx context.Context, q store.CCACDQueue, wc WaitingCall, agent store.CCACDAgentCapacity, now time.Time) bool {
	// Atomically claim the call from the queue so no concurrent dispatcher duplicates it.
	claimedCall, ok, err := e.state.ClaimCall(ctx, q.TenantID, q.ID, wc.CallID)
	if err != nil || !ok || claimedCall == nil {
		return false
	}

	// Atomically acquire the agent's voice slot (enforcing capacity + voice_blocks_im).
	updatedCap, err := e.store.AdjustAgentSlotWorker(ctx, q.TenantID, agent.UserID, "voice", 1)
	if err != nil {
		// Re-enqueue the call if the agent became unavailable concurrently.
		_, _ = e.state.EnqueueCall(ctx, *claimedCall)
		return false
	}

	// Ring and bridge agent via FreeSWITCH control-api when configured.
	if e.fs != nil && e.fs.Enabled() {
		_, berr := e.fs.BridgeAgent(ctx, claimedCall.CallID, fsclient.BridgeAgentRequest{
			AgentExt:       agent.Extension,
			RingTimeoutSec: q.RingTimeoutSec,
			CallerIDNumber: claimedCall.CallerNumber,
			TenantID:       q.TenantID,
			QueueID:        q.ID,
		})
		if berr != nil {
			log.Printf("acd bridge-agent call=%s ext=%s failed: %v", claimedCall.CallID, agent.Extension, berr)
			if rolled, rerr := e.store.AdjustAgentSlotWorker(ctx, q.TenantID, agent.UserID, "voice", -1); rerr == nil && rolled != nil {
				e.SyncAgentPresence(ctx, *rolled)
			}
			_, _ = e.state.EnqueueCall(ctx, *claimedCall)
			return false
		}
	}

	waitMS := int(now.Sub(claimedCall.EnteredAt).Milliseconds())
	if waitMS < 0 {
		waitMS = 0
	}
	withinSL := q.ServiceLevelSec > 0 && waitMS <= q.ServiceLevelSec*1000

	e.dispatchesTotal.Add(1)
	e.offeredTotal.Add(1)

	e.activeMu.Lock()
	e.activeCalls[claimedCall.CallID] = &activeAssignment{
		TenantID:        q.TenantID,
		QueueID:         q.ID,
		QueueName:       q.Name,
		CallerNumber:    claimedCall.CallerNumber,
		AgentUserID:     agent.UserID,
		AgentExt:        agent.Extension,
		EnteredAt:       claimedCall.EnteredAt,
		AssignedAt:      now,
		WrapUpSec:       q.WrapUpSec,
		ServiceLevelSec: q.ServiceLevelSec,
		AnsweredLogged:  true,
	}
	e.activeMu.Unlock()

	_ = e.store.RecordACDQueueEvent(ctx, &store.CCACDQueueEvent{
		TenantID:     q.TenantID,
		QueueID:      q.ID,
		CallID:       claimedCall.CallID,
		CallerNumber: claimedCall.CallerNumber,
		AgentUserID:  agent.UserID,
		AgentExt:     agent.Extension,
		Outcome:      "answered",
		WaitMS:       waitMS,
		WithinSL:     withinSL,
		CreatedAt:    now,
	})

	e.SyncAgentPresence(ctx, *updatedCap)
	e.BroadcastAgentState(*updatedCap)

	if e.hub != nil {
		e.hub.BroadcastTenant(q.TenantID, hub.Event{
			Type:        "acd.call.assigned",
			CallID:      claimedCall.CallID,
			Caller:      claimedCall.CallerNumber,
			AgentExt:    agent.Extension,
			AgentUserID: agent.UserID,
			Queue:       q.Code,
			Payload: map[string]any{
				"call_id":       claimedCall.CallID,
				"queue_id":      q.ID,
				"queue_name":    q.Name,
				"queue_code":    q.Code,
				"agent_user_id": agent.UserID,
				"agent_ext":     agent.Extension,
				"caller_number": claimedCall.CallerNumber,
				"wait_ms":       waitMS,
			},
			TS: now.UnixMilli(),
		})
	}
	return true
}

// QueueStats computes real-time wait + agent state + 24h SQL GROUP BY SL/abandon stats for one queue.
func (e *Engine) QueueStats(ctx context.Context, tenantID, queueID uint64) (*AcdQueueStats, error) {
	if e == nil || e.store == nil {
		return nil, errors.New("acd engine not initialized")
	}
	q, err := e.store.GetACDQueue(ctx, tenantID, queueID)
	if err != nil {
		return nil, err
	}
	now := e.nowFn()
	aggs, err := e.store.AggregateACDQueueEvents(ctx, tenantID, queueID, now.Add(-statsLookbackWindow))
	if err != nil {
		return nil, err
	}
	caps, err := e.store.ListACDAgentCapacities(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	skills, err := e.store.ListACDAgentSkills(ctx, tenantID, 0, 0)
	if err != nil {
		return nil, err
	}
	stats := e.buildQueueStats(ctx, *q, aggs[queueID], caps, skills, now)
	return &stats, nil
}

// ListTenantQueueStats returns stats for all queues in tenantID alongside a wallboard summary.
func (e *Engine) ListTenantQueueStats(ctx context.Context, tenantID uint64) ([]AcdQueueStats, []store.CCACDAgentCapacity, WallboardSummary, error) {
	if e == nil || e.store == nil {
		return nil, nil, WallboardSummary{}, errors.New("acd engine not initialized")
	}
	queues, err := e.store.ListACDQueues(ctx, tenantID)
	if err != nil {
		return nil, nil, WallboardSummary{}, err
	}
	caps, err := e.store.ListACDAgentCapacities(ctx, tenantID)
	if err != nil {
		return nil, nil, WallboardSummary{}, err
	}
	skills, err := e.store.ListACDAgentSkills(ctx, tenantID, 0, 0)
	if err != nil {
		return nil, nil, WallboardSummary{}, err
	}
	now := e.nowFn()
	aggs, err := e.store.AggregateACDQueueEvents(ctx, tenantID, 0, now.Add(-statsLookbackWindow))
	if err != nil {
		return nil, nil, WallboardSummary{}, err
	}

	out := make([]AcdQueueStats, 0, len(queues))
	var summary WallboardSummary
	var totalOffered, totalWithinSL, totalAbandoned int64

	for _, q := range queues {
		agg := aggs[q.ID]
		st := e.buildQueueStats(ctx, q, agg, caps, skills, now)
		out = append(out, st)
		summary.TotalWaiting += st.WaitingCount
		totalOffered += agg.TotalOffered
		totalWithinSL += agg.WithinSLCount
		totalAbandoned += agg.AbandonedCount
	}
	for _, c := range caps {
		switch c.State {
		case "ready":
			summary.ReadyAgents++
		case "busy":
			summary.BusyAgents++
		}
	}
	if totalOffered > 0 {
		summary.OverallSLPct = store.Round2(float64(totalWithinSL) * 100.0 / float64(totalOffered))
		summary.OverallAbandonPct = store.Round2(float64(totalAbandoned) * 100.0 / float64(totalOffered))
	}
	return out, caps, summary, nil
}

// CountReadyAgents returns the number of voice-eligible ready agents for (tenantID, queueID).
// When queueID == 0 or no queue-specific bindings exist, counts across all tenant agents.
func (e *Engine) CountReadyAgents(ctx context.Context, tenantID, queueID uint64) (int, error) {
	if e == nil || e.store == nil {
		return 0, nil
	}
	caps, err := e.store.ListACDAgentCapacitiesWorker(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	skills, err := e.store.ListACDAgentSkillsWorker(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	candidates := buildCandidates(caps, skills)
	hasQueueBindings := false
	if queueID > 0 {
		for _, cand := range candidates {
			if candidateBoundToQueue(cand, queueID) {
				hasQueueBindings = true
				break
			}
		}
	}
	ready := 0
	for _, cand := range candidates {
		if strings.TrimSpace(cand.Capacity.Extension) == "" {
			continue
		}
		if !CanAcceptVoice(cand.Capacity) {
			continue
		}
		if hasQueueBindings && !candidateBoundToQueue(cand, queueID) {
			continue
		}
		ready++
	}
	return ready, nil
}

// SyncAgentPresence mirrors an agent's capacity record into the Redis/memory presence backend.
func (e *Engine) SyncAgentPresence(ctx context.Context, capRow store.CCACDAgentCapacity) {
	if e == nil || e.state == nil || capRow.TenantID == 0 || capRow.UserID == 0 {
		return
	}
	_ = e.state.SetAgentPresence(ctx, AgentPresence{
		TenantID:         capRow.TenantID,
		UserID:           capRow.UserID,
		Extension:        capRow.Extension,
		State:            capRow.State,
		MaxVoiceSlots:    capRow.MaxVoiceSlots,
		ActiveVoiceSlots: capRow.ActiveVoiceSlots,
		MaxIMSlots:       capRow.MaxIMSlots,
		ActiveIMSlots:    capRow.ActiveIMSlots,
		VoiceBlocksIM:    capRow.VoiceBlocksIM,
		StateChangedAt:   capRow.StateChangedAt,
		LastCallEndedAt:  capRow.LastCallEndedAt,
		WrapUpUntil:      capRow.WrapUpUntil,
		UpdatedAt:        capRow.UpdatedAt,
	})
}

// BroadcastAgentState emits acd.agent.state over the tenant WebSocket hub.
func (e *Engine) BroadcastAgentState(capRow store.CCACDAgentCapacity) {
	if e == nil || e.hub == nil || capRow.TenantID == 0 {
		return
	}
	e.hub.BroadcastTenant(capRow.TenantID, hub.Event{
		Type:        "acd.agent.state",
		AgentUserID: capRow.UserID,
		AgentExt:    capRow.Extension,
		Payload: map[string]any{
			"id":                 capRow.ID,
			"tenant_id":          capRow.TenantID,
			"user_id":            capRow.UserID,
			"extension":          capRow.Extension,
			"state":              capRow.State,
			"max_voice_slots":    capRow.MaxVoiceSlots,
			"active_voice_slots": capRow.ActiveVoiceSlots,
			"max_im_slots":       capRow.MaxIMSlots,
			"active_im_slots":    capRow.ActiveIMSlots,
			"voice_blocks_im":    capRow.VoiceBlocksIM,
			"state_changed_at":   capRow.StateChangedAt,
			"last_call_ended_at": capRow.LastCallEndedAt,
			"updated_at":         capRow.UpdatedAt,
		},
		TS: e.nowFn().UnixMilli(),
	})
}

func (e *Engine) broadcastQueueUpdated(ctx context.Context, tenantID, queueID uint64) {
	if e == nil || e.hub == nil || tenantID == 0 || queueID == 0 {
		return
	}
	stats, err := e.QueueStats(ctx, tenantID, queueID)
	if err != nil || stats == nil {
		return
	}
	e.hub.BroadcastTenant(tenantID, hub.Event{
		Type:  "acd.queue.updated",
		Queue: stats.QueueCode,
		Payload: map[string]any{
			"queue_id":               stats.QueueID,
			"queue_name":             stats.QueueName,
			"queue_code":             stats.QueueCode,
			"waiting_count":          stats.WaitingCount,
			"max_wait_ms":            stats.MaxWaitMS,
			"ready_agents":           stats.ReadyAgents,
			"busy_agents":            stats.BusyAgents,
			"wrap_up_agents":         stats.WrapUpAgents,
			"total_offered":          stats.TotalOffered,
			"answered_count":         stats.AnsweredCount,
			"abandoned_count":        stats.AbandonedCount,
			"overflow_count":         stats.OverflowCount,
			"service_level_pct":      stats.ServiceLevelPct,
			"abandon_rate_pct":       stats.AbandonRatePct,
			"avg_speed_of_answer_ms": stats.AvgSpeedOfAnswerMS,
		},
		TS: e.nowFn().UnixMilli(),
	})
}

func (e *Engine) buildQueueStats(
	ctx context.Context,
	q store.CCACDQueue,
	agg store.ACDQueueEventAggregate,
	caps []store.CCACDAgentCapacity,
	skills []store.CCACDAgentSkill,
	now time.Time,
) AcdQueueStats {
	waiting, _ := e.state.PeekCalls(ctx, q.TenantID, q.ID, 200)
	waitCount, _ := e.state.QueueLength(ctx, q.TenantID, q.ID)
	var maxWaitMS int64
	for _, wc := range waiting {
		if d := now.Sub(wc.EnteredAt).Milliseconds(); d > maxWaitMS {
			maxWaitMS = d
		}
	}

	candidates := buildCandidates(caps, skills)
	hasQueueBindings := false
	for _, cand := range candidates {
		if candidateBoundToQueue(cand, q.ID) {
			hasQueueBindings = true
			break
		}
	}
	var readyAgents, busyAgents, wrapUpAgents int
	for _, cand := range candidates {
		if hasQueueBindings && !candidateBoundToQueue(cand, q.ID) {
			continue
		}
		switch cand.Capacity.State {
		case "ready":
			readyAgents++
		case "busy":
			busyAgents++
		case "wrap_up":
			wrapUpAgents++
		}
	}

	var slPct, abandonPct float64
	if agg.TotalOffered > 0 {
		slPct = store.Round2(float64(agg.WithinSLCount) * 100.0 / float64(agg.TotalOffered))
		abandonPct = store.Round2(float64(agg.AbandonedCount) * 100.0 / float64(agg.TotalOffered))
	}
	var asaMS int64
	if agg.AnsweredCount > 0 {
		asaMS = agg.TotalAnswerWaitMS / agg.AnsweredCount
	}

	return AcdQueueStats{
		QueueID:            q.ID,
		QueueName:          q.Name,
		QueueCode:          q.Code,
		WaitingCount:       waitCount,
		MaxWaitMS:          maxWaitMS,
		ReadyAgents:        readyAgents,
		BusyAgents:         busyAgents,
		WrapUpAgents:       wrapUpAgents,
		TotalOffered:       agg.TotalOffered,
		AnsweredCount:      agg.AnsweredCount,
		AbandonedCount:     agg.AbandonedCount,
		OverflowCount:      agg.OverflowCount,
		ServiceLevelPct:    slPct,
		AbandonRatePct:     abandonPct,
		AvgSpeedOfAnswerMS: asaMS,
	}
}

// WriteMetrics renders Prometheus exposition metrics for the distributed ACD engine.
func (e *Engine) WriteMetrics(b *strings.Builder) {
	if e == nil || b == nil {
		return
	}
	wait := e.waitingCallsGauge.Load()
	if wait < 0 {
		wait = 0
	}
	maxWaitSec := float64(e.maxWaitMS.Load()) / 1000.0
	if maxWaitSec < 0 {
		maxWaitSec = 0
	}
	fmt.Fprintf(b, "# HELP cc_acd_waiting_calls Current callers waiting across distributed ACD queues.\n# TYPE cc_acd_waiting_calls gauge\ncc_acd_waiting_calls %d\n", wait)
	fmt.Fprintf(b, "# HELP cc_acd_max_wait_seconds Longest current wait time in seconds across ACD queues.\n# TYPE cc_acd_max_wait_seconds gauge\ncc_acd_max_wait_seconds %.2f\n", maxWaitSec)
	fmt.Fprintf(b, "# HELP cc_acd_dispatches_total Total ACD calls dispatched to agents.\n# TYPE cc_acd_dispatches_total counter\ncc_acd_dispatches_total %d\n", e.dispatchesTotal.Load())
	fmt.Fprintf(b, "# HELP cc_acd_overflows_total Total ACD waiting calls that triggered overflow.\n# TYPE cc_acd_overflows_total counter\ncc_acd_overflows_total %d\n", e.overflowsTotal.Load())
	fmt.Fprintf(b, "# HELP cc_acd_abandoned_total Total ACD waiting calls abandoned before answer.\n# TYPE cc_acd_abandoned_total counter\ncc_acd_abandoned_total %d\n", e.abandonedTotal.Load())
	fmt.Fprintf(b, "# HELP cc_acd_offered_total Total ACD calls resolved (answered, abandoned, or overflowed).\n# TYPE cc_acd_offered_total counter\ncc_acd_offered_total %d\n", e.offeredTotal.Load())
}

func (e *Engine) decrementWaitingGauge() {
	for {
		cur := e.waitingCallsGauge.Load()
		if cur <= 0 {
			return
		}
		if e.waitingCallsGauge.CompareAndSwap(cur, cur-1) {
			return
		}
	}
}

func buildCandidates(caps []store.CCACDAgentCapacity, skills []store.CCACDAgentSkill) []AgentCandidate {
	skillByUser := make(map[uint64][]SkillEntry)
	for _, sk := range skills {
		skillByUser[sk.UserID] = append(skillByUser[sk.UserID], SkillEntry{
			SkillID:     sk.SkillID,
			Proficiency: sk.Proficiency,
			Priority:    sk.Priority,
			QueueID:     sk.QueueID,
		})
	}
	out := make([]AgentCandidate, 0, len(caps))
	for _, c := range caps {
		out = append(out, AgentCandidate{
			Capacity: c,
			Skills:   skillByUser[c.UserID],
		})
	}
	return out
}
