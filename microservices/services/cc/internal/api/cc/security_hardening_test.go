package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-admin-kit/services/cc/internal/authjwt"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/go-admin-kit/services/shared/pkg/consoleauth"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/wsticket"
	jwtlib "github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
)

func TestCidLookupAuthAndTenantResolution(t *testing.T) {
	srv, r := newTestServer(t, "")

	ctx := context.Background()
	if _, err := srv.Store.UpsertContact(ctx, &store.Contact{TenantID: 1, Number: "13800001111", Name: "租户一客户"}); err != nil {
		t.Fatalf("seed t1 contact: %v", err)
	}
	if _, err := srv.Store.UpsertContact(ctx, &store.Contact{TenantID: 2, Number: "13800001111", Name: "租户二客户"}); err != nil {
		t.Fatalf("seed t2 contact: %v", err)
	}
	if _, err := srv.Store.BindAgent(ctx, &store.Agent{TenantID: 2, UserID: 21, Extension: "2002"}); err != nil {
		t.Fatalf("seed t2 agent: %v", err)
	}

	// 1. ProductionMode with neither CIDAuth nor CDRAuth -> 503 fail closed.
	srv.ProductionMode = true
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/cc/cid?number=13800001111", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("prod no cred status = %d, want 503", w.Code)
	}

	// 2. Fallback to CDRAuth when CIDAuth is empty.
	srv.CDRAuth = "fsuser:cdr-secret-pass"
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/cc/cid?number=13800001111", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing auth status = %d, want 401", w.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/cc/cid?number=13800001111", nil)
	req.SetBasicAuth("fsuser", "cdr-secret-pass")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "租户一客户" {
		t.Fatalf("basic cdr fallback: code=%d body=%q", w.Code, w.Body.String())
	}

	// 3. Dedicated CIDAuth token supports query ?token=, Bearer, X-CC-Token, and Basic pass.
	srv.CIDAuth = "cid-shared-secret-token"
	for _, tc := range []struct {
		name string
		req  *http.Request
	}{
		{
			name: "query token with ext tenant resolution",
			req:  httptest.NewRequest(http.MethodGet, "/api/v1/cc/cid?number=13800001111&ext=2002&token=cid-shared-secret-token", nil),
		},
		{
			name: "bearer header with tenant_id",
			req: func() *http.Request {
				q := httptest.NewRequest(http.MethodGet, "/api/v1/cc/cid?number=13800001111&tenant_id=2", nil)
				q.Header.Set("Authorization", "Bearer cid-shared-secret-token")
				return q
			}(),
		},
		{
			name: "X-CC-Token header with ext",
			req: func() *http.Request {
				q := httptest.NewRequest(http.MethodGet, "/api/v1/cc/cid?number=13800001111&ext=2002", nil)
				q.Header.Set("X-CC-Token", "cid-shared-secret-token")
				return q
			}(),
		},
		{
			name: "Basic auth password with ext",
			req: func() *http.Request {
				q := httptest.NewRequest(http.MethodGet, "/api/v1/cc/cid?number=13800001111&ext=2002", nil)
				q.SetBasicAuth("fs", "cid-shared-secret-token")
				return q
			}(),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, tc.req)
			if rec.Code != http.StatusOK || rec.Body.String() != "租户二客户" {
				t.Fatalf("code=%d body=%q, want 200 租户二客户", rec.Code, rec.Body.String())
			}
		})
	}

	// Wrong token rejected even when CDRAuth would have matched.
	badReq := httptest.NewRequest(http.MethodGet, "/api/v1/cc/cid?number=13800001111", nil)
	badReq.SetBasicAuth("fsuser", "cdr-secret-pass")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, badReq)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong cred when CIDAuth set: code=%d, want 401", w.Code)
	}
}

func TestWebSocketOriginAndAuthVerifierEnforcement(t *testing.T) {
	authVerifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/verify" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if cookie, err := r.Cookie(consoleauth.SessionCookieName); err == nil {
			if cookie.Value == "valid-cookie" {
				w.Header().Set(gatewayauth.HeaderUserID, "31")
				w.Header().Set(gatewayauth.HeaderTenantID, "2")
				w.Header().Set(gatewayauth.HeaderPermissions, "cc:read")
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Header.Get("Authorization") {
		case "Bearer valid-cc-token":
			w.Header().Set(gatewayauth.HeaderUserID, "21")
			w.Header().Set(gatewayauth.HeaderTenantID, "2")
			w.Header().Set(gatewayauth.HeaderPermissions, "cc:read")
			w.WriteHeader(http.StatusOK)
		case "Bearer no-perm-token":
			w.Header().Set(gatewayauth.HeaderUserID, "22")
			w.Header().Set(gatewayauth.HeaderTenantID, "2")
			w.Header().Set(gatewayauth.HeaderPermissions, "im:read")
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer authVerifySrv.Close()

	srv, r := newTestServer(t, "")
	srv.Secret = "cc-ws-hardening-secret-32-chars!!"
	srv.Hub = hub.New()
	srv.WSTickets = wsticket.NewStore()
	srv.ProductionMode = true
	srv.WSAllowedOrigins = []string{"https://console.allowed.example"}
	srv.AuthVerifier = authjwt.NewVerifier(authVerifySrv.URL, authVerifySrv.Client())
	r.GET("/api/v1/cc/ws", srv.WebSocket)

	ts := httptest.NewServer(r)
	defer ts.Close()
	wsBase := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/cc/ws"

	// 1. Disallowed foreign Origin rejected with 403.
	hdr := http.Header{}
	hdr.Set("Origin", "https://evil.example")
	_, resp, err := websocket.DefaultDialer.Dial(wsBase+"?token=valid-cc-token", hdr)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin: err=%v resp=%v, want 403", err, resp)
	}

	// 2. Allowed origin + valid token passes via AuthVerifier.
	hdr.Set("Origin", "https://console.allowed.example")
	conn, _, err := websocket.DefaultDialer.Dial(wsBase+"?token=valid-cc-token", hdr)
	if err != nil {
		t.Fatalf("allowed origin + valid token failed: %v", err)
	}
	_ = conn.Close()

	// 3. Revoked token rejected with 401 (even if JWT signature would be valid locally).
	revokedJWT, _ := jwtlib.NewWithClaims(jwtlib.SigningMethodHS256, authjwt.AgentClaims{
		UserID: 99, TenantID: 2, TokenType: "access",
		RegisteredClaims: jwtlib.RegisteredClaims{ExpiresAt: jwtlib.NewNumericDate(time.Now().Add(time.Hour))},
	}).SignedString([]byte(srv.Secret))
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"?token="+revokedJWT, hdr)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token: err=%v resp=%v, want 401", err, resp)
	}

	// 4. Token without cc:read/cc:write rejected with 403.
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"?token=no-perm-token", hdr)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("missing permission token: err=%v resp=%v, want 403", err, resp)
	}

	// 5. Console session cookie verified via AuthVerifier.VerifyCCAgentCookie.
	cookieHdr := http.Header{}
	cookieHdr.Set("Origin", "https://console.allowed.example")
	cookieHdr.Set("Cookie", consoleauth.SessionCookieName+"=valid-cookie")
	conn, _, err = websocket.DefaultDialer.Dial(wsBase, cookieHdr)
	if err != nil {
		t.Fatalf("valid console cookie failed: %v", err)
	}
	_ = conn.Close()

	// 6. Gateway headers without cc:read/cc:write rejected with 403.
	gwHdr := http.Header{}
	gwHdr.Set(gatewayauth.HeaderUserID, "10")
	gwHdr.Set(gatewayauth.HeaderTenantID, "2")
	gwHdr.Set(gatewayauth.HeaderPermissions, "user:read")
	_, resp, err = websocket.DefaultDialer.Dial(wsBase, gwHdr)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("gateway header without cc perm: err=%v resp=%v, want 403", err, resp)
	}

	// 7. ProductionMode without AuthVerifier fails closed for raw ?token=.
	srv.AuthVerifier = nil
	_, resp, err = websocket.DefaultDialer.Dial(wsBase+"?token="+revokedJWT, hdr)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("prod without AuthVerifier: err=%v resp=%v, want 401", err, resp)
	}
}

func TestBindAgentGlobalExtensionUniqueness(t *testing.T) {
	_, r := newTestServer(t, "")

	bind := func(tenantID, userID, ext string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/cc/agents/"+userID, strings.NewReader(`{"extension":"`+ext+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(gatewayauth.HeaderUserID, userID)
		req.Header.Set(gatewayauth.HeaderTenantID, tenantID)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// Tenant 1 binds 1001.
	if w := bind("1", "11", "1001"); w.Code != http.StatusOK {
		t.Fatalf("t1 bind 1001: code=%d body=%s", w.Code, w.Body.String())
	}
	// Tenant 2 tries to bind 1001 -> must fail with 409 Conflict!
	if w := bind("2", "21", "1001"); w.Code != http.StatusConflict {
		t.Fatalf("t2 steal 1001: code=%d, want 409; body=%s", w.Code, w.Body.String())
	}
	// Tenant 1 unbinds 1001 -> Tenant 2 can now bind 1001.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/cc/agents/11", nil)
	delReq.Header.Set(gatewayauth.HeaderUserID, "11")
	delReq.Header.Set(gatewayauth.HeaderTenantID, "1")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, delReq)
	if w.Code != http.StatusOK {
		t.Fatalf("t1 unbind: code=%d body=%s", w.Code, w.Body.String())
	}
	if w := bind("2", "21", "1001"); w.Code != http.StatusOK {
		t.Fatalf("t2 bind after release: code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestFSMonitorTenantQueueIsolation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/v1/cc-monitor" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{
			"queues": [
				{
					"name": "tenant2_vip",
					"strategy": "ring-all",
					"agents": ["2001"],
					"calls_answered": 12,
					"calls_abandoned": 1,
					"longest_wait_sec": 30,
					"members": [
						{"uuid": "call-t2-wait", "cid_number": "13800002222", "wait_sec": 30, "position": 1, "state": "Waiting"}
					]
				},
				{
					"name": "tenant3_sales",
					"strategy": "ring-all",
					"agents": ["3001"],
					"calls_answered": 50,
					"calls_abandoned": 4,
					"longest_wait_sec": 45,
					"members": [
						{"uuid": "call-t3-secret", "cid_number": "13900003333", "wait_sec": 45, "position": 1, "state": "Waiting"}
					]
				},
				{
					"name": "shared_support",
					"strategy": "round-robin",
					"agents": ["2001", "3001"],
					"calls_answered": 99,
					"calls_abandoned": 8,
					"longest_wait_sec": 60,
					"members": [
						{"uuid": "call-t3-shared", "cid_number": "13900004444", "wait_sec": 60, "position": 1, "state": "Waiting"},
						{"uuid": "call-t2-shared", "cid_number": "13800005555", "wait_sec": 15, "position": 2, "state": "Waiting"}
					]
				}
			],
			"agents": [
				{"ext": "2001", "status": "Available", "state": "Waiting"},
				{"ext": "3001", "status": "Available", "state": "Waiting"}
			],
			"channels": [],
			"ts": 1700000000
		}`))
	}))
	defer upstream.Close()

	r := newFSTestRouter(t, upstream.URL)
	r.GET("/api/v1/cc/fs/monitor", fsTestSrv.FSMonitor)
	ctx := context.Background()
	if _, err := fsTestSrv.Store.BindAgent(ctx, &store.Agent{TenantID: 2, UserID: 21, Extension: "2001"}); err != nil {
		t.Fatalf("seed t2 agent: %v", err)
	}
	if _, err := fsTestSrv.Store.BindAgent(ctx, &store.Agent{TenantID: 3, UserID: 31, Extension: "3001"}); err != nil {
		t.Fatalf("seed t3 agent: %v", err)
	}
	if err := fsTestSrv.Store.DB().Create(&store.Call{TenantID: 2, CallID: "call-t2-shared", Status: "ringing"}).Error; err != nil {
		t.Fatalf("seed t2 call: %v", err)
	}

	// Tenant 2 must NOT see tenant3_sales or any tenant 3 caller phone numbers!
	w := httptest.NewRecorder()
	r.ServeHTTP(w, asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/monitor", nil), "2"))
	if w.Code != http.StatusOK {
		t.Fatalf("monitor status = %d body=%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, forbidden := range []string{"tenant3_sales", "13900003333", "13900004444", "3001"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("tenant 2 monitor leaked %q: %s", forbidden, body)
		}
	}
	var env struct {
		Data struct {
			Queues []struct {
				Name           string `json:"name"`
				CallsAnswered  int    `json:"calls_answered"`
				LongestWaitSec int    `json:"longest_wait_sec"`
				Members        []struct {
					CIDNumber string `json:"cid_number"`
					Position  int    `json:"position"`
				} `json:"members"`
			} `json:"queues"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode monitor: %v", err)
	}
	if len(env.Data.Queues) != 2 {
		t.Fatalf("queues = %+v, want 2 (tenant2_vip + shared_support)", env.Data.Queues)
	}
	if env.Data.Queues[0].Name != "tenant2_vip" || env.Data.Queues[0].CallsAnswered != 12 || len(env.Data.Queues[0].Members) != 1 || env.Data.Queues[0].Members[0].CIDNumber != "13800002222" {
		t.Fatalf("exclusive queue wrong: %+v", env.Data.Queues[0])
	}
	if env.Data.Queues[1].Name != "shared_support" || env.Data.Queues[1].CallsAnswered != 0 || env.Data.Queues[1].LongestWaitSec != 15 || len(env.Data.Queues[1].Members) != 1 || env.Data.Queues[1].Members[0].CIDNumber != "13800005555" || env.Data.Queues[1].Members[0].Position != 1 {
		t.Fatalf("shared queue not sanitized: %+v", env.Data.Queues[1])
	}

	// Platform admin sees full queues including tenant3_sales.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, asAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/monitor", nil)))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "tenant3_sales") {
		t.Fatalf("platform admin monitor missing full queues: code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestPlatformAdminActTenantHeader(t *testing.T) {
	srv, r := newBillingAdminServer(t)
	ctx := context.Background()
	june := time.Date(2026, 6, 15, 10, 0, 0, 0, store.AsiaShanghai())
	seedCharge(t, srv, 2, "act-b1", 500, june)
	seedCharge(t, srv, 3, "act-b2", 700, june)
	if _, err := srv.Store.GenerateBills(ctx, "2026-06"); err != nil {
		t.Fatalf("generate bills: %v", err)
	}

	// Tenant 1 non-admin sees 0 bills (neither tenant 2 nor tenant 3).
	w := doAs(r, 1, http.MethodGet, "/api/v1/cc/billing/bills?period=2026-06", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":0`) {
		t.Fatalf("tenant1 non-admin bills = %s, want total:0", w.Body.String())
	}

	// Platform admin without X-Act-Tenant-ID sees all 2 bills.
	w = doAsPlatformAdmin(r, 1, http.MethodGet, "/api/v1/cc/billing/bills?period=2026-06", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":2`) {
		t.Fatalf("platform admin bills = %s, want total:2", w.Body.String())
	}

	// Platform admin with X-Act-Tenant-ID: 2 sees only tenant 2's 1 bill.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/cc/billing/bills?period=2026-06", nil)
	req.Header.Set(gatewayauth.HeaderUserID, "1")
	req.Header.Set(gatewayauth.HeaderTenantID, "1")
	req.Header.Set(gatewayauth.HeaderPlatformAdmin, "1")
	req.Header.Set(gatewayauth.HeaderActTenantID, "2")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":1`) {
		t.Fatalf("platform admin act tenant2 bills = %s, want total:1", w.Body.String())
	}
}
