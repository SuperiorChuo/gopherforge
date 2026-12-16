package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/storage"
)

func uploadFileWithMIME(t *testing.T, r *gin.Engine, token, filename, partContentType string, content []byte) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	var (
		fw  io.Writer
		err error
	)
	if partContentType != "" {
		hdr := make(textproto.MIMEHeader)
		hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, filename))
		hdr.Set("Content-Type", partContentType)
		fw, err = mw.CreatePart(hdr)
	} else {
		fw, err = mw.CreateFormFile("file", filename)
	}
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(content)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "http://"+testHost+"/api/v1/im/attachments", &buf)
	req.Host = testHost
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	var data map[string]any
	_ = json.Unmarshal(env.Data, &data)
	return w, data
}

func uploadFile(t *testing.T, r *gin.Engine, token, filename string, content []byte) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	return uploadFileWithMIME(t, r, token, filename, "", content)
}

func TestAttachmentUploadServeRoundtrip(t *testing.T) {
	r := newTestRouter(t)
	token := guestSession(t, r, "att-guest")

	content := []byte("hello attachment")
	w, data := uploadFile(t, r, token, "note.txt", content)
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	url, _ := data["url"].(string)
	if !strings.HasPrefix(url, "/im/uploads/") {
		t.Fatalf("unexpected url %q", url)
	}
	if data["msg_type"] != "file" {
		t.Fatalf("msg_type %v", data["msg_type"])
	}

	req := httptest.NewRequest(http.MethodGet, "http://"+testHost+url, nil)
	req.Host = testHost
	dw := httptest.NewRecorder()
	r.ServeHTTP(dw, req)
	if dw.Code != http.StatusOK {
		t.Fatalf("download: %d %s", dw.Code, dw.Body.String())
	}
	if cc := dw.Header().Get("Cache-Control"); !strings.Contains(cc, "private") {
		t.Fatalf("cache-control %q must be private (capability URL)", cc)
	}
	got, _ := io.ReadAll(dw.Body)
	if !bytes.Equal(got, content) {
		t.Fatalf("roundtrip mismatch: %q", got)
	}
}

func TestAttachmentRejections(t *testing.T) {
	r := newTestRouter(t)
	token := guestSession(t, r, "att-guest-2")

	t.Run("unsupported extension", func(t *testing.T) {
		w, _ := uploadFile(t, r, token, "evil.svg", []byte("<svg/>"))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("want 400, got %d", w.Code)
		}
	})

	t.Run("no token", func(t *testing.T) {
		w, _ := uploadFile(t, r, "not-a-token", "a.txt", []byte("x"))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("want 401, got %d", w.Code)
		}
	})

	t.Run("path traversal denied", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/im/uploads/..%2f..%2fetc%2fpasswd", nil)
		req.Host = testHost
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest && w.Code != http.StatusNotFound {
			t.Fatalf("traversal: want 400/404, got %d", w.Code)
		}
	})

	t.Run("missing object 404", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "http://"+testHost+"/im/uploads/209901/nope.txt", nil)
		req.Host = testHost
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound {
			t.Fatalf("want 404, got %d", w.Code)
		}
	})
}

type spyObjectStore struct {
	inner             storage.Store
	savedContentTypes map[string]string
	overrideOpenMIME  string
}

func (s *spyObjectStore) Type() string { return "minio" }

func (s *spyObjectStore) Save(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	if s.savedContentTypes == nil {
		s.savedContentTypes = make(map[string]string)
	}
	s.savedContentTypes[key] = contentType
	return s.inner.Save(ctx, key, r, size, contentType)
}

func (s *spyObjectStore) Open(ctx context.Context, key string) (io.ReadCloser, int64, string, error) {
	rc, size, ct, err := s.inner.Open(ctx, key)
	if err != nil {
		return nil, 0, "", err
	}
	if s.overrideOpenMIME != "" {
		ct = s.overrideOpenMIME
	}
	return rc, size, ct, nil
}

func (s *spyObjectStore) Delete(ctx context.Context, key string) error {
	return s.inner.Delete(ctx, key)
}

func TestAttachmentSpoofedHTMLContentTypeBlockedAndSandboxed(t *testing.T) {
	r, srv := newTestRouterWithServer(t)
	spy := &spyObjectStore{
		inner:            storage.NewLocal(t.TempDir()),
		overrideOpenMIME: "text/html; charset=utf-8", // 模拟遗留对象在 MinIO 里残留恶意 Content-Type
	}
	srv.Storage = spy
	token := guestSession(t, r, "att-xss-guest")

	// 1. 客户端上传 .txt 并伪造 multipart Content-Type: text/html
	content := []byte("plain text note claiming html mime")
	w, data := uploadFileWithMIME(t, r, token, "note.txt", "text/html", content)
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	gotMIME, _ := data["mime"].(string)
	if strings.Contains(strings.ToLower(gotMIME), "html") || !strings.HasPrefix(gotMIME, "text/plain") {
		t.Fatalf("upload response mime must not trust text/html, got %q", gotMIME)
	}
	url, _ := data["url"].(string)
	key := strings.TrimPrefix(url, "/im/uploads/")
	if savedCT := spy.savedContentTypes[key]; strings.Contains(strings.ToLower(savedCT), "html") || !strings.HasPrefix(savedCT, "text/plain") {
		t.Fatalf("stored contentType must be safe text/plain, got %q", savedCT)
	}

	// 2. 回放该附件：即便存储元数据返回 text/html，响应也不能为 text/html，且必须带 nosniff + sandbox CSP + attachment
	req := httptest.NewRequest(http.MethodGet, "http://"+testHost+url, nil)
	req.Host = testHost
	dw := httptest.NewRecorder()
	r.ServeHTTP(dw, req)
	if dw.Code != http.StatusOK {
		t.Fatalf("serve: %d %s", dw.Code, dw.Body.String())
	}
	if ct := dw.Header().Get("Content-Type"); strings.Contains(strings.ToLower(ct), "html") || !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("served Content-Type must not be text/html, got %q", ct)
	}
	if got := dw.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if csp := dw.Header().Get("Content-Security-Policy"); csp != "default-src 'none'; sandbox" {
		t.Fatalf("Content-Security-Policy = %q, want %q", csp, "default-src 'none'; sandbox")
	}
	if disp := dw.Header().Get("Content-Disposition"); !strings.HasPrefix(disp, "attachment") {
		t.Fatalf("Content-Disposition = %q, want attachment", disp)
	}
	body, _ := io.ReadAll(dw.Body)
	if !bytes.Equal(body, content) {
		t.Fatalf("body mismatch: got %q, want %q", body, content)
	}
}

func TestAttachmentRejectsActiveMarkupAndAllowsSafeRasterInline(t *testing.T) {
	r := newTestRouter(t)
	token := guestSession(t, r, "att-xss-guest-2")

	t.Run("rejects html body disguised as txt", func(t *testing.T) {
		w, _ := uploadFileWithMIME(t, r, token, "xss.txt", "text/html", []byte("<!doctype html><html><script>alert(1)</script></html>"))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("want 400 for html body in .txt, got %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("rejects svg body disguised as txt", func(t *testing.T) {
		w, _ := uploadFileWithMIME(t, r, token, "vector.txt", "image/svg+xml", []byte("<svg xmlns=\"http://www.w3.org/2000/svg\" onload=\"alert(1)\"></svg>"))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("want 400 for svg body in .txt, got %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("rejects xml body disguised as txt", func(t *testing.T) {
		w, _ := uploadFileWithMIME(t, r, token, "feed.txt", "application/xml", []byte("<?xml version=\"1.0\"?><root/>"))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("want 400 for xml body in .txt, got %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("rejects non-png content disguised as png", func(t *testing.T) {
		w, _ := uploadFileWithMIME(t, r, token, "fake.png", "image/png", []byte("not a real png"))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("want 400 for mismatched image magic bytes, got %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("valid png served inline with nosniff and sandbox CSP", func(t *testing.T) {
		pngBytes := []byte{
			0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
			0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		}
		w, data := uploadFileWithMIME(t, r, token, "ok.png", "text/html", pngBytes)
		if w.Code != http.StatusOK {
			t.Fatalf("upload valid png: %d %s", w.Code, w.Body.String())
		}
		if data["mime"] != "image/png" || data["msg_type"] != "image" {
			t.Fatalf("unexpected upload metadata: %+v", data)
		}
		url, _ := data["url"].(string)
		req := httptest.NewRequest(http.MethodGet, "http://"+testHost+url, nil)
		req.Host = testHost
		dw := httptest.NewRecorder()
		r.ServeHTTP(dw, req)
		if dw.Code != http.StatusOK {
			t.Fatalf("serve png: %d %s", dw.Code, dw.Body.String())
		}
		if ct := dw.Header().Get("Content-Type"); ct != "image/png" {
			t.Fatalf("Content-Type = %q, want image/png", ct)
		}
		if got := dw.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
		}
		if csp := dw.Header().Get("Content-Security-Policy"); csp != "default-src 'none'; sandbox" {
			t.Fatalf("Content-Security-Policy = %q, want %q", csp, "default-src 'none'; sandbox")
		}
		if disp := dw.Header().Get("Content-Disposition"); !strings.HasPrefix(disp, "inline") {
			t.Fatalf("Content-Disposition = %q, want inline", disp)
		}
	})
}
