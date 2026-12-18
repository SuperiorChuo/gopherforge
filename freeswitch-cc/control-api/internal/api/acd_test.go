package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/config"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/esl"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/metrics"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/store"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// fakeMultiESL handles multiple sequential ESL api/bgapi commands on pooled TCP
// connections and records every received raw command line for test assertions.
type fakeMultiESL struct {
	client *esl.Client
	mu     sync.Mutex
	cmds   []string
}

func newFakeMultiESL(t *testing.T, respond func(cmd string) string) *fakeMultiESL {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	f := &fakeMultiESL{}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				_, _ = fmt.Fprint(c, "Content-Type: auth/request\n\n")
				if readCmd(br) == "" {
					return
				}
				_, _ = fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
				for {
					cmd := readCmd(br)
					if cmd == "" {
						return
					}
					f.mu.Lock()
					f.cmds = append(f.cmds, cmd)
					f.mu.Unlock()
					body := respond(cmd)
					if strings.HasPrefix(cmd, "bgapi ") {
						_, _ = fmt.Fprintf(c, "Content-Type: command/reply\nReply-Text: %s\n\n", body)
						continue
					}
					_, _ = fmt.Fprintf(c, "Content-Type: api/response\nContent-Length: %d\n\n%s", len(body), body)
				}
			}(conn)
		}
	}()

	host, port, _ := net.SplitHostPort(ln.Addr().String())
	f.client = esl.New(host, port, "test")
	return f
}

func (f *fakeMultiESL) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.cmds))
	copy(out, f.cmds)
	return out
}

func newACDTestServer(eslClient *esl.Client, gws []store.Gateway, token string) (*gin.Engine, *metrics.Metrics) {
	gin.SetMode(gin.TestMode)
	m := metrics.New()
	srv := &Server{
		Cfg:     config.Config{APIToken: token},
		ESL:     eslClient,
		Metrics: m,
	}
	if gws != nil {
		srv.GwSource = fakeGWs{list: gws}
	}
	return srv.Router(), m
}

func doJSONReq(r *gin.Engine, method, target, body, token string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("X-CC-Token", token)
	}
	r.ServeHTTP(w, req)
	return w
}

func TestACDEndpointsRequireTokenAuth(t *testing.T) {
	r, _ := newACDTestServer(nil, []store.Gateway{}, "secret-tok")
	callID := "550e8400-e29b-41d4-a716-446655440000"
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/v1/calls/" + callID + "/park-moh", `{}`},
		{"/v1/calls/" + callID + "/broadcast", `{"media_path":"local_stream://moh"}`},
		{"/v1/calls/" + callID + "/bridge-agent", `{"agent_ext":"1001"}`},
		{"/v1/dialer/originate", `{"number":"13800138000","campaign_id":1,"lead_id":2,"tenant_id":3}`},
	} {
		w := doJSONReq(r, http.MethodPost, tc.path, tc.body, "")
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s without token: code=%d, want 401", tc.path, w.Code)
		}
	}
}

func TestParkCallMOHHappyPathDefaultAndCustom(t *testing.T) {
	callID := "550e8400-e29b-41d4-a716-446655440001"
	eslSrv := newFakeMultiESL(t, func(cmd string) string { return "+OK" })
	r, _ := newACDTestServer(eslSrv.client, nil, "tok")

	// Empty body uses default local_stream://moh.
	w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/park-moh", "", "tok")
	if w.Code != http.StatusOK {
		t.Fatalf("empty body: code=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp["call_id"] != callID || resp["parked"] != true || resp["moh_path"] != "local_stream://moh" {
		t.Fatalf("unexpected resp: %+v", resp)
	}
	wantCmds := []string{
		"api uuid_setvar " + callID + " cc_acd_parked 1",
		"api uuid_setvar " + callID + " cc_acd_moh local_stream://moh",
		"api uuid_transfer " + callID + " acd_park XML default",
	}
	got := eslSrv.recorded()
	if len(got) != len(wantCmds) {
		t.Fatalf("cmds = %v, want %v", got, wantCmds)
	}
	for i := range wantCmds {
		if got[i] != wantCmds[i] {
			t.Errorf("cmd[%d] = %q, want %q", i, got[i], wantCmds[i])
		}
	}

	// Custom MOH + announcement path.
	eslSrv2 := newFakeMultiESL(t, func(cmd string) string { return "+OK" })
	r2, _ := newACDTestServer(eslSrv2.client, nil, "tok")
	w2 := doJSONReq(r2, http.MethodPost, "/v1/calls/"+callID+"/park-moh",
		`{"moh_path":"/etc/freeswitch/moh/jazz.wav","announcement_path":"/etc/freeswitch/prompts/welcome.wav"}`, "tok")
	if w2.Code != http.StatusOK {
		t.Fatalf("custom moh: code=%d body=%s", w2.Code, w2.Body.String())
	}
	wantCmds2 := []string{
		"api uuid_setvar " + callID + " cc_acd_parked 1",
		"api uuid_setvar " + callID + " cc_acd_moh /etc/freeswitch/moh/jazz.wav",
		"api uuid_setvar " + callID + " cc_acd_announcement /etc/freeswitch/prompts/welcome.wav",
		"api uuid_transfer " + callID + " acd_park XML default",
	}
	got2 := eslSrv2.recorded()
	if len(got2) != len(wantCmds2) {
		t.Fatalf("cmds2 = %v, want %v", got2, wantCmds2)
	}
	for i := range wantCmds2 {
		if got2[i] != wantCmds2[i] {
			t.Errorf("cmd2[%d] = %q, want %q", i, got2[i], wantCmds2[i])
		}
	}
}

func TestParkCallMOHRejectsTraversalInjectionAndHandlesESLError(t *testing.T) {
	r, _ := newACDTestServer(nil, nil, "")
	callID := "550e8400-e29b-41d4-a716-446655440002"

	// Invalid UUID.
	if w := doJSONReq(r, http.MethodPost, "/v1/calls/bad;hupall/park-moh", `{}`, ""); w.Code != http.StatusBadRequest {
		t.Errorf("bad uuid: code=%d want 400", w.Code)
	}

	badBodies := []string{
		`{"moh_path":"../etc/passwd"}`,
		`{"moh_path":"/etc/freeswitch/moh/../../etc/passwd"}`,
		`{"moh_path":"/etc/passwd"}`,
		`{"moh_path":"/var/lib/freeswitch/recordings/call.wav"}`,
		`{"moh_path":"local_stream://moh;hupall"}`,
		`{"moh_path":"local_stream://moh,evil=1"}`,
		`{"moh_path":"local_stream://moh{evil=1}"}`,
		`{"moh_path":"local_stream://moh\n\napi hupall"}`,
		`{"moh_path":"http://evil.example/a.wav"}`,
		`{"announcement_path":"/etc/freeswitch/prompts/../secret.wav"}`,
		`{"announcement_path":"prompts/a.wav;uuid_kill x"}`,
		`{bad-json`,
	}
	for _, body := range badBodies {
		w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/park-moh", body, "")
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %s: code=%d want 400; resp=%s", body, w.Code, w.Body.String())
		}
	}

	// ESL -ERR -> 502.
	eslErr := newFakeMultiESL(t, func(cmd string) string {
		if strings.Contains(cmd, "uuid_transfer") {
			return "-ERR No such channel!"
		}
		return "+OK"
	})
	rErr, _ := newACDTestServer(eslErr.client, nil, "")
	w := doJSONReq(rErr, http.MethodPost, "/v1/calls/"+callID+"/park-moh", `{}`, "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("esl -ERR: code=%d want 502; body=%s", w.Code, w.Body.String())
	}
}

func TestBroadcastCallHappyPathAndValidation(t *testing.T) {
	callID := "550e8400-e29b-41d4-a716-446655440003"
	eslSrv := newFakeMultiESL(t, func(cmd string) string { return "+OK" })
	r, _ := newACDTestServer(eslSrv.client, nil, "")

	validCases := []struct {
		body    string
		wantCmd string
		wantLeg string
	}{
		{
			body:    `{"media_path":"/etc/freeswitch/prompts/queue_pos.wav"}`,
			wantCmd: "api uuid_broadcast " + callID + " /etc/freeswitch/prompts/queue_pos.wav aleg",
			wantLeg: "aleg",
		},
		{
			body:    `{"media_path":"prompts/thanks.mp3","leg":"both"}`,
			wantCmd: "api uuid_broadcast " + callID + " prompts/thanks.mp3 both",
			wantLeg: "both",
		},
		{
			body:    `{"media_path":"local_stream://moh","leg":"bleg"}`,
			wantCmd: "api uuid_broadcast " + callID + " local_stream://moh bleg",
			wantLeg: "bleg",
		},
		{
			body:    `{"media_path":"tone_stream://%(200,100,440);loops=2","leg":"aleg"}`,
			wantCmd: "api uuid_broadcast " + callID + " tone_stream://%(200,100,440);loops=2 aleg",
			wantLeg: "aleg",
		},
	}

	for _, tc := range validCases {
		w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/broadcast", tc.body, "")
		if w.Code != http.StatusOK {
			t.Fatalf("body %s: code=%d resp=%s", tc.body, w.Code, w.Body.String())
		}
		var resp map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp["call_id"] != callID || resp["leg"] != tc.wantLeg {
			t.Errorf("resp=%+v want leg=%s", resp, tc.wantLeg)
		}
	}

	got := eslSrv.recorded()
	if len(got) != len(validCases) {
		t.Fatalf("recorded=%d want %d", len(got), len(validCases))
	}
	for i, tc := range validCases {
		if got[i] != tc.wantCmd {
			t.Errorf("cmd[%d] = %q, want %q", i, got[i], tc.wantCmd)
		}
	}

	// Reject path traversal, injection, and invalid leg without touching ESL.
	rNil, _ := newACDTestServer(nil, nil, "")
	for _, body := range []string{
		`{}`,
		`{"media_path":"../etc/shadow"}`,
		`{"media_path":"/etc/freeswitch/prompts/../../etc/passwd"}`,
		`{"media_path":"tone_stream://%(200,100,440);system rm -rf /"}`,
		`{"media_path":"prompts/a.wav bleg"}`,
		`{"media_path":"prompts/a.wav\n\napi hupall"}`,
		`{"media_path":"prompts/a.wav","leg":"all"}`,
		`{"media_path":"prompts/a.wav","leg":"aleg;hupall"}`,
	} {
		w := doJSONReq(rNil, http.MethodPost, "/v1/calls/"+callID+"/broadcast", body, "")
		if w.Code != http.StatusBadRequest {
			t.Errorf("bad body %s: code=%d want 400", body, w.Code)
		}
	}

	// ESL error -> 502.
	eslErr := newFakeMultiESL(t, func(cmd string) string { return "-ERR Cannot locate session" })
	rErr, _ := newACDTestServer(eslErr.client, nil, "")
	w := doJSONReq(rErr, http.MethodPost, "/v1/calls/"+callID+"/broadcast", `{"media_path":"local_stream://moh"}`, "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("esl err: code=%d want 502", w.Code)
	}
}

func TestBridgeAgentHappyPathBgapiAndMetrics(t *testing.T) {
	callerUUID := "550e8400-e29b-41d4-a716-446655440010"
	eslSrv := newFakeMultiESL(t, func(cmd string) string {
		return "+OK Job-UUID: job-bridge-001"
	})
	r, m := newACDTestServer(eslSrv.client, nil, "")

	body := `{
		"agent_ext":"1001",
		"ring_timeout_sec":30,
		"caller_id_name":"VIP Caller",
		"caller_id_number":"+8613800138000",
		"tenant_id":7,
		"queue_id":42
	}`
	w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callerUUID+"/bridge-agent", body, "")
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp["caller_uuid"] != callerUUID || resp["agent_ext"] != "1001" || resp["job_uuid"] != "job-bridge-001" {
		t.Fatalf("unexpected resp: %+v", resp)
	}

	cmds := eslSrv.recorded()
	if len(cmds) != 1 {
		t.Fatalf("want 1 cmd, got %v", cmds)
	}
	wantCmd := "bgapi originate {ignore_early_media=true,origination_timeout=30,originate_timeout=30,origination_caller_id_name='VIP Caller',origination_caller_id_number=+8613800138000,RECORD_STEREO=true,cc_acd_call_id=" + callerUUID + ",cc_agent_ext=1001,cc_tenant_id=7,cc_acd_queue=42}user/1001@$${domain} &bridge(" + callerUUID + ")"
	if cmds[0] != wantCmd {
		t.Fatalf("cmd =\n  %q\nwant:\n  %q", cmds[0], wantCmd)
	}

	if got := testutil.ToFloat64(m.ACDBridgeAttemptsTotal.WithLabelValues("ok")); got != 1 {
		t.Errorf("fscc_acd_bridge_attempts_total{result=ok} = %v, want 1", got)
	}

	// Default ring timeout (25) & unquoted single-word caller_id_name.
	w2 := doJSONReq(r, http.MethodPost, "/v1/calls/"+callerUUID+"/bridge-agent",
		`{"agent_ext":"1002","caller_id_name":"Alice"}`, "")
	if w2.Code != http.StatusOK {
		t.Fatalf("default timeout: code=%d body=%s", w2.Code, w2.Body.String())
	}
	cmds = eslSrv.recorded()
	if !strings.Contains(cmds[1], "origination_timeout=25") || !strings.Contains(cmds[1], "origination_caller_id_name=Alice,") {
		t.Errorf("unexpected cmd[1] = %q", cmds[1])
	}
}

func TestBridgeAgentRejectsESLInjectionAndRecordsErrorMetric(t *testing.T) {
	callerUUID := "550e8400-e29b-41d4-a716-446655440011"
	r, _ := newACDTestServer(nil, nil, "")

	badBodies := []string{
		`{}`,
		`{"agent_ext":"1001;hupall"}`,
		`{"agent_ext":"1001,evil=1"}`,
		`{"agent_ext":"1001@evil.com"}`,
		`{"agent_ext":"1001\n\napi hupall"}`,
		`{"agent_ext":"1001","ring_timeout_sec":4}`,
		`{"agent_ext":"1001","ring_timeout_sec":121}`,
		`{"agent_ext":"1001","ring_timeout_sec":-1}`,
		`{"agent_ext":"1001","caller_id_name":"Alice,execute_on_answer=system"}`,
		`{"agent_ext":"1001","caller_id_name":"Alice{evil=1}"}`,
		`{"agent_ext":"1001","caller_id_name":"Alice}user/9999"}`,
		`{"agent_ext":"1001","caller_id_name":"Alice;hupall"}`,
		`{"agent_ext":"1001","caller_id_name":"Alice\n\napi hupall"}`,
		`{"agent_ext":"1001","caller_id_name":"${system(id)}"}`,
		`{"agent_ext":"1001","caller_id_name":"O'Brien"}`,
		`{"agent_ext":"1001","caller_id_number":"13800,evil=1"}`,
		`{"agent_ext":"1001","caller_id_number":"13800;hupall"}`,
		`{"agent_ext":"1001","caller_id_number":"13800{a}"}`,
	}
	for _, body := range badBodies {
		w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callerUUID+"/bridge-agent", body, "")
		if w.Code != http.StatusBadRequest {
			t.Errorf("injection body %s: code=%d want 400; resp=%s", body, w.Code, w.Body.String())
		}
	}

	// ESL error increments error counter and returns 502.
	eslErr := newFakeMultiESL(t, func(cmd string) string { return "-ERR USER_NOT_REGISTERED" })
	rErr, mErr := newACDTestServer(eslErr.client, nil, "")
	w := doJSONReq(rErr, http.MethodPost, "/v1/calls/"+callerUUID+"/bridge-agent", `{"agent_ext":"1001"}`, "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("esl err: code=%d want 502; body=%s", w.Code, w.Body.String())
	}
	if got := testutil.ToFloat64(mErr.ACDBridgeAttemptsTotal.WithLabelValues("error")); got != 1 {
		t.Errorf("fscc_acd_bridge_attempts_total{result=error} = %v, want 1", got)
	}
}

func TestDialerOriginateLCRSelectionAMDAndPark(t *testing.T) {
	eslSrv := newFakeMultiESL(t, func(cmd string) string {
		return "+OK Job-UUID: job-dial-100"
	})
	gws := []store.Gateway{
		{Name: "gw-disabled", DialPrefix: "1", RatePerMin: 1, CallerNumber: "0101111", Disabled: true},
		{Name: "gw-expensive", DialPrefix: "1", RatePerMin: 50, CallerNumber: "0102222"},
		{Name: "gw-cheap", DialPrefix: "1", RatePerMin: 10, CallerNumber: "0103333"},
	}
	r, m := newACDTestServer(eslSrv.client, gws, "")

	// Empty gateway -> LCR picks cheapest enabled gateway (gw-cheap), caller_id pool overrides gateway default.
	body := `{
		"number":"13800138000",
		"caller_id":"02199990001",
		"campaign_id":12,
		"lead_id":345,
		"tenant_id":8,
		"queue_id":99,
		"enable_amd":true,
		"park_on_answer":true
	}`
	w := doJSONReq(r, http.MethodPost, "/v1/dialer/originate", body, "")
	if w.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	callID, _ := resp["call_id"].(string)
	if !callUUIDRe.MatchString(callID) {
		t.Fatalf("invalid generated call_id: %q", callID)
	}
	if resp["gateway"] != "gw-cheap" || resp["caller_id"] != "02199990001" ||
		resp["campaign_id"] != float64(12) || resp["lead_id"] != float64(345) ||
		resp["job_uuid"] != "job-dial-100" {
		t.Fatalf("unexpected resp: %+v", resp)
	}

	cmds := eslSrv.recorded()
	if len(cmds) != 1 {
		t.Fatalf("want 1 cmd, got %v", cmds)
	}
	wantCmd := "bgapi originate {ignore_early_media=true,origination_uuid=" + callID + ",origination_timeout=35,originate_timeout=35,origination_caller_id_number=02199990001,origination_caller_id_name=cc-dialer,RECORD_STEREO=true,cc_risk_checked=1,cc_gateway=gw-cheap,cc_campaign_id=12,cc_lead_id=345,cc_tenant_id=8,cc_acd_queue=99,cc_early_media=1}sofia/gateway/gw-cheap/3800138000 acd_park XML default"
	if cmds[0] != wantCmd {
		t.Fatalf("cmd =\n  %q\nwant:\n  %q", cmds[0], wantCmd)
	}

	// park_on_answer=false + explicit gateway + explicit call_id + default gateway caller_id + enable_amd=false.
	fixedID := "550e8400-e29b-41d4-a716-446655440099"
	body2 := `{
		"call_id":"` + fixedID + `",
		"number":"13800138000",
		"gateway":"gw-expensive",
		"campaign_id":12,
		"lead_id":346,
		"tenant_id":8,
		"ring_timeout_sec":45,
		"enable_amd":false,
		"park_on_answer":false
	}`
	w2 := doJSONReq(r, http.MethodPost, "/v1/dialer/originate", body2, "")
	if w2.Code != http.StatusOK {
		t.Fatalf("second dial: code=%d body=%s", w2.Code, w2.Body.String())
	}
	cmds = eslSrv.recorded()
	if strings.Contains(cmds[1], "cc_early_media=1") {
		t.Errorf("enable_amd=false must omit cc_early_media=1: %q", cmds[1])
	}
	if !strings.HasSuffix(cmds[1], "}sofia/gateway/gw-expensive/3800138000 &park()") {
		t.Errorf("park_on_answer=false must target &park(): %q", cmds[1])
	}
	if !strings.Contains(cmds[1], "origination_caller_id_number=0102222") || !strings.Contains(cmds[1], "origination_uuid="+fixedID) {
		t.Errorf("expected gateway caller_id and fixed call_id: %q", cmds[1])
	}

	if got := testutil.ToFloat64(m.DialerOriginatesTotal.WithLabelValues("ok")); got != 2 {
		t.Errorf("fscc_dialer_originates_total{result=ok} = %v, want 2", got)
	}
}

func TestDialerOriginateValidationInjectionAndErrors(t *testing.T) {
	gws := []store.Gateway{
		{Name: "gw-down", DialPrefix: "1", Disabled: true},
		{Name: "gw-ok", DialPrefix: "1", CallerNumber: "0108888"},
	}
	r, m := newACDTestServer(nil, gws, "")

	badBodies := []string{
		`{"number":"13800138000","lead_id":1,"tenant_id":1}`,                                            // missing campaign_id
		`{"number":"13800138000","campaign_id":1,"tenant_id":1}`,                                        // missing lead_id
		`{"number":"13800138000","campaign_id":1,"lead_id":1}`,                                          // missing tenant_id
		`{"number":"13800;hupall","campaign_id":1,"lead_id":1,"tenant_id":1}`,                           // injection in number
		`{"number":"13800138000","gateway":"gw,evil=1","campaign_id":1,"lead_id":1,"tenant_id":1}`,      // comma in gateway
		`{"number":"13800138000","gateway":"gw-down","campaign_id":1,"lead_id":1,"tenant_id":1}`,        // disabled gateway
		`{"number":"13800138000","gateway":"no-such-gw","campaign_id":1,"lead_id":1,"tenant_id":1}`,     // missing gateway
		`{"number":"99999999","campaign_id":1,"lead_id":1,"tenant_id":1}`,                               // no LCR route
		`{"number":"13800138000","caller_id":"021,evil=1","campaign_id":1,"lead_id":1,"tenant_id":1}`,   // injection in caller_id
		`{"number":"13800138000","caller_id":"021{x}","campaign_id":1,"lead_id":1,"tenant_id":1}`,       // braces in caller_id
		`{"number":"13800138000","ring_timeout_sec":9,"campaign_id":1,"lead_id":1,"tenant_id":1}`,       // timeout too low
		`{"number":"13800138000","ring_timeout_sec":91,"campaign_id":1,"lead_id":1,"tenant_id":1}`,      // timeout too high
		`{"number":"13800138000","call_id":"not-a-uuid","campaign_id":1,"lead_id":1,"tenant_id":1}`,     // invalid call_id
	}
	for _, body := range badBodies {
		w := doJSONReq(r, http.MethodPost, "/v1/dialer/originate", body, "")
		if w.Code != http.StatusBadRequest {
			t.Errorf("bad body %s: code=%d want 400; resp=%s", body, w.Code, w.Body.String())
		}
	}

	// ESL error -> 502 and error metric incremented.
	eslErr := newFakeMultiESL(t, func(cmd string) string { return "-ERR NORMAL_TEMPORARY_FAILURE" })
	rErr, mErr := newACDTestServer(eslErr.client, gws, "")
	w := doJSONReq(rErr, http.MethodPost, "/v1/dialer/originate",
		`{"number":"13800138000","campaign_id":1,"lead_id":2,"tenant_id":3}`, "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("esl err: code=%d want 502; body=%s", w.Code, w.Body.String())
	}
	if got := testutil.ToFloat64(mErr.DialerOriginatesTotal.WithLabelValues("error")); got != 1 {
		t.Errorf("fscc_dialer_originates_total{result=error} = %v, want 1", got)
	}
	// Route-not-found/disabled gateway calls on r also recorded error metrics.
	if got := testutil.ToFloat64(m.DialerOriginatesTotal.WithLabelValues("error")); got != 3 {
		t.Errorf("route error count = %v, want 3", got)
	}
}

func TestACDEndpointsConcurrentRaceSafety(t *testing.T) {
	eslSrv := newFakeMultiESL(t, func(cmd string) string {
		if strings.HasPrefix(cmd, "bgapi ") {
			return "+OK Job-UUID: race-job"
		}
		return "+OK"
	})
	gws := []store.Gateway{{Name: "gw1", DialPrefix: "1", CallerNumber: "0101000"}}
	r, m := newACDTestServer(eslSrv.client, gws, "race-tok")

	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		idx := i
		go func() {
			defer wg.Done()
			callID := fmt.Sprintf("550e8400-e29b-41d4-a716-44665544%04d", idx)
			if w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/park-moh", `{}`, "race-tok"); w.Code != http.StatusOK {
				t.Errorf("park-moh[%d] code=%d", idx, w.Code)
			}
			if w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/broadcast", `{"media_path":"local_stream://moh"}`, "race-tok"); w.Code != http.StatusOK {
				t.Errorf("broadcast[%d] code=%d", idx, w.Code)
			}
			if w := doJSONReq(r, http.MethodPost, "/v1/calls/"+callID+"/bridge-agent", `{"agent_ext":"1001"}`, "race-tok"); w.Code != http.StatusOK {
				t.Errorf("bridge-agent[%d] code=%d", idx, w.Code)
			}
			if w := doJSONReq(r, http.MethodPost, "/v1/dialer/originate",
				fmt.Sprintf(`{"number":"13800138%03d","campaign_id":1,"lead_id":%d,"tenant_id":2}`, idx, idx+1), "race-tok"); w.Code != http.StatusOK {
				t.Errorf("dialer[%d] code=%d", idx, w.Code)
			}
		}()
	}
	wg.Wait()

	if got := testutil.ToFloat64(m.ACDBridgeAttemptsTotal.WithLabelValues("ok")); got != workers {
		t.Errorf("bridge ok metric = %v, want %d", got, workers)
	}
	if got := testutil.ToFloat64(m.DialerOriginatesTotal.WithLabelValues("ok")); got != workers {
		t.Errorf("dialer ok metric = %v, want %d", got, workers)
	}
}
