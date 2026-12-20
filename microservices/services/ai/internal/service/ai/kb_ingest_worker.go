package ai

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"github.com/google/uuid"
)

// ChunkEmbedStats summarizes chunk-level diff reuse vs fresh embedding counts.
type ChunkEmbedStats struct {
	TotalChunks    int    `json:"total_chunks"`
	ReusedChunks   int    `json:"reused_chunks"`
	EmbeddedChunks int    `json:"embedded_chunks"`
	EmbedModel     string `json:"embed_model,omitempty"`
	EmbedDim       int    `json:"embed_dim,omitempty"`
}

// MigrateEmbeddingsRequest configures a bulk embedding-model migration scan.
type MigrateEmbeddingsRequest struct {
	CollectionID        *uint `json:"collection_id,omitempty"`
	Limit               int   `json:"limit,omitempty"`
	ContextualRetrieval bool  `json:"contextual_retrieval,omitempty"`
	SyncNow             bool  `json:"sync_now,omitempty"` // optional synchronous execution for small batches/tests
}

// MigrateEmbeddingsResult reports queued or migrated documents for a model change.
type MigrateEmbeddingsResult struct {
	TargetEmbedModel string   `json:"target_embed_model"`
	TargetEmbedDim   int      `json:"target_embed_dim,omitempty"`
	MatchedDocuments int      `json:"matched_documents"`
	QueuedJobs       []uint64 `json:"queued_jobs"`
	MigratedSync     int      `json:"migrated_sync,omitempty"`
}

// KBIngestWorker polls and executes durable AIKBIngestJob entries under lease
// fencing with instant wakeup notification.
type KBIngestWorker struct {
	knowledge     *KnowledgeService
	ownerID       string
	pollInterval  time.Duration
	leaseDuration time.Duration
	urlPolicy     webhookx.Policy
	wakeupCh      <-chan struct{}
	onError       func(error)
}

// KBIngestWorkerConfig configures KBIngestWorker.
type KBIngestWorkerConfig struct {
	OwnerID       string
	PollInterval  time.Duration
	LeaseDuration time.Duration
	URLPolicy     webhookx.Policy
	OnError       func(error)
}

// NewKBIngestWorker builds a durable background KB ingestion worker.
func NewKBIngestWorker(knowledge *KnowledgeService, cfg KBIngestWorkerConfig) *KBIngestWorker {
	if cfg.OwnerID == "" {
		host, _ := os.Hostname()
		cfg.OwnerID = fmt.Sprintf("kb-%s-%d-%s", host, os.Getpid(), uuid.NewString()[:8])
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 2 * time.Second
	}
	if cfg.LeaseDuration <= 0 {
		cfg.LeaseDuration = 2 * time.Minute
	}
	if !cfg.URLPolicy.AllowHTTP {
		cfg.URLPolicy.AllowHTTP = true
	}
	var wakeupCh <-chan struct{}
	if knowledge != nil {
		wakeupCh = knowledge.ingestWakeupCh()
	}
	return &KBIngestWorker{
		knowledge:     knowledge,
		ownerID:       cfg.OwnerID,
		pollInterval:  cfg.PollInterval,
		leaseDuration: cfg.LeaseDuration,
		urlPolicy:     cfg.URLPolicy,
		wakeupCh:      wakeupCh,
		onError:       cfg.OnError,
	}
}

// Run loops until ctx is cancelled, draining queued KB ingestion jobs immediately
// upon wakeup or on poll intervals.
func (w *KBIngestWorker) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-w.wakeupCh:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		worked, err := w.ProcessOnce(ctx)
		if err != nil && ctx.Err() == nil && w.onError != nil {
			w.onError(err)
		}
		if ctx.Err() != nil {
			return
		}
		if worked {
			timer.Reset(0)
		} else {
			timer.Reset(w.pollInterval)
		}
	}
}

// ProcessOnce claims and executes at most one durable AIKBIngestJob.
func (w *KBIngestWorker) ProcessOnce(ctx context.Context) (bool, error) {
	if w == nil || w.knowledge == nil || w.knowledge.ingestJobs == nil {
		return false, nil
	}
	job, err := w.knowledge.ingestJobs.ClaimNext(ctx, w.ownerID, w.leaseDuration)
	if err != nil || job == nil {
		return false, err
	}
	if job.TenantID == 0 {
		_ = w.knowledge.ingestJobs.FailContext(ctx, *job, w.ownerID, "kb ingest job missing positive tenant_id")
		return true, fmt.Errorf("kb ingest job %d missing positive tenant_id", job.ID)
	}

	jobCtx := tenant.WithContext(ctx, job.TenantID)
	stats, execErr := w.executeJob(jobCtx, *job)
	if execErr != nil {
		_ = w.knowledge.ingestJobs.FailContext(ctx, *job, w.ownerID, execErr.Error())
		if job.Attempt >= job.MaxAttempts {
			_ = w.knowledge.documents.UpdateStatusAndChunkCountContext(jobCtx, job.DocumentID, localmodel.AIDocStatusFailed, execErr.Error(), 0)
		}
		return true, execErr
	}
	if err := w.knowledge.ingestJobs.CompleteContext(
		ctx, job.ID, w.ownerID,
		stats.TotalChunks, stats.ReusedChunks, stats.EmbeddedChunks, stats.EmbedModel,
	); err != nil {
		return true, err
	}
	return true, nil
}

func (w *KBIngestWorker) executeJob(ctx context.Context, job localmodel.AIKBIngestJob) (ChunkEmbedStats, error) {
	switch job.JobType {
	case localmodel.KBIngestJobTypeSyncURL:
		res, err := w.knowledge.SyncURLDocument(ctx, job.DocumentID, w.urlPolicy, job.ForceSync)
		if err != nil {
			return ChunkEmbedStats{}, err
		}
		return ChunkEmbedStats{
			TotalChunks:    res.ChunkCount,
			ReusedChunks:   res.ReusedChunks,
			EmbeddedChunks: res.EmbeddedChunks,
			EmbedModel:     res.EmbedModel,
		}, nil
	case localmodel.KBIngestJobTypeIngest, localmodel.KBIngestJobTypeReindex, localmodel.KBIngestJobTypeMigrate:
		return w.knowledge.indexDocumentNow(ctx, job.DocumentID, job.ChunkSize, job.ChunkOverlap, job.ContextualRetrieve)
	default:
		return ChunkEmbedStats{}, fmt.Errorf("unsupported kb ingest job type %q", job.JobType)
	}
}

// MigrateEmbeddings scans documents in the current tenant whose chunk embeddings
// were generated with an outdated embed_model/dim and schedules durable
// migrate_embeddings jobs (or migrates inline when SyncNow=true).
func (s *KnowledgeService) MigrateEmbeddings(ctx context.Context, req MigrateEmbeddingsRequest) (*MigrateEmbeddingsResult, error) {
	if s == nil || s.documents == nil {
		return nil, fmt.Errorf("knowledge base repository is not configured")
	}
	targetModel := s.activeEmbedModelName(ctx)
	targetDim := 0
	// Probe active embedding dimension with a minimal 1-token call when embedder is configured.
	if vecs, err := s.embedTexts(ctx, []string{"dimension probe"}); err == nil && len(vecs) > 0 {
		targetDim = len(vecs[0])
	}
	limit := req.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	docIDs, err := s.documents.ListStaleEmbeddingDocumentIDsContext(ctx, targetModel, targetDim, req.CollectionID, limit)
	if err != nil {
		return nil, err
	}
	res := &MigrateEmbeddingsResult{
		TargetEmbedModel: targetModel,
		TargetEmbedDim:   targetDim,
		MatchedDocuments: len(docIDs),
		QueuedJobs:       []uint64{},
	}
	for _, docID := range docIDs {
		if req.SyncNow || s.ingestJobs == nil {
			if _, idxErr := s.indexDocumentNow(ctx, docID, 0, 0, req.ContextualRetrieval); idxErr != nil {
				return res, idxErr
			}
			res.MigratedSync++
			continue
		}
		job := &localmodel.AIKBIngestJob{
			TenantID:           tenant.FromContextOrDefault(ctx),
			DocumentID:         docID,
			CollectionID:       req.CollectionID,
			JobType:            localmodel.KBIngestJobTypeMigrate,
			Status:             localmodel.KBIngestJobQueued,
			MaxAttempts:        3,
			ContextualRetrieve: req.ContextualRetrieval,
			TargetEmbedModel:   targetModel,
		}
		if err := s.ingestJobs.EnqueueContext(ctx, job); err != nil {
			return res, err
		}
		res.QueuedJobs = append(res.QueuedJobs, job.ID)
	}
	if len(res.QueuedJobs) > 0 {
		s.notifyIngestWorker()
	}
	return res, nil
}

// ListIngestJobs lists durable KB ingestion jobs for the current tenant.
func (s *KnowledgeService) ListIngestJobs(ctx context.Context, status string, documentID uint, page, pageSize int) ([]localmodel.AIKBIngestJob, int64, error) {
	if s == nil || s.ingestJobs == nil {
		return []localmodel.AIKBIngestJob{}, 0, nil
	}
	return s.ingestJobs.ListContext(ctx, status, documentID, page, pageSize)
}

// GetIngestJob loads a single durable KB ingestion job in the current tenant.
func (s *KnowledgeService) GetIngestJob(ctx context.Context, id uint64) (*localmodel.AIKBIngestJob, error) {
	if s == nil || s.ingestJobs == nil {
		return nil, fmt.Errorf("ingest job store not configured")
	}
	return s.ingestJobs.GetContext(ctx, id)
}

func (s *KnowledgeService) activeEmbedModelName(ctx context.Context) string {
	embedder, modelRow := s.resolveEmbedProviderWithModel(ctx)
	if modelRow != nil && strings.TrimSpace(modelRow.Name) != "" {
		return strings.TrimSpace(modelRow.Name)
	}
	if embedder != nil {
		return strings.TrimSpace(embedder.Name())
	}
	return ""
}
