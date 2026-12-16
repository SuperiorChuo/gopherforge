package aiclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestAIClientPropagatesTraceparent(t *testing.T) {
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

	var gotTraceparent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent = r.Header.Get("traceparent")
		_, _ = w.Write([]byte(`{"code":200,"data":{"list":[]}}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "secret")
	ctx, span := otel.Tracer("ticket").Start(context.Background(), "triage-ticket")
	if _, err := c.SearchKB(ctx, 1, "reset password", 3); err != nil {
		t.Fatalf("SearchKB: %v", err)
	}
	span.End()

	wantPrefix := "00-" + span.SpanContext().TraceID().String() + "-"
	if !strings.HasPrefix(gotTraceparent, wantPrefix) {
		t.Fatalf("outbound traceparent = %q, want prefix %q", gotTraceparent, wantPrefix)
	}
}
