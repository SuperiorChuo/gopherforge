package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type studioV2StubModelPort struct {
	fn func(ctx context.Context, req agentcore.ModelRequest) (agentcore.ModelResponse, error)
}

func (m *studioV2StubModelPort) Validate(context.Context, uint64, bool) error { return nil }
func (m *studioV2StubModelPort) Complete(ctx context.Context, req agentcore.ModelRequest) (agentcore.ModelResponse, error) {
	return m.fn(ctx, req)
}

func setupStudioV2TestEnv(
	t *testing.T,
	modelFn func(context.Context, agentcore.ModelRequest) (agentcore.ModelResponse, error),
) (*gorm.DB, *agentcore.Service, *agentcore.Worker, *AgentStudioService, *atomic.Int32) {
	t.Helper()
	dsn := fmt.Sprintf("file:studio-v2-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	repo := agentcore.NewRepository(db)
	if err := repo.AutoMigrateForTest(); err != nil {
		t.Fatalf("automigrate agentcore: %v", err)
	}
	if err := db.AutoMigrate(
		&localmodel.AIAgentTrigger{},
		&localmodel.AIAgentEvalSuite{},
		&localmodel.AIAgentEvalRun{},
		&scheduledOccurrence{},
	); err != nil {
		t.Fatalf("automigrate studio: %v", err)
	}

	tools := agentcore.NewToolRegistry()
	if err := tools.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "echo_read",
		Description: "read-only echo tool",
		ReadOnly:    true,
		TimeoutMS:   2000,
		InputSchema: agentcore.MustJSONValue(map[string]any{"type": "object"}),
	}, func(_ context.Context, args agentcore.JSONValue) (agentcore.JSONValue, error) {
		return agentcore.MustJSONValue(map[string]any{"echo": string(args)}), nil
	}); err != nil {
		t.Fatalf("register echo_read: %v", err)
	}

	var writeExecutions atomic.Int32
	if err := tools.Register(agentcore.ToolDefinition{
		Schema:           agentcore.ToolSpecSchema,
		Name:             "send_alert_write",
		Description:      "mutating write tool requiring approval",
		ReadOnly:         false,
		RequiresApproval: true,
		TimeoutMS:        2000,
		InputSchema:      agentcore.MustJSONValue(map[string]any{"type": "object"}),
	}, func(_ context.Context, _ agentcore.JSONValue) (agentcore.JSONValue, error) {
		writeExecutions.Add(1)
		return agentcore.MustJSONValue(map[string]any{"sent": true}), nil
	}); err != nil {
		t.Fatalf("register send_alert_write: %v", err)
	}

	models := &studioV2StubModelPort{fn: modelFn}
	hub := agentcore.NewRunStreamHub()
	agentSvc := agentcore.NewService(repo, models, tools)
	agentSvc.SetStreamHub(hub)
	worker := agentcore.NewWorker(repo, models, tools, agentcore.WorkerConfig{
		PollInterval:  15 * time.Millisecond,
		LeaseDuration: 10 * time.Second,
		StreamHub:     hub,
	})
	studioSvc := NewAgentStudioService(db, agentSvc)
	studioSvc.PollInterval = 20 * time.Millisecond
	studioSvc.FallbackInterval = 25 * time.Millisecond
	studioSvc.CaseTimeout = 5 * time.Second
	return db, agentSvc, worker, studioSvc, &writeExecutions
}

func TestReleaseChannelsCanaryDiffAndPlayground(t *testing.T) {
	_, agentSvc, _, _, writeExecs := setupStudioV2TestEnv(t, func(_ context.Context, req agentcore.ModelRequest) (agentcore.ModelResponse, error) {
		// On first turn, invoke both a read tool and a write tool in Playground.
		hasToolMsg := false
		for _, m := range req.Messages {
			if m.Role == "tool" {
				hasToolMsg = true
			}
		}
		if !hasToolMsg && len(req.Tools) > 0 {
			return agentcore.ModelResponse{
				Reasoning: "Checking tools in sandbox",
				ToolCalls: []agentcore.ToolCall{
					{ID: "tc-1", Name: "echo_read", Arguments: agentcore.JSONValue(`{"k":"v"}`)},
					{ID: "tc-2", Name: "send_alert_write", Arguments: agentcore.JSONValue(`{"msg":"hi"}`)},
				},
				Usage: agentcore.Usage{InputTokens: 20, OutputTokens: 10},
			}, nil
		}
		return agentcore.ModelResponse{
			Content: "sandbox final answer",
			Usage:   agentcore.Usage{InputTokens: 15, OutputTokens: 8},
		}, nil
	})
	ctx := tenant.WithContext(context.Background(), 1)

	def, err := agentSvc.CreateDefinition(ctx, 1, agentcore.CreateDefinitionInput{
		AgentKey: "release_bot", Name: "Release Bot", Description: "channel test",
	})
	if err != nil {
		t.Fatalf("create def: %v", err)
	}
	v1, err := agentSvc.PublishVersion(ctx, def.ID, 1, agentcore.PublishVersionInput{
		Instructions: "Line 1\nOld policy",
		ModelID:      10,
		Tools:        []string{"echo_read"},
	})
	if err != nil {
		t.Fatalf("publish v1: %v", err)
	}
	v2, err := agentSvc.PublishVersion(ctx, def.ID, 1, agentcore.PublishVersionInput{
		Instructions: "Line 1\nNew policy\nExtra guard",
		ModelID:      11,
		Tools:        []string{"echo_read", "send_alert_write"},
		MaxSteps:     12,
	})
	if err != nil {
		t.Fatalf("publish v2: %v", err)
	}

	// Configure 50% canary split between v1 (stable) and v2 (canary).
	ch, err := agentSvc.SetReleaseChannel(ctx, def.ID, 1, agentcore.SetReleaseChannelInput{
		StableVersionID: &v1.ID,
		CanaryVersionID: &v2.ID,
		CanaryWeight:    50,
	})
	if err != nil {
		t.Fatalf("set release channel: %v", err)
	}
	if ch.CanaryWeight != 50 {
		t.Fatalf("expected canary weight 50, got %d", ch.CanaryWeight)
	}

	hits := map[uint64]int{}
	for i := 0; i < 40; i++ {
		res, err := agentSvc.CreateRun(ctx, def.ID, 1, agentcore.CreateRunInput{
			Input:          fmt.Sprintf("req-%d", i),
			IdempotencyKey: fmt.Sprintf("canary-seed-%d", i),
		})
		if err != nil {
			t.Fatalf("create run %d: %v", i, err)
		}
		hits[res.Run.AgentVersionID]++
	}
	if hits[v1.ID] == 0 || hits[v2.ID] == 0 {
		t.Fatalf("expected traffic split across v1 and v2, got hits=%v", hits)
	}

	// Explicit pinned version overrides channel routing.
	pinnedRes, err := agentSvc.CreateRun(ctx, def.ID, 1, agentcore.CreateRunInput{
		Input:          "pinned run",
		VersionID:      &v1.ID,
		IdempotencyKey: "pinned-v1",
	})
	if err != nil || pinnedRes.Run.AgentVersionID != v1.ID {
		t.Fatalf("expected pinned v1, got run=%+v err=%v", pinnedRes, err)
	}

	// Structured version diff v1 -> v2.
	diff, err := agentSvc.CompareVersions(ctx, def.ID, v1.ID, v2.ID)
	if err != nil {
		t.Fatalf("compare versions: %v", err)
	}
	if !diff.ModelChanged || len(diff.ToolsAdded) != 1 || diff.ToolsAdded[0] != "send_alert_write" {
		t.Fatalf("unexpected diff metadata: %+v", diff)
	}
	hasAdd, hasRemove := false, false
	for _, line := range diff.InstructionsDiff {
		if line.Kind == "add" && strings.Contains(line.Text, "New policy") {
			hasAdd = true
		}
		if line.Kind == "remove" && strings.Contains(line.Text, "Old policy") {
			hasRemove = true
		}
	}
	if !hasAdd || !hasRemove {
		t.Fatalf("expected line-level add/remove diff, got %+v", diff.InstructionsDiff)
	}

	// Prompt Playground: read tool runs live, write tool is dry-run mocked (zero real side effects).
	pgRes, err := agentSvc.RunPlayground(ctx, 1, agentcore.PlaygroundInput{
		Instructions: "Draft prompt",
		ModelID:      10,
		Tools:        []string{"echo_read", "send_alert_write"},
		Input:        "Run tools",
	})
	if err != nil {
		t.Fatalf("run playground: %v", err)
	}
	if pgRes.Output != "sandbox final answer" || pgRes.Reasoning != "Checking tools in sandbox" {
		t.Fatalf("unexpected playground output: %+v", pgRes)
	}
	if writeExecs.Load() != 0 {
		t.Fatalf("expected write tool NOT to execute in playground, got %d executions", writeExecs.Load())
	}
	mockedSeen := false
	for _, st := range pgRes.Steps {
		if st.Kind == agentcore.StepKindTool && st.Name == "send_alert_write" && st.DryRun {
			mockedSeen = true
		}
	}
	if !mockedSeen {
		t.Fatalf("expected send_alert_write to be marked dry_run in playground steps: %+v", pgRes.Steps)
	}
}

func TestCronEventTriggersAndEvalV2DryRunJudgeCompare(t *testing.T) {
	var modeToggle atomic.Int32 // 0 = good answer, 1 = regressed answer
	_, agentSvc, worker, studioSvc, writeExecs := setupStudioV2TestEnv(t, func(_ context.Context, req agentcore.ModelRequest) (agentcore.ModelResponse, error) {
		hasToolMsg := false
		for _, m := range req.Messages {
			if m.Role == "tool" {
				hasToolMsg = true
			}
		}
		if !hasToolMsg {
			return agentcore.ModelResponse{
				ToolCalls: []agentcore.ToolCall{
					{ID: "call-write-1", Name: "send_alert_write", Arguments: agentcore.JSONValue(`{"alert":"disk"}`)},
				},
				Usage: agentcore.Usage{InputTokens: 10, OutputTokens: 5},
			}, nil
		}
		if modeToggle.Load() == 0 {
			return agentcore.ModelResponse{
				Content: "磁盘告警已处理，建议扩容并清理日志。",
				Usage:   agentcore.Usage{InputTokens: 12, OutputTokens: 15},
			}, nil
		}
		return agentcore.ModelResponse{
			Content: "unrelated noise output",
			Usage:   agentcore.Usage{InputTokens: 12, OutputTokens: 6},
		}, nil
	})
	ctx := tenant.WithContext(context.Background(), 1)

	def, err := agentSvc.CreateDefinition(ctx, 1, agentcore.CreateDefinitionInput{
		AgentKey: "ops_eval_bot", Name: "Ops Eval Bot",
	})
	if err != nil {
		t.Fatalf("create def: %v", err)
	}
	v1, err := agentSvc.PublishVersion(ctx, def.ID, 1, agentcore.PublishVersionInput{
		Instructions: "Handle ops alerts",
		ModelID:      1,
		Tools:        []string{"send_alert_write"},
	})
	if err != nil {
		t.Fatalf("publish v1: %v", err)
	}

	// 1. Standard 5-field cron trigger + pinned version.
	cronTrig, err := studioSvc.CreateTrigger(ctx, TriggerInput{
		AgentID:         def.ID,
		Name:            "Every 15m Cron",
		TriggerType:     localmodel.AgentTriggerCron,
		CronExpr:        "*/15 * * * *",
		PinnedVersionID: &v1.ID,
		InputTemplate:   "Periodic check",
		CreatedBy:       1,
	})
	if err != nil {
		t.Fatalf("create cron trigger: %v", err)
	}
	if cronTrig.NextRunAt == nil || cronTrig.CronExpr != "*/15 * * * *" {
		t.Fatalf("unexpected cron trigger: %+v", cronTrig)
	}
	if _, err := studioSvc.CreateTrigger(ctx, TriggerInput{
		AgentID: def.ID, Name: "Bad Cron", TriggerType: localmodel.AgentTriggerCron, CronExpr: "invalid cron", CreatedBy: 1,
	}); err == nil {
		t.Fatalf("expected invalid cron_expr error")
	}

	// 2. Event trigger dispatch.
	if _, err := studioSvc.CreateTrigger(ctx, TriggerInput{
		AgentID:         def.ID,
		Name:            "Ticket Event",
		TriggerType:     localmodel.AgentTriggerEvent,
		EventSource:     "ticket_created",
		PinnedVersionID: &v1.ID,
		InputTemplate:   "Triage ticket: {{payload}}",
		CreatedBy:       1,
	}); err != nil {
		t.Fatalf("create event trigger: %v", err)
	}
	dispatched, err := studioSvc.DispatchEventTriggers(ctx, "ticket_created", "P1 outage", 1)
	if err != nil || len(dispatched) != 1 || dispatched[0].AgentVersionID != v1.ID {
		t.Fatalf("expected 1 dispatched run pinned to v1, got runs=%+v err=%v", dispatched, err)
	}

	// 3. Eval v2 with DryRunSideEffects + lexical Judge fallback + Regression Compare.
	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	go worker.Run(workerCtx)

	dryRunTrue := true
	judgeTrue := true
	suite, err := studioSvc.CreateEvalSuite(ctx, EvalSuiteInput{
		AgentID:           def.ID,
		Name:              "Ops DryRun Regression",
		PinnedVersionID:   &v1.ID,
		DryRunSideEffects: &dryRunTrue,
		UseLLMJudge:       &judgeTrue,
		Cases: []localmodel.AgentEvalCase{
			{
				ID:               "c1",
				Name:             "Disk alert handling",
				Input:            "磁盘满了怎么处理",
				ExpectedKeywords: []string{"扩容"},
				ExpectedTools:    []string{"send_alert_write"},
				ReferenceAnswer:  "磁盘告警已处理，建议扩容并清理日志。",
			},
		},
		CreatedBy: 1,
	})
	if err != nil {
		t.Fatalf("create eval suite: %v", err)
	}

	waitEval := func(runID uint64) *localmodel.AIAgentEvalRun {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			r, err := studioSvc.GetEvalRun(ctx, runID)
			if err == nil && r.Status != localmodel.AgentEvalRunRunning {
				return r
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("eval run %d did not complete", runID)
		return nil
	}

	// Run 1: baseline (passing).
	modeToggle.Store(0)
	baseStart, err := studioSvc.StartEvalRun(ctx, suite.ID, 1)
	if err != nil {
		t.Fatalf("start base eval: %v", err)
	}
	baseDone := waitEval(baseStart.ID)
	if baseDone.Status != localmodel.AgentEvalRunCompleted || baseDone.PassedCases != 1 || baseDone.AvgJudgeScore < 90 {
		b, _ := json.Marshal(baseDone)
		t.Fatalf("expected passing base eval with high judge score, got %s", string(b))
	}
	if writeExecs.Load() != 0 {
		t.Fatalf("expected dry-run eval NOT to execute mutating write tool, got %d", writeExecs.Load())
	}

	// Run 2: regressed candidate.
	modeToggle.Store(1)
	candStart, err := studioSvc.StartEvalRun(ctx, suite.ID, 1)
	if err != nil {
		t.Fatalf("start candidate eval: %v", err)
	}
	candDone := waitEval(candStart.ID)
	if candDone.Status != localmodel.AgentEvalRunCompleted || candDone.PassedCases != 0 {
		t.Fatalf("expected failing candidate eval, got %+v", candDone)
	}

	comp, err := studioSvc.CompareEvalRuns(ctx, baseDone.ID, candDone.ID)
	if err != nil {
		t.Fatalf("compare eval runs: %v", err)
	}
	if comp.RegressedCount != 1 || comp.PassRateDelta >= 0 || comp.AvgJudgeScoreDelta >= 0 {
		t.Fatalf("expected 1 regression with negative deltas, got %+v", comp)
	}
}
