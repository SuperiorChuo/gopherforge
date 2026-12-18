package dialer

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

	"github.com/go-admin-kit/services/cc/internal/acd"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/google/uuid"
)

const (
	defaultDialerInterval   = 1 * time.Second
	defaultDialerLeaderTTL  = 5 * time.Second
	dialerLeaderKey         = "dialer"
	slidingWindowMaxSamples = 200
	slidingWindowTTL        = 30 * time.Minute
	defaultDialRingTimeout  = 35
)

// FSClient abstracts the FreeSWITCH control-api dialer originate primitive.
type FSClient interface {
	Enabled() bool
	DialerOriginate(ctx context.Context, req fsclient.DialerOriginateRequest) (map[string]any, error)
}

// WorkerConfig wires dependencies for the background progressive/predictive dialer.
type WorkerConfig struct {
	Store        *store.Store
	ACD          *acd.Engine
	State        acd.StateBackend
	FS           FSClient
	Hub          *hub.Hub
	InstanceID   string
	TickInterval time.Duration
	LeaderTTL    time.Duration
	NowFn        func() time.Time
}

// DialerPacingStats is returned by GET /api/v1/cc/campaigns/:id/dialer/stats,
// wallboard active_campaigns, and dialer.pacing.updated WS events.
type DialerPacingStats struct {
	CampaignID            uint64  `json:"campaign_id"`
	Name                  string  `json:"name"`
	DialMode              string  `json:"dial_mode"`
	Running               bool    `json:"running"`
	ACDQueueID            uint64  `json:"acd_queue_id"`
	IdleAgents            int     `json:"idle_agents"`
	ActiveDials           int     `json:"active_dials"`
	CurrentPacingRatio    float64 `json:"current_pacing_ratio"`
	ConfiguredPacingRatio float64 `json:"configured_pacing_ratio"`
	AnswerRatePct         float64 `json:"answer_rate_pct"`
	AbandonRatePct        float64 `json:"abandon_rate_pct"`
	TargetAbandonRate     float64 `json:"target_abandon_rate"`
	Throttled             bool    `json:"throttled"`
	InCallWindow          bool    `json:"in_call_window"`
	LeadsPending          int     `json:"leads_pending"`
	LeadsCompleted        int     `json:"leads_completed"`
}

type activeDial struct {
	CallID      string
	TenantID    uint64
	CampaignID  uint64
	LeadID      uint64
	QueueID     uint64
	Phone       string
	MaxAttempts int
	StartedAt   time.Time
	Answered    bool
	EnqueuedACD bool
	AMDResult   string
	OutcomeIdx  int
}

type outcomeSample struct {
	CallID    string
	Answered  bool
	Abandoned bool
	At        time.Time
}

type campaignWindow struct {
	samples []outcomeSample
}

func (w *campaignWindow) prune(now time.Time) {
	cutoff := now.Add(-slidingWindowTTL)
	keep := w.samples[:0]
	for _, s := range w.samples {
		if !s.At.Before(cutoff) {
			keep = append(keep, s)
		}
	}
	if len(keep) > slidingWindowMaxSamples {
		keep = keep[len(keep)-slidingWindowMaxSamples:]
	}
	w.samples = keep
}

func (w *campaignWindow) record(callID string, answered bool, now time.Time) {
	w.prune(now)
	for i := range w.samples {
		if w.samples[i].CallID == callID {
			if answered {
				w.samples[i].Answered = true
			}
			return
		}
	}
	w.samples = append(w.samples, outcomeSample{
		CallID:   callID,
		Answered: answered,
		At:       now,
	})
	if len(w.samples) > slidingWindowMaxSamples {
		w.samples = w.samples[len(w.samples)-slidingWindowMaxSamples:]
	}
}

func (w *campaignWindow) markAbandoned(callID string, now time.Time) {
	w.prune(now)
	for i := range w.samples {
		if w.samples[i].CallID == callID {
			w.samples[i].Answered = true
			w.samples[i].Abandoned = true
			return
		}
	}
	w.samples = append(w.samples, outcomeSample{
		CallID:    callID,
		Answered:  true,
		Abandoned: true,
		At:        now,
	})
}

func (w *campaignWindow) rates(now time.Time) (answerRatePct float64, abandonRatePct float64, count int) {
	w.prune(now)
	count = len(w.samples)
	if count == 0 {
		return 0, 0, 0
	}
	var answered, abandoned int
	for _, s := range w.samples {
		if s.Answered {
			answered++
		}
		if s.Abandoned {
			abandoned++
		}
	}
	answerRatePct = store.Round2(float64(answered) * 100.0 / float64(count))
	if answered > 0 {
		abandonRatePct = store.Round2(float64(abandoned) * 100.0 / float64(answered))
	}
	return answerRatePct, abandonRatePct, count
}

// Worker runs the leader-elected progressive/predictive outbound dialing loop,
// integrates with cc_risk + Caller-ID pool + ACD queue routing, and exposes live stats & metrics.
type Worker struct {
	store        *store.Store
	acd          *acd.Engine
	state        acd.StateBackend
	fs           FSClient
	hub          *hub.Hub
	instanceID   string
	tickInterval time.Duration
	leaderTTL    time.Duration
	nowFn        func() time.Time

	mu          sync.RWMutex
	activeDials map[string]*activeDial
	windows     map[uint64]*campaignWindow
	callToCamp  map[string]uint64 // retains callID -> campaignID briefly after answer for ACD abandon correlation

	originatesTotal      atomic.Uint64
	originateErrorsTotal atomic.Uint64
	throttledGauge       atomic.Int64
}

// NewWorker constructs a predictive/progressive outbound dialer worker.
func NewWorker(cfg WorkerConfig) *Worker {
	st := cfg.State
	if st == nil && cfg.ACD != nil {
		st = cfg.ACD.State()
	}
	if st == nil {
		st = acd.NewMemoryStateBackend()
	}
	inst := strings.TrimSpace(cfg.InstanceID)
	if inst == "" {
		inst = "cc-dialer-" + uuid.NewString()[:8]
	}
	tick := cfg.TickInterval
	if tick <= 0 {
		tick = defaultDialerInterval
	}
	ttl := cfg.LeaderTTL
	if ttl <= 0 {
		ttl = defaultDialerLeaderTTL
	}
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	w := &Worker{
		store:        cfg.Store,
		acd:          cfg.ACD,
		state:        st,
		fs:           cfg.FS,
		hub:          cfg.Hub,
		instanceID:   inst,
		tickInterval: tick,
		leaderTTL:    ttl,
		nowFn:        nowFn,
		activeDials:  make(map[string]*activeDial),
		windows:      make(map[uint64]*campaignWindow),
		callToCamp:   make(map[string]uint64),
	}
	if cfg.ACD != nil {
		cfg.ACD.SetOnCallAbandoned(w.OnACDCallAbandoned)
	}
	return w
}

// Start runs the leader-elected dialer loop until ctx is canceled.
func (w *Worker) Start(ctx context.Context) {
	if w == nil {
		return
	}
	ticker := time.NewTicker(w.tickInterval)
	defer ticker.Stop()
	defer func() {
		relCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = w.state.ReleaseLeader(relCtx, dialerLeaderKey, w.instanceID)
	}()

	for {
		w.RunTick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// RunTick performs one leader-elected dialer evaluation across all active campaigns.
func (w *Worker) RunTick(ctx context.Context) {
	if w == nil || w.store == nil || ctx.Err() != nil {
		return
	}
	leader, err := w.state.TryAcquireLeader(ctx, dialerLeaderKey, w.instanceID, w.leaderTTL)
	if err != nil || !leader {
		return
	}
	camps, err := w.store.ListRunningDialerCampaigns(ctx)
	if err != nil {
		return
	}

	now := w.nowFn()
	nowLocal := now.In(store.AsiaShanghai())
	var throttledCount int64

	for _, camp := range camps {
		mode, ok := NormalizeDialMode(camp.DialMode)
		if !ok || mode == "preview" {
			continue
		}

		inWindow := InCallWindow(nowLocal, camp.CallWindowStart, camp.CallWindowEnd)
		idleAgents := w.countIdleAgents(ctx, camp.TenantID, camp.ACDQueueID)
		activeCount := w.countActiveDials(camp.ID)
		asrPct, abandonPct, samples := w.windowRates(camp.ID, now)

		pacing := CalculatePacing(PacingInput{
			DialMode:              mode,
			IdleAgents:            idleAgents,
			ActiveDials:           activeCount,
			MaxConcurrency:        camp.MaxConcurrency,
			ConfiguredPacingRatio: camp.PacingRatio,
			TargetAbandonRate:     camp.TargetAbandonRate,
			AnswerRatePct:         asrPct,
			AbandonRatePct:        abandonPct,
			SampleCount:           samples,
		})
		if pacing.Throttled {
			throttledCount++
		}

		originated := 0
		if inWindow && pacing.CallsToOriginate > 0 && w.fs != nil && w.fs.Enabled() {
			originated = w.originateBatch(ctx, camp, pacing.CallsToOriginate, now)
		}

		if originated > 0 || pacing.Throttled {
			if stats, serr := w.buildCampaignStats(ctx, camp, now); serr == nil && stats != nil {
				w.broadcastPacingUpdated(camp.TenantID, *stats, now)
			}
		}
	}

	w.throttledGauge.Store(throttledCount)
}

func (w *Worker) originateBatch(ctx context.Context, camp store.CCCampaign, count int, now time.Time) int {
	originated := 0
	// Load caller-ID pool once per batch; if configured, enforce pool limits/cooldowns.
	pool, err := w.store.ListCallerIDsWorker(ctx, camp.TenantID)
	hasPool := err == nil && len(pool) > 0

	for i := 0; i < count; i++ {
		if ctx.Err() != nil {
			break
		}
		var callerIDNumber, gatewayName string
		var pickedCID *store.CCCallerIDPool
		if hasPool {
			pickedCID = SelectCallerID(pool, now)
			if pickedCID == nil {
				// All configured caller IDs are cooling down or hit daily_limit.
				break
			}
			callerIDNumber = pickedCID.Number
			gatewayName = pickedCID.GatewayName
		} else {
			callerIDNumber = strings.TrimSpace(camp.CallerExt)
		}

		lead, err := w.store.ClaimNextDialerLead(ctx, camp.TenantID, camp.ID, camp.MaxAttemptsPerLead, camp.RetryIntervalMin, now)
		if err != nil {
			if errors.Is(err, store.ErrNoPendingLeads) {
				break
			}
			log.Printf("dialer claim lead camp=%d: %v", camp.ID, err)
			break
		}

		// Enforce existing cc_risk policy, blacklist, and frequency caps BEFORE dialing.
		if allowed, reasonCode := w.checkOutboundRisk(ctx, camp.TenantID, callerIDNumber, lead.Phone, now); !allowed {
			_, _ = w.store.CompleteOrRetryDialerLead(ctx, camp.TenantID, camp.ID, lead.ID, "skipped", "risk_"+reasonCode, "", camp.MaxAttemptsPerLead, now)
			continue
		}

		callID := uuid.NewString()
		tracker := &activeDial{
			CallID:      callID,
			TenantID:    camp.TenantID,
			CampaignID:  camp.ID,
			LeadID:      lead.ID,
			QueueID:     camp.ACDQueueID,
			Phone:       lead.Phone,
			MaxAttempts: camp.MaxAttemptsPerLead,
			StartedAt:   now,
		}
		w.registerActiveDial(tracker)

		resp, err := w.fs.DialerOriginate(ctx, fsclient.DialerOriginateRequest{
			CallID:         callID,
			Number:         lead.Phone,
			Gateway:        gatewayName,
			CallerID:       callerIDNumber,
			CampaignID:     camp.ID,
			LeadID:         lead.ID,
			TenantID:       camp.TenantID,
			QueueID:        camp.ACDQueueID,
			RingTimeoutSec: defaultDialRingTimeout,
			EnableAMD:      camp.EnableAMD,
			ParkOnAnswer:   camp.ACDQueueID > 0,
		})
		if err != nil {
			w.unregisterActiveDial(callID)
			w.originateErrorsTotal.Add(1)
			log.Printf("dialer originate camp=%d lead=%d phone=%s: %v", camp.ID, lead.ID, lead.Phone, err)
			_, _ = w.store.CompleteOrRetryDialerLead(ctx, camp.TenantID, camp.ID, lead.ID, "failed", "originate_error", "", camp.MaxAttemptsPerLead, now)
			continue
		}

		// If control-api returned a different call_id, re-index tracker under it.
		if returnedID, ok := resp["call_id"].(string); ok && strings.TrimSpace(returnedID) != "" && strings.TrimSpace(returnedID) != callID {
			newID := strings.TrimSpace(returnedID)
			w.unregisterActiveDial(callID)
			tracker.CallID = newID
			callID = newID
			w.registerActiveDial(tracker)
		}

		_ = w.store.UpdateDialerLeadCallID(ctx, camp.TenantID, lead.ID, callID)
		if pickedCID != nil {
			if updatedCID, cerr := w.store.ConsumeCallerID(ctx, camp.TenantID, pickedCID.ID, now); cerr == nil && updatedCID != nil {
				for idx := range pool {
					if pool[idx].ID == updatedCID.ID {
						pool[idx] = *updatedCID
						break
					}
				}
			}
		}
		w.originatesTotal.Add(1)
		originated++
	}
	return originated
}

func (w *Worker) checkOutboundRisk(ctx context.Context, tenantID uint64, fromExt, callee string, now time.Time) (bool, string) {
	policy, err := w.store.GetOrCreatePolicy(ctx, tenantID)
	if err != nil {
		return false, "policy_error"
	}
	lists, err := w.store.ListRiskLists(ctx, tenantID)
	if err != nil {
		return false, "list_error"
	}
	counts, err := w.store.CountOutboundAttempts(ctx, tenantID, fromExt, callee, now)
	if err != nil {
		return false, "count_error"
	}
	var ratePerMin int64
	if rate, rerr := w.store.MatchRate(ctx, tenantID, callee); rerr == nil && rate != nil {
		ratePerMin = rate.RatePerMin
	}
	decision := store.EvaluateOutbound(now, store.AsiaShanghai(), store.OutboundRiskInput{
		Callee:     callee,
		FromExt:    fromExt,
		RatePerMin: ratePerMin,
		Policy:     *policy,
		Lists:      lists,
		Counts:     counts,
	})
	if !decision.Allow {
		return false, decision.Code
	}
	_ = w.store.RecordRiskAttempt(ctx, tenantID, fromExt, callee, now)
	return true, ""
}

// OnCallEvent correlates FreeSWITCH webhook/CDR/AMD events (call.answered, call.hangup, call.amd)
// back to predictive/progressive dialer campaigns, routing live human answers into ACD and
// updating lead outcomes + sliding-window ASR/abandon telemetry.
func (w *Worker) OnCallEvent(ctx context.Context, event string, tenantID uint64, callID string, payload map[string]any) {
	if w == nil || strings.TrimSpace(callID) == "" {
		return
	}
	callID = strings.TrimSpace(callID)
	now := w.nowFn()

	tracker := w.resolveTracker(ctx, tenantID, callID, payload)
	if tracker == nil {
		return
	}

	switch event {
	case "call.amd":
		amdRes := strings.ToLower(strings.TrimSpace(strFromPayload(payload, "amd_result")))
		if amdRes == "" {
			amdRes = strings.ToLower(strings.TrimSpace(strFromPayload(payload, "result")))
		}
		w.mu.Lock()
		tracker.AMDResult = amdRes
		w.mu.Unlock()
		if isMachineAMD(amdRes) {
			w.recordWindowSample(tracker.CampaignID, callID, false, now)
			if w.store != nil && tracker.LeadID > 0 {
				_, _ = w.store.CompleteOrRetryDialerLead(ctx, tracker.TenantID, tracker.CampaignID, tracker.LeadID, "no_answer", "amd_"+amdRes, callID, tracker.MaxAttempts, now)
			}
			w.unregisterActiveDial(callID)
		}

	case "call.answered":
		w.mu.Lock()
		alreadyAnswered := tracker.Answered
		isMachine := isMachineAMD(tracker.AMDResult)
		tracker.Answered = true
		shouldEnqueue := !tracker.EnqueuedACD && !isMachine && tracker.QueueID > 0
		if shouldEnqueue {
			tracker.EnqueuedACD = true
		}
		w.callToCamp[callID] = tracker.CampaignID
		w.mu.Unlock()

		if !alreadyAnswered && !isMachine {
			w.recordWindowSample(tracker.CampaignID, callID, true, now)
			if w.store != nil && tracker.LeadID > 0 {
				_, _ = w.store.CompleteOrRetryDialerLead(ctx, tracker.TenantID, tracker.CampaignID, tracker.LeadID, "connected", "answered", callID, tracker.MaxAttempts, now)
			}
		}

		// Route live human answer into the campaign's bound ACD queue for immediate agent bridge.
		if shouldEnqueue && w.acd != nil {
			if _, err := w.acd.Enqueue(ctx, acd.EnqueueInput{
				TenantID:     tracker.TenantID,
				CallID:       callID,
				QueueID:      tracker.QueueID,
				CallerNumber: tracker.Phone,
				Priority:     50, // answered outbound customers get elevated priority to minimize abandon
			}); err != nil {
				log.Printf("dialer enqueue answered call=%s queue=%d: %v", callID, tracker.QueueID, err)
			}
		}

	case "call.hangup":
		w.mu.Lock()
		answered := tracker.Answered
		isMachine := isMachineAMD(tracker.AMDResult)
		delete(w.activeDials, callID)
		w.mu.Unlock()

		if !answered && !isMachine {
			w.recordWindowSample(tracker.CampaignID, callID, false, now)
			if w.store != nil && tracker.LeadID > 0 {
				cause := strings.ToUpper(strings.TrimSpace(strFromPayload(payload, "cause")))
				outcome := mapHangupCauseToLeadStatus(cause)
				_, _ = w.store.CompleteOrRetryDialerLead(ctx, tracker.TenantID, tracker.CampaignID, tracker.LeadID, outcome, cause, callID, tracker.MaxAttempts, now)
			}
		}
	}

	if w.store != nil {
		if camp, err := w.store.GetCampaignWorker(ctx, tracker.TenantID, tracker.CampaignID); err == nil && camp != nil {
			if stats, serr := w.buildCampaignStats(ctx, *camp, now); serr == nil && stats != nil {
				w.broadcastPacingUpdated(camp.TenantID, *stats, now)
			}
		}
	}
}

// OnACDCallAbandoned is invoked by acd.Engine when a queued call hangs up before an agent bridges.
// If the call originated from a predictive campaign, it increments the campaign's sliding-window
// abandon rate so auto-throttling activates immediately upon hitting target_abandon_rate.
func (w *Worker) OnACDCallAbandoned(ctx context.Context, tenantID uint64, callID string) {
	if w == nil || callID == "" {
		return
	}
	w.mu.Lock()
	campID := w.callToCamp[callID]
	if campID == 0 {
		if d, ok := w.activeDials[callID]; ok {
			campID = d.CampaignID
		}
	}
	delete(w.callToCamp, callID)
	delete(w.activeDials, callID)
	w.mu.Unlock()
	if campID == 0 {
		return
	}
	now := w.nowFn()
	w.markWindowAbandoned(campID, callID, now)

	if w.store != nil {
		if camp, err := w.store.GetCampaignWorker(ctx, tenantID, campID); err == nil && camp != nil {
			if stats, serr := w.buildCampaignStats(ctx, *camp, now); serr == nil && stats != nil {
				w.broadcastPacingUpdated(camp.TenantID, *stats, now)
			}
		}
	}
}

// CampaignStats returns live dialer pacing telemetry for one campaign within tenantID.
func (w *Worker) CampaignStats(ctx context.Context, tenantID, campaignID uint64) (*DialerPacingStats, error) {
	if w == nil || w.store == nil {
		return nil, errors.New("dialer worker not initialized")
	}
	camp, err := w.store.GetCampaign(ctx, tenantID, campaignID)
	if err != nil {
		return nil, err
	}
	return w.buildCampaignStats(ctx, *camp, w.nowFn())
}

// ListActiveCampaignStats returns live dialer pacing stats for all active campaigns in tenantID.
func (w *Worker) ListActiveCampaignStats(ctx context.Context, tenantID uint64) ([]DialerPacingStats, error) {
	if w == nil || w.store == nil {
		return []DialerPacingStats{}, nil
	}
	camps, err := w.store.ListTenantActiveDialerCampaigns(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	now := w.nowFn()
	out := make([]DialerPacingStats, 0, len(camps))
	for _, camp := range camps {
		if st, serr := w.buildCampaignStats(ctx, camp, now); serr == nil && st != nil {
			out = append(out, *st)
		}
	}
	return out, nil
}

// WriteMetrics renders Prometheus exposition metrics for the predictive/progressive dialer.
func (w *Worker) WriteMetrics(b *strings.Builder) {
	if w == nil || b == nil {
		return
	}
	fmt.Fprintf(b, "# HELP cc_dialer_originates_total Total outbound dialer calls originated.\n# TYPE cc_dialer_originates_total counter\ncc_dialer_originates_total %d\n", w.originatesTotal.Load())
	fmt.Fprintf(b, "# HELP cc_dialer_originate_errors_total Total outbound dialer originate errors.\n# TYPE cc_dialer_originate_errors_total counter\ncc_dialer_originate_errors_total %d\n", w.originateErrorsTotal.Load())
	fmt.Fprintf(b, "# HELP cc_dialer_throttled Active predictive dialer campaigns currently throttled to 1.0x due to abandon rate redline.\n# TYPE cc_dialer_throttled gauge\ncc_dialer_throttled %d\n", w.throttledGauge.Load())
}

func (w *Worker) buildCampaignStats(ctx context.Context, camp store.CCCampaign, now time.Time) (*DialerPacingStats, error) {
	mode, ok := NormalizeDialMode(camp.DialMode)
	if !ok {
		mode = "preview"
	}
	inWindow := InCallWindow(now.In(store.AsiaShanghai()), camp.CallWindowStart, camp.CallWindowEnd)
	idleAgents := w.countIdleAgents(ctx, camp.TenantID, camp.ACDQueueID)
	activeCount := w.countActiveDials(camp.ID)
	asrPct, abandonPct, samples := w.windowRates(camp.ID, now)
	pacing := CalculatePacing(PacingInput{
		DialMode:              mode,
		IdleAgents:            idleAgents,
		ActiveDials:           activeCount,
		MaxConcurrency:        camp.MaxConcurrency,
		ConfiguredPacingRatio: camp.PacingRatio,
		TargetAbandonRate:     camp.TargetAbandonRate,
		AnswerRatePct:         asrPct,
		AbandonRatePct:        abandonPct,
		SampleCount:           samples,
	})
	pending, completed, _ := w.store.CampaignLeadProgress(ctx, camp.TenantID, camp.ID)
	return &DialerPacingStats{
		CampaignID:            camp.ID,
		Name:                  camp.Name,
		DialMode:              mode,
		Running:               camp.DialerRunning && camp.Status == "running",
		ACDQueueID:            camp.ACDQueueID,
		IdleAgents:            idleAgents,
		ActiveDials:           activeCount,
		CurrentPacingRatio:    pacing.EffectivePacingRatio,
		ConfiguredPacingRatio: camp.PacingRatio,
		AnswerRatePct:         asrPct,
		AbandonRatePct:        abandonPct,
		TargetAbandonRate:     camp.TargetAbandonRate,
		Throttled:             pacing.Throttled,
		InCallWindow:          inWindow,
		LeadsPending:          pending,
		LeadsCompleted:        completed,
	}, nil
}

func (w *Worker) broadcastPacingUpdated(tenantID uint64, stats DialerPacingStats, now time.Time) {
	if w.hub == nil || tenantID == 0 {
		return
	}
	w.hub.BroadcastTenant(tenantID, hub.Event{
		Type: "dialer.pacing.updated",
		Payload: map[string]any{
			"campaign_id":             stats.CampaignID,
			"name":                    stats.Name,
			"dial_mode":               stats.DialMode,
			"running":                 stats.Running,
			"acd_queue_id":            stats.ACDQueueID,
			"idle_agents":             stats.IdleAgents,
			"active_dials":            stats.ActiveDials,
			"current_pacing_ratio":    stats.CurrentPacingRatio,
			"configured_pacing_ratio": stats.ConfiguredPacingRatio,
			"answer_rate_pct":         stats.AnswerRatePct,
			"abandon_rate_pct":        stats.AbandonRatePct,
			"target_abandon_rate":     stats.TargetAbandonRate,
			"throttled":               stats.Throttled,
			"in_call_window":          stats.InCallWindow,
			"leads_pending":           stats.LeadsPending,
			"leads_completed":         stats.LeadsCompleted,
		},
		TS: now.UnixMilli(),
	})
}

func (w *Worker) countIdleAgents(ctx context.Context, tenantID, queueID uint64) int {
	if w.acd == nil {
		return 0
	}
	n, err := w.acd.CountReadyAgents(ctx, tenantID, queueID)
	if err != nil {
		return 0
	}
	return n
}

func (w *Worker) countActiveDials(campaignID uint64) int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	n := 0
	for _, d := range w.activeDials {
		if d.CampaignID == campaignID && !d.Answered {
			n++
		}
	}
	return n
}

func (w *Worker) registerActiveDial(d *activeDial) {
	w.mu.Lock()
	w.activeDials[d.CallID] = d
	w.callToCamp[d.CallID] = d.CampaignID
	w.mu.Unlock()
}

func (w *Worker) unregisterActiveDial(callID string) {
	w.mu.Lock()
	delete(w.activeDials, callID)
	w.mu.Unlock()
}

func (w *Worker) resolveTracker(ctx context.Context, tenantID uint64, callID string, payload map[string]any) *activeDial {
	w.mu.RLock()
	existing := w.activeDials[callID]
	w.mu.RUnlock()
	if existing != nil {
		return existing
	}

	campID := uintFromPayload(payload, "campaign_id")
	leadID := uintFromPayload(payload, "lead_id")
	queueID := uintFromPayload(payload, "acd_queue_id")
	if queueID == 0 {
		queueID = uintFromPayload(payload, "queue_id")
	}
	if campID == 0 {
		return nil
	}
	maxAttempts := 3
	if w.store != nil && tenantID > 0 {
		if camp, err := w.store.GetCampaignWorker(ctx, tenantID, campID); err == nil && camp != nil {
			if queueID == 0 {
				queueID = camp.ACDQueueID
			}
			if camp.MaxAttemptsPerLead > 0 {
				maxAttempts = camp.MaxAttemptsPerLead
			}
		}
	}
	phone := strFromPayload(payload, "callee")
	if phone == "" {
		phone = strFromPayload(payload, "caller")
	}
	t := &activeDial{
		CallID:      callID,
		TenantID:    store.EnsureTenant(tenantID),
		CampaignID:  campID,
		LeadID:      leadID,
		QueueID:     queueID,
		Phone:       phone,
		MaxAttempts: maxAttempts,
		StartedAt:   w.nowFn(),
	}
	w.registerActiveDial(t)
	return t
}

func (w *Worker) recordWindowSample(campaignID uint64, callID string, answered bool, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	win := w.windows[campaignID]
	if win == nil {
		win = &campaignWindow{}
		w.windows[campaignID] = win
	}
	win.record(callID, answered, now)
}

func (w *Worker) markWindowAbandoned(campaignID uint64, callID string, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	win := w.windows[campaignID]
	if win == nil {
		win = &campaignWindow{}
		w.windows[campaignID] = win
	}
	win.markAbandoned(callID, now)
}

func (w *Worker) windowRates(campaignID uint64, now time.Time) (float64, float64, int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	win := w.windows[campaignID]
	if win == nil {
		return 0, 0, 0
	}
	return win.rates(now)
}

func isMachineAMD(result string) bool {
	switch strings.ToLower(strings.TrimSpace(result)) {
	case "machine", "voicemail", "fax", "ivr":
		return true
	default:
		return false
	}
}

func mapHangupCauseToLeadStatus(cause string) string {
	switch cause {
	case "USER_BUSY", "CALL_REJECTED":
		return "busy"
	case "NO_ANSWER", "NO_USER_RESPONSE", "ORIGINATOR_CANCEL", "ALLOTTED_TIMEOUT":
		return "no_answer"
	default:
		return "failed"
	}
}

func strFromPayload(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func uintFromPayload(m map[string]any, key string) uint64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case uint64:
		return v
	case int:
		if v > 0 {
			return uint64(v)
		}
	case int64:
		if v > 0 {
			return uint64(v)
		}
	case float64:
		if v > 0 {
			return uint64(v)
		}
	case string:
		if n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64); err == nil {
			return n
		}
	}
	return 0
}
