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
	documents   *aidao.DocumentDAO
	collections *aidao.CollectionDAO
	providers   aiclient.Providers
	router      *ModelRouter
}

// SetModelRouter injects the unified ai_models router for embeddings.
func (s *KnowledgeService) SetModelRouter(r *ModelRouter) {
	if s != nil {
		s.router = r
	}
}

func (s *KnowledgeService) resolveEmbedProvider(ctx context.Context) aiclient.Provider {
	if s != nil && s.router != nil {
		if resolved, _, err := s.router.ResolveProvider(ctx, 0, "", localmodel.AIOperationEmbed); err == nil && resolved != nil {
			return resolved
		}
	}
	if s == nil {
		return nil
	}
	return s.providers.Embed
}

// NewKnowledgeServiceWithDB builds a KnowledgeService backed by an injected
// database handle and provider set.
func NewKnowledgeServiceWithDB(db *gorm.DB, providers aiclient.Providers) KnowledgeService {
	return KnowledgeService{
		documents:   aidao.NewDocumentDAO(db),
		collections: aidao.NewCollectionDAO(db),
		providers:   providers,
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
}

// CreateDocumentResult reports the stored document and its chunk count.
type CreateDocumentResult struct {
	ID           uint   `json:"id"`
	Title        string `json:"title,omitempty"`
	ChunkCount   int    `json:"chunk_count"`
	Status       string `json:"status,omitempty"`
	SourceType   string `json:"source_type,omitempty"`
	CollectionID *uint  `json:"collection_id,omitempty"`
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

	chunkCount, err := s.storeChunksWithConfig(ctx, document.ID, opts.Content, cSize, cOverlap)
	if err != nil {
		_ = s.documents.UpdateStatusAndChunkCountContext(ctx, document.ID, localmodel.AIDocStatusFailed, err.Error(), 0)
		return nil, err
	}

	if err := s.documents.UpdateStatusAndChunkCountContext(ctx, document.ID, localmodel.AIDocStatusReady, "", chunkCount); err != nil {
		return nil, err
	}
	return &CreateDocumentResult{
		ID:           document.ID,
		Title:        document.Title,
		ChunkCount:   chunkCount,
		Status:       localmodel.AIDocStatusReady,
		SourceType:   sourceType,
		CollectionID: opts.CollectionID,
	}, nil
}

// storeChunks splits content, embeds it in batches, and persists the chunks
// under the given document using default chunk sizing.
func (s *KnowledgeService) storeChunks(ctx context.Context, documentID uint, content string) (int, error) {
	return s.storeChunksWithConfig(ctx, documentID, content, chunkTargetSize, chunkOverlap)
}

func (s *KnowledgeService) storeChunksWithConfig(ctx context.Context, documentID uint, content string, targetSize, overlap int) (int, error) {
	chunks := SplitIntoChunks(content, targetSize, overlap)
	for start := 0; start < len(chunks); start += embedBatchSize {
		end := start + embedBatchSize
		if end > len(chunks) {
			end = len(chunks)
		}
		batch := chunks[start:end]

		embedder := s.resolveEmbedProvider(ctx)
		if embedder == nil {
			return 0, fmt.Errorf("embedding provider is not configured")
		}
		vectors, err := embedder.Embed(ctx, batch)
		if err != nil {
			return 0, fmt.Errorf("embed document chunks: %w", err)
		}
		if len(vectors) != len(batch) {
			return 0, fmt.Errorf("embedding provider returned %d vectors for %d chunks", len(vectors), len(batch))
		}

		for i, chunkContent := range batch {
			chunk := &localmodel.AIDocumentChunk{
				DocumentID: documentID,
				ChunkIndex: start + i,
				Content:    chunkContent,
			}
			if err := s.documents.InsertChunkContext(ctx, chunk, vectors[i]); err != nil {
				return 0, err
			}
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

	oldChunks, err := s.documents.ListChunksContext(ctx, id)
	if err != nil {
		return nil, err
	}

	document.ChunkSize = cSize
	document.ChunkOverlap = cOverlap
	document.Status = localmodel.AIDocStatusIndexing
	document.ErrorMsg = ""
	document.UpdatedAt = time.Now()
	if err := s.documents.UpdateExtendedContext(ctx, document); err != nil {
		return nil, err
	}
	if err := s.documents.DeleteChunksContext(ctx, id); err != nil {
		return nil, err
	}

	chunkCount, err := s.storeChunksWithConfig(ctx, id, document.Content, cSize, cOverlap)
	if err != nil {
		for _, c := range oldChunks {
			_ = s.documents.InsertChunkContext(ctx, &localmodel.AIDocumentChunk{
				DocumentID: id, ChunkIndex: c.ChunkIndex, Content: c.Content,
			}, nil)
		}
		_ = s.documents.UpdateStatusAndChunkCountContext(ctx, id, localmodel.AIDocStatusFailed, err.Error(), len(oldChunks))
		return nil, fmt.Errorf("reindex document failed: %w", err)
	}

	if err := s.documents.UpdateStatusAndChunkCountContext(ctx, id, localmodel.AIDocStatusReady, "", chunkCount); err != nil {
		return nil, err
	}
	return &CreateDocumentResult{
		ID:           id,
		Title:        document.Title,
		ChunkCount:   chunkCount,
		Status:       localmodel.AIDocStatusReady,
		SourceType:   document.SourceType,
		CollectionID: document.CollectionID,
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
	oldDoc := *document
	oldChunks, err := s.documents.ListChunksContext(ctx, id)
	if err != nil {
		return nil, err
	}

	cSize := document.ChunkSize
	cOverlap := document.ChunkOverlap
	if opts.ChunkSize > 0 {
		cSize = opts.ChunkSize
	}
	if opts.ChunkOverlap > 0 || opts.ChunkSize > 0 {
		cOverlap = opts.ChunkOverlap
	}
	cSize, cOverlap = normalizeChunkParams(cSize, cOverlap)

	document.Title = opts.Title
	document.Content = opts.Content
	document.UploaderID = opts.UploaderID
	document.ChunkSize = cSize
	document.ChunkOverlap = cOverlap
	document.Status = localmodel.AIDocStatusIndexing
	document.ErrorMsg = ""
	if updateMeta {
		if opts.CollectionID != nil && s.collections != nil {
			if _, err := s.GetCollection(ctx, *opts.CollectionID); err != nil {
				return nil, err
			}
		}
		document.CollectionID = opts.CollectionID
		if opts.Tags != nil {
			document.Tags = cleanTags(opts.Tags)
		}
	}
	document.UpdatedAt = time.Now()
	if updateMeta {
		if err := s.documents.UpdateExtendedContext(ctx, document); err != nil {
			return nil, err
		}
	} else {
		if err := s.documents.UpdateContext(ctx, document); err != nil {
			return nil, err
		}
	}
	if err := s.documents.DeleteChunksContext(ctx, id); err != nil {
		return nil, err
	}

	chunkCount, err := s.storeChunksWithConfig(ctx, id, opts.Content, cSize, cOverlap)
	if err != nil {
		// 回滚兜底：恢复旧标题/正文与旧分块文本（向量无法复原，退回纯文本），
		// 保证文档内容不丢、分块数一致，避免"内容已改但零分块"的半成品。
		document.Title, document.Content = oldDoc.Title, oldDoc.Content
		document.CollectionID = oldDoc.CollectionID
		document.Tags = oldDoc.Tags
		document.ChunkSize, document.ChunkOverlap = oldDoc.ChunkSize, oldDoc.ChunkOverlap
		document.Status = localmodel.AIDocStatusFailed
		document.ErrorMsg = err.Error()
		_ = s.documents.UpdateExtendedContext(ctx, document)
		for _, c := range oldChunks {
			_ = s.documents.InsertChunkContext(ctx, &localmodel.AIDocumentChunk{
				DocumentID: id, ChunkIndex: c.ChunkIndex, Content: c.Content,
			}, nil)
		}
		_ = s.documents.UpdateStatusAndChunkCountContext(ctx, id, localmodel.AIDocStatusFailed, err.Error(), len(oldChunks))
		return nil, fmt.Errorf("re-embed document after update (rolled back): %w", err)
	}
	if err := s.documents.UpdateStatusAndChunkCountContext(ctx, id, localmodel.AIDocStatusReady, "", chunkCount); err != nil {
		return nil, err
	}
	return &CreateDocumentResult{
		ID:           id,
		Title:        document.Title,
		ChunkCount:   chunkCount,
		Status:       localmodel.AIDocStatusReady,
		SourceType:   document.SourceType,
		CollectionID: document.CollectionID,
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
