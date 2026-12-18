package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func newClusterTestServer(t *testing.T, fsBase string) (*Server, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&store.Call{}, &store.WebhookLog{}, &store.Agent{}, &store.Contact{},
		&store.CCRate{}, &store.CCRateVersion{}, &store.CCPrepaidHold{},
		&store.CCBillingAccount{}, &store.CCCallCharge{}, &store.CCAccountTxn{},
		&store.CCRiskPolicy{}, &store.CCRiskListEntry{}, &store.CCRiskAttempt{},
		&store.SipDomain{}, &store.FsNode{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	srv := &Server{
		Store:            store.NewWithDB(db),
		FS:               fsclient.New(fsBase, "test-cluster-token"),
		Secret:           "test-jwt-secret",
		SBCEnabled:       true,
		SBCHost:          "sbc.example.com",
		SBCWSSURL:        "wss://sbc.example.com:7443",
		RTPEngineEnabled: true,
		RTPEngineHost:    "rtpengine.internal:22222",
	}
	r := gin.New()
	srv.RegisterRoutes(r)
	return srv, r
}

func doClusterReq(t *testing.T, r *gin.Engine, method, path string, body any, tenantID, userID string, platformAdmin bool) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Auth-User-ID", userID)
	req.Header.Set("X-Auth-Tenant-ID", tenantID)
	req.Header.Set("X-Auth-Permissions", "cc:read,cc:write")
	if platformAdmin {
		req.Header.Set("X-Auth-Platform-Admin", "1")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestClusterNodesPlatformAdminGatingCRUDDrainAndTopology(t *testing.T) {
	hbTime := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var fsEvents []string
	liveCalls := map[string]int{
		"fs-node-1": 60,
		"fs-node-2": 20,
	}

	fsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CC-Token") != "test-cluster-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		fsEvents = append(fsEvents, r.Method+" "+r.URL.Path)
		c1 := liveCalls["fs-node-1"]
		c2 := liveCalls["fs-node-2"]
		mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/cluster/nodes":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodes": []map[string]any{
					{
						"name": "fs-node-1", "esl_host": "fs1.internal", "esl_port": 8021,
						"sip_uri": "sip:fs1.internal:5060", "weight": 80, "status": "active",
						"active_calls": c1, "max_calls": 200, "region": "cn-east",
						"healthy": true, "last_heartbeat_at": hbTime.Format(time.RFC3339),
					},
					{
						"name": "fs-node-2", "esl_host": "fs2.internal", "esl_port": 8021,
						"sip_uri": "sip:fs2.internal:5060", "weight": 50, "status": "draining",
						"active_calls": c2, "max_calls": 200, "region": "cn-east",
						"healthy": true, "last_heartbeat_at": hbTime.Format(time.RFC3339),
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/cluster/nodes":
			var req fsclient.ClusterNodeUpsertRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"node": fsclient.ClusterNodeStatus{
					Name: req.Name, ESLHost: req.ESLHost, ESLPort: req.ESLPort,
					SIPURI: req.SIPURI, Weight: req.Weight, Status: req.Status,
					MaxCalls: req.MaxCalls, Region: req.Region, Healthy: true,
				},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/cluster/nodes/") && strings.HasSuffix(r.URL.Path, "/drain"):
			var body struct {
				Drain bool `json:"drain"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/cluster/nodes/"), "/drain")
			st := "active"
			if body.Drain {
				st = "draining"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"node": fsclient.ClusterNodeStatus{Name: name, Status: st, Healthy: true},
			})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/cluster/nodes/"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"deleted": true})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/cluster/dispatcher":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("1 sip:fs1.internal:5060 0 0 weight=80;maxload=200\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer fsSrv.Close()

	srv, r := newClusterTestServer(t, fsSrv.URL)

	// 1. Platform-admin gating: both tenant 2 and non-admin tenant 1 must get 403 on all cluster endpoints.
	gated := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/cc/cluster/nodes"},
		{http.MethodPost, "/api/v1/cc/cluster/nodes"},
		{http.MethodPut, "/api/v1/cc/cluster/nodes/1"},
		{http.MethodDelete, "/api/v1/cc/cluster/nodes/1"},
		{http.MethodPost, "/api/v1/cc/cluster/nodes/1/drain"},
		{http.MethodGet, "/api/v1/cc/cluster/topology"},
		{http.MethodGet, "/api/v1/cc/cluster/sip-domains"},
	}
	for _, tc := range gated {
		if w := doClusterReq(t, r, tc.method, tc.path, map[string]any{}, "2", "22", false); w.Code != http.StatusForbidden {
			t.Fatalf("tenant2 %s %s = %d, want 403", tc.method, tc.path, w.Code)
		}
		if w := doClusterReq(t, r, tc.method, tc.path, map[string]any{}, "1", "11", false); w.Code != http.StatusForbidden {
			t.Fatalf("tenant1 non-admin %s %s = %d, want 403", tc.method, tc.path, w.Code)
		}
	}

	// 2. Create 2 cluster nodes as platform admin.
	w1 := doClusterReq(t, r, http.MethodPost, "/api/v1/cc/cluster/nodes", map[string]any{
		"name":      "fs-node-1",
		"esl_host":  "fs1.internal",
		"esl_port":  8021,
		"sip_uri":   "sip:fs1.internal:5060",
		"weight":    80,
		"max_calls": 200,
		"region":    "cn-east",
	}, "1", "1", true)
	if w1.Code != http.StatusOK {
		t.Fatalf("create node1: %d %s", w1.Code, w1.Body.String())
	}
	var create1 struct {
		Data struct {
			Node store.FsNode `json:"node"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w1.Body.Bytes(), &create1)
	node1ID := create1.Data.Node.ID
	if node1ID == 0 || create1.Data.Node.Status != "active" || create1.Data.Node.Weight != 80 {
		t.Fatalf("unexpected node1: %+v", create1.Data.Node)
	}

	// Duplicate node name -> 409
	if wDup := doClusterReq(t, r, http.MethodPost, "/api/v1/cc/cluster/nodes", map[string]any{
		"name": "fs-node-1", "esl_host": "fs1.internal",
	}, "1", "1", true); wDup.Code != http.StatusConflict {
		t.Fatalf("duplicate node status = %d, want 409", wDup.Code)
	}

	// Validation rejections -> 400
	if wBad := doClusterReq(t, r, http.MethodPost, "/api/v1/cc/cluster/nodes", map[string]any{
		"name": "bad node", "esl_host": "fs1.internal",
	}, "1", "1", true); wBad.Code != http.StatusBadRequest {
		t.Fatalf("bad name status = %d, want 400", wBad.Code)
	}
	if wBad := doClusterReq(t, r, http.MethodPost, "/api/v1/cc/cluster/nodes", map[string]any{
		"name": "fs-bad-uri", "esl_host": "fs.internal", "sip_uri": "http://bad",
	}, "1", "1", true); wBad.Code != http.StatusBadRequest {
		t.Fatalf("bad sip_uri status = %d, want 400", wBad.Code)
	}

	w2 := doClusterReq(t, r, http.MethodPost, "/api/v1/cc/cluster/nodes", map[string]any{
		"name":      "fs-node-2",
		"esl_host":  "fs2.internal",
		"max_calls": 200,
		"weight":    50,
		"region":    "cn-east",
	}, "1", "1", true)
	if w2.Code != http.StatusOK {
		t.Fatalf("create node2: %d %s", w2.Code, w2.Body.String())
	}
	var create2 struct {
		Data struct {
			Node store.FsNode `json:"node"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w2.Body.Bytes(), &create2)
	node2ID := create2.Data.Node.ID
	if create2.Data.Node.SIPURI != "sip:fs2.internal:5060" || create2.Data.Node.ESLPort != 8021 {
		t.Fatalf("node2 defaults not applied: %+v", create2.Data.Node)
	}

	// 3. Update node2 weight -> 60
	wUpd := doClusterReq(t, r, http.MethodPut, fmt.Sprintf("/api/v1/cc/cluster/nodes/%d", node2ID), map[string]any{
		"weight": 60,
		"region": "cn-north",
	}, "1", "1", true)
	if wUpd.Code != http.StatusOK || !strings.Contains(wUpd.Body.String(), `"weight":60`) || !strings.Contains(wUpd.Body.String(), `"cn-north"`) {
		t.Fatalf("update node2: %d %s", wUpd.Code, wUpd.Body.String())
	}

	// 4. Drain node2 (default drain=true) and inspect topology + dispatcher preview.
	wDrain := doClusterReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/cc/cluster/nodes/%d/drain", node2ID), nil, "1", "1", true)
	if wDrain.Code != http.StatusOK || !strings.Contains(wDrain.Body.String(), `"status":"draining"`) {
		t.Fatalf("drain node2: %d %s", wDrain.Code, wDrain.Body.String())
	}

	wTopo := doClusterReq(t, r, http.MethodGet, "/api/v1/cc/cluster/topology", nil, "1", "1", true)
	if wTopo.Code != http.StatusOK {
		t.Fatalf("topology: %d %s", wTopo.Code, wTopo.Body.String())
	}
	var topoResp struct {
		Data struct {
			Topology ClusterTopology `json:"topology"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wTopo.Body.Bytes(), &topoResp); err != nil {
		t.Fatalf("decode topology: %v", err)
	}
	topo := topoResp.Data.Topology
	if !topo.SBCEnabled || topo.SBCHost != "sbc.example.com" || topo.SBCWSSURL != "wss://sbc.example.com:7443" {
		t.Fatalf("unexpected SBC metadata: %+v", topo)
	}
	if !topo.RTPEngineEnabled || topo.RTPEngineHost != "rtpengine.internal:22222" {
		t.Fatalf("unexpected rtpengine metadata: %+v", topo)
	}
	if topo.TotalNodes != 2 || topo.ActiveNodes != 1 || topo.DrainingNodes != 1 || topo.OfflineNodes != 0 {
		t.Fatalf("unexpected node counts: %+v", topo)
	}
	if topo.TotalActiveCalls != 80 || topo.TotalMaxCalls != 200 || topo.UtilizationPct != 40 {
		t.Fatalf("unexpected capacity stats: active=%d max=%d util=%.2f", topo.TotalActiveCalls, topo.TotalMaxCalls, topo.UtilizationPct)
	}
	if !strings.Contains(topo.DispatcherPreview, "1 sip:fs1.internal:5060 0 0 weight=80;maxload=200") {
		t.Fatalf("dispatcher preview missing active node1:\n%s", topo.DispatcherPreview)
	}
	if strings.Contains(topo.DispatcherPreview, "fs2.internal") {
		t.Fatalf("dispatcher preview must exclude draining node2:\n%s", topo.DispatcherPreview)
	}

	// 5. Resume node2 (drain=false) -> now both appear in dispatcher preview.
	wResume := doClusterReq(t, r, http.MethodPost, fmt.Sprintf("/api/v1/cc/cluster/nodes/%d/drain", node2ID), map[string]any{"drain": false}, "1", "1", true)
	if wResume.Code != http.StatusOK || !strings.Contains(wResume.Body.String(), `"status":"active"`) {
		t.Fatalf("resume node2: %d %s", wResume.Code, wResume.Body.String())
	}
	wTopo2 := doClusterReq(t, r, http.MethodGet, "/api/v1/cc/cluster/topology", nil, "1", "1", true)
	if wTopo2.Code != http.StatusOK || !strings.Contains(wTopo2.Body.String(), "fs2.internal") {
		t.Fatalf("resumed topology missing node2: %d %s", wTopo2.Code, wTopo2.Body.String())
	}

	// 6. List nodes returns live active_calls merged from control-api.
	wList := doClusterReq(t, r, http.MethodGet, "/api/v1/cc/cluster/nodes", nil, "1", "1", true)
	if wList.Code != http.StatusOK || !strings.Contains(wList.Body.String(), `"active_calls":60`) {
		t.Fatalf("list nodes: %d %s", wList.Code, wList.Body.String())
	}

	// 7. Prometheus cluster metrics output check.
	var mb strings.Builder
	srv.WriteClusterMetrics(context.Background(), &mb)
	mOut := mb.String()
	for _, expected := range []string{
		`cc_cluster_nodes_total{status="active"} 2`,
		`cc_cluster_nodes_total{status="draining"} 0`,
		`cc_cluster_active_calls 80`,
		`cc_cluster_capacity_calls 400`,
		`cc_tenant_call_limit_rejected_total 0`,
	} {
		if !strings.Contains(mOut, expected) {
			t.Fatalf("metrics missing %q:\n%s", expected, mOut)
		}
	}

	// 8. Delete node2 -> syncs DELETE to control-api, second delete returns 404.
	wDel := doClusterReq(t, r, http.MethodDelete, fmt.Sprintf("/api/v1/cc/cluster/nodes/%d", node2ID), nil, "1", "1", true)
	if wDel.Code != http.StatusOK || !strings.Contains(wDel.Body.String(), `"deleted":true`) {
		t.Fatalf("delete node2: %d %s", wDel.Code, wDel.Body.String())
	}
	if wDel2 := doClusterReq(t, r, http.MethodDelete, fmt.Sprintf("/api/v1/cc/cluster/nodes/%d", node2ID), nil, "1", "1", true); wDel2.Code != http.StatusNotFound {
		t.Fatalf("second delete status = %d, want 404", wDel2.Code)
	}

	// Verify FS control-api mock received sync calls.
	mu.Lock()
	joined := strings.Join(fsEvents, "\n")
	mu.Unlock()
	for _, want := range []string{
		"POST /v1/cluster/nodes",
		"POST /v1/cluster/nodes/fs-node-2/drain",
		"DELETE /v1/cluster/nodes/fs-node-2",
		"GET /v1/cluster/nodes",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing FS sync call %q in:\n%s", want, joined)
		}
	}

	// 9. Direct fsclient cluster methods wire check.
	fsc := fsclient.New(fsSrv.URL, "test-cluster-token")
	if list, err := fsc.ListClusterNodes(context.Background()); err != nil || len(list) != 2 {
		t.Fatalf("fsclient ListClusterNodes = (%+v, %v)", list, err)
	}
	if disp, err := fsc.GetClusterDispatcher(context.Background()); err != nil || !strings.Contains(disp, "fs1.internal") {
		t.Fatalf("fsclient GetClusterDispatcher = (%q, %v)", disp, err)
	}
	if n, err := fsc.DrainClusterNode(context.Background(), "fs-node-1", true); err != nil || n.Status != "draining" {
		t.Fatalf("fsclient DrainClusterNode = (%+v, %v)", n, err)
	}
	_ = node1ID
}

func TestTenantSipDomainIsolationWebPhoneOverlayAndOriginateQuota(t *testing.T) {
	var mu sync.Mutex
	var lastOriginateBody map[string]any
	fsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/extensions":
			_, _ = w.Write([]byte(`{"total":1,"list":[{"ext":"2001","password":"secret-ext-pass"}]}`))
		case "/v1/calls/originate":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastOriginateBody = body
			mu.Unlock()
			_, _ = w.Write([]byte(`{"queued":true,"reply":"+OK Job-UUID: j-quota"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer fsSrv.Close()

	srv, r := newClusterTestServer(t, fsSrv.URL)
	srv.SIPDomain = "default.pbx.local"
	ctx := context.Background()

	// Bind agent 22 -> ext 2001 in tenant 2.
	if _, err := srv.Store.BindAgent(ctx, &store.Agent{TenantID: 2, UserID: 22, Extension: "2001", DisplayName: "Acme Agent"}); err != nil {
		t.Fatalf("bind agent: %v", err)
	}

	// 1. Unconfigured tenant GET /api/v1/cc/sip-domain -> 200 with domain: null, active_calls: 0 (NOT 404!)
	wEmpty := doClusterReq(t, r, http.MethodGet, "/api/v1/cc/sip-domain", nil, "2", "22", false)
	if wEmpty.Code != http.StatusOK {
		t.Fatalf("unconfigured sip-domain status = %d body=%s", wEmpty.Code, wEmpty.Body.String())
	}
	var emptyResp struct {
		Data struct {
			Domain      *store.SipDomain `json:"domain"`
			ActiveCalls int              `json:"active_calls"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wEmpty.Body.Bytes(), &emptyResp)
	if emptyResp.Data.Domain != nil || emptyResp.Data.ActiveCalls != 0 {
		t.Fatalf("expected null domain and 0 active calls, got %+v", emptyResp.Data)
	}

	// 2. Validation rejections on PUT /api/v1/cc/sip-domain -> 400
	badPayloads := []map[string]any{
		{"domain": "localhost", "max_concurrent_calls": 10, "max_registrations": 20},
		{"domain": "-bad.example.com", "max_concurrent_calls": 10, "max_registrations": 20},
		{"domain": "acme.sip.example.com", "max_concurrent_calls": 0, "max_registrations": 20},
		{"domain": "acme.sip.example.com", "max_concurrent_calls": 10001, "max_registrations": 20},
		{"domain": "acme.sip.example.com", "max_concurrent_calls": 10, "max_registrations": 50001},
		{"domain": "acme.sip.example.com", "max_concurrent_calls": 10, "max_registrations": 20, "sbc_wss_url": "https://wrong-scheme.example.com"},
		{"domain": "acme.sip.example.com", "max_concurrent_calls": 10, "max_registrations": 20, "rtp_profile": "invalid"},
	}
	for i, payload := range badPayloads {
		if w := doClusterReq(t, r, http.MethodPut, "/api/v1/cc/sip-domain", payload, "2", "22", false); w.Code != http.StatusBadRequest {
			t.Fatalf("bad payload[%d] status = %d, want 400 (body=%s)", i, w.Code, w.Body.String())
		}
	}

	// 3. Tenant 2 saves SIP domain (with empty sbc_wss_url -> WebPhone falls back to global SBCWSSURL).
	wSave2 := doClusterReq(t, r, http.MethodPut, "/api/v1/cc/sip-domain", map[string]any{
		"domain":               "ACME.SIP.EXAMPLE.COM",
		"display_name":         "Acme Corp SIP",
		"max_concurrent_calls": 2,
		"max_registrations":    50,
		"rtp_profile":          "rtpengine",
		"enabled":              true,
	}, "2", "22", false)
	if wSave2.Code != http.StatusOK || !strings.Contains(wSave2.Body.String(), `"domain":"acme.sip.example.com"`) {
		t.Fatalf("save tenant2 sip domain: %d %s", wSave2.Code, wSave2.Body.String())
	}

	// 4. Tenant 3 attempting to claim the same domain -> 409 Conflict!
	wConflict := doClusterReq(t, r, http.MethodPut, "/api/v1/cc/sip-domain", map[string]any{
		"domain":               "acme.sip.example.com",
		"max_concurrent_calls": 10,
		"max_registrations":    20,
		"enabled":              true,
	}, "3", "33", false)
	if wConflict.Code != http.StatusConflict {
		t.Fatalf("duplicate domain across tenants status = %d, want 409 (body=%s)", wConflict.Code, wConflict.Body.String())
	}

	// Tenant 3 saves its own distinct domain.
	wSave3 := doClusterReq(t, r, http.MethodPut, "/api/v1/cc/sip-domain", map[string]any{
		"domain":               "beta.sip.example.com",
		"display_name":         "Beta Telecom",
		"max_concurrent_calls": 25,
		"max_registrations":    80,
		"sbc_wss_url":          "wss://beta-sbc.example.com:7443",
		"rtp_profile":          "coturn",
		"enabled":              true,
	}, "3", "33", false)
	if wSave3.Code != http.StatusOK {
		t.Fatalf("save tenant3 sip domain: %d %s", wSave3.Code, wSave3.Body.String())
	}

	// Platform admin sees all tenants' SIP domains.
	wAll := doClusterReq(t, r, http.MethodGet, "/api/v1/cc/cluster/sip-domains", nil, "1", "1", true)
	if wAll.Code != http.StatusOK || !strings.Contains(wAll.Body.String(), "acme.sip.example.com") || !strings.Contains(wAll.Body.String(), "beta.sip.example.com") {
		t.Fatalf("platform list sip domains: %d %s", wAll.Code, wAll.Body.String())
	}

	// 5. WebPhoneConfig domain & SBC WSS overlay:
	// First: tenant 2 has empty sbc_wss_url -> domain overridden to acme.sip.example.com, wss_url falls back to Server.SBCWSSURL.
	wWP1 := doClusterReq(t, r, http.MethodGet, "/api/v1/cc/webphone/config", nil, "2", "22", false)
	if wWP1.Code != http.StatusOK ||
		!strings.Contains(wWP1.Body.String(), `"sip_domain":"acme.sip.example.com"`) ||
		!strings.Contains(wWP1.Body.String(), `"wss_url":"wss://sbc.example.com:7443"`) {
		t.Fatalf("webphone config SBC fallback: %d %s", wWP1.Code, wWP1.Body.String())
	}

	// Next: tenant 2 sets a custom sbc_wss_url -> WebPhoneConfig overrides wss_url to tenant's SBC URL.
	wUpd2 := doClusterReq(t, r, http.MethodPut, "/api/v1/cc/sip-domain", map[string]any{
		"domain":               "acme.sip.example.com",
		"display_name":         "Acme Corp SIP",
		"max_concurrent_calls": 2,
		"max_registrations":    50,
		"sbc_wss_url":          "wss://acme-edge.example.com:7443",
		"rtp_profile":          "rtpengine",
		"enabled":              true,
	}, "2", "22", false)
	if wUpd2.Code != http.StatusOK {
		t.Fatalf("update tenant2 sbc_wss_url: %d %s", wUpd2.Code, wUpd2.Body.String())
	}
	wWP2 := doClusterReq(t, r, http.MethodGet, "/api/v1/cc/webphone/config", nil, "2", "22", false)
	if wWP2.Code != http.StatusOK ||
		!strings.Contains(wWP2.Body.String(), `"sip_domain":"acme.sip.example.com"`) ||
		!strings.Contains(wWP2.Body.String(), `"wss_url":"wss://acme-edge.example.com:7443"`) {
		t.Fatalf("webphone config tenant override: %d %s", wWP2.Code, wWP2.Body.String())
	}

	// 6. Originate concurrency quota enforcement (max_concurrent_calls = 2 for tenant 2):
	now := time.Now().UTC()
	// Seed 1 active call + 1 ended call for tenant 2, plus 2 active calls for tenant 3 (must not leak into tenant 2!).
	for _, call := range []*store.Call{
		{TenantID: 2, CallID: "t2-active-1", Status: "answered", StartedAt: &now},
		{TenantID: 2, CallID: "t2-ended-1", Status: "hangup", StartedAt: &now, EndedAt: &now},
		{TenantID: 3, CallID: "t3-active-1", Status: "answered", StartedAt: &now},
		{TenantID: 3, CallID: "t3-active-2", Status: "ringing", StartedAt: &now},
	} {
		if _, err := srv.Store.ApplyEvent(ctx, "call.ringing", call); err != nil {
			t.Fatalf("seed call %s: %v", call.CallID, err)
		}
	}

	// GET /api/v1/cc/sip-domain for tenant 2 must report active_calls=1 (isolated from tenant 3 and ended calls).
	wGet2 := doClusterReq(t, r, http.MethodGet, "/api/v1/cc/sip-domain", nil, "2", "22", false)
	if wGet2.Code != http.StatusOK || !strings.Contains(wGet2.Body.String(), `"active_calls":1`) {
		t.Fatalf("tenant2 active_calls: %d %s", wGet2.Code, wGet2.Body.String())
	}

	// Active calls = 1 < 2 -> Originate succeeds (200) and forwards tenant_domain/tenant_max_calls.
	wOrig1 := doClusterReq(t, r, http.MethodPost, "/api/v1/cc/fs/originate", map[string]any{
		"from_ext": "2001",
		"to":       "13800138000",
	}, "2", "22", false)
	if wOrig1.Code != http.StatusOK {
		t.Fatalf("originate under limit: %d %s", wOrig1.Code, wOrig1.Body.String())
	}
	mu.Lock()
	domSent := lastOriginateBody["tenant_domain"]
	mu.Unlock()
	if domSent != "acme.sip.example.com" {
		t.Fatalf("originate tenant_domain = %v, want acme.sip.example.com", domSent)
	}

	// Add 2nd active call for tenant 2 -> active calls = 2 >= max_concurrent_calls (2) -> MUST return 429!
	if _, err := srv.Store.ApplyEvent(ctx, "call.ringing", &store.Call{
		TenantID: 2, CallID: "t2-active-2", Status: "ringing", StartedAt: &now,
	}); err != nil {
		t.Fatalf("seed 2nd active call: %v", err)
	}
	wOrig2 := doClusterReq(t, r, http.MethodPost, "/api/v1/cc/fs/originate", map[string]any{
		"from_ext": "2001",
		"to":       "13800138001",
	}, "2", "22", false)
	if wOrig2.Code != http.StatusTooManyRequests || !strings.Contains(wOrig2.Body.String(), "tenant concurrent call limit reached") {
		t.Fatalf("originate at limit: %d %s, want 429", wOrig2.Code, wOrig2.Body.String())
	}

	// Metric counter incremented on 429 rejection.
	var mb strings.Builder
	srv.WriteClusterMetrics(ctx, &mb)
	if !strings.Contains(mb.String(), "cc_tenant_call_limit_rejected_total 1") {
		t.Fatalf("expected cc_tenant_call_limit_rejected_total 1, got:\n%s", mb.String())
	}

	// 7. Disabling tenant 2 SIP domain disables WebPhone override AND lifts concurrency cap.
	disabled := false
	wDis := doClusterReq(t, r, http.MethodPut, "/api/v1/cc/sip-domain", map[string]any{
		"domain":               "acme.sip.example.com",
		"display_name":         "Acme Corp SIP",
		"max_concurrent_calls": 2,
		"max_registrations":    50,
		"sbc_wss_url":          "wss://acme-edge.example.com:7443",
		"rtp_profile":          "rtpengine",
		"enabled":              disabled,
	}, "2", "22", false)
	if wDis.Code != http.StatusOK || !strings.Contains(wDis.Body.String(), `"enabled":false`) {
		t.Fatalf("disable domain: %d %s", wDis.Code, wDis.Body.String())
	}
	wWPDisabled := doClusterReq(t, r, http.MethodGet, "/api/v1/cc/webphone/config", nil, "2", "22", false)
	if wWPDisabled.Code != http.StatusOK || !strings.Contains(wWPDisabled.Body.String(), `"sip_domain":"default.pbx.local"`) {
		t.Fatalf("disabled domain must not override sip_domain: %d %s", wWPDisabled.Code, wWPDisabled.Body.String())
	}
	wOrigDisabled := doClusterReq(t, r, http.MethodPost, "/api/v1/cc/fs/originate", map[string]any{
		"from_ext": "2001",
		"to":       "13800138002",
	}, "2", "22", false)
	if wOrigDisabled.Code != http.StatusOK {
		t.Fatalf("originate with disabled domain: %d %s, want 200", wOrigDisabled.Code, wOrigDisabled.Body.String())
	}
}
