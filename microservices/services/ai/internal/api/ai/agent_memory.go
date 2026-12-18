package ai

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

func (h *Handler) requireMemoryService(c *gin.Context) bool {
	if h.memories != nil {
		return true
	}
	response.Error(c, http.StatusServiceUnavailable, "Agent Memory service is not available")
	return false
}

// ListAgentMemories lists durable Agent memories visible to the caller within the current tenant.
func (h *Handler) ListAgentMemories(c *gin.Context) {
	if !h.requireMemoryService(c) {
		return
	}
	_, userID, accessScope, ok := h.resolveAgentAccessScope(c, false)
	if !ok {
		return
	}
	agentDefID, ok := parseOptionalQueryID(c, "agent_definition_id", "invalid agent_definition_id")
	if !ok {
		return
	}
	page, pageSize := parseAgentPagination(c)
	items, total, err := h.memories.ListMemories(c.Request.Context(), aisvc.ListMemoriesRequest{
		Scope:             c.Query("scope"),
		UserID:            uint64(userID),
		AgentDefinitionID: agentDefID,
		Category:          c.Query("category"),
		Query:             c.Query("q"),
		AllowAll:          accessScope.All,
		Page:              page,
		PageSize:          pageSize,
	})
	if err != nil {
		writeMemoryError(c, err)
		return
	}
	response.Success(c, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

type createAgentMemoryRequest struct {
	Scope             string  `json:"scope"`
	UserID            uint64  `json:"user_id,omitempty"`
	AgentDefinitionID uint64  `json:"agent_definition_id,omitempty"`
	Category          string  `json:"category,omitempty"`
	Content           string  `json:"content"`
	Importance        int     `json:"importance,omitempty"`
	SourceRunID       *uint64 `json:"source_run_id,omitempty"`
}

// CreateAgentMemory stores or refreshes a durable long-term memory entry.
func (h *Handler) CreateAgentMemory(c *gin.Context) {
	if !h.requireMemoryService(c) {
		return
	}
	_, userID, accessScope, ok := h.resolveAgentAccessScope(c, false)
	if !ok {
		return
	}
	var req createAgentMemoryRequest
	if err := bindAgentJSON(c, &req); err != nil {
		response.BadRequestWithCode(c, response.ErrorCode("AGENT_MEMORY_INVALID"), "invalid agent memory payload")
		return
	}
	scope := strings.ToLower(strings.TrimSpace(req.Scope))
	if scope == "" {
		scope = localmodel.AgentMemoryScopeUser
	}
	targetUserID := req.UserID
	if scope == localmodel.AgentMemoryScopeUser {
		if !accessScope.All || targetUserID == 0 {
			targetUserID = uint64(userID)
		}
	}
	saved, err := h.memories.SaveMemory(c.Request.Context(), aisvc.SaveMemoryInput{
		Scope:             scope,
		UserID:            targetUserID,
		AgentDefinitionID: req.AgentDefinitionID,
		Category:          req.Category,
		Content:           req.Content,
		Importance:        req.Importance,
		SourceRunID:       req.SourceRunID,
	})
	if err != nil {
		writeMemoryError(c, err)
		return
	}
	response.SuccessWithMessage(c, "Agent 记忆已保存", saved)
}

// DeleteAgentMemory deletes a durable long-term memory entry.
func (h *Handler) DeleteAgentMemory(c *gin.Context) {
	if !h.requireMemoryService(c) {
		return
	}
	_, userID, accessScope, ok := h.resolveAgentAccessScope(c, false)
	if !ok {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	if err := h.memories.DeleteMemory(c.Request.Context(), id, uint64(userID), accessScope.All); err != nil {
		writeMemoryError(c, err)
		return
	}
	response.SuccessWithMessage(c, "Agent 记忆已删除", gin.H{"id": id})
}

func writeMemoryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, aisvc.ErrMemoryValidation):
		response.BadRequestWithCode(c, response.ErrorCode("AGENT_MEMORY_INVALID"), err.Error())
	case errors.Is(err, aisvc.ErrMemoryNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, aisvc.ErrMemoryForbidden):
		response.Forbidden(c, err.Error())
	default:
		response.InternalServerErrorWithCode(c, response.ErrorCode("AGENT_MEMORY_INTERNAL_ERROR"), "failed to process agent memory request")
	}
}
