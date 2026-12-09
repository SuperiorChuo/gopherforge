package middleware

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	"github.com/go-admin-kit/services/shared/pkg/response"
	goredis "github.com/redis/go-redis/v9"
)

// RateLimitRedisClient is the Redis command subset used by RateLimiter.
// Expire is retained for compatibility with the service interfaces.
type RateLimitRedisClient interface {
	Incr(ctx context.Context, key string) *goredis.IntCmd
	Expire(ctx context.Context, key string, expiration time.Duration) *goredis.BoolCmd
	ExpireNX(ctx context.Context, key string, expiration time.Duration) *goredis.BoolCmd
}

// RateLimiter enforces request rate limits. Its zero value uses the current
// package Redis client; a missing client leaves requests unrestricted.
type RateLimiter struct {
	client RateLimitRedisClient
}

func NewRateLimiter() *RateLimiter {
	return &RateLimiter{}
}

// NewRateLimiterWithClient uses client when non-nil, otherwise the current
// package Redis client. Typed nil clients follow the same fallback rule.
func NewRateLimiterWithClient(client RateLimitRedisClient) *RateLimiter {
	return &RateLimiter{client: client}
}

type RateLimitConfig struct {
	Window      time.Duration
	MaxRequests int
	KeyPrefix   string
}

func DefaultRateLimitConfig() RateLimitConfig {
	return RateLimitConfig{Window: time.Minute, MaxRequests: 60, KeyPrefix: "rate_limit"}
}

func (l *RateLimiter) Middleware(config RateLimitConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		if IsHealthProbePath(c.Request.URL.Path) {
			c.Next()
			return
		}
		l.Apply(c, config)
	}
}

// rateLimitIncrExpireScript atomically increments the window counter and ensures
// a TTL exists in a single Redis round-trip (EVALSHA). Uses PTTL instead of
// EXPIRE NX for compatibility with both Redis 7+/8 and miniredis test servers.
var rateLimitIncrExpireScript = goredis.NewScript(`
local current = redis.call('INCR', KEYS[1])
if current == 1 or redis.call('PTTL', KEYS[1]) < 0 then
    redis.call('PEXPIRE', KEYS[1], tonumber(ARGV[1]))
end
return current
`)

// Apply counts and evaluates a request against the resolved policy. Dynamic
// policy adapters must bypass health probes before reading their policy and
// calling Apply, so probes never depend on policy storage or Redis.
func (l *RateLimiter) Apply(c *gin.Context, config RateLimitConfig) {
	client := l.redisClient()
	if client == nil {
		c.Next()
		return
	}
	key := fmt.Sprintf("%s:%s", config.KeyPrefix, c.ClientIP())
	ctx := c.Request.Context()
	var (
		count int64
		err   error
	)
	if scripter, ok := client.(goredis.Scripter); ok && config.Window > 0 {
		windowMs := config.Window.Milliseconds()
		if windowMs <= 0 {
			windowMs = 1
		}
		count, err = rateLimitIncrExpireScript.Run(ctx, scripter, []string{key}, windowMs).Int64()
		if err != nil {
			logger.Error("rate limit check failed", logger.Err(err))
			c.Next()
			return
		}
	} else {
		count, err = client.Incr(ctx, key).Result()
		if err != nil {
			logger.Error("rate limit check failed", logger.Err(err))
			c.Next()
			return
		}
		// Repair an interrupted INCR/EXPIRE sequence without extending an existing
		// window. Even rejected requests can repair a key that has lost its TTL.
		if err := client.ExpireNX(ctx, key, config.Window).Err(); err != nil {
			logger.Error("rate limit expire failed", logger.Err(err))
		}
	}
	if count > int64(config.MaxRequests) {
		response.ErrorWithCode(c, 429, response.ErrorCodeRateLimited, "too many requests")
		c.Abort()
		return
	}
	c.Next()
}

func (l *RateLimiter) redisClient() RateLimitRedisClient {
	if l != nil && !redisClientIsNil(l.client) {
		return l.client
	}
	// Check the concrete pointer before converting it to an interface.
	client := redisstore.Client
	if client == nil {
		return nil
	}
	return client
}

func redisClientIsNil(client any) bool {
	if client == nil {
		return true
	}
	value := reflect.ValueOf(client)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}
