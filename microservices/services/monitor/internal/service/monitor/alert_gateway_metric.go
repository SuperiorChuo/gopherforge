package monitor

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/monitor/internal/gateway"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
)

// ErrGatewayMetricNoData means there is no usable observation, rather than a
// healthy zero. Callers must preserve alert state when this error is returned.
var ErrGatewayMetricNoData = errors.New("gateway metric has no data")

const gatewayAlertCacheTTL = 5 * time.Second

// GatewayAlertTarget identifies an existing Docker/Swarm Traefik service.
type GatewayAlertTarget struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// GatewayAlertMetricCollector shares short-lived batches across all rules.
// Configuration is supplied by the server, never by the alert rule.
type GatewayAlertMetricCollector struct {
	db       *gorm.DB
	client   *gateway.Client
	now      func() time.Time
	services gatewayAlertCache[map[string]gateway.Upstream]
	metrics  gatewayAlertCache[gateway.AlertMetrics]
	policy   gatewayAlertCache[gateway.State]
}

func NewGatewayAlertMetricCollector(db *gorm.DB, cfg gateway.Config) *GatewayAlertMetricCollector {
	return &GatewayAlertMetricCollector{
		db: db, client: gateway.NewClient(cfg.TraefikURL, cfg.PrometheusURL), now: time.Now,
	}
}

func (c *GatewayAlertMetricCollector) TargetsContext(ctx context.Context) ([]GatewayAlertTarget, error) {
	if c == nil || c.client == nil {
		return nil, errors.New("gateway alert collector is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	services, err := c.services.get(ctx, c.now, c.client.AlertServices)
	if err != nil {
		return nil, err
	}
	targets := make([]GatewayAlertTarget, 0, len(services))
	for name := range services {
		if gatewayAlertServiceTarget(name) {
			targets = append(targets, GatewayAlertTarget{Value: name, Label: name})
		}
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].Value < targets[j].Value })
	return targets, nil
}

func (c *GatewayAlertMetricCollector) CollectTargetContext(ctx context.Context, metric, target string, minRequests int) (float64, error) {
	if c == nil || c.client == nil {
		return 0, errors.New("gateway alert collector is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if metric == "gateway.policy.failed" {
		if target != "" {
			return 0, fmt.Errorf("%w: gateway policy target must be empty", ErrInvalidAlertMetric)
		}
		return c.policyFailed(ctx)
	}
	switch metric {
	case "gateway.service.unavailable", "gateway.service.error_percent", "gateway.service.p99_ms":
	default:
		return 0, ErrInvalidAlertMetric
	}
	if !gatewayAlertServiceTarget(target) {
		return 0, fmt.Errorf("%w: expected a Docker/Swarm service target", ErrInvalidAlertMetric)
	}
	if metric == "gateway.service.unavailable" {
		services, err := c.services.get(ctx, c.now, c.client.AlertServices)
		if err != nil {
			return 0, err
		}
		service, exists := services[target]
		if !exists || service.Status == "disabled" {
			return 1, nil
		}
		for _, status := range service.ServerStatus {
			if status == "UP" {
				return 0, nil
			}
		}
		return 1, nil
	}
	if minRequests == 0 {
		minRequests = 20
	}
	if minRequests < 1 || minRequests > 1000000 {
		return 0, fmt.Errorf("%w: min requests must be 1–1000000", ErrInvalidAlertMetric)
	}
	metrics, err := c.metrics.get(ctx, c.now, c.client.AlertMetrics)
	if err != nil {
		return 0, err
	}
	requests, exists := metrics.RequestIncrease[target]
	if !exists || requests < float64(minRequests) {
		return 0, fmt.Errorf("%w: insufficient requests in the last five minutes", ErrGatewayMetricNoData)
	}
	values := metrics.ErrorPercent
	if metric == "gateway.service.p99_ms" {
		values = metrics.P99MS
	}
	value, exists := values[target]
	if !exists {
		return 0, fmt.Errorf("%w: missing or non-finite service observation", ErrGatewayMetricNoData)
	}
	return value, nil
}

func (c *GatewayAlertMetricCollector) policyFailed(ctx context.Context) (float64, error) {
	state, err := c.policy.get(ctx, c.now, func(ctx context.Context) (gateway.State, error) {
		var state gateway.State
		if c.db == nil {
			return state, errors.New("gateway policy database is not configured")
		}
		err := dbscope.Worker(c.db.WithContext(ctx)).Table("public.gateway_state").First(&state, 1).Error
		return state, err
	})
	if err != nil {
		return 0, err
	}
	switch state.Status {
	case "failed":
		return 1, nil
	case "applied":
		return 0, nil
	case "pending":
		if state.UpdatedAt.IsZero() {
			return 0, fmt.Errorf("%w: pending policy timestamp is missing", ErrGatewayMetricNoData)
		}
		if c.now().Sub(state.UpdatedAt) > 2*time.Minute {
			return 1, nil
		}
		return 0, nil
	default:
		return 0, fmt.Errorf("%w: unknown policy status", ErrGatewayMetricNoData)
	}
}

func gatewayAlertServiceTarget(target string) bool {
	name, provider, ok := strings.Cut(target, "@")
	return ok && name != "" && !strings.Contains(name, "gak-policy-") && (provider == "docker" || provider == "swarm")
}

// Values are immutable after loading. A single in-flight load is shared while
// waiters can cancel independently; upstream failures are cached too, so an
// outage cannot fan out one request per rule. Canceled loads are never cached.
type gatewayAlertCache[T any] struct {
	mu      sync.Mutex
	loading chan struct{}
	expires time.Time
	value   T
	err     error
}

func (c *gatewayAlertCache[T]) get(ctx context.Context, now func() time.Time, load func(context.Context) (T, error)) (T, error) {
	for {
		var zero T
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		c.mu.Lock()
		if now().Before(c.expires) {
			value, err := c.value, c.err
			c.mu.Unlock()
			return value, err
		}
		if c.loading != nil {
			loading := c.loading
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return zero, ctx.Err()
			case <-loading:
				continue
			}
		}
		c.loading = make(chan struct{})
		c.mu.Unlock()
		value, err := load(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		c.mu.Lock()
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			c.value, c.err = value, err
			c.expires = now().Add(gatewayAlertCacheTTL)
		}
		close(c.loading)
		c.loading = nil
		c.mu.Unlock()
		return value, err
	}
}
