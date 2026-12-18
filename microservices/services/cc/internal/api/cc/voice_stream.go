package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/go-admin-kit/services/cc/internal/voicegw"
	"github.com/gorilla/websocket"
	"gorm.io/gorm"
)

const voiceStreamReplayWindowSec int64 = 300 // ±5 minutes

// SignVoiceStreamQuery computes the lowercase hex HMAC-SHA256 signature matching
// freeswitch-cc control-api's SignVoiceStreamURL contract:
// hex(HMAC-SHA256(secret, "<call_id>|<tenant_id>|<mode>|<mix_type>|<rate>|<ts>")).
func SignVoiceStreamQuery(secret, callID, tenantID, mode, mixType, rate, ts string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(callID + "|" + tenantID + "|" + mode + "|" + mixType + "|" + rate + "|" + ts))
	return hex.EncodeToString(mac.Sum(nil))
}

func verifyVoiceStreamQuery(secret, callID, tenantID, mode, mixType, rate, tsRaw, sig string, now time.Time) (int, string) {
	if secret == "" {
		return 0, ""
	}
	tsRaw = strings.TrimSpace(tsRaw)
	sig = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(sig), "sha256="))
	if tsRaw == "" || sig == "" {
		return http.StatusUnauthorized, "missing signature or timestamp"
	}
	ts, err := strconv.ParseInt(tsRaw, 10, 64)
	if err != nil {
		return http.StatusUnauthorized, "invalid timestamp"
	}
	diff := now.Unix() - ts
	if diff < 0 {
		diff = -diff
	}
	if diff > voiceStreamReplayWindowSec {
		return http.StatusUnauthorized, "signature expired"
	}
	want := SignVoiceStreamQuery(secret, callID, tenantID, mode, mixType, rate, tsRaw)
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return http.StatusUnauthorized, "invalid signature"
	}
	return 0, ""
}

func parseVoiceStreamRate(raw string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "8000", "8k":
		return 8000, true
	case "16000", "16k":
		return 16000, true
	default:
		return 0, false
	}
}

func normalizeControlAPISampleRate(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", true
	case "8k", "8000":
		return "8k", true
	case "16k", "16000":
		return "16k", true
	default:
		return "", false
	}
}

func validMixType(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "stereo", "mixed", "mono":
		return true
	default:
		return false
	}
}

func validVoiceStreamMode(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "live", "amd", "bot":
		return true
	default:
		return false
	}
}

// InternalVoiceStream handles GET /api/v1/cc/internal/voice-stream —
// HMAC-SHA256 authenticated internal WebSocket ingest for FreeSWITCH mod_audio_stream.
func (s *Server) InternalVoiceStream(c *gin.Context) {
	if s.ProductionMode && s.WebhookSecret == "" {
		fail(c, http.StatusServiceUnavailable, "voice-stream disabled: CC_WEBHOOK_SECRET is not configured")
		return
	}

	callID := strings.TrimSpace(c.Query("call_id"))
	if !fsUUIDRe.MatchString(callID) {
		fail(c, http.StatusBadRequest, "invalid call_id")
		return
	}
	tenantRaw := c.Query("tenant_id")
	modeRaw := c.Query("mode")
	mixRaw := c.Query("mix_type")
	rateRaw := c.Query("rate")
	tsRaw := c.Query("ts")
	sigRaw := c.Query("sig")

	if code, msg := verifyVoiceStreamQuery(s.WebhookSecret, callID, tenantRaw, modeRaw, mixRaw, rateRaw, tsRaw, sigRaw, time.Now()); code != 0 {
		fail(c, code, msg)
		return
	}

	if !validVoiceStreamMode(modeRaw) {
		fail(c, http.StatusBadRequest, "invalid mode")
		return
	}
	if !validMixType(mixRaw) {
		fail(c, http.StatusBadRequest, "invalid mix_type")
		return
	}
	sampleRate, okRate := parseVoiceStreamRate(rateRaw)
	if !okRate {
		fail(c, http.StatusBadRequest, "invalid rate")
		return
	}

	mode := strings.ToLower(strings.TrimSpace(modeRaw))
	if mode == "" {
		mode = "live"
	}
	mixType := strings.ToLower(strings.TrimSpace(mixRaw))
	if mixType == "" {
		mixType = "mono"
	}

	var tenantID uint64
	if strings.TrimSpace(tenantRaw) != "" {
		if parsed, err := strconv.ParseUint(strings.TrimSpace(tenantRaw), 10, 64); err == nil {
			tenantID = parsed
		}
	}
	direction := strings.TrimSpace(c.Query("direction"))
	caller := strings.TrimSpace(c.Query("caller"))
	callee := strings.TrimSpace(c.Query("callee"))
	agentExt := strings.TrimSpace(c.Query("agent_ext"))

	// Resolve tenant & call metadata from cc_calls / cc_agents when query omits tenant_id.
	if s.Store != nil {
		if existing, err := s.Store.GetCallAny(c.Request.Context(), callID); err == nil && existing != nil {
			if tenantID == 0 && existing.TenantID > 0 {
				tenantID = existing.TenantID
			}
			direction = firstNonEmpty(direction, existing.Direction)
			caller = firstNonEmpty(caller, existing.Caller)
			callee = firstNonEmpty(callee, existing.Callee)
			agentExt = firstNonEmpty(agentExt, existing.AgentExt)
		}
		if tenantID == 0 {
			for _, ext := range []string{agentExt, caller} {
				if ext == "" {
					continue
				}
				if bound, err := s.Store.GetAgentByExtensionAny(c.Request.Context(), ext); err == nil && bound != nil {
					tenantID = bound.TenantID
					break
				}
			}
		}
	}
	tenantID = store.EnsureTenant(tenantID)

	gw := s.voiceGateway()
	release, err := gw.AcquireSlot()
	if err != nil {
		fail(c, http.StatusServiceUnavailable, "voice gateway at max stream capacity")
		return
	}
	defer release()

	upgrader := websocket.Upgrader{
		// Internal HMAC-authenticated FreeSWITCH mod_audio_stream client (non-browser).
		CheckOrigin: func(*http.Request) bool { return true },
	}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	if err := gw.ServeConn(c.Request.Context(), conn, voicegw.SessionMeta{
		CallID:     callID,
		TenantID:   tenantID,
		Mode:       mode,
		MixType:    mixType,
		SampleRate: sampleRate,
		Direction:  direction,
		Caller:     caller,
		Callee:     callee,
		AgentExt:   agentExt,
	}); err != nil {
		log.Printf("cc internal voice-stream call=%s: %v", callID, err)
	}
}

type startVoiceStreamReq struct {
	MixType    string `json:"mix_type"`
	SampleRate string `json:"sample_rate"`
	Mode       string `json:"mode"`
}

// StartCallVoiceStream handles POST /api/v1/cc/calls/:uuid/voice-stream/start.
func (s *Server) StartCallVoiceStream(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callUUID := strings.TrimSpace(c.Param("uuid"))
	if !fsUUIDRe.MatchString(callUUID) {
		fail(c, http.StatusBadRequest, "invalid call uuid")
		return
	}
	if !s.FS.Enabled() {
		fail(c, http.StatusBadRequest, "CC_FS_API_BASE is not configured")
		return
	}

	var req startVoiceStreamReq
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			fail(c, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	if !validMixType(req.MixType) {
		fail(c, http.StatusBadRequest, "invalid mix_type")
		return
	}
	sampleRate, okRate := normalizeControlAPISampleRate(req.SampleRate)
	if !okRate {
		fail(c, http.StatusBadRequest, "invalid sample_rate")
		return
	}
	if !validVoiceStreamMode(req.Mode) {
		fail(c, http.StatusBadRequest, "invalid mode")
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "live"
	}

	call, allowed := s.loadOwnedCallForControl(c, agent.TenantID, isPlatformAdmin(agent), callUUID)
	if !allowed {
		return
	}

	fsReq := fsclient.AudioStreamStartRequest{
		MixType:    strings.ToLower(strings.TrimSpace(req.MixType)),
		SampleRate: sampleRate,
		Mode:       mode,
		TenantID:   agent.TenantID,
	}
	if call != nil {
		fsReq.TenantID = call.TenantID
		fsReq.Caller = call.Caller
		fsReq.Callee = call.Callee
		fsReq.AgentExt = call.AgentExt
		fsReq.Direction = call.Direction
	}

	if _, err := s.FS.StartAudioStream(c.Request.Context(), callUUID, fsReq); err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	ok(c, gin.H{"call_id": callUUID, "streaming": true})
}

// StopCallVoiceStream handles POST /api/v1/cc/calls/:uuid/voice-stream/stop.
func (s *Server) StopCallVoiceStream(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callUUID := strings.TrimSpace(c.Param("uuid"))
	if !fsUUIDRe.MatchString(callUUID) {
		fail(c, http.StatusBadRequest, "invalid call uuid")
		return
	}
	if !s.FS.Enabled() {
		fail(c, http.StatusBadRequest, "CC_FS_API_BASE is not configured")
		return
	}
	if _, allowed := s.loadOwnedCallForControl(c, agent.TenantID, isPlatformAdmin(agent), callUUID); !allowed {
		return
	}

	if _, err := s.FS.StopAudioStream(c.Request.Context(), callUUID); err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	ok(c, gin.H{"call_id": callUUID, "streaming": false})
}

// loadOwnedCallForControl mirrors PauseCallRecording's tenant ownership check:
// regular tenants must own the call in cc_calls (403 otherwise); platform admins pass through.
func (s *Server) loadOwnedCallForControl(c *gin.Context, tenantID uint64, platformAdmin bool, callUUID string) (*store.Call, bool) {
	if !platformAdmin {
		if s.Store == nil {
			fail(c, http.StatusForbidden, "call not in your tenant")
			return nil, false
		}
		found, err := s.Store.GetCall(c.Request.Context(), tenantID, callUUID)
		if err != nil {
			if store.IsNotFound(err) {
				fail(c, http.StatusForbidden, "call not in your tenant")
			} else {
				fail(c, http.StatusInternalServerError, "load call failed")
			}
			return nil, false
		}
		return found, true
	}
	if s.Store != nil {
		if found, err := s.Store.GetCallAny(c.Request.Context(), callUUID); err == nil {
			return found, true
		}
	}
	return nil, true
}

// GetCallLiveTranscript handles GET /api/v1/cc/calls/:uuid/live-transcript.
func (s *Server) GetCallLiveTranscript(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callUUID := strings.TrimSpace(c.Param("uuid"))
	if !fsUUIDRe.MatchString(callUUID) {
		fail(c, http.StatusBadRequest, "invalid call uuid")
		return
	}

	tenantID := agent.TenantID
	var call *store.Call
	var err error
	if isPlatformAdmin(agent) {
		call, err = s.Store.GetCallAny(c.Request.Context(), callUUID)
		if err == nil && call != nil && call.TenantID > 0 {
			tenantID = call.TenantID
		}
	} else {
		call, err = s.Store.GetCall(c.Request.Context(), tenantID, callUUID)
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "call not found")
			return
		}
		fail(c, http.StatusInternalServerError, "load call failed")
		return
	}

	segments, err := s.Store.ListLiveTranscriptSegments(c.Request.Context(), tenantID, callUUID, 500)
	if err != nil {
		fail(c, http.StatusInternalServerError, "load live transcript failed")
		return
	}
	alerts, _, err := s.Store.ListLiveAlerts(c.Request.Context(), store.ListLiveAlertsQuery{
		TenantID: tenantID,
		CallID:   callUUID,
		Page:     1,
		PageSize: 100,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, "load live alerts failed")
		return
	}

	streaming := false
	if s.VoiceGW != nil {
		streaming = s.VoiceGW.IsStreaming(tenantID, callUUID)
	}
	ok(c, gin.H{
		"call_id":        callUUID,
		"streaming":      streaming,
		"amd_result":     call.AMDResult,
		"amd_latency_ms": call.AMDLatencyMS,
		"segments":       segments,
		"alerts":         alerts,
	})
}

// ListLiveAlerts handles GET /api/v1/cc/live-alerts?call_id=&acknowledged=&page=&page_size=.
func (s *Server) ListLiveAlerts(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callID := strings.TrimSpace(c.Query("call_id"))
	if callID != "" && !fsUUIDRe.MatchString(callID) {
		fail(c, http.StatusBadRequest, "invalid call_id")
		return
	}
	var ackFilter *bool
	if raw := strings.TrimSpace(c.Query("acknowledged")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			fail(c, http.StatusBadRequest, "invalid acknowledged filter")
			return
		}
		ackFilter = &v
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page <= 0 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}

	list, total, err := s.Store.ListLiveAlerts(c.Request.Context(), store.ListLiveAlertsQuery{
		TenantID:     agent.TenantID,
		CallID:       callID,
		Acknowledged: ackFilter,
		Page:         page,
		PageSize:     pageSize,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, "list live alerts failed")
		return
	}
	ok(c, gin.H{
		"list":      list,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// AckLiveAlert handles POST /api/v1/cc/live-alerts/:id/ack.
func (s *Server) AckLiveAlert(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid alert id")
		return
	}
	alert, err := s.Store.AckLiveAlert(c.Request.Context(), agent.TenantID, id, agent.UserID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "alert not found")
			return
		}
		fail(c, http.StatusInternalServerError, "ack alert failed")
		return
	}

	if s.Hub != nil {
		acked := true
		s.Hub.BroadcastTenant(agent.TenantID, hub.Event{
			Type:           "call.alert.acked",
			CallID:         alert.CallID,
			ID:             alert.ID,
			Acknowledged:   &acked,
			AcknowledgedBy: alert.AcknowledgedBy,
			Payload: map[string]any{
				"id":              alert.ID,
				"call_id":         alert.CallID,
				"acknowledged":    true,
				"acknowledged_by": alert.AcknowledgedBy,
			},
			TS: time.Now().UnixMilli(),
		})
	}
	ok(c, gin.H{
		"id":              alert.ID,
		"call_id":         alert.CallID,
		"acknowledged":    true,
		"acknowledged_by": alert.AcknowledgedBy,
	})
}
