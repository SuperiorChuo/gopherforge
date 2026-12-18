package ai

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/csv"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

const (
	// MaxUploadedDocumentBytes caps uploaded knowledge-base files at 10 MiB.
	MaxUploadedDocumentBytes = 10 << 20
	// MaxFetchedURLBytes caps fetched web pages at 2 MiB.
	MaxFetchedURLBytes = 2 << 20
	// MaxExtractedDocChars bounds extracted plain text size to keep embedding safe.
	MaxExtractedDocChars = 400_000
)

var (
	ErrUnsupportedFileType = errors.New("unsupported file type (supported: pdf, docx, md, txt, csv, html, json, yaml)")
	ErrEmptyExtractedText  = errors.New("could not extract readable text from document")
)

// ParsedDocument holds the extracted title, normalized UTF-8 text, and parser
// engine attribution ("builtin" | "sidecar" | "vision_ocr") from an uploaded
// file or fetched web page.
type ParsedDocument struct {
	Title        string
	Content      string
	ParserEngine string
}

// ParseDocumentFile extracts readable UTF-8 text from an uploaded file based on
// its filename extension (and content sniff fallback). Pure Go, zero CGO.
func ParseDocumentFile(filename string, data []byte) (*ParsedDocument, error) {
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

	var (
		title   = baseTitle
		content string
		err     error
	)

	switch ext {
	case ".txt", ".md", ".markdown", ".json", ".yaml", ".yml", ".log", ".xml", ".sql", ".go", ".ts", ".tsx", ".js", ".py", ".sh", ".ini", ".toml":
		content = normalizeExtractedText(string(data))
	case ".csv":
		content, err = extractCSVText(data)
	case ".html", ".htm":
		var htmlTitle string
		htmlTitle, content = extractHTMLText(string(data))
		if htmlTitle != "" {
			title = htmlTitle
		}
	case ".docx":
		content, err = extractDOCXText(data)
	case ".pdf":
		content, err = extractPDFText(data)
	default:
		// Sniff PDF or plain UTF-8 text when extension is omitted.
		if bytes.HasPrefix(data, []byte("%PDF-")) {
			content, err = extractPDFText(data)
		} else if ext == "" && utf8.Valid(data) {
			content = normalizeExtractedText(string(data))
		} else {
			return nil, fmt.Errorf("%w: %s", ErrUnsupportedFileType, ext)
		}
	}
	if err != nil {
		return nil, err
	}

	content = truncateExtractedChars(normalizeExtractedText(content), MaxExtractedDocChars)
	if content == "" {
		return nil, ErrEmptyExtractedText
	}
	return &ParsedDocument{Title: title, Content: content}, nil
}

// FetchURLDocument fetches a public HTTP/HTTPS document with SSRF protection
// via webhookx (private/loopback/metadata IPs blocked on initial request and on
// up to 3 validated redirects) and extracts clean text.
func FetchURLDocument(ctx context.Context, rawURL string, policy webhookx.Policy) (*ParsedDocument, error) {
	currentURL := strings.TrimSpace(rawURL)
	u, err := webhookx.ValidateEndpoint(ctx, currentURL, policy)
	if err != nil {
		return nil, err
	}

	client := webhookx.NewClient(policy, 15*time.Second)
	var resp *http.Response
	for hop := 0; hop < 4; hop++ {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if reqErr != nil {
			return nil, reqErr
		}
		req.Header.Set("User-Agent", "GopherForge-KB-Ingest/2.0 (+https://github.com/SuperiorChuo/gopherforge)")
		req.Header.Set("Accept", "text/html, text/markdown, text/plain, application/json;q=0.9, */*;q=0.1")

		resp, err = client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("fetch url failed: %w", err)
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			loc := strings.TrimSpace(resp.Header.Get("Location"))
			_ = resp.Body.Close()
			if loc == "" {
				return nil, fmt.Errorf("redirect without location header")
			}
			nextURL, parseErr := u.Parse(loc)
			if parseErr != nil {
				return nil, fmt.Errorf("invalid redirect url: %w", parseErr)
			}
			validated, valErr := webhookx.ValidateEndpoint(ctx, nextURL.String(), policy)
			if valErr != nil {
				return nil, valErr
			}
			u = validated
			continue
		}
		break
	}
	if resp == nil {
		return nil, fmt.Errorf("too many redirects")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("remote server returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxFetchedURLBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read url body: %w", err)
	}
	if len(body) > MaxFetchedURLBytes {
		body = body[:MaxFetchedURLBytes]
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	title := defaultTitleFromURL(u)
	var text string

	switch {
	case strings.Contains(contentType, "application/pdf") || bytes.HasPrefix(body, []byte("%PDF-")):
		text, err = extractPDFText(body)
		if err != nil {
			return nil, err
		}
	case strings.Contains(contentType, "text/html") || looksLikeHTML(body):
		htmlTitle, htmlBody := extractHTMLText(string(body))
		if htmlTitle != "" {
			title = htmlTitle
		}
		text = htmlBody
	case strings.Contains(contentType, "text/csv"):
		text, err = extractCSVText(body)
		if err != nil {
			return nil, err
		}
	default:
		text = normalizeExtractedText(string(body))
	}

	text = truncateExtractedChars(normalizeExtractedText(text), MaxExtractedDocChars)
	if text == "" {
		return nil, ErrEmptyExtractedText
	}
	return &ParsedDocument{Title: title, Content: text}, nil
}

func defaultTitleFromURL(u *url.URL) string {
	if u == nil {
		return "Web Document"
	}
	p := strings.Trim(u.Path, "/")
	if p == "" {
		return u.Hostname()
	}
	parts := strings.Split(p, "/")
	last := strings.TrimSpace(parts[len(parts)-1])
	if last == "" {
		return u.Hostname()
	}
	return u.Hostname() + " · " + last
}

func looksLikeHTML(data []byte) bool {
	head := strings.ToLower(strings.TrimSpace(string(data[:minInt(len(data), 512)])))
	return strings.HasPrefix(head, "<!doctype html") || strings.Contains(head, "<html") || strings.Contains(head, "<body")
}

func extractCSVText(data []byte) (string, error) {
	// Strip UTF-8 BOM if present.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return "", fmt.Errorf("parse csv: %w", err)
	}
	if len(rows) == 0 {
		return "", ErrEmptyExtractedText
	}

	headers := rows[0]
	var b strings.Builder
	for rowIdx, row := range rows {
		if rowIdx == 0 && len(rows) > 1 {
			continue
		}
		var cols []string
		for colIdx, val := range row {
			val = strings.TrimSpace(val)
			if val == "" {
				continue
			}
			if rowIdx > 0 && colIdx < len(headers) && strings.TrimSpace(headers[colIdx]) != "" {
				cols = append(cols, strings.TrimSpace(headers[colIdx])+": "+val)
			} else {
				cols = append(cols, val)
			}
		}
		if len(cols) > 0 {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(strings.Join(cols, " | "))
		}
	}
	return b.String(), nil
}

var (
	reHTMLTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reHTMLStrip   = regexp.MustCompile(`(?is)<(script|style|noscript|svg|iframe|head)[^>]*>.*?</(script|style|noscript|svg|iframe|head)>`)
	reHTMLBlocks  = regexp.MustCompile(`(?i)</?(p|div|section|article|main|header|footer|li|tr|br|hr|h[1-6]|blockquote|pre)[^>]*>`)
	reHTMLTags    = regexp.MustCompile(`(?s)<[^>]+>`)
	reHTMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
)

func extractHTMLText(raw string) (string, string) {
	title := ""
	if m := reHTMLTitle.FindStringSubmatch(raw); len(m) >= 2 {
		title = strings.Join(strings.Fields(html.UnescapeString(reHTMLTags.ReplaceAllString(m[1], ""))), " ")
	}
	cleaned := reHTMLComment.ReplaceAllString(raw, " ")
	cleaned = reHTMLStrip.ReplaceAllString(cleaned, " ")
	cleaned = reHTMLBlocks.ReplaceAllString(cleaned, "\n\n")
	cleaned = reHTMLTags.ReplaceAllString(cleaned, " ")
	cleaned = html.UnescapeString(cleaned)
	return title, normalizeExtractedText(cleaned)
}

func extractDOCXText(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("invalid docx archive: %w", err)
	}

	var paragraphs []string
	readXML := func(f *zip.File) error {
		rc, openErr := f.Open()
		if openErr != nil {
			return openErr
		}
		defer rc.Close()

		dec := xml.NewDecoder(rc)
		var para strings.Builder
		flushPara := func() {
			s := strings.TrimSpace(para.String())
			if s != "" {
				paragraphs = append(paragraphs, s)
			}
			para.Reset()
		}
		for {
			tok, tokErr := dec.Token()
			if errors.Is(tokErr, io.EOF) {
				break
			}
			if tokErr != nil {
				return tokErr
			}
			switch elem := tok.(type) {
			case xml.StartElement:
				switch elem.Name.Local {
				case "t":
					var text string
					if err := dec.DecodeElement(&text, &elem); err == nil {
						para.WriteString(text)
					}
				case "tab":
					para.WriteString("\t")
				case "br", "cr":
					para.WriteString("\n")
				}
			case xml.EndElement:
				if elem.Name.Local == "p" || elem.Name.Local == "tr" {
					flushPara()
				}
			}
		}
		flushPara()
		return nil
	}

	foundDoc := false
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			foundDoc = true
			if err := readXML(f); err != nil {
				return "", fmt.Errorf("parse docx xml: %w", err)
			}
		}
	}
	if !foundDoc {
		return "", fmt.Errorf("docx missing word/document.xml")
	}
	return strings.Join(paragraphs, "\n\n"), nil
}

// extractPDFText is a pure-Go PDF text extractor that scans raw and
// FlateDecode-compressed content streams for BT..ET text operators (Tj, TJ, ', ").
func extractPDFText(data []byte) (string, error) {
	if !bytes.Contains(data[:minInt(len(data), 1024)], []byte("%PDF-")) {
		return "", fmt.Errorf("invalid pdf header")
	}

	var parts []string
	offset := 0
	for {
		streamIdx := bytes.Index(data[offset:], []byte("stream"))
		if streamIdx < 0 {
			break
		}
		streamStart := offset + streamIdx + len("stream")
		// PDF spec: stream keyword followed by \r\n or \n.
		if streamStart < len(data) && data[streamStart] == '\r' {
			streamStart++
		}
		if streamStart < len(data) && data[streamStart] == '\n' {
			streamStart++
		} else {
			offset = streamStart
			continue
		}

		endIdx := bytes.Index(data[streamStart:], []byte("endstream"))
		if endIdx < 0 {
			break
		}
		rawStream := bytes.TrimRight(data[streamStart:streamStart+endIdx], "\r\n")
		offset = streamStart + endIdx + len("endstream")

		// Look back up to 256 bytes for the stream dictionary to detect FlateDecode.
		dictStart := streamStart - 256
		if dictStart < 0 {
			dictStart = 0
		}
		dictHeader := data[dictStart:streamStart]

		content := rawStream
		if bytes.Contains(dictHeader, []byte("FlateDecode")) {
			if zr, zerr := zlib.NewReader(bytes.NewReader(rawStream)); zerr == nil {
				decompressed, rerr := io.ReadAll(io.LimitReader(zr, 4<<20))
				_ = zr.Close()
				if rerr == nil && len(decompressed) > 0 {
					content = decompressed
				}
			}
		}

		if extracted := extractPDFContentStreamText(content); extracted != "" {
			parts = append(parts, extracted)
		}
	}

	// Fallback: also inspect top-level data in case text operators sit outside FlateDecode.
	if len(parts) == 0 {
		if extracted := extractPDFContentStreamText(data); extracted != "" {
			parts = append(parts, extracted)
		}
	}

	result := normalizeExtractedText(strings.Join(parts, "\n\n"))
	if result == "" {
		return "", fmt.Errorf("%w (scanned/image-only or custom-encoded PDF is not supported without OCR)", ErrEmptyExtractedText)
	}
	return result, nil
}

func extractPDFContentStreamText(stream []byte) string {
	if !bytes.Contains(stream, []byte("BT")) {
		return ""
	}
	var out strings.Builder
	i := 0
	n := len(stream)
	inBT := false
	for i < n {
		if !inBT {
			idx := bytes.Index(stream[i:], []byte("BT"))
			if idx < 0 {
				break
			}
			pos := i + idx
			beforeOK := pos == 0 || isPDFDelimiter(stream[pos-1])
			afterOK := pos+2 >= n || isPDFDelimiter(stream[pos+2])
			i = pos + 2
			if beforeOK && afterOK {
				inBT = true
			}
			continue
		}

		// Inside BT..ET block.
		if stream[i] == 'E' && i+1 < n && stream[i+1] == 'T' &&
			(i == 0 || isPDFDelimiter(stream[i-1])) &&
			(i+2 >= n || isPDFDelimiter(stream[i+2])) {
			inBT = false
			out.WriteString("\n")
			i += 2
			continue
		}

		switch stream[i] {
		case '(':
			lit, nextIdx := readPDFLiteralString(stream, i)
			i = nextIdx
			if lit != "" {
				out.WriteString(lit)
			}
		case '<':
			if i+1 < n && stream[i+1] == '<' {
				i += 2
				continue
			}
			hexStr, nextIdx := readPDFHexString(stream, i)
			i = nextIdx
			if hexStr != "" {
				out.WriteString(hexStr)
			}
		case '[':
			// TJ array: collect strings and add spaces on large negative kerning.
			arrText, nextIdx := readPDFTJArray(stream, i)
			i = nextIdx
			if arrText != "" {
				out.WriteString(arrText)
			}
		case 'T':
			if i+1 < n && (stream[i+1] == 'd' || stream[i+1] == 'D' || stream[i+1] == '*') {
				out.WriteString("\n")
				i += 2
				continue
			}
			i++
		default:
			i++
		}
	}
	return strings.TrimSpace(out.String())
}

func isPDFDelimiter(b byte) bool {
	return b == ' ' || b == '\n' || b == '\r' || b == '\t' || b == '\f' ||
		b == '(' || b == ')' || b == '<' || b == '>' || b == '[' || b == ']' || b == '/'
}

func readPDFLiteralString(data []byte, start int) (string, int) {
	var buf bytes.Buffer
	depth := 0
	i := start
	for i < len(data) {
		ch := data[i]
		if ch == '(' {
			if depth > 0 {
				buf.WriteByte('(')
			}
			depth++
			i++
			continue
		}
		if ch == ')' {
			depth--
			i++
			if depth <= 0 {
				break
			}
			buf.WriteByte(')')
			continue
		}
		if ch == '\\' && i+1 < len(data) {
			i++
			esc := data[i]
			switch esc {
			case 'n':
				buf.WriteByte('\n')
			case 'r':
				buf.WriteByte('\r')
			case 't':
				buf.WriteByte('\t')
			case 'b':
				buf.WriteByte('\b')
			case 'f':
				buf.WriteByte('\f')
			case '(', ')', '\\':
				buf.WriteByte(esc)
			case '\r':
				if i+1 < len(data) && data[i+1] == '\n' {
					i++
				}
			case '\n':
				// line continuation
			default:
				if esc >= '0' && esc <= '7' {
					end := i + 1
					for end < len(data) && end < i+3 && data[end] >= '0' && data[end] <= '7' {
						end++
					}
					if val, err := strconv.ParseUint(string(data[i:end]), 8, 8); err == nil {
						buf.WriteByte(byte(val))
					}
					i = end - 1
				} else {
					buf.WriteByte(esc)
				}
			}
			i++
			continue
		}
		buf.WriteByte(ch)
		i++
	}
	return decodePDFStringBytes(buf.Bytes()), i
}

func readPDFHexString(data []byte, start int) (string, int) {
	end := bytes.IndexByte(data[start+1:], '>')
	if end < 0 {
		return "", len(data)
	}
	rawHex := strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			return r
		}
		return -1
	}, string(data[start+1:start+1+end]))
	if len(rawHex)%2 == 1 {
		rawHex += "0"
	}
	decoded, err := hex.DecodeString(rawHex)
	if err != nil {
		return "", start + 2 + end
	}
	return decodePDFStringBytes(decoded), start + 2 + end
}

func readPDFTJArray(data []byte, start int) (string, int) {
	var out strings.Builder
	i := start + 1
	for i < len(data) && data[i] != ']' {
		switch data[i] {
		case '(':
			s, next := readPDFLiteralString(data, i)
			out.WriteString(s)
			i = next
		case '<':
			s, next := readPDFHexString(data, i)
			out.WriteString(s)
			i = next
		case '-':
			// Negative kerning > 120 usually indicates a word space in TJ arrays.
			j := i + 1
			for j < len(data) && ((data[j] >= '0' && data[j] <= '9') || data[j] == '.') {
				j++
			}
			if val, err := strconv.ParseFloat(string(data[i:j]), 64); err == nil && val < -120 {
				out.WriteByte(' ')
			}
			i = j
		default:
			i++
		}
	}
	if i < len(data) && data[i] == ']' {
		i++
	}
	return out.String(), i
}

func decodePDFStringBytes(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	// UTF-16BE BOM (FE FF)
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		u16 := make([]uint16, 0, (len(raw)-2)/2)
		for i := 2; i+1 < len(raw); i += 2 {
			u16 = append(u16, uint16(raw[i])<<8|uint16(raw[i+1]))
		}
		return string(utf16.Decode(u16))
	}
	if utf8.Valid(raw) {
		// Filter out binary control noise.
		var b strings.Builder
		for _, r := range string(raw) {
			if r == '\n' || r == '\r' || r == '\t' || r >= 32 {
				b.WriteRune(r)
			}
		}
		return b.String()
	}
	// Fallback Latin-1 printable characters.
	var b strings.Builder
	for _, ch := range raw {
		if ch == '\n' || ch == '\r' || ch == '\t' || (ch >= 32 && ch <= 126) || ch >= 160 {
			b.WriteRune(rune(ch))
		}
	}
	return b.String()
}

func normalizeExtractedText(s string) string {
	s = strings.TrimPrefix(s, "\uFEFF")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	var out []string
	blankRun := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			blankRun++
			if blankRun == 1 && len(out) > 0 {
				out = append(out, "")
			}
			continue
		}
		blankRun = 0
		out = append(out, trimmed)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func truncateExtractedChars(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
