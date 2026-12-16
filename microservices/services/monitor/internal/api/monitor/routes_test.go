package monitor

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/monitor/internal/config"
	"github.com/go-admin-kit/services/monitor/internal/middleware"
	jwtpkg "github.com/go-admin-kit/services/shared/pkg/jwt"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestRegisterProtectedRoutes(t *testing.T) {
	db := setupMonitorRouteSQLMock(t)
	routes := registeredMonitorRoutes(func(r *gin.RouterGroup) {
		RegisterProtectedRoutesWithDeps(r, sharedapi.Dependencies{DB: db})
	})

	for _, route := range []string{
		"GET /api/v1/monitor/server",
		"GET /api/v1/monitor/mysql",
		"GET /api/v1/monitor/redis",
		"GET /api/v1/monitor/alert-metrics",
		"GET /api/v1/monitor/alert-summary",
		"GET /api/v1/monitor/alert-rules",
		"POST /api/v1/monitor/alert-rules",
		"PUT /api/v1/monitor/alert-rules/:id",
		"DELETE /api/v1/monitor/alert-rules/:id",
		"POST /api/v1/monitor/alert-rules/:id/evaluate",
		"GET /api/v1/monitor/alert-events",
		"GET /api/v1/monitor/jobs",
		"GET /api/v1/monitor/jobs/health",
		"POST /api/v1/monitor/jobs",
		"PUT /api/v1/monitor/jobs/:id",
		"DELETE /api/v1/monitor/jobs/:id",
		"POST /api/v1/monitor/jobs/:id/start",
		"POST /api/v1/monitor/jobs/:id/stop",
		"POST /api/v1/monitor/jobs/:id/run",
		"POST /api/v1/monitor/job-logs/cleanup",
		"GET /api/v1/monitor/task-runs",
		"GET /api/v1/monitor/task-runs/summary",
		"GET /api/v1/monitor/task-runs/:id",
	} {
		if _, ok := routes[route]; !ok {
			t.Fatalf("route registration is missing: %s", route)
		}
	}
}

func setupMonitorRouteSQLMock(t *testing.T) *gorm.DB {
	t.Helper()

	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("open sqlmock db: %v", err)
	}
	mock.ExpectQuery("SELECT \\* FROM \"scheduled_jobs\" WHERE status = \\$\\d+").
		WithArgs(1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	db, err := gorm.Open(postgres.New(postgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("open gorm sqlmock db: %v", err)
	}

	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("unmet database expectations: %v", err)
		}
		_ = sqlDB.Close()
	})
	return db
}

func registeredMonitorRoutes(register func(*gin.RouterGroup)) map[string]struct{} {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1")
	register(group)

	routes := make(map[string]struct{}, len(router.Routes()))
	for _, route := range router.Routes() {
		routes[route.Method+" "+route.Path] = struct{}{}
	}
	return routes
}

func TestMonitorGlobalRoutesRequirePlatformAdmin(t *testing.T) {
	store := miniredis.RunT(t)
	previousRedis := redisstore.Client
	client := goredis.NewClient(&goredis.Options{Addr: store.Addr()})
	redisstore.Client = client
	t.Cleanup(func() { redisstore.Client = previousRedis; _ = client.Close() })

	gin.SetMode(gin.TestMode)
	previous := jwtpkg.JWTConfig{
		Secret:               config.Cfg.JWT.Secret,
		Issuer:               config.Cfg.JWT.Issuer,
		AccessTokenExpire:    config.Cfg.JWT.AccessTokenExpire,
		RefreshTokenExpire:   config.Cfg.JWT.RefreshTokenExpire,
		RefreshTokenRotation: config.Cfg.JWT.RefreshTokenRotation,
	}
	jwtpkg.SetConfig(jwtpkg.JWTConfig{
		Secret:             "monitor-global-test-secret-at-least-32-chars",
		Issuer:             "monitor-global-test",
		AccessTokenExpire:  3600,
		RefreshTokenExpire: 7200,
	})
	t.Cleanup(func() { jwtpkg.SetConfig(previous) })
	t.Cleanup(middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{
		Permissions: gatewayAlertPermissions{},
	}))

	router := gin.New()
	group := router.Group("/api/v1", middleware.AuthMiddleware())
	RegisterProtectedRoutesWithDeps(group, sharedapi.Dependencies{})

	issueToken := func(platform bool) string {
		t.Helper()
		tok, _, err := jwtpkg.GenerateTokenWithTenantPlatformAndAccessTTL(900099, "monitor-tester", 2, platform, time.Minute)
		if err != nil {
			t.Fatalf("generate token: %v", err)
		}
		return tok
	}

	tenantToken := issueToken(false)
	globalRoutes := [][2]string{
		{http.MethodGet, "/api/v1/monitor/server"},
		{http.MethodGet, "/api/v1/monitor/services"},
		{http.MethodGet, "/api/v1/monitor/mysql"},
		{http.MethodGet, "/api/v1/monitor/redis"},
		{http.MethodGet, "/api/v1/monitor/metrics/trends"},
		{http.MethodGet, "/api/v1/monitor/alert-metrics"},
		{http.MethodGet, "/api/v1/monitor/alert-summary"},
		{http.MethodGet, "/api/v1/monitor/alert-rules"},
		{http.MethodPost, "/api/v1/monitor/alert-rules"},
		{http.MethodGet, "/api/v1/monitor/alert-events"},
		{http.MethodGet, "/api/v1/monitor/alert-silences"},
		{http.MethodGet, "/api/v1/monitor/jobs"},
		{http.MethodPost, "/api/v1/monitor/jobs"},
		{http.MethodGet, "/api/v1/monitor/job-logs"},
		{http.MethodGet, "/api/v1/monitor/task-runs"},
	}
	for _, route := range globalRoutes {
		req := httptest.NewRequest(route[0], route[1], nil)
		req.Header.Set("Authorization", "Bearer "+tenantToken)
		req.Header.Set("X-Auth-Platform-Admin", "true")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("tenant %s %s = %d, want 403; body=%s", route[0], route[1], w.Code, w.Body.String())
		}
	}

	platformReq := httptest.NewRequest(http.MethodGet, "/api/v1/monitor/alert-metrics", nil)
	platformReq.Header.Set("Authorization", "Bearer "+issueToken(true))
	platformW := httptest.NewRecorder()
	router.ServeHTTP(platformW, platformReq)
	if platformW.Code != http.StatusOK {
		t.Fatalf("platform GET /api/v1/monitor/alert-metrics = %d, want 200; body=%s", platformW.Code, platformW.Body.String())
	}
}
