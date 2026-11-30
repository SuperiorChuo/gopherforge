package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/monitor/internal/config"
	monitordao "github.com/go-admin-kit/services/monitor/internal/dao/monitor"
	"github.com/go-admin-kit/services/monitor/internal/gateway"
	"github.com/go-admin-kit/services/monitor/internal/middleware"
	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	monitorsvc "github.com/go-admin-kit/services/monitor/internal/service/monitor"
	jwtpkg "github.com/go-admin-kit/services/shared/pkg/jwt"
	sharedmiddleware "github.com/go-admin-kit/services/shared/pkg/middleware"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	"github.com/go-admin-kit/services/shared/pkg/sharedapi"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type gatewayAlertPermissions struct{}

func (gatewayAlertPermissions) GetUserPermissionsContext(context.Context, uint) ([]string, error) {
	return []string{"*"}, nil
}

func TestGatewayAlertRoutesRequirePlatformIdentity(t *testing.T) {
	store := miniredis.RunT(t)
	previousRedis := redisstore.Client
	client := goredis.NewClient(&goredis.Options{Addr: store.Addr()})
	redisstore.Client = client
	t.Cleanup(func() { redisstore.Client = previousRedis; _ = client.Close() })
	gin.SetMode(gin.TestMode)
	previous := jwtpkg.JWTConfig{Secret: config.Cfg.JWT.Secret, Issuer: config.Cfg.JWT.Issuer, AccessTokenExpire: config.Cfg.JWT.AccessTokenExpire, RefreshTokenExpire: config.Cfg.JWT.RefreshTokenExpire, RefreshTokenRotation: config.Cfg.JWT.RefreshTokenRotation}
	jwtpkg.SetConfig(jwtpkg.JWTConfig{Secret: "gateway-alert-test-secret-at-least-32-characters", Issuer: "gateway-alert-test", AccessTokenExpire: 3600, RefreshTokenExpire: 7200})
	t.Cleanup(func() { jwtpkg.SetConfig(previous) })
	t.Cleanup(middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{Permissions: gatewayAlertPermissions{}}))
	router := gin.New()
	group := router.Group("/api/v1", middleware.AuthMiddleware())
	RegisterProtectedRoutesWithDeps(group, sharedapi.Dependencies{})
	token := func(platform bool) string {
		t.Helper()
		value, _, err := jwtpkg.GenerateTokenWithTenantPlatformAndAccessTTL(900088, "fixture", 1, platform, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	tenantToken := token(false)
	routes := [][2]string{{"GET", "trends?service=auth@swarm&range=1h"}, {"GET", "alert-metrics"}, {"GET", "alert-summary"}, {"GET", "alert-targets"}, {"GET", "alert-rules"}, {"POST", "alert-rules"}, {"PUT", "alert-rules/1"}, {"DELETE", "alert-rules/1"}, {"POST", "alert-rules/1/evaluate"}, {"GET", "alert-events"}, {"GET", "alert-events/1/replay"}, {"POST", "alert-events/1/retry"}}
	for _, route := range routes {
		req := httptest.NewRequest(route[0], "/api/v1/monitor/gateway/"+route[1], nil)
		req.Header.Set("Authorization", "Bearer "+tenantToken)
		req.Header.Set("X-Auth-Platform-Admin", "true")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%v: code=%d body=%s", route, w.Code, w.Body.String())
		}
	}
	req := httptest.NewRequest("GET", "/api/v1/monitor/gateway/alert-metrics", nil)
	req.Header.Set("Authorization", "Bearer "+token(true))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "system.cpu") || !strings.Contains(w.Body.String(), "gateway.policy.failed") {
		t.Fatalf("platform read: %d %s", w.Code, w.Body.String())
	}
}

func TestAlertScopeIsolationAndDisabledDraft(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&localmodel.MonitorAlertRule{}, &localmodel.MonitorAlertEvent{}); err != nil {
		t.Fatal(err)
	}
	svc := monitorsvc.NewAlertService(db, nil)
	ctx := context.Background()
	gatewayInput := monitorsvc.AlertRuleInput{Name: "gateway draft", Metric: "gateway.policy.failed", Operator: "gt", Severity: "warning", Enabled: false, NotifyOnResolve: false}
	gatewayRule, err := svc.CreateRuleContext(ctx, gatewayInput)
	if err != nil {
		t.Fatal(err)
	}
	if gatewayRule.Enabled || gatewayRule.NotifyOnResolve {
		t.Fatalf("explicit false overwritten: %#v", gatewayRule)
	}
	stored, err := svc.GetRuleContext(ctx, gatewayRule.ID)
	if err != nil || stored.Enabled || stored.NotifyOnResolve {
		t.Fatalf("draft persistence: %#v %v", stored, err)
	}
	legacyInput := gatewayInput
	legacyInput.Name = "host draft"
	legacyInput.Metric = "system.cpu.used_percent"
	legacyRule, err := svc.CreateRuleContext(ctx, legacyInput)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	gatewayEvent := localmodel.MonitorAlertEvent{RuleID: &gatewayRule.ID, RuleName: gatewayRule.Name, Metric: gatewayRule.Metric, Severity: "warning", Status: "firing", NotifyStatus: "failed", CreatedAt: now}
	if err := db.Create(&gatewayEvent).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(sharedmiddleware.ErrorHandler())
	for _, scope := range []string{"legacy", "gateway"} {
		api := &AlertAPI{service: svc, scope: scope}
		group := router.Group("/" + scope)
		group.GET("/metrics", api.GetMetrics)
		group.GET("/summary", api.GetSummary)
		group.GET("/rules", api.GetRules)
		group.POST("/rules", api.CreateRule)
		group.PUT("/rules/:id", api.UpdateRule)
		group.DELETE("/rules/:id", api.DeleteRule)
		group.POST("/rules/:id/evaluate", api.EvaluateRule)
		group.GET("/events", api.GetEvents)
		group.POST("/events/:id/retry", api.RetryEvent)
	}
	call := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("%s %s: expected one JSON response, got %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	replay := NewGatewayAPIWithService(gateway.NewService(db, nil, gateway.Config{}))
	router.GET("/gateway/events/:id/replay", replay.AlertReplay)
	call("GET", "/gateway/events/no-id/replay", "", 400)
	call("GET", "/gateway/events/0/replay", "", 400)
	call("GET", "/gateway/events/9223372036854775808/replay", "", 400)
	call("GET", "/gateway/events/98765/replay", "", 404)
	call("GET", fmt.Sprintf("/gateway/events/%d/replay", gatewayEvent.ID), "", 400)
	legacyEvent := localmodel.MonitorAlertEvent{RuleID: &legacyRule.ID, RuleName: legacyRule.Name, Metric: legacyRule.Metric, Severity: "warning", Status: "resolved", CreatedAt: now}
	if err := db.Create(&legacyEvent).Error; err != nil {
		t.Fatal(err)
	}
	call("GET", fmt.Sprintf("/gateway/events/%d/replay", legacyEvent.ID), "", 404)
	payload := `{"name":"attempt","metric":"gateway.policy.failed","operator":"gt","threshold":0}`
	call("POST", "/legacy/rules", payload, 400)
	for _, pair := range []struct {
		scope string
		other uint
	}{{"legacy", gatewayRule.ID}, {"gateway", legacyRule.ID}} {
		path := fmt.Sprintf("/%s/rules/%d", pair.scope, pair.other)
		call("PUT", path, payload, 404)
		call("DELETE", path, "", 404)
		call("POST", path+"/evaluate", "", 404)
	}
	call("POST", fmt.Sprintf("/legacy/events/%d/retry", gatewayEvent.ID), "", 404)
	call("POST", fmt.Sprintf("/gateway/events/%d/retry", gatewayEvent.ID), "", 200)
	for _, scope := range []string{"legacy", "gateway"} {
		body := call("GET", "/"+scope+"/rules?page=1&page_size=10", "", 200)
		var response struct {
			Data struct {
				List  []localmodel.MonitorAlertRule `json:"list"`
				Total int                           `json:"total"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(body), &response); err != nil || response.Data.Total != 1 || len(response.Data.List) != 1 {
			t.Fatalf("scope list: %s %v", body, err)
		}
		if strings.HasPrefix(response.Data.List[0].Metric, "gateway.") != (scope == "gateway") {
			t.Fatalf("scope leaked: %s", body)
		}
		summary, err := monitordao.NewAlertDAO(db).GetScopedRuleSummaryContext(ctx, scope)
		if err != nil || summary.Total != 1 || summary.Enabled != 0 {
			t.Fatalf("summary: %#v %v", summary, err)
		}
	}
	if body := call("GET", "/legacy/events?page=1&page_size=10", "", 200); strings.Contains(body, "gateway.policy") {
		t.Fatalf("event leaked: %s", body)
	}
	if body := call("GET", "/legacy/metrics", "", 200); strings.Contains(body, "gateway.") {
		t.Fatalf("metric leaked: %s", body)
	}
	gatewayInput.Metric = "system.cpu.used_percent"
	if _, err := svc.UpdateRuleContext(ctx, gatewayRule.ID, gatewayInput); err == nil {
		t.Fatal("scope mutation allowed")
	}
}
