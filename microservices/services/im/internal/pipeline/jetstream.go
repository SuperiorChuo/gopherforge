package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	MessageStreamName = "IM_MESSAGES"
	EventStreamName   = "IM_EVENTS"
	MessageShardCount = 16
	defaultBatchSize  = 100
	defaultFlushWait  = 50 * time.Millisecond
)

// MessageShardSubject returns the deterministic conversation-hashed JetStream subject (`im.msg.<0..15>`).
func MessageShardSubject(convID uint64) string {
	return fmt.Sprintf("im.msg.%d", convID%MessageShardCount)
}

// EventSubject returns the domain analytics/search JetStream subject (`im.evt.<type>`).
func EventSubject(eventType string) string {
	return "im.evt." + eventType
}

// StreamBackend abstracts the durable message & event log (NATS JetStream in production,
// MemoryStreamBackend in unit/integration tests).
type StreamBackend interface {
	PublishMessage(ctx context.Context, convID uint64, payload []byte) error
	PublishEvent(ctx context.Context, eventType string, payload []byte) error
	StartBatchConsumer(ctx context.Context, batchSize int, flushInterval time.Duration, handler func(context.Context, [][]byte) error) (stop func(), err error)
	Close()
}

// ---------- Production NATS JetStream Backend ----------

// JetStreamConfig controls stream provisioning and durability.
type JetStreamConfig struct {
	Replicas int // 1 for single-node dev, 3 for R3 production cluster
}

// NATSJetStreamBackend persists IM messages and analytics events onto NATS JetStream streams.
type NATSJetStreamBackend struct {
	nc *nats.Conn
	js jetstream.JetStream
}

// NewNATSJetStreamBackend provisions IM_MESSAGES (sharded im.msg.*) and IM_EVENTS (im.evt.*) on nc.
func NewNATSJetStreamBackend(ctx context.Context, nc *nats.Conn, cfg JetStreamConfig) (*NATSJetStreamBackend, error) {
	if nc == nil {
		return nil, errors.New("pipeline: nil nats connection")
	}
	js, err := jetstream.New(nc)
	if err != nil {
		return nil, err
	}
	replicas := cfg.Replicas
	if replicas <= 0 {
		replicas = 1
	}

	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := js.CreateOrUpdateStream(pctx, jetstream.StreamConfig{
		Name:      MessageStreamName,
		Subjects:  []string{"im.msg.*"},
		Storage:   jetstream.FileStorage,
		Retention: jetstream.LimitsPolicy,
		MaxAge:    72 * time.Hour,
		Replicas:  replicas,
		Discard:   jetstream.DiscardOld,
	}); err != nil {
		return nil, fmt.Errorf("provision %s stream: %w", MessageStreamName, err)
	}
	if _, err := js.CreateOrUpdateStream(pctx, jetstream.StreamConfig{
		Name:      EventStreamName,
		Subjects:  []string{"im.evt.>"},
		Storage:   jetstream.FileStorage,
		Retention: jetstream.LimitsPolicy,
		MaxAge:    7 * 24 * time.Hour,
		Replicas:  replicas,
		Discard:   jetstream.DiscardOld,
	}); err != nil {
		return nil, fmt.Errorf("provision %s stream: %w", EventStreamName, err)
	}

	return &NATSJetStreamBackend{nc: nc, js: js}, nil
}

// PublishMessage synchronously appends payload to the conversation's JetStream shard and awaits PubAck.
func (b *NATSJetStreamBackend) PublishMessage(ctx context.Context, convID uint64, payload []byte) error {
	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := b.js.Publish(pctx, MessageShardSubject(convID), payload)
	return err
}

// PublishEvent publishes a domain event to IM_EVENTS for downstream ClickHouse/OpenSearch sinks.
func (b *NATSJetStreamBackend) PublishEvent(ctx context.Context, eventType string, payload []byte) error {
	pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := b.js.Publish(pctx, EventSubject(eventType), payload)
	return err
}

// StartBatchConsumer runs a durable pull consumer that batches JetStream messages into handler
// and only Acks messages after handler returns nil (Naks with retry delay on transient DB errors).
func (b *NATSJetStreamBackend) StartBatchConsumer(
	ctx context.Context,
	batchSize int,
	flushInterval time.Duration,
	handler func(context.Context, [][]byte) error,
) (func(), error) {
	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}
	if flushInterval <= 0 {
		flushInterval = defaultFlushWait
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	cons, err := b.js.CreateOrUpdateConsumer(cctx, MessageStreamName, jetstream.ConsumerConfig{
		Durable:       "im-persister",
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       30 * time.Second,
		MaxAckPending: batchSize * 8,
		FilterSubject: "im.msg.*",
	})
	cancel()
	if err != nil {
		return nil, err
	}

	runCtx, stopRun := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for runCtx.Err() == nil {
			batch, err := cons.Fetch(batchSize, jetstream.FetchMaxWait(flushInterval))
			if err != nil {
				if runCtx.Err() != nil {
					return
				}
				time.Sleep(100 * time.Millisecond)
				continue
			}
			var (
				jsMsgs   []jetstream.Msg
				payloads [][]byte
			)
			for m := range batch.Messages() {
				jsMsgs = append(jsMsgs, m)
				payloads = append(payloads, m.Data())
			}
			if len(payloads) == 0 {
				continue
			}
			if err := handler(runCtx, payloads); err != nil {
				log.Printf("im jetstream batch persist failed (%d msgs): %v", len(payloads), err)
				for _, m := range jsMsgs {
					_ = m.NakWithDelay(time.Second)
				}
				continue
			}
			for _, m := range jsMsgs {
				_ = m.Ack()
			}
		}
	}()

	return func() {
		stopRun()
		<-done
	}, nil
}

// StartEventConsumer runs a named durable pull consumer on IM_EVENTS (`im.evt.>`)
// for downstream sinks (OpenSearch indexer, ClickHouse OLAP writer, etc.).
func (b *NATSJetStreamBackend) StartEventConsumer(
	ctx context.Context,
	durableName string,
	filterSubject string,
	batchSize int,
	flushInterval time.Duration,
	handler func(context.Context, [][]byte) error,
) (func(), error) {
	if durableName == "" {
		return nil, errors.New("pipeline: durableName is required")
	}
	if filterSubject == "" {
		filterSubject = "im.evt.>"
	}
	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}
	if flushInterval <= 0 {
		flushInterval = 250 * time.Millisecond
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	cons, err := b.js.CreateOrUpdateConsumer(cctx, EventStreamName, jetstream.ConsumerConfig{
		Durable:       durableName,
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       30 * time.Second,
		MaxAckPending: batchSize * 8,
		FilterSubject: filterSubject,
	})
	cancel()
	if err != nil {
		return nil, err
	}

	runCtx, stopRun := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for runCtx.Err() == nil {
			batch, err := cons.Fetch(batchSize, jetstream.FetchMaxWait(flushInterval))
			if err != nil {
				if runCtx.Err() != nil {
					return
				}
				time.Sleep(150 * time.Millisecond)
				continue
			}
			var (
				jsMsgs   []jetstream.Msg
				payloads [][]byte
			)
			for m := range batch.Messages() {
				jsMsgs = append(jsMsgs, m)
				payloads = append(payloads, m.Data())
			}
			if len(payloads) == 0 {
				continue
			}
			if err := handler(runCtx, payloads); err != nil {
				log.Printf("im event sink [%s] batch failed (%d events): %v", durableName, len(payloads), err)
				for _, m := range jsMsgs {
					_ = m.NakWithDelay(2 * time.Second)
				}
				continue
			}
			for _, m := range jsMsgs {
				_ = m.Ack()
			}
		}
	}()

	return func() {
		stopRun()
		<-done
	}, nil
}

func (b *NATSJetStreamBackend) Close() {}

// ---------- Hermetic In-Memory Stream Backend (for Unit & Integration Tests) ----------

type RecordedEvent struct {
	Subject string
	Payload []byte
}

// MemoryStreamBackend implements StreamBackend in-process with synchronous publish ack,
// sharded batch pull delivery, retry on handler failure, and event capture for tests.
type MemoryStreamBackend struct {
	mu           sync.Mutex
	queue        [][]byte
	events       []RecordedEvent
	publishErr   error
	notifyCh     chan struct{}
	flushedCh    chan struct{}
	TotalAcked   int
	TotalRetried int
}

func NewMemoryStreamBackend() *MemoryStreamBackend {
	return &MemoryStreamBackend{
		notifyCh:  make(chan struct{}, 1),
		flushedCh: make(chan struct{}, 1),
	}
}

func (m *MemoryStreamBackend) SetPublishError(err error) {
	m.mu.Lock()
	m.publishErr = err
	m.mu.Unlock()
}

func (m *MemoryStreamBackend) PublishMessage(_ context.Context, _ uint64, payload []byte) error {
	m.mu.Lock()
	if m.publishErr != nil {
		err := m.publishErr
		m.mu.Unlock()
		return err
	}
	cp := append([]byte(nil), payload...)
	m.queue = append(m.queue, cp)
	m.mu.Unlock()
	select {
	case m.notifyCh <- struct{}{}:
	default:
	}
	return nil
}

func (m *MemoryStreamBackend) PublishEvent(_ context.Context, eventType string, payload []byte) error {
	m.mu.Lock()
	m.events = append(m.events, RecordedEvent{
		Subject: EventSubject(eventType),
		Payload: append([]byte(nil), payload...),
	})
	m.mu.Unlock()
	return nil
}

func (m *MemoryStreamBackend) Events() []RecordedEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RecordedEvent, len(m.events))
	copy(out, m.events)
	return out
}

func (m *MemoryStreamBackend) PendingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.queue)
}

func (m *MemoryStreamBackend) StartBatchConsumer(
	ctx context.Context,
	batchSize int,
	flushInterval time.Duration,
	handler func(context.Context, [][]byte) error,
) (func(), error) {
	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}
	if flushInterval <= 0 {
		flushInterval = 10 * time.Millisecond
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(flushInterval)
		defer tick.Stop()
		drain := func() {
			for {
				m.mu.Lock()
				if len(m.queue) == 0 {
					m.mu.Unlock()
					return
				}
				n := min(batchSize, len(m.queue))
				batch := make([][]byte, n)
				copy(batch, m.queue[:n])
				m.queue = m.queue[n:]
				m.mu.Unlock()

				if err := handler(runCtx, batch); err != nil {
					// Re-enqueue at head (mirrors JetStream Nak redelivery)
					m.mu.Lock()
					m.queue = append(batch, m.queue...)
					m.TotalRetried += len(batch)
					m.mu.Unlock()
					return
				}
				m.mu.Lock()
				m.TotalAcked += len(batch)
				m.mu.Unlock()
			}
		}
		for {
			select {
			case <-runCtx.Done():
				drain()
				return
			case <-m.notifyCh:
				drain()
			case <-tick.C:
				drain()
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}, nil
}

func (m *MemoryStreamBackend) Close() {}
