package gateway

import (
	"context"
	"time"

	monitordao "github.com/go-admin-kit/services/monitor/internal/dao/monitor"
	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
)

// ReplayMarker retains the observation and threshold the evaluator recorded.
type ReplayMarker struct {
	ID        uint64    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Value     float64   `json:"value"`
	Threshold float64   `json:"threshold"`
}

type AlertReplay struct {
	Metric   string        `json:"metric"`
	Target   string        `json:"target"`
	Firing   *ReplayMarker `json:"firing"`
	Resolved *ReplayMarker `json:"resolved"`
	Trends   *Trends       `json:"trends"`
}

func markerFromEvent(event *localmodel.MonitorAlertEvent) *ReplayMarker {
	return &ReplayMarker{ID: event.ID, CreatedAt: event.CreatedAt, Value: event.Value, Threshold: event.Threshold}
}

func (s *Service) AlertReplay(ctx context.Context, id uint64) (AlertReplay, error) {
	var replay AlertReplay
	if s == nil || s.db == nil {
		return replay, ErrUnavailable
	}
	event, err := monitordao.NewAlertDAO(s.db).GetEventContext(ctx, id, "gateway")
	if err != nil {
		return replay, err
	}
	if event.Metric != "gateway.service.error_percent" && event.Metric != "gateway.service.p99_ms" {
		return replay, ErrInvalid
	}
	if event.Status != "firing" && event.Status != "resolved" {
		return replay, ErrInvalid
	}
	replay.Metric, replay.Target = event.Metric, event.Target
	if event.Status == "firing" {
		replay.Firing = markerFromEvent(event)
	} else {
		replay.Resolved = markerFromEvent(event)
	}
	ruleID := event.RuleID
	if ruleID == nil {
		ruleID = event.DetachedRuleID
	}
	if ruleID != nil {
		// The evaluator inserts transitions under a per-rule row lock. Inspect
		// the immediate neighbor before testing its status or snapshot: an
		// intervening firing belongs to a new incident after a rule reset.
		query := dbscope.System(s.db.WithContext(ctx)).Where("metric LIKE 'gateway.%' AND COALESCE(rule_id, detached_rule_id) = ?", *ruleID)
		if event.Status == "firing" {
			query = query.Where("id > ?", event.ID).Order("id ASC")
		} else {
			query = query.Where("id < ?", event.ID).Order("id DESC")
		}
		var neighbor localmodel.MonitorAlertEvent
		if err := query.Limit(1).Find(&neighbor).Error; err != nil {
			return replay, err
		}
		if neighbor.Metric == event.Metric && neighbor.Target == event.Target && neighbor.Threshold == event.Threshold {
			switch {
			case event.Status == "firing" && neighbor.Status == "resolved" && !neighbor.CreatedAt.Before(event.CreatedAt):
				replay.Resolved = markerFromEvent(&neighbor)
			case event.Status == "resolved" && neighbor.Status == "firing" && !event.CreatedAt.Before(neighbor.CreatedAt):
				replay.Firing = markerFromEvent(&neighbor)
			}
		}
	}
	if replay.Firing != nil && trendServiceName.MatchString(replay.Target) {
		end := replay.Firing.CreatedAt.Add(30 * time.Minute)
		trends, err := s.cachedTrends(ctx, replay.Target, "1h", end)
		if err == nil {
			replay.Trends = &trends
		} else if ctx.Err() != nil {
			return replay, ctx.Err()
		}
	}
	return replay, nil
}
