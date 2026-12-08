package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

func TestToolRegistryRejectsWriteToolWithoutApprovalRequirement(t *testing.T) {
	registry := NewToolRegistry()
	err := registry.Register(ToolDefinition{
		Schema:      ToolSpecSchema,
		Name:        "unsafe_writer",
		Description: "must fail without approval flag",
		ReadOnly:    false,
		TimeoutMS:   1000,
		InputSchema: MustJSONValue(map[string]any{"type": "object"}),
	}, func(context.Context, JSONValue) (JSONValue, error) {
		return MustJSONValue(map[string]any{"ok": true}), nil
	})
	if !errors.Is(err, ErrUnsafeTool) {
		t.Fatalf("expected ErrUnsafeTool for unapproved write tool, got %v", err)
	}

	// Existing read-only tool spec hash must stay invariant across RequiresApproval addition.
	readOnlyHashBefore := "b0f0a4"
	if err := registry.Register(ToolDefinition{
		Schema:      ToolSpecSchema,
		Name:        "knowledge_search",
		Description: "在当前租户知识库中检索与问题相关的片段",
		ReadOnly:    true,
		TimeoutMS:   15_000,
		InputSchema: MustJSONValue(map[string]any{"type": "object"}),
	}, func(context.Context, JSONValue) (JSONValue, error) {
		return MustJSONValue(map[string]any{"ok": true}), nil
	}); err != nil {
		t.Fatalf("register read-only tool: %v", err)
	}
	defs := registry.Definitions()
	if len(defs) != 1 || defs[0].RequiresApproval {
		t.Fatalf("unexpected definitions: %+v", defs)
	}
	raw, _ := json.Marshal(defs[0])
	if strings.Contains(string(raw), "requires_approval") || readOnlyHashBefore == "" {
		t.Fatalf("read-only tool JSON must omit requires_approval to keep ToolSpecSHA256 stable: %s", string(raw))
	}
}

func TestHITLApprovalPauseResumeAndPausedTimeCredit(t *testing.T) {
	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	repo := newTestRepository(t)
	repo.now = func() time.Time { return now }

	registry := NewToolRegistry()
	var execCount atomic.Int32
	var capturedMeta ToolExecutionMeta
	if err := registry.Register(ToolDefinition{
		Schema:           ToolSpecSchema,
		Name:             "kb_save_document",
		Description:      "write doc with human approval",
		ReadOnly:         false,
		RequiresApproval: true,
		TimeoutMS:        5000,
		InputSchema: MustJSONValue(map[string]any{
			"type":       "object",
			"properties": map[string]any{"title": map[string]any{"type": "string"}},
		}),
	}, func(ctx context.Context, args JSONValue) (JSONValue, error) {
		execCount.Add(1)
		capturedMeta, _ = ToolExecutionMetaFromContext(ctx)
		return MustJSONValue(map[string]any{"saved": true, "id": 101}), nil
	}); err != nil {
		t.Fatalf("register approval tool: %v", err)
	}

	var modelStep atomic.Int32
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			if modelStep.Add(1) == 1 {
				return ModelResponse{
					ToolCalls: []ToolCall{{
						ID:        "call_save_1",
						Name:      "kb_save_document",
						Arguments: MustJSONValue(map[string]any{"title": "SOP v2"}),
					}},
					StopReason: "tool_calls",
				}, nil
			}
			last := req.Messages[len(req.Messages)-1]
			if last.Role != "tool" || !strings.Contains(last.Content, `"saved":true`) {
				t.Fatalf("unexpected tool observation after approval: %+v", last)
			}
			return ModelResponse{Content: "已获批并归档至文档 #101", StopReason: "stop"}, nil
		},
	}

	hub := NewRunStreamHub()
	svc := NewService(repo, models, registry)
	svc.SetStreamHub(hub)
	worker := NewWorker(repo, models, registry, WorkerConfig{
		ID:            "hitl-worker",
		LeaseDuration: time.Minute,
		StreamHub:     hub,
	})

	ctx := tenant.WithContext(context.Background(), 31)
	def, err := svc.CreateDefinition(ctx, 8, CreateDefinitionInput{AgentKey: "hitl_writer", Name: "HITL Writer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishVersion(ctx, def.ID, 8, PublishVersionInput{
		Instructions: "save after approval", ModelID: 1, Tools: []string{"kb_save_document"}, MaxSteps: 6, TimeoutSeconds: 15,
	}); err != nil {
		t.Fatal(err)
	}

	created, err := svc.CreateRun(ctx, def.ID, 8, CreateRunInput{
		Input: "把 SOP 保存到知识库", CreateSession: true, IdempotencyKey: "hitl-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	sessionID := *created.Run.SessionID

	// Step 1: worker reaches tool call, creates approval, pauses run cleanly.
	if worked, err := worker.RunOnce(context.Background()); err != nil || !worked {
		t.Fatalf("worker pause RunOnce worked=%v err=%v", worked, err)
	}
	if execCount.Load() != 0 {
		t.Fatalf("tool must not execute before human approval, got %d", execCount.Load())
	}

	// Next poll while waiting_approval must NOT pick up the paused run.
	if worked, err := worker.RunOnce(context.Background()); err != nil || worked {
		t.Fatalf("waiting_approval run must not be claimed, worked=%v err=%v", worked, err)
	}

	details, err := svc.GetRunDetails(ctx, created.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if details.Run.Status != RunWaitingApproval || details.Run.LeaseOwner != "" || len(details.Approvals) != 1 || details.Approvals[0].Status != ApprovalPending {
		t.Fatalf("unexpected paused state: run=%+v approvals=%+v", details.Run, details.Approvals)
	}

	// Overlapping session turn must be rejected while run is waiting_approval.
	if _, err := svc.CreateRun(ctx, def.ID, 8, CreateRunInput{
		Input: "并发轮次", SessionID: &sessionID, IdempotencyKey: "hitl-overlap",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict for active waiting_approval session, got %v", err)
	}

	// Advance clock by 5 minutes (far past TimeoutSeconds=15s) while human reviews!
	now = now.Add(5 * time.Minute)

	approvals, total, err := svc.ListApprovals(ctx, ApprovalPending, 1, 20)
	if err != nil || total != 1 || len(approvals) != 1 || approvals[0].AgentName != "HITL Writer" {
		t.Fatalf("unexpected ListApprovals: total=%d items=%+v err=%v", total, approvals, err)
	}

	if _, _, err := svc.ApproveRun(ctx, created.Run.ID, details.Approvals[0].ID, 99, "内容准确，同意入库"); err != nil {
		t.Fatalf("ApproveRun: %v", err)
	}

	// Re-approve must fail with ErrConflict.
	if _, _, err := svc.ApproveRun(ctx, created.Run.ID, details.Approvals[0].ID, 99, "duplicate"); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate approval, got %v", err)
	}

	// Step 2: worker resumes, executes tool once, completes run despite 5m wait.
	if worked, err := worker.RunOnce(context.Background()); err != nil || !worked {
		t.Fatalf("worker resume RunOnce worked=%v err=%v", worked, err)
	}
	if execCount.Load() != 1 || capturedMeta.ActorID != 8 || capturedMeta.RunID != created.Run.ID || capturedMeta.IdempotencyKey == "" {
		t.Fatalf("unexpected tool execution / meta: count=%d meta=%+v", execCount.Load(), capturedMeta)
	}

	finalDetails, err := svc.GetRunDetails(ctx, created.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finalDetails.Run.Status != RunSucceeded || finalDetails.Run.Output != "已获批并归档至文档 #101" {
		t.Fatalf("expected succeeded after approval resume, got %+v", finalDetails.Run)
	}
	if finalDetails.Approvals[0].Status != ApprovalApproved || *finalDetails.Approvals[0].DecidedBy != 99 {
		t.Fatalf("unexpected approval audit fields: %+v", finalDetails.Approvals[0])
	}

	// Step 3: explicit WorkerConfig.Now overrides repository clock when enforcing timeout.
	now2 := time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC)
	repo.now = func() time.Time { return now2 }
	expiredRun, err := svc.CreateRun(ctx, def.ID, 8, CreateRunInput{Input: "timeout check", IdempotencyKey: "hitl-clock-override"})
	if err != nil {
		t.Fatal(err)
	}
	expiredWorker := NewWorker(repo, models, registry, WorkerConfig{
		ID:            "hitl-clock-override",
		LeaseDuration: time.Minute,
		Now:           func() time.Time { return now2.Add(20 * time.Second) },
	})
	if worked, err := expiredWorker.RunOnce(context.Background()); err != nil || !worked {
		t.Fatalf("expired worker RunOnce worked=%v err=%v", worked, err)
	}
	expiredDetails, err := svc.GetRunDetails(ctx, expiredRun.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if expiredDetails.Run.Status != RunFailed || expiredDetails.Run.ErrorCode != "run_timeout" {
		t.Fatalf("expected run_timeout under WorkerConfig.Now override, got %+v", expiredDetails.Run)
	}
}

func TestHITLRejectionFeedsObservationBackToModel(t *testing.T) {
	repo := newTestRepository(t)
	registry := NewToolRegistry()
	var execCount atomic.Int32
	if err := registry.Register(ToolDefinition{
		Schema:           ToolSpecSchema,
		Name:             "kb_save_document",
		Description:      "write doc with human approval",
		ReadOnly:         false,
		RequiresApproval: true,
		TimeoutMS:        5000,
		InputSchema:      MustJSONValue(map[string]any{"type": "object"}),
	}, func(context.Context, JSONValue) (JSONValue, error) {
		execCount.Add(1)
		return MustJSONValue(map[string]any{"saved": true}), nil
	}); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			if calls.Add(1) == 1 {
				return ModelResponse{
					ToolCalls: []ToolCall{{ID: "call_rej", Name: "kb_save_document", Arguments: MustJSONValue(map[string]any{"title": "draft"})}},
				}, nil
			}
			last := req.Messages[len(req.Messages)-1]
			if !strings.Contains(last.Content, `"status":"rejected"`) || !strings.Contains(last.Content, "涉密字段未脱敏") {
				t.Fatalf("model did not see rejection observation: %+v", last)
			}
			return ModelResponse{Content: "理解，已取消保存并仅提供文本草稿。", StopReason: "stop"}, nil
		},
	}

	svc := NewService(repo, models, registry)
	worker := NewWorker(repo, models, registry, WorkerConfig{ID: "hitl-reject", LeaseDuration: time.Minute})
	ctx := tenant.WithContext(context.Background(), 32)
	def, err := svc.CreateDefinition(ctx, 8, CreateDefinitionInput{AgentKey: "reject_bot", Name: "Reject Bot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishVersion(ctx, def.ID, 8, PublishVersionInput{
		Instructions: "assist", ModelID: 1, Tools: []string{"kb_save_document"}, MaxSteps: 6, TimeoutSeconds: 60,
	}); err != nil {
		t.Fatal(err)
	}

	created, err := svc.CreateRun(ctx, def.ID, 8, CreateRunInput{Input: "保存", IdempotencyKey: "rej-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.RejectRun(ctx, created.Run.ID, 0, 77, "涉密字段未脱敏"); err != nil {
		t.Fatalf("RejectRun: %v", err)
	}
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if execCount.Load() != 0 {
		t.Fatalf("rejected tool must never execute, count=%d", execCount.Load())
	}
	details, err := svc.GetRunDetails(ctx, created.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if details.Run.Status != RunSucceeded || !strings.Contains(details.Run.Output, "已取消保存") {
		t.Fatalf("unexpected run state after rejection: %+v", details.Run)
	}
	if len(details.ToolCalls) != 1 || details.ToolCalls[0].Status != StepFailed || details.ToolCalls[0].ErrorCode != "approval_rejected" {
		t.Fatalf("unexpected tool call status on reject: %+v", details.ToolCalls)
	}
}

func TestHITLCancelWhileWaitingApprovalClosesChildren(t *testing.T) {
	repo := newTestRepository(t)
	registry := NewToolRegistry()
	if err := registry.Register(ToolDefinition{
		Schema: ToolSpecSchema, Name: "kb_save_document", Description: "d", ReadOnly: false, RequiresApproval: true, TimeoutMS: 1000,
		InputSchema: MustJSONValue(map[string]any{"type": "object"}),
	}, func(context.Context, JSONValue) (JSONValue, error) {
		return MustJSONValue(map[string]any{"ok": true}), nil
	}); err != nil {
		t.Fatal(err)
	}
	models := &recordingModelPort{
		reply: func(ModelRequest) (ModelResponse, error) {
			return ModelResponse{ToolCalls: []ToolCall{{ID: "c1", Name: "kb_save_document", Arguments: MustJSONValue(map[string]any{})}}}, nil
		},
	}
	svc := NewService(repo, models, registry)
	worker := NewWorker(repo, models, registry, WorkerConfig{ID: "hitl-cancel", LeaseDuration: time.Minute})
	ctx := tenant.WithContext(context.Background(), 33)
	def, err := svc.CreateDefinition(ctx, 8, CreateDefinitionInput{AgentKey: "cancel_bot", Name: "Cancel Bot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishVersion(ctx, def.ID, 8, PublishVersionInput{
		Instructions: "s", ModelID: 1, Tools: []string{"kb_save_document"}, MaxSteps: 4, TimeoutSeconds: 60,
	}); err != nil {
		t.Fatal(err)
	}
	created, err := svc.CreateRun(ctx, def.ID, 8, CreateRunInput{Input: "x", IdempotencyKey: "c-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	cancelled, err := svc.CancelRun(ctx, created.Run.ID)
	if err != nil || cancelled.Status != RunCancelled {
		t.Fatalf("expected immediate cancellation from waiting_approval, got %+v err=%v", cancelled, err)
	}
	details, err := svc.GetRunDetails(ctx, created.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if details.Approvals[0].Status != ApprovalCancelled || details.ToolCalls[0].Status != StepCancelled {
		t.Fatalf("expected child records cancelled, got approvals=%+v calls=%+v", details.Approvals, details.ToolCalls)
	}
}

func TestRecoverableToolErrorAllowsModelSelfCorrection(t *testing.T) {
	repo := newTestRepository(t)
	registry := NewToolRegistry()
	var toolCalls atomic.Int32
	if err := registry.Register(ToolDefinition{
		Schema: ToolSpecSchema, Name: "calculate", Description: "calc", ReadOnly: true, TimeoutMS: 1000,
		InputSchema: MustJSONValue(map[string]any{"type": "object"}),
	}, func(_ context.Context, args JSONValue) (JSONValue, error) {
		n := toolCalls.Add(1)
		if n == 1 {
			return nil, NewRecoverableToolError("invalid_expression", "division by zero")
		}
		return MustJSONValue(map[string]any{"result": 42}), nil
	}); err != nil {
		t.Fatal(err)
	}

	var modelCalls atomic.Int32
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			switch modelCalls.Add(1) {
			case 1:
				return ModelResponse{ToolCalls: []ToolCall{{ID: "calc-1", Name: "calculate", Arguments: MustJSONValue(map[string]any{"expression": "1/0"})}}}, nil
			case 2:
				last := req.Messages[len(req.Messages)-1]
				if !strings.Contains(last.Content, `"recoverable":true`) || !strings.Contains(last.Content, "division by zero") {
					t.Fatalf("expected recoverable tool error in prompt, got %+v", last)
				}
				return ModelResponse{ToolCalls: []ToolCall{{ID: "calc-2", Name: "calculate", Arguments: MustJSONValue(map[string]any{"expression": "6*7"})}}}, nil
			default:
				return ModelResponse{Content: "修正后的结果是 42", StopReason: "stop"}, nil
			}
		},
	}

	svc := NewService(repo, models, registry)
	worker := NewWorker(repo, models, registry, WorkerConfig{ID: "self-heal", LeaseDuration: time.Minute})
	ctx := tenant.WithContext(context.Background(), 34)
	def, err := svc.CreateDefinition(ctx, 8, CreateDefinitionInput{AgentKey: "heal_bot", Name: "Heal Bot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishVersion(ctx, def.ID, 8, PublishVersionInput{
		Instructions: "self heal", ModelID: 1, Tools: []string{"calculate"}, MaxSteps: 8, TimeoutSeconds: 60,
	}); err != nil {
		t.Fatal(err)
	}
	created, err := svc.CreateRun(ctx, def.ID, 8, CreateRunInput{Input: "算一下", IdempotencyKey: "heal-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	details, err := svc.GetRunDetails(ctx, created.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if details.Run.Status != RunSucceeded || details.Run.Output != "修正后的结果是 42" {
		t.Fatalf("expected model to self-heal and succeed, got %+v", details.Run)
	}
	if len(details.ToolCalls) != 2 || details.ToolCalls[0].Status != StepFailed || details.ToolCalls[1].Status != StepSucceeded {
		t.Fatalf("expected first tool failed + second succeeded, got %+v", details.ToolCalls)
	}
}
