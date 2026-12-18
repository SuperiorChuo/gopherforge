package ai

import (
	"errors"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// GetAgentReleaseChannel returns stable/canary/draft release channel settings for an Agent.
// GET /api/v1/ai/agent-kernel/agents/:id/channels
func (h *Handler) GetAgentReleaseChannel(c *gin.Context) {
	if !h.requireAgentService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	ch, err := h.agents.GetReleaseChannel(c.Request.Context(), id)
	if err != nil {
		writeAgentError(c, err)
		return
	}
	response.Success(c, ch)
}

// SetAgentReleaseChannel updates stable/canary/draft version pointers and canary traffic weight.
// PUT /api/v1/ai/agent-kernel/agents/:id/channels
func (h *Handler) SetAgentReleaseChannel(c *gin.Context) {
	if !h.requireAgentService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var input agentcore.SetReleaseChannelInput
	if err := bindAgentJSON(c, &input); err != nil {
		writeAgentError(c, agentcore.ErrValidation)
		return
	}
	ch, err := h.agents.SetReleaseChannel(c.Request.Context(), id, uint64(userID), input)
	if err != nil {
		writeAgentError(c, err)
		return
	}
	response.SuccessWithMessage(c, "发布通道已更新", ch)
}

// CompareAgentVersions computes a structured diff between two published versions of an Agent.
// GET /api/v1/ai/agent-kernel/agents/:id/versions/diff?from=1&to=2
func (h *Handler) CompareAgentVersions(c *gin.Context) {
	if !h.requireAgentService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	fromID, err1 := strconv.ParseUint(strings.TrimSpace(c.Query("from")), 10, 64)
	toID, err2 := strconv.ParseUint(strings.TrimSpace(c.Query("to")), 10, 64)
	if err1 != nil || err2 != nil || fromID == 0 || toID == 0 {
		response.BadRequest(c, "from and to version IDs are required")
		return
	}
	diff, err := h.agents.CompareVersions(c.Request.Context(), id, fromID, toID)
	if err != nil {
		writeAgentError(c, err)
		return
	}
	response.Success(c, diff)
}

// RunAgentPlayground executes a draft prompt/tool configuration ephemerally without persisting versions.
// POST /api/v1/ai/agent-kernel/playground
func (h *Handler) RunAgentPlayground(c *gin.Context) {
	if !h.requireAgentService(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var input agentcore.PlaygroundInput
	if err := bindAgentJSON(c, &input); err != nil {
		writeAgentError(c, agentcore.ErrValidation)
		return
	}
	res, err := h.agents.RunPlayground(c.Request.Context(), uint64(userID), input)
	if err != nil {
		writeAgentError(c, err)
		return
	}
	response.Success(c, res)
}

// DispatchAgentEventTrigger fires all enabled event triggers matching event_source.
// POST /api/v1/ai/agent-kernel/triggers/dispatch-event
func (h *Handler) DispatchAgentEventTrigger(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var body struct {
		EventSource string `json:"event_source" binding:"required"`
		Payload     string `json:"payload"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "event_source is required")
		return
	}
	runs, err := h.studio.DispatchEventTriggers(c.Request.Context(), body.EventSource, body.Payload, uint64(userID))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, gin.H{"fired": len(runs), "runs": runs})
}

// CompareAgentEvalRuns compares two eval runs case-by-case for regression detection.
// GET /api/v1/ai/agent-kernel/eval-runs/compare?base_id=1&target_id=2
func (h *Handler) CompareAgentEvalRuns(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	baseID, err1 := strconv.ParseUint(strings.TrimSpace(c.Query("base_id")), 10, 64)
	targetID, err2 := strconv.ParseUint(strings.TrimSpace(c.Query("target_id")), 10, 64)
	if err1 != nil || err2 != nil || baseID == 0 || targetID == 0 {
		response.BadRequest(c, "base_id and target_id are required")
		return
	}
	comp, err := h.studio.CompareEvalRuns(c.Request.Context(), baseID, targetID)
	if err != nil {
		if errors.Is(err, aisvc.ErrEvalRunNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		writeAgentError(c, err)
		return
	}
	response.Success(c, comp)
}
