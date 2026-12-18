package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/go-admin-kit/services/cc/internal/voicegw"
	"github.com/gorilla/websocket"
	"gorm.io/gorm"
)

func newVoiceStreamTestServer(t *testing.T, webhookSecret, fsBase, asrURL, aiBase, aiToken string, maxStreams int) (*Server, *gin.Engine, *hub.Hub) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, dbErr := db.DB(); dbErr == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	if err := db.AutoMigrate(
		&store.Call{}, &store.WebhookLog{}, &store.Agent{}, &store.Contact{},
		&store.CCQcKeyword{}, &store.CCLiveTranscriptSegment{}, &store.CCLiveAlert{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st := store.NewWithDB(db)
	h := hub.New()
	fs := fsclient.New(fsBase, "test-fs-token")
	speech := config.NewSpeechReader(nil, config.SpeechSettings{
		ASRURL:   asrURL,
		ASRKey:   "test-asr-key",
		ASRModel: "whisper-1",
	})
	kb := voicegw.NewKBClient(aiBase, aiToken, nil)
	gw := voicegw.NewGateway(voicegw.GatewayConfig{
		Store:      st,
		Hub:        h,
		ASR:        voicegw.NewChunkedHTTPASR(speech.Settings, nil),
		KB:         kb,
		FS:         fs,
		MaxStreams: maxStreams,
	})
	srv := &Server{
		Store:         st,
		FS:            fs,
		Secret:        "test-jwt-secret",
		WebhookSecret: webhookSecret,
		Hub:           h,
		Speech:        speech,
		VoiceGW:       gw,
	}
	r := gin.New()
	srv.RegisterRoutes(r)
	return srv, r, h
}

func testSinePCM16(sampleRate, durationMS int, amp int16) []byte {
	n := sampleRate * durationMS / 1000
	out := make([]byte, n*2)
	for i := 0; i < n; i++ {
		val := int16(float64(amp) * math.Sin(2*math.Pi*440*float64(i)/float64(sampleRate)))
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(val))
	}
	return out
}

func testStereoPCM16(left, right []byte) []byte {
	n := len(left) / 2
	if len(right)/2 < n {
		n = len(right) / 2
	}
	out := make([]byte, n*4)
	for i := 0; i < n; i++ {
		out[i*4] = left[i*2]
		out[i*4+1] = left[i*2+1]
		out[i*4+2] = right[i*2]
		out[i*4+3] = right[i*2+1]
	}
	return out
}

func buildSignedVoiceStreamURL(baseURL, secret, callID, tenantID, mode, mixType, rate string, ts int64) string {
	tsStr := strconv.FormatInt(ts, 10)
	sig := SignVoiceStreamQuery(secret, callID, tenantID, mode, mixType, rate, tsStr)
	q := url.Values{}
	q.Set("call_id", callID)
	q.Set("tenant_id", tenantID)
	q.Set("mode", mode)
	q.Set("mix_type", mixType)
	q.Set("rate", rate)
	q.Set("ts", tsStr)
	q.Set("sig", sig)
	return "ws" + strings.TrimPrefix(baseURL, "http") + "/api/v1/cc/internal/voice-stream?" + q.Encode()
}

func TestInternalVoiceStreamHMACAuthAndFailClosed(t *testing.T) {
	const callID = "11111111-2222-3333-4444-555555555555"

	// 1. Production mode with empty WebhookSecret must fail closed (503).
	srvProd, rProd, _ := newVoiceStreamTestServer(t, "", "", "", "", "", 8)
	srvProd.ProductionMode = true
	w := httptest.NewRecorder()
	rProd.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/cc/internal/voice-stream?call_id="+callID, nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("prod empty secret code = %d, want 503", w.Code)
	}

	// 2. Secret configured: reject missing sig, bad sig, expired ts, invalid call_id.
	_, r, _ := newVoiceStreamTestServer(t, "hmac-secret-1", "", "", "", "", 8)
	now := time.Now().Unix()

	for _, tc := range []struct {
		name string
		path string
		want int
	}{
		{"invalid call_id", "/api/v1/cc/internal/voice-stream?call_id=bad!", http.StatusBadRequest},
		{"missing sig", fmt.Sprintf("/api/v1/cc/internal/voice-stream?call_id=%s&tenant_id=2&mode=live&mix_type=stereo&rate=8000&ts=%d", callID, now), http.StatusUnauthorized},
		{"wrong sig", fmt.Sprintf("/api/v1/cc/internal/voice-stream?call_id=%s&tenant_id=2&mode=live&mix_type=stereo&rate=8000&ts=%d&sig=deadbeef", callID, now), http.StatusUnauthorized},
		{"expired ts", func() string {
			old := strconv.FormatInt(now-600, 10)
			sig := SignVoiceStreamQuery("hmac-secret-1", callID, "2", "live", "stereo", "8000", old)
			return fmt.Sprintf("/api/v1/cc/internal/voice-stream?call_id=%s&tenant_id=2&mode=live&mix_type=stereo&rate=8000&ts=%s&sig=%s", callID, old, sig)
		}(), http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != tc.want {
				t.Fatalf("%s: code = %d, want %d body=%s", tc.name, rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestEndToEndVoiceStreamLiveTranscriptKBAssistComplianceAndTenantIsolation(t *testing.T) {
	const (
		secret = "e2e-webhook-secret"
		callID = "aaaaaaaa-1111-2222-3333-bbbbbbbbbbbb"
	)

	// Mock ASR inspects uploaded WAV RMS amplitude to differentiate customer (loud) vs agent (medium) track!
	mockASR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer f.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(f)
		wav := buf.Bytes()
		if len(wav) <= 44 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rms := voicegw.FrameRMS(wav[44:])
		w.Header().Set("Content-Type", "application/json")
		if rms > 0.25 {
			// Left track (customer, amp 18000)
			_, _ = w.Write([]byte(`{"text":"请问退款流程怎么办理，我要投诉你们"}`))
		} else {
			// Right track (agent, amp 5000)
			_, _ = w.Write([]byte(`{"text":"您好可以私下转账给我处理"}`))
		}
	}))
	defer mockASR.Close()

	var kbCalls atomic.Int32
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/ai/internal/kb/search" || r.Header.Get("X-Internal-Token") != "ai-tok" || r.Header.Get("X-Auth-Tenant-ID") != "2" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		kbCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"message":"success","data":{"list":[{"document_id":42,"title":"退款处理SOP","content":"请引导客户在订单详情页发起退款，1-3个工作日到账。","score":0.93}]}}`))
	}))
	defer mockAI.Close()

	srv, r, h := newVoiceStreamTestServer(t, secret, "", mockASR.URL, mockAI.URL, "ai-tok", 8)
	ctx := context.Background()

	// Seed tenant 2 call & custom forbidden keyword ("私下转账").
	if err := srv.Store.DB().Create(&store.Call{
		TenantID: 2, CallID: callID, Status: "answered", Direction: "inbound",
		Caller: "13800001111", Callee: "2001", AgentExt: "2001",
	}).Error; err != nil {
		t.Fatalf("seed call: %v", err)
	}
	if err := srv.Store.CreateKeyword(ctx, &store.CCQcKeyword{
		TenantID: 2, Word: "私下转账", Type: "forbidden", Remark: "禁止私收",
	}); err != nil {
		t.Fatalf("seed keyword: %v", err)
	}

	chT1, unregT1 := h.Register(11, 1)
	defer unregT1()
	chT2, unregT2 := h.Register(22, 2)
	defer unregT2()

	var (
		evMu sync.Mutex
		evs  []hub.Event
		stop = make(chan struct{})
	)
	go func() {
		for {
			select {
			case b, ok := <-chT2:
				if !ok {
					return
				}
				var ev hub.Event
				if err := json.Unmarshal(b, &ev); err == nil {
					evMu.Lock()
					evs = append(evs, ev)
					evMu.Unlock()
				}
			case <-stop:
				return
			}
		}
	}()

	ts := httptest.NewServer(r)
	defer ts.Close()

	wsURL := buildSignedVoiceStreamURL(ts.URL, secret, callID, "2", "live", "stereo", "8000", time.Now().Unix())
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial failed: %v (resp=%v)", err, resp)
	}

	// Send initial metadata JSON text frame like mod_audio_stream.
	if err := conn.WriteJSON(map[string]any{"call_id": callID, "direction": "inbound", "caller": "13800001111"}); err != nil {
		t.Fatalf("write metadata: %v", err)
	}

	// Stream stereo PCM16LE: Left=customer (loud 18000, 500ms + silence), Right=agent (medium 5000, 500ms + silence).
	leftSpeech := append(testSinePCM16(8000, 500, 18000), make([]byte, 8000*460/1000*2)...)
	rightSpeech := append(testSinePCM16(8000, 500, 5000), make([]byte, 8000*460/1000*2)...)
	stereo := testStereoPCM16(leftSpeech, rightSpeech)

	// Send in 20ms stereo frames (640 bytes each).
	const frameSize = 640
	for off := 0; off < len(stereo); off += frameSize {
		end := off + frameSize
		if end > len(stereo) {
			end = len(stereo)
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, stereo[off:end]); err != nil {
			t.Fatalf("write binary frame: %v", err)
		}
	}

	// Close WS cleanly; ServeConn drains final chunks, KB assist, and alerts before exiting.
	_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"))
	_ = conn.Close()

	// Wait until all expected WS events arrive (transcript x2, assist x1, alert x2, started, stopped).
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		evMu.Lock()
		var hasCust, hasAgent, hasAssist, hasCompAlert, hasSentAlert, hasStopped bool
		for _, e := range evs {
			switch e.Type {
			case "call.transcript":
				if e.Speaker == "customer" && e.IsFinal != nil && *e.IsFinal {
					hasCust = true
				}
				if e.Speaker == "agent" && e.IsFinal != nil && *e.IsFinal {
					hasAgent = true
				}
			case "call.assist":
				if len(e.Suggestions) == 1 && e.Suggestions[0].DocumentID == 42 {
					hasAssist = true
				}
			case "call.alert":
				if e.Kind == "compliance" && strings.Contains(e.RuleName, "私下转账") {
					hasCompAlert = true
				}
				if e.Kind == "sentiment" {
					hasSentAlert = true
				}
			case "voice.stream.stopped":
				hasStopped = true
			}
		}
		evMu.Unlock()
		if hasCust && hasAgent && hasAssist && hasCompAlert && hasSentAlert && hasStopped {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	close(stop)

	// Tenant 1 must receive ZERO leaked events.
	assertNoEvent(t, chT1, 100*time.Millisecond)

	// Verify DB counters incremented on cc_calls.
	updatedCall, err := srv.Store.GetCall(ctx, 2, callID)
	if err != nil {
		t.Fatalf("GetCall: %v", err)
	}
	if updatedCall.AIAssistCount < 1 || updatedCall.LiveAlertCount < 2 {
		t.Fatalf("call counters: ai_assist=%d live_alert=%d, want >=1 and >=2", updatedCall.AIAssistCount, updatedCall.LiveAlertCount)
	}
	if kbCalls.Load() != 1 {
		t.Fatalf("kbCalls = %d, want 1", kbCalls.Load())
	}

	// Verify GET /api/v1/cc/calls/:uuid/live-transcript (tenant 2 OK, tenant 3 rejected with 404).
	recT3 := httptest.NewRecorder()
	r.ServeHTTP(recT3, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/calls/"+callID+"/live-transcript", nil), "3")))
	if recT3.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant live-transcript code = %d, want 404", recT3.Code)
	}

	recT2 := httptest.NewRecorder()
	r.ServeHTTP(recT2, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/calls/"+callID+"/live-transcript", nil), "2")))
	if recT2.Code != http.StatusOK {
		t.Fatalf("tenant 2 live-transcript code = %d body=%s", recT2.Code, recT2.Body.String())
	}
	var ltResp struct {
		Data struct {
			CallID    string                          `json:"call_id"`
			Streaming bool                            `json:"streaming"`
			Segments  []store.CCLiveTranscriptSegment `json:"segments"`
			Alerts    []store.CCLiveAlert             `json:"alerts"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recT2.Body.Bytes(), &ltResp); err != nil {
		t.Fatalf("unmarshal live-transcript: %v", err)
	}
	if len(ltResp.Data.Segments) != 2 || len(ltResp.Data.Alerts) < 2 {
		t.Fatalf("live-transcript segments=%d alerts=%d", len(ltResp.Data.Segments), len(ltResp.Data.Alerts))
	}

	// Verify GET /api/v1/cc/live-alerts & POST /api/v1/cc/live-alerts/:id/ack + tenant isolation.
	recListT3 := httptest.NewRecorder()
	r.ServeHTTP(recListT3, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodGet, "/api/v1/cc/live-alerts?acknowledged=false", nil), "3")))
	if recListT3.Code != http.StatusOK || !strings.Contains(recListT3.Body.String(), `"total":0`) {
		t.Fatalf("tenant 3 live-alerts = %d %s", recListT3.Code, recListT3.Body.String())
	}

	alertID := ltResp.Data.Alerts[0].ID
	// Cross-tenant ack must fail with 404.
	recAckT3 := httptest.NewRecorder()
	r.ServeHTTP(recAckT3, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/cc/live-alerts/%d/ack", alertID), nil), "3")))
	if recAckT3.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant ack code = %d, want 404", recAckT3.Code)
	}

	// Tenant 2 ack succeeds and broadcasts call.alert.acked.
	chAck, unregAck := h.Register(99, 2)
	defer unregAck()
	recAckT2 := httptest.NewRecorder()
	r.ServeHTTP(recAckT2, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/cc/live-alerts/%d/ack", alertID), nil), "2")))
	if recAckT2.Code != http.StatusOK || !strings.Contains(recAckT2.Body.String(), `"acknowledged":true`) {
		t.Fatalf("tenant 2 ack = %d %s", recAckT2.Code, recAckT2.Body.String())
	}
	evAck := waitEvent(t, chAck)
	if evAck.Type != "call.alert.acked" || evAck.ID != alertID || evAck.Acknowledged == nil || !*evAck.Acknowledged {
		t.Fatalf("unexpected ack WS event: %+v", evAck)
	}
}

func TestEndToEndStreamingAMDVoicemailHangup(t *testing.T) {
	const (
		secret = "amd-webhook-secret"
		callID = "cccccccc-1111-2222-3333-dddddddddddd"
	)

	var hangupCalls atomic.Int32
	mockFS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/calls/hangup" && r.Header.Get("X-CC-Token") == "test-fs-token" {
			hangupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockFS.Close()

	mockASR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"您好，已转入语音信箱，请在嘟声后留言"}`))
	}))
	defer mockASR.Close()

	srv, r, h := newVoiceStreamTestServer(t, secret, mockFS.URL, mockASR.URL, "", "", 8)
	if err := srv.Store.DB().Create(&store.Call{
		TenantID: 2, CallID: callID, Status: "ringing", Direction: "outbound",
		Caller: "2001", Callee: "13900009999", AgentExt: "2001",
	}).Error; err != nil {
		t.Fatalf("seed call: %v", err)
	}

	chT2, unreg := h.Register(22, 2)
	defer unreg()

	ts := httptest.NewServer(r)
	defer ts.Close()

	wsURL := buildSignedVoiceStreamURL(ts.URL, secret, callID, "2", "amd", "mono", "8000", time.Now().Unix())
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}

	// Send 400ms speech + 280ms silence (fits inside AMD sub-second VAD window).
	mono := append(testSinePCM16(8000, 400, 12000), make([]byte, 8000*280/1000*2)...)
	if err := conn.WriteMessage(websocket.BinaryMessage, mono); err != nil {
		t.Fatalf("write mono: %v", err)
	}
	// Send a second chunk to verify hangup triggers at most ONCE per call.
	if err := conn.WriteMessage(websocket.BinaryMessage, mono); err != nil {
		t.Fatalf("write mono 2: %v", err)
	}
	_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"))
	_ = conn.Close()

	var gotAMD *hub.Event
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) && gotAMD == nil {
		select {
		case b := <-chT2:
			var ev hub.Event
			if err := json.Unmarshal(b, &ev); err == nil && ev.Type == "call.amd" {
				gotAMD = &ev
			}
		case <-time.After(100 * time.Millisecond):
		}
	}
	if gotAMD == nil {
		t.Fatal("timed out waiting for call.amd WS event")
	}
	if gotAMD.AMDResult != "machine" || gotAMD.HangupTriggered == nil || !*gotAMD.HangupTriggered || gotAMD.AMDLatencyMS == nil || *gotAMD.AMDLatencyMS <= 0 {
		t.Fatalf("unexpected call.amd event: %+v", gotAMD)
	}
	if hangupCalls.Load() != 1 {
		t.Fatalf("hangupCalls = %d, want exactly 1", hangupCalls.Load())
	}

	persisted, err := srv.Store.GetCall(context.Background(), 2, callID)
	if err != nil {
		t.Fatalf("GetCall: %v", err)
	}
	if persisted.AMDResult != "machine" || persisted.AMDLatencyMS <= 0 {
		t.Fatalf("persisted AMD fields = (%q, %d)", persisted.AMDResult, persisted.AMDLatencyMS)
	}
}

func TestVoiceStreamStartStopProxyAndWebhookForwarding(t *testing.T) {
	const callID = "eeeeeeee-1111-2222-3333-ffffffffffff"
	var upstreamHits atomic.Int32
	var seenStartBody map[string]any
	mockFS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CC-Token") != "test-fs-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/calls/" + callID + "/audio-stream/start":
			_ = json.NewDecoder(r.Body).Decode(&seenStartBody)
			_, _ = w.Write([]byte(`{"call_id":"` + callID + `","streaming":true}`))
		case "/v1/calls/" + callID + "/audio-stream/stop":
			_, _ = w.Write([]byte(`{"call_id":"` + callID + `","streaming":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockFS.Close()

	srv, r, h := newVoiceStreamTestServer(t, "", mockFS.URL, "", "", "", 4)
	if err := srv.Store.DB().Create(&store.Call{
		TenantID: 2, CallID: callID, Status: "answered", Direction: "inbound", Caller: "13800001234", AgentExt: "2001",
	}).Error; err != nil {
		t.Fatalf("seed call: %v", err)
	}

	// Cross-tenant start -> 403, upstream NOT called.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/calls/"+callID+"/voice-stream/start", nil), "3")))
	if w.Code != http.StatusForbidden || upstreamHits.Load() != 0 {
		t.Fatalf("cross-tenant start = %d hits=%d", w.Code, upstreamHits.Load())
	}

	// Tenant 2 start with optional JSON (normalizing 8000 -> 8k for control-api).
	w = httptest.NewRecorder()
	req := withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/calls/"+callID+"/voice-stream/start", strings.NewReader(`{"mix_type":"stereo","sample_rate":"8000"}`)), "2"))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"streaming":true`) {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	if seenStartBody["mix_type"] != "stereo" || seenStartBody["sample_rate"] != "8k" {
		t.Fatalf("upstream start body = %+v", seenStartBody)
	}

	// Tenant 2 stop.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, withCCPerms(asTenantAgent(httptest.NewRequest(http.MethodPost, "/api/v1/cc/calls/"+callID+"/voice-stream/stop", nil), "2")))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"streaming":false`) {
		t.Fatalf("stop = %d %s", w.Code, w.Body.String())
	}

	// Webhook forwarding for voice.stream.started & voice.stream.stopped -> tenant 2 only.
	chT1, unregT1 := h.Register(1, 1)
	defer unregT1()
	chT2, unregT2 := h.Register(2, 2)
	defer unregT2()

	for _, tc := range []struct {
		ev        string
		streaming bool
	}{
		{"voice.stream.started", true},
		{"voice.stream.stopped", false},
	} {
		w = postWebhook(r, envelope(tc.ev, callID, map[string]any{"mode": "live", "streaming": tc.streaming}), "")
		if w.Code != http.StatusOK {
			t.Fatalf("webhook %s = %d %s", tc.ev, w.Code, w.Body.String())
		}
		ev := waitEvent(t, chT2)
		if ev.Type != tc.ev || ev.CallID != callID || ev.Mode != "live" || ev.Streaming == nil || *ev.Streaming != tc.streaming {
			t.Fatalf("forwarded %s = %+v", tc.ev, ev)
		}
	}
	assertNoEvent(t, chT1, 100*time.Millisecond)
}

func TestInternalVoiceStreamMaxCapacityAndMetrics(t *testing.T) {
	const (
		secret  = "cap-secret"
		callID1 = "11111111-aaaa-bbbb-cccc-111111111111"
		callID2 = "22222222-aaaa-bbbb-cccc-222222222222"
	)
	srv, r, _ := newVoiceStreamTestServer(t, secret, "", "", "", "", 1)
	ts := httptest.NewServer(r)
	defer ts.Close()

	// Occupy the single allowed stream slot.
	ws1, _, err := websocket.DefaultDialer.Dial(
		buildSignedVoiceStreamURL(ts.URL, secret, callID1, "2", "live", "mono", "8000", time.Now().Unix()), nil,
	)
	if err != nil {
		t.Fatalf("dial ws1: %v", err)
	}
	defer ws1.Close()

	// Wait until gateway tracks active session.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !srv.VoiceGW.IsStreaming(2, callID1) {
		time.Sleep(10 * time.Millisecond)
	}
	if !srv.VoiceGW.IsStreaming(2, callID1) || srv.VoiceGW.IsStreaming(3, callID1) {
		t.Fatalf("IsStreaming tenant check failed: t2=%v t3=%v", srv.VoiceGW.IsStreaming(2, callID1), srv.VoiceGW.IsStreaming(3, callID1))
	}

	// Second concurrent stream must be rejected with 503 before WS upgrade.
	_, resp2, err := websocket.DefaultDialer.Dial(
		buildSignedVoiceStreamURL(ts.URL, secret, callID2, "2", "live", "mono", "8000", time.Now().Unix()), nil,
	)
	if err == nil || resp2 == nil || resp2.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 capacity rejection, got err=%v resp=%v", err, resp2)
	}

	// Verify Prometheus collector output.
	var sb strings.Builder
	srv.VoiceGW.WriteMetrics(&sb)
	out := sb.String()
	for _, want := range []string{"cc_voice_streams_active 1", "cc_voice_streams_total 1", "cc_voice_stream_errors_total 1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("metrics missing %q:\n%s", want, out)
		}
	}

	// Close first stream and ensure slot + active tracking clean up cleanly.
	_ = ws1.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"))
	_ = ws1.Close()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && srv.VoiceGW.ActiveCount() != 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if srv.VoiceGW.ActiveCount() != 0 {
		t.Fatalf("ActiveCount after close = %d, want 0", srv.VoiceGW.ActiveCount())
	}
}
