package system

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-admin-kit/services/file/internal/config"
	localmodel "github.com/go-admin-kit/services/file/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

type uploadSessionGovernanceStore interface {
	ListByTenantContext(ctx context.Context, tenantID uint, limit int) ([]localmodel.UploadSession, error)
	CountPendingByTenantContext(ctx context.Context, tenantID uint) (int64, error)
	ListExpiredIDsContext(ctx context.Context, before time.Time, limit int) ([]uint, error)
	ListAllActiveIDsContext(ctx context.Context) ([]uint, error)
	ListActiveIDsByTenantContext(ctx context.Context, tenantID uint) ([]uint, error)
}

// OrphanCleanupResult summarizes removed expired upload sessions and orphan chunk directories.
type OrphanCleanupResult struct {
	ExpiredSessions int   `json:"expired_sessions"`
	OrphanDirs      int   `json:"orphan_dirs"`
	FreedBytes      int64 `json:"freed_bytes"`
}

func chunksRootDir() string {
	base := config.Cfg.Upload.EffectiveLocalPath()
	if base == "" {
		base = config.Cfg.Upload.LocalPath
	}
	return filepath.Join(base, "chunks")
}

func dirSizeBytes(path string) int64 {
	var total int64
	_ = filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total
}

// ListUploadSessionsContext lists active/pending chunk upload sessions for the current tenant.
func (s *FileService) ListUploadSessionsContext(ctx context.Context, limit int) ([]localmodel.UploadSession, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	gov, ok := s.sessionDAO.(uploadSessionGovernanceStore)
	if !ok || gov == nil {
		return []localmodel.UploadSession{}, nil
	}
	tenantID := tenant.IDFromContext(ctx)
	if tenantID == 0 {
		tenantID = 1
	}
	rows, err := gov.ListByTenantContext(ctx, tenantID, limit)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return []localmodel.UploadSession{}, nil
	}
	return rows, nil
}

// CleanupOrphanChunksContext prunes expired chunked-upload sessions across all tenants
// and removes any orphaned disk chunk staging directories no longer referenced by an active session.
func (s *FileService) CleanupOrphanChunksContext(ctx context.Context, maxAgeHours int) (*OrphanCleanupResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if maxAgeHours < 0 {
		maxAgeHours = 0
	}
	res := &OrphanCleanupResult{}
	cutoff := time.Now()
	if maxAgeHours > 0 {
		cutoff = time.Now().Add(-time.Duration(maxAgeHours) * time.Hour)
	}

	gov, hasGov := s.sessionDAO.(uploadSessionGovernanceStore)
	if !hasGov || gov == nil {
		return res, nil
	}

	unscopedCtx := tenant.DisableScope(ctx)

	expiredIDs, err := gov.ListExpiredIDsContext(unscopedCtx, cutoff, 200)
	if err != nil {
		return nil, err
	}
	for _, id := range expiredIDs {
		dir := filepath.Join(chunksRootDir(), strconv.FormatUint(uint64(id), 10))
		res.FreedBytes += dirSizeBytes(dir)
		_ = os.RemoveAll(dir)
		if err := s.sessionDAO.DeleteContext(unscopedCtx, id); err == nil {
			res.ExpiredSessions++
		}
	}

	activeIDs, err := gov.ListAllActiveIDsContext(unscopedCtx)
	if err != nil {
		return nil, err
	}
	activeSet := make(map[uint]struct{}, len(activeIDs))
	for _, id := range activeIDs {
		activeSet[id] = struct{}{}
	}

	root := chunksRootDir()
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return res, nil
		}
		return res, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		idVal, parseErr := strconv.ParseUint(entry.Name(), 10, 32)
		if parseErr != nil {
			continue
		}
		if _, active := activeSet[uint(idVal)]; active {
			continue
		}
		if maxAgeHours > 0 {
			if info, infoErr := entry.Info(); infoErr == nil && info.ModTime().After(cutoff) {
				continue
			}
		}
		orphanPath := filepath.Join(root, entry.Name())
		res.FreedBytes += dirSizeBytes(orphanPath)
		if rmErr := os.RemoveAll(orphanPath); rmErr == nil {
			res.OrphanDirs++
		}
	}
	return res, nil
}

func (s *FileService) enrichStatsGovernance(ctx context.Context, tenantID uint, stats *struct {
	TotalSize             int64
	StorageQuotaMB        *int64
	UsagePercent          *float64
	PendingUploadSessions *int64
	StaleChunkBytes       *int64
}) {
	if stats.StorageQuotaMB != nil && *stats.StorageQuotaMB > 0 {
		limitBytes := float64(*stats.StorageQuotaMB) * 1024 * 1024
		pct := (float64(stats.TotalSize) / limitBytes) * 100
		if pct > 100 {
			pct = 100
		}
		*stats.UsagePercent = math.Round(pct*10) / 10
	}
	gov, ok := s.sessionDAO.(uploadSessionGovernanceStore)
	if ok && gov != nil {
		if count, err := gov.CountPendingByTenantContext(ctx, tenantID); err == nil {
			*stats.PendingUploadSessions = count
		}
	}
	isPlatformAdmin, _ := ctx.Value(tenant.PlatformAdminContextKey).(bool)
	if isPlatformAdmin {
		*stats.StaleChunkBytes = dirSizeBytes(chunksRootDir())
		return
	}
	if ok && gov != nil {
		ids, err := gov.ListActiveIDsByTenantContext(ctx, tenantID)
		if err == nil {
			var tenantChunkBytes int64
			root := chunksRootDir()
			for _, id := range ids {
				tenantChunkBytes += dirSizeBytes(filepath.Join(root, strconv.FormatUint(uint64(id), 10)))
			}
			*stats.StaleChunkBytes = tenantChunkBytes
		}
	}
}
