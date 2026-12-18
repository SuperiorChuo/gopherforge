package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Phase 2: Distributed ACD (park-moh, broadcast, bridge-agent) and predictive
// dialer originate execution primitives. All user-supplied parameters undergo
// strict allowlist validation and anti-injection checks before building ESL
// commands.

const (
	defaultACDMOHPath         = "local_stream://moh"
	defaultACDRingTimeoutSec  = 25
	minACDRingTimeoutSec      = 5
	maxACDRingTimeoutSec      = 120
	defaultDialerRingTimeout  = 35
	minDialerRingTimeoutSec   = 10
	maxDialerRingTimeoutSec   = 90
	maxACDMediaPathLen        = 256
)

var (
	// acdAgentExtRe accepts numeric extensions and safe SIP user identifiers.
	acdAgentExtRe = regexp.MustCompile(`^[A-Za-z0-9_-]{2,32}$`)
	// acdCallerIDNumRe accepts phone numbers / caller IDs without ESL metacharacters.
	acdCallerIDNumRe = regexp.MustCompile(`^[0-9+*#-]{1,32}$`)
	// acdCallerIDNameRe accepts display names (CJK/ASCII/space/basic punctuation) with no ESL delimiters.
	acdCallerIDNameRe = regexp.MustCompile(`^[\p{Han}A-Za-z0-9 _.+-]{1,64}$`)
	// acdLocalStreamRe restricts local_stream:// names to safe identifiers.
	acdLocalStreamRe = regexp.MustCompile(`^local_stream://[A-Za-z0-9_-]{1,64}(/[A-Za-z0-9_-]{1,32})?$`)
	// acdToneStreamRe strictly allows numeric TGML tone_stream:// definitions.
	acdToneStreamRe = regexp.MustCompile(`^tone_stream://(?:L=-?[0-9]{1,3};)?%\([0-9]{1,5}(?:,[0-9]{1,5}){1,4}\)(?:;%\([0-9]{1,5}(?:,[0-9]{1,5}){1,4}\))*(?:;loops=-?[0-9]{1,3})?$`)
	// acdRelMediaRe allows safe relative paths under prompts/, moh/, or ivr/.
	acdRelMediaRe = regexp.MustCompile(`^(prompts|moh|ivr)/([A-Za-z0-9_-]+/)*[A-Za-z0-9._-]{1,128}\.(wav|mp3|ogg|flac)$`)
	// acdAbsMediaRe allows safe absolute paths strictly under FreeSWITCH prompts, moh, or sounds roots.
	acdAbsMediaRe = regexp.MustCompile(`^/(etc/freeswitch/(prompts|moh)|usr/share/freeswitch/sounds)/([A-Za-z0-9_-]+/)*[A-Za-z0-9._-]{1,128}\.(wav|mp3|ogg|flac)$`)
)

// hasForbiddenESLVarChars rejects control characters and FreeSWITCH ESL
// originate channel-variable delimiters/expansion characters.
func hasForbiddenESLVarChars(s string) bool {
	if hasControlChars(s) {
		return true
	}
	return strings.ContainsAny(s, ",{}[];'\"\\`$|&<>=")
}

// formatESLVarValue quotes a pre-validated ESL channel variable value when it
// contains whitespace. Callers must ensure hasForbiddenESLVarChars(v) is false.
func formatESLVarValue(v string) string {
	if strings.ContainsRune(v, ' ') {
		return "'" + v + "'"
	}
	return v
}

// validateSafeMediaPath enforces an allowlist over FreeSWITCH media paths:
// local_stream://, strict TGML tone_stream://, and audio files strictly inside
// prompts/moh/ivr/sounds without path traversal or ESL metacharacters.
func validateSafeMediaPath(raw string) (string, error) {
	if hasControlChars(raw) {
		return "", errors.New("media path contains invalid control characters")
	}
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", errors.New("media path required")
	}
	if len(p) > maxACDMediaPathLen {
		return "", errors.New("media path too long")
	}
	if strings.Contains(p, "..") || strings.ContainsAny(p, " \t\r\n\\'`\"${}|&<>?*[]") {
		return "", errors.New("invalid media path")
	}
	if strings.HasPrefix(p, "local_stream://") {
		if !acdLocalStreamRe.MatchString(p) {
			return "", errors.New("invalid local_stream media path")
		}
		return p, nil
	}
	if strings.HasPrefix(p, "tone_stream://") {
		if !acdToneStreamRe.MatchString(p) {
			return "", errors.New("invalid tone_stream media path")
		}
		return p, nil
	}
	// File paths must never contain commas or semicolons.
	if strings.ContainsAny(p, ",;:") {
		return "", errors.New("invalid media path")
	}
	if strings.HasPrefix(p, "/") {
		if path.Clean(p) != p || !acdAbsMediaRe.MatchString(p) {
			return "", errors.New("media path outside allowed prompts/moh directories")
		}
		return p, nil
	}
	if path.Clean(p) != p || !acdRelMediaRe.MatchString(p) {
		return "", errors.New("media path must be under prompts/, moh/, ivr/, local_stream://, or tone_stream://")
	}
	return p, nil
}

func (s *Server) runACDAPI(cmd string) (string, error) {
	if hasControlChars(cmd) {
		return "", errors.New("esl command contains invalid control characters")
	}
	if s.ESL == nil {
		return "", errors.New("ESL unavailable")
	}
	out, err := s.ESL.API(cmd)
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(out)
	if strings.HasPrefix(trimmed, "-ERR") {
		return "", errors.New(trimmed)
	}
	return trimmed, nil
}

func (s *Server) runACDBgapi(cmd string) (string, string, error) {
	if hasControlChars(cmd) {
		return "", "", errors.New("esl command contains invalid control characters")
	}
	if s.ESL == nil {
		return "", "", errors.New("ESL unavailable")
	}
	reply, jobUUID, err := s.ESL.BgapiWithJob(cmd)
	if err != nil {
		return "", "", err
	}
	trimmed := strings.TrimSpace(reply)
	if strings.HasPrefix(trimmed, "-ERR") {
		return "", "", errors.New(trimmed)
	}
	return trimmed, jobUUID, nil
}

func (s *Server) recordACDBridgeMetric(result string) {
	if s.Metrics != nil && s.Metrics.ACDBridgeAttemptsTotal != nil {
		s.Metrics.ACDBridgeAttemptsTotal.WithLabelValues(result).Inc()
	}
}

func (s *Server) recordDialerOriginateMetric(result string) {
	if s.Metrics != nil && s.Metrics.DialerOriginatesTotal != nil {
		s.Metrics.DialerOriginatesTotal.WithLabelValues(result).Inc()
	}
}

type acdParkMOHReq struct {
	MOHPath          string `json:"moh_path"`
	AnnouncementPath string `json:"announcement_path"`
}

// parkCallMOH handles POST /v1/calls/:uuid/park-moh — marks cc_acd_parked=1,
// sets optional MOH/announcement variables, and transfers the channel to the
// acd_park XML default extension so MOH loops cleanly until Go ACD bridges it.
func (s *Server) parkCallMOH(c *gin.Context) {
	callUUID := c.Param("uuid")
	if hasControlChars(callUUID) || !uuidRe.MatchString(callUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}

	var req acdParkMOHReq
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
	}

	if hasControlChars(req.MOHPath) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid moh_path: contains invalid control characters"})
		return
	}
	mohPath := defaultACDMOHPath
	if strings.TrimSpace(req.MOHPath) != "" {
		validated, err := validateSafeMediaPath(req.MOHPath)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid moh_path: " + err.Error()})
			return
		}
		mohPath = validated
	}

	if hasControlChars(req.AnnouncementPath) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid announcement_path: contains invalid control characters"})
		return
	}
	var announcementPath string
	if strings.TrimSpace(req.AnnouncementPath) != "" {
		validated, err := validateSafeMediaPath(req.AnnouncementPath)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid announcement_path: " + err.Error()})
			return
		}
		announcementPath = validated
	}

	if _, err := s.runACDAPI(fmt.Sprintf("uuid_setvar %s cc_acd_parked 1", callUUID)); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	if _, err := s.runACDAPI(fmt.Sprintf("uuid_setvar %s cc_acd_moh %s", callUUID, mohPath)); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	if announcementPath != "" {
		if _, err := s.runACDAPI(fmt.Sprintf("uuid_setvar %s cc_acd_announcement %s", callUUID, announcementPath)); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
	}
	if _, err := s.runACDAPI(fmt.Sprintf("uuid_transfer %s acd_park XML default", callUUID)); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	resp := gin.H{
		"call_id":  callUUID,
		"parked":   true,
		"moh_path": mohPath,
	}
	if announcementPath != "" {
		resp["announcement_path"] = announcementPath
	}
	c.JSON(http.StatusOK, resp)
}

type acdBroadcastReq struct {
	MediaPath string `json:"media_path" binding:"required"`
	Leg       string `json:"leg"`
}

// broadcastCall handles POST /v1/calls/:uuid/broadcast — plays an allowlisted
// prompt/MOH/stream onto the specified leg via `uuid_broadcast`.
func (s *Server) broadcastCall(c *gin.Context) {
	callUUID := c.Param("uuid")
	if hasControlChars(callUUID) || !uuidRe.MatchString(callUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}

	var req acdBroadcastReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "media_path required"})
		return
	}

	mediaPath, err := validateSafeMediaPath(req.MediaPath)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid media_path: " + err.Error()})
		return
	}

	if hasControlChars(req.Leg) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid leg"})
		return
	}
	leg := strings.TrimSpace(req.Leg)
	if leg == "" {
		leg = "aleg"
	}
	if leg != "aleg" && leg != "bleg" && leg != "both" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "leg must be aleg, bleg, or both"})
		return
	}

	if _, err := s.runACDAPI(fmt.Sprintf("uuid_broadcast %s %s %s", callUUID, mediaPath, leg)); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"call_id":    callUUID,
		"media_path": mediaPath,
		"leg":        leg,
	})
}

type acdBridgeAgentReq struct {
	AgentExt       string `json:"agent_ext" binding:"required"`
	RingTimeoutSec int    `json:"ring_timeout_sec"`
	CallerIDName   string `json:"caller_id_name"`
	CallerIDNumber string `json:"caller_id_number"`
	TenantID       uint64 `json:"tenant_id"`
	QueueID        uint64 `json:"queue_id"`
}

// bridgeAgentCall handles POST /v1/calls/:uuid/bridge-agent — rings an agent
// extension via non-blocking bgapi originate and bridges to the parked caller
// channel upon answer.
func (s *Server) bridgeAgentCall(c *gin.Context) {
	callerUUID := c.Param("uuid")
	if hasControlChars(callerUUID) || !uuidRe.MatchString(callerUUID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}

	var req acdBridgeAgentReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent_ext required"})
		return
	}

	if hasForbiddenESLVarChars(req.AgentExt) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid agent_ext"})
		return
	}
	agentExt := strings.TrimSpace(req.AgentExt)
	if !acdAgentExtRe.MatchString(agentExt) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid agent_ext"})
		return
	}

	ringTimeout := req.RingTimeoutSec
	if ringTimeout == 0 {
		ringTimeout = defaultACDRingTimeoutSec
	} else if ringTimeout < minACDRingTimeoutSec || ringTimeout > maxACDRingTimeoutSec {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ring_timeout_sec must be between 5 and 120"})
		return
	}

	var cidName string
	if req.CallerIDName != "" {
		if hasForbiddenESLVarChars(req.CallerIDName) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid caller_id_name"})
			return
		}
		cidName = strings.TrimSpace(req.CallerIDName)
		if cidName != "" && !acdCallerIDNameRe.MatchString(cidName) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid caller_id_name"})
			return
		}
	}

	var cidNum string
	if req.CallerIDNumber != "" {
		if hasForbiddenESLVarChars(req.CallerIDNumber) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid caller_id_number"})
			return
		}
		cidNum = strings.TrimSpace(req.CallerIDNumber)
		if cidNum != "" && !acdCallerIDNumRe.MatchString(cidNum) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid caller_id_number"})
			return
		}
	}

	vars := []string{
		"ignore_early_media=true",
		fmt.Sprintf("origination_timeout=%d", ringTimeout),
		fmt.Sprintf("originate_timeout=%d", ringTimeout),
	}
	if cidName != "" {
		vars = append(vars, "origination_caller_id_name="+formatESLVarValue(cidName))
	}
	if cidNum != "" {
		vars = append(vars, "origination_caller_id_number="+cidNum)
	}
	vars = append(vars,
		"RECORD_STEREO=true",
		"cc_acd_call_id="+callerUUID,
		"cc_agent_ext="+agentExt,
	)
	if req.TenantID > 0 {
		vars = append(vars, fmt.Sprintf("cc_tenant_id=%d", req.TenantID))
	}
	if req.QueueID > 0 {
		vars = append(vars, fmt.Sprintf("cc_acd_queue=%d", req.QueueID))
	}

	cmd := fmt.Sprintf("originate {%s}user/%s@$${domain} &bridge(%s)", strings.Join(vars, ","), agentExt, callerUUID)
	_, jobUUID, err := s.runACDBgapi(cmd)
	if err != nil {
		s.recordACDBridgeMetric("error")
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	s.recordACDBridgeMetric("ok")
	c.JSON(http.StatusOK, gin.H{
		"caller_uuid": callerUUID,
		"agent_ext":   agentExt,
		"job_uuid":    jobUUID,
	})
}

type dialerOriginateReq struct {
	CallID         string `json:"call_id"`
	Number         string `json:"number" binding:"required"`
	Gateway        string `json:"gateway"`
	CallerID       string `json:"caller_id"`
	CampaignID     uint64 `json:"campaign_id" binding:"required"`
	LeadID         uint64 `json:"lead_id" binding:"required"`
	TenantID       uint64 `json:"tenant_id" binding:"required"`
	QueueID        uint64 `json:"queue_id"`
	RingTimeoutSec int    `json:"ring_timeout_sec"`
	EnableAMD      bool   `json:"enable_amd"`
	ParkOnAnswer   *bool  `json:"park_on_answer"`
}

// dialerOriginate handles POST /v1/dialer/originate — originates a predictive or
// progressive outbound leg via LCR/explicit gateway with campaign/lead/ACD
// channel variables and routes answered calls to `acd_park XML default` (when
// park_on_answer is true/omitted) or `&park()`.
func (s *Server) dialerOriginate(c *gin.Context) {
	var req dialerOriginateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "number, campaign_id, lead_id, and tenant_id are required"})
		return
	}

	if hasForbiddenESLVarChars(req.Number) || hasForbiddenESLVarChars(req.Gateway) ||
		hasForbiddenESLVarChars(req.CallerID) || hasControlChars(req.CallID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request contains invalid characters"})
		return
	}

	number := strings.TrimSpace(req.Number)
	if !numberRe.MatchString(number) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid number"})
		return
	}

	gwReq := strings.TrimSpace(req.Gateway)
	if gwReq != "" && !gatewayRe.MatchString(gwReq) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid gateway"})
		return
	}

	callerIDOverride := strings.TrimSpace(req.CallerID)
	if callerIDOverride != "" && !acdCallerIDNumRe.MatchString(callerIDOverride) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid caller_id"})
		return
	}

	callID := strings.TrimSpace(req.CallID)
	if callID == "" {
		callID = uuid.NewString()
	} else if !callUUIDRe.MatchString(callID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid call_id"})
		return
	}

	ringTimeout := req.RingTimeoutSec
	if ringTimeout == 0 {
		ringTimeout = defaultDialerRingTimeout
	} else if ringTimeout < minDialerRingTimeoutSec || ringTimeout > maxDialerRingTimeoutSec {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ring_timeout_sec must be between 10 and 90"})
		return
	}

	var gwName, dest, cid string
	if src := s.gateways(); src != nil {
		g, err := s.pickAnnounceGateway(src, number, gwReq)
		if err != nil {
			s.recordDialerOriginateMetric("error")
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		gwName = g.Name
		dest, cid = announceDest(*g, number)
	} else {
		if gwReq == "" {
			s.recordDialerOriginateMetric("error")
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "gateway store unavailable"})
			return
		}
		gwName = gwReq
		dest = number
		cid = number
	}
	if callerIDOverride != "" {
		cid = callerIDOverride
	}
	if !gatewayRe.MatchString(gwName) || !numberRe.MatchString(dest) || !acdCallerIDNumRe.MatchString(cid) {
		s.recordDialerOriginateMetric("error")
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid resolved gateway, destination, or caller_id"})
		return
	}

	vars := []string{
		"ignore_early_media=true",
		"origination_uuid=" + callID,
		fmt.Sprintf("origination_timeout=%d", ringTimeout),
		fmt.Sprintf("originate_timeout=%d", ringTimeout),
		"origination_caller_id_number=" + cid,
		"origination_caller_id_name=cc-dialer",
		"RECORD_STEREO=true",
		"cc_risk_checked=1",
		"cc_gateway=" + gwName,
		fmt.Sprintf("cc_campaign_id=%d", req.CampaignID),
		fmt.Sprintf("cc_lead_id=%d", req.LeadID),
		fmt.Sprintf("cc_tenant_id=%d", req.TenantID),
	}
	if req.QueueID > 0 {
		vars = append(vars, fmt.Sprintf("cc_acd_queue=%d", req.QueueID))
	}
	if req.EnableAMD {
		vars = append(vars, "cc_early_media=1")
	}

	parkOnAnswer := req.ParkOnAnswer == nil || *req.ParkOnAnswer
	target := "&park()"
	if parkOnAnswer {
		target = "acd_park XML default"
	}

	cmd := fmt.Sprintf("originate {%s}sofia/gateway/%s/%s %s", strings.Join(vars, ","), gwName, dest, target)
	_, jobUUID, err := s.runACDBgapi(cmd)
	if err != nil {
		s.recordDialerOriginateMetric("error")
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	s.recordDialerOriginateMetric("ok")
	c.JSON(http.StatusOK, gin.H{
		"call_id":     callID,
		"gateway":     gwName,
		"caller_id":   cid,
		"campaign_id": req.CampaignID,
		"lead_id":     req.LeadID,
		"job_uuid":    jobUUID,
	})
}
