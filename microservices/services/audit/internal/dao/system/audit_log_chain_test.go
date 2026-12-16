package system

import (
	"context"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	localmodel "github.com/go-admin-kit/services/audit/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/driver/postgres"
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

func TestAuditLogHashChainV2DetectsTimestampIDAndDelimiterAmbiguity(t *testing.T) {
	db := openAuditChainTestDB(t)
	dao := NewAuditLogDAO(db)
	ctx := tenant.WithContext(context.Background(), 1)

	ts := time.Date(2026, 6, 15, 10, 0, 0, 123456000, time.UTC)
	row := localmodel.AuditLog{
		TenantID:   1,
		ActorType:  "operator",
		ActorID:    "alice",
		Action:     "update",
		TargetType: "user",
		TargetID:   "7",
		Summary:    "role updated",
		CreatedAt:  ts,
	}
	if err := dao.CreateLogContext(ctx, &row); err != nil {
		t.Fatalf("create row: %v", err)
	}
	if _, err := dao.SealChainContext(ctx, 10); err != nil {
		t.Fatalf("seal: %v", err)
	}

	// Backdating created_at MUST invalidate the v2 hash.
	if err := db.Model(&localmodel.AuditLog{}).Where("id = ?", row.ID).
		Update("created_at", ts.Add(-time.Hour)).Error; err != nil {
		t.Fatalf("backdate created_at: %v", err)
	}
	res, err := dao.VerifyChainContext(ctx, 10)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if res.Valid || len(res.BrokenIDs) != 1 || res.BrokenIDs[0] != row.ID {
		t.Fatalf("expected backdated row to fail verification, got %+v", res)
	}

	// Canonical JSON v2 prevents pipe-delimiter collisions across adjacent fields.
	a := &localmodel.AuditLog{ID: 1, TenantID: 1, ActorType: "op", ActorID: "x|y", Action: "z", CreatedAt: ts}
	b := &localmodel.AuditLog{ID: 1, TenantID: 1, ActorType: "op", ActorID: "x", Action: "y|z", CreatedAt: ts}
	if ComputeAuditEntryHash("", a) == ComputeAuditEntryHash("", b) {
		t.Fatal("v2 hash suffered delimiter collision across adjacent fields")
	}
	c := &localmodel.AuditLog{ID: 2, TenantID: 1, ActorType: "op", ActorID: "x|y", Action: "z", CreatedAt: ts}
	if ComputeAuditEntryHash("", a) == ComputeAuditEntryHash("", c) {
		t.Fatal("v2 hash did not include row ID")
	}
}

func TestAuditLogHashChainVerifiesLegacyV1AndSealsMonotonically(t *testing.T) {
	db := openAuditChainTestDB(t)
	dao := NewAuditLogDAO(db)
	ctx := tenant.WithContext(context.Background(), 1)

	// Seed row 1 unsealed (older legacy row), row 2 already sealed with legacy v1 hash, and row 3 unsealed.
	t1 := time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)
	r1 := localmodel.AuditLog{ID: 1, TenantID: 1, ActorType: "op", ActorID: "a", Action: "create", TargetType: "u", TargetID: "1", Summary: "old unsealed", CreatedAt: t1}
	r2 := localmodel.AuditLog{ID: 2, TenantID: 1, ActorType: "op", ActorID: "a", Action: "update", TargetType: "u", TargetID: "2", Summary: "legacy v1 sealed", CreatedAt: t1.Add(time.Minute)}
	r2.EntryHash = computeAuditEntryHashV1("", &r2)
	r3 := localmodel.AuditLog{ID: 3, TenantID: 1, ActorType: "op", ActorID: "a", Action: "delete", TargetType: "u", TargetID: "3", Summary: "new v2 row", CreatedAt: t1.Add(2 * time.Minute)}
	for _, r := range []*localmodel.AuditLog{&r1, &r2, &r3} {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed row %d: %v", r.ID, err)
		}
	}

	// Seal must ONLY seal rows with id > latestSealed.ID (row 3), NOT row 1!
	sealed, err := dao.SealChainContext(ctx, 100)
	if err != nil {
		t.Fatalf("SealChainContext: %v", err)
	}
	if sealed.SealedCount != 1 {
		t.Fatalf("SealedCount = %d, want 1 (strictly id > 2)", sealed.SealedCount)
	}

	var r1After, r3After localmodel.AuditLog
	db.First(&r1After, 1)
	db.First(&r3After, 3)
	if r1After.EntryHash != "" {
		t.Fatalf("expected older unsealed row 1 to remain unsealed, got entry_hash=%q", r1After.EntryHash)
	}
	if r3After.PrevHash != r2.EntryHash || r3After.EntryHash != ComputeAuditEntryHash(r2.EntryHash, &r3After) {
		t.Fatalf("row 3 not chained onto row 2 with v2 hash: %+v", r3After)
	}

	// VerifyChainContext validates legacy v1 row 2 + new v2 row 3 cleanly while counting row 1 as LegacyUnhashed.
	verifyRes, err := dao.VerifyChainContext(ctx, 100)
	if err != nil {
		t.Fatalf("VerifyChainContext: %v", err)
	}
	if !verifyRes.Valid || verifyRes.SealedCount != 2 || verifyRes.LegacyUnhashed != 1 || len(verifyRes.BrokenIDs) != 0 {
		t.Fatalf("unexpected verify result: %+v", verifyRes)
	}
}

func TestAuditLogHashChainConcurrentSealStaysLinear(t *testing.T) {
	db := openAuditChainTestDB(t)
	dao := NewAuditLogDAO(db)
	ctx := tenant.WithContext(context.Background(), 1)

	for i := 0; i < 8; i++ {
		row := localmodel.AuditLog{
			TenantID:   1,
			ActorType:  "operator",
			ActorID:    "admin",
			Action:     "update",
			TargetType: "setting",
			TargetID:   "k",
			Summary:    "concurrent test",
			CreatedAt:  time.Now().UTC().Add(time.Duration(i) * time.Second),
		}
		if err := dao.CreateLogContext(ctx, &row); err != nil {
			t.Fatalf("seed row %d: %v", i, err)
		}
	}

	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := dao.SealChainContext(ctx, 100)
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent SealChainContext error: %v", err)
	}

	verifyRes, err := dao.VerifyChainContext(ctx, 100)
	if err != nil {
		t.Fatalf("VerifyChainContext: %v", err)
	}
	if !verifyRes.Valid || verifyRes.SealedCount != 8 || len(verifyRes.BrokenIDs) != 0 {
		t.Fatalf("concurrent sealing forked chain: %+v", verifyRes)
	}
}

func TestAuditLogHashChainPostgresAcquiresAdvisoryLockAndFiltersMonotonically(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("gorm postgres: %v", err)
	}
	dao := NewAuditLogDAO(gormDB)
	ctx := tenant.WithContext(context.Background(), 42)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta("SELECT pg_advisory_xact_lock($1, $2)")).
		WithArgs(auditChainAdvisoryLockNamespace, int32(42)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "audit_logs" WHERE tenant_id = $1 AND entry_hash <> '' ORDER BY id DESC,"audit_logs"."id" LIMIT $2`)).
		WithArgs(uint(42), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "entry_hash"}).AddRow(uint(10), uint(42), "prevheadhash"))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "audit_logs" WHERE tenant_id = $1 AND (entry_hash = '' OR entry_hash IS NULL) AND id > $2 ORDER BY id ASC LIMIT $3`)).
		WithArgs(uint(42), uint(10), 50).
		WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id"}))
	mock.ExpectCommit()

	res, err := dao.SealChainContext(ctx, 50)
	if err != nil {
		t.Fatalf("SealChainContext postgres: %v", err)
	}
	if res.SealedCount != 0 || res.HeadHash != "prevheadhash" {
		t.Fatalf("unexpected postgres seal result: %+v", res)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sqlmock expectations: %v", err)
	}
}
