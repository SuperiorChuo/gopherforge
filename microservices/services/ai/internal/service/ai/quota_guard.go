package ai

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-admin-kit/services/ai/internal/dao"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// ErrQuotaExceeded 表示 AI 模型调用超出当前周期的配额上限。
var ErrQuotaExceeded = errors.New("ai model quota exceeded")

// QuotaGuard 为非 HTTP 中间件调用方（如 Agent Kernel 后台 Worker）提供与
// middleware.AIQuotaChecker 同口径的日/月配额校验。
type QuotaGuard struct {
	quotas *AIQuotaService
	usage  *dao.AIUsageLogDAO
	now    func() time.Time
}

func NewQuotaGuard(quotas *AIQuotaService, usage *dao.AIUsageLogDAO, now func() time.Time) *QuotaGuard {
	if now == nil {
		now = time.Now
	}
	return &QuotaGuard{quotas: quotas, usage: usage, now: now}
}

// Check 在超限时返回包装 ErrQuotaExceeded 的错误。
// 统计查询失败时放行（与既有中间件同口径），避免单次统计抖动阻断正常调用。
func (g *QuotaGuard) Check(ctx context.Context, userID, tenantID uint) error {
	if g == nil || g.quotas == nil || g.usage == nil {
		return nil
	}
	uid := uint64(userID)
	var tid *uint64
	if tenantID > 0 {
		value := uint64(tenantID)
		tid = &value
	}

	quota, err := g.quotas.GetQuota(ctx, &uid, tid)
	if err != nil || quota == nil || quota.Enabled == 0 {
		return nil
	}

	queryCtx, queryUserID, queryTenantID := scopeQuotaQuery(ctx, quota, &uid, tid)

	now := g.now()
	startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if err := g.checkWindow(queryCtx, queryUserID, queryTenantID, startOfDay, startOfDay.Add(24*time.Hour), quotaWindow{
		label:    "daily",
		requests: quota.DailyRequestLimit,
		tokens:   quota.DailyTokenLimit,
		cost:     quota.DailyCostLimit,
	}); err != nil {
		return err
	}

	if quota.MonthlyRequestLimit == nil && quota.MonthlyTokenLimit == nil && quota.MonthlyCostLimit == nil {
		return nil
	}
	startOfMonth := monthlyWindowStart(now, quota.ResetDayOfMonth)
	return g.checkWindow(queryCtx, queryUserID, queryTenantID, startOfMonth, startOfMonth.AddDate(0, 1, 0), quotaWindow{
		label:    "monthly",
		requests: quota.MonthlyRequestLimit,
		tokens:   quota.MonthlyTokenLimit,
		cost:     quota.MonthlyCostLimit,
	})
}

// scopeQuotaQuery aligns usage aggregation with the matched quota's scope:
//   - user: filter by userID (+ tenantID)
//   - tenant: aggregate across all users in the tenant (userID = nil)
//   - global: aggregate across the entire platform (DisableScope, userID/tenantID = nil)
func scopeQuotaQuery(ctx context.Context, quota *localmodel.AIQuota, userID, tenantID *uint64) (context.Context, *uint64, *uint64) {
	switch quota.Scope {
	case localmodel.AIQuotaScopeGlobal:
		return tenant.DisableScope(ctx), nil, nil
	case localmodel.AIQuotaScopeTenant:
		return ctx, nil, tenantID
	default:
		return ctx, userID, tenantID
	}
}

type quotaWindow struct {
	label    string
	requests *int
	tokens   *int
	cost     *float64
}

func (g *QuotaGuard) checkWindow(
	ctx context.Context,
	userID, tenantID *uint64,
	from, to time.Time,
	window quotaWindow,
) error {
	summary, err := g.usage.GetUsageSummary(ctx, from, to, userID, tenantID)
	if err != nil || summary == nil {
		return nil
	}
	// 0 或空表示不限，仅当上限 > 0 时触发阻断。
	if window.requests != nil && *window.requests > 0 && summary.TotalRequests >= *window.requests {
		return fmt.Errorf("%w: %s request limit %d/%d", ErrQuotaExceeded, window.label, summary.TotalRequests, *window.requests)
	}
	if window.tokens != nil && *window.tokens > 0 && summary.TotalTokens >= *window.tokens {
		return fmt.Errorf("%w: %s token limit %d/%d", ErrQuotaExceeded, window.label, summary.TotalTokens, *window.tokens)
	}
	if window.cost != nil && *window.cost > 0 && summary.TotalCost >= *window.cost {
		return fmt.Errorf("%w: %s cost limit %.2f/%.2f", ErrQuotaExceeded, window.label, summary.TotalCost, *window.cost)
	}
	return nil
}

// monthlyWindowStart 按配额配置的重置日算出当前计费月的起点。
// 重置日钳制在 1-28，避免 29-31 在短月里落空。
func monthlyWindowStart(now time.Time, resetDay int) time.Time {
	if resetDay < 1 {
		resetDay = 1
	}
	if resetDay > 28 {
		resetDay = 28
	}
	if now.Day() >= resetDay {
		return time.Date(now.Year(), now.Month(), resetDay, 0, 0, 0, 0, now.Location())
	}
	return time.Date(now.Year(), now.Month()-1, resetDay, 0, 0, 0, 0, now.Location())
}
