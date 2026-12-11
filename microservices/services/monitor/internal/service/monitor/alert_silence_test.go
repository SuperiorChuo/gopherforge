package monitor

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	monitordao "github.com/go-admin-kit/services/monitor/internal/dao/monitor"
	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fixedMetricCollector struct {
	val float64
}

func (f fixedMetricCollector) CollectContext(_ context.Context, _ string) (float64, error) {
	return f.val, nil
}

func newGovernanceAlertService(t *testing.T, collector AlertMetricCollector, now time.Time) (*AlertService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&localmodel.MonitorAlertRule{},
		&localmodel.MonitorAlertEvent{},
		&localmodel.MonitorAlertSilence{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := NewAlertServiceWithDependencies(monitordao.NewAlertDAO(db), collector, nil)
	svc.now = func() time.Time { return now }
	return svc, db
}

func TestAlertEventAckAndRuleQuickSilenceAndGlobalSilence(t *testing.T) {
	now := time.Date(2026, 12, 11, 2, 30, 0, 0, time.UTC)
	svc, db := newGovernanceAlertService(t, fixedMetricCollector{val: 95}, now)
	ctx := context.Background()

	rule, err := svc.CreateRuleContext(ctx, AlertRuleInput{
		Name:            "High CPU Alert",
		Metric:          "system.cpu.used_percent",
		Operator:        "gte",
		Threshold:       80,
		DurationSeconds: 0,
		Severity:        "critical",
		Enabled:         true,
		NotifyOnResolve: true,
	})
	if err != nil {
		t.Fatalf("create rule: %v", err)
	}

	// 1. Create a global maintenance silence window matching cpu metrics -> evaluation suppressed.
	silence, err := svc.CreateSilenceContext(ctx, AlertSilenceInput{
		Name:          "DB Maintenance Window",
		MetricPattern: "system.cpu*",
		Severity:      "critical",
		StartsAt:      now.Add(-30 * time.Minute),
		EndsAt:        now.Add(60 * time.Minute),
		Comment:       "Scheduled rollout",
		Enabled:       true,
		CreatedBy:     1,
		CreatedByName: "admin",
	})
	if err != nil {
		t.Fatalf("create silence: %v", err)
	}
	_, evSuppressed, err := svc.EvaluateRuleContext(ctx, rule.ID)
	if err != nil {
		t.Fatalf("evaluate under silence: %v", err)
	}
	if evSuppressed != nil {
		t.Fatalf("expected no event while global silence window is active, got %+v", evSuppressed)
	}

	// 2. Disable global silence window -> evaluation fires event.
	if _, err := svc.UpdateSilenceContext(ctx, silence.ID, map[string]any{"enabled": false}); err != nil {
		t.Fatalf("disable silence: %v", err)
	}
	_, firedEvent, err := svc.EvaluateRuleContext(ctx, rule.ID)
	if err != nil || firedEvent == nil || firedEvent.Status != AlertEventFiring {
		t.Fatalf("expected firing event after disabling silence, got ev=%+v err=%v", firedEvent, err)
	}

	// 3. Check summary counts unacked firing = 1.
	summary, err := svc.GetRuleSummaryContext(ctx, "legacy")
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if summary.UnackedFiring != 1 {
		t.Fatalf("expected unacked_firing=1, got %d", summary.UnackedFiring)
	}

	// 4. Acknowledge the alert event -> unacked firing drops to 0.
	acked, err := svc.AckEventContext(ctx, firedEvent.ID, "legacy", "acked", 42, "oncall-alice", "Investigating hot pod")
	if err != nil {
		t.Fatalf("ack event: %v", err)
	}
	if acked.AckStatus != "acked" || acked.AckBy != 42 || acked.AckByName != "oncall-alice" || acked.AckAt == nil {
		t.Fatalf("unexpected acked event: %+v", acked)
	}
	summary2, _ := svc.GetRuleSummaryContext(ctx, "legacy")
	if summary2.UnackedFiring != 0 {
		t.Fatalf("expected unacked_firing=0 after ack, got %d", summary2.UnackedFiring)
	}

	// 5. Quick silence rule for 60 minutes, then unsilence.
	silencedRule, err := svc.SilenceRuleContext(ctx, rule.ID, 60)
	if err != nil || silencedRule.SilenceUntil == nil || !silencedRule.SilenceUntil.After(now) {
		t.Fatalf("expected rule silence_until > now, got %+v err=%v", silencedRule, err)
	}
	unsilencedRule, err := svc.SilenceRuleContext(ctx, rule.ID, 0)
	if err != nil || unsilencedRule.SilenceUntil != nil {
		t.Fatalf("expected nil silence_until after unsilence, got %+v err=%v", unsilencedRule, err)
	}

	// 6. Delete silence window and verify empty list.
	if err := svc.DeleteSilenceContext(ctx, silence.ID); err != nil {
		t.Fatalf("delete silence: %v", err)
	}
	list, err := svc.ListSilencesContext(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("expected 0 silences after delete, got %d err=%v", len(list), err)
	}
	_ = db
}
