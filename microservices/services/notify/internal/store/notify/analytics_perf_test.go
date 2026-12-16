package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-admin-kit/services/notify/internal/model"
	"gorm.io/gorm"
)

func TestEnsureIndexesDeliveryLogsCreatedAndIdempotent(t *testing.T) {
	st := newTestStore(t)

	if err := st.ensureIndexes(); err != nil {
		t.Fatalf("second ensureIndexes() failed: %v", err)
	}

	type sqliteIdx struct {
		Name string `gorm:"column:name"`
		SQL  string `gorm:"column:sql"`
	}
	var rows []sqliteIdx
	if err := st.DB().Raw("SELECT name, COALESCE(sql, '') AS sql FROM sqlite_master WHERE type = 'index'").Scan(&rows).Error; err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	byName := make(map[string]string, len(rows))
	for _, r := range rows {
		byName[r.Name] = r.SQL
	}

	wantIndexes := []struct {
		name     string
		contains []string
	}{
		{"idx_notify_delivery_logs_tenant_created", []string{"notify_delivery_logs", "tenant_id", "created_at"}},
		{"idx_notify_delivery_logs_tenant_ch_status_created", []string{"notify_delivery_logs", "tenant_id", "channel", "status", "created_at"}},
		{"idx_notify_messages_list", []string{"notify_messages", "tenant_id", "user_id", "id"}},
		{"idx_notify_outbox_jobs_claim", []string{"notify_outbox_jobs", "status", "next_at", "id"}},
	}
	for _, want := range wantIndexes {
		ddl, ok := byName[want.name]
		if !ok {
			t.Errorf("missing expected index %q", want.name)
			continue
		}
		for _, sub := range want.contains {
			if !strings.Contains(ddl, sub) {
				t.Errorf("index %q DDL %q missing %q", want.name, ddl, sub)
			}
		}
	}
}

func TestDeliveryAnalyticsSQLGroupByParityAndTenantIsolation(t *testing.T) {
	st := newTestStore(t)

	// Empty tenant produces non-nil arrays and exact days trend points.
	empty, err := st.DeliveryAnalytics(77, 7)
	if err != nil {
		t.Fatalf("DeliveryAnalytics(empty): %v", err)
	}
	rawEmpty, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	for _, field := range []string{`"by_channel":[]`, `"by_template":[]`} {
		if !strings.Contains(string(rawEmpty), field) {
			t.Errorf("empty analytics JSON missing %s: %s", field, string(rawEmpty))
		}
	}
	if len(empty.DailyTrend) != 7 || empty.TotalSent != 0 || empty.TotalFailed != 0 || empty.SuccessRate != 0 {
		t.Fatalf("unexpected empty analytics: %+v", empty)
	}

	now := time.Now().Truncate(time.Second)
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	yesterday := today.AddDate(0, 0, -1)
	tooOld := today.AddDate(0, 0, -10)

	logs := []model.DeliveryLog{
		// Tenant 1 today: 2 sent + 1 stub (counts as sent) on email; 1 failed on sms; 1 skipped with empty channel -> unknown & empty tpl -> (direct).
		{TenantID: 1, UserID: 10, TemplateCode: "ticket.assigned", Channel: "email", Status: "sent", CreatedAt: today},
		{TenantID: 1, UserID: 10, TemplateCode: "ticket.assigned", Channel: "email", Status: "stub", CreatedAt: today},
		{TenantID: 1, UserID: 10, TemplateCode: "ticket.overdue", Channel: "sms", Status: "failed", CreatedAt: today},
		{TenantID: 1, UserID: 10, TemplateCode: "", Channel: "", Status: "skipped", CreatedAt: today},
		// Tenant 1 yesterday: 1 sent sms, 1 failed email.
		{TenantID: 1, UserID: 10, TemplateCode: "ticket.assigned", Channel: "sms", Status: "sent", CreatedAt: yesterday},
		{TenantID: 1, UserID: 10, TemplateCode: "ticket.overdue", Channel: "email", Status: "failed", CreatedAt: yesterday},
		// Tenant 1 older than 7-day window -> must be excluded.
		{TenantID: 1, UserID: 10, TemplateCode: "old.tpl", Channel: "email", Status: "sent", CreatedAt: tooOld},
		// Tenant 2 today -> must never leak into tenant 1.
		{TenantID: 2, UserID: 20, TemplateCode: "leak.tpl", Channel: "voice", Status: "sent", CreatedAt: today},
	}
	// Add 16 extra templates (1 row each) so total templates > 15 to verify LIMIT 15 cap.
	for i := 0; i < 16; i++ {
		logs = append(logs, model.DeliveryLog{
			TenantID:     1,
			UserID:       10,
			TemplateCode: fmt.Sprintf("extra.tpl.%02d", i),
			Channel:      "email",
			Status:       "sent",
			CreatedAt:    today,
		})
	}
	if err := st.DB().Create(&logs).Error; err != nil {
		t.Fatalf("seed delivery logs: %v", err)
	}

	// Seed pending & dead outbox jobs for tenant 1 + tenant 2.
	outboxJobs := []model.OutboxJob{
		{TenantID: 1, UserID: 10, Channels: "email", PayloadJSON: "{}", Status: "pending", NextAt: now},
		{TenantID: 1, UserID: 10, Channels: "sms", PayloadJSON: "{}", Status: "pending", NextAt: now},
		{TenantID: 1, UserID: 10, Channels: "sms", PayloadJSON: "{}", Status: "dead", NextAt: now},
		{TenantID: 2, UserID: 20, Channels: "sms", PayloadJSON: "{}", Status: "dead", NextAt: now},
	}
	if err := st.DB().Create(&outboxJobs).Error; err != nil {
		t.Fatalf("seed outbox jobs: %v", err)
	}

	// Verify DeliveryAnalytics never hydrates individual model.DeliveryLog slices.
	var fullLogScans int
	if err := st.DB().Callback().Query().After("gorm:query").Register("test:no_delivery_log_find", func(tx *gorm.DB) {
		if tx.Statement == nil {
			return
		}
		switch tx.Statement.Dest.(type) {
		case *model.DeliveryLog, *[]model.DeliveryLog, []*model.DeliveryLog:
			fullLogScans++
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	report, err := st.DeliveryAnalytics(1, 7)
	if err != nil {
		t.Fatalf("DeliveryAnalytics(1, 7): %v", err)
	}
	if fullLogScans != 0 {
		t.Fatalf("DeliveryAnalytics scanned into full model.DeliveryLog %d times; expected 0", fullLogScans)
	}

	// Tenant 1 in 7d window:
	// email: 2 (today) + 16 (extra today) = 18 sent, 1 failed (yesterday) -> attempted 19, rate round(18000/19)/10 = 94.7
	// sms: 1 sent (yesterday), 1 failed (today) -> attempted 2, rate 50.0
	// unknown: 0 sent, 0 failed, 1 skipped -> attempted 0, rate 0.0
	// totals: sent=19, failed=2, skipped=1, attempted=21, rate round(19000/21)/10 = 90.5
	if report.TotalSent != 19 || report.TotalFailed != 2 || report.TotalSkipped != 1 {
		t.Fatalf("totals = (sent=%d failed=%d skipped=%d), want (19, 2, 1)",
			report.TotalSent, report.TotalFailed, report.TotalSkipped)
	}
	if report.SuccessRate != 90.5 {
		t.Errorf("SuccessRate = %v, want 90.5", report.SuccessRate)
	}
	if report.PendingOutbox != 2 || report.DeadOutbox != 1 {
		t.Errorf("outbox = (pending=%d dead=%d), want (2, 1)", report.PendingOutbox, report.DeadOutbox)
	}

	if len(report.ByChannel) != 3 {
		t.Fatalf("ByChannel = %+v, want 3 channels (email, sms, unknown)", report.ByChannel)
	}
	if report.ByChannel[0].Channel != "email" || report.ByChannel[0].Sent != 18 || report.ByChannel[0].Failed != 1 || report.ByChannel[0].SuccessRate != 94.7 {
		t.Errorf("ByChannel[0] = %+v", report.ByChannel[0])
	}
	if report.ByChannel[1].Channel != "sms" || report.ByChannel[1].Sent != 1 || report.ByChannel[1].Failed != 1 || report.ByChannel[1].SuccessRate != 50.0 {
		t.Errorf("ByChannel[1] = %+v", report.ByChannel[1])
	}
	if report.ByChannel[2].Channel != "unknown" || report.ByChannel[2].Skipped != 1 || report.ByChannel[2].SuccessRate != 0 {
		t.Errorf("ByChannel[2] = %+v", report.ByChannel[2])
	}

	// ByTemplate capped at 15, top 2 must be ticket.assigned (3) and ticket.overdue (2).
	if len(report.ByTemplate) != 15 {
		t.Fatalf("len(ByTemplate) = %d, want 15", len(report.ByTemplate))
	}
	if report.ByTemplate[0].TemplateCode != "ticket.assigned" || report.ByTemplate[0].Total != 3 || report.ByTemplate[0].Sent != 3 {
		t.Errorf("ByTemplate[0] = %+v", report.ByTemplate[0])
	}
	if report.ByTemplate[1].TemplateCode != "ticket.overdue" || report.ByTemplate[1].Total != 2 || report.ByTemplate[1].Failed != 2 {
		t.Errorf("ByTemplate[1] = %+v", report.ByTemplate[1])
	}
	// "(direct)" should also be present (sorts before "extra.tpl.*" alphabetically on Total=1 tie).
	if report.ByTemplate[2].TemplateCode != "(direct)" || report.ByTemplate[2].Total != 1 {
		t.Errorf("ByTemplate[2] = %+v, want (direct)", report.ByTemplate[2])
	}

	// DailyTrend has 7 days; today is last element, yesterday is second-to-last.
	if len(report.DailyTrend) != 7 {
		t.Fatalf("len(DailyTrend) = %d, want 7", len(report.DailyTrend))
	}
	todayPt := report.DailyTrend[6]
	yestPt := report.DailyTrend[5]
	if todayPt.Date != today.Format("2006-01-02") || todayPt.Sent != 18 || todayPt.Failed != 1 {
		t.Errorf("today trend = %+v, want date=%s sent=18 failed=1", todayPt, today.Format("2006-01-02"))
	}
	if yestPt.Date != yesterday.Format("2006-01-02") || yestPt.Sent != 1 || yestPt.Failed != 1 {
		t.Errorf("yesterday trend = %+v, want date=%s sent=1 failed=1", yestPt, yesterday.Format("2006-01-02"))
	}
}
