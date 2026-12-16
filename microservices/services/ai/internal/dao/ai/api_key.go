package ai

import (
	"context"
	"time"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

// APIKeyDAO manages persistence for tenant-scoped AI Gateway API keys.
type APIKeyDAO struct {
	db *gorm.DB
}

func NewAPIKeyDAO(db *gorm.DB) *APIKeyDAO {
	return &APIKeyDAO{db: db}
}

func (d *APIKeyDAO) Create(ctx context.Context, key *localmodel.AIApiKey) error {
	if key == nil {
		return dbscope.ErrTenantRequired
	}
	if key.TenantID == 0 {
		key.TenantID = tenant.FromContext(ctx)
	}
	if key.TenantID == 0 {
		return dbscope.ErrTenantRequired
	}
	return dbscope.Tenant(d.db.WithContext(ctx), uint64(key.TenantID)).Create(key).Error
}

func (d *APIKeyDAO) ListByTenant(ctx context.Context, tenantID uint) ([]localmodel.AIApiKey, error) {
	if tenantID == 0 {
		tenantID = tenant.FromContext(ctx)
	}
	var list []localmodel.AIApiKey
	err := dbscope.Tenant(d.db.WithContext(ctx), uint64(tenantID)).
		Where("tenant_id = ?", tenantID).
		Order("id DESC").
		Limit(200).
		Find(&list).Error
	return list, err
}

func (d *APIKeyDAO) GetByID(ctx context.Context, tenantID uint, id uint64) (*localmodel.AIApiKey, error) {
	if tenantID == 0 {
		tenantID = tenant.FromContext(ctx)
	}
	var key localmodel.AIApiKey
	err := dbscope.Tenant(d.db.WithContext(ctx), uint64(tenantID)).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		First(&key).Error
	if err != nil {
		return nil, err
	}
	return &key, nil
}

// GetByHash looks up a key globally by its SHA-256 digest (used during Gateway
// authentication before tenant context is known).
func (d *APIKeyDAO) GetByHash(ctx context.Context, hash string) (*localmodel.AIApiKey, error) {
	var key localmodel.AIApiKey
	err := dbscope.System(d.db.WithContext(ctx)).
		Where("key_hash = ?", hash).
		First(&key).Error
	if err != nil {
		return nil, err
	}
	return &key, nil
}

func (d *APIKeyDAO) Revoke(ctx context.Context, tenantID uint, id uint64, now time.Time) error {
	if tenantID == 0 {
		tenantID = tenant.FromContext(ctx)
	}
	res := dbscope.Tenant(d.db.WithContext(ctx), uint64(tenantID)).Model(&localmodel.AIApiKey{}).
		Where("tenant_id = ? AND id = ? AND revoked_at IS NULL", tenantID, id).
		Updates(map[string]any{"revoked_at": now, "updated_at": now})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (d *APIKeyDAO) Delete(ctx context.Context, tenantID uint, id uint64) error {
	if tenantID == 0 {
		tenantID = tenant.FromContext(ctx)
	}
	res := dbscope.Tenant(d.db.WithContext(ctx), uint64(tenantID)).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Delete(&localmodel.AIApiKey{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// RecordSpend updates last_used_at and accumulates monthly cost, resetting
// spent_this_month automatically when the calendar month rolls over.
func (d *APIKeyDAO) RecordSpend(ctx context.Context, id uint64, cost float64, now time.Time) error {
	month := now.UTC().Format("2006-01")
	return dbscope.System(d.db.WithContext(ctx)).Exec(`
		UPDATE ai_api_keys
		SET last_used_at = ?,
			spent_this_month = CASE WHEN spent_month = ? THEN spent_this_month + ? ELSE ? END,
			spent_month = ?,
			updated_at = ?
		WHERE id = ?
	`, now, month, cost, cost, month, now, id).Error
}
