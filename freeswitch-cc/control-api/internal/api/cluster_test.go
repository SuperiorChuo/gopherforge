package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/cluster"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/config"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/metrics"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func newClusterTestServer(cfg config.Config) (*Server, *gin.Engine, *metrics.Metrics) {
	gin.SetMode(gin.TestMode)
	m := metrics.New()
	srv := &Server{
		Cfg:     cfg,
		Metrics: m,
	}
	srv.SyncClusterMetrics()
	return srv, srv.Router(), m
}

func TestClusterEndpointsRequireAuth(t *testing.T) {
	_, r, _ := newClusterTestServer(config.Config{
		APIToken: "test-secret",
		ESLHost:  "freeswitch",
		ESLPort:  "8021",
	})

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/v1/cluster/nodes", ""},
		{http.MethodPost, "/v1/cluster/nodes", `{"name":"fs-node-2","esl_host":"fs2.local"}`},
		{http.MethodDelete, "/v1/cluster/nodes/fs-node-1", ""},
		{http.MethodPost, "/v1/cluster/nodes/fs-node-1/drain", `{"drain":true}`},
		{http.MethodGet, "/v1/cluster/dispatcher", ""},
	}
	for _, tc := range cases {
		w := doJSONReq(r, tc.method, tc.path, tc.body, "")
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without token: code=%d want 401", tc.method, tc.path, w.Code)
		}
		wBad := doJSONReq(r, tc.method, tc.path, tc.body, "wrong-token")
		if wBad.Code != http.StatusUnauthorized {
			t.Errorf("%s %s wrong token: code=%d want 401", tc.method, tc.path, wBad.Code)
		}
	}
}

func TestClusterSingleNodeDefaultAndMultiNodeEnv(t *testing.T) {
	// 1. Empty CC_FS_NODES -> default single-node primary fs-node-1.
	_, rSingle, _ := newClusterTestServer(config.Config{
		APIToken: "test-secret",
		ESLHost:  "freeswitch",
		ESLPort:  "8021",
	})
	w := doJSONReq(rSingle, http.MethodGet, "/v1/cluster/nodes", "", "test-secret")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /v1/cluster/nodes code=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Nodes []cluster.ClusterNode `json:"nodes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode nodes: %v", err)
	}
	if len(resp.Nodes) != 1 || resp.Nodes[0].Name != "fs-node-1" || resp.Nodes[0].ESLHost != "freeswitch" || resp.Nodes[0].ESLPort != 8021 {
		t.Fatalf("unexpected default single-node response: %+v", resp.Nodes)
	}

	// 2. Config Load reads CC_FS_NODES cleanly.
	t.Setenv("CC_FS_NODES", "fs-node-1@freeswitch-node-1:8021,fs-node-2@freeswitch-node-2:8021")
	loaded := config.Load()
	if loaded.FSNodes != "fs-node-1@freeswitch-node-1:8021,fs-node-2@freeswitch-node-2:8021" {
		t.Fatalf("loaded.FSNodes = %q", loaded.FSNodes)
	}
	_, rMulti, _ := newClusterTestServer(config.Config{
		APIToken: "test-secret",
		FSNodes:  loaded.FSNodes,
	})
	wMulti := doJSONReq(rMulti, http.MethodGet, "/v1/cluster/nodes", "", "test-secret")
	if wMulti.Code != http.StatusOK {
		t.Fatalf("multi-node GET code=%d body=%s", wMulti.Code, wMulti.Body.String())
	}
	var multiResp struct {
		Nodes []cluster.ClusterNode `json:"nodes"`
	}
	if err := json.Unmarshal(wMulti.Body.Bytes(), &multiResp); err != nil {
		t.Fatalf("decode multi nodes: %v", err)
	}
	if len(multiResp.Nodes) != 2 || multiResp.Nodes[0].Name != "fs-node-1" || multiResp.Nodes[1].Name != "fs-node-2" {
		t.Fatalf("unexpected multi-node response: %+v", multiResp.Nodes)
	}
}

func TestClusterCRUDDrainDispatcherAndMetrics(t *testing.T) {
	srv, r, m := newClusterTestServer(config.Config{
		APIToken: "test-secret",
		FSNodes:  "fs-node-1@freeswitch-node-1:8021,fs-node-2@freeswitch-node-2:8021",
	})

	// Upsert node-3 with custom weight/capacity/region.
	wAdd := doJSONReq(r, http.MethodPost, "/v1/cluster/nodes", `{
		"name": "fs-node-3",
		"esl_host": "freeswitch-node-3",
		"esl_port": 8021,
		"sip_uri": "sip:freeswitch-node-3:5060",
		"weight": 80,
		"max_calls": 400,
		"region": "cn-east"
	}`, "test-secret")
	if wAdd.Code != http.StatusOK {
		t.Fatalf("POST /v1/cluster/nodes code=%d body=%s", wAdd.Code, wAdd.Body.String())
	}
	var addResp struct {
		Node cluster.ClusterNode `json:"node"`
	}
	if err := json.Unmarshal(wAdd.Body.Bytes(), &addResp); err != nil {
		t.Fatalf("decode addResp: %v", err)
	}
	if addResp.Node.Name != "fs-node-3" || addResp.Node.Weight != 80 || addResp.Node.MaxCalls != 400 || addResp.Node.Region != "cn-east" || !addResp.Node.Healthy {
		t.Fatalf("unexpected added node: %+v", addResp.Node)
	}

	// Verify GET /v1/cluster/dispatcher returns text/plain with all 3 active nodes.
	wDisp := doJSONReq(r, http.MethodGet, "/v1/cluster/dispatcher", "", "test-secret")
	if wDisp.Code != http.StatusOK {
		t.Fatalf("GET /v1/cluster/dispatcher code=%d", wDisp.Code)
	}
	if ct := wDisp.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("dispatcher content-type = %q, want text/plain", ct)
	}
	dispBody := wDisp.Body.String()
	for _, want := range []string{
		"1 sip:freeswitch-node-1:5060 0 0 weight=100;maxload=300",
		"1 sip:freeswitch-node-2:5060 0 0 weight=100;maxload=300",
		"1 sip:freeswitch-node-3:5060 0 0 weight=80;maxload=400",
	} {
		if !strings.Contains(dispBody, want) {
			t.Errorf("dispatcher missing %q:\n%s", want, dispBody)
		}
	}

	// Drain fs-node-1 with omitted body (defaults to drain=true).
	wDrain := doJSONReq(r, http.MethodPost, "/v1/cluster/nodes/fs-node-1/drain", "", "test-secret")
	if wDrain.Code != http.StatusOK {
		t.Fatalf("drain fs-node-1 code=%d body=%s", wDrain.Code, wDrain.Body.String())
	}
	if !strings.Contains(wDrain.Body.String(), `"status":"draining"`) {
		t.Fatalf("drain response missing draining status: %s", wDrain.Body.String())
	}

	// Dispatcher must now exclude freeswitch-node-1 while keeping node-2 & node-3.
	wDispDrained := doJSONReq(r, http.MethodGet, "/v1/cluster/dispatcher", "", "test-secret")
	drainedText := wDispDrained.Body.String()
	if strings.Contains(drainedText, "freeswitch-node-1") {
		t.Fatalf("drained freeswitch-node-1 should be excluded from dispatcher:\n%s", drainedText)
	}
	if !strings.Contains(drainedText, "freeswitch-node-2") || !strings.Contains(drainedText, "freeswitch-node-3") {
		t.Fatalf("active nodes missing from dispatcher:\n%s", drainedText)
	}

	// Draining nonexistent node returns 404.
	wDrain404 := doJSONReq(r, http.MethodPost, "/v1/cluster/nodes/does-not-exist/drain", `{"drain":true}`, "test-secret")
	if wDrain404.Code != http.StatusNotFound {
		t.Fatalf("drain missing node code=%d want 404", wDrain404.Code)
	}

	// Bind a call and verify hangup event cleans up binding and updates active calls metric.
	callUUID := "550e8400-e29b-41d4-a716-446655440301"
	if err := srv.ClusterPool().BindCall(callUUID, "fs-node-2"); err != nil {
		t.Fatalf("BindCall: %v", err)
	}
	srv.SyncClusterMetrics()

	if got := testutil.ToFloat64(m.ClusterNodesTotal.WithLabelValues(cluster.StatusActive)); got != 2 {
		t.Errorf("fscc_cluster_nodes_total{status=active} = %v, want 2", got)
	}
	if got := testutil.ToFloat64(m.ClusterNodesTotal.WithLabelValues(cluster.StatusDraining)); got != 1 {
		t.Errorf("fscc_cluster_nodes_total{status=draining} = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.ClusterActiveCallsTotal); got != 1 {
		t.Errorf("fscc_cluster_active_calls_total = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.ClusterCapacityTotal); got != 700 {
		t.Errorf("fscc_cluster_capacity_total = %v, want 700 (300+400)", got)
	}

	// Simulate CHANNEL_HANGUP_COMPLETE -> unbinds call and sets active calls back to 0.
	srv.HandleClusterEvent(map[string]string{
		"Event-Name": "CHANNEL_HANGUP_COMPLETE",
		"Unique-ID":  callUUID,
	})
	if _, bound := srv.ClusterPool().NodeForCall(callUUID); bound {
		t.Fatal("expected callUUID to be unbound after CHANNEL_HANGUP_COMPLETE")
	}
	if got := testutil.ToFloat64(m.ClusterActiveCallsTotal); got != 0 {
		t.Errorf("fscc_cluster_active_calls_total after hangup = %v, want 0", got)
	}

	// Resume fs-node-1 via {"drain":false}.
	wResume := doJSONReq(r, http.MethodPost, "/v1/cluster/nodes/fs-node-1/drain", `{"drain":false}`, "test-secret")
	if wResume.Code != http.StatusOK || !strings.Contains(wResume.Body.String(), `"status":"active"`) {
		t.Fatalf("resume fs-node-1 code=%d body=%s", wResume.Code, wResume.Body.String())
	}
	wDispResumed := doJSONReq(r, http.MethodGet, "/v1/cluster/dispatcher", "", "test-secret")
	if !strings.Contains(wDispResumed.Body.String(), "freeswitch-node-1") {
		t.Fatalf("resumed freeswitch-node-1 missing from dispatcher:\n%s", wDispResumed.Body.String())
	}

	// Scrape /metrics and assert all 3 cluster Prometheus metrics are exposed.
	wMetrics := httptest.NewRecorder()
	r.ServeHTTP(wMetrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if wMetrics.Code != http.StatusOK {
		t.Fatalf("/metrics code=%d", wMetrics.Code)
	}
	metricsText := wMetrics.Body.String()
	for _, want := range []string{
		`fscc_cluster_nodes_total{status="active"} 3`,
		`fscc_cluster_nodes_total{status="draining"} 0`,
		`fscc_cluster_nodes_total{status="offline"} 0`,
		`fscc_cluster_active_calls_total 0`,
		`fscc_cluster_capacity_total 1000`,
	} {
		if !strings.Contains(metricsText, want) {
			t.Errorf("/metrics missing %q:\n%s", want, metricsText)
		}
	}

	// Delete fs-node-3 -> 200 {"deleted":true}; second delete -> 404.
	wDel := doJSONReq(r, http.MethodDelete, "/v1/cluster/nodes/fs-node-3", "", "test-secret")
	if wDel.Code != http.StatusOK || !strings.Contains(wDel.Body.String(), `"deleted":true`) {
		t.Fatalf("DELETE fs-node-3 code=%d body=%s", wDel.Code, wDel.Body.String())
	}
	wDelAgain := doJSONReq(r, http.MethodDelete, "/v1/cluster/nodes/fs-node-3", "", "test-secret")
	if wDelAgain.Code != http.StatusNotFound {
		t.Fatalf("second DELETE fs-node-3 code=%d want 404", wDelAgain.Code)
	}
}

func TestClusterValidationRejectsInjectionAndMalformedInputs(t *testing.T) {
	_, r, _ := newClusterTestServer(config.Config{
		APIToken: "test-secret",
		ESLHost:  "freeswitch",
		ESLPort:  "8021",
	})

	badPayloads := []struct {
		name string
		body string
	}{
		{"missing fields", `{}`},
		{"bad json", `{not-json`},
		{"path traversal name", `{"name":"../evil","esl_host":"fs.local"}`},
		{"host with newline", `{"name":"fs-bad","esl_host":"fs.local\n1 sip:evil:5060"}`},
		{"sip_uri newline injection", `{"name":"fs-bad","esl_host":"fs.local","sip_uri":"sip:fs.local:5060\n1 sip:evil:5060 0 0"}`},
		{"sip_uri bad scheme", `{"name":"fs-bad","esl_host":"fs.local","sip_uri":"http://fs.local:5060"}`},
		{"port out of range", `{"name":"fs-bad","esl_host":"fs.local","esl_port":99999}`},
		{"invalid status", `{"name":"fs-bad","esl_host":"fs.local","status":"paused"}`},
		{"negative weight", `{"name":"fs-bad","esl_host":"fs.local","weight":-5}`},
		{"negative max_calls", `{"name":"fs-bad","esl_host":"fs.local","max_calls":-10}`},
		{"invalid region", `{"name":"fs-bad","esl_host":"fs.local","region":"us east;drop"}`},
	}
	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			w := doJSONReq(r, http.MethodPost, "/v1/cluster/nodes", tc.body, "test-secret")
			if w.Code != http.StatusBadRequest {
				t.Errorf("%s: code=%d want 400; body=%s", tc.name, w.Code, w.Body.String())
			}
		})
	}

	if w := doJSONReq(r, http.MethodPost, "/v1/cluster/nodes/fs-node-1/drain", `{bad`, "test-secret"); w.Code != http.StatusBadRequest {
		t.Errorf("malformed drain json: code=%d want 400", w.Code)
	}
}

func TestClusterAPIConcurrencyRaceSafety(t *testing.T) {
	_, r, _ := newClusterTestServer(config.Config{
		APIToken: "test-secret",
		FSNodes:  "fs-node-1@freeswitch-node-1:8021,fs-node-2@freeswitch-node-2:8021",
	})

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprintf("fs-dyn-%d", idx)
			body := fmt.Sprintf(`{"name":%q,"esl_host":"fs-%d.local","weight":50,"max_calls":200}`, name, idx)
			if w := doJSONReq(r, http.MethodPost, "/v1/cluster/nodes", body, "test-secret"); w.Code != http.StatusOK {
				t.Errorf("upsert %s code=%d", name, w.Code)
			}
			_ = doJSONReq(r, http.MethodGet, "/v1/cluster/nodes", "", "test-secret")
			_ = doJSONReq(r, http.MethodGet, "/v1/cluster/dispatcher", "", "test-secret")
			_ = doJSONReq(r, http.MethodPost, "/v1/cluster/nodes/"+name+"/drain", `{"drain":true}`, "test-secret")
			_ = doJSONReq(r, http.MethodDelete, "/v1/cluster/nodes/"+name, "", "test-secret")
		}()
	}
	wg.Wait()
}
