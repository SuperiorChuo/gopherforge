package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAlertMetricsFixedBatch(t *testing.T) {
	queries := map[string]string{
		alertRequestIncreaseQuery: "42",
		alertErrorPercentQuery:    "0",
		alertP99MSQuery:           "125",
	}
	calls := make(map[string]int)
	var evaluationTime string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		query := r.URL.Query().Get("query")
		value, ok := queries[query]
		if !ok {
			t.Errorf("unexpected query: %s", query)
		}
		calls[query]++
		at := r.URL.Query().Get("time")
		if _, err := time.Parse(time.RFC3339Nano, at); err != nil {
			t.Errorf("invalid evaluation time: %q", at)
		}
		if evaluationTime != "" && at != evaluationTime {
			t.Error("batch queries used different evaluation timestamps")
		}
		evaluationTime = at
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"service":"auth@swarm"},"value":[1,%q]}]}}`, value)
	}))
	defer server.Close()
	result, err := NewClient("", server.URL).AlertMetrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.RequestIncrease["auth@swarm"] != 42 || result.ErrorPercent["auth@swarm"] != 0 || result.P99MS["auth@swarm"] != 125 {
		t.Fatalf("wrong metrics: %+v", result)
	}
	if _, exists := result.ErrorPercent["auth@swarm"]; !exists {
		t.Fatal("zero-error observation was dropped")
	}
	if len(calls) != 3 {
		t.Fatalf("expected exactly three batch queries: %v", calls)
	}
	for _, count := range calls {
		if count != 1 {
			t.Fatalf("query repeated: %v", calls)
		}
	}
	if !strings.Contains(alertRequestIncreaseQuery, "sum by(service) (increase(") || !strings.Contains(alertRequestIncreaseQuery, "[5m]") {
		t.Fatal("sample gate must use five-minute request increase")
	}
	if !strings.Contains(alertErrorPercentQuery, `code=~"5.."`) || !strings.Contains(alertErrorPercentQuery, "or on(service) (0 * sum by(service)") {
		t.Fatal("error numerator must include a zero only for an observed request series")
	}
}

func TestAlertMetricsMissingAndNonFiniteAreAbsent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[
			{"metric":{"service":"nan@swarm"},"value":[1,"NaN"]},
			{"metric":{"service":"inf@docker"},"value":[1,"+Inf"]},
			{"metric":{"service":"negative@docker"},"value":[1,"-1"]},
			{"metric":{"service":"bad@swarm"},"value":[1,"bad"]},
			{"metric":{"service":"missing@swarm"},"value":[1]},
			{"metric":{"service":"healthy@swarm"},"value":[1,"0"]}
		]}}`))
	}))
	defer server.Close()
	result, err := NewClient("", server.URL).AlertMetrics(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, values := range []map[string]float64{result.RequestIncrease, result.ErrorPercent, result.P99MS} {
		if len(values) != 1 {
			t.Fatalf("invalid observation was retained: %v", values)
		}
		if value, ok := values["healthy@swarm"]; !ok || value != 0 {
			t.Fatalf("finite zero was dropped: %v", values)
		}
	}
}

func TestAlertMetricsRejectsUpstreamFailureAndMalformedData(t *testing.T) {
	for _, body := range []string{
		`{"status":"error","error":"failed"}`,
		`{"status":"success","data":{"resultType":"scalar","result":[1,"0"]}}`,
		`{"status":"success","data":{"resultType":"vector"}}`,
		`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"service":"auth@swarm"},"value":[1,"0"]},{"metric":{"service":"auth@swarm"},"value":[1,"1"]}]}}`,
		`{`,
	} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
			defer server.Close()
			if _, err := NewClient("", server.URL).AlertMetrics(context.Background()); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("upstream failure did not propagate: %v", err)
			}
		})
	}
}

func TestAlertMetricsReusesHTTPBounds(t *testing.T) {
	var redirected atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer destination.Close()
	for _, behavior := range []string{"redirect", "oversize", "HTTP error", "timeout"} {
		t.Run(behavior, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch behavior {
				case "redirect":
					http.Redirect(w, r, destination.URL, http.StatusFound)
				case "oversize":
					_ = json.NewEncoder(w).Encode(map[string]string{"large": strings.Repeat("x", 4*1024*1024)})
				case "HTTP error":
					w.WriteHeader(http.StatusServiceUnavailable)
				case "timeout":
					<-r.Context().Done()
				}
			}))
			defer server.Close()
			client := NewClient("", server.URL)
			if client.HTTP.Timeout != 5*time.Second {
				t.Fatalf("unexpected default timeout: %s", client.HTTP.Timeout)
			}
			if behavior == "timeout" {
				client.HTTP.Timeout = 20 * time.Millisecond
			}
			if _, err := client.AlertMetrics(context.Background()); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("HTTP bound was not enforced: %v", err)
			}
		})
	}
	if redirected.Load() != 0 {
		t.Fatal("redirect target was contacted")
	}
}

func TestAlertServicesEmptySnapshotAndFault(t *testing.T) {
	for _, tc := range []struct {
		body string
		fail bool
	}{{`{"services":{}}`, false}, {`{}`, false}, {`null`, true}, {`broken`, true}} {
		t.Run(tc.body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/rawdata" {
					t.Errorf("unexpected snapshot endpoint: %s", r.URL.Path)
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			services, err := NewClient(server.URL, "").AlertServices(context.Background())
			if (err != nil) != tc.fail || len(services) != 0 {
				t.Fatalf("services=%v error=%v", services, err)
			}
		})
	}
}
