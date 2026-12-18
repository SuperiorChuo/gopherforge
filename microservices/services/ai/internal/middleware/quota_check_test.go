package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestQuotaCheckerNoPanicOnNonUintUserIDAndCoversDebugRetrieval(t *testing.T) {
	gin.SetMode(gin.TestMode)
	checker := NewAIQuotaChecker(nil, nil, nil)

	if !isAICallEndpoint("/api/v1/ai/kb/debug-retrieval") {
		t.Fatal("expected /api/v1/ai/kb/debug-retrieval to be covered by AI quota check")
	}

	for _, tc := range []struct {
		name string
		val  any
	}{
		{"uint", uint(7)},
		{"uint64", uint64(7)},
		{"int", 7},
		{"int64", int64(7)},
		{"float64", float64(7)},
		{"string_should_not_panic", "7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set("user_id", tc.val)
				c.Next()
			})
			r.Use(checker.CheckQuota())
			r.POST("/api/v1/ai/kb/debug-retrieval", func(c *gin.Context) {
				c.Status(http.StatusOK)
			})
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/kb/debug-retrieval", nil)
			r.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", w.Code)
			}
		})
	}
}
