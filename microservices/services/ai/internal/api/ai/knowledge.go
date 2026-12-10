package ai

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/middleware"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// documentRequest is the POST /ai/kb/documents body.
type documentRequest struct {
	Title   string `json:"title" binding:"required"`
	Content string `json:"content" binding:"required"`
}

// CreateDocument ingests a knowledge-base document: chunk, embed, persist.
func (h *Handler) CreateDocument(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}

	var req documentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "title and content are required")
		return
	}

	startedAt := time.Now()
	result, err := h.knowledge.CreateDocument(c.Request.Context(), req.Title, req.Content, userID)
	latencyMs := int(time.Since(startedAt).Milliseconds())
	h.recordUsageOp(c, userID, localmodel.AIOperationEmbed, "", nil, 0, latencyMs, err)
	if err != nil {
		writeAIServiceError(c, "create document failed", err)
		return
	}
	response.Success(c, result)
}

// ListDocuments returns one page of knowledge-base documents.
func (h *Handler) ListDocuments(c *gin.Context) {
	req := paginationFromQuery(c)
	documents, total, err := h.knowledge.ListDocuments(c.Request.Context(), req)
	if err != nil {
		writeAIServiceError(c, "list documents failed", err)
		return
	}
	response.PageSuccess(c, documents, total, req.Page, req.PageSize)
}

// DeleteDocument removes a knowledge-base document and its chunks.
func (h *Handler) DeleteDocument(c *gin.Context) {
	documentID, ok := parseIDParam(c)
	if !ok {
		return
	}
	if err := h.knowledge.DeleteDocument(c.Request.Context(), documentID); err != nil {
		writeAIServiceError(c, "delete document failed", err)
		return
	}
	response.Success(c, nil)
}

// UpdateDocument replaces a knowledge-base document and re-ingests its chunks.
func (h *Handler) UpdateDocument(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}
	documentID, ok := parseIDParam(c)
	if !ok {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}

	var req documentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "title and content are required")
		return
	}

	startedAt := time.Now()
	result, err := h.knowledge.UpdateDocument(c.Request.Context(), documentID, req.Title, req.Content, userID)
	latencyMs := int(time.Since(startedAt).Milliseconds())
	h.recordUsageOp(c, userID, localmodel.AIOperationEmbed, "", nil, 0, latencyMs, err)
	if err != nil {
		writeAIServiceError(c, "update document failed", err)
		return
	}
	response.Success(c, result)
}

// GetDocument returns one document including its full content.
func (h *Handler) GetDocument(c *gin.Context) {
	documentID, ok := parseIDParam(c)
	if !ok {
		return
	}
	document, err := h.knowledge.GetDocument(c.Request.Context(), documentID)
	if err != nil {
		writeAIServiceError(c, "get document failed", err)
		return
	}
	response.Success(c, document)
}

// ListDocumentChunks returns the chunks of one document in index order.
func (h *Handler) ListDocumentChunks(c *gin.Context) {
	documentID, ok := parseIDParam(c)
	if !ok {
		return
	}
	chunks, err := h.knowledge.ListDocumentChunks(c.Request.Context(), documentID)
	if err != nil {
		writeAIServiceError(c, "list document chunks failed", err)
		return
	}
	response.Success(c, chunks)
}

// searchRequest is the POST /ai/kb/search body.
type searchRequest struct {
	Query string `json:"query" binding:"required"`
	TopK  int    `json:"top_k"`
	Mode  string `json:"mode"`
}

// SearchDocuments runs hybrid (pgvector + keyword RRF), vector, or keyword
// search over the current tenant's knowledge-base chunks and returns matches
// with structured citations. Hybrid queries degrade cleanly to keyword search
// when embeddings are unconfigured or unavailable.
func (h *Handler) SearchDocuments(c *gin.Context) {
	var req searchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "query is required")
		return
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "vector" && !h.requireConfigured(c) {
		return
	}

	skipVector := false
	if mode == "" || mode == "hybrid" {
		skipVector = !h.status(c.Request.Context()).Configured
	}

	startedAt := time.Now()
	res, err := h.knowledge.SearchWithOptions(c.Request.Context(), aisvc.HybridSearchRequest{
		Query:      req.Query,
		TopK:       req.TopK,
		Mode:       req.Mode,
		SkipVector: skipVector,
	})
	if !skipVector && mode != "keyword" {
		uid := optionalUserID(c)
		h.recordUsageOp(c, uid, localmodel.AIOperationEmbed, "", nil, 0, int(time.Since(startedAt).Milliseconds()), err)
	}
	if err != nil {
		writeAIServiceError(c, "knowledge base search failed", err)
		return
	}
	response.Success(c, res)
}

// internalSearchRequest is the body for service-to-service KB search (IM bot RAG).
type internalSearchRequest struct {
	Query    string `json:"query" binding:"required"`
	TopK     int    `json:"top_k"`
	TenantID uint   `json:"tenant_id"`
	Mode     string `json:"mode"`
}

// InternalSearchDocuments is called by im-service over the docker network.
// Auth: X-Internal-Token must match AI_INTERNAL_TOKEN (empty token disables endpoint).
func (h *Handler) InternalSearchDocuments(c *gin.Context) {
	expected := strings.TrimSpace(os.Getenv("AI_INTERNAL_TOKEN"))
	if expected == "" {
		response.Error(c, http.StatusServiceUnavailable, "internal kb search not configured")
		return
	}
	if c.GetHeader("X-Internal-Token") != expected {
		response.Unauthorized(c, "invalid internal token")
		return
	}
	if !h.requireConfigured(c) {
		return
	}
	var req internalSearchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "query is required")
		return
	}
	tenantID := req.TenantID
	if tenantID == 0 {
		if h := c.GetHeader("X-Auth-Tenant-ID"); h != "" {
			if n, err := strconv.ParseUint(h, 10, 64); err == nil && n > 0 {
				tenantID = uint(n)
			}
		}
	}
	if tenantID == 0 {
		tenantID = 1
	}
	ctx := context.WithValue(c.Request.Context(), middleware.TenantIDContextKey, tenantID)
	res, err := h.knowledge.SearchWithOptions(ctx, aisvc.HybridSearchRequest{
		Query: req.Query,
		TopK:  req.TopK,
		Mode:  req.Mode,
	})
	if err != nil {
		writeAIServiceError(c, "knowledge base search failed", err)
		return
	}
	response.Success(c, gin.H{
		"list":            res.Matches,
		"source":          res.EffectiveMode,
		"mode":            res.Mode,
		"effective_mode":  res.EffectiveMode,
		"degraded":        res.Degraded,
		"degraded_reason": res.DegradedReason,
		"citations":       res.Citations,
	})
}

// insightRequest is the POST /ai/logs/insight body.
type insightRequest struct {
	Days int `json:"days"`
}

// GenerateLogInsight produces an AI-written security report over recent
// login and operation logs.
func (h *Handler) GenerateLogInsight(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}

	// The body is optional; an empty or malformed body falls back to the
	// default window handled by the service layer.
	var req insightRequest
	_ = c.ShouldBindJSON(&req)

	startedAt := time.Now()
	report, usage, err := h.insight.GenerateLogInsightWithUsage(c.Request.Context(), req.Days)
	h.recordUsageOp(c, optionalUserID(c), localmodel.AIOperationChat, "", usage, 0, int(time.Since(startedAt).Milliseconds()), err)
	if err != nil {
		writeAIServiceError(c, "log insight generation failed", err)
		return
	}
	response.Success(c, gin.H{"report": report})
}

// composeRequest is the POST /ai/compose body.
type composeRequest struct {
	Kind     string `json:"kind" binding:"required"`
	Prompt   string `json:"prompt" binding:"required"`
	Draft    string `json:"draft"`
	Platform string `json:"platform"` // social_post kind：目标平台风格
}

// Compose drafts operator-facing content such as notices.
func (h *Handler) Compose(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}

	var req composeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "kind and prompt are required")
		return
	}

	startedAt := time.Now()
	content, usage, err := h.insight.ComposeWithUsage(c.Request.Context(), aisvc.ComposeRequest{
		Kind:     req.Kind,
		Prompt:   req.Prompt,
		Draft:    req.Draft,
		Platform: req.Platform,
	})
	h.recordUsageOp(c, optionalUserID(c), localmodel.AIOperationChat, "", usage, 0, int(time.Since(startedAt).Milliseconds()), err)
	if err != nil {
		writeAIServiceError(c, "compose failed", err)
		return
	}
	response.Success(c, gin.H{"content": content})
}

// imageRequest is the POST /ai/image body. size is optional and falls back
// to the provider default (1024x1024) when omitted.
type imageRequest struct {
	Prompt string `json:"prompt" binding:"required"`
	Size   string `json:"size"`
}

// Image generates AI images from a text prompt.
func (h *Handler) Image(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}

	var req imageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "prompt is required")
		return
	}

	startedAt := time.Now()
	result, err := h.insight.GenerateImage(c.Request.Context(), req.Prompt, aiclient.ImageOptions{
		Size: req.Size,
	})
	imgCount := len(result.URLs) + len(result.B64)
	if err == nil && imgCount == 0 {
		imgCount = 1
	}
	h.recordUsageOp(c, optionalUserID(c), localmodel.AIOperationImage, "", nil, imgCount, int(time.Since(startedAt).Milliseconds()), err)
	if err != nil {
		writeAIServiceError(c, "image generation failed", err)
		return
	}
	response.Success(c, gin.H{"urls": result.URLs, "b64": result.B64})
}

func optionalUserID(c *gin.Context) uint {
	v, ok := c.Get("user_id")
	if !ok {
		return 0
	}
	if uid, ok := v.(uint); ok {
		return uid
	}
	return 0
}

// paginationFromQuery reads page/page_size query parameters.
func paginationFromQuery(c *gin.Context) pagination.PageRequest {
	return pagination.GetPageRequest(c)
}

// writeAIServiceError maps service errors onto the shared response envelope.
func writeAIServiceError(c *gin.Context, operation string, err error) {
	switch {
	case errors.Is(err, aisvc.ErrInvalidSearchMode):
		response.BadRequest(c, err.Error())
	case errors.Is(err, aisvc.ErrConversationNotFound):
		response.NotFoundWithCode(c, response.ErrorCodeAIConversationNotFound, aisvc.ErrConversationNotFound.Error())
	case errors.Is(err, aisvc.ErrDocumentNotFound):
		response.NotFoundWithCode(c, response.ErrorCodeAIDocumentNotFound, aisvc.ErrDocumentNotFound.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		internalServerError(c, operation, err)
	default:
		internalServerError(c, operation, err)
	}
}

func internalServerError(c *gin.Context, message string, err error) {
	if logger.Logger != nil && err != nil {
		logger.Error(message, logger.Err(err))
	}
	response.InternalServerErrorWithCode(c, response.ErrorCodeAIProviderError, message)
}
