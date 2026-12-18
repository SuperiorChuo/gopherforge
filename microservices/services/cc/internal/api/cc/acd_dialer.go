package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/acd"
	"github.com/go-admin-kit/services/cc/internal/dialer"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
)

// ---------- Distributed ACD Queues ----------

// ListACDQueues handles GET /api/v1/cc/acd/queues.
func (s *Server) ListACDQueues(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	list, err := s.Store.ListACDQueues(c.Request.Context(), agent.TenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "list acd queues failed")
		return
	}
	if list == nil {
		list = []store.CCACDQueue{}
	}
	ok(c, gin.H{"list": list})
}

type acdQueueReq struct {
	Name            string `json:"name"`
	Code            string `json:"code"`
	Strategy        string `json:"strategy"`
	ServiceLevelSec int    `json:"service_level_sec"`
	MaxWaitSec      int    `json:"max_wait_sec"`
	RingTimeoutSec  int    `json:"ring_timeout_sec"`
	WrapUpSec       int    `json:"wrap_up_sec"`
	StickyAgentDays int    `json:"sticky_agent_days"`
	OverflowAction  string `json:"overflow_action"`
	OverflowTarget  string `json:"overflow_target"`
	MOHPrompt       string `json:"moh_prompt"`
	Enabled         *bool  `json:"enabled"`
	Description     string `json:"description"`
}

// CreateACDQueue handles POST /api/v1/cc/acd/queues.
func (s *Server) CreateACDQueue(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req acdQueueReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	strategy, validStrategy := store.NormalizeACDStrategy(req.Strategy)
	if !validStrategy {
		fail(c, http.StatusBadRequest, "invalid strategy")
		return
	}
	ovAction, validOv := store.NormalizeACDOverflowAction(req.OverflowAction)
	if !validOv {
		fail(c, http.StatusBadRequest, "invalid overflow_action")
		return
	}
	if req.RingTimeoutSec != 0 && (req.RingTimeoutSec < 5 || req.RingTimeoutSec > 120) {
		fail(c, http.StatusBadRequest, "ring_timeout_sec must be between 5 and 120")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	q := &store.CCACDQueue{
		TenantID:        agent.TenantID,
		Name:            name,
		Code:            strings.TrimSpace(req.Code),
		Strategy:        strategy,
		ServiceLevelSec: req.ServiceLevelSec,
		MaxWaitSec:      req.MaxWaitSec,
		RingTimeoutSec:  req.RingTimeoutSec,
		WrapUpSec:       req.WrapUpSec,
		StickyAgentDays: req.StickyAgentDays,
		OverflowAction:  ovAction,
		OverflowTarget:  strings.TrimSpace(req.OverflowTarget),
		MOHPrompt:       strings.TrimSpace(req.MOHPrompt),
		Enabled:         enabled,
		Description:     strings.TrimSpace(req.Description),
	}
	if err := s.Store.CreateACDQueue(c.Request.Context(), q); err != nil {
		if isDuplicateError(err) {
			fail(c, http.StatusConflict, "acd queue code already exists")
			return
		}
		fail(c, http.StatusInternalServerError, "create acd queue failed")
		return
	}
	ok(c, q)
}

// UpdateACDQueue handles PUT /api/v1/cc/acd/queues/:id.
func (s *Server) UpdateACDQueue(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Name            *string `json:"name"`
		Code            *string `json:"code"`
		Strategy        *string `json:"strategy"`
		ServiceLevelSec *int    `json:"service_level_sec"`
		MaxWaitSec      *int    `json:"max_wait_sec"`
		RingTimeoutSec  *int    `json:"ring_timeout_sec"`
		WrapUpSec       *int    `json:"wrap_up_sec"`
		StickyAgentDays *int    `json:"sticky_agent_days"`
		OverflowAction  *string `json:"overflow_action"`
		OverflowTarget  *string `json:"overflow_target"`
		MOHPrompt       *string `json:"moh_prompt"`
		Enabled         *bool   `json:"enabled"`
		Description     *string `json:"description"`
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
	if req.Strategy != nil {
		strategy, okStrategy := store.NormalizeACDStrategy(*req.Strategy)
		if !okStrategy {
			fail(c, http.StatusBadRequest, "invalid strategy")
			return
		}
		updates["strategy"] = strategy
	}
	if req.ServiceLevelSec != nil {
		if *req.ServiceLevelSec <= 0 || *req.ServiceLevelSec > 3600 {
			fail(c, http.StatusBadRequest, "invalid service_level_sec")
			return
		}
		updates["service_level_sec"] = *req.ServiceLevelSec
	}
	if req.MaxWaitSec != nil {
		if *req.MaxWaitSec <= 0 || *req.MaxWaitSec > 7200 {
			fail(c, http.StatusBadRequest, "invalid max_wait_sec")
			return
		}
		updates["max_wait_sec"] = *req.MaxWaitSec
	}
	if req.RingTimeoutSec != nil {
		if *req.RingTimeoutSec < 5 || *req.RingTimeoutSec > 120 {
			fail(c, http.StatusBadRequest, "ring_timeout_sec must be between 5 and 120")
			return
		}
		updates["ring_timeout_sec"] = *req.RingTimeoutSec
	}
	if req.WrapUpSec != nil {
		if *req.WrapUpSec < 0 || *req.WrapUpSec > 600 {
			fail(c, http.StatusBadRequest, "invalid wrap_up_sec")
			return
		}
		updates["wrap_up_sec"] = *req.WrapUpSec
	}
	if req.StickyAgentDays != nil {
		if *req.StickyAgentDays < 0 || *req.StickyAgentDays > 365 {
			fail(c, http.StatusBadRequest, "invalid sticky_agent_days")
			return
		}
		updates["sticky_agent_days"] = *req.StickyAgentDays
	}
	if req.OverflowAction != nil {
		act, okAct := store.NormalizeACDOverflowAction(*req.OverflowAction)
		if !okAct {
			fail(c, http.StatusBadRequest, "invalid overflow_action")
			return
		}
		updates["overflow_action"] = act
	}
	if req.OverflowTarget != nil {
		updates["overflow_target"] = store.TruncateRunes(strings.TrimSpace(*req.OverflowTarget), 128)
	}
	if req.MOHPrompt != nil {
		moh := strings.TrimSpace(*req.MOHPrompt)
		if moh == "" {
			moh = "local_stream://moh"
		}
		updates["moh_prompt"] = store.TruncateRunes(moh, 256)
	}
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	if req.Description != nil {
		updates["description"] = store.TruncateRunes(strings.TrimSpace(*req.Description), 255)
	}
	updated, err := s.Store.UpdateACDQueue(c.Request.Context(), agent.TenantID, id, updates)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "acd queue not found")
			return
		}
		if isDuplicateError(err) {
			fail(c, http.StatusConflict, "acd queue code already exists")
			return
		}
		fail(c, http.StatusInternalServerError, "update acd queue failed")
		return
	}
	ok(c, updated)
}

// DeleteACDQueue handles DELETE /api/v1/cc/acd/queues/:id.
func (s *Server) DeleteACDQueue(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.Store.DeleteACDQueue(c.Request.Context(), agent.TenantID, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "acd queue not found")
			return
		}
		fail(c, http.StatusInternalServerError, "delete acd queue failed")
		return
	}
	ok(c, gin.H{"deleted": true})
}

// GetACDQueueStats handles GET /api/v1/cc/acd/queues/:id/stats.
func (s *Server) GetACDQueueStats(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	stats, err := s.acdEngine().QueueStats(c.Request.Context(), agent.TenantID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "acd queue not found")
			return
		}
		fail(c, http.StatusInternalServerError, "load acd queue stats failed")
		return
	}
	ok(c, stats)
}

// ---------- ACD Skills & Agent Skill Matrix ----------

// ListACDSkills handles GET /api/v1/cc/acd/skills.
func (s *Server) ListACDSkills(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	list, err := s.Store.ListACDSkills(c.Request.Context(), agent.TenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "list acd skills failed")
		return
	}
	if list == nil {
		list = []store.CCACDSkill{}
	}
	ok(c, gin.H{"list": list})
}

// CreateACDSkill handles POST /api/v1/cc/acd/skills.
func (s *Server) CreateACDSkill(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Code        string `json:"code"`
		Description string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	sk := &store.CCACDSkill{
		TenantID:    agent.TenantID,
		Name:        req.Name,
		Code:        req.Code,
		Description: req.Description,
	}
	if err := s.Store.CreateACDSkill(c.Request.Context(), sk); err != nil {
		if isDuplicateError(err) {
			fail(c, http.StatusConflict, "acd skill code already exists")
			return
		}
		fail(c, http.StatusInternalServerError, "create acd skill failed")
		return
	}
	ok(c, sk)
}

// DeleteACDSkill handles DELETE /api/v1/cc/acd/skills/:id.
func (s *Server) DeleteACDSkill(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.Store.DeleteACDSkill(c.Request.Context(), agent.TenantID, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "acd skill not found")
			return
		}
		fail(c, http.StatusInternalServerError, "delete acd skill failed")
		return
	}
	ok(c, gin.H{"deleted": true})
}

// ListACDAgentSkills handles GET /api/v1/cc/acd/agents/skills.
func (s *Server) ListACDAgentSkills(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var userID, queueID uint64
	if raw := strings.TrimSpace(c.Query("user_id")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			fail(c, http.StatusBadRequest, "invalid user_id")
			return
		}
		userID = parsed
	}
	if raw := strings.TrimSpace(c.Query("queue_id")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			fail(c, http.StatusBadRequest, "invalid queue_id")
			return
		}
		queueID = parsed
	}
	list, err := s.Store.ListACDAgentSkills(c.Request.Context(), agent.TenantID, userID, queueID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "list agent skills failed")
		return
	}
	if list == nil {
		list = []store.CCACDAgentSkill{}
	}
	ok(c, gin.H{"list": list})
}

// SetACDAgentSkills handles PUT /api/v1/cc/acd/agents/:user_id/skills.
func (s *Server) SetACDAgentSkills(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	userID, err := strconv.ParseUint(c.Param("user_id"), 10, 64)
	if err != nil || userID == 0 {
		fail(c, http.StatusBadRequest, "invalid user_id")
		return
	}
	var req struct {
		Skills []store.AgentSkillInput `json:"skills"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	skills, err := s.Store.SetACDAgentSkills(c.Request.Context(), agent.TenantID, userID, req.Skills)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "one or more skills not found in tenant")
			return
		}
		fail(c, http.StatusInternalServerError, "save agent skills failed")
		return
	}
	ok(c, gin.H{"user_id": userID, "skills": skills})
}

// ---------- Omnichannel Unified Agent State & Capacity ----------

// ListACDAgentCapacities handles GET /api/v1/cc/acd/agents/capacity.
func (s *Server) ListACDAgentCapacities(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	list, err := s.Store.ListACDAgentCapacities(c.Request.Context(), agent.TenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "list agent capacities failed")
		return
	}
	if list == nil {
		list = []store.CCACDAgentCapacity{}
	}
	ok(c, gin.H{"list": list})
}

// UpdateMyACDState handles PUT /api/v1/cc/acd/agents/me/state.
func (s *Server) UpdateMyACDState(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req struct {
		State         string `json:"state"`
		MaxVoiceSlots *int   `json:"max_voice_slots"`
		MaxIMSlots    *int   `json:"max_im_slots"`
		VoiceBlocksIM *bool  `json:"voice_blocks_im"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	state := strings.ToLower(strings.TrimSpace(req.State))
	if state == "" || !store.ValidACDAgentState(state) {
		fail(c, http.StatusBadRequest, "state must be ready, busy, wrap_up, break, or offline")
		return
	}
	if req.MaxVoiceSlots != nil && (*req.MaxVoiceSlots < 0 || *req.MaxVoiceSlots > 10) {
		fail(c, http.StatusBadRequest, "max_voice_slots must be between 0 and 10")
		return
	}
	if req.MaxIMSlots != nil && (*req.MaxIMSlots < 0 || *req.MaxIMSlots > 50) {
		fail(c, http.StatusBadRequest, "max_im_slots must be between 0 and 50")
		return
	}
	updated, err := s.Store.UpsertACDAgentState(c.Request.Context(), agent.TenantID, agent.UserID, store.AgentCapacityUpdate{
		State:         state,
		MaxVoiceSlots: req.MaxVoiceSlots,
		MaxIMSlots:    req.MaxIMSlots,
		VoiceBlocksIM: req.VoiceBlocksIM,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, "update agent state failed")
		return
	}
	eng := s.acdEngine()
	eng.SyncAgentPresence(c.Request.Context(), *updated)
	eng.BroadcastAgentState(*updated)
	ok(c, updated)
}

// AdjustOmnichannelSlot handles POST /api/v1/cc/acd/omnichannel/slot.
// Rejects with 409 Conflict when slot capacity is exceeded or voice_blocks_im is violated.
func (s *Server) AdjustOmnichannelSlot(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req struct {
		UserID  uint64 `json:"user_id"`
		Channel string `json:"channel"`
		Delta   int    `json:"delta"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	if req.UserID == 0 {
		fail(c, http.StatusBadRequest, "user_id is required")
		return
	}
	ch := strings.ToLower(strings.TrimSpace(req.Channel))
	if ch != "voice" && ch != "im" {
		fail(c, http.StatusBadRequest, "channel must be voice or im")
		return
	}
	if req.Delta != 1 && req.Delta != -1 {
		fail(c, http.StatusBadRequest, "delta must be 1 or -1")
		return
	}
	updated, err := s.Store.AdjustAgentSlot(c.Request.Context(), agent.TenantID, req.UserID, ch, req.Delta)
	if err != nil {
		if errors.Is(err, store.ErrSlotConflict) {
			fail(c, http.StatusConflict, err.Error())
			return
		}
		fail(c, http.StatusInternalServerError, "adjust omnichannel slot failed")
		return
	}
	eng := s.acdEngine()
	eng.SyncAgentPresence(c.Request.Context(), *updated)
	eng.BroadcastAgentState(*updated)
	ok(c, updated)
}

// ---------- ACD Live Wallboard & Enqueue ----------

// GetACDWallboard handles GET /api/v1/cc/acd/wallboard.
func (s *Server) GetACDWallboard(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	queues, agents, summary, err := s.acdEngine().ListTenantQueueStats(c.Request.Context(), agent.TenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "load acd wallboard failed")
		return
	}
	activeCampaigns, err := s.dialerWorker().ListActiveCampaignStats(c.Request.Context(), agent.TenantID)
	if err != nil {
		activeCampaigns = []dialer.DialerPacingStats{}
	}
	ok(c, gin.H{
		"queues":           queues,
		"agents":           agents,
		"active_campaigns": activeCampaigns,
		"summary":          summary,
	})
}

// EnqueueACDCall handles POST /api/v1/cc/acd/enqueue.
func (s *Server) EnqueueACDCall(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req struct {
		CallID           string   `json:"call_id"`
		QueueID          uint64   `json:"queue_id"`
		CallerNumber     string   `json:"caller_number"`
		Priority         int      `json:"priority"`
		VIP              bool     `json:"vip"`
		RequiredSkillIDs []uint64 `json:"required_skill_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	req.CallID = strings.TrimSpace(req.CallID)
	if req.CallID == "" || len(req.CallID) > 128 {
		fail(c, http.StatusBadRequest, "invalid call_id")
		return
	}
	if req.QueueID == 0 {
		fail(c, http.StatusBadRequest, "queue_id is required")
		return
	}
	res, err := s.acdEngine().Enqueue(c.Request.Context(), acd.EnqueueInput{
		TenantID:         agent.TenantID,
		CallID:           req.CallID,
		QueueID:          req.QueueID,
		CallerNumber:     strings.TrimSpace(req.CallerNumber),
		Priority:         req.Priority,
		VIP:              req.VIP,
		RequiredSkillIDs: req.RequiredSkillIDs,
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "acd queue not found")
			return
		}
		if strings.Contains(err.Error(), "disabled") {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		fail(c, http.StatusInternalServerError, "enqueue acd call failed")
		return
	}
	ok(c, res)
}

// ---------- Outbound Caller-ID Pool ----------

// ListCallerIDs handles GET /api/v1/cc/caller-ids.
func (s *Server) ListCallerIDs(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	list, err := s.Store.ListCallerIDs(c.Request.Context(), agent.TenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "list caller ids failed")
		return
	}
	if list == nil {
		list = []store.CCCallerIDPool{}
	}
	ok(c, gin.H{"list": list})
}

// CreateCallerID handles POST /api/v1/cc/caller-ids.
func (s *Server) CreateCallerID(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req struct {
		Number      string `json:"number"`
		Label       string `json:"label"`
		GatewayName string `json:"gateway_name"`
		DailyLimit  int    `json:"daily_limit"`
		CooldownSec int    `json:"cooldown_sec"`
		Weight      int    `json:"weight"`
		Enabled     *bool  `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	num := strings.TrimSpace(req.Number)
	if !fsNumberRe.MatchString(num) {
		fail(c, http.StatusBadRequest, "invalid number")
		return
	}
	if req.DailyLimit < 0 || req.CooldownSec < 0 || req.Weight < 0 {
		fail(c, http.StatusBadRequest, "invalid caller-id limit or weight")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	dailyLimit := req.DailyLimit
	if dailyLimit == 0 {
		dailyLimit = 500
	}
	row := &store.CCCallerIDPool{
		TenantID:    agent.TenantID,
		Number:      num,
		Label:       strings.TrimSpace(req.Label),
		GatewayName: strings.TrimSpace(req.GatewayName),
		DailyLimit:  dailyLimit,
		CooldownSec: req.CooldownSec,
		Weight:      req.Weight,
		Enabled:     enabled,
	}
	if err := s.Store.CreateCallerID(c.Request.Context(), row); err != nil {
		if isDuplicateError(err) {
			fail(c, http.StatusConflict, "caller id number already exists")
			return
		}
		fail(c, http.StatusInternalServerError, "create caller id failed")
		return
	}
	ok(c, row)
}

// UpdateCallerID handles PUT /api/v1/cc/caller-ids/:id.
func (s *Server) UpdateCallerID(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Number      *string `json:"number"`
		Label       *string `json:"label"`
		GatewayName *string `json:"gateway_name"`
		DailyLimit  *int    `json:"daily_limit"`
		CooldownSec *int    `json:"cooldown_sec"`
		Weight      *int    `json:"weight"`
		Enabled     *bool   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	updates := map[string]any{}
	if req.Number != nil {
		num := strings.TrimSpace(*req.Number)
		if !fsNumberRe.MatchString(num) {
			fail(c, http.StatusBadRequest, "invalid number")
			return
		}
		updates["number"] = num
	}
	if req.Label != nil {
		updates["label"] = store.TruncateRunes(strings.TrimSpace(*req.Label), 128)
	}
	if req.GatewayName != nil {
		updates["gateway_name"] = store.TruncateRunes(strings.TrimSpace(*req.GatewayName), 128)
	}
	if req.DailyLimit != nil {
		if *req.DailyLimit < 0 {
			fail(c, http.StatusBadRequest, "invalid daily_limit")
			return
		}
		updates["daily_limit"] = *req.DailyLimit
	}
	if req.CooldownSec != nil {
		if *req.CooldownSec < 0 {
			fail(c, http.StatusBadRequest, "invalid cooldown_sec")
			return
		}
		updates["cooldown_sec"] = *req.CooldownSec
	}
	if req.Weight != nil {
		if *req.Weight <= 0 {
			fail(c, http.StatusBadRequest, "weight must be positive")
			return
		}
		updates["weight"] = *req.Weight
	}
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	updated, err := s.Store.UpdateCallerID(c.Request.Context(), agent.TenantID, id, updates)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "caller id not found")
			return
		}
		if isDuplicateError(err) {
			fail(c, http.StatusConflict, "caller id number already exists")
			return
		}
		fail(c, http.StatusInternalServerError, "update caller id failed")
		return
	}
	ok(c, updated)
}

// DeleteCallerID handles DELETE /api/v1/cc/caller-ids/:id.
func (s *Server) DeleteCallerID(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.Store.DeleteCallerID(c.Request.Context(), agent.TenantID, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "caller id not found")
			return
		}
		fail(c, http.StatusInternalServerError, "delete caller id failed")
		return
	}
	ok(c, gin.H{"deleted": true})
}

// ---------- Predictive / Progressive Dialer Control ----------

// StartCampaignDialer handles POST /api/v1/cc/campaigns/:id/dialer/start.
func (s *Server) StartCampaignDialer(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	camp, err := s.Store.SetCampaignDialerRunning(c.Request.Context(), agent.TenantID, id, true)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "campaign not found")
			return
		}
		fail(c, http.StatusInternalServerError, "start campaign dialer failed")
		return
	}
	ok(c, gin.H{
		"campaign_id": camp.ID,
		"dial_mode":   camp.DialMode,
		"running":     true,
	})
}

// PauseCampaignDialer handles POST /api/v1/cc/campaigns/:id/dialer/pause.
func (s *Server) PauseCampaignDialer(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	camp, err := s.Store.SetCampaignDialerRunning(c.Request.Context(), agent.TenantID, id, false)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "campaign not found")
			return
		}
		fail(c, http.StatusInternalServerError, "pause campaign dialer failed")
		return
	}
	ok(c, gin.H{
		"campaign_id": camp.ID,
		"dial_mode":   camp.DialMode,
		"running":     false,
	})
}

// GetCampaignDialerStats handles GET /api/v1/cc/campaigns/:id/dialer/stats.
func (s *Server) GetCampaignDialerStats(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	stats, err := s.dialerWorker().CampaignStats(c.Request.Context(), agent.TenantID, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "campaign not found")
			return
		}
		fail(c, http.StatusInternalServerError, "load dialer stats failed")
		return
	}
	ok(c, stats)
}

func isDuplicateError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique")
}
