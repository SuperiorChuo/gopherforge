package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-admin-kit/services/monitor/internal/gateway"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type gatewayAlertFixture struct {
	mu                          sync.Mutex
	services                    map[string]gateway.Upstream
	requests, errors, durations map[string]string
	traefikCode, prometheusCode int
	snapshotCalls, metricCalls  int
}

func newGatewayAlertFixture(t *testing.T) (*GatewayAlertMetricCollector, *gatewayAlertFixture) {
	t.Helper()
	fixture := &gatewayAlertFixture{
		services:  map[string]gateway.Upstream{"canary@docker": {Status: "enabled", ServerStatus: map[string]string{"http://never-probe.invalid": "UP"}}},
		requests:  map[string]string{"canary@docker": "30", "auth@swarm": "100"},
		errors:    map[string]string{"canary@docker": "0", "auth@swarm": "5"},
		durations: map[string]string{"canary@docker": "125", "auth@swarm": "250"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.mu.Lock()
		defer fixture.mu.Unlock()
		switch r.URL.Path {
		case "/api/rawdata":
			fixture.snapshotCalls++
			if fixture.traefikCode != 0 {
				w.WriteHeader(fixture.traefikCode)
				return
			}
			_ = json.NewEncoder(w).Encode(gateway.Snapshot{Services: fixture.services})
		case "/api/v1/query":
			fixture.metricCalls++
			if fixture.prometheusCode != 0 {
				w.WriteHeader(fixture.prometheusCode)
				return
			}
			values := fixture.requests
			query := r.URL.Query().Get("query")
			if strings.Contains(query, "histogram_quantile") {
				values = fixture.durations
			} else if strings.Contains(query, `code=~"5.."`) {
				values = fixture.errors
			}
			result := make([]any, 0, len(values))
			for service, value := range values {
				result = append(result, map[string]any{"metric": map[string]string{"service": service}, "value": []any{1, value}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": result}})
		default:
			t.Errorf("unexpected HTTP endpoint: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return NewGatewayAlertMetricCollector(nil, gateway.Config{TraefikURL: server.URL, PrometheusURL: server.URL}), fixture
}

func TestGatewayAlertServiceLifecycleAndCollectionFault(t *testing.T) {
	collector, fixture := newGatewayAlertFixture(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	collector.now = func() time.Time { return now }
	collect := func(want float64) {
		t.Helper()
		got, err := collector.CollectTargetContext(context.Background(), "gateway.service.unavailable", "canary@docker", 0)
		if err != nil || got != want {
			t.Fatalf("unavailable=%v, error=%v, want %v", got, err, want)
		}
	}
	collect(0)
	fixture.mu.Lock()
	fixture.services["api@internal"] = gateway.Upstream{}
	fixture.services["gak-policy-derived@docker"] = gateway.Upstream{}
	fixture.services["file@file"] = gateway.Upstream{}
	fixture.services["auth@swarm"] = gateway.Upstream{Status: "disabled"}
	fixture.mu.Unlock()
	now = now.Add(6 * time.Second)
	targets, err := collector.TargetsContext(context.Background())
	wantTargets := []GatewayAlertTarget{{Value: "auth@swarm", Label: "auth@swarm"}, {Value: "canary@docker", Label: "canary@docker"}}
	if err != nil || !reflect.DeepEqual(targets, wantTargets) {
		t.Fatalf("targets=%v, error=%v", targets, err)
	}
	// Returned target slices must not expose mutable cached state.
	targets[0].Value = "corrupted"
	targets, _ = collector.TargetsContext(context.Background())
	if !reflect.DeepEqual(targets, wantTargets) {
		t.Fatalf("caller mutated cached targets: %v", targets)
	}
	for _, service := range []gateway.Upstream{
		{Status: "disabled", ServerStatus: map[string]string{"ignored": "UP"}},
		{Status: "enabled", ServerStatus: map[string]string{"ignored": "DOWN"}},
		{Status: "enabled"},
	} {
		fixture.mu.Lock()
		fixture.services["canary@docker"] = service
		fixture.mu.Unlock()
		now = now.Add(6 * time.Second)
		collect(1)
	}
	fixture.mu.Lock()
	delete(fixture.services, "canary@docker")
	fixture.mu.Unlock()
	now = now.Add(6 * time.Second)
	collect(1)
	targets, _ = collector.TargetsContext(context.Background())
	if len(targets) != 1 || targets[0].Value != "auth@swarm" {
		t.Fatalf("removed service still selectable: %v", targets)
	}
	fixture.mu.Lock()
	fixture.traefikCode = http.StatusServiceUnavailable
	fixture.mu.Unlock()
	now = now.Add(6 * time.Second)
	_, err = collector.CollectTargetContext(context.Background(), "gateway.service.unavailable", "canary@docker", 0)
	if !errors.Is(err, gateway.ErrUnavailable) || errors.Is(err, ErrGatewayMetricNoData) {
		t.Fatalf("Traefik failure became a service state: %v", err)
	}
	if _, err = collector.TargetsContext(context.Background()); !errors.Is(err, gateway.ErrUnavailable) {
		t.Fatalf("target list swallowed collection fault: %v", err)
	}
	fixture.mu.Lock()
	fixture.traefikCode = 0
	fixture.services["canary@docker"] = gateway.Upstream{Status: "enabled", ServerStatus: map[string]string{"ignored": "UP"}}
	fixture.mu.Unlock()
	now = now.Add(6 * time.Second)
	collect(0)
}

func TestGatewayAlertTrafficNoDataAndThresholds(t *testing.T) {
	for _, tc := range []struct {
		name, metric, requests, value string
		minimum                       int
		missingRequest, missingValue  bool
		want                          float64
		noData                        bool
	}{
		{name: "zero 5xx with traffic", requests: "20", value: "0", want: 0},
		{name: "percentage", requests: "100", value: "5.5", want: 5.5},
		{name: "default minimum", requests: "19.99", value: "0", noData: true},
		{name: "custom minimum one", requests: "1", value: "0", minimum: 1},
		{name: "custom minimum million", requests: "1000000", value: "1", minimum: 1000000, want: 1},
		{name: "no traffic", requests: "0", value: "0", minimum: 1, noData: true},
		{name: "missing requests", missingRequest: true, value: "0", noData: true},
		{name: "NaN requests", requests: "NaN", value: "0", noData: true},
		{name: "infinite requests", requests: "+Inf", value: "0", noData: true},
		{name: "NaN error rate", requests: "100", value: "NaN", noData: true},
		{name: "infinite error rate", requests: "100", value: "+Inf", noData: true},
		{name: "missing error rate", requests: "100", missingValue: true, noData: true},
		{name: "p99 milliseconds", metric: "gateway.service.p99_ms", requests: "100", value: "125.5", want: 125.5},
		{name: "p99 insufficient traffic", metric: "gateway.service.p99_ms", requests: "5", value: "200", noData: true},
		{name: "NaN p99", metric: "gateway.service.p99_ms", requests: "100", value: "NaN", noData: true},
		{name: "infinite p99", metric: "gateway.service.p99_ms", requests: "100", value: "+Inf", noData: true},
		{name: "missing p99", metric: "gateway.service.p99_ms", requests: "100", missingValue: true, noData: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			collector, fixture := newGatewayAlertFixture(t)
			fixture.requests["canary@docker"] = tc.requests
			fixture.errors["canary@docker"] = tc.value
			fixture.durations["canary@docker"] = tc.value
			if tc.missingRequest {
				delete(fixture.requests, "canary@docker")
			}
			if tc.missingValue {
				delete(fixture.errors, "canary@docker")
				delete(fixture.durations, "canary@docker")
			}
			if tc.metric == "" {
				tc.metric = "gateway.service.error_percent"
			}
			value, err := collector.CollectTargetContext(context.Background(), tc.metric, "canary@docker", tc.minimum)
			if tc.noData {
				if !errors.Is(err, ErrGatewayMetricNoData) {
					t.Fatalf("missing data became a usable %v: %v", value, err)
				}
			} else if err != nil || value != tc.want {
				t.Fatalf("value=%v error=%v want=%v", value, err, tc.want)
			}
		})
	}
}

func TestGatewayAlertConcurrentBatchCacheRefreshAndFailure(t *testing.T) {
	collector, fixture := newGatewayAlertFixture(t)
	now := time.Now()
	collector.now = func() time.Time { return now }
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			metric, target, want := "gateway.service.error_percent", "canary@docker", float64(0)
			if i%2 == 0 {
				metric, target, want = "gateway.service.p99_ms", "auth@swarm", 250
			}
			got, err := collector.CollectTargetContext(context.Background(), metric, target, 20)
			if err != nil || got != want {
				t.Errorf("value=%v error=%v want=%v", got, err, want)
			}
		}(i)
	}
	wg.Wait()
	fixture.mu.Lock()
	if fixture.metricCalls != 3 {
		t.Errorf("60 concurrent rules made %d queries instead of 3", fixture.metricCalls)
	}
	fixture.errors["canary@docker"] = "10"
	fixture.mu.Unlock()
	value, _ := collector.CollectTargetContext(context.Background(), "gateway.service.error_percent", "canary@docker", 20)
	if value != 0 {
		t.Fatal("batch expired too soon")
	}
	now = now.Add(5 * time.Second)
	value, err := collector.CollectTargetContext(context.Background(), "gateway.service.error_percent", "canary@docker", 20)
	if err != nil || value != 10 {
		t.Fatalf("cache failed to refresh: %v, %v", value, err)
	}
	fixture.mu.Lock()
	if fixture.metricCalls != 6 {
		t.Errorf("refresh did not run one batch: %d", fixture.metricCalls)
	}
	fixture.prometheusCode = http.StatusServiceUnavailable
	fixture.mu.Unlock()
	now = now.Add(5 * time.Second)
	for range 5 {
		_, err := collector.CollectTargetContext(context.Background(), "gateway.service.error_percent", "canary@docker", 20)
		if !errors.Is(err, gateway.ErrUnavailable) || errors.Is(err, ErrGatewayMetricNoData) {
			t.Fatalf("upstream failure masked by stale or zero metrics: %v", err)
		}
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if fixture.metricCalls != 7 {
		t.Fatalf("failed collection was repeated for each rule: %d calls", fixture.metricCalls)
	}
}

func TestGatewayAlertPolicyFailureRecoveryAndPendingTimeout(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	collector := NewGatewayAlertMetricCollector(db, gateway.Config{})
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	collector.now = func() time.Time { return now }
	query := `SELECT .* FROM "public"\."gateway_state" WHERE .*`
	expectState := func(status string, updatedAt time.Time) {
		mock.ExpectQuery(query).WithArgs(1, 1).WillReturnRows(sqlmock.NewRows([]string{"id", "status", "updated_at"}).AddRow(1, status, updatedAt))
	}
	collect := func(want float64) {
		t.Helper()
		value, err := collector.CollectTargetContext(context.Background(), "gateway.policy.failed", "", 0)
		if err != nil || value != want {
			t.Fatalf("policy value=%v error=%v want=%v", value, err, want)
		}
	}
	expectState("failed", now)
	collect(1)
	collect(1) // Shared policy cache.
	now = now.Add(6 * time.Second)
	expectState("applied", now)
	collect(0)
	now = now.Add(6 * time.Second)
	expectState("pending", now.Add(-2*time.Minute))
	collect(0) // Exactly two minutes is still pending.
	now = now.Add(time.Second)
	collect(1) // Timeout is reevaluated even while the DB state is cached.
	now = now.Add(6 * time.Second)
	expectState("pending", now)
	collect(0)
	now = now.Add(6 * time.Second)
	dbFailure := errors.New("database unavailable")
	mock.ExpectQuery(query).WithArgs(1, 1).WillReturnError(dbFailure)
	_, err = collector.CollectTargetContext(context.Background(), "gateway.policy.failed", "", 0)
	if !errors.Is(err, dbFailure) {
		t.Fatalf("database failure was swallowed: %v", err)
	}
	now = now.Add(6 * time.Second)
	mock.ExpectQuery(query).WithArgs(1, 1).WillReturnRows(sqlmock.NewRows([]string{"id", "status", "updated_at"}))
	_, err = collector.CollectTargetContext(context.Background(), "gateway.policy.failed", "", 0)
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing policy row became a healthy zero: %v", err)
	}
	for _, state := range []gateway.State{{Status: "unexpected", UpdatedAt: now}, {Status: "pending"}} {
		now = now.Add(6 * time.Second)
		expectState(state.Status, state.UpdatedAt)
		_, err = collector.CollectTargetContext(context.Background(), "gateway.policy.failed", "", 0)
		if !errors.Is(err, ErrGatewayMetricNoData) {
			t.Fatalf("invalid policy state became a healthy zero: %v", err)
		}
	}
	if _, err = collector.CollectTargetContext(context.Background(), "gateway.policy.failed", "auth@swarm", 0); !errors.Is(err, ErrInvalidAlertMetric) {
		t.Fatalf("policy target accepted: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGatewayAlertRejectsInvalidInputBeforeHTTP(t *testing.T) {
	collector, fixture := newGatewayAlertFixture(t)
	for _, tc := range []struct {
		metric, target string
		minimum        int
	}{
		{"unknown", "canary@docker", 0},
		{"gateway.service.unavailable", "", 0},
		{"gateway.service.unavailable", "api@internal", 0},
		{"gateway.service.unavailable", "gak-policy-derived@docker", 0},
		{"gateway.service.error_percent", `canary@docker"} or vector(0)`, 0},
		{"gateway.service.error_percent", "canary@docker", -1},
		{"gateway.service.p99_ms", "canary@docker", 1000001},
		{"gateway.policy.failed", "canary@docker", 0},
	} {
		if _, err := collector.CollectTargetContext(context.Background(), tc.metric, tc.target, tc.minimum); !errors.Is(err, ErrInvalidAlertMetric) {
			t.Errorf("invalid input accepted: %+v error=%v", tc, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := collector.CollectTargetContext(ctx, "gateway.service.error_percent", "canary@docker", 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context ignored: %v", err)
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if fixture.metricCalls != 0 || fixture.snapshotCalls != 0 {
		t.Fatalf("invalid input made HTTP calls: metrics=%d services=%d", fixture.metricCalls, fixture.snapshotCalls)
	}
}

func TestGatewayAlertCacheCancellation(t *testing.T) {
	var cache gatewayAlertCache[int]
	started := make(chan struct{})
	release := make(chan struct{})
	leaderDone := make(chan error, 1)
	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	go func() {
		_, err := cache.get(leaderCtx, time.Now, func(ctx context.Context) (int, error) {
			close(started)
			<-release
			return 0, ctx.Err()
		})
		leaderDone <- err
	}()
	<-started
	waiterCtx, cancelWaiter := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelWaiter()
	_, err := cache.get(waiterCtx, time.Now, func(context.Context) (int, error) {
		return 0, fmt.Errorf("waiter must not launch a second concurrent load")
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting caller could not cancel independently: %v", err)
	}
	cancelLeader()
	close(release)
	if err := <-leaderDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled leader returned %v", err)
	}
	value, err := cache.get(context.Background(), time.Now, func(context.Context) (int, error) { return 42, nil })
	if err != nil || value != 42 {
		t.Fatalf("cancellation poisoned cache: value=%v error=%v", value, err)
	}
}
