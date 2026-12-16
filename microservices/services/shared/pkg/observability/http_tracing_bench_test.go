package observability

import (
	"context"
	"net/http"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

type benchRoundTripFunc func(*http.Request) (*http.Response, error)

func (f benchRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type noopSpanExporter struct{}

func (noopSpanExporter) ExportSpans(context.Context, []sdktrace.ReadOnlySpan) error { return nil }
func (noopSpanExporter) Shutdown(context.Context) error                             { return nil }

func setupBenchTelemetry(b *testing.B, sampler sdktrace.Sampler) context.Context {
	b.Helper()

	prevProvider := otel.GetTracerProvider()
	prevPropagator := otel.GetTextMapPropagator()

	provider := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(noopSpanExporter{}),
		sdktrace.WithSampler(sampler),
	)
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	b.Cleanup(func() {
		_ = provider.Shutdown(context.Background())
		otel.SetTracerProvider(prevProvider)
		otel.SetTextMapPropagator(prevPropagator)
	})

	member, err := baggage.NewMember("tenant", "7")
	if err != nil {
		b.Fatalf("baggage member: %v", err)
	}
	bag, err := baggage.New(member)
	if err != nil {
		b.Fatalf("baggage new: %v", err)
	}
	ctx := baggage.ContextWithBaggage(context.Background(), bag)
	ctx, span := otel.Tracer("bench-caller").Start(ctx, "parent-op", trace.WithSpanKind(trace.SpanKindServer))
	b.Cleanup(func() { span.End() })
	return ctx
}

func BenchmarkInjectTraceContext(b *testing.B) {
	ctx := setupBenchTelemetry(b, sdktrace.AlwaysSample())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://identity-service:8082/api/v1/internal/verify", nil)
	if err != nil {
		b.Fatalf("new request: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(req.Header)
		InjectTraceContext(ctx, req)
	}
	b.StopTimer()

	if req.Header.Get("traceparent") == "" {
		b.Fatal("expected traceparent header to be injected")
	}
}

func BenchmarkWrapHTTPTransport(b *testing.B) {
	okResp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       http.NoBody,
	}
	base := benchRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return okResp, nil
	})

	b.Run("noop_baseline", func(b *testing.B) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://identity-service:8082/api/v1/internal/verify", nil)
		if err != nil {
			b.Fatalf("new request: %v", err)
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			resp, err := base.RoundTrip(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				b.Fatalf("RoundTrip failed: resp=%v err=%v", resp, err)
			}
		}
	})

	b.Run("traced_sampled", func(b *testing.B) {
		ctx := setupBenchTelemetry(b, sdktrace.AlwaysSample())
		var lastTraceparent string
		captureBase := benchRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			lastTraceparent = r.Header.Get("traceparent")
			return okResp, nil
		})
		tr := WrapHTTPTransport(captureBase)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://identity-service:8082/api/v1/internal/verify", nil)
		if err != nil {
			b.Fatalf("new request: %v", err)
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			resp, err := tr.RoundTrip(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				b.Fatalf("RoundTrip failed: resp=%v err=%v", resp, err)
			}
		}
		b.StopTimer()

		if lastTraceparent == "" {
			b.Fatal("expected outbound traceparent header")
		}
	})

	b.Run("traced_unsampled", func(b *testing.B) {
		ctx := setupBenchTelemetry(b, sdktrace.NeverSample())
		tr := WrapHTTPTransport(base)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://identity-service:8082/api/v1/internal/verify", nil)
		if err != nil {
			b.Fatalf("new request: %v", err)
		}

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			resp, err := tr.RoundTrip(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				b.Fatalf("RoundTrip failed: resp=%v err=%v", resp, err)
			}
		}
	})
}

func BenchmarkWrapHTTPTransportParallel(b *testing.B) {
	ctx := setupBenchTelemetry(b, sdktrace.AlwaysSample())
	okResp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       http.NoBody,
	}
	tr := WrapHTTPTransport(benchRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("traceparent") == "" {
			return nil, http.ErrNoLocation
		}
		return okResp, nil
	}))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://ticket-service:8090/api/v1/tickets", nil)
	if err != nil {
		b.Fatalf("new request: %v", err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			resp, err := tr.RoundTrip(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				b.Errorf("RoundTrip failed: resp=%v err=%v", resp, err)
				return
			}
		}
	})
}
