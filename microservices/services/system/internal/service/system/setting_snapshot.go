package system

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	model "github.com/go-admin-kit/services/shared/pkg/model"
	localmodel "github.com/go-admin-kit/services/system/internal/model"
	"gorm.io/gorm"
)

var (
	ErrSettingSnapshotNotFound    = errors.New("setting snapshot not found")
	ErrSettingSnapshotNameInvalid = errors.New("setting snapshot name is required")
	ErrSettingSnapshotUnavailable = errors.New("setting snapshot store is unavailable")
)

type CreateSettingSnapshotRequest struct {
	Name   string `json:"name" binding:"required,max=120"`
	Remark string `json:"remark" binding:"max=500"`
}

type SettingSnapshotRollbackResult struct {
	SnapshotID    uint     `json:"snapshot_id"`
	SnapshotName  string   `json:"snapshot_name"`
	RestoredCount int      `json:"restored_count"`
	RestoredKeys  []string `json:"restored_keys"`
}

func maskSnapshotPayload(raw map[string]map[string]any) map[string]map[string]any {
	if len(raw) == 0 {
		return map[string]map[string]any{}
	}
	out := make(map[string]map[string]any, len(raw))
	for k, v := range raw {
		if isProtectedSettingKey(k) {
			out[k] = maskedSettingValue
			continue
		}
		out[k] = maskSettingValue(v)
	}
	return out
}

func (s *SettingService) ListSettingSnapshotsContext(ctx context.Context, limit int) ([]localmodel.SystemSettingSnapshot, error) {
	if s.snapshotDAO == nil {
		return nil, ErrSettingSnapshotUnavailable
	}
	rows, err := s.snapshotDAO.ListContext(ctx, limit)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].SnapshotJSON = maskSnapshotPayload(rows[i].SnapshotJSON)
	}
	return rows, nil
}

func (s *SettingService) CreateSettingSnapshotContext(
	ctx context.Context,
	req CreateSettingSnapshotRequest,
	actorID uint,
	actorName string,
) (*localmodel.SystemSettingSnapshot, error) {
	if s.snapshotDAO == nil {
		return nil, ErrSettingSnapshotUnavailable
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 120 {
		return nil, ErrSettingSnapshotNameInvalid
	}
	remark := strings.TrimSpace(req.Remark)
	if len(remark) > 500 {
		remark = remark[:500]
	}

	settings, err := s.settingDAO.ListContext(ctx, "")
	if err != nil {
		return nil, err
	}

	payload := make(map[string]map[string]any, len(settings))
	for _, item := range settings {
		if isProtectedSettingKey(item.SettingKey) {
			continue
		}
		if item.ValueJSON == nil {
			payload[item.SettingKey] = map[string]any{}
		} else {
			payload[item.SettingKey] = item.ValueJSON
		}
	}

	row := &localmodel.SystemSettingSnapshot{
		Scope:         "platform",
		Name:          name,
		Remark:        remark,
		SnapshotJSON:  payload,
		ItemCount:     len(payload),
		CreatedBy:     actorID,
		CreatedByName: strings.TrimSpace(actorName),
		CreatedAt:     time.Now(),
	}
	if err := s.snapshotDAO.CreateContext(ctx, row); err != nil {
		return nil, err
	}
	masked := *row
	masked.SnapshotJSON = maskSnapshotPayload(row.SnapshotJSON)
	return &masked, nil
}

func (s *SettingService) RollbackSettingSnapshotContext(ctx context.Context, id uint) (*SettingSnapshotRollbackResult, error) {
	if s.snapshotDAO == nil {
		return nil, ErrSettingSnapshotUnavailable
	}
	snapshot, err := s.snapshotDAO.GetByIDContext(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSettingSnapshotNotFound
		}
		return nil, err
	}

	keys := make([]string, 0, len(snapshot.SnapshotJSON))
	for k := range snapshot.SnapshotJSON {
		if !isValidSystemSettingKey(k) || isProtectedSettingKey(k) {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	items := make([]model.SystemSetting, 0, len(keys))
	now := time.Now()
	for _, k := range keys {
		val := snapshot.SnapshotJSON[k]
		if val == nil {
			val = map[string]any{}
		}
		items = append(items, model.SystemSetting{
			SettingKey: k,
			ValueJSON:  val,
			UpdatedAt:  now,
		})
	}
	if len(items) > 0 {
		if err := s.settingDAO.BatchUpsertContext(ctx, items); err != nil {
			return nil, err
		}
		for _, k := range keys {
			s.refreshRuntimeConfigIfNeeded(ctx, k)
		}
	}

	return &SettingSnapshotRollbackResult{
		SnapshotID:    snapshot.ID,
		SnapshotName:  snapshot.Name,
		RestoredCount: len(keys),
		RestoredKeys:  keys,
	}, nil
}

func (s *SettingService) DeleteSettingSnapshotContext(ctx context.Context, id uint) error {
	if s.snapshotDAO == nil {
		return ErrSettingSnapshotUnavailable
	}
	if err := s.snapshotDAO.DeleteContext(ctx, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrSettingSnapshotNotFound
		}
		return err
	}
	return nil
}
