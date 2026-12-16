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

	"github.com/go-admin-kit/services/shared/pkg/auditevents"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/outbox"
	"github.com/go-admin-kit/services/ticket/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Opt-in integration tests. Refuse ordinary databases, create a per-test schema,
// and remove it afterwards. Never point this variable at an application DB.
func postgresFixture(t *testing.T) (*Store, *gorm.DB, string) {
	t.Helper()
	dsn := os.Getenv("TICKET_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires isolated TICKET_TEST_POSTGRES_DSN")
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("TICKET_TEST_POSTGRES_DSN must be a PostgreSQL URL")
	}
	cfg := &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)}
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
	if !strings.HasPrefix(database, "ticket_regression_") {
		t.Fatal("refusing database without ticket_regression_ prefix")
	}
	schema := fmt.Sprintf("ticket_test_%d", time.Now().UnixNano())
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
	sqlDB.SetMaxOpenConns(12)
	t.Cleanup(func() { _ = sqlDB.Close() })
	st, err := NewWithDB(db)
	if err != nil {
		t.Fatal(err)
	}
	return st, admin, schema
}

type writerKey struct{}

func TestPostgresConcurrentTicketMutations(t *testing.T) {
	if os.Getenv("TICKET_TEST_POSTGRES_DSN") == "" {
		t.Skip("requires isolated TICKET_TEST_POSTGRES_DSN")
	}
	for _, pair := range []struct {
		first, second, status string
		assignee              uint64
	}{
		{"edit", "status", "resolved", 10},
		{"assign", "edit", "in_progress", 20},
		{"status", "assign", "resolved", 20},
		{"close", "status", "closed", 10},
		{"comment", "assign", "in_progress", 20},
		{"assign", "comment", "in_progress", 20},
	} {
		t.Run(pair.first+"_then_"+pair.second, func(t *testing.T) {
			st, admin, app := postgresFixture(t)
			tk, err := st.CreateTicket(context.Background(), 7, CreateTicketInput{Title: "original", CreatorUserID: 10, AssigneeUserID: 10})
			if err != nil {
				t.Fatal(err)
			}
			readA, enterB, releaseA := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var onceRead, onceEnter, onceRelease sync.Once
			release := func() { onceRelease.Do(func() { close(releaseA) }) }
			defer release()
			if err := st.db.Callback().Query().After("gorm:query").Register("test:pause_writer", func(tx *gorm.DB) {
				if tx.Statement.Table == "ticket_tickets" && tx.Statement.Context.Value(writerKey{}) == "a" {
					onceRead.Do(func() { close(readA); <-releaseA })
				}
			}); err != nil {
				t.Fatal(err)
			}
			if err := st.db.Callback().Query().Before("gorm:query").Register("test:observe_writer", func(tx *gorm.DB) {
				if tx.Statement.Table == "ticket_tickets" && tx.Statement.Context.Value(writerKey{}) == "b" {
					onceEnter.Do(func() { close(enterB) })
				}
			}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			mutate := func(op, writer string) error {
				ctx := context.WithValue(ctx, writerKey{}, writer)
				writerStore := &Store{db: st.db.WithContext(ctx)}
				var err error
				switch op {
				case "edit":
					title := "edited"
					_, err = writerStore.UpdateTicket(ctx, tk.ID, 7, UpdateTicketInput{Title: &title, ByUserID: 10})
				case "status":
					_, err = writerStore.ChangeStatus(ctx, tk.ID, 7, 10, "resolved", "done")
				case "assign":
					_, err = writerStore.Assign(ctx, tk.ID, 7, 10, 20)
				case "close":
					_, err = writerStore.ChangeStatus(ctx, tk.ID, 7, 10, "closed", "done")
				case "comment":
					_, err = writerStore.AddComment(ctx, tk.ID, 7, 30, "locked recipient")
				}
				return err
			}
			doneA, doneB := make(chan error, 1), make(chan error, 1)
			go func() { doneA <- mutate(pair.first, "a") }()
			select {
			case <-readA:
			case <-ctx.Done():
				t.Fatal("first writer did not reach locked read")
			}
			go func() { doneB <- mutate(pair.second, "b") }()
			select {
			case <-enterB:
			case <-ctx.Done():
				t.Fatal("second writer did not start")
			}
			// Observe an actual server-side lock wait, not a timing-only sleep.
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
			if pair.first == "close" {
				if !errors.Is(errB, ErrBadTransition) {
					t.Fatalf("transition did not use locked current state: %v", errB)
				}
				events, err := st.ListEvents(tk.ID, 7)
				if err != nil || len(events) != 2 {
					t.Fatalf("illegal transition added an event: %+v err=%v", events, err)
				}
			} else if errB != nil {
				t.Fatal(errB)
			}
			if pair.first == "comment" || pair.second == "comment" {
				var comments []model.NotificationJob
				if err := st.db.Where("template_code = ?", "ticket.comment").Limit(2).Find(&comments).Error; err != nil {
					t.Fatal(err)
				}
				wantRecipient := uint64(20)
				if pair.first == "comment" {
					wantRecipient = 10
				}
				var event model.TicketEvent
				if err := st.db.Where("ticket_id = ? AND kind = ?", tk.ID, model.EventComment).First(&event).Error; err != nil {
					t.Fatal(err)
				}
				if len(comments) != 1 || comments[0].UserID != wantRecipient || comments[0].RefType != "ticket_comment" || comments[0].RefID != fmt.Sprint(event.ID) {
					t.Fatalf("comment observed wrong assignee/event: %+v", comments)
				}
			}
			got, err := st.GetTicket(tk.ID, 7)
			if err != nil {
				t.Fatal(err)
			}
			wantTitle := "original"
			if pair.first == "edit" || pair.second == "edit" {
				wantTitle = "edited"
			}
			if !locked || got.Title != wantTitle || got.Status != pair.status || got.AssigneeUserID != pair.assignee {
				t.Fatalf("lost concurrent update: observed_lock=%v ticket=%+v want title=%s status=%s assignee=%d", locked, got, wantTitle, pair.status, pair.assignee)
			}
		})
	}
}

func TestPostgresNotificationClaimsAndFencing(t *testing.T) {
	st, _, _ := postgresFixture(t)
	assertNotificationLeases(t, st)
	const n = 40
	for i := 0; i < n; i++ {
		if err := st.EnqueueNotification(7, 9, "ticket.comment", "ticket_comment", fmt.Sprint(i), nil); err != nil {
			t.Fatal(err)
		}
	}
	type result struct {
		jobs []model.NotificationJob
		err  error
	}
	results := make(chan result, 8)
	for i := 0; i < 8; i++ {
		go func() { jobs, err := st.ClaimNotificationJobs(10, time.Minute); results <- result{jobs, err} }()
	}
	seen := map[uint64]bool{}
	for i := 0; i < 8; i++ {
		got := <-results
		if got.err != nil {
			t.Fatal(got.err)
		}
		for _, job := range got.jobs {
			if seen[job.ID] {
				t.Fatalf("two workers claimed job %d", job.ID)
			}
			seen[job.ID] = true
		}
	}
	if len(seen) != n {
		t.Fatalf("claimed=%d want=%d", len(seen), n)
	}
}

func TestPostgresNotificationFailureRollsBack(t *testing.T) {
	st, _, _ := postgresFixture(t)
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
		{Model: &model.Ticket{}, Table: "ticket_tickets", TargetType: "ticket", TenantField: "tenant_id", SnapshotFields: []string{
			"ID", "TenantID", "TicketNo", "Title", "Description", "Status", "Priority", "Source", "CreatorUserID", "AssigneeUserID", "CustomerID", "ConversationPublicID", "IMVisitorID", "ContactName", "ContactPhone", "DueAt", "ResolvedAt", "ClosedAt", "ResolveNote", "CreatedAt", "UpdatedAt",
		}},
		{Model: &model.TicketEvent{}, Table: "ticket_events", TargetType: "ticket_event", TenantField: "tenant_id", SnapshotFields: []string{
			"ID", "TenantID", "TicketID", "Kind", "Content", "FromStatus", "ToStatus", "ByUserID", "CreatedAt",
		}},
	}}); err != nil {
		t.Fatal(err)
	}
	if !outbox.TransactionalEnabled() {
		t.Fatal("audit is not using transactional outbox")
	}
	ctx := sharedaudit.WithTenantID(sharedaudit.WithActor(context.Background(), "operator", "10"), 7)
	auditCount := func() int64 {
		var n int64
		if err := st.db.Table("public.outbox_events").Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	fail := true
	if err := st.db.Callback().Create().Before("gorm:create").Register("test:fail_outbox", func(tx *gorm.DB) {
		if fail && tx.Statement.Table == "ticket_notification_jobs" {
			tx.AddError(fmt.Errorf("injected notification failure"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTicket(ctx, 7, CreateTicketInput{Title: "rollback", CreatorUserID: 10, AssigneeUserID: 20}); err == nil {
		t.Fatal("lost notification reported success")
	}
	for _, m := range []any{&model.Ticket{}, &model.TicketEvent{}, &model.NotificationJob{}} {
		var n int64
		if err := st.db.Model(m).Count(&n).Error; err != nil || n != 0 {
			t.Fatalf("partial transaction %T rows=%d err=%v", m, n, err)
		}
	}
	if auditCount() != 0 {
		t.Fatal("failed creation committed audit outbox")
	}
	fail = false
	tk, err := st.CreateTicket(ctx, 7, CreateTicketInput{Title: "original", CreatorUserID: 10, AssigneeUserID: 10})
	if err != nil {
		t.Fatal(err)
	}
	beforeAudit := auditCount()
	if beforeAudit != 3 {
		t.Fatalf("creation audit count=%d want=3", beforeAudit)
	}
	fail = true
	if _, err := st.Assign(ctx, tk.ID, 7, 10, 20); err == nil {
		t.Fatal("assignment hid notification failure")
	}
	if _, err := st.AddComment(ctx, tk.ID, 7, 20, "must roll back"); err == nil {
		t.Fatal("comment hid notification failure")
	}
	got, err := st.GetTicket(tk.ID, 7)
	if err != nil || got.AssigneeUserID != 10 || got.Status != "open" {
		t.Fatalf("assignment partially committed: %+v %v", got, err)
	}
	events, err := st.ListEvents(tk.ID, 7)
	if err != nil || len(events) != 1 || auditCount() != beforeAudit {
		t.Fatalf("failed mutations left events/audit: %+v %v", events, err)
	}
	title := "edited"
	if _, err := st.UpdateTicket(ctx, tk.ID, 7, UpdateTicketInput{Title: &title, ByUserID: 10}); err != nil {
		t.Fatal(err)
	}
	var auditJob outbox.Event
	if err := st.db.Table("public.outbox_events").Where("subject = ?", "audit.log.update").Order("id DESC").First(&auditJob).Error; err != nil {
		t.Fatal(err)
	}
	var event auditevents.AuditEvent
	if err := json.Unmarshal(auditJob.Payload, &event); err != nil {
		t.Fatal(err)
	}
	if auditCount() != beforeAudit+2 || event.TenantID != 7 || event.ActorID != "10" || event.TargetType != "ticket" || event.TargetID != fmt.Sprint(tk.ID) || event.Before["title"] != "original" || event.After["title"] != "edited" {
		t.Fatalf("wrong audit before/after: %+v", event)
	}
}

func TestPostgresEscalationSelectsEligibleTicketsBeforeLimit(t *testing.T) {
	st, _, _ := postgresFixture(t)
	checkEscalationBeyondFirstPage(t, st)
}

func TestPostgresEscalationRechecksSelectedTickets(t *testing.T) {
	st, _, _ := postgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := st.UpsertSLAPolicy(8, model.TicketSLAPolicy{
		Priority: model.PriorityUrgent, Enabled: true, ResolutionMinutes: 60, EscalateToUserID: 99,
	})
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	candidates := make([]model.Ticket, 3)
	for i := range candidates {
		tk, err := st.CreateTicket(ctx, 8, CreateTicketInput{Title: "Overdue", CreatorUserID: 5, Priority: model.PriorityUrgent, DueAt: &past})
		if err != nil {
			t.Fatal(err)
		}
		candidates[i] = *tk
	}
	// Both scans must return the same three candidates before either worker can mutate them.
	scanned := make(chan struct{}, 2)
	resume := make(chan struct{})
	var release sync.Once
	unblock := func() { release.Do(func() { close(resume) }) }
	defer unblock()
	if err := st.db.Callback().Query().After("gorm:query").Register("test:pause_escalation_candidates", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*[]model.Ticket); !ok || tx.Statement.Context.Value(writerKey{}) != "scan" {
			return
		}
		scanned <- struct{}{}
		select {
		case <-resume:
		case <-ctx.Done():
		}
	}); err != nil {
		t.Fatal(err)
	}
	type result struct {
		count int
		err   error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			n, err := st.EscalateOverdueTickets(context.WithValue(ctx, writerKey{}, "scan"), 50)
			results <- result{n, err}
		}()
	}
	for range 2 {
		select {
		case <-scanned:
		case <-ctx.Done():
			t.Fatal("scans timed out")
		}
	}
	if err := st.db.Model(&candidates[0]).Update("status", model.StatusClosed).Error; err != nil {
		t.Fatal(err)
	}
	if err := st.db.Model(&candidates[1]).Update("due_at", time.Now().Add(time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	unblock()
	var total int
	for range 2 {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		total += result.count
	}
	if total != 1 {
		t.Fatalf("escalated %d, want 1", total)
	}
	for i, candidate := range candidates {
		tk, err := st.GetTicket(candidate.ID, 8)
		if err != nil || (tk.EscalatedAt != nil) != (i == 2) {
			t.Fatalf("ticket %d: %+v, %v", i, tk, err)
		}
	}
	for _, check := range []struct {
		q     *gorm.DB
		label string
	}{
		{st.db.Model(&model.TicketEvent{}).Where("tenant_id = ? AND kind = ?", 8, model.EventEscalated), "events"},
		{st.db.Model(&model.NotificationJob{}).Where("tenant_id = ? AND user_id = ?", 8, 99), "notifications"},
	} {
		var count int64
		if err := check.q.Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("%s=%d, %v", check.label, count, err)
		}
	}
}
