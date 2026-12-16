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
	"github.com/go-admin-kit/services/shared/pkg/fullread"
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

func TestCleanupOrphanChunksPreservesOtherTenantsWithTenantPluginEnabled(t *testing.T) {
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
	if err := tenant.Register(db); err != nil {
		t.Fatalf("register tenant plugin: %v", err)
	}

	dao := systemdao.NewUploadSessionDAO(db)
	svc := &FileService{sessionDAO: dao}
	ctxT1 := tenant.WithContext(context.Background(), 1)
	ctxT2 := tenant.WithContext(context.Background(), 2)

	t1Active := &localmodel.UploadSession{
		TenantID: 1, UserID: 1, FileName: "t1-active.bin", FileSize: 1024, ChunkSize: 512,
		TotalChunks: 2, ReceivedCount: 1, Status: "pending", ExpiresAt: time.Now().Add(12 * time.Hour),
	}
	t1Expired := &localmodel.UploadSession{
		TenantID: 1, UserID: 1, FileName: "t1-expired.bin", FileSize: 1024, ChunkSize: 512,
		TotalChunks: 2, ReceivedCount: 1, Status: "pending", ExpiresAt: time.Now().Add(-2 * time.Hour),
	}
	t2Active := &localmodel.UploadSession{
		TenantID: 2, UserID: 22, FileName: "t2-active.bin", FileSize: 2048, ChunkSize: 512,
		TotalChunks: 4, ReceivedCount: 2, Status: "pending", ExpiresAt: time.Now().Add(12 * time.Hour),
	}
	if err := dao.CreateContext(ctxT1, t1Active); err != nil {
		t.Fatalf("create t1Active: %v", err)
	}
	if err := dao.CreateContext(ctxT1, t1Expired); err != nil {
		t.Fatalf("create t1Expired: %v", err)
	}
	if err := dao.CreateContext(ctxT2, t2Active); err != nil {
		t.Fatalf("create t2Active: %v", err)
	}

	// Add more than one fullread batch across multiple tenants to confirm complete-set reading.
	extraCount := fullread.BatchSize + 10
	var lastExtraID uint
	for i := 0; i < extraCount; i++ {
		tid := uint((i % 3) + 1)
		s := &localmodel.UploadSession{
			TenantID: tid, UserID: uint(100 + i), FileName: "bulk.bin", FileSize: 1024, ChunkSize: 512,
			TotalChunks: 2, ReceivedCount: 1, Status: "pending", ExpiresAt: time.Now().Add(12 * time.Hour),
		}
		if err := dao.CreateContext(tenant.WithContext(context.Background(), tid), s); err != nil {
			t.Fatalf("create bulk session %d: %v", i, err)
		}
		lastExtraID = s.ID
	}

	for id, payload := range map[uint][]byte{
		t1Active.ID:  []byte("tenant-1-active"),
		t1Expired.ID: []byte("tenant-1-expired"),
		t2Active.ID:  []byte("tenant-2-in-flight-data"),
		lastExtraID:  []byte("beyond-first-batch-active"),
		88888:        []byte("true-orphan-dir"),
	} {
		dir := filepath.Join(tmpDir, "chunks", strconv.FormatUint(uint64(id), 10))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "1"), payload, 0o644); err != nil {
			t.Fatalf("write part: %v", err)
		}
	}

	// Even when invoked from tenant 1's context with tenant plugin enabled,
	// global cleanup must preserve tenant 2's active dir and sessions beyond BatchSize.
	res, err := svc.CleanupOrphanChunksContext(ctxT1, 0)
	if err != nil {
		t.Fatalf("CleanupOrphanChunksContext(): %v", err)
	}
	if res.ExpiredSessions != 1 || res.OrphanDirs != 1 {
		t.Fatalf("unexpected cleanup result: %+v", res)
	}

	for name, id := range map[string]uint{
		"tenant 1 active":        t1Active.ID,
		"tenant 2 active":        t2Active.ID,
		"beyond-batch active ID": lastExtraID,
	} {
		if _, err := os.Stat(filepath.Join(tmpDir, "chunks", strconv.FormatUint(uint64(id), 10), "1")); err != nil {
			t.Fatalf("%s chunk dir (id=%d) was unexpectedly removed: %v", name, id, err)
		}
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "chunks", strconv.FormatUint(uint64(t1Expired.ID), 10))); !os.IsNotExist(err) {
		t.Fatalf("expired chunk dir still exists")
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "chunks", "88888")); !os.IsNotExist(err) {
		t.Fatalf("orphan chunk dir still exists")
	}
}

func TestEnrichStatsGovernanceIsolatesTenantChunkBytes(t *testing.T) {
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
	if err := tenant.Register(db); err != nil {
		t.Fatalf("register tenant plugin: %v", err)
	}

	dao := systemdao.NewUploadSessionDAO(db)
	svc := &FileService{sessionDAO: dao}
	ctxT1 := tenant.WithContext(context.Background(), 1)
	ctxT2 := tenant.WithContext(context.Background(), 2)

	s1 := &localmodel.UploadSession{TenantID: 1, UserID: 1, FileName: "a.bin", FileSize: 100, ChunkSize: 50, TotalChunks: 2, Status: "pending", ExpiresAt: time.Now().Add(time.Hour)}
	s2 := &localmodel.UploadSession{TenantID: 2, UserID: 2, FileName: "b.bin", FileSize: 100, ChunkSize: 50, TotalChunks: 2, Status: "pending", ExpiresAt: time.Now().Add(time.Hour)}
	if err := dao.CreateContext(ctxT1, s1); err != nil {
		t.Fatalf("create s1: %v", err)
	}
	if err := dao.CreateContext(ctxT2, s2); err != nil {
		t.Fatalf("create s2: %v", err)
	}

	writePart := func(id uint, data []byte) {
		t.Helper()
		dir := filepath.Join(tmpDir, "chunks", strconv.FormatUint(uint64(id), 10))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "1"), data, 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	writePart(s1.ID, []byte("12345"))      // 5 bytes
	writePart(s2.ID, []byte("1234567890")) // 10 bytes

	var pending1, stale1 int64
	var usage1 float64
	svc.enrichStatsGovernance(ctxT1, 1, &struct {
		TotalSize             int64
		StorageQuotaMB        *int64
		UsagePercent          *float64
		PendingUploadSessions *int64
		StaleChunkBytes       *int64
	}{
		UsagePercent:          &usage1,
		PendingUploadSessions: &pending1,
		StaleChunkBytes:       &stale1,
	})
	if stale1 != 5 {
		t.Fatalf("non-platform tenant 1 StaleChunkBytes = %d, want 5 (must not leak tenant 2 bytes)", stale1)
	}

	platformCtx := context.WithValue(ctxT1, tenant.PlatformAdminContextKey, true)
	var pendingAdmin, staleAdmin int64
	var usageAdmin float64
	svc.enrichStatsGovernance(platformCtx, 1, &struct {
		TotalSize             int64
		StorageQuotaMB        *int64
		UsagePercent          *float64
		PendingUploadSessions *int64
		StaleChunkBytes       *int64
	}{
		UsagePercent:          &usageAdmin,
		PendingUploadSessions: &pendingAdmin,
		StaleChunkBytes:       &staleAdmin,
	})
	if staleAdmin != 15 {
		t.Fatalf("platform admin StaleChunkBytes = %d, want 15", staleAdmin)
	}
}
