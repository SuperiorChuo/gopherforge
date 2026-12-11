package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/go-admin-kit/services/notify/internal/model"
	"github.com/go-admin-kit/services/notify/internal/store/notify"
)

func TestUserPreferencesDNDAndAnalytics(t *testing.T) {
	mockNoDiscovery(t)
	srv, r := coreServer(t)

	// 1. Default preferences
	raw := userRequest(t, r, http.MethodGet, "/api/v1/notify/preferences", "", 10, 1, "", http.StatusOK)
	var pref store.UserPreferenceDTO
	if err := json.Unmarshal(raw, &pref); err != nil {
		t.Fatalf("unmarshal default pref: %v", err)
	}
	if pref.DndEnabled || pref.DndStart != "22:00" || pref.DndEnd != "08:00" {
		t.Fatalf("unexpected default pref: %+v", pref)
	}

	// 2. Save preferences: disable sms, mute im, enable overnight DND
	saveBody := `{"muted_types":["im"],"disabled_channels":["sms"],"dnd_enabled":true,"dnd_start":"22:00","dnd_end":"08:00","dnd_timezone":"Asia/Shanghai"}`
	raw = userRequest(t, r, http.MethodPut, "/api/v1/notify/preferences", saveBody, 10, 1, "", http.StatusOK)
	if err := json.Unmarshal(raw, &pref); err != nil {
		t.Fatalf("unmarshal saved pref: %v", err)
	}
	if !pref.DndEnabled || len(pref.DisabledChannels) != 1 || pref.DisabledChannels[0] != "sms" {
		t.Fatalf("unexpected saved pref: %+v", pref)
	}

	// 3. Verify overnight IsInQuietHours helper
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	lateNight := time.Date(2026, 12, 11, 23, 30, 0, 0, shanghai)
	earlyMorning := time.Date(2026, 12, 11, 6, 15, 0, 0, shanghai)
	midday := time.Date(2026, 12, 11, 14, 0, 0, 0, shanghai)
	if !store.IsInQuietHours(pref, lateNight) || !store.IsInQuietHours(pref, earlyMorning) {
		t.Fatalf("expected lateNight & earlyMorning inside overnight DND window")
	}
	if store.IsInQuietHours(pref, midday) {
		t.Fatalf("expected midday outside overnight DND window")
	}

	// 4. Seed delivery logs & dead outbox job and check analytics endpoint
	srv.Store.SaveDeliveryLogsBatch([]model.DeliveryLog{
		{TenantID: 1, UserID: 10, TemplateCode: "ticket.assigned", Channel: "email", Status: "sent"},
		{TenantID: 1, UserID: 10, TemplateCode: "ticket.assigned", Channel: "email", Status: "sent"},
		{TenantID: 1, UserID: 10, TemplateCode: "ticket.overdue", Channel: "sms", Status: "failed", Detail: "provider 500"},
		{TenantID: 1, UserID: 10, TemplateCode: "im.transfer", Channel: "sms", Status: "skipped", Detail: "user_channel_muted"},
	})
	_ = srv.Store.DB().Create(&model.OutboxJob{
		TenantID: 1, UserID: 10, TemplateCode: "ticket.overdue", Channels: "sms",
		PayloadJSON: "{}", Status: "dead", Attempts: 5, MaxAttempts: 5, NextAt: time.Now(),
	}).Error

	raw = userRequest(t, r, http.MethodGet, "/api/v1/notify/analytics?days=7", "", 10, 1, "notify:template:read", http.StatusOK)
	var report store.DeliveryAnalyticsReport
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatalf("unmarshal analytics: %v", err)
	}
	if report.Days != 7 || report.TotalSent != 2 || report.TotalFailed != 1 || report.TotalSkipped != 1 || report.DeadOutbox != 1 {
		t.Fatalf("unexpected analytics summary: %+v", report)
	}
	if report.SuccessRate < 66 || len(report.ByChannel) != 2 || len(report.DailyTrend) != 7 {
		t.Fatalf("unexpected channel/trend breakdown: %+v", report)
	}
}
