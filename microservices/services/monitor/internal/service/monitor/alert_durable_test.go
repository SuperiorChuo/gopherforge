package monitor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	monitordao "github.com/go-admin-kit/services/monitor/internal/dao/monitor"
	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"gorm.io/gorm"
)

type targetedFixture func(string, string, int) (float64, error)

func (f targetedFixture) CollectContext(_ context.Context, metric string) (float64, error) {
	return f(metric, "", 0)
}
func (f targetedFixture) CollectTargetContext(_ context.Context, metric, target string, samples int) (float64, error) {
	return f(metric, target, samples)
}

func durableAlertFixture(t *testing.T) (*gorm.DB, *monitordao.AlertDAO) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&localmodel.MonitorAlertRule{}, &localmodel.MonitorAlertEvent{}); err != nil {
		t.Fatal(err)
	}
	return db, monitordao.NewAlertDAO(db)
}

func gatewayRuleFixture() AlertRuleInput {
	return AlertRuleInput{Name: "fixture gateway errors", Metric: "gateway.service.error_percent", Target: "fixture@swarm", MinRequests: 20, Operator: "gt", Threshold: 5, DurationSeconds: 60, Severity: "warning", Enabled: true, NotifyOnResolve: true, NotifyChannels: localmodel.NotifyChannelList{"email", "webhook"}}
}

func TestGatewayAlertDurableIncidentAndPartialDelivery(t *testing.T) {
	_, store := durableAlertFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	value, sampleErr := 10.0, error(nil)
	collector := targetedFixture(func(metric, target string, samples int) (float64, error) {
		if metric != "gateway.service.error_percent" || target != "fixture@swarm" || samples != 20 {
			t.Fatalf("wrong collector arguments: %s %s %d", metric, target, samples)
		}
		return value, sampleErr
	})
	email := &stubNotifier{status: AlertNotifySent}
	webhook := &stubNotifier{status: AlertNotifyFailed, err: "fixture unavailable"}
	notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{"email": email, "webhook": webhook}}
	svc := NewAlertServiceWithDependencies(store, collector, notifier)
	svc.now = func() time.Time { return now }
	rule, err := svc.CreateRuleContext(ctx, gatewayRuleFixture())
	if err != nil {
		t.Fatal(err)
	}
	eval := func(wantState, wantEvent string) *localmodel.MonitorAlertEvent {
		t.Helper()
		got, event, err := svc.EvaluateRuleContext(ctx, rule.ID)
		if err != nil || got.State != wantState {
			t.Fatalf("state=%#v err=%v want=%s", got, err, wantState)
		}
		if wantEvent == "" && event != nil || wantEvent != "" && (event == nil || event.Status != wantEvent) {
			t.Fatalf("event=%#v want=%s", event, wantEvent)
		}
		return event
	}
	eval(AlertStatePending, "")
	now = now.Add(60 * time.Second)
	firing := eval(AlertStateFiring, AlertEventFiring)
	if firing.NotifyStatus != AlertNotifyFailed || firing.NotifyAttempts != 1 || len(firing.DeliveredChannels) != 1 || firing.NextNotifyAt == nil {
		t.Fatalf("partial receipt: %#v", firing)
	}
	// A fresh service recovers the durable event, without sending email again.
	restarted := NewAlertServiceWithDependencies(store, collector, notifier)
	restarted.now = svc.now
	now = now.Add(31 * time.Second)
	webhook.status = AlertNotifySent
	if err := restarted.DeliverPendingContext(ctx); err != nil {
		t.Fatal(err)
	}
	receipt, err := store.GetEventContext(ctx, firing.ID, "gateway")
	if err != nil || receipt.NotifyStatus != AlertNotifySent || receipt.NotifyAttempts != 2 || email.called != 1 || webhook.called != 2 {
		t.Fatalf("restarted delivery: %#v err=%v email=%d webhook=%d", receipt, err, email.called, webhook.called)
	}
	sampleErr = ErrGatewayMetricNoData
	now = now.Add(time.Second)
	eval(AlertStateNoData, "")
	retained, _ := store.GetRuleByIDContext(ctx, rule.ID)
	if retained.FiringSince == nil || retained.LastValue != nil {
		t.Fatalf("missing samples resolved incident or retained invalid value: %#v", retained)
	}
	sampleErr = nil
	now = now.Add(time.Second)
	eval(AlertStateFiring, "")
	value = 0
	now = now.Add(time.Second)
	eval(AlertStateOK, AlertEventResolved)
	now = now.Add(time.Second)
	eval(AlertStateOK, "")
	events, total, err := store.ListEventsContext(ctx, pagination.PageRequest{Page: 1, PageSize: 10}, monitordao.AlertEventFilter{Scope: "gateway"})
	if err != nil || total != 2 || len(events) != 2 || email.called != 2 || webhook.called != 3 {
		t.Fatalf("events=%d total=%d err=%v calls=%d/%d", len(events), total, err, email.called, webhook.called)
	}
	t.Logf("pending → firing → no_data → firing → resolved; events=%d, email=%d, webhook=%d (one failed attempt)", total, email.called, webhook.called)
}

func TestGatewayAlertRejectsStaleTargetAndInterruptedPending(t *testing.T) {
	_, store := durableAlertFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	var duringCollection func()
	var collectErr error
	svc := NewAlertServiceWithDependencies(store, targetedFixture(func(_, _ string, _ int) (float64, error) {
		if duringCollection != nil {
			duringCollection()
		}
		return 10, collectErr
	}), nil)
	svc.now = func() time.Time { return now }
	input := gatewayRuleFixture()
	rule, err := svc.CreateRuleContext(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	for _, outcome := range []error{nil, errors.New("old target collection failed"), ErrGatewayMetricNoData} {
		input.Target = "first@swarm"
		if _, err := svc.UpdateRuleContext(ctx, rule.ID, input); err != nil {
			t.Fatal(err)
		}
		collectErr = outcome
		duringCollection = func() {
			input.Target = "second@swarm"
			if _, err := svc.UpdateRuleContext(ctx, rule.ID, input); err != nil {
				t.Fatal(err)
			}
		}
		got, event, err := svc.EvaluateRuleContext(ctx, rule.ID)
		if err != nil || event != nil || got.Target != "second@swarm" || got.State != AlertStateOK {
			t.Fatalf("stale result applied: %#v %#v %v", got, event, err)
		}
	}
	duringCollection = nil
	collectErr = nil
	got, _, err := svc.EvaluateRuleContext(ctx, rule.ID)
	if err != nil || got.State != AlertStatePending {
		t.Fatalf("pending: %#v %v", got, err)
	}
	now = now.Add(30 * time.Second)
	collectErr = ErrGatewayMetricNoData
	got, _, err = svc.EvaluateRuleContext(ctx, rule.ID)
	if err != nil || got.PendingSince != nil {
		t.Fatalf("missing sample: %#v %v", got, err)
	}
	now = now.Add(40 * time.Second)
	collectErr = nil
	got, event, err := svc.EvaluateRuleContext(ctx, rule.ID)
	if err != nil || event != nil || got.State != AlertStatePending {
		t.Fatalf("duration crossed missing data: %#v %#v %v", got, event, err)
	}
}

func TestAlertDeliveryLeaseOwnershipOrderAndExhaustion(t *testing.T) {
	db, store := durableAlertFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()
	rule := localmodel.MonitorAlertRule{Name: "lease", Metric: "gateway.policy.failed", Operator: "gt", Severity: "warning", Enabled: true}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	first := newAlertEvent(&rule, AlertEventFiring, 1, now)
	first.RuleID = &rule.ID
	second := newAlertEvent(&rule, AlertEventResolved, 0, now)
	second.RuleID = &rule.ID
	second.NotifyStatus = AlertNotifyPending
	second.NextNotifyAt = &now
	for _, event := range []*localmodel.MonitorAlertEvent{first, second} {
		if err := db.Create(event).Error; err != nil {
			t.Fatal(err)
		}
	}
	one, err := store.ClaimEventContext(ctx, first.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimEventContext(ctx, first.ID, now); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("duplicate claim: %v", err)
	}
	if _, err := store.ClaimEventContext(ctx, second.ID, now); !errors.Is(err, monitordao.ErrAlertDeliveryConflict) {
		t.Fatalf("recovery overtook firing: %v", err)
	}
	now = now.Add(monitordao.AlertNotifyLease + time.Second)
	two, err := store.ClaimEventContext(ctx, first.ID, now)
	if err != nil || two.NotifyLeaseToken == one.NotifyLeaseToken {
		t.Fatalf("reclaim: %#v %v", two, err)
	}
	one.NotifyStatus = AlertNotifySent
	one.NextNotifyAt = nil
	if err := store.FinishEventContext(ctx, one, now); !errors.Is(err, monitordao.ErrAlertDeliveryConflict) {
		t.Fatalf("late worker overwrote newer owner: %v", err)
	}
	two.NotifyStatus = AlertNotifySent
	two.NextNotifyAt = nil
	if err := store.FinishEventContext(ctx, two, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimEventContext(ctx, second.ID, now); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(second).Updates(map[string]any{"notify_attempts": monitordao.MaxAlertNotifyAttempts}).Error; err != nil {
		t.Fatal(err)
	}
	now = now.Add(monitordao.AlertNotifyLease + time.Second)
	if _, err := store.ClaimEventContext(ctx, second.ID, now); !errors.Is(err, monitordao.ErrAlertDeliveryConflict) {
		t.Fatalf("exhausted claim: %v", err)
	}
	exhausted, err := store.GetEventContext(ctx, second.ID, "gateway")
	if err != nil || exhausted.NextNotifyAt != nil || exhausted.NotifyStatus != AlertNotifyFailed {
		t.Fatalf("exhaustion: %#v %v", exhausted, err)
	}
	if _, err := store.RetryEventContext(ctx, second.ID, "legacy", now); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("legacy retried gateway event: %v", err)
	}
	retried, err := store.RetryEventContext(ctx, second.ID, "gateway", now)
	if err != nil || retried.NotifyAttempts != 0 || retried.NextNotifyAt == nil {
		t.Fatalf("retry: %#v %v", retried, err)
	}
}
