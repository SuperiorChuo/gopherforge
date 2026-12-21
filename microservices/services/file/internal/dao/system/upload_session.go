package system

import (
	"context"
	"time"

	localmodel "github.com/go-admin-kit/services/file/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

// UploadSessionDAO persists chunked-upload sessions.
type UploadSessionDAO struct {
	db *gorm.DB
}

func NewUploadSessionDAO(db *gorm.DB) *UploadSessionDAO {
	return &UploadSessionDAO{db: db}
}

func (d *UploadSessionDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	if dbscope.IsCrossTenant(ctx) {
		return dbscope.Worker(d.db.WithContext(ctx))
	}
	return dbscope.Tenant(d.db.WithContext(ctx), uint64(tenant.FromContextOrDefault(ctx)))
}

func (d *UploadSessionDAO) CreateContext(ctx context.Context, s *localmodel.UploadSession) error {
	if s != nil {
		s.TenantID = tenant.EnsureID(ctx, s.TenantID)
		if ctx == nil {
			ctx = context.Background()
		}
		if !dbscope.IsCrossTenant(ctx) {
			return d.db.WithContext(tenant.WithContext(ctx, s.TenantID)).Create(s).Error
		}
	}
	return d.dbWithContext(ctx).Create(s).Error
}

func (d *UploadSessionDAO) GetByIDContext(ctx context.Context, id uint) (*localmodel.UploadSession, error) {
	var s localmodel.UploadSession
	err := d.dbWithContext(ctx).Where("id = ?", id).First(&s).Error
	return &s, err
}

// GetPendingByHashContext returns an unfinished session for the same hash,
// tenant, and user to support resumable uploads. Returns gorm.ErrRecordNotFound if absent.
func (d *UploadSessionDAO) GetPendingByHashContext(ctx context.Context, hash string, tenantID, userID uint) (*localmodel.UploadSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var s localmodel.UploadSession
	err := dbscope.Tenant(d.db.WithContext(ctx), uint64(tenantID)).
		Where("hash = ? AND tenant_id = ? AND user_id = ? AND status = ?", hash, tenantID, userID, "pending").
		Order("id DESC").First(&s).Error
	return &s, err
}

// UpdateFileNameContext rewrites the session's file name (resume with a
// renamed local file keeps the latest name instead of the stale original).
func (d *UploadSessionDAO) UpdateFileNameContext(ctx context.Context, id uint, fileName string) error {
	return d.dbWithContext(ctx).Model(&localmodel.UploadSession{}).
		Where("id = ?", id).
		Update("file_name", fileName).Error
}

// MarkChunkReceivedContext atomically records one received chunk: appends the
// part number to the bitmap and bumps the count. Returns gorm.ErrRecordNotFound
// for missing/aborted sessions.
func (d *UploadSessionDAO) MarkChunkReceivedContext(ctx context.Context, id uint, bitmap string, count int) error {
	result := d.dbWithContext(ctx).
		Model(&localmodel.UploadSession{}).
		Where("id = ? AND status = ?", id, "pending").
		Updates(map[string]any{
			"received_bitmap": bitmap,
			"received_count":  count,
			"updated_at":      time.Now(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (d *UploadSessionDAO) DeleteContext(ctx context.Context, id uint) error {
	return d.dbWithContext(ctx).Delete(&localmodel.UploadSession{}, id).Error
}

// PruneExpiredContext deletes sessions expired before the cutoff (lazy
// cleanup on init). Returns rows removed.
func (d *UploadSessionDAO) PruneExpiredContext(ctx context.Context, before time.Time) (int64, error) {
	if d == nil || d.db == nil {
		return 0, nil
	}
	result := dbscope.Worker(d.dbWithContext(ctx)).
		Where("expires_at < ?", before).
		Delete(&localmodel.UploadSession{})
	return result.RowsAffected, result.Error
}

// ListByTenantContext lists up to limit chunked upload sessions for a tenant.
func (d *UploadSessionDAO) ListByTenantContext(ctx context.Context, tenantID uint, limit int) ([]localmodel.UploadSession, error) {
	if d == nil || d.db == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var rows []localmodel.UploadSession
	err := dbscope.Tenant(d.dbWithContext(ctx), uint64(tenantID)).
		Model(&localmodel.UploadSession{}).
		Where("tenant_id = ?", tenantID).
		Order("id DESC").
		Limit(limit).
		Find(&rows).Error
	return rows, err
}

// CountPendingByTenantContext returns the number of active pending sessions for a tenant.
func (d *UploadSessionDAO) CountPendingByTenantContext(ctx context.Context, tenantID uint) (int64, error) {
	if d == nil || d.db == nil {
		return 0, nil
	}
	var count int64
	err := dbscope.Tenant(d.dbWithContext(ctx), uint64(tenantID)).
		Model(&localmodel.UploadSession{}).
		Where("status = ? AND tenant_id = ?", "pending", tenantID).
		Count(&count).Error
	return count, err
}

// ListExpiredIDsContext returns IDs of sessions expired before cutoff (bounded by limit).
func (d *UploadSessionDAO) ListExpiredIDsContext(ctx context.Context, before time.Time, limit int) ([]uint, error) {
	if d == nil || d.db == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	var ids []uint
	err := dbscope.Worker(d.dbWithContext(ctx)).
		Model(&localmodel.UploadSession{}).
		Where("expires_at < ?", before).
		Order("id ASC").
		Limit(limit).
		Pluck("id", &ids).Error
	return ids, err
}

// ListAllActiveIDsContext returns IDs of all pending sessions across all tenants
// via a bounded cursor read so global orphan cleanup never deletes active uploads.
func (d *UploadSessionDAO) ListAllActiveIDsContext(ctx context.Context) ([]uint, error) {
	if d == nil || d.db == nil {
		return nil, nil
	}
	rows, err := fullread.All[localmodel.UploadSession](
		dbscope.Worker(d.dbWithContext(ctx)).
			Select("id").
			Where("status = ?", "pending"),
	)
	if err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids, nil
}

// ListActiveIDsByTenantContext returns IDs of all pending sessions for one tenant
// via a bounded cursor read for tenant-scoped disk usage reporting.
func (d *UploadSessionDAO) ListActiveIDsByTenantContext(ctx context.Context, tenantID uint) ([]uint, error) {
	if d == nil || d.db == nil {
		return nil, nil
	}
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	q := dbscope.Tenant(d.dbWithContext(ctx), uint64(tenantID)).
		Select("id").
		Where("status = ? AND tenant_id = ?", "pending", tenantID)
	rows, err := fullread.All[localmodel.UploadSession](q)
	if err != nil {
		return nil, err
	}
	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids, nil
}
