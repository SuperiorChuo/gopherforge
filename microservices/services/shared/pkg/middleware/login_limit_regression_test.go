package middleware

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/logger"
	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

func loginNoPanic(t *testing.T, run func()) {
	t.Helper()
	defer func() {
		if value := recover(); value != nil {
			t.Errorf("login limiter panicked: %v", value)
		}
	}()
	run()
}

func TestLoginRegressionMissingRedis(t *testing.T) {
	regressionGlobal(t, nil)
	cfg := DefaultLoginLimitConfig()
	for _, tc := range []struct {
		name    string
		limiter *LoginLimiter
	}{
		{"default", NewLoginLimiter()},
		{"nil_interface", NewLoginLimiterWithClient(nil)},
		{"typed_nil_redis", NewLoginLimiterWithClient((*goredis.Client)(nil))},
		{"typed_nil_custom", NewLoginLimiterWithClient((*loginErrorClient)(nil))},
		{"zero_value", &LoginLimiter{}},
		{"nil_receiver", (*LoginLimiter)(nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, operation := range []string{"read", "record", "clear", "middleware"} {
				t.Run(operation, func(t *testing.T) {
					loginNoPanic(t, func() {
						switch operation {
						case "read":
							if locked, ttl := tc.limiter.IsLockedContext(context.Background(), "user:192.0.2.1", cfg); locked || ttl != 0 {
								t.Errorf("missing Redis reported locked=%v ttl=%s", locked, ttl)
							}
						case "record":
							tc.limiter.RecordFailureContext(context.Background(), "user:192.0.2.1", cfg)
						case "clear":
							tc.limiter.ClearContext(context.Background(), "user:192.0.2.1", cfg)
						case "middleware":
							router := regressionRouter(tc.limiter.Check(cfg))
							if got := regressionRequest(t, router, "/").Code; got != http.StatusNoContent {
								t.Errorf("missing Redis status=%d", got)
							}
						}
					})
				})
			}
		})
	}
}

func TestLoginRegressionNilInjectionUsesCurrentGlobal(t *testing.T) {
	regressionGlobal(t, nil)
	for _, client := range []LoginLimitRedisClient{nil, (*goredis.Client)(nil), (*loginErrorClient)(nil)} {
		limiter := NewLoginLimiterWithClient(client)
		store, global := regressionRedis(t)
		regressionGlobal(t, global)
		loginNoPanic(t, func() { limiter.RecordFailureContext(context.Background(), "fallback", DefaultLoginLimitConfig()) })
		if count, err := store.Get("login_limit:fallback"); err != nil || count != "1" {
			t.Errorf("global fallback count=%q err=%v", count, err)
		}
	}
}

func TestLoginRegressionInjectedClientAndSlidingAccountWindow(t *testing.T) {
	globalStore, global := regressionRedis(t)
	regressionGlobal(t, global)
	store, client := regressionRedis(t)
	oldLogger := logger.Logger
	logger.Logger = zap.NewNop()
	t.Cleanup(func() { logger.Logger = oldLogger })
	limiter := NewLoginLimiterWithClient(client)
	cfg := LoginLimitConfig{Window: time.Minute, MaxFailures: 3, LockDuration: 2 * time.Minute, KeyPrefix: "account"}
	const id = "alice:192.0.2.1"
	const key = "account:" + id
	ctx := context.Background()
	limiter.RecordFailureContext(ctx, id, cfg)
	store.FastForward(20 * time.Second)
	limiter.RecordFailureContext(ctx, id, cfg)
	if ttl := store.TTL(key); ttl != time.Minute {
		t.Fatalf("account failure must renew its window: ttl=%s", ttl)
	}
	if locked, _ := limiter.IsLockedContext(ctx, id, cfg); locked {
		t.Fatal("account locked before threshold")
	}
	limiter.RecordFailureContext(ctx, id, cfg)
	if locked, ttl := limiter.IsLockedContext(ctx, id, cfg); !locked || ttl != 2*time.Minute {
		t.Fatalf("threshold lock=%v ttl=%s", locked, ttl)
	}
	if len(globalStore.Keys()) != 0 {
		t.Fatal("injected limiter accessed global Redis")
	}
	limiter.ClearContext(ctx, id, cfg)
	if store.Exists(key) || store.Exists(key+":lock") {
		t.Fatal("successful login did not clear account counter and lock")
	}
	if locked, _ := limiter.IsLockedContext(ctx, id, cfg); locked {
		t.Fatal("account remains locked after clear")
	}
}

func TestLoginRegressionIPWindowRecovery(t *testing.T) {
	store, client := regressionRedis(t)
	regressionGlobal(t, client)
	cfg := DefaultIPFailureConfig()
	cfg.Window = time.Minute
	cfg.MaxFailures = 3
	cfg.BlockMinutes = 2 * time.Minute
	const ip = "192.0.2.1"
	key := cfg.KeyPrefix + ":" + ip
	if err := store.Set(key, "1"); err != nil {
		t.Fatal(err)
	}
	RecordIPFailureContext(context.Background(), ip, cfg)
	if ttl := store.TTL(key); ttl != time.Minute {
		t.Fatalf("missing IP counter TTL not repaired: %s", ttl)
	}
	if IsIPBlockedContext(context.Background(), ip) {
		t.Fatal("IP blocked before threshold")
	}
	store.FastForward(20 * time.Second)
	RecordIPFailureContext(context.Background(), ip, cfg)
	if ttl := store.TTL(key); ttl != 40*time.Second {
		t.Fatalf("IP window was extended: %s", ttl)
	}
	if !IsIPBlockedContext(context.Background(), ip) {
		t.Fatal("IP not blocked at threshold")
	}
	if ttl := store.TTL(cfg.KeyPrefix + ":block:" + ip); ttl != 2*time.Minute {
		t.Fatalf("block duration=%s", ttl)
	}
	store.FastForward(2 * time.Minute)
	if IsIPBlockedContext(context.Background(), ip) {
		t.Fatal("IP block did not expire")
	}
	RecordIPFailureContext(context.Background(), ip, cfg)
	if count, err := store.Get(key); err != nil || count != "1" {
		t.Fatalf("new IP window count=%q err=%v", count, err)
	}
	if IsIPBlockedContext(context.Background(), ip) {
		t.Fatal("stale failures blocked the new window")
	}
}

func TestLoginRegressionIPv6Identity(t *testing.T) {
	store, client := regressionRedis(t)
	regressionGlobal(t, client)
	cfg := DefaultIPFailureConfig()
	cfg.MaxFailures = 1
	const ip = "2001:db8::1"
	RecordIPFailureContext(context.Background(), ip, cfg)
	if count, err := store.Get(cfg.KeyPrefix + ":" + ip); err != nil || count != "1" {
		t.Fatalf("IPv6 counter count=%q err=%v keys=%v", count, err, store.Keys())
	}
	if !IsIPBlockedContext(context.Background(), ip) {
		t.Fatal("IPv6 block cannot be read using the same address")
	}
}

func TestLoginRegressionExplicitIPAcrossAccounts(t *testing.T) {
	for _, tc := range []struct{ ip, otherIP string }{
		{"192.0.2.1", "198.51.100.1"},
		{"2001:db8::1", "2001:db8:2::1"},
	} {
		t.Run(tc.ip, func(t *testing.T) {
			store, client := regressionRedis(t)
			regressionGlobal(t, client)
			cfg := DefaultLoginLimitConfig()
			cfg.IPShieldMaxFailures = 2
			cfg.IPShieldWindow = time.Minute
			cfg.IPShieldBlockMinutes = 2 * time.Minute
			for _, username := range []string{"Alice:tenant", "Bob"} {
				id := LoginIdentifier(username, tc.ip)
				RecordLoginFailureWithIPContext(context.Background(), id, tc.ip, cfg)
				if count, err := store.Get(cfg.KeyPrefix + ":" + id); err != nil || count != "1" {
					t.Fatalf("account counter count=%q err=%v", count, err)
				}
			}
			if count, err := store.Get("login_ip_fail:" + tc.ip); err != nil || count != "2" {
				t.Fatalf("cross-account IP counter count=%q err=%v", count, err)
			}
			if !IsIPBlockedContext(context.Background(), tc.ip) || IsIPBlockedContext(context.Background(), tc.otherIP) {
				t.Fatal("IP shield did not preserve the full client address")
			}
			if ttl := store.TTL("login_ip_fail:block:" + tc.ip); ttl != 2*time.Minute {
				t.Fatalf("IP shield ignored configured block duration: %s", ttl)
			}
		})
	}
}

type loginExpiryHook struct {
	fail  bool
	calls int
}

func (h *loginExpiryHook) DialHook(next goredis.DialHook) goredis.DialHook { return next }
func (h *loginExpiryHook) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return next
}
func (h *loginExpiryHook) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook {
	return func(ctx context.Context, cmd goredis.Cmder) error {
		if cmd.Name() == "expire" {
			h.calls++
			if h.fail {
				return errors.New("injected expiry failure")
			}
		}
		return next(ctx, cmd)
	}
}

func TestLoginRegressionRecoversFailedFirstIPExpiry(t *testing.T) {
	store, client := regressionRedis(t)
	regressionGlobal(t, client)
	hook := &loginExpiryHook{fail: true}
	client.AddHook(hook)
	cfg := DefaultIPFailureConfig()
	const ip = "192.0.2.2"
	key := cfg.KeyPrefix + ":" + ip
	RecordIPFailureContext(context.Background(), ip, cfg)
	if hook.calls != 1 || store.TTL(key) != 0 {
		t.Fatal("expiry failure injection did not leave an unexpired counter")
	}
	hook.fail = false
	RecordIPFailureContext(context.Background(), ip, cfg)
	if ttl := store.TTL(key); ttl != cfg.Window {
		t.Fatalf("IP counter did not recover after expiry failure: %s", ttl)
	}
	store.FastForward(time.Minute)
	RecordIPFailureContext(context.Background(), ip, cfg)
	if ttl := store.TTL(key); ttl != cfg.Window-time.Minute {
		t.Fatalf("repaired IP window renewed: %s", ttl)
	}
}

type loginErrorClient struct{ calls int }

func (c *loginErrorClient) Get(context.Context, string) *goredis.StringCmd {
	c.calls++
	return goredis.NewStringResult("", errors.New("unavailable"))
}
func (c *loginErrorClient) TTL(context.Context, string) *goredis.DurationCmd {
	c.calls++
	return goredis.NewDurationResult(0, errors.New("unavailable"))
}
func (c *loginErrorClient) Incr(context.Context, string) *goredis.IntCmd {
	c.calls++
	return goredis.NewIntResult(0, errors.New("unavailable"))
}
func (c *loginErrorClient) Expire(context.Context, string, time.Duration) *goredis.BoolCmd {
	c.calls++
	return goredis.NewBoolResult(false, errors.New("unavailable"))
}
func (c *loginErrorClient) Set(context.Context, string, any, time.Duration) *goredis.StatusCmd {
	c.calls++
	return goredis.NewStatusResult("", errors.New("unavailable"))
}
func (c *loginErrorClient) Del(context.Context, ...string) *goredis.IntCmd {
	c.calls++
	return goredis.NewIntResult(0, errors.New("unavailable"))
}

func TestLoginRegressionRedisFailureRemainsBestEffort(t *testing.T) {
	client := &loginErrorClient{}
	limiter := NewLoginLimiterWithClient(client)
	cfg := DefaultLoginLimitConfig()
	ctx := context.Background()
	if locked, ttl := limiter.IsLockedContext(ctx, "user", cfg); locked || ttl != 0 {
		t.Fatalf("failed read reported locked=%v ttl=%s", locked, ttl)
	}
	limiter.RecordFailureContext(ctx, "user", cfg)
	if client.calls != 2 {
		t.Fatal("failed INCR should not attempt expiry or lock writes")
	}
	limiter.ClearContext(ctx, "user", cfg)
	if got := regressionRequest(t, regressionRouter(limiter.Check(cfg)), "/").Code; got != http.StatusNoContent {
		t.Fatalf("Redis failure status=%d", got)
	}
}
