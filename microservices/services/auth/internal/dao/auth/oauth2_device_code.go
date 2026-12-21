package auth

import (
	"context"
	"time"

	localmodel "github.com/go-admin-kit/services/auth/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
)

// OAuth2DeviceCodeDAO persists RFC 8628 device authorization records.
type OAuth2DeviceCodeDAO struct {
	db *gorm.DB
}

func NewOAuth2DeviceCodeDAO(db *gorm.DB) OAuth2DeviceCodeDAO {
	return OAuth2DeviceCodeDAO{db: db}
}

func (d OAuth2DeviceCodeDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return dbscope.System(d.db.WithContext(ctx))
}

func (d OAuth2DeviceCodeDAO) CreateContext(ctx context.Context, rec *localmodel.OAuth2DeviceCode) error {
	return d.dbWithContext(ctx).Create(rec).Error
}

func (d OAuth2DeviceCodeDAO) GetByDeviceCodeHashContext(ctx context.Context, hash string) (*localmodel.OAuth2DeviceCode, error) {
	var rec localmodel.OAuth2DeviceCode
	err := d.dbWithContext(ctx).Where("device_code_hash = ?", hash).First(&rec).Error
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (d OAuth2DeviceCodeDAO) GetByUserCodeContext(ctx context.Context, userCode string) (*localmodel.OAuth2DeviceCode, error) {
	var rec localmodel.OAuth2DeviceCode
	err := d.dbWithContext(ctx).Where("user_code = ?", userCode).First(&rec).Error
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// UpdateDecisionContext atomically transitions a pending, unexpired device code
// to approved or denied by an authenticated resource owner.
func (d OAuth2DeviceCodeDAO) UpdateDecisionContext(ctx context.Context, id uint, status string, userID uint, now time.Time) (int64, error) {
	res := d.dbWithContext(ctx).
		Model(&localmodel.OAuth2DeviceCode{}).
		Where("id = ? AND status = ? AND expires_at > ?", id, localmodel.DeviceCodeStatusPending, now).
		Updates(map[string]any{
			"status":     status,
			"user_id":    userID,
			"updated_at": now,
		})
	return res.RowsAffected, res.Error
}

// UpdatePollStateContext records the latest poll timestamp and optional bumped interval.
func (d OAuth2DeviceCodeDAO) UpdatePollStateContext(ctx context.Context, id uint, polledAt time.Time, intervalSeconds int) error {
	return d.dbWithContext(ctx).
		Model(&localmodel.OAuth2DeviceCode{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"last_polled_at":   polledAt,
			"interval_seconds": intervalSeconds,
			"updated_at":       polledAt,
		}).Error
}

// ConsumeApprovedContext atomically claims an approved, unexpired device code so
// concurrent token polls cannot mint duplicate token pairs.
func (d OAuth2DeviceCodeDAO) ConsumeApprovedContext(ctx context.Context, id uint, now time.Time) (int64, error) {
	res := d.dbWithContext(ctx).
		Model(&localmodel.OAuth2DeviceCode{}).
		Where("id = ? AND status = ? AND expires_at > ?", id, localmodel.DeviceCodeStatusApproved, now).
		Updates(map[string]any{
			"status":     localmodel.DeviceCodeStatusConsumed,
			"updated_at": now,
		})
	return res.RowsAffected, res.Error
}
