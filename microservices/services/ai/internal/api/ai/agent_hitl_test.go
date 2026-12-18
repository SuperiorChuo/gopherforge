package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

type hitlScriptedModel struct {
	calls atomic.Int32
}

func (*hitlScriptedModel) Validate(context.Context, uint64, bool) error { return nil }
func (m *hitlScriptedModel) Complete(_ context.Context, req agentcore.ModelRequest) (agentcore.ModelResponse, error) {
	if m.calls.Add(1) == 1 {
		return agentcore.ModelResponse{
			ToolCalls: []agentcore.ToolCall{{
				ID:        "call_hitl_http",
				Name:      "kb_save_document",
				Arguments: agentcore.MustJSONValue(map[string]any{"title": "HTTP HITL", "content": "body"}),
			}},
		}, nil
	}
	return agentcore.ModelResponse{Content: "HTTP 审批后已完成", StopReason: "stop"}, nil
}

func TestAgentHITLApprovalsEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf("file:agent-hitl-http-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := tenant.Register(db); err != nil {
		t.Fatal(err)
	}
	repo := agentcore.NewRepository(db)
	if err := repo.AutoMigrateForTest(); err != nil {
		t.Fatal(err)
	}
	registry := agentcore.NewToolRegistry()
	if err := registry.Register(agentcore.ToolDefinition{
		Schema: agentcore.ToolSpecSchema, Name: "kb_save_document", Description: "save",
		ReadOnly: false, RequiresApproval: true, TimeoutMS: 5000,
		InputSchema: agentcore.MustJSONValue(map[string]any{"type": "object"}),
	}, func(context.Context, agentcore.JSONValue) (agentcore.JSONValue, error) {
		return agentcore.MustJSONValue(map[string]any{"saved": true, "document_id": 5}), nil
	}); err != nil {
		t.Fatal(err)
	}

	model := &hitlScriptedModel{}
	service := agentcore.NewService(repo, model, registry)
	worker := agentcore.NewWorker(repo, model, registry, agentcore.WorkerConfig{ID: "http-hitl", LeaseDuration: time.Minute})
	ctx := tenant.WithContext(context.Background(), 7)

	def, err := service.CreateDefinition(ctx, 9, agentcore.CreateDefinitionInput{AgentKey: "hitl_http", Name: "HITL HTTP"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.PublishVersion(ctx, def.ID, 9, agentcore.PublishVersionInput{
		Instructions: "save", ModelID: 2, Tools: []string{"kb_save_document"}, MaxSteps: 6, TimeoutSeconds: 60,
	}); err != nil {
		t.Fatal(err)
	}
	created, err := service.CreateRun(ctx, def.ID, 9, agentcore.CreateRunInput{Input: "保存", IdempotencyKey: "http-hitl-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	handler := NewHandler(func(context.Context) StatusInfo { return StatusInfo{} }, aisvc.ChatService{}, aisvc.KnowledgeService{}, aisvc.InsightService{})
	handler.SetAgentService(service)
	router := gin.New()
	authMW := func(tenantID uint) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Request = c.Request.WithContext(tenant.WithContext(c.Request.Context(), tenantID))
			c.Set("user_id", uint(55))
			c.Set(authz.RoleCodesContextKey, []string{"admin"})
			c.Next()
		}
	}
	router.GET("/approvals", authMW(7), handler.ListAgentApprovals)
	router.POST("/runs/:id/approve", authMW(7), handler.ApproveAgentRun)
	router.POST("/runs/:id/reject", authMW(7), handler.RejectAgentRun)
	router.POST("/foreign/runs/:id/approve", authMW(99), handler.ApproveAgentRun)

	// 1. List pending approvals
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/approvals?status=pending", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /approvals status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Data struct {
			List  []agentcore.ApprovalListItem `json:"list"`
			Total int64                        `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Data.Total != 1 || len(listResp.Data.List) != 1 || listResp.Data.List[0].ToolName != "kb_save_document" {
		t.Fatalf("unexpected approvals response: %+v", listResp.Data)
	}
	approvalID := listResp.Data.List[0].ID

	// 2. Cross-tenant approve must fail with 404
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/foreign/runs/%d/approve", created.Run.ID), nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("foreign tenant approve = %d, want 404", rec.Code)
	}

	// 3. Invalid filter rejected with 400
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/approvals?status=bogus", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid status filter = %d, want 400", rec.Code)
	}

	// 4. Approve run and resume worker
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/runs/%d/approve", created.Run.ID),
		strings.NewReader(fmt.Sprintf(`{"approval_id":%d,"reason":"确认入库"}`, approvalID)))
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /runs/:id/approve = %d body=%s", rec.Code, rec.Body.String())
	}

	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	details, err := service.GetRunDetails(ctx, created.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if details.Run.Status != agentcore.RunSucceeded || details.Run.Output != "HTTP 审批后已完成" {
		t.Fatalf("unexpected terminal state after HTTP approve: %+v", details.Run)
	}
}
