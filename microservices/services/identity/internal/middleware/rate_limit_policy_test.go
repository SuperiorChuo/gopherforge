package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/identity/internal/config"
	"github.com/go-admin-kit/services/identity/internal/pkg/runtimeconfig"
	"github.com/go-admin-kit/services/shared/pkg/model"
)

type changingRatePolicy struct {
	policy runtimeconfig.SecurityPolicy
	calls  int
	ctx    context.Context
}

func (r *changingRatePolicy) SecurityPolicy(ctx context.Context) runtimeconfig.SecurityPolicy {
	r.calls++
	r.ctx = ctx
	return r.policy
}

func ratePolicyRouter(handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(handler)
	for _, path := range []string{"/", "/api/v1/health/live", "/api/v1/health/ready"} {
		router.GET(path, func(c *gin.Context) { c.Status(http.StatusNoContent) })
	}
	return router
}

func ratePolicyRequest(t *testing.T, router *gin.Engine, path string, want int) context.Context {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = "192.0.2.9:12345"
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	if recorder.Code != want {
		t.Fatalf("%s status=%d want=%d", path, recorder.Code, want)
	}
	return req.Context()
}

func TestRateLimiterPolicyChangesAndProbeIsolation(t *testing.T) {
	store := setupRateLimitTestRedis(t)
	reader := &changingRatePolicy{policy: runtimeconfig.SecurityPolicy{RateLimitEnabled: true, RateLimitWindowSeconds: 10, RateLimitMaxRequests: 1}}
	router := ratePolicyRouter(NewRateLimiter().DynamicMiddleware(reader))
	for _, path := range []string{"/api/v1/health/live", "/api/v1/health/ready"} {
		ratePolicyRequest(t, router, path, http.StatusNoContent)
	}
	if reader.calls != 0 || store.CommandCount() != 0 {
		t.Fatal("probes read policy or accessed Redis")
	}
	ctx := ratePolicyRequest(t, router, "/", http.StatusNoContent)
	if reader.ctx != ctx {
		t.Fatal("policy reader did not receive the request context")
	}
	ratePolicyRequest(t, router, "/", http.StatusTooManyRequests)
	const key = "rate_limit:192.0.2.9"
	if ttl := store.TTL(key); ttl != 10*time.Second {
		t.Fatalf("policy TTL=%s want=10s", ttl)
	}
	reader.policy.RateLimitMaxRequests = 3
	ratePolicyRequest(t, router, "/", http.StatusNoContent)
	reader.policy.RateLimitEnabled = false
	commands := store.CommandCount()
	ratePolicyRequest(t, router, "/", http.StatusNoContent)
	if store.CommandCount() != commands {
		t.Fatal("disabled limiter accessed Redis")
	}
	if count, err := store.Get(key); err != nil || count != "3" {
		t.Fatalf("disabled limiter touched Redis: count=%q err=%v", count, err)
	}
	store.FastForward(2 * time.Second)
	reader.policy.RateLimitEnabled = true
	reader.policy.RateLimitMaxRequests = 5
	reader.policy.RateLimitWindowSeconds = 20
	ratePolicyRequest(t, router, "/", http.StatusNoContent)
	if ttl := store.TTL(key); ttl != 8*time.Second {
		t.Fatalf("policy change refreshed an active window: %s", ttl)
	}
	store.FastForward(8 * time.Second)
	ratePolicyRequest(t, router, "/", http.StatusNoContent)
	if ttl := store.TTL(key); ttl != 20*time.Second {
		t.Fatalf("new window ignored updated policy: %s", ttl)
	}
	if reader.calls != 6 {
		t.Fatalf("policy reads=%d want=6", reader.calls)
	}
}

type ratePolicyEmptyStore struct{}

func (ratePolicyEmptyStore) GetByKeyContext(context.Context, string) (*model.SystemSetting, error) {
	return nil, nil
}

func TestRateLimiterNilReaderUsesServiceDefaults(t *testing.T) {
	store := setupRateLimitTestRedis(t)
	oldConfig := config.Cfg
	restoreStore := runtimeconfig.SetSecurityPolicyStore(ratePolicyEmptyStore{})
	t.Cleanup(func() {
		config.Cfg = oldConfig
		// Remove this test's cached defaults before restoring the original store.
		_ = runtimeconfig.DefaultSecurityPolicyReader().Refresh(context.Background())
		restoreStore()
	})
	config.Cfg.Security.RateLimit.Enabled = true
	config.Cfg.Security.RateLimit.WindowSeconds = 7
	config.Cfg.Security.RateLimit.MaxRequests = 1
	if err := runtimeconfig.DefaultSecurityPolicyReader().Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	router := ratePolicyRouter(DynamicRateLimit(nil))
	ratePolicyRequest(t, router, "/", http.StatusNoContent)
	ratePolicyRequest(t, router, "/", http.StatusTooManyRequests)
	if ttl := store.TTL("rate_limit:192.0.2.9"); ttl != 7*time.Second {
		t.Fatalf("service default TTL=%s want=7s", ttl)
	}
}
