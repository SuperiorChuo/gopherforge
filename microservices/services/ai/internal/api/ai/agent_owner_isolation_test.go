package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	identityv1 "github.com/go-admin-kit/services/api/gen/identity/v1"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	sharedmodel "github.com/go-admin-kit/services/shared/pkg/model"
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

type stubUserWithRolesStore struct {
	users map[uint]*sharedmodel.User
}

func (s stubUserWithRolesStore) GetUserWithRolesContext(_ context.Context, id uint) (*sharedmodel.User, error) {
	if u, ok := s.users[id]; ok {
		return u, nil
	}
	return nil, errors.New("user not found")
}

type stubDataScopeStore struct {
	depts []sharedmodel.Department
}

func (s stubDataScopeStore) ListDepartments(_ context.Context) ([]sharedmodel.Department, error) {
	return s.depts, nil
}

func (s stubDataScopeStore) ListRoleDataScopeDepartmentIDs(_ context.Context, _ []uint) ([]uint, error) {
	return nil, nil
}

type stubIdentityDeptMembers struct {
	orgFn     func(ctx context.Context, tenantID uint64) (*identityv1.OrgResponse, error)
	membersFn func(ctx context.Context, deptID, tenantID uint64) ([]uint64, error)
}

func (s stubIdentityDeptMembers) Org(ctx context.Context, tenantID uint64) (*identityv1.OrgResponse, error) {
	if s.orgFn != nil {
		return s.orgFn(ctx, tenantID)
	}
	return nil, errors.New("org unavailable")
}

func (s stubIdentityDeptMembers) DepartmentMembers(ctx context.Context, deptID, tenantID uint64) ([]uint64, error) {
	if s.membersFn != nil {
		return s.membersFn(ctx, deptID, tenantID)
	}
	return nil, errors.New("department members unavailable")
}

func TestAgentDepartmentScopeUsesIdentityClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	env := newAgentHandlerTestEnv(t)

	// Seed runs owned by:
	// - User 9 (dept 100)
	// - User 10 (dept 100, the caller)
	// - User 11 (child dept 101 under dept 100)
	// - User 12 (unrelated dept 200)
	run9, err := env.service.CreateRun(env.ctx, env.definition.ID, 9, agentcore.CreateRunInput{
		Input: "dept100 peer run", CreateSession: true, IdempotencyKey: "dept-iso-u9",
	})
	if err != nil {
		t.Fatalf("create run9: %v", err)
	}
	run10, err := env.service.CreateRun(env.ctx, env.definition.ID, 10, agentcore.CreateRunInput{
		Input: "dept100 self run", CreateSession: true, IdempotencyKey: "dept-iso-u10",
	})
	if err != nil {
		t.Fatalf("create run10: %v", err)
	}
	run11, err := env.service.CreateRun(env.ctx, env.definition.ID, 11, agentcore.CreateRunInput{
		Input: "dept101 child run", CreateSession: true, IdempotencyKey: "dept-iso-u11",
	})
	if err != nil {
		t.Fatalf("create run11: %v", err)
	}
	run12, err := env.service.CreateRun(env.ctx, env.definition.ID, 12, agentcore.CreateRunInput{
		Input: "dept200 other run", CreateSession: true, IdempotencyKey: "dept-iso-u12",
	})
	if err != nil {
		t.Fatalf("create run12: %v", err)
	}

	restorePersistence := authz.SetPersistence(authz.Persistence{
		Users: stubUserWithRolesStore{
			users: map[uint]*sharedmodel.User{
				10: {
					ID:           10,
					DepartmentID: 100,
					Roles:        []sharedmodel.Role{{ID: 1, Code: "dept_lead", DataScope: string(authz.DataScopeDepartment)}},
				},
				20: {
					ID:           20,
					DepartmentID: 100,
					Roles:        []sharedmodel.Role{{ID: 2, Code: "tree_lead", DataScope: string(authz.DataScopeDepartmentTree)}},
				},
			},
		},
		DataScope: stubDataScopeStore{
			depts: []sharedmodel.Department{
				{ID: 100, ParentID: 0},
				{ID: 101, ParentID: 100},
				{ID: 200, ParentID: 0},
			},
		},
	})
	t.Cleanup(restorePersistence)

	handler := NewHandler(func(context.Context) StatusInfo { return StatusInfo{} }, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	handler.SetAgentService(env.service)

	buildRouter := func(userID uint) *gin.Engine {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(tenant.WithContext(c.Request.Context(), 7))
			c.Set("user_id", userID)
			c.Next()
		})
		r.GET("/runs", handler.ListAgentRuns)
		r.GET("/runs/:id", handler.GetAgentRun)
		r.GET("/sessions", handler.ListAgentSessions)
		return r
	}

	listRunIDs := func(r *gin.Engine) map[uint64]bool {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /runs = %d %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Data struct {
				List []agentcore.AgentRun `json:"list"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal runs: %v", err)
		}
		got := make(map[uint64]bool, len(body.Data.List))
		for _, item := range body.Data.List {
			got[item.ID] = true
		}
		return got
	}

	// 1. Single-department scope via identityclient.Org: sees dept 100 (users 9 & 10) only,
	//    never child dept 101 (user 11) or unrelated dept 200 (user 12).
	handler.SetIdentityClient(stubIdentityDeptMembers{
		orgFn: func(_ context.Context, tenantID uint64) (*identityv1.OrgResponse, error) {
			if tenantID != 7 {
				t.Fatalf("expected tenantID 7, got %d", tenantID)
			}
			return &identityv1.OrgResponse{
				Users: []*identityv1.OrgUser{
					{Id: 9, DepartmentId: 100},
					{Id: 10, DepartmentId: 100},
					{Id: 11, DepartmentId: 101},
					{Id: 12, DepartmentId: 200},
				},
			}, nil
		},
	})
	user10Router := buildRouter(10)
	got := listRunIDs(user10Router)
	if !got[run9.Run.ID] || !got[run10.Run.ID] || got[run11.Run.ID] || got[run12.Run.ID] {
		t.Fatalf("dept scope mismatch: got=%v want only {%d, %d}", got, run9.Run.ID, run10.Run.ID)
	}

	// 2. Identity lookup failure on DataScopeDepartment must fail closed to DataScopeSelf.
	handler.SetIdentityClient(stubIdentityDeptMembers{
		orgFn: func(context.Context, uint64) (*identityv1.OrgResponse, error) {
			return nil, errors.New("identity service unreachable")
		},
	})
	gotFailClosed := listRunIDs(user10Router)
	if !gotFailClosed[run10.Run.ID] || gotFailClosed[run9.Run.ID] || gotFailClosed[run11.Run.ID] || gotFailClosed[run12.Run.ID] {
		t.Fatalf("identity outage did not fail closed to self: got=%v want only {%d}", gotFailClosed, run10.Run.ID)
	}

	// 3. DataScopeDepartmentTree falls back cleanly to DepartmentMembers when Org fails.
	handler.SetIdentityClient(stubIdentityDeptMembers{
		orgFn: func(context.Context, uint64) (*identityv1.OrgResponse, error) {
			return nil, errors.New("org unavailable")
		},
		membersFn: func(_ context.Context, deptID, tenantID uint64) ([]uint64, error) {
			if tenantID != 7 {
				t.Fatalf("expected tenantID 7, got %d", tenantID)
			}
			if deptID == 100 {
				return []uint64{9, 10, 11}, nil
			}
			return []uint64{11}, nil
		},
	})
	user20Router := buildRouter(20)
	gotTree := listRunIDs(user20Router)
	if !gotTree[run9.Run.ID] || !gotTree[run10.Run.ID] || !gotTree[run11.Run.ID] || gotTree[run12.Run.ID] {
		t.Fatalf("dept tree fallback mismatch: got=%v want {%d, %d, %d}", gotTree, run9.Run.ID, run10.Run.ID, run11.Run.ID)
	}
}
