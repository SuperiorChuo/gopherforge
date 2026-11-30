package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	goredis "github.com/redis/go-redis/v9"
)

func TestAIRateLimiterMissingRedis(t *testing.T) {
	old := redisstore.Client
	redisstore.Client = nil
	t.Cleanup(func() { redisstore.Client = old })
	gin.SetMode(gin.TestMode)
	for name, limiter := range map[string]*RateLimiter{
		"default":      NewRateLimiter(),
		"typed_nil":    NewRateLimiterWithClient((*goredis.Client)(nil)),
		"nil_receiver": nil,
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if value := recover(); value != nil {
					t.Fatalf("AI limiter panicked: %v", value)
				}
			}()
			router := gin.New()
			router.Use(limiter.Middleware(DefaultRateLimitConfig()))
			router.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
			if recorder.Code != http.StatusNoContent {
				t.Fatalf("missing Redis status=%d", recorder.Code)
			}
		})
	}
}
