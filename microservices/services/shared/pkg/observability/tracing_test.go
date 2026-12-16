package observability

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

func TestInitTracerDisabledReturnsNoop(t *testing.T) {
	shutdown, err := InitTracer(context.Background(), Config{Enabled: false})
	if err != nil {
		t.Fatalf("disabled tracing should not fail: %v", err)
	}
	if shutdown == nil {
		t.Fatal("expected a shutdown function")
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("noop shutdown failed: %v", err)
	}
}

func TestNormalizeSampleRatio(t *testing.T) {
	cases := []struct {
		in   float64
		want float64
	}{
		{-0.2, 0},
		{0, 0},
		{0.25, 0.25},
		{1, 1},
		{1.8, 1},
		{math.NaN(), 0},
		{math.Inf(1), 1},
		{math.Inf(-1), 0},
	}
	for _, tc := range cases {
		if got := normalizeSampleRatio(tc.in); got != tc.want {
			t.Fatalf("normalizeSampleRatio(%v)=%v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeOTLPEndpoint(t *testing.T) {
	cases := []struct {
		in        string
		wantHost  string
		wantInsec bool
	}{
		{"", defaultOTLPEndpoint, true},
		{"  ", defaultOTLPEndpoint, true},
		{"otel-collector:4317", "otel-collector:4317", true},
		{"http://otel-collector:4317", "otel-collector:4317", true},
		{"https://otel-collector:4317", "otel-collector:4317", false},
		{"http://otel-collector:4317/v1/traces", "otel-collector:4317", true},
		{"https://", defaultOTLPEndpoint, true},
	}
	for _, tc := range cases {
		host, insecure := normalizeOTLPEndpoint(tc.in)
		if host != tc.wantHost || insecure != tc.wantInsec {
			t.Fatalf("normalizeOTLPEndpoint(%q)=(%q,%v), want (%q,%v)", tc.in, host, insecure, tc.wantHost, tc.wantInsec)
		}
	}
}

func TestFallbackString(t *testing.T) {
	if got := fallbackString("  system  ", "go-admin-kit"); got != "system" {
		t.Fatalf("fallbackString trimmed value = %q", got)
	}
	if got := fallbackString("   ", "go-admin-kit"); got != "go-admin-kit" {
		t.Fatalf("fallbackString empty = %q", got)
	}
}

func clearTracingEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"TRACING_ENABLED",
		"OTEL_SERVICE_NAME",
		"TRACING_SERVICE_NAME",
		"TRACING_ENVIRONMENT",
		"APP_ENV",
		"TRACING_OTLP_ENDPOINT",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"TRACING_INSECURE",
		"TRACING_SAMPLE_RATIO",
		"SERVICE_VERSION",
		"APP_VERSION",
		"OTEL_SERVICE_VERSION",
	} {
		t.Setenv(key, "")
	}
}

func TestConfigFromEnvDefaultsAndOverrides(t *testing.T) {
	clearTracingEnv(t)

	defaults := ConfigFromEnv("notify")
	if defaults.Enabled {
		t.Fatal("expected tracing disabled by default")
	}
	if defaults.ServiceName != "notify" {
		t.Fatalf("ServiceName = %q, want notify", defaults.ServiceName)
	}
	if defaults.ServiceVersion != "" {
		t.Fatalf("ServiceVersion = %q, want empty when unset", defaults.ServiceVersion)
	}
	if defaults.Environment != "development" {
		t.Fatalf("Environment = %q, want development", defaults.Environment)
	}
	if defaults.OTLPEndpoint != defaultEnvOTLPEndpoint {
		t.Fatalf("OTLPEndpoint = %q, want %q", defaults.OTLPEndpoint, defaultEnvOTLPEndpoint)
	}
	if defaults.Insecure != nil {
		t.Fatalf("Insecure = %v, want nil when TRACING_INSECURE unset", *defaults.Insecure)
	}
	if defaults.SampleRatio != 1.0 {
		t.Fatalf("SampleRatio = %v, want 1.0", defaults.SampleRatio)
	}

	// Verify overrides: sample ratio clamping, TLS/insecure, environment, service name, and version precedence.
	t.Setenv("TRACING_ENABLED", "TRUE")
	t.Setenv("TRACING_SERVICE_NAME", "go-admin-kit-notify")
	t.Setenv("TRACING_ENVIRONMENT", "staging")
	t.Setenv("APP_ENV", "production")
	t.Setenv("TRACING_OTLP_ENDPOINT", "https://otel.internal:4317")
	t.Setenv("TRACING_SAMPLE_RATIO", "0.25")
	t.Setenv("APP_VERSION", "v2.2.0")

	cfg := ConfigFromEnv("notify")
	if !cfg.Enabled {
		t.Fatal("expected Enabled=true")
	}
	if cfg.ServiceName != "go-admin-kit-notify" {
		t.Fatalf("ServiceName = %q, want go-admin-kit-notify", cfg.ServiceName)
	}
	if cfg.Environment != "staging" {
		t.Fatalf("Environment = %q, want staging", cfg.Environment)
	}
	if cfg.ServiceVersion != "v2.2.0" {
		t.Fatalf("ServiceVersion = %q, want v2.2.0", cfg.ServiceVersion)
	}
	if cfg.SampleRatio != 0.25 {
		t.Fatalf("SampleRatio = %v, want 0.25", cfg.SampleRatio)
	}
	host, insecure := resolveOTLPEndpoint(cfg)
	if host != "otel.internal:4317" || insecure {
		t.Fatalf("resolveOTLPEndpoint(https) = (%q, %v), want (otel.internal:4317, false)", host, insecure)
	}

	// SERVICE_VERSION overrides APP_VERSION, OTEL_SERVICE_NAME overrides TRACING_SERVICE_NAME,
	// TRACING_INSECURE explicitly overrides scheme default, and out-of-range ratios clamp to [0,1].
	t.Setenv("OTEL_SERVICE_NAME", "otel-override")
	t.Setenv("SERVICE_VERSION", "v2.3.1")
	t.Setenv("TRACING_OTLP_ENDPOINT", "otel-collector:4317")
	t.Setenv("TRACING_INSECURE", "false")
	t.Setenv("TRACING_SAMPLE_RATIO", "1.75")

	cfg2 := ConfigFromEnv("notify")
	if cfg2.ServiceName != "otel-override" {
		t.Fatalf("ServiceName = %q, want otel-override", cfg2.ServiceName)
	}
	if cfg2.ServiceVersion != "v2.3.1" {
		t.Fatalf("ServiceVersion = %q, want v2.3.1", cfg2.ServiceVersion)
	}
	if cfg2.SampleRatio != 1.0 {
		t.Fatalf("SampleRatio = %v, want 1.0", cfg2.SampleRatio)
	}
	host, insecure = resolveOTLPEndpoint(cfg2)
	if host != "otel-collector:4317" || insecure {
		t.Fatalf("resolveOTLPEndpoint(TRACING_INSECURE=false) = (%q, %v), want (otel-collector:4317, false)", host, insecure)
	}

	// Negative ratio clamps to 0; explicit 0 stays 0; invalid falls back to 1.0.
	t.Setenv("TRACING_SAMPLE_RATIO", "-0.5")
	if got := ConfigFromEnv("notify").SampleRatio; got != 0 {
		t.Fatalf("negative sample ratio = %v, want 0", got)
	}
	t.Setenv("TRACING_SAMPLE_RATIO", "0")
	if got := ConfigFromEnv("notify").SampleRatio; got != 0 {
		t.Fatalf("zero sample ratio = %v, want 0", got)
	}
	t.Setenv("TRACING_SAMPLE_RATIO", "not-a-float")
	if got := ConfigFromEnv("notify").SampleRatio; got != 1.0 {
		t.Fatalf("invalid sample ratio = %v, want 1.0", got)
	}

	// Explicit TRACING_INSECURE=true overrides https:// scheme.
	t.Setenv("TRACING_OTLP_ENDPOINT", "https://otel.internal:4317")
	t.Setenv("TRACING_INSECURE", "true")
	host, insecure = resolveOTLPEndpoint(ConfigFromEnv("notify"))
	if host != "otel.internal:4317" || !insecure {
		t.Fatalf("resolveOTLPEndpoint(TRACING_INSECURE=true) = (%q, %v), want (otel.internal:4317, true)", host, insecure)
	}
}

func TestBuildResourceAttributes(t *testing.T) {
	clearTracingEnv(t)

	// Without version env vars, service.version is omitted (never hardcoded "1.0.0").
	res, err := buildResource(context.Background(), Config{
		ServiceName: "im",
		Environment: "production",
	})
	if err != nil {
		t.Fatalf("buildResource failed: %v", err)
	}
	attrs := attrsByKey(res.Attributes())
	assertAttr(t, attrs, "service.name", "im")
	assertAttr(t, attrs, "deployment.environment", "production")
	assertAttr(t, attrs, "deployment.environment.name", "production")
	if _, exists := attrs["service.version"]; exists {
		t.Fatalf("expected service.version omitted when unset, got %v", attrs["service.version"])
	}

	t.Setenv("SERVICE_VERSION", "v2.2.0-rc1")
	resWithVersion, err := buildResource(context.Background(), ConfigFromEnv("im"))
	if err != nil {
		t.Fatalf("buildResource with version failed: %v", err)
	}
	attrsWithVersion := attrsByKey(resWithVersion.Attributes())
	assertAttr(t, attrsWithVersion, "service.version", "v2.2.0-rc1")
}

func TestInitTracerFromEnvInstallsParentBasedSamplerAndCompositePropagator(t *testing.T) {
	clearTracingEnv(t)
	prevProvider := otel.GetTracerProvider()
	prevPropagator := otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(prevProvider)
		otel.SetTextMapPropagator(prevPropagator)
	})

	// Disabled path is a clean noop.
	noopShutdown, err := InitTracerFromEnv(context.Background(), "bpm")
	if err != nil {
		t.Fatalf("disabled InitTracerFromEnv failed: %v", err)
	}
	if err := noopShutdown(context.Background()); err != nil {
		t.Fatalf("noop shutdown failed: %v", err)
	}

	// Enabled with ratio=0: root spans are unsampled, remote sampled parents stay sampled,
	// and composite TraceContext + Baggage propagator is installed.
	t.Setenv("TRACING_ENABLED", "true")
	t.Setenv("TRACING_OTLP_ENDPOINT", "127.0.0.1:4317")
	t.Setenv("TRACING_ENVIRONMENT", "production")
	t.Setenv("TRACING_SAMPLE_RATIO", "0")
	t.Setenv("APP_VERSION", "v2.2.0")

	shutdown, err := InitTracerFromEnv(context.Background(), "bpm")
	if err != nil {
		t.Fatalf("InitTracerFromEnv failed: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = shutdown(ctx)
	})

	fields := otel.GetTextMapPropagator().Fields()
	for _, wantField := range []string{"traceparent", "tracestate", "baggage"} {
		if !slices.Contains(fields, wantField) {
			t.Fatalf("expected propagator field %q in %v", wantField, fields)
		}
	}

	_, rootSpan := otel.Tracer("bpm").Start(context.Background(), "root-op")
	if rootSpan.SpanContext().IsSampled() {
		t.Fatal("expected TRACING_SAMPLE_RATIO=0 to drop unsampled root spans instead of AlwaysSample")
	}
	rootSpan.End()

	carrier := propagation.MapCarrier{
		"traceparent": "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
	}
	parentCtx := otel.GetTextMapPropagator().Extract(context.Background(), carrier)
	_, childSpan := otel.Tracer("bpm").Start(parentCtx, "child-op")
	if !childSpan.SpanContext().IsSampled() {
		t.Fatal("expected ParentBased sampler to keep sampled remote parent spans")
	}
	if childSpan.SpanContext().TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("unexpected child trace id: %s", childSpan.SpanContext().TraceID())
	}
	childSpan.End()

	// Ensure span context type stays compatible.
	_ = trace.SpanContextFromContext(parentCtx)
}
