// Package sink implements JetStream IM_EVENTS asynchronous consumers that stream
// IM domain events into OpenSearch (full-text search index) and ClickHouse (OLAP analytics)
// without adding latency or query load to the OLTP PostgreSQL database.
package sink

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/metrics"
)

// EventConsumerSource abstracts JetStream pull consumption on IM_EVENTS (implemented by
// pipeline.NATSJetStreamBackend in production and MemoryEventSource in tests).
type EventConsumerSource interface {
	StartEventConsumer(
		ctx context.Context,
		durableName string,
		filterSubject string,
		batchSize int,
		flushInterval time.Duration,
		handler func(context.Context, [][]byte) error,
	) (stop func(), err error)
}

// EventSink processes a batch of raw JSON pipeline.DomainEvent payloads.
type EventSink interface {
	Name() string
	DurableConsumer() string
	FilterSubject() string
	ProcessBatch(ctx context.Context, rawEvents [][]byte) error
}

type domainEventEnvelope struct {
	Type                 string          `json:"type"`
	TenantID             uint64          `json:"tenant_id"`
	ConversationPublicID string          `json:"conversation_public_id"`
	Timestamp            time.Time       `json:"ts"`
	Payload              json.RawMessage `json:"payload"`
}

type messageEventPayload struct {
	MessageID          uint64    `json:"message_id"`
	ConversationID     uint64    `json:"conversation_id"`
	ConversationStatus string    `json:"conversation_status"`
	Seq                int64     `json:"seq"`
	SenderType         string    `json:"sender_type"`
	SenderID           *uint64   `json:"sender_id"`
	MsgType            string    `json:"msg_type"`
	Visibility         string    `json:"visibility"`
	Content            string    `json:"content"`
	CreatedAt          time.Time `json:"created_at"`
}

type convEventPayload struct {
	ConversationID    uint64  `json:"conversation_id"`
	AgentUserID       uint64  `json:"agent_user_id"`
	SkillGroupID      uint64  `json:"skill_group_id"`
	CloseReason       string  `json:"close_reason"`
	FirstReplySeconds float32 `json:"first_reply_seconds"`
	DurationSeconds   float32 `json:"duration_seconds"`
	RatingScore       int16   `json:"rating_score"`
	QAScore           int16   `json:"qa_score"`
	QARiskLevel       string  `json:"qa_risk_level"`
}

// ---------- OpenSearch Bulk Indexer Sink ----------

type OpenSearchSinkConfig struct {
	BaseURL string
	Index   string
	APIKey  string
	Client  *http.Client
}

// OpenSearchSink consumes message.created / message.updated events from IM_EVENTS
// and upserts documents into OpenSearch matching platform/deploy/im-storage/opensearch-mapping.json.
type OpenSearchSink struct {
	baseURL string
	index   string
	apiKey  string
	client  *http.Client
}

func NewOpenSearchSink(cfg OpenSearchSinkConfig) *OpenSearchSink {
	idx := strings.TrimSpace(cfg.Index)
	if idx == "" {
		idx = "im-messages"
	}
	cli := cfg.Client
	if cli == nil {
		cli = &http.Client{Timeout: 8 * time.Second}
	}
	return &OpenSearchSink{
		baseURL: strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		index:   idx,
		apiKey:  strings.TrimSpace(cfg.APIKey),
		client:  cli,
	}
}

func (s *OpenSearchSink) Name() string            { return "opensearch" }
func (s *OpenSearchSink) DurableConsumer() string { return "im-sink-opensearch" }
func (s *OpenSearchSink) FilterSubject() string   { return "im.evt.>" }

func (s *OpenSearchSink) ProcessBatch(ctx context.Context, rawEvents [][]byte) error {
	if s.baseURL == "" || len(rawEvents) == 0 {
		return nil
	}
	var buf bytes.Buffer
	docs := 0
	for _, raw := range rawEvents {
		var ev domainEventEnvelope
		if err := json.Unmarshal(raw, &ev); err != nil {
			continue
		}
		if ev.Type != "message.created" && ev.Type != "message.updated" {
			continue
		}
		var p messageEventPayload
		if err := json.Unmarshal(ev.Payload, &p); err != nil || p.MessageID == 0 {
			continue
		}
		var senderID uint64
		if p.SenderID != nil {
			senderID = *p.SenderID
		}
		createdAt := p.CreatedAt
		if createdAt.IsZero() {
			createdAt = ev.Timestamp
		}
		vis := p.Visibility
		if vis == "" {
			vis = "public"
		}
		metaLine, _ := json.Marshal(map[string]any{
			"index": map[string]any{
				"_index": s.index,
				"_id":    fmt.Sprintf("%d", p.MessageID),
			},
		})
		docLine, _ := json.Marshal(map[string]any{
			"id":                     p.MessageID,
			"tenant_id":              ev.TenantID,
			"conversation_id":        p.ConversationID,
			"conversation_public_id": ev.ConversationPublicID,
			"conversation_status":    p.ConversationStatus,
			"sender_type":            p.SenderType,
			"sender_id":              senderID,
			"msg_type":               p.MsgType,
			"visibility":             vis,
			"content":                p.Content,
			"content_text":           extractIndexableText(p.Content),
			"seq":                    p.Seq,
			"created_at":             createdAt.UTC().Format(time.RFC3339Nano),
		})
		buf.Write(metaLine)
		buf.WriteByte('\n')
		buf.Write(docLine)
		buf.WriteByte('\n')
		docs++
	}
	if docs == 0 {
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/_bulk", &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	if s.apiKey != "" {
		req.Header.Set("Authorization", "ApiKey "+s.apiKey)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("opensearch bulk status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var bulkResp struct {
		Errors bool `json:"errors"`
	}
	if err := json.Unmarshal(body, &bulkResp); err == nil && bulkResp.Errors {
		return fmt.Errorf("opensearch bulk reported partial item errors")
	}
	return nil
}

func extractIndexableText(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return trimmed
	}
	parts := make([]string, 0, 4)
	for _, k := range []string{"text", "title", "description", "name"} {
		if v, ok := obj[k].(string); ok {
			if s := strings.TrimSpace(v); s != "" {
				parts = append(parts, s)
			}
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, " ")
	}
	return trimmed
}

// ---------- ClickHouse OLAP Writer Sink ----------

type ClickHouseSinkConfig struct {
	BaseURL  string // e.g. http://clickhouse:8123
	Database string // default: im_analytics
	Username string
	Password string
	Client   *http.Client
}

// ClickHouseSink consumes IM_EVENTS and streams JSONEachRow batches into
// im_analytics.im_message_events and im_analytics.im_conversation_events.
type ClickHouseSink struct {
	baseURL  string
	database string
	username string
	password string
	client   *http.Client
}

func NewClickHouseSink(cfg ClickHouseSinkConfig) *ClickHouseSink {
	db := strings.TrimSpace(cfg.Database)
	if db == "" {
		db = "im_analytics"
	}
	cli := cfg.Client
	if cli == nil {
		cli = &http.Client{Timeout: 8 * time.Second}
	}
	return &ClickHouseSink{
		baseURL:  strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		database: db,
		username: cfg.Username,
		password: cfg.Password,
		client:   cli,
	}
}

func (s *ClickHouseSink) Name() string            { return "clickhouse" }
func (s *ClickHouseSink) DurableConsumer() string { return "im-sink-clickhouse" }
func (s *ClickHouseSink) FilterSubject() string   { return "im.evt.>" }

func (s *ClickHouseSink) ProcessBatch(ctx context.Context, rawEvents [][]byte) error {
	if s.baseURL == "" || len(rawEvents) == 0 {
		return nil
	}
	var msgBuf bytes.Buffer
	var convBuf bytes.Buffer
	msgRows, convRows := 0, 0

	for _, raw := range rawEvents {
		var ev domainEventEnvelope
		if err := json.Unmarshal(raw, &ev); err != nil {
			continue
		}
		evTime := ev.Timestamp.UTC()
		if evTime.IsZero() {
			evTime = time.Now().UTC()
		}
		switch ev.Type {
		case "message.created":
			var p messageEventPayload
			if err := json.Unmarshal(ev.Payload, &p); err != nil || p.MessageID == 0 {
				continue
			}
			var sid uint64
			if p.SenderID != nil {
				sid = *p.SenderID
			}
			if !p.CreatedAt.IsZero() {
				evTime = p.CreatedAt.UTC()
			}
			vis := p.Visibility
			if vis == "" {
				vis = "public"
			}
			row, _ := json.Marshal(map[string]any{
				"event_time":             evTime.Format("2006-01-02 15:04:05.000"),
				"tenant_id":              ev.TenantID,
				"conversation_id":        p.ConversationID,
				"conversation_public_id": ev.ConversationPublicID,
				"message_id":             p.MessageID,
				"seq":                    p.Seq,
				"sender_type":            p.SenderType,
				"sender_id":              sid,
				"msg_type":               p.MsgType,
				"visibility":             vis,
			})
			msgBuf.Write(row)
			msgBuf.WriteByte('\n')
			msgRows++

		case "conversation.closed", "conversation.rated", "qa.scored":
			var p convEventPayload
			if err := json.Unmarshal(ev.Payload, &p); err != nil {
				continue
			}
			row, _ := json.Marshal(map[string]any{
				"event_time":             evTime.Format("2006-01-02 15:04:05.000"),
				"event_type":             ev.Type,
				"tenant_id":              ev.TenantID,
				"conversation_id":        p.ConversationID,
				"conversation_public_id": ev.ConversationPublicID,
				"agent_user_id":          p.AgentUserID,
				"skill_group_id":         p.SkillGroupID,
				"close_reason":           p.CloseReason,
				"first_reply_seconds":    p.FirstReplySeconds,
				"duration_seconds":       p.DurationSeconds,
				"rating_score":           p.RatingScore,
				"qa_score":               p.QAScore,
				"qa_risk_level":          p.QARiskLevel,
			})
			convBuf.Write(row)
			convBuf.WriteByte('\n')
			convRows++
		}
	}

	if msgRows > 0 {
		if err := s.insertJSONEachRow(ctx, "im_message_events", msgBuf.Bytes()); err != nil {
			return err
		}
	}
	if convRows > 0 {
		if err := s.insertJSONEachRow(ctx, "im_conversation_events", convBuf.Bytes()); err != nil {
			return err
		}
	}
	return nil
}

func (s *ClickHouseSink) insertJSONEachRow(ctx context.Context, table string, payload []byte) error {
	query := fmt.Sprintf("INSERT INTO %s.%s FORMAT JSONEachRow", s.database, table)
	endpoint := s.baseURL + "/?query=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	if s.username != "" {
		req.SetBasicAuth(s.username, s.password)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("clickhouse insert %s status %d: %s", table, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// ---------- Sink Runner & Telemetry ----------

type Stats struct {
	mu       sync.RWMutex
	okCount  map[string]*atomic.Uint64
	errCount map[string]*atomic.Uint64
}

func NewStats() *Stats {
	return &Stats{
		okCount:  make(map[string]*atomic.Uint64),
		errCount: make(map[string]*atomic.Uint64),
	}
}

func (st *Stats) counter(m map[string]*atomic.Uint64, name string) *atomic.Uint64 {
	st.mu.RLock()
	c := m[name]
	st.mu.RUnlock()
	if c != nil {
		return c
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if c = m[name]; c == nil {
		c = &atomic.Uint64{}
		m[name] = c
	}
	return c
}

func (st *Stats) Record(sinkName string, ok bool, n int) {
	if st == nil || n <= 0 {
		return
	}
	if ok {
		st.counter(st.okCount, sinkName).Add(uint64(n))
	} else {
		st.counter(st.errCount, sinkName).Add(uint64(n))
	}
}

func (st *Stats) WritePrometheus(b *strings.Builder) {
	if st == nil {
		return
	}
	b.WriteString("# HELP go_admin_kit_im_sink_events_total Events processed by IM JetStream downstream sinks.\n")
	b.WriteString("# TYPE go_admin_kit_im_sink_events_total counter\n")
	st.mu.RLock()
	defer st.mu.RUnlock()
	for name, c := range st.okCount {
		fmt.Fprintf(b, "go_admin_kit_im_sink_events_total{sink=%q,status=\"ok\"} %d\n", name, c.Load())
	}
	for name, c := range st.errCount {
		fmt.Fprintf(b, "go_admin_kit_im_sink_events_total{sink=%q,status=\"error\"} %d\n", name, c.Load())
	}
}

func (st *Stats) RegisterMetrics() {
	if st == nil {
		return
	}
	metrics.RegisterCollector("im_event_sinks", func(b *strings.Builder) {
		st.WritePrometheus(b)
	})
}

// StartRunner connects an EventSink to a JetStream EventConsumerSource.
func StartRunner(
	ctx context.Context,
	source EventConsumerSource,
	target EventSink,
	stats *Stats,
	batchSize int,
	flushInterval time.Duration,
) (func(), error) {
	if source == nil || target == nil {
		return func() {}, nil
	}
	return source.StartEventConsumer(
		ctx,
		target.DurableConsumer(),
		target.FilterSubject(),
		batchSize,
		flushInterval,
		func(bctx context.Context, raw [][]byte) error {
			err := target.ProcessBatch(bctx, raw)
			stats.Record(target.Name(), err == nil, len(raw))
			return err
		},
	)
}
