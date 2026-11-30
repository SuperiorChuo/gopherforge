package monitor

import (
	"context"
	"errors"
	"fmt"
	"time"

	monitordao "github.com/go-admin-kit/services/monitor/internal/dao/monitor"
	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"gorm.io/gorm"
)

type alertDeliveryStore interface {
	GetEventContext(context.Context, uint64, string) (*localmodel.MonitorAlertEvent, error)
	DueEventIDsContext(context.Context, time.Time) ([]uint64, error)
	ClaimEventContext(context.Context, uint64, time.Time) (*localmodel.MonitorAlertEvent, error)
	FinishEventContext(context.Context, *localmodel.MonitorAlertEvent, time.Time) error
	RetryEventContext(context.Context, uint64, string, time.Time) (*localmodel.MonitorAlertEvent, error)
}

func (s *AlertService) deliverEventContext(ctx context.Context, id uint64) (*localmodel.MonitorAlertEvent, error) {
	store, ok := s.store.(alertDeliveryStore)
	if !ok {
		return nil, ErrAlertStoreUnavailable
	}
	event, err := store.ClaimEventContext(ctx, id, s.now().UTC())
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, monitordao.ErrAlertDeliveryConflict) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	result := AlertNotification{Status: AlertNotifySkipped}
	if s.notifier != nil {
		deliveryCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		// Use the immutable event selection even after the rule was edited/deleted.
		result = s.notifier.NotifyContext(deliveryCtx, &localmodel.MonitorAlertRule{NotifyChannels: event.NotifyChannels}, event)
		cancel()
	}
	now := s.now().UTC()
	event.NotifyStatus = normalizeNotificationStatus(result.Status)
	event.NotifyError = truncateAlertText(result.Error)
	event.DeliveredChannels = append(localmodel.NotifyChannelList(nil), result.DeliveredChannels...)
	event.NotifiedAt = &now
	event.NextNotifyAt = nil
	if event.NotifyStatus == AlertNotifyFailed && event.NotifyAttempts < monitordao.MaxAlertNotifyAttempts {
		delay := 30 * time.Second * time.Duration(1<<(event.NotifyAttempts-1))
		if delay > 5*time.Minute {
			delay = 5 * time.Minute
		}
		next := now.Add(delay)
		event.NextNotifyAt = &next
	}
	if err := store.FinishEventContext(ctx, event, now); err != nil {
		return event, err
	}
	event.NotifyLeaseToken, event.NotifyLeaseUntil = "", nil
	return event, nil
}

func (s *AlertService) DeliverPendingContext(ctx context.Context) error {
	store, ok := s.store.(alertDeliveryStore)
	if !ok {
		return nil
	}
	ids, err := store.DueEventIDsContext(ctx, s.now().UTC())
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		if _, err := s.deliverEventContext(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("event %d: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

func (s *AlertService) RetryEventContext(ctx context.Context, id uint64, scope string) (*localmodel.MonitorAlertEvent, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	store, ok := s.store.(alertDeliveryStore)
	if !ok {
		return nil, ErrAlertStoreUnavailable
	}
	// Queue first; the scheduler performs delivery and preserves retry ordering.
	return store.RetryEventContext(ctx, id, scope, s.now().UTC())
}
