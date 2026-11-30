package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-admin-kit/services/notify/internal/channel"
	"github.com/go-admin-kit/services/notify/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/auditevents"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/outbox"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Opt-in, dedicated disposable database only. The audit outbox is explicitly
// public.outbox_events, so schema isolation alone is not sufficient authorization.
func postgresFixture(t *testing.T) (*Store, *gorm.DB, string) {
	t.Helper()
	dsn := os.Getenv("NOTIFY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires isolated NOTIFY_TEST_POSTGRES_DSN")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || !strings.HasPrefix(strings.TrimPrefix(u.Path, "/"), "notify_regression_") {
		t.Fatal("NOTIFY_TEST_POSTGRES_DSN must be a PostgreSQL URL for a notify_regression_ database")
	}
	cfg := &gorm.Config{PrepareStmt: true, Logger: logger.Default.LogMode(logger.Silent)}
	admin, err := gorm.Open(postgres.Open(dsn), cfg)
	if err != nil {
		t.Fatal(err)
	}
	adminSQL, err := admin.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = adminSQL.Close() })
	var database string
	if err := admin.Raw("SELECT current_database()").Scan(&database).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(database, "notify_regression_") {
		t.Fatal("refusing non-regression database")
	}
	schema := fmt.Sprintf("notify_test_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	q := u.Query()
	q.Set("search_path", schema)
	q.Set("application_name", schema)
	u.RawQuery = q.Encode()
	db, err := gorm.Open(postgres.Open(u.String()), cfg)
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(8)
	t.Cleanup(func() { _ = sqlDB.Close() })
	st, err := NewWithDB(db, "inbox")
	if err != nil {
		t.Fatal(err)
	}
	return st, admin, schema
}

func registerTestAudit(t *testing.T, st *Store) {
	t.Helper()
	var exists bool
	if err := st.db.Raw("SELECT to_regclass('public.outbox_events') IS NOT NULL").Scan(&exists).Error; err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("refusing to take over an existing public.outbox_events table")
	}
	if err := outbox.EnsureTable(st.db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.db.Exec("DROP TABLE public.outbox_events").Error; err != nil {
			t.Error(err)
		}
	})
	wasEnabled := outbox.TransactionalEnabled()
	t.Cleanup(func() {
		if !wasEnabled {
			outbox.DisableTransactional()
		}
	})
	if err := sharedaudit.Register(st.db, sharedaudit.Config{Targets: []sharedaudit.Target{
		{Model: &model.Template{}, Table: "notify_templates", TargetType: "notify_template", TenantField: "tenant_id", SnapshotFields: []string{"ID", "TenantID", "Code", "TitleTpl", "BodyTpl", "LinkTpl", "Channel", "Channels", "Enabled", "CreatedAt", "UpdatedAt"}},
	}}); err != nil {
		t.Fatal(err)
	}
	if !outbox.TransactionalEnabled() {
		t.Fatal("production transactional audit not enabled")
	}
}

type templateWriterKey struct{}

func TestPostgresConcurrentTemplateEditsAndAudit(t *testing.T) {
	st, admin, app := postgresFixture(t)
	tpl := createTemplate(t, st, 2, "concurrent")
	registerTestAudit(t, st)
	readA, enterB, releaseA := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var onceA, onceB, onceRelease sync.Once
	release := func() { onceRelease.Do(func() { close(releaseA) }) }
	defer release()
	if err := st.db.Callback().Query().After("gorm:query").Register("test:pause_first", func(tx *gorm.DB) {
		if tx.Statement.Table == "notify_templates" && tx.Statement.Context.Value(templateWriterKey{}) == "a" {
			onceA.Do(func() { close(readA); <-releaseA })
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.db.Callback().Query().Before("gorm:query").Register("test:observe_second", func(tx *gorm.DB) {
		if tx.Statement.Table == "notify_templates" && tx.Statement.Context.Value(templateWriterKey{}) == "b" {
			onceB.Do(func() { close(enterB) })
		}
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ctx = sharedaudit.WithTenantID(sharedaudit.WithActor(ctx, "operator", "20"), 2)
	title, body := "edited title", "edited body"
	mutate := func(writer string, in TemplateUpdate) error {
		ctx := context.WithValue(ctx, templateWriterKey{}, writer)
		ws := *st
		ws.db = st.db.WithContext(ctx)
		_, err := ws.UpdateTemplate(ctx, tpl.ID, 2, in)
		return err
	}
	doneA, doneB := make(chan error, 1), make(chan error, 1)
	go func() { doneA <- mutate("a", TemplateUpdate{TitleTpl: &title}) }()
	select {
	case <-readA:
	case <-ctx.Done():
		t.Fatal("first writer never read")
	}
	go func() { doneB <- mutate("b", TemplateUpdate{BodyTpl: &body}) }()
	select {
	case <-enterB:
	case <-ctx.Done():
		t.Fatal("second writer never started")
	}
	locked, finishedB := false, false
	var errB error
	for !locked && !finishedB && ctx.Err() == nil {
		select {
		case errB = <-doneB:
			finishedB = true
		default:
		}
		var n int64
		if err := admin.WithContext(ctx).Raw("SELECT count(*) FROM pg_stat_activity WHERE application_name = ? AND wait_event_type = 'Lock'", app).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		locked = n > 0
		if !locked && !finishedB {
			time.Sleep(5 * time.Millisecond)
		}
	}
	release()
	if err := <-doneA; err != nil {
		t.Fatal(err)
	}
	if !finishedB {
		errB = <-doneB
	}
	if errB != nil {
		t.Fatal(errB)
	}
	got, err := st.GetTemplate(tpl.ID, 2)
	if err != nil || !locked || got.TitleTpl != title || got.BodyTpl != body {
		t.Fatalf("lost concurrent edit: observed_lock=%v got=%+v err=%v", locked, got, err)
	}
	var jobs []outbox.Event
	if err := st.db.Table("public.outbox_events").Order("id ASC").Limit(3).Find(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 {
		t.Fatalf("audit jobs=%d want=2", len(jobs))
	}
	for i, job := range jobs {
		var event auditevents.AuditEvent
		if err := json.Unmarshal(job.Payload, &event); err != nil {
			t.Fatal(err)
		}
		if job.Subject != "audit.log.update" || event.TenantID != 2 || event.ActorID != "20" || event.TargetType != "notify_template" || event.TargetID != fmt.Sprint(tpl.ID) {
			t.Fatalf("audit identity=%+v", event)
		}
		if i == 0 && (event.Before["title_tpl"] != tpl.TitleTpl || event.After["title_tpl"] != title) {
			t.Fatalf("first audit=%+v", event)
		}
		if i == 1 && (event.Before["title_tpl"] != title || event.Before["body_tpl"] != tpl.BodyTpl || event.After["body_tpl"] != body) {
			t.Fatalf("stale before/after=%+v", event)
		}
	}
	// Fresh context + sentinel + hit count prove the write failed at the audit
	// insertion, rather than merely failing earlier because a deadline expired.
	auditFailure := errors.New("injected audit write failure")
	auditHits := 0
	if err := st.db.Callback().Create().Before("gorm:create").Register("test:fail_audit", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.Table, "outbox_events") {
			auditHits++
			tx.AddError(auditFailure)
		}
	}); err != nil {
		t.Fatal(err)
	}
	rollbackCtx, rollbackCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer rollbackCancel()
	rollbackCtx = sharedaudit.WithTenantID(sharedaudit.WithActor(rollbackCtx, "operator", "20"), 2)
	bad := "must roll back"
	if _, err := st.UpdateTemplate(rollbackCtx, tpl.ID, 2, TemplateUpdate{TitleTpl: &bad}); !errors.Is(err, auditFailure) || auditHits != 1 {
		t.Fatalf("audit failure not exercised: hits=%d err=%v", auditHits, err)
	}
	got, err = st.GetTemplate(tpl.ID, 2)
	if err != nil || got.TitleTpl != title || got.BodyTpl != body {
		t.Fatalf("failed audit partially committed: %+v %v", got, err)
	}
	var count int64
	if err := st.db.Table("public.outbox_events").Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("audit count=%d err=%v", count, err)
	}
}

func TestPostgresUnicodeTemplateAndDeliveryDetail(t *testing.T) {
	st, _, _ := postgresFixture(t)
	tpl := createTemplate(t, st, 2, "unicode")
	title, link := strings.Repeat("工", 300), strings.Repeat("路", 600)
	got, err := st.UpdateTemplate(context.Background(), tpl.ID, 2, TemplateUpdate{TitleTpl: &title, LinkTpl: &link})
	if err != nil || got.TitleTpl != strings.Repeat("工", 256) || got.LinkTpl != strings.Repeat("路", 512) {
		t.Fatalf("Unicode edit=%+v err=%v", got, err)
	}
	st.SaveDeliveryLogs(2, 20, 0, tpl.Code, "test", "unicode", []channel.Result{{Channel: "sms", Status: "failed", Detail: strings.Repeat("错", 600)}})
	logs, err := st.ListDeliveryLogs(2, 20, 20)
	if err != nil || len(logs) != 1 || logs[0].Detail != strings.Repeat("错", 500) {
		t.Fatalf("Unicode logs=%+v err=%v", logs, err)
	}
}
