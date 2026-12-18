package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

type streamingHandlerModelPort struct {
	chunks []string
}

func (streamingHandlerModelPort) Validate(context.Context, uint64, bool) error { return nil }
func (m streamingHandlerModelPort) Complete(context.Context, agentcore.ModelRequest) (agentcore.ModelResponse, error) {
	return agentcore.ModelResponse{Content: strings.Join(m.chunks, ""), StopReason: "stop"}, nil
}
func (m streamingHandlerModelPort) CompleteStream(_ context.Context, _ agentcore.ModelRequest, onDelta func(string)) (agentcore.ModelResponse, error) {
	for _, chunk := range m.chunks {
		if onDelta != nil {
			onDelta(chunk)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return agentcore.ModelResponse{Content: strings.Join(m.chunks, ""), StopReason: "stop"}, nil
}

func TestStreamAgentRunEventsEmitsModelDeltasAndPreservesEventIDs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env := newAgentHandlerTestEnv(t)
	hub := agentcore.NewRunStreamHub()
	env.service.SetStreamHub(hub)

	model := streamingHandlerModelPort{chunks: []string{"第一段", "第二段"}}
	worker := agentcore.NewWorker(env.repository, model, agentcore.NewToolRegistry(), agentcore.WorkerConfig{
		ID:            "sse-stream-worker",
		LeaseDuration: time.Minute,
		StreamHub:     hub,
	})

	created, err := env.service.CreateRun(env.ctx, env.definition.ID, 9, agentcore.CreateRunInput{
		Input: "stream me", CreateSession: true, IdempotencyKey: "sse-delta-1",
	})
	if err != nil {
		t.Fatalf("create run: %v", err)
	}

	handler := NewHandler(func(context.Context) StatusInfo { return StatusInfo{} }, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	handler.SetAgentService(env.service)
	router := gin.New()
	router.GET("/runs/:id/events", func(c *gin.Context) {
		c.Request = c.Request.WithContext(tenant.WithContext(c.Request.Context(), 7))
		c.Set("user_id", uint(9))
		handler.StreamAgentRunEvents(c)
	})

	go func() {
		time.Sleep(40 * time.Millisecond)
		_, _ = worker.RunOnce(context.Background())
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/runs/%d/events", created.Run.ID), nil).WithContext(ctx))

	body := recorder.Body.String()
	if !strings.Contains(body, "event: model.delta\n") || !strings.Contains(body, `"delta":"第一段"`) || !strings.Contains(body, `"delta":"第二段"`) {
		t.Fatalf("expected live model.delta SSE frames, got:\n%s", body)
	}
	if !strings.Contains(body, "event: done\n") {
		t.Fatalf("expected terminal done frame, got:\n%s", body)
	}
	// Ephemeral model.delta frames must NOT emit an id: line so Last-Event-ID
	// remains anchored solely on durable agent_run_events IDs.
	for _, frame := range strings.Split(body, "\n\n") {
		if strings.Contains(frame, "event: model.delta") && strings.Contains(frame, "id: ") {
			t.Fatalf("model.delta frame must not include SSE id header: %q", frame)
		}
	}
}

func TestAgentSessionsEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env := newAgentHandlerTestEnv(t)
	created, err := env.service.CreateRun(env.ctx, env.definition.ID, 9, agentcore.CreateRunInput{
		Input: "多轮会话首轮问题", CreateSession: true, IdempotencyKey: "sess-http-1",
	})
	if err != nil || created.Run.SessionID == nil {
		t.Fatalf("create run with session: %+v err=%v", created, err)
	}
	sessionID := *created.Run.SessionID

	handler := NewHandler(func(context.Context) StatusInfo { return StatusInfo{} }, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	handler.SetAgentService(env.service)
	router := gin.New()
	router.GET("/sessions", func(c *gin.Context) {
		c.Request = c.Request.WithContext(env.ctx)
		c.Set("user_id", uint(9))
		handler.ListAgentSessions(c)
	})
	router.GET("/sessions/:id", func(c *gin.Context) {
		c.Request = c.Request.WithContext(env.ctx)
		c.Set("user_id", uint(9))
		handler.GetAgentSession(c)
	})
	router.GET("/runs", func(c *gin.Context) {
		c.Request = c.Request.WithContext(env.ctx)
		c.Set("user_id", uint(9))
		handler.ListAgentRuns(c)
	})

	// List sessions
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/sessions?agent_id=%d", env.definition.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /sessions status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listPayload struct {
		Data struct {
			List  []agentcore.AgentSession `json:"list"`
			Total int64                    `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listPayload); err != nil {
		t.Fatal(err)
	}
	if listPayload.Data.Total != 1 || len(listPayload.Data.List) != 1 || listPayload.Data.List[0].ID != sessionID {
		t.Fatalf("unexpected sessions list: %+v", listPayload.Data)
	}

	// Get session detail
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/sessions/%d", sessionID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /sessions/:id status=%d body=%s", rec.Code, rec.Body.String())
	}
	var detailPayload struct {
		Data agentcore.SessionDetails `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detailPayload); err != nil {
		t.Fatal(err)
	}
	if detailPayload.Data.Session.ID != sessionID || len(detailPayload.Data.Runs) != 1 || detailPayload.Data.Runs[0].ID != created.Run.ID {
		t.Fatalf("unexpected session detail: %+v", detailPayload.Data)
	}

	// Filter runs by session_id
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/runs?session_id=%d", sessionID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /runs?session_id status=%d body=%s", rec.Code, rec.Body.String())
	}
	var runsPayload struct {
		Data struct {
			List  []agentcore.AgentRun `json:"list"`
			Total int64                `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &runsPayload); err != nil {
		t.Fatal(err)
	}
	if runsPayload.Data.Total != 1 || len(runsPayload.Data.List) != 1 || runsPayload.Data.List[0].ID != created.Run.ID {
		t.Fatalf("unexpected runs by session: %+v", runsPayload.Data)
	}

	// Malformed session_id rejected with 400
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs?session_id=bad", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed session_id status=%d, want 400", rec.Code)
	}
}
