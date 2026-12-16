package ai

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

func (h *Handler) requireStudioService(c *gin.Context) bool {
	if h.studio != nil {
		return true
	}
	response.Error(c, http.StatusServiceUnavailable, "Agent Studio service is not available")
	return false
}

// ---------- Agent Triggers (Schedule & Webhook) ----------

func (h *Handler) ListAgentTriggers(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	agentID, _ := strconv.ParseUint(strings.TrimSpace(c.Query("agent_id")), 10, 64)
	list, err := h.studio.ListTriggers(c.Request.Context(), agentID)
	if err != nil {
		writeAgentError(c, err)
		return
	}
	response.Success(c, gin.H{"list": list})
}

type triggerBody struct {
	AgentID         uint64 `json:"agent_id"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	TriggerType     string `json:"trigger_type"`
	IntervalMinutes int    `json:"interval_minutes"`
	InputTemplate   string `json:"input_template"`
	Enabled         *bool  `json:"enabled"`
}

func (h *Handler) CreateAgentTrigger(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var req triggerBody
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid trigger payload")
		return
	}
	row, err := h.studio.CreateTrigger(c.Request.Context(), aisvc.TriggerInput{
		AgentID:         req.AgentID,
		Name:            req.Name,
		Description:     req.Description,
		TriggerType:     req.TriggerType,
		IntervalMinutes: req.IntervalMinutes,
		InputTemplate:   req.InputTemplate,
		Enabled:         req.Enabled,
		CreatedBy:       uint64(userID),
	})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, row)
}

func (h *Handler) UpdateAgentTrigger(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	var req triggerBody
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid trigger payload")
		return
	}
	row, err := h.studio.UpdateTrigger(c.Request.Context(), id, aisvc.TriggerInput{
		Name:            req.Name,
		Description:     req.Description,
		IntervalMinutes: req.IntervalMinutes,
		InputTemplate:   req.InputTemplate,
		Enabled:         req.Enabled,
	})
	if err != nil {
		if errors.Is(err, aisvc.ErrTriggerNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, row)
}

func (h *Handler) DeleteAgentTrigger(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	if err := h.studio.DeleteTrigger(c.Request.Context(), id); err != nil {
		if errors.Is(err, aisvc.ErrTriggerNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, gin.H{"deleted": true})
}

func (h *Handler) FireAgentTrigger(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Payload string `json:"payload"`
	}
	_ = c.ShouldBindJSON(&req)
	run, err := h.studio.FireTriggerByID(c.Request.Context(), id, uint64(userID), req.Payload)
	if err != nil {
		if errors.Is(err, aisvc.ErrTriggerNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		writeAgentError(c, err)
		return
	}
	response.Success(c, gin.H{"run": run})
}

// FireAgentWebhookTrigger is a token-authenticated webhook endpoint mounted under
// /api/v1/ai/gateway/webhooks/triggers/:token so external systems can enqueue Agent runs.
func (h *Handler) FireAgentWebhookTrigger(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	token := strings.TrimSpace(c.Param("token"))
	body, _ := io.ReadAll(io.LimitReader(c.Request.Body, 64*1024))
	run, err := h.studio.FireTriggerByWebhookToken(c.Request.Context(), token, string(body))
	if err != nil {
		if errors.Is(err, aisvc.ErrTriggerNotFound) {
			response.Error(c, http.StatusUnauthorized, "invalid webhook trigger token")
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, gin.H{"run": run})
}

// ---------- Eval Suites & Batch Regression ----------

func (h *Handler) ListAgentEvalSuites(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	agentID, _ := strconv.ParseUint(strings.TrimSpace(c.Query("agent_id")), 10, 64)
	list, err := h.studio.ListEvalSuites(c.Request.Context(), agentID)
	if err != nil {
		writeAgentError(c, err)
		return
	}
	response.Success(c, gin.H{"list": list})
}

type evalSuiteBody struct {
	AgentID     uint64                     `json:"agent_id"`
	Name        string                     `json:"name"`
	Description string                     `json:"description"`
	Cases       []localmodel.AgentEvalCase `json:"cases"`
}

func (h *Handler) CreateAgentEvalSuite(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var req evalSuiteBody
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid eval suite payload")
		return
	}
	row, err := h.studio.CreateEvalSuite(c.Request.Context(), aisvc.EvalSuiteInput{
		AgentID:     req.AgentID,
		Name:        req.Name,
		Description: req.Description,
		Cases:       req.Cases,
		CreatedBy:   uint64(userID),
	})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, row)
}

func (h *Handler) UpdateAgentEvalSuite(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	var req evalSuiteBody
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid eval suite payload")
		return
	}
	row, err := h.studio.UpdateEvalSuite(c.Request.Context(), id, aisvc.EvalSuiteInput{
		Name:        req.Name,
		Description: req.Description,
		Cases:       req.Cases,
	})
	if err != nil {
		if errors.Is(err, aisvc.ErrEvalSuiteNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, row)
}

func (h *Handler) DeleteAgentEvalSuite(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	if err := h.studio.DeleteEvalSuite(c.Request.Context(), id); err != nil {
		if errors.Is(err, aisvc.ErrEvalSuiteNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.Success(c, gin.H{"deleted": true})
}

func (h *Handler) RunAgentEvalSuite(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	evalRun, err := h.studio.StartEvalRun(c.Request.Context(), id, uint64(userID))
	if err != nil {
		if errors.Is(err, aisvc.ErrEvalSuiteNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		if errors.Is(err, aisvc.ErrEvalConcurrencyLimit) {
			response.Error(c, http.StatusTooManyRequests, err.Error())
			return
		}
		writeAgentError(c, err)
		return
	}
	response.Success(c, evalRun)
}

func (h *Handler) ListAgentEvalRuns(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	suiteID, _ := strconv.ParseUint(strings.TrimSpace(c.Query("suite_id")), 10, 64)
	agentID, _ := strconv.ParseUint(strings.TrimSpace(c.Query("agent_id")), 10, 64)
	list, err := h.studio.ListEvalRuns(c.Request.Context(), suiteID, agentID)
	if err != nil {
		writeAgentError(c, err)
		return
	}
	response.Success(c, gin.H{"list": list})
}

func (h *Handler) GetAgentEvalRun(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	row, err := h.studio.GetEvalRun(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, aisvc.ErrEvalRunNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		writeAgentError(c, err)
		return
	}
	response.Success(c, row)
}
