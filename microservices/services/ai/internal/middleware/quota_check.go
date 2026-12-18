package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/ai/internal/dao"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

// AIQuotaChecker 配额检查器（用于 HTTP 中间件限流，统一复用 aisvc.QuotaGuard 口径）
type AIQuotaChecker struct {
	quotaService *aisvc.AIQuotaService
	usageDAO     *dao.AIUsageLogDAO
	guard        *aisvc.QuotaGuard
	db           *gorm.DB
}

// NewAIQuotaChecker 创建配额检查器
func NewAIQuotaChecker(quotaService *aisvc.AIQuotaService, usageDAO *dao.AIUsageLogDAO, db *gorm.DB) *AIQuotaChecker {
	return &AIQuotaChecker{
		quotaService: quotaService,
		usageDAO:     usageDAO,
		guard:        aisvc.NewQuotaGuard(quotaService, usageDAO, nil),
		db:           db,
	}
}

func extractUintUserID(raw any) (uint, bool) {
	switch v := raw.(type) {
	case uint:
		return v, true
	case uint64:
		return uint(v), true
	case int:
		if v >= 0 {
			return uint(v), true
		}
	case int64:
		if v >= 0 {
			return uint(v), true
		}
	case float64:
		if v >= 0 {
			return uint(v), true
		}
	}
	return 0, false
}

// CheckQuota 返回配额检查中间件
func (c *AIQuotaChecker) CheckQuota() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		// 只拦截 AI 调用接口（chat/embed/image/kb search）
		if !isAICallEndpoint(ctx.Request.URL.Path) {
			ctx.Next()
			return
		}

		rawUserID, exists := ctx.Get("user_id")
		if !exists {
			ctx.Next()
			return
		}
		userIDUint, ok := extractUintUserID(rawUserID)
		if !ok {
			ctx.Next()
			return
		}

		guard := c.guard
		if guard == nil {
			guard = aisvc.NewQuotaGuard(c.quotaService, c.usageDAO, nil)
		}
		tenantID := tenant.FromContextOrDefault(ctx.Request.Context())
		if err := guard.Check(ctx.Request.Context(), userIDUint, tenantID); err != nil {
			ctx.JSON(http.StatusTooManyRequests, gin.H{
				"code":    429,
				"message": err.Error(),
			})
			ctx.Abort()
			return
		}

		ctx.Next()
	}
}

// isAICallEndpoint 判断是否为 AI 调用接口
func isAICallEndpoint(path string) bool {
	aiCallPaths := []string{
		"/api/v1/ai/chat",
		"/api/v1/ai/compose",
		"/api/v1/ai/image",
		"/api/v1/ai/logs/insight",
		"/api/v1/ai/kb/search",
		"/api/v1/ai/kb/debug-retrieval",
	}
	for _, p := range aiCallPaths {
		if path == p {
			return true
		}
	}
	return false
}
