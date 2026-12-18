package voicegw

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/gorilla/websocket"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func synthSinePCM16(sampleRate, durationMS int, amp int16) []byte {
	n := sampleRate * durationMS / 1000
	out := make([]byte, n*2)
	for i := 0; i < n; i++ {
		val := int16(float64(amp) * math.Sin(2*math.Pi*440*float64(i)/float64(sampleRate)))
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(val))
	}
	return out
}

func synthSilencePCM16(sampleRate, durationMS int) []byte {
	return make([]byte, (sampleRate*durationMS/1000)*2)
}

func interleaveStereoPCM16(left, right []byte) []byte {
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

func TestDeinterleaveStereoPCM16LEAndWAVEncoding(t *testing.T) {
	leftSrc := synthSinePCM16(8000, 40, 12000)
	rightSrc := synthSinePCM16(8000, 40, 3000)
	stereo := interleaveStereoPCM16(leftSrc, rightSrc)
	// Append 3 stray bytes to ensure incomplete stereo frame is safely truncated.
	stereoWithTail := append(append([]byte(nil), stereo...), 0xAA, 0xBB, 0xCC)

	left, right := DeinterleaveStereoPCM16LE(stereoWithTail)
	if len(left) != len(leftSrc) || len(right) != len(rightSrc) {
		t.Fatalf("deinterleaved lengths = (%d, %d), want (%d, %d)", len(left), len(right), len(leftSrc), len(rightSrc))
	}
	lRMS := FrameRMS(left)
	rRMS := FrameRMS(right)
	if lRMS < 0.20 || rRMS < 0.04 || lRMS <= rRMS*3 {
		t.Fatalf("unexpected RMS values: left=%.4f right=%.4f", lRMS, rRMS)
	}
	if sRMS := FrameRMS(synthSilencePCM16(8000, 20)); sRMS != 0 {
		t.Fatalf("silence RMS = %v, want 0", sRMS)
	}

	wav := EncodePCM16ToWAV(left, 8000, 1)
	if len(wav) != 44+len(left) {
		t.Fatalf("wav len = %d, want %d", len(wav), 44+len(left))
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[12:16]) != "fmt " || string(wav[36:40]) != "data" {
		t.Fatalf("invalid WAV header tags: %q %q %q %q", wav[0:4], wav[8:12], wav[12:16], wav[36:40])
	}
	if gotRate := binary.LittleEndian.Uint32(wav[24:28]); gotRate != 8000 {
		t.Fatalf("wav sampleRate = %d, want 8000", gotRate)
	}
	if gotDataLen := binary.LittleEndian.Uint32(wav[40:44]); int(gotDataLen) != len(left) {
		t.Fatalf("wav dataLen = %d, want %d", gotDataLen, len(left))
	}
}

func TestVADSegmenterSilenceHangoverMaxFlushAndTrailingFlush(t *testing.T) {
	vad := NewVADSegmenter(VADConfig{
		SampleRate:        8000,
		SpeechThreshold:   0.015,
		MinSpeechMS:       240,
		SilenceHangoverMS: 400,
		MaxUtteranceMS:    1200,
	})

	// 1. Pure silence emits nothing.
	if chunks := vad.Feed(synthSilencePCM16(8000, 500)); len(chunks) != 0 {
		t.Fatalf("pure silence emitted %d chunks", len(chunks))
	}

	// 2. 600ms speech + 440ms silence emits 1 finalized chunk.
	speech := synthSinePCM16(8000, 600, 10000)
	silence := synthSilencePCM16(8000, 440)
	var got []AudioChunk
	got = append(got, vad.Feed(speech)...)
	got = append(got, vad.Feed(silence)...)
	if len(got) != 1 || !got[0].IsFinal {
		t.Fatalf("speech+silence emitted %d chunks (%+v), want 1 final", len(got), got)
	}
	if got[0].EndedMS <= got[0].StartedMS {
		t.Fatalf("invalid timestamps: start=%d end=%d", got[0].StartedMS, got[0].EndedMS)
	}

	// 3. Continuous 2500ms speech triggers hard MaxUtteranceMS (1200ms) flushes.
	continuous := synthSinePCM16(8000, 2500, 10000)
	flushed := vad.Feed(continuous)
	if len(flushed) < 2 {
		t.Fatalf("continuous 2500ms speech with 1200ms max flushed %d chunks, want >= 2", len(flushed))
	}

	// 4. Stream end Flush emits remaining speech >= MinSpeechMS.
	if rem := vad.Feed(synthSinePCM16(8000, 400, 10000)); len(rem) != 0 {
		t.Fatalf("unexpected mid-speech flush: %d", len(rem))
	}
	final := vad.Flush()
	if final == nil || !final.IsFinal || len(final.PCM) == 0 {
		t.Fatalf("Flush() = %+v, want non-nil final chunk", final)
	}
}

func TestChunkedHTTPASRWithMockEndpoint(t *testing.T) {
	var hits atomic.Int32
	mockASR := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer asr-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.FormValue("model") != "whisper-1" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"请问我的订单什么时候退款"}`))
	}))
	defer mockASR.Close()

	asr := NewChunkedHTTPASR(func(context.Context) config.SpeechSettings {
		return config.SpeechSettings{
			ASRURL:   mockASR.URL,
			ASRKey:   "asr-secret",
			ASRModel: "whisper-1",
		}
	}, nil)

	sess, err := asr.OpenSession(context.Background(), ASRSessionConfig{
		CallID:     "call-chunked-1",
		Speaker:    "customer",
		SampleRate: 8000,
		Mode:       "live",
	})
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}

	// Feed 600ms speech + 440ms silence so VAD triggers one chunk cleanly.
	if err := sess.SendPCM(context.Background(), synthSinePCM16(8000, 600, 12000)); err != nil {
		t.Fatalf("SendPCM speech: %v", err)
	}
	if err := sess.SendPCM(context.Background(), synthSilencePCM16(8000, 440)); err != nil {
		t.Fatalf("SendPCM silence: %v", err)
	}

	select {
	case ev := <-sess.Events():
		if ev.Speaker != "customer" || !ev.IsFinal || ev.Text != "请问我的订单什么时候退款" {
			t.Fatalf("unexpected transcript event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for chunked HTTP ASR event")
	}

	if err := sess.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("mock ASR hits = %d, want 1", hits.Load())
	}
}

func TestFunASRWebSocketASRWithMockServer(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var (
		gotHandshake atomic.Bool
		gotBinary    atomic.Int32
		gotStop      atomic.Bool
	)
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fun-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			mt, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			switch mt {
			case websocket.TextMessage:
				var m map[string]any
				_ = json.Unmarshal(data, &m)
				if m["mode"] == "2pass" && m["is_speaking"] == true {
					gotHandshake.Store(true)
				}
				if speaking, ok := m["is_speaking"].(bool); ok && !speaking {
					gotStop.Store(true)
					_ = conn.WriteJSON(map[string]any{
						"mode":     "2pass-offline",
						"text":     "您好，请问有什么可以帮您",
						"is_final": true,
					})
					return
				}
			case websocket.BinaryMessage:
				if gotBinary.Add(1) == 1 {
					_ = conn.WriteJSON(map[string]any{
						"mode":     "2pass-online",
						"text":     "您好请问",
						"is_final": false,
					})
				}
			}
		}
	}))
	defer wsSrv.Close()

	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http")
	asr := NewFunASRWebSocketASR(FunASRConfig{WSURL: wsURL, APIKey: "fun-key"})
	sess, err := asr.OpenSession(context.Background(), ASRSessionConfig{
		CallID: "call-funasr-1", Speaker: "agent", SampleRate: 8000, Mode: "live",
	})
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}

	var received []TranscriptEvent
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ev := range sess.Events() {
			received = append(received, ev)
		}
	}()

	if err := sess.SendPCM(context.Background(), synthSinePCM16(8000, 40, 8000)); err != nil {
		t.Fatalf("SendPCM: %v", err)
	}
	// Wait briefly for partial event to flow before closing.
	time.Sleep(100 * time.Millisecond)
	if err := sess.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	wg.Wait()

	if !gotHandshake.Load() || gotBinary.Load() < 1 || !gotStop.Load() {
		t.Fatalf("funasr protocol state handshake=%v binary=%d stop=%v", gotHandshake.Load(), gotBinary.Load(), gotStop.Load())
	}
	if len(received) != 2 || received[0].IsFinal || !received[1].IsFinal || received[1].Text != "您好，请问有什么可以帮您" {
		t.Fatalf("unexpected funasr events: %+v", received)
	}
}

func TestOpenAIRealtimeASRWithMockServer(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var (
		gotUpdate atomic.Bool
		gotAppend atomic.Int32
		gotCommit atomic.Bool
	)
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer rt-key" || r.Header.Get("OpenAI-Beta") != "realtime=v1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var m map[string]any
			if err := json.Unmarshal(data, &m); err != nil {
				continue
			}
			switch m["type"] {
			case "session.update":
				gotUpdate.Store(true)
			case "input_audio_buffer.append":
				audioB64, _ := m["audio"].(string)
				if _, err := base64.StdEncoding.DecodeString(audioB64); err == nil && len(audioB64) > 0 {
					if gotAppend.Add(1) == 1 {
						_ = conn.WriteJSON(map[string]any{
							"type":  "conversation.item.input_audio_transcription.delta",
							"delta": "请问退货",
						})
					}
				}
			case "input_audio_buffer.commit":
				gotCommit.Store(true)
				_ = conn.WriteJSON(map[string]any{
					"type":       "conversation.item.input_audio_transcription.completed",
					"transcript": "请问退货流程怎么走",
				})
				return
			}
		}
	}))
	defer wsSrv.Close()

	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http")
	asr := NewOpenAIRealtimeASR(OpenAIRealtimeConfig{WSURL: wsURL, APIKey: "rt-key", Model: "whisper-1"})
	sess, err := asr.OpenSession(context.Background(), ASRSessionConfig{
		CallID: "call-rt-1", Speaker: "customer", SampleRate: 16000, Mode: "live",
	})
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}

	var received []TranscriptEvent
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ev := range sess.Events() {
			received = append(received, ev)
		}
	}()

	if err := sess.SendPCM(context.Background(), synthSinePCM16(16000, 40, 9000)); err != nil {
		t.Fatalf("SendPCM: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := sess.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	wg.Wait()

	if !gotUpdate.Load() || gotAppend.Load() < 1 || !gotCommit.Load() {
		t.Fatalf("openai_realtime state update=%v append=%d commit=%v", gotUpdate.Load(), gotAppend.Load(), gotCommit.Load())
	}
	if len(received) != 2 || received[0].IsFinal || received[0].Text != "请问退货" || !received[1].IsFinal || received[1].Text != "请问退货流程怎么走" {
		t.Fatalf("unexpected openai_realtime events: %+v", received)
	}
}

func TestNewStreamingASRFactoryFallback(t *testing.T) {
	if p := NewStreamingASR(ASRFactoryConfig{Provider: ""}); p.Name() != "chunked_http" {
		t.Fatalf("default provider = %q", p.Name())
	}
	if p := NewStreamingASR(ASRFactoryConfig{Provider: "funasr", WSURL: ""}); p.Name() != "chunked_http" {
		t.Fatalf("funasr without url fallback = %q", p.Name())
	}
	if p := NewStreamingASR(ASRFactoryConfig{Provider: "funasr", WSURL: "ws://localhost:10095"}); p.Name() != "funasr" {
		t.Fatalf("funasr with url = %q", p.Name())
	}
	if p := NewStreamingASR(ASRFactoryConfig{Provider: "openai_realtime", WSURL: "wss://api.example.com/realtime"}); p.Name() != "openai_realtime" {
		t.Fatalf("openai_realtime with url = %q", p.Name())
	}
}

func TestClassifyAMDCarrierAndVoicemail(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"您好，您拨打的号码是空号", "empty"},
		{"对不起，您拨打的用户已关机", "unavailable"},
		{"用户正忙，请稍后再拨", "busy"},
		{"您好，已转入语音信箱，请在嘟声后留言", "machine"},
		{"Please leave a message after the tone.", "machine"},
		{"Your call has been forwarded to voicemail", "machine"},
		{"喂，你好，请问哪位？", ""},
	}
	for _, tc := range cases {
		if got := ClassifyAMD(tc.text); got != tc.want {
			t.Errorf("ClassifyAMD(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

type stubKeywordLoader struct {
	mu    sync.Mutex
	calls map[uint64]int
	words map[uint64][]store.CCQcKeyword
}

func (l *stubKeywordLoader) ListKeywords(_ context.Context, tenantID uint64) ([]store.CCQcKeyword, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls[tenantID]++
	return l.words[tenantID], nil
}

func TestComplianceEngineTenantCacheAndBuiltinRules(t *testing.T) {
	loader := &stubKeywordLoader{
		calls: map[uint64]int{},
		words: map[uint64][]store.CCQcKeyword{
			2: {{TenantID: 2, Word: "私下转账", Type: "forbidden"}},
			3: {{TenantID: 3, Word: "其他租户词", Type: "forbidden"}},
		},
	}
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	eng := NewComplianceEngine(loader)
	eng.nowFn = func() time.Time { return now }

	// Hit tenant 2 custom keyword + built-in compliance + sentiment.
	hits := eng.Evaluate(context.Background(), 2, "agent", "您可以私下转账，保证收益，不然就去银保监会吧")
	if len(hits) != 3 {
		t.Fatalf("hits len = %d (%+v), want 3", len(hits), hits)
	}
	// Second call within 30s TTL must hit cache (still 1 DB load).
	_ = eng.Evaluate(context.Background(), 2, "agent", "正常话术")
	if loader.calls[2] != 1 {
		t.Fatalf("tenant 2 loader calls = %d, want 1 (cached)", loader.calls[2])
	}
	// Tenant 3 must not see tenant 2's keyword.
	if t3Hits := eng.Evaluate(context.Background(), 3, "agent", "私下转账"); len(t3Hits) != 0 {
		t.Fatalf("tenant 3 leaked tenant 2 keyword: %+v", t3Hits)
	}
	// After 31s TTL expiry, loader refreshes.
	now = now.Add(31 * time.Second)
	_ = eng.Evaluate(context.Background(), 2, "agent", "正常话术")
	if loader.calls[2] != 2 {
		t.Fatalf("tenant 2 loader calls after TTL = %d, want 2", loader.calls[2])
	}
}

func TestKBClientSearchAndTraceparent(t *testing.T) {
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

	var seenTraceparent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/ai/internal/kb/search" || r.Header.Get("X-Internal-Token") != "kb-tok" || r.Header.Get("X-Auth-Tenant-ID") != "2" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		seenTraceparent = r.Header.Get("Traceparent")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"message":"success","data":{"list":[{"document_id":42,"title":"退款SOP","content":"请在订单详情页提交退款申请，1-3个工作日原路退回。","score":0.91}]}}`))
	}))
	defer srv.Close()

	cli := NewKBClient(srv.URL, "kb-tok", nil)
	ctx, span := tp.Tracer("test").Start(context.Background(), "kb-assist")
	traceID := span.SpanContext().TraceID().String()
	defer span.End()

	got, err := cli.Search(ctx, 2, "如何办理退款", 3)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(got) != 1 || got[0].DocumentID != 42 || got[0].Title != "退款SOP" || got[0].Score != 0.91 {
		t.Fatalf("unexpected KB hits: %+v", got)
	}
	if !strings.Contains(seenTraceparent, traceID) {
		t.Fatalf("Traceparent = %q, want traceID %q", seenTraceparent, traceID)
	}
}
