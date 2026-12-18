package api

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/go-admin-kit/services/cc/internal/voicebot"
	"gorm.io/gorm"
)

// voicebotCallIDRe accepts both FreeSWITCH UUIDs and operator simulation IDs (e.g. sim-call-...).
var voicebotCallIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{4,128}$`)

// ---------- AI Voicebot CRUD ----------

// ListVoicebots handles GET /api/v1/cc/voicebots.
func (s *Server) ListVoicebots(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	items, err := s.Store.ListVoicebots(c.Request.Context(), agent.TenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "list voicebots failed")
		return
	}
	if items == nil {
		items = []store.Voicebot{}
	}
	ok(c, gin.H{"items": items})
}

type voicebotSaveReq struct {
	Code             string `json:"code"`
	Name             string `json:"name"`
	AgentID          uint64 `json:"agent_id"`
	ModelID          uint64 `json:"model_id"`
	CollectionID     uint64 `json:"collection_id"`
	SystemPrompt     string `json:"system_prompt"`
	Greeting         string `json:"greeting"`
	VoiceName        string `json:"voice_name"`
	TTSModel         string `json:"tts_model"`
	ASRProvider      string `json:"asr_provider"`
	EnableTools      *bool  `json:"enable_tools"`
	MaxTurns         int    `json:"max_turns"`
	SilenceTimeoutMS int    `json:"silence_timeout_ms"`
	BargeInEnabled   *bool  `json:"barge_in_enabled"`
	HandoffQueueID   uint64 `json:"handoff_queue_id"`
	HandoffKeywords  string `json:"handoff_keywords"`
	AutoCreateTicket *bool  `json:"auto_create_ticket"`
	Enabled          *bool  `json:"enabled"`
}

// CreateVoicebot handles POST /api/v1/cc/voicebots.
func (s *Server) CreateVoicebot(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req voicebotSaveReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	asrProvider, okASR := store.NormalizeVoicebotASRProvider(req.ASRProvider)
	if !okASR {
		fail(c, http.StatusBadRequest, "invalid asr_provider")
		return
	}
	if req.MaxTurns != 0 && (req.MaxTurns < 1 || req.MaxTurns > 100) {
		fail(c, http.StatusBadRequest, "max_turns must be between 1 and 100")
		return
	}
	if req.SilenceTimeoutMS != 0 && (req.SilenceTimeoutMS < 200 || req.SilenceTimeoutMS > 15000) {
		fail(c, http.StatusBadRequest, "silence_timeout_ms must be between 200 and 15000")
		return
	}

	enableTools := true
	if req.EnableTools != nil {
		enableTools = *req.EnableTools
	}
	bargeInEnabled := true
	if req.BargeInEnabled != nil {
		bargeInEnabled = *req.BargeInEnabled
	}
	autoCreateTicket := true
	if req.AutoCreateTicket != nil {
		autoCreateTicket = *req.AutoCreateTicket
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	bot := &store.Voicebot{
		TenantID:         agent.TenantID,
		Code:             strings.TrimSpace(req.Code),
		Name:             name,
		AgentID:          req.AgentID,
		ModelID:          req.ModelID,
		CollectionID:     req.CollectionID,
		SystemPrompt:     req.SystemPrompt,
		Greeting:         req.Greeting,
		VoiceName:        strings.TrimSpace(req.VoiceName),
		TTSModel:         strings.TrimSpace(req.TTSModel),
		ASRProvider:      asrProvider,
		EnableTools:      enableTools,
		MaxTurns:         req.MaxTurns,
		SilenceTimeoutMS: req.SilenceTimeoutMS,
		BargeInEnabled:   bargeInEnabled,
		HandoffQueueID:   req.HandoffQueueID,
		HandoffKeywords:  strings.TrimSpace(req.HandoffKeywords),
		AutoCreateTicket: autoCreateTicket,
		Enabled:          enabled,
	}
	if err := s.Store.CreateVoicebot(c.Request.Context(), bot); err != nil {
		if isDuplicateError(err) {
			fail(c, http.StatusConflict, "voicebot code already exists")
			return
		}
		fail(c, http.StatusInternalServerError, "create voicebot failed")
		return
	}
	ok(c, gin.H{"voicebot": bot})
}

// UpdateVoicebot handles PUT /api/v1/cc/voicebots/:id.
func (s *Server) UpdateVoicebot(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Code             *string `json:"code"`
		Name             *string `json:"name"`
		AgentID          *uint64 `json:"agent_id"`
		ModelID          *uint64 `json:"model_id"`
		CollectionID     *uint64 `json:"collection_id"`
		SystemPrompt     *string `json:"system_prompt"`
		Greeting         *string `json:"greeting"`
		VoiceName        *string `json:"voice_name"`
		TTSModel         *string `json:"tts_model"`
		ASRProvider      *string `json:"asr_provider"`
		EnableTools      *bool   `json:"enable_tools"`
		MaxTurns         *int    `json:"max_turns"`
		SilenceTimeoutMS *int    `json:"silence_timeout_ms"`
		BargeInEnabled   *bool   `json:"barge_in_enabled"`
		HandoffQueueID   *uint64 `json:"handoff_queue_id"`
		HandoffKeywords  *string `json:"handoff_keywords"`
		AutoCreateTicket *bool   `json:"auto_create_ticket"`
		Enabled          *bool   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	updates := map[string]any{}
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n == "" {
			fail(c, http.StatusBadRequest, "name cannot be empty")
			return
		}
		updates["name"] = store.TruncateRunes(n, 128)
	}
	if req.Code != nil {
		code := strings.TrimSpace(*req.Code)
		if code == "" {
			fail(c, http.StatusBadRequest, "code cannot be empty")
			return
		}
		updates["code"] = store.TruncateRunes(code, 64)
	}
	if req.AgentID != nil {
		updates["agent_id"] = *req.AgentID
	}
	if req.ModelID != nil {
		updates["model_id"] = *req.ModelID
	}
	if req.CollectionID != nil {
		updates["collection_id"] = *req.CollectionID
	}
	if req.SystemPrompt != nil {
		updates["system_prompt"] = *req.SystemPrompt
	}
	if req.Greeting != nil {
		updates["greeting"] = *req.Greeting
	}
	if req.VoiceName != nil {
		updates["voice_name"] = store.TruncateRunes(strings.TrimSpace(*req.VoiceName), 64)
	}
	if req.TTSModel != nil {
		updates["tts_model"] = store.TruncateRunes(strings.TrimSpace(*req.TTSModel), 64)
	}
	if req.ASRProvider != nil {
		asr, okASR := store.NormalizeVoicebotASRProvider(*req.ASRProvider)
		if !okASR {
			fail(c, http.StatusBadRequest, "invalid asr_provider")
			return
		}
		updates["asr_provider"] = asr
	}
	if req.EnableTools != nil {
		updates["enable_tools"] = *req.EnableTools
	}
	if req.MaxTurns != nil {
		if *req.MaxTurns < 1 || *req.MaxTurns > 100 {
			fail(c, http.StatusBadRequest, "max_turns must be between 1 and 100")
			return
		}
		updates["max_turns"] = *req.MaxTurns
	}
	if req.SilenceTimeoutMS != nil {
		if *req.SilenceTimeoutMS < 200 || *req.SilenceTimeoutMS > 15000 {
			fail(c, http.StatusBadRequest, "silence_timeout_ms must be between 200 and 15000")
			return
		}
		updates["silence_timeout_ms"] = *req.SilenceTimeoutMS
	}
	if req.BargeInEnabled != nil {
		updates["barge_in_enabled"] = *req.BargeInEnabled
	}
	if req.HandoffQueueID != nil {
		updates["handoff_queue_id"] = *req.HandoffQueueID
	}
	if req.HandoffKeywords != nil {
		updates["handoff_keywords"] = strings.TrimSpace(*req.HandoffKeywords)
	}
	if req.AutoCreateTicket != nil {
		updates["auto_create_ticket"] = *req.AutoCreateTicket
	}
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}

	updated, err := s.Store.UpdateVoicebot(c.Request.Context(), agent.TenantID, id, updates)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "voicebot not found")
			return
		}
		if isDuplicateError(err) {
			fail(c, http.StatusConflict, "voicebot code already exists")
			return
		}
		fail(c, http.StatusInternalServerError, "update voicebot failed")
		return
	}
	ok(c, gin.H{"voicebot": updated})
}

// DeleteVoicebot handles DELETE /api/v1/cc/voicebots/:id.
func (s *Server) DeleteVoicebot(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.Store.DeleteVoicebot(c.Request.Context(), agent.TenantID, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "voicebot not found")
			return
		}
		fail(c, http.StatusInternalServerError, "delete voicebot failed")
		return
	}
	ok(c, gin.H{"deleted": true})
}

// ---------- Call Voicebot Control & Interactive Turns ----------

// StartCallVoicebot handles POST /api/v1/cc/calls/:uuid/voicebot/start.
func (s *Server) StartCallVoicebot(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callUUID := strings.TrimSpace(c.Param("uuid"))
	if !voicebotCallIDRe.MatchString(callUUID) {
		fail(c, http.StatusBadRequest, "invalid call uuid")
		return
	}
	var req struct {
		BotID        uint64 `json:"bot_id"`
		CallerNumber string `json:"caller_number"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.BotID == 0 {
		fail(c, http.StatusBadRequest, "bot_id is required")
		return
	}

	// Enforce tenant ownership if callUUID already belongs to another tenant's call or active bot session.
	if !isPlatformAdmin(agent) {
		if s.Store != nil {
			if existing, err := s.Store.GetCallAny(c.Request.Context(), callUUID); err == nil && existing != nil && existing.TenantID != agent.TenantID {
				fail(c, http.StatusForbidden, "call not in your tenant")
				return
			}
		}
	}
	vb := s.voiceBotEngine()
	if vb.HasActiveSessionOtherTenant(agent.TenantID, callUUID) {
		fail(c, http.StatusForbidden, "call not in your tenant")
		return
	}

	sess, err := vb.StartSession(c.Request.Context(), agent.TenantID, callUUID, req.CallerNumber, req.BotID)
	if err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			fail(c, http.StatusNotFound, "voicebot not found")
		case errors.Is(err, voicebot.ErrBotDisabled):
			fail(c, http.StatusBadRequest, "voicebot is disabled")
		case errors.Is(err, voicebot.ErrMaxSessionsReached):
			fail(c, http.StatusServiceUnavailable, err.Error())
		default:
			fail(c, http.StatusInternalServerError, "start voicebot failed")
		}
		return
	}
	ok(c, gin.H{"session": sess})
}

// StopCallVoicebot handles POST /api/v1/cc/calls/:uuid/voicebot/stop.
func (s *Server) StopCallVoicebot(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callUUID := strings.TrimSpace(c.Param("uuid"))
	if !voicebotCallIDRe.MatchString(callUUID) {
		fail(c, http.StatusBadRequest, "invalid call uuid")
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			fail(c, http.StatusBadRequest, "invalid body")
			return
		}
	}

	sess, err := s.voiceBotEngine().StopSession(c.Request.Context(), agent.TenantID, callUUID, req.Reason)
	if err != nil {
		if errors.Is(err, voicebot.ErrSessionNotFound) {
			fail(c, http.StatusNotFound, "voicebot session not found")
			return
		}
		fail(c, http.StatusInternalServerError, "stop voicebot failed")
		return
	}
	ok(c, gin.H{"session": sess})
}

// HandoffCallVoicebot handles POST /api/v1/cc/calls/:uuid/voicebot/handoff.
func (s *Server) HandoffCallVoicebot(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callUUID := strings.TrimSpace(c.Param("uuid"))
	if !voicebotCallIDRe.MatchString(callUUID) {
		fail(c, http.StatusBadRequest, "invalid call uuid")
		return
	}
	var req struct {
		Reason  string `json:"reason"`
		QueueID uint64 `json:"queue_id"`
	}
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			fail(c, http.StatusBadRequest, "invalid body")
			return
		}
	}

	res, err := s.voiceBotEngine().Handoff(c.Request.Context(), agent.TenantID, callUUID, req.Reason, req.QueueID)
	if err != nil {
		switch {
		case errors.Is(err, voicebot.ErrSessionNotFound):
			fail(c, http.StatusNotFound, "voicebot session not found")
		case errors.Is(err, voicebot.ErrSessionInactive):
			fail(c, http.StatusConflict, "voicebot session is not active")
		default:
			fail(c, http.StatusInternalServerError, "voicebot handoff failed")
		}
		return
	}
	ok(c, gin.H{
		"session":   res.Session,
		"ticket_id": res.TicketID,
		"queue_id":  res.QueueID,
		"enqueued":  res.Enqueued,
	})
}

// TurnCallVoicebot handles POST /api/v1/cc/calls/:uuid/voicebot/turn.
func (s *Server) TurnCallVoicebot(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callUUID := strings.TrimSpace(c.Param("uuid"))
	if !voicebotCallIDRe.MatchString(callUUID) {
		fail(c, http.StatusBadRequest, "invalid call uuid")
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Text) == "" {
		fail(c, http.StatusBadRequest, "text is required")
		return
	}

	res, err := s.voiceBotEngine().ProcessTurn(c.Request.Context(), agent.TenantID, callUUID, req.Text)
	if err != nil && !errors.Is(err, voicebot.ErrTurnInterrupted) {
		switch {
		case errors.Is(err, voicebot.ErrSessionNotFound):
			fail(c, http.StatusNotFound, "voicebot session not found")
		case errors.Is(err, voicebot.ErrSessionInactive):
			fail(c, http.StatusConflict, "voicebot session is not active")
		default:
			fail(c, http.StatusBadGateway, err.Error())
		}
		return
	}
	toolCalls := res.ToolCalls
	if toolCalls == nil {
		toolCalls = []store.VoicebotToolCall{}
	}
	ok(c, gin.H{
		"session":    res.Session,
		"reply":      res.Reply,
		"tool_calls": toolCalls,
		"handed_off": res.HandedOff,
	})
}

// GetCallVoicebotSession handles GET /api/v1/cc/calls/:uuid/voicebot/session.
// Returns { session: null } (HTTP 200) when no session exists so Workbench screen-pop stays clean.
func (s *Server) GetCallVoicebotSession(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	callUUID := strings.TrimSpace(c.Param("uuid"))
	if !voicebotCallIDRe.MatchString(callUUID) {
		fail(c, http.StatusBadRequest, "invalid call uuid")
		return
	}
	sess, err := s.Store.GetVoicebotSessionByCallID(c.Request.Context(), agent.TenantID, callUUID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			ok(c, gin.H{"session": nil})
			return
		}
		fail(c, http.StatusInternalServerError, "load voicebot session failed")
		return
	}
	ok(c, gin.H{"session": sess})
}

// ---------- Voicebot Sessions Listing & Detail ----------

// ListVoicebotSessions handles GET /api/v1/cc/voicebot/sessions.
func (s *Server) ListVoicebotSessions(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var botID uint64
	if raw := strings.TrimSpace(c.Query("bot_id")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			fail(c, http.StatusBadRequest, "invalid bot_id")
			return
		}
		botID = parsed
	}
	callID := strings.TrimSpace(c.Query("call_id"))
	if callID != "" && !voicebotCallIDRe.MatchString(callID) {
		fail(c, http.StatusBadRequest, "invalid call_id")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page <= 0 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}

	items, total, err := s.Store.ListVoicebotSessions(c.Request.Context(), store.ListVoicebotSessionsQuery{
		TenantID: agent.TenantID,
		BotID:    botID,
		Status:   strings.TrimSpace(c.Query("status")),
		CallID:   callID,
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, "list voicebot sessions failed")
		return
	}
	ok(c, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetVoicebotSession handles GET /api/v1/cc/voicebot/sessions/:id.
func (s *Server) GetVoicebotSession(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	sess, err := s.Store.GetVoicebotSession(c.Request.Context(), agent.TenantID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "voicebot session not found")
			return
		}
		fail(c, http.StatusInternalServerError, "load voicebot session failed")
		return
	}
	ok(c, gin.H{"session": sess})
}
