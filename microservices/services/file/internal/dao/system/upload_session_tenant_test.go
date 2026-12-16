package system

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	localmodel "github.com/go-admin-kit/services/file/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func TestUploadSessionTenantFailClosedAndCrossTenantWorkers(t *testing.T) {
	// Zero-tenant calls on sqlmock must fail closed with zero SQL round-trips.
	mockDB, _ := setupSystemDAOTestDB(t)
	mockDAO := NewUploadSessionDAO(mockDB)
	ctx := context.Background()

	if _, err := mockDAO.ListByTenantContext(ctx, 0, 10); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListByTenantContext(0) err = %v, want ErrTenantRequired", err)
	}
	if _, err := mockDAO.CountPendingByTenantContext(ctx, 0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("CountPendingByTenantContext(0) err = %v, want ErrTenantRequired", err)
	}
	if _, err := mockDAO.ListActiveIDsByTenantContext(ctx, 0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListActiveIDsByTenantContext(0) err = %v, want ErrTenantRequired", err)
	}
	if _, err := mockDAO.GetPendingByHashContext(ctx, "hash-a", 0, 1); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("GetPendingByHashContext(0) err = %v, want ErrTenantRequired", err)
	}
	if _, err := NewFileDAO(mockDB).GetTenantStorageQuotaContext(ctx, 0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("GetTenantStorageQuotaContext(0) err = %v, want ErrTenantRequired", err)
	}

	// Conflicting request context tenant vs explicit tenant argument must fail closed.
	t2Ctx := tenant.WithContext(ctx, 2)
	if _, err := mockDAO.ListByTenantContext(t2Ctx, 1, 10); !errors.Is(err, dbscope.ErrTenantConflict) {
		t.Fatalf("ListByTenantContext(t2Ctx, 1) err = %v, want ErrTenantConflict", err)
	}

	// End-to-end sqlite verification of tenant isolation and explicit worker queries.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.UploadSession{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	dao := NewUploadSessionDAO(db)
	now := time.Now().UTC()

	for _, s := range []*localmodel.UploadSession{
		{TenantID: 1, UserID: 11, FileName: "t1-active.bin", Hash: "h1", Status: "pending", ExpiresAt: now.Add(time.Hour)},
		{TenantID: 2, UserID: 22, FileName: "t2-active.bin", Hash: "h2", Status: "pending", ExpiresAt: now.Add(time.Hour)},
		{TenantID: 2, UserID: 22, FileName: "t2-expired.bin", Hash: "h3", Status: "pending", ExpiresAt: now.Add(-time.Hour)},
	} {
		if err := dao.CreateContext(ctx, s); err != nil {
			t.Fatalf("seed upload session: %v", err)
		}
	}

	t1Rows, err := dao.ListByTenantContext(ctx, 1, 20)
	if err != nil || len(t1Rows) != 1 || t1Rows[0].TenantID != 1 {
		t.Fatalf("ListByTenantContext(1) = (%+v, %v), want 1 tenant-1 row", t1Rows, err)
	}
	t1Count, err := dao.CountPendingByTenantContext(ctx, 1)
	if err != nil || t1Count != 1 {
		t.Fatalf("CountPendingByTenantContext(1) = (%d, %v), want 1", t1Count, err)
	}
	t1IDs, err := dao.ListActiveIDsByTenantContext(ctx, 1)
	if err != nil || len(t1IDs) != 1 {
		t.Fatalf("ListActiveIDsByTenantContext(1) = (%v, %v), want 1 id", t1IDs, err)
	}

	// Cross-tenant background workers see all tenants explicitly.
	allActive, err := dao.ListAllActiveIDsContext(ctx)
	if err != nil || len(allActive) != 3 {
		t.Fatalf("ListAllActiveIDsContext() = (%v, %v), want 3 ids", allActive, err)
	}
	expiredIDs, err := dao.ListExpiredIDsContext(ctx, now, 10)
	if err != nil || len(expiredIDs) != 1 {
		t.Fatalf("ListExpiredIDsContext() = (%v, %v), want 1 id", expiredIDs, err)
	}
	pruned, err := dao.PruneExpiredContext(ctx, now)
	if err != nil || pruned != 1 {
		t.Fatalf("PruneExpiredContext() = (%d, %v), want 1", pruned, err)
	}
}
