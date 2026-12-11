package localmodel

import "time"

// SystemSettingSnapshot stores an immutable point-in-time copy of platform settings
// so administrators can audit configuration versions and roll back safely.
type SystemSettingSnapshot struct {
	ID            uint                      `gorm:"primaryKey" json:"id"`
	Scope         string                    `gorm:"size:16;not null;default:platform" json:"scope"`
	Name          string                    `gorm:"size:120;not null" json:"name"`
	Remark        string                    `gorm:"size:500;not null;default:''" json:"remark"`
	SnapshotJSON  map[string]map[string]any `gorm:"column:snapshot_json;type:jsonb;serializer:json" json:"snapshot_json"`
	ItemCount     int                       `gorm:"not null;default:0" json:"item_count"`
	CreatedBy     uint                      `gorm:"not null;default:0" json:"created_by"`
	CreatedByName string                    `gorm:"size:64;not null;default:''" json:"created_by_name"`
	CreatedAt     time.Time                 `gorm:"index" json:"created_at"`
}

func (SystemSettingSnapshot) TableName() string {
	return "system_setting_snapshots"
}
