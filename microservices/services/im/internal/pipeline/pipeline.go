package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/go-admin-kit/services/shared/pkg/metrics"
)

const (
	WriteModeSync      = "sync"
	WriteModeJetStream = "jetstream"
)

// NormalizeWriteMode normalizes IM_WRITE_MODE into sync | jetstream.
func NormalizeWriteMode(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), WriteModeJetStream) {
		return WriteModeJetStream
	}
	return WriteModeSync
}

// Stats holds atomic pipeline telemetry counters exported on /metrics.
type Stats struct {
	HotCacheHits        atomic.Uint64
	HotCacheMisses      atomic.Uint64
	SyncCoalesced       atomic.Uint64
	JetStreamPublished  atomic.Uint64
	JetStreamFallbacks  atomic.Uint64
	PersistedBatches    atomic.Uint64
	PersistedMessages   atomic.Uint64
	DomainEventsEmitted atomic.Uint64
}

// WritePrometheus writes Milestone 4 pipeline metrics into the shared /metrics output.
func (s *Stats) WritePrometheus(b *strings.Builder) {
	b.WriteString("# HELP go_admin_kit_im_hot_cache_total IM recent-message Redis cache lookup results.\n")
	b.WriteString("# TYPE go_admin_kit_im_hot_cache_total counter\n")
	fmt.Fprintf(b, "go_admin_kit_im_hot_cache_total{result=\"hit\"} %d\n", s.HotCacheHits.Load())
	fmt.Fprintf(b, "go_admin_kit_im_hot_cache_total{result=\"miss\"} %d\n", s.HotCacheMisses.Load())
	b.WriteString("# HELP go_admin_kit_im_sync_coalesced_total Concurrent sync requests deduplicated via singleflight.\n")
	b.WriteString("# TYPE go_admin_kit_im_sync_coalesced_total counter\n")
	fmt.Fprintf(b, "go_admin_kit_im_sync_coalesced_total %d\n", s.SyncCoalesced.Load())
	b.WriteString("# HELP go_admin_kit_im_jetstream_published_total Messages durably acknowledged by JetStream write path.\n")
	b.WriteString("# TYPE go_admin_kit_im_jetstream_published_total counter\n")
	fmt.Fprintf(b, "go_admin_kit_im_jetstream_published_total %d\n", s.JetStreamPublished.Load())
	b.WriteString("# HELP go_admin_kit_im_jetstream_fallbacks_total JetStream writes degraded to synchronous DB write.\n")
	b.WriteString("# TYPE go_admin_kit_im_jetstream_fallbacks_total counter\n")
	fmt.Fprintf(b, "go_admin_kit_im_jetstream_fallbacks_total %d\n", s.JetStreamFallbacks.Load())
	b.WriteString("# HELP go_admin_kit_im_batch_persisted_messages_total Messages committed by JetStream batch persister.\n")
	b.WriteString("# TYPE go_admin_kit_im_batch_persisted_messages_total counter\n")
	fmt.Fprintf(b, "go_admin_kit_im_batch_persisted_messages_total %d\n", s.PersistedMessages.Load())
	b.WriteString("# HELP go_admin_kit_im_domain_events_total Domain analytics/search events published to IM_EVENTS.\n")
	b.WriteString("# TYPE go_admin_kit_im_domain_events_total counter\n")
	fmt.Fprintf(b, "go_admin_kit_im_domain_events_total %d\n", s.DomainEventsEmitted.Load())
}

type syncPageResult struct {
	messages []model.Message
	hasMore  bool
}

// Config configures a WritePipeline instance.
type Config struct {
	WriteMode     string
	Store         store.MessageStore
	Seq           *SeqAllocator
	HotCache      *HotCache
	Stream        StreamBackend
	BatchSize     int
	FlushInterval time.Duration
}

// WritePipeline decouples IM message ingestion from OLTP PostgreSQL while keeping
// single-host synchronous mode 100% intact.
type WritePipeline struct {
	mode          string
	store         store.MessageStore
	seq           *SeqAllocator
	hotCache      *HotCache
	stream        StreamBackend
	batchSize     int
	flushInterval time.Duration
	syncFlight    FlightGroup[syncPageResult]
	stats         *Stats
}

// NewWritePipeline creates a pipeline for S/M/L tiers.
func NewWritePipeline(cfg Config) *WritePipeline {
	mode := NormalizeWriteMode(cfg.WriteMode)
	if mode == WriteModeJetStream && (cfg.Seq == nil || cfg.Stream == nil) {
		mode = WriteModeSync
	}
	bs := cfg.BatchSize
	if bs <= 0 {
		bs = defaultBatchSize
	}
	fi := cfg.FlushInterval
	if fi <= 0 {
		fi = defaultFlushWait
	}
	return &WritePipeline{
		mode:          mode,
		store:         cfg.Store,
		seq:           cfg.Seq,
		hotCache:      cfg.HotCache,
		stream:        cfg.Stream,
		batchSize:     bs,
		flushInterval: fi,
		stats:         &Stats{},
	}
}

func (p *WritePipeline) Mode() string {
	if p == nil {
		return WriteModeSync
	}
	return p.mode
}

func (p *WritePipeline) Stats() *Stats {
	if p == nil {
		return nil
	}
	return p.stats
}

// RegisterMetrics registers this pipeline's Prometheus counters under /metrics.
func (p *WritePipeline) RegisterMetrics() {
	if p == nil || p.stats == nil {
		return
	}
	metrics.RegisterCollector("im_pipeline", func(b *strings.Builder) {
		p.stats.WritePrometheus(b)
	})
}

type persistedMessageEnvelope struct {
	Message              model.Message `json:"message"`
	TenantID             uint64        `json:"tenant_id,omitempty"`
	ConversationPublicID string        `json:"conversation_public_id,omitempty"`
}

// PersistMessage persists m according to the configured write tier:
//   - jetstream: atomic Redis seq + durable JetStream PubAck + immediate Redis hot-cache append (DB committed asynchronously in batches)
//   - sync:      synchronous DB write via MessageStore.CreateMessage + Redis hot-cache append
//
// In jetstream mode, transient Redis/JetStream failures automatically degrade to synchronous DB write.
func (p *WritePipeline) PersistMessage(ctx context.Context, conv *model.Conversation, m *model.Message) error {
	if m == nil {
		return nil
	}
	if strings.TrimSpace(m.Visibility) == "" {
		m.Visibility = "public"
	}

	if p != nil && p.mode == WriteModeJetStream && p.seq != nil && p.stream != nil {
		cid := ""
		if m.ClientMsgID != nil {
			cid = *m.ClientMsgID
		}
		alloc, err := p.seq.Allocate(ctx, m.ConversationID, m.SenderType, cid, p.store.MaxMessageSeq)
		if err == nil {
			m.ID = alloc.MsgID
			m.Seq = alloc.Seq
			m.CreatedAt = alloc.CreatedAt
			if alloc.Replayed {
				m.Replayed = true
				return nil
			}
			env := persistedMessageEnvelope{Message: *m}
			if conv != nil {
				env.TenantID = conv.TenantID
				env.ConversationPublicID = conv.PublicID.String()
			}
			payload, merr := json.Marshal(env)
			if merr == nil {
				if perr := p.stream.PublishMessage(ctx, m.ConversationID, payload); perr == nil {
					p.stats.JetStreamPublished.Add(1)
					if p.hotCache != nil {
						p.hotCache.Append(ctx, m.ConversationID, *m)
					}
					p.emitMessageCreatedEvent(ctx, conv, m)
					return nil
				} else {
					log.Printf("im pipeline: jetstream publish failed, falling back to sync DB write: %v", perr)
				}
			}
		} else {
			log.Printf("im pipeline: redis seq allocate failed, falling back to sync DB write: %v", err)
		}
		p.stats.JetStreamFallbacks.Add(1)
	}

	// Synchronous DB path (S-tier default or resilient fallback)
	if err := p.store.CreateMessage(m); err != nil {
		return err
	}
	if !m.Replayed {
		if p != nil && p.seq != nil {
			p.seq.SeedMinimum(ctx, m.ConversationID, m.Seq)
		}
		if p != nil && p.hotCache != nil {
			p.hotCache.Append(ctx, m.ConversationID, *m)
		}
		p.emitMessageCreatedEvent(ctx, conv, m)
	}
	return nil
}

// SyncMessagesAfterPage serves sync(after_seq, limit) with singleflight coalescing and
// Redis recent-message hot-cache acceleration (zero DB hits during reconnect storms!).
func (p *WritePipeline) SyncMessagesAfterPage(
	ctx context.Context,
	convID uint64,
	afterSeq int64,
	limit int,
	includeInternal bool,
) ([]model.Message, bool, error) {
	if p == nil {
		return nil, false, nil
	}
	key := fmt.Sprintf("%d:%d:%d:%t", convID, afterSeq, limit, includeInternal)
	res, shared, err := p.syncFlight.Do(key, func() (syncPageResult, error) {
		if p.hotCache != nil && p.hotCache.Enabled() {
			if msgs, hasMore, hit := p.hotCache.ListAfterPage(ctx, convID, afterSeq, limit, includeInternal); hit {
				p.stats.HotCacheHits.Add(1)
				return syncPageResult{messages: msgs, hasMore: hasMore}, nil
			}
			p.stats.HotCacheMisses.Add(1)
		}

		// Cold read from MessageStore
		msgs, hasMore, serr := p.store.ListMessagesAfterPage(convID, afterSeq, limit, includeInternal)
		if serr != nil {
			return syncPageResult{}, serr
		}

		// Warm the hot cache only from contiguous full-visibility tail reads so internal notes are never omitted.
		if includeInternal && !hasMore && p.hotCache != nil && p.hotCache.Enabled() && len(msgs) > 0 {
			completeFrom := afterSeq + 1
			if completeFrom < 1 {
				completeFrom = 1
			}
			p.hotCache.Warm(ctx, convID, msgs, completeFrom)
		}
		return syncPageResult{messages: msgs, hasMore: hasMore}, nil
	})
	if shared {
		p.stats.SyncCoalesced.Add(1)
	}
	if err != nil {
		return nil, false, err
	}
	// Return a fresh slice copy so concurrent coalesced callers never mutate shared slices.
	cp := make([]model.Message, len(res.messages))
	copy(cp, res.messages)
	return cp, res.hasMore, nil
}

// OnMessageMutated keeps the Redis hot cache coherent after recall or bot feedback updates.
func (p *WritePipeline) OnMessageMutated(ctx context.Context, convID uint64, m *model.Message) {
	if p == nil || p.hotCache == nil || m == nil {
		return
	}
	p.hotCache.UpdateMessage(ctx, convID, *m)
}

// StartPersister starts the background JetStream batch persistence worker that drains
// IM_MESSAGES into MessageStore.BatchUpsertMessages in idempotent batches.
func (p *WritePipeline) StartPersister(ctx context.Context) (func(), error) {
	if p == nil || p.mode != WriteModeJetStream || p.stream == nil || p.store == nil {
		return func() {}, nil
	}
	return p.stream.StartBatchConsumer(ctx, p.batchSize, p.flushInterval, func(bctx context.Context, payloads [][]byte) error {
		batch := make([]model.Message, 0, len(payloads))
		for _, raw := range payloads {
			var env persistedMessageEnvelope
			if err := json.Unmarshal(raw, &env); err != nil {
				continue
			}
			if env.Message.ConversationID > 0 && env.Message.Seq > 0 {
				batch = append(batch, env.Message)
			}
		}
		if len(batch) == 0 {
			return nil
		}
		if _, err := p.store.BatchUpsertMessages(bctx, batch); err != nil {
			return err
		}
		p.stats.PersistedBatches.Add(1)
		p.stats.PersistedMessages.Add(uint64(len(batch)))
		return nil
	})
}

// DomainEvent is the structured analytics & search indexing event published to IM_EVENTS
// for asynchronous ClickHouse OLAP and OpenSearch consumers.
type DomainEvent struct {
	Type                 string    `json:"type"`
	TenantID             uint64    `json:"tenant_id"`
	ConversationPublicID string    `json:"conversation_public_id,omitempty"`
	Timestamp            time.Time `json:"ts"`
	Payload              any       `json:"payload"`
}

// EmitDomainEvent publishes an analytics/search domain event to IM_EVENTS (no-op if JetStream is unconfigured).
func (p *WritePipeline) EmitDomainEvent(ctx context.Context, eventType string, tenantID uint64, convPublicID string, payload any) {
	if p == nil || p.stream == nil || eventType == "" {
		return
	}
	raw, err := json.Marshal(DomainEvent{
		Type:                 eventType,
		TenantID:             tenantID,
		ConversationPublicID: convPublicID,
		Timestamp:            time.Now().UTC(),
		Payload:              payload,
	})
	if err != nil {
		return
	}
	if err := p.stream.PublishEvent(ctx, eventType, raw); err == nil {
		p.stats.DomainEventsEmitted.Add(1)
	}
}

func (p *WritePipeline) emitMessageCreatedEvent(ctx context.Context, conv *model.Conversation, m *model.Message) {
	if p == nil || p.stream == nil || m == nil {
		return
	}
	var tid uint64
	var pid string
	var status string
	if conv != nil {
		tid = conv.TenantID
		pid = conv.PublicID.String()
		status = conv.Status
	}
	p.EmitDomainEvent(ctx, "message.created", tid, pid, map[string]any{
		"message_id":          m.ID,
		"conversation_id":     m.ConversationID,
		"conversation_status": status,
		"seq":                 m.Seq,
		"sender_type":         m.SenderType,
		"sender_id":           m.SenderID,
		"msg_type":            m.MsgType,
		"visibility":          m.Visibility,
		"content":             m.Content,
		"created_at":          m.CreatedAt,
	})
}

// EmitMessageUpdated notifies downstream OpenSearch/ClickHouse sinks after a message edit or recall.
func (p *WritePipeline) EmitMessageUpdated(ctx context.Context, conv *model.Conversation, m *model.Message) {
	if p == nil || p.stream == nil || m == nil {
		return
	}
	var tid uint64
	var pid string
	var status string
	if conv != nil {
		tid = conv.TenantID
		pid = conv.PublicID.String()
		status = conv.Status
	}
	p.EmitDomainEvent(ctx, "message.updated", tid, pid, map[string]any{
		"message_id":          m.ID,
		"conversation_id":     m.ConversationID,
		"conversation_status": status,
		"seq":                 m.Seq,
		"sender_type":         m.SenderType,
		"sender_id":           m.SenderID,
		"msg_type":            m.MsgType,
		"visibility":          m.Visibility,
		"content":             m.Content,
		"created_at":          m.CreatedAt,
	})
}
