package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/go-admin-kit/services/ticket/internal/model"
	"gorm.io/gorm"
)

func TestMutationEventFailureRollsBack(t *testing.T) {
	for _, op := range []string{"edit", "status", "assign"} {
		t.Run(op, func(t *testing.T) {
			st := openTest(t)
			tk, err := st.CreateTicket(context.Background(), 7, CreateTicketInput{Title: "original", CreatorUserID: 10})
			if err != nil {
				t.Fatal(err)
			}
			before, err := st.GetTicket(tk.ID, 7)
			if err != nil {
				t.Fatal(err)
			}
			injected := errors.New("injected event failure")
			if err := st.db.Callback().Create().Before("gorm:create").Register("test:fail_event", func(tx *gorm.DB) {
				if tx.Statement.Table == "ticket_events" {
					tx.AddError(injected)
				}
			}); err != nil {
				t.Fatal(err)
			}
			switch op {
			case "edit":
				title := "changed"
				_, err = st.UpdateTicket(context.Background(), tk.ID, 7, UpdateTicketInput{Title: &title, ByUserID: 10})
			case "status":
				_, err = st.ChangeStatus(context.Background(), tk.ID, 7, 10, "resolved", "done")
			case "assign":
				_, err = st.Assign(context.Background(), tk.ID, 7, 10, 20)
			}
			if !errors.Is(err, injected) {
				t.Fatalf("mutation error=%v", err)
			}
			after, err := st.GetTicket(tk.ID, 7)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("partial mutation: before=%+v after=%+v err=%v", before, after, err)
			}
			var n int64
			if err := st.db.Model(&model.NotificationJob{}).Count(&n).Error; err != nil || n != 0 {
				t.Fatalf("orphan notification=%d err=%v", n, err)
			}
		})
	}
}

func TestCanceledNoopMutationsDoNotSucceed(t *testing.T) {
	st := openTest(t)
	tk, err := st.CreateTicket(context.Background(), 7, CreateTicketInput{Title: "original", CreatorUserID: 10})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, op := range []string{"edit", "status", "assign"} {
		t.Run(op, func(t *testing.T) {
			switch op {
			case "edit":
				_, err = st.UpdateTicket(ctx, tk.ID, 7, UpdateTicketInput{})
			case "status":
				_, err = st.ChangeStatus(ctx, tk.ID, 7, 10, "open", "")
			case "assign":
				_, err = st.Assign(ctx, tk.ID, 7, 10, 10)
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled mutation returned %v", err)
			}
		})
	}
}

func TestSLAScansSelectActiveDeadlinesAcrossTenants(t *testing.T) {
	st := openTest(t)
	past, soon, later := time.Now().Add(-time.Hour), time.Now().Add(time.Hour), time.Now().Add(8*time.Hour)
	fixtures := []model.Ticket{
		{TenantID: 7, Title: "overdue", Status: "open", DueAt: &past},
		{TenantID: 8, Title: "soon", Status: "in_progress", DueAt: &soon},
		{TenantID: 7, Title: "closed", Status: "closed", DueAt: &past},
		{TenantID: 7, Title: "resolved", Status: "resolved", DueAt: &soon},
		{TenantID: 7, Title: "later", Status: "open", DueAt: &later},
		{TenantID: 7, Title: "no deadline", Status: "open"},
	}
	if err := st.db.Create(&fixtures).Error; err != nil {
		t.Fatal(err)
	}
	late, err := st.ListOverdueForNotify(100)
	if err != nil || len(late) != 1 || late[0].Title != "overdue" || late[0].TenantID != 7 {
		t.Fatalf("late=%+v err=%v", late, err)
	}
	warn, err := st.ListDueSoonForNotify(4, 100)
	if err != nil || len(warn) != 1 || warn[0].Title != "soon" || warn[0].TenantID != 8 {
		t.Fatalf("warn=%+v err=%v", warn, err)
	}
}
