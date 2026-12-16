package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	aihandler "github.com/go-admin-kit/services/ai/internal/api/ai"
	"github.com/go-admin-kit/services/ai/internal/dao"
	"github.com/go-admin-kit/services/ai/internal/middleware"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aiservice "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

func TestAgentKernelRoutesAreRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := aihandler.NewHandler(func(context.Context) aihandler.StatusInfo { return aihandler.StatusInfo{} }, aiservice.ChatService{}, aiservice.KnowledgeService{}, aiservice.InsightService{})
	SetupRoutesWithDeps(
		router, sharedapi.Dependencies{}, handler,
		aihandler.NewAIModelHandler(nil), aihandler.NewAIUsageHandler(nil), aihandler.NewAIQuotaHandler(nil),
	)
	want := map[string]bool{
		"GET /api/v1/ai/chat/tools":                        false,
		"GET /api/v1/ai/images/:id":                        false,
		"POST /api/v1/ai/models/discover":                  false,
		"POST /api/v1/ai/models/batch":                     false,
		"GET /api/v1/ai/agent-kernel/tools":                false,
		"GET /api/v1/ai/agent-kernel/agents":               false,
		"POST /api/v1/ai/agent-kernel/agents":              false,
		"POST /api/v1/ai/agent-kernel/agents/:id/versions": false,
		"POST /api/v1/ai/agent-kernel/agents/:id/runs":     false,
		"GET /api/v1/ai/agent-kernel/runs/:id/events":      false,
	}
	for _, route := range router.Routes() {
		key := route.Method + " " + route.Path
		if _, exists := want[key]; exists {
			want[key] = true
		}
	}
	for route, found := range want {
		if !found {
			t.Errorf("route registration is missing: %s", route)
		}
	}
}

// 事件流的建连限流挂了什么阈值，用**同一份配置**验行为：第 MaxRequests+1 次必须 429。
// 复制一份字面量会让测试与真实配置脱钩，所以这里直接引用 routes.go 的变量。
func TestAgentEventStreamRateLimitConfigRejectsOverLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store, err := miniredis.Run()
	if err != nil {
		t.Fatalf("start miniredis: %v", err)
	}
	oldClient := redisstore.Client
	client := goredis.NewClient(&goredis.Options{Addr: store.Addr()})
	redisstore.Client = client
	t.Cleanup(func() {
		_ = client.Close()
		redisstore.Client = oldClient
		store.Close()
	})

	router := gin.New()
	router.GET("/probe", middleware.RateLimit(agentEventStreamRateLimit), func(c *gin.Context) { c.Status(http.StatusOK) })

	for i := 0; i < agentEventStreamRateLimit.MaxRequests; i++ {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/probe", nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("第 %d 次请求就被拒（%d），阈值比预期小", i+1, recorder.Code)
		}
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/probe", nil))
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("超出阈值后返回 %d，限流未生效", recorder.Code)
	}
}

// 加限流不能把鉴权顺序弄丢：事件流必须仍然要求登录态。
// 这条同时挡住"为了把限流提前到鉴权之前而把路由挪出 protected 组"的改法。
func TestAgentKernelEventStreamStillRequiresAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := aihandler.NewHandler(func(context.Context) aihandler.StatusInfo { return aihandler.StatusInfo{} }, aiservice.ChatService{}, aiservice.KnowledgeService{}, aiservice.InsightService{})
	SetupRoutesWithDeps(
		router, sharedapi.Dependencies{}, handler,
		aihandler.NewAIModelHandler(nil), aihandler.NewAIUsageHandler(nil), aihandler.NewAIQuotaHandler(nil),
	)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/ai/agent-kernel/runs/1/events", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("未认证请求返回 %d，事件流路由必须仍受鉴权保护", recorder.Code)
	}
}

// Hermes 软下线后，不再暴露任何 /api/v1/ai/hermes 路由（含设备面、代理面与管理面）。
func TestHermesRoutesAreDecommissioned(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := aihandler.NewHandler(func(context.Context) aihandler.StatusInfo {
		return aihandler.StatusInfo{}
	}, aiservice.ChatService{}, aiservice.KnowledgeService{}, aiservice.InsightService{})

	SetupRoutesWithDeps(
		router,
		sharedapi.Dependencies{},
		handler,
		aihandler.NewAIModelHandler(nil),
		aihandler.NewAIUsageHandler(nil),
		aihandler.NewAIQuotaHandler(nil),
	)

	for _, route := range router.Routes() {
		if strings.Contains(route.Path, "/hermes") {
			t.Fatalf("decommissioned Hermes route must not be registered: %s %s", route.Method, route.Path)
		}
	}

	for _, target := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/ai/hermes/me"},
		{http.MethodGet, "/api/v1/ai/hermes/device/desired-state"},
		{http.MethodPost, "/api/v1/ai/hermes/proxy/v1/chat/completions"},
		{http.MethodPost, "/api/v1/ai/hermes/device-authorizations"},
	} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(target.method, target.path, nil))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s %s returned %d, want 404", target.method, target.path, recorder.Code)
		}
	}
}

func TestAIModelManagementRoutesRequirePlatformAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:ai-routes-platform-guard?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIModel{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	modelSvc := aiservice.NewAIModelService(dao.NewAIModelDAO(db), nil)

	router := gin.New()
	handler := aihandler.NewHandler(func(context.Context) aihandler.StatusInfo {
		return aihandler.StatusInfo{}
	}, aiservice.ChatService{}, aiservice.KnowledgeService{}, aiservice.InsightService{})
	SetupRoutesWithDeps(
		router,
		sharedapi.Dependencies{},
		handler,
		aihandler.NewAIModelHandler(modelSvc),
		aihandler.NewAIUsageHandler(nil),
		aihandler.NewAIQuotaHandler(nil),
	)

	guardTargets := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/ai/models/discover"},
		{http.MethodPost, "/api/v1/ai/models/batch"},
		{http.MethodGet, "/api/v1/ai/models"},
		{http.MethodGet, "/api/v1/ai/models/1"},
		{http.MethodPost, "/api/v1/ai/models/1/test"},
		{http.MethodPost, "/api/v1/ai/models"},
		{http.MethodPut, "/api/v1/ai/models/1"},
		{http.MethodDelete, "/api/v1/ai/models/1"},
	}
	for _, tc := range guardTargets {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(gatewayauth.HeaderUserID, "21")
		req.Header.Set(gatewayauth.HeaderUsername, "tenant-admin")
		req.Header.Set(gatewayauth.HeaderTenantID, "2")
		req.Header.Set(gatewayauth.HeaderPlatformAdmin, "0")
		req.Header.Set(gatewayauth.HeaderPermissions, "*")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("non-platform %s %s = %d, want 403; body=%s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// /models/enabled remains readable for authenticated tenant users.
	enabledReq := httptest.NewRequest(http.MethodGet, "/api/v1/ai/models/enabled", nil)
	enabledReq.Header.Set(gatewayauth.HeaderUserID, "21")
	enabledReq.Header.Set(gatewayauth.HeaderUsername, "tenant-user")
	enabledReq.Header.Set(gatewayauth.HeaderTenantID, "2")
	enabledReq.Header.Set(gatewayauth.HeaderPlatformAdmin, "0")
	enabledW := httptest.NewRecorder()
	router.ServeHTTP(enabledW, enabledReq)
	if enabledW.Code != http.StatusOK {
		t.Fatalf("tenant GET /api/v1/ai/models/enabled = %d, want 200; body=%s", enabledW.Code, enabledW.Body.String())
	}

	// Platform admin with ai:model:list is allowed on GET /api/v1/ai/models.
	platformReq := httptest.NewRequest(http.MethodGet, "/api/v1/ai/models", nil)
	platformReq.Header.Set(gatewayauth.HeaderUserID, "1")
	platformReq.Header.Set(gatewayauth.HeaderUsername, "platform-root")
	platformReq.Header.Set(gatewayauth.HeaderTenantID, "1")
	platformReq.Header.Set(gatewayauth.HeaderPlatformAdmin, "1")
	platformReq.Header.Set(gatewayauth.HeaderPermissions, "ai:model:list")
	platformW := httptest.NewRecorder()
	router.ServeHTTP(platformW, platformReq)
	if platformW.Code != http.StatusOK {
		t.Fatalf("platform GET /api/v1/ai/models = %d, want 200; body=%s", platformW.Code, platformW.Body.String())
	}
}
