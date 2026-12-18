package dialer

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/acd"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type stubDialerFS struct {
	mu      sync.Mutex
	enabled bool
	reqs    []fsclient.DialerOriginateRequest
}

func (s *stubDialerFS) Enabled() bool { return s.enabled }

func (s *stubDialerFS) DialerOriginate(_ context.Context, req fsclient.DialerOriginateRequest) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, req)
	return map[string]any{"call_id": req.CallID, "gateway": req.Gateway, "caller_id": req.CallerID}, nil
}

func openDialerTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&store.Call{}, &store.Agent{}, &store.CCRate{},
		&store.CCRiskPolicy{}, &store.CCRiskListEntry{}, &store.CCRiskAttempt{},
		&store.CCCampaign{}, &store.CCCampaignLead{},
		&store.CCACDQueue{}, &store.CCACDSkill{}, &store.CCACDAgentSkill{},
		&store.CCACDAgentCapacity{}, &store.CCACDQueueEvent{}, &store.CCCallerIDPool{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store.NewWithDB(db)
}

func TestCalculatePacingModesAndAbandonRedlineThrottle(t *testing.T) {
	// 1. Preview mode returns 0 auto-dials
	rPrev := CalculatePacing(PacingInput{DialMode: "preview", IdleAgents: 5, MaxConcurrency: 20, ConfiguredPacingRatio: 2.0})
	if rPrev.CallsToOriginate != 0 || rPrev.DesiredConcurrency != 0 {
		t.Fatalf("preview = %+v, want 0", rPrev)
	}

	// 2. Progressive mode targets 1:1 idle agents
	rProg := CalculatePacing(PacingInput{DialMode: "progressive", IdleAgents: 4, ActiveDials: 1, MaxConcurrency: 10})
	if rProg.DesiredConcurrency != 4 || rProg.CallsToOriginate != 3 || rProg.EffectivePacingRatio != 1.0 || rProg.Throttled {
		t.Fatalf("progressive = %+v", rProg)
	}

	// 3. Predictive mode: ceil(2 / 0.40 * 1.2) = ceil(6.0) = 6, clamped to [2, 10]
	rPred := CalculatePacing(PacingInput{
		DialMode: "predictive", IdleAgents: 2, ActiveDials: 1, MaxConcurrency: 10,
		ConfiguredPacingRatio: 1.2, TargetAbandonRate: 3.0, AnswerRatePct: 40.0, AbandonRatePct: 1.5, SampleCount: 20,
	})
	if rPred.DesiredConcurrency != 6 || rPred.CallsToOriginate != 5 || rPred.Throttled || rPred.EffectivePacingRatio != 3.0 {
		t.Fatalf("predictive normal = %+v, want desired=6 toDial=5 ratio=3.0", rPred)
	}

	// 4. Predictive mode ASR floor (0.15) & max_concurrency clamp
	rFloor := CalculatePacing(PacingInput{
		DialMode: "predictive", IdleAgents: 2, ActiveDials: 0, MaxConcurrency: 15,
		ConfiguredPacingRatio: 1.5, TargetAbandonRate: 3.0, AnswerRatePct: 5.0, SampleCount: 50,
	})
	// ceil(2 / 0.15 * 1.5) = 20 -> clamped to 15
	if rFloor.DesiredConcurrency != 15 || rFloor.CallsToOriginate != 15 {
		t.Fatalf("predictive floor/clamp = %+v, want 15", rFloor)
	}

	// 5. Predictive mode auto-throttle at 3.0% abandon redline -> drops to 1.0x progressive
	rThrot := CalculatePacing(PacingInput{
		DialMode: "predictive", IdleAgents: 3, ActiveDials: 1, MaxConcurrency: 20,
		ConfiguredPacingRatio: 2.0, TargetAbandonRate: 3.0, AnswerRatePct: 40.0, AbandonRatePct: 3.0, SampleCount: 40,
	})
	if !rThrot.Throttled || rThrot.DesiredConcurrency != 3 || rThrot.CallsToOriginate != 2 || rThrot.EffectivePacingRatio != 1.0 {
		t.Fatalf("predictive throttle = %+v, want throttled=true desired=3 toDial=2 ratio=1.0", rThrot)
	}
}

func TestInCallWindow(t *testing.T) {
	loc := store.AsiaShanghai()
	t10 := time.Date(2026, 12, 17, 10, 30, 0, 0, loc)
	t21 := time.Date(2026, 12, 17, 21, 0, 0, 0, loc)
	t23 := time.Date(2026, 12, 17, 23, 0, 0, 0, loc)

	if !InCallWindow(t21, "", "") {
		t.Fatal("empty window must allow 24/7")
	}
	if !InCallWindow(t10, "09:00", "20:00") {
		t.Fatal("10:30 must be inside 09:00..20:00")
	}
	if InCallWindow(t21, "09:00", "20:00") {
		t.Fatal("21:00 must be outside 09:00..20:00")
	}
	if !InCallWindow(t23, "22:00", "06:00") {
		t.Fatal("23:00 must be inside overnight 22:00..06:00")
	}
	if InCallWindow(t10, "22:00", "06:00") {
		t.Fatal("10:30 must be outside overnight 22:00..06:00")
	}
	if InCallWindow(t10, "bad", "20:00") {
		t.Fatal("malformed window must fail closed")
	}
}

func TestSelectCallerIDWeightedLRUDailyLimitCooldownAndDateReset(t *testing.T) {
	loc := store.AsiaShanghai()
	now := time.Date(2026, 12, 17, 14, 0, 0, 0, loc)
	today := now.Format("2006-01-02")
	recent := now.Add(-10 * time.Second)
	old := now.Add(-5 * time.Minute)

	pool := []store.CCCallerIDPool{
		{ID: 1, Number: "0101001", Enabled: true, DailyLimit: 2, UsedToday: 2, UsedDate: today, Weight: 10, CooldownSec: 60},                      // exhausted today
		{ID: 2, Number: "0101002", Enabled: true, DailyLimit: 10, UsedToday: 1, UsedDate: today, Weight: 10, CooldownSec: 60, LastUsedAt: &recent}, // cooling down
		{ID: 3, Number: "0101003", Enabled: false, DailyLimit: 10, UsedToday: 0, UsedDate: today, Weight: 50},                                      // disabled
		{ID: 4, Number: "0101004", Enabled: true, DailyLimit: 10, UsedToday: 2, UsedDate: today, Weight: 20, CooldownSec: 60, LastUsedAt: &old},    // score = 0.1
		{ID: 5, Number: "0101005", Enabled: true, DailyLimit: 10, UsedToday: 2, UsedDate: today, Weight: 10, CooldownSec: 60, LastUsedAt: &old},    // score = 0.2
	}

	picked := SelectCallerID(pool, now)
	if picked == nil || picked.ID != 4 {
		t.Fatalf("picked = %+v, want ID 4 (lowest weighted usage, respecting daily_limit and cooldown)", picked)
	}

	// Next day auto-resets ID 1's exhausted daily_limit!
	tomorrow := now.Add(24 * time.Hour)
	pickedNextDay := SelectCallerID([]store.CCCallerIDPool{pool[0]}, tomorrow)
	if pickedNextDay == nil || pickedNextDay.ID != 1 || pickedNextDay.UsedToday != 0 {
		t.Fatalf("next day date-reset picked = %+v, want ID 1 with UsedToday=0", pickedNextDay)
	}
}

func TestWorkerOriginateRiskBlacklistCallerIDAnswerToACDAndAbandonThrottle(t *testing.T) {
	st := openDialerTestStore(t)
	ctx := context.Background()
	loc := store.AsiaShanghai()
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, loc)
	clock := now

	h := hub.New()
	acdEng := acd.NewEngine(acd.EngineConfig{
		Store: st,
		State: acd.NewMemoryStateBackend(),
		Hub:   h,
		NowFn: func() time.Time { return clock },
	})
	fs := &stubDialerFS{enabled: true}
	w := NewWorker(WorkerConfig{
		Store: st,
		ACD:   acdEng,
		FS:    fs,
		Hub:   h,
		NowFn: func() time.Time { return clock },
	})

	// Seed queue, 1 ready agent, 2 caller IDs, 1 blacklisted lead + 2 valid leads
	q := &store.CCACDQueue{TenantID: 1, Name: "Sales", Code: "sales", Enabled: true}
	if err := st.CreateACDQueue(ctx, q); err != nil {
		t.Fatalf("create queue: %v", err)
	}
	if _, err := st.BindAgent(ctx, &store.Agent{TenantID: 1, UserID: 10, Extension: "1010", DisplayName: "Bob"}); err != nil {
		t.Fatalf("bind agent: %v", err)
	}
	if _, err := st.UpsertACDAgentState(ctx, 1, 10, store.AgentCapacityUpdate{State: "ready"}); err != nil {
		t.Fatalf("ready agent: %v", err)
	}
	if _, err := st.CreateRiskList(ctx, &store.CCRiskListEntry{TenantID: 1, Number: "13800009999", Match: "exact", ListType: "black"}); err != nil {
		t.Fatalf("blacklist: %v", err)
	}
	cid1 := &store.CCCallerIDPool{TenantID: 1, Number: "01088880001", GatewayName: "gw-a", DailyLimit: 100, CooldownSec: 0, Weight: 10, Enabled: true}
	if err := st.CreateCallerID(ctx, cid1); err != nil {
		t.Fatalf("caller id: %v", err)
	}

	camp := &store.CCCampaign{
		TenantID: 1, Name: "Q4 Promo", Status: "running", DialMode: "predictive",
		ACDQueueID: q.ID, MaxConcurrency: 5, PacingRatio: 2.0, TargetAbandonRate: 3.0,
		EnableAMD: true, CallWindowStart: "09:00", CallWindowEnd: "20:00",
		MaxAttemptsPerLead: 2, RetryIntervalMin: 15, DialerRunning: true,
	}
	if err := st.CreateCampaign(ctx, camp); err != nil {
		t.Fatalf("create campaign: %v", err)
	}
	if _, _, err := st.ImportCampaignLeads(ctx, 1, camp.ID, []store.ImportLeadItem{
		{Phone: "13800009999", CustomerName: "Blacklisted"},
		{Phone: "13800001111", CustomerName: "Alice"},
		{Phone: "13800002222", CustomerName: "Charlie"},
	}); err != nil {
		t.Fatalf("import leads: %v", err)
	}

	// Outside call window -> 0 originates
	clock = time.Date(2026, 12, 17, 21, 30, 0, 0, loc)
	w.RunTick(ctx)
	if len(fs.reqs) != 0 {
		t.Fatalf("expected 0 originates outside call window, got %d", len(fs.reqs))
	}

	// Inside call window -> 1 idle agent * 2.0 ratio = 2 slots; blacklisted lead skipped, 1 valid dialed (loop attempts 2 leads: 1 skipped + 1 dialed)
	clock = now
	w.RunTick(ctx)
	if len(fs.reqs) != 1 || fs.reqs[0].Number != "13800001111" || fs.reqs[0].CallerID != "01088880001" || fs.reqs[0].Gateway != "gw-a" {
		t.Fatalf("unexpected originate reqs: %+v", fs.reqs)
	}
	call1 := fs.reqs[0].CallID

	// Customer answers call1 -> dialer routes human answer into ACD queue!
	w.OnCallEvent(ctx, "call.answered", 1, call1, map[string]any{"campaign_id": camp.ID, "acd_queue_id": q.ID})
	qLen, _ := acdEng.State().QueueLength(ctx, 1, q.ID)
	if qLen != 1 {
		t.Fatalf("expected answered outbound call enqueued into ACD, len=%d", qLen)
	}

	// Customer hangs up while waiting in ACD -> triggers ACD abandon -> dialer sliding window abandon rate hits 100% >= 3% -> THROTTLED!
	acdEng.OnCallHangup(ctx, 1, call1, "")
	stats, err := w.CampaignStats(ctx, 1, camp.ID)
	if err != nil {
		t.Fatalf("CampaignStats: %v", err)
	}
	if !stats.Throttled || stats.AbandonRatePct < 3.0 || stats.CurrentPacingRatio != 1.0 {
		t.Fatalf("expected throttled predictive stats after abandon, got %+v", stats)
	}

	// Verify Prometheus metrics
	var mb strings.Builder
	w.WriteMetrics(&mb)
	mt := mb.String()
	for _, want := range []string{"cc_dialer_originates_total 1", "cc_dialer_throttled"} {
		if !strings.Contains(mt, want) {
			t.Fatalf("WriteMetrics missing %q:\n%s", want, mt)
		}
	}
}
