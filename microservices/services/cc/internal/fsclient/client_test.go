package fsclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestStreamWithHeadersUsesRequestContextWithoutShortClientTimeout(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CC-Token") != "tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Range") != "bytes=0-3" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("RIFF"))
	}))
	defer ts.Close()

	c := New(ts.URL, "tok")
	if c.streamHTTP == nil || c.streamHTTP.Timeout != 0 {
		t.Fatalf("streamHTTP.Timeout = %v, want 0 (governed by request context)", c.streamHTTP.Timeout)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := c.StreamWithHeaders(ctx, "/v1/recordings/a.wav", map[string]string{"Range": "bytes=0-3"})
	if err != nil {
		t.Fatalf("StreamWithHeaders: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || string(body) != "RIFF" {
		t.Fatalf("got status=%d body=%q", resp.StatusCode, string(body))
	}

	// Verify canceled context aborts stream request cleanly.
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := c.StreamWithHeaders(canceledCtx, "/v1/recordings/a.wav", nil); err == nil {
		t.Fatal("expected error for canceled context")
	}
}

func TestPauseAndResumeRecordingPropagateTraceparent(t *testing.T) {
	prevTP := otel.GetTracerProvider()
	prevProp := otel.GetTextMapPropagator()
	tp := sdktrace.NewTracerProvider()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	defer func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	}()

	var seenPaths []string
	var seenTraceparents []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CC-Token") != "tok" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		seenPaths = append(seenPaths, r.URL.Path)
		seenTraceparents = append(seenTraceparents, r.Header.Get("Traceparent"))
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/pause") {
			_, _ = w.Write([]byte(`{"call_id":"call-123","recording_paused":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"call_id":"call-123","recording_paused":false}`))
	}))
	defer ts.Close()

	c := New(ts.URL, "tok")
	ctx, span := tp.Tracer("test").Start(context.Background(), "recording-control")
	traceID := span.SpanContext().TraceID().String()
	defer span.End()

	if _, err := c.PauseRecording(ctx, ""); err == nil {
		t.Fatal("PauseRecording with empty uuid must fail")
	}
	if _, err := c.ResumeRecording(ctx, "  "); err == nil {
		t.Fatal("ResumeRecording with blank uuid must fail")
	}

	outPause, err := c.PauseRecording(ctx, "call-123")
	if err != nil || outPause["recording_paused"] != true {
		t.Fatalf("PauseRecording = (%v, %v)", outPause, err)
	}
	outResume, err := c.ResumeRecording(ctx, "call-123")
	if err != nil || outResume["recording_paused"] != false {
		t.Fatalf("ResumeRecording = (%v, %v)", outResume, err)
	}

	if len(seenPaths) != 2 || seenPaths[0] != "/v1/calls/call-123/recording/pause" || seenPaths[1] != "/v1/calls/call-123/recording/resume" {
		t.Fatalf("seenPaths = %v", seenPaths)
	}
	for i, tpHdr := range seenTraceparents {
		if !strings.Contains(tpHdr, traceID) {
			t.Fatalf("request %d traceparent = %q, want traceID %q", i, tpHdr, traceID)
		}
	}
}

func TestAudioStreamControlAndHangup(t *testing.T) {
	var seenPaths []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CC-Token") != "tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		seenPaths = append(seenPaths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer ts.Close()

	c := New(ts.URL, "tok")
	ctx := context.Background()

	if _, err := c.StartAudioStream(ctx, "", AudioStreamStartRequest{}); err == nil {
		t.Fatal("StartAudioStream empty uuid must fail")
	}
	if _, err := c.StopAudioStream(ctx, ""); err == nil {
		t.Fatal("StopAudioStream empty uuid must fail")
	}
	if _, err := c.PauseAudioStream(ctx, ""); err == nil {
		t.Fatal("PauseAudioStream empty uuid must fail")
	}
	if _, err := c.ResumeAudioStream(ctx, ""); err == nil {
		t.Fatal("ResumeAudioStream empty uuid must fail")
	}
	if _, err := c.Hangup(ctx, ""); err == nil {
		t.Fatal("Hangup empty uuid must fail")
	}

	if _, err := c.StartAudioStream(ctx, "call-99", AudioStreamStartRequest{MixType: "stereo", SampleRate: "8k", Mode: "live"}); err != nil {
		t.Fatalf("StartAudioStream: %v", err)
	}
	if _, err := c.PauseAudioStream(ctx, "call-99"); err != nil {
		t.Fatalf("PauseAudioStream: %v", err)
	}
	if _, err := c.ResumeAudioStream(ctx, "call-99"); err != nil {
		t.Fatalf("ResumeAudioStream: %v", err)
	}
	if _, err := c.StopAudioStream(ctx, "call-99"); err != nil {
		t.Fatalf("StopAudioStream: %v", err)
	}
	if _, err := c.Hangup(ctx, "call-99"); err != nil {
		t.Fatalf("Hangup: %v", err)
	}

	want := []string{
		"/v1/calls/call-99/audio-stream/start",
		"/v1/calls/call-99/audio-stream/pause",
		"/v1/calls/call-99/audio-stream/resume",
		"/v1/calls/call-99/audio-stream/stop",
		"/v1/calls/hangup",
	}
	if len(seenPaths) != len(want) {
		t.Fatalf("seenPaths = %v, want %v", seenPaths, want)
	}
	for i := range want {
		if seenPaths[i] != want[i] {
			t.Fatalf("seenPaths[%d] = %q, want %q", i, seenPaths[i], want[i])
		}
	}
}

func TestACDAndDialerPrimitives(t *testing.T) {
	var seenPaths []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-CC-Token") != "tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		seenPaths = append(seenPaths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"call_id":"call-acd-1"}`))
	}))
	defer ts.Close()

	c := New(ts.URL, "tok")
	ctx := context.Background()

	if _, err := c.ParkCallWithMOH(ctx, "", ParkMOHRequest{}); err == nil {
		t.Fatal("ParkCallWithMOH empty uuid must fail")
	}
	if _, err := c.BroadcastCall(ctx, "call-acd-1", BroadcastRequest{}); err == nil {
		t.Fatal("BroadcastCall empty media_path must fail")
	}
	if _, err := c.BridgeAgent(ctx, "call-acd-1", BridgeAgentRequest{}); err == nil {
		t.Fatal("BridgeAgent empty agent_ext must fail")
	}
	if _, err := c.DialerOriginate(ctx, DialerOriginateRequest{}); err == nil {
		t.Fatal("DialerOriginate empty number must fail")
	}

	if _, err := c.ParkCallWithMOH(ctx, "call-acd-1", ParkMOHRequest{MOHPath: "local_stream://moh"}); err != nil {
		t.Fatalf("ParkCallWithMOH: %v", err)
	}
	if _, err := c.BroadcastCall(ctx, "call-acd-1", BroadcastRequest{MediaPath: "prompts/welcome.wav", Leg: "aleg"}); err != nil {
		t.Fatalf("BroadcastCall: %v", err)
	}
	if _, err := c.BridgeAgent(ctx, "call-acd-1", BridgeAgentRequest{AgentExt: "1001", RingTimeoutSec: 25, TenantID: 1, QueueID: 3}); err != nil {
		t.Fatalf("BridgeAgent: %v", err)
	}
	if _, err := c.DialerOriginate(ctx, DialerOriginateRequest{
		Number: "13800138000", CallerID: "01088880001", CampaignID: 5, LeadID: 9, TenantID: 1, QueueID: 3, EnableAMD: true, ParkOnAnswer: true,
	}); err != nil {
		t.Fatalf("DialerOriginate: %v", err)
	}

	want := []string{
		"/v1/calls/call-acd-1/park-moh",
		"/v1/calls/call-acd-1/broadcast",
		"/v1/calls/call-acd-1/bridge-agent",
		"/v1/dialer/originate",
	}
	if len(seenPaths) != len(want) {
		t.Fatalf("seenPaths = %v, want %v", seenPaths, want)
	}
	for i := range want {
		if seenPaths[i] != want[i] {
			t.Fatalf("seenPaths[%d] = %q, want %q", i, seenPaths[i], want[i])
		}
	}
}
