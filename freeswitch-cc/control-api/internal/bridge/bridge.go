// Package bridge translates raw FreeSWITCH channel events into the
// integration contract's call.* webhook events (FS-M2 / Phase 0), accumulating
// per-call state so both the local CDR and the pushed payload stay complete.
package bridge

import (
	"log"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/metrics"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/store"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/webhook"
)

// Events is the ESL subscription list Bridge and Listener consume.
// Note: CUSTOM MUST appear last in FreeSWITCH ESL event commands because every
// token following CUSTOM is parsed as a custom event subclass name.
var Events = []string{
	"CHANNEL_CREATE",
	"CHANNEL_PROGRESS_MEDIA",
	"CHANNEL_ANSWER",
	"CHANNEL_BRIDGE",
	"CHANNEL_UNBRIDGE",
	"CHANNEL_HOLD",
	"CHANNEL_UNHOLD",
	"CHANNEL_HANGUP_COMPLETE",
	"DTMF",
	"RECORD_START",
	"RECORD_STOP",
	"HEARTBEAT",
	"BACKGROUND_JOB",
	"CUSTOM",
	"sofia::register",
	"sofia::unregister",
	"callcenter::info",
}

type callState struct {
	direction       string
	caller          string
	callee          string
	agentExt        string
	recording       string
	recordingPaused bool
	gatewayName     string
	tenantID        uint64
	voiceID         uint64
	campaignID      uint64
	leadID          uint64
	acdQueueID      uint64
	voicebotID      uint64
	startedAt       time.Time
	answeredAt      time.Time
}

type callQuality struct {
	mos               *float64
	qualityPct        *float64
	jitterMS          *float64
	packetLossPct     *float64
	pddMS             *int
	hangupDisposition string
	gatewayName       string
}

// CallStore is the CDR sink (satisfied by *store.Store; narrowed for tests).
type CallStore interface {
	UpsertCall(*store.Call) error
}

type Bridge struct {
	Store      CallStore
	Hook       *webhook.Client
	Metrics    *metrics.Metrics
	RedactDTMF bool

	mu    sync.Mutex
	calls map[string]*callState // key: A-leg Unique-ID
}

func New(st CallStore, hook *webhook.Client) *Bridge {
	return &Bridge{Store: st, Hook: hook, calls: make(map[string]*callState)}
}

// SetMetrics attaches the Prometheus metrics registry for call quality histograms.
func (b *Bridge) SetMetrics(m *metrics.Metrics) {
	b.mu.Lock()
	b.Metrics = m
	b.mu.Unlock()
}

// SetRecordingPath records the active recording file path for a call UUID
// (e.g. from manual uuid_record start).
func (b *Bridge) SetRecordingPath(uuid, path string) {
	if uuid == "" || path == "" || strings.Contains(path, "/early-media/") {
		return
	}
	b.mu.Lock()
	st, ok := b.calls[uuid]
	if !ok {
		st = &callState{}
		b.calls[uuid] = st
	}
	st.recording = path
	b.mu.Unlock()
}

// RecordingPath returns the tracked active recording file path for uuid, if any.
func (b *Bridge) RecordingPath(uuid string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if st, ok := b.calls[uuid]; ok {
		return st.recording
	}
	return ""
}

// EmitRecordingPaused updates recording pause state for uuid, persists it on
// the local CDR, and pushes recording.paused / recording.resumed to the webhook.
func (b *Bridge) EmitRecordingPaused(uuid, path string, paused bool) {
	if uuid == "" {
		return
	}
	b.mu.Lock()
	st, ok := b.calls[uuid]
	if !ok {
		st = &callState{}
		b.calls[uuid] = st
	}
	if path != "" {
		st.recording = path
	}
	st.recordingPaused = paused
	b.mu.Unlock()

	event := "recording.resumed"
	if paused {
		event = "recording.paused"
	}
	extra := map[string]any{
		"recording_paused": paused,
		"path":             path,
	}
	b.emit(event, uuid, st, extra, nil)
}

// CallMeta is a snapshot of tracked A-leg call metadata used to enrich
// mod_audio_stream metadata and signed WebSocket URLs.
type CallMeta struct {
	Direction  string
	Caller     string
	Callee     string
	AgentExt   string
	TenantID   uint64
	CampaignID uint64
	LeadID     uint64
	ACDQueueID uint64
	VoicebotID uint64
}

// CallMeta returns tracked metadata for uuid, if the call is currently in-flight.
func (b *Bridge) CallMeta(uuid string) (CallMeta, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st, ok := b.calls[uuid]
	if !ok {
		return CallMeta{}, false
	}
	return CallMeta{
		Direction:  st.direction,
		Caller:     st.caller,
		Callee:     st.callee,
		AgentExt:   st.agentExt,
		TenantID:   st.tenantID,
		CampaignID: st.campaignID,
		LeadID:     st.leadID,
		ACDQueueID: st.acdQueueID,
		VoicebotID: st.voicebotID,
	}, true
}

// EmitVoiceStream pushes voice.stream.started or voice.stream.stopped webhooks
// without modifying local CDR call status or leaking entries in b.calls.
func (b *Bridge) EmitVoiceStream(uuid string, started bool, mode, mixType, sampleRate string, tenantID uint64) {
	if uuid == "" || b.Hook == nil || !b.Hook.Enabled() {
		return
	}
	event := "voice.stream.stopped"
	if started {
		event = "voice.stream.started"
	}
	extra := map[string]any{
		"streaming": started,
	}
	if mode != "" {
		extra["mode"] = mode
	}
	if mixType != "" {
		extra["mix_type"] = mixType
	}
	if sampleRate != "" {
		extra["sample_rate"] = sampleRate
	}
	if tenantID > 0 {
		extra["tenant_id"] = tenantID
	}

	b.mu.Lock()
	st, ok := b.calls[uuid]
	if !ok {
		st = &callState{}
	}
	payload := b.buildPayloadLocked(uuid, st, extra)
	b.mu.Unlock()

	if err := b.Hook.Send(event, payload); err != nil {
		log.Printf("bridge: webhook %s %s: %v", event, uuid, err)
	}
}

// Reconcile compares tracked in-flight calls against FreeSWITCH's live active
// channel UUIDs (called after ESL reconnect) and closes orphaned calls cleanly.
func (b *Bridge) Reconcile(activeUUIDs map[string]bool) int {
	type orphan struct {
		uuid string
		st   *callState
	}
	var orphans []orphan
	b.mu.Lock()
	for uuid, st := range b.calls {
		if !activeUUIDs[uuid] {
			orphans = append(orphans, orphan{uuid: uuid, st: st})
			delete(b.calls, uuid)
		}
	}
	b.mu.Unlock()

	for _, o := range orphans {
		extra := map[string]any{
			"cause":      "ESL_RECONCILE_ORPHAN",
			"reconciled": true,
		}
		b.emit("call.hangup", o.uuid, o.st, extra, nil)
	}
	return len(orphans)
}

// EmitFSRestarted notifies downstream consumers when FreeSWITCH reports a new
// Core-UUID after an ESL reconnect.
func (b *Bridge) EmitFSRestarted(coreUUID string) {
	if b.Hook == nil || !b.Hook.Enabled() {
		return
	}
	payload := map[string]any{
		"core_uuid":    coreUUID,
		"restarted_at": time.Now().UTC().Format(time.RFC3339),
	}
	if err := b.Hook.Send("fs.restarted", payload); err != nil {
		log.Printf("bridge: webhook fs.restarted %s: %v", coreUUID, err)
	}
}

// Handle consumes one parsed ESL event. Only the A-leg is tracked
// (Unique-ID == Channel-Call-UUID); B-legs of bridged calls are skipped so an
// internal extension call yields one CDR row, not two.
func (b *Bridge) Handle(ev map[string]string) {
	evName := ev["Event-Name"]

	// System/agent/queue CUSTOM events do not carry call Unique-ID == Channel-Call-UUID.
	if evName == "CUSTOM" {
		b.handleCustom(ev)
		return
	}

	// 早媒体分类样本是瞬时技术文件，不得冒充正式通话录音回写/转写。
	if (evName == "RECORD_START" || evName == "RECORD_STOP") && strings.Contains(ev["Record-File-Path"], "/early-media/") {
		return
	}

	uuid := ev["Unique-ID"]
	callUUID := ev["Channel-Call-UUID"]
	if uuid == "" {
		return
	}
	if uuid != callUUID {
		// Allow agent B-leg hold/unhold to map onto the tracked A-leg call.
		if (evName == "CHANNEL_HOLD" || evName == "CHANNEL_UNHOLD") && callUUID != "" && b.hasCall(callUUID) {
			uuid = callUUID
		} else {
			return
		}
	}

	// 租户/网关/录音路径标记随任一事件出现即记录（export 发生在拨号计划执行期，
	// CHANNEL_CREATE 时通常还没有；后续事件带出后补齐，webhook 载荷从此完整）。
	if st := b.get(uuid, ev); st != nil {
		b.mu.Lock()
		if id, err := strconv.ParseUint(strings.TrimSpace(ev["variable_cc_tenant_id"]), 10, 64); err == nil && id > 0 {
			st.tenantID = id
		}
		if id, err := strconv.ParseUint(strings.TrimSpace(ev["variable_cc_voice_id"]), 10, 64); err == nil && id > 0 {
			st.voiceID = id
		}
		if id, err := strconv.ParseUint(strings.TrimSpace(ev["variable_cc_campaign_id"]), 10, 64); err == nil && id > 0 {
			st.campaignID = id
		}
		if id, err := strconv.ParseUint(strings.TrimSpace(ev["variable_cc_lead_id"]), 10, 64); err == nil && id > 0 {
			st.leadID = id
		}
		if id, err := strconv.ParseUint(strings.TrimSpace(firstOf(ev, "variable_cc_acd_queue_id", "variable_cc_acd_queue")), 10, 64); err == nil && id > 0 {
			st.acdQueueID = id
		}
		if id, err := strconv.ParseUint(strings.TrimSpace(ev["variable_cc_voicebot_id"]), 10, 64); err == nil && id > 0 {
			st.voicebotID = id
		}
		if recPath := firstOf(ev, "variable_cc_record_path", "variable_record_filename"); recPath != "" && !strings.Contains(recPath, "/early-media/") {
			st.recording = recPath
		}
		if gw := firstOf(ev, "variable_cc_gateway", "variable_sip_gateway_name"); gw != "" {
			st.gatewayName = gw
		}
		b.mu.Unlock()
	}

	switch evName {
	case "CHANNEL_CREATE":
		st := b.get(uuid, ev)
		b.mu.Lock()
		st.direction = direction(ev)
		st.caller = firstOf(ev, "Caller-Caller-ID-Number", "Caller-ANI")
		st.callee = ev["Caller-Destination-Number"]
		st.agentExt = ev["Caller-Destination-Number"]
		if st.startedAt.IsZero() {
			st.startedAt = time.Now()
		}
		b.mu.Unlock()
		b.emit("call.ringing", uuid, st, nil, nil)

	case "CHANNEL_ANSWER":
		st := b.get(uuid, ev)
		b.mu.Lock()
		st.answeredAt = time.Now()
		b.mu.Unlock()
		b.emit("call.answered", uuid, st, nil, nil)

	case "CHANNEL_BRIDGE":
		st := b.get(uuid, ev)
		extra := map[string]any{}
		if other := firstOf(ev, "Other-Leg-Unique-ID", "Bridge-B-Unique-ID"); other != "" {
			extra["other_leg_uuid"] = other
		}
		if peer := firstOf(ev, "Other-Leg-Destination-Number", "Other-Leg-Caller-ID-Number"); peer != "" {
			extra["bridged_to"] = peer
		}
		b.emit("call.bridged", uuid, st, extra, nil)

	case "CHANNEL_UNBRIDGE":
		st := b.get(uuid, ev)
		extra := map[string]any{}
		if other := firstOf(ev, "Other-Leg-Unique-ID", "Bridge-B-Unique-ID"); other != "" {
			extra["other_leg_uuid"] = other
		}
		b.emitWebhookOnly("call.unbridged", uuid, st, extra)

	case "CHANNEL_HOLD":
		st := b.get(uuid, ev)
		b.emitWebhookOnly("call.hold", uuid, st, nil)

	case "CHANNEL_UNHOLD":
		st := b.get(uuid, ev)
		b.emitWebhookOnly("call.unhold", uuid, st, nil)

	case "DTMF":
		digit := ev["DTMF-Digit"]
		if digit == "" {
			return
		}
		st := b.get(uuid, ev)
		b.mu.Lock()
		redact := b.RedactDTMF || st.recordingPaused
		b.mu.Unlock()
		extra := map[string]any{}
		if redact {
			extra["digit"] = "*"
			extra["redacted"] = true
		} else {
			extra["digit"] = digit
		}
		if dur := ev["DTMF-Duration"]; dur != "" {
			extra["duration"] = dur
		}
		if src := ev["DTMF-Source"]; src != "" {
			extra["source"] = src
		}
		b.emitWebhookOnly("call.dtmf", uuid, st, extra)

	case "RECORD_START":
		if path := ev["Record-File-Path"]; path != "" {
			st := b.get(uuid, ev)
			b.mu.Lock()
			st.recording = path
			b.mu.Unlock()
		}

	case "RECORD_STOP":
		st := b.get(uuid, ev)
		b.mu.Lock()
		st.recording = ev["Record-File-Path"]
		b.mu.Unlock()
		b.emit("recording.ready", uuid, st, nil, nil)

	case "CHANNEL_HANGUP_COMPLETE":
		st := b.get(uuid, ev)
		b.mu.Lock()
		trackedGW := st.gatewayName
		b.mu.Unlock()
		q := extractCallQuality(ev, trackedGW)
		extra := map[string]any{"cause": ev["Hangup-Cause"]}
		if sec, err := strconv.Atoi(ev["variable_billsec"]); err == nil {
			extra["duration_sec"] = sec
		}
		if q.mos != nil {
			extra["mos"] = *q.mos
		}
		if q.qualityPct != nil {
			extra["quality_pct"] = *q.qualityPct
		}
		if q.jitterMS != nil {
			extra["jitter_ms"] = *q.jitterMS
		}
		if q.packetLossPct != nil {
			extra["packet_loss_pct"] = *q.packetLossPct
		}
		if q.pddMS != nil {
			extra["pdd_ms"] = *q.pddMS
		}
		if q.hangupDisposition != "" {
			extra["hangup_disposition"] = q.hangupDisposition
		}
		if q.gatewayName != "" {
			extra["gateway_name"] = q.gatewayName
		}
		b.recordQualityMetrics(q)
		b.emit("call.hangup", uuid, st, extra, &q)
		b.mu.Lock()
		delete(b.calls, uuid)
		b.mu.Unlock()
	}
}

func (b *Bridge) handleCustom(ev map[string]string) {
	if b.Hook == nil || !b.Hook.Enabled() {
		return
	}
	subclass := ev["Event-Subclass"]
	switch subclass {
	case "sofia::register", "sofia::unregister":
		ext := firstOf(ev, "from-user", "username", "user")
		payload := map[string]any{}
		if ext != "" {
			payload["ext"] = ext
			payload["agent_ext"] = ext
		}
		if v := firstOf(ev, "realm", "from-host", "domain"); v != "" {
			payload["domain"] = v
		}
		if v := ev["contact"]; v != "" {
			payload["contact"] = v
		}
		if v := ev["network-ip"]; v != "" {
			payload["network_ip"] = v
		}
		if v := ev["network-port"]; v != "" {
			payload["network_port"] = v
		}
		if v := ev["user-agent"]; v != "" {
			payload["user_agent"] = v
		}
		if v := ev["expires"]; v != "" {
			payload["expires"] = v
		}
		if v := ev["profile-name"]; v != "" {
			payload["profile"] = v
		}
		if id, err := strconv.ParseUint(ev["variable_cc_tenant_id"], 10, 64); err == nil && id > 0 {
			payload["tenant_id"] = id
		}
		event := "agent.registered"
		if subclass == "sofia::unregister" {
			event = "agent.unregistered"
		}
		if err := b.Hook.Send(event, payload); err != nil {
			log.Printf("bridge: webhook %s %s: %v", event, ext, err)
		}

	case "callcenter::info":
		payload := map[string]any{}
		if v := ev["CC-Action"]; v != "" {
			payload["action"] = v
		}
		if v := ev["CC-Queue"]; v != "" {
			payload["queue"] = v
		}
		if v := ev["CC-Agent"]; v != "" {
			payload["agent"] = v
		}
		if v := ev["CC-Agent-Status"]; v != "" {
			payload["agent_status"] = v
		}
		if v := ev["CC-Agent-State"]; v != "" {
			payload["agent_state"] = v
		}
		if v := firstOf(ev, "CC-Member-Session-UUID", "CC-Agent-UUID"); v != "" {
			payload["call_id"] = v
		}
		if v := ev["CC-Member-CID-Number"]; v != "" {
			payload["caller"] = v
		}
		if v := ev["CC-Cancel-Reason"]; v != "" {
			payload["cancel_reason"] = v
		}
		if v := ev["CC-Cause"]; v != "" {
			payload["cause"] = v
		}
		if id, err := strconv.ParseUint(ev["variable_cc_tenant_id"], 10, 64); err == nil && id > 0 {
			payload["tenant_id"] = id
		}
		if err := b.Hook.Send("queue.event", payload); err != nil {
			log.Printf("bridge: webhook queue.event %s: %v", ev["CC-Action"], err)
		}
	}
}

func (b *Bridge) recordQualityMetrics(q callQuality) {
	b.mu.Lock()
	m := b.Metrics
	b.mu.Unlock()
	if m == nil {
		return
	}
	if q.mos != nil {
		m.CallMOS.Observe(*q.mos)
	}
	if q.pddMS != nil {
		m.CallPDDSeconds.Observe(float64(*q.pddMS) / 1000.0)
	}
	if q.packetLossPct != nil {
		m.CallPacketLossRatio.Observe(*q.packetLossPct / 100.0)
	}
}

func (b *Bridge) hasCall(uuid string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.calls[uuid]
	return ok
}

// get returns tracked state, backfilling from the event itself when the
// listener (re)connected mid-call and missed CHANNEL_CREATE.
func (b *Bridge) get(uuid string, ev map[string]string) *callState {
	b.mu.Lock()
	defer b.mu.Unlock()
	if st, ok := b.calls[uuid]; ok {
		return st
	}
	st := &callState{
		direction: direction(ev),
		caller:    firstOf(ev, "Caller-Caller-ID-Number", "Caller-ANI"),
		callee:    ev["Caller-Destination-Number"],
		agentExt:  ev["Caller-Destination-Number"],
	}
	b.calls[uuid] = st
	return st
}

func (b *Bridge) buildPayloadLocked(uuid string, st *callState, extra map[string]any) map[string]any {
	payload := map[string]any{
		"call_id":   uuid,
		"direction": st.direction,
		"caller":    st.caller,
		"callee":    st.callee,
		"agent_ext": st.agentExt,
	}
	if st.recording != "" {
		payload["recording"] = st.recording
	}
	if st.tenantID > 0 {
		payload["tenant_id"] = st.tenantID
	}
	if st.voiceID > 0 {
		payload["voice_id"] = st.voiceID
	}
	if st.campaignID > 0 {
		payload["campaign_id"] = st.campaignID
	}
	if st.leadID > 0 {
		payload["lead_id"] = st.leadID
	}
	if st.acdQueueID > 0 {
		payload["acd_queue_id"] = st.acdQueueID
	}
	if st.voicebotID > 0 {
		payload["voicebot_id"] = st.voicebotID
	}
	for k, v := range extra {
		payload[k] = v
	}
	return payload
}

func (b *Bridge) emitWebhookOnly(event, uuid string, st *callState, extra map[string]any) {
	if b.Hook == nil || !b.Hook.Enabled() {
		return
	}
	b.mu.Lock()
	payload := b.buildPayloadLocked(uuid, st, extra)
	b.mu.Unlock()
	if err := b.Hook.Send(event, payload); err != nil {
		log.Printf("bridge: webhook %s %s: %v", event, uuid, err)
	}
}

func (b *Bridge) emit(event, uuid string, st *callState, extra map[string]any, q *callQuality) {
	b.mu.Lock()
	payload := b.buildPayloadLocked(uuid, st, extra)
	rec := &store.Call{
		CallID:          uuid,
		Direction:       st.direction,
		Caller:          st.caller,
		Callee:          st.callee,
		AgentExt:        st.agentExt,
		Recording:       st.recording,
		RecordingPaused: st.recordingPaused,
		GatewayName:     st.gatewayName,
	}
	if !st.startedAt.IsZero() {
		t := st.startedAt
		rec.StartedAt = &t
	}
	if !st.answeredAt.IsZero() {
		t := st.answeredAt
		rec.AnsweredAt = &t
	}
	b.mu.Unlock()

	switch event {
	case "call.ringing":
		rec.Status = "ringing"
	case "call.answered":
		rec.Status = "answered"
	case "call.bridged":
		rec.Status = "bridged"
	case "recording.ready":
		rec.Status = "recording_ready"
	case "call.hangup":
		rec.Status = "hangup"
		now := time.Now()
		rec.EndedAt = &now
	}
	if d, ok := extra["duration_sec"].(int); ok {
		rec.DurationSec = d
	}
	if q != nil {
		rec.MOS = q.mos
		rec.QualityPct = q.qualityPct
		rec.JitterMS = q.jitterMS
		rec.PacketLossPct = q.packetLossPct
		rec.PDDMS = q.pddMS
		rec.HangupDisposition = q.hangupDisposition
		if q.gatewayName != "" {
			rec.GatewayName = q.gatewayName
		}
	}

	if b.Store != nil {
		if err := b.Store.UpsertCall(rec); err != nil {
			log.Printf("bridge: cdr upsert %s %s: %v", event, uuid, err)
		}
	}
	if b.Hook != nil && b.Hook.Enabled() {
		if err := b.Hook.Send(event, payload); err != nil {
			log.Printf("bridge: webhook %s %s: %v", event, uuid, err)
		}
	}
}

func extractCallQuality(ev map[string]string, trackedGateway string) callQuality {
	var q callQuality

	if v, ok := parsePositiveFloat(ev["variable_rtp_audio_in_mos"]); ok {
		q.mos = &v
	}
	if v, ok := parseNonNegFloat(ev["variable_rtp_audio_in_quality_percentage"]); ok {
		q.qualityPct = &v
	}
	if raw := firstOf(ev,
		"variable_rtp_audio_in_jitter_max_variance",
		"variable_rtp_audio_in_jitter_min_variance",
		"variable_rtp_audio_in_jitter_burst_rate",
	); raw != "" {
		if v, ok := parseNonNegFloat(raw); ok {
			q.jitterMS = &v
		}
	}

	if pktRaw := firstOf(ev, "variable_rtp_audio_in_packet_count", "rtp_audio_in_packet_count"); pktRaw != "" {
		if pkts, err := strconv.ParseInt(strings.TrimSpace(pktRaw), 10, 64); err == nil && pkts > 0 {
			skip, _ := strconv.ParseInt(strings.TrimSpace(firstOf(ev, "variable_rtp_audio_in_skip_packet_count", "rtp_audio_in_skip_packet_count")), 10, 64)
			flaw, _ := strconv.ParseInt(strings.TrimSpace(firstOf(ev, "variable_rtp_audio_in_flaw_total", "rtp_audio_in_flaw_total")), 10, 64)
			if skip < 0 {
				skip = 0
			}
			if flaw < 0 {
				flaw = 0
			}
			lost := skip + flaw
			pct := math.Round((float64(lost)/float64(pkts+lost))*10000) / 100
			if pct > 100 {
				pct = 100
			}
			q.packetLossPct = &pct
		}
	}

	if pdd, ok := extractPDDMS(ev); ok {
		q.pddMS = &pdd
	}
	q.hangupDisposition = strings.TrimSpace(ev["variable_sip_hangup_disposition"])
	q.gatewayName = strings.TrimSpace(firstOf(ev, "variable_cc_gateway", "variable_sip_gateway_name"))
	if q.gatewayName == "" {
		q.gatewayName = trackedGateway
	}
	return q
}

func extractPDDMS(ev map[string]string) (int, bool) {
	for _, key := range []string{"variable_progress_media_msec", "variable_progress_msec"} {
		if v, err := strconv.Atoi(strings.TrimSpace(ev[key])); err == nil && v > 0 {
			return v, true
		}
	}
	for _, key := range []string{"variable_progress_mediasec", "variable_progresssec"} {
		if v, err := strconv.Atoi(strings.TrimSpace(ev[key])); err == nil && v > 0 {
			return v * 1000, true
		}
	}
	return 0, false
}

func parsePositiveFloat(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, false
	}
	return v, true
}

func parseNonNegFloat(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, false
	}
	return v, true
}

func direction(ev map[string]string) string {
	if d := ev["Call-Direction"]; d != "" {
		return d
	}
	return ev["Caller-Direction"]
}

func firstOf(ev map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := ev[k]; v != "" {
			return v
		}
	}
	return ""
}
