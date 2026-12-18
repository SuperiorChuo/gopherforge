package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	ccstorage "github.com/go-admin-kit/services/cc/internal/storage"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
)

func newPhase0TestServer(t *testing.T, fsBase string) (*Server, *gin.Engine, *hub.Hub) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, dbErr := db.DB(); dbErr == nil {
		// Keep a single shared in-memory SQLite connection across background goroutines.
		sqlDB.SetMaxOpenConns(1)
	}
	if err := db.AutoMigrate(
		&store.Call{}, &store.WebhookLog{}, &store.Agent{}, &store.Contact{},
		&store.CCPrepaidHold{}, &store.CCRateVersion{}, &store.CCSettlement{},
		&store.CCRate{}, &store.CCBillingAccount{}, &store.CCCallCharge{}, &store.CCAccountTxn{}, &store.CCBill{},
		&store.CCTranscript{}, &store.CCQcKeyword{}, &store.CCQcResult{}, &store.CCTranscribeJob{},
		&store.CCRiskPolicy{}, &store.CCRiskListEntry{}, &store.CCRiskAttempt{}, &store.CCVoiceNotify{},
		&store.CCCampaign{}, &store.CCCampaignLead{}, &store.CCAgentStatusLog{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	h := hub.New()
	srv := &Server{
		Store:  store.NewWithDB(db),
		FS:     fsclient.New(fsBase, "test-token"),
		Secret: "test-jwt-secret",
		Hub:    h,
	}
	r := gin.New()
	srv.RegisterRoutes(r)
	return srv, r, h
}

func withCCPerms(req *http.Request) *http.Request {
	req.Header.Set("X-Auth-Permissions", "cc:read,cc:write")
	return req
}

func waitEvent(t *testing.T, ch <-chan []byte) hub.Event {
	t.Helper()
	select {
	case b := <-ch:
		var ev hub.Event
		if err := json.Unmarshal(b, &ev); err != nil {
			t.Fatalf("unmarshal ws event: %v", err)
		}
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ws event")
		return hub.Event{}
	}
}

func assertNoEvent(t *testing.T, ch <-chan []byte, wait time.Duration) {
	t.Helper()
	select {
	case b := <-ch:
		t.Fatalf("unexpected ws event leaked: %s", string(b))
	case <-time.After(wait):
	}
}

func TestPhase0WebhookRichEventsQualityAndBroadcast(t *testing.T) {
	srv, r, h := newPhase0TestServer(t, "")
	ctx := context.Background()

	// Seed agent 2001 bound to tenant 2 so tenant resolution works from extension too.
	if _, err := srv.Store.BindAgent(ctx, &store.Agent{TenantID: 2, UserID: 22, Extension: "2001", DisplayName: "Agent T2"}); err != nil {
		t.Fatalf("bind agent: %v", err)
	}

	chT1, unregT1 := h.Register(11, 1)
	defer unregT1()
	chT2, unregT2 := h.Register(22, 2)
	defer unregT2()

	const callID = "11111111-2222-3333-4444-555555555555"

	// 1. call.answered creates tenant-2 call via extension binding.
	w := postWebhook(r, envelope("call.answered", callID, map[string]any{
		"caller": "13800001111", "callee": "2001", "agent_ext": "2001", "direction": "inbound",
	}), "")
	if w.Code != http.StatusOK {
		t.Fatalf("call.answered: code=%d body=%s", w.Code, w.Body.String())
	}
	if ev := waitEvent(t, chT2); ev.Type != "call.answered" || ev.CallID != callID {
		t.Fatalf("answered ev = %+v", ev)
	}

	// 2. Real-time call events: bridged / unbridged / hold / unhold / dtmf -> tenant 2 only.
	for _, tc := range []struct {
		evType string
		extra  map[string]any
		digit  string
	}{
		{"call.bridged", map[string]any{"peer_uuid": "peer-1"}, ""},
		{"call.unbridged", map[string]any{}, ""},
		{"call.hold", map[string]any{}, ""},
		{"call.unhold", map[string]any{}, ""},
		{"call.dtmf", map[string]any{"digit": "5"}, "5"},
	} {
		w = postWebhook(r, envelope(tc.evType, callID, tc.extra), "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: code=%d body=%s", tc.evType, w.Code, w.Body.String())
		}
		ev := waitEvent(t, chT2)
		if ev.Type != tc.evType || ev.CallID != callID || ev.Digit != tc.digit {
			t.Fatalf("%s got %+v", tc.evType, ev)
		}
	}

	// 3. recording.paused & recording.resumed persist flag and broadcast to tenant 2.
	w = postWebhook(r, envelope("recording.paused", callID, map[string]any{"recording_paused": true, "path": "/rec/x.wav"}), "")
	if w.Code != http.StatusOK {
		t.Fatalf("recording.paused: code=%d body=%s", w.Code, w.Body.String())
	}
	evPaused := waitEvent(t, chT2)
	if evPaused.Type != "recording.paused" || evPaused.RecordingPaused == nil || !*evPaused.RecordingPaused {
		t.Fatalf("recording.paused ws = %+v", evPaused)
	}
	callAfterPause, err := srv.Store.GetCall(ctx, 2, callID)
	if err != nil || !callAfterPause.RecordingPaused || callAfterPause.Status != "answered" {
		t.Fatalf("after pause call = %+v err=%v", callAfterPause, err)
	}

	w = postWebhook(r, envelope("recording.resumed", callID, map[string]any{"recording_paused": false}), "")
	if w.Code != http.StatusOK {
		t.Fatalf("recording.resumed: code=%d body=%s", w.Code, w.Body.String())
	}
	evResumed := waitEvent(t, chT2)
	if evResumed.Type != "recording.resumed" || evResumed.RecordingPaused == nil || *evResumed.RecordingPaused {
		t.Fatalf("recording.resumed ws = %+v", evResumed)
	}
	callAfterResume, err := srv.Store.GetCall(ctx, 2, callID)
	if err != nil || callAfterResume.RecordingPaused {
		t.Fatalf("after resume call = %+v err=%v", callAfterResume, err)
	}

	// 4. call.hangup persists MOS, jitter, packet loss, PDD, hangup_disposition, gateway_name.
	w = postWebhook(r, envelope("call.hangup", callID, map[string]any{
		"cause":              "NORMAL_CLEARING",
		"duration_sec":       float64(95),
		"mos":                4.32,
		"jitter_ms":          8.4,
		"packet_loss_pct":    0.45,
		"pdd_ms":             float64(380),
		"hangup_disposition": "recv_bye",
		"gateway_name":       "carrier-cn-east",
	}), "")
	if w.Code != http.StatusOK {
		t.Fatalf("call.hangup: code=%d body=%s", w.Code, w.Body.String())
	}
	evHangup := waitEvent(t, chT2)
	if evHangup.Type != "call.hangup" || evHangup.MOS == nil || *evHangup.MOS != 4.32 || evHangup.GatewayName != "carrier-cn-east" {
		t.Fatalf("hangup ws = %+v", evHangup)
	}
	persisted, err := srv.Store.GetCall(ctx, 2, callID)
	if err != nil {
		t.Fatalf("GetCall: %v", err)
	}
	if persisted.MOS == nil || *persisted.MOS != 4.32 ||
		persisted.JitterMS == nil || *persisted.JitterMS != 8.4 ||
		persisted.PacketLossPct == nil || *persisted.PacketLossPct != 0.45 ||
		persisted.PDDMS == nil || *persisted.PDDMS != 380 ||
		persisted.HangupDisposition != "recv_bye" ||
		persisted.GatewayName != "carrier-cn-east" {
		t.Fatalf("persisted quality fields mismatch: %+v", persisted)
	}

	// 5. agent.registered, agent.unregistered, queue.event -> routed to tenant 2 (not tenant 1).
	for _, tc := range []struct {
		evType string
		extra  map[string]any
	}{
		{"agent.registered", map[string]any{"agent_ext": "2001", "network_ip": "10.0.0.5"}},
		{"agent.unregistered", map[string]any{"agent_ext": "2001"}},
		{"queue.event", map[string]any{"queue": "vip", "agent_ext": "2001", "action": "member-queue-start"}},
	} {
		raw, _ := json.Marshal(map[string]any{"event": tc.evType, "source": "go-freeswitch-cc", "payload": tc.extra})
		if w = postWebhook(r, raw, ""); w.Code != http.StatusOK {
			t.Fatalf("%s: code=%d body=%s", tc.evType, w.Code, w.Body.String())
		}
		ev := waitEvent(t, chT2)
		if ev.Type != tc.evType {
			t.Fatalf("%s ws type = %q", tc.evType, ev.Type)
		}
	}
	// Tenant 1 must have received ZERO tenant-2 events so far.
	assertNoEvent(t, chT1, 150*time.Millisecond)

	// 6. Global fs.restarted broadcasts to all connected tenants (tenant 1 and tenant 2).
	rawRestart, _ := json.Marshal(map[string]any{
		"event":   "fs.restarted",
		"source":  "go-freeswitch-cc",
		"payload": map[string]any{"core_uuid": "new-core-uuid", "reconciled_calls": 2},
	})
	if w = postWebhook(r, rawRestart, ""); w.Code != http.StatusOK {
		t.Fatalf("fs.restarted: code=%d body=%s", w.Code, w.Body.String())
	}
	if ev1 := waitEvent(t, chT1); ev1.Type != "fs.restarted" {
		t.Fatalf("t1 fs.restarted = %+v", ev1)
	}
	if ev2 := waitEvent(t, chT2); ev2.Type != "fs.restarted" {
		t.Fatalf("t2 fs.restarted = %+v", ev2)
	}

	// 7. mod_json_cdr also persists RTP quality telemetry from FreeSWITCH variables.
	cdrPayload, _ := json.Marshal(map[string]any{
		"variables": map[string]string{
			"uuid":                             "cdr-quality-1",
			"cc_tenant_id":                     "2",
			"direction":                        "outbound",
			"caller_id_number":                 "2001",
			"destination_number":               "13900001234",
			"billsec":                          "40",
			"hangup_cause":                     "NORMAL_CLEARING",
			"rtp_audio_in_mos":                 "4.15",
			"rtp_audio_in_jitter_max_variance": "64",
			"rtp_audio_in_packet_count":        "1980",
			"rtp_audio_in_skip_packet_count":   "15",
			"rtp_audio_in_flaw_total":          "5",
			"progress_media_msec":              "520",
			"sip_hangup_disposition":           "send_bye",
			"cc_gateway":                       "carrier-backup",
		},
	})
	cdrReq := httptest.NewRequest(http.MethodPost, "/api/v1/cc/cdr", bytes.NewReader(cdrPayload))
	cdrReq.Header.Set("Content-Type", "application/json")
	cdrW := httptest.NewRecorder()
	r.ServeHTTP(cdrW, cdrReq)
	if cdrW.Code != http.StatusOK {
		t.Fatalf("cdr quality: code=%d body=%s", cdrW.Code, cdrW.Body.String())
	}
	cdrCall, err := srv.Store.GetCall(ctx, 2, "cdr-quality-1")
	if err != nil {
		t.Fatalf("get cdr call: %v", err)
	}
	if cdrCall.MOS == nil || *cdrCall.MOS != 4.15 ||
		cdrCall.JitterMS == nil || *cdrCall.JitterMS != 8.0 ||
		cdrCall.PacketLossPct == nil || *cdrCall.PacketLossPct != 1.0 ||
		cdrCall.PDDMS == nil || *cdrCall.PDDMS != 520 ||
		cdrCall.HangupDisposition != "send_bye" ||
		cdrCall.GatewayName != "carrier-backup" {
		t.Fatalf("cdr quality fields = %+v", cdrCall)
	}
}

func TestReportsQualityAggregationAndTenantIsolation(t *testing.T) {
	srv, r, _ := newPhase0TestServer(t, "")
	base := time.Date(2026, 7, 17, 10, 0, 0, 0, store.AsiaShanghai())
	ans := base.Add(2 * time.Second)
	f64 := func(v float64) *float64 { return &v }
	iPtr := func(v int) *int { return &v }

	seed := []*store.Call{
		// Tenant 1, gateway carrier-a: answered, good MOS
		{TenantID: 1, CallID: "q1", GatewayName: "carrier-a", StartedAt: &base, AnsweredAt: &ans, DurationSec: 60, PDDMS: iPtr(300), MOS: f64(4.4), PacketLossPct: f64(0.2), JitterMS: f64(6.0)},
		// Tenant 1, gateway carrier-a: answered, poor MOS (<3.5)
		{TenantID: 1, CallID: "q2", GatewayName: "carrier-a", StartedAt: &base, AnsweredAt: &ans, DurationSec: 30, PDDMS: iPtr(500), MOS: f64(3.2), PacketLossPct: f64(3.8), JitterMS: f64(24.0)},
		// Tenant 1, gateway carrier-a: unanswered (no MOS)
		{TenantID: 1, CallID: "q3", GatewayName: "carrier-a", StartedAt: &base},
		// Tenant 1, gateway carrier-b: answered, good MOS
		{TenantID: 1, CallID: "q4", GatewayName: "carrier-b", StartedAt: &base, AnsweredAt: &ans, DurationSec: 90, PDDMS: iPtr(200), MOS: f64(4.1), PacketLossPct: f64(0.5), JitterMS: f64(10.0)},
		// Tenant 2 call on same date: MUST NOT leak into tenant 1 quality report!
		{TenantID: 2, CallID: "q-other-tenant", GatewayName: "carrier-t2", StartedAt: &base, AnsweredAt: &ans, DurationSec: 500, PDDMS: iPtr(9999), MOS: f64(1.1), PacketLossPct: f64(50.0), JitterMS: f64(99.0)},
	}
	for _, c := range seed {
		if err := srv.Store.DB().Create(c).Error; err != nil {
			t.Fatalf("seed call %s: %v", c.CallID, err)
		}
	}

	req := withCCPerms(httptest.NewRequest(http.MethodGet, "/api/v1/cc/reports/quality?from=2026-07-17&to=2026-07-17", nil))
	req.Header.Set("X-Auth-User-ID", "1")
	req.Header.Set("X-Auth-Tenant-ID", "1")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("quality report: code=%d body=%s", w.Code, w.Body.String())
	}

	var env struct {
		Data store.ReportQuality `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, w.Body.String())
	}
	rep := env.Data
	if rep.From != "2026-07-17" || rep.To != "2026-07-17" {
		t.Fatalf("from/to = %s..%s", rep.From, rep.To)
	}
	// Summary across tenant 1 (4 calls, 3 answered => ASR 75%, ACD (60+30+90)/3=60s, PDD (300+500+200)/3=333.3, MOS (4.4+3.2+4.1)/3=3.9, poor=1, loss (0.2+3.8+0.5)/3=1.5, jitter (6+24+10)/3=13.3)
	s := rep.Summary
	if s.TotalCalls != 4 || s.AnsweredCalls != 3 || s.ASRPct != 75.0 || s.AvgACDSec != 60.0 ||
		s.AvgPDDMS != 333.3 || s.AvgMOS != 3.9 || s.PoorMOSCalls != 1 ||
		s.AvgPacketLossPct != 1.5 || s.AvgJitterMS != 13.3 {
		t.Fatalf("summary mismatch: %+v", s)
	}
	if len(rep.ByGateway) != 2 {
		t.Fatalf("by_gateway len = %d, want 2: %+v", len(rep.ByGateway), rep.ByGateway)
	}
	if rep.ByGateway[0].GatewayName != "carrier-a" || rep.ByGateway[0].TotalCalls != 3 || rep.ByGateway[0].AnsweredCalls != 2 || rep.ByGateway[0].PoorMOSCalls != 1 || rep.ByGateway[0].AvgMOS != 3.8 {
		t.Fatalf("carrier-a row = %+v", rep.ByGateway[0])
	}
	if rep.ByGateway[1].GatewayName != "carrier-b" || rep.ByGateway[1].TotalCalls != 1 || rep.ByGateway[1].ASRPct != 100.0 || rep.ByGateway[1].AvgMOS != 4.1 {
		t.Fatalf("carrier-b row = %+v", rep.ByGateway[1])
	}

	// Date-range clamping checks (default 7d allowed, 90d allowed, 91d/inverted rejected).
	for _, tc := range []struct {
		query string
		code  int
	}{
		{"", http.StatusOK},
		{"?from=2026-07-01&to=2026-09-28", http.StatusOK},
		{"?from=2026-07-01&to=2026-09-29", http.StatusBadRequest},
		{"?from=2026-07-20&to=2026-07-17", http.StatusBadRequest},
		{"?from=bad-date", http.StatusBadRequest},
	} {
		req := withCCPerms(httptest.NewRequest(http.MethodGet, "/api/v1/cc/reports/quality"+tc.query, nil))
		req.Header.Set("X-Auth-User-ID", "1")
		req.Header.Set("X-Auth-Tenant-ID", "1")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != tc.code {
			t.Fatalf("GET /reports/quality%s: code=%d want=%d body=%s", tc.query, rec.Code, tc.code, rec.Body.String())
		}
	}
}

func TestRecordingPauseResumeEndpointAndTenantIsolation(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CC-Token") != "test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/recording/pause"):
			_, _ = w.Write([]byte(`{"call_id":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee","recording_paused":true}`))
		case strings.HasSuffix(r.URL.Path, "/recording/resume"):
			_, _ = w.Write([]byte(`{"call_id":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee","recording_paused":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	srv, r, h := newPhase0TestServer(t, upstream.URL)
	const callID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	if err := srv.Store.DB().Create(&store.Call{TenantID: 2, CallID: callID, Status: "answered", Caller: "13800001234", AgentExt: "2001"}).Error; err != nil {
		t.Fatalf("seed call: %v", err)
	}

	chT2, unregT2 := h.Register(9, 2)
	defer unregT2()

	// Invalid UUID -> 400.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/calls/bad-id!/recording/pause", nil), "2")))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad uuid: code=%d", w.Code)
	}

	// Cross-tenant pause attempt (tenant 3 on tenant 2's call) -> 403, control-api NOT called.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/calls/"+callID+"/recording/pause", nil), "3")))
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-tenant pause: code=%d body=%s", w.Code, w.Body.String())
	}
	if upstreamHits.Load() != 0 {
		t.Fatalf("upstream must not be called for cross-tenant request, hits=%d", upstreamHits.Load())
	}

	// Tenant 2 pause -> 200, DB updated, WS broadcast.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/calls/"+callID+"/recording/pause", nil), "2")))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"recording_paused":true`) || !strings.Contains(w.Body.String(), callID) {
		t.Fatalf("pause: code=%d body=%s", w.Code, w.Body.String())
	}
	if ev := waitEvent(t, chT2); ev.Type != "recording.paused" || ev.RecordingPaused == nil || !*ev.RecordingPaused {
		t.Fatalf("pause ws event = %+v", ev)
	}
	gotCall, err := srv.Store.GetCall(context.Background(), 2, callID)
	if err != nil || !gotCall.RecordingPaused {
		t.Fatalf("call after pause = %+v err=%v", gotCall, err)
	}

	// Tenant 2 resume -> 200, DB updated, WS broadcast.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/calls/"+callID+"/recording/resume", nil), "2")))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"recording_paused":false`) {
		t.Fatalf("resume: code=%d body=%s", w.Code, w.Body.String())
	}
	if ev := waitEvent(t, chT2); ev.Type != "recording.resumed" || ev.RecordingPaused == nil || *ev.RecordingPaused {
		t.Fatalf("resume ws event = %+v", ev)
	}
	gotCall, err = srv.Store.GetCall(context.Background(), 2, callID)
	if err != nil || gotCall.RecordingPaused {
		t.Fatalf("call after resume = %+v err=%v", gotCall, err)
	}
}

func TestRecordingArchiveOnReadyAndPlaybackFromS3WithFallback(t *testing.T) {
	wavBytes := []byte("RIFF\x24\x00\x00\x00WAVEfmt-archive-test-payload")
	wantSum := sha256.Sum256(wavBytes)
	wantSHA := hex.EncodeToString(wantSum[:])

	var controlHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/recordings/arch-call-1.wav" {
			controlHits.Add(1)
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wavBytes)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()

	srv, r, _ := newPhase0TestServer(t, upstream.URL)
	memStore := ccstorage.NewMemoryStore()
	srv.RecordingStore = memStore
	archiver := NewRecordingArchiver(srv.Store, srv.FS, memStore, RecordingArchiverOptions{
		Concurrency:   2,
		QueueSize:     16,
		RetentionDays: 90,
	})
	srv.RecordingArchiver = archiver

	loopCtx, cancel := context.WithCancel(context.Background())
	archiver.Start(loopCtx)
	defer func() {
		cancel()
		archiver.Wait()
	}()

	const callID = "arch-call-1"
	w := postWebhook(r, envelope("recording.ready", callID, map[string]any{
		"tenant_id": float64(2),
		"recording": "/var/lib/freeswitch/recordings/arch-call-1.wav",
	}), "")
	if w.Code != http.StatusOK {
		t.Fatalf("recording.ready: code=%d body=%s", w.Code, w.Body.String())
	}

	// Poll DB until background archiver persists recording_storage_key.
	var archived *store.Call
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c, err := srv.Store.GetCall(context.Background(), 2, callID)
		if err == nil && c.RecordingStorageKey != "" {
			archived = c
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if archived == nil {
		t.Fatal("timed out waiting for recording archiver to persist metadata")
	}
	if !strings.HasPrefix(archived.RecordingStorageKey, "cc/recordings/2/") || !strings.HasSuffix(archived.RecordingStorageKey, "/arch-call-1.wav") {
		t.Fatalf("recording_storage_key = %q", archived.RecordingStorageKey)
	}
	if archived.RecordingSHA256 != wantSHA {
		t.Fatalf("recording_sha256 = %q, want %q", archived.RecordingSHA256, wantSHA)
	}
	if archived.RecordingSizeBytes != int64(len(wavBytes)) {
		t.Fatalf("recording_size_bytes = %d, want %d", archived.RecordingSizeBytes, len(wavBytes))
	}
	if archived.RecordingExpiresAt == nil || archived.RecordingExpiresAt.Before(time.Now().AddDate(0, 0, 89)) {
		t.Fatalf("recording_expires_at = %v, want ~90d from now", archived.RecordingExpiresAt)
	}

	// Reset control-api hit counter: playback MUST be served from S3/MemoryStore (0 hits to control-api).
	controlHits.Store(0)

	// 1. Full stream from S3/MemoryStore.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/recordings/arch-call-1.wav", nil), "2")))
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), wavBytes) {
		t.Fatalf("s3 full stream: code=%d len=%d", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("X-Recording-Storage") != "memory" || rec.Header().Get("X-Recording-SHA256") != wantSHA {
		t.Fatalf("s3 headers: storage=%q sha=%q", rec.Header().Get("X-Recording-Storage"), rec.Header().Get("X-Recording-SHA256"))
	}
	if controlHits.Load() != 0 {
		t.Fatalf("expected 0 control-api hits when served from S3, got %d", controlHits.Load())
	}

	// 2. HTTP Range (206 Partial Content) from S3/MemoryStore.
	recRange := httptest.NewRecorder()
	rangeReq := withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/recordings/arch-call-1.wav", nil), "2"))
	rangeReq.Header.Set("Range", "bytes=0-3")
	r.ServeHTTP(recRange, rangeReq)
	if recRange.Code != http.StatusPartialContent || recRange.Body.String() != "RIFF" {
		t.Fatalf("s3 range stream: code=%d body=%q", recRange.Code, recRange.Body.String())
	}

	// 3. Cross-tenant access still denied (403).
	recCross := httptest.NewRecorder()
	r.ServeHTTP(recCross, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/recordings/arch-call-1.wav", nil), "3")))
	if recCross.Code != http.StatusForbidden {
		t.Fatalf("cross-tenant s3 stream: code=%d, want 403", recCross.Code)
	}

	// 4. Graceful fallback to control-api if archived object is missing from S3.
	if err := memStore.Delete(context.Background(), archived.RecordingStorageKey); err != nil {
		t.Fatalf("delete archived object: %v", err)
	}
	recFallback := httptest.NewRecorder()
	r.ServeHTTP(recFallback, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/fs/recordings/arch-call-1.wav", nil), "2")))
	if recFallback.Code != http.StatusOK || !bytes.Equal(recFallback.Body.Bytes(), wavBytes) {
		t.Fatalf("fallback stream: code=%d body=%q", recFallback.Code, recFallback.Body.String())
	}
	if controlHits.Load() != 1 {
		t.Fatalf("expected 1 fallback hit to control-api, got %d", controlHits.Load())
	}
}

func TestWebPhoneConfigReturnsEphemeralTURNCredentials(t *testing.T) {
	srv, r, _ := newPhase0TestServer(t, "")
	srv.TurnURLs = []string{"turn:turn.example.com:3478?transport=udp", "turns:turn.example.com:5349?transport=tcp"}
	srv.TurnSecret = "super-turn-secret"
	srv.TurnTTL = 30 * time.Minute

	if _, err := srv.Store.BindAgent(context.Background(), &store.Agent{TenantID: 2, UserID: 9, Extension: "2008", DisplayName: "TurnAgent"}); err != nil {
		t.Fatalf("bind agent: %v", err)
	}

	w := httptest.NewRecorder()
	r.ServeHTTP(w, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/webphone/config", nil), "2")))
	if w.Code != http.StatusOK {
		t.Fatalf("webphone/config: code=%d body=%s", w.Code, w.Body.String())
	}

	var env struct {
		Data struct {
			Extension  string             `json:"extension"`
			ICEServers []config.ICEServer `json:"ice_servers"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, w.Body.String())
	}
	if env.Data.Extension != "2008" || len(env.Data.ICEServers) != 1 {
		t.Fatalf("unexpected webphone data: %+v", env.Data)
	}
	ice := env.Data.ICEServers[0]
	if !strings.HasSuffix(ice.Username, ":2008") {
		t.Fatalf("username = %q, want suffix :2008", ice.Username)
	}
	mac := hmac.New(sha1.New, []byte("super-turn-secret"))
	_, _ = mac.Write([]byte(ice.Username))
	wantCred := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if ice.Credential != wantCred {
		t.Fatalf("credential = %q, want %q", ice.Credential, wantCred)
	}
}
