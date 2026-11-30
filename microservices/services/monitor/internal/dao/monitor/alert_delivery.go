package monitor

import (
	"context"
	"errors"
	"time"

	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const MaxAlertNotifyAttempts = 5
const AlertNotifyLease = time.Minute

var ErrAlertDeliveryConflict = errors.New("alert delivery is busy, completed, or lease ownership was lost")

func (d *AlertDAO) GetEventContext(ctx context.Context, id uint64, scope string) (*localmodel.MonitorAlertEvent, error) {
	var event localmodel.MonitorAlertEvent
	err := alertScope(d.dbWithContext(ctx), scope).First(&event, id).Error
	return &event, err
}

// Historical events have no next_notify_at and are never replayed on upgrade.
func (d *AlertDAO) DueEventIDsContext(ctx context.Context, now time.Time) ([]uint64, error) {
	var ids []uint64
	err := d.dbWithContext(ctx).Model(&localmodel.MonitorAlertEvent{}).
		Where("notify_status IN ? AND next_notify_at <= ?", []string{"pending", "failed"}, now).
		Where("notify_lease_until IS NULL OR notify_lease_until <= ?", now).
		Where("NOT EXISTS (SELECT 1 FROM monitor_alert_rules r WHERE r.id = monitor_alert_events.rule_id AND r.silence_until > ?)", now).
		Where(`NOT EXISTS (SELECT 1 FROM monitor_alert_events earlier
			WHERE earlier.rule_id = monitor_alert_events.rule_id AND earlier.id < monitor_alert_events.id
			AND earlier.notify_status IN ('pending', 'failed') AND earlier.next_notify_at IS NOT NULL)`).
		Order("id ASC").Limit(100).Pluck("id", &ids).Error
	return ids, err
}

func (d *AlertDAO) ClaimEventContext(ctx context.Context, id uint64, now time.Time) (*localmodel.MonitorAlertEvent, error) {
	var event localmodel.MonitorAlertEvent
	exhausted := false
	err := d.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("notify_status IN ? AND next_notify_at <= ?", []string{"pending", "failed"}, now).
			Where("notify_lease_until IS NULL OR notify_lease_until <= ?", now).
			Where("NOT EXISTS (SELECT 1 FROM monitor_alert_rules r WHERE r.id = monitor_alert_events.rule_id AND r.silence_until > ?)", now).First(&event, id).Error; err != nil {
			return err
		}
		// A crash during the last attempt must become terminal after lease expiry.
		if event.NotifyAttempts >= MaxAlertNotifyAttempts {
			exhausted = true
			return tx.Model(&event).Updates(map[string]any{"notify_status": "failed", "notify_error": "delivery lease expired after final attempt; receipt is uncertain", "next_notify_at": nil, "notify_lease_token": "", "notify_lease_until": nil}).Error
		}
		if event.RuleID != nil {
			var earlier int64
			if err := tx.Model(&localmodel.MonitorAlertEvent{}).
				Where("rule_id = ? AND id < ? AND notify_status IN ? AND next_notify_at IS NOT NULL", *event.RuleID, event.ID, []string{"pending", "failed"}).Count(&earlier).Error; err != nil {
				return err
			}
			if earlier != 0 {
				return ErrAlertDeliveryConflict
			}
		}
		event.NotifyLeaseToken = uuid.NewString()
		until := now.Add(AlertNotifyLease)
		event.NotifyLeaseUntil = &until
		event.NotifyAttempts++
		return tx.Model(&event).Updates(map[string]any{"notify_lease_token": event.NotifyLeaseToken, "notify_lease_until": until, "notify_attempts": event.NotifyAttempts}).Error
	})
	if err != nil {
		return nil, err
	}
	if exhausted {
		return nil, ErrAlertDeliveryConflict
	}
	return &event, nil
}

// Completion uses the claim token and an unexpired lease; a late worker cannot
// replace the receipt of a newer claimant. Network delivery remains at least once.
func (d *AlertDAO) FinishEventContext(ctx context.Context, event *localmodel.MonitorAlertEvent, now time.Time) error {
	result := d.dbWithContext(ctx).Model(&localmodel.MonitorAlertEvent{}).
		Where("id = ? AND notify_lease_token = ? AND notify_lease_until > ?", event.ID, event.NotifyLeaseToken, now).
		Updates(map[string]any{"notify_status": event.NotifyStatus, "notify_error": event.NotifyError,
			"delivered_channels": event.DeliveredChannels, "notified_at": event.NotifiedAt,
			"next_notify_at": event.NextNotifyAt, "notify_lease_token": "", "notify_lease_until": nil})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrAlertDeliveryConflict
	}
	return nil
}

func (d *AlertDAO) RetryEventContext(ctx context.Context, id uint64, scope string, now time.Time) (*localmodel.MonitorAlertEvent, error) {
	var event localmodel.MonitorAlertEvent
	err := d.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := alertScope(tx, scope).Clauses(clause.Locking{Strength: "UPDATE"}).First(&event, id).Error; err != nil {
			return err
		}
		if event.NotifyStatus != "failed" || (event.NotifyLeaseUntil != nil && event.NotifyLeaseUntil.After(now)) {
			return ErrAlertDeliveryConflict
		}
		event.NotifyStatus, event.NotifyError, event.NotifyAttempts = "pending", "", 0
		event.NextNotifyAt = &now
		event.NotifyLeaseToken, event.NotifyLeaseUntil = "", nil
		return tx.Save(&event).Error
	})
	if err != nil {
		return nil, err
	}
	return &event, nil
}
