package system

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/go-admin-kit/services/file/internal/config"
	systemdao "github.com/go-admin-kit/services/file/internal/dao/system"
	localmodel "github.com/go-admin-kit/services/file/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCleanupOrphanChunksAndListSessions(t *testing.T) {
	tmpDir := t.TempDir()
	prevPath := config.Cfg.Upload.LocalPath
	config.Cfg.Upload.LocalPath = tmpDir
	t.Cleanup(func() { config.Cfg.Upload.LocalPath = prevPath })

	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.UploadSession{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	dao := systemdao.NewUploadSessionDAO(db)
	svc := &FileService{sessionDAO: dao}
	ctx := tenant.WithContext(context.Background(), 1)

	active := &localmodel.UploadSession{
		TenantID: 1, UserID: 1, FileName: "active.bin", FileSize: 1024, ChunkSize: 512,
		TotalChunks: 2, ReceivedCount: 1, Status: "pending", ExpiresAt: time.Now().Add(12 * time.Hour),
	}
	expired := &localmodel.UploadSession{
		TenantID: 1, UserID: 1, FileName: "expired.bin", FileSize: 1024, ChunkSize: 512,
		TotalChunks: 2, ReceivedCount: 1, Status: "pending", ExpiresAt: time.Now().Add(-2 * time.Hour),
	}
	if err := dao.CreateContext(ctx, active); err != nil {
		t.Fatalf("create active: %v", err)
	}
	if err := dao.CreateContext(ctx, expired); err != nil {
		t.Fatalf("create expired: %v", err)
	}

	// Stage chunk files for active, expired, and an orphaned directory #9999.
	for id, payload := range map[uint][]byte{
		active.ID:  []byte("active-bytes"),
		expired.ID: []byte("expired-bytes-payload"),
		9999:       []byte("orphan-chunk-bytes-on-disk"),
	} {
		dir := filepath.Join(tmpDir, "chunks", strconv.FormatUint(uint64(id), 10))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "1"), payload, 0o644); err != nil {
			t.Fatalf("write part: %v", err)
		}
	}

	sessions, err := svc.ListUploadSessionsContext(ctx, 20)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("ListUploadSessionsContext() = %d, err = %v", len(sessions), err)
	}

	res, err := svc.CleanupOrphanChunksContext(ctx, 0)
	if err != nil {
		t.Fatalf("CleanupOrphanChunksContext(): %v", err)
	}
	if res.ExpiredSessions != 1 || res.OrphanDirs != 1 || res.FreedBytes == 0 {
		t.Fatalf("unexpected cleanup result: %+v", res)
	}

	// Active chunk dir must remain intact; expired and orphan dirs must be gone.
	if _, err := os.Stat(filepath.Join(tmpDir, "chunks", strconv.FormatUint(uint64(active.ID), 10), "1")); err != nil {
		t.Fatalf("active chunk was removed unexpectedly: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "chunks", strconv.FormatUint(uint64(expired.ID), 10))); !os.IsNotExist(err) {
		t.Fatalf("expired chunk dir still exists")
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "chunks", "9999")); !os.IsNotExist(err) {
		t.Fatalf("orphan chunk dir still exists")
	}
}
