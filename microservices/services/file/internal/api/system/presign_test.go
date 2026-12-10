package system

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/file/internal/config"
	"github.com/go-admin-kit/services/file/internal/pkg/upload"
	service "github.com/go-admin-kit/services/file/internal/service/system"
)

func TestFileAPIPresignUploadLocalFallbackHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := service.NewFileService()
	svc.SetUploader(upload.NewUploaderWithConfig(config.UploadConfig{
		StorageType:  "local",
		LocalPath:    t.TempDir(),
		MaxSize:      10,
		AllowedTypes: []string{".png", ".pdf"},
	}))
	api := NewFileAPIWithService(svc)

	router := gin.New()
	router.POST("/api/v1/files/presign-upload", func(c *gin.Context) {
		c.Set("user_id", uint(7))
		api.PresignUpload(c)
	})

	body := bytes.NewBufferString(`{"file_name":"doc.pdf","file_size":2048,"content_type":"application/pdf"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/files/presign-upload", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Code int `json:"code"`
		Data struct {
			Supported        bool   `json:"supported"`
			Mode             string `json:"mode"`
			FallbackEndpoint string `json:"fallback_endpoint"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if payload.Code != http.StatusOK || payload.Data.Supported || payload.Data.Mode != "local" || payload.Data.FallbackEndpoint != "/api/v1/files/upload" {
		t.Fatalf("unexpected response payload: %+v", payload)
	}
}

func TestFileAPIConfirmPresignUploadRejectsInvalidToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	api := NewFileAPI()
	router := gin.New()
	router.POST("/api/v1/files/presign-confirm", func(c *gin.Context) {
		c.Set("user_id", uint(7))
		api.ConfirmPresignUpload(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/files/presign-confirm", bytes.NewBufferString(`{"upload_token":"bad.token"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}
}
