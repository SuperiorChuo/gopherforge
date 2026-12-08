package agentcore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

type recordingModelPort struct {
	requests []ModelRequest
	reply    func(req ModelRequest) (ModelResponse, error)
}

func (m *recordingModelPort) Validate(context.Context, uint64, bool) error { return nil }

func (m *recordingModelPort) Complete(_ context.Context, request ModelRequest) (ModelResponse, error) {
	m.requests = append(m.requests, request)
	if m.reply != nil {
		return m.reply(request)
	}
	return ModelResponse{Content: "ack", StopReason: "stop"}, nil
}

func TestMultiTurnSessionContextAndIdempotency(t *testing.T) {
	repo := newTestRepository(t)
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			last := req.Messages[len(req.Messages)-1].Content
			return ModelResponse{Content: "reply:" + last, StopReason: "stop"}, nil
		},
	}
	tools := NewToolRegistry()
	svc := NewService(repo, models, tools)
	worker := NewWorker(repo, models, tools, WorkerConfig{ID: "worker-session", LeaseDuration: time.Minute})

	ctx := tenant.WithContext(context.Background(), 11)
	def, err := svc.CreateDefinition(ctx, 5, CreateDefinitionInput{AgentKey: "session_bot", Name: "Session Bot"})
	if err != nil {
		t.Fatalf("create definition: %v", err)
	}
	if _, err := svc.PublishVersion(ctx, def.ID, 5, PublishVersionInput{
		Instructions: "you remember prior turns", ModelID: 1, MaxSteps: 4, TimeoutSeconds: 60,
	}); err != nil {
		t.Fatalf("publish version: %v", err)
	}

	// Turn 1 with CreateSession=true
	turn1, err := svc.CreateRun(ctx, def.ID, 5, CreateRunInput{
		Input: "我是张三", CreateSession: true, IdempotencyKey: "turn-1",
	})
	if err != nil {
		t.Fatalf("turn 1 create: %v", err)
	}
	if turn1.Reused || turn1.Run.SessionID == nil || *turn1.Run.SessionID == 0 {
		t.Fatalf("expected new session on turn 1, got %+v", turn1.Run)
	}
	sessionID := *turn1.Run.SessionID

	// Retrying turn 1 with same Idempotency-Key & CreateSession=true must reuse cleanly.
	retry1, err := svc.CreateRun(ctx, def.ID, 5, CreateRunInput{
		Input: "我是张三", CreateSession: true, IdempotencyKey: "turn-1",
	})
	if err != nil || !retry1.Reused || retry1.Run.ID != turn1.Run.ID {
		t.Fatalf("expected idempotent reuse of turn 1, got reused=%v err=%v", retry1, err)
	}

	// Conflicting CreateSession=false with same Idempotency-Key must reject.
	if _, err := svc.CreateRun(ctx, def.ID, 5, CreateRunInput{
		Input: "我是张三", CreateSession: false, IdempotencyKey: "turn-1",
	}); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}

	// Overlapping active run in same session must be rejected with ErrConflict.
	if _, err := svc.CreateRun(ctx, def.ID, 5, CreateRunInput{
		Input: "并发第二轮", SessionID: &sessionID, IdempotencyKey: "turn-concurrent",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict for active session run, got %v", err)
	}

	// Execute turn 1 via worker.
	if processed, err := worker.RunOnce(context.Background()); err != nil || !processed {
		t.Fatalf("worker turn 1 processed=%v err=%v", processed, err)
	}

	// Turn 2 in same session should inherit [system, user1, assistant1, user2].
	turn2, err := svc.CreateRun(ctx, def.ID, 5, CreateRunInput{
		Input: "我叫什么？", SessionID: &sessionID, IdempotencyKey: "turn-2",
	})
	if err != nil {
		t.Fatalf("turn 2 create: %v", err)
	}
	if turn2.Run.SessionID == nil || *turn2.Run.SessionID != sessionID {
		t.Fatalf("turn 2 session_id mismatch: %+v", turn2.Run.SessionID)
	}
	if turn2.Run.ParentRunID == nil || *turn2.Run.ParentRunID != turn1.Run.ID {
		t.Fatalf("turn 2 parent_run_id mismatch: %+v", turn2.Run.ParentRunID)
	}

	// Idempotent retry of turn 2 with same session_id succeeds.
	retry2, err := svc.CreateRun(ctx, def.ID, 5, CreateRunInput{
		Input: "我叫什么？", SessionID: &sessionID, IdempotencyKey: "turn-2",
	})
	if err != nil || !retry2.Reused || retry2.Run.ID != turn2.Run.ID {
		t.Fatalf("expected idempotent reuse of turn 2, got %+v err=%v", retry2, err)
	}

	if processed, err := worker.RunOnce(context.Background()); err != nil || !processed {
		t.Fatalf("worker turn 2 processed=%v err=%v", processed, err)
	}

	// Verify model received full multi-turn conversation history on turn 2.
	if len(models.requests) != 2 {
		t.Fatalf("model requests = %d, want 2", len(models.requests))
	}
	msgs := models.requests[1].Messages
	if len(msgs) != 4 ||
		msgs[0].Role != "system" ||
		msgs[1].Role != "user" || msgs[1].Content != "我是张三" ||
		msgs[2].Role != "assistant" || msgs[2].Content != "reply:我是张三" ||
		msgs[3].Role != "user" || msgs[3].Content != "我叫什么？" {
		t.Fatalf("unexpected multi-turn messages: %+v", msgs)
	}

	// Verify RunDetails includes Session and SessionRuns.
	details, err := svc.GetRunDetails(ctx, turn2.Run.ID)
	if err != nil {
		t.Fatalf("get run details: %v", err)
	}
	if details.Session == nil || details.Session.ID != sessionID || details.Session.TurnCount != 2 {
		t.Fatalf("unexpected details.Session: %+v", details.Session)
	}
	if len(details.SessionRuns) != 2 || details.SessionRuns[0].ID != turn1.Run.ID || details.SessionRuns[1].ID != turn2.Run.ID {
		t.Fatalf("unexpected details.SessionRuns: %+v", details.SessionRuns)
	}

	// Cross-tenant session isolation.
	otherTenantCtx := tenant.WithContext(context.Background(), 99)
	if _, err := svc.GetSessionDetails(otherTenantCtx, sessionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant GetSessionDetails = %v, want ErrNotFound", err)
	}
	otherDef, err := svc.CreateDefinition(ctx, 5, CreateDefinitionInput{AgentKey: "other_bot", Name: "Other Bot"})
	if err != nil {
		t.Fatalf("create other definition: %v", err)
	}
	if _, err := svc.PublishVersion(ctx, otherDef.ID, 5, PublishVersionInput{
		Instructions: "other", ModelID: 1, MaxSteps: 4, TimeoutSeconds: 60,
	}); err != nil {
		t.Fatalf("publish other version: %v", err)
	}
	if _, err := svc.CreateRun(ctx, otherDef.ID, 5, CreateRunInput{
		Input: "cross-agent hijack", SessionID: &sessionID, IdempotencyKey: "hijack-1",
	}); !errors.Is(err, ErrValidation) {
		t.Fatalf("cross-agent session reuse = %v, want ErrValidation", err)
	}
}

func TestContinueFromLegacySingleTurnViaParentRunID(t *testing.T) {
	repo := newTestRepository(t)
	models := &recordingModelPort{
		reply: func(req ModelRequest) (ModelResponse, error) {
			return ModelResponse{Content: "ans:" + req.Messages[len(req.Messages)-1].Content, StopReason: "stop"}, nil
		},
	}
	svc := NewService(repo, models, NewToolRegistry())
	worker := NewWorker(repo, models, NewToolRegistry(), WorkerConfig{ID: "worker-parent", LeaseDuration: time.Minute})

	ctx := tenant.WithContext(context.Background(), 12)
	def, err := svc.CreateDefinition(ctx, 5, CreateDefinitionInput{AgentKey: "legacy_bot", Name: "Legacy Bot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishVersion(ctx, def.ID, 5, PublishVersionInput{
		Instructions: "sys", ModelID: 1, MaxSteps: 4, TimeoutSeconds: 60,
	}); err != nil {
		t.Fatal(err)
	}

	legacy, err := svc.CreateRun(ctx, def.ID, 5, CreateRunInput{Input: "第一问", IdempotencyKey: "legacy-1"})
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Run.SessionID != nil {
		t.Fatalf("legacy run should not have session_id, got %+v", legacy.Run.SessionID)
	}
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	parentID := legacy.Run.ID
	followUp, err := svc.CreateRun(ctx, def.ID, 5, CreateRunInput{
		Input: "追问一下", ParentRunID: &parentID, CreateSession: true, IdempotencyKey: "followup-1",
	})
	if err != nil {
		t.Fatalf("followUp create: %v", err)
	}
	if followUp.Run.SessionID == nil || followUp.Run.ParentRunID == nil || *followUp.Run.ParentRunID != parentID {
		t.Fatalf("unexpected followUp links: session=%v parent=%v", followUp.Run.SessionID, followUp.Run.ParentRunID)
	}
	cp, err := followUp.Run.DecodeCheckpoint()
	if err != nil {
		t.Fatalf("decode checkpoint: %v", err)
	}
	if len(cp.Messages) != 4 || cp.Messages[1].Content != "第一问" || cp.Messages[2].Content != "ans:第一问" || cp.Messages[3].Content != "追问一下" {
		t.Fatalf("unexpected parent-seeded checkpoint: %+v", cp.Messages)
	}
}

func TestTrimSessionTurnsRespectsByteBudget(t *testing.T) {
	turns := []sessionTurn{
		{user: strings.Repeat("a", 50_000), assistant: strings.Repeat("b", 50_000)},
		{user: strings.Repeat("c", 50_000), assistant: strings.Repeat("d", 50_000)},
		{user: "newest-q", assistant: "newest-a"},
	}
	trimmed := trimSessionTurns(turns, maxSessionHistoryBytes)
	if len(trimmed) != 2 {
		t.Fatalf("trimmed len = %d, want 2 (newest two turns)", len(trimmed))
	}
	if trimmed[0].user != turns[1].user || trimmed[1].user != "newest-q" {
		t.Fatalf("trimmed did not keep newest turns: %+v", trimmed)
	}
}
