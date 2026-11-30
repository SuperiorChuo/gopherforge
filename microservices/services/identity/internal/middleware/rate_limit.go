package middleware

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/identity/internal/pkg/runtimeconfig"
	sharedmw "github.com/go-admin-kit/services/shared/pkg/middleware"
)

type (
	RateLimitRedisClient = sharedmw.RateLimitRedisClient
	RateLimitConfig      = sharedmw.RateLimitConfig
)

// RateLimiter keeps service policy defaults while sharing Redis enforcement.
type RateLimiter sharedmw.RateLimiter

func NewRateLimiter() *RateLimiter {
	return (*RateLimiter)(sharedmw.NewRateLimiter())
}

func NewRateLimiterWithClient(client RateLimitRedisClient) *RateLimiter {
	return (*RateLimiter)(sharedmw.NewRateLimiterWithClient(client))
}

func DefaultRateLimitConfig() RateLimitConfig {
	return sharedmw.DefaultRateLimitConfig()
}

func RateLimit(config RateLimitConfig) gin.HandlerFunc {
	return NewRateLimiter().Middleware(config)
}

func DynamicRateLimit(reader runtimeconfig.SecurityPolicyReader) gin.HandlerFunc {
	return NewRateLimiter().DynamicMiddleware(reader)
}

func RateLimitConfigFromPolicy(policy runtimeconfig.SecurityPolicy) RateLimitConfig {
	return RateLimitConfig{
		Window:      time.Duration(policy.RateLimitWindowSeconds) * time.Second,
		MaxRequests: policy.RateLimitMaxRequests,
		KeyPrefix:   "rate_limit",
	}
}

func (l *RateLimiter) Middleware(config RateLimitConfig) gin.HandlerFunc {
	return (*sharedmw.RateLimiter)(l).Middleware(config)
}

func (l *RateLimiter) DynamicMiddleware(reader runtimeconfig.SecurityPolicyReader) gin.HandlerFunc {
	if reader == nil {
		reader = runtimeconfig.DefaultSecurityPolicyReader()
	}
	return func(c *gin.Context) {
		if sharedmw.IsHealthProbePath(c.Request.URL.Path) {
			c.Next()
			return
		}
		policy := reader.SecurityPolicy(c.Request.Context())
		if !policy.RateLimitEnabled {
			c.Next()
			return
		}
		(*sharedmw.RateLimiter)(l).Apply(c, RateLimitConfigFromPolicy(policy))
	}
}
