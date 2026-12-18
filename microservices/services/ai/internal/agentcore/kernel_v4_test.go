package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type stubMemoryRecall struct {
	snippets []string
}

func (s stubMemoryRecall) RecallForRun(_ context.Context, _, _ uint64, _ string, _ int) ([]string, error) {
	return s.snippets, nil
}

func TestKernelV4ParallelReadOnlyToolsAndSerialWriteBarrier(t *testing.T) {
	repo := newTestRepository(t)
	reg := NewToolRegistry()

	// Both read-only tools wait on a 2-party rendezvous channel: this test can ONLY
	// pass if the kernel genuinely runs them concurrently in parallel!
	var arrived atomic.Int32
	barrier := make(chan struct{})
	registerRO := func(name string) {
		if err := reg.Register(ToolDefinition{
			Schema:      ToolSpecSchema,
			Name:        name,
			Description: "parallel read-only " + name,
			ReadOnly:    true,
			TimeoutMS:   5000,
			InputSchema: MustJSONValue(map[string]any{
				"type":       "object",
				"properties": map[string]any{"q": map[string]any{"type": "string"}},
				"required":   []string{"q"},
			}),
		}, func(ctx context.Context, args JSONValue) (JSONValue, error) {
			if arrived.Add(1) == 2 {
				close(barrier)
			}
			select {
			case <-barrier:
			case <-time.After(3 * time.Second):
				return nil, fmt.Errorf("tool %s was not executed in parallel", name)
			}
			return MustJSONValue(map[string]any{"tool": name, "ok": true}), nil
		}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	registerRO("ro_alpha")
	registerRO("ro_beta")

	if err := reg.Register(ToolDefinition{
		Schema:           ToolSpecSchema,
		Name:             "mutating_save",
		Description:      "approval gated write",
		ReadOnly:         false,
		RequiresApproval: true,
		TimeoutMS:        5000,
		InputSchema:      MustJSONValue(map[string]any{"type": "object"}),
	}, func(ctx context.Context, args JSONValue) (JSONValue, error) {
		return MustJSONValue(map[string]any{"written": true}), nil
	}); err != nil {
		t.Fatalf("register mutating_save: %v", err)
	}

	var turn atomic.Int32
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			if turn.Add(1) == 1 {
				return ModelResponse{
					ToolCalls: []ToolCall{
						{ID: "c1", Name: "ro_alpha", Arguments: MustJSONValue(map[string]any{"q": "a"})},
						{ID: "c2", Name: "ro_beta", Arguments: MustJSONValue(map[string]any{"q": "b"})},
						{ID: "c3", Name: "mutating_save", Arguments: MustJSONValue(map[string]any{})},
					},
					StopReason: "tool_calls",
				}, nil
			}
			return ModelResponse{Content: "all done", StopReason: "stop"}, nil
		},
	}

	svc := NewService(repo, models, reg)
	worker := NewWorker(repo, models, reg, WorkerConfig{ID: "v4-par", LeaseDuration: time.Minute})
	ctx := tenant.WithContext(context.Background(), 41)

	def, err := svc.CreateDefinition(ctx, 1, CreateDefinitionInput{AgentKey: "par_agent", Name: "Parallel Agent"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishVersion(ctx, def.ID, 1, PublishVersionInput{
		Instructions: "run read tools in parallel then write",
		ModelID:      1,
		Tools:        []string{"ro_alpha", "ro_beta", "mutating_save"},
		MaxSteps:     10,
		TimeoutSeconds: 30,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.CreateRun(ctx, def.ID, 1, CreateRunInput{Input: "go"})
	if err != nil {
		t.Fatal(err)
	}

	// First RunOnce: executes model turn 1, runs ro_alpha & ro_beta in parallel,
	// commits them in deterministic order (ordinals 2 & 3), then pauses at mutating_save (ordinal 4).
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce #1 worked=%v err=%v", worked, err)
	}
	details, err := svc.GetRunDetails(ctx, res.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if details.Run.Status != RunWaitingApproval {
		t.Fatalf("status = %s, want waiting_approval", details.Run.Status)
	}
	if len(details.ToolCalls) != 3 {
		t.Fatalf("expected 3 tool calls, got %d", len(details.ToolCalls))
	}
	if details.ToolCalls[0].ToolName != "ro_alpha" || details.ToolCalls[0].Status != StepSucceeded ||
		details.ToolCalls[1].ToolName != "ro_beta" || details.ToolCalls[1].Status != StepSucceeded ||
		details.ToolCalls[2].ToolName != "mutating_save" || details.ToolCalls[2].Status != StepWaitingApproval {
		t.Fatalf("unexpected deterministic tool ordering/status: %+v", details.ToolCalls)
	}
}

func TestKernelV4JSONSchemaArgumentSelfCorrection(t *testing.T) {
	repo := newTestRepository(t)
	reg := NewToolRegistry()
	if err := reg.Register(ToolDefinition{
		Schema:      ToolSpecSchema,
		Name:        "strict_lookup",
		Description: "requires integer id and enum mode",
		ReadOnly:    true,
		TimeoutMS:   5000,
		InputSchema: MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"id", "mode"},
			"properties": map[string]any{
				"id":   map[string]any{"type": "integer", "minimum": 1},
				"mode": map[string]any{"type": "string", "enum": []string{"fast", "deep"}},
			},
		}),
	}, func(ctx context.Context, args JSONValue) (JSONValue, error) {
		return MustJSONValue(map[string]any{"found": true}), nil
	}); err != nil {
		t.Fatal(err)
	}

	var turn atomic.Int32
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			switch turn.Add(1) {
			case 1:
				// Deliberately invalid: wrong enum value + missing required field.
				return ModelResponse{
					ToolCalls: []ToolCall{{
						ID:        "bad_1",
						Name:      "strict_lookup",
						Arguments: MustJSONValue(map[string]any{"mode": "invalid"}),
					}},
					StopReason: "tool_calls",
				}, nil
			case 2:
				last := req.Messages[len(req.Messages)-1]
				if last.Role != "tool" || !strings.Contains(last.Content, "invalid_arguments") {
					t.Fatalf("expected invalid_arguments observation, got: %+v", last)
				}
				return ModelResponse{
					ToolCalls: []ToolCall{{
						ID:        "good_2",
						Name:      "strict_lookup",
						Arguments: MustJSONValue(map[string]any{"id": 7, "mode": "deep"}),
					}},
					StopReason: "tool_calls",
				}, nil
			default:
				return ModelResponse{Content: "corrected and succeeded", StopReason: "stop"}, nil
			}
		},
	}

	svc := NewService(repo, models, reg)
	worker := NewWorker(repo, models, reg, WorkerConfig{ID: "v4-schema", LeaseDuration: time.Minute})
	ctx := tenant.WithContext(context.Background(), 42)

	def, _ := svc.CreateDefinition(ctx, 1, CreateDefinitionInput{AgentKey: "schema_agent", Name: "Schema Agent"})
	if _, err := svc.PublishVersion(ctx, def.ID, 1, PublishVersionInput{
		Instructions: "lookup", ModelID: 1, Tools: []string{"strict_lookup"}, MaxSteps: 8, TimeoutSeconds: 30,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.CreateRun(ctx, def.ID, 1, CreateRunInput{Input: "find 7"})
	if err != nil {
		t.Fatal(err)
	}
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce worked=%v err=%v", worked, err)
	}
	run, err := svc.GetRun(ctx, res.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != RunSucceeded || run.Output != "corrected and succeeded" {
		t.Fatalf("unexpected run outcome: status=%s output=%q err=%s", run.Status, run.Output, run.ErrorMessage)
	}
}

func TestKernelV4OutputSchemaValidationAndSelfHealingRetry(t *testing.T) {
	repo := newTestRepository(t)
	reg := NewToolRegistry()

	var turn atomic.Int32
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			if len(req.OutputSchema) == 0 {
				t.Fatalf("expected OutputSchema forwarded in ModelRequest")
			}
			if turn.Add(1) == 1 {
				return ModelResponse{Content: "not json at all", StopReason: "stop"}, nil
			}
			// Return fenced JSON on retry — kernel should strip fences and normalize.
			return ModelResponse{Content: "```json\n{\"summary\":\"all healthy\",\"score\":9}\n```", StopReason: "stop"}, nil
		},
	}

	svc := NewService(repo, models, reg)
	worker := NewWorker(repo, models, reg, WorkerConfig{ID: "v4-outschema", LeaseDuration: time.Minute})
	ctx := tenant.WithContext(context.Background(), 43)

	def, _ := svc.CreateDefinition(ctx, 1, CreateDefinitionInput{AgentKey: "outschema_agent", Name: "Output Schema"})
	if _, err := svc.PublishVersion(ctx, def.ID, 1, PublishVersionInput{
		Instructions: "return structured json",
		ModelID:      1,
		MaxSteps:     6,
		TimeoutSeconds: 30,
		OutputSchema: MustJSONValue(map[string]any{
			"type":     "object",
			"required": []string{"summary", "score"},
			"properties": map[string]any{
				"summary": map[string]any{"type": "string", "minLength": 1},
				"score":   map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
			},
		}),
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.CreateRun(ctx, def.ID, 1, CreateRunInput{Input: "score system"})
	if err != nil {
		t.Fatal(err)
	}
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce worked=%v err=%v", worked, err)
	}
	run, err := svc.GetRun(ctx, res.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != RunSucceeded {
		t.Fatalf("expected succeeded after self-healing retry, got %s (%s)", run.Status, run.ErrorMessage)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(run.Output), &parsed); err != nil || parsed["summary"] != "all healthy" {
		t.Fatalf("expected valid normalized JSON output, got %q", run.Output)
	}
}

func TestKernelV4BudgetExhaustionGracefulWrapUp(t *testing.T) {
	repo := newTestRepository(t)
	reg := NewToolRegistry()
	if err := reg.Register(ToolDefinition{
		Schema:      ToolSpecSchema,
		Name:        "noop_read",
		Description: "noop",
		ReadOnly:    true,
		TimeoutMS:   5000,
		InputSchema: MustJSONValue(map[string]any{"type": "object"}),
	}, func(ctx context.Context, args JSONValue) (JSONValue, error) {
		return MustJSONValue(map[string]any{"ok": true}), nil
	}); err != nil {
		t.Fatal(err)
	}

	var turn atomic.Int32
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			if turn.Add(1) == 1 {
				// Consumes 1500 tokens (>= MaxTokensBudget=1000) and requests a tool call.
				return ModelResponse{
					ToolCalls: []ToolCall{{ID: "c1", Name: "noop_read", Arguments: MustJSONValue(map[string]any{})}},
					Usage:     Usage{InputTokens: 1000, OutputTokens: 500, Cost: 0.05},
					StopReason: "tool_calls",
				}, nil
			}
			// On wrap-up call, tools must be empty and budget notice injected.
			if len(req.Tools) != 0 {
				t.Fatalf("expected tool-free finalization call, got %d tools", len(req.Tools))
			}
			last := req.Messages[len(req.Messages)-1]
			if !strings.Contains(last.Content, "Budget Notice") {
				t.Fatalf("expected Budget Notice in wrap-up prompt, got %+v", last)
			}
			return ModelResponse{
				Content:    "graceful budget summary",
				Usage:      Usage{InputTokens: 100, OutputTokens: 40, Cost: 0.004},
				StopReason: "stop",
			}, nil
		},
	}

	svc := NewService(repo, models, reg)
	worker := NewWorker(repo, models, reg, WorkerConfig{ID: "v4-budget", LeaseDuration: time.Minute})
	ctx := tenant.WithContext(context.Background(), 44)

	def, _ := svc.CreateDefinition(ctx, 1, CreateDefinitionInput{AgentKey: "budget_agent", Name: "Budget Agent"})
	if _, err := svc.PublishVersion(ctx, def.ID, 1, PublishVersionInput{
		Instructions:    "respect budget",
		ModelID:         1,
		Tools:           []string{"noop_read"},
		MaxSteps:        10,
		MaxTokensBudget: 1000,
		TimeoutSeconds:  30,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.CreateRun(ctx, def.ID, 1, CreateRunInput{Input: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce worked=%v err=%v", worked, err)
	}
	details, err := svc.GetRunDetails(ctx, res.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if details.Run.Status != RunSucceeded || details.Run.Output != "graceful budget summary" {
		t.Fatalf("expected graceful budget wrap-up, got status=%s output=%q err=%s", details.Run.Status, details.Run.Output, details.Run.ErrorMessage)
	}
	if details.TotalInputTokens != 1100 || details.TotalOutputTokens != 540 || details.TotalCost <= 0.05 {
		t.Fatalf("unexpected RunDetails totals: in=%d out=%d cost=%f", details.TotalInputTokens, details.TotalOutputTokens, details.TotalCost)
	}
}

func TestKernelV4ContextEngineAutoCompaction(t *testing.T) {
	repo := newTestRepository(t)
	reg := NewToolRegistry()
	largePayload := strings.Repeat("telemetry metric observation line; ", 60) // ~2100 chars (~600 tokens)
	if err := reg.Register(ToolDefinition{
		Schema:      ToolSpecSchema,
		Name:        "big_read",
		Description: "returns large tool observation",
		ReadOnly:    true,
		TimeoutMS:   5000,
		InputSchema: MustJSONValue(map[string]any{"type": "object"}),
	}, func(ctx context.Context, args JSONValue) (JSONValue, error) {
		return MustJSONValue(map[string]any{"data": largePayload}), nil
	}); err != nil {
		t.Fatal(err)
	}

	var turn atomic.Int32
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			// Detect compaction summary prompt vs regular agent turn.
			if len(req.Messages) > 0 && req.Messages[0].Role == "system" && strings.Contains(req.Messages[0].Content, "context compaction engine") {
				return ModelResponse{Content: "Compacted summary of earlier big_read tool results.", Usage: Usage{InputTokens: 50, OutputTokens: 20}, StopReason: "stop"}, nil
			}
			switch turn.Add(1) {
			case 1:
				return ModelResponse{
					ToolCalls: []ToolCall{{ID: "t1", Name: "big_read", Arguments: MustJSONValue(map[string]any{})}},
					StopReason: "tool_calls",
				}, nil
			case 2:
				return ModelResponse{
					ToolCalls: []ToolCall{{ID: "t2", Name: "big_read", Arguments: MustJSONValue(map[string]any{})}},
					StopReason: "tool_calls",
				}, nil
			case 3:
				return ModelResponse{
					ToolCalls: []ToolCall{{ID: "t3", Name: "big_read", Arguments: MustJSONValue(map[string]any{})}},
					StopReason: "tool_calls",
				}, nil
			default:
				return ModelResponse{Content: "final compacted answer", StopReason: "stop"}, nil
			}
		},
	}

	svc := NewService(repo, models, reg)
	worker := NewWorker(repo, models, reg, WorkerConfig{ID: "v4-compact", LeaseDuration: time.Minute})
	ctx := tenant.WithContext(context.Background(), 45)

	def, _ := svc.CreateDefinition(ctx, 1, CreateDefinitionInput{AgentKey: "compact_agent", Name: "Compact Agent"})
	if _, err := svc.PublishVersion(ctx, def.ID, 1, PublishVersionInput{
		Instructions:        "analyze telemetry",
		ModelID:             1,
		Tools:               []string{"big_read"},
		MaxSteps:            16,
		ContextWindowTokens: 600, // low threshold to deterministically trigger compaction
		TimeoutSeconds:      30,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.CreateRun(ctx, def.ID, 1, CreateRunInput{Input: "inspect"})
	if err != nil {
		t.Fatal(err)
	}
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("RunOnce worked=%v err=%v", worked, err)
	}
	details, err := svc.GetRunDetails(ctx, res.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if details.Run.Status != RunSucceeded {
		t.Fatalf("status=%s err=%s", details.Run.Status, details.Run.ErrorMessage)
	}
	hasCompactStep := false
	for _, st := range details.Steps {
		if st.Kind == StepKindCompact && st.Status == StepSucceeded {
			hasCompactStep = true
			break
		}
	}
	if !hasCompactStep {
		t.Fatalf("expected at least one StepKindCompact step, steps=%+v", details.Steps)
	}
	cp, err := details.Run.DecodeCheckpoint()
	if err != nil || cp.CompactionCount < 1 {
		t.Fatalf("expected CompactionCount >= 1, got cp=%+v err=%v", cp, err)
	}
}

func TestKernelV4SessionToolDigestAndMemoryRecall(t *testing.T) {
	repo := newTestRepository(t)
	reg := NewToolRegistry()
	if err := reg.Register(ToolDefinition{
		Schema:      ToolSpecSchema,
		Name:        "host_status",
		Description: "host status",
		ReadOnly:    true,
		TimeoutMS:   5000,
		InputSchema: MustJSONValue(map[string]any{"type": "object"}),
	}, func(ctx context.Context, args JSONValue) (JSONValue, error) {
		return MustJSONValue(map[string]any{"host": "prod-1", "cpu": 87}), nil
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var seenRequests []ModelRequest
	var callNum atomic.Int32
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			mu.Lock()
			seenRequests = append(seenRequests, req)
			mu.Unlock()
			switch callNum.Add(1) {
			case 1:
				return ModelResponse{
					ToolCalls:  []ToolCall{{ID: "h1", Name: "host_status", Arguments: MustJSONValue(map[string]any{})}},
					StopReason: "tool_calls",
				}, nil
			case 2:
				return ModelResponse{Content: "prod-1 CPU is 87%", StopReason: "stop"}, nil
			default:
				return ModelResponse{Content: "follow-up answered with prior tool digest", StopReason: "stop"}, nil
			}
		},
	}

	svc := NewService(repo, models, reg)
	svc.SetMemoryProvider(stubMemoryRecall{snippets: []string{"[user/preference] Always answer in concise Chinese"}})
	worker := NewWorker(repo, models, reg, WorkerConfig{ID: "v4-mem", LeaseDuration: time.Minute})
	ctx := tenant.WithContext(context.Background(), 46)

	def, _ := svc.CreateDefinition(ctx, 1, CreateDefinitionInput{AgentKey: "mem_agent", Name: "Memory Agent"})
	if _, err := svc.PublishVersion(ctx, def.ID, 1, PublishVersionInput{
		Instructions:   "ops assistant",
		ModelID:        1,
		Tools:          []string{"host_status"},
		MaxSteps:       8,
		MemoryEnabled:  true,
		TimeoutSeconds: 30,
	}); err != nil {
		t.Fatal(err)
	}

	run1, err := svc.CreateRun(ctx, def.ID, 1, CreateRunInput{Input: "check prod-1", CreateSession: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// Second turn in the same session should retain the tool digest from run1 AND recalled memories!
	run2, err := svc.CreateRun(ctx, def.ID, 1, CreateRunInput{Input: "is that normal?", SessionID: run1.Run.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	gotRun2, _ := svc.GetRun(ctx, run2.Run.ID)
	if gotRun2.Status != RunSucceeded {
		t.Fatalf("run2 status=%s err=%s", gotRun2.Status, gotRun2.ErrorMessage)
	}

	mu.Lock()
	defer mu.Unlock()
	lastReq := seenRequests[len(seenRequests)-1]
	if !strings.Contains(lastReq.Messages[0].Content, "<recalled_memories>") || !strings.Contains(lastReq.Messages[0].Content, "Always answer in concise Chinese") {
		t.Fatalf("expected recalled memories injected into system prompt, got: %s", lastReq.Messages[0].Content)
	}
	foundDigest := false
	for _, m := range lastReq.Messages {
		if m.Role == "assistant" && strings.Contains(m.Content, "[Prior tool results:") && strings.Contains(m.Content, "host_status") {
			foundDigest = true
			break
		}
	}
	if !foundDigest {
		t.Fatalf("expected prior tool digest in multi-turn session history, messages=%+v", lastReq.Messages)
	}
}

func TestKernelV4SubAgentDelegationHandoffDepthAndCascadeCancel(t *testing.T) {
	repo := newTestRepository(t)
	reg := NewToolRegistry()
	ctx := tenant.WithContext(context.Background(), 47)

	// Sub-agent A (specialist), Parent B (delegates & hands off to A), plus 4-deep chain for depth check.
	var models *recordingModelPort
	var parentID, childID uint64
	models = &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			sys := req.Messages[0].Content
			userMsg := req.Messages[len(req.Messages)-1]
			if strings.Contains(sys, "SPECIALIST") {
				return ModelResponse{Content: "specialist_result:" + userMsg.Content, StopReason: "stop"}, nil
			}
			if strings.Contains(sys, "DELEGATE_PARENT") {
				if userMsg.Role == "tool" {
					if !strings.Contains(userMsg.Content, "specialist_result:audit logs") {
						t.Fatalf("unexpected delegated child payload: %s", userMsg.Content)
					}
					return ModelResponse{Content: "parent_synthesized:" + userMsg.Content, StopReason: "stop"}, nil
				}
				return ModelResponse{
					ToolCalls: []ToolCall{{
						ID:        "del_1",
						Name:      SubAgentDelegateTool,
						Arguments: MustJSONValue(map[string]any{"agent_definition_id": childID, "input": "audit logs"}),
					}},
					StopReason: "tool_calls",
				}, nil
			}
			if strings.Contains(sys, "HANDOFF_PARENT") {
				return ModelResponse{
					ToolCalls: []ToolCall{{
						ID:        "ho_1",
						Name:      SubAgentHandoffTool,
						Arguments: MustJSONValue(map[string]any{"agent_definition_id": childID, "input": "take over ticket"}),
					}},
					StopReason: "tool_calls",
				}, nil
			}
			return ModelResponse{Content: "fallback", StopReason: "stop"}, nil
		},
	}

	svc := NewService(repo, models, reg)
	worker := NewWorker(repo, models, reg, WorkerConfig{ID: "v4-sub", LeaseDuration: time.Minute})

	childDef, err := svc.CreateDefinition(ctx, 1, CreateDefinitionInput{AgentKey: "spec_child", Name: "Specialist"})
	if err != nil {
		t.Fatal(err)
	}
	childID = childDef.ID
	if _, err := svc.PublishVersion(ctx, childDef.ID, 1, PublishVersionInput{
		Instructions: "SPECIALIST agent", ModelID: 1, MaxSteps: 5, TimeoutSeconds: 30,
	}); err != nil {
		t.Fatal(err)
	}

	parentDef, err := svc.CreateDefinition(ctx, 1, CreateDefinitionInput{AgentKey: "del_parent", Name: "Delegate Parent"})
	if err != nil {
		t.Fatal(err)
	}
	parentID = parentDef.ID
	_ = parentID
	if _, err := svc.PublishVersion(ctx, parentDef.ID, 1, PublishVersionInput{
		Instructions:     "DELEGATE_PARENT agent",
		ModelID:          1,
		MaxSteps:         8,
		AllowedSubAgents: []uint64{childDef.ID},
		TimeoutSeconds:   30,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Test durable delegate_agent roundtrip + Run Tree
	pRes, err := svc.CreateRun(ctx, parentDef.ID, 1, CreateRunInput{Input: "please audit"})
	if err != nil {
		t.Fatal(err)
	}
	// Step 1: parent spawns child & pauses in waiting_subagent
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("parent RunOnce #1: worked=%v err=%v", worked, err)
	}
	pDetails, _ := svc.GetRunDetails(ctx, pRes.Run.ID)
	if pDetails.Run.Status != RunWaitingSubAgent || len(pDetails.ChildRuns) != 1 {
		t.Fatalf("expected parent waiting_subagent with 1 child, got status=%s children=%+v", pDetails.Run.Status, pDetails.ChildRuns)
	}
	// Step 2: worker picks up child run, completes it, and atomically wakes parent -> queued
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("child RunOnce: worked=%v err=%v", worked, err)
	}
	pAfterChild, _ := svc.GetRun(ctx, pRes.Run.ID)
	if pAfterChild.Status != RunQueued {
		t.Fatalf("expected parent re-queued after child completion, got %s", pAfterChild.Status)
	}
	// Step 3: worker resumes parent & finishes
	if worked, err := worker.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("parent RunOnce #2: worked=%v err=%v", worked, err)
	}
	pFinal, _ := svc.GetRunDetails(ctx, pRes.Run.ID)
	if pFinal.Run.Status != RunSucceeded || !strings.Contains(pFinal.Run.Output, "parent_synthesized:") {
		t.Fatalf("expected parent succeeded with synthesized output, got status=%s out=%q", pFinal.Run.Status, pFinal.Run.Output)
	}
	if len(pFinal.ChildRuns) != 1 || pFinal.ChildRuns[0].Status != RunSucceeded {
		t.Fatalf("expected RunDetails.ChildRuns populated with succeeded child, got %+v", pFinal.ChildRuns)
	}

	// 2. Test handoff_agent fast-path (no extra parent LLM call after child finishes)
	hoDef, _ := svc.CreateDefinition(ctx, 1, CreateDefinitionInput{AgentKey: "ho_parent", Name: "Handoff Parent"})
	if _, err := svc.PublishVersion(ctx, hoDef.ID, 1, PublishVersionInput{
		Instructions: "HANDOFF_PARENT", ModelID: 1, MaxSteps: 8, AllowedSubAgents: []uint64{childDef.ID}, TimeoutSeconds: 30,
	}); err != nil {
		t.Fatal(err)
	}
	hoRes, err := svc.CreateRun(ctx, hoDef.ID, 1, CreateRunInput{Input: "route me"})
	if err != nil {
		t.Fatal(err)
	}
	callsBefore := len(models.requests)
	_, _ = worker.RunOnce(ctx) // parent spawns handoff child (1 LLM call)
	_, _ = worker.RunOnce(ctx) // child runs (1 LLM call)
	_, _ = worker.RunOnce(ctx) // parent completes directly from checkpoint without calling LLM!
	hoFinal, _ := svc.GetRun(ctx, hoRes.Run.ID)
	if hoFinal.Status != RunSucceeded || hoFinal.Output != "specialist_result:take over ticket" {
		t.Fatalf("expected handoff direct output, got status=%s out=%q", hoFinal.Status, hoFinal.Output)
	}
	if len(models.requests)-callsBefore != 2 {
		t.Fatalf("handoff fast-path expected 2 total LLM calls (parent+child), got %d", len(models.requests)-callsBefore)
	}

	// 3. Test cascade cancellation when parent is cancelled while waiting_subagent
	cancelParent, err := svc.CreateRun(ctx, parentDef.ID, 1, CreateRunInput{Input: "will cancel"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = worker.RunOnce(ctx) // spawns queued child & pauses parent
	midDetails, _ := svc.GetRunDetails(ctx, cancelParent.Run.ID)
	if midDetails.Run.Status != RunWaitingSubAgent || len(midDetails.ChildRuns) != 1 {
		t.Fatalf("expected waiting_subagent with 1 queued child")
	}
	childRunID := midDetails.ChildRuns[0].ID
	if _, err := svc.CancelRun(ctx, cancelParent.Run.ID); err != nil {
		t.Fatalf("CancelRun parent: %v", err)
	}
	cancelledParent, _ := svc.GetRun(ctx, cancelParent.Run.ID)
	cancelledChild, _ := svc.GetRun(ctx, childRunID)
	if cancelledParent.Status != RunCancelled || cancelledChild.Status != RunCancelled {
		t.Fatalf("expected cascade cancel for parent & child, got parent=%s child=%s", cancelledParent.Status, cancelledChild.Status)
	}

	// 4. Test max sub-agent nesting depth guard (depth >= 3 rejected cleanly)
	r0, err := svc.CreateRun(ctx, childDef.ID, 1, CreateRunInput{Input: "root"})
	if err != nil {
		t.Fatal(err)
	}
	_ = repo.db.WithContext(ctx).Model(&AgentRun{}).Where("id = ?", r0.Run.ID).Update("status", RunSucceeded).Error
	id0 := r0.Run.ID
	r1, err := svc.CreateRun(ctx, childDef.ID, 1, CreateRunInput{Input: "lvl1", ParentRunID: &id0})
	if err != nil {
		t.Fatal(err)
	}
	_ = repo.db.WithContext(ctx).Model(&AgentRun{}).Where("id = ?", r1.Run.ID).Update("status", RunSucceeded).Error
	id1 := r1.Run.ID
	r2, err := svc.CreateRun(ctx, childDef.ID, 1, CreateRunInput{Input: "lvl2", ParentRunID: &id1})
	if err != nil {
		t.Fatal(err)
	}
	_ = repo.db.WithContext(ctx).Model(&AgentRun{}).Where("id = ?", r2.Run.ID).Update("status", RunSucceeded).Error
	id2 := r2.Run.ID
	// Insert a depth-3 run directly linked to parent r2 (as SpawnSubAgentAndPauseParent would).
	pDefReloaded, err := svc.GetDefinition(ctx, parentDef.ID)
	if err != nil || pDefReloaded.LatestVersionID == nil {
		t.Fatalf("reload parent def: %+v err=%v", pDefReloaded, err)
	}
	pVer, err := repo.GetVersion(ctx, *pDefReloaded.LatestVersionID)
	if err != nil {
		t.Fatal(err)
	}
	cp3JSON, _ := NewJSONValue(NewCheckpoint("lvl3"))
	r3 := AgentRun{
		TenantID:          47,
		AgentDefinitionID: parentDef.ID,
		AgentVersionID:    pVer.ID,
		ParentRunID:       &id2,
		RequestedBy:       1,
		IdempotencyKey:    "depth-test-r3",
		RequestSHA256:     "depth-test-sha",
		Input:             "lvl3",
		Status:            RunQueued,
		MaxSteps:          5,
		TimeoutSeconds:    30,
		Checkpoint:        cp3JSON,
	}
	if err := repo.db.WithContext(ctx).Create(&r3).Error; err != nil {
		t.Fatal(err)
	}
	claimedR3, err := repo.ClaimNext(ctx, "depth-owner", time.Minute)
	if err != nil || claimedR3 == nil || claimedR3.ID != r3.ID {
		t.Fatalf("expected to claim depth-3 run %d, got %+v err=%v", r3.ID, claimedR3, err)
	}
	step3 := AgentStep{ID: 1, TenantID: 47, RunID: r3.ID, Ordinal: 1, Kind: StepKindSubAgent}
	tc3 := AgentToolCall{ID: 1, TenantID: 47, RunID: r3.ID, StepID: 1, ToolName: SubAgentDelegateTool}
	if _, err := repo.SpawnSubAgentAndPauseParent(ctx, *claimedR3, "depth-owner", step3, tc3, childDef.ID, "too deep", false); !errors.Is(err, ErrSubAgentDepthExceeded) {
		t.Fatalf("expected ErrSubAgentDepthExceeded at depth 3, got %v", err)
	}
}

func TestKernelV4LowLatencyWorkNotifierAndOTelSpans(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		otel.SetTracerProvider(prev)
		_ = tp.Shutdown(context.Background())
	})

	repo := newTestRepository(t)
	reg := NewToolRegistry()
	if err := reg.Register(ToolDefinition{
		Schema:      ToolSpecSchema,
		Name:        "ping_tool",
		Description: "ping",
		ReadOnly:    true,
		TimeoutMS:   5000,
		InputSchema: MustJSONValue(map[string]any{"type": "object"}),
	}, func(ctx context.Context, args JSONValue) (JSONValue, error) {
		return MustJSONValue(map[string]any{"pong": true}), nil
	}); err != nil {
		t.Fatal(err)
	}

	var turn atomic.Int32
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			if turn.Add(1) == 1 {
				return ModelResponse{
					ToolCalls: []ToolCall{{ID: "p1", Name: "ping_tool", Arguments: MustJSONValue(map[string]any{})}},
					Usage:     Usage{InputTokens: 120, OutputTokens: 30, CacheReadTokens: 80, Cost: 0.002},
					StopReason: "tool_calls",
				}, nil
			}
			return ModelResponse{
				Content:    "pong complete",
				Usage:      Usage{InputTokens: 140, OutputTokens: 20, Cost: 0.002},
				StopReason: "stop",
			}, nil
		},
	}

	notifier := NewLocalWorkNotifier()
	svc := NewService(repo, models, reg)
	svc.SetWorkNotifier(notifier)

	workerCtx, cancelWorker := context.WithCancel(context.Background())
	defer cancelWorker()
	worker := NewWorker(repo, models, reg, WorkerConfig{
		ID:            "v4-fast-wake",
		PollInterval:  30 * time.Second, // deliberately huge poll interval to prove WorkNotifier wakes immediately
		LeaseDuration: time.Minute,
		WorkNotifier:  notifier,
	})
	go worker.Run(workerCtx)

	// Allow worker to complete its initial poll and enter idle select.
	time.Sleep(40 * time.Millisecond)

	ctx := tenant.WithContext(context.Background(), 48)
	def, _ := svc.CreateDefinition(ctx, 1, CreateDefinitionInput{AgentKey: "wake_agent", Name: "Wake Agent"})
	if _, err := svc.PublishVersion(ctx, def.ID, 1, PublishVersionInput{
		Instructions: "ping", ModelID: 1, Tools: []string{"ping_tool"}, MaxSteps: 6, TimeoutSeconds: 30,
	}); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	res, err := svc.CreateRun(ctx, def.ID, 1, CreateRunInput{Input: "ping now"})
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		run, err := svc.GetRun(ctx, res.Run.ID)
		if err == nil && run.Status == RunSucceeded {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	elapsed := time.Since(start)
	finalRun, _ := svc.GetRun(ctx, res.Run.ID)
	if finalRun.Status != RunSucceeded {
		t.Fatalf("expected RunSucceeded via fast wakeup, got status=%s after %v", finalRun.Status, elapsed)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected sub-second wakeup despite 30s poll interval, took %v", elapsed)
	}

	// Verify OTel GenAI spans & semantic attributes.
	spans := exporter.GetSpans()
	seenNames := map[string]bool{}
	hasCacheAttr := false
	for _, sp := range spans {
		seenNames[sp.Name] = true
		for _, attr := range sp.Attributes {
			if string(attr.Key) == "gen_ai.usage.cache_read.input_tokens" && attr.Value.AsInt64() == 80 {
				hasCacheAttr = true
			}
		}
	}
	for _, want := range []string{"gen_ai.agent.run", "gen_ai.chat", "gen_ai.execute_tool"} {
		if !seenNames[want] {
			t.Fatalf("expected OTel GenAI span %q, got spans=%v", want, seenNames)
		}
	}
	if !hasCacheAttr {
		t.Fatalf("expected gen_ai.usage.cache_read.input_tokens=80 attribute in OTel spans")
	}
}
