package voicebot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/cc/internal/acd"
	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/go-admin-kit/services/cc/internal/voicegw"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func openVoicebotTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&store.Call{}, &store.Agent{}, &store.Contact{},
		&store.CCACDQueue{}, &store.CCACDSkill{}, &store.CCACDAgentSkill{},
		&store.CCACDAgentCapacity{}, &store.CCACDQueueEvent{},
		&store.Voicebot{}, &store.VoicebotSession{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store.NewWithDB(db)
}

func makeSampleWAV(durationMS int) []byte {
	pcmBytes := (8000 * durationMS / 1000) * 2
	return voicegw.EncodePCM16ToWAV(make([]byte, pcmBytes), 8000, 1)
}

type fakeFSBotClient struct {
	mu          sync.Mutex
	enabled     bool
	started     []fsclient.AudioStreamStartRequest
	speaks      []fsclient.BotSpeakRequest
	interrupts  []string
	handoffs    []fsclient.BotHandoffRequest
	parkedCalls []string
}

func (f *fakeFSBotClient) Enabled() bool { return f.enabled }

func (f *fakeFSBotClient) StartAudioStream(_ context.Context, _ string, req fsclient.AudioStreamStartRequest) (map[string]any, error) {
	f.mu.Lock()
	f.started = append(f.started, req)
	f.mu.Unlock()
	return map[string]any{"ok": true}, nil
}

func (f *fakeFSBotClient) StopAudioStream(_ context.Context, _ string) (map[string]any, error) {
	return map[string]any{"ok": true}, nil
}

func (f *fakeFSBotClient) BotSpeak(_ context.Context, callUUID string, req fsclient.BotSpeakRequest) (*fsclient.BotSpeakResponse, error) {
	f.mu.Lock()
	f.speaks = append(f.speaks, req)
	f.mu.Unlock()
	return &fsclient.BotSpeakResponse{OK: true, UUID: callUUID, Path: "/tmp/bot.wav", BargeIn: req.BargeIn == nil || *req.BargeIn, JobUUID: "job-1"}, nil
}

func (f *fakeFSBotClient) BotInterrupt(_ context.Context, callUUID string, _ bool) error {
	f.mu.Lock()
	f.interrupts = append(f.interrupts, callUUID)
	f.mu.Unlock()
	return nil
}

func (f *fakeFSBotClient) BotHandoff(_ context.Context, callUUID string, req fsclient.BotHandoffRequest) (*fsclient.BotHandoffResponse, error) {
	f.mu.Lock()
	f.handoffs = append(f.handoffs, req)
	f.mu.Unlock()
	return &fsclient.BotHandoffResponse{OK: true, UUID: callUUID, QueueID: req.QueueID, Transferred: true}, nil
}

func (f *fakeFSBotClient) ParkCallWithMOH(_ context.Context, callUUID string, _ fsclient.ParkMOHRequest) (map[string]any, error) {
	f.mu.Lock()
	f.parkedCalls = append(f.parkedCalls, callUUID)
	f.mu.Unlock()
	return map[string]any{"ok": true}, nil
}

func (f *fakeFSBotClient) BroadcastCall(_ context.Context, _ string, _ fsclient.BroadcastRequest) (map[string]any, error) {
	return map[string]any{"ok": true}, nil
}

func (f *fakeFSBotClient) BridgeAgent(_ context.Context, _ string, _ fsclient.BridgeAgentRequest) (map[string]any, error) {
	return map[string]any{"ok": true}, nil
}

func (f *fakeFSBotClient) Hangup(_ context.Context, _ string) (map[string]any, error) {
	return map[string]any{"ok": true}, nil
}

type stubCompleter struct {
	fn func(ctx context.Context, req CompleteRequest, cb StreamCallbacks) (*CompleteResult, error)
}

func (s *stubCompleter) Enabled() bool { return s != nil && s.fn != nil }
func (s *stubCompleter) Complete(ctx context.Context, req CompleteRequest, cb StreamCallbacks) (*CompleteResult, error) {
	return s.fn(ctx, req, cb)
}

func drainHubEvents(ch <-chan []byte) []hub.Event {
	var out []hub.Event
	for {
		select {
		case raw := <-ch:
			var ev hub.Event
			if err := json.Unmarshal(raw, &ev); err == nil {
				out = append(out, ev)
			}
		default:
			return out
		}
	}
}

func TestSplitSentencesAndAudioHelpers(t *testing.T) {
	// Tiny fragment "好。" should merge with next sentence; decimal "3.14" must not split.
	sents, rem := SplitSentences("好。您的账单金额是3.14元！请问还有什么可以帮您？未说完的部分", false)
	if len(sents) != 2 {
		t.Fatalf("len(sents) = %d (%v), want 2", len(sents), sents)
	}
	if sents[0] != "好。您的账单金额是3.14元！" {
		t.Fatalf("sents[0] = %q", sents[0])
	}
	if sents[1] != "请问还有什么可以帮您？" {
		t.Fatalf("sents[1] = %q", sents[1])
	}
	if rem != "未说完的部分" {
		t.Fatalf("rem = %q, want 未说完的部分", rem)
	}

	flushed, rem2 := SplitSentences(rem, true)
	if len(flushed) != 1 || flushed[0] != "未说完的部分" || rem2 != "" {
		t.Fatalf("flush = (%v, %q)", flushed, rem2)
	}

	wav := makeSampleWAV(2000)
	if fmtName, ok := DetectAudioFormat(wav); !ok || fmtName != "wav" {
		t.Fatalf("DetectAudioFormat(wav) = (%q, %v)", fmtName, ok)
	}
	if dur := EstimateAudioDuration(wav, "wav"); dur < 1900*time.Millisecond || dur > 2100*time.Millisecond {
		t.Fatalf("EstimateAudioDuration = %v, want ~2s", dur)
	}
	if fmtName, ok := DetectAudioFormat([]byte("ID3\x03\x00\x00")); !ok || fmtName != "mp3" {
		t.Fatalf("DetectAudioFormat(mp3) = (%q, %v)", fmtName, ok)
	}
	if _, ok := DetectAudioFormat([]byte("not-audio")); ok {
		t.Fatal("expected invalid audio to fail magic check")
	}
}

func TestAgentClientSSEStreamingAndJSONFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/ai/internal/bot/complete" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-Internal-Token") != "secret-tok" || r.Header.Get("X-Auth-Tenant-ID") != "7" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if stream, _ := req["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			events := []string{
				`{"type":"tool_call","tool_call":{"id":"tc-1","name":"knowledge_search","arguments":"{\"query\":\"refund\"}","status":"running"}}`,
				`{"type":"tool_result","tool_call":{"id":"tc-1","name":"knowledge_search","arguments":"{\"query\":\"refund\"}","status":"done","result":"7 days refund policy","duration_ms":42}}`,
				`{"type":"delta","content":"根据退款政策，"}`,
				`{"type":"delta","content":"7天内支持无理由退款。"}`,
				`{"type":"done","content":"根据退款政策，7天内支持无理由退款。","model":"gpt-4o-mini"}`,
			}
			for _, ev := range events {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", ev)
				flusher.Flush()
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code":    200,
			"message": "success",
			"data": map[string]any{
				"content": "JSON reply",
				"model":   "gpt-4o-mini",
				"tool_calls": []map[string]any{
					{"name": "current_time", "status": "done", "result": "12:00"},
				},
			},
		})
	}))
	defer srv.Close()

	client := NewAgentClient(srv.URL, "secret-tok", srv.Client())
	var deltas []string
	var toolCalls, toolResults []ToolCallEvent
	res, err := client.Complete(context.Background(), CompleteRequest{
		TenantID:    7,
		ModelID:     3,
		System:      "be helpful",
		Messages:    []ChatMessage{{Role: "user", Content: "怎么退款"}},
		Stream:      true,
		EnableTools: true,
	}, StreamCallbacks{
		OnDelta: func(d string) error {
			deltas = append(deltas, d)
			return nil
		},
		OnToolCall:   func(tc ToolCallEvent) { toolCalls = append(toolCalls, tc) },
		OnToolResult: func(tc ToolCallEvent) { toolResults = append(toolResults, tc) },
	})
	if err != nil {
		t.Fatalf("SSE Complete failed: %v", err)
	}
	if res.Content != "根据退款政策，7天内支持无理由退款。" || res.Model != "gpt-4o-mini" {
		t.Fatalf("unexpected SSE result: %+v", res)
	}
	if len(deltas) != 2 || len(toolCalls) != 1 || len(toolResults) != 1 || len(res.ToolCalls) != 1 {
		t.Fatalf("unexpected callbacks: deltas=%d tc=%d tr=%d resTools=%d", len(deltas), len(toolCalls), len(toolResults), len(res.ToolCalls))
	}
	if res.ToolCalls[0].Result != "7 days refund policy" || res.ToolCalls[0].DurationMS != 42 {
		t.Fatalf("unexpected tool result: %+v", res.ToolCalls[0])
	}

	// Non-streaming JSON fallback
	jsonRes, err := client.Complete(context.Background(), CompleteRequest{
		TenantID: 7,
		Messages: []ChatMessage{{Role: "user", Content: "time?"}},
		Stream:   false,
	}, StreamCallbacks{})
	if err != nil || jsonRes.Content != "JSON reply" || len(jsonRes.ToolCalls) != 1 {
		t.Fatalf("JSON fallback = (%+v, %v)", jsonRes, err)
	}
}

func TestTicketClientCreateHandoffTicket(t *testing.T) {
	var gotTenant, gotPerms string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTenant = r.Header.Get("X-Auth-Tenant-ID")
		gotPerms = r.Header.Get("X-Auth-Permissions")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code":    200,
			"message": "success",
			"data":    map[string]any{"id": 9001},
		})
	}))
	defer srv.Close()

	tc := NewTicketClient(srv.URL, srv.Client())
	id, err := tc.CreateHandoffTicket(context.Background(), TicketCreateRequest{
		TenantID:     5,
		Title:        "Bot handoff",
		Description:  "Summary text",
		ContactPhone: "13800138000",
	})
	if err != nil || id != 9001 {
		t.Fatalf("CreateHandoffTicket = (%d, %v), want 9001", id, err)
	}
	if gotTenant != "5" || !strings.Contains(gotPerms, "ticket:write") {
		t.Fatalf("headers tenant=%q perms=%q", gotTenant, gotPerms)
	}
	if gotBody["source"] != "cc_voicebot" || gotBody["contact_phone"] != "13800138000" {
		t.Fatalf("body = %+v", gotBody)
	}
}

func TestEngineSSEStreamingSentenceChunkingAndToolCalls(t *testing.T) {
	st := openVoicebotTestStore(t)
	ctx := context.Background()
	h := hub.New()
	wsCh, unsub := h.Register(11, 1)
	defer unsub()

	bot := &store.Voicebot{
		TenantID:       1,
		Code:           "support_bot",
		Name:           "Support Bot",
		SystemPrompt:   "Be concise",
		Greeting:       "您好，欢迎致电智能客服！",
		VoiceName:      "nova",
		TTSModel:       "tts-1",
		EnableTools:    true,
		BargeInEnabled: true,
		MaxTurns:       5,
		Enabled:        true,
	}
	if err := st.CreateVoicebot(ctx, bot); err != nil {
		t.Fatalf("create bot: %v", err)
	}

	var ttsInputs []string
	var ttsMu sync.Mutex
	ttsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input          string `json:"input"`
			ResponseFormat string `json:"response_format"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ResponseFormat != "wav" {
			http.Error(w, "want wav", http.StatusBadRequest)
			return
		}
		ttsMu.Lock()
		ttsInputs = append(ttsInputs, req.Input)
		ttsMu.Unlock()
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(makeSampleWAV(1000))
	}))
	defer ttsSrv.Close()

	tts := NewOpenAITTSSynthesizer(func(context.Context) config.SpeechSettings {
		return config.SpeechSettings{TTSURL: ttsSrv.URL, TTSModel: "tts-1", TTSVoice: "alloy"}
	}, ttsSrv.Client())

	aiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		frames := []string{
			`{"type":"tool_call","tool_call":{"id":"call-1","name":"order_lookup","arguments":"{\"order_no\":\"ORD-88\"}","status":"running"}}`,
			`{"type":"tool_result","tool_call":{"id":"call-1","name":"order_lookup","arguments":"{\"order_no\":\"ORD-88\"}","status":"done","result":"shipped via SF Express","duration_ms":35}}`,
			`{"type":"delta","content":"已为您查询到订单状态。"}`,
			`{"type":"delta","content":"您的包裹已通过顺丰发出，预计明天送达！"}`,
			`{"type":"done","content":"已为您查询到订单状态。您的包裹已通过顺丰发出，预计明天送达！","model":"gpt-4o"}`,
		}
		for _, f := range frames {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", f)
			flusher.Flush()
		}
	}))
	defer aiSrv.Close()

	fs := &fakeFSBotClient{enabled: true}
	eng := NewEngine(EngineConfig{
		Store: st,
		FS:    fs,
		Hub:   h,
		Agent: NewAgentClient(aiSrv.URL, "tok", aiSrv.Client()),
		TTS:   tts,
	})

	sess, err := eng.StartSession(ctx, 1, "call-stream-1", "13800001111", bot.ID)
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if sess.Status != "active" || len(sess.Turns) != 1 || sess.Turns[0].Role != "assistant" {
		t.Fatalf("unexpected start session: %+v", sess)
	}
	if len(fs.started) != 1 || fs.started[0].Mode != "bot" {
		t.Fatalf("expected StartAudioStream mode=bot, got %+v", fs.started)
	}

	turnRes, err := eng.ProcessTurn(ctx, 1, "call-stream-1", "帮我查一下订单 ORD-88")
	if err != nil {
		t.Fatalf("ProcessTurn: %v", err)
	}
	if turnRes.HandedOff || len(turnRes.ToolCalls) != 1 || turnRes.ToolCalls[0].Name != "order_lookup" {
		t.Fatalf("unexpected turn result: %+v", turnRes)
	}
	if turnRes.Session.TurnCount != 1 || len(turnRes.Session.Turns) != 3 {
		t.Fatalf("unexpected session turns: count=%d len=%d", turnRes.Session.TurnCount, len(turnRes.Session.Turns))
	}

	// Verify sentence-chunked TTS + BotSpeak: 1 greeting + 2 reply sentences = 3 speaks.
	if len(fs.speaks) != 3 {
		t.Fatalf("len(fs.speaks) = %d, want 3 (greeting + 2 streamed sentences)", len(fs.speaks))
	}
	// First sentence of turn sets barge_in=true, second sentence sets barge_in=false so it queues cleanly.
	if fs.speaks[1].BargeIn == nil || !*fs.speaks[1].BargeIn {
		t.Fatalf("first reply sentence should set barge_in=true, got %+v", fs.speaks[1].BargeIn)
	}
	if fs.speaks[2].BargeIn == nil || *fs.speaks[2].BargeIn {
		t.Fatalf("second reply sentence should set barge_in=false, got %+v", fs.speaks[2].BargeIn)
	}
	if raw, decErr := base64.StdEncoding.DecodeString(fs.speaks[1].AudioBase64); decErr != nil || !bytes.HasPrefix(raw, []byte("RIFF")) {
		t.Fatalf("expected valid base64 WAV in BotSpeak, err=%v", decErr)
	}

	// Verify WS events include voicebot.tool_call and voicebot.turn.
	evs := drainHubEvents(wsCh)
	var sawTool, sawTurn bool
	for _, ev := range evs {
		if ev.Type == "voicebot.tool_call" {
			sawTool = true
		}
		if ev.Type == "voicebot.turn" {
			sawTurn = true
		}
	}
	if !sawTool || !sawTurn {
		t.Fatalf("expected voicebot.tool_call and voicebot.turn WS events, got %+v", evs)
	}

	// Verify Prometheus metrics exposition.
	var mb bytes.Buffer
	eng.WriteMetrics(&mb)
	metricsText := mb.String()
	for _, want := range []string{
		"cc_voicebot_sessions_active 1",
		"cc_voicebot_turns_total 1",
		"cc_voicebot_tool_calls_total 1",
		"cc_voicebot_turn_latency_ms_count 1",
	} {
		if !strings.Contains(metricsText, want) {
			t.Fatalf("metrics missing %q:\n%s", want, metricsText)
		}
	}
}

func TestEngineBargeInCancelsInFlightTurnAndCallsBotInterrupt(t *testing.T) {
	st := openVoicebotTestStore(t)
	ctx := context.Background()
	h := hub.New()
	wsCh, unsub := h.Register(11, 1)
	defer unsub()

	bot := &store.Voicebot{
		TenantID:       1,
		Code:           "barge_bot",
		Name:           "Barge Bot",
		BargeInEnabled: true,
		MaxTurns:       10,
		Enabled:        true,
	}
	if err := st.CreateVoicebot(ctx, bot); err != nil {
		t.Fatalf("create bot: %v", err)
	}

	turnStarted := make(chan struct{})
	turnCanceled := make(chan time.Duration, 1)
	bargeStart := make(chan time.Time, 1)

	comp := &stubCompleter{
		fn: func(turnCtx context.Context, req CompleteRequest, cb StreamCallbacks) (*CompleteResult, error) {
			if strings.Contains(req.Messages[len(req.Messages)-1].Content, "慢速回复") {
				close(turnStarted)
				<-turnCtx.Done()
				t0 := <-bargeStart
				turnCanceled <- time.Since(t0)
				return nil, turnCtx.Err()
			}
			return &CompleteResult{Content: "好的，已收到您打断后的问题。"}, nil
		},
	}

	fs := &fakeFSBotClient{enabled: true}
	eng := NewEngine(EngineConfig{
		Store: st,
		FS:    fs,
		Hub:   h,
		Agent: comp,
	})
	if _, err := eng.StartSession(ctx, 1, "call-barge-1", "13900001111", bot.ID); err != nil {
		t.Fatalf("StartSession: %v", err)
	}

	turnDone := make(chan error, 1)
	go func() {
		_, err := eng.ProcessTurn(ctx, 1, "call-barge-1", "请给我一个慢速回复")
		turnDone <- err
	}()

	<-turnStarted
	startAt := time.Now()
	bargeStart <- startAt
	// Simulate partial customer speech arriving via voicegw -> immediate barge-in (<50ms).
	eng.OnLiveTranscript(ctx, 1, "call-barge-1", "customer", "等一下", false)

	cancelLatency := <-turnCanceled
	if cancelLatency > 200*time.Millisecond {
		t.Fatalf("barge-in cancel took too long: %v", cancelLatency)
	}
	if err := <-turnDone; !errors.Is(err, ErrTurnInterrupted) {
		t.Fatalf("ProcessTurn err = %v, want ErrTurnInterrupted", err)
	}

	fs.mu.Lock()
	interruptCount := len(fs.interrupts)
	fs.mu.Unlock()
	if interruptCount != 1 {
		t.Fatalf("BotInterrupt count = %d, want 1", interruptCount)
	}

	// Next finalized customer turn should succeed and record BargeIn=true.
	nextRes, err := eng.ProcessTurn(ctx, 1, "call-barge-1", "我只想查余额")
	if err != nil {
		t.Fatalf("follow-up ProcessTurn: %v", err)
	}
	if nextRes.Session.BargeInCount != 1 {
		t.Fatalf("BargeInCount = %d, want 1", nextRes.Session.BargeInCount)
	}
	var sawBargeTurn bool
	for _, tr := range nextRes.Session.Turns {
		if tr.Text == "我只想查余额" && tr.BargeIn {
			sawBargeTurn = true
		}
	}
	if !sawBargeTurn {
		t.Fatalf("expected follow-up user turn to record barge_in=true: %+v", nextRes.Session.Turns)
	}

	evs := drainHubEvents(wsCh)
	var sawBargeWS bool
	for _, ev := range evs {
		if ev.Type == "voicebot.barge_in" {
			sawBargeWS = true
		}
	}
	if !sawBargeWS {
		t.Fatalf("expected voicebot.barge_in WS event, got %+v", evs)
	}
}

func TestEngineKeywordAndMaxTurnsAutoHandoffToACDAndTicket(t *testing.T) {
	st := openVoicebotTestStore(t)
	ctx := context.Background()
	h := hub.New()
	wsCh, unsub := h.Register(11, 1)
	defer unsub()

	queue := &store.CCACDQueue{
		TenantID:  1,
		Name:      "Human VIP Queue",
		Code:      "human_vip",
		MOHPrompt: "local_stream://vip_moh",
		Enabled:   true,
	}
	if err := st.CreateACDQueue(ctx, queue); err != nil {
		t.Fatalf("create queue: %v", err)
	}

	bot := &store.Voicebot{
		TenantID:         1,
		Code:             "handoff_bot",
		Name:             "Handoff Bot",
		HandoffQueueID:   queue.ID,
		HandoffKeywords:  "VIP专线,specialist",
		MaxTurns:         2,
		AutoCreateTicket: true,
		BargeInEnabled:   true,
		Enabled:          true,
	}
	if err := st.CreateVoicebot(ctx, bot); err != nil {
		t.Fatalf("create bot: %v", err)
	}

	ticketSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"data": map[string]any{"id": 7788},
		})
	}))
	defer ticketSrv.Close()

	fs := &fakeFSBotClient{enabled: true}
	acdState := acd.NewMemoryStateBackend()
	acdEng := acd.NewEngine(acd.EngineConfig{
		Store: st,
		State: acdState,
		FS:    fs,
		Hub:   h,
	})
	comp := &stubCompleter{
		fn: func(_ context.Context, _ CompleteRequest, _ StreamCallbacks) (*CompleteResult, error) {
			return &CompleteResult{Content: "我可以帮您处理这个问题。"}, nil
		},
	}

	eng := NewEngine(EngineConfig{
		Store:  st,
		FS:     fs,
		Hub:    h,
		ACD:    acdEng,
		Agent:  comp,
		Ticket: NewTicketClient(ticketSrv.URL, ticketSrv.Client()),
	})

	// Case 1: Keyword-triggered handoff (default Chinese keyword "转人工")
	if _, err := eng.StartSession(ctx, 1, "call-kw-1", "13800138000", bot.ID); err != nil {
		t.Fatalf("StartSession kw: %v", err)
	}
	kwRes, err := eng.ProcessTurn(ctx, 1, "call-kw-1", "请帮我转人工客服")
	if err != nil {
		t.Fatalf("ProcessTurn kw: %v", err)
	}
	if !kwRes.HandedOff || kwRes.TicketID != 7788 || kwRes.QueueID != queue.ID || !kwRes.Enqueued {
		t.Fatalf("unexpected keyword handoff result: %+v", kwRes)
	}
	if kwRes.Session.Status != "handed_off" || kwRes.Session.TicketID != 7788 || !strings.Contains(kwRes.Session.HandoffReason, "keyword:") {
		t.Fatalf("unexpected persisted handoff session: %+v", kwRes.Session)
	}
	if eng.HasActiveSession(1, "call-kw-1") {
		t.Fatal("handed-off call must be removed from active sessions")
	}
	// Verify FS BotHandoff + ACD queue entry
	if len(fs.handoffs) != 1 || fs.handoffs[0].QueueID != queue.ID || fs.handoffs[0].MOHPath != "local_stream://vip_moh" {
		t.Fatalf("unexpected FS BotHandoff calls: %+v", fs.handoffs)
	}
	waiting, err := acdState.PeekCalls(ctx, 1, queue.ID, 10)
	if err != nil || len(waiting) != 1 || waiting[0].CallID != "call-kw-1" {
		t.Fatalf("expected call-kw-1 enqueued in ACD, got (%+v, %v)", waiting, err)
	}
	evs := drainHubEvents(wsCh)
	var sawHandoffWS bool
	for _, ev := range evs {
		if ev.Type == "voicebot.handoff" && ev.CallID == "call-kw-1" {
			sawHandoffWS = true
		}
	}
	if !sawHandoffWS {
		t.Fatalf("expected voicebot.handoff WS event, got %+v", evs)
	}

	// Case 2: MaxTurns=2 -> turns 1 and 2 reply normally, turn 3 triggers max_turns_reached handoff.
	if _, err := eng.StartSession(ctx, 1, "call-max-1", "13800138001", bot.ID); err != nil {
		t.Fatalf("StartSession max: %v", err)
	}
	if r1, err := eng.ProcessTurn(ctx, 1, "call-max-1", "第一个问题"); err != nil || r1.HandedOff {
		t.Fatalf("turn 1 = (%+v, %v), want normal reply", r1, err)
	}
	if r2, err := eng.ProcessTurn(ctx, 1, "call-max-1", "第二个问题"); err != nil || r2.HandedOff {
		t.Fatalf("turn 2 = (%+v, %v), want normal reply", r2, err)
	}
	r3, err := eng.ProcessTurn(ctx, 1, "call-max-1", "第三个问题")
	if err != nil || !r3.HandedOff || r3.Session.HandoffReason != "max_turns_reached" {
		t.Fatalf("turn 3 = (%+v, %v), want max_turns_reached handoff", r3, err)
	}

	// Case 3: Ticket service unavailable does NOT fail handoff!
	brokenTicket := NewTicketClient("http://127.0.0.1:1", &http.Client{Timeout: 200 * time.Millisecond})
	engNoTicket := NewEngine(EngineConfig{
		Store:  st,
		FS:     fs,
		Hub:    h,
		ACD:    acdEng,
		Agent:  comp,
		Ticket: brokenTicket,
	})
	if _, err := engNoTicket.StartSession(ctx, 1, "call-noticket-1", "13800138002", bot.ID); err != nil {
		t.Fatalf("StartSession noticket: %v", err)
	}
	hRes, err := engNoTicket.Handoff(ctx, 1, "call-noticket-1", "customer_request", 0)
	if err != nil {
		t.Fatalf("Handoff should succeed even when ticket-service fails: %v", err)
	}
	if hRes.TicketID != 0 || !hRes.Enqueued || hRes.Session.Status != "handed_off" {
		t.Fatalf("unexpected graceful handoff result: %+v", hRes)
	}
}

func TestEngineTenantIsolationAndHangupCleanup(t *testing.T) {
	st := openVoicebotTestStore(t)
	ctx := context.Background()

	botT1 := &store.Voicebot{TenantID: 1, Code: "t1_bot", Name: "T1 Bot", Enabled: true}
	if err := st.CreateVoicebot(ctx, botT1); err != nil {
		t.Fatalf("create bot t1: %v", err)
	}
	eng := NewEngine(EngineConfig{Store: st, MaxSessions: 1})

	if _, err := eng.StartSession(ctx, 1, "call-iso-1", "13800001111", botT1.ID); err != nil {
		t.Fatalf("StartSession t1: %v", err)
	}
	// MaxSessions=1 blocks new call
	if _, err := eng.StartSession(ctx, 1, "call-iso-2", "13800002222", botT1.ID); !errors.Is(err, ErrMaxSessionsReached) {
		t.Fatalf("expected ErrMaxSessionsReached, got %v", err)
	}
	// Tenant 2 cannot touch tenant 1's active call
	if _, err := eng.ProcessTurn(ctx, 2, "call-iso-1", "hijack"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("tenant 2 ProcessTurn err = %v, want ErrSessionNotFound", err)
	}
	if _, err := eng.Handoff(ctx, 2, "call-iso-1", "hijack", 0); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("tenant 2 Handoff err = %v, want ErrSessionNotFound", err)
	}
	if _, err := eng.StopSession(ctx, 2, "call-iso-1", "hijack"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("tenant 2 StopSession err = %v, want ErrSessionNotFound", err)
	}

	// Call hangup cleans up active session cleanly
	eng.OnCallHangup(ctx, 1, "call-iso-1")
	if eng.ActiveCount() != 0 {
		t.Fatalf("ActiveCount = %d, want 0 after hangup", eng.ActiveCount())
	}
	sess, err := st.GetVoicebotSessionByCallID(ctx, 1, "call-iso-1")
	if err != nil || sess.Status != "completed" || sess.EndedAt == nil {
		t.Fatalf("session after hangup = (%+v, %v)", sess, err)
	}
}
