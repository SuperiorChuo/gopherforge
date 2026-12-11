package system

import (
	"context"
	"testing"
	"time"

	localmodel "github.com/go-admin-kit/services/audit/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openAuditChainTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AuditLog{}); err != nil {
		t.Fatalf("automigrate audit_logs: %v", err)
	}
	return db
}

func TestAuditLogHashChainSealVerifyAndTamperDetection(t *testing.T) {
	db := openAuditChainTestDB(t)
	dao := NewAuditLogDAO(db)
	ctx := tenant.WithContext(context.Background(), 1)

	seed := []localmodel.AuditLog{
		{
			TenantID:   1,
			ActorType:  "operator",
			ActorID:    "admin",
			Action:     "update",
			TargetType: "user",
			TargetID:   "10",
			BeforeJSON: map[string]any{"status": 1, "role": "viewer"},
			AfterJSON:  map[string]any{"status": 1, "role": "editor"},
			Summary:    "promoted user",
			CreatedAt:  time.Now().Add(-2 * time.Minute),
		},
		{
			TenantID:   1,
			ActorType:  "operator",
			ActorID:    "admin",
			Action:     "delete",
			TargetType: "role",
			TargetID:   "3",
			BeforeJSON: map[string]any{"code": "temp"},
			Summary:    "deleted temp role",
			CreatedAt:  time.Now().Add(-1 * time.Minute),
		},
	}
	for i := range seed {
		if err := dao.CreateLogContext(ctx, &seed[i]); err != nil {
			t.Fatalf("create audit row %d: %v", i, err)
		}
	}

	// Before sealing, legacy unhashed rows are counted without failing validity.
	beforeSeal, err := dao.VerifyChainContext(ctx, 100)
	if err != nil {
		t.Fatalf("VerifyChainContext(before seal): %v", err)
	}
	if !beforeSeal.Valid || beforeSeal.LegacyUnhashed != 2 || beforeSeal.SealedCount != 0 {
		t.Fatalf("unexpected pre-seal result: %+v", beforeSeal)
	}

	// Seal legacy rows into contiguous SHA-256 chain.
	sealed, err := dao.SealChainContext(ctx, 100)
	if err != nil {
		t.Fatalf("SealChainContext(): %v", err)
	}
	if sealed.SealedCount != 2 || sealed.HeadHash == "" {
		t.Fatalf("unexpected seal result: %+v", sealed)
	}

	afterSeal, err := dao.VerifyChainContext(ctx, 100)
	if err != nil {
		t.Fatalf("VerifyChainContext(after seal): %v", err)
	}
	if !afterSeal.Valid || afterSeal.SealedCount != 2 || afterSeal.LegacyUnhashed != 0 || len(afterSeal.BrokenIDs) != 0 {
		t.Fatalf("expected clean sealed chain, got %+v", afterSeal)
	}

	// Tamper with the first row's summary directly in DB.
	if err := db.Model(&localmodel.AuditLog{}).Where("id = ?", seed[0].ID).Update("summary", "tampered summary").Error; err != nil {
		t.Fatalf("tamper row: %v", err)
	}

	afterTamper, err := dao.VerifyChainContext(ctx, 100)
	if err != nil {
		t.Fatalf("VerifyChainContext(after tamper): %v", err)
	}
	if afterTamper.Valid {
		t.Fatalf("expected Valid=false after tampering, got %+v", afterTamper)
	}
	if len(afterTamper.BrokenIDs) != 1 || afterTamper.BrokenIDs[0] != seed[0].ID {
		t.Fatalf("BrokenIDs = %v, want [%d]", afterTamper.BrokenIDs, seed[0].ID)
	}
}
