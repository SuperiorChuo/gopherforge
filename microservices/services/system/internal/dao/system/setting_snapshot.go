package system

import (
	"context"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	localmodel "github.com/go-admin-kit/services/system/internal/model"
	"gorm.io/gorm"
)

const (
	defaultSettingSnapshotLimit = 50
	maxSettingSnapshotLimit     = 200
)

// SettingSnapshotDAO manages platform configuration version snapshots.
type SettingSnapshotDAO struct {
	db *gorm.DB
}

func NewSettingSnapshotDAO(db *gorm.DB) *SettingSnapshotDAO {
	return &SettingSnapshotDAO{db: db}
}

func (d *SettingSnapshotDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return dbscope.System(d.db.WithContext(ctx))
}

func (d *SettingSnapshotDAO) ListContext(ctx context.Context, limit int) ([]localmodel.SystemSettingSnapshot, error) {
	if limit <= 0 {
		limit = defaultSettingSnapshotLimit
	}
	if limit > maxSettingSnapshotLimit {
		limit = maxSettingSnapshotLimit
	}
	var rows []localmodel.SystemSettingSnapshot
	err := d.dbWithContext(ctx).
		Model(&localmodel.SystemSettingSnapshot{}).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Find(&rows).Error
	return rows, err
}

func (d *SettingSnapshotDAO) GetByIDContext(ctx context.Context, id uint) (*localmodel.SystemSettingSnapshot, error) {
	var row localmodel.SystemSettingSnapshot
	err := d.dbWithContext(ctx).Where("id = ?", id).First(&row).Error
	return &row, err
}

func (d *SettingSnapshotDAO) CreateContext(ctx context.Context, row *localmodel.SystemSettingSnapshot) error {
	if row.CreatedAt.IsZero() {
		row.CreatedAt = time.Now()
	}
	return d.dbWithContext(ctx).Create(row).Error
}

func (d *SettingSnapshotDAO) DeleteContext(ctx context.Context, id uint) error {
	result := d.dbWithContext(ctx).Delete(&localmodel.SystemSettingSnapshot{}, id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
