package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/bridge"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/config"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/metrics"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/webhook"
	"github.com/gin-gonic/gin"
)

const (
	AudioStreamModeLive = "live"
	AudioStreamModeAMD  = "amd"
	AudioStreamModeBot  = "bot"

	AudioStreamMixStereo = "stereo"
	AudioStreamMixMixed  = "mixed"
	AudioStreamMixMono   = "mono"

	AudioStreamRate8k  = "8k"
	AudioStreamRate16k = "16k"
)

var (
	errAudioStreamValidation    = errors.New("audio stream validation error")
	errAudioStreamSecretMissing = errors.New("audio stream signing disabled: CC_WEBHOOK_SECRET is not configured")

	// streamMetaFieldRe restricts HTTP-supplied metadata fields (caller/callee/agent_ext)
	// so ESL command arguments stay strictly free of whitespace, quotes, or control chars.
	streamMetaFieldRe = regexp.MustCompile(`^[A-Za-z0-9_+.*#@-]{0,64}$`)
)

// VoiceStreamSignParams holds the fields encoded into the signed WebSocket URL
// consumed by cc-service's /api/v1/cc/internal/voice-stream endpoint.
type VoiceStreamSignParams struct {
	CallID     string
	TenantID   uint64
	Mode       string // "live", "amd", or "bot"
	MixType    string // "stereo", "mixed", or "mono"
	SampleRate string // "8k" or "16k" (mapped to query param rate=8000|16000)
	Direction  string // "in", "out", "inbound", "outbound", or ""
	Caller     string
	Callee     string
	AgentExt   string
}

// AudioStreamStartRequest configures a mod_audio_stream session start.
type AudioStreamStartRequest struct {
	WSURL      string `json:"ws_url"`
	MixType    string `json:"mix_type"`
	SampleRate string `json:"sample_rate"`
	Mode       string `json:"mode"`
	TenantID   uint64 `json:"tenant_id"`
	Caller     string `json:"caller"`
	Callee     string `json:"callee"`
	AgentExt   string `json:"agent_ext"`
	Direction  string `json:"direction"`
	// CallIDOverride is internal-only: when streaming AMD attaches to an outbound
	// B-leg UUID, CallIDOverride carries the root A-leg Call-UUID for cc-service.
	CallIDOverride string `json:"-"`
}

// AudioStreamStatus is returned by GET /v1/calls/:uuid/audio-stream/status.
type AudioStreamStatus struct {
	CallID     string `json:"call_id"`
	Streaming  bool   `json:"streaming"`
	Paused     bool   `json:"paused"`
	Mode       string `json:"mode"`
	MixType    string `json:"mix_type"`
	SampleRate string `json:"sample_rate"`
	StartedAt  string `json:"started_at"`
}

type audioStreamMetadata struct {
	CallID    string `json:"call_id"`
	TenantID  uint64 `json:"tenant_id,omitempty"`
	Mode      string `json:"mode"`
	MixType   string `json:"mix_type"`
	Rate      string `json:"rate"`
	Direction string `json:"direction,omitempty"`
	Caller    string `json:"caller,omitempty"`
	Callee    string `json:"callee,omitempty"`
	AgentExt  string `json:"agent_ext,omitempty"`
}

type activeAudioStream struct {
	channelUUID       string
	rootCallID        string
	mode              string
	mixType           string
	sampleRate        string
	tenantID          uint64
	paused            bool
	pausedByRecording bool
	startedAt         time.Time
}

// AudioStreamManager tracks active FreeSWITCH mod_audio_stream sessions per
// channel UUID, validates/signs WebSocket URLs, executes ESL commands, updates
// Prometheus metrics, and emits voice.stream.* webhooks.
type AudioStreamManager struct {
	cfg     config.Config
	execESL func(cmd string) (string, error)
	bridge  *bridge.Bridge
	hook    *webhook.Client
	metrics *metrics.Metrics
	nowFn   func() time.Time

	mu      sync.Mutex
	streams map[string]*activeAudioStream
}

// NewAudioStreamManager creates a thread-safe AudioStreamManager.
func NewAudioStreamManager(
	cfg config.Config,
	execESL func(cmd string) (string, error),
	br *bridge.Bridge,
	hook *webhook.Client,
	m *metrics.Metrics,
) *AudioStreamManager {
	return &AudioStreamManager{
		cfg:     cfg,
		execESL: execESL,
		bridge:  br,
		hook:    hook,
		metrics: m,
		nowFn:   time.Now,
		streams: make(map[string]*activeAudioStream),
	}
}

// SignVoiceStreamURL attaches query parameters and an HMAC-SHA256 signature
// matching cc-service's /api/v1/cc/internal/voice-stream contract:
//
//	sig = hex(HMAC-SHA256(secret, "<call_id>|<tenant_id>|<mode>|<mix_type>|<rate>|<ts>"))
//
// where tenant_id is base-10 uint64 ("0" when unset), rate is "8000" (8k) or
// "16000" (16k), and ts is Unix epoch seconds.
func SignVoiceStreamURL(baseURL, secret string, p VoiceStreamSignParams, now time.Time) (string, error) {
	u, err := parseAndValidateWSURL(baseURL)
	if err != nil {
		return "", err
	}
	if !uuidRe.MatchString(p.CallID) {
		return "", fmt.Errorf("%w: invalid call_id", errAudioStreamValidation)
	}
	mode, err := validateAudioStreamMode(p.Mode)
	if err != nil {
		return "", err
	}
	mixType, err := validateAudioStreamMix(p.MixType, "")
	if err != nil {
		return "", err
	}
	sampleRate, err := validateAudioStreamRate(p.SampleRate, "")
	if err != nil {
		return "", err
	}
	rateHz, err := sampleRateToHz(sampleRate)
	if err != nil {
		return "", err
	}
	dir, ok := normalizeAudioDirection(p.Direction)
	if !ok {
		return "", fmt.Errorf("%w: invalid direction", errAudioStreamValidation)
	}
	if !streamMetaFieldRe.MatchString(p.Caller) ||
		!streamMetaFieldRe.MatchString(p.Callee) ||
		!streamMetaFieldRe.MatchString(p.AgentExt) {
		return "", fmt.Errorf("%w: invalid caller/callee/agent_ext metadata", errAudioStreamValidation)
	}

	tenantStr := strconv.FormatUint(p.TenantID, 10)
	tsStr := strconv.FormatInt(now.Unix(), 10)

	q := u.Query()
	q.Set("call_id", p.CallID)
	q.Set("tenant_id", tenantStr)
	q.Set("mode", mode)
	q.Set("mix_type", mixType)
	q.Set("rate", rateHz)
	if dir != "" {
		q.Set("direction", dir)
	}
	if p.Caller != "" {
		q.Set("caller", p.Caller)
	}
	if p.Callee != "" {
		q.Set("callee", p.Callee)
	}
	if p.AgentExt != "" {
		q.Set("agent_ext", p.AgentExt)
	}
	q.Set("ts", tsStr)
	if secret != "" {
		sigPayload := p.CallID + "|" + tenantStr + "|" + mode + "|" + mixType + "|" + rateHz + "|" + tsStr
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(sigPayload))
		q.Set("sig", hex.EncodeToString(mac.Sum(nil)))
	}
	u.RawQuery = q.Encode()
	u.Fragment = ""

	signed := u.String()
	if hasControlChars(signed) || strings.ContainsAny(signed, " \t") {
		return "", fmt.Errorf("%w: signed ws_url contains invalid characters", errAudioStreamValidation)
	}
	return signed, nil
}

// Start validates parameters, signs the WebSocket URL, starts uuid_audio_stream
// via ESL, updates Prometheus metrics, and emits voice.stream.started.
func (m *AudioStreamManager) Start(channelUUID string, req AudioStreamStartRequest) (AudioStreamStatus, error) {
	if !uuidRe.MatchString(channelUUID) {
		return AudioStreamStatus{}, fmt.Errorf("%w: invalid call_id", errAudioStreamValidation)
	}
	rootCallID := channelUUID
	if strings.TrimSpace(req.CallIDOverride) != "" {
		if !uuidRe.MatchString(req.CallIDOverride) {
			return AudioStreamStatus{}, fmt.Errorf("%w: invalid root call_id", errAudioStreamValidation)
		}
		rootCallID = req.CallIDOverride
	}

	wsURL := strings.TrimSpace(req.WSURL)
	if wsURL == "" {
		wsURL = strings.TrimSpace(m.cfg.AudioStreamURL)
	}
	if wsURL == "" {
		return AudioStreamStatus{}, fmt.Errorf("%w: ws_url required (or configure CC_AUDIO_STREAM_URL)", errAudioStreamValidation)
	}

	mixType, err := validateAudioStreamMix(req.MixType, m.cfg.AudioStreamMix)
	if err != nil {
		return AudioStreamStatus{}, err
	}
	sampleRate, err := validateAudioStreamRate(req.SampleRate, m.cfg.AudioStreamRate)
	if err != nil {
		return AudioStreamStatus{}, err
	}
	mode, err := validateAudioStreamMode(req.Mode)
	if err != nil {
		return AudioStreamStatus{}, err
	}

	// Enrich omitted metadata from tracked Bridge call state when available.
	tenantID := req.TenantID
	caller := strings.TrimSpace(req.Caller)
	callee := strings.TrimSpace(req.Callee)
	agentExt := strings.TrimSpace(req.AgentExt)
	directionRaw := strings.TrimSpace(req.Direction)
	if m.bridge != nil {
		if meta, ok := m.bridge.CallMeta(rootCallID); ok {
			if tenantID == 0 {
				tenantID = meta.TenantID
			}
			if directionRaw == "" {
				directionRaw = meta.Direction
			}
			if caller == "" {
				caller = sanitizeStreamMetaField(meta.Caller)
			}
			if callee == "" {
				callee = sanitizeStreamMetaField(meta.Callee)
			}
			if agentExt == "" {
				agentExt = sanitizeStreamMetaField(meta.AgentExt)
			}
		}
	}

	direction, ok := normalizeAudioDirection(directionRaw)
	if !ok {
		return AudioStreamStatus{}, fmt.Errorf("%w: invalid direction", errAudioStreamValidation)
	}
	if !streamMetaFieldRe.MatchString(caller) ||
		!streamMetaFieldRe.MatchString(callee) ||
		!streamMetaFieldRe.MatchString(agentExt) {
		return AudioStreamStatus{}, fmt.Errorf("%w: invalid caller/callee/agent_ext metadata", errAudioStreamValidation)
	}

	if m.cfg.ProductionMode() && strings.TrimSpace(m.cfg.WebhookSecret) == "" {
		m.incError("start")
		return AudioStreamStatus{}, errAudioStreamSecretMissing
	}

	now := m.now()
	signedURL, err := SignVoiceStreamURL(wsURL, m.cfg.WebhookSecret, VoiceStreamSignParams{
		CallID:     rootCallID,
		TenantID:   tenantID,
		Mode:       mode,
		MixType:    mixType,
		SampleRate: sampleRate,
		Direction:  direction,
		Caller:     caller,
		Callee:     callee,
		AgentExt:   agentExt,
	}, now)
	if err != nil {
		return AudioStreamStatus{}, err
	}

	rateHz, err := sampleRateToHz(sampleRate)
	if err != nil {
		return AudioStreamStatus{}, err
	}
	metaBytes, err := json.Marshal(audioStreamMetadata{
		CallID:    rootCallID,
		TenantID:  tenantID,
		Mode:      mode,
		MixType:   mixType,
		Rate:      rateHz,
		Direction: direction,
		Caller:    caller,
		Callee:    callee,
		AgentExt:  agentExt,
	})
	if err != nil {
		m.incError("start")
		return AudioStreamStatus{}, err
	}

	cmd := fmt.Sprintf("uuid_audio_stream %s start %s %s %s %s", channelUUID, signedURL, mixType, sampleRate, string(metaBytes))
	if hasControlChars(cmd) {
		return AudioStreamStatus{}, fmt.Errorf("%w: command contains invalid control characters", errAudioStreamValidation)
	}

	// If this channel already has an active stream (e.g. switching amd -> live),
	// stop the previous stream cleanly before attaching the new one.
	if m.HasActive(channelUUID) {
		m.stopExistingBestEffort(channelUUID)
	}

	if err := m.runESL(cmd); err != nil {
		m.incError("start")
		return AudioStreamStatus{}, err
	}

	st := &activeAudioStream{
		channelUUID: channelUUID,
		rootCallID:  rootCallID,
		mode:        mode,
		mixType:     mixType,
		sampleRate:  sampleRate,
		tenantID:    tenantID,
		startedAt:   now.UTC(),
	}
	m.mu.Lock()
	m.streams[channelUUID] = st
	activeCount := len(m.streams)
	m.mu.Unlock()

	m.setActiveMetric(activeCount)
	m.incStartedMetric(mode)
	m.emitWebhook(rootCallID, true, mode, mixType, sampleRate, tenantID)

	return AudioStreamStatus{
		CallID:     channelUUID,
		Streaming:  true,
		Paused:     false,
		Mode:       mode,
		MixType:    mixType,
		SampleRate: sampleRate,
		StartedAt:  st.startedAt.Format(time.RFC3339),
	}, nil
}

// Stop sends `uuid_audio_stream <uuid> stop`, removes tracked state, updates
// Prometheus metrics, and emits voice.stream.stopped.
func (m *AudioStreamManager) Stop(channelUUID string) error {
	if !uuidRe.MatchString(channelUUID) {
		return fmt.Errorf("%w: invalid call_id", errAudioStreamValidation)
	}
	if err := m.runESL(fmt.Sprintf("uuid_audio_stream %s stop", channelUUID)); err != nil {
		m.incError("stop")
		return err
	}

	m.mu.Lock()
	prev := m.streams[channelUUID]
	delete(m.streams, channelUUID)
	activeCount := len(m.streams)
	m.mu.Unlock()

	m.setActiveMetric(activeCount)
	emitUUID := channelUUID
	var mode, mixType, sampleRate string
	var tenantID uint64
	if prev != nil {
		if prev.rootCallID != "" {
			emitUUID = prev.rootCallID
		}
		mode = prev.mode
		mixType = prev.mixType
		sampleRate = prev.sampleRate
		tenantID = prev.tenantID
	}
	m.emitWebhook(emitUUID, false, mode, mixType, sampleRate, tenantID)
	return nil
}

// Pause executes `uuid_audio_stream <uuid> pause` and marks the tracked stream paused.
func (m *AudioStreamManager) Pause(channelUUID string) error {
	if !uuidRe.MatchString(channelUUID) {
		return fmt.Errorf("%w: invalid call_id", errAudioStreamValidation)
	}
	if err := m.runESL(fmt.Sprintf("uuid_audio_stream %s pause", channelUUID)); err != nil {
		m.incError("pause")
		return err
	}
	m.mu.Lock()
	if st, ok := m.streams[channelUUID]; ok {
		st.paused = true
		st.pausedByRecording = false
	}
	m.mu.Unlock()
	return nil
}

// Resume executes `uuid_audio_stream <uuid> resume` and clears the paused flag.
func (m *AudioStreamManager) Resume(channelUUID string) error {
	if !uuidRe.MatchString(channelUUID) {
		return fmt.Errorf("%w: invalid call_id", errAudioStreamValidation)
	}
	if err := m.runESL(fmt.Sprintf("uuid_audio_stream %s resume", channelUUID)); err != nil {
		m.incError("resume")
		return err
	}
	m.mu.Lock()
	if st, ok := m.streams[channelUUID]; ok {
		st.paused = false
		st.pausedByRecording = false
	}
	m.mu.Unlock()
	return nil
}

// PauseForRecording pauses an active, unpaused audio stream when PCI/PII
// recording privacy masking is enabled so sensitive audio does not reach ASR.
func (m *AudioStreamManager) PauseForRecording(channelUUID string) (bool, error) {
	if !uuidRe.MatchString(channelUUID) {
		return false, nil
	}
	m.mu.Lock()
	st, ok := m.streams[channelUUID]
	shouldPause := ok && !st.paused
	m.mu.Unlock()
	if !shouldPause {
		return false, nil
	}
	if err := m.runESL(fmt.Sprintf("uuid_audio_stream %s pause", channelUUID)); err != nil {
		m.incError("pause")
		return false, err
	}
	m.mu.Lock()
	if cur, exists := m.streams[channelUUID]; exists {
		cur.paused = true
		cur.pausedByRecording = true
	}
	m.mu.Unlock()
	return true, nil
}

// ResumeForRecording resumes an active audio stream that was paused by
// PauseForRecording when PCI/PII recording privacy masking is lifted.
func (m *AudioStreamManager) ResumeForRecording(channelUUID string) (bool, error) {
	if !uuidRe.MatchString(channelUUID) {
		return false, nil
	}
	m.mu.Lock()
	st, ok := m.streams[channelUUID]
	shouldResume := ok && st.paused && st.pausedByRecording
	m.mu.Unlock()
	if !shouldResume {
		return false, nil
	}
	if err := m.runESL(fmt.Sprintf("uuid_audio_stream %s resume", channelUUID)); err != nil {
		m.incError("resume")
		return false, err
	}
	m.mu.Lock()
	if cur, exists := m.streams[channelUUID]; exists {
		cur.paused = false
		cur.pausedByRecording = false
	}
	m.mu.Unlock()
	return true, nil
}

// Status returns the current tracked streaming status for channelUUID.
func (m *AudioStreamManager) Status(channelUUID string) AudioStreamStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.streams[channelUUID]
	if !ok {
		return AudioStreamStatus{
			CallID:    channelUUID,
			Streaming: false,
		}
	}
	return AudioStreamStatus{
		CallID:     channelUUID,
		Streaming:  true,
		Paused:     st.paused,
		Mode:       st.mode,
		MixType:    st.mixType,
		SampleRate: st.sampleRate,
		StartedAt:  st.startedAt.UTC().Format(time.RFC3339),
	}
}

// HasActive reports whether channelUUID currently has a tracked audio stream.
func (m *AudioStreamManager) HasActive(channelUUID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.streams[channelUUID]
	return ok
}

// IsMode reports whether channelUUID has a tracked audio stream in the given mode.
func (m *AudioStreamManager) IsMode(channelUUID, mode string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.streams[channelUUID]
	return ok && st.mode == mode
}

// HasActiveRoot reports whether any tracked stream matches rootCallID and mode.
func (m *AudioStreamManager) HasActiveRoot(rootCallID, mode string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, st := range m.streams {
		if st.rootCallID == rootCallID && (mode == "" || st.mode == mode) {
			return true
		}
	}
	return false
}

// CleanupOnHangup stops (best-effort) and removes any tracked stream on hangup,
// updating Prometheus active count and emitting voice.stream.stopped.
func (m *AudioStreamManager) CleanupOnHangup(channelUUID string) bool {
	if !uuidRe.MatchString(channelUUID) {
		return false
	}
	m.mu.Lock()
	prev, ok := m.streams[channelUUID]
	if !ok {
		m.mu.Unlock()
		return false
	}
	delete(m.streams, channelUUID)
	activeCount := len(m.streams)
	m.mu.Unlock()

	m.setActiveMetric(activeCount)
	// Best-effort ESL stop; ignore -ERR because the channel is already tearing down.
	_ = m.runESL(fmt.Sprintf("uuid_audio_stream %s stop", channelUUID))

	emitUUID := channelUUID
	if prev.rootCallID != "" {
		emitUUID = prev.rootCallID
	}
	m.emitWebhook(emitUUID, false, prev.mode, prev.mixType, prev.sampleRate, prev.tenantID)
	return true
}

// Reconcile drops orphaned tracked streams whose channel UUIDs are no longer
// present in FreeSWITCH after an ESL reconnect.
func (m *AudioStreamManager) Reconcile(activeUUIDs map[string]bool) int {
	var orphans []*activeAudioStream
	m.mu.Lock()
	for id, st := range m.streams {
		if !activeUUIDs[id] {
			orphans = append(orphans, st)
			delete(m.streams, id)
		}
	}
	activeCount := len(m.streams)
	m.mu.Unlock()

	m.setActiveMetric(activeCount)
	for _, st := range orphans {
		emitUUID := st.channelUUID
		if st.rootCallID != "" {
			emitUUID = st.rootCallID
		}
		m.emitWebhook(emitUUID, false, st.mode, st.mixType, st.sampleRate, st.tenantID)
	}
	return len(orphans)
}

func (m *AudioStreamManager) stopExistingBestEffort(channelUUID string) {
	m.mu.Lock()
	prev, ok := m.streams[channelUUID]
	if !ok {
		m.mu.Unlock()
		return
	}
	delete(m.streams, channelUUID)
	activeCount := len(m.streams)
	m.mu.Unlock()

	m.setActiveMetric(activeCount)
	if err := m.runESL(fmt.Sprintf("uuid_audio_stream %s stop", channelUUID)); err != nil {
		log.Printf("audio stream: best-effort stop previous stream uuid=%s: %v", channelUUID, err)
	}
	emitUUID := channelUUID
	if prev.rootCallID != "" {
		emitUUID = prev.rootCallID
	}
	m.emitWebhook(emitUUID, false, prev.mode, prev.mixType, prev.sampleRate, prev.tenantID)
}

func (m *AudioStreamManager) runESL(cmd string) error {
	if m.execESL == nil {
		return fmt.Errorf("ESL unavailable")
	}
	out, err := m.execESL(cmd)
	if err != nil {
		return err
	}
	if strings.HasPrefix(strings.TrimSpace(out), "-ERR") {
		return fmt.Errorf("%s", strings.TrimSpace(out))
	}
	return nil
}

func (m *AudioStreamManager) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m *AudioStreamManager) setActiveMetric(n int) {
	if m.metrics != nil && m.metrics.AudioStreamsActive != nil {
		m.metrics.AudioStreamsActive.Set(float64(n))
	}
}

func (m *AudioStreamManager) incStartedMetric(mode string) {
	if m.metrics != nil && m.metrics.AudioStreamsStartedTotal != nil {
		m.metrics.AudioStreamsStartedTotal.WithLabelValues(mode).Inc()
	}
}

func (m *AudioStreamManager) incError(op string) {
	if m.metrics != nil && m.metrics.AudioStreamErrorsTotal != nil {
		m.metrics.AudioStreamErrorsTotal.WithLabelValues(op).Inc()
	}
}

func (m *AudioStreamManager) emitWebhook(callID string, started bool, mode, mixType, sampleRate string, tenantID uint64) {
	if m.bridge != nil {
		m.bridge.EmitVoiceStream(callID, started, mode, mixType, sampleRate, tenantID)
		return
	}
	if m.hook != nil && m.hook.Enabled() {
		event := "voice.stream.stopped"
		if started {
			event = "voice.stream.started"
		}
		payload := map[string]any{
			"call_id":   callID,
			"streaming": started,
		}
		if mode != "" {
			payload["mode"] = mode
		}
		if mixType != "" {
			payload["mix_type"] = mixType
		}
		if sampleRate != "" {
			payload["sample_rate"] = sampleRate
		}
		if tenantID > 0 {
			payload["tenant_id"] = tenantID
		}
		if err := m.hook.Send(event, payload); err != nil {
			log.Printf("audio stream: webhook %s %s: %v", event, callID, err)
		}
	}
}

// AudioStreams returns the lazily initialized, thread-safe AudioStreamManager.
func (s *Server) AudioStreams() *AudioStreamManager {
	s.audioStreamsMu.Lock()
	defer s.audioStreamsMu.Unlock()
	if s.audioStreams == nil {
		execFn := s.audioStreamExec
		if execFn == nil {
			execFn = func(cmd string) (string, error) {
				if s.ESL == nil {
					return "", fmt.Errorf("ESL unavailable")
				}
				return s.ESL.API(cmd)
			}
		}
		s.audioStreams = NewAudioStreamManager(s.Cfg, execFn, s.Bridge, s.Hook, s.Metrics)
	}
	return s.audioStreams
}

// HandleAudioStreamEvent wires ESL CHANNEL_ANSWER (auto-start when enabled) and
// CHANNEL_HANGUP_COMPLETE (clean stop + state cleanup) into AudioStreamManager.
func (s *Server) HandleAudioStreamEvent(ev map[string]string) {
	if s == nil {
		return
	}
	uuid := ev["Unique-ID"]
	if !uuidRe.MatchString(uuid) {
		return
	}
	switch ev["Event-Name"] {
	case "CHANNEL_ANSWER":
		mgr := s.AudioStreams()
		wasAMD := mgr.IsMode(uuid, AudioStreamModeAMD)
		if wasAMD {
			if err := mgr.Stop(uuid); err != nil {
				log.Printf("audio stream: stop amd on answer uuid=%s: %v", uuid, err)
			}
		}
		if !s.Cfg.AudioStreamAutoStart || strings.TrimSpace(s.Cfg.AudioStreamURL) == "" {
			return
		}
		callUUID := strings.TrimSpace(ev["Channel-Call-UUID"])
		if !wasAMD && callUUID != "" && callUUID != uuid {
			// Skip B-leg duplicate auto-start for bridged calls.
			return
		}
		rootID := resolveEventRootCallID(uuid, ev)
		mode := AudioStreamModeLive
		if strings.EqualFold(strings.TrimSpace(ev["variable_cc_audio_stream_mode"]), AudioStreamModeBot) {
			mode = AudioStreamModeBot
		}
		if mgr.HasActive(uuid) || mgr.HasActiveRoot(rootID, mode) {
			return
		}
		req := buildAudioStreamReqFromEvent(ev, mode, s.Cfg.AudioStreamMix, s.Cfg.AudioStreamRate, rootID)
		if _, err := mgr.Start(uuid, req); err != nil {
			log.Printf("audio stream: auto-start uuid=%s: %v", uuid, err)
		}

	case "CHANNEL_HANGUP_COMPLETE":
		s.AudioStreams().CleanupOnHangup(uuid)
	}
}

func resolveEventRootCallID(uuid string, ev map[string]string) string {
	if cid := strings.TrimSpace(ev["Channel-Call-UUID"]); cid != "" && uuidRe.MatchString(cid) {
		return cid
	}
	return uuid
}

func buildAudioStreamReqFromEvent(ev map[string]string, mode, mixType, sampleRate, rootID string) AudioStreamStartRequest {
	var tenantID uint64
	if id, err := strconv.ParseUint(strings.TrimSpace(ev["variable_cc_tenant_id"]), 10, 64); err == nil {
		tenantID = id
	}
	dir := earlyFirstNonEmpty(ev["Call-Direction"], ev["Caller-Direction"])
	if norm, ok := normalizeAudioDirection(dir); ok {
		dir = norm
	} else {
		dir = ""
	}
	caller := sanitizeStreamMetaField(earlyFirstNonEmpty(ev["Caller-Caller-ID-Number"], ev["Caller-ANI"]))
	callee := sanitizeStreamMetaField(ev["Caller-Destination-Number"])
	agentExt := sanitizeStreamMetaField(earlyFirstNonEmpty(ev["variable_cc_agent_ext"], ev["Caller-Username"], ev["Caller-Destination-Number"]))
	return AudioStreamStartRequest{
		MixType:        mixType,
		SampleRate:     sampleRate,
		Mode:           mode,
		TenantID:       tenantID,
		Caller:         caller,
		Callee:         callee,
		AgentExt:       agentExt,
		Direction:      dir,
		CallIDOverride: rootID,
	}
}

// startCallAudioStream handles POST /v1/calls/:uuid/audio-stream/start.
func (s *Server) startCallAudioStream(c *gin.Context) {
	callUUID := c.Param("uuid")
	if !uuidRe.MatchString(callUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}
	var req AudioStreamStartRequest
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
	}
	st, err := s.AudioStreams().Start(callUUID, req)
	if err != nil {
		writeAudioStreamError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"call_id":     st.CallID,
		"streaming":   true,
		"mix_type":    st.MixType,
		"sample_rate": st.SampleRate,
		"mode":        st.Mode,
	})
}

// stopCallAudioStream handles POST /v1/calls/:uuid/audio-stream/stop.
func (s *Server) stopCallAudioStream(c *gin.Context) {
	callUUID := c.Param("uuid")
	if !uuidRe.MatchString(callUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}
	if err := s.AudioStreams().Stop(callUUID); err != nil {
		writeAudioStreamError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"call_id":   callUUID,
		"streaming": false,
	})
}

// pauseCallAudioStream handles POST /v1/calls/:uuid/audio-stream/pause.
func (s *Server) pauseCallAudioStream(c *gin.Context) {
	callUUID := c.Param("uuid")
	if !uuidRe.MatchString(callUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}
	if err := s.AudioStreams().Pause(callUUID); err != nil {
		writeAudioStreamError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"call_id": callUUID,
		"paused":  true,
	})
}

// resumeCallAudioStream handles POST /v1/calls/:uuid/audio-stream/resume.
func (s *Server) resumeCallAudioStream(c *gin.Context) {
	callUUID := c.Param("uuid")
	if !uuidRe.MatchString(callUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}
	if err := s.AudioStreams().Resume(callUUID); err != nil {
		writeAudioStreamError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"call_id": callUUID,
		"paused":  false,
	})
}

// getCallAudioStreamStatus handles GET /v1/calls/:uuid/audio-stream/status.
func (s *Server) getCallAudioStreamStatus(c *gin.Context) {
	callUUID := c.Param("uuid")
	if !uuidRe.MatchString(callUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}
	c.JSON(http.StatusOK, s.AudioStreams().Status(callUUID))
}

func writeAudioStreamError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errAudioStreamValidation):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, errAudioStreamSecretMissing):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
	}
}

func parseAndValidateWSURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("%w: empty ws_url", errAudioStreamValidation)
	}
	if hasControlChars(raw) || strings.ContainsAny(raw, " \t\"'`;") {
		return nil, fmt.Errorf("%w: ws_url contains forbidden characters", errAudioStreamValidation)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid ws_url", errAudioStreamValidation)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "ws" && scheme != "wss" {
		return nil, fmt.Errorf("%w: ws_url scheme must be ws or wss", errAudioStreamValidation)
	}
	if u.Host == "" || u.Opaque != "" {
		return nil, fmt.Errorf("%w: ws_url host required", errAudioStreamValidation)
	}
	u.Scheme = scheme
	return u, nil
}

func validateAudioStreamMix(raw, fallback string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		v = strings.ToLower(strings.TrimSpace(fallback))
	}
	if v == "" {
		v = AudioStreamMixStereo
	}
	switch v {
	case AudioStreamMixStereo, AudioStreamMixMixed, AudioStreamMixMono:
		return v, nil
	default:
		return "", fmt.Errorf("%w: mix_type must be stereo, mixed, or mono", errAudioStreamValidation)
	}
}

func validateAudioStreamRate(raw, fallback string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		v = strings.ToLower(strings.TrimSpace(fallback))
	}
	if v == "" {
		v = AudioStreamRate8k
	}
	switch v {
	case AudioStreamRate8k, AudioStreamRate16k:
		return v, nil
	default:
		return "", fmt.Errorf("%w: sample_rate must be 8k or 16k", errAudioStreamValidation)
	}
}

func sampleRateToHz(rate string) (string, error) {
	switch rate {
	case AudioStreamRate8k:
		return "8000", nil
	case AudioStreamRate16k:
		return "16000", nil
	default:
		return "", fmt.Errorf("%w: sample_rate must be 8k or 16k", errAudioStreamValidation)
	}
}

func validateAudioStreamMode(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return AudioStreamModeLive, nil
	}
	switch v {
	case AudioStreamModeLive, AudioStreamModeAMD, AudioStreamModeBot:
		return v, nil
	default:
		return "", fmt.Errorf("%w: mode must be live, amd, or bot", errAudioStreamValidation)
	}
}

func normalizeAudioDirection(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", true
	case "in", "inbound":
		return "in", true
	case "out", "outbound":
		return "out", true
	default:
		return "", false
	}
}

func sanitizeStreamMetaField(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw) && b.Len() < 64; i++ {
		ch := raw[i]
		if (ch >= 'A' && ch <= 'Z') ||
			(ch >= 'a' && ch <= 'z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '_' || ch == '+' || ch == '.' || ch == '*' || ch == '#' || ch == '@' || ch == '-' {
			b.WriteByte(ch)
		}
	}
	return b.String()
}
