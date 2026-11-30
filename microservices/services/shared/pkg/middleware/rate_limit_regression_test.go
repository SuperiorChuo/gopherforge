package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	"github.com/go-admin-kit/services/shared/pkg/response"
	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

func regressionRedis(t *testing.T) (*miniredis.Miniredis, *goredis.Client) {
	t.Helper()
	store := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: store.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return store, client
}

func regressionGlobal(t *testing.T, client *goredis.Client) {
	t.Helper()
	old := redisstore.Client
	redisstore.Client = client
	t.Cleanup(func() { redisstore.Client = old })
}

func regressionRouter(handler gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(handler)
	router.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	router.GET("/api/v1/health/ready", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	return router
}

func regressionRequest(t *testing.T, router *gin.Engine, path string) *httptest.ResponseRecorder {
	t.Helper()
	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("rate limiter panicked: %v", recovered)
		}
	}()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = "192.0.2.1:12345"
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

func TestRateLimitRegressionMissingRedis(t *testing.T) {
	regressionGlobal(t, nil)
	for _, tc := range []struct {
		name    string
		limiter *RateLimiter
	}{
		{"default", NewRateLimiter()},
		{"nil_interface", NewRateLimiterWithClient(nil)},
		{"typed_nil_redis", NewRateLimiterWithClient((*goredis.Client)(nil))},
		{"typed_nil_custom", NewRateLimiterWithClient((*regressionFaultClient)(nil))},
		{"zero_value", &RateLimiter{}},
		{"nil_receiver", (*RateLimiter)(nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := regressionRouter(tc.limiter.Middleware(RateLimitConfig{Window: time.Minute, MaxRequests: 0, KeyPrefix: "missing"}))
			if got := regressionRequest(t, router, "/").Code; got != http.StatusNoContent {
				t.Fatalf("missing Redis status = %d, want 204", got)
			}
		})
	}
}

func TestRateLimitRegressionNilInjectionUsesCurrentGlobal(t *testing.T) {
	regressionGlobal(t, nil)
	for _, client := range []RateLimitRedisClient{nil, (*goredis.Client)(nil), (*regressionFaultClient)(nil)} {
		// Construct before installing the global client: fallback must be resolved per request.
		router := regressionRouter(NewRateLimiterWithClient(client).Middleware(RateLimitConfig{Window: time.Minute, MaxRequests: 0, KeyPrefix: "fallback"}))
		store, global := regressionRedis(t)
		redisstore.Client = global
		if got := regressionRequest(t, router, "/").Code; got != http.StatusTooManyRequests {
			t.Fatalf("global fallback status = %d, want 429", got)
		}
		if count, err := store.Get("fallback:192.0.2.1"); err != nil || count != "1" {
			t.Fatalf("global count = %q, err = %v", count, err)
		}
		redisstore.Client = nil
	}
}

func TestRateLimitRegressionInjectedClientWins(t *testing.T) {
	globalStore, global := regressionRedis(t)
	regressionGlobal(t, global)
	store, client := regressionRedis(t)
	router := regressionRouter(NewRateLimiterWithClient(client).Middleware(DefaultRateLimitConfig()))
	if got := regressionRequest(t, router, "/").Code; got != http.StatusNoContent {
		t.Fatalf("injected client status = %d", got)
	}
	if !store.Exists("rate_limit:192.0.2.1") || len(globalStore.Keys()) != 0 {
		t.Fatal("request must use only the injected client and preserve the default key prefix")
	}
}

func TestRateLimitRegressionTTLRecoveryAndWindow(t *testing.T) {
	store, client := regressionRedis(t)
	const key = "window:192.0.2.1"
	if err := store.Set(key, "5"); err != nil {
		t.Fatal(err)
	}
	router := regressionRouter(NewRateLimiterWithClient(client).Middleware(RateLimitConfig{Window: time.Minute, MaxRequests: 1, KeyPrefix: "window"}))
	first := regressionRequest(t, router, "/")
	if first.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", first.Code)
	}
	var payload response.Response
	if err := json.Unmarshal(first.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ErrorCode != response.ErrorCodeRateLimited || payload.Message != "too many requests" {
		t.Fatalf("unexpected rejection: %s", first.Body.String())
	}
	if ttl := store.TTL(key); ttl != time.Minute {
		t.Fatalf("repaired TTL = %s, want 1m", ttl)
	}
	store.FastForward(20 * time.Second)
	if got := regressionRequest(t, router, "/").Code; got != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", got)
	}
	if ttl := store.TTL(key); ttl != 40*time.Second {
		t.Fatalf("existing TTL was refreshed: %s", ttl)
	}
	if count, err := store.Get(key); err != nil || count != "7" {
		t.Fatalf("rejected requests must increment: count=%q err=%v", count, err)
	}
	store.FastForward(40 * time.Second)
	if got := regressionRequest(t, router, "/").Code; got != http.StatusNoContent {
		t.Fatalf("new window status = %d, want 204", got)
	}
	if count, err := store.Get(key); err != nil || count != "1" {
		t.Fatalf("new window count=%q err=%v", count, err)
	}
	if ttl := store.TTL(key); ttl != time.Minute {
		t.Fatalf("new window TTL = %s", ttl)
	}
}

type regressionFaultClient struct {
	count                  int64
	incrErr, expireErr     error
	incrCalls, expireCalls int
}

func (s *regressionFaultClient) Incr(context.Context, string) *goredis.IntCmd {
	s.incrCalls++
	return goredis.NewIntResult(s.count, s.incrErr)
}
func (s *regressionFaultClient) Expire(context.Context, string, time.Duration) *goredis.BoolCmd {
	s.expireCalls++
	return goredis.NewBoolResult(false, s.expireErr)
}
func (s *regressionFaultClient) ExpireNX(context.Context, string, time.Duration) *goredis.BoolCmd {
	s.expireCalls++
	return goredis.NewBoolResult(false, s.expireErr)
}

func TestRateLimitRegressionRedisFailures(t *testing.T) {
	oldLogger := logger.Logger
	logger.Logger = zap.NewNop()
	t.Cleanup(func() { logger.Logger = oldLogger })
	failure := errors.New("redis unavailable")
	for _, tc := range []struct {
		name                string
		client              regressionFaultClient
		status, expireCalls int
	}{
		{"increment_failure", regressionFaultClient{count: 99, incrErr: failure}, http.StatusNoContent, 0},
		{"expiry_failure_below_limit", regressionFaultClient{count: 1, expireErr: failure}, http.StatusNoContent, 1},
		{"expiry_failure_over_limit", regressionFaultClient{count: 2, expireErr: failure}, http.StatusTooManyRequests, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := regressionRouter(NewRateLimiterWithClient(&tc.client).Middleware(RateLimitConfig{Window: time.Minute, MaxRequests: 1, KeyPrefix: "failure"}))
			if got := regressionRequest(t, router, "/").Code; got != tc.status {
				t.Fatalf("status=%d want=%d", got, tc.status)
			}
			if tc.client.incrCalls != 1 || tc.client.expireCalls != tc.expireCalls {
				t.Fatalf("calls: INCR=%d expiration=%d, want 1/%d", tc.client.incrCalls, tc.client.expireCalls, tc.expireCalls)
			}
		})
	}
}

func TestRateLimitRegressionProbeSkipsRedis(t *testing.T) {
	client := &regressionFaultClient{count: 99}
	router := regressionRouter(NewRateLimiterWithClient(client).Middleware(RateLimitConfig{MaxRequests: 0}))
	if got := regressionRequest(t, router, "/api/v1/health/ready").Code; got != http.StatusNoContent {
		t.Fatalf("probe status = %d", got)
	}
	if client.incrCalls != 0 || client.expireCalls != 0 {
		t.Fatal("probe touched Redis")
	}
}

func TestRateLimitRegressionConcurrentThreshold(t *testing.T) {
	store, client := regressionRedis(t)
	router := regressionRouter(NewRateLimiterWithClient(client).Middleware(RateLimitConfig{Window: time.Minute, MaxRequests: 10, KeyPrefix: "concurrent"}))
	statuses := make(chan int, 64)
	var workers sync.WaitGroup
	for i := 0; i < cap(statuses); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = "192.0.2.1:12345"
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			statuses <- recorder.Code
		}()
	}
	workers.Wait()
	close(statuses)
	allowed, rejected := 0, 0
	for status := range statuses {
		switch status {
		case http.StatusNoContent:
			allowed++
		case http.StatusTooManyRequests:
			rejected++
		default:
			t.Fatalf("unexpected status = %d", status)
		}
	}
	if allowed != 10 || rejected != 54 {
		t.Fatalf("allowed=%d rejected=%d, want 10/54", allowed, rejected)
	}
	if count, err := store.Get("concurrent:192.0.2.1"); err != nil || count != "64" {
		t.Fatalf("count=%q err=%v", count, err)
	}
}
