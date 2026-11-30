package store

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/go-admin-kit/services/ticket/internal/model"
	"gorm.io/gorm"
)

func TestNotificationLeasesFenceStaleWorkers(t *testing.T) {
	assertNotificationLeases(t, openTest(t))
}

func assertNotificationLeases(t *testing.T, st *Store) {
	t.Helper()
	for _, tenant := range []uint64{7, 8} {
		if err := st.EnqueueNotification(tenant, 9, "ticket.assigned", "ticket_assignment", "1", nil); err != nil {
			t.Fatal(err)
		}
	}
	claim := func() model.NotificationJob {
		t.Helper()
		jobs, err := st.ClaimNotificationJobs(1, time.Minute)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("claim=%+v err=%v", jobs, err)
		}
		return jobs[0]
	}
	a, b := claim(), claim()
	if a.ID == b.ID || a.TenantID == b.TenantID {
		t.Fatalf("lease or tenant dedupe collision: %+v %+v", a, b)
	}
	if got, err := st.ClaimNotificationJobs(10, time.Minute); err != nil || len(got) != 0 {
		t.Fatalf("active leases reclaimed=%+v %v", got, err)
	}
	if err := st.db.Model(&model.NotificationJob{}).Where("id = ?", a.ID).Update("next_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	fresh := claim()
	if fresh.ID != a.ID || fresh.NextAt.Equal(a.NextAt) {
		t.Fatalf("new lease=%+v previous=%+v", fresh, a)
	}
	if err := st.FinishNotificationJob(a); !errors.Is(err, ErrNotificationLeaseLost) {
		t.Fatalf("stale finish=%v", err)
	}
	if err := st.RetryNotificationJob(a, 8, "stale failure"); !errors.Is(err, ErrNotificationLeaseLost) {
		t.Fatalf("stale retry=%v", err)
	}
	if err := st.FinishNotificationJob(fresh); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishNotificationJob(fresh); !errors.Is(err, ErrNotificationLeaseLost) {
		t.Fatalf("duplicate finish=%v", err)
	}
	if err := st.RetryNotificationJob(b, 1, "A"+strings.Repeat("错", 600)); err != nil {
		t.Fatal(err)
	}
	var got model.NotificationJob
	if err := st.db.First(&got, b.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != "dead" || got.Attempts != 1 || !utf8.ValidString(got.LastError) || len([]rune(got.LastError)) != 480 {
		t.Fatalf("dead state=%+v", got)
	}
	if err := st.FinishNotificationJob(b); !errors.Is(err, ErrNotificationLeaseLost) {
		t.Fatalf("stale worker deleted dead job: %v", err)
	}
}

func TestFailedClaimDoesNotReturnJobs(t *testing.T) {
	st := openTest(t)
	if err := st.EnqueueNotification(7, 9, "ticket.assigned", "ticket_assignment", "1", nil); err != nil {
		t.Fatal(err)
	}
	injected := errors.New("injected lease write failure")
	if err := st.db.Callback().Update().Before("gorm:update").Register("test:fail_claim", func(tx *gorm.DB) { tx.AddError(injected) }); err != nil {
		t.Fatal(err)
	}
	jobs, err := st.ClaimNotificationJobs(1, time.Minute)
	if !errors.Is(err, injected) || len(jobs) != 0 {
		t.Fatalf("failed claim exposed deliverable jobs=%+v err=%v", jobs, err)
	}
}
