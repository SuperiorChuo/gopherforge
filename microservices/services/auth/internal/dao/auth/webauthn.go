package auth

import (
	"context"
	"time"

	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

// WebAuthnDAO persists user Passkey / WebAuthn credentials.
type WebAuthnDAO struct {
	db *gorm.DB
}

func NewWebAuthnDAO(db *gorm.DB) WebAuthnDAO {
	return WebAuthnDAO{db: db}
}

func (d WebAuthnDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return dbscope.System(d.db.WithContext(ctx))
}

func (d WebAuthnDAO) CreateContext(ctx context.Context, cred *localmodel.UserWebAuthnCredential) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if !tenant.ScopeDisabled(ctx) && cred != nil && cred.TenantID > 0 {
		return d.db.WithContext(tenant.WithContext(ctx, cred.TenantID)).Create(cred).Error
	}
	return d.dbWithContext(ctx).Create(cred).Error
}

// ListByUserContext lists up to 50 Passkeys belonging to userID.
func (d WebAuthnDAO) ListByUserContext(ctx context.Context, userID uint) ([]localmodel.UserWebAuthnCredential, error) {
	var list []localmodel.UserWebAuthnCredential
	err := d.dbWithContext(ctx).
		Where("user_id = ?", userID).
		Order("created_at DESC, id DESC").
		Limit(50).
		Find(&list).Error
	return list, err
}

func (d WebAuthnDAO) CountByUserContext(ctx context.Context, userID uint) (int64, error) {
	var total int64
	err := d.dbWithContext(ctx).
		Model(&localmodel.UserWebAuthnCredential{}).
		Where("user_id = ?", userID).
		Count(&total).Error
	return total, err
}

func (d WebAuthnDAO) GetByIDAndUserContext(ctx context.Context, id, userID uint) (*localmodel.UserWebAuthnCredential, error) {
	var rec localmodel.UserWebAuthnCredential
	err := d.dbWithContext(ctx).
		Where("id = ? AND user_id = ?", id, userID).
		First(&rec).Error
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (d WebAuthnDAO) GetByCredentialIDContext(ctx context.Context, credID string) (*localmodel.UserWebAuthnCredential, error) {
	var rec localmodel.UserWebAuthnCredential
	err := d.dbWithContext(ctx).
		Where("credential_id = ?", credID).
		First(&rec).Error
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (d WebAuthnDAO) RenameContext(ctx context.Context, id, userID uint, name string) (int64, error) {
	res := d.dbWithContext(ctx).
		Model(&localmodel.UserWebAuthnCredential{}).
		Where("id = ? AND user_id = ?", id, userID).
		Updates(map[string]any{
			"name":       name,
			"updated_at": time.Now(),
		})
	return res.RowsAffected, res.Error
}

func (d WebAuthnDAO) DeleteContext(ctx context.Context, id, userID uint) (int64, error) {
	res := d.dbWithContext(ctx).
		Where("id = ? AND user_id = ?", id, userID).
		Delete(&localmodel.UserWebAuthnCredential{})
	return res.RowsAffected, res.Error
}

func (d WebAuthnDAO) UpdateUsageContext(ctx context.Context, id uint, signCount uint32, backupState bool, usedAt time.Time) error {
	return d.dbWithContext(ctx).
		Model(&localmodel.UserWebAuthnCredential{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"sign_count":   signCount,
			"backup_state": backupState,
			"last_used_at": usedAt,
			"updated_at":   usedAt,
		}).Error
}

func (d WebAuthnDAO) MarkCloneWarningContext(ctx context.Context, id uint) error {
	return d.dbWithContext(ctx).
		Model(&localmodel.UserWebAuthnCredential{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"clone_warning": true,
			"updated_at":    time.Now(),
		}).Error
}
