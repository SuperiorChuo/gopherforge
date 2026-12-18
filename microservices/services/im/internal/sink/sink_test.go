package sink

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-admin-kit/services/im/internal/pipeline"
)

func TestOpenSearchSinkBulkIndexingAndRetry(t *testing.T) {
	var failFirst atomic.Bool
	failFirst.Store(true)
	var receivedBody string
	var gotAPIKey string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_bulk" {
			http.NotFound(w, r)
			return
		}
		gotAPIKey = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		if failFirst.Swap(false) {
			http.Error(w, "overload", http.StatusServiceUnavailable)
			return
		}
		receivedBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"took":2,"errors":false,"items":[]}`))
	}))
	t.Cleanup(ts.Close)

	osSink := NewOpenSearchSink(OpenSearchSinkConfig{
		BaseURL: ts.URL,
		Index:   "im-messages",
		APIKey:  "secret-key",
	})

	ev1, _ := json.Marshal(pipeline.DomainEvent{
		Type:                 "message.created",
		TenantID:             7,
		ConversationPublicID: "conv-os-1",
		Timestamp:            time.Now().UTC(),
		Payload: map[string]any{
			"message_id":          9001,
			"conversation_id":     42,
			"conversation_status": "assigned",
			"seq":                 1,
			"sender_type":         "visitor",
			"sender_id":           55,
			"msg_type":            "text",
			"visibility":          "public",
			"content":             `{"text":"我要申请退款发票"}`,
			"created_at":          time.Now().UTC(),
		},
	})
	ev2, _ := json.Marshal(pipeline.DomainEvent{
		Type:                 "message.updated",
		TenantID:             7,
		ConversationPublicID: "conv-os-1",
		Timestamp:            time.Now().UTC(),
		Payload: map[string]any{
			"message_id":          9001,
			"conversation_id":     42,
			"conversation_status": "assigned",
			"seq":                 1,
			"sender_type":         "visitor",
			"sender_id":           55,
			"msg_type":            "text",
			"visibility":          "public",
			"content":             `{"text":"已修改：申请电子发票"}`,
			"created_at":          time.Now().UTC(),
		},
	})

	// 1st attempt returns 503 (triggers JetStream NakWithDelay)
	if err := osSink.ProcessBatch(context.Background(), [][]byte{ev1, ev2}); err == nil {
		t.Fatalf("expected 503 error on first attempt")
	}
	// 2nd attempt succeeds with strict-schema NDJSON
	if err := osSink.ProcessBatch(context.Background(), [][]byte{ev1, ev2}); err != nil {
		t.Fatalf("2nd attempt failed: %v", err)
	}
	if gotAPIKey != "ApiKey secret-key" {
		t.Fatalf("expected ApiKey header, got %q", gotAPIKey)
	}
	lines := strings.Split(strings.TrimSpace(receivedBody), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 NDJSON lines (2 bulk docs), got %d:\n%s", len(lines), receivedBody)
	}
	if !strings.Contains(lines[1], `"content_text":"我要申请退款发票"`) ||
		!strings.Contains(lines[3], `"content_text":"已修改：申请电子发票"`) {
		t.Fatalf("unexpected bulk body:\n%s", receivedBody)
	}
}

func TestClickHouseSinkRoutesMessageAndConversationEvents(t *testing.T) {
	var mu sync.Mutex
	tables := make(map[string]string)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		tables[q] = string(b)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(ts.Close)

	chSink := NewClickHouseSink(ClickHouseSinkConfig{
		BaseURL:  ts.URL,
		Database: "im_analytics",
		Username: "default",
		Password: "secret",
	})

	msgEv, _ := json.Marshal(pipeline.DomainEvent{
		Type:                 "message.created",
		TenantID:             3,
		ConversationPublicID: "conv-ch-1",
		Timestamp:            time.Now().UTC(),
		Payload: map[string]any{
			"message_id":      1001,
			"conversation_id": 11,
			"seq":             5,
			"sender_type":     "agent",
			"sender_id":       88,
			"msg_type":        "text",
			"visibility":      "public",
		},
	})
	closeEv, _ := json.Marshal(pipeline.DomainEvent{
		Type:                 "conversation.closed",
		TenantID:             3,
		ConversationPublicID: "conv-ch-1",
		Timestamp:            time.Now().UTC(),
		Payload: map[string]any{
			"conversation_id":     11,
			"agent_user_id":       88,
			"skill_group_id":      2,
			"close_reason":        "resolved",
			"first_reply_seconds": 12.5,
			"duration_seconds":    180.0,
		},
	})
	qaEv, _ := json.Marshal(pipeline.DomainEvent{
		Type:                 "qa.scored",
		TenantID:             3,
		ConversationPublicID: "conv-ch-1",
		Timestamp:            time.Now().UTC(),
		Payload: map[string]any{
			"conversation_id": 11,
			"agent_user_id":   88,
			"qa_score":        95,
			"qa_risk_level":   "low",
		},
	})

	if err := chSink.ProcessBatch(context.Background(), [][]byte{msgEv, closeEv, qaEv}); err != nil {
		t.Fatalf("ClickHouseSink.ProcessBatch: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	msgPayload := tables["INSERT INTO im_analytics.im_message_events FORMAT JSONEachRow"]
	convPayload := tables["INSERT INTO im_analytics.im_conversation_events FORMAT JSONEachRow"]
	if !strings.Contains(msgPayload, `"message_id":1001`) {
		t.Fatalf("missing message event insert: %q", msgPayload)
	}
	if !strings.Contains(convPayload, `"event_type":"conversation.closed"`) ||
		!strings.Contains(convPayload, `"qa_score":95`) {
		t.Fatalf("missing conversation/qa event inserts: %q", convPayload)
	}
}
