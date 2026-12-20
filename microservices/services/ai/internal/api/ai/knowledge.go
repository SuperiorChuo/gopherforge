package ai

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	"github.com/go-admin-kit/services/ai/internal/middleware"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/response"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

// documentRequest is the POST/PUT /ai/kb/documents body.
type documentRequest struct {
	Title               string   `json:"title" binding:"required"`
	Content             string   `json:"content" binding:"required"`
	CollectionID        *uint    `json:"collection_id"`
	Tags                []string `json:"tags"`
	ChunkSize           int      `json:"chunk_size"`
	ChunkOverlap        int      `json:"chunk_overlap"`
	ContextualRetrieval bool     `json:"contextual_retrieval"`
	Async               bool     `json:"async"`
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
	result, err := h.knowledge.CreateDocumentWithOptions(c.Request.Context(), aisvc.CreateDocumentOptions{
		Title:               req.Title,
		Content:             req.Content,
		UploaderID:          userID,
		CollectionID:        req.CollectionID,
		SourceType:          localmodel.AIDocSourceText,
		Tags:                req.Tags,
		ChunkSize:           req.ChunkSize,
		ChunkOverlap:        req.ChunkOverlap,
		ContextualRetrieval: req.ContextualRetrieval,
		Async:               req.Async,
	})
	latencyMs := int(time.Since(startedAt).Milliseconds())
	h.recordUsageOp(c, userID, localmodel.AIOperationEmbed, "", nil, 0, latencyMs, err)
	if err != nil {
		writeAIServiceError(c, "create document failed", err)
		return
	}
	response.Success(c, result)
}

// UploadDocumentFile ingests an uploaded PDF, DOCX, Markdown, TXT, CSV, or HTML file.
func (h *Handler) UploadDocumentFile(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}

	fileHeader, err := c.FormFile("file")
	if err != nil || fileHeader == nil {
		response.BadRequest(c, "file is required")
		return
	}
	if fileHeader.Size > aisvc.MaxUploadedDocumentBytes {
		response.BadRequest(c, "file exceeds 10 MiB limit")
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		response.BadRequest(c, "failed to open uploaded file")
		return
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, aisvc.MaxUploadedDocumentBytes+1))
	if err != nil {
		response.BadRequest(c, "failed to read uploaded file")
		return
	}
	parsed, err := aisvc.ParseDocumentFileWithContext(c.Request.Context(), fileHeader.Filename, data, aisvc.DocumentParserOptions{
		ModelRouter: h.router,
	})
	if err != nil {
		writeAIServiceError(c, "parse uploaded file failed", err)
		return
	}

	title := strings.TrimSpace(c.PostForm("title"))
	if title == "" {
		title = parsed.Title
	}
	var collectionID *uint
	if rawCol := strings.TrimSpace(c.PostForm("collection_id")); rawCol != "" {
		if parsedID, err := strconv.ParseUint(rawCol, 10, 32); err == nil && parsedID > 0 {
			v := uint(parsedID)
			collectionID = &v
		}
	}
	chunkSize, _ := strconv.Atoi(strings.TrimSpace(c.PostForm("chunk_size")))
	chunkOverlap, _ := strconv.Atoi(strings.TrimSpace(c.PostForm("chunk_overlap")))
	var tags []string
	if rawTags := strings.TrimSpace(c.PostForm("tags")); rawTags != "" {
		for _, t := range strings.Split(rawTags, ",") {
			if s := strings.TrimSpace(t); s != "" {
				tags = append(tags, s)
			}
		}
	}

	contextualRetrieval := strings.EqualFold(strings.TrimSpace(c.PostForm("contextual_retrieval")), "true")
	asyncMode := strings.EqualFold(strings.TrimSpace(c.PostForm("async")), "true")

	startedAt := time.Now()
	result, err := h.knowledge.CreateDocumentWithOptions(c.Request.Context(), aisvc.CreateDocumentOptions{
		Title:               title,
		Content:             parsed.Content,
		UploaderID:          userID,
		CollectionID:        collectionID,
		SourceType:          localmodel.AIDocSourceFile,
		SourceURI:           fileHeader.Filename,
		Tags:                tags,
		ChunkSize:           chunkSize,
		ChunkOverlap:        chunkOverlap,
		ContextualRetrieval: contextualRetrieval,
		Async:               asyncMode,
	})
	latencyMs := int(time.Since(startedAt).Milliseconds())
	h.recordUsageOp(c, userID, localmodel.AIOperationEmbed, "", nil, 0, latencyMs, err)
	if err != nil {
		writeAIServiceError(c, "upload document failed", err)
		return
	}
	response.Success(c, result)
}

type importURLRequest struct {
	URL                 string   `json:"url" binding:"required"`
	Title               string   `json:"title"`
	CollectionID        *uint    `json:"collection_id"`
	Tags                []string `json:"tags"`
	ChunkSize           int      `json:"chunk_size"`
	ChunkOverlap        int      `json:"chunk_overlap"`
	SyncIntervalMinutes int      `json:"sync_interval_minutes"`
	ContextualRetrieval bool     `json:"contextual_retrieval"`
	Async               bool     `json:"async"`
}

// ImportDocumentURL fetches a public web page with SSRF guards and ingests it.
func (h *Handler) ImportDocumentURL(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var req importURLRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "url is required")
		return
	}

	policy := webhookx.Policy{AllowHTTP: true, AllowPrivate: false}
	parsed, err := aisvc.FetchURLDocument(c.Request.Context(), req.URL, policy)
	if err != nil {
		writeAIServiceError(c, "fetch url document failed", err)
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = parsed.Title
	}

	startedAt := time.Now()
	result, err := h.knowledge.CreateDocumentWithOptions(c.Request.Context(), aisvc.CreateDocumentOptions{
		Title:               title,
		Content:             parsed.Content,
		UploaderID:          userID,
		CollectionID:        req.CollectionID,
		SourceType:          localmodel.AIDocSourceURL,
		SourceURI:           strings.TrimSpace(req.URL),
		Tags:                req.Tags,
		ChunkSize:           req.ChunkSize,
		ChunkOverlap:        req.ChunkOverlap,
		SyncIntervalMinutes: req.SyncIntervalMinutes,
		ContextualRetrieval: req.ContextualRetrieval,
		Async:               req.Async,
	})
	latencyMs := int(time.Since(startedAt).Milliseconds())
	h.recordUsageOp(c, userID, localmodel.AIOperationEmbed, "", nil, 0, latencyMs, err)
	if err != nil {
		writeAIServiceError(c, "import url document failed", err)
		return
	}
	response.Success(c, result)
}

type reindexDocumentRequest struct {
	ChunkSize    int   `json:"chunk_size"`
	ChunkOverlap int   `json:"chunk_overlap"`
	CollectionID *uint `json:"collection_id"`
}

// ReindexDocument re-chunks and re-embeds an existing knowledge-base document.
func (h *Handler) ReindexDocument(c *gin.Context) {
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

	var req reindexDocumentRequest
	_ = c.ShouldBindJSON(&req)
	startedAt := time.Now()
	result, err := h.knowledge.ReindexDocument(
		c.Request.Context(),
		documentID,
		req.ChunkSize,
		req.ChunkOverlap,
		req.CollectionID,
		req.CollectionID != nil,
	)
	latencyMs := int(time.Since(startedAt).Milliseconds())
	h.recordUsageOp(c, userID, localmodel.AIOperationEmbed, "", nil, 0, latencyMs, err)
	if err != nil {
		writeAIServiceError(c, "reindex document failed", err)
		return
	}
	response.Success(c, result)
}

// ListDocuments returns one page of knowledge-base documents with optional filters.
func (h *Handler) ListDocuments(c *gin.Context) {
	req := paginationFromQuery(c)
	filter := aidao.DocumentFilter{
		Status:     c.Query("status"),
		SourceType: c.Query("source_type"),
		Keyword:    c.Query("keyword"),
	}
	if rawCol := strings.TrimSpace(c.Query("collection_id")); rawCol != "" {
		if rawCol == "0" || rawCol == "none" {
			filter.Unassigned = true
		} else if parsedID, err := strconv.ParseUint(rawCol, 10, 32); err == nil && parsedID > 0 {
			v := uint(parsedID)
			filter.CollectionID = &v
		} else {
			response.BadRequest(c, "invalid collection_id")
			return
		}
	}
	documents, total, err := h.knowledge.ListDocumentsFiltered(c.Request.Context(), req, filter)
	if err != nil {
		writeAIServiceError(c, "list documents failed", err)
		return
	}
	response.PageSuccess(c, documents, total, req.Page, req.PageSize)
}

type collectionRequest struct {
	Name          string `json:"name" binding:"required"`
	Description   string `json:"description"`
	ChunkSize     int    `json:"chunk_size"`
	ChunkOverlap  int    `json:"chunk_overlap"`
	RerankEnabled bool   `json:"rerank_enabled"`
}

// ListCollections lists tenant knowledge-base collections.
func (h *Handler) ListCollections(c *gin.Context) {
	cols, err := h.knowledge.ListCollections(c.Request.Context())
	if err != nil {
		writeAIServiceError(c, "list collections failed", err)
		return
	}
	response.Success(c, gin.H{"list": cols})
}

// CreateCollection creates a tenant knowledge-base collection.
func (h *Handler) CreateCollection(c *gin.Context) {
	userID, ok := requireUserID(c)
	if !ok {
		return
	}
	var req collectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "name is required")
		return
	}
	col, err := h.knowledge.CreateCollection(c.Request.Context(), aisvc.CollectionInput{
		Name:          req.Name,
		Description:   req.Description,
		ChunkSize:     req.ChunkSize,
		ChunkOverlap:  req.ChunkOverlap,
		RerankEnabled: req.RerankEnabled,
		UserID:        userID,
	})
	if err != nil {
		writeAIServiceError(c, "create collection failed", err)
		return
	}
	response.Success(c, col)
}

// UpdateCollection updates a tenant knowledge-base collection.
func (h *Handler) UpdateCollection(c *gin.Context) {
	colID, ok := parseIDParam(c)
	if !ok {
		return
	}
	var req collectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "name is required")
		return
	}
	col, err := h.knowledge.UpdateCollection(c.Request.Context(), colID, aisvc.CollectionInput{
		Name:          req.Name,
		Description:   req.Description,
		ChunkSize:     req.ChunkSize,
		ChunkOverlap:  req.ChunkOverlap,
		RerankEnabled: req.RerankEnabled,
	})
	if err != nil {
		writeAIServiceError(c, "update collection failed", err)
		return
	}
	response.Success(c, col)
}

// DeleteCollection removes a tenant knowledge-base collection.
func (h *Handler) DeleteCollection(c *gin.Context) {
	colID, ok := parseIDParam(c)
	if !ok {
		return
	}
	if err := h.knowledge.DeleteCollection(c.Request.Context(), colID); err != nil {
		writeAIServiceError(c, "delete collection failed", err)
		return
	}
	response.Success(c, nil)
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
	result, err := h.knowledge.UpdateDocumentWithOptions(c.Request.Context(), documentID, aisvc.CreateDocumentOptions{
		Title:               req.Title,
		Content:             req.Content,
		UploaderID:          userID,
		CollectionID:        req.CollectionID,
		Tags:                req.Tags,
		ChunkSize:           req.ChunkSize,
		ChunkOverlap:        req.ChunkOverlap,
		ContextualRetrieval: req.ContextualRetrieval,
	}, true)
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
	Query        string   `json:"query" binding:"required"`
	TopK         int      `json:"top_k"`
	Mode         string   `json:"mode"`
	CollectionID *uint    `json:"collection_id"`
	Tags         []string `json:"tags"`
	MinScore     float64  `json:"min_score"`
	UseReranker  *bool    `json:"use_reranker"`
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
		Query:        req.Query,
		TopK:         req.TopK,
		Mode:         req.Mode,
		SkipVector:   skipVector,
		CollectionID: req.CollectionID,
		Tags:         req.Tags,
		MinScore:     req.MinScore,
		UseReranker:  req.UseReranker,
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
	Query        string   `json:"query" binding:"required"`
	TopK         int      `json:"top_k"`
	TenantID     uint     `json:"tenant_id"`
	Mode         string   `json:"mode"`
	CollectionID *uint    `json:"collection_id"`
	Tags         []string `json:"tags"`
	MinScore     float64  `json:"min_score"`
}

// InternalSearchDocuments is called by im-service over the docker network.
// Auth: X-Internal-Token must match AI_INTERNAL_TOKEN (empty token disables endpoint).
func (h *Handler) InternalSearchDocuments(c *gin.Context) {
	expected := strings.TrimSpace(os.Getenv("AI_INTERNAL_TOKEN"))
	if expected == "" {
		response.Error(c, http.StatusServiceUnavailable, "internal kb search not configured")
		return
	}
	if subtle.ConstantTimeCompare([]byte(c.GetHeader("X-Internal-Token")), []byte(expected)) != 1 {
		response.Unauthorized(c, "invalid internal token")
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
		response.BadRequest(c, "positive tenant_id is required")
		return
	}
	ctx := context.WithValue(c.Request.Context(), middleware.TenantIDContextKey, tenantID)
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	skipVector := false
	switch mode {
	case "", "hybrid":
		skipVector = !h.status(ctx).Configured && (h.router == nil || !h.router.HasConfiguredModel(ctx, localmodel.AIOperationEmbed))
	case "vector":
		c.Request = c.Request.WithContext(ctx)
		if !h.requireConfigured(c) {
			return
		}
	}
	res, err := h.knowledge.SearchWithOptions(ctx, aisvc.HybridSearchRequest{
		Query:        req.Query,
		TopK:         req.TopK,
		Mode:         req.Mode,
		SkipVector:   skipVector,
		CollectionID: req.CollectionID,
		Tags:         req.Tags,
		MinScore:     req.MinScore,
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
	Days    int    `json:"days"`
	ModelID uint64 `json:"model_id"`
	Model   string `json:"model"`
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
	report, usage, modelName, err := h.insight.GenerateLogInsightWithModel(c.Request.Context(), req.Days, req.ModelID, req.Model)
	h.recordUsageOp(c, optionalUserID(c), localmodel.AIOperationChat, modelName, usage, 0, int(time.Since(startedAt).Milliseconds()), err)
	if err != nil {
		writeAIServiceError(c, "log insight generation failed", err)
		return
	}
	response.Success(c, gin.H{"report": report, "model": modelName})
}

// composeRequest is the POST /ai/compose body.
type composeRequest struct {
	Kind           string          `json:"kind" binding:"required"`
	Prompt         string          `json:"prompt" binding:"required"`
	Draft          string          `json:"draft"`
	Platform       string          `json:"platform"` // social_post kind：目标平台风格
	ModelID        uint64          `json:"model_id"`
	Model          string          `json:"model"`
	Temperature    *float64        `json:"temperature"`
	MaxTokens      *int            `json:"max_tokens"`
	ResponseFormat json.RawMessage `json:"response_format"`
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
	content, usage, modelName, err := h.insight.ComposeWithModel(c.Request.Context(), aisvc.ComposeRequest{
		Kind:     req.Kind,
		Prompt:   req.Prompt,
		Draft:    req.Draft,
		Platform: req.Platform,
		ModelID:  req.ModelID,
		Model:    req.Model,
		Options: aiclient.ChatOptions{
			Temperature:    req.Temperature,
			MaxTokens:      req.MaxTokens,
			ResponseFormat: req.ResponseFormat,
		},
	})
	h.recordUsageOp(c, optionalUserID(c), localmodel.AIOperationChat, modelName, usage, 0, int(time.Since(startedAt).Milliseconds()), err)
	if err != nil {
		writeAIServiceError(c, "compose failed", err)
		return
	}
	response.Success(c, gin.H{"content": content, "model": modelName})
}

// imageRequest is the POST /ai/image body. size is optional and falls back
// to the provider default (1024x1024) when omitted.
type imageRequest struct {
	Prompt  string `json:"prompt" binding:"required"`
	Size    string `json:"size"`
	ModelID uint64 `json:"model_id"`
	Model   string `json:"model"`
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
	result, modelName, err := h.insight.GenerateImageWithModel(c.Request.Context(), req.Prompt, aiclient.ImageOptions{
		Size: req.Size,
	}, req.ModelID, req.Model)
	imgCount := len(result.URLs) + len(result.B64)
	if err == nil && imgCount == 0 {
		imgCount = 1
	}
	h.recordUsageOp(c, optionalUserID(c), localmodel.AIOperationImage, modelName, nil, imgCount, int(time.Since(startedAt).Milliseconds()), err)
	if err != nil {
		writeAIServiceError(c, "image generation failed", err)
		return
	}
	urls := result.URLs
	b64 := result.B64
	if h.images != nil && (len(result.B64) > 0 || len(result.URLs) > 0) {
		if persisted := h.images.PersistImageResult(c.Request.Context(), optionalUserID(c), 0, modelName, req.Prompt, result); len(persisted) > 0 {
			urls = persisted
			b64 = nil
		}
	}
	response.Success(c, gin.H{"urls": urls, "b64": b64, "model": modelName})
}

// GetGeneratedImage serves a persisted tenant-scoped AI generated image.
// GET /api/v1/ai/images/:id
func (h *Handler) GetGeneratedImage(c *gin.Context) {
	if h.images == nil {
		response.NotFound(c, "generated image not found")
		return
	}
	img, err := h.images.GetImage(c.Request.Context(), c.Param("id"))
	if err != nil {
		if errors.Is(err, aisvc.ErrImageNotFound) {
			response.NotFound(c, "generated image not found")
			return
		}
		internalServerError(c, "load generated image failed", err)
		return
	}
	c.Header("Cache-Control", "private, max-age=86400")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, img.MimeType, img.Data)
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
	case errors.Is(err, aisvc.ErrInvalidSearchMode),
		errors.Is(err, aisvc.ErrModelNotFound),
		errors.Is(err, aisvc.ErrModelUnavailable),
		errors.Is(err, aisvc.ErrUnsupportedFileType),
		errors.Is(err, aisvc.ErrEmptyExtractedText),
		errors.Is(err, webhookx.ErrInvalidEndpoint),
		errors.Is(err, webhookx.ErrUnsafeEndpoint):
		response.BadRequest(c, err.Error())
	case errors.Is(err, aisvc.ErrConversationNotFound):
		response.NotFoundWithCode(c, response.ErrorCodeAIConversationNotFound, aisvc.ErrConversationNotFound.Error())
	case errors.Is(err, aisvc.ErrDocumentNotFound):
		response.NotFoundWithCode(c, response.ErrorCodeAIDocumentNotFound, aisvc.ErrDocumentNotFound.Error())
	case errors.Is(err, aisvc.ErrCollectionNotFound):
		response.NotFound(c, aisvc.ErrCollectionNotFound.Error())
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

// DebugSearchDocuments runs a 3-way RAG recall & ranking diagnostic comparing
// keyword (BM25), vector, hybrid RRF fusion, and rerank scores plus stage timings.
func (h *Handler) DebugSearchDocuments(c *gin.Context) {
	var req aisvc.DebugRetrievalRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Query) == "" {
		response.BadRequest(c, "query is required")
		return
	}
	if !h.hasProviderConfigured(c.Request.Context()) {
		req.SkipVector = true
	}
	res, err := h.knowledge.DebugRetrieval(c.Request.Context(), req)
	if err != nil {
		writeAIServiceError(c, "debug retrieval failed", err)
		return
	}
	response.Success(c, res)
}

func (h *Handler) hasProviderConfigured(ctx context.Context) bool {
	if h.status != nil && h.status(ctx).Configured {
		return true
	}
	if h.router != nil && h.router.HasConfiguredModel(ctx, localmodel.AIOperationEmbed) {
		return true
	}
	return false
}

// SyncDocumentURL incrementally re-fetches a URL-sourced document and skips
// re-embedding when the SHA-256 content hash is unchanged (unless force=true).
func (h *Handler) SyncDocumentURL(c *gin.Context) {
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
	var req struct {
		Force               bool `json:"force"`
		SyncIntervalMinutes *int `json:"sync_interval_minutes"`
	}
	_ = c.ShouldBindJSON(&req)
	if req.SyncIntervalMinutes != nil {
		if err := h.knowledge.UpdateDocumentSyncInterval(c.Request.Context(), documentID, *req.SyncIntervalMinutes); err != nil {
			writeAIServiceError(c, "update sync interval failed", err)
			return
		}
	}
	policy := webhookx.Policy{AllowHTTP: true, AllowPrivate: false}
	startedAt := time.Now()
	res, err := h.knowledge.SyncURLDocument(c.Request.Context(), documentID, policy, req.Force)
	if err == nil && res != nil && res.Changed {
		h.recordUsageOp(c, userID, localmodel.AIOperationEmbed, "", nil, 0, int(time.Since(startedAt).Milliseconds()), nil)
	}
	if err != nil {
		writeAIServiceError(c, "sync url document failed", err)
		return
	}
	response.Success(c, res)
}

// ListKBIngestJobs returns paginated durable KB ingestion / migration jobs.
func (h *Handler) ListKBIngestJobs(c *gin.Context) {
	req := paginationFromQuery(c)
	var docID uint
	if raw := strings.TrimSpace(c.Query("document_id")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 32); err == nil {
			docID = uint(parsed)
		}
	}
	items, total, err := h.knowledge.ListIngestJobs(c.Request.Context(), c.Query("status"), docID, req.Page, req.PageSize)
	if err != nil {
		writeAIServiceError(c, "list kb ingest jobs failed", err)
		return
	}
	response.PageSuccess(c, items, total, req.Page, req.PageSize)
}

// GetKBIngestJob loads one durable KB ingestion job by ID.
func (h *Handler) GetKBIngestJob(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid ingest job id")
		return
	}
	job, err := h.knowledge.GetIngestJob(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(c, "ingest job not found")
			return
		}
		writeAIServiceError(c, "get kb ingest job failed", err)
		return
	}
	response.Success(c, job)
}

// MigrateKBEmbeddings scans documents embedded under an outdated model/dimension
// and enqueues durable migrate_embeddings re-embedding jobs.
func (h *Handler) MigrateKBEmbeddings(c *gin.Context) {
	if !h.requireConfigured(c) {
		return
	}
	var req aisvc.MigrateEmbeddingsRequest
	_ = c.ShouldBindJSON(&req)
	res, err := h.knowledge.MigrateEmbeddings(c.Request.Context(), req)
	if err != nil {
		writeAIServiceError(c, "migrate kb embeddings failed", err)
		return
	}
	response.SuccessWithMessage(c, "向量模型迁移任务已创建", res)
}

// AgenticSearchDocuments runs Wave 3 query rewriting + multi-hop iterative RAG retrieval.
func (h *Handler) AgenticSearchDocuments(c *gin.Context) {
	var req aisvc.AgenticSearchRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Query) == "" {
		response.BadRequest(c, "query is required")
		return
	}
	if !h.hasProviderConfigured(c.Request.Context()) {
		req.SkipVector = true
	}
	res, err := h.knowledge.AgenticSearch(c.Request.Context(), req)
	if err != nil {
		writeAIServiceError(c, "agentic kb search failed", err)
		return
	}
	response.Success(c, res)
}

// EvaluateKnowledgeBase runs Recall@K, Precision@K, MRR, NDCG@K, and Faithfulness benchmarks.
func (h *Handler) EvaluateKnowledgeBase(c *gin.Context) {
	var req aisvc.RAGEvalRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Cases) == 0 {
		response.BadRequest(c, "cases are required")
		return
	}
	if !h.hasProviderConfigured(c.Request.Context()) {
		req.SkipVector = true
	}
	report, err := h.knowledge.EvaluateRAG(c.Request.Context(), req)
	if err != nil {
		writeAIServiceError(c, "evaluate knowledge base failed", err)
		return
	}
	response.Success(c, report)
}
