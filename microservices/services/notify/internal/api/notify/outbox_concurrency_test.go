package api

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-admin-kit/services/notify/internal/channel"
)

// Exercise the actual check/send/close operations, not a sequential shutdown
// imitation. Recovery keeps the negative-control panic visible as a test failure.
func TestOutboxConcurrentShutdownAndEnqueue(t *testing.T) {
	for round := 0; round < 100; round++ {
		o := &Outbox{jobs: make(chan outboxJob, 64)}
		start := make(chan struct{})
		panics := make(chan any, 32)
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() {
					if p := recover(); p != nil {
						panics <- p
					}
				}()
				<-start
				o.Enqueue(outboxJob{channels: []string{"sms"}})
			}()
		}
		close(start)
		if err := o.Shutdown(context.Background()); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		close(panics)
		for p := range panics {
			t.Errorf("shutdown raced with enqueue: %v", p)
		}
		if t.Failed() {
			return
		}
		if o.Enqueue(outboxJob{channels: []string{"sms"}}) {
			t.Fatal("accepted after shutdown")
		}
	}
}

func TestOutboxAcceptedJobsDrainDuringConcurrentShutdown(t *testing.T) {
	gate := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate) }) }
	defer release()
	sender := &blockingEmail{start: gate}
	srv, _ := newOutboxServer(t, 1, sender, OutboxOptions{Workers: 4, QueueSize: 64})
	var accepted atomic.Int64
	enqueue := func(i int) {
		if srv.Outbox.Enqueue(outboxJob{tenantID: 1, userID: 1, code: "drain", refID: fmt.Sprint(i), channels: []string{"email"}, contact: channel.Contact{Email: "test@example.invalid"}}) {
			accepted.Add(1)
		}
	}
	for i := 0; i < 8; i++ {
		enqueue(i)
	}
	if accepted.Load() != 8 {
		t.Fatal("initial jobs not accepted")
	}
	start := make(chan struct{})
	var producers sync.WaitGroup
	for i := 8; i < 40; i++ {
		producers.Add(1)
		go func(i int) { defer producers.Done(); <-start; enqueue(i) }(i)
	}
	shutdown := make(chan error, 1)
	go func() { <-start; shutdown <- srv.Outbox.Shutdown(context.Background()) }()
	close(start)
	producers.Wait()
	release()
	if err := <-shutdown; err != nil {
		t.Fatal(err)
	}
	logs, err := srv.Store.ListDeliveryLogs(1, 1, 100)
	if err != nil || sender.sent.Load() != accepted.Load() || srv.Outbox.enqueued.Load() != uint64(accepted.Load()) || int64(len(logs)) != accepted.Load() {
		t.Fatalf("drain lost accepted jobs: accepted=%d sent=%d logs=%d err=%v", accepted.Load(), sender.sent.Load(), len(logs), err)
	}
	for _, log := range logs {
		if log.Status != "sent" {
			t.Fatalf("drain result=%+v", log)
		}
	}
}

type deadlineEmail struct{ started, release chan struct{} }

func (*deadlineEmail) Enabled() bool { return true }
func (*deadlineEmail) Name() string  { return "deadline-test" }
func (s *deadlineEmail) Send(ctx context.Context, _ string, _ channel.Payload) error {
	close(s.started)
	<-s.release // first Shutdown must observe an unfinished worker
	<-ctx.Done()
	return ctx.Err()
}

func TestOutboxDeadlineAndRepeatedShutdownPreserveFailureLog(t *testing.T) {
	sender := &deadlineEmail{started: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	release := func() { once.Do(func() { close(sender.release) }) }
	defer release()
	srv, _ := newOutboxServer(t, 1, sender, OutboxOptions{Workers: 1, QueueSize: 1, Timeout: 100 * time.Millisecond})
	job := outboxJob{tenantID: 1, userID: 1, code: "deadline", refType: "test", refID: "deadline", channels: []string{"email"}, contact: channel.Contact{Email: "test@example.invalid"}}
	if !srv.Outbox.Enqueue(job) {
		t.Fatal("queue rejected")
	}
	select {
	case <-sender.started:
	case <-time.After(time.Second):
		t.Fatal("worker did not start")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := srv.Outbox.Shutdown(ctx); err != context.Canceled {
		t.Fatalf("shutdown err=%v", err)
	}
	release()
	if err := srv.Outbox.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	logs, err := srv.Store.ListDeliveryLogs(1, 1, 20)
	if err != nil || len(logs) != 1 || logs[0].Status != "failed" || logs[0].Detail != context.DeadlineExceeded.Error() || logs[0].RefID != "deadline" {
		t.Fatalf("failed delivery log=%+v err=%v", logs, err)
	}
	if got := srv.Outbox.enqueued.Load(); got != 1 {
		t.Fatal(fmt.Sprint("enqueued=", got))
	}
}
