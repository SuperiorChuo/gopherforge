package observability

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const httpClientTracerName = "go-admin-kit/http-client"

// InjectTraceContext writes the active W3C trace context and baggage headers
// from ctx (or req.Context() when ctx is nil) onto req.
func InjectTraceContext(ctx context.Context, req *http.Request) {
	if req == nil {
		return
	}
	if ctx == nil {
		ctx = req.Context()
	}
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))
}

// WrapHTTPTransport wraps base with an OpenTelemetry client span and W3C
// traceparent/baggage propagator. Passing nil wraps http.DefaultTransport.
// Wrapping an already-traced transport is idempotent.
func WrapHTTPTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	if _, alreadyWrapped := base.(*tracingRoundTripper); alreadyWrapped {
		return base
	}
	return &tracingRoundTripper{base: base}
}

// WrapHTTPClient ensures client uses a tracing-enabled RoundTripper without
// mutating http.DefaultClient.
func WrapHTTPClient(client *http.Client) *http.Client {
	if client == nil {
		return &http.Client{Transport: WrapHTTPTransport(nil)}
	}
	if client == http.DefaultClient {
		cloned := *client
		cloned.Transport = WrapHTTPTransport(cloned.Transport)
		return &cloned
	}
	client.Transport = WrapHTTPTransport(client.Transport)
	return client
}

type tracingRoundTripper struct {
	base http.RoundTripper
}

func (t *tracingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	tracer := otel.Tracer(httpClientTracerName)
	spanName := "HTTP " + req.Method

	attrs := []attribute.KeyValue{
		attribute.String("http.request.method", req.Method),
	}
	if req.URL != nil {
		attrs = append(attrs,
			attribute.String("url.scheme", req.URL.Scheme),
			attribute.String("server.address", req.URL.Hostname()),
			attribute.String("url.path", req.URL.Path),
		)
	}

	ctx, span := tracer.Start(ctx, spanName,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attrs...),
	)
	defer span.End()

	// Clone the request before injecting headers to satisfy http.RoundTripper's
	// immutability contract and stay race-free across retries.
	outReq := req.Clone(ctx)
	InjectTraceContext(ctx, outReq)

	resp, err := t.base.RoundTrip(outReq)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}

	span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))
	if resp.StatusCode >= http.StatusInternalServerError {
		span.SetStatus(codes.Error, http.StatusText(resp.StatusCode))
	}
	return resp, nil
}

// CloseIdleConnections forwards idle connection cleanup to the wrapped transport.
func (t *tracingRoundTripper) CloseIdleConnections() {
	type idleCloser interface {
		CloseIdleConnections()
	}
	if closer, ok := t.base.(idleCloser); ok {
		closer.CloseIdleConnections()
	}
}

// Unwrap returns the underlying http.RoundTripper.
func (t *tracingRoundTripper) Unwrap() http.RoundTripper {
	return t.base
}
