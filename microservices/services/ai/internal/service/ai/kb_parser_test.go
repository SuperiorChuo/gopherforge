package ai

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

func TestParseDocumentFileFormats(t *testing.T) {
	t.Run("markdown", func(t *testing.T) {
		doc, err := ParseDocumentFile("handbook.md", []byte("# 员工手册\n\n第一条：请假需提前申请。"))
		if err != nil {
			t.Fatalf("ParseDocumentFile(md) error = %v", err)
		}
		if doc.Title != "handbook" || !strings.Contains(doc.Content, "请假需提前申请") {
			t.Fatalf("unexpected parsed md doc: %+v", doc)
		}
	})

	t.Run("csv", func(t *testing.T) {
		doc, err := ParseDocumentFile("sla.csv", []byte("级别,响应时间\nP0,15分钟\nP1,1小时\n"))
		if err != nil {
			t.Fatalf("ParseDocumentFile(csv) error = %v", err)
		}
		if !strings.Contains(doc.Content, "级别: P0 | 响应时间: 15分钟") {
			t.Fatalf("unexpected csv content: %q", doc.Content)
		}
	})

	t.Run("html", func(t *testing.T) {
		raw := `<!doctype html><html><head><title>API 规范</title><style>body{color:red}</style></head><body><script>alert(1)</script><h1>鉴权方式</h1><p>使用 Bearer Token。</p></body></html>`
		doc, err := ParseDocumentFile("spec.html", []byte(raw))
		if err != nil {
			t.Fatalf("ParseDocumentFile(html) error = %v", err)
		}
		if doc.Title != "API 规范" {
			t.Fatalf("html title = %q, want API 规范", doc.Title)
		}
		if strings.Contains(doc.Content, "alert(1)") || strings.Contains(doc.Content, "color:red") {
			t.Fatalf("html script/style leaked into content: %q", doc.Content)
		}
		if !strings.Contains(doc.Content, "使用 Bearer Token") {
			t.Fatalf("html body missing text: %q", doc.Content)
		}
	})

	t.Run("docx", func(t *testing.T) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, err := zw.Create("word/document.xml")
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>报销制度总则</w:t></w:r></w:p>
    <w:p><w:r><w:t>差旅费用需在 7 个工作日内提交。</w:t></w:r></w:p>
  </w:body>
</w:document>`))
		_ = zw.Close()

		doc, err := ParseDocumentFile("expense.docx", buf.Bytes())
		if err != nil {
			t.Fatalf("ParseDocumentFile(docx) error = %v", err)
		}
		if !strings.Contains(doc.Content, "报销制度总则") || !strings.Contains(doc.Content, "7 个工作日") {
			t.Fatalf("unexpected docx content: %q", doc.Content)
		}
	})

	t.Run("pdf flate stream", func(t *testing.T) {
		var compressed bytes.Buffer
		zw := zlib.NewWriter(&compressed)
		_, _ = zw.Write([]byte("BT /F1 12 Tf 72 720 Td (Hello GopherForge RAG) Tj ET"))
		_ = zw.Close()

		var pdf bytes.Buffer
		pdf.WriteString("%PDF-1.4\n1 0 obj << /Filter /FlateDecode >>\nstream\n")
		pdf.Write(compressed.Bytes())
		pdf.WriteString("\nendstream\nendobj\n%%EOF\n")

		doc, err := ParseDocumentFile("whitepaper.pdf", pdf.Bytes())
		if err != nil {
			t.Fatalf("ParseDocumentFile(pdf) error = %v", err)
		}
		if !strings.Contains(doc.Content, "Hello GopherForge RAG") {
			t.Fatalf("unexpected pdf content: %q", doc.Content)
		}
	})

	t.Run("unsupported ext", func(t *testing.T) {
		_, err := ParseDocumentFile("archive.exe", []byte("MZ\x90\x00"))
		if !errors.Is(err, ErrUnsupportedFileType) {
			t.Fatalf("err = %v, want ErrUnsupportedFileType", err)
		}
	})
}

func TestFetchURLDocumentAndSSRFGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>上线指南</title></head><body><p>部署前先执行数据库迁移。</p></body></html>`))
	}))
	defer srv.Close()

	// Production default policy must block loopback SSRF target.
	if _, err := FetchURLDocument(context.Background(), srv.URL, webhookx.Policy{AllowHTTP: true, AllowPrivate: false}); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("expected SSRF block for loopback, got err = %v", err)
	}

	// Explicit test policy allows httptest.Server and extracts title + body.
	doc, err := FetchURLDocument(context.Background(), srv.URL, webhookx.Policy{AllowHTTP: true, AllowPrivate: true})
	if err != nil {
		t.Fatalf("FetchURLDocument() error = %v", err)
	}
	if doc.Title != "上线指南" || !strings.Contains(doc.Content, "部署前先执行数据库迁移") {
		t.Fatalf("unexpected fetched url doc: %+v", doc)
	}
}
