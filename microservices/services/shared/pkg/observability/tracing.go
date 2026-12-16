package observability

import (
	"context"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"
)

const (
	defaultOTLPEndpoint    = "localhost:4317"
	defaultEnvOTLPEndpoint = "otel-collector:4317"
)

// Config describes process-level OpenTelemetry tracer provider setup.
type Config struct {
	Enabled        bool
	ServiceName    string
	ServiceVersion string
	Environment    string
	OTLPEndpoint   string
	Insecure       *bool
	SampleRatio    float64
}

// ConfigFromEnv builds a Config from environment variables for services that
// configure tracing through env vars rather than structured config files.
func ConfigFromEnv(serviceName string) Config {
	return Config{
		Enabled: strings.EqualFold(strings.TrimSpace(os.Getenv("TRACING_ENABLED")), "true"),
		ServiceName: fallbackString(
			os.Getenv("OTEL_SERVICE_NAME"),
			fallbackString(os.Getenv("TRACING_SERVICE_NAME"), fallbackString(serviceName, "go-admin-kit")),
		),
		ServiceVersion: resolveServiceVersion(""),
		Environment: fallbackString(
			os.Getenv("TRACING_ENVIRONMENT"),
			fallbackString(os.Getenv("APP_ENV"), "development"),
		),
		OTLPEndpoint: fallbackString(
			os.Getenv("TRACING_OTLP_ENDPOINT"),
			fallbackString(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"), defaultEnvOTLPEndpoint),
		),
		Insecure:    parseOptionalBool(os.Getenv("TRACING_INSECURE")),
		SampleRatio: parseSampleRatio(os.Getenv("TRACING_SAMPLE_RATIO"), 1.0),
	}
}

// InitTracer installs the process-level OpenTelemetry tracer provider and W3C propagators.
// When Enabled is false, it returns a no-op shutdown function without installing a provider.
func InitTracer(ctx context.Context, cfg Config) (func(context.Context) error, error) {
	if !cfg.Enabled {
		return func(context.Context) error { return nil }, nil
	}

	endpoint, insecure := resolveOTLPEndpoint(cfg)
	exporterOpts := []otlptracegrpc.Option{
		otlptracegrpc.WithEndpoint(endpoint),
	}
	if insecure {
		exporterOpts = append(exporterOpts, otlptracegrpc.WithInsecure())
	}

	exporter, err := otlptracegrpc.New(ctx, exporterOpts...)
	if err != nil {
		return nil, err
	}

	res, err := buildResource(ctx, cfg)
	if err != nil {
		_ = exporter.Shutdown(ctx)
		return nil, err
	}

	provider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(normalizeSampleRatio(cfg.SampleRatio)))),
	)
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(
		propagation.NewCompositeTextMapPropagator(
			propagation.TraceContext{},
			propagation.Baggage{},
		),
	)

	return provider.Shutdown, nil
}

// InitTracerFromEnv initializes tracing from environment variables by delegating to InitTracer.
// When TRACING_ENABLED is not "true", it returns a no-op shutdown function.
func InitTracerFromEnv(ctx context.Context, serviceName string) (shutdown func(context.Context) error, err error) {
	cfg := ConfigFromEnv(serviceName)
	baseShutdown, err := InitTracer(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if !cfg.Enabled {
		return baseShutdown, nil
	}
	return func(shutdownCtx context.Context) error {
		if _, hasDeadline := shutdownCtx.Deadline(); !hasDeadline {
			var cancel context.CancelFunc
			shutdownCtx, cancel = context.WithTimeout(shutdownCtx, 5*time.Second)
			defer cancel()
		}
		return baseShutdown(shutdownCtx)
	}, nil
}

func buildResource(ctx context.Context, cfg Config) (*resource.Resource, error) {
	env := fallbackString(cfg.Environment, "development")
	attrs := []attribute.KeyValue{
		semconv.ServiceName(fallbackString(cfg.ServiceName, "go-admin-kit")),
		attribute.String("deployment.environment", env),
		attribute.String("deployment.environment.name", env),
	}
	if version := resolveServiceVersion(cfg.ServiceVersion); version != "" {
		attrs = append(attrs, semconv.ServiceVersion(version))
	}
	return resource.New(ctx, resource.WithAttributes(attrs...))
}

func resolveServiceVersion(explicit string) string {
	return fallbackString(
		explicit,
		fallbackString(
			os.Getenv("SERVICE_VERSION"),
			fallbackString(os.Getenv("APP_VERSION"), os.Getenv("OTEL_SERVICE_VERSION")),
		),
	)
}

func resolveOTLPEndpoint(cfg Config) (string, bool) {
	endpoint, insecure := normalizeOTLPEndpoint(cfg.OTLPEndpoint)
	if cfg.Insecure != nil {
		return endpoint, *cfg.Insecure
	}
	if envInsecure := parseOptionalBool(os.Getenv("TRACING_INSECURE")); envInsecure != nil {
		return endpoint, *envInsecure
	}
	return endpoint, insecure
}

func normalizeSampleRatio(ratio float64) float64 {
	switch {
	case math.IsNaN(ratio) || ratio < 0:
		return 0
	case math.IsInf(ratio, 1) || ratio > 1:
		return 1
	default:
		return ratio
	}
}

func parseSampleRatio(raw string, fallback float64) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return normalizeSampleRatio(fallback)
	}
	parsed, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return normalizeSampleRatio(fallback)
	}
	return normalizeSampleRatio(parsed)
}

func parseOptionalBool(raw string) *bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes":
		v := true
		return &v
	case "false", "0", "no":
		v := false
		return &v
	default:
		return nil
	}
}

func normalizeOTLPEndpoint(endpoint string) (string, bool) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return defaultOTLPEndpoint, true
	}

	parsed, err := url.Parse(endpoint)
	if err == nil && parsed.Scheme != "" && parsed.Host != "" {
		return parsed.Host, parsed.Scheme != "https"
	}

	endpoint = strings.TrimPrefix(endpoint, "http://")
	endpoint = strings.TrimPrefix(endpoint, "https://")
	if slash := strings.Index(endpoint, "/"); slash >= 0 {
		endpoint = endpoint[:slash]
	}
	if endpoint == "" {
		return defaultOTLPEndpoint, true
	}
	return endpoint, true
}

func fallbackString(value string, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}
