package system

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	localmodel "github.com/go-admin-kit/services/file/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

// chunkUploadChunkSize is the fixed maximum part size the frontend slices with.
const chunkUploadChunkSize = 5 * 1024 * 1024 // 5 MB

// MaxChunkUploadBytes exposes the maximum allowed byte length of a single chunk part.
const MaxChunkUploadBytes = chunkUploadChunkSize

// chunkUploadTTL bounds how long an unfinished session lives before the lazy
// prune on the next init removes it.
const chunkUploadTTL = 24 * time.Hour

var (
	ErrChunkSessionNotFound  = errors.New("chunk upload session not found")
	ErrChunkSessionForbidden = errors.New("chunk upload session does not belong to current user")
	ErrChunkSessionDone      = errors.New("chunk upload session already completed")
	ErrChunkPartInvalid      = errors.New("invalid chunk part number")
	ErrChunkTooLarge         = errors.New("chunk size exceeds limit")
	ErrChunkIncomplete       = errors.New("chunk upload incomplete")
)

func assertChunkSessionOwner(ctx context.Context, session *localmodel.UploadSession, userID uint) error {
	if tid := tenant.IDFromContext(ctx); tid > 0 && session.TenantID > 0 && session.TenantID != tid {
		return ErrChunkSessionNotFound
	}
	if session.UserID != 0 && session.UserID != userID {
		return ErrChunkSessionForbidden
	}
	return nil
}

// ChunkedInitRequest describes a file the client wants to upload in parts.
type ChunkedInitRequest struct {
	FileName string
	FileSize int64
	Hash     string
}

// InitChunkedUploadContext creates a session for a chunked upload. Returns
// alreadyExists=true when the hash already belongs to this tenant (instant
// dedupe — the client can skip uploading).
func (s *FileService) InitChunkedUploadContext(ctx context.Context, req ChunkedInitRequest, userID uint) (*localmodel.UploadSession, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	// Lazy prune: remove stale sessions before creating a new one.
	_, _ = s.sessionDAO.PruneExpiredContext(ctx, time.Now().Add(-chunkUploadTTL))

	tenantID := tenant.IDFromContext(ctx)
	if tenantID == 0 {
		tenantID = 1
	}
	if err := s.enforceStorageQuota(ctx, req.FileSize); err != nil {
		return nil, false, err
	}

	if req.Hash != "" {
		// Instant deduplication: skip upload when the same hash already exists for this tenant.
		existing, err := s.fileDAO.GetByHashContext(ctx, req.Hash)
		if err == nil && existing != nil && existing.TenantID == tenantID {
			return nil, true, nil
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, err
		}
		// Resumable upload: reuse an unfinished session matching hash, tenant, and user
		// while preserving the uploaded chunk bitmap.
		if pending, perr := s.sessionDAO.GetPendingByHashContext(ctx, req.Hash, tenantID, userID); perr == nil && pending != nil {
			if pending.FileSize == req.FileSize {
				// Update stored filename when the same user resumes with a renamed file.
				if req.FileName != "" && pending.FileName != req.FileName {
					_ = s.sessionDAO.UpdateFileNameContext(ctx, pending.ID, req.FileName)
					pending.FileName = req.FileName
				}
				return pending, false, nil
			}
		}
	}

	total := int((req.FileSize + chunkUploadChunkSize - 1) / chunkUploadChunkSize)
	if total <= 0 {
		total = 1
	}
	session := &localmodel.UploadSession{
		TenantID:    tenantID,
		UserID:      userID,
		FileName:    req.FileName,
		FileSize:    req.FileSize,
		ChunkSize:   chunkUploadChunkSize,
		TotalChunks: total,
		Hash:        req.Hash,
		Status:      "pending",
		ExpiresAt:   time.Now().Add(chunkUploadTTL),
	}
	if err := s.sessionDAO.CreateContext(ctx, session); err != nil {
		return nil, false, err
	}
	return session, false, nil
}

// UploadChunkContext stores one part (1-based) and records it in the bitmap.
// Re-uploading the same part idempotently overwrites it.
func (s *FileService) UploadChunkContext(ctx context.Context, sessionID uint, userID uint, partN int, body io.Reader) (*localmodel.UploadSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	session, err := s.sessionDAO.GetByIDContext(ctx, sessionID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrChunkSessionNotFound
		}
		return nil, err
	}
	if err := assertChunkSessionOwner(ctx, session, userID); err != nil {
		return nil, err
	}
	if session.Status != "pending" {
		return nil, ErrChunkSessionDone
	}
	if partN < 1 || partN > session.TotalChunks {
		return nil, ErrChunkPartInvalid
	}

	maxChunkBytes := session.ChunkSize
	if maxChunkBytes <= 0 || maxChunkBytes > chunkUploadChunkSize {
		maxChunkBytes = chunkUploadChunkSize
	}

	dir := chunkDir(session.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	partPath := filepath.Join(dir, strconv.Itoa(partN))
	tmpPath := partPath + ".tmp"
	dst, err := os.Create(tmpPath)
	if err != nil {
		return nil, err
	}
	written, copyErr := io.Copy(dst, io.LimitReader(body, maxChunkBytes+1))
	closeErr := dst.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return nil, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return nil, closeErr
	}
	if written > maxChunkBytes {
		_ = os.Remove(tmpPath)
		return nil, ErrChunkTooLarge
	}
	if err := os.Rename(tmpPath, partPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}

	bitmap, err := appendChunkBitmap(session.ReceivedBitmap, partN)
	if err != nil {
		return nil, err
	}
	count := session.ReceivedCount
	if !containsChunk(session.ReceivedBitmap, partN) {
		count++
	}
	if err := s.sessionDAO.MarkChunkReceivedContext(ctx, session.ID, bitmap, count); err != nil {
		return nil, err
	}
	session.ReceivedBitmap = bitmap
	session.ReceivedCount = count
	return session, nil
}

// CompleteChunkedUploadContext assembles all parts into one object, creates
// the file record and deletes the session. The assembled bytes run through the
// same StorageProvider and extension/MIME checks as a normal upload.
func (s *FileService) CompleteChunkedUploadContext(ctx context.Context, sessionID uint, userID uint) (*localmodel.File, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	session, err := s.sessionDAO.GetByIDContext(ctx, sessionID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrChunkSessionNotFound
		}
		return nil, err
	}
	if err := assertChunkSessionOwner(ctx, session, userID); err != nil {
		return nil, err
	}
	if session.Status != "pending" {
		return nil, ErrChunkSessionDone
	}
	if session.ReceivedCount < session.TotalChunks {
		return nil, ErrChunkIncomplete
	}

	dir := chunkDir(session.ID)
	head, computedHash, actualSize, err := inspectChunks(dir, session.TotalChunks, session.Hash == "")
	if err != nil {
		return nil, err
	}
	ext, mimeType, err := s.uploader.ValidateChunkedFile(session.FileName, actualSize, head)
	if err != nil {
		return nil, err
	}
	if err := s.enforceStorageQuota(ctx, actualSize); err != nil {
		return nil, err
	}

	merged, err := mergeChunks(dir, session.TotalChunks)
	if err != nil {
		return nil, err
	}
	defer merged.Close()

	objectKey := fmt.Sprintf("uploads/%s/%s", time.Now().Format("200601"), randomObjectName(session.FileName))
	stored, err := s.uploader.StoreObjectContext(ctx, objectKey, merged)
	if err != nil {
		return nil, err
	}
	_ = os.RemoveAll(dir)

	hash := session.Hash
	if hash == "" {
		hash = computedHash
	}

	record := &localmodel.File{
		TenantID:    session.TenantID,
		UserID:      session.UserID,
		FileName:    session.FileName,
		FilePath:    stored.FilePath,
		FileSize:    actualSize,
		StorageType: stored.StorageType,
		URL:         stored.URL,
		Hash:        hash,
		Extension:   ext,
		MimeType:    mimeType,
		FileType:    classifyFileType(mimeType),
	}
	if err := s.fileDAO.CreateContext(ctx, record); err != nil {
		_ = s.uploader.DeleteContext(ctx, stored.FilePath)
		return nil, err
	}
	_ = s.sessionDAO.DeleteContext(ctx, session.ID)
	return record, nil
}

// AbortChunkedUploadContext discards the session and any stored parts.
func (s *FileService) AbortChunkedUploadContext(ctx context.Context, sessionID uint, userID uint) error {
	if ctx == nil {
		ctx = context.Background()
	}
	session, err := s.sessionDAO.GetByIDContext(ctx, sessionID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrChunkSessionNotFound
		}
		return err
	}
	if err := assertChunkSessionOwner(ctx, session, userID); err != nil {
		return err
	}
	_ = os.RemoveAll(chunkDir(sessionID))
	return s.sessionDAO.DeleteContext(ctx, sessionID)
}

// inspectChunks scans local chunk files in order before uploading to object
// storage, capturing the first 512 bytes for MIME sniffing, total byte length,
// and an optional SHA-256 hex digest. Works identically for local and S3/MinIO
// backends because chunks always live in local staging before StoreObjectContext.
func inspectChunks(dir string, total int, needHash bool) ([]byte, string, int64, error) {
	merged, err := mergeChunks(dir, total)
	if err != nil {
		return nil, "", 0, err
	}
	defer merged.Close()

	var (
		head  = make([]byte, 0, 512)
		buf   = make([]byte, 32*1024)
		hasher = sha256.New()
		size  int64
	)
	for {
		n, rerr := merged.Read(buf)
		if n > 0 {
			size += int64(n)
			if len(head) < 512 {
				take := 512 - len(head)
				if take > n {
					take = n
				}
				head = append(head, buf[:take]...)
			}
			if needHash {
				_, _ = hasher.Write(buf[:n])
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, "", 0, rerr
		}
	}
	hashHex := ""
	if needHash {
		hashHex = fmt.Sprintf("%x", hasher.Sum(nil))
	}
	return head, hashHex, size, nil
}

func chunkDir(sessionID uint) string {
	return filepath.Join(chunksRootDir(), strconv.FormatUint(uint64(sessionID), 10))
}

func mergeChunks(dir string, total int) (io.ReadCloser, error) {
	var parts []string
	for i := 1; i <= total; i++ {
		parts = append(parts, filepath.Join(dir, strconv.Itoa(i)))
	}
	for _, p := range parts {
		if _, err := os.Stat(p); err != nil {
			return nil, ErrChunkIncomplete
		}
	}
	readers := make([]io.Reader, 0, total)
	closers := make([]io.Closer, 0, total)
	for _, p := range parts {
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		readers = append(readers, f)
		closers = append(closers, f)
	}
	return &multiCloser{Reader: io.MultiReader(readers...), closers: closers}, nil
}

type multiCloser struct {
	io.Reader
	closers []io.Closer
}

func (m *multiCloser) Close() error {
	var first error
	for _, c := range m.closers {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func appendChunkBitmap(bitmap string, partN int) (string, error) {
	var parts []int
	if strings.TrimSpace(bitmap) != "" {
		if err := json.Unmarshal([]byte(bitmap), &parts); err != nil {
			parts = nil
		}
	}
	if !containsChunk(bitmap, partN) {
		parts = append(parts, partN)
	}
	sort.Ints(parts)
	raw, err := json.Marshal(parts)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func containsChunk(bitmap string, partN int) bool {
	var parts []int
	if strings.TrimSpace(bitmap) == "" {
		return false
	}
	if err := json.Unmarshal([]byte(bitmap), &parts); err != nil {
		return false
	}
	for _, p := range parts {
		if p == partN {
			return true
		}
	}
	return false
}

// randomObjectName keeps the original extension for content sniffing.
func randomObjectName(fileName string) string {
	ext := filepath.Ext(fileName)
	return fmt.Sprintf("%d%s", time.Now().UnixNano(), ext)
}

func classifyFileType(mime string) string {
	switch {
	case strings.HasPrefix(mime, "image/"):
		return "image"
	case strings.HasPrefix(mime, "video/"):
		return "video"
	case strings.HasPrefix(mime, "audio/"):
		return "audio"
	case strings.Contains(mime, "pdf"), strings.Contains(mime, "spreadsheet"), strings.Contains(mime, "document"):
		return "doc"
	default:
		return "file"
	}
}
