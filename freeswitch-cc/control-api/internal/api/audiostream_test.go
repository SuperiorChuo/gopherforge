package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/bridge"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/config"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/metrics"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/webhook"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestSignVoiceStreamURLContract(t *testing.T) {
	const (
		callID = "550e8400-e29b-41d4-a716-446655440000"
		secret = "phase1-shared-secret"
	)
	fixedNow := time.Unix(1734451200, 0).UTC()

	signed, err := SignVoiceStreamURL(
		"ws://cc-service:8089/api/v1/cc/internal/voice-stream?trace=1",
		secret,
		VoiceStreamSignParams{
			CallID:     callID,
			TenantID:   42,
			Mode:       AudioStreamModeLive,
			MixType:    AudioStreamMixStereo,
			SampleRate: AudioStreamRate16k,
			Direction:  "outbound",
			Caller:     "1001",
			Callee:     "+8613800138000",
			AgentExt:   "1001",
		},
		fixedNow,
	)
	if err != nil {
		t.Fatalf("SignVoiceStreamURL failed: %v", err)
	}

	u, err := url.Parse(signed)
	if err != nil {
		t.Fatalf("parse signed url: %v", err)
	}
	q := u.Query()
	if q.Get("trace") != "1" {
		t.Errorf("existing query param lost: %q", q.Get("trace"))
	}
	if q.Get("call_id") != callID ||
		q.Get("tenant_id") != "42" ||
		q.Get("mode") != "live" ||
		q.Get("mix_type") != "stereo" ||
		q.Get("rate") != "16000" ||
		q.Get("direction") != "out" ||
		q.Get("caller") != "1001" ||
		q.Get("callee") != "+8613800138000" ||
		q.Get("agent_ext") != "1001" ||
		q.Get("ts") != "1734451200" {
		t.Fatalf("unexpected query params: %v", q)
	}

	// Verify exact byte-for-byte HMAC-SHA256 contract shared with cc-service.
	sigInput := callID + "|42|live|stereo|16000|1734451200"
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(sigInput))
	wantSig := hex.EncodeToString(mac.Sum(nil))
	if q.Get("sig") != wantSig {
		t.Fatalf("sig = %q, want %q", q.Get("sig"), wantSig)
	}

	// TenantID=0 still emits tenant_id=0 and 8k maps to rate=8000.
	signedZero, err := SignVoiceStreamURL(
		"wss://voice.example.com/api/v1/cc/internal/voice-stream",
		secret,
		VoiceStreamSignParams{
			CallID:     callID,
			TenantID:   0,
			Mode:       AudioStreamModeAMD,
			MixType:    AudioStreamMixMono,
			SampleRate: AudioStreamRate8k,
		},
		fixedNow,
	)
	if err != nil {
		t.Fatalf("SignVoiceStreamURL zero tenant failed: %v", err)
	}
	u2, _ := url.Parse(signedZero)
	q2 := u2.Query()
	if q2.Get("tenant_id") != "0" || q2.Get("rate") != "8000" || q2.Get("mode") != "amd" || q2.Get("mix_type") != "mono" {
		t.Fatalf("unexpected zero-tenant query: %v", q2)
	}
	mac2 := hmac.New(sha256.New, []byte(secret))
	_, _ = mac2.Write([]byte(callID + "|0|amd|mono|8000|1734451200"))
	if q2.Get("sig") != hex.EncodeToString(mac2.Sum(nil)) {
		t.Fatalf("zero-tenant sig mismatch: %q", q2.Get("sig"))
	}
}

func TestAudioStreamEndpointsLifecycle(t *testing.T) {
	const (
		callID = "fee34799-dc2c-4b04-94aa-4aeec9891d3c"
		secret = "test-audio-secret"
	)

	var cmdMu sync.Mutex
	var cmds []string
	eslc := fakeESL(t, func(cmd string) string {
		cmdMu.Lock()
		cmds = append(cmds, cmd)
		cmdMu.Unlock()
		return "+OK Success"
	})

	var hookMu sync.Mutex
	var hookEvents []map[string]any
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var env struct {
			Event   string         `json:"event"`
			Payload map[string]any `json:"payload"`
		}
		_ = json.NewDecoder(r.Body).Decode(&env)
		env.Payload["__event"] = env.Event
		hookMu.Lock()
		hookEvents = append(hookEvents, env.Payload)
		hookMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	hook := webhook.New(hookSrv.URL, secret)
	br := bridge.New(nil, hook)
	// Seed tracked A-leg metadata in Bridge so start request backfills it cleanly.
	br.Handle(map[string]string{
		"Event-Name":                "CHANNEL_CREATE",
		"Unique-ID":                 callID,
		"Channel-Call-UUID":         callID,
		"Call-Direction":            "inbound",
		"Caller-Caller-ID-Number":   "13800138000",
		"Caller-Destination-Number": "1001",
		"variable_cc_tenant_id":     "7",
	})
	hookMu.Lock()
	hookEvents = nil // discard call.ringing before assertions
	hookMu.Unlock()

	m := metrics.New()
	gin.SetMode(gin.TestMode)
	srv := &Server{
		Cfg: config.Config{
			APIToken:        "tok-stream",
			WebhookSecret:   secret,
			AudioStreamURL:  "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
			AudioStreamMix:  "stereo",
			AudioStreamRate: "8k",
		},
		ESL:     eslc,
		Hook:    hook,
		Bridge:  br,
		Metrics: m,
	}
	r := srv.Router()

	// Auth protection check: missing token -> 401.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/audio-stream/start", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", w.Code)
	}

	// Status before start: streaming=false.
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/calls/"+callID+"/audio-stream/status", nil)
	req.Header.Set("X-CC-Token", "tok-stream")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status before start code=%d body=%s", w.Code, w.Body.String())
	}
	var st AudioStreamStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if st.CallID != callID || st.Streaming || st.Paused || st.StartedAt != "" {
		t.Fatalf("status before start = %+v", st)
	}

	// Start stream (empty JSON body -> uses defaults + Bridge metadata).
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/audio-stream/start", nil)
	req.Header.Set("X-CC-Token", "tok-stream")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("start status=%d body=%s", w.Code, w.Body.String())
	}
	var startResp struct {
		CallID     string `json:"call_id"`
		Streaming  bool   `json:"streaming"`
		MixType    string `json:"mix_type"`
		SampleRate string `json:"sample_rate"`
		Mode       string `json:"mode"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &startResp); err != nil {
		t.Fatalf("decode start resp: %v", err)
	}
	if startResp.CallID != callID || !startResp.Streaming || startResp.MixType != "stereo" || startResp.SampleRate != "8k" || startResp.Mode != "live" {
		t.Fatalf("start resp = %+v", startResp)
	}

	// Check metrics after start.
	if got := testutil.ToFloat64(m.AudioStreamsActive); got != 1 {
		t.Errorf("active gauge = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.AudioStreamsStartedTotal.WithLabelValues("live")); got != 1 {
		t.Errorf("started_total{live} = %v, want 1", got)
	}

	// Status while active.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/calls/"+callID+"/audio-stream/status", nil)
	req.Header.Set("X-CC-Token", "tok-stream")
	r.ServeHTTP(w, req)
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode active status: %v", err)
	}
	if !st.Streaming || st.Paused || st.Mode != "live" || st.MixType != "stereo" || st.SampleRate != "8k" || st.StartedAt == "" {
		t.Fatalf("active status = %+v", st)
	}

	// Pause.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/audio-stream/pause", nil)
	req.Header.Set("X-CC-Token", "tok-stream")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"paused":true`) {
		t.Fatalf("pause code=%d body=%s", w.Code, w.Body.String())
	}
	if !srv.AudioStreams().Status(callID).Paused {
		t.Fatal("expected paused=true after pause")
	}

	// Resume.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/audio-stream/resume", nil)
	req.Header.Set("X-CC-Token", "tok-stream")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"paused":false`) {
		t.Fatalf("resume code=%d body=%s", w.Code, w.Body.String())
	}
	if srv.AudioStreams().Status(callID).Paused {
		t.Fatal("expected paused=false after resume")
	}

	// Stop.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/audio-stream/stop", nil)
	req.Header.Set("X-CC-Token", "tok-stream")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"streaming":false`) {
		t.Fatalf("stop code=%d body=%s", w.Code, w.Body.String())
	}
	if got := testutil.ToFloat64(m.AudioStreamsActive); got != 0 {
		t.Errorf("active gauge after stop = %v, want 0", got)
	}
	if srv.AudioStreams().Status(callID).Streaming {
		t.Fatal("expected streaming=false after stop")
	}

	// Verify ESL commands in exact order & verify start command has 6 tokens + valid HMAC + valid JSON metadata.
	cmdMu.Lock()
	gotCmds := append([]string(nil), cmds...)
	cmdMu.Unlock()
	if len(gotCmds) != 4 {
		t.Fatalf("cmds count = %d, want 4: %v", len(gotCmds), gotCmds)
	}
	fields := strings.Fields(gotCmds[0])
	if len(fields) != 8 || fields[0] != "api" || fields[1] != "uuid_audio_stream" || fields[2] != callID || fields[3] != "start" || fields[5] != "stereo" || fields[6] != "8k" {
		t.Fatalf("unexpected start ESL cmd tokens (%d): %q", len(fields), gotCmds[0])
	}
	wsParsed, err := url.Parse(fields[4])
	if err != nil {
		t.Fatalf("parse ESL ws url: %v", err)
	}
	q := wsParsed.Query()
	if q.Get("call_id") != callID || q.Get("tenant_id") != "7" || q.Get("direction") != "in" || q.Get("caller") != "13800138000" || q.Get("rate") != "8000" {
		t.Fatalf("signed ws url query = %v", q)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%s|%s|%s|%s|%s|%s", q.Get("call_id"), q.Get("tenant_id"), q.Get("mode"), q.Get("mix_type"), q.Get("rate"), q.Get("ts"))
	if q.Get("sig") != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("ESL ws url signature mismatch: got %q", q.Get("sig"))
	}
	var meta audioStreamMetadata
	if err := json.Unmarshal([]byte(fields[7]), &meta); err != nil {
		t.Fatalf("invalid metadata json %q: %v", fields[7], err)
	}
	if meta.CallID != callID || meta.TenantID != 7 || meta.Rate != "8000" || meta.MixType != "stereo" || meta.Mode != "live" {
		t.Fatalf("metadata = %+v", meta)
	}

	if gotCmds[1] != "api uuid_audio_stream "+callID+" pause" {
		t.Errorf("cmd[1] = %q", gotCmds[1])
	}
	if gotCmds[2] != "api uuid_audio_stream "+callID+" resume" {
		t.Errorf("cmd[2] = %q", gotCmds[2])
	}
	if gotCmds[3] != "api uuid_audio_stream "+callID+" stop" {
		t.Errorf("cmd[3] = %q", gotCmds[3])
	}

	// Verify voice.stream.started and voice.stream.stopped webhooks emitted via Bridge.
	hookMu.Lock()
	gotHooks := append([]map[string]any(nil), hookEvents...)
	hookMu.Unlock()
	if len(gotHooks) != 2 {
		t.Fatalf("webhook count = %d, want 2: %+v", len(gotHooks), gotHooks)
	}
	if gotHooks[0]["__event"] != "voice.stream.started" || gotHooks[0]["streaming"] != true || gotHooks[0]["mode"] != "live" || gotHooks[0]["call_id"] != callID {
		t.Errorf("hook[0] = %+v", gotHooks[0])
	}
	if gotHooks[1]["__event"] != "voice.stream.stopped" || gotHooks[1]["streaming"] != false || gotHooks[1]["mode"] != "live" || gotHooks[1]["call_id"] != callID {
		t.Errorf("hook[1] = %+v", gotHooks[1])
	}
}

func TestAudioStreamValidationInjectionAndErrors(t *testing.T) {
	const callID = "11111111-2222-3333-4444-555555555555"
	m := metrics.New()
	gin.SetMode(gin.TestMode)

	// Validation errors must never touch ESL.
	srv := &Server{
		Cfg: config.Config{
			AudioStreamURL: "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
			WebhookSecret:  "sec",
		},
		Metrics: m,
	}
	r := srv.Router()

	badCases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"bad uuid start", http.MethodPost, "/v1/calls/bad;hupall/audio-stream/start", `{}`},
		{"bad uuid stop", http.MethodPost, "/v1/calls/bad;hupall/audio-stream/stop", ``},
		{"bad uuid status", http.MethodGet, "/v1/calls/bad;hupall/audio-stream/status", ``},
		{"bad mix", http.MethodPost, "/v1/calls/" + callID + "/audio-stream/start", `{"mix_type":"stereo; hupall"}`},
		{"bad rate", http.MethodPost, "/v1/calls/" + callID + "/audio-stream/start", `{"sample_rate":"44100"}`},
		{"bad mode", http.MethodPost, "/v1/calls/" + callID + "/audio-stream/start", `{"mode":"inject"}`},
		{"bad scheme", http.MethodPost, "/v1/calls/" + callID + "/audio-stream/start", `{"ws_url":"http://cc-service/stream"}`},
		{"ws url space injection", http.MethodPost, "/v1/calls/" + callID + "/audio-stream/start", `{"ws_url":"ws://cc-service/stream hupall"}`},
		{"ws url semicolon", http.MethodPost, "/v1/calls/" + callID + "/audio-stream/start", `{"ws_url":"ws://cc-service/stream;hupall"}`},
		{"ws url crlf", http.MethodPost, "/v1/calls/" + callID + "/audio-stream/start", `{"ws_url":"ws://cc-service/stream\r\nhupall"}`},
		{"bad caller injection", http.MethodPost, "/v1/calls/" + callID + "/audio-stream/start", `{"caller":"1001 hupall"}`},
		{"bad direction", http.MethodPost, "/v1/calls/" + callID + "/audio-stream/start", `{"direction":"sideways"}`},
		{"malformed json", http.MethodPost, "/v1/calls/" + callID + "/audio-stream/start", `{bad`},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", w.Code, w.Body.String())
			}
		})
	}

	// Production fail-closed when CC_WEBHOOK_SECRET is empty -> 503.
	prodSrv := &Server{
		Cfg: config.Config{
			AppEnv:         "production",
			APIToken:       "prod-tok",
			WebhookSecret:  "",
			AudioStreamURL: "wss://cc.example.com/api/v1/cc/internal/voice-stream",
		},
		Metrics: m,
	}
	prodR := prodSrv.Router()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/audio-stream/start", nil)
	req.Header.Set("X-CC-Token", "prod-tok")
	prodR.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("prod empty secret status = %d, want 503; body=%s", w.Code, w.Body.String())
	}
	if got := testutil.ToFloat64(m.AudioStreamErrorsTotal.WithLabelValues("start")); got != 1 {
		t.Errorf("errors{start} = %v, want 1", got)
	}

	// ESL -ERR responses return 502 and increment op-labeled error counters.
	errESL := fakeESL(t, func(cmd string) string { return "-ERR Cannot locate session" })
	errMetrics := metrics.New()
	errSrv := &Server{
		Cfg: config.Config{
			WebhookSecret:  "sec",
			AudioStreamURL: "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
		},
		ESL:     errESL,
		Metrics: errMetrics,
	}
	errR := errSrv.Router()
	for _, op := range []string{"start", "stop", "pause", "resume"} {
		w := httptest.NewRecorder()
		errR.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/audio-stream/"+op, nil))
		if w.Code != http.StatusBadGateway {
			t.Fatalf("op=%s status=%d, want 502; body=%s", op, w.Code, w.Body.String())
		}
		if got := testutil.ToFloat64(errMetrics.AudioStreamErrorsTotal.WithLabelValues(op)); got != 1 {
			t.Errorf("errors{%s} = %v, want 1", op, got)
		}
	}
}

func TestRecordingPauseResumeSyncsActiveAudioStream(t *testing.T) {
	const callID = "22222222-3333-4444-5555-666666666666"
	var mu sync.Mutex
	var cmds []string
	eslc := fakeESL(t, func(cmd string) string {
		mu.Lock()
		cmds = append(cmds, cmd)
		mu.Unlock()
		return "+OK"
	})

	gin.SetMode(gin.TestMode)
	srv := &Server{
		Cfg: config.Config{
			WebhookSecret:  "sec",
			AudioStreamURL: "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
		},
		ESL: eslc,
	}
	r := srv.Router()

	// 1. Start audio stream on callID.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/audio-stream/start", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("start stream code=%d body=%s", w.Code, w.Body.String())
	}

	// 2. Pause recording for PCI/PII privacy -> must ALSO pause audio stream!
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/recording/pause", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("recording pause code=%d body=%s", w.Code, w.Body.String())
	}
	if !srv.AudioStreams().Status(callID).Paused {
		t.Fatal("expected audio stream paused when recording paused")
	}

	// 3. Resume recording -> must ALSO resume audio stream!
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/recording/resume", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("recording resume code=%d body=%s", w.Code, w.Body.String())
	}
	if srv.AudioStreams().Status(callID).Paused {
		t.Fatal("expected audio stream resumed when recording resumed")
	}

	// 4. Manually pause audio stream first -> recording pause/resume must leave it paused!
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/audio-stream/pause", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("manual stream pause code=%d", w.Code)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/recording/pause", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("recording pause2 code=%d", w.Code)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/calls/"+callID+"/recording/resume", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("recording resume2 code=%d", w.Code)
	}
	if !srv.AudioStreams().Status(callID).Paused {
		t.Fatal("manually paused audio stream should remain paused after recording resume")
	}

	mu.Lock()
	gotCmds := append([]string(nil), cmds...)
	mu.Unlock()
	recPath := "/var/lib/freeswitch/recordings/" + callID + ".wav"
	// Expected sequence: start, mask, stream pause, unmask, stream resume, manual stream pause, mask, unmask.
	if len(gotCmds) != 8 {
		t.Fatalf("cmds (%d) = %v", len(gotCmds), gotCmds)
	}
	if gotCmds[1] != "api uuid_record "+callID+" mask "+recPath ||
		gotCmds[2] != "api uuid_audio_stream "+callID+" pause" ||
		gotCmds[3] != "api uuid_record "+callID+" unmask "+recPath ||
		gotCmds[4] != "api uuid_audio_stream "+callID+" resume" ||
		gotCmds[5] != "api uuid_audio_stream "+callID+" pause" ||
		gotCmds[6] != "api uuid_record "+callID+" mask "+recPath ||
		gotCmds[7] != "api uuid_record "+callID+" unmask "+recPath {
		t.Fatalf("unexpected ESL sequence: %v", gotCmds)
	}
}

func TestHandleAudioStreamEventAutoStartAndHangupCleanup(t *testing.T) {
	const (
		aLeg = "33333333-4444-5555-6666-777777777777"
		bLeg = "88888888-9999-aaaa-bbbb-cccccccccccc"
	)
	var mu sync.Mutex
	var cmds []string
	m := metrics.New()
	srv := &Server{
		Cfg: config.Config{
			WebhookSecret:        "sec",
			AudioStreamURL:       "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
			AudioStreamAutoStart: true,
			AudioStreamMix:       "stereo",
			AudioStreamRate:      "16k",
		},
		Metrics: m,
		audioStreamExec: func(cmd string) (string, error) {
			mu.Lock()
			cmds = append(cmds, cmd)
			mu.Unlock()
			return "+OK", nil
		},
	}

	// A-leg CHANNEL_ANSWER auto-starts live stream.
	srv.HandleAudioStreamEvent(map[string]string{
		"Event-Name":                "CHANNEL_ANSWER",
		"Unique-ID":                 aLeg,
		"Channel-Call-UUID":         aLeg,
		"Call-Direction":            "inbound",
		"Caller-Caller-ID-Number":   "13900001111",
		"Caller-Destination-Number": "1002",
		"variable_cc_tenant_id":     "5",
	})
	if st := srv.AudioStreams().Status(aLeg); !st.Streaming || st.Mode != "live" || st.MixType != "stereo" || st.SampleRate != "16k" {
		t.Fatalf("aLeg status = %+v", st)
	}

	// B-leg CHANNEL_ANSWER must NOT duplicate stream.
	srv.HandleAudioStreamEvent(map[string]string{
		"Event-Name":        "CHANNEL_ANSWER",
		"Unique-ID":         bLeg,
		"Channel-Call-UUID": aLeg,
	})
	if srv.AudioStreams().HasActive(bLeg) {
		t.Fatal("B-leg must not start duplicate stream")
	}

	// Duplicate A-leg CHANNEL_ANSWER must be idempotent.
	srv.HandleAudioStreamEvent(map[string]string{
		"Event-Name":        "CHANNEL_ANSWER",
		"Unique-ID":         aLeg,
		"Channel-Call-UUID": aLeg,
	})
	if got := testutil.ToFloat64(m.AudioStreamsActive); got != 1 {
		t.Fatalf("active = %v, want 1", got)
	}

	// CHANNEL_HANGUP_COMPLETE stops & cleans up cleanly.
	srv.HandleAudioStreamEvent(map[string]string{
		"Event-Name":        "CHANNEL_HANGUP_COMPLETE",
		"Unique-ID":         aLeg,
		"Channel-Call-UUID": aLeg,
	})
	if srv.AudioStreams().HasActive(aLeg) {
		t.Fatal("expected aLeg cleaned up on hangup")
	}
	if got := testutil.ToFloat64(m.AudioStreamsActive); got != 0 {
		t.Fatalf("active after hangup = %v, want 0", got)
	}

	// Second hangup is a no-op (does not re-issue stop).
	srv.HandleAudioStreamEvent(map[string]string{
		"Event-Name":        "CHANNEL_HANGUP_COMPLETE",
		"Unique-ID":         aLeg,
		"Channel-Call-UUID": aLeg,
	})

	mu.Lock()
	gotCmds := append([]string(nil), cmds...)
	mu.Unlock()
	if len(gotCmds) != 2 {
		t.Fatalf("cmds (%d) = %v, want exactly start + stop", len(gotCmds), gotCmds)
	}
	if !strings.HasPrefix(gotCmds[0], "uuid_audio_stream "+aLeg+" start ") || gotCmds[1] != "uuid_audio_stream "+aLeg+" stop" {
		t.Fatalf("unexpected cmds: %v", gotCmds)
	}
}

func TestAudioStreamManagerConcurrencyAndReconcile(t *testing.T) {
	m := metrics.New()
	mgr := NewAudioStreamManager(
		config.Config{
			WebhookSecret:   "sec",
			AudioStreamURL:  "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
			AudioStreamMix:  "stereo",
			AudioStreamRate: "8k",
		},
		func(cmd string) (string, error) { return "+OK", nil },
		nil,
		nil,
		m,
	)

	const workers = 12
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			id := fmt.Sprintf("aaaaaaaa-bbbb-cccc-dddd-%012d", idx)
			if _, err := mgr.Start(id, AudioStreamStartRequest{}); err != nil {
				t.Errorf("start %s: %v", id, err)
				return
			}
			_ = mgr.Status(id)
			_ = mgr.Pause(id)
			_ = mgr.Resume(id)
			if idx%2 == 0 {
				_ = mgr.Stop(id)
			}
		}(i)
	}
	wg.Wait()

	if got := testutil.ToFloat64(m.AudioStreamsActive); got != workers/2 {
		t.Fatalf("active after half stopped = %v, want %d", got, workers/2)
	}

	// Reconcile drops orphaned streams not present in FreeSWITCH active channels.
	keepID := fmt.Sprintf("aaaaaaaa-bbbb-cccc-dddd-%012d", 1)
	dropped := mgr.Reconcile(map[string]bool{keepID: true})
	if dropped != (workers/2)-1 {
		t.Fatalf("reconcile dropped = %d, want %d", dropped, (workers/2)-1)
	}
	if got := testutil.ToFloat64(m.AudioStreamsActive); got != 1 {
		t.Fatalf("active after reconcile = %v, want 1", got)
	}
	if !mgr.HasActive(keepID) {
		t.Fatalf("expected %s to remain active", keepID)
	}
}

func TestConfigAudioStreamEnvVars(t *testing.T) {
	t.Setenv("CC_AUDIO_STREAM_URL", "")
	t.Setenv("CC_AUDIO_STREAM_AUTO_START", "")
	t.Setenv("CC_AUDIO_STREAM_MIX", "")
	t.Setenv("CC_AUDIO_STREAM_RATE", "")
	t.Setenv("CC_STREAMING_AMD_ENABLED", "")

	def := config.Load()
	if def.AudioStreamURL != "" || def.AudioStreamAutoStart || def.AudioStreamMix != "stereo" || def.AudioStreamRate != "8k" || def.StreamingAMDEnabled {
		t.Fatalf("defaults = %+v", def)
	}

	t.Setenv("CC_AUDIO_STREAM_URL", "ws://cc-service:8089/api/v1/cc/internal/voice-stream")
	t.Setenv("CC_AUDIO_STREAM_AUTO_START", "true")
	t.Setenv("CC_AUDIO_STREAM_MIX", "mixed")
	t.Setenv("CC_AUDIO_STREAM_RATE", "16k")
	t.Setenv("CC_STREAMING_AMD_ENABLED", "true")

	cfg := config.Load()
	if cfg.AudioStreamURL != "ws://cc-service:8089/api/v1/cc/internal/voice-stream" ||
		!cfg.AudioStreamAutoStart ||
		cfg.AudioStreamMix != "mixed" ||
		cfg.AudioStreamRate != "16k" ||
		!cfg.StreamingAMDEnabled {
		t.Fatalf("overrides = %+v", cfg)
	}

	// Invalid mix/rate fall back to safe defaults.
	t.Setenv("CC_AUDIO_STREAM_MIX", "invalid;hupall")
	t.Setenv("CC_AUDIO_STREAM_RATE", "44100")
	safe := config.Load()
	if safe.AudioStreamMix != "stereo" || safe.AudioStreamRate != "8k" {
		t.Fatalf("fallback = mix:%q rate:%q", safe.AudioStreamMix, safe.AudioStreamRate)
	}
}
