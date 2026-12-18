package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

func TestAgentIntraTenantOwnerIsolation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env := newAgentHandlerTestEnv(t)

	// User 9 creates a session and a run inside tenant 7.
	createdA, err := env.service.CreateRun(env.ctx, env.definition.ID, 9, agentcore.CreateRunInput{
		Input:          "user9 private financial data",
		CreateSession:  true,
		IdempotencyKey: "owner-iso-user9",
	})
	if err != nil || createdA.Run.SessionID == nil {
		t.Fatalf("create run user9: %+v err=%v", createdA, err)
	}
	sessionAID := *createdA.Run.SessionID

	// Complete User 9's run so we can also test parent_run_id hijacking.
	worker := agentcore.NewWorker(env.repository, handlerModelPort{}, agentcore.NewToolRegistry(), agentcore.WorkerConfig{ID: "iso-worker"})
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("worker run once: %v", err)
	}
	// Also create a queued run owned by User 9 to test Cancel isolation.
	queuedA, err := env.service.CreateRun(env.ctx, env.definition.ID, 9, agentcore.CreateRunInput{
		Input:          "user9 queued run",
		IdempotencyKey: "owner-iso-user9-queued",
	})
	if err != nil {
		t.Fatalf("create queued run user9: %v", err)
	}

	handler := NewHandler(func(context.Context) StatusInfo { return StatusInfo{} }, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	handler.SetAgentService(env.service)

	buildRouter := func(userID uint, roleCodes []string) *gin.Engine {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(tenant.WithContext(c.Request.Context(), 7))
			if userID > 0 {
				c.Set("user_id", userID)
			}
			if len(roleCodes) > 0 {
				c.Set(authz.RoleCodesContextKey, roleCodes)
			}
			c.Next()
		})
		r.POST("/agents/:id/runs", handler.CreateAgentRun)
		r.GET("/runs", handler.ListAgentRuns)
		r.GET("/runs/:id", handler.GetAgentRun)
		r.POST("/runs/:id/cancel", handler.CancelAgentRun)
		r.GET("/runs/:id/events", handler.StreamAgentRunEvents)
		r.GET("/sessions", handler.ListAgentSessions)
		r.GET("/sessions/:id", handler.GetAgentSession)
		r.GET("/approvals", handler.ListAgentApprovals)
		return r
	}

	// Same-tenant User 10 (ordinary non-admin user -> DataScopeSelf fail-closed).
	user10Router := buildRouter(10, nil)

	// 1. User 10 must NOT see User 9's runs in ListAgentRuns.
	rec := httptest.NewRecorder()
	user10Router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("user10 GET /runs = %d %s", rec.Code, rec.Body.String())
	}
	var listRuns struct {
		Data struct {
			List  []agentcore.AgentRun `json:"list"`
			Total int64                `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listRuns); err != nil {
		t.Fatal(err)
	}
	if listRuns.Data.Total != 0 || len(listRuns.Data.List) != 0 {
		t.Fatalf("user10 saw other user's runs: %+v", listRuns.Data)
	}

	// 2. User 10 must get 404 on GetAgentRun, StreamAgentRunEvents, CancelAgentRun, GetAgentSession.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, fmt.Sprintf("/runs/%d", createdA.Run.ID)},
		{http.MethodGet, fmt.Sprintf("/runs/%d/events", createdA.Run.ID)},
		{http.MethodPost, fmt.Sprintf("/runs/%d/cancel", queuedA.Run.ID)},
		{http.MethodGet, fmt.Sprintf("/sessions/%d", sessionAID)},
	} {
		rec = httptest.NewRecorder()
		user10Router.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("user10 %s %s = %d %s, want 404", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 3. User 10 must NOT see User 9's session in ListAgentSessions.
	rec = httptest.NewRecorder()
	user10Router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sessions", nil))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "user9 private financial data") {
		t.Fatalf("user10 GET /sessions leaked user9 session: %d %s", rec.Code, rec.Body.String())
	}

	// 4. User 10 must NOT hijack User 9's session_id or parent_run_id via CreateAgentRun.
	for _, body := range []string{
		fmt.Sprintf(`{"input":"hijack session","session_id":%d}`, sessionAID),
		fmt.Sprintf(`{"input":"hijack parent","parent_run_id":%d}`, createdA.Run.ID),
	} {
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/agents/%d/runs", env.definition.ID), strings.NewReader(body))
		req.Header.Set("Idempotency-Key", "hijack-"+body)
		rec = httptest.NewRecorder()
		user10Router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("user10 hijack %s = %d %s, want 404", body, rec.Code, rec.Body.String())
		}
	}

	// Verify User 9's queued run is STILL queued (not cancelled by User 10).
	stillQueued, err := env.service.GetRun(env.ctx, queuedA.Run.ID)
	if err != nil || stillQueued.Status != agentcore.RunQueued {
		t.Fatalf("user9 run status changed unexpectedly: %+v err=%v", stillQueued, err)
	}

	// 5. Missing user_id context fails closed with 401.
	noUserRouter := buildRouter(0, nil)
	rec = httptest.NewRecorder()
	noUserRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /runs = %d, want 401", rec.Code)
	}

	// 6. Owner User 9 CAN read their own run & session.
	user9Router := buildRouter(9, nil)
	rec = httptest.NewRecorder()
	user9Router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/runs/%d", createdA.Run.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("owner user9 GET /runs/:id = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// 7. Tenant Admin (role code "admin" -> DataScopeAll) CAN read and cancel within tenant.
	adminRouter := buildRouter(1, []string{"admin"})
	rec = httptest.NewRecorder()
	adminRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/runs/%d", createdA.Run.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("admin GET /runs/:id = %d %s, want 200", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	adminRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/runs/%d/cancel", queuedA.Run.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("admin POST /runs/:id/cancel = %d %s, want 200", rec.Code, rec.Body.String())
	}
}
