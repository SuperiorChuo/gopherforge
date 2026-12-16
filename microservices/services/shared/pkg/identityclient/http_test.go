package identityclient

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

func TestHTTPFallbackPropagatesTraceparent(t *testing.T) {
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
		_ = json.NewEncoder(w).Encode(map[string]any{
			"names": map[string]string{"7": "Alice"},
		})
	}))
	defer srv.Close()

	client := &Client{httpBase: srv.URL, internalToken: "tok"}
	ctx, span := otel.Tracer("caller").Start(context.Background(), "lookup-names")
	names, err := client.httpDisplayNames(ctx, []uint64{7})
	if err != nil {
		t.Fatalf("httpDisplayNames: %v", err)
	}
	span.End()

	if names[7] != "Alice" {
		t.Fatalf("names[7] = %q, want Alice", names[7])
	}
	wantPrefix := "00-" + span.SpanContext().TraceID().String() + "-"
	if !strings.HasPrefix(gotTraceparent, wantPrefix) {
		t.Fatalf("outbound traceparent = %q, want prefix %q", gotTraceparent, wantPrefix)
	}
}
