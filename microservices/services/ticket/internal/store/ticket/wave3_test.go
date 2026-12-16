package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/ticket/internal/model"
	"gorm.io/gorm"
)

func openWave3TicketStore(t *testing.T) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	st, err := NewWithDB(db)
	if err != nil {
		t.Fatalf("NewWithDB: %v", err)
	}
	return st
}

func TestAddBusinessMinutes(t *testing.T) {
	// Friday 17:00 + 120 business minutes => Monday 10:00 (1h left Fri + 1h Mon).
	fri := time.Date(2026, 12, 11, 17, 0, 0, 0, time.UTC)
	got := AddBusinessMinutes(fri, 120, true)
	want := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("AddBusinessMinutes(fri 17:00, 120) = %v, want %v", got, want)
	}
}

func TestWave3SLARoutingInternalNoteAndEscalation(t *testing.T) {
	st := openWave3TicketStore(t)
	ctx := context.Background()

	// 1. Configure tenant DB SLA policy with escalation target #99.
	_, err := st.UpsertSLAPolicy(1, model.TicketSLAPolicy{
		Priority:          model.PriorityUrgent,
		FRTMinutes:        10,
		ResolutionMinutes: 30,
		EscalateToUserID:  99,
		Enabled:           true,
	})
	if err != nil {
		t.Fatalf("UpsertSLAPolicy: %v", err)
	}

	// 2. Configure auto-routing rule for billing keyword -> user #42.
	_, err = st.CreateRoutingRule(1, model.TicketRoutingRule{
		Name:            "计费紧急单",
		PriorityFilter:  model.PriorityUrgent,
		KeywordContains: "发票",
		AssignUserID:    42,
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("CreateRoutingRule: %v", err)
	}

	// 3. Create unassigned urgent ticket -> auto-routed to #42 & FRT/DueAt set.
	tk, err := st.CreateTicket(ctx, 1, CreateTicketInput{
		Title:         "紧急：发票开具异常",
		Priority:      model.PriorityUrgent,
		Category:      "billing",
		CreatorUserID: 7,
	})
	if err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	if tk.AssigneeUserID != 42 || tk.Status != model.StatusInProgress {
		t.Fatalf("auto-routing failed: assignee=%d status=%s", tk.AssigneeUserID, tk.Status)
	}
	if tk.FirstResponseDueAt == nil || tk.DueAt == nil {
		t.Fatalf("expected FRT and DueAt from DB SLA policy")
	}

	// 4. Internal note must NOT stamp FirstResponseAt.
	evInt, err := st.AddCommentWithOptions(ctx, tk.ID, 1, 42, "内部排查中", true, nil)
	if err != nil || !evInt.IsInternal {
		t.Fatalf("internal comment failed: ev=%+v err=%v", evInt, err)
	}
	loaded, _ := st.GetTicket(tk.ID, 1)
	if loaded.FirstResponseAt != nil {
		t.Fatalf("internal note should not set FirstResponseAt")
	}

	// 5. Public comment with attachment stamps FirstResponseAt.
	evPub, err := st.AddCommentWithOptions(ctx, tk.ID, 1, 42, "已重开发票，请查收附件", false, []model.TicketAttachment{
		{Name: "invoice.pdf", URL: "/api/v1/files/10/download", Size: 2048},
	})
	if err != nil || evPub.IsInternal || !strings.Contains(evPub.AttachmentsJSON, "invoice.pdf") {
		t.Fatalf("public comment with attachment failed: ev=%+v err=%v", evPub, err)
	}
	loaded, _ = st.GetTicket(tk.ID, 1)
	if loaded.FirstResponseAt == nil {
		t.Fatalf("public reply should stamp FirstResponseAt")
	}

	// 6. Force overdue and trigger escalation -> escalated to user #99.
	past := time.Now().Add(-10 * time.Minute)
	if err := st.DB().Model(&model.Ticket{}).Where("id = ?", tk.ID).Update("due_at", past).Error; err != nil {
		t.Fatalf("force overdue: %v", err)
	}
	n, err := st.EscalateOverdueTickets(ctx, 10)
	if err != nil || n != 1 {
		t.Fatalf("EscalateOverdueTickets() = (%d, %v), want (1, nil)", n, err)
	}
	loaded, _ = st.GetTicket(tk.ID, 1)
	if loaded.EscalatedAt == nil || loaded.EscalatedToUserID != 99 || loaded.AssigneeUserID != 99 {
		t.Fatalf("expected ticket escalated to #99, got %+v", loaded)
	}
}

func TestEscalationSelectsEligibleTicketsBeforeLimit(t *testing.T) {
	checkEscalationBeyondFirstPage(t, openWave3TicketStore(t))
}

func checkEscalationBeyondFirstPage(t *testing.T, st *Store) {
	t.Helper()
	ctx := context.Background()
	_, err := st.UpsertSLAPolicy(22, model.TicketSLAPolicy{
		Priority: model.PriorityUrgent, Enabled: true, ResolutionMinutes: 60, EscalateToUserID: 99,
	})
	if err != nil {
		t.Fatal(err)
	}
	older := time.Now().Add(-2 * time.Hour)
	for i := 0; i < 50; i++ {
		if _, err := st.CreateTicket(ctx, 11, CreateTicketInput{Title: "No escalation owner", CreatorUserID: 7, DueAt: &older}); err != nil {
			t.Fatal(err)
		}
	}
	due := older.Add(time.Hour)
	target, err := st.CreateTicket(ctx, 22, CreateTicketInput{Title: "Eligible ticket", CreatorUserID: 9, Priority: model.PriorityUrgent, DueAt: &due})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{1, 0, 0} {
		n, err := st.EscalateOverdueTickets(ctx, 50)
		if n != want || err != nil {
			t.Fatalf("escalated %d, want %d, err=%v", n, want, err)
		}
	}
	target, err = st.GetTicket(target.ID, 22)
	if err != nil || target.EscalatedAt == nil || target.AssigneeUserID != 99 {
		t.Fatalf("ticket after escalation: %+v, %v", target, err)
	}
	var events, notifications int64
	if err := st.db.Model(&model.TicketEvent{}).Where("ticket_id = ? AND kind = ?", target.ID, model.EventEscalated).Count(&events).Error; err != nil {
		t.Fatal(err)
	}
	if err := st.db.Model(&model.NotificationJob{}).Where("tenant_id = ? AND user_id = ?", 22, 99).Count(&notifications).Error; err != nil {
		t.Fatal(err)
	}
	if events != 1 || notifications != 1 {
		t.Fatalf("escalation events=%d, notifications=%d", events, notifications)
	}
}
