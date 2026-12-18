package ai

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

func (h *Handler) requireWorkflowService(c *gin.Context) bool {
	if h.workflows != nil {
		return true
	}
	response.Error(c, http.StatusServiceUnavailable, "AI Workflow engine is not available")
	return false
}

func (h *Handler) ListWorkflows(c *gin.Context) {
	if !h.requireWorkflowService(c) {
		return
	}
	list, err := h.workflows.ListWorkflows(c.Request.Context())
	if err != nil {
		writeAIServiceError(c, "list workflows failed", err)
		return
	}
	response.Success(c, gin.H{"list": list})
}

func (h *Handler) GetWorkflow(c *gin.Context) {
	if !h.requireWorkflowService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	wf, err := h.workflows.GetWorkflow(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, aisvc.ErrWorkflowNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		writeAIServiceError(c, "get workflow failed", err)
		return
	}
	response.Success(c, wf)
}

func (h *Handler) CreateWorkflow(c *gin.Context) {
	if !h.requireWorkflowService(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var req aisvc.WorkflowInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid workflow payload")
		return
	}
	req.CreatedBy = uint64(userID)
	wf, err := h.workflows.CreateWorkflow(c.Request.Context(), req)
	if err != nil {
		if errors.Is(err, aisvc.ErrWorkflowInvalid) {
			response.BadRequest(c, err.Error())
			return
		}
		writeAIServiceError(c, "create workflow failed", err)
		return
	}
	response.SuccessWithMessage(c, "AI 工作流已创建", wf)
}

func (h *Handler) UpdateWorkflow(c *gin.Context) {
	if !h.requireWorkflowService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	var req aisvc.WorkflowInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid workflow payload")
		return
	}
	wf, err := h.workflows.UpdateWorkflow(c.Request.Context(), id, req)
	if err != nil {
		if errors.Is(err, aisvc.ErrWorkflowNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		if errors.Is(err, aisvc.ErrWorkflowInvalid) {
			response.BadRequest(c, err.Error())
			return
		}
		writeAIServiceError(c, "update workflow failed", err)
		return
	}
	response.SuccessWithMessage(c, "AI 工作流已更新", wf)
}

func (h *Handler) DeleteWorkflow(c *gin.Context) {
	if !h.requireWorkflowService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	if err := h.workflows.DeleteWorkflow(c.Request.Context(), id); err != nil {
		if errors.Is(err, aisvc.ErrWorkflowNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		writeAIServiceError(c, "delete workflow failed", err)
		return
	}
	response.Success(c, gin.H{"deleted": true})
}

func (h *Handler) StartWorkflowRun(c *gin.Context) {
	if !h.requireWorkflowService(c) {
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
	var body struct {
		Input map[string]any `json:"input"`
	}
	_ = c.ShouldBindJSON(&body)
	run, err := h.workflows.StartWorkflowRun(c.Request.Context(), id, uint64(userID), body.Input)
	if err != nil {
		if errors.Is(err, aisvc.ErrWorkflowNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		if errors.Is(err, aisvc.ErrWorkflowInvalid) {
			response.BadRequest(c, err.Error())
			return
		}
		writeAIServiceError(c, "start workflow run failed", err)
		return
	}
	response.Success(c, run)
}

func (h *Handler) ListWorkflowRuns(c *gin.Context) {
	if !h.requireWorkflowService(c) {
		return
	}
	wfID, _ := strconv.ParseUint(strings.TrimSpace(c.Query("workflow_id")), 10, 64)
	list, err := h.workflows.ListWorkflowRuns(c.Request.Context(), wfID)
	if err != nil {
		writeAIServiceError(c, "list workflow runs failed", err)
		return
	}
	response.Success(c, gin.H{"list": list})
}

func (h *Handler) GetWorkflowRun(c *gin.Context) {
	if !h.requireWorkflowService(c) {
		return
	}
	runID, ok := parseAgentID(c, "run_id")
	if !ok {
		return
	}
	run, err := h.workflows.GetWorkflowRun(c.Request.Context(), runID)
	if err != nil {
		if errors.Is(err, aisvc.ErrWorkflowRunNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		writeAIServiceError(c, "get workflow run failed", err)
		return
	}
	response.Success(c, run)
}

func (h *Handler) ResumeWorkflowRun(c *gin.Context) {
	if !h.requireWorkflowService(c) {
		return
	}
	runID, ok := parseAgentID(c, "run_id")
	if !ok {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var req aisvc.WorkflowResumeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "invalid resume payload")
		return
	}
	run, err := h.workflows.ResumeWorkflowRun(c.Request.Context(), runID, uint64(userID), req)
	if err != nil {
		if errors.Is(err, aisvc.ErrWorkflowRunNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		if errors.Is(err, aisvc.ErrWorkflowNotWaiting) || errors.Is(err, aisvc.ErrWorkflowInvalid) {
			response.BadRequest(c, err.Error())
			return
		}
		writeAIServiceError(c, "resume workflow run failed", err)
		return
	}
	response.Success(c, run)
}

func (h *Handler) CancelWorkflowRun(c *gin.Context) {
	if !h.requireWorkflowService(c) {
		return
	}
	runID, ok := parseAgentID(c, "run_id")
	if !ok {
		return
	}
	run, err := h.workflows.CancelWorkflowRun(c.Request.Context(), runID)
	if err != nil {
		if errors.Is(err, aisvc.ErrWorkflowRunNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		writeAIServiceError(c, "cancel workflow run failed", err)
		return
	}
	response.Success(c, run)
}
