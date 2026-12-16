// Package natsx 封装 NATS 订阅/发布与消费者生命周期。

package natsx

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/nats-io/nats.go"
	"go.uber.org/zap"
)

const (
	DefaultMaxDeliver = 5
	DefaultAckWait    = 30 * time.Second
	DLQSubjectPrefix  = "dlq."
)

type ConsumerConfig struct {
	StreamName       string
	Subject          string
	ConsumerName     string
	Durable          bool
	MaxDeliver       int
	AckWait          time.Duration
	DLQ              bool
	DLQSubject       string
	BatchSize        int
	ProcessFunc      func(ctx context.Context, data []byte, meta *MsgMeta) error
	BatchProcessFunc func(ctx context.Context, items []BatchMsg) error
}

type BatchMsg struct {
	Data []byte
	Meta *MsgMeta
}

type MsgMeta struct {
	EventID   string
	Subject   string
	Sequence  uint64
	Delivered int
	Timestamp time.Time
}

func StartConsumer(ctx context.Context, natsURL string, cfg ConsumerConfig) (func(), error) {
	if cfg.MaxDeliver <= 0 {
		cfg.MaxDeliver = DefaultMaxDeliver
	}
	if cfg.AckWait <= 0 {
		cfg.AckWait = DefaultAckWait
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 1
	}
	if cfg.DLQ && cfg.DLQSubject == "" {
		cfg.DLQSubject = DLQSubjectPrefix + cfg.Subject
	}
	nc, err := nats.Connect(natsURL,
		nats.Name(cfg.ConsumerName),
		nats.MaxReconnects(-1),
	)
	if err != nil {
		return nil, fmt.Errorf("natsx: connect: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("natsx: jetstream: %w", err)
	}
	if err := ensureStream(ctx, js, cfg); err != nil {
		nc.Close()
		return nil, err
	}
	if cfg.DLQ {
		if err := ensureDLQStream(ctx, js, cfg); err != nil {
			nc.Close()
			return nil, err
		}
	}
	consCfg := &nats.ConsumerConfig{
		Durable:       cfg.ConsumerName,
		FilterSubject: cfg.Subject,
		AckPolicy:     nats.AckExplicitPolicy,
		AckWait:       cfg.AckWait,
		MaxDeliver:    cfg.MaxDeliver,
		MaxAckPending: cfg.BatchSize * 10,
	}
	if cfg.DLQ {
		consCfg.DeliverSubject = ""
		consCfg.DeliverPolicy = nats.DeliverAllPolicy
	}
	if existing, infoErr := js.ConsumerInfo(cfg.StreamName, cfg.ConsumerName); infoErr == nil && existing != nil {
		// Auto-heal legacy consumers created without FilterSubject (prevents cross-subject contamination).
		if cfg.Subject != "" && existing.Config.FilterSubject == "" {
			if delErr := js.DeleteConsumer(cfg.StreamName, cfg.ConsumerName); delErr != nil {
				logger.Warn("natsx: recreate legacy consumer failed", zap.String("consumer", cfg.ConsumerName), logger.Err(delErr))
			}
		}
	}
	_, err = js.AddConsumer(cfg.StreamName, consCfg)
	if err != nil {
		var apiErr *nats.APIError
		if errors.As(err, &apiErr) && apiErr.ErrorCode == nats.JSErrCodeConsumerNameExists {
			err = nil
		}
	}
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("natsx: add consumer %s: %w", cfg.ConsumerName, err)
	}
	sub, err := js.PullSubscribe(cfg.Subject, cfg.ConsumerName, nats.BindStream(cfg.StreamName))
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("natsx: pull subscribe: %w", err)
	}
	logger.Info("natsx consumer started",
		zap.String("stream", cfg.StreamName),
		zap.String("consumer", cfg.ConsumerName),
		zap.Int("max_deliver", cfg.MaxDeliver),
		zap.Bool("dlq", cfg.DLQ),
	)
	loopCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runConsumerLoop(loopCtx, sub, cfg, js)
	}()
	var stop sync.Once
	return func() {
		stop.Do(func() {
			cancel()
			_ = sub.Unsubscribe()
			nc.Close()
		})
		<-done
	}, nil
}

func runConsumerLoop(ctx context.Context, sub *nats.Subscription, cfg ConsumerConfig, js nats.JetStreamContext) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		msgs, err := sub.Fetch(cfg.BatchSize, nats.MaxWait(2*time.Second))
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, nats.ErrBadSubscription) || errors.Is(err, nats.ErrConnectionClosed) {
				return
			}
			if err != nats.ErrTimeout {
				logger.Warn("natsx: fetch error", logger.Err(err))
			}
			continue
		}
		if cfg.BatchProcessFunc != nil && len(msgs) > 1 {
			processBatch(ctx, msgs, cfg, js)
			continue
		}
		for _, msg := range msgs {
			if ctx.Err() != nil {
				return
			}
			processMsg(ctx, msg, cfg, js)
		}
	}
}

func processBatch(ctx context.Context, msgs []*nats.Msg, cfg ConsumerConfig, js nats.JetStreamContext) {
	items := make([]BatchMsg, 0, len(msgs))
	validMsgs := make([]*nats.Msg, 0, len(msgs))
	for _, msg := range msgs {
		meta, err := msg.Metadata()
		if err != nil {
			logger.Warn("natsx: metadata error", logger.Err(err))
			_ = msg.Term()
			continue
		}
		items = append(items, BatchMsg{
			Data: msg.Data,
			Meta: &MsgMeta{
				EventID:   messageID(msg, meta),
				Subject:   msg.Subject,
				Sequence:  meta.Sequence.Stream,
				Delivered: int(meta.NumDelivered),
				Timestamp: meta.Timestamp,
			},
		})
		validMsgs = append(validMsgs, msg)
	}
	if len(items) == 0 {
		return
	}
	headroom := min(2*time.Second, cfg.AckWait/2)
	processCtx, cancel := context.WithTimeout(ctx, cfg.AckWait-headroom)
	err := cfg.BatchProcessFunc(processCtx, items)
	cancel()
	if err == nil {
		for _, msg := range validMsgs {
			if ackErr := msg.Ack(); ackErr != nil {
				logger.Warn("natsx: ack failed", logger.Err(ackErr))
			}
		}
		return
	}
	// On batch failure, fall back to per-message processing so poison pills isolate to DLQ.
	for _, msg := range validMsgs {
		if ctx.Err() != nil {
			return
		}
		processMsg(ctx, msg, cfg, js)
	}
}

// Older publishers lack a message ID. JetStream preserves the original timestamp
// and stream sequence on redelivery, including after a consumer restart.
func messageID(msg *nats.Msg, meta *nats.MsgMetadata) string {
	if id := msg.Header.Get(nats.MsgIdHdr); id != "" {
		return id
	}
	return fmt.Sprintf("jetstream.%s.%d.%d", meta.Stream, meta.Sequence.Stream, meta.Timestamp.UnixNano())
}

func processMsg(ctx context.Context, msg *nats.Msg, cfg ConsumerConfig, js nats.JetStreamContext) {
	meta, err := msg.Metadata()
	if err != nil {
		logger.Warn("natsx: metadata error", logger.Err(err))
		_ = msg.Term()
		return
	}
	m := &MsgMeta{
		EventID:   messageID(msg, meta),
		Subject:   msg.Subject,
		Sequence:  meta.Sequence.Stream,
		Delivered: int(meta.NumDelivered),
		Timestamp: meta.Timestamp,
	}
	// Keep acknowledgement headroom without expiring short windows immediately.
	headroom := min(2*time.Second, cfg.AckWait/2)
	processCtx, cancel := context.WithTimeout(ctx, cfg.AckWait-headroom)
	defer cancel()
	err = cfg.ProcessFunc(processCtx, msg.Data, m)
	if err == nil {
		if ackErr := msg.Ack(); ackErr != nil {
			logger.Warn("natsx: ack failed", logger.Err(ackErr))
		}
		return
	}
	if ctx.Err() != nil {
		// Shutdown must not turn a cancelled handler into a permanent failure.
		return
	}
	if meta.NumDelivered >= uint64(cfg.MaxDeliver) {
		logger.Error("natsx: delivery limit reached",
			zap.String("subject", msg.Subject),
			zap.Uint64("sequence", meta.Sequence.Stream),
			zap.Uint64("delivered", meta.NumDelivered),
			logger.Err(err),
		)
		if cfg.DLQ {
			if err := forwardToDLQ(js, msg, cfg); err != nil {
				// Leave the source delivery unacknowledged for recovery.
				return
			}
		}
		_ = msg.Term()
		return
	}
	logger.Warn("natsx: processing failed, will retry",
		zap.String("subject", msg.Subject),
		zap.Uint64("delivered", meta.NumDelivered),
		zap.Int("max_deliver", cfg.MaxDeliver),
		logger.Err(err),
	)
	delay := nakBackoff(meta.NumDelivered, cfg.AckWait)
	if delay > 0 {
		_ = msg.NakWithDelay(delay)
	} else {
		_ = msg.Nak()
	}
}

func nakBackoff(delivered uint64, ackWait time.Duration) time.Duration {
	if delivered == 0 {
		delivered = 1
	}
	shift := delivered - 1
	if shift > 5 {
		shift = 5
	}
	delay := time.Duration(100<<shift) * time.Millisecond // 100ms, 200ms, 400ms, 800ms, 1.6s, 3.2s
	maxDelay := min(5*time.Second, ackWait/2)
	if maxDelay > 0 && delay > maxDelay {
		delay = maxDelay
	}
	return delay
}

func forwardToDLQ(js nats.JetStreamContext, msg *nats.Msg, cfg ConsumerConfig) error {
	meta, err := msg.Metadata()
	if err != nil {
		return err
	}
	_, err = js.Publish(cfg.DLQSubject, msg.Data, nats.MsgId(messageID(msg, meta)))
	if err != nil {
		logger.Error("natsx: DLQ forward failed",
			zap.String("dlq_subject", cfg.DLQSubject),
			logger.Err(err),
		)
	}
	return err
}

func ensureStream(ctx context.Context, js nats.JetStreamContext, cfg ConsumerConfig) error {
	info, err := js.StreamInfo(cfg.StreamName)
	if err == nil {
		if cfg.Subject != "" && info != nil {
			hasSubject := false
			for _, s := range info.Config.Subjects {
				if s == cfg.Subject {
					hasSubject = true
					break
				}
			}
			if !hasSubject {
				updated := info.Config
				updated.Subjects = append(append([]string(nil), updated.Subjects...), cfg.Subject)
				if _, upErr := js.UpdateStream(&updated); upErr != nil {
					return fmt.Errorf("natsx: update stream %s subjects: %w", cfg.StreamName, upErr)
				}
			}
		}
		return nil
	}
	_, err = js.AddStream(&nats.StreamConfig{
		Name:      cfg.StreamName,
		Subjects:  []string{cfg.Subject},
		Storage:   nats.FileStorage,
		Retention: nats.LimitsPolicy,
		MaxAge:    7 * 24 * time.Hour,
	})
	if err != nil {
		return fmt.Errorf("natsx: create stream %s: %w", cfg.StreamName, err)
	}
	return nil
}

func ensureDLQStream(ctx context.Context, js nats.JetStreamContext, cfg ConsumerConfig) error {
	dlqStream := cfg.StreamName + "_dlq"
	_, err := js.StreamInfo(dlqStream)
	if err == nil {
		return nil
	}
	_, err = js.AddStream(&nats.StreamConfig{
		Name:      dlqStream,
		Subjects:  []string{DLQSubjectPrefix + ">"},
		Storage:   nats.FileStorage,
		Retention: nats.LimitsPolicy,
		MaxAge:    30 * 24 * time.Hour,
	})
	if err != nil {
		return fmt.Errorf("natsx: create DLQ stream %s: %w", dlqStream, err)
	}
	return nil
}
