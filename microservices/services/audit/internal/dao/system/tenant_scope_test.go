package system

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	localmodel "github.com/go-admin-kit/services/audit/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func TestAuditEventDAOsFailClosedWithoutTenantAndSupportWorkers(t *testing.T) {
	// Missing tenant on sqlmock must fail closed with zero SQL executed.
	mockDB, _ := setupSystemDAOTestDB(t)
	riskMock := NewLoginRiskEventDAO(mockDB)
	secMock := NewSecurityEventDAO(mockDB)
	ctx := context.Background()

	if _, _, err := riskMock.ListContext(ctx, pagination.PageRequest{Page: 1, PageSize: 10}, LoginRiskEventFilter{}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("LoginRiskEventDAO.ListContext(no tenant) err = %v, want ErrTenantRequired", err)
	}
	if err := riskMock.MarkProcessedContext(ctx, 1, 9); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("LoginRiskEventDAO.MarkProcessedContext(no tenant) err = %v, want ErrTenantRequired", err)
	}
	if _, _, err := secMock.ListContext(ctx, pagination.PageRequest{Page: 1, PageSize: 10}, SecurityEventFilter{}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("SecurityEventDAO.ListContext(no tenant) err = %v, want ErrTenantRequired", err)
	}
	if err := secMock.CreateContext(ctx, &localmodel.SecurityEvent{Rule: "r"}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("SecurityEventDAO.CreateContext(no tenant) err = %v, want ErrTenantRequired", err)
	}

	// End-to-end sqlite verification of tenant isolation and explicit cross-tenant workers.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&localmodel.LoginRiskEvent{},
		&localmodel.SecurityEvent{},
		&localmodel.AuditLog{},
		&localmodel.LoginLog{},
		&localmodel.OperationLog{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	riskDAO := NewLoginRiskEventDAO(db)
	secDAO := NewSecurityEventDAO(db)
	auditDAO := NewAuditLogDAO(db)
	loginDAO := NewLoginLogDAO(db)
	opDAO := NewOperationLogDAO(db)

	t1Ctx := tenant.WithContext(ctx, 1)
	t2Ctx := tenant.WithContext(ctx, 2)
	now := time.Now().UTC()

	r1 := &localmodel.LoginRiskEvent{TenantID: 1, UserID: 10, Username: "alice", IP: "1.1.1.1", Reason: "new_ip", CreatedAt: now.Add(-48 * time.Hour)}
	r2 := &localmodel.LoginRiskEvent{TenantID: 2, UserID: 20, Username: "bob", IP: "2.2.2.2", Reason: "new_ip", CreatedAt: now}
	if err := riskDAO.CreateContext(t1Ctx, r1); err != nil {
		t.Fatalf("create risk t1: %v", err)
	}
	if err := riskDAO.CreateContext(t2Ctx, r2); err != nil {
		t.Fatalf("create risk t2: %v", err)
	}

	// Tenant 2 cannot see or process Tenant 1's login risk event.
	t2Risks, total, err := riskDAO.ListContext(t2Ctx, pagination.PageRequest{Page: 1, PageSize: 20}, LoginRiskEventFilter{})
	if err != nil || total != 1 || len(t2Risks) != 1 || t2Risks[0].TenantID != 2 {
		t.Fatalf("ListContext(t2) = (%+v, %d, %v), want 1 tenant-2 row", t2Risks, total, err)
	}
	if err := riskDAO.MarkProcessedContext(t2Ctx, r1.ID, 99); err != nil {
		t.Fatalf("MarkProcessedContext(t2, r1): %v", err)
	}
	var checkR1 localmodel.LoginRiskEvent
	if err := db.First(&checkR1, r1.ID).Error; err != nil {
		t.Fatalf("reload r1: %v", err)
	}
	if checkR1.Processed {
		t.Fatalf("tenant 2 mutated tenant 1 login risk event")
	}

	// Explicit cross-tenant admin context sees both tenants.
	allRisks, allTotal, err := riskDAO.ListContext(dbscope.WithCrossTenant(ctx), pagination.PageRequest{Page: 1, PageSize: 20}, LoginRiskEventFilter{})
	if err != nil || allTotal != 2 || len(allRisks) != 2 {
		t.Fatalf("ListContext(cross-tenant) = (%d rows, %d, %v), want 2", len(allRisks), allTotal, err)
	}

	// Background retention worker deletes old risk events across tenants.
	deletedRisks, err := riskDAO.DeleteBeforeContext(ctx, now.Add(-24*time.Hour))
	if err != nil || deletedRisks != 1 {
		t.Fatalf("DeleteBeforeContext = (%d, %v), want 1", deletedRisks, err)
	}

	// Security events: tenant-scoped reads fail closed without tenant and isolate tenants;
	// detector worker helpers run explicitly cross-tenant.
	s1 := &localmodel.SecurityEvent{TenantID: 1, Rule: "burst", Severity: "warning", Summary: "t1", ActorID: "u1", OccurredAt: now}
	s2 := &localmodel.SecurityEvent{TenantID: 2, Rule: "burst", Severity: "warning", Summary: "t2", ActorID: "u2", OccurredAt: now}
	if err := secDAO.CreateContext(ctx, s1); err != nil {
		t.Fatalf("create sec t1: %v", err)
	}
	if err := secDAO.CreateContext(ctx, s2); err != nil {
		t.Fatalf("create sec t2: %v", err)
	}
	t1Secs, sTotal, err := secDAO.ListContext(t1Ctx, pagination.PageRequest{Page: 1, PageSize: 20}, SecurityEventFilter{})
	if err != nil || sTotal != 1 || len(t1Secs) != 1 || t1Secs[0].TenantID != 1 {
		t.Fatalf("SecurityEventDAO.ListContext(t1) = (%+v, %d, %v), want 1 tenant-1 row", t1Secs, sTotal, err)
	}
	if hit, err := secDAO.RecentRuleHitContext(ctx, "burst", "u2", now.Add(-time.Hour)); err != nil || !hit {
		t.Fatalf("RecentRuleHitContext = (%v, %v), want (true, nil)", hit, err)
	}
	if err := secDAO.MarkNotifiedContext(ctx, s2.ID); err != nil {
		t.Fatalf("MarkNotifiedContext: %v", err)
	}

	// Background audit detector & retention workers work across tenants.
	if err := auditDAO.CreateLogContext(t1Ctx, &localmodel.AuditLog{ActorID: "u1", Action: "delete", CreatedAt: now}); err != nil {
		t.Fatalf("create audit log t1: %v", err)
	}
	if err := auditDAO.CreateLogContext(t2Ctx, &localmodel.AuditLog{ActorID: "u2", Action: "delete", CreatedAt: now}); err != nil {
		t.Fatalf("create audit log t2: %v", err)
	}
	counts, err := auditDAO.CountActorActionsWithinContext(ctx, now.Add(-time.Minute), now.Add(time.Minute), "action = ?", "delete")
	if err != nil || len(counts) != 2 {
		t.Fatalf("CountActorActionsWithinContext = (%+v, %v), want 2 actors", counts, err)
	}

	if err := loginDAO.CreateContext(t1Ctx, &localmodel.LoginLog{Username: "a", CreatedAt: now.Add(-48 * time.Hour)}); err != nil {
		t.Fatalf("seed login log t1: %v", err)
	}
	if err := loginDAO.CreateContext(t2Ctx, &localmodel.LoginLog{Username: "b", CreatedAt: now.Add(-48 * time.Hour)}); err != nil {
		t.Fatalf("seed login log t2: %v", err)
	}
	if n, err := loginDAO.DeleteAllTenantsBeforeContext(t1Ctx, now.Add(-24*time.Hour)); err != nil || n != 2 {
		t.Fatalf("DeleteAllTenantsBeforeContext = (%d, %v), want 2", n, err)
	}

	if err := opDAO.CreateLogContext(t1Ctx, &localmodel.OperationLog{Username: "a", CreatedAt: now.Add(-48 * time.Hour)}); err != nil {
		t.Fatalf("seed op log t1: %v", err)
	}
	if err := opDAO.CreateLogContext(t2Ctx, &localmodel.OperationLog{Username: "b", CreatedAt: now.Add(-48 * time.Hour)}); err != nil {
		t.Fatalf("seed op log t2: %v", err)
	}
	if n, err := opDAO.DeleteLogsAllTenantsBeforeContext(t1Ctx, now.Add(-24*time.Hour)); err != nil || n != 2 {
		t.Fatalf("DeleteLogsAllTenantsBeforeContext = (%d, %v), want 2", n, err)
	}
}
