package voicegw

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/gorilla/websocket"
)

const (
	defaultMaxStreams    = 64
	sessionFrameBufSize  = 64
	wsMaxFrameBytes      = 256 << 10
	wsReadTimeout        = 60 * time.Second
	kbAssistCooldown     = 4 * time.Second
	kbAssistMinRunes     = 6
	alertRuleDedupWindow = 10 * time.Second
)

// ErrCapacityReached is returned when CC_VOICE_MAX_STREAMS concurrent streams are active.
var ErrCapacityReached = errors.New("voice gateway max concurrent streams reached")

// CallHangupClient triggers hangup on FreeSWITCH control-api when streaming AMD hits.
type CallHangupClient interface {
	Enabled() bool
	Hangup(ctx context.Context, callUUID string) (map[string]any, error)
}

// SessionMeta describes one authenticated FreeSWITCH mod_audio_stream WebSocket connection.
type SessionMeta struct {
	CallID     string
	TenantID   uint64
	Mode       string // "live" | "amd"
	MixType    string // "stereo" | "mixed" | "mono"
	SampleRate int    // 8000 | 16000
	Direction  string
	Caller     string
	Callee     string
	AgentExt   string
}

// GatewayConfig wires all dependencies for the real-time voice AI gateway.
type GatewayConfig struct {
	Store           *store.Store
	Hub             *hub.Hub
	ASR             StreamingASR
	KB              *KBClient
	FS              CallHangupClient
	Compliance      *ComplianceEngine
	MaxStreams      int
	OnAMD           func(ctx context.Context, tenantID uint64, callID, amdResult string)
	OnCustomerAudio func(callID string)
	OnTranscript    func(ctx context.Context, tenantID uint64, callID, speaker, text string, isFinal bool)
}

type activeSession struct {
	tenantID uint64
	callID   string
	mode     string
	cancel   context.CancelFunc
}

// Gateway manages bounded concurrent real-time audio streaming sessions and AI pipelines.
type Gateway struct {
	store           *store.Store
	hub             *hub.Hub
	asr             StreamingASR
	kb              *KBClient
	fs              CallHangupClient
	compliance      *ComplianceEngine
	onAMD           func(ctx context.Context, tenantID uint64, callID, amdResult string)
	onCustomerAudio func(callID string)
	onTranscript    func(ctx context.Context, tenantID uint64, callID, speaker, text string, isFinal bool)
	sem             chan struct{}

	activeMu sync.RWMutex
	active   map[string]*activeSession

	streamsStarted atomic.Uint64
	streamErrors   atomic.Uint64
	liveAlerts     atomic.Uint64
	amdHits        atomic.Uint64
}

// NewGateway constructs a bounded-concurrency real-time voice AI gateway.
func NewGateway(cfg GatewayConfig) *Gateway {
	maxStreams := cfg.MaxStreams
	if maxStreams <= 0 {
		maxStreams = defaultMaxStreams
	}
	comp := cfg.Compliance
	if comp == nil {
		var loader KeywordLoader
		if cfg.Store != nil {
			loader = cfg.Store
		}
		comp = NewComplianceEngine(loader)
	}
	return &Gateway{
		store:           cfg.Store,
		hub:             cfg.Hub,
		asr:             cfg.ASR,
		kb:              cfg.KB,
		fs:              cfg.FS,
		compliance:      comp,
		onAMD:           cfg.OnAMD,
		onCustomerAudio: cfg.OnCustomerAudio,
		onTranscript:    cfg.OnTranscript,
		sem:             make(chan struct{}, maxStreams),
		active:          make(map[string]*activeSession),
	}
}

// AcquireSlot reserves one bounded concurrency slot before upgrading HTTP to WebSocket.
// Returns a release function or ErrCapacityReached.
func (g *Gateway) AcquireSlot() (func(), error) {
	select {
	case g.sem <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() { <-g.sem })
		}, nil
	default:
		g.streamErrors.Add(1)
		return nil, ErrCapacityReached
	}
}

// IsStreaming reports whether callID currently has an active voice stream in tenantID.
func (g *Gateway) IsStreaming(tenantID uint64, callID string) bool {
	if g == nil || callID == "" {
		return false
	}
	g.activeMu.RLock()
	sess, ok := g.active[callID]
	g.activeMu.RUnlock()
	if !ok || sess == nil {
		return false
	}
	if tenantID > 0 && sess.tenantID > 0 && sess.tenantID != tenantID {
		return false
	}
	return true
}

// ActiveCount returns the current number of active voice streaming sessions.
func (g *Gateway) ActiveCount() int {
	if g == nil {
		return 0
	}
	g.activeMu.RLock()
	n := len(g.active)
	g.activeMu.RUnlock()
	return n
}

// StopCall requests graceful cancellation of an active voice stream for callID.
func (g *Gateway) StopCall(callID string) {
	if g == nil || callID == "" {
		return
	}
	g.activeMu.RLock()
	sess := g.active[callID]
	g.activeMu.RUnlock()
	if sess != nil && sess.cancel != nil {
		sess.cancel()
	}
}

// CloseAll cancels all active sessions (used during graceful service shutdown).
func (g *Gateway) CloseAll() {
	if g == nil {
		return
	}
	g.activeMu.RLock()
	cancels := make([]context.CancelFunc, 0, len(g.active))
	for _, sess := range g.active {
		if sess != nil && sess.cancel != nil {
			cancels = append(cancels, sess.cancel)
		}
	}
	g.activeMu.RUnlock()
	for _, fn := range cancels {
		fn()
	}
}

// WriteMetrics renders Prometheus exposition metrics for the voice gateway collector.
func (g *Gateway) WriteMetrics(b *strings.Builder) {
	if g == nil || b == nil {
		return
	}
	fmt.Fprintf(b, "# HELP cc_voice_streams_active Active real-time voice AI streams.\n# TYPE cc_voice_streams_active gauge\ncc_voice_streams_active %d\n", g.ActiveCount())
	fmt.Fprintf(b, "# HELP cc_voice_streams_total Total real-time voice AI streams started.\n# TYPE cc_voice_streams_total counter\ncc_voice_streams_total %d\n", g.streamsStarted.Load())
	fmt.Fprintf(b, "# HELP cc_voice_stream_errors_total Total real-time voice AI stream errors.\n# TYPE cc_voice_stream_errors_total counter\ncc_voice_stream_errors_total %d\n", g.streamErrors.Load())
	fmt.Fprintf(b, "# HELP cc_voice_live_alerts_total Total real-time compliance/sentiment alerts emitted.\n# TYPE cc_voice_live_alerts_total counter\ncc_voice_live_alerts_total %d\n", g.liveAlerts.Load())
	fmt.Fprintf(b, "# HELP cc_voice_amd_hits_total Total streaming AMD hits classified.\n# TYPE cc_voice_amd_hits_total counter\ncc_voice_amd_hits_total %d\n", g.amdHits.Load())
}

// ServeConn runs the complete real-time voice AI pipeline over an upgraded WebSocket connection.
// Callers should hold a concurrency slot from AcquireSlot and release it when ServeConn returns.
func (g *Gateway) ServeConn(parentCtx context.Context, conn *websocket.Conn, meta SessionMeta) error {
	if g == nil || conn == nil {
		return errors.New("voicegw: nil gateway or connection")
	}
	if meta.SampleRate != 16000 {
		meta.SampleRate = 8000
	}
	if meta.Mode != "amd" && meta.Mode != "bot" {
		meta.Mode = "live"
	}
	if meta.MixType == "" {
		meta.MixType = "mono"
	}
	meta.TenantID = store.EnsureTenant(meta.TenantID)

	sessCtx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	// Replace any stale tracking entry for the same call_id (e.g. AMD -> live transition).
	reg := &activeSession{
		tenantID: meta.TenantID,
		callID:   meta.CallID,
		mode:     meta.Mode,
		cancel:   cancel,
	}
	g.activeMu.Lock()
	g.active[meta.CallID] = reg
	g.activeMu.Unlock()
	defer func() {
		g.activeMu.Lock()
		if g.active[meta.CallID] == reg {
			delete(g.active, meta.CallID)
		}
		g.activeMu.Unlock()
	}()

	g.streamsStarted.Add(1)
	g.broadcastStreamState(meta, true)
	defer g.broadcastStreamState(meta, false)

	// Open ASR track session(s): stereo opens Left=customer + Right=agent; mono/mixed opens 1 track.
	var tracks []ASRSession
	var leftSess, rightSess, monoSess ASRSession
	if g.asr != nil {
		if meta.MixType == "stereo" {
			ls, err := g.asr.OpenSession(sessCtx, ASRSessionConfig{
				CallID:     meta.CallID,
				Speaker:    "customer",
				SampleRate: meta.SampleRate,
				Mode:       meta.Mode,
			})
			if err != nil {
				g.streamErrors.Add(1)
				return fmt.Errorf("open customer asr session: %w", err)
			}
			rs, err := g.asr.OpenSession(sessCtx, ASRSessionConfig{
				CallID:     meta.CallID,
				Speaker:    "agent",
				SampleRate: meta.SampleRate,
				Mode:       meta.Mode,
			})
			if err != nil {
				_ = ls.Close()
				g.streamErrors.Add(1)
				return fmt.Errorf("open agent asr session: %w", err)
			}
			leftSess = ls
			rightSess = rs
			tracks = []ASRSession{ls, rs}
		} else {
			speaker := "unknown"
			if meta.Mode == "amd" || meta.Mode == "bot" {
				speaker = "customer"
			}
			ms, err := g.asr.OpenSession(sessCtx, ASRSessionConfig{
				CallID:     meta.CallID,
				Speaker:    speaker,
				SampleRate: meta.SampleRate,
				Mode:       meta.Mode,
			})
			if err != nil {
				g.streamErrors.Add(1)
				return fmt.Errorf("open asr session: %w", err)
			}
			monoSess = ms
			tracks = []ASRSession{ms}
		}
	}

	ps := &pipelineSession{
		gw:        g,
		meta:      meta,
		startedAt: time.Now(),
		ruleDedup: make(map[string]time.Time),
	}

	// Event consumer goroutines fan in transcript events from each ASR track.
	var consumerWG sync.WaitGroup
	for _, tr := range tracks {
		consumerWG.Add(1)
		go func(session ASRSession) {
			defer consumerWG.Done()
			for ev := range session.Events() {
				ps.handleTranscript(sessCtx, ev)
			}
		}(tr)
	}

	// Bounded per-session audio frame queue (drop-oldest on backpressure; never blocks WS reader).
	frameCh := make(chan []byte, sessionFrameBufSize)
	var procWG sync.WaitGroup
	procWG.Add(1)
	go func() {
		defer procWG.Done()
		for frame := range frameCh {
			if sessCtx.Err() != nil {
				break
			}
			if meta.MixType == "stereo" {
				left, right := DeinterleaveStereoPCM16LE(frame)
				if len(left) > 0 {
					if g.onCustomerAudio != nil && FrameRMS(left) >= 0.02 {
						g.onCustomerAudio(meta.CallID)
					}
					if leftSess != nil {
						_ = leftSess.SendPCM(sessCtx, left)
					}
				}
				if len(right) > 0 && rightSess != nil {
					_ = rightSess.SendPCM(sessCtx, right)
				}
			} else {
				if g.onCustomerAudio != nil && FrameRMS(frame) >= 0.02 {
					g.onCustomerAudio(meta.CallID)
				}
				if monoSess != nil {
					_ = monoSess.SendPCM(sessCtx, frame)
				}
			}
		}
		// Flush & close all ASR sessions before consumers finish draining.
		for _, tr := range tracks {
			_ = tr.Close()
		}
	}()

	// Cancel WS read cleanly if sessCtx is cancelled externally (e.g. StopCall / shutdown).
	readStopped := make(chan struct{})
	go func() {
		select {
		case <-sessCtx.Done():
			_ = conn.SetReadDeadline(time.Now())
		case <-readStopped:
		}
	}()

	// WS reader loop: ingests binary PCM frames and optional text metadata/control JSON.
	conn.SetReadLimit(wsMaxFrameBytes)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(wsReadTimeout))
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			break
		}
		switch msgType {
		case websocket.BinaryMessage:
			if len(data) == 0 {
				continue
			}
			enqueueDropOldest(frameCh, data)
		case websocket.TextMessage:
			if ps.handleControlMessage(data) {
				goto doneReading
			}
		}
	}

doneReading:
	close(readStopped)
	close(frameCh)
	procWG.Wait()
	consumerWG.Wait()
	ps.asyncWG.Wait()
	return nil
}

func enqueueDropOldest(ch chan []byte, frame []byte) {
	select {
	case ch <- frame:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- frame:
	default:
	}
}

type pipelineSession struct {
	gw        *Gateway
	meta      SessionMeta
	startedAt time.Time

	metaMu sync.RWMutex
	seq    atomic.Int64

	amdOnce sync.Once

	kbMu       sync.Mutex
	lastKBAt   time.Time
	kbInFlight atomic.Bool
	asyncWG    sync.WaitGroup

	dedupMu   sync.Mutex
	ruleDedup map[string]time.Time
}

// handleControlMessage processes optional mod_audio_stream metadata/control JSON frames.
// Returns true if the remote peer explicitly signaled stream stop.
func (ps *pipelineSession) handleControlMessage(raw []byte) bool {
	var msg struct {
		Event     string `json:"event"`
		Type      string `json:"type"`
		Direction string `json:"direction"`
		Caller    string `json:"caller"`
		Callee    string `json:"callee"`
		AgentExt  string `json:"agent_ext"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return false
	}
	if strings.EqualFold(msg.Event, "stop") || strings.EqualFold(msg.Type, "stop") {
		return true
	}
	ps.metaMu.Lock()
	if ps.meta.Direction == "" && msg.Direction != "" {
		ps.meta.Direction = msg.Direction
	}
	if ps.meta.Caller == "" && msg.Caller != "" {
		ps.meta.Caller = msg.Caller
	}
	if ps.meta.Callee == "" && msg.Callee != "" {
		ps.meta.Callee = msg.Callee
	}
	if ps.meta.AgentExt == "" && msg.AgentExt != "" {
		ps.meta.AgentExt = msg.AgentExt
	}
	ps.metaMu.Unlock()
	return false
}

func (ps *pipelineSession) snapshotMeta() SessionMeta {
	ps.metaMu.RLock()
	m := ps.meta
	ps.metaMu.RUnlock()
	return m
}

func (ps *pipelineSession) handleTranscript(ctx context.Context, ev TranscriptEvent) {
	text := strings.TrimSpace(ev.Text)
	if text == "" {
		return
	}
	meta := ps.snapshotMeta()
	now := time.Now()
	createdAt := now.UTC().Format(time.RFC3339)

	// Sub-second Streaming AMD evaluation (checked on both interim & final events in AMD mode).
	if meta.Mode == "amd" {
		if amdClass := ClassifyAMD(text); amdClass != "" {
			ps.triggerAMD(ctx, meta, amdClass, text, true)
		} else if ev.IsFinal && len([]rune(text)) >= 2 {
			ps.triggerAMD(ctx, meta, "human", text, false)
		}
	}

	var seq int
	if ev.IsFinal {
		seq = int(ps.seq.Add(1))
	} else {
		seq = int(ps.seq.Load()) + 1
	}

	// Persist finalized segments cleanly.
	var segID uint64
	if ev.IsFinal && ps.gw.store != nil {
		seg := &store.CCLiveTranscriptSegment{
			TenantID:   meta.TenantID,
			CallID:     meta.CallID,
			Seq:        seq,
			Speaker:    ev.Speaker,
			Text:       text,
			IsFinal:    true,
			Confidence: ev.Confidence,
			StartedMS:  ev.StartedMS,
			EndedMS:    ev.EndedMS,
			CreatedAt:  now,
		}
		if err := ps.gw.store.AppendLiveTranscriptSegment(ctx, seg); err != nil {
			log.Printf("voicegw persist transcript call=%s: %v", meta.CallID, err)
		} else {
			segID = seg.ID
		}
	}

	// Broadcast call.transcript over Hub for both interim and finalized segments.
	if ps.gw.hub != nil {
		isFinal := ev.IsFinal
		conf := ev.Confidence
		startedMS := ev.StartedMS
		endedMS := ev.EndedMS
		seqCopy := seq
		ps.gw.hub.BroadcastTenant(meta.TenantID, hub.Event{
			Type:       "call.transcript",
			CallID:     meta.CallID,
			Direction:  meta.Direction,
			Caller:     meta.Caller,
			Callee:     meta.Callee,
			AgentExt:   meta.AgentExt,
			ID:         segID,
			Seq:        &seqCopy,
			Speaker:    ev.Speaker,
			Text:       text,
			IsFinal:    &isFinal,
			Confidence: &conf,
			StartedMS:  &startedMS,
			EndedMS:    &endedMS,
			CreatedAt:  createdAt,
			Payload: map[string]any{
				"id":         segID,
				"call_id":    meta.CallID,
				"seq":        seq,
				"speaker":    ev.Speaker,
				"text":       text,
				"is_final":   ev.IsFinal,
				"confidence": ev.Confidence,
				"started_ms": ev.StartedMS,
				"ended_ms":   ev.EndedMS,
				"created_at": createdAt,
			},
			TS: now.UnixMilli(),
		})
	}

	if ps.gw.onTranscript != nil {
		ps.gw.onTranscript(ctx, meta.TenantID, meta.CallID, ev.Speaker, text, ev.IsFinal)
	}

	if !ev.IsFinal {
		return
	}

	// Real-time compliance & sentiment rules.
	if ps.gw.compliance != nil {
		matches := ps.gw.compliance.Evaluate(ctx, meta.TenantID, ev.Speaker, text)
		for _, m := range matches {
			if !ps.allowRule(m.RuleName, now) {
				continue
			}
			ps.emitAlert(ctx, meta, m, now)
		}
	}

	// Real-time KB Agent Assist (debounced 4s cooldown, min 6 runes on customer/unknown final utterances).
	if meta.Mode == "live" && ev.Speaker != "agent" && ps.gw.kb != nil && ps.gw.kb.Enabled() {
		if len([]rune(text)) >= kbAssistMinRunes && ps.tryStartKBAssist(now) {
			ps.asyncWG.Add(1)
			go func(query string) {
				defer ps.asyncWG.Done()
				defer ps.kbInFlight.Store(false)
				bgCtx, cancel := context.WithTimeout(context.Background(), kbAssistTimeout)
				defer cancel()
				suggestions, err := ps.gw.kb.Search(bgCtx, meta.TenantID, query, kbAssistDefaultTopK)
				if err != nil {
					log.Printf("voicegw kb assist call=%s: %v", meta.CallID, err)
					return
				}
				if len(suggestions) == 0 {
					return
				}
				if ps.gw.store != nil {
					_ = ps.gw.store.IncrementCallAIAssistCount(bgCtx, meta.TenantID, meta.CallID)
				}
				if ps.gw.hub != nil {
					at := time.Now()
					atStr := at.UTC().Format(time.RFC3339)
					ps.gw.hub.BroadcastTenant(meta.TenantID, hub.Event{
						Type:        "call.assist",
						CallID:      meta.CallID,
						Direction:   meta.Direction,
						Caller:      meta.Caller,
						Callee:      meta.Callee,
						AgentExt:    meta.AgentExt,
						Query:       query,
						Suggestions: suggestions,
						CreatedAt:   atStr,
						Payload: map[string]any{
							"call_id":     meta.CallID,
							"query":       query,
							"suggestions": suggestions,
							"created_at":  atStr,
						},
						TS: at.UnixMilli(),
					})
				}
			}(text)
		}
	}
}

func (ps *pipelineSession) allowRule(ruleName string, now time.Time) bool {
	ps.dedupMu.Lock()
	defer ps.dedupMu.Unlock()
	if prev, ok := ps.ruleDedup[ruleName]; ok && now.Sub(prev) < alertRuleDedupWindow {
		return false
	}
	ps.ruleDedup[ruleName] = now
	return true
}

func (ps *pipelineSession) tryStartKBAssist(now time.Time) bool {
	if !ps.kbInFlight.CompareAndSwap(false, true) {
		return false
	}
	ps.kbMu.Lock()
	if !ps.lastKBAt.IsZero() && now.Sub(ps.lastKBAt) < kbAssistCooldown {
		ps.kbMu.Unlock()
		ps.kbInFlight.Store(false)
		return false
	}
	ps.lastKBAt = now
	ps.kbMu.Unlock()
	return true
}

func (ps *pipelineSession) emitAlert(ctx context.Context, meta SessionMeta, m AlertMatch, now time.Time) {
	ps.gw.liveAlerts.Add(1)
	alert := &store.CCLiveAlert{
		TenantID:    meta.TenantID,
		CallID:      meta.CallID,
		Kind:        m.Kind,
		Severity:    m.Severity,
		RuleName:    m.RuleName,
		MatchedText: m.MatchedText,
		Speaker:     m.Speaker,
		CreatedAt:   now,
	}
	if ps.gw.store != nil {
		if err := ps.gw.store.CreateLiveAlert(ctx, alert); err != nil {
			log.Printf("voicegw persist alert call=%s: %v", meta.CallID, err)
		} else {
			_ = ps.gw.store.IncrementCallLiveAlertCount(ctx, meta.TenantID, meta.CallID)
		}
	}
	if ps.gw.hub != nil {
		acked := false
		createdAt := alert.CreatedAt.UTC().Format(time.RFC3339)
		ps.gw.hub.BroadcastTenant(meta.TenantID, hub.Event{
			Type:         "call.alert",
			CallID:       meta.CallID,
			Direction:    meta.Direction,
			Caller:       meta.Caller,
			Callee:       meta.Callee,
			AgentExt:     meta.AgentExt,
			ID:           alert.ID,
			Kind:         alert.Kind,
			Severity:     alert.Severity,
			RuleName:     alert.RuleName,
			MatchedText:  alert.MatchedText,
			Speaker:      alert.Speaker,
			Acknowledged: &acked,
			CreatedAt:    createdAt,
			Payload: map[string]any{
				"id":           alert.ID,
				"call_id":      meta.CallID,
				"kind":         alert.Kind,
				"severity":     alert.Severity,
				"rule_name":    alert.RuleName,
				"matched_text": alert.MatchedText,
				"speaker":      alert.Speaker,
				"acknowledged": false,
				"created_at":   createdAt,
			},
			TS: now.UnixMilli(),
		})
	}
}

func (ps *pipelineSession) triggerAMD(ctx context.Context, meta SessionMeta, amdResult, matchedText string, shouldHangup bool) {
	ps.amdOnce.Do(func() {
		ps.gw.amdHits.Add(1)
		latencyMS := int(time.Since(ps.startedAt).Milliseconds())
		if latencyMS < 1 {
			latencyMS = 1
		}

		// Use bounded background ctx for AMD side effects so transient cancellation won't drop persistence/hangup.
		bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		if ps.gw.store != nil {
			if err := ps.gw.store.UpdateCallAMD(bgCtx, meta.TenantID, meta.CallID, amdResult, latencyMS); err != nil {
				log.Printf("voicegw update call amd call=%s: %v", meta.CallID, err)
			}
		}

		hangupTriggered := false
		if shouldHangup && ps.gw.fs != nil && ps.gw.fs.Enabled() {
			if _, err := ps.gw.fs.Hangup(bgCtx, meta.CallID); err != nil {
				log.Printf("voicegw amd hangup call=%s result=%s: %v", meta.CallID, amdResult, err)
			} else {
				hangupTriggered = true
			}
		}

		if shouldHangup {
			ps.emitAlert(bgCtx, meta, AlertMatch{
				Kind:        "amd",
				Severity:    "info",
				RuleName:    "AMD: " + amdResult,
				MatchedText: store.TruncateRunes(matchedText, 240),
				Speaker:     "customer",
			}, time.Now())
		}

		if ps.gw.onAMD != nil {
			ps.gw.onAMD(bgCtx, meta.TenantID, meta.CallID, amdResult)
		}

		if ps.gw.hub != nil {
			now := time.Now()
			latCopy := latencyMS
			huCopy := hangupTriggered
			ps.gw.hub.BroadcastTenant(meta.TenantID, hub.Event{
				Type:            "call.amd",
				CallID:          meta.CallID,
				Direction:       meta.Direction,
				Caller:          meta.Caller,
				Callee:          meta.Callee,
				AgentExt:        meta.AgentExt,
				AMDResult:       amdResult,
				AMDLatencyMS:    &latCopy,
				HangupTriggered: &huCopy,
				Payload: map[string]any{
					"call_id":          meta.CallID,
					"amd_result":       amdResult,
					"amd_latency_ms":   latencyMS,
					"hangup_triggered": hangupTriggered,
				},
				TS: now.UnixMilli(),
			})
		}
		_ = ctx
	})
}

func (g *Gateway) broadcastStreamState(meta SessionMeta, streaming bool) {
	if g == nil || g.hub == nil {
		return
	}
	evType := "voice.stream.stopped"
	if streaming {
		evType = "voice.stream.started"
	}
	sVal := streaming
	now := time.Now()
	g.hub.BroadcastTenant(meta.TenantID, hub.Event{
		Type:      evType,
		CallID:    meta.CallID,
		Direction: meta.Direction,
		Caller:    meta.Caller,
		Callee:    meta.Callee,
		AgentExt:  meta.AgentExt,
		Streaming: &sVal,
		Mode:      meta.Mode,
		Payload: map[string]any{
			"call_id":   meta.CallID,
			"streaming": streaming,
			"mode":      meta.Mode,
		},
		TS: now.UnixMilli(),
	})
}
