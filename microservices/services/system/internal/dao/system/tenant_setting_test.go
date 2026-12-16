package system

import (
	"context"
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func TestTenantSettingDAOFailsClosedOnZeroAndConflict(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.TenantSetting{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	dao := NewTenantSettingDAO(db)
	ctx := context.Background()

	if err := dao.UpsertContext(ctx, &model.TenantSetting{TenantID: 1, SettingKey: "theme", ValueJSON: map[string]any{"mode": "dark"}}); err != nil {
		t.Fatalf("upsert t1: %v", err)
	}
	if err := dao.UpsertContext(ctx, &model.TenantSetting{TenantID: 2, SettingKey: "theme", ValueJSON: map[string]any{"mode": "light"}}); err != nil {
		t.Fatalf("upsert t2: %v", err)
	}

	if _, err := dao.GetByKeyContext(ctx, 0, "theme"); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("GetByKeyContext(0) err = %v, want ErrTenantRequired", err)
	}
	if err := dao.UpsertContext(ctx, &model.TenantSetting{TenantID: 0, SettingKey: "theme", ValueJSON: map[string]any{}}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("UpsertContext(0) err = %v, want ErrTenantRequired", err)
	}
	if err := dao.DeleteContext(ctx, 0, "theme"); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("DeleteContext(0) err = %v, want ErrTenantRequired", err)
	}
	if _, err := dao.ListContext(ctx, 0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListContext(0) err = %v, want ErrTenantRequired", err)
	}

	t2Ctx := tenant.WithContext(ctx, 2)
	if _, err := dao.ListContext(t2Ctx, 1); !errors.Is(err, dbscope.ErrTenantConflict) {
		t.Fatalf("ListContext(t2Ctx, 1) err = %v, want ErrTenantConflict", err)
	}

	t2List, err := dao.ListContext(t2Ctx, 2)
	if err != nil || len(t2List) != 1 || t2List[0].TenantID != 2 {
		t.Fatalf("ListContext(t2Ctx, 2) = (%+v, %v), want 1 tenant-2 setting", t2List, err)
	}
}
