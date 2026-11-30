package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTrendsRealMatrixGapsAndAggregation(t *testing.T) {
	var queriesMu sync.Mutex
	queries := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query_range" {
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
		start, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
		query := r.URL.Query().Get("query")
		queriesMu.Lock()
		queries = append(queries, query)
		queriesMu.Unlock()
		values := [][]any{{start, "0"}, {start + 30, "NaN"}, {start + 90, "5"}}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": []any{map[string]any{"values": values}}}})
	}))
	defer server.Close()
	client := NewClient("", server.URL)
	result, err := client.trends(context.Background(), "", "1h", time.Unix(1800000000, 0), time.Unix(1800000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Points) != 121 || result.StepSeconds != 30 || result.End-result.Start != 3600000 {
		t.Fatalf("wrong window: %#v", result)
	}
	first := result.Points[0]
	if first.QPS == nil || *first.QPS != 0 || first.ErrorPercent == nil || *first.ErrorPercent != 0 {
		t.Fatal("observed zero must remain zero")
	}
	for _, index := range []int{1, 2, 120} {
		if p := result.Points[index]; p.QPS != nil || p.ErrorPercent != nil || p.P99MS != nil {
			t.Fatalf("missing data became a value: %#v", p)
		}
	}
	if *result.Points[3].QPS != 5 {
		t.Fatal("timestamp grid mismatch")
	}
	if len(queries) != 3 {
		t.Fatalf("queries=%d", len(queries))
	}
	for _, query := range queries {
		if strings.Contains(query, "avg(") || strings.Contains(query, "by(service") || !strings.Contains(query, `service=~".+@(docker|swarm)"`) {
			t.Fatalf("invalid aggregate: %s", query)
		}
	}
	if _, err = client.trends(context.Background(), "auth@swarm", "1h", time.Unix(1800000000, 0), time.Unix(1800000000, 0)); err != nil {
		t.Fatal(err)
	}
	for _, query := range queries[3:] {
		if !strings.Contains(query, `service="auth@swarm"`) {
			t.Fatalf("missing literal service: %s", query)
		}
	}
}

func TestTrendsRejectsInvalidInputAndUpstream(t *testing.T) {
	client := NewClient("", "http://unused.invalid")
	for _, input := range [][2]string{{"auth\"}@swarm", "1h"}, {"auth@internal", "1h"}, {"auth@swarm", "7d"}, {strings.Repeat("a", 161) + "@swarm", "1h"}} {
		if _, err := client.trends(context.Background(), input[0], input[1], time.Now(), time.Now()); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted %v: %v", input, err)
		}
	}
	for _, body := range []string{
		`{"status":"success","data":{"resultType":"vector","result":[]}}`,
		`{"status":"error","data":{"resultType":"matrix","result":[]}}`,
		`{"status":"success","data":{"resultType":"matrix","result":[{"values":[[0,"1"],[0,"2"]]}]}}`,
		`{"status":"success","data":{"resultType":"matrix","result":[{"values":[[1,"1"]]}]}}`,
		`{"status":"success","data":{"resultType":"matrix","result":[{"values":[]},{"values":[]}]}}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		_, err := NewClient("", server.URL).trendMatrix(context.Background(), "fixed", 0, 60, 30)
		server.Close()
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("accepted invalid matrix %s: %v", body, err)
		}
	}
}

func TestTrendsConcurrentCacheAndCancelledWaiter(t *testing.T) {
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		once.Do(func() { close(started) })
		<-release
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
	}))
	defer server.Close()
	svc := NewService(nil, nil, Config{PrometheusURL: server.URL})
	done := make(chan error, 1)
	go func() { _, err := svc.Trends(context.Background(), "auth@swarm", "24h"); done <- err }()
	<-started
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.Trends(cancelled, "auth@swarm", "24h"); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter cancellation: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := svc.Trends(context.Background(), "auth@swarm", "24h")
			if err != nil || len(v.Points) != 289 {
				t.Errorf("cached result: points=%d err=%v", len(v.Points), err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 3 {
		t.Fatalf("expected three shared upstream calls, got %d", calls.Load())
	}
}
