package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

func setupKBSearchHTTPHandler(t *testing.T, configured bool) (*Handler, *gorm.DB) {
	t.Helper()
	dsn := fmt.Sprintf("file:kb-http-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIDocument{}, &localmodel.AIDocumentChunk{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	doc := localmodel.AIDocument{TenantID: 1, Title: "支付退款手册", Content: "支付宝和微信原路退款流程通常为 1-3 个工作日。", ChunkCount: 1}
	if err := db.Create(&doc).Error; err != nil {
		t.Fatalf("seed doc: %v", err)
	}
	chunk := localmodel.AIDocumentChunk{DocumentID: doc.ID, ChunkIndex: 0, Content: doc.Content}
	if err := db.Create(&chunk).Error; err != nil {
		t.Fatalf("seed chunk: %v", err)
	}

	kbSvc := aisvc.NewKnowledgeServiceWithDB(db, aiclient.Providers{})
	h := NewHandler(func(context.Context) StatusInfo {
		return StatusInfo{Configured: configured}
	}, aisvc.ChatService{}, kbSvc, aisvc.InsightService{})
	return h, db
}

func TestSearchDocumentsHybridFallbackAndValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h, _ := setupKBSearchHTTPHandler(t, false)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(tenant.WithContext(c.Request.Context(), 1))
		c.Next()
	})
	r.POST("/kb/search", h.SearchDocuments)

	// 1. Unconfigured global AI provider still serves hybrid via keyword fallback.
	req := httptest.NewRequest(http.MethodPost, "/kb/search", bytes.NewBufferString(`{"query":"退款流程","top_k":3,"mode":"hybrid"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("hybrid unconfigured status = %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			List           []map[string]any `json:"list"`
			Mode           string           `json:"mode"`
			EffectiveMode  string           `json:"effective_mode"`
			Degraded       bool             `json:"degraded"`
			DegradedReason string           `json:"degraded_reason"`
			Citations      []map[string]any `json:"citations"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.Data.Degraded || resp.Data.EffectiveMode != "keyword" || len(resp.Data.List) != 1 || len(resp.Data.Citations) != 1 {
		t.Fatalf("unexpected hybrid fallback payload: %+v", resp.Data)
	}

	// 2. Explicit vector mode fails closed when unconfigured (503).
	reqVec := httptest.NewRequest(http.MethodPost, "/kb/search", bytes.NewBufferString(`{"query":"退款流程","mode":"vector"}`))
	reqVec.Header.Set("Content-Type", "application/json")
	wVec := httptest.NewRecorder()
	r.ServeHTTP(wVec, reqVec)
	if wVec.Code != http.StatusServiceUnavailable {
		t.Fatalf("vector unconfigured status = %d, want 503", wVec.Code)
	}

	// 3. Invalid mode returns 400.
	reqBad := httptest.NewRequest(http.MethodPost, "/kb/search", bytes.NewBufferString(`{"query":"退款流程","mode":"bogus"}`))
	reqBad.Header.Set("Content-Type", "application/json")
	wBad := httptest.NewRecorder()
	r.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("invalid mode status = %d, want 400", wBad.Code)
	}
}
