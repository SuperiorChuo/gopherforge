package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/config"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/metrics"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

const earlyTestUUID = "11111111-2222-3333-4444-555555555555"

func earlyTestWAV() []byte {
	b := make([]byte, 80)
	copy(b, "RIFF")
	copy(b[8:], "WAVEfmt ")
	return b
}

func earlyEvent(name string, marked bool) map[string]string {
	ev := map[string]string{
		"Event-Name": name, "Unique-ID": earlyTestUUID,
		"Channel-Call-UUID":    "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		"variable_cc_voice_id": "7", "variable_cc_tenant_id": "9",
	}
	if marked {
		ev["variable_cc_early_media"] = "1"
	}
	return ev
}

func TestHandleEarlyMediaMarkedBlocksAndSigns(t *testing.T) {
	const secret = "secret"
	wav := earlyTestWAV()
	classifier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write(raw)
		want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if r.Header.Get("X-CC-Signature") != want || !bytes.Equal(raw, wav) {
			t.Fatalf("bad signed sample")
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"blocked":true,"class":"empty"}}`))
	}))
	defer classifier.Close()

	dir := t.TempDir()
	killed := make(chan string, 1)
	var commands []string
	s := &Server{Cfg: config.Config{
		EarlyMediaURL: classifier.URL, EarlyMediaDir: dir, EarlyMediaSeconds: 4,
		WebhookSecret: secret,
	}, earlySampleDuration: 10 * time.Millisecond}
	s.earlyCommand = func(cmd string) error {
		commands = append(commands, cmd)
		if strings.Contains(cmd, " start ") {
			return os.WriteFile(filepath.Join(dir, "early-"+earlyTestUUID+".wav"), wav, 0o600)
		}
		return nil
	}
	s.killChannel = func(uuid string) error { killed <- uuid; return nil }
	s.HandleEarlyMedia(earlyEvent("CHANNEL_PROGRESS_MEDIA", true))
	select {
	case got := <-killed:
		if got != earlyTestUUID {
			t.Fatalf("kill=%s", got)
		}
	case <-time.After(time.Second):
		t.Fatal("expected kill")
	}
	if len(commands) != 2 || !strings.Contains(commands[0], " start ") || !strings.Contains(commands[1], " stop ") {
		t.Fatalf("commands=%v", commands)
	}
	if _, err := os.Stat(filepath.Join(dir, "early-"+earlyTestUUID+".wav")); !os.IsNotExist(err) {
		t.Fatalf("sample not cleaned: %v", err)
	}
}

func TestHandleEarlyMediaAnswerCancelsWithoutClassification(t *testing.T) {
	var calls atomic.Int32
	classifier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"code":200,"data":{"blocked":true,"class":"empty"}}`))
	}))
	defer classifier.Close()
	dir := t.TempDir()
	stopped := make(chan struct{}, 1)
	s := &Server{Cfg: config.Config{EarlyMediaURL: classifier.URL, EarlyMediaDir: dir}, earlySampleDuration: time.Second}
	s.earlyCommand = func(cmd string) error {
		if strings.Contains(cmd, " start ") {
			_ = os.WriteFile(filepath.Join(dir, "early-"+earlyTestUUID+".wav"), earlyTestWAV(), 0o600)
		}
		if strings.Contains(cmd, " stop ") {
			stopped <- struct{}{}
		}
		return nil
	}
	s.HandleEarlyMedia(earlyEvent("CHANNEL_PROGRESS_MEDIA", true))
	s.HandleEarlyMedia(earlyEvent("CHANNEL_ANSWER", false))
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("recording was not stopped")
	}
	if calls.Load() != 0 {
		t.Fatalf("classification calls=%d", calls.Load())
	}
}

func TestHandleEarlyMediaUnmarkedIgnored(t *testing.T) {
	s := &Server{Cfg: config.Config{EarlyMediaURL: "http://unused", EarlyMediaDir: t.TempDir()}}
	called := false
	s.earlyCommand = func(string) error { called = true; return nil }
	s.HandleEarlyMedia(earlyEvent("CHANNEL_PROGRESS_MEDIA", false))
	time.Sleep(20 * time.Millisecond)
	if called {
		t.Fatal("unmarked channel was recorded")
	}
}

func TestHandleEarlyMediaClassifierFailureFailsOpen(t *testing.T) {
	classifier := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer classifier.Close()
	dir := t.TempDir()
	var killed atomic.Bool
	s := &Server{Cfg: config.Config{EarlyMediaURL: classifier.URL, EarlyMediaDir: dir}, earlySampleDuration: 10 * time.Millisecond}
	s.earlyCommand = func(cmd string) error {
		if strings.Contains(cmd, " start ") {
			return os.WriteFile(filepath.Join(dir, "early-"+earlyTestUUID+".wav"), earlyTestWAV(), 0o600)
		}
		return nil
	}
	s.killChannel = func(string) error { killed.Store(true); return nil }
	s.HandleEarlyMedia(earlyEvent("CHANNEL_PROGRESS_MEDIA", true))
	time.Sleep(100 * time.Millisecond)
	if killed.Load() {
		t.Fatal("classifier failure must fail open")
	}
}

func TestHandleEarlyMediaStreamingAMDStartAndStopOnAnswer(t *testing.T) {
	const secret = "amd-secret"
	var mu sync.Mutex
	var streamCmds []string
	var batchCalled atomic.Bool
	m := metrics.New()
	s := &Server{
		Cfg: config.Config{
			EarlyMediaURL:        "http://unused-batch-endpoint",
			WebhookSecret:        secret,
			AudioStreamURL:       "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
			AudioStreamMix:       "stereo",
			AudioStreamRate:      "8k",
			AudioStreamAutoStart: false,
			StreamingAMDEnabled:  true,
		},
		Metrics: m,
		earlyCommand: func(string) error {
			batchCalled.Store(true)
			return nil
		},
		audioStreamExec: func(cmd string) (string, error) {
			mu.Lock()
			streamCmds = append(streamCmds, cmd)
			mu.Unlock()
			return "+OK", nil
		},
	}

	// Unmarked early media is ignored.
	s.HandleEarlyMedia(earlyEvent("CHANNEL_PROGRESS_MEDIA", false))
	if s.AudioStreams().HasActive(earlyTestUUID) {
		t.Fatal("unmarked channel must not start streaming AMD")
	}

	// Marked early media starts streaming AMD with mode=amd, mix_type=mono.
	s.HandleEarlyMedia(earlyEvent("CHANNEL_PROGRESS_MEDIA", true))
	// Duplicate PROGRESS_MEDIA is deduplicated.
	s.HandleEarlyMedia(earlyEvent("CHANNEL_PROGRESS_MEDIA", true))

	if batchCalled.Load() {
		t.Fatal("4s WAV batch recording must not run when streaming AMD is enabled")
	}
	st := s.AudioStreams().Status(earlyTestUUID)
	if !st.Streaming || st.Mode != AudioStreamModeAMD || st.MixType != AudioStreamMixMono || st.SampleRate != "8k" {
		t.Fatalf("streaming amd status = %+v", st)
	}
	if got := testutil.ToFloat64(m.AudioStreamsActive); got != 1 {
		t.Errorf("active = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.AudioStreamsStartedTotal.WithLabelValues("amd")); got != 1 {
		t.Errorf("started_total{amd} = %v, want 1", got)
	}

	// CHANNEL_ANSWER stops AMD stream and does NOT start live stream (auto-start=false).
	s.HandleEarlyMedia(earlyEvent("CHANNEL_ANSWER", false))
	if s.AudioStreams().HasActive(earlyTestUUID) {
		t.Fatal("expected AMD stream stopped on CHANNEL_ANSWER")
	}
	if got := testutil.ToFloat64(m.AudioStreamsActive); got != 0 {
		t.Errorf("active after answer = %v, want 0", got)
	}

	mu.Lock()
	gotCmds := append([]string(nil), streamCmds...)
	mu.Unlock()
	if len(gotCmds) != 2 {
		t.Fatalf("stream cmds (%d) = %v, want 2", len(gotCmds), gotCmds)
	}
	tokens := strings.Fields(gotCmds[0])
	if len(tokens) != 7 || tokens[0] != "uuid_audio_stream" || tokens[1] != earlyTestUUID || tokens[2] != "start" || tokens[4] != "mono" || tokens[5] != "8k" {
		t.Fatalf("unexpected amd start cmd: %q", gotCmds[0])
	}
	u, err := url.Parse(tokens[3])
	if err != nil {
		t.Fatalf("parse signed amd url: %v", err)
	}
	q := u.Query()
	if q.Get("call_id") != "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee" || q.Get("tenant_id") != "9" || q.Get("mode") != "amd" || q.Get("mix_type") != "mono" || q.Get("rate") != "8000" {
		t.Fatalf("amd url query = %v", q)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(q.Get("call_id") + "|9|amd|mono|8000|" + q.Get("ts")))
	if q.Get("sig") != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("amd url sig mismatch")
	}
	if gotCmds[1] != "uuid_audio_stream "+earlyTestUUID+" stop" {
		t.Fatalf("stop cmd = %q", gotCmds[1])
	}
}

func TestHandleEarlyMediaStreamingAMDSwitchesToLiveOnAnswer(t *testing.T) {
	var mu sync.Mutex
	var streamCmds []string
	m := metrics.New()
	s := &Server{
		Cfg: config.Config{
			WebhookSecret:        "amd-live-secret",
			AudioStreamURL:       "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
			AudioStreamMix:       "stereo",
			AudioStreamRate:      "16k",
			AudioStreamAutoStart: true,
			StreamingAMDEnabled:  true,
		},
		Metrics: m,
		audioStreamExec: func(cmd string) (string, error) {
			mu.Lock()
			streamCmds = append(streamCmds, cmd)
			mu.Unlock()
			return "+OK", nil
		},
	}

	// 1. Outbound early media starts AMD (mono, 16k).
	s.HandleEarlyMedia(earlyEvent("CHANNEL_PROGRESS_MEDIA", true))
	if !s.AudioStreams().IsMode(earlyTestUUID, AudioStreamModeAMD) {
		t.Fatal("expected mode=amd after progress media")
	}

	// 2. Human answers: HandleEarlyMedia stops AMD and switches to live (stereo, 16k).
	// Follow with HandleAudioStreamEvent (same order as cmd/main.go) to prove idempotency.
	ansEv := earlyEvent("CHANNEL_ANSWER", false)
	s.HandleEarlyMedia(ansEv)
	s.HandleAudioStreamEvent(ansEv)

	st := s.AudioStreams().Status(earlyTestUUID)
	if !st.Streaming || st.Mode != AudioStreamModeLive || st.MixType != AudioStreamMixStereo || st.SampleRate != "16k" {
		t.Fatalf("status after answer switch = %+v", st)
	}
	if got := testutil.ToFloat64(m.AudioStreamsActive); got != 1 {
		t.Errorf("active = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.AudioStreamsStartedTotal.WithLabelValues("amd")); got != 1 {
		t.Errorf("started{amd} = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.AudioStreamsStartedTotal.WithLabelValues("live")); got != 1 {
		t.Errorf("started{live} = %v, want 1", got)
	}

	// 3. Hangup cleans up cleanly.
	hupEv := earlyEvent("CHANNEL_HANGUP_COMPLETE", false)
	s.HandleEarlyMedia(hupEv)
	s.HandleAudioStreamEvent(hupEv)
	if s.AudioStreams().HasActive(earlyTestUUID) {
		t.Fatal("expected stream cleaned up on hangup")
	}
	if got := testutil.ToFloat64(m.AudioStreamsActive); got != 0 {
		t.Errorf("active after hangup = %v, want 0", got)
	}

	mu.Lock()
	gotCmds := append([]string(nil), streamCmds...)
	mu.Unlock()
	// Expected exact order: start amd -> stop amd -> start live -> stop live.
	if len(gotCmds) != 4 {
		t.Fatalf("cmds (%d) = %v, want 4", len(gotCmds), gotCmds)
	}
	if !strings.Contains(gotCmds[0], " mono 16k ") ||
		gotCmds[1] != "uuid_audio_stream "+earlyTestUUID+" stop" ||
		!strings.Contains(gotCmds[2], " stereo 16k ") ||
		gotCmds[3] != "uuid_audio_stream "+earlyTestUUID+" stop" {
		t.Fatalf("unexpected amd->live command sequence: %v", gotCmds)
	}
}

func TestHandleEarlyMediaStreamingAMDCleanupOnHangup(t *testing.T) {
	var cmds []string
	m := metrics.New()
	s := &Server{
		Cfg: config.Config{
			WebhookSecret:       "amd-hup-secret",
			AudioStreamURL:      "ws://cc-service:8089/api/v1/cc/internal/voice-stream",
			StreamingAMDEnabled: true,
		},
		Metrics: m,
		audioStreamExec: func(cmd string) (string, error) {
			cmds = append(cmds, cmd)
			return "+OK", nil
		},
	}

	s.HandleEarlyMedia(earlyEvent("CHANNEL_PROGRESS_MEDIA", true))
	if !s.AudioStreams().IsMode(earlyTestUUID, AudioStreamModeAMD) {
		t.Fatal("expected mode=amd")
	}
	// AMD hit caused remote hangup before answer.
	s.HandleEarlyMedia(earlyEvent("CHANNEL_HANGUP_COMPLETE", false))
	if s.AudioStreams().HasActive(earlyTestUUID) {
		t.Fatal("expected AMD stream cleaned up on hangup")
	}
	if got := testutil.ToFloat64(m.AudioStreamsActive); got != 0 {
		t.Errorf("active = %v, want 0", got)
	}
	if len(cmds) != 2 || cmds[1] != "uuid_audio_stream "+earlyTestUUID+" stop" {
		t.Fatalf("cmds = %v", cmds)
	}
}
