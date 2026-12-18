package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

const (
	minNativePDFExtractRunes = 40
	maxVisionOCRBytes        = 4 << 20 // 4 MiB cap for inline base64 data URI
)

// DocumentParserOptions configures external layout-preserving sidecar parsing
// (e.g. Docling / MinerU / Unstructured) and Vision-model OCR fallback.
type DocumentParserOptions struct {
	SidecarURL     string
	SidecarToken   string
	Policy         *webhookx.Policy
	VisionProvider aiclient.Provider
	ModelRouter    *ModelRouter
}

// ParseDocumentFileWithContext parses uploaded documents with Wave 3 tiered
// extraction:
//  1. External parser sidecar (AI_DOC_PARSER_URL) for PDF / Office / Images
//  2. Built-in zero-CGO Go parser for PDF / DOCX / Markdown / CSV / HTML / Text
//  3. Vision LLM OCR fallback for raster images or scanned/image-only PDFs
func ParseDocumentFileWithContext(
	ctx context.Context,
	filename string,
	data []byte,
	opts DocumentParserOptions,
) (*ParsedDocument, error) {
	if len(data) == 0 {
		return nil, ErrEmptyExtractedText
	}
	if len(data) > MaxUploadedDocumentBytes {
		return nil, fmt.Errorf("file size exceeds limit (%d MiB)", MaxUploadedDocumentBytes/(1<<20))
	}

	ext := strings.ToLower(strings.TrimSpace(filepath.Ext(filename)))
	baseTitle := strings.TrimSpace(strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename)))
	if baseTitle == "" {
		baseTitle = "Untitled Document"
	}

	sidecarURL := strings.TrimSpace(opts.SidecarURL)
	if sidecarURL == "" {
		sidecarURL = strings.TrimSpace(os.Getenv("AI_DOC_PARSER_URL"))
	}
	sidecarToken := strings.TrimSpace(opts.SidecarToken)
	if sidecarToken == "" {
		sidecarToken = strings.TrimSpace(os.Getenv("AI_DOC_PARSER_TOKEN"))
	}

	// Stage 1: External parser sidecar for rich layout formats (PDF, Office, images).
	if sidecarURL != "" && isSidecarEligibleExt(ext, data) {
		policy := webhookx.Policy{
			AllowHTTP:    true,
			AllowPrivate: strings.EqualFold(strings.TrimSpace(os.Getenv("AI_DOC_PARSER_ALLOW_PRIVATE")), "true"),
		}
		if opts.Policy != nil {
			policy = *opts.Policy
		}
		if parsed, err := callDocumentParserSidecar(ctx, sidecarURL, sidecarToken, filename, baseTitle, data, policy); err == nil && parsed != nil && strings.TrimSpace(parsed.Content) != "" {
			return parsed, nil
		}
	}

	// Stage 2: Built-in pure-Go parser for non-image formats.
	if !isRasterImageExt(ext) {
		parsed, err := ParseDocumentFile(filename, data)
		if err == nil && parsed != nil {
			isPDF := ext == ".pdf" || bytes.HasPrefix(data, []byte("%PDF-"))
			if !isPDF || utf8.RuneCountInString(strings.TrimSpace(parsed.Content)) >= minNativePDFExtractRunes {
				parsed.ParserEngine = "builtin"
				return parsed, nil
			}
			// Scanned PDF yielded minimal text: attempt Vision OCR fallback before returning tiny text.
			if ocrDoc, ocrErr := extractViaVisionOCR(ctx, filename, baseTitle, ext, data, opts); ocrErr == nil && ocrDoc != nil {
				return ocrDoc, nil
			}
			parsed.ParserEngine = "builtin"
			return parsed, nil
		}
		// Pure-Go PDF parser failed on scanned/encrypted-font PDF: try Vision OCR fallback.
		if ext == ".pdf" || bytes.HasPrefix(data, []byte("%PDF-")) {
			if ocrDoc, ocrErr := extractViaVisionOCR(ctx, filename, baseTitle, ext, data, opts); ocrErr == nil && ocrDoc != nil {
				return ocrDoc, nil
			}
		}
		return nil, err
	}

	// Stage 3: Raster images (.png/.jpg/.jpeg/.webp) -> Vision model OCR.
	ocrDoc, ocrErr := extractViaVisionOCR(ctx, filename, baseTitle, ext, data, opts)
	if ocrErr != nil {
		return nil, ocrErr
	}
	return ocrDoc, nil
}

func isSidecarEligibleExt(ext string, data []byte) bool {
	switch ext {
	case ".pdf", ".docx", ".pptx", ".xlsx", ".png", ".jpg", ".jpeg", ".webp":
		return true
	default:
		return bytes.HasPrefix(data, []byte("%PDF-"))
	}
}

func isRasterImageExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp":
		return true
	default:
		return false
	}
}

func mimeForOCR(ext string, data []byte) string {
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".pdf":
		return "application/pdf"
	default:
		if bytes.HasPrefix(data, []byte("%PDF-")) {
			return "application/pdf"
		}
		return http.DetectContentType(data)
	}
}

func callDocumentParserSidecar(
	ctx context.Context,
	sidecarURL, token, filename, baseTitle string,
	data []byte,
	policy webhookx.Policy,
) (*ParsedDocument, error) {
	if _, err := webhookx.ValidateEndpoint(ctx, sidecarURL, policy); err != nil {
		return nil, err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filepath.Base(filename))
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sidecarURL, &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json, text/markdown, text/plain")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	client := webhookx.NewClient(policy, 45*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("parser sidecar HTTP %d", resp.StatusCode)
	}

	title := baseTitle
	content := ""
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/json") || (len(respBytes) > 0 && bytes.TrimSpace(respBytes)[0] == '{') {
		var parsed struct {
			Title    string `json:"title"`
			Markdown string `json:"markdown"`
			Content  string `json:"content"`
			Text     string `json:"text"`
			Document *struct {
				MDContent string `json:"md_content"`
			} `json:"document"`
		}
		if err := json.Unmarshal(respBytes, &parsed); err == nil {
			if strings.TrimSpace(parsed.Title) != "" {
				title = strings.TrimSpace(parsed.Title)
			}
			switch {
			case strings.TrimSpace(parsed.Markdown) != "":
				content = parsed.Markdown
			case strings.TrimSpace(parsed.Content) != "":
				content = parsed.Content
			case strings.TrimSpace(parsed.Text) != "":
				content = parsed.Text
			case parsed.Document != nil && strings.TrimSpace(parsed.Document.MDContent) != "":
				content = parsed.Document.MDContent
			}
		}
	} else {
		content = string(respBytes)
	}

	content = truncateExtractedChars(normalizeExtractedText(content), MaxExtractedDocChars)
	if content == "" {
		return nil, ErrEmptyExtractedText
	}
	return &ParsedDocument{
		Title:        title,
		Content:      content,
		ParserEngine: "sidecar",
	}, nil
}

func extractViaVisionOCR(
	ctx context.Context,
	filename, baseTitle, ext string,
	data []byte,
	opts DocumentParserOptions,
) (*ParsedDocument, error) {
	if len(data) > maxVisionOCRBytes {
		return nil, fmt.Errorf("document exceeds %d MiB vision OCR limit", maxVisionOCRBytes/(1<<20))
	}
	provider := opts.VisionProvider
	if provider == nil && opts.ModelRouter != nil {
		if resolved, _, err := opts.ModelRouter.ResolveProvider(ctx, 0, "", localmodel.AIOperationChat); err == nil && resolved != nil {
			provider = resolved
		}
	}
	if provider == nil {
		return nil, fmt.Errorf("%w: vision OCR provider not configured", ErrEmptyExtractedText)
	}
	mime := mimeForOCR(ext, data)
	dataURI := fmt.Sprintf("data:%s;base64,%s", mime, base64.StdEncoding.EncodeToString(data))

	var b strings.Builder
	err := provider.Chat(ctx, []aiclient.ChatMessage{
		{
			Role:    aiclient.RoleSystem,
			Content: "你是高精度文档 OCR 与版面还原助手。请将附件中的文字、标题层级与表格忠实转写为干净的 Markdown 文本；不要编造内容，也不要输出多余寒暄。",
		},
		{
			Role:    aiclient.RoleUser,
			Content: fmt.Sprintf("请识别并转写文件《%s》中的全部可读内容为 Markdown：", filepath.Base(filename)),
			Images:  []string{dataURI},
		},
	}, func(delta aiclient.ChatDelta) error {
		if !delta.Done && delta.Content != "" {
			b.WriteString(delta.Content)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("vision OCR failed: %w", err)
	}
	content := truncateExtractedChars(normalizeExtractedText(b.String()), MaxExtractedDocChars)
	if content == "" {
		return nil, ErrEmptyExtractedText
	}
	return &ParsedDocument{
		Title:        baseTitle,
		Content:      content,
		ParserEngine: "vision_ocr",
	}, nil
}
