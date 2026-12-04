package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-admin-kit/services/ai/internal/dao"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
)

// ErrHermesQuotaExceeded 表示 Hermes 模型代理调用被额度拦下。
// 通用配额守卫已迁至 internal/service/ai.QuotaGuard，此处保留薄包装兼容既有单测。
var ErrHermesQuotaExceeded = errors.New("hermes model quota exceeded")

type HermesQuotaGuard struct {
	guard *aisvc.QuotaGuard
}

func NewHermesQuotaGuard(quotas *AIQuotaService, usage *dao.AIUsageLogDAO, now func() time.Time) *HermesQuotaGuard {
	return &HermesQuotaGuard{guard: aisvc.NewQuotaGuard(quotas, usage, now)}
}

func (g *HermesQuotaGuard) Check(ctx context.Context, userID, tenantID uint) error {
	if g == nil || g.guard == nil {
		return nil
	}
	err := g.guard.Check(ctx, userID, tenantID)
	if err == nil {
		return nil
	}
	if errors.Is(err, aisvc.ErrQuotaExceeded) {
		detail := strings.TrimPrefix(err.Error(), aisvc.ErrQuotaExceeded.Error())
		return fmt.Errorf("%w%s", ErrHermesQuotaExceeded, detail)
	}
	return err
}
