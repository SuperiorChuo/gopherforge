package observability

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func setupTestTelemetry(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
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
	return exporter
}

func TestWrapHTTPTransportPropagatesTraceparentAndRecordsClientSpan(t *testing.T) {
	exporter := setupTestTelemetry(t)

	var gotTraceparent string
	var gotBaggage string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent = r.Header.Get("traceparent")
		gotBaggage = r.Header.Get("baggage")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	member, err := baggage.NewMember("tenant", "7")
	if err != nil {
		t.Fatalf("baggage member: %v", err)
	}
	bag, err := baggage.New(member)
	if err != nil {
		t.Fatalf("baggage new: %v", err)
	}
	parentCtx := baggage.ContextWithBaggage(context.Background(), bag)
	parentCtx, parentSpan := otel.Tracer("caller").Start(parentCtx, "parent-op", trace.WithSpanKind(trace.SpanKindServer))

	req, err := http.NewRequestWithContext(parentCtx, http.MethodPost, srv.URL+"/api/v1/internal/demo?token=secret", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	client := &http.Client{Transport: WrapHTTPTransport(nil)}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("client.Do: %v", err)
	}
	_ = resp.Body.Close()
	parentSpan.End()

	// Original request must not be mutated.
	if req.Header.Get("traceparent") != "" {
		t.Fatalf("expected original request header unmodified, got traceparent=%q", req.Header.Get("traceparent"))
	}

	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("expected 2 spans (client + parent), got %d", len(spans))
	}
	clientSpan := spans[0]
	if clientSpan.SpanKind != trace.SpanKindClient {
		t.Fatalf("expected SpanKindClient, got %v", clientSpan.SpanKind)
	}
	if clientSpan.Parent.SpanID() != parentSpan.SpanContext().SpanID() {
		t.Fatalf("client span parent = %s, want %s", clientSpan.Parent.SpanID(), parentSpan.SpanContext().SpanID())
	}

	wantTraceparent := "00-" + clientSpan.SpanContext.TraceID().String() + "-" + clientSpan.SpanContext.SpanID().String() + "-01"
	if gotTraceparent != wantTraceparent {
		t.Fatalf("outbound traceparent = %q, want %q", gotTraceparent, wantTraceparent)
	}
	if !strings.Contains(gotBaggage, "tenant=7") {
		t.Fatalf("outbound baggage = %q, want tenant=7", gotBaggage)
	}

	attrs := attrsByKey(clientSpan.Attributes)
	assertAttr(t, attrs, "http.request.method", http.MethodPost)
	assertAttr(t, attrs, "url.path", "/api/v1/internal/demo")
	assertAttr(t, attrs, "http.response.status_code", int64(http.StatusOK))
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestWrapHTTPTransportRecordsErrorsOn5xxAndFailure(t *testing.T) {
	exporter := setupTestTelemetry(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	client := &http.Client{Transport: WrapHTTPTransport(nil)}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/fail", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("client.Do: %v", err)
	}
	_ = resp.Body.Close()

	failingTransport := WrapHTTPTransport(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused")
	}))
	failReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://127.0.0.1:1/unreachable", nil)
	if _, err := failingTransport.RoundTrip(failReq); err == nil {
		t.Fatal("expected transport error")
	}

	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("expected 2 spans, got %d", len(spans))
	}
	if spans[0].Status.Code != codes.Error {
		t.Fatalf("expected 503 span status Error, got %v", spans[0].Status.Code)
	}
	if spans[1].Status.Code != codes.Error || len(spans[1].Events) == 0 {
		t.Fatalf("expected failed transport span to record error, status=%v events=%d", spans[1].Status.Code, len(spans[1].Events))
	}
}

func TestWrapHTTPTransportIsIdempotentAndDoesNotMutateDefaultClient(t *testing.T) {
	tr1 := WrapHTTPTransport(nil)
	tr2 := WrapHTTPTransport(tr1)
	if tr1 != tr2 {
		t.Fatal("expected WrapHTTPTransport to be idempotent")
	}

	wrappedDefault := WrapHTTPClient(http.DefaultClient)
	if wrappedDefault == http.DefaultClient {
		t.Fatal("expected WrapHTTPClient(http.DefaultClient) to return a shallow clone")
	}
	if http.DefaultClient.Transport != nil {
		t.Fatal("expected http.DefaultClient.Transport to remain untouched")
	}
	wrappedDefault.CloseIdleConnections()
}

func TestInjectTraceContextDirect(t *testing.T) {
	setupTestTelemetry(t)

	InjectTraceContext(context.Background(), nil) // safe no-op

	ctx, span := otel.Tracer("direct").Start(context.Background(), "direct-op")
	defer span.End()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://example.invalid/test", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header = nil
	InjectTraceContext(ctx, req)

	got := req.Header.Get("traceparent")
	wantPrefix := "00-" + span.SpanContext().TraceID().String() + "-" + span.SpanContext().SpanID().String() + "-"
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("traceparent = %q, want prefix %q", got, wantPrefix)
	}
}
