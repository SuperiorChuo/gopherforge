package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/cc/internal/fsclient"
	ccstorage "github.com/go-admin-kit/services/cc/internal/storage"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

const (
	defaultArchiveConcurrency   = 4
	defaultArchiveQueueSize     = 256
	defaultArchiveRetentionDays = 90
	defaultArchiveTimeout       = 2 * time.Minute
)

// RecordingArchiveJob identifies a single call recording to upload to S3/MinIO.
type RecordingArchiveJob struct {
	TenantID      uint64
	CallID        string
	RecordingFile string
	RecordedAt    time.Time
}

// RecordingArchiverOptions tunes the bounded recording compliance archiver pool.
type RecordingArchiverOptions struct {
	Concurrency     int
	QueueSize       int
	RetentionDays   int
	DownloadTimeout time.Duration
	MaxBytes        int64
}

func (o RecordingArchiverOptions) normalized() RecordingArchiverOptions {
	if o.Concurrency <= 0 {
		o.Concurrency = defaultArchiveConcurrency
	}
	if o.QueueSize <= 0 {
		o.QueueSize = defaultArchiveQueueSize
	}
	if o.RetentionDays <= 0 {
		o.RetentionDays = defaultArchiveRetentionDays
	}
	if o.DownloadTimeout <= 0 {
		o.DownloadTimeout = defaultArchiveTimeout
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = maxRecordingBytes
	}
	return o
}

// RecordingArchiver streams completed call recordings from control-api into
// tenant-scoped object storage with SHA-256 integrity checksums and retention
// expiry timestamps, using a fixed worker pool and bounded queue.
type RecordingArchiver struct {
	store     *store.Store
	fs        *fsclient.Client
	objStore  ccstorage.RecordingStore
	opts      RecordingArchiverOptions
	queue     chan RecordingArchiveJob
	startOnce sync.Once
	wg        sync.WaitGroup

	mu       sync.Mutex
	inFlight map[string]struct{}
	stopped  bool
}

// NewRecordingArchiver creates a bounded archiver pool. Call Start(ctx) to launch workers.
func NewRecordingArchiver(st *store.Store, fs *fsclient.Client, objStore ccstorage.RecordingStore, opts RecordingArchiverOptions) *RecordingArchiver {
	norm := opts.normalized()
	return &RecordingArchiver{
		store:    st,
		fs:       fs,
		objStore: objStore,
		opts:     norm,
		queue:    make(chan RecordingArchiveJob, norm.QueueSize),
		inFlight: make(map[string]struct{}),
	}
}

// Start launches the fixed worker goroutine pool until ctx is canceled.
func (a *RecordingArchiver) Start(ctx context.Context) {
	if a == nil {
		return
	}
	a.startOnce.Do(func() {
		for i := 0; i < a.opts.Concurrency; i++ {
			a.wg.Add(1)
			go a.worker(ctx)
		}
		go func() {
			<-ctx.Done()
			a.mu.Lock()
			a.stopped = true
			a.mu.Unlock()
		}()
	})
}

// Wait blocks until all worker goroutines exit (call after canceling Start ctx).
func (a *RecordingArchiver) Wait() {
	if a == nil {
		return
	}
	a.wg.Wait()
}

// Enqueue submits a recording archive job without blocking the webhook hot path.
// Returns false if the archiver is disabled, stopped, deduplicated, or the bounded queue is full.
func (a *RecordingArchiver) Enqueue(job RecordingArchiveJob) bool {
	if a == nil || a.objStore == nil || a.store == nil || a.fs == nil || !a.fs.Enabled() {
		return false
	}
	job.CallID = strings.TrimSpace(job.CallID)
	job.RecordingFile = filepath.Base(strings.TrimSpace(job.RecordingFile))
	if job.CallID == "" || !fsRecordFile.MatchString(job.RecordingFile) {
		return false
	}
	job.TenantID = store.EnsureTenant(job.TenantID)
	if job.RecordedAt.IsZero() {
		job.RecordedAt = time.Now().UTC()
	}

	a.mu.Lock()
	if a.stopped {
		a.mu.Unlock()
		return false
	}
	if _, dup := a.inFlight[job.CallID]; dup {
		a.mu.Unlock()
		return false
	}
	a.inFlight[job.CallID] = struct{}{}
	a.mu.Unlock()

	select {
	case a.queue <- job:
		return true
	default:
		a.clearInFlight(job.CallID)
		log.Printf("cc recording archive: queue full (cap=%d), dropping call=%s", a.opts.QueueSize, job.CallID)
		return false
	}
}

func (a *RecordingArchiver) clearInFlight(callID string) {
	a.mu.Lock()
	delete(a.inFlight, callID)
	a.mu.Unlock()
}

func (a *RecordingArchiver) worker(ctx context.Context) {
	defer a.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-a.queue:
			func() {
				defer a.clearInFlight(job.CallID)
				if err := a.ArchiveNow(ctx, job); err != nil && ctx.Err() == nil {
					log.Printf("cc recording archive: call=%s tenant=%d file=%s failed: %v",
						job.CallID, job.TenantID, job.RecordingFile, err)
				}
			}()
		}
	}
}

// ArchiveNow synchronously fetches, hashes, uploads, and persists archive metadata for one recording.
func (a *RecordingArchiver) ArchiveNow(ctx context.Context, job RecordingArchiveJob) error {
	if a == nil || a.objStore == nil || a.store == nil || a.fs == nil || !a.fs.Enabled() {
		return errors.New("recording archiver is not configured")
	}
	job.CallID = strings.TrimSpace(job.CallID)
	job.RecordingFile = filepath.Base(strings.TrimSpace(job.RecordingFile))
	if job.CallID == "" || !fsRecordFile.MatchString(job.RecordingFile) {
		return errors.New("invalid recording archive job")
	}
	tenantID := store.EnsureTenant(job.TenantID)

	reqCtx, cancel := context.WithTimeout(ctx, a.opts.DownloadTimeout)
	defer cancel()

	resp, err := a.fs.Stream(reqCtx, "/v1/recordings/"+job.RecordingFile)
	if err != nil {
		return fmt.Errorf("fetch recording: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("fetch recording: control-api status %d", resp.StatusCode)
	}

	// Spool to a temporary file while hashing so 256MB containers stay O(1) heap
	// and MinIO PutObject receives an exact content length.
	tmp, err := os.CreateTemp("", "cc-rec-archive-*.wav")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, a.opts.MaxBytes+1))
	if err != nil {
		return fmt.Errorf("stream recording: %w", err)
	}
	if written == 0 {
		return errors.New("recording body is empty")
	}
	if written > a.opts.MaxBytes {
		return fmt.Errorf("recording exceeds %d bytes limit", a.opts.MaxBytes)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind temp file: %w", err)
	}

	recordedAt := job.RecordedAt
	if recordedAt.IsZero() {
		recordedAt = time.Now().UTC()
	}
	key := ccstorage.RecordingObjectKey(tenantID, job.CallID, recordedAt)
	if err := a.objStore.Put(reqCtx, key, tmp, written, "audio/wav"); err != nil {
		return fmt.Errorf("upload recording to %s: %w", a.objStore.Type(), err)
	}

	shaHex := hex.EncodeToString(hasher.Sum(nil))
	exp := time.Now().UTC().AddDate(0, 0, a.opts.RetentionDays)
	if err := a.store.UpdateCallRecordingArchive(reqCtx, tenantID, job.CallID, key, shaHex, written, &exp); err != nil {
		return fmt.Errorf("persist recording archive metadata: %w", err)
	}
	return nil
}

// maybeEnqueueRecordingArchive schedules S3/MinIO compliance archival when enabled.
func (s *Server) maybeEnqueueRecordingArchive(rec *store.Call) {
	if s.RecordingArchiver == nil || rec == nil || rec.CallID == "" || rec.Recording == "" {
		return
	}
	if strings.TrimSpace(rec.RecordingStorageKey) != "" {
		return
	}
	at := rec.CreatedAt
	if rec.StartedAt != nil && !rec.StartedAt.IsZero() {
		at = *rec.StartedAt
	}
	s.RecordingArchiver.Enqueue(RecordingArchiveJob{
		TenantID:      store.EnsureTenant(rec.TenantID),
		CallID:        rec.CallID,
		RecordingFile: filepath.Base(strings.TrimSpace(rec.Recording)),
		RecordedAt:    at,
	})
}
