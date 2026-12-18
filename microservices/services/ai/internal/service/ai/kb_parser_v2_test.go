package ai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

type stubVisionOCRProvider struct {
	reply       string
	capturedMsg aiclient.ChatMessage
	called      bool
}

func (p *stubVisionOCRProvider) Chat(_ context.Context, msgs []aiclient.ChatMessage, onDelta func(aiclient.ChatDelta) error) error {
	p.called = true
	if len(msgs) > 0 {
		p.capturedMsg = msgs[len(msgs)-1]
	}
	if err := onDelta(aiclient.ChatDelta{Content: p.reply}); err != nil {
		return err
	}
	return onDelta(aiclient.ChatDelta{Done: true})
}

func (p *stubVisionOCRProvider) Embed(context.Context, []string) ([][]float32, error) {
	return nil, nil
}
func (p *stubVisionOCRProvider) GenerateImage(context.Context, string, aiclient.ImageOptions) (aiclient.ImageResult, error) {
	return aiclient.ImageResult{}, nil
}
func (p *stubVisionOCRProvider) Name() string { return "stub-vision-ocr" }

func TestKBParserV2SidecarSuccessAndSSRFFallback(t *testing.T) {
	var gotAuth, gotFile string
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		file, header, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "missing file", http.StatusBadRequest)
			return
		}
		defer file.Close()
		gotFile = header.Filename
		_, _ = io.ReadAll(file)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"title":"财报解析","markdown":"# 2026 季度财报\n\n| 指标 | 数值 |\n| --- | --- |\n| 营收 | 1.2亿 |"}`))
	}))
	defer sidecar.Close()

	// 1. With allowed sidecar policy, complex PDF goes through Docling/MinerU sidecar.
	allowPrivate := webhookx.Policy{AllowHTTP: true, AllowPrivate: true}
	parsed, err := ParseDocumentFileWithContext(context.Background(), "q4_report.pdf", []byte("%PDF-1.4\nfake-pdf-body\n%%EOF"), DocumentParserOptions{
		SidecarURL:   sidecar.URL,
		SidecarToken: "stub-sidecar-token",
		Policy:       &allowPrivate,
	})
	if err != nil {
		t.Fatalf("ParseDocumentFileWithContext(sidecar) error = %v", err)
	}
	if parsed.ParserEngine != "sidecar" || parsed.Title != "财报解析" || !strings.Contains(parsed.Content, "1.2亿") {
		t.Fatalf("unexpected sidecar parsed result: %+v", parsed)
	}
	if gotAuth != "Bearer stub-sidecar-token" || gotFile != "q4_report.pdf" {
		t.Fatalf("unexpected sidecar request auth=%q file=%q", gotAuth, gotFile)
	}

	// 2. With default production SSRF policy (AllowPrivate=false), loopback sidecar is skipped
	// and Markdown/plain files gracefully fall back to the built-in Go parser.
	fallbackParsed, err := ParseDocumentFileWithContext(context.Background(), "notes.md", []byte("# 本地文档\n正常解析内容"), DocumentParserOptions{
		SidecarURL: sidecar.URL,
	})
	if err != nil || fallbackParsed.ParserEngine != "builtin" {
		t.Fatalf("expected builtin fallback, got %+v err=%v", fallbackParsed, err)
	}
}

func TestKBParserV2VisionOCRFallbackForImagesAndScannedPDF(t *testing.T) {
	// 1. Raster PNG image -> routed directly to Vision OCR provider with data URI.
	vision := &stubVisionOCRProvider{reply: "# 发票信息\n金额：¥880.00\n开票日期：2026-12-10"}
	pngHeader := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01, 0x02}
	imgParsed, err := ParseDocumentFileWithContext(context.Background(), "invoice.png", pngHeader, DocumentParserOptions{
		VisionProvider: vision,
	})
	if err != nil {
		t.Fatalf("ParseDocumentFileWithContext(png) error = %v", err)
	}
	if !vision.called || imgParsed.ParserEngine != "vision_ocr" || !strings.Contains(imgParsed.Content, "¥880.00") {
		t.Fatalf("unexpected vision OCR result: %+v", imgParsed)
	}
	if len(vision.capturedMsg.Images) != 1 || !strings.HasPrefix(vision.capturedMsg.Images[0], "data:image/png;base64,") {
		t.Fatalf("expected PNG data URI sent to vision provider, got %+v", vision.capturedMsg.Images)
	}

	// 2. Scanned image-only PDF (no extractable text streams) -> falls back to Vision OCR!
	visionPDF := &stubVisionOCRProvider{reply: "# 扫描件合同\n甲方：星河科技\n有效期：3 年"}
	scannedPDF := []byte("%PDF-1.4\n1 0 obj << /Type /Catalog >> endobj\n%%EOF")
	pdfParsed, err := ParseDocumentFileWithContext(context.Background(), "contract_scan.pdf", scannedPDF, DocumentParserOptions{
		VisionProvider: visionPDF,
	})
	if err != nil {
		t.Fatalf("ParseDocumentFileWithContext(scanned pdf) error = %v", err)
	}
	if !visionPDF.called || pdfParsed.ParserEngine != "vision_ocr" || !strings.Contains(pdfParsed.Content, "星河科技") {
		t.Fatalf("unexpected scanned PDF vision OCR result: %+v", pdfParsed)
	}
	if len(visionPDF.capturedMsg.Images) != 1 || !strings.HasPrefix(visionPDF.capturedMsg.Images[0], "data:application/pdf;base64,") {
		t.Fatalf("expected PDF data URI sent to vision provider, got %+v", visionPDF.capturedMsg.Images)
	}
}
