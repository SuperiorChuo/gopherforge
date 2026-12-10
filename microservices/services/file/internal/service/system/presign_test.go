package system

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-admin-kit/services/file/internal/config"
	systemdao "github.com/go-admin-kit/services/file/internal/dao/system"
	localmodel "github.com/go-admin-kit/services/file/internal/model"
	"github.com/go-admin-kit/services/file/internal/pkg/upload"
)

func TestFileServicePresignLocalFallback(t *testing.T) {
	db, _ := setupSystemUserServiceContextTestDB(t)
	svc := newLocalUploadFileService(t, db, ".png", ".pdf")

	res, err := svc.PresignUploadContext(context.Background(), PresignUploadRequest{
		FileName:    "report.pdf",
		FileSize:    1024,
		ContentType: "application/pdf",
	}, 42)
	if err != nil {
		t.Fatalf("PresignUploadContext() error = %v", err)
	}
	if res.Supported || res.Mode != "local" || res.FallbackEndpoint != "/api/v1/files/upload" {
		t.Fatalf("unexpected local fallback response: %+v", res)
	}

	dl, err := svc.PresignDownloadContext(context.Background(), &localmodel.File{
		ID:          7,
		FileName:    "report.pdf",
		FilePath:    "2026/12/10/report.pdf",
		StorageType: "local",
	}, 5*time.Minute)
	if err != nil {
		t.Fatalf("PresignDownloadContext() error = %v", err)
	}
	if dl.Supported || dl.Mode != "proxy" || dl.DownloadURL != "/api/v1/files/7/download" {
		t.Fatalf("unexpected local download fallback: %+v", dl)
	}
}

func TestFileServicePresignUploadRejectsDisallowedExtensionAndOversize(t *testing.T) {
	db, _ := setupSystemUserServiceContextTestDB(t)
	svc := newLocalUploadFileService(t, db, ".png")

	if _, err := svc.PresignUploadContext(context.Background(), PresignUploadRequest{
		FileName: "malware.exe",
		FileSize: 128,
	}, 1); !errors.Is(err, upload.ErrFileTypeNotAllowed) {
		t.Fatalf("disallowed ext err = %v, want ErrFileTypeNotAllowed", err)
	}

	if _, err := svc.PresignUploadContext(context.Background(), PresignUploadRequest{
		FileName: "huge.png",
		FileSize: 5 * 1024 * 1024, // MaxSize is 1 MB
	}, 1); !errors.Is(err, upload.ErrFileTooLarge) {
		t.Fatalf("oversize err = %v, want ErrFileTooLarge", err)
	}
}

func TestFileServicePresignS3EndToEndAndSecurity(t *testing.T) {
	var (
		mu      sync.Mutex
		objects = map[string][]byte{}
		deleted = map[string]bool{}
	)
	s3Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "/test-bucket/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, prefix)
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			objects[key] = body
			w.Header().Set("ETag", `"deadbeef123456"`)
			w.WriteHeader(http.StatusOK)
		case http.MethodHead:
			data, ok := objects[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.Header().Set("ETag", `"deadbeef123456"`)
			w.Header().Set("Last-Modified", "Sat, 09 May 2026 00:00:00 GMT")
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.Header().Set("Last-Modified", "Sat, 09 May 2026 00:00:00 GMT")
			_, _ = w.Write(data)
		case http.MethodDelete:
			delete(objects, key)
			deleted[key] = true
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3Server.Close()

	db, mock := setupSystemUserServiceContextTestDB(t)
	uploader := upload.NewUploaderWithConfig(config.UploadConfig{
		StorageType:   "s3",
		PublicBaseURL: "https://cdn.example.com",
		MaxSize:       5,
		AllowedTypes:  []string{".png"},
		S3: config.ObjectStorageConfig{
			Endpoint:     s3Server.URL,
			Bucket:       "test-bucket",
			Region:       "us-east-1",
			AccessKey:    "test-access",
			SecretKey:    "test-secret",
			BucketLookup: "path",
		},
	})
	svc := &FileService{
		fileDAO:  *systemdao.NewFileDAO(db),
		uploader: uploader,
	}

	pngBytes := systemPNG(t, 16, 16)
	grant, err := svc.PresignUploadContext(context.Background(), PresignUploadRequest{
		FileName:    "banner.png",
		FileSize:    int64(len(pngBytes)),
		ContentType: "image/png",
	}, 42)
	if err != nil {
		t.Fatalf("PresignUploadContext() error = %v", err)
	}
	if !grant.Supported || grant.Mode != "direct" || grant.Method != http.MethodPut {
		t.Fatalf("unexpected s3 presign grant: %+v", grant)
	}
	if !strings.Contains(grant.UploadURL, "X-Amz-Signature=") {
		t.Fatalf("upload_url missing SigV4 signature: %s", grant.UploadURL)
	}

	// Upload bytes directly to mock S3 via the presigned URL.
	putReq, err := http.NewRequest(http.MethodPut, grant.UploadURL, bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("build put request: %v", err)
	}
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatalf("direct PUT failed: %v", err)
	}
	_ = putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("direct PUT status = %d, want 200", putResp.StatusCode)
	}

	// Wrong user must be rejected before touching DB.
	if _, err := svc.ConfirmPresignUploadContext(context.Background(), PresignConfirmRequest{
		UploadToken: grant.UploadToken,
	}, 99); !errors.Is(err, ErrPresignTokenForbidden) {
		t.Fatalf("wrong user err = %v, want ErrPresignTokenForbidden", err)
	}

	// Tampered token must be rejected.
	if _, err := svc.ConfirmPresignUploadContext(context.Background(), PresignConfirmRequest{
		UploadToken: grant.UploadToken + "tampered",
	}, 42); !errors.Is(err, ErrPresignTokenInvalid) {
		t.Fatalf("tampered token err = %v, want ErrPresignTokenInvalid", err)
	}

	// Valid confirmation persists the file metadata row.
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "files" ("tenant_id","user_id","file_name","file_path","file_size","image_width","image_height","thumbnail_path","thumbnail_url","thumbnail_width","thumbnail_height","file_type","mime_type","extension","storage_type","url","hash","created_at","updated_at") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19) RETURNING "id"`)).
		WithArgs(uint(1), uint(42), "banner.png", grant.ObjectKey, int64(len(pngBytes)), 0, 0, "", "", 0, 0, "image", "image/png", ".png", "s3", "https://cdn.example.com/"+grant.ObjectKey, "deadbeef123456", sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(12))
	mock.ExpectCommit()

	record, err := svc.ConfirmPresignUploadContext(context.Background(), PresignConfirmRequest{
		UploadToken: grant.UploadToken,
	}, 42)
	if err != nil {
		t.Fatalf("ConfirmPresignUploadContext() error = %v", err)
	}
	if record.ID != 12 || record.FilePath != grant.ObjectKey || record.StorageType != "s3" {
		t.Fatalf("unexpected confirmed record: %+v", record)
	}

	// Presigned download returns a SigV4 signed GET URL.
	dl, err := svc.PresignDownloadContext(context.Background(), record, 10*time.Minute)
	if err != nil {
		t.Fatalf("PresignDownloadContext() error = %v", err)
	}
	if !dl.Supported || dl.Mode != "presigned" || !strings.Contains(dl.DownloadURL, "X-Amz-Signature=") {
		t.Fatalf("unexpected presigned download response: %+v", dl)
	}

	// Disguised HTML uploaded to a .png presign grant must be caught and deleted.
	badGrant, err := svc.PresignUploadContext(context.Background(), PresignUploadRequest{
		FileName:    "spoof.png",
		FileSize:    64,
		ContentType: "image/png",
	}, 42)
	if err != nil {
		t.Fatalf("PresignUploadContext(spoof) error = %v", err)
	}
	badPut, _ := http.NewRequest(http.MethodPut, badGrant.UploadURL, strings.NewReader("<html><script>alert(1)</script></html>"))
	badResp, err := http.DefaultClient.Do(badPut)
	if err != nil {
		t.Fatalf("bad PUT failed: %v", err)
	}
	_ = badResp.Body.Close()

	if _, err := svc.ConfirmPresignUploadContext(context.Background(), PresignConfirmRequest{
		UploadToken: badGrant.UploadToken,
	}, 42); !errors.Is(err, upload.ErrFileTypeNotAllowed) {
		t.Fatalf("spoof confirm err = %v, want ErrFileTypeNotAllowed", err)
	}
	mu.Lock()
	wasDeleted := deleted[badGrant.ObjectKey]
	mu.Unlock()
	if !wasDeleted {
		t.Fatalf("disguised object %q was not deleted from object storage", badGrant.ObjectKey)
	}
}
