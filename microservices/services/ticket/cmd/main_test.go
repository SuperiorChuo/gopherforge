package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/shared/pkg/notifyclient"
	"github.com/go-admin-kit/services/ticket/internal/model"
	store "github.com/go-admin-kit/services/ticket/internal/store/ticket"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type sendFunc func(context.Context, notifyclient.SendInput) (*notifyclient.SendResult, error)

func (f sendFunc) Send(ctx context.Context, in notifyclient.SendInput) (*notifyclient.SendResult, error) {
	return f(ctx, in)
}

func workerFixture(t *testing.T) *store.Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "outbox.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	st, err := store.NewWithDB(db)
	if err != nil {
		t.Fatal(err)
	}
	return st
}
func enqueue(t *testing.T, st *store.Store, ref string) {
	t.Helper()
	if err := st.EnqueueNotification(7, 20, "ticket.assigned", "ticket_assignment", ref, map[string]string{"ticket_id": "42", "title": "work"}); err != nil {
		t.Fatal(err)
	}
}
func pendingJob(t *testing.T, st *store.Store) model.NotificationJob {
	t.Helper()
	var job model.NotificationJob
	if err := st.DB().First(&job).Error; err != nil {
		t.Fatal(err)
	}
	return job
}
func jobCount(t *testing.T, st *store.Store) int64 {
	t.Helper()
	var n int64
	if err := st.DB().Model(&model.NotificationJob{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestOutboxRetriesWithStableIdentityThenFinishes(t *testing.T) {
	st := workerFixture(t)
	enqueue(t, st, "123")
	var calls []notifyclient.SendInput
	fail := true
	sender := sendFunc(func(ctx context.Context, in notifyclient.SendInput) (*notifyclient.SendResult, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 30*time.Second {
			t.Fatal("delivery is not bounded below its lease")
		}
		calls = append(calls, in)
		if fail {
			return nil, errors.New("notify unavailable")
		}
		return &notifyclient.SendResult{Skipped: 1}, nil // receiver may have accepted a timed-out first attempt
	})
	if err := processNotificationOutboxOnce(context.Background(), st, sender); err != nil {
		t.Fatal(err)
	}
	job := pendingJob(t, st)
	if job.Attempts != 1 || job.Status != "pending" || job.LastError != "notify unavailable" || !job.NextAt.After(time.Now()) || len(calls) != 1 {
		t.Fatalf("retry=%+v calls=%d", job, len(calls))
	}
	if err := processNotificationOutboxOnce(context.Background(), st, sender); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 {
		t.Fatal("retried before backoff elapsed")
	}
	fail = false
	if err := st.DB().Model(&job).Update("next_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if err := processNotificationOutboxOnce(context.Background(), st, sender); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || !reflect.DeepEqual(calls[0], calls[1]) || calls[1].TenantID != 7 || calls[1].UserID != 20 || calls[1].Vars["ticket_id"] != "42" || jobCount(t, st) != 0 {
		t.Fatalf("identity/completion mismatch: %+v", calls)
	}
	if err := processNotificationOutboxOnce(context.Background(), st, sender); err != nil || len(calls) != 2 {
		t.Fatalf("duplicate delivery: calls=%d err=%v", len(calls), err)
	}
}

func TestOutboxPoisonAndExhaustedJobsStopRetrying(t *testing.T) {
	for _, poison := range []bool{false, true} {
		t.Run(fmt.Sprint(poison), func(t *testing.T) {
			st := workerFixture(t)
			enqueue(t, st, "1")
			job := pendingJob(t, st)
			updates := map[string]any{"attempts": 7}
			if poison {
				updates["vars_json"] = []byte(`["not a vars object"]`)
			}
			if err := st.DB().Model(&job).Updates(updates).Error; err != nil {
				t.Fatal(err)
			}
			calls := 0
			sender := sendFunc(func(context.Context, notifyclient.SendInput) (*notifyclient.SendResult, error) {
				calls++
				return nil, errors.New("still unavailable")
			})
			if err := processNotificationOutboxOnce(context.Background(), st, sender); err != nil {
				t.Fatal(err)
			}
			got := pendingJob(t, st)
			if got.Attempts != 8 || got.Status != "dead" || got.LastError == "" || (poison && calls != 0) || (!poison && calls != 1) {
				t.Fatalf("dead state=%+v calls=%d", got, calls)
			}
			if err := st.DB().Model(&job).Update("next_at", time.Now().Add(-time.Minute)).Error; err != nil {
				t.Fatal(err)
			}
			if err := processNotificationOutboxOnce(context.Background(), st, sender); err != nil {
				t.Fatal(err)
			}
			if got2 := pendingJob(t, st); got2.Attempts != 8 {
				t.Fatalf("dead job retried: %+v", got2)
			}
		})
	}
}

func TestOutboxLeasesJustInTimeAndHonorsCancellation(t *testing.T) {
	st := workerFixture(t)
	for _, ref := range []string{"1", "2", "3"} {
		enqueue(t, st, ref)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	sender := sendFunc(func(context.Context, notifyclient.SendInput) (*notifyclient.SendResult, error) {
		calls++
		var leased int64
		if err := st.DB().Model(&model.NotificationJob{}).Where("next_at > ?", time.Now()).Count(&leased).Error; err != nil {
			t.Fatal(err)
		}
		if leased != 1 {
			t.Fatalf("leased=%d want=1 (unsent jobs must stay claimable)", leased)
		}
		cancel()
		return &notifyclient.SendResult{Created: 1}, nil
	})
	if err := processNotificationOutboxOnce(ctx, st, sender); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
	if calls != 1 || jobCount(t, st) != 2 {
		t.Fatalf("calls=%d remaining=%d", calls, jobCount(t, st))
	}
	remaining, err := st.ClaimNotificationJobs(10, time.Minute)
	if err != nil || len(remaining) != 2 {
		t.Fatalf("untouched jobs leased early: %+v %v", remaining, err)
	}
}

func TestOutboxDoesNotHideAcknowledgementFailures(t *testing.T) {
	st := workerFixture(t)
	enqueue(t, st, "1")
	injected := errors.New("injected completion failure")
	if err := st.DB().Callback().Delete().Before("gorm:delete").Register("test:ack_failure", func(tx *gorm.DB) { tx.AddError(injected) }); err != nil {
		t.Fatal(err)
	}
	sender := sendFunc(func(context.Context, notifyclient.SendInput) (*notifyclient.SendResult, error) {
		return &notifyclient.SendResult{Created: 1}, nil
	})
	if err := processNotificationOutboxOnce(context.Background(), st, sender); !errors.Is(err, injected) {
		t.Fatalf("ack error hidden: %v", err)
	}
	if jobCount(t, st) != 1 {
		t.Fatal("failed acknowledgement lost job")
	}
}

func TestOutboxRejectsStaleSenderResult(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprint("send_failed=", failed), func(t *testing.T) {
			st := workerFixture(t)
			enqueue(t, st, "stale")
			var replacement model.NotificationJob
			sender := sendFunc(func(context.Context, notifyclient.SendInput) (*notifyclient.SendResult, error) {
				// The send is still in progress when another worker reclaims it.
				if err := st.DB().Model(&model.NotificationJob{}).Where("ref_id = ?", "stale").Update("next_at", time.Now().Add(-time.Second)).Error; err != nil {
					t.Fatal(err)
				}
				claimed, err := st.ClaimNotificationJobs(1, 2*time.Minute)
				if err != nil || len(claimed) != 1 {
					t.Fatalf("replacement claim=%v err=%v", claimed, err)
				}
				replacement = claimed[0]
				if failed {
					return nil, errors.New("late network failure")
				}
				return &notifyclient.SendResult{Created: 1}, nil
			})
			if err := processNotificationOutboxOnce(context.Background(), st, sender); !errors.Is(err, store.ErrNotificationLeaseLost) {
				t.Fatalf("stale result error=%v", err)
			}
			got := pendingJob(t, st)
			if jobCount(t, st) != 1 || !got.NextAt.Equal(replacement.NextAt) || got.Attempts != replacement.Attempts || got.Status != replacement.Status || got.LastError != replacement.LastError {
				t.Fatalf("stale sender overwrote replacement: %+v", got)
			}
			if err := st.FinishNotificationJob(replacement); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTicketNotificationRecipient(t *testing.T) {
	for _, tc := range []struct{ assignee, creator, want uint64 }{{20, 10, 20}, {0, 10, 10}, {0, 0, 0}} {
		if got := ticketNotifyUser(&model.Ticket{AssigneeUserID: tc.assignee, CreatorUserID: tc.creator}); got != tc.want {
			t.Fatalf("recipient=%d want=%d", got, tc.want)
		}
	}
}
