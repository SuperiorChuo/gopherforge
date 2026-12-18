package acd

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type stubFSClient struct {
	mu       sync.Mutex
	enabled  bool
	parked   []string
	bridged  []string
	hangups  []string
	failNext bool
}

func (s *stubFSClient) Enabled() bool { return s.enabled }

func (s *stubFSClient) ParkCallWithMOH(_ context.Context, callUUID string, _ fsclient.ParkMOHRequest) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.parked = append(s.parked, callUUID)
	return map[string]any{"call_id": callUUID, "parked": true}, nil
}

func (s *stubFSClient) BroadcastCall(_ context.Context, callUUID string, _ fsclient.BroadcastRequest) (map[string]any, error) {
	return map[string]any{"call_id": callUUID}, nil
}

func (s *stubFSClient) BridgeAgent(_ context.Context, callUUID string, req fsclient.BridgeAgentRequest) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failNext {
		s.failNext = false
		return nil, context.DeadlineExceeded
	}
	s.bridged = append(s.bridged, callUUID+"->"+req.AgentExt)
	return map[string]any{"caller_uuid": callUUID, "agent_ext": req.AgentExt}, nil
}

func (s *stubFSClient) Hangup(_ context.Context, callUUID string) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hangups = append(s.hangups, callUUID)
	return map[string]any{"call_id": callUUID}, nil
}

func openACDTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&store.Call{}, &store.Agent{},
		&store.CCACDQueue{}, &store.CCACDSkill{}, &store.CCACDAgentSkill{},
		&store.CCACDAgentCapacity{}, &store.CCACDQueueEvent{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store.NewWithDB(db)
}

func TestStateBackends_MemoryAndMiniredis(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	backends := map[string]StateBackend{
		"memory": NewMemoryStateBackend(),
		"redis":  NewRedisStateBackend(rdb),
	}

	for name, b := range backends {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

			// Priority + VIP + FIFO ordering
			pos1, err := b.EnqueueCall(ctx, WaitingCall{CallID: "c-normal-1", TenantID: 1, QueueID: 10, Priority: 1, EnteredAt: t0})
			if err != nil || pos1 != 1 {
				t.Fatalf("enqueue c-normal-1: pos=%d err=%v", pos1, err)
			}
			pos2, err := b.EnqueueCall(ctx, WaitingCall{CallID: "c-normal-2", TenantID: 1, QueueID: 10, Priority: 1, EnteredAt: t0.Add(time.Second)})
			if err != nil || pos2 != 2 {
				t.Fatalf("enqueue c-normal-2: pos=%d err=%v", pos2, err)
			}
			posVIP, err := b.EnqueueCall(ctx, WaitingCall{CallID: "c-vip", TenantID: 1, QueueID: 10, Priority: 1, VIP: true, EnteredAt: t0.Add(2 * time.Second)})
			if err != nil || posVIP != 1 {
				t.Fatalf("enqueue c-vip: pos=%d err=%v (want 1)", posVIP, err)
			}

			peek, err := b.PeekCalls(ctx, 1, 10, 10)
			if err != nil || len(peek) != 3 {
				t.Fatalf("peek=%d err=%v", len(peek), err)
			}
			if peek[0].CallID != "c-vip" || peek[1].CallID != "c-normal-1" || peek[2].CallID != "c-normal-2" {
				t.Fatalf("unexpected order: %+v", peek)
			}

			// FindWaitingCall & atomic ClaimCall (second claim returns false)
			found, ok, err := b.FindWaitingCall(ctx, "c-vip")
			if err != nil || !ok || found.QueueID != 10 {
				t.Fatalf("FindWaitingCall = (%+v, %v, %v)", found, ok, err)
			}
			claimed, ok, err := b.ClaimCall(ctx, 1, 10, "c-vip")
			if err != nil || !ok || claimed.CallID != "c-vip" {
				t.Fatalf("ClaimCall #1 = (%+v, %v, %v)", claimed, ok, err)
			}
			if _, ok2, err2 := b.ClaimCall(ctx, 1, 10, "c-vip"); err2 != nil || ok2 {
				t.Fatalf("ClaimCall #2 must return false, got (%v, %v)", ok2, err2)
			}

			// Agent presence hash
			p := AgentPresence{TenantID: 1, UserID: 7, Extension: "1001", State: "ready", MaxVoiceSlots: 1, MaxIMSlots: 3, VoiceBlocksIM: true, StateChangedAt: t0}
			if err := b.SetAgentPresence(ctx, p); err != nil {
				t.Fatalf("SetAgentPresence: %v", err)
			}
			gotP, ok, err := b.GetAgentPresence(ctx, 1, 7)
			if err != nil || !ok || gotP.Extension != "1001" {
				t.Fatalf("GetAgentPresence = (%+v, %v, %v)", gotP, ok, err)
			}
			listP, err := b.ListAgentPresence(ctx, 1)
			if err != nil || len(listP) != 1 {
				t.Fatalf("ListAgentPresence = (%d, %v)", len(listP), err)
			}

			// Round-robin counter
			rr0, err := b.NextRoundRobin(ctx, 1, 10)
			rr1, err2 := b.NextRoundRobin(ctx, 1, 10)
			if err != nil || err2 != nil || rr0 != 0 || rr1 != 1 {
				t.Fatalf("NextRoundRobin = (%d,%v) (%d,%v)", rr0, err, rr1, err2)
			}

			// Leader election exclusivity, renewal, and release
			okA, err := b.TryAcquireLeader(ctx, "test-lock", "inst-A", 2*time.Second)
			if err != nil || !okA {
				t.Fatalf("inst-A acquire = (%v, %v)", okA, err)
			}
			okB, err := b.TryAcquireLeader(ctx, "test-lock", "inst-B", 2*time.Second)
			if err != nil || okB {
				t.Fatalf("inst-B must not steal active lease, got (%v, %v)", okB, err)
			}
			// Owner can renew
			okARenew, err := b.TryAcquireLeader(ctx, "test-lock", "inst-A", 2*time.Second)
			if err != nil || !okARenew {
				t.Fatalf("inst-A renew = (%v, %v)", okARenew, err)
			}
			// Non-owner release does nothing
			_ = b.ReleaseLeader(ctx, "test-lock", "inst-B")
			if okB2, _ := b.TryAcquireLeader(ctx, "test-lock", "inst-B", 2*time.Second); okB2 {
				t.Fatal("inst-B release must not clear inst-A lease")
			}
			// Owner release frees lease for inst-B
			if err := b.ReleaseLeader(ctx, "test-lock", "inst-A"); err != nil {
				t.Fatalf("ReleaseLeader: %v", err)
			}
			if okB3, err := b.TryAcquireLeader(ctx, "test-lock", "inst-B", 2*time.Second); err != nil || !okB3 {
				t.Fatalf("inst-B acquire after release = (%v, %v)", okB3, err)
			}
		})
	}
}

func TestRouterStrategiesAndOmnichannelGate(t *testing.T) {
	now := time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC)
	tOld := now.Add(-10 * time.Minute)
	tMid := now.Add(-5 * time.Minute)
	tRecent := now.Add(-1 * time.Minute)

	// Omnichannel capacity gate tests
	if !CanAcceptVoice(store.CCACDAgentCapacity{State: "ready", MaxVoiceSlots: 1, ActiveVoiceSlots: 0, VoiceBlocksIM: true, ActiveIMSlots: 0}) {
		t.Fatal("idle ready agent must accept voice")
	}
	if CanAcceptVoice(store.CCACDAgentCapacity{State: "ready", MaxVoiceSlots: 1, ActiveVoiceSlots: 0, VoiceBlocksIM: true, ActiveIMSlots: 1}) {
		t.Fatal("voice_blocks_im=true with active IM slot must block voice")
	}
	if !CanAcceptVoice(store.CCACDAgentCapacity{State: "ready", MaxVoiceSlots: 1, ActiveVoiceSlots: 0, VoiceBlocksIM: false, ActiveIMSlots: 2}) {
		t.Fatal("voice_blocks_im=false with active IM slot must allow voice")
	}
	if CanAcceptVoice(store.CCACDAgentCapacity{State: "wrap_up", MaxVoiceSlots: 1, ActiveVoiceSlots: 0}) {
		t.Fatal("wrap_up agent must not accept voice")
	}

	candidates := []AgentCandidate{
		{
			Capacity: store.CCACDAgentCapacity{UserID: 1, Extension: "1001", State: "ready", MaxVoiceSlots: 1, StateChangedAt: tRecent, VoiceBlocksIM: true},
			Skills:   []SkillEntry{{SkillID: 100, Proficiency: 9, Priority: 1, QueueID: 1}},
		},
		{
			Capacity: store.CCACDAgentCapacity{UserID: 2, Extension: "1002", State: "ready", MaxVoiceSlots: 1, StateChangedAt: tOld, VoiceBlocksIM: true},
			Skills:   []SkillEntry{{SkillID: 100, Proficiency: 4, Priority: 5, QueueID: 1}},
		},
		{
			Capacity: store.CCACDAgentCapacity{UserID: 3, Extension: "1003", State: "ready", MaxVoiceSlots: 1, StateChangedAt: tMid, ActiveIMSlots: 1, VoiceBlocksIM: true},
			Skills:   []SkillEntry{{SkillID: 100, Proficiency: 10, Priority: 1, QueueID: 1}}, // blocked by IM!
		},
		{
			Capacity: store.CCACDAgentCapacity{UserID: 4, Extension: "1004", State: "ready", MaxVoiceSlots: 1, StateChangedAt: tMid, VoiceBlocksIM: true},
			Skills:   []SkillEntry{{SkillID: 200, Proficiency: 10, Priority: 1, QueueID: 1}}, // lacks skill 100
		},
	}

	// 1. Longest idle picks agent 2 (tOld)
	picked, reason := SelectAgent(RouteInput{
		Queue:      store.CCACDQueue{ID: 1, Strategy: "longest_idle"},
		Call:       WaitingCall{RequiredSkillIDs: []uint64{100}},
		Candidates: candidates,
		Now:        now,
	})
	if picked == nil || picked.Capacity.UserID != 2 || reason != "longest_idle" {
		t.Fatalf("longest_idle picked = (%+v, %q), want user 2", picked, reason)
	}

	// 2. Skill weighted picks agent 1 (proficiency 9 > 4; agent 3 blocked by IM; agent 4 lacks skill 100)
	picked, reason = SelectAgent(RouteInput{
		Queue:      store.CCACDQueue{ID: 1, Strategy: "skill_weighted"},
		Call:       WaitingCall{RequiredSkillIDs: []uint64{100}},
		Candidates: candidates,
		Now:        now,
	})
	if picked == nil || picked.Capacity.UserID != 1 || reason != "skill_weighted" {
		t.Fatalf("skill_weighted picked = (%+v, %q), want user 1", picked, reason)
	}

	// 3. Sticky agent routing prefers user 1 even under longest_idle
	picked, reason = SelectAgent(RouteInput{
		Queue:             store.CCACDQueue{ID: 1, Strategy: "sticky_first", StickyAgentDays: 7},
		Call:              WaitingCall{RequiredSkillIDs: []uint64{100}},
		Candidates:        candidates,
		StickyAgentUserID: 1,
		Now:               now,
	})
	if picked == nil || picked.Capacity.UserID != 1 || reason != "sticky_first" {
		t.Fatalf("sticky_first picked = (%+v, %q), want user 1", picked, reason)
	}

	// 4. Round robin rotates between eligible users [1, 2]
	p0, _ := SelectAgent(RouteInput{Queue: store.CCACDQueue{ID: 1, Strategy: "round_robin"}, Call: WaitingCall{RequiredSkillIDs: []uint64{100}}, Candidates: candidates, RoundRobinCursor: 0, Now: now})
	p1, _ := SelectAgent(RouteInput{Queue: store.CCACDQueue{ID: 1, Strategy: "round_robin"}, Call: WaitingCall{RequiredSkillIDs: []uint64{100}}, Candidates: candidates, RoundRobinCursor: 1, Now: now})
	if p0 == nil || p1 == nil || p0.Capacity.UserID != 1 || p1.Capacity.UserID != 2 {
		t.Fatalf("round_robin got (%+v, %+v), want users 1 then 2", p0, p1)
	}
}

func TestEngineLifecycleDispatchWrapUpAbandonOverflowAndMetrics(t *testing.T) {
	st := openACDTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	clock := now

	fs := &stubFSClient{enabled: true}
	h := hub.New()
	wsCh, unsub := h.Register(11, 1)
	defer unsub()

	eng := NewEngine(EngineConfig{
		Store: st,
		State: NewMemoryStateBackend(),
		FS:    fs,
		Hub:   h,
		NowFn: func() time.Time { return clock },
	})

	// Seed queue, overflow queue, agent binding & ready capacity
	q := &store.CCACDQueue{
		TenantID: 1, Name: "Support", Code: "support", Strategy: "longest_idle",
		ServiceLevelSec: 20, MaxWaitSec: 60, RingTimeoutSec: 25, WrapUpSec: 15,
		OverflowAction: "queue", Enabled: true,
	}
	if err := st.CreateACDQueue(ctx, q); err != nil {
		t.Fatalf("create queue: %v", err)
	}
	qOverflow := &store.CCACDQueue{
		TenantID: 1, Name: "Backup", Code: "backup", Strategy: "longest_idle",
		ServiceLevelSec: 30, MaxWaitSec: 120, OverflowAction: "hangup", Enabled: true,
	}
	if err := st.CreateACDQueue(ctx, qOverflow); err != nil {
		t.Fatalf("create overflow queue: %v", err)
	}
	if _, err := st.UpdateACDQueue(ctx, 1, q.ID, map[string]any{"overflow_target": "backup"}); err != nil {
		t.Fatalf("update overflow target: %v", err)
	}

	if _, err := st.BindAgent(ctx, &store.Agent{TenantID: 1, UserID: 11, Extension: "1001", DisplayName: "Alice"}); err != nil {
		t.Fatalf("bind agent: %v", err)
	}
	if _, err := st.UpsertACDAgentState(ctx, 1, 11, store.AgentCapacityUpdate{State: "ready"}); err != nil {
		t.Fatalf("set agent ready: %v", err)
	}

	// 1. Enqueue call-1 and dispatch within SL (5s wait)
	res, err := eng.Enqueue(ctx, EnqueueInput{TenantID: 1, CallID: "call-1", QueueID: q.ID, CallerNumber: "13800001111"})
	if err != nil || res.Position != 1 {
		t.Fatalf("Enqueue call-1: res=%+v err=%v", res, err)
	}
	clock = clock.Add(5 * time.Second)
	eng.RunTick(ctx)

	if len(fs.parked) != 1 || len(fs.bridged) != 1 || fs.bridged[0] != "call-1->1001" {
		t.Fatalf("fs calls parked=%v bridged=%v", fs.parked, fs.bridged)
	}
	capAfter, err := st.GetACDAgentCapacity(ctx, 1, 11)
	if err != nil || capAfter.State != "busy" || capAfter.ActiveVoiceSlots != 1 {
		t.Fatalf("agent after dispatch = %+v err=%v", capAfter, err)
	}

	// Verify acd.call.assigned WS event arrived
	seenAssigned := false
	for drained := 0; drained < 10; drained++ {
		select {
		case raw := <-wsCh:
			var ev hub.Event
			_ = json.Unmarshal(raw, &ev)
			if ev.Type == "acd.call.assigned" && ev.CallID == "call-1" && ev.AgentExt == "1001" {
				seenAssigned = true
			}
		default:
		}
	}
	if !seenAssigned {
		t.Fatal("expected acd.call.assigned WS event")
	}

	// 2. While agent is busy, enqueue call-2 (abandons) and call-3 (overflows to backup queue)
	if _, err := eng.Enqueue(ctx, EnqueueInput{TenantID: 1, CallID: "call-2", QueueID: q.ID, CallerNumber: "13800002222"}); err != nil {
		t.Fatalf("Enqueue call-2: %v", err)
	}
	if _, err := eng.Enqueue(ctx, EnqueueInput{TenantID: 1, CallID: "call-3", QueueID: q.ID, CallerNumber: "13800003333"}); err != nil {
		t.Fatalf("Enqueue call-3: %v", err)
	}
	clock = clock.Add(10 * time.Second)
	eng.OnCallHangup(ctx, 1, "call-2", "") // caller abandons while waiting

	// Advance past max_wait_sec (60s) -> call-3 overflows to backup queue
	clock = clock.Add(65 * time.Second)
	eng.RunTick(ctx)
	backupLen, _ := eng.State().QueueLength(ctx, 1, qOverflow.ID)
	if backupLen != 1 {
		t.Fatalf("backup queue len after overflow = %d, want 1", backupLen)
	}

	// 3. Call-1 hangs up -> agent transitions to wrap_up for 15s, then auto-returns to ready!
	eng.OnCallHangup(ctx, 1, "call-1", "1001")
	capWrap, _ := st.GetACDAgentCapacity(ctx, 1, 11)
	if capWrap.State != "wrap_up" || capWrap.ActiveVoiceSlots != 0 {
		t.Fatalf("agent after hangup = %+v, want wrap_up with 0 voice slots", capWrap)
	}

	// Before wrap-up expires: still wrap_up
	clock = clock.Add(10 * time.Second)
	eng.RunTick(ctx)
	capStillWrap, _ := st.GetACDAgentCapacity(ctx, 1, 11)
	if capStillWrap.State != "wrap_up" {
		t.Fatalf("agent should still be wrap_up, got %s", capStillWrap.State)
	}

	// After wrap-up expires (+6s = 16s > 15s): returns to ready (and immediately picks up call-3 waiting in backup!)
	clock = clock.Add(6 * time.Second)
	eng.RunTick(ctx)
	if len(fs.bridged) != 2 || fs.bridged[1] != "call-3->1001" {
		t.Fatalf("expected call-3 dispatched after wrap_up expiry, bridged=%v", fs.bridged)
	}

	// 4. Verify SL% and Abandon% stats on primary queue q:
	// 1 answered within SL (5s <= 20s), 1 abandoned, 1 overflowed -> total_offered = 3
	stats, err := eng.QueueStats(ctx, 1, q.ID)
	if err != nil {
		t.Fatalf("QueueStats: %v", err)
	}
	if stats.TotalOffered != 3 || stats.AnsweredCount != 1 || stats.AbandonedCount != 1 || stats.OverflowCount != 1 {
		t.Fatalf("unexpected stats counts: %+v", stats)
	}
	if stats.ServiceLevelPct != 33.33 || stats.AbandonRatePct != 33.33 || stats.AvgSpeedOfAnswerMS != 5000 {
		t.Fatalf("unexpected stats rates/ASA: %+v", stats)
	}

	// 5. Verify Prometheus exposition output
	var mb strings.Builder
	eng.WriteMetrics(&mb)
	metricsText := mb.String()
	for _, want := range []string{
		"cc_acd_waiting_calls",
		"cc_acd_max_wait_seconds",
		"cc_acd_dispatches_total 2",
		"cc_acd_overflows_total 1",
		"cc_acd_abandoned_total 1",
		"cc_acd_offered_total 4",
	} {
		if !strings.Contains(metricsText, want) {
			t.Fatalf("WriteMetrics missing %q:\n%s", want, metricsText)
		}
	}
}
