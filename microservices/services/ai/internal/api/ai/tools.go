package ai

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/response"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

func (h *Handler) requireToolsService(c *gin.Context) bool {
	if h.tools != nil {
		return true
	}
	response.Error(c, http.StatusServiceUnavailable, "MCP & custom tools service is not configured")
	return false
}

func writeToolsError(c *gin.Context, operation string, err error) {
	switch {
	case errors.Is(err, aisvc.ErrInvalidToolConfig),
		errors.Is(err, webhookx.ErrInvalidEndpoint),
		errors.Is(err, webhookx.ErrUnsafeEndpoint):
		response.BadRequest(c, err.Error())
	case errors.Is(err, aisvc.ErrMCPServerNotFound), errors.Is(err, aisvc.ErrCustomToolNotFound):
		response.NotFound(c, err.Error())
	default:
		internalServerError(c, operation, err)
	}
}

// ---- MCP Servers ----

func (h *Handler) ListMCPServers(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	list, err := h.tools.ListMCPServers(c.Request.Context())
	if err != nil {
		writeToolsError(c, "list MCP servers failed", err)
		return
	}
	response.Success(c, gin.H{"list": list})
}

func (h *Handler) CreateMCPServer(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var req aisvc.MCPServerInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "name and endpoint are required")
		return
	}
	srv, err := h.tools.CreateMCPServer(c.Request.Context(), userID, req)
	if err != nil {
		writeToolsError(c, "create MCP server failed", err)
		return
	}
	response.Success(c, srv)
}

func (h *Handler) UpdateMCPServer(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	var req aisvc.MCPServerInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "name and endpoint are required")
		return
	}
	srv, err := h.tools.UpdateMCPServer(c.Request.Context(), id, req)
	if err != nil {
		writeToolsError(c, "update MCP server failed", err)
		return
	}
	response.Success(c, srv)
}

func (h *Handler) DeleteMCPServer(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	if err := h.tools.DeleteMCPServer(c.Request.Context(), id); err != nil {
		writeToolsError(c, "delete MCP server failed", err)
		return
	}
	response.Success(c, nil)
}

func (h *Handler) SyncMCPServer(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	srv, err := h.tools.SyncMCPServer(c.Request.Context(), id)
	if err != nil {
		writeToolsError(c, "sync MCP server failed", err)
		return
	}
	response.SuccessWithMessage(c, "MCP 工具同步成功", srv)
}

func (h *Handler) ListMCPResources(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	items, err := h.tools.ListMCPResources(c.Request.Context(), id)
	if err != nil {
		writeToolsError(c, "list MCP resources failed", err)
		return
	}
	response.Success(c, gin.H{"list": items})
}

func (h *Handler) ReadMCPResource(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	var req struct {
		URI string `json:"uri" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "uri is required")
		return
	}
	res, err := h.tools.ReadMCPResource(c.Request.Context(), id, req.URI)
	if err != nil {
		writeToolsError(c, "read MCP resource failed", err)
		return
	}
	response.Success(c, res)
}

func (h *Handler) ListMCPPrompts(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	items, err := h.tools.ListMCPPrompts(c.Request.Context(), id)
	if err != nil {
		writeToolsError(c, "list MCP prompts failed", err)
		return
	}
	response.Success(c, gin.H{"list": items})
}

func (h *Handler) GetMCPPrompt(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	var req struct {
		Name      string            `json:"name" binding:"required"`
		Arguments map[string]string `json:"arguments"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "name is required")
		return
	}
	res, err := h.tools.GetMCPPrompt(c.Request.Context(), id, req.Name, req.Arguments)
	if err != nil {
		writeToolsError(c, "get MCP prompt failed", err)
		return
	}
	response.Success(c, res)
}

// ---- Custom HTTP/Webhook Tools ----

func (h *Handler) ListCustomTools(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	list, err := h.tools.ListCustomTools(c.Request.Context())
	if err != nil {
		writeToolsError(c, "list custom tools failed", err)
		return
	}
	response.Success(c, gin.H{"list": list})
}

func (h *Handler) CreateCustomTool(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var req aisvc.CustomToolInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "name, description, and endpoint are required")
		return
	}
	tool, err := h.tools.CreateCustomTool(c.Request.Context(), userID, req)
	if err != nil {
		writeToolsError(c, "create custom tool failed", err)
		return
	}
	response.Success(c, tool)
}

func (h *Handler) UpdateCustomTool(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	var req aisvc.CustomToolInput
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "name, description, and endpoint are required")
		return
	}
	tool, err := h.tools.UpdateCustomTool(c.Request.Context(), id, req)
	if err != nil {
		writeToolsError(c, "update custom tool failed", err)
		return
	}
	response.Success(c, tool)
}

func (h *Handler) DeleteCustomTool(c *gin.Context) {
	if !h.requireToolsService(c) {
		return
	}
	id, ok := parseIDParam(c)
	if !ok {
		return
	}
	if err := h.tools.DeleteCustomTool(c.Request.Context(), id); err != nil {
		writeToolsError(c, "delete custom tool failed", err)
		return
	}
	response.Success(c, nil)
}
