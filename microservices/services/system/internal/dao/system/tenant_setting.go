package system

import (
	"context"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TenantSettingDAO reads and writes tenant_settings (per-tenant setting overrides).
// Every operation binds an explicit positive tenant scope and fails closed on tenant 0.
type TenantSettingDAO struct {
	db *gorm.DB
}

func NewTenantSettingDAO(db *gorm.DB) *TenantSettingDAO {
	return &TenantSettingDAO{db: db}
}

func (d *TenantSettingDAO) GetByKeyContext(ctx context.Context, tenantID uint, key string) (*model.TenantSetting, error) {
	var setting model.TenantSetting
	result := dbscope.Tenant(d.db.WithContext(ctx), uint64(tenantID)).
		Where("tenant_id = ? AND setting_key = ?", tenantID, key).
		First(&setting)
	return &setting, result.Error
}

func (d *TenantSettingDAO) UpsertContext(ctx context.Context, setting *model.TenantSetting) error {
	if setting == nil || setting.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	if setting.UpdatedAt.IsZero() {
		setting.UpdatedAt = time.Now()
	}
	return dbscope.Tenant(d.db.WithContext(ctx), uint64(setting.TenantID)).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value_json", "updated_at"}),
		}).
		Create(setting).Error
}

func (d *TenantSettingDAO) DeleteContext(ctx context.Context, tenantID uint, key string) error {
	result := dbscope.Tenant(d.db.WithContext(ctx), uint64(tenantID)).
		Where("tenant_id = ? AND setting_key = ?", tenantID, key).
		Delete(&model.TenantSetting{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (d *TenantSettingDAO) ListContext(ctx context.Context, tenantID uint) ([]model.TenantSetting, error) {
	var settings []model.TenantSetting
	err := dbscope.Tenant(d.db.WithContext(ctx), uint64(tenantID)).
		Where("tenant_id = ?", tenantID).
		Order("setting_key ASC").
		Find(&settings).Error
	return settings, err
}
