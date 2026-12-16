package kbclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestLegacyZeroCollectionSearchKeepsOnlyTenantFilter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req searchReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TenantID != 8 || req.CollectionID != nil {
			t.Errorf("scope=%+v %v", req, err)
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"list":[]}}`))
	}))
	defer server.Close()
	c := Client{BaseURL: server.URL, Token: "local", HTTP: server.Client()}
	zero := uint64(0)
	hits, source, err := c.SearchForBot(context.Background(), 8, "refund", 3, &zero)
	if err != nil || len(hits) != 0 || source != "miss" {
		t.Fatalf("results=%v %s %v", hits, source, err)
	}
}

func TestNewClientPropagatesTraceparentOnHTTP(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
	)
	prevProvider := otel.GetTracerProvider()
	prevPropagator := otel.GetTextMapPropagator()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	t.Cleanup(func() {
		_ = provider.Shutdown(context.Background())
		otel.SetTracerProvider(prevProvider)
		otel.SetTextMapPropagator(prevPropagator)
	})

	var gotSearchTraceparent string
	var gotBotTraceparent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/ai/internal/kb/search":
			gotSearchTraceparent = r.Header.Get("traceparent")
			_, _ = w.Write([]byte(`{"code":200,"data":{"list":[{"document_id":1,"title":"FAQ","chunk_index":0,"content":"answer","score":0.9}]}}`))
		case "/api/v1/ai/internal/bot/complete":
			gotBotTraceparent = r.Header.Get("traceparent")
			_, _ = w.Write([]byte(`{"code":200,"data":{"content":"hello","model":"gpt"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	c := New(server.URL, "internal-secret")
	c.resolver = nil // force HTTP path

	ctx, span := otel.Tracer("im").Start(context.Background(), "visitor-message")
	if _, _, err := c.SearchForBot(ctx, 1, "refund", 3, nil); err != nil {
		t.Fatalf("SearchForBot: %v", err)
	}
	if _, err := c.CompleteBot(ctx, BotCompleteReq{
		TenantID: 1,
		Messages: []BotMessage{{Role: "user", Content: "hi"}},
	}, nil); err != nil {
		t.Fatalf("CompleteBot: %v", err)
	}
	span.End()

	wantPrefix := "00-" + span.SpanContext().TraceID().String() + "-"
	if !strings.HasPrefix(gotSearchTraceparent, wantPrefix) {
		t.Fatalf("search traceparent = %q, want prefix %q", gotSearchTraceparent, wantPrefix)
	}
	if !strings.HasPrefix(gotBotTraceparent, wantPrefix) {
		t.Fatalf("bot complete traceparent = %q, want prefix %q", gotBotTraceparent, wantPrefix)
	}
}
