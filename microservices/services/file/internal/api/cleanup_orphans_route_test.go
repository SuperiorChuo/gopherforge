package api

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/file/internal/config"
	systemdao "github.com/go-admin-kit/services/file/internal/dao/system"
	localmodel "github.com/go-admin-kit/services/file/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCleanupOrphansRequiresPlatformAdminAndPreservesCrossTenantChunks(t *testing.T) {
	gin.SetMode(gin.TestMode)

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
	t2Session := &localmodel.UploadSession{
		TenantID: 2, UserID: 20, FileName: "tenant2.bin", FileSize: 1024, ChunkSize: 16,
		TotalChunks: 2, ReceivedCount: 0, Status: "pending", ExpiresAt: time.Now().Add(12 * time.Hour),
	}
	if err := dao.CreateContext(tenant.WithContext(context.Background(), 2), t2Session); err != nil {
		t.Fatalf("create tenant 2 session: %v", err)
	}

	t2Dir := filepath.Join(tmpDir, "chunks", strconv.FormatUint(uint64(t2Session.ID), 10))
	orphanDir := filepath.Join(tmpDir, "chunks", "77777")
	for _, dir := range []string{t2Dir, orphanDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "1"), []byte("chunk-bytes"), 0o644); err != nil {
			t.Fatalf("write part: %v", err)
		}
	}

	router := gin.New()
	SetupRoutesWithDeps(router, sharedapi.Dependencies{DB: db})

	// 1. Non-platform tenant admin with system:file:delete must be denied (403).
	req := httptest.NewRequest(http.MethodPost, "/api/v1/files/cleanup-orphans", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(gatewayauth.HeaderUserID, "10")
	req.Header.Set(gatewayauth.HeaderTenantID, "1")
	req.Header.Set(gatewayauth.HeaderPlatformAdmin, "0")
	req.Header.Set(gatewayauth.HeaderPermissions, "system:file:delete")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-platform cleanup-orphans status = %d, want 403; body=%s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(orphanDir); err != nil {
		t.Fatalf("orphan dir should remain untouched after 403: %v", err)
	}

	// 2. Platform admin with system:file:delete succeeds and preserves tenant 2's active dir.
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/files/cleanup-orphans", bytes.NewBufferString(`{}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set(gatewayauth.HeaderUserID, "1")
	req2.Header.Set(gatewayauth.HeaderTenantID, "1")
	req2.Header.Set(gatewayauth.HeaderPlatformAdmin, "1")
	req2.Header.Set(gatewayauth.HeaderPermissions, "system:file:delete")
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("platform cleanup-orphans status = %d, want 200; body=%s", w2.Code, w2.Body.String())
	}
	if _, err := os.Stat(filepath.Join(t2Dir, "1")); err != nil {
		t.Fatalf("tenant 2 active chunk dir was unexpectedly deleted: %v", err)
	}
	if _, err := os.Stat(orphanDir); !os.IsNotExist(err) {
		t.Fatalf("orphan dir should have been removed")
	}

	// 3. Oversized chunk upload returns 413 Request Entity Too Large.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("chunk", "part1")
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write(bytes.Repeat([]byte("x"), 32)); err != nil {
		t.Fatalf("write part: %v", err)
	}
	_ = mw.Close()

	req3 := httptest.NewRequest(http.MethodPut, "/api/v1/files/upload/"+strconv.FormatUint(uint64(t2Session.ID), 10)+"/part/1", &body)
	req3.Header.Set("Content-Type", mw.FormDataContentType())
	req3.Header.Set(gatewayauth.HeaderUserID, "20")
	req3.Header.Set(gatewayauth.HeaderTenantID, "2")
	req3.Header.Set(gatewayauth.HeaderPlatformAdmin, "0")
	req3.Header.Set(gatewayauth.HeaderPermissions, "system:file:upload")
	w3 := httptest.NewRecorder()
	router.ServeHTTP(w3, req3)
	if w3.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized chunk upload status = %d, want 413; body=%s", w3.Code, w3.Body.String())
	}
}
