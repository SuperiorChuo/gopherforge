package voicebot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/cc/internal/acd"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
)

const (
	defaultMaxSessions    = 256
	defaultTurnTimeout    = 45 * time.Second
	bargeInDebounceWindow = 200 * time.Millisecond
	maxHistoryMessages    = 24
	fallbackNoAIReply     = "AI voicebot model is not configured yet. Please say human or agent to connect to a live specialist."
	defaultHandoffReply   = "正在为您转接人工客服，请稍候。"
)

var (
	// ErrMaxSessionsReached is returned when active voicebot sessions reach MaxSessions.
	ErrMaxSessionsReached = errors.New("voicebot max concurrent sessions reached")
	// ErrSessionNotFound is returned when a call has no active voicebot session for the tenant.
	ErrSessionNotFound = errors.New("voicebot session not found")
	// ErrSessionInactive is returned when trying to send a turn to a finished/handed-off session.
	ErrSessionInactive = errors.New("voicebot session is not active")
	// ErrBotDisabled is returned when starting a session for a disabled voicebot.
	ErrBotDisabled = errors.New("voicebot is disabled")
	// ErrTurnInterrupted indicates the current turn was preempted by customer barge-in.
	ErrTurnInterrupted = errors.New("voicebot turn interrupted by barge-in")
)

var defaultHandoffKeywordList = []string{
	"转人工",
	"人工客服",
	"人工服务",
	"人工",
	"找客服",
	"人工坐席",
	"agent",
	"human",
	"operator",
	"representative",
}

// FSBotClient abstracts freeswitch-cc control-api primitives used by the Voicebot Engine.
type FSBotClient interface {
	Enabled() bool
	StartAudioStream(ctx context.Context, callUUID string, req fsclient.AudioStreamStartRequest) (map[string]any, error)
	StopAudioStream(ctx context.Context, callUUID string) (map[string]any, error)
	BotSpeak(ctx context.Context, callUUID string, req fsclient.BotSpeakRequest) (*fsclient.BotSpeakResponse, error)
	BotInterrupt(ctx context.Context, callUUID string, all bool) error
	BotHandoff(ctx context.Context, callUUID string, req fsclient.BotHandoffRequest) (*fsclient.BotHandoffResponse, error)
}

// ACDEnqueuer abstracts Phase 2 distributed ACD enqueueing for seamless bot->human handoff.
type ACDEnqueuer interface {
	Enqueue(ctx context.Context, in acd.EnqueueInput) (*acd.EnqueueResult, error)
}

// EngineConfig wires dependencies for the stateful per-call Voicebot Runtime Manager.
type EngineConfig struct {
	Store       *store.Store
	FS          FSBotClient
	Hub         *hub.Hub
	ACD         ACDEnqueuer
	Agent       BotCompleter
	TTS         TTSSynthesizer
	Ticket      TicketCreator
	MaxSessions int
	TurnTimeout time.Duration
	NowFn       func() time.Time
}

// TurnResult is returned after processing one customer utterance.
type TurnResult struct {
	Session     *store.VoicebotSession   `json:"session"`
	Reply       string                   `json:"reply"`
	ToolCalls   []store.VoicebotToolCall `json:"tool_calls"`
	HandedOff   bool                     `json:"handed_off"`
	Interrupted bool                     `json:"interrupted,omitempty"`
	TicketID    uint64                   `json:"ticket_id,omitempty"`
	QueueID     uint64                   `json:"queue_id,omitempty"`
	Enqueued    bool                     `json:"enqueued,omitempty"`
}

// HandoffResult is returned after handing a call off to ACD + optional Ticket creation.
type HandoffResult struct {
	Session  *store.VoicebotSession `json:"session"`
	TicketID uint64                 `json:"ticket_id"`
	QueueID  uint64                 `json:"queue_id"`
	Enqueued bool                   `json:"enqueued"`
}

// ActiveSession holds per-call runtime state for an active AI voicebot session.
type ActiveSession struct {
	TenantID     uint64
	CallID       string
	CallerNumber string
	Bot          store.Voicebot
	SessionID    uint64

	// turnMu serializes ProcessTurn/Handoff/StopSession per call.
	// Barge-in NEVER acquires turnMu so it can cancel an in-flight turn in <1ms.
	turnMu sync.Mutex

	mu             sync.Mutex
	status         string
	turns          []store.VoicebotTurn
	toolCalls      []store.VoicebotToolCall
	turnCount      int
	bargeInCount   int
	speaking       bool
	speakingUntil  time.Time
	turnCancel     context.CancelFunc
	turnSeq        uint64
	lastBargeInAt  time.Time
	pendingBargeIn bool
}

// Engine manages bounded concurrent per-call AI voicebot sessions.
type Engine struct {
	store       *store.Store
	fs          FSBotClient
	hub         *hub.Hub
	acd         ACDEnqueuer
	agent       BotCompleter
	tts         TTSSynthesizer
	ticket      TicketCreator
	maxSessions int
	turnTimeout time.Duration
	nowFn       func() time.Time

	mu       sync.RWMutex
	sessions map[string]*ActiveSession
	asyncWG  sync.WaitGroup

	sessionsStarted    atomic.Uint64
	turnsTotal         atomic.Uint64
	bargeInsTotal      atomic.Uint64
	toolCallsTotal     atomic.Uint64
	handoffsTotal      atomic.Uint64
	turnLatencyMSSum   atomic.Uint64
	turnLatencyMSCount atomic.Uint64
}

// NewEngine constructs a stateful Voicebot Runtime Engine.
func NewEngine(cfg EngineConfig) *Engine {
	maxSess := cfg.MaxSessions
	if maxSess <= 0 {
		maxSess = defaultMaxSessions
	}
	turnTimeout := cfg.TurnTimeout
	if turnTimeout <= 0 {
		turnTimeout = defaultTurnTimeout
	}
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Engine{
		store:       cfg.Store,
		fs:          cfg.FS,
		hub:         cfg.Hub,
		acd:         cfg.ACD,
		agent:       cfg.Agent,
		tts:         cfg.TTS,
		ticket:      cfg.Ticket,
		maxSessions: maxSess,
		turnTimeout: turnTimeout,
		nowFn:       nowFn,
		sessions:    make(map[string]*ActiveSession),
	}
}

// ActiveCount returns the number of currently active in-memory voicebot sessions.
func (e *Engine) ActiveCount() int {
	if e == nil {
		return 0
	}
	e.mu.RLock()
	n := len(e.sessions)
	e.mu.RUnlock()
	return n
}

// HasActiveSession reports whether callUUID has an active voicebot session in tenantID (or any tenant when tenantID==0).
func (e *Engine) HasActiveSession(tenantID uint64, callUUID string) bool {
	if e == nil || strings.TrimSpace(callUUID) == "" {
		return false
	}
	e.mu.RLock()
	sess := e.sessions[strings.TrimSpace(callUUID)]
	e.mu.RUnlock()
	if sess == nil {
		return false
	}
	if tenantID > 0 && sess.TenantID != tenantID {
		return false
	}
	return true
}

// HasActiveSessionOtherTenant reports whether callUUID is currently active under a different tenant.
func (e *Engine) HasActiveSessionOtherTenant(tenantID uint64, callUUID string) bool {
	if e == nil || tenantID == 0 || strings.TrimSpace(callUUID) == "" {
		return false
	}
	e.mu.RLock()
	sess := e.sessions[strings.TrimSpace(callUUID)]
	e.mu.RUnlock()
	return sess != nil && sess.TenantID != tenantID
}

// CloseAll cancels all in-flight turns and waits for background transcript workers during shutdown.
func (e *Engine) CloseAll() {
	if e == nil {
		return
	}
	e.mu.Lock()
	active := make([]*ActiveSession, 0, len(e.sessions))
	for _, s := range e.sessions {
		active = append(active, s)
	}
	e.sessions = make(map[string]*ActiveSession)
	e.mu.Unlock()

	for _, s := range active {
		s.cancelActiveTurn()
	}
	e.asyncWG.Wait()
}

// WriteMetrics renders Prometheus exposition metrics for the Voicebot Engine.
func (e *Engine) WriteMetrics(w io.Writer) {
	if e == nil || w == nil {
		return
	}
	_, _ = fmt.Fprintf(w, "# HELP cc_voicebot_sessions_active Active AI voicebot sessions.\n# TYPE cc_voicebot_sessions_active gauge\ncc_voicebot_sessions_active %d\n", e.ActiveCount())
	_, _ = fmt.Fprintf(w, "# HELP cc_voicebot_sessions_total Total AI voicebot sessions started.\n# TYPE cc_voicebot_sessions_total counter\ncc_voicebot_sessions_total %d\n", e.sessionsStarted.Load())
	_, _ = fmt.Fprintf(w, "# HELP cc_voicebot_turns_total Total AI voicebot turns processed.\n# TYPE cc_voicebot_turns_total counter\ncc_voicebot_turns_total %d\n", e.turnsTotal.Load())
	_, _ = fmt.Fprintf(w, "# HELP cc_voicebot_barge_ins_total Total customer barge-in interruptions.\n# TYPE cc_voicebot_barge_ins_total counter\ncc_voicebot_barge_ins_total %d\n", e.bargeInsTotal.Load())
	_, _ = fmt.Fprintf(w, "# HELP cc_voicebot_tool_calls_total Total Agent Kernel tool calls executed by voicebots.\n# TYPE cc_voicebot_tool_calls_total counter\ncc_voicebot_tool_calls_total %d\n", e.toolCallsTotal.Load())
	_, _ = fmt.Fprintf(w, "# HELP cc_voicebot_handoffs_total Total AI voicebot calls handed off to ACD.\n# TYPE cc_voicebot_handoffs_total counter\ncc_voicebot_handoffs_total %d\n", e.handoffsTotal.Load())
	_, _ = fmt.Fprintf(w, "# HELP cc_voicebot_turn_latency_ms_sum Sum of AI voicebot turn latencies in milliseconds.\n# TYPE cc_voicebot_turn_latency_ms_sum counter\ncc_voicebot_turn_latency_ms_sum %d\n", e.turnLatencyMSSum.Load())
	_, _ = fmt.Fprintf(w, "# HELP cc_voicebot_turn_latency_ms_count Count of AI voicebot turn latency observations.\n# TYPE cc_voicebot_turn_latency_ms_count counter\ncc_voicebot_turn_latency_ms_count %d\n", e.turnLatencyMSCount.Load())
}

// StartSession starts an AI voicebot session for callUUID, persists the DB row, optionally
// starts FreeSWITCH mod_audio_stream in mode=bot, and plays the bot greeting via TTS -> BotSpeak.
func (e *Engine) StartSession(ctx context.Context, tenantID uint64, callUUID, callerNumber string, botID uint64) (*store.VoicebotSession, error) {
	if e == nil || e.store == nil {
		return nil, errors.New("voicebot engine not initialized")
	}
	callUUID = strings.TrimSpace(callUUID)
	if callUUID == "" {
		return nil, errors.New("call_id is required")
	}
	if botID == 0 {
		return nil, errors.New("bot_id is required")
	}

	bot, err := e.store.GetVoicebot(ctx, tenantID, botID)
	if err != nil {
		return nil, err
	}
	if !bot.Enabled {
		return nil, ErrBotDisabled
	}

	callerNumber = strings.TrimSpace(callerNumber)
	if callerNumber == "" {
		if call, cerr := e.store.GetCall(ctx, tenantID, callUUID); cerr == nil && call != nil {
			if strings.EqualFold(call.Direction, "outbound") && call.Callee != "" {
				callerNumber = call.Callee
			} else {
				callerNumber = call.Caller
			}
		}
	}

	// Enforce capacity bound; allow replacing an existing session on the same callUUID within the same tenant.
	e.mu.Lock()
	prev := e.sessions[callUUID]
	if prev != nil && prev.TenantID != tenantID {
		e.mu.Unlock()
		return nil, ErrSessionNotFound
	}
	if prev == nil && len(e.sessions) >= e.maxSessions {
		e.mu.Unlock()
		return nil, ErrMaxSessionsReached
	}
	e.mu.Unlock()

	if prev != nil {
		_, _ = e.StopSession(ctx, tenantID, callUUID, "replaced")
	}

	now := e.nowFn().UTC()
	var initTurns []store.VoicebotTurn
	if greeting := strings.TrimSpace(bot.Greeting); greeting != "" {
		initTurns = append(initTurns, store.VoicebotTurn{
			Role:      "assistant",
			Text:      greeting,
			Timestamp: now.Format(time.RFC3339),
		})
	} else {
		initTurns = []store.VoicebotTurn{}
	}

	dbSess := &store.VoicebotSession{
		TenantID:     tenantID,
		CallID:       callUUID,
		BotID:        bot.ID,
		BotName:      bot.Name,
		AgentID:      bot.AgentID,
		CallerNumber: callerNumber,
		Status:       "active",
		TurnCount:    0,
		BargeInCount: 0,
		ToolCalls:    []store.VoicebotToolCall{},
		Turns:        initTurns,
		StartedAt:    now,
	}
	if err := e.store.CreateVoicebotSession(ctx, dbSess); err != nil {
		return nil, err
	}

	active := &ActiveSession{
		TenantID:     tenantID,
		CallID:       callUUID,
		CallerNumber: callerNumber,
		Bot:          *bot,
		SessionID:    dbSess.ID,
		status:       "active",
		turns:        cloneTurns(initTurns),
		toolCalls:    []store.VoicebotToolCall{},
	}

	e.mu.Lock()
	e.sessions[callUUID] = active
	e.mu.Unlock()
	e.sessionsStarted.Add(1)

	if e.fs != nil && e.fs.Enabled() {
		if _, err := e.fs.StartAudioStream(ctx, callUUID, fsclient.AudioStreamStartRequest{
			Mode:       "bot",
			MixType:    "mono",
			SampleRate: "8k",
			TenantID:   tenantID,
			Caller:     callerNumber,
		}); err != nil {
			log.Printf("voicebot start audio-stream call=%s bot=%d: %v", callUUID, bot.ID, err)
		}
	}

	if greeting := strings.TrimSpace(bot.Greeting); greeting != "" {
		speakCtx, speakCancel := context.WithTimeout(ctx, e.turnTimeout)
		seq := active.beginSpeaking(speakCancel)
		_ = e.speakText(speakCtx, active, greeting, true)
		speakCancel()
		active.endSpeaking(seq)
	}

	return dbSess, nil
}

// OnCustomerAudioActivity is invoked by voicegw on customer VAD/PCM speech onset for <50ms barge-in.
func (e *Engine) OnCustomerAudioActivity(callUUID string) {
	if e == nil {
		return
	}
	sess := e.lookupActive(callUUID)
	if sess == nil || !sess.Bot.BargeInEnabled {
		return
	}
	e.handleBargeIn(context.Background(), sess, "")
}

// OnLiveTranscript hooks into Phase 1 voicegw transcript events.
// Partial or final customer speech triggers immediate barge-in if the bot is speaking;
// finalized customer speech executes ProcessTurn asynchronously so ASR consumers never block.
func (e *Engine) OnLiveTranscript(ctx context.Context, tenantID uint64, callUUID, speaker, text string, isFinal bool) {
	if e == nil {
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if strings.EqualFold(strings.TrimSpace(speaker), "agent") {
		return
	}
	sess := e.lookupActive(callUUID)
	if sess == nil {
		return
	}
	if tenantID > 0 && sess.TenantID != tenantID {
		return
	}

	// <50ms barge-in on any partial or final customer utterance while bot is speaking.
	if sess.Bot.BargeInEnabled {
		e.handleBargeIn(ctx, sess, text)
	}
	if !isFinal {
		return
	}

	e.asyncWG.Add(1)
	go func(tid uint64, cid, utterance string) {
		defer e.asyncWG.Done()
		bgCtx, cancel := context.WithTimeout(context.Background(), e.turnTimeout)
		defer cancel()
		if _, err := e.ProcessTurn(bgCtx, tid, cid, utterance); err != nil &&
			!errors.Is(err, ErrTurnInterrupted) &&
			!errors.Is(err, ErrSessionNotFound) &&
			!errors.Is(err, ErrSessionInactive) {
			log.Printf("voicebot live turn call=%s: %v", cid, err)
		}
	}(sess.TenantID, sess.CallID, text)
}

// handleBargeIn cancels any in-flight LLM/TTS turn, invokes fsclient.BotInterrupt, persists
// the updated barge_in_count, and broadcasts voicebot.barge_in over Hub.
func (e *Engine) handleBargeIn(ctx context.Context, sess *ActiveSession, triggerText string) bool {
	if e == nil || sess == nil {
		return false
	}
	now := e.nowFn()

	sess.mu.Lock()
	if sess.status != "active" || !sess.Bot.BargeInEnabled {
		sess.mu.Unlock()
		return false
	}
	isSpeaking := sess.speaking || (!sess.speakingUntil.IsZero() && now.Before(sess.speakingUntil))
	if !isSpeaking {
		sess.mu.Unlock()
		return false
	}
	if !sess.lastBargeInAt.IsZero() && now.Sub(sess.lastBargeInAt) < bargeInDebounceWindow {
		sess.mu.Unlock()
		return false
	}
	cancel := sess.turnCancel
	sess.turnCancel = nil
	sess.speaking = false
	sess.speakingUntil = time.Time{}
	sess.lastBargeInAt = now
	sess.bargeInCount++
	sess.pendingBargeIn = true
	bargeInCount := sess.bargeInCount
	tenantID := sess.TenantID
	sessionID := sess.SessionID
	callID := sess.CallID
	botID := sess.Bot.ID
	botName := sess.Bot.Name
	caller := sess.CallerNumber
	sess.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	e.bargeInsTotal.Add(1)

	bgCtx, bgCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer bgCancel()
	if e.fs != nil && e.fs.Enabled() {
		if err := e.fs.BotInterrupt(bgCtx, callID, true); err != nil {
			log.Printf("voicebot barge-in interrupt call=%s: %v", callID, err)
		}
	}
	if e.store != nil && sessionID > 0 {
		if _, err := e.store.UpdateVoicebotSession(bgCtx, tenantID, sessionID, map[string]any{
			"barge_in_count": bargeInCount,
		}); err != nil {
			log.Printf("voicebot persist barge-in call=%s: %v", callID, err)
		}
	}
	if e.hub != nil {
		e.hub.BroadcastTenant(tenantID, hub.Event{
			Type:    "voicebot.barge_in",
			CallID:  callID,
			Caller:  caller,
			Text:    triggerText,
			Payload: map[string]any{
				"session_id":     sessionID,
				"call_id":        callID,
				"bot_id":         botID,
				"bot_name":       botName,
				"barge_in_count": bargeInCount,
				"trigger_text":   triggerText,
			},
			TS: now.UnixMilli(),
		})
	}
	_ = ctx
	return true
}

// ProcessTurn executes one finalized customer utterance through keyword/max_turns checks,
// streaming Agent Kernel LLM + tool calling, sentence-chunked TTS -> BotSpeak, and persistence.
func (e *Engine) ProcessTurn(ctx context.Context, tenantID uint64, callUUID, userText string) (*TurnResult, error) {
	if e == nil || e.store == nil {
		return nil, errors.New("voicebot engine not initialized")
	}
	callUUID = strings.TrimSpace(callUUID)
	userText = strings.TrimSpace(userText)
	if callUUID == "" {
		return nil, errors.New("call_id is required")
	}
	if userText == "" {
		return nil, errors.New("text is required")
	}

	sess, err := e.getOrReloadActiveSession(ctx, tenantID, callUUID)
	if err != nil {
		return nil, err
	}

	// If a previous turn is still speaking and barge-in is enabled, preempt it before taking turnMu.
	if sess.Bot.BargeInEnabled {
		e.handleBargeIn(ctx, sess, userText)
	}

	sess.turnMu.Lock()
	defer sess.turnMu.Unlock()

	sess.mu.Lock()
	if sess.status != "active" {
		sess.mu.Unlock()
		return nil, ErrSessionInactive
	}
	wasBargeIn := sess.pendingBargeIn
	sess.pendingBargeIn = false
	currentTurnCount := sess.turnCount
	now := e.nowFn().UTC()
	userTurn := store.VoicebotTurn{
		Role:      "user",
		Text:      userText,
		Timestamp: now.Format(time.RFC3339),
		BargeIn:   wasBargeIn,
	}
	sess.turns = append(sess.turns, userTurn)
	sess.mu.Unlock()

	// Check keyword escalation or max_turns ceiling before invoking LLM.
	if matchedKW := matchHandoffKeyword(userText, sess.Bot.HandoffKeywords); matchedKW != "" {
		e.turnsTotal.Add(1)
		sess.mu.Lock()
		sess.turnCount++
		sess.mu.Unlock()
		hRes, hErr := e.handoffLocked(ctx, sess, "keyword:"+matchedKW, 0)
		if hErr != nil {
			return nil, hErr
		}
		return &TurnResult{
			Session:   hRes.Session,
			Reply:     defaultHandoffReply,
			ToolCalls: nonNilToolCalls(hRes.Session.ToolCalls),
			HandedOff: true,
			TicketID:  hRes.TicketID,
			QueueID:   hRes.QueueID,
			Enqueued:  hRes.Enqueued,
		}, nil
	}
	if sess.Bot.MaxTurns > 0 && currentTurnCount >= sess.Bot.MaxTurns {
		e.turnsTotal.Add(1)
		sess.mu.Lock()
		sess.turnCount++
		sess.mu.Unlock()
		hRes, hErr := e.handoffLocked(ctx, sess, "max_turns_reached", 0)
		if hErr != nil {
			return nil, hErr
		}
		return &TurnResult{
			Session:   hRes.Session,
			Reply:     defaultHandoffReply,
			ToolCalls: nonNilToolCalls(hRes.Session.ToolCalls),
			HandedOff: true,
			TicketID:  hRes.TicketID,
			QueueID:   hRes.QueueID,
			Enqueued:  hRes.Enqueued,
		}, nil
	}

	turnStart := e.nowFn()
	turnCtx, turnCancel := context.WithTimeout(ctx, e.turnTimeout)
	defer turnCancel()
	seq := sess.beginSpeaking(turnCancel)
	defer sess.endSpeaking(seq)

	// Build bounded chat history from session turns.
	sess.mu.Lock()
	history := buildChatMessages(sess.turns, maxHistoryMessages)
	bot := sess.Bot
	sess.mu.Unlock()

	var (
		sentenceBuf   strings.Builder
		spokenAny     bool
		turnToolCalls []store.VoicebotToolCall
		replyText     string
		compErr       error
	)

	speakChunk := func(chunk string) {
		if turnCtx.Err() != nil {
			return
		}
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			return
		}
		firstChunk := !spokenAny
		spokenAny = true
		_ = e.speakText(turnCtx, sess, chunk, firstChunk)
	}

	if e.agent != nil && e.agent.Enabled() {
		var collPtr *uint64
		if bot.CollectionID > 0 {
			cID := bot.CollectionID
			collPtr = &cID
		}
		res, err := e.agent.Complete(turnCtx, CompleteRequest{
			TenantID:     sess.TenantID,
			AgentID:      bot.AgentID,
			ModelID:      bot.ModelID,
			System:       bot.SystemPrompt,
			Messages:     history,
			Stream:       true,
			EnableTools:  bot.EnableTools,
			CollectionID: collPtr,
		}, StreamCallbacks{
			OnDelta: func(delta string) error {
				if turnCtx.Err() != nil {
					return turnCtx.Err()
				}
				sentenceBuf.WriteString(delta)
				chunks, rem := SplitSentences(sentenceBuf.String(), false)
				sentenceBuf.Reset()
				sentenceBuf.WriteString(rem)
				for _, ch := range chunks {
					if turnCtx.Err() != nil {
						return turnCtx.Err()
					}
					speakChunk(ch)
				}
				return nil
			},
			OnToolCall: func(tc ToolCallEvent) {
				e.broadcastToolCall(sess, tc)
			},
			OnToolResult: func(tc ToolCallEvent) {
				e.toolCallsTotal.Add(1)
				record := toStoreToolCall(tc)
				turnToolCalls = mergeStoreToolCall(turnToolCalls, record)
				e.broadcastToolCall(sess, tc)
			},
		})
		compErr = err
		if err == nil && res != nil {
			replyText = strings.TrimSpace(res.Content)
			if len(res.ToolCalls) > 0 {
				for _, tc := range res.ToolCalls {
					rec := toStoreToolCall(tc)
					if !containsToolCall(turnToolCalls, rec) {
						e.toolCallsTotal.Add(1)
					}
					turnToolCalls = mergeStoreToolCall(turnToolCalls, rec)
				}
			}
			// Flush remaining buffered text to TTS.
			if turnCtx.Err() == nil {
				chunks, _ := SplitSentences(sentenceBuf.String(), true)
				for _, ch := range chunks {
					if turnCtx.Err() != nil {
						break
					}
					speakChunk(ch)
				}
			}
		}
	} else {
		replyText = fallbackNoAIReply
		speakChunk(replyText)
	}

	latencyMS := e.nowFn().Sub(turnStart).Milliseconds()
	if latencyMS < 0 {
		latencyMS = 0
	}
	e.turnsTotal.Add(1)
	e.turnLatencyMSSum.Add(uint64(latencyMS))
	e.turnLatencyMSCount.Add(1)

	interrupted := errors.Is(compErr, context.Canceled) || (turnCtx.Err() != nil && ctx.Err() == nil)
	if compErr != nil && !interrupted {
		return nil, compErr
	}

	replyTime := e.nowFn().UTC()
	sess.mu.Lock()
	sess.turnCount++
	if replyText != "" && !interrupted {
		sess.turns = append(sess.turns, store.VoicebotTurn{
			Role:      "assistant",
			Text:      replyText,
			Timestamp: replyTime.Format(time.RFC3339),
		})
	}
	if len(turnToolCalls) > 0 {
		sess.toolCalls = append(sess.toolCalls, turnToolCalls...)
	}
	turnsSnap := cloneTurns(sess.turns)
	toolsSnap := cloneToolCalls(sess.toolCalls)
	turnCount := sess.turnCount
	bargeInCount := sess.bargeInCount
	sess.mu.Unlock()

	turnsJSON, _ := json.Marshal(turnsSnap)
	toolsJSON, _ := json.Marshal(toolsSnap)
	updatedSess, err := e.store.UpdateVoicebotSession(context.Background(), sess.TenantID, sess.SessionID, map[string]any{
		"turn_count":      turnCount,
		"barge_in_count":  bargeInCount,
		"turns_json":      string(turnsJSON),
		"tool_calls_json": string(toolsJSON),
	})
	if err != nil {
		return nil, err
	}

	if e.hub != nil {
		e.hub.BroadcastTenant(sess.TenantID, hub.Event{
			Type:   "voicebot.turn",
			CallID: sess.CallID,
			Caller: sess.CallerNumber,
			Text:   replyText,
			Payload: map[string]any{
				"session_id":     sess.SessionID,
				"call_id":        sess.CallID,
				"bot_id":         sess.Bot.ID,
				"bot_name":       sess.Bot.Name,
				"user_text":      userText,
				"reply":          replyText,
				"turn_count":     turnCount,
				"barge_in_count": bargeInCount,
				"tool_calls":     nonNilToolCalls(turnToolCalls),
				"interrupted":    interrupted,
				"latency_ms":     latencyMS,
			},
			TS: replyTime.UnixMilli(),
		})
	}

	if interrupted {
		return &TurnResult{
			Session:     updatedSess,
			Reply:       replyText,
			ToolCalls:   nonNilToolCalls(turnToolCalls),
			Interrupted: true,
		}, ErrTurnInterrupted
	}

	return &TurnResult{
		Session:   updatedSess,
		Reply:     replyText,
		ToolCalls: nonNilToolCalls(turnToolCalls),
		HandedOff: false,
	}, nil
}

// Handoff stops active bot speech, generates a concise summary, optionally creates a handoff ticket,
// transfers the call via FreeSWITCH BotHandoff, enqueues it into Phase 2 ACD, and broadcasts voicebot.handoff.
func (e *Engine) Handoff(ctx context.Context, tenantID uint64, callUUID, reason string, overrideQueueID uint64) (*HandoffResult, error) {
	if e == nil || e.store == nil {
		return nil, errors.New("voicebot engine not initialized")
	}
	callUUID = strings.TrimSpace(callUUID)
	if callUUID == "" {
		return nil, errors.New("call_id is required")
	}
	sess, err := e.getOrReloadActiveSession(ctx, tenantID, callUUID)
	if err != nil {
		return nil, err
	}
	// Preempt any running turn immediately so turnMu acquisition does not wait for LLM completion.
	sess.cancelActiveTurn()

	sess.turnMu.Lock()
	defer sess.turnMu.Unlock()
	return e.handoffLocked(ctx, sess, reason, overrideQueueID)
}

func (e *Engine) handoffLocked(ctx context.Context, sess *ActiveSession, reason string, overrideQueueID uint64) (*HandoffResult, error) {
	sess.cancelActiveTurn()

	sess.mu.Lock()
	if sess.status == "handed_off" {
		sessID := sess.SessionID
		tid := sess.TenantID
		sess.mu.Unlock()
		existing, err := e.store.GetVoicebotSession(ctx, tid, sessID)
		if err != nil {
			return nil, err
		}
		return &HandoffResult{
			Session:  existing,
			TicketID: existing.TicketID,
			QueueID:  existing.HandoffQueueID,
		}, nil
	}
	bot := sess.Bot
	turnsSnap := cloneTurns(sess.turns)
	toolsSnap := cloneToolCalls(sess.toolCalls)
	turnCount := sess.turnCount
	bargeInCount := sess.bargeInCount
	caller := sess.CallerNumber
	callID := sess.CallID
	tenantID := sess.TenantID
	sessionID := sess.SessionID
	sess.status = "handed_off"
	sess.mu.Unlock()

	queueID := bot.HandoffQueueID
	if overrideQueueID > 0 {
		queueID = overrideQueueID
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "manual_handoff"
	}
	reason = store.TruncateRunes(reason, 128)

	summary := buildSessionSummary(bot.Name, reason, turnsSnap, toolsSnap)

	if e.fs != nil && e.fs.Enabled() {
		intCtx, intCancel := context.WithTimeout(ctx, 2*time.Second)
		_ = e.fs.BotInterrupt(intCtx, callID, true)
		intCancel()
	}

	var ticketID uint64
	if bot.AutoCreateTicket && e.ticket != nil && e.ticket.Enabled() {
		title := fmt.Sprintf("[AI Voicebot] %s - %s", bot.Name, firstNonEmptyStr(caller, callID))
		desc := buildTicketDescription(callID, caller, bot.Name, reason, summary, turnsSnap, toolsSnap)
		tid, err := e.ticket.CreateHandoffTicket(ctx, TicketCreateRequest{
			TenantID:     tenantID,
			Title:        store.TruncateRunes(title, 200),
			Description:  desc,
			Priority:     "normal",
			Category:     "voicebot_handoff",
			Tags:         []string{"ai-voicebot", "handoff"},
			Source:       "cc_voicebot",
			ContactPhone: caller,
		})
		if err != nil {
			log.Printf("voicebot handoff auto-ticket failed call=%s bot=%d: %v", callID, bot.ID, err)
		} else {
			ticketID = tid
		}
	}

	var mohPath string
	if queueID > 0 && e.store != nil {
		if q, qErr := e.store.GetACDQueue(ctx, tenantID, queueID); qErr == nil && q != nil {
			mohPath = q.MOHPrompt
		}
	}

	if e.fs != nil && e.fs.Enabled() {
		if _, err := e.fs.BotHandoff(ctx, callID, fsclient.BotHandoffRequest{
			QueueID: queueID,
			MOHPath: mohPath,
			Reason:  reason,
		}); err != nil {
			log.Printf("voicebot fs bot-handoff call=%s queue=%d: %v", callID, queueID, err)
		}
	}

	enqueued := false
	if e.acd != nil && queueID > 0 {
		if _, err := e.acd.Enqueue(ctx, acd.EnqueueInput{
			TenantID:     tenantID,
			CallID:       callID,
			QueueID:      queueID,
			CallerNumber: caller,
			Priority:     10,
		}); err != nil {
			log.Printf("voicebot acd enqueue call=%s queue=%d: %v", callID, queueID, err)
		} else {
			enqueued = true
		}
	}

	now := e.nowFn().UTC()
	turnsJSON, _ := json.Marshal(turnsSnap)
	toolsJSON, _ := json.Marshal(toolsSnap)
	updatedSess, err := e.store.UpdateVoicebotSession(context.Background(), tenantID, sessionID, map[string]any{
		"status":           "handed_off",
		"turn_count":       turnCount,
		"barge_in_count":   bargeInCount,
		"turns_json":       string(turnsJSON),
		"tool_calls_json":  string(toolsJSON),
		"summary":          summary,
		"handoff_reason":   reason,
		"handoff_queue_id": queueID,
		"ticket_id":        ticketID,
		"ended_at":         now,
	})
	if err != nil {
		return nil, err
	}

	e.removeActive(callID, sess)
	e.handoffsTotal.Add(1)

	if e.hub != nil {
		e.hub.BroadcastTenant(tenantID, hub.Event{
			Type:   "voicebot.handoff",
			CallID: callID,
			Caller: caller,
			Text:   summary,
			Payload: map[string]any{
				"session_id":       sessionID,
				"call_id":          callID,
				"bot_id":           bot.ID,
				"bot_name":         bot.Name,
				"caller_number":    caller,
				"handoff_reason":   reason,
				"handoff_queue_id": queueID,
				"queue_id":         queueID,
				"ticket_id":        ticketID,
				"summary":          summary,
				"tool_calls":       nonNilToolCalls(toolsSnap),
				"turns":            nonNilTurns(turnsSnap),
				"turn_count":       turnCount,
				"barge_in_count":   bargeInCount,
				"enqueued":         enqueued,
			},
			TS: now.UnixMilli(),
		})
	}

	return &HandoffResult{
		Session:  updatedSess,
		TicketID: ticketID,
		QueueID:  queueID,
		Enqueued: enqueued,
	}, nil
}

// StopSession terminates an active voicebot session on manual stop or call hangup.
func (e *Engine) StopSession(ctx context.Context, tenantID uint64, callUUID, reason string) (*store.VoicebotSession, error) {
	if e == nil || e.store == nil {
		return nil, errors.New("voicebot engine not initialized")
	}
	callUUID = strings.TrimSpace(callUUID)
	if callUUID == "" {
		return nil, errors.New("call_id is required")
	}

	sess := e.lookupActive(callUUID)
	if sess != nil && tenantID > 0 && sess.TenantID != tenantID {
		return nil, ErrSessionNotFound
	}
	if sess == nil {
		dbSess, err := e.store.GetVoicebotSessionByCallID(ctx, tenantID, callUUID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrSessionNotFound
			}
			return nil, err
		}
		if dbSess.Status != "active" {
			return dbSess, nil
		}
		now := e.nowFn().UTC()
		updates := map[string]any{
			"status":   "completed",
			"ended_at": now,
		}
		if strings.TrimSpace(dbSess.Summary) == "" {
			updates["summary"] = buildSessionSummary(dbSess.BotName, firstNonEmptyStr(reason, "completed"), dbSess.Turns, dbSess.ToolCalls)
		}
		return e.store.UpdateVoicebotSession(ctx, tenantID, dbSess.ID, updates)
	}

	sess.cancelActiveTurn()
	sess.turnMu.Lock()
	defer sess.turnMu.Unlock()

	sess.mu.Lock()
	alreadyFinal := sess.status != "active"
	turnsSnap := cloneTurns(sess.turns)
	toolsSnap := cloneToolCalls(sess.toolCalls)
	turnCount := sess.turnCount
	bargeInCount := sess.bargeInCount
	botName := sess.Bot.Name
	sessionID := sess.SessionID
	tid := sess.TenantID
	if !alreadyFinal {
		sess.status = "completed"
	}
	sess.mu.Unlock()

	e.removeActive(callUUID, sess)

	if e.fs != nil && e.fs.Enabled() {
		intCtx, intCancel := context.WithTimeout(ctx, 2*time.Second)
		_ = e.fs.BotInterrupt(intCtx, callUUID, true)
		intCancel()
	}

	if alreadyFinal {
		return e.store.GetVoicebotSession(ctx, tid, sessionID)
	}

	now := e.nowFn().UTC()
	turnsJSON, _ := json.Marshal(turnsSnap)
	toolsJSON, _ := json.Marshal(toolsSnap)
	summary := buildSessionSummary(botName, firstNonEmptyStr(reason, "completed"), turnsSnap, toolsSnap)
	return e.store.UpdateVoicebotSession(context.Background(), tid, sessionID, map[string]any{
		"status":          "completed",
		"turn_count":      turnCount,
		"barge_in_count":  bargeInCount,
		"turns_json":      string(turnsJSON),
		"tool_calls_json": string(toolsJSON),
		"summary":         summary,
		"ended_at":        now,
	})
}

// OnCallHangup cleans up any active voicebot session when FreeSWITCH reports call.hangup.
func (e *Engine) OnCallHangup(ctx context.Context, tenantID uint64, callUUID string) {
	if e == nil || strings.TrimSpace(callUUID) == "" {
		return
	}
	sess := e.lookupActive(callUUID)
	if sess == nil {
		return
	}
	if tenantID == 0 {
		tenantID = sess.TenantID
	}
	if _, err := e.StopSession(ctx, tenantID, callUUID, "call_hangup"); err != nil && !errors.Is(err, ErrSessionNotFound) {
		log.Printf("voicebot hangup cleanup call=%s: %v", callUUID, err)
	}
}

// ---------- internal helpers ----------

func (e *Engine) lookupActive(callUUID string) *ActiveSession {
	e.mu.RLock()
	sess := e.sessions[strings.TrimSpace(callUUID)]
	e.mu.RUnlock()
	return sess
}

func (e *Engine) removeActive(callUUID string, expected *ActiveSession) {
	e.mu.Lock()
	if cur, ok := e.sessions[callUUID]; ok && (expected == nil || cur == expected) {
		delete(e.sessions, callUUID)
	}
	e.mu.Unlock()
}

func (e *Engine) getOrReloadActiveSession(ctx context.Context, tenantID uint64, callUUID string) (*ActiveSession, error) {
	if sess := e.lookupActive(callUUID); sess != nil {
		if tenantID > 0 && sess.TenantID != tenantID {
			return nil, ErrSessionNotFound
		}
		return sess, nil
	}
	dbSess, err := e.store.GetVoicebotSessionByCallID(ctx, tenantID, callUUID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}
	if dbSess.Status != "active" {
		return nil, ErrSessionInactive
	}
	bot, err := e.store.GetVoicebot(ctx, tenantID, dbSess.BotID)
	if err != nil {
		return nil, err
	}
	reloaded := &ActiveSession{
		TenantID:     dbSess.TenantID,
		CallID:       dbSess.CallID,
		CallerNumber: dbSess.CallerNumber,
		Bot:          *bot,
		SessionID:    dbSess.ID,
		status:       dbSess.Status,
		turns:        cloneTurns(dbSess.Turns),
		toolCalls:    cloneToolCalls(dbSess.ToolCalls),
		turnCount:    dbSess.TurnCount,
		bargeInCount: dbSess.BargeInCount,
	}
	e.mu.Lock()
	if existing := e.sessions[callUUID]; existing != nil {
		e.mu.Unlock()
		if existing.TenantID != tenantID {
			return nil, ErrSessionNotFound
		}
		return existing, nil
	}
	e.sessions[callUUID] = reloaded
	e.mu.Unlock()
	return reloaded, nil
}

func (e *Engine) speakText(ctx context.Context, sess *ActiveSession, text string, bargeInFirst bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if e.tts == nil || !e.tts.Enabled(ctx) || e.fs == nil || !e.fs.Enabled() {
		return nil
	}
	audio, format, err := e.tts.Synthesize(ctx, text, sess.Bot.TTSModel, sess.Bot.VoiceName)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("voicebot tts synthesize call=%s: %v", sess.CallID, err)
		}
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	bargeIn := bargeInFirst
	if _, err := e.fs.BotSpeak(ctx, sess.CallID, fsclient.BotSpeakRequest{
		AudioBase64: base64.StdEncoding.EncodeToString(audio),
		Format:      format,
		BargeIn:     &bargeIn,
		Leg:         "aleg",
	}); err != nil {
		if ctx.Err() == nil {
			log.Printf("voicebot fs bot-speak call=%s: %v", sess.CallID, err)
		}
		return err
	}
	estDur := EstimateAudioDuration(audio, format)
	now := e.nowFn()
	sess.mu.Lock()
	target := now.Add(estDur)
	if sess.speakingUntil.After(now) {
		target = sess.speakingUntil.Add(estDur)
	}
	sess.speakingUntil = target
	sess.mu.Unlock()
	return nil
}

func (e *Engine) broadcastToolCall(sess *ActiveSession, tc ToolCallEvent) {
	if e.hub == nil || sess == nil {
		return
	}
	e.hub.BroadcastTenant(sess.TenantID, hub.Event{
		Type:   "voicebot.tool_call",
		CallID: sess.CallID,
		Caller: sess.CallerNumber,
		Payload: map[string]any{
			"session_id": sess.SessionID,
			"call_id":    sess.CallID,
			"bot_id":     sess.Bot.ID,
			"bot_name":   sess.Bot.Name,
			"tool_call":  toStoreToolCall(tc),
		},
		TS: e.nowFn().UnixMilli(),
	})
}

func (s *ActiveSession) beginSpeaking(cancel context.CancelFunc) uint64 {
	s.mu.Lock()
	s.turnSeq++
	seq := s.turnSeq
	s.speaking = true
	s.turnCancel = cancel
	s.mu.Unlock()
	return seq
}

func (s *ActiveSession) endSpeaking(seq uint64) {
	s.mu.Lock()
	if s.turnSeq == seq {
		s.speaking = false
		s.turnCancel = nil
	}
	s.mu.Unlock()
}

func (s *ActiveSession) cancelActiveTurn() {
	s.mu.Lock()
	cancel := s.turnCancel
	s.turnCancel = nil
	s.speaking = false
	s.speakingUntil = time.Time{}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func matchHandoffKeyword(text, customCSV string) string {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return ""
	}
	for _, kw := range parseKeywordList(customCSV) {
		if strings.Contains(lower, strings.ToLower(kw)) {
			return kw
		}
	}
	for _, kw := range defaultHandoffKeywordList {
		if strings.Contains(lower, strings.ToLower(kw)) {
			return kw
		}
	}
	return ""
}

func parseKeywordList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n' || r == '\r'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if s := strings.TrimSpace(f); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func buildChatMessages(turns []store.VoicebotTurn, maxCount int) []ChatMessage {
	if len(turns) == 0 {
		return nil
	}
	start := 0
	if maxCount > 0 && len(turns) > maxCount {
		start = len(turns) - maxCount
	}
	out := make([]ChatMessage, 0, len(turns)-start)
	for _, t := range turns[start:] {
		role := strings.ToLower(strings.TrimSpace(t.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		if strings.TrimSpace(t.Text) == "" {
			continue
		}
		out = append(out, ChatMessage{Role: role, Content: t.Text})
	}
	return out
}

func toStoreToolCall(tc ToolCallEvent) store.VoicebotToolCall {
	result := tc.Result
	if result == "" && tc.Error != "" {
		result = tc.Error
	}
	status := strings.TrimSpace(tc.Status)
	if status == "" {
		status = "done"
	}
	return store.VoicebotToolCall{
		Name:       strings.TrimSpace(tc.Name),
		Arguments:  store.TruncateRunes(strings.TrimSpace(tc.Arguments), 1000),
		Result:     store.TruncateRunes(strings.TrimSpace(result), 2000),
		Status:     status,
		DurationMS: tc.DurationMS,
	}
}

func mergeStoreToolCall(list []store.VoicebotToolCall, item store.VoicebotToolCall) []store.VoicebotToolCall {
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].Name == item.Name && list[i].Arguments == item.Arguments {
			list[i] = item
			return list
		}
	}
	return append(list, item)
}

func containsToolCall(list []store.VoicebotToolCall, item store.VoicebotToolCall) bool {
	for _, existing := range list {
		if existing.Name == item.Name && existing.Arguments == item.Arguments {
			return true
		}
	}
	return false
}

func buildSessionSummary(botName, reason string, turns []store.VoicebotTurn, toolCalls []store.VoicebotToolCall) string {
	var parts []string
	parts = append(parts, fmt.Sprintf("Bot=%s", firstNonEmptyStr(botName, "AI Voicebot")))
	if reason != "" {
		parts = append(parts, fmt.Sprintf("Reason=%s", reason))
	}
	var userMsgs []string
	for _, t := range turns {
		if strings.EqualFold(t.Role, "user") && strings.TrimSpace(t.Text) != "" {
			userMsgs = append(userMsgs, store.TruncateRunes(strings.TrimSpace(t.Text), 80))
		}
	}
	if len(userMsgs) > 0 {
		if len(userMsgs) > 3 {
			userMsgs = userMsgs[len(userMsgs)-3:]
		}
		parts = append(parts, "Customer: "+strings.Join(userMsgs, " / "))
	}
	if len(toolCalls) > 0 {
		names := make([]string, 0, len(toolCalls))
		for _, tc := range toolCalls {
			if tc.Name != "" {
				names = append(names, tc.Name)
			}
		}
		if len(names) > 0 {
			parts = append(parts, "Tools: "+strings.Join(names, ", "))
		}
	}
	return store.TruncateRunes(strings.Join(parts, " | "), 500)
}

func buildTicketDescription(callID, caller, botName, reason, summary string, turns []store.VoicebotTurn, toolCalls []store.VoicebotToolCall) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Call ID: %s\nCaller: %s\nVoicebot: %s\nHandoff Reason: %s\nSummary: %s\n", callID, caller, botName, reason, summary)
	if len(toolCalls) > 0 {
		b.WriteString("\nExecuted Tool Calls:\n")
		for _, tc := range toolCalls {
			fmt.Fprintf(&b, "- %s (%s): %s\n", tc.Name, tc.Status, store.TruncateRunes(tc.Result, 300))
		}
	}
	if len(turns) > 0 {
		b.WriteString("\nConversation Transcript:\n")
		for _, t := range turns {
			fmt.Fprintf(&b, "[%s] %s\n", t.Role, t.Text)
		}
	}
	return store.TruncateRunes(b.String(), 4000)
}

func cloneTurns(in []store.VoicebotTurn) []store.VoicebotTurn {
	if len(in) == 0 {
		return []store.VoicebotTurn{}
	}
	out := make([]store.VoicebotTurn, len(in))
	copy(out, in)
	return out
}

func cloneToolCalls(in []store.VoicebotToolCall) []store.VoicebotToolCall {
	if len(in) == 0 {
		return []store.VoicebotToolCall{}
	}
	out := make([]store.VoicebotToolCall, len(in))
	copy(out, in)
	return out
}

func nonNilTurns(in []store.VoicebotTurn) []store.VoicebotTurn {
	if in == nil {
		return []store.VoicebotTurn{}
	}
	return in
}

func nonNilToolCalls(in []store.VoicebotToolCall) []store.VoicebotToolCall {
	if in == nil {
		return []store.VoicebotToolCall{}
	}
	return in
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
