package ai

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

type delayedStreamingModelPort struct {
	delay     time.Duration
	startedCh chan struct{}
	releaseCh chan struct{}
	mu        sync.Mutex
	outputs   map[string]string
}

func (m *delayedStreamingModelPort) Validate(context.Context, uint64, bool) error { return nil }

func (m *delayedStreamingModelPort) Complete(ctx context.Context, req agentcore.ModelRequest) (agentcore.ModelResponse, error) {
	return m.CompleteStream(ctx, req, nil)
}

func (m *delayedStreamingModelPort) CompleteStream(ctx context.Context, req agentcore.ModelRequest, onDelta func(string)) (agentcore.ModelResponse, error) {
	if m.startedCh != nil {
		select {
		case m.startedCh <- struct{}{}:
		default:
		}
	}
	if m.releaseCh != nil {
		select {
		case <-ctx.Done():
			return agentcore.ModelResponse{}, ctx.Err()
		case <-m.releaseCh:
		}
	} else if m.delay > 0 {
		timer := time.NewTimer(m.delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return agentcore.ModelResponse{}, ctx.Err()
		case <-timer.C:
		}
	}

	last := ""
	if len(req.Messages) > 0 {
		last = req.Messages[len(req.Messages)-1].Content
	}
	m.mu.Lock()
	out := m.outputs[last]
	m.mu.Unlock()
	if out == "" {
		out = "完成：" + last
	}
	if onDelta != nil {
		onDelta("partial-1 ")
		onDelta("partial-2 ")
	}
	return agentcore.ModelResponse{
		Content:    out,
		StopReason: "stop",
		Usage:      agentcore.Usage{InputTokens: 15, OutputTokens: 25},
	}, nil
}

func TestAgentEvalWakesImmediatelyViaRunStreamHubWithoutBusyPolling(t *testing.T) {
	modelPort := &delayedStreamingModelPort{
		delay: 120 * time.Millisecond,
		outputs: map[string]string{
			"查询退货周期": "支持 7 天无理由退货。",
		},
	}
	db, agentSvc, _, studio, agentID := setupAgentStudioFixture(t, modelPort)

	hub := agentcore.NewRunStreamHub()
	agentSvc.SetStreamHub(hub)
	repo := agentcore.NewRepository(db)
	worker := agentcore.NewWorker(repo, modelPort, agentcore.NewToolRegistry(), agentcore.WorkerConfig{
		PollInterval:  10 * time.Millisecond,
		LeaseDuration: 10 * time.Second,
		StreamHub:     hub,
	})

	// Set fallback cadence far longer than our assertion window so completion
	// can ONLY happen quickly if RunStreamHub wakes waitForEvalRun immediately.
	studio.FallbackInterval = 30 * time.Second
	studio.PollInterval = 30 * time.Second
	studio.CaseTimeout = 5 * time.Second

	var stepDetailQueries atomic.Int64
	if err := db.Callback().Query().After("gorm:query").Register("test:count_eval_step_queries", func(tx *gorm.DB) {
		if tx.Statement != nil && strings.Contains(tx.Statement.SQL.String(), "agent_steps") {
			stepDetailQueries.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}

	ctx := tenant.WithContext(context.Background(), 3)
	suite, err := studio.CreateEvalSuite(ctx, EvalSuiteInput{
		AgentID:   agentID,
		Name:      "Hub 实时唤醒评测集",
		CreatedBy: 1,
		Cases: []localmodel.AgentEvalCase{
			{
				ID:               "hub-1",
				Name:             "退货周期",
				Input:            "查询退货周期",
				ExpectedKeywords: []string{"7 天"},
			},
		},
	})
	if err != nil {
		t.Fatalf("create suite: %v", err)
	}

	wCtx, wCancel := context.WithCancel(context.Background())
	defer wCancel()
	go worker.Run(wCtx)

	started := time.Now()
	evalRun, err := studio.StartEvalRun(ctx, suite.ID, 1)
	if err != nil {
		t.Fatalf("start eval run: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	var finalRun *localmodel.AIAgentEvalRun
	for time.Now().Before(deadline) {
		r, gerr := studio.GetEvalRun(ctx, evalRun.ID)
		if gerr == nil && r.Status == localmodel.AgentEvalRunCompleted {
			finalRun = r
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	elapsed := time.Since(started)

	if finalRun == nil {
		t.Fatalf("eval run did not complete promptly via RunStreamHub (elapsed=%v)", elapsed)
	}
	if elapsed >= 3*time.Second {
		t.Fatalf("expected immediate completion via hub event (<3s), took %v", elapsed)
	}
	if finalRun.PassedCases != 1 || finalRun.TotalTokens != 40 {
		t.Fatalf("unexpected eval result: %+v", finalRun)
	}
	if subs := hub.ActiveSubscriptions(); subs != 0 {
		t.Fatalf("expected 0 leaked RunStreamHub subscriptions after eval, got %d", subs)
	}
	// GetRunDetails (which queries agent_steps) should only be invoked once upon terminal wake,
	// not polled repeatedly while the model runs. (Worker itself queries/writes agent_steps too,
	// so keep assertion tight but tolerant of worker step lifecycle queries.)
	if q := stepDetailQueries.Load(); q > 6 {
		t.Fatalf("expected minimal agent_steps queries (no busy polling), got %d", q)
	}
}

func TestAgentEvalConcurrencyCapAndTerminalEventHelpers(t *testing.T) {
	// Verify terminal vs non-terminal frame classification.
	for _, ev := range []string{
		agentcore.EventRunCompleted,
		agentcore.EventRunSucceeded,
		agentcore.EventRunFailed,
		agentcore.EventRunCancelled,
		agentcore.EventRunWaitingApproval,
	} {
		if !(agentcore.RunStreamFrame{Kind: agentcore.StreamFrameNotify, EventType: ev}).IsTerminalEvalEvent() {
			t.Fatalf("expected %q to be classified as terminal eval event", ev)
		}
	}
	for _, ev := range []string{
		agentcore.EventRunStarted,
		agentcore.EventStepStarted,
		agentcore.EventStepCompleted,
		"",
	} {
		if (agentcore.RunStreamFrame{Kind: agentcore.StreamFrameNotify, EventType: ev}).IsTerminalEvalEvent() {
			t.Fatalf("expected %q NOT to be classified as terminal eval event", ev)
		}
	}

	startedCh := make(chan struct{}, 10)
	releaseCh := make(chan struct{})
	modelPort := &delayedStreamingModelPort{
		startedCh: startedCh,
		releaseCh: releaseCh,
	}
	db, agentSvc, _, studio, agentID := setupAgentStudioFixture(t, modelPort)

	hub := agentcore.NewRunStreamHub()
	agentSvc.SetStreamHub(hub)
	repo := agentcore.NewRepository(db)
	worker := agentcore.NewWorker(repo, modelPort, agentcore.NewToolRegistry(), agentcore.WorkerConfig{
		PollInterval:  10 * time.Millisecond,
		LeaseDuration: 10 * time.Second,
		StreamHub:     hub,
	})

	studio.MaxConcurrentEvalRuns = 2
	studio.FallbackInterval = 30 * time.Second
	studio.CaseTimeout = 5 * time.Second

	ctx := tenant.WithContext(context.Background(), 3)
	suite, err := studio.CreateEvalSuite(ctx, EvalSuiteInput{
		AgentID:   agentID,
		Name:      "并发上限评测集",
		CreatedBy: 1,
		Cases: []localmodel.AgentEvalCase{
			{ID: "c1", Name: "阻塞用例", Input: "测试并发"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	wCtx, wCancel := context.WithCancel(context.Background())
	defer wCancel()
	go worker.Run(wCtx)

	run1, err := studio.StartEvalRun(ctx, suite.ID, 1)
	if err != nil {
		t.Fatalf("first StartEvalRun failed: %v", err)
	}
	run2, err := studio.StartEvalRun(ctx, suite.ID, 1)
	if err != nil {
		t.Fatalf("second StartEvalRun failed: %v", err)
	}
	// Third concurrent eval run must be rejected gracefully with ErrEvalConcurrencyLimit.
	if _, err := studio.StartEvalRun(ctx, suite.ID, 1); !errors.Is(err, ErrEvalConcurrencyLimit) {
		t.Fatalf("expected ErrEvalConcurrencyLimit for 3rd concurrent eval run, got %v", err)
	}

	// Ensure no orphaned 3rd DB row was persisted.
	runs, err := studio.ListEvalRuns(ctx, suite.ID, agentID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("expected exactly 2 persisted eval runs, got %d", len(runs))
	}

	// Release the blocked model calls and ensure both eval runs finish and release semaphore slots.
	close(releaseCh)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		r1, _ := studio.GetEvalRun(ctx, run1.ID)
		r2, _ := studio.GetEvalRun(ctx, run2.ID)
		if r1 != nil && r2 != nil && r1.Status == localmodel.AgentEvalRunCompleted && r2.Status == localmodel.AgentEvalRunCompleted {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if hub.ActiveSubscriptions() != 0 {
		t.Fatalf("expected 0 active hub subscriptions after concurrent evals finished, got %d", hub.ActiveSubscriptions())
	}

	// Slot recovered: starting a new eval run succeeds.
	run3, err := studio.StartEvalRun(ctx, suite.ID, 1)
	if err != nil || run3 == nil {
		t.Fatalf("expected StartEvalRun to recover after active runs completed, err=%v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r3, _ := studio.GetEvalRun(ctx, run3.ID)
		if r3 != nil && r3.Status == localmodel.AgentEvalRunCompleted {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("recovered eval run %d did not complete in time", run3.ID)
}
