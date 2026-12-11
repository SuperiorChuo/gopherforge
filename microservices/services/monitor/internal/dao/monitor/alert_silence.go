package monitor

import (
	"context"
	"strings"
	"time"

	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"gorm.io/gorm"
)

func (d *AlertDAO) AckAlertEventContext(
	ctx context.Context,
	id uint64,
	scope string,
	ackStatus string,
	actorID uint64,
	actorName string,
	ackNote string,
) (*localmodel.MonitorAlertEvent, error) {
	var event localmodel.MonitorAlertEvent
	if err := alertScope(d.dbWithContext(ctx).Model(&localmodel.MonitorAlertEvent{}), scope).
		Where("id = ?", id).First(&event).Error; err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	updates := map[string]any{
		"ack_status":  ackStatus,
		"ack_by":      actorID,
		"ack_by_name": strings.TrimSpace(actorName),
		"ack_note":    strings.TrimSpace(ackNote),
	}
	if ackStatus == "unacked" {
		updates["ack_at"] = nil
	} else {
		updates["ack_at"] = now
	}
	if err := d.dbWithContext(ctx).Model(&localmodel.MonitorAlertEvent{}).
		Where("id = ?", event.ID).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := d.dbWithContext(ctx).First(&event, event.ID).Error; err != nil {
		return nil, err
	}
	return &event, nil
}

func (d *AlertDAO) SilenceRuleContext(ctx context.Context, id uint, until *time.Time) (*localmodel.MonitorAlertRule, error) {
	return d.UpdateRuleContext(ctx, id, func(rule *localmodel.MonitorAlertRule) error {
		rule.SilenceUntil = until
		return nil
	})
}

func (d *AlertDAO) ListSilencesContext(ctx context.Context) ([]localmodel.MonitorAlertSilence, error) {
	var list []localmodel.MonitorAlertSilence
	err := d.dbWithContext(ctx).
		Order("id DESC").
		Limit(200).
		Find(&list).Error
	return list, err
}

func (d *AlertDAO) CreateSilenceContext(ctx context.Context, silence *localmodel.MonitorAlertSilence) error {
	enabled := silence.Enabled
	return d.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(silence).Error; err != nil {
			return err
		}
		silence.Enabled = enabled
		return tx.Model(silence).Update("enabled", enabled).Error
	})
}

func (d *AlertDAO) UpdateSilenceContext(ctx context.Context, id uint, updates map[string]any) (*localmodel.MonitorAlertSilence, error) {
	updates["updated_at"] = time.Now().UTC()
	res := d.dbWithContext(ctx).Model(&localmodel.MonitorAlertSilence{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var updated localmodel.MonitorAlertSilence
	if err := d.dbWithContext(ctx).First(&updated, id).Error; err != nil {
		return nil, err
	}
	return &updated, nil
}

func (d *AlertDAO) DeleteSilenceContext(ctx context.Context, id uint) error {
	res := d.dbWithContext(ctx).Delete(&localmodel.MonitorAlertSilence{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (d *AlertDAO) FindMatchingSilenceContext(ctx context.Context, at time.Time, metric, target, severity string) (*localmodel.MonitorAlertSilence, error) {
	var list []localmodel.MonitorAlertSilence
	err := d.dbWithContext(ctx).
		Where("enabled = ? AND starts_at <= ? AND ends_at >= ?", true, at, at).
		Order("id DESC").
		Limit(200).
		Find(&list).Error
	if err != nil {
		return nil, err
	}
	metric = strings.TrimSpace(metric)
	target = strings.TrimSpace(target)
	severity = strings.ToLower(strings.TrimSpace(severity))
	for i := range list {
		s := &list[i]
		if !silencePatternMatches(s.MetricPattern, metric) {
			continue
		}
		if !silencePatternMatches(s.TargetPattern, target) {
			continue
		}
		if sev := strings.ToLower(strings.TrimSpace(s.Severity)); sev != "" && sev != severity {
			continue
		}
		return s, nil
	}
	return nil, nil
}

func silencePatternMatches(pattern, value string) bool {
	p := strings.TrimSpace(pattern)
	if p == "" || p == "*" {
		return true
	}
	if strings.HasSuffix(p, "*") {
		return strings.HasPrefix(value, strings.TrimSuffix(p, "*"))
	}
	return value == p || strings.HasPrefix(value, p+".")
}
