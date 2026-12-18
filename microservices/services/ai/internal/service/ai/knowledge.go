package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// ErrDocumentNotFound reports a missing knowledge-base document.
var ErrDocumentNotFound = errors.New("document not found")

// ErrCollectionNotFound reports a missing knowledge-base collection.
var ErrCollectionNotFound = errors.New("collection not found")

const (
	// chunkTargetSize is the approximate chunk size in characters.
	chunkTargetSize = 500
	// chunkOverlap is the number of trailing characters carried into the
	// next chunk for context continuity.
	chunkOverlap = 50
	// embedBatchSize bounds one embedding API call.
	embedBatchSize = 16
)

// KnowledgeService manages knowledge-base documents: chunking, embedding,
// and similarity search.
type KnowledgeService struct {
	documents    *aidao.DocumentDAO
	collections  *aidao.CollectionDAO
	ingestJobs   *aidao.KBIngestJobDAO
	ingestWakeup chan struct{}
	providers    aiclient.Providers
	router       *ModelRouter
	usage        *AIUsageService
}

func (s *KnowledgeService) ingestWakeupCh() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.ingestWakeup
}

func (s *KnowledgeService) notifyIngestWorker() {
	if s == nil || s.ingestWakeup == nil {
		return
	}
	select {
	case s.ingestWakeup <- struct{}{}:
	default:
	}
}

// SetModelRouter injects the unified ai_models router for embeddings.
func (s *KnowledgeService) SetModelRouter(r *ModelRouter) {
	if s != nil {
		s.router = r
	}
}

// SetUsageService injects usage logging so KB document/query embeddings are
// metered with upstream (or estimated) token counts and costs.
func (s *KnowledgeService) SetUsageService(u *AIUsageService) {
	if s != nil {
		s.usage = u
	}
}

func (s *KnowledgeService) resolveEmbedProviderWithModel(ctx context.Context) (aiclient.Provider, *localmodel.AIModel) {
	if s != nil && s.router != nil {
		if resolved, modelRow, err := s.router.ResolveProvider(ctx, 0, "", localmodel.AIOperationEmbed); err == nil && resolved != nil {
			return resolved, modelRow
		}
	}
	if s == nil {
		return nil, nil
	}
	return s.providers.Embed, nil
}

func (s *KnowledgeService) resolveEmbedProvider(ctx context.Context) aiclient.Provider {
	p, _ := s.resolveEmbedProviderWithModel(ctx)
	return p
}

func (s *KnowledgeService) embedTexts(ctx context.Context, texts []string) ([][]float32, error) {
	embedder, modelRow := s.resolveEmbedProviderWithModel(ctx)
	if embedder == nil {
		return nil, fmt.Errorf("embedding provider is not configured")
	}
	attrCtx, attr := aiclient.WithRouteAttribution(ctx)
	started := time.Now()
	var vecs [][]float32
	var usage aiclient.Usage
	var err error
	if up, ok := embedder.(aiclient.UsageEmbeddingProvider); ok {
		vecs, usage, err = up.EmbedWithUsage(attrCtx, texts)
	} else {
		vecs, err = embedder.Embed(attrCtx, texts)
		if err == nil {
			est := aiclient.EstimateEmbeddingTokens(texts)
			usage = aiclient.Usage{PromptTokens: est, TotalTokens: est, Estimated: true}
		}
	}
	s.recordEmbedUsage(ctx, attr, modelRow, usage, int(time.Since(started).Milliseconds()), err)
	return vecs, err
}

func (s *KnowledgeService) recordEmbedUsage(
	ctx context.Context,
	attr *aiclient.RouteAttribution,
	primaryModel *localmodel.AIModel,
	usage aiclient.Usage,
	latencyMs int,
	callErr error,
) {
	if s == nil || s.usage == nil {
		return
	}
	var pricing *AIModelUsagePricing
	var modelID uint64
	var modelName string
	if s.router != nil {
		pricing, modelID, modelName = s.router.ResolveServedPricing(ctx, attr, primaryModel)
	} else if primaryModel != nil {
		pricing = UsagePricingFromModel(primaryModel)
		modelID = primaryModel.ID
		modelName = primaryModel.Name
	}
	if modelName == "" {
		modelName = "embedding"
	}
	status := localmodel.AIUsageStatusSuccess
	errMsg := ""
	if callErr != nil {
		status = localmodel.AIUsageStatusError
		errMsg = callErr.Error()
	}
	pt := usage.PromptTokens
	tt := usage.TotalTokens
	if tt == 0 {
		tt = pt
	}
	cost := 0.0
	if pricing != nil {
		cost = pricing.CostForUsage(&usage)
	}
	var tid *uint64
	if tenantID := tenant.FromContext(ctx); tenantID > 0 {
		v := uint64(tenantID)
		tid = &v
	}
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_ = s.usage.RecordUsage(recCtx, &localmodel.AIUsageLog{
		ModelID:      modelID,
		ModelName:    modelName,
		TenantID:     tid,
		Operation:    localmodel.AIOperationEmbed,
		PromptTokens: &pt,
		TotalTokens:  &tt,
		Cost:         cost,
		LatencyMs:    &latencyMs,
		Status:       status,
		ErrorMsg:     errMsg,
	})
}

// NewKnowledgeServiceWithDB builds a KnowledgeService backed by an injected
// database handle and provider set.
func NewKnowledgeServiceWithDB(db *gorm.DB, providers aiclient.Providers) KnowledgeService {
	return KnowledgeService{
		documents:    aidao.NewDocumentDAO(db),
		collections:  aidao.NewCollectionDAO(db),
		ingestJobs:   aidao.NewKBIngestJobDAO(db),
		ingestWakeup: make(chan struct{}, 32),
		providers:    providers,
	}
}

// CollectionInput defines create/update inputs for a knowledge-base collection.
type CollectionInput struct {
	Name          string
	Description   string
	ChunkSize     int
	ChunkOverlap  int
	RerankEnabled bool
	UserID        uint
}

func normalizeChunkParams(size, overlap int) (int, int) {
	if size < 100 {
		size = chunkTargetSize
	}
	if size > 4000 {
		size = 4000
	}
	if overlap < 0 {
		overlap = chunkOverlap
	}
	if overlap >= size/2 {
		overlap = size / 4
	}
	return size, overlap
}

// ListCollections lists all tenant collections with document counts.
func (s *KnowledgeService) ListCollections(ctx context.Context) ([]localmodel.AIKBCollection, error) {
	if s == nil || s.collections == nil {
		return []localmodel.AIKBCollection{}, nil
	}
	cols, err := s.collections.ListContext(ctx)
	if err != nil {
		return nil, err
	}
	if cols == nil {
		return []localmodel.AIKBCollection{}, nil
	}
	return cols, nil
}

// GetCollection loads a single collection within the tenant.
func (s *KnowledgeService) GetCollection(ctx context.Context, id uint) (*localmodel.AIKBCollection, error) {
	if s == nil || s.collections == nil {
		return nil, ErrCollectionNotFound
	}
	col, err := s.collections.GetContext(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCollectionNotFound
		}
		return nil, err
	}
	return col, nil
}

// CreateCollection creates a new knowledge-base collection for the current tenant.
func (s *KnowledgeService) CreateCollection(ctx context.Context, in CollectionInput) (*localmodel.AIKBCollection, error) {
	if s == nil || s.collections == nil {
		return nil, fmt.Errorf("collection repository is not configured")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("collection name is required")
	}
	size, overlap := normalizeChunkParams(in.ChunkSize, in.ChunkOverlap)
	now := time.Now()
	col := &localmodel.AIKBCollection{
		TenantID:      tenant.FromContextOrDefault(ctx),
		Name:          name,
		Description:   strings.TrimSpace(in.Description),
		ChunkSize:     size,
		ChunkOverlap:  overlap,
		RerankEnabled: in.RerankEnabled,
		CreatedBy:     in.UserID,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := s.collections.CreateContext(ctx, col); err != nil {
		return nil, err
	}
	return col, nil
}

// UpdateCollection updates an existing collection's metadata and chunking defaults.
func (s *KnowledgeService) UpdateCollection(ctx context.Context, id uint, in CollectionInput) (*localmodel.AIKBCollection, error) {
	existing, err := s.GetCollection(ctx, id)
	if err != nil {
		return nil, err
	}
	if name := strings.TrimSpace(in.Name); name != "" {
		existing.Name = name
	}
	existing.Description = strings.TrimSpace(in.Description)
	if in.ChunkSize > 0 || in.ChunkOverlap > 0 {
		cSize := in.ChunkSize
		if cSize <= 0 {
			cSize = existing.ChunkSize
		}
		existing.ChunkSize, existing.ChunkOverlap = normalizeChunkParams(cSize, in.ChunkOverlap)
	}
	existing.RerankEnabled = in.RerankEnabled
	existing.UpdatedAt = time.Now()
	if err := s.collections.UpdateContext(ctx, existing); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCollectionNotFound
		}
		return nil, err
	}
	return existing, nil
}

// DeleteCollection removes a collection (detaching its documents rather than deleting them).
func (s *KnowledgeService) DeleteCollection(ctx context.Context, id uint) error {
	if s == nil || s.collections == nil {
		return ErrCollectionNotFound
	}
	err := s.collections.DeleteContext(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrCollectionNotFound
	}
	return err
}

// CreateDocumentOptions configures extended document ingestion metadata.
type CreateDocumentOptions struct {
	Title               string
	Content             string
	UploaderID          uint
	CollectionID        *uint
	SourceType          string
	SourceURI           string
	Tags                []string
	ChunkSize           int
	ChunkOverlap        int
	SyncIntervalMinutes int
	ContextualRetrieval bool
	Async               bool
}

// CreateDocumentResult reports the stored document and its chunk/diff counts.
type CreateDocumentResult struct {
	ID             uint   `json:"id"`
	Title          string `json:"title,omitempty"`
	ChunkCount     int    `json:"chunk_count"`
	ReusedChunks   int    `json:"reused_chunks,omitempty"`
	EmbeddedChunks int    `json:"embedded_chunks,omitempty"`
	EmbedModel     string `json:"embed_model,omitempty"`
	Status         string `json:"status,omitempty"`
	SourceType     string `json:"source_type,omitempty"`
	CollectionID   *uint  `json:"collection_id,omitempty"`
	JobID          uint64 `json:"job_id,omitempty"`
}

// CreateDocument stores a document, splits it into chunks, embeds them in
// batches, and persists the chunks with their embeddings.
func (s *KnowledgeService) CreateDocument(ctx context.Context, title, content string, uploaderID uint) (*CreateDocumentResult, error) {
	return s.CreateDocumentWithOptions(ctx, CreateDocumentOptions{
		Title:      title,
		Content:    content,
		UploaderID: uploaderID,
		SourceType: localmodel.AIDocSourceText,
	})
}

// CreateDocumentIdempotent deduplicates document creation by (tenant, source_type, source_uri)
// so approval-gated Agent tool retries after a worker crash do not create duplicate KB documents.
func (s *KnowledgeService) CreateDocumentIdempotent(
	ctx context.Context,
	title, content string,
	uploaderID uint,
	sourceType, sourceURI string,
) (*CreateDocumentResult, error) {
	sourceType = strings.TrimSpace(sourceType)
	sourceURI = strings.TrimSpace(sourceURI)
	if sourceType != "" && sourceURI != "" {
		existing, err := s.documents.GetBySourceContext(ctx, sourceType, sourceURI)
		if err == nil && existing != nil {
			if existing.Status == localmodel.AIDocStatusReady {
				return &CreateDocumentResult{
					ID:           existing.ID,
					Title:        existing.Title,
					ChunkCount:   existing.ChunkCount,
					Status:       existing.Status,
					SourceType:   existing.SourceType,
					CollectionID: existing.CollectionID,
				}, nil
			}
			// Previous attempt left a failed row: heal it in-place instead of duplicating.
			return s.UpdateDocumentWithOptions(ctx, existing.ID, CreateDocumentOptions{
				Title:      title,
				Content:    content,
				UploaderID: uploaderID,
			}, false)
		} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}
	return s.CreateDocumentWithOptions(ctx, CreateDocumentOptions{
		Title:      title,
		Content:    content,
		UploaderID: uploaderID,
		SourceType: sourceType,
		SourceURI:  sourceURI,
	})
}

// CreateDocumentWithOptions ingests a document with collection/source/tags and
// custom chunking parameters. If collection defaults exist and caller left
// chunk sizes unset, the collection's chunk_size & chunk_overlap are inherited.
func (s *KnowledgeService) CreateDocumentWithOptions(ctx context.Context, opts CreateDocumentOptions) (*CreateDocumentResult, error) {
	cSize := opts.ChunkSize
	cOverlap := opts.ChunkOverlap
	if opts.CollectionID != nil && s.collections != nil {
		col, err := s.GetCollection(ctx, *opts.CollectionID)
		if err != nil {
			return nil, err
		}
		if cSize <= 0 {
			cSize = col.ChunkSize
		}
		if cOverlap <= 0 && opts.ChunkSize <= 0 {
			cOverlap = col.ChunkOverlap
		}
	}
	cSize, cOverlap = normalizeChunkParams(cSize, cOverlap)

	sourceType := strings.TrimSpace(opts.SourceType)
	if sourceType == "" {
		sourceType = localmodel.AIDocSourceText
	}
	tags := cleanTags(opts.Tags)

	now := time.Now()
	syncInterval := opts.SyncIntervalMinutes
	if syncInterval < 0 {
		syncInterval = 0
	}
	var lastSynced *time.Time
	syncStatus := ""
	if sourceType == localmodel.AIDocSourceURL {
		tNow := now
		lastSynced = &tNow
		syncStatus = "synced"
	}
	document := &localmodel.AIDocument{
		TenantID:            tenant.FromContextOrDefault(ctx),
		CollectionID:        opts.CollectionID,
		Title:               strings.TrimSpace(opts.Title),
		Content:             opts.Content,
		SourceType:          sourceType,
		SourceURI:           strings.TrimSpace(opts.SourceURI),
		Tags:                tags,
		Status:              localmodel.AIDocStatusIndexing,
		ChunkSize:           cSize,
		ChunkOverlap:        cOverlap,
		SyncIntervalMinutes: syncInterval,
		LastSyncedAt:        lastSynced,
		ContentHash:         ComputeContentHash(opts.Content),
		SyncStatus:          syncStatus,
		UploaderID:          opts.UploaderID,
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	if err := s.documents.CreateContext(ctx, document); err != nil {
		return nil, err
	}

	if opts.Async && s.ingestJobs != nil {
		job := &localmodel.AIKBIngestJob{
			TenantID:           document.TenantID,
			DocumentID:         document.ID,
			CollectionID:       opts.CollectionID,
			JobType:            localmodel.KBIngestJobTypeIngest,
			Status:             localmodel.KBIngestJobQueued,
			MaxAttempts:        3,
			ChunkSize:          cSize,
			ChunkOverlap:       cOverlap,
			ContextualRetrieve: opts.ContextualRetrieval,
			TargetEmbedModel:   s.activeEmbedModelName(ctx),
			CreatedBy:          opts.UploaderID,
		}
		if err := s.ingestJobs.EnqueueContext(ctx, job); err != nil {
			_ = s.documents.UpdateStatusAndChunkCountContext(ctx, document.ID, localmodel.AIDocStatusFailed, err.Error(), 0)
			return nil, err
		}
		s.notifyIngestWorker()
		return &CreateDocumentResult{
			ID:           document.ID,
			Title:        document.Title,
			ChunkCount:   0,
			Status:       localmodel.AIDocStatusIndexing,
			SourceType:   sourceType,
			CollectionID: opts.CollectionID,
			JobID:        job.ID,
		}, nil
	}

	richChunks, stats, err := s.prepareAndEmbedChunksWithDiff(ctx, 0, document.Title, opts.Content, cSize, cOverlap, opts.ContextualRetrieval, false)
	if err != nil {
		_ = s.documents.UpdateStatusAndChunkCountContext(ctx, document.ID, localmodel.AIDocStatusFailed, err.Error(), 0)
		return nil, err
	}
	if err := s.documents.ReplaceDocumentChunksV2Context(ctx, document, false, richChunks, nil); err != nil {
		_ = s.documents.UpdateStatusAndChunkCountContext(ctx, document.ID, localmodel.AIDocStatusFailed, err.Error(), 0)
		return nil, err
	}
	return &CreateDocumentResult{
		ID:             document.ID,
		Title:          document.Title,
		ChunkCount:     stats.TotalChunks,
		ReusedChunks:   stats.ReusedChunks,
		EmbeddedChunks: stats.EmbeddedChunks,
		EmbedModel:     stats.EmbedModel,
		Status:         localmodel.AIDocStatusReady,
		SourceType:     sourceType,
		CollectionID:   opts.CollectionID,
	}, nil
}

func (s *KnowledgeService) resolveContextProvider(ctx context.Context, enabled bool) aiclient.Provider {
	if !enabled || s == nil {
		return nil
	}
	if s.router != nil {
		if p, _, err := s.router.ResolveProvider(ctx, 0, "", localmodel.AIOperationChat); err == nil && p != nil {
			return p
		}
	}
	return s.providers.Chat
}

// prepareAndEmbedChunksWithDiff runs structure-aware chunking + optional
// Contextual Retrieval, loads existing chunk vectors for documentID (when > 0),
// reuses embeddings for unchanged chunks from the same embed_model, and batch-
// embeds only new or modified chunks.
func (s *KnowledgeService) prepareAndEmbedChunksWithDiff(
	ctx context.Context,
	documentID uint,
	title, content string,
	targetSize, overlap int,
	contextualRetrieval bool,
	reuseUnchanged bool,
) ([]aidao.RichChunkInsert, ChunkEmbedStats, error) {
	structured := SplitDocumentStructured(ctx, content, ChunkingOptions{
		Title:               title,
		TargetSize:          targetSize,
		Overlap:             overlap,
		ContextualRetrieval: contextualRetrieval,
		ContextProvider:     s.resolveContextProvider(ctx, contextualRetrieval),
	})
	if len(structured) == 0 {
		return []aidao.RichChunkInsert{}, ChunkEmbedStats{}, nil
	}

	embedModel := s.activeEmbedModelName(ctx)
	var cache map[string]aidao.CachedChunkVector
	if reuseUnchanged && documentID > 0 && s.documents != nil {
		cache, _ = s.documents.ListChunkCacheContext(ctx, documentID)
	}

	type pendingEmbed struct {
		pos  int
		text string
	}
	inserts := make([]aidao.RichChunkInsert, len(structured))
	var toEmbed []pendingEmbed
	reusedCount := 0
	embedDim := 0

	for i, sc := range structured {
		inserts[i] = aidao.RichChunkInsert{
			ChunkIndex:    sc.Index,
			Content:       sc.Content,
			ContentHash:   sc.ContentHash,
			HeadingPath:   sc.HeadingPath,
			ContextPrefix: sc.ContextPrefix,
			EmbedModel:    embedModel,
			SearchTokens:  sc.SearchTokens,
		}
		if cached, ok := cache[sc.ContentHash]; ok && cached.EmbedModel == embedModel && (len(cached.Embedding) > 0 || cached.EmbedDim > 0) {
			inserts[i].Embedding = cached.Embedding
			inserts[i].EmbedDim = cached.EmbedDim
			if inserts[i].EmbedDim == 0 {
				inserts[i].EmbedDim = len(cached.Embedding)
			}
			if embedDim == 0 && inserts[i].EmbedDim > 0 {
				embedDim = inserts[i].EmbedDim
			}
			reusedCount++
			continue
		}
		toEmbed = append(toEmbed, pendingEmbed{pos: i, text: sc.EmbedText})
	}

	for start := 0; start < len(toEmbed); start += embedBatchSize {
		end := start + embedBatchSize
		if end > len(toEmbed) {
			end = len(toEmbed)
		}
		batch := toEmbed[start:end]
		texts := make([]string, len(batch))
		for j, item := range batch {
			texts[j] = item.text
		}
		batchVectors, err := s.embedTexts(ctx, texts)
		if err != nil {
			return nil, ChunkEmbedStats{}, fmt.Errorf("embed document chunks: %w", err)
		}
		if len(batchVectors) != len(batch) {
			return nil, ChunkEmbedStats{}, fmt.Errorf("embedding provider returned %d vectors for %d chunks", len(batchVectors), len(batch))
		}
		for j, item := range batch {
			vec := batchVectors[j]
			inserts[item.pos].Embedding = vec
			inserts[item.pos].EmbedDim = len(vec)
			if embedDim == 0 && len(vec) > 0 {
				embedDim = len(vec)
			}
		}
	}

	return inserts, ChunkEmbedStats{
		TotalChunks:    len(inserts),
		ReusedChunks:   reusedCount,
		EmbeddedChunks: len(toEmbed),
		EmbedModel:     embedModel,
		EmbedDim:       embedDim,
	}, nil
}

// indexDocumentNow runs full structure-aware chunking + chunk-level diff
// embedding + atomic DB replacement for an existing document (used by both
// synchronous APIs and durable KBIngestWorker jobs).
func (s *KnowledgeService) indexDocumentNow(
	ctx context.Context,
	documentID uint,
	chunkSize, chunkOverlap int,
	contextualRetrieval bool,
) (ChunkEmbedStats, error) {
	document, err := s.GetDocument(ctx, documentID)
	if err != nil {
		return ChunkEmbedStats{}, err
	}
	cSize := chunkSize
	if cSize <= 0 {
		cSize = document.ChunkSize
	}
	cOverlap := chunkOverlap
	if cOverlap <= 0 && chunkSize <= 0 {
		cOverlap = document.ChunkOverlap
	}
	cSize, cOverlap = normalizeChunkParams(cSize, cOverlap)

	richChunks, stats, err := s.prepareAndEmbedChunksWithDiff(ctx, document.ID, document.Title, document.Content, cSize, cOverlap, contextualRetrieval, false)
	if err != nil {
		return ChunkEmbedStats{}, err
	}
	document.ChunkSize = cSize
	document.ChunkOverlap = cOverlap
	document.ContentHash = ComputeContentHash(document.Content)
	document.UpdatedAt = time.Now()
	if err := s.documents.ReplaceDocumentChunksV2Context(ctx, document, false, richChunks, nil); err != nil {
		return ChunkEmbedStats{}, err
	}
	return stats, nil
}

func (s *KnowledgeService) embedChunks(ctx context.Context, content string, targetSize, overlap int) ([]string, [][]float32, error) {
	chunks := SplitIntoChunks(content, targetSize, overlap)
	vectors := make([][]float32, 0, len(chunks))
	for start := 0; start < len(chunks); start += embedBatchSize {
		end := start + embedBatchSize
		if end > len(chunks) {
			end = len(chunks)
		}
		batch := chunks[start:end]

		batchVectors, err := s.embedTexts(ctx, batch)
		if err != nil {
			return nil, nil, fmt.Errorf("embed document chunks: %w", err)
		}
		if len(batchVectors) != len(batch) {
			return nil, nil, fmt.Errorf("embedding provider returned %d vectors for %d chunks", len(batchVectors), len(batch))
		}
		vectors = append(vectors, batchVectors...)
	}
	return chunks, vectors, nil
}

func (s *KnowledgeService) storeChunksWithConfig(ctx context.Context, documentID uint, content string, targetSize, overlap int) (int, error) {
	chunks, vectors, err := s.embedChunks(ctx, content, targetSize, overlap)
	if err != nil {
		return 0, err
	}
	for i, chunkContent := range chunks {
		chunk := &localmodel.AIDocumentChunk{
			DocumentID: documentID,
			ChunkIndex: i,
			Content:    chunkContent,
		}
		if err := s.documents.InsertChunkContext(ctx, chunk, vectors[i]); err != nil {
			return 0, err
		}
	}
	return len(chunks), nil
}

func cleanTags(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		t := strings.TrimSpace(raw)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// ReindexDocument re-chunks and re-embeds an existing document, optionally
// overriding its chunk_size, chunk_overlap, or collection_id.
func (s *KnowledgeService) ReindexDocument(ctx context.Context, id uint, chunkSize, chunkOverlap int, collectionID *uint, updateCollection bool) (*CreateDocumentResult, error) {
	document, err := s.GetDocument(ctx, id)
	if err != nil {
		return nil, err
	}
	if updateCollection {
		if collectionID != nil && s.collections != nil {
			if _, err := s.GetCollection(ctx, *collectionID); err != nil {
				return nil, err
			}
		}
		document.CollectionID = collectionID
	}

	cSize := chunkSize
	if cSize <= 0 {
		cSize = document.ChunkSize
	}
	cOverlap := chunkOverlap
	if cOverlap <= 0 && chunkSize <= 0 {
		cOverlap = document.ChunkOverlap
	}
	cSize, cOverlap = normalizeChunkParams(cSize, cOverlap)

	// Explicit ReindexDocument always computes fresh embeddings (reuseUnchanged=false)
	// BEFORE mutating DB rows, preserving existing vectors intact if embedding fails.
	richChunks, stats, err := s.prepareAndEmbedChunksWithDiff(ctx, document.ID, document.Title, document.Content, cSize, cOverlap, false, false)
	if err != nil {
		return nil, fmt.Errorf("reindex document failed: %w", err)
	}

	document.ChunkSize = cSize
	document.ChunkOverlap = cOverlap
	document.ContentHash = ComputeContentHash(document.Content)
	document.UpdatedAt = time.Now()
	if err := s.documents.ReplaceDocumentChunksV2Context(ctx, document, true, richChunks, nil); err != nil {
		return nil, fmt.Errorf("reindex document failed: %w", err)
	}
	return &CreateDocumentResult{
		ID:             id,
		Title:          document.Title,
		ChunkCount:     stats.TotalChunks,
		ReusedChunks:   stats.ReusedChunks,
		EmbeddedChunks: stats.EmbeddedChunks,
		EmbedModel:     stats.EmbedModel,
		Status:         localmodel.AIDocStatusReady,
		SourceType:     document.SourceType,
		CollectionID:   document.CollectionID,
	}, nil
}

// ListDocumentsFiltered returns one page of documents with extended metadata and filters.
func (s *KnowledgeService) ListDocumentsFiltered(ctx context.Context, req pagination.PageRequest, filter aidao.DocumentFilter) ([]localmodel.AIDocument, int64, error) {
	return s.documents.ListFilteredContext(ctx, req, filter)
}

// UpdateDocument replaces a document's title/content and re-ingests its
// chunks: delete old, re-chunk, re-embed. Keeps the document id.
// If re-embedding fails, the previous title/content and chunk text are
// restored so the document never ends up half-updated (new content, no chunks).
func (s *KnowledgeService) UpdateDocument(ctx context.Context, id uint, title, content string, uploaderID uint) (*CreateDocumentResult, error) {
	return s.UpdateDocumentWithOptions(ctx, id, CreateDocumentOptions{
		Title:      title,
		Content:    content,
		UploaderID: uploaderID,
	}, false)
}

// UpdateDocumentWithOptions replaces a document's content & optional metadata
// (collection/tags/chunk config) and re-ingests its chunks with rollback safety.
func (s *KnowledgeService) UpdateDocumentWithOptions(ctx context.Context, id uint, opts CreateDocumentOptions, updateMeta bool) (*CreateDocumentResult, error) {
	document, err := s.GetDocument(ctx, id)
	if err != nil {
		return nil, err
	}

	cSize := document.ChunkSize
	if opts.ChunkSize > 0 {
		cSize = opts.ChunkSize
	}
	cOverlap := document.ChunkOverlap
	if opts.ChunkOverlap > 0 || opts.ChunkSize > 0 {
		cOverlap = opts.ChunkOverlap
	}
	cSize, cOverlap = normalizeChunkParams(cSize, cOverlap)

	if updateMeta {
		if opts.CollectionID != nil && s.collections != nil {
			if _, err := s.GetCollection(ctx, *opts.CollectionID); err != nil {
				return nil, err
			}
		}
	}

	// Compute all embeddings with chunk-level diff BEFORE mutating DB rows,
	// preserving existing content and vectors intact if embedding fails.
	richChunks, stats, err := s.prepareAndEmbedChunksWithDiff(ctx, document.ID, opts.Title, opts.Content, cSize, cOverlap, opts.ContextualRetrieval, true)
	if err != nil {
		return nil, fmt.Errorf("re-embed document after update: %w", err)
	}

	document.Title = opts.Title
	document.Content = opts.Content
	document.ContentHash = ComputeContentHash(opts.Content)
	document.UploaderID = opts.UploaderID
	document.ChunkSize = cSize
	document.ChunkOverlap = cOverlap
	if updateMeta {
		document.CollectionID = opts.CollectionID
		if opts.Tags != nil {
			document.Tags = cleanTags(opts.Tags)
		}
	}
	document.UpdatedAt = time.Now()
	if err := s.documents.ReplaceDocumentChunksV2Context(ctx, document, updateMeta, richChunks, nil); err != nil {
		return nil, fmt.Errorf("replace document chunks after update: %w", err)
	}
	return &CreateDocumentResult{
		ID:             id,
		Title:          document.Title,
		ChunkCount:     stats.TotalChunks,
		ReusedChunks:   stats.ReusedChunks,
		EmbeddedChunks: stats.EmbeddedChunks,
		EmbedModel:     stats.EmbedModel,
		Status:         localmodel.AIDocStatusReady,
		SourceType:     document.SourceType,
		CollectionID:   document.CollectionID,
	}, nil
}

// ListDocumentChunks returns the chunks of one document in index order. The
// document must exist and belong to the caller's tenant.
func (s *KnowledgeService) ListDocumentChunks(ctx context.Context, id uint) ([]localmodel.AIDocumentChunk, error) {
	if _, err := s.GetDocument(ctx, id); err != nil {
		return nil, err
	}
	return s.documents.ListChunksContext(ctx, id)
}

// ListDocuments returns one page of documents.
func (s *KnowledgeService) ListDocuments(ctx context.Context, req pagination.PageRequest) ([]localmodel.AIDocument, int64, error) {
	return s.documents.ListContext(ctx, req)
}

// CountDocuments returns the number of stored documents.
func (s *KnowledgeService) CountDocuments(ctx context.Context) (int64, error) {
	return s.documents.CountContext(ctx)
}

// GetDocument loads one knowledge-base document within the tenant.
func (s *KnowledgeService) GetDocument(ctx context.Context, id uint) (*localmodel.AIDocument, error) {
	document, err := s.documents.GetContext(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrDocumentNotFound
		}
		return nil, err
	}
	return document, nil
}

// DeleteDocument removes a document and its chunks within the tenant.
func (s *KnowledgeService) DeleteDocument(ctx context.Context, id uint) error {
	err := s.documents.DeleteContext(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrDocumentNotFound
	}
	return err
}

// Search embeds the query (when available) and runs hybrid vector+keyword RRF
// retrieval, degrading to keyword search if embeddings are unavailable.
func (s *KnowledgeService) Search(ctx context.Context, query string, topK int) ([]aidao.ChunkMatch, error) {
	res, err := s.SearchWithOptions(ctx, HybridSearchRequest{
		Query: query,
		TopK:  topK,
		Mode:  aidao.SearchModeHybrid,
	})
	if err != nil {
		return nil, err
	}
	return res.Matches, nil
}

// SplitIntoChunks aggregates paragraphs into chunks of roughly targetSize
// characters, carrying overlap trailing characters between chunks. A
// paragraph longer than targetSize is split hard at targetSize boundaries.
func SplitIntoChunks(content string, targetSize, overlap int) []string {
	if targetSize <= 0 {
		targetSize = chunkTargetSize
	}
	if overlap < 0 || overlap >= targetSize {
		overlap = 0
	}

	content = strings.ReplaceAll(content, "\r\n", "\n")
	paragraphs := strings.Split(content, "\n\n")

	var pieces []string
	for _, paragraph := range paragraphs {
		paragraph = strings.TrimSpace(paragraph)
		if paragraph == "" {
			continue
		}
		runes := []rune(paragraph)
		for len(runes) > targetSize {
			pieces = append(pieces, string(runes[:targetSize]))
			runes = runes[targetSize:]
		}
		if len(runes) > 0 {
			pieces = append(pieces, string(runes))
		}
	}

	var chunks []string
	var current []rune
	for _, piece := range pieces {
		pieceRunes := []rune(piece)
		if len(current) > 0 && len(current)+len(pieceRunes)+2 > targetSize {
			chunks = append(chunks, string(current))
			if overlap > 0 && len(current) > overlap {
				tail := make([]rune, overlap)
				copy(tail, current[len(current)-overlap:])
				current = tail
			} else {
				current = current[:0]
			}
		}
		if len(current) > 0 {
			current = append(current, '\n', '\n')
		}
		current = append(current, pieceRunes...)
	}
	if len(current) > 0 {
		chunks = append(chunks, string(current))
	}
	return chunks
}
