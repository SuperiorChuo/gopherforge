package ai

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/ai/internal/dao"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func TestQuotaGuardRejectsDailyAndMonthlyOverages(t *testing.T) {
	dsn := fmt.Sprintf("file:ai-quota-guard-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIQuota{}, &localmodel.AIUsageLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	userID := uint64(42)
	tenantID := uint64(7)
	ctx := tenant.WithContext(context.Background(), uint(tenantID))

	dailyLimit := 1
	monthlyTokenLimit := 100
	if err := db.Create(&localmodel.AIQuota{
		Scope:             localmodel.AIQuotaScopeUser,
		ScopeID:           &userID,
		DailyRequestLimit: &dailyLimit,
		MonthlyTokenLimit: &monthlyTokenLimit,
		ResetDayOfMonth:   1,
		Enabled:           1,
	}).Error; err != nil {
		t.Fatalf("create quota: %v", err)
	}

	guard := NewQuotaGuard(NewAIQuotaService(dao.NewAIQuotaDAO(db)), dao.NewAIUsageLogDAO(db), func() time.Time { return now })
	if err := guard.Check(ctx, uint(userID), uint(tenantID)); err != nil {
		t.Fatalf("expected under-limit check to succeed, got %v", err)
	}

	// 前一天产生 120 token：未触发日请求上限，但已超出月 token 上限。
	yesterdayTokens := 120
	if err := db.Create(&localmodel.AIUsageLog{
		ModelID:     1,
		ModelName:   "gpt-4o-mini",
		UserID:      &userID,
		TenantID:    &tenantID,
		Operation:   localmodel.AIOperationAgent,
		TotalTokens: &yesterdayTokens,
		Cost:        0.02,
		Status:      localmodel.AIUsageStatusSuccess,
		CreatedAt:   now.Add(-24 * time.Hour),
	}).Error; err != nil {
		t.Fatalf("create yesterday usage log: %v", err)
	}

	if err := guard.Check(ctx, uint(userID), uint(tenantID)); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected monthly ErrQuotaExceeded, got %v", err)
	}

	// 当日产生 1 次请求：触发日请求上限。
	todayTokens := 10
	if err := db.Create(&localmodel.AIUsageLog{
		ModelID:     1,
		ModelName:   "gpt-4o-mini",
		UserID:      &userID,
		TenantID:    &tenantID,
		Operation:   localmodel.AIOperationAgent,
		TotalTokens: &todayTokens,
		Cost:        0.01,
		Status:      localmodel.AIUsageStatusSuccess,
		CreatedAt:   now.Add(-10 * time.Minute),
	}).Error; err != nil {
		t.Fatalf("create today usage log: %v", err)
	}

	if err := guard.Check(ctx, uint(userID), uint(tenantID)); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected daily ErrQuotaExceeded, got %v", err)
	}
}
