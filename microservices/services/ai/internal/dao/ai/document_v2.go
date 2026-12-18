package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// RichChunkInsert holds a Wave 3 structured chunk and its precomputed vector.
type RichChunkInsert struct {
	ChunkIndex    int
	Content       string
	ContentHash   string
	HeadingPath   string
	ContextPrefix string
	EmbedModel    string
	EmbedDim      int
	SearchTokens  string
	Embedding     []float32
}

// CachedChunkVector represents an already-embedded chunk loaded for chunk-level
// diff reuse during document update, reindex, or URL incremental sync.
type CachedChunkVector struct {
	ContentHash string
	EmbedModel  string
	EmbedDim    int
	Embedding   []float32
}

// DecodeVector parses a pgvector text literal like "[0.5,-1,2]" back into float32s.
func DecodeVector(raw string) []float32 {
	s := strings.TrimSpace(raw)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return nil
	}
	parts := strings.Split(inner, ",")
	out := make([]float32, 0, len(parts))
	for _, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 32)
		if err != nil {
			return nil
		}
		out = append(out, float32(f))
	}
	return out
}

// ListChunkCacheContext loads existing chunk hashes, model metadata, and
// vectors (on PostgreSQL) for documentID so unchanged chunks can skip
// redundant embedding API calls during incremental updates.
func (d *DocumentDAO) ListChunkCacheContext(ctx context.Context, documentID uint) (map[string]CachedChunkVector, error) {
	out := make(map[string]CachedChunkVector)
	if d == nil || d.db == nil || documentID == 0 {
		return out, nil
	}
	db := d.dbWithContext(ctx)
	if db.Name() == "postgres" {
		type pgRow struct {
			ContentHash   string `gorm:"column:content_hash"`
			EmbedModel    string `gorm:"column:embed_model"`
			EmbedDim      int    `gorm:"column:embed_dim"`
			EmbeddingText string `gorm:"column:embedding_text"`
		}
		var rows []pgRow
		err := db.Raw(
			`SELECT content_hash, embed_model, embed_dim, COALESCE(embedding::text, '') AS embedding_text
			 FROM ai_document_chunks
			 WHERE document_id = $1 AND content_hash <> ''
			 LIMIT 2000`,
			documentID,
		).Scan(&rows).Error
		if err != nil {
			// Backward-compatible fallback if older DB hasn't added content_hash column yet.
			return out, nil
		}
		for _, r := range rows {
			if r.ContentHash == "" {
				continue
			}
			vec := DecodeVector(r.EmbeddingText)
			if len(vec) == 0 {
				continue
			}
			out[r.ContentHash] = CachedChunkVector{
				ContentHash: r.ContentHash,
				EmbedModel:  r.EmbedModel,
				EmbedDim:    r.EmbedDim,
				Embedding:   vec,
			}
		}
		return out, nil
	}

	var chunks []localmodel.AIDocumentChunk
	if err := db.Select("content_hash", "embed_model", "embed_dim").
		Where("document_id = ? AND content_hash <> ''", documentID).
		Limit(2000).Find(&chunks).Error; err != nil {
		return out, nil
	}
	for _, c := range chunks {
		if c.ContentHash == "" {
			continue
		}
		out[c.ContentHash] = CachedChunkVector{
			ContentHash: c.ContentHash,
			EmbedModel:  c.EmbedModel,
			EmbedDim:    c.EmbedDim,
		}
	}
	return out, nil
}

func insertRichChunkOnDB(tx *gorm.DB, documentID uint, c RichChunkInsert) error {
	if tx.Name() != "postgres" {
		return tx.Create(&localmodel.AIDocumentChunk{
			DocumentID:    documentID,
			ChunkIndex:    c.ChunkIndex,
			Content:       c.Content,
			ContentHash:   c.ContentHash,
			HeadingPath:   c.HeadingPath,
			ContextPrefix: c.ContextPrefix,
			EmbedModel:    c.EmbedModel,
			EmbedDim:      c.EmbedDim,
			SearchTokens:  c.SearchTokens,
		}).Error
	}
	if len(c.Embedding) == 0 {
		return tx.Exec(
			`INSERT INTO ai_document_chunks (document_id, chunk_index, content, content_hash, heading_path, context_prefix, embed_model, embed_dim, search_tokens, embedding)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULL)`,
			documentID, c.ChunkIndex, c.Content, c.ContentHash, c.HeadingPath, c.ContextPrefix, c.EmbedModel, c.EmbedDim, c.SearchTokens,
		).Error
	}
	return tx.Exec(
		`INSERT INTO ai_document_chunks (document_id, chunk_index, content, content_hash, heading_path, context_prefix, embed_model, embed_dim, search_tokens, embedding)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::vector)`,
		documentID, c.ChunkIndex, c.Content, c.ContentHash, c.HeadingPath, c.ContextPrefix, c.EmbedModel, c.EmbedDim, c.SearchTokens, EncodeVector(c.Embedding),
	).Error
}

// ReplaceDocumentChunksV2Context atomically replaces a document's chunks with
// Wave 3 structured chunks (heading path, contextual prefix, embed model/dim,
// content hash, segmented search tokens, and vector embeddings) and updates the
// document status/metadata inside a single database transaction.
func (d *DocumentDAO) ReplaceDocumentChunksV2Context(
	ctx context.Context,
	document *localmodel.AIDocument,
	updateExtended bool,
	chunks []RichChunkInsert,
	extraDocUpdates map[string]any,
) error {
	return d.dbWithContext(ctx).Transaction(func(tx *gorm.DB) error {
		document.Status = localmodel.AIDocStatusReady
		document.ErrorMsg = ""
		document.ChunkCount = len(chunks)
		if updateExtended {
			if err := tx.Model(&localmodel.AIDocument{}).
				Where("id = ? AND tenant_id = ?", document.ID, document.TenantID).
				Select("title", "content", "collection_id", "tags", "chunk_size", "chunk_overlap", "content_hash", "status", "error_msg", "chunk_count", "uploader_id", "updated_at").
				Updates(document).Error; err != nil {
				return err
			}
		} else {
			updates := map[string]any{
				"title":         document.Title,
				"content":       document.Content,
				"chunk_size":    document.ChunkSize,
				"chunk_overlap": document.ChunkOverlap,
				"content_hash":  document.ContentHash,
				"status":        document.Status,
				"error_msg":     document.ErrorMsg,
				"chunk_count":   document.ChunkCount,
				"uploader_id":   document.UploaderID,
				"updated_at":    document.UpdatedAt,
			}
			for k, v := range extraDocUpdates {
				updates[k] = v
			}
			if err := tx.Model(&localmodel.AIDocument{}).
				Where("id = ? AND tenant_id = ?", document.ID, document.TenantID).
				Updates(updates).Error; err != nil {
				return err
			}
		}
		if updateExtended && len(extraDocUpdates) > 0 {
			if err := tx.Model(&localmodel.AIDocument{}).
				Where("id = ? AND tenant_id = ?", document.ID, document.TenantID).
				Updates(extraDocUpdates).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("document_id = ?", document.ID).Delete(&localmodel.AIDocumentChunk{}).Error; err != nil {
			return err
		}
		for _, c := range chunks {
			if err := insertRichChunkOnDB(tx, document.ID, c); err != nil {
				return err
			}
		}
		return nil
	})
}

// EnsureKBV2SchemaIndexes installs Wave 3 dimension-partitioned HNSW partial
// indexes (768, 1024, 1536 dims) and segmented search_tokens GIN full-text index
// on PostgreSQL when StartupDDL is enabled. Errors on missing extensions are
// tolerated cleanly so non-pgvector environments still boot.
func EnsureKBV2SchemaIndexes(db *gorm.DB) error {
	if db == nil || db.Name() != "postgres" {
		return nil
	}
	ddls := []string{
		`CREATE INDEX IF NOT EXISTS idx_ai_document_chunks_hnsw_768 ON ai_document_chunks USING hnsw ((embedding::vector(768)) vector_cosine_ops) WHERE vector_dims(embedding) = 768`,
		`CREATE INDEX IF NOT EXISTS idx_ai_document_chunks_hnsw_1024 ON ai_document_chunks USING hnsw ((embedding::vector(1024)) vector_cosine_ops) WHERE vector_dims(embedding) = 1024`,
		`CREATE INDEX IF NOT EXISTS idx_ai_document_chunks_hnsw_1536 ON ai_document_chunks USING hnsw ((embedding::vector(1536)) vector_cosine_ops) WHERE vector_dims(embedding) = 1536`,
		`CREATE INDEX IF NOT EXISTS idx_ai_document_chunks_search_tokens_tsv ON ai_document_chunks USING GIN (to_tsvector('simple', coalesce(search_tokens, '')))`,
		`CREATE INDEX IF NOT EXISTS idx_ai_document_chunks_embed_model ON ai_document_chunks (embed_model, embed_dim)`,
	}
	for _, stmt := range ddls {
		_ = db.Exec(stmt).Error
	}
	return nil
}

func aiTableRef(db *gorm.DB, table string) string {
	if db != nil && db.Name() == "postgres" {
		return "ai_svc." + table
	}
	return table
}

// ListStaleEmbeddingDocumentIDsContext finds ready documents in the current
// tenant whose chunks were embedded with a different embed_model or embed_dim
// (or empty embed_model), used for zero-downtime embedding model migrations.
func (d *DocumentDAO) ListStaleEmbeddingDocumentIDsContext(
	ctx context.Context,
	targetModel string,
	targetDim int,
	collectionID *uint,
	limit int,
) ([]uint, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	tenantID := tenant.FromContextOrDefault(ctx)
	db := d.dbWithContext(ctx)

	docsTable := aiTableRef(db, (localmodel.AIDocument{}).TableName())
	chunksTable := aiTableRef(db, (localmodel.AIDocumentChunk{}).TableName())

	var docIDs []uint
	q := db.Table(docsTable+" AS d").
		Select("DISTINCT d.id").
		Joins("LEFT JOIN "+chunksTable+" AS c ON c.document_id = d.id").
		Where("d.tenant_id = ?", tenantID)
	if collectionID != nil {
		q = q.Where("d.collection_id = ?", *collectionID)
	}
	if targetModel != "" && targetDim > 0 {
		q = q.Where("(c.id IS NULL OR c.embed_model <> ? OR c.embed_dim <> ?)", targetModel, targetDim)
	} else if targetModel != "" {
		q = q.Where("(c.id IS NULL OR c.embed_model <> ?)", targetModel)
	} else if targetDim > 0 {
		q = q.Where("(c.id IS NULL OR c.embed_dim <> ?)", targetDim)
	} else {
		q = q.Where("(c.id IS NULL OR c.embed_model = '' OR c.embed_dim = 0)")
	}
	if err := q.Order("d.id ASC").Limit(limit).Pluck("d.id", &docIDs).Error; err != nil {
		return nil, err
	}
	return docIDs, nil
}

// ---- Wave 3 Multi-Dim / Tag-Filtered / Iterative-Scan Search ----

// VectorSearchOptions parameterizes Wave 3 vector search with dimension
// partitioning, HNSW iterative scan, and document tag filtering.
type VectorSearchOptions struct {
	Embedding           []float32
	TopK                int
	CollectionID        *uint
	Tags                []string
	EnableIterativeScan bool
}

var hnswSupportedDims = map[int]bool{
	768:  true,
	1024: true,
	1536: true,
}

func buildVectorSearchQueryV2(vectorDims int, hasCollection bool, includeTags bool) string {
	collectionClause := ""
	limitPlaceholder := "$3"
	if hasCollection {
		collectionClause = " AND d.collection_id = $3"
		limitPlaceholder = "$4"
	}
	tagsSelect := ""
	if includeTags {
		tagsSelect = ", d.tags AS doc_tags"
	}
	if hnswSupportedDims[vectorDims] {
		return fmt.Sprintf(
			`SELECT c.document_id, d.title, c.chunk_index, c.content,
			        1 - ((c.embedding::vector(%d)) <=> $1::vector(%d)) AS score%s
			 FROM ai_document_chunks c
			 JOIN ai_documents d ON d.id = c.document_id
			 WHERE c.embedding IS NOT NULL AND vector_dims(c.embedding) = %d AND d.tenant_id = $2%s
			 ORDER BY (c.embedding::vector(%d)) <=> $1::vector(%d)
			 LIMIT %s`,
			vectorDims, vectorDims, tagsSelect, vectorDims, collectionClause, vectorDims, vectorDims, limitPlaceholder,
		)
	}
	dimClause := ""
	if vectorDims > 0 {
		dimClause = fmt.Sprintf(" AND vector_dims(c.embedding) = %d", vectorDims)
	}
	return fmt.Sprintf(
		`SELECT c.document_id, d.title, c.chunk_index, c.content,
		        1 - (c.embedding <=> $1::vector) AS score%s
		 FROM ai_document_chunks c
		 JOIN ai_documents d ON d.id = c.document_id
		 WHERE c.embedding IS NOT NULL%s AND d.tenant_id = $2%s
		 ORDER BY c.embedding <=> $1::vector
		 LIMIT %s`,
		tagsSelect, dimClause, collectionClause, limitPlaceholder,
	)
}

type chunkMatchWithTags struct {
	ChunkMatch
	DocTags string `gorm:"column:doc_tags"`
}

func normalizeFilterTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		lt := strings.ToLower(strings.TrimSpace(t))
		if lt == "" {
			continue
		}
		if _, ok := seen[lt]; ok {
			continue
		}
		seen[lt] = struct{}{}
		out = append(out, lt)
	}
	return out
}

func documentMatchesAllTags(rawTagsJSON string, required []string) bool {
	if len(required) == 0 {
		return true
	}
	rawTagsJSON = strings.TrimSpace(rawTagsJSON)
	if rawTagsJSON == "" || rawTagsJSON == "[]" || rawTagsJSON == "null" {
		return false
	}
	var parsed []string
	if err := json.Unmarshal([]byte(rawTagsJSON), &parsed); err != nil {
		return false
	}
	have := make(map[string]struct{}, len(parsed))
	for _, t := range parsed {
		have[strings.ToLower(strings.TrimSpace(t))] = struct{}{}
	}
	for _, req := range required {
		if _, ok := have[req]; !ok {
			return false
		}
	}
	return true
}

// SearchChunksV2Context runs dimension-safe vector similarity search with
// optional HNSW iterative_scan and document Tags filtering. When Tags is empty
// and iterative scan is off, it delegates to SearchChunksFilteredContext so
// legacy queries remain untouched.
func (d *DocumentDAO) SearchChunksV2Context(ctx context.Context, opts VectorSearchOptions) ([]ChunkMatch, error) {
	reqTags := normalizeFilterTags(opts.Tags)
	if len(reqTags) == 0 && !opts.EnableIterativeScan && (len(opts.Embedding) == hnswIndexedVectorDims || len(opts.Embedding) == 0 || !hnswSupportedDims[len(opts.Embedding)]) {
		return d.SearchChunksFilteredContext(ctx, opts.Embedding, opts.TopK, opts.CollectionID)
	}
	topK := ClampTopK(opts.TopK)
	fetchLimit := topK
	if len(reqTags) > 0 {
		fetchLimit = topK * 4
		if fetchLimit < 24 {
			fetchLimit = 24
		}
		if fetchLimit > 100 {
			fetchLimit = 100
		}
	}

	query := buildVectorSearchQueryV2(len(opts.Embedding), opts.CollectionID != nil, len(reqTags) > 0)
	args := make([]any, 0, 4)
	args = append(args, EncodeVector(opts.Embedding), tenant.FromContextOrDefault(ctx))
	if opts.CollectionID != nil {
		args = append(args, *opts.CollectionID)
	}
	args = append(args, fetchLimit)

	var rows []chunkMatchWithTags
	runQuery := func(db *gorm.DB) error {
		return db.Raw(query, args...).Scan(&rows).Error
	}

	db := d.dbWithContext(ctx)
	if opts.EnableIterativeScan && db.Name() == "postgres" {
		if err := db.Transaction(func(tx *gorm.DB) error {
			// Best-effort pgvector >= 0.8 iterative HNSW scan under filtered queries.
			_ = tx.Exec(`SET LOCAL hnsw.iterative_scan = relaxed_order`).Error
			return runQuery(tx)
		}); err != nil {
			return nil, err
		}
	} else {
		if err := runQuery(db); err != nil {
			return nil, err
		}
	}

	out := make([]ChunkMatch, 0, len(rows))
	for _, r := range rows {
		if len(reqTags) > 0 && !documentMatchesAllTags(r.DocTags, reqTags) {
			continue
		}
		out = append(out, r.ChunkMatch)
		if len(out) >= topK {
			break
		}
	}
	return out, nil
}

// KeywordSearchChunksV2Context runs Chinese-segmented + lexical keyword search
// with optional CollectionID and document Tags filtering.
func (d *DocumentDAO) KeywordSearchChunksV2Context(
	ctx context.Context,
	query string,
	topK int,
	collectionID *uint,
	tags []string,
) ([]ChunkMatch, error) {
	reqTags := normalizeFilterTags(tags)
	if len(reqTags) == 0 {
		matches, err := d.KeywordSearchChunksFilteredContext(ctx, query, topK, collectionID)
		if err != nil || len(matches) > 0 {
			return matches, err
		}
		// When primary c.tsv + ILIKE returned 0 hits on Postgres, also try the
		// segmented search_tokens GIN index for compound Chinese phrases.
		if d.db != nil && d.db.Name() == "postgres" {
			terms := ExtractSearchTerms(query)
			if len(terms) > 0 {
				if segRows, segErr := d.keywordCandidatesPostgresSegmented(ctx, tenant.FromContextOrDefault(ctx), collectionID, strings.Join(terms, " "), ClampTopK(topK)*4); segErr == nil && len(segRows) > 0 {
					return rankKeywordMatches(segRows, query, terms, ClampTopK(topK)), nil
				}
			}
		}
		return matches, nil
	}
	topK = ClampTopK(topK)
	terms := ExtractSearchTerms(query)
	if len(terms) == 0 {
		return nil, nil
	}
	candLimit := topK * 6
	if candLimit < 30 {
		candLimit = 30
	}
	if candLimit > 120 {
		candLimit = 120
	}
	tenantID := tenant.FromContextOrDefault(ctx)
	db := d.dbWithContext(ctx)

	conds := make([]string, 0, len(terms)*2)
	args := make([]any, 0, 3+len(terms)*2)
	args = append(args, tenantID)
	collectionClause := ""
	if collectionID != nil {
		collectionClause = " AND d.collection_id = ?"
		args = append(args, *collectionID)
	}
	likeOp := "LIKE"
	contentExpr := "LOWER(c.content)"
	titleExpr := "LOWER(d.title)"
	if db.Name() == "postgres" {
		likeOp = "ILIKE"
		contentExpr = "c.content"
		titleExpr = "d.title"
	}
	for _, term := range terms {
		pat := "%" + escapeLikePattern(term) + "%"
		conds = append(conds, fmt.Sprintf(`%s %s ? ESCAPE '\'`, contentExpr, likeOp))
		args = append(args, pat)
		conds = append(conds, fmt.Sprintf(`%s %s ? ESCAPE '\'`, titleExpr, likeOp))
		args = append(args, pat)
	}
	args = append(args, candLimit)

	sqlStr := fmt.Sprintf(
		`SELECT c.id AS chunk_id, c.document_id, d.title, c.chunk_index, c.content, 0 AS score, d.tags AS doc_tags
		 FROM ai_document_chunks c
		 JOIN ai_documents d ON d.id = c.document_id
		 WHERE d.tenant_id = ?%s AND (%s)
		 ORDER BY c.document_id ASC, c.chunk_index ASC
		 LIMIT ?`,
		collectionClause, strings.Join(conds, " OR "),
	)
	var rows []chunkMatchWithTags
	if err := db.Raw(sqlStr, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	filtered := make([]ChunkMatch, 0, len(rows))
	for _, r := range rows {
		if !documentMatchesAllTags(r.DocTags, reqTags) {
			continue
		}
		filtered = append(filtered, r.ChunkMatch)
	}
	return rankKeywordMatches(filtered, query, terms, topK), nil
}

func (d *DocumentDAO) keywordCandidatesPostgresSegmented(ctx context.Context, tenantID uint, collectionID *uint, tsQueryInput string, limit int) ([]ChunkMatch, error) {
	collectionClause := ""
	limitPlaceholder := "$3"
	args := make([]any, 0, 4)
	args = append(args, tsQueryInput, tenantID)
	if collectionID != nil {
		collectionClause = " AND d.collection_id = $3"
		limitPlaceholder = "$4"
		args = append(args, *collectionID)
	}
	args = append(args, limit)
	sqlStr := fmt.Sprintf(
		`SELECT c.id AS chunk_id, c.document_id, d.title, c.chunk_index, c.content,
		        COALESCE(ts_rank_cd(to_tsvector('simple', coalesce(c.search_tokens, '')), plainto_tsquery('simple', $1)), 0) AS score
		 FROM ai_document_chunks c
		 JOIN ai_documents d ON d.id = c.document_id
		 WHERE d.tenant_id = $2%s AND (to_tsvector('simple', coalesce(c.search_tokens, '')) @@ plainto_tsquery('simple', $1))
		 ORDER BY score DESC, c.id ASC
		 LIMIT %s`,
		collectionClause, limitPlaceholder,
	)
	tx := d.dbWithContext(ctx).Raw(sqlStr)
	tx.Statement.Vars = args
	var rows []ChunkMatch
	if err := tx.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ---- Durable KB Ingest Job DAO (lease-fenced queue) ----

// KBIngestJobDAO persists and leases asynchronous KB ingestion / migration jobs.
type KBIngestJobDAO struct {
	db *gorm.DB
}

// NewKBIngestJobDAO constructs a durable KB ingestion job DAO.
func NewKBIngestJobDAO(db *gorm.DB) *KBIngestJobDAO {
	return &KBIngestJobDAO{db: db}
}

func (j *KBIngestJobDAO) EnqueueContext(ctx context.Context, job *localmodel.AIKBIngestJob) error {
	if job.TenantID == 0 {
		job.TenantID = tenant.FromContextOrDefault(ctx)
	}
	if job.Status == "" {
		job.Status = localmodel.KBIngestJobQueued
	}
	if job.MaxAttempts <= 0 {
		job.MaxAttempts = 3
	}
	now := time.Now().UTC()
	job.CreatedAt = now
	job.UpdatedAt = now
	return j.db.WithContext(ctx).Create(job).Error
}

func (j *KBIngestJobDAO) GetContext(ctx context.Context, id uint64) (*localmodel.AIKBIngestJob, error) {
	var job localmodel.AIKBIngestJob
	err := j.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		First(&job).Error
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func (j *KBIngestJobDAO) ListContext(ctx context.Context, status string, documentID uint, page, pageSize int) ([]localmodel.AIKBIngestJob, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	} else if pageSize > 100 {
		pageSize = 100
	}
	q := j.db.WithContext(ctx).Model(&localmodel.AIKBIngestJob{}).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx))
	if status = strings.TrimSpace(status); status != "" {
		q = q.Where("status = ?", status)
	}
	if documentID > 0 {
		q = q.Where("document_id = ?", documentID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []localmodel.AIKBIngestJob
	err := q.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error
	return items, total, err
}

// ClaimNext atomically claims one queued or lease-expired KB ingest job across replicas.
func (j *KBIngestJobDAO) ClaimNext(ctx context.Context, owner string, leaseDuration time.Duration) (*localmodel.AIKBIngestJob, error) {
	if j == nil || j.db == nil || owner == "" || leaseDuration <= 0 {
		return nil, nil
	}
	now := time.Now().UTC()
	expires := now.Add(leaseDuration)
	claimDB := dbscope.Worker(j.db.WithContext(ctx))

	if claimDB.Name() == "sqlite" {
		var ids []uint64
		if err := claimDB.Model(&localmodel.AIKBIngestJob{}).
			Where("status = ? OR (status = ? AND (lease_expires_at IS NULL OR lease_expires_at < ?))",
				localmodel.KBIngestJobQueued, localmodel.KBIngestJobRunning, now).
			Order("id ASC").Limit(1).Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return nil, nil
		}
		var claimed localmodel.AIKBIngestJob
		err := claimDB.Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&localmodel.AIKBIngestJob{}).
				Where("id = ? AND (status = ? OR (status = ? AND (lease_expires_at IS NULL OR lease_expires_at < ?)))",
					ids[0], localmodel.KBIngestJobQueued, localmodel.KBIngestJobRunning, now).
				Updates(map[string]any{
					"status":           localmodel.KBIngestJobRunning,
					"attempt":          gorm.Expr("attempt + 1"),
					"lease_owner":      owner,
					"lease_expires_at": expires,
					"started_at":       gorm.Expr("COALESCE(started_at, ?)", now),
					"updated_at":       now,
				})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return gorm.ErrRecordNotFound
			}
			return tx.Where("id = ? AND lease_owner = ?", ids[0], owner).First(&claimed).Error
		})
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &claimed, nil
	}

	var claimed localmodel.AIKBIngestJob
	found := false
	err := claimDB.Transaction(func(tx *gorm.DB) error {
		var candidates []localmodel.AIKBIngestJob
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("status = ? OR (status = ? AND (lease_expires_at IS NULL OR lease_expires_at < ?))",
				localmodel.KBIngestJobQueued, localmodel.KBIngestJobRunning, now).
			Order("id ASC").Limit(1).Find(&candidates).Error; err != nil {
			return err
		}
		if len(candidates) == 0 {
			return nil
		}
		claimed = candidates[0]
		found = true
		res := tx.Model(&localmodel.AIKBIngestJob{}).
			Where("id = ? AND (status = ? OR (status = ? AND (lease_expires_at IS NULL OR lease_expires_at < ?)))",
				claimed.ID, localmodel.KBIngestJobQueued, localmodel.KBIngestJobRunning, now).
			Updates(map[string]any{
				"status":           localmodel.KBIngestJobRunning,
				"attempt":          gorm.Expr("attempt + 1"),
				"lease_owner":      owner,
				"lease_expires_at": expires,
				"started_at":       gorm.Expr("COALESCE(started_at, ?)", now),
				"updated_at":       now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			found = false
			return nil
		}
		claimed.Status = localmodel.KBIngestJobRunning
		claimed.Attempt++
		claimed.LeaseOwner = owner
		claimed.LeaseExpiresAt = &expires
		if claimed.StartedAt == nil {
			claimed.StartedAt = &now
		}
		return nil
	})
	if err != nil || !found {
		return nil, err
	}
	return &claimed, nil
}

func (j *KBIngestJobDAO) CompleteContext(
	ctx context.Context,
	jobID uint64,
	owner string,
	total, reused, embedded int,
	embedModel string,
) error {
	now := time.Now().UTC()
	return dbscope.Worker(j.db.WithContext(ctx)).
		Model(&localmodel.AIKBIngestJob{}).
		Where("id = ? AND lease_owner = ?", jobID, owner).
		Updates(map[string]any{
			"status":             localmodel.KBIngestJobSucceeded,
			"total_chunks":       total,
			"reused_chunks":      reused,
			"embedded_chunks":    embedded,
			"target_embed_model": embedModel,
			"error_msg":          "",
			"lease_owner":        "",
			"lease_expires_at":   nil,
			"finished_at":        now,
			"updated_at":         now,
		}).Error
}

func (j *KBIngestJobDAO) FailContext(ctx context.Context, job localmodel.AIKBIngestJob, owner, errMsg string) error {
	now := time.Now().UTC()
	nextStatus := localmodel.KBIngestJobFailed
	finishedAt := &now
	if job.Attempt < job.MaxAttempts {
		nextStatus = localmodel.KBIngestJobQueued
		finishedAt = nil
	}
	return dbscope.Worker(j.db.WithContext(ctx)).
		Model(&localmodel.AIKBIngestJob{}).
		Where("id = ? AND lease_owner = ?", job.ID, owner).
		Updates(map[string]any{
			"status":           nextStatus,
			"error_msg":        errMsg,
			"lease_owner":      "",
			"lease_expires_at": nil,
			"finished_at":      finishedAt,
			"updated_at":       now,
		}).Error
}
