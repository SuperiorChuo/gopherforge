package ai

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func TestAPIKeyDAOAndDocumentWorkerTenantIsolation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIApiKey{}, &localmodel.AIDocument{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	keyDAO := NewAPIKeyDAO(db)
	docDAO := NewDocumentDAO(db)
	ctx := context.Background()
	now := time.Now().UTC()

	// Seed Tenant 1 and Tenant 2 keys.
	k1 := &localmodel.AIApiKey{TenantID: 1, Name: "t1-key", KeyPrefix: "gak_t1", KeyHash: "hash-t1"}
	k2 := &localmodel.AIApiKey{TenantID: 2, Name: "t2-key", KeyPrefix: "gak_t2", KeyHash: "hash-t2"}
	if err := keyDAO.Create(ctx, k1); err != nil {
		t.Fatalf("create k1: %v", err)
	}
	if err := keyDAO.Create(ctx, k2); err != nil {
		t.Fatalf("create k2: %v", err)
	}

	// Zero tenant without tenant context must fail closed (never fall back to tenant 1).
	if err := keyDAO.Create(ctx, &localmodel.AIApiKey{Name: "bad", KeyPrefix: "gak_bad", KeyHash: "hash-bad"}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("Create(0) err = %v, want ErrTenantRequired", err)
	}
	if _, err := keyDAO.ListByTenant(ctx, 0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListByTenant(0) err = %v, want ErrTenantRequired", err)
	}
	if _, err := keyDAO.GetByID(ctx, 0, k1.ID); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("GetByID(0) err = %v, want ErrTenantRequired", err)
	}
	if err := keyDAO.Revoke(ctx, 0, k1.ID, now); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("Revoke(0) err = %v, want ErrTenantRequired", err)
	}
	if err := keyDAO.Delete(ctx, 0, k1.ID); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("Delete(0) err = %v, want ErrTenantRequired", err)
	}

	// Conflicting context tenant vs argument must fail closed.
	t2Ctx := tenant.WithContext(ctx, 2)
	if _, err := keyDAO.ListByTenant(t2Ctx, 1); !errors.Is(err, dbscope.ErrTenantConflict) {
		t.Fatalf("ListByTenant(t2Ctx, 1) err = %v, want ErrTenantConflict", err)
	}

	// Context tenant fills zero argument cleanly and isolates rows.
	t2Keys, err := keyDAO.ListByTenant(t2Ctx, 0)
	if err != nil || len(t2Keys) != 1 || t2Keys[0].TenantID != 2 {
		t.Fatalf("ListByTenant(t2Ctx, 0) = (%+v, %v), want 1 tenant-2 key", t2Keys, err)
	}
	if _, err := keyDAO.GetByID(t2Ctx, 2, k1.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("tenant 2 GetByID(k1) err = %v, want ErrRecordNotFound", err)
	}

	// Explicit cross-tenant Gateway lookup and spend update work across tenants.
	got, err := keyDAO.GetByHash(ctx, "hash-t2")
	if err != nil || got.TenantID != 2 {
		t.Fatalf("GetByHash(hash-t2) = (%+v, %v), want tenant 2", got, err)
	}
	if err := keyDAO.RecordSpend(ctx, k2.ID, 1.25, now); err != nil {
		t.Fatalf("RecordSpend: %v", err)
	}

	// Background URL sync worker lists documents across all tenants explicitly.
	for _, d := range []*localmodel.AIDocument{
		{TenantID: 1, Title: "d1", SourceType: localmodel.AIDocSourceURL, SourceURI: "https://example.com/1", SyncIntervalMinutes: 30},
		{TenantID: 2, Title: "d2", SourceType: localmodel.AIDocSourceURL, SourceURI: "https://example.com/2", SyncIntervalMinutes: 30},
	} {
		if err := docDAO.CreateContext(ctx, d); err != nil {
			t.Fatalf("seed doc: %v", err)
		}
	}
	syncDocs, err := docDAO.ListAutoSyncURLDocumentsContext(ctx, 10)
	if err != nil || len(syncDocs) != 2 {
		t.Fatalf("ListAutoSyncURLDocumentsContext = (%d docs, %v), want 2", len(syncDocs), err)
	}
}
