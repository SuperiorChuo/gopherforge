package webhookx

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestValidateEndpointRejectsUnsafeDestinations(t *testing.T) {
	for _, raw := range []string{
		"http://example.com/hook",
		"https://127.0.0.1/hook",
		"https://10.0.0.1/hook",
		"https://169.254.169.254/latest/meta-data",
		"https://user:pass@example.com/hook",
	} {
		if _, err := ValidateEndpoint(context.Background(), raw, Policy{}); err == nil {
			t.Errorf("ValidateEndpoint(%q) accepted unsafe endpoint", raw)
		}
	}
}

func TestValidateEndpointAllowsExplicitLocalTestPolicy(t *testing.T) {
	u, err := ValidateEndpoint(context.Background(), "http://127.0.0.1:8080/hook", Policy{AllowHTTP: true, AllowPrivate: true})
	if err != nil || u.String() != "http://127.0.0.1:8080/hook" {
		t.Fatalf("ValidateEndpoint() = %v, %v", u, err)
	}
}

func TestSignatureRoundTripAndTamper(t *testing.T) {
	secret := []byte("secret")
	body := []byte(`{"event_id":"evt_1"}`)
	sig := Signature(secret, 1710000000, body)
	if !Verify(secret, 1710000000, body, sig) {
		t.Fatal("signature did not verify")
	}
	if Verify(secret, 1710000000, []byte(`{"event_id":"evt_2"}`), sig) {
		t.Fatal("tampered body verified")
	}
	if errors.Is(nil, ErrUnsafeEndpoint) {
		t.Fatal("unreachable guard")
	}
}

func TestNewClientCachesTransportByPolicy(t *testing.T) {
	c1 := NewClient(Policy{}, 5*time.Second)
	c2 := NewClient(Policy{}, 30*time.Second)
	if c1.Transport != c2.Transport {
		t.Fatal("expected identical policies with different timeouts to share cached *http.Transport")
	}
	if c1.Timeout != 5*time.Second || c2.Timeout != 30*time.Second {
		t.Fatalf("client timeouts not preserved: %v / %v", c1.Timeout, c2.Timeout)
	}

	cPrivate := NewClient(Policy{AllowPrivate: true}, 10*time.Second)
	if c1.Transport == cPrivate.Transport {
		t.Fatal("expected distinct policies to use separate cached *http.Transport instances")
	}
	cPrivate2 := NewClient(Policy{AllowPrivate: true}, 15*time.Second)
	if cPrivate.Transport != cPrivate2.Transport {
		t.Fatal("expected matching AllowPrivate policies to share cached *http.Transport")
	}

	cCustom := NewClient(Policy{Resolver: &net.Resolver{}}, 10*time.Second)
	if cCustom.Transport == c1.Transport {
		t.Fatal("expected custom Resolver client not to share global cached transport")
	}

	// Verify shared default transport still enforces SSRF protection at dial time.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	if _, err := c1.Get(ts.URL); !errors.Is(err, ErrUnsafeEndpoint) {
		t.Fatalf("expected cached default transport to block loopback SSRF, got err=%v", err)
	}
}

func TestNewClientPropagatesTraceparent(t *testing.T) {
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
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent = r.Header.Get("traceparent")
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	ctx, parentSpan := otel.Tracer("webhook-caller").Start(context.Background(), "deliver-webhook")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/hook", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	client := NewClient(Policy{AllowHTTP: true, AllowPrivate: true}, 5*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("client.Do: %v", err)
	}
	_ = resp.Body.Close()
	parentSpan.End()

	wantPrefix := "00-" + parentSpan.SpanContext().TraceID().String() + "-"
	if !strings.HasPrefix(gotTraceparent, wantPrefix) {
		t.Fatalf("outbound traceparent = %q, want prefix %q", gotTraceparent, wantPrefix)
	}
	if len(exporter.GetSpans()) < 2 {
		t.Fatalf("expected client and parent spans, got %d", len(exporter.GetSpans()))
	}
}
