package ai

import (
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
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
	AgentID         uint64  `json:"agent_id"`
	Name            string  `json:"name"`
	Description     string  `json:"description"`
	TriggerType     string  `json:"trigger_type"`
	IntervalMinutes int     `json:"interval_minutes"`
	CronExpr        string  `json:"cron_expr"`
	EventSource     string  `json:"event_source"`
	PinnedVersionID *uint64 `json:"pinned_version_id"`
	InputTemplate   string  `json:"input_template"`
	Enabled         *bool   `json:"enabled"`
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
		CronExpr:        req.CronExpr,
		EventSource:     req.EventSource,
		PinnedVersionID: req.PinnedVersionID,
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
		CronExpr:        req.CronExpr,
		EventSource:     req.EventSource,
		PinnedVersionID: req.PinnedVersionID,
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

const maxWebhookTriggerBodyBytes = 64 * 1024

// FireAgentWebhookTrigger is a token-authenticated webhook endpoint mounted under
// /api/v1/ai/gateway/webhooks/triggers/:token so external systems can enqueue Agent runs.
func (h *Handler) FireAgentWebhookTrigger(c *gin.Context) {
	if !h.requireStudioService(c) {
		return
	}
	token := strings.TrimSpace(c.Param("token"))
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxWebhookTriggerBodyBytes+1))
	if err != nil {
		response.BadRequest(c, "failed to read webhook payload")
		return
	}
	if len(body) > maxWebhookTriggerBodyBytes {
		response.Error(c, http.StatusRequestEntityTooLarge, "webhook payload exceeds 64 KiB limit")
		return
	}
	idemKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if idemKey == "" {
		idemKey = strings.TrimSpace(c.GetHeader("X-Idempotency-Key"))
	}
	if idemKey == "" {
		idemKey = strings.TrimSpace(c.GetHeader("X-Webhook-Delivery"))
	}
	requireSig := strings.EqualFold(strings.TrimSpace(os.Getenv("AI_WEBHOOK_REQUIRE_SIGNATURE")), "true")
	res, err := h.studio.FireTriggerByWebhookTokenWithOptions(c.Request.Context(), token, body, aisvc.WebhookFireOptions{
		IdempotencyKey:   idemKey,
		Signature:        c.GetHeader("X-GopherForge-Signature"),
		TimestampHeader:  c.GetHeader("X-GopherForge-Timestamp"),
		RequireSignature: requireSig,
	})
	if err != nil {
		switch {
		case errors.Is(err, aisvc.ErrTriggerNotFound), errors.Is(err, aisvc.ErrWebhookSignatureInvalid):
			response.Error(c, http.StatusUnauthorized, "invalid webhook trigger credentials")
		case errors.Is(err, aisvc.ErrTriggerDisabled):
			response.Error(c, http.StatusForbidden, "webhook trigger is disabled")
		case errors.Is(err, aisvc.ErrWebhookPayloadTooLarge):
			response.Error(c, http.StatusRequestEntityTooLarge, "webhook payload exceeds maximum input size")
		case errors.Is(err, agentcore.ErrIdempotencyConflict):
			response.Error(c, http.StatusConflict, "idempotency key belongs to another request")
		case errors.Is(err, agentcore.ErrValidation),
			errors.Is(err, agentcore.ErrDefinitionDisabled),
			errors.Is(err, agentcore.ErrNoPublishedVersion),
			errors.Is(err, aisvc.ErrTriggerInvalidOwner):
			response.BadRequest(c, "webhook trigger could not enqueue agent run")
		default:
			response.Error(c, http.StatusInternalServerError, "webhook trigger execution failed")
		}
		return
	}
	response.Success(c, res)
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
	AgentID           uint64                     `json:"agent_id"`
	Name              string                     `json:"name"`
	Description       string                     `json:"description"`
	Cases             []localmodel.AgentEvalCase `json:"cases"`
	PinnedVersionID   *uint64                    `json:"pinned_version_id"`
	DryRunSideEffects *bool                      `json:"dry_run_side_effects"`
	UseLLMJudge       *bool                      `json:"use_llm_judge"`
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
		AgentID:           req.AgentID,
		Name:              req.Name,
		Description:       req.Description,
		Cases:             req.Cases,
		PinnedVersionID:   req.PinnedVersionID,
		DryRunSideEffects: req.DryRunSideEffects,
		UseLLMJudge:       req.UseLLMJudge,
		CreatedBy:         uint64(userID),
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
		Name:              req.Name,
		Description:       req.Description,
		Cases:             req.Cases,
		PinnedVersionID:   req.PinnedVersionID,
		DryRunSideEffects: req.DryRunSideEffects,
		UseLLMJudge:       req.UseLLMJudge,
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
	var opts aisvc.EvalRunOptions
	_ = c.ShouldBindJSON(&opts)
	evalRun, err := h.studio.StartEvalRunWithOptions(c.Request.Context(), id, uint64(userID), opts)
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
