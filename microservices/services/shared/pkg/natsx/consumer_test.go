package natsx

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/nats-io/nats.go"
	"go.uber.org/zap"
)

func TestMain(m *testing.M) {
	logger.Logger = zap.NewNop()
	os.Exit(m.Run())
}

func TestConsumerProcessesMessage(t *testing.T) {
	nc, js, name := setupJetStream(t)
	subject := "test." + name
	addTestStream(t, js, name, subject)
	var processed atomic.Int32
	startTestConsumer(t, nc, ConsumerConfig{
		StreamName: name, Subject: subject, ConsumerName: name + "_consumer",
		MaxDeliver: 3, AckWait: 5 * time.Second,
		ProcessFunc: func(ctx context.Context, data []byte, meta *MsgMeta) error {
			processed.Add(1)
			return nil
		},
	})
	if _, err := js.Publish(subject, []byte(`{"action":"test"}`)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if processed.Load() == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("processed = %d, want 1", processed.Load())
}

func TestConsumerDLQ(t *testing.T) {
	nc, js, name := setupJetStream(t)
	subject := "test." + name
	dlqSubject := "dlq." + subject
	addTestStream(t, js, name, subject)
	addTestStream(t, js, name+"_dlq", dlqSubject)
	var attempts atomic.Int32
	startTestConsumer(t, nc, ConsumerConfig{
		StreamName: name, Subject: subject, ConsumerName: name + "_consumer",
		MaxDeliver: 2, AckWait: time.Second, DLQ: true, DLQSubject: dlqSubject,
		ProcessFunc: func(ctx context.Context, data []byte, meta *MsgMeta) error {
			attempts.Add(1)
			return errors.New("permanent failure")
		},
	})
	if _, err := js.Publish(subject, []byte(`{"action":"fail"}`)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		info, err := js.StreamInfo(name + "_dlq")
		if err != nil {
			t.Fatal(err)
		}
		if info.State.Msgs == 1 {
			if attempts.Load() != 2 {
				t.Fatalf("attempts = %d, want 2", attempts.Load())
			}
			msg, err := js.GetMsg(name+"_dlq", info.State.FirstSeq)
			if err != nil || string(msg.Data) != `{"action":"fail"}` {
				t.Fatalf("DLQ payload mismatch: msg=%v err=%v", msg, err)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("DLQ did not receive failed message at delivery limit; attempts=%d", attempts.Load())
}

func TestConsumerShortAckWaitHasLiveContext(t *testing.T) {
	for _, ackWait := range []time.Duration{time.Second, 2 * time.Second} {
		t.Run(ackWait.String(), func(t *testing.T) {
			nc, js, name := setupJetStream(t)
			subject := "test." + name
			addTestStream(t, js, name, subject)
			result := make(chan error, 1)
			startTestConsumer(t, nc, ConsumerConfig{
				StreamName: name, Subject: subject, ConsumerName: name + "_consumer",
				MaxDeliver: 1, AckWait: ackWait,
				ProcessFunc: func(ctx context.Context, data []byte, meta *MsgMeta) error {
					result <- ctx.Err()
					return ctx.Err()
				},
			})
			if _, err := js.Publish(subject, []byte("test")); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-result:
				if err != nil {
					t.Fatalf("processing context already expired with AckWait=%s: %v", ackWait, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("message was not processed")
			}
		})
	}
}

func TestConsumerCleanupCancelsProcessing(t *testing.T) {
	nc, js, name := setupJetStream(t)
	subject := "test." + name
	addTestStream(t, js, name, subject)
	entered, finished := make(chan struct{}), make(chan struct{})
	cleanup := startTestConsumer(t, nc, ConsumerConfig{
		StreamName: name, Subject: subject, ConsumerName: name + "_consumer",
		MaxDeliver: 1, AckWait: 10 * time.Second,
		ProcessFunc: func(ctx context.Context, data []byte, meta *MsgMeta) error {
			close(entered)
			<-ctx.Done()
			close(finished)
			return ctx.Err()
		},
	})
	if _, err := js.Publish(subject, []byte("test")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("message was not processed")
	}
	cleanup()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("consumer cleanup did not cancel processing")
	}
	cleanup() // cleanup remains safe when called more than once.
}

type failedDLQPublisher struct {
	nats.JetStreamContext
	calls int
}

func (p *failedDLQPublisher) Publish(string, []byte, ...nats.PubOpt) (*nats.PubAck, error) {
	p.calls++
	return nil, errors.New("injected DLQ publication failure")
}

func TestConsumerDLQFailureDoesNotAcknowledgeSource(t *testing.T) {
	nc, js, name := setupJetStream(t)
	subject := "test." + name
	addTestStream(t, js, name, subject)
	consumer := name + "_consumer"
	sub, err := js.PullSubscribe(subject, consumer, nats.BindStream(name), nats.MaxDeliver(1), nats.AckWait(10*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sub.Unsubscribe() })
	if _, err := js.Publish(subject, []byte("preserve me")); err != nil {
		t.Fatal(err)
	}
	messages, err := sub.Fetch(1, nats.MaxWait(5*time.Second))
	if err != nil || len(messages) != 1 {
		t.Fatalf("fetch: count=%d err=%v", len(messages), err)
	}
	publisher := &failedDLQPublisher{JetStreamContext: js}
	processMsg(context.Background(), messages[0], ConsumerConfig{
		MaxDeliver: 1, AckWait: 10 * time.Second, DLQ: true, DLQSubject: "dlq." + subject,
		ProcessFunc: func(context.Context, []byte, *MsgMeta) error { return errors.New("processing failure") },
	}, publisher)
	if publisher.calls != 1 {
		t.Fatalf("DLQ publish attempts=%d, want 1", publisher.calls)
	}
	if err := nc.Flush(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		info, err := js.ConsumerInfo(name, consumer)
		if err != nil {
			t.Fatal(err)
		}
		if info.NumAckPending != 1 || info.AckFloor.Stream != 0 {
			t.Fatalf("failed DLQ publish acknowledged source: pending=%d ack_floor=%d", info.NumAckPending, info.AckFloor.Stream)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func setupJetStream(t *testing.T) (*nats.Conn, nats.JetStreamContext, string) {
	t.Helper()
	url := os.Getenv("NATS_TEST_URL")
	if url == "" {
		t.Skip("set NATS_TEST_URL to an isolated JetStream server")
	}
	nc, err := nats.Connect(url, nats.Timeout(3*time.Second))
	if err != nil {
		t.Fatalf("configured test NATS unavailable: %v", err)
	}
	t.Cleanup(nc.Close)
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	return nc, js, "test_" + rand.Text()
}

func addTestStream(t *testing.T, js nats.JetStreamContext, name, subject string) {
	t.Helper()
	if _, err := js.AddStream(&nats.StreamConfig{Name: name, Subjects: []string{subject}, Storage: nats.MemoryStorage}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := js.DeleteStream(name); err != nil && !errors.Is(err, nats.ErrStreamNotFound) {
			t.Errorf("remove owned stream %s: %v", name, err)
		}
	})
}

func startTestConsumer(t *testing.T, nc *nats.Conn, cfg ConsumerConfig) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cleanup, err := StartConsumer(ctx, nc.ConnectedUrl(), cfg)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); cleanup() })
	return cleanup
}
