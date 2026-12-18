package store

import (
	"errors"
	"strings"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
	"gorm.io/gorm/clause"
)

// UpsertPushDevice binds or refreshes a mobile push device token for a visitor or agent.
func (s *Store) UpsertPushDevice(d *model.PushDevice) error {
	if d == nil {
		return errors.New("nil push device")
	}
	d.ActorType = strings.ToLower(strings.TrimSpace(d.ActorType))
	d.Platform = strings.ToLower(strings.TrimSpace(d.Platform))
	d.DeviceToken = strings.TrimSpace(d.DeviceToken)
	if d.ActorType != "visitor" && d.ActorType != "agent" {
		return errors.New("actor_type must be visitor|agent")
	}
	if d.ActorID == 0 || d.DeviceToken == "" {
		return errors.New("actor_id and device_token are required")
	}
	switch d.Platform {
	case "apns", "fcm", "harmony", "webhook":
	default:
		return errors.New("platform must be apns|fcm|harmony|webhook")
	}
	now := time.Now()
	d.Enabled = true
	d.LastActiveAt = now
	if d.TenantID == 0 {
		d.TenantID = 1
	}
	return s.db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "device_token"}},
		DoUpdates: clause.Assignments(map[string]any{
			"tenant_id":      d.TenantID,
			"actor_type":     d.ActorType,
			"actor_id":       d.ActorID,
			"platform":       d.Platform,
			"bundle_id":      d.BundleID,
			"enabled":        true,
			"last_active_at": now,
			"updated_at":     now,
		}),
	}).Create(d).Error
}

// DeletePushDevice removes a device token owned by the given actor.
func (s *Store) DeletePushDevice(actorType string, actorID uint64, deviceToken string) error {
	deviceToken = strings.TrimSpace(deviceToken)
	if deviceToken == "" {
		return nil
	}
	return s.db.Where("actor_type = ? AND actor_id = ? AND device_token = ?", actorType, actorID, deviceToken).
		Delete(&model.PushDevice{}).Error
}

// ListPushDevices lists enabled device tokens for an actor (capped at 20 devices per actor).
func (s *Store) ListPushDevices(actorType string, actorID uint64) ([]model.PushDevice, error) {
	if actorID == 0 {
		return nil, nil
	}
	var out []model.PushDevice
	err := s.db.Where("actor_type = ? AND actor_id = ? AND enabled = ?", actorType, actorID, true).
		Order("last_active_at DESC").
		Limit(20).
		Find(&out).Error
	return out, err
}
