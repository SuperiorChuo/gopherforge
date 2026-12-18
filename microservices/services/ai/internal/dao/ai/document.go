package ai

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/tenant"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
)

// DocumentDAO persists knowledge-base documents and their embedded chunks.
// The pgvector embedding column is written and queried through raw SQL
// because GORM has no native vector type support.
type DocumentDAO struct {
	db *gorm.DB
}

// NewDocumentDAO builds a DocumentDAO backed by an injected handle.
func NewDocumentDAO(db *gorm.DB) *DocumentDAO {
	return &DocumentDAO{db: db}
}

func (d *DocumentDAO) dbWithContext(ctx context.Context) *gorm.DB {
	if ctx == nil {
		ctx = context.Background()
	}
	return d.db.WithContext(ctx)
}

// CreateContext inserts a document row.
func (d *DocumentDAO) CreateContext(ctx context.Context, document *localmodel.AIDocument) error {
	return d.dbWithContext(ctx).Create(document).Error
}

// GetContext loads one document within the tenant.
func (d *DocumentDAO) GetContext(ctx context.Context, id uint) (*localmodel.AIDocument, error) {
	var document localmodel.AIDocument
	result := d.dbWithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		First(&document)
	return &document, result.Error
}

// GetBySourceContext looks up a document by tenant + (source_type, source_uri),
// used to deduplicate idempotent tool-created documents across worker retries.
func (d *DocumentDAO) GetBySourceContext(ctx context.Context, sourceType, sourceURI string) (*localmodel.AIDocument, error) {
	var document localmodel.AIDocument
	result := d.dbWithContext(ctx).
		Where("tenant_id = ? AND source_type = ? AND source_uri = ?", tenant.FromContextOrDefault(ctx), sourceType, sourceURI).
		Order("id ASC").
		First(&document)
	if result.Error != nil {
		return nil, result.Error
	}
	return &document, nil
}

// UpdateChunkCountContext stores the final chunk count of a document within
// the tenant.
func (d *DocumentDAO) UpdateChunkCountContext(ctx context.Context, documentID uint, chunkCount int) error {
	return d.dbWithContext(ctx).
		Model(&localmodel.AIDocument{}).
		Where("id = ? AND tenant_id = ?", documentID, tenant.FromContextOrDefault(ctx)).
		Update("chunk_count", chunkCount).Error
}

// documentListColumns are the metadata columns returned by the legacy list endpoint.
// AIDocument.Content holds the whole uploaded document (type:text), so
// selecting it for a list page pulls every document body into memory for
// nothing — the detail endpoint (GetContext) still returns all columns.
var documentListColumns = []string{
	"id", "tenant_id", "title", "uploader_id", "chunk_count", "created_at", "updated_at",
}

// documentExtendedListColumns includes Wave 2 collection/source/status and URL sync metadata
// while still omitting the full content body.
var documentExtendedListColumns = []string{
	"id", "tenant_id", "collection_id", "title", "source_type", "source_uri",
	"tags", "status", "error_msg", "chunk_size", "chunk_overlap",
	"sync_interval_minutes", "last_synced_at", "content_hash", "sync_status",
	"uploader_id", "chunk_count", "created_at", "updated_at",
}

// DocumentFilter narrows knowledge-base document listings.
type DocumentFilter struct {
	CollectionID *uint
	Unassigned   bool
	Status       string
	SourceType   string
	Keyword      string
}

// ListFilteredContext returns one page of documents with extended metadata and
// optional collection/status/source/keyword filtering (still excluding content).
func (d *DocumentDAO) ListFilteredContext(ctx context.Context, req pagination.PageRequest, filter DocumentFilter) ([]localmodel.AIDocument, int64, error) {
	var documents []localmodel.AIDocument
	var total int64

	query := d.dbWithContext(ctx).Model(&localmodel.AIDocument{}).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx))

	if filter.CollectionID != nil {
		query = query.Where("collection_id = ?", *filter.CollectionID)
	} else if filter.Unassigned {
		query = query.Where("collection_id IS NULL")
	}
	if status := strings.TrimSpace(filter.Status); status != "" {
		query = query.Where("status = ?", status)
	}
	if src := strings.TrimSpace(filter.SourceType); src != "" {
		query = query.Where("source_type = ?", src)
	}
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		pat := "%" + escapeLikePattern(strings.ToLower(kw)) + "%"
		query = query.Where(`LOWER(title) LIKE ? ESCAPE '\' OR LOWER(source_uri) LIKE ? ESCAPE '\'`, pat, pat)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	result := query.
		Select(documentExtendedListColumns).
		Scopes(pagination.Paginate(req)).
		Order("created_at DESC").
		Find(&documents)
	return documents, total, result.Error
}

// UpdateStatusAndChunkCountContext updates indexing status, error_msg, and chunk_count.
func (d *DocumentDAO) UpdateStatusAndChunkCountContext(ctx context.Context, documentID uint, status, errorMsg string, chunkCount int) error {
	return d.dbWithContext(ctx).
		Model(&localmodel.AIDocument{}).
		Where("id = ? AND tenant_id = ?", documentID, tenant.FromContextOrDefault(ctx)).
		Updates(map[string]any{
			"status":      status,
			"error_msg":   errorMsg,
			"chunk_count": chunkCount,
		}).Error
}

// UpdateExtendedContext updates editable metadata + content + chunking parameters.
func (d *DocumentDAO) UpdateExtendedContext(ctx context.Context, document *localmodel.AIDocument) error {
	return d.dbWithContext(ctx).
		Model(&localmodel.AIDocument{}).
		Where("id = ? AND tenant_id = ?", document.ID, document.TenantID).
		Select("title", "content", "collection_id", "tags", "chunk_size", "chunk_overlap", "status", "error_msg", "uploader_id", "updated_at").
		Updates(document).Error
}

// ListContext returns one page of documents for the tenant, newest first.
// Content is deliberately excluded; see documentListColumns.
func (d *DocumentDAO) ListContext(ctx context.Context, req pagination.PageRequest) ([]localmodel.AIDocument, int64, error) {
	var documents []localmodel.AIDocument
	var total int64

	query := d.dbWithContext(ctx).Model(&localmodel.AIDocument{}).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx))
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	result := query.
		Select(documentListColumns).
		Scopes(pagination.Paginate(req)).
		Order("created_at DESC").
		Find(&documents)
	return documents, total, result.Error
}

// CountContext returns the number of stored documents for the tenant.
func (d *DocumentDAO) CountContext(ctx context.Context) (int64, error) {
	var total int64
	err := d.dbWithContext(ctx).Model(&localmodel.AIDocument{}).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx)).
		Count(&total).Error
	return total, err
}

// DeleteContext deletes a document within the tenant; chunks cascade at the
// database level.
func (d *DocumentDAO) DeleteContext(ctx context.Context, id uint) error {
	result := d.dbWithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		Delete(&localmodel.AIDocument{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateContext saves title/content/uploader/updated_at of an existing
// document, scoped by id + tenant (the caller must have loaded it first).
func (d *DocumentDAO) UpdateContext(ctx context.Context, document *localmodel.AIDocument) error {
	return d.dbWithContext(ctx).
		Model(&localmodel.AIDocument{}).
		Where("id = ? AND tenant_id = ?", document.ID, document.TenantID).
		Select("title", "content", "uploader_id", "updated_at").
		Updates(map[string]interface{}{
			"title":       document.Title,
			"content":     document.Content,
			"uploader_id": document.UploaderID,
			"updated_at":  document.UpdatedAt,
		}).Error
}

// DeleteChunksContext removes all chunks of a document. Used before
// re-ingesting a document whose content changed.
func (d *DocumentDAO) DeleteChunksContext(ctx context.Context, documentID uint) error {
	return d.dbWithContext(ctx).
		Where("document_id = ?", documentID).
		Delete(&localmodel.AIDocumentChunk{}).Error
}

// ListChunksContext returns the chunks of one document in index order.
func (d *DocumentDAO) ListChunksContext(ctx context.Context, documentID uint) ([]localmodel.AIDocumentChunk, error) {
	return fullread.All[localmodel.AIDocumentChunk](d.dbWithContext(ctx).
		Where("document_id = ?", documentID).
		Order("chunk_index ASC"))
}

// InsertChunkContext inserts one chunk with its embedding via raw SQL. A nil
// embedding stores SQL NULL so the chunk is excluded from similarity search.
func (d *DocumentDAO) InsertChunkContext(ctx context.Context, chunk *localmodel.AIDocumentChunk, embedding []float32) error {
	return insertChunkOnDB(d.dbWithContext(ctx), chunk, embedding)
}

func insertChunkOnDB(tx *gorm.DB, chunk *localmodel.AIDocumentChunk, embedding []float32) error {
	if tx.Name() != "postgres" {
		return tx.Create(chunk).Error
	}
	if embedding == nil {
		return tx.Exec(
			`INSERT INTO ai_document_chunks (document_id, chunk_index, content, embedding) VALUES ($1, $2, $3, NULL)`,
			chunk.DocumentID, chunk.ChunkIndex, chunk.Content,
		).Error
	}
	return tx.Exec(
		`INSERT INTO ai_document_chunks (document_id, chunk_index, content, embedding) VALUES ($1, $2, $3, $4::vector)`,
		chunk.DocumentID, chunk.ChunkIndex, chunk.Content, EncodeVector(embedding),
	).Error
}

// ReplaceDocumentChunksContext atomically updates a document's metadata/status
// and replaces all of its chunks with precomputed embeddings inside a single DB
// transaction. If any write fails, the transaction rolls back and preserves the
// previous chunks and vectors intact (never reinserting NULL vectors).
func (d *DocumentDAO) ReplaceDocumentChunksContext(
	ctx context.Context,
	document *localmodel.AIDocument,
	updateExtended bool,
	chunks []string,
	vectors [][]float32,
) error {
	if len(chunks) != len(vectors) {
		return fmt.Errorf("chunk/vector count mismatch: %d vs %d", len(chunks), len(vectors))
	}
	return d.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		document.Status = localmodel.AIDocStatusReady
		document.ErrorMsg = ""
		document.ChunkCount = len(chunks)
		if updateExtended {
			if err := tx.Model(&localmodel.AIDocument{}).
				Where("id = ? AND tenant_id = ?", document.ID, document.TenantID).
				Select("title", "content", "collection_id", "tags", "chunk_size", "chunk_overlap", "status", "error_msg", "chunk_count", "uploader_id", "updated_at").
				Updates(document).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Model(&localmodel.AIDocument{}).
				Where("id = ? AND tenant_id = ?", document.ID, document.TenantID).
				Select("title", "content", "chunk_size", "chunk_overlap", "status", "error_msg", "chunk_count", "uploader_id", "updated_at").
				Updates(map[string]any{
					"title":         document.Title,
					"content":       document.Content,
					"chunk_size":    document.ChunkSize,
					"chunk_overlap": document.ChunkOverlap,
					"status":        document.Status,
					"error_msg":     document.ErrorMsg,
					"chunk_count":   document.ChunkCount,
					"uploader_id":   document.UploaderID,
					"updated_at":    document.UpdatedAt,
				}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("document_id = ?", document.ID).Delete(&localmodel.AIDocumentChunk{}).Error; err != nil {
			return err
		}
		for i, chunkContent := range chunks {
			chunk := &localmodel.AIDocumentChunk{
				DocumentID: document.ID,
				ChunkIndex: i,
				Content:    chunkContent,
			}
			if err := insertChunkOnDB(tx, chunk, vectors[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// Search mode & match type constants shared by RAG DAO/Service/API layers.
const (
	SearchModeHybrid  = "hybrid"
	SearchModeVector  = "vector"
	SearchModeKeyword = "keyword"

	MatchTypeHybrid  = "hybrid"
	MatchTypeVector  = "vector"
	MatchTypeKeyword = "keyword"
)

// ChunkMatch is one similarity or hybrid-search hit joined with its document metadata.
type ChunkMatch struct {
	DocumentID   uint     `json:"document_id"`
	Title        string   `json:"title"`
	ChunkID      uint     `gorm:"column:chunk_id" json:"chunk_id,omitempty"`
	ChunkIndex   int      `json:"chunk_index"`
	Content      string   `json:"content"`
	Score        float64  `json:"score"`
	MatchType    string   `gorm:"-" json:"match_type,omitempty"`
	VectorScore  float64  `gorm:"-" json:"vector_score,omitempty"`
	KeywordScore float64  `gorm:"-" json:"keyword_score,omitempty"`
	Snippet      string   `gorm:"-" json:"snippet,omitempty"`
	MatchedTerms []string `gorm:"-" json:"matched_terms,omitempty"`
	Citation     string   `gorm:"-" json:"citation,omitempty"`
}

// hnswIndexedVectorDims matches the partial HNSW expression index
// idx_ai_document_chunks_hnsw_1536 ON ai_document_chunks USING hnsw
// ((embedding::vector(1536)) vector_cosine_ops) WHERE vector_dims(embedding) = 1536.
const hnswIndexedVectorDims = 1536

func buildVectorSearchQuery(vectorDims int, hasCollection bool) string {
	collectionClause := ""
	limitPlaceholder := "$3"
	if hasCollection {
		collectionClause = " AND d.collection_id = $3"
		limitPlaceholder = "$4"
	}
	if vectorDims == hnswIndexedVectorDims {
		return fmt.Sprintf(
			`SELECT c.document_id, d.title, c.chunk_index, c.content,
			        1 - ((c.embedding::vector(1536)) <=> $1::vector(1536)) AS score
			 FROM ai_document_chunks c
			 JOIN ai_documents d ON d.id = c.document_id
			 WHERE c.embedding IS NOT NULL AND vector_dims(c.embedding) = 1536 AND d.tenant_id = $2%s
			 ORDER BY (c.embedding::vector(1536)) <=> $1::vector(1536)
			 LIMIT %s`,
			collectionClause, limitPlaceholder,
		)
	}
	return fmt.Sprintf(
		`SELECT c.document_id, d.title, c.chunk_index, c.content,
		        1 - (c.embedding <=> $1::vector) AS score
		 FROM ai_document_chunks c
		 JOIN ai_documents d ON d.id = c.document_id
		 WHERE c.embedding IS NOT NULL AND d.tenant_id = $2%s
		 ORDER BY c.embedding <=> $1::vector
		 LIMIT %s`,
		collectionClause, limitPlaceholder,
	)
}

// SearchChunksContext runs a cosine similarity search over the tenant's
// embedded chunks and returns the topK closest matches. Score is 1 - cosine
// distance, so higher is more similar. For 1536-dim vectors it uses the exact
// partial HNSW expression predicate so PostgreSQL can pick idx_ai_document_chunks_hnsw_1536.
func (d *DocumentDAO) SearchChunksContext(ctx context.Context, embedding []float32, topK int) ([]ChunkMatch, error) {
	if topK <= 0 {
		topK = 5
	}
	var matches []ChunkMatch
	err := d.dbWithContext(ctx).Raw(
		buildVectorSearchQuery(len(embedding), false),
		EncodeVector(embedding), tenant.FromContextOrDefault(ctx), topK,
	).Scan(&matches).Error
	return matches, err
}

// SearchChunksFilteredContext narrows vector similarity search to one collection
// when collectionID is non-nil, otherwise delegating directly to SearchChunksContext.
func (d *DocumentDAO) SearchChunksFilteredContext(ctx context.Context, embedding []float32, topK int, collectionID *uint) ([]ChunkMatch, error) {
	if collectionID == nil {
		return d.SearchChunksContext(ctx, embedding, topK)
	}
	if topK <= 0 {
		topK = 5
	}
	var matches []ChunkMatch
	err := d.dbWithContext(ctx).Raw(
		buildVectorSearchQuery(len(embedding), true),
		EncodeVector(embedding), tenant.FromContextOrDefault(ctx), *collectionID, topK,
	).Scan(&matches).Error
	return matches, err
}

// EncodeVector serializes a float32 slice into the pgvector text literal
// format, e.g. "[1,2,3]".
func EncodeVector(vector []float32) string {
	var b strings.Builder
	b.Grow(len(vector)*10 + 2)
	b.WriteByte('[')
	for i, value := range vector {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(value), 'f', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}

// UpdateSyncMetadataContext updates incremental URL sync state for a document.
func (d *DocumentDAO) UpdateSyncMetadataContext(
	ctx context.Context,
	documentID uint,
	updates map[string]any,
) error {
	return d.dbWithContext(ctx).
		Model(&localmodel.AIDocument{}).
		Where("id = ? AND tenant_id = ?", documentID, tenant.FromContextOrDefault(ctx)).
		Updates(updates).Error
}

// ListAutoSyncURLDocumentsContext returns URL documents with periodic sync enabled.
func (d *DocumentDAO) ListAutoSyncURLDocumentsContext(ctx context.Context, limit int) ([]localmodel.AIDocument, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var docs []localmodel.AIDocument
	err := dbscope.Worker(d.dbWithContext(ctx)).
		Select(documentExtendedListColumns).
		Where("source_type = ? AND sync_interval_minutes > 0 AND source_uri <> ''", localmodel.AIDocSourceURL).
		Order("last_synced_at ASC NULLS FIRST, id ASC").
		Limit(limit).
		Find(&docs).Error
	return docs, err
}
