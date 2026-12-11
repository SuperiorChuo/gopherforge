package system

import (
	"context"
	"errors"
	"testing"

	model "github.com/go-admin-kit/services/shared/pkg/model"
	localmodel "github.com/go-admin-kit/services/system/internal/model"
	"github.com/go-admin-kit/services/system/internal/pkg/runtimeconfig"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openSettingSnapshotTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.SystemSetting{}, &localmodel.SystemSettingSnapshot{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestSettingSnapshotCreateRollbackAndDelete(t *testing.T) {
	db := openSettingSnapshotTestDB(t)
	svc := NewSettingServiceWithDB(db)
	invalidator := &stubRuntimeConfigInvalidator{}
	svc.runtimeInvalidator = invalidator
	ctx := context.Background()

	// Seed platform settings including a secret and a protected key.
	if err := db.Create(&model.SystemSetting{
		SettingKey: runtimeconfig.SecurityPolicySettingKey,
		ValueJSON:  map[string]any{"login_limit_max_failures": 5},
	}).Error; err != nil {
		t.Fatalf("seed security.policy: %v", err)
	}
	if err := db.Create(&model.SystemSetting{
		SettingKey: "ai.provider",
		ValueJSON:  map[string]any{"api_key": "sk-test-original", "chat_model": "gpt-4o"},
	}).Error; err != nil {
		t.Fatalf("seed ai.provider: %v", err)
	}
	if err := db.Create(&model.SystemSetting{
		SettingKey: "oidc.signing_key",
		ValueJSON:  map[string]any{"pem": "PRIVATE-KEY"},
	}).Error; err != nil {
		t.Fatalf("seed oidc.signing_key: %v", err)
	}

	snap, err := svc.CreateSettingSnapshotContext(ctx, CreateSettingSnapshotRequest{
		Name:   "Baseline v1",
		Remark: "before rollout",
	}, 1, "admin")
	if err != nil {
		t.Fatalf("CreateSettingSnapshotContext(): %v", err)
	}
	if snap.ItemCount != 2 {
		t.Fatalf("ItemCount = %d, want 2 (excluding protected oidc.signing_key)", snap.ItemCount)
	}
	if _, leaked := snap.SnapshotJSON["oidc.signing_key"]; leaked {
		t.Fatalf("protected key must not be included in snapshot")
	}
	if snap.SnapshotJSON["ai.provider"]["api_key"] != "********" {
		t.Fatalf("expected api_key to be masked in response, got %v", snap.SnapshotJSON["ai.provider"]["api_key"])
	}

	// Mutate live settings.
	if _, err := svc.UpsertSettingContext(ctx, UpsertSettingRequest{
		SettingKey: "ai.provider",
		ValueJSON:  map[string]any{"api_key": "sk-mutated", "chat_model": "broken-model"},
	}); err != nil {
		t.Fatalf("mutate ai.provider: %v", err)
	}

	// Roll back to snapshot.
	res, err := svc.RollbackSettingSnapshotContext(ctx, snap.ID)
	if err != nil {
		t.Fatalf("RollbackSettingSnapshotContext(): %v", err)
	}
	if res.RestoredCount != 2 {
		t.Fatalf("RestoredCount = %d, want 2", res.RestoredCount)
	}
	if invalidator.calls == 0 {
		t.Fatalf("expected security.policy runtime invalidator to be called on rollback")
	}

	// Verify raw secret and chat_model were restored losslessly in DB.
	var stored model.SystemSetting
	if err := db.Where("setting_key = ?", "ai.provider").First(&stored).Error; err != nil {
		t.Fatalf("reload ai.provider: %v", err)
	}
	if stored.ValueJSON["api_key"] != "sk-test-original" || stored.ValueJSON["chat_model"] != "gpt-4o" {
		t.Fatalf("ai.provider not restored accurately: %v", stored.ValueJSON)
	}

	// List & delete snapshot.
	list, err := svc.ListSettingSnapshotsContext(ctx, 20)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListSettingSnapshotsContext() = %d, err = %v", len(list), err)
	}
	if err := svc.DeleteSettingSnapshotContext(ctx, snap.ID); err != nil {
		t.Fatalf("DeleteSettingSnapshotContext(): %v", err)
	}
	if err := svc.DeleteSettingSnapshotContext(ctx, snap.ID); !errors.Is(err, ErrSettingSnapshotNotFound) {
		t.Fatalf("second delete err = %v, want ErrSettingSnapshotNotFound", err)
	}
}
