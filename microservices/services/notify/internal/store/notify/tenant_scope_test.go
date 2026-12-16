package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-admin-kit/services/notify/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func TestNotifyTenantAndSharedDefaultReadScopes(t *testing.T) {
	st := newTestStore(t)
	tpl, err := st.CreateTemplate(context.Background(), 1, TemplateCreate{Code: "shared_scope", TitleTpl: "default", BodyTpl: "body", Channels: "inbox", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var scopes []uint
	if err := st.db.Callback().Query().Before("gorm:query").Register("test:scope_templates", func(tx *gorm.DB) {
		if tx.Statement.Table == "notify_templates" {
			scopes = append(scopes, tenant.FromContext(tx.Statement.Context))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetTemplate(tpl.ID, 7); err != nil || got.ID != tpl.ID {
		t.Fatalf("shared lookup %+v %v", got, err)
	}
	if len(scopes) != 2 || scopes[0] != 7 || scopes[1] != 1 {
		t.Fatalf("lookup scopes=%v", scopes)
	}
	ctx := tenant.WithContext(context.Background(), 7)
	if _, err := st.CreateTemplate(ctx, 8, TemplateCreate{Code: "other", TitleTpl: "x", BodyTpl: "body", Channels: "inbox", Enabled: true}); !errors.Is(err, dbscope.ErrTenantConflict) {
		t.Fatalf("conflicting request scope err=%v, want ErrTenantConflict", err)
	}
}

func TestNotifyZeroTenantFailsClosedAndCrossTenantWorkersSucceed(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	// Seed tenant 1 and tenant 2 data so any unscoped query would leak rows.
	tpl1, err := st.CreateTemplate(ctx, 1, TemplateCreate{Code: "t1_secret", TitleTpl: "t1", BodyTpl: "body", Channels: "inbox", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Send(ctx, SendInput{TenantID: 1, UserID: 10, Title: "t1 msg", Content: "secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveUserPreference(1, 10, UserPreferenceDTO{DndEnabled: true, MutedTypes: []string{"system"}}); err != nil {
		t.Fatal(err)
	}
	job1 := model.OutboxJob{
		TenantID: 1, UserID: 10, TemplateCode: "t1_secret", Channels: "email",
		Status: "pending", MaxAttempts: 3, NextAt: time.Now().Add(-time.Minute),
	}
	job2 := model.OutboxJob{
		TenantID: 2, UserID: 20, TemplateCode: "t2_secret", Channels: "email",
		Status: "dead", MaxAttempts: 3, NextAt: time.Now().Add(-time.Minute),
	}
	if err := st.CreateOutboxJobs(ctx, []model.OutboxJob{job1, job2}); err != nil {
		t.Fatal(err)
	}

	// Zero-tenant calls on every tenant-scoped method must fail closed with ErrTenantRequired.
	if _, _, err := st.ListMessages(0, 10, ListFilter{}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListMessages(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.UnreadCount(0, 10); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("UnreadCount(0) err=%v, want ErrTenantRequired", err)
	}
	if err := st.MarkRead(0, 10, 1); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("MarkRead(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.MarkAllRead(0, 10); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("MarkAllRead(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.BatchMarkRead(0, 10, []uint64{1}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("BatchMarkRead(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.BatchDeleteMessages(0, 10, []uint64{1}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("BatchDeleteMessages(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.ListTemplates(0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListTemplates(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.GetTemplate(tpl1.ID, 0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("GetTemplate(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.CreateTemplate(ctx, 0, TemplateCreate{Code: "x", TitleTpl: "x", BodyTpl: "x"}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("CreateTemplate(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.UpdateTemplate(ctx, tpl1.ID, 0, TemplateUpdate{}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("UpdateTemplate(0) err=%v, want ErrTenantRequired", err)
	}
	if err := st.DeleteTemplate(ctx, tpl1.ID, 0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("DeleteTemplate(0) err=%v, want ErrTenantRequired", err)
	}
	if err := st.EnsureTenantTemplates(0); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("EnsureTenantTemplates(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.Send(ctx, SendInput{TenantID: 0, UserID: 10, Title: "x"}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("Send(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.SendBatch(ctx, BatchSendInput{TenantID: 0, UserIDs: []uint64{10}, Title: "x"}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("SendBatch(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.GetUserPreference(0, 10); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("GetUserPreference(0) err=%v, want ErrTenantRequired", err)
	}
	if got := st.GetUserPreferencesMap(0, []uint64{10}); len(got) != 0 {
		t.Fatalf("GetUserPreferencesMap(0) leaked %+v", got)
	}
	if _, err := st.SaveUserPreference(0, 10, UserPreferenceDTO{}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("SaveUserPreference(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.DeliveryAnalytics(0, 7); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("DeliveryAnalytics(0) err=%v, want ErrTenantRequired", err)
	}
	if _, _, err := st.ListAllDeliveryLogs(0, "", "", "", 1, 20); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListAllDeliveryLogs(0) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.ListDeliveryLogs(0, 10, 20); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListDeliveryLogs(0) err=%v, want ErrTenantRequired", err)
	}
	if _, _, err := st.ListOutboxJobs(0, false, "all", 1, 20); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ListOutboxJobs(0, non-admin) err=%v, want ErrTenantRequired", err)
	}
	if err := st.ReplayOutboxJob(1, 0, false); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ReplayOutboxJob(0, non-admin) err=%v, want ErrTenantRequired", err)
	}
	if _, err := st.ReplayAllDeadOutboxJobs(0, false); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("ReplayAllDeadOutboxJobs(0, non-admin) err=%v, want ErrTenantRequired", err)
	}
	if err := st.DeleteOutboxJob(1, 0, false); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("DeleteOutboxJob(0, non-admin) err=%v, want ErrTenantRequired", err)
	}
	if err := st.CreateOutboxJobs(ctx, []model.OutboxJob{{TenantID: 0, UserID: 10}}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("CreateOutboxJobs(tenant=0) err=%v, want ErrTenantRequired", err)
	}

	// Explicit cross-tenant paths (platform admin + outbox dispatcher) keep working with cross-tenant scope.
	var sawCrossTenantQuery bool
	if err := st.db.Callback().Query().Before("gorm:query").Register("test:outbox_cross_tenant", func(tx *gorm.DB) {
		if tx.Statement.Table == "notify_outbox_jobs" && dbscope.IsCrossTenant(tx.Statement.Context) {
			sawCrossTenantQuery = true
		}
	}); err != nil {
		t.Fatal(err)
	}
	allJobs, total, err := st.ListOutboxJobs(0, true, "all", 1, 20)
	if err != nil || total != 2 || len(allJobs) != 2 {
		t.Fatalf("platform ListOutboxJobs = (%d, %d, %v), want 2", len(allJobs), total, err)
	}
	if !sawCrossTenantQuery {
		t.Fatal("platform ListOutboxJobs did not set explicit cross-tenant scope")
	}

	sawCrossTenantQuery = false
	claimed, err := st.ClaimOutboxJobs(10, time.Minute)
	if err != nil || len(claimed) != 1 || claimed[0].TenantID != 1 {
		t.Fatalf("ClaimOutboxJobs = (%+v, %v), want 1 pending job", claimed, err)
	}
	if !sawCrossTenantQuery {
		t.Fatal("ClaimOutboxJobs did not set explicit cross-tenant worker scope")
	}
	if err := st.FinishOutboxJob(claimed[0].ID); err != nil {
		t.Fatalf("FinishOutboxJob: %v", err)
	}
}
