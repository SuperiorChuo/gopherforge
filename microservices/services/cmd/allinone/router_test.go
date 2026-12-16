package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	authmod "github.com/go-admin-kit/services/auth/module"
	monitormod "github.com/go-admin-kit/services/monitor/module"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type noopBlacklistStore struct{}

func (noopBlacklistStore) SetTokenID(context.Context, string, time.Duration) error { return nil }
func (noopBlacklistStore) HasTokenID(context.Context, string) (bool, error)        { return false, nil }

func TestParseModules(t *testing.T) {
	mods, err := ParseModules("core")
	if err != nil {
		t.Fatalf("ParseModules(core) failed: %v", err)
	}
	if len(mods) != 6 {
		t.Fatalf("expected 6 core modules, got %v", mods)
	}

	subset, err := ParseModules("auth, identity, auth")
	if err != nil {
		t.Fatalf("ParseModules subset failed: %v", err)
	}
	if len(subset) != 2 || subset[0] != "auth" || subset[1] != "identity" {
		t.Fatalf("unexpected subset: %v", subset)
	}

	if _, err := ParseModules("unknown"); err == nil {
		t.Fatal("expected error for unknown module")
	}
}

func TestParseCompatPorts(t *testing.T) {
	ports, err := parseCompatPorts("8081, 8082, 8080, 8082, 8083", 8080)
	if err != nil {
		t.Fatalf("parseCompatPorts failed: %v", err)
	}
	if len(ports) != 3 || ports[0] != 8081 || ports[1] != 8082 || ports[2] != 8083 {
		t.Fatalf("unexpected ports: %v", ports)
	}
	if _, err := parseCompatPorts("8081,notaport", 8080); err == nil {
		t.Fatal("expected error for invalid port")
	}
}

func TestTracingOptionsFromEnv(t *testing.T) {
	for _, key := range []string{
		"TRACING_ENABLED",
		"OTEL_SERVICE_NAME",
		"TRACING_SERVICE_NAME",
		"TRACING_ENVIRONMENT",
		"TRACING_OTLP_ENDPOINT",
		"TRACING_SAMPLE_RATIO",
	} {
		t.Setenv(key, "")
	}

	defaults := tracingOptionsFromEnv("production")
	if defaults.Enabled {
		t.Fatal("expected tracing disabled by default")
	}
	if defaults.ServiceName != "go-admin-kit-allinone" {
		t.Fatalf("ServiceName = %q, want go-admin-kit-allinone", defaults.ServiceName)
	}
	if defaults.Environment != "production" {
		t.Fatalf("Environment = %q, want production", defaults.Environment)
	}
	if defaults.SampleRatio != 1.0 {
		t.Fatalf("SampleRatio = %v, want 1.0", defaults.SampleRatio)
	}

	t.Setenv("TRACING_ENABLED", "true")
	t.Setenv("TRACING_SERVICE_NAME", "allinone-custom")
	t.Setenv("TRACING_ENVIRONMENT", "staging")
	t.Setenv("TRACING_OTLP_ENDPOINT", "https://otel.example:4317")
	t.Setenv("TRACING_SAMPLE_RATIO", "0.25")

	opts := tracingOptionsFromEnv("production")
	if !opts.Enabled || opts.ServiceName != "allinone-custom" || opts.Environment != "staging" ||
		opts.OTLPEndpoint != "https://otel.example:4317" || opts.SampleRatio != 0.25 {
		t.Fatalf("unexpected tracing options: %+v", opts)
	}
}

func TestNewAllInOneRouterWiresTracingMiddleware(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	prevProvider := otel.GetTracerProvider()
	prevPropagator := otel.GetTextMapPropagator()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	t.Cleanup(func() {
		_ = provider.Shutdown(context.Background())
		otel.SetTracerProvider(prevProvider)
		otel.SetTextMapPropagator(prevPropagator)
	})

	ready := new(replicaReadiness)
	router, err := newAllInOneRouter(
		"production",
		[]string{"127.0.0.1"},
		[]string{"http://localhost:8000"},
		bootstrap.TracingOptions{Enabled: true, ServiceName: "go-admin-kit-allinone"},
		sharedapi.Dependencies{},
		nil,
		ready,
	)
	if err != nil {
		t.Fatalf("newAllInOneRouter(enabled): %v", err)
	}
	router.GET("/api/v1/_trace/ping", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	const incomingTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	req := httptest.NewRequest(http.MethodGet, "/api/v1/_trace/ping", nil)
	req.Header.Set("traceparent", "00-"+incomingTraceID+"-00f067aa0ba902b7-01")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if got := w.Header().Get("X-Trace-Id"); got != incomingTraceID {
		t.Fatalf("X-Trace-Id = %q, want %q", got, incomingTraceID)
	}
	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("expected 1 server span when tracing enabled, got %d", len(spans))
	}
	if spans[0].Name != "GET /api/v1/_trace/ping" {
		t.Fatalf("span name = %q, want GET /api/v1/_trace/ping", spans[0].Name)
	}
	if spans[0].SpanContext.TraceID().String() != incomingTraceID {
		t.Fatalf("span trace id = %s, want %s", spans[0].SpanContext.TraceID(), incomingTraceID)
	}

	// Disabled tracing must not install GinTracing middleware.
	exporter.Reset()
	disabledRouter, err := newAllInOneRouter(
		"production",
		[]string{"127.0.0.1"},
		[]string{"http://localhost:8000"},
		bootstrap.TracingOptions{Enabled: false, ServiceName: "go-admin-kit-allinone"},
		sharedapi.Dependencies{},
		nil,
		ready,
	)
	if err != nil {
		t.Fatalf("newAllInOneRouter(disabled): %v", err)
	}
	disabledRouter.GET("/api/v1/_trace/ping", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	w2 := httptest.NewRecorder()
	disabledRouter.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v1/_trace/ping", nil))
	if w2.Header().Get("X-Trace-Id") != "" {
		t.Fatalf("expected empty X-Trace-Id when tracing disabled, got %q", w2.Header().Get("X-Trace-Id"))
	}
	if len(exporter.GetSpans()) != 0 {
		t.Fatalf("expected 0 spans when tracing disabled, got %d", len(exporter.GetSpans()))
	}
}

func TestAllInOneMountsAllCoreModulesWithoutPanic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	restoreCfg := jwt.SetConfig(jwt.JWTConfig{
		Secret:            "test-allinone-secret-key-at-least-32-chars",
		Issuer:            "go-admin-kit",
		AccessTokenExpire: 3600,
	})
	defer restoreCfg()
	restoreStore := jwt.SetTokenBlacklistStore(noopBlacklistStore{})
	defer restoreStore()

	router := gin.New()
	mods, err := ParseModules("core")
	if err != nil {
		t.Fatalf("ParseModules: %v", err)
	}
	authmod.RegisterBeforeRateLimit(router, sharedapi.Dependencies{})
	monitormod.RegisterBeforeRateLimit(router, sharedapi.Dependencies{})
	if err := MountModules(router, sharedapi.Dependencies{}, mods, new(replicaReadiness)); err != nil {
		t.Fatalf("MountModules failed: %v", err)
	}

	// Register a diagnostic route after MountModules to inspect in-process injected headers.
	router.GET("/api/v1/_test/whoami", func(c *gin.Context) {
		id, ok := gatewayauth.IdentityFromGinContext(c)
		if !ok {
			c.Status(http.StatusUnauthorized)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"user_id":   id.UserID,
			"username":  id.Username,
			"tenant_id": id.TenantID,
		})
	})

	// 1. Unified health route answers 200.
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/health/live", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/health/live, got %d", w.Code)
	}

	// 2. Spoofed X-Auth-* headers without a real token MUST be stripped (security parity with ForwardAuth).
	spoofReq := httptest.NewRequest(http.MethodGet, "/api/v1/_test/whoami", nil)
	spoofReq.Header.Set(gatewayauth.HeaderUserID, "1")
	spoofReq.Header.Set(gatewayauth.HeaderPermissions, "*")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, spoofReq)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected spoofed headers stripped -> 401, got %d", w.Code)
	}

	// 3. Valid Bearer JWT is verified in-process and populates X-Auth-* headers with zero HTTP hops.
	accessToken, _, err := jwt.GenerateTokenWithTenant(7, "alice", 3)
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}
	authReq := httptest.NewRequest(http.MethodGet, "/api/v1/_test/whoami", nil)
	authReq.Header.Set("Authorization", "Bearer "+accessToken)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, authReq)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid Bearer token, got %d body=%s", w.Code, w.Body.String())
	}

	// 4. External ForwardAuth compatibility endpoint (/internal/verify) works for remaining microservices.
	verifyReq := httptest.NewRequest(http.MethodGet, "/internal/verify", nil)
	verifyReq.Header.Set("Authorization", "Bearer "+accessToken)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, verifyReq)
	if w.Code != http.StatusOK || w.Header().Get(gatewayauth.HeaderUserID) != "7" {
		t.Fatalf("expected 200 + X-Auth-User-ID=7 on /internal/verify, got %d user=%q", w.Code, w.Header().Get(gatewayauth.HeaderUserID))
	}
}

func BenchmarkAllInOneInProcessAuth(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	restoreCfg := jwt.SetConfig(jwt.JWTConfig{
		Secret:            "bench-allinone-secret-key-at-least-32-chars",
		Issuer:            "go-admin-kit",
		AccessTokenExpire: 3600,
	})
	defer restoreCfg()
	restoreStore := jwt.SetTokenBlacklistStore(noopBlacklistStore{})
	defer restoreStore()

	router := gin.New()
	mods, err := ParseModules("core")
	if err != nil {
		b.Fatal(err)
	}
	if err := MountModules(router, sharedapi.Dependencies{}, mods, new(replicaReadiness)); err != nil {
		b.Fatal(err)
	}
	router.GET("/api/v1/_bench/ping", func(c *gin.Context) {
		if _, ok := gatewayauth.IdentityFromGinContext(c); !ok {
			c.Status(http.StatusUnauthorized)
			return
		}
		c.Status(http.StatusOK)
	})

	accessToken, _, err := jwt.GenerateTokenWithTenant(1, "admin", 1)
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/_bench/ping", nil)
			req.Header.Set("Authorization", "Bearer "+accessToken)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				b.Fatalf("unexpected status %d", w.Code)
			}
		}
	})
}
