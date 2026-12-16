package system

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/go-admin-kit/services/file/internal/config"
	systemdao "github.com/go-admin-kit/services/file/internal/dao/system"

	localmodel "github.com/go-admin-kit/services/file/internal/model"
	"gorm.io/gorm"
)

// fakeUploadSessionDAO is an in-memory UploadSessionDAO for the service test.
type fakeUploadSessionDAO struct {
	rows map[uint]*localmodel.UploadSession
	next uint
}

func newFakeUploadSessionDAO() *fakeUploadSessionDAO {
	return &fakeUploadSessionDAO{rows: map[uint]*localmodel.UploadSession{}, next: 1}
}

func (f *fakeUploadSessionDAO) CreateContext(_ context.Context, s *localmodel.UploadSession) error {
	s.ID = f.next
	f.next++
	f.rows[s.ID] = s
	return nil
}

func (f *fakeUploadSessionDAO) GetByIDContext(_ context.Context, id uint) (*localmodel.UploadSession, error) {
	s, ok := f.rows[id]
	if !ok {
		return &localmodel.UploadSession{}, gorm.ErrRecordNotFound
	}
	return s, nil
}

func (f *fakeUploadSessionDAO) GetPendingByHashContext(_ context.Context, hash string, tenantID, userID uint) (*localmodel.UploadSession, error) {
	// Match real DAO behavior: filter by tenant_id and user_id and pick latest by id DESC.
	var best *localmodel.UploadSession
	for _, s := range f.rows {
		if s.Hash == hash && s.Status == "pending" && s.TenantID == tenantID && s.UserID == userID {
			if best == nil || s.ID > best.ID {
				best = s
			}
		}
	}
	if best == nil {
		return &localmodel.UploadSession{}, gorm.ErrRecordNotFound
	}
	return best, nil
}

func (f *fakeUploadSessionDAO) UpdateFileNameContext(_ context.Context, id uint, fileName string) error {
	s, ok := f.rows[id]
	if !ok {
		return gorm.ErrRecordNotFound
	}
	s.FileName = fileName
	return nil
}

func (f *fakeUploadSessionDAO) MarkChunkReceivedContext(_ context.Context, id uint, bitmap string, count int) error {
	s, ok := f.rows[id]
	if !ok || s.Status != "pending" {
		return gorm.ErrRecordNotFound
	}
	s.ReceivedBitmap = bitmap
	s.ReceivedCount = count
	return nil
}

func (f *fakeUploadSessionDAO) DeleteContext(_ context.Context, id uint) error {
	delete(f.rows, id)
	return nil
}

func (f *fakeUploadSessionDAO) PruneExpiredContext(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}

func TestChunkBitmapAppend(t *testing.T) {
	b, err := appendChunkBitmap("", 3)
	if err != nil || b != "[3]" {
		t.Fatalf("first append = %q err %v", b, err)
	}
	b, _ = appendChunkBitmap(b, 1)
	b, _ = appendChunkBitmap(b, 2)
	if b != "[1,2,3]" {
		t.Fatalf("sorted bitmap = %q, want [1,2,3]", b)
	}
	b, _ = appendChunkBitmap(b, 2) // idempotent
	if b != "[1,2,3]" {
		t.Fatalf("duplicate append changed bitmap: %q", b)
	}
	if !containsChunk(b, 2) || containsChunk(b, 9) {
		t.Fatal("containsChunk wrong")
	}
}

func TestChunkPartValidation(t *testing.T) {
	svc := &FileService{sessionDAO: newFakeUploadSessionDAO()}
	sess := &localmodel.UploadSession{ID: 1, UserID: 7, TotalChunks: 3, Status: "pending", ChunkSize: 5}
	_ = svc.sessionDAO.CreateContext(context.Background(), sess)

	if _, err := svc.UploadChunkContext(context.Background(), 1, 7, 0, bytes.NewReader(nil)); err != ErrChunkPartInvalid {
		t.Fatalf("part 0 error = %v, want ErrChunkPartInvalid", err)
	}
	if _, err := svc.UploadChunkContext(context.Background(), 1, 7, 4, bytes.NewReader(nil)); err != ErrChunkPartInvalid {
		t.Fatalf("part 4 error = %v, want ErrChunkPartInvalid", err)
	}
	if _, err := svc.UploadChunkContext(context.Background(), 999, 7, 1, bytes.NewReader(nil)); err != ErrChunkSessionNotFound {
		t.Fatalf("missing session error = %v, want ErrChunkSessionNotFound", err)
	}
	if _, err := svc.UploadChunkContext(context.Background(), 1, 99, 1, bytes.NewReader(nil)); err != ErrChunkSessionForbidden {
		t.Fatalf("cross-user upload error = %v, want ErrChunkSessionForbidden", err)
	}
	if _, err := svc.CompleteChunkedUploadContext(context.Background(), 1, 99); err != ErrChunkSessionForbidden {
		t.Fatalf("cross-user complete error = %v, want ErrChunkSessionForbidden", err)
	}
	if err := svc.AbortChunkedUploadContext(context.Background(), 1, 99); err != ErrChunkSessionForbidden {
		t.Fatalf("cross-user abort error = %v, want ErrChunkSessionForbidden", err)
	}
}

func TestChunkResumeReusesPendingSession(t *testing.T) {
	// Use sqlmock for fileDAO: quota query error causes enforceStorageQuota to fail open (unlimited).
	db, mock := setupSystemUserServiceContextTestDB(t)
	// Three Init calls (resume, different size, cross-user) each trigger quota + hash queries;
	// the rename scenario uses a distinct hash mocked separately below.
	for range 3 {
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT COALESCE(storage_quota_mb, 0) FROM tenant_packages WHERE id = $1`)).
			WithArgs(uint(1)).WillReturnError(gorm.ErrRecordNotFound)
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "files" WHERE tenant_id = $1 AND hash = $2 ORDER BY "files"."id" LIMIT $3`)).
			WithArgs(uint(1), "abc123", 1).WillReturnError(gorm.ErrRecordNotFound)
	}
	svc := &FileService{sessionDAO: newFakeUploadSessionDAO(), fileDAO: *systemdao.NewFileDAO(db)}
	sess := &localmodel.UploadSession{ID: 1, TenantID: 1, UserID: 1, Hash: "abc123", FileSize: 100, TotalChunks: 2, Status: "pending", ChunkSize: 5, ReceivedBitmap: "1"}
	_ = svc.sessionDAO.CreateContext(context.Background(), sess)

	// Re-initializing with the same hash returns the existing session (preserving bitmap).
	got, already, err := svc.InitChunkedUploadContext(context.Background(), ChunkedInitRequest{
		FileName: "a.bin", FileSize: 100, Hash: "abc123",
	}, 1)
	if err != nil {
		t.Fatalf("init resume: %v", err)
	}
	if already {
		t.Fatal("resume must not report already_exists (hash not in files table)")
	}
	if got == nil || got.ID != 1 || got.ReceivedBitmap != "1" {
		t.Fatalf("resume session = %+v, want id=1 bitmap=1", got)
	}

	// Different FileSize does not resume; creates a new session.
	got2, _, err := svc.InitChunkedUploadContext(context.Background(), ChunkedInitRequest{
		FileName: "a.bin", FileSize: 200, Hash: "abc123",
	}, 1)
	if err != nil {
		t.Fatalf("init different size: %v", err)
	}
	if got2 == nil || got2.ID == 1 {
		t.Fatalf("different-size init = %+v, want new session", got2)
	}

	// Cross-user (user 2) must not hijack user 1's session; creates a new session.
	got3, _, err := svc.InitChunkedUploadContext(context.Background(), ChunkedInitRequest{
		FileName: "a.bin", FileSize: 100, Hash: "abc123",
	}, 2)
	if err != nil {
		t.Fatalf("init cross-user: %v", err)
	}
	if got3 == nil || got3.ID == 1 || got3.UserID != 2 {
		t.Fatalf("cross-user init = %+v, want new session owned by user 2", got3)
	}

	// Same user resuming with a new filename updates the session's stored filename.
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT COALESCE(storage_quota_mb, 0) FROM tenant_packages WHERE id = $1`)).
		WithArgs(uint(1)).WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "files" WHERE tenant_id = $1 AND hash = $2 ORDER BY "files"."id" LIMIT $3`)).
		WithArgs(uint(1), "renamed-hash", 1).WillReturnError(gorm.ErrRecordNotFound)
	sessRename := &localmodel.UploadSession{TenantID: 1, UserID: 1, Hash: "renamed-hash", FileSize: 100, TotalChunks: 2, Status: "pending", ChunkSize: 5, FileName: "old.bin"}
	_ = svc.sessionDAO.CreateContext(context.Background(), sessRename)
	got4, _, err := svc.InitChunkedUploadContext(context.Background(), ChunkedInitRequest{
		FileName: "renamed.bin", FileSize: 100, Hash: "renamed-hash",
	}, 1)
	if err != nil {
		t.Fatalf("init rename: %v", err)
	}
	if got4 == nil || got4.ID != sessRename.ID || got4.FileName != "renamed.bin" {
		t.Fatalf("rename resume = %+v, want id=%d file_name=renamed.bin", got4, sessRename.ID)
	}
}

func TestChunkCompleteRequiresAllParts(t *testing.T) {
	config.Cfg.Upload.LocalPath = t.TempDir()
	svc := &FileService{sessionDAO: newFakeUploadSessionDAO()}
	sess := &localmodel.UploadSession{ID: 1, TenantID: 1, UserID: 1, TotalChunks: 2, Status: "pending", ChunkSize: 5, FileName: "a.bin"}
	_ = svc.sessionDAO.CreateContext(context.Background(), sess)

	// Missing parts must be rejected on complete.
	if _, err := svc.CompleteChunkedUploadContext(context.Background(), 1, 1); err != ErrChunkIncomplete {
		t.Fatalf("incomplete complete error = %v, want ErrChunkIncomplete", err)
	}
}

func TestMergeChunksAssemblesInOrder(t *testing.T) {
	dir := t.TempDir()
	// Parts: 1="hel", 2="lo,", 3="world"
	if err := os.WriteFile(filepath.Join(dir, "1"), []byte("hel"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2"), []byte("lo,"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "3"), []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}
	merged, err := mergeChunks(dir, 3)
	if err != nil {
		t.Fatalf("mergeChunks error = %v", err)
	}
	defer merged.Close()
	got, err := io.ReadAll(merged)
	if err != nil {
		t.Fatalf("read merged error = %v", err)
	}
	if string(got) != "hello,world" {
		t.Fatalf("merged = %q, want hello,world", got)
	}

	// Missing part must fail with ErrChunkIncomplete.
	if err := os.Remove(filepath.Join(dir, "2")); err != nil {
		t.Fatal(err)
	}
	if _, err := mergeChunks(dir, 3); err != ErrChunkIncomplete {
		t.Fatalf("missing part error = %v, want ErrChunkIncomplete", err)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestUploadChunkRejectsOversizedPayloadAndCleansTempFile(t *testing.T) {
	tmpDir := t.TempDir()
	prevPath := config.Cfg.Upload.LocalPath
	config.Cfg.Upload.LocalPath = tmpDir
	t.Cleanup(func() { config.Cfg.Upload.LocalPath = prevPath })

	dao := newFakeUploadSessionDAO()
	svc := &FileService{sessionDAO: dao}

	t.Run("rejects payload exceeding session chunk size", func(t *testing.T) {
		sess := &localmodel.UploadSession{
			TenantID: 1, UserID: 7, TotalChunks: 2, Status: "pending", ChunkSize: 16, FileName: "small.bin",
		}
		_ = dao.CreateContext(context.Background(), sess)

		_, err := svc.UploadChunkContext(context.Background(), sess.ID, 7, 1, bytes.NewReader(bytes.Repeat([]byte("a"), 17)))
		if err != ErrChunkTooLarge {
			t.Fatalf("oversized chunk error = %v, want ErrChunkTooLarge", err)
		}
		partDir := chunkDir(sess.ID)
		if _, statErr := os.Stat(filepath.Join(partDir, "1")); !os.IsNotExist(statErr) {
			t.Fatalf("oversized part file must not exist on disk")
		}
		if _, statErr := os.Stat(filepath.Join(partDir, "1.tmp")); !os.IsNotExist(statErr) {
			t.Fatalf("partial temp file must be removed after oversized rejection")
		}
		if sess.ReceivedCount != 0 {
			t.Fatalf("ReceivedCount = %d, want 0", sess.ReceivedCount)
		}

		// Exact limit must succeed.
		got, err := svc.UploadChunkContext(context.Background(), sess.ID, 7, 1, bytes.NewReader(bytes.Repeat([]byte("b"), 16)))
		if err != nil {
			t.Fatalf("exact-limit chunk failed: %v", err)
		}
		if got.ReceivedCount != 1 {
			t.Fatalf("ReceivedCount = %d, want 1", got.ReceivedCount)
		}
	})

	t.Run("enforces hard default chunk cap even when session chunk size is larger", func(t *testing.T) {
		sess := &localmodel.UploadSession{
			TenantID: 1, UserID: 7, TotalChunks: 1, Status: "pending", ChunkSize: chunkUploadChunkSize * 10, FileName: "big.bin",
		}
		_ = dao.CreateContext(context.Background(), sess)

		_, err := svc.UploadChunkContext(context.Background(), sess.ID, 7, 1, io.LimitReader(zeroReader{}, chunkUploadChunkSize+1))
		if err != ErrChunkTooLarge {
			t.Fatalf("default-cap oversized chunk error = %v, want ErrChunkTooLarge", err)
		}
		partDir := chunkDir(sess.ID)
		if _, statErr := os.Stat(filepath.Join(partDir, "1")); !os.IsNotExist(statErr) {
			t.Fatalf("oversized part file must not exist on disk")
		}
		if _, statErr := os.Stat(filepath.Join(partDir, "1.tmp")); !os.IsNotExist(statErr) {
			t.Fatalf("partial temp file must be removed after default-cap rejection")
		}
	})
}
