package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
)

// StructuredChunk represents one structure-aware chunk produced from a document,
// preserving its heading hierarchy, optional Contextual Retrieval prefix,
// content hash (for chunk-level diff re-embedding), and segmented FTS tokens.
type StructuredChunk struct {
	Index         int
	HeadingPath   string
	ContextPrefix string
	Content       string
	EmbedText     string
	ContentHash   string
	SearchTokens  string
}

// ChunkingOptions controls Wave 3 structure-aware chunking and Contextual Retrieval.
type ChunkingOptions struct {
	Title               string
	TargetSize          int
	Overlap             int
	ContextualRetrieval bool
	// Optional chat provider for LLM-generated Contextual Retrieval blurbs;
	// when nil (or on error), a fast deterministic extractive summary is used.
	ContextProvider aiclient.Provider
}

var (
	mdHeadingRegex       = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*$`)
	zhSectionHeaderRegex = regexp.MustCompile(`^(第[一二三四五六七八九十百0-9]+[章节篇部条款]|[一二三四五六七八九十]+、|[0-9]+(\.[0-9]+){1,3}\s+)\s*(.+)$`)
)

type headingFrame struct {
	level int
	title string
}

type docBlock struct {
	headingPath string
	text        string
	isCode      bool
	isTable     bool
	tableHeader string
}

// SplitDocumentStructured splits a document using structure-aware boundaries:
//   - tracks Markdown (`#`..`######`) and numbered/Chinese section heading hierarchy
//   - keeps fenced code blocks intact whenever possible
//   - repeats Markdown table headers across split table chunks
//   - computes deterministic ContentHash and segmented SearchTokens per chunk
//   - optionally prepends Contextual Retrieval prefixes (Document + Section + Summary)
func SplitDocumentStructured(ctx context.Context, content string, opts ChunkingOptions) []StructuredChunk {
	targetSize, overlap := normalizeChunkParams(opts.TargetSize, opts.Overlap)
	normalized := strings.ReplaceAll(strings.TrimSpace(content), "\r\n", "\n")
	if normalized == "" {
		return nil
	}

	blocks := parseDocumentBlocks(normalized)
	if len(blocks) == 0 {
		return nil
	}

	docSummary := extractDocumentSummary(opts.Title, normalized, 180)
	type rawChunk struct {
		headingPath string
		content     string
	}
	var assembled []rawChunk

	var curBuf strings.Builder
	curHeading := ""
	flushCur := func() {
		txt := strings.TrimSpace(curBuf.String())
		if txt != "" {
			assembled = append(assembled, rawChunk{
				headingPath: curHeading,
				content:     txt,
			})
		}
		curBuf.Reset()
	}

	for _, blk := range blocks {
		blkText := strings.TrimSpace(blk.text)
		if blkText == "" {
			continue
		}
		// Start a fresh chunk when heading section changes and current chunk already has meaningful content.
		if curBuf.Len() > 0 && blk.headingPath != curHeading && utf8.RuneCountInString(curBuf.String()) >= targetSize/3 {
			flushCur()
		}
		if curBuf.Len() == 0 {
			curHeading = blk.headingPath
		}

		blkRunes := utf8.RuneCountInString(blkText)
		if blkRunes > targetSize {
			if curBuf.Len() > 0 {
				flushCur()
			}
			curHeading = blk.headingPath
			if blk.isTable && blk.tableHeader != "" {
				for _, tblPart := range splitTableBlock(blkText, blk.tableHeader, targetSize) {
					assembled = append(assembled, rawChunk{headingPath: blk.headingPath, content: tblPart})
				}
			} else if blk.isCode {
				for _, codePart := range splitLargeTextLines(blkText, targetSize, overlap) {
					assembled = append(assembled, rawChunk{headingPath: blk.headingPath, content: codePart})
				}
			} else {
				for _, part := range splitBySentencesOrRunes(blkText, targetSize, overlap) {
					assembled = append(assembled, rawChunk{headingPath: blk.headingPath, content: part})
				}
			}
			continue
		}

		candidateLen := utf8.RuneCountInString(curBuf.String()) + blkRunes + 2
		if curBuf.Len() > 0 && candidateLen > targetSize {
			prev := curBuf.String()
			flushCur()
			curHeading = blk.headingPath
			if overlap > 0 && !blk.isCode && !blk.isTable {
				tail := trailingRunesText(prev, overlap)
				if tail != "" {
					curBuf.WriteString(tail)
					curBuf.WriteString("\n\n")
				}
			}
		}
		if curBuf.Len() > 0 {
			curBuf.WriteString("\n\n")
		}
		curBuf.WriteString(blkText)
	}
	flushCur()

	result := make([]StructuredChunk, 0, len(assembled))
	title := strings.TrimSpace(opts.Title)
	for i, rc := range assembled {
		prefix := buildChunkContextPrefix(ctx, title, rc.headingPath, docSummary, rc.content, opts)
		embedText := rc.content
		if prefix != "" {
			embedText = prefix + "\n\n" + rc.content
		}
		searchText := rc.content
		if rc.headingPath != "" {
			searchText = rc.headingPath + " " + searchText
		}
		if title != "" {
			searchText = title + " " + searchText
		}
		result = append(result, StructuredChunk{
			Index:         i,
			HeadingPath:   truncateRunesSimple(rc.headingPath, 500),
			ContextPrefix: prefix,
			Content:       rc.content,
			EmbedText:     embedText,
			ContentHash:   hashChunkText(embedText),
			SearchTokens:  SegmentForFTS(searchText),
		})
	}
	return result
}

func parseDocumentBlocks(normalized string) []docBlock {
	lines := strings.Split(normalized, "\n")
	var stack []headingFrame
	var blocks []docBlock

	currentPath := func() string {
		if len(stack) == 0 {
			return ""
		}
		parts := make([]string, len(stack))
		for i, f := range stack {
			parts[i] = f.title
		}
		return strings.Join(parts, " > ")
	}
	pushHeading := func(level int, title string) {
		title = strings.TrimSpace(title)
		if title == "" {
			return
		}
		for len(stack) > 0 && stack[len(stack)-1].level >= level {
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, headingFrame{level: level, title: title})
	}

	var paraLines []string
	flushPara := func() {
		if len(paraLines) == 0 {
			return
		}
		txt := strings.TrimSpace(strings.Join(paraLines, "\n"))
		paraLines = paraLines[:0]
		if txt != "" {
			blocks = append(blocks, docBlock{
				headingPath: currentPath(),
				text:        txt,
			})
		}
	}

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		// Fenced code block: keep together as one block.
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			flushPara()
			fence := trimmed[:3]
			codeLines := []string{line}
			for i+1 < len(lines) {
				i++
				codeLines = append(codeLines, lines[i])
				if strings.HasPrefix(strings.TrimSpace(lines[i]), fence) {
					break
				}
			}
			blocks = append(blocks, docBlock{
				headingPath: currentPath(),
				text:        strings.Join(codeLines, "\n"),
				isCode:      true,
			})
			continue
		}

		// Markdown ATX heading.
		if m := mdHeadingRegex.FindStringSubmatch(trimmed); len(m) == 3 {
			flushPara()
			pushHeading(len(m[1]), m[2])
			// Keep the heading itself attached to the start of the following section text.
			paraLines = append(paraLines, trimmed)
			continue
		}

		// Numbered / Chinese chapter heading (short standalone line, not ending with sentence punctuation).
		if utf8.RuneCountInString(trimmed) > 0 && utf8.RuneCountInString(trimmed) <= 64 &&
			!strings.HasSuffix(trimmed, "。") && !strings.HasSuffix(trimmed, ".") &&
			zhSectionHeaderRegex.MatchString(trimmed) {
			flushPara()
			level := 2
			if strings.HasPrefix(trimmed, "第") && strings.Contains(trimmed, "章") {
				level = 1
			} else if strings.Count(strings.Fields(trimmed)[0], ".") >= 2 {
				level = 3
			}
			pushHeading(level, trimmed)
			paraLines = append(paraLines, trimmed)
			continue
		}

		// Markdown table detection: header row + separator row (`| --- | --- |`).
		if strings.Contains(trimmed, "|") && i+1 < len(lines) && isMarkdownTableSeparator(lines[i+1]) {
			flushPara()
			header := line + "\n" + lines[i+1]
			tableLines := []string{line, lines[i+1]}
			i++
			for i+1 < len(lines) {
				next := strings.TrimSpace(lines[i+1])
				if next == "" || !strings.Contains(next, "|") {
					break
				}
				i++
				tableLines = append(tableLines, lines[i])
			}
			blocks = append(blocks, docBlock{
				headingPath: currentPath(),
				text:        strings.Join(tableLines, "\n"),
				isTable:     true,
				tableHeader: header,
			})
			continue
		}

		if trimmed == "" {
			flushPara()
			continue
		}
		paraLines = append(paraLines, line)
	}
	flushPara()
	return blocks
}

func isMarkdownTableSeparator(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.Contains(trimmed, "|") || !strings.Contains(trimmed, "-") {
		return false
	}
	for _, r := range trimmed {
		if r != '|' && r != '-' && r != ':' && r != ' ' && r != '\t' {
			return false
		}
	}
	return true
}

func splitTableBlock(tableText, header string, targetSize int) []string {
	lines := strings.Split(tableText, "\n")
	if len(lines) <= 2 {
		return []string{tableText}
	}
	headerRunes := utf8.RuneCountInString(header)
	var out []string
	var cur strings.Builder
	cur.WriteString(header)
	rowCount := 0
	for _, row := range lines[2:] {
		rowRunes := utf8.RuneCountInString(row)
		if rowCount > 0 && utf8.RuneCountInString(cur.String())+rowRunes+1 > targetSize {
			out = append(out, cur.String())
			cur.Reset()
			cur.WriteString(header)
			rowCount = 0
		}
		cur.WriteString("\n")
		cur.WriteString(row)
		rowCount++
		if headerRunes+rowRunes > targetSize && rowCount == 1 {
			out = append(out, cur.String())
			cur.Reset()
			cur.WriteString(header)
			rowCount = 0
		}
	}
	if rowCount > 0 {
		out = append(out, cur.String())
	}
	return out
}

func splitLargeTextLines(text string, targetSize, overlap int) []string {
	lines := strings.Split(text, "\n")
	var out []string
	var cur strings.Builder
	for _, ln := range lines {
		if utf8.RuneCountInString(ln) > targetSize {
			if cur.Len() > 0 {
				out = append(out, strings.TrimSpace(cur.String()))
				cur.Reset()
			}
			out = append(out, splitByRunesHard(ln, targetSize, overlap)...)
			continue
		}
		if cur.Len() > 0 && utf8.RuneCountInString(cur.String())+utf8.RuneCountInString(ln)+1 > targetSize {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n")
		}
		cur.WriteString(ln)
	}
	if cur.Len() > 0 {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}

func splitBySentencesOrRunes(text string, targetSize, overlap int) []string {
	// Split on CJK/ASCII sentence terminators first so chunks never cut mid-sentence.
	runes := []rune(text)
	var sentences []string
	start := 0
	for i, r := range runes {
		if r == '。' || r == '！' || r == '？' || r == '\n' ||
			((r == '.' || r == '!' || r == '?') && (i+1 == len(runes) || runes[i+1] == ' ' || runes[i+1] == '\n')) {
			seg := strings.TrimSpace(string(runes[start : i+1]))
			if seg != "" {
				sentences = append(sentences, seg)
			}
			start = i + 1
		}
	}
	if start < len(runes) {
		if tail := strings.TrimSpace(string(runes[start:])); tail != "" {
			sentences = append(sentences, tail)
		}
	}
	if len(sentences) <= 1 {
		return splitByRunesHard(text, targetSize, overlap)
	}

	var out []string
	var cur strings.Builder
	for _, s := range sentences {
		sLen := utf8.RuneCountInString(s)
		if sLen > targetSize {
			if cur.Len() > 0 {
				out = append(out, strings.TrimSpace(cur.String()))
				cur.Reset()
			}
			out = append(out, splitByRunesHard(s, targetSize, overlap)...)
			continue
		}
		if cur.Len() > 0 && utf8.RuneCountInString(cur.String())+sLen+1 > targetSize {
			prev := cur.String()
			out = append(out, strings.TrimSpace(prev))
			cur.Reset()
			if overlap > 0 {
				if tail := trailingRunesText(prev, overlap); tail != "" {
					cur.WriteString(tail)
					cur.WriteString(" ")
				}
			}
		}
		if cur.Len() > 0 {
			cur.WriteString(" ")
		}
		cur.WriteString(s)
	}
	if cur.Len() > 0 {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}

func splitByRunesHard(text string, targetSize, overlap int) []string {
	runes := []rune(text)
	if len(runes) <= targetSize {
		return []string{strings.TrimSpace(text)}
	}
	step := targetSize - overlap
	if step <= 0 {
		step = targetSize
	}
	var out []string
	for start := 0; start < len(runes); start += step {
		end := start + targetSize
		if end > len(runes) {
			end = len(runes)
		}
		if part := strings.TrimSpace(string(runes[start:end])); part != "" {
			out = append(out, part)
		}
		if end == len(runes) {
			break
		}
	}
	return out
}

func trailingRunesText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	return strings.TrimSpace(string(runes[len(runes)-maxRunes:]))
}

func extractDocumentSummary(title, content string, maxRunes int) string {
	lines := strings.Split(content, "\n")
	var parts []string
	total := 0
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "```") || isMarkdownTableSeparator(t) {
			continue
		}
		t = strings.TrimLeft(t, "# ")
		if t == "" {
			continue
		}
		parts = append(parts, t)
		total += utf8.RuneCountInString(t)
		if total >= maxRunes {
			break
		}
	}
	summary := strings.Join(parts, " ")
	if title != "" && strings.HasPrefix(summary, title) {
		summary = strings.TrimSpace(strings.TrimPrefix(summary, title))
	}
	return truncateRunesSimple(summary, maxRunes)
}

func buildChunkContextPrefix(
	ctx context.Context,
	title, headingPath, docSummary, chunkContent string,
	opts ChunkingOptions,
) string {
	// Always build deterministic structural context when heading or contextual retrieval is enabled.
	var parts []string
	if title != "" {
		parts = append(parts, "文档："+title)
	}
	if headingPath != "" {
		parts = append(parts, "章节："+headingPath)
	}

	if opts.ContextualRetrieval {
		if opts.ContextProvider != nil && ctx != nil && ctx.Err() == nil {
			if llmCtx := generateLLMChunkContext(ctx, opts.ContextProvider, title, headingPath, docSummary, chunkContent); llmCtx != "" {
				parts = append(parts, "背景："+llmCtx)
				return "[" + strings.Join(parts, " | ") + "]"
			}
		}
		if docSummary != "" {
			parts = append(parts, "摘要："+docSummary)
		}
	}

	if len(parts) == 0 {
		return ""
	}
	return "[" + strings.Join(parts, " | ") + "]"
}

func generateLLMChunkContext(ctx context.Context, provider aiclient.Provider, title, headingPath, docSummary, chunk string) string {
	prompt := fmt.Sprintf(
		"请用1句简洁中文（不超过60字）概括以下片段在文档中的位置与主题，用于改善检索召回。只输出概括本身，不要前缀。\n文档标题：%s\n章节路径：%s\n文档概要：%s\n片段内容：\n%s",
		title, headingPath, docSummary, truncateRunesSimple(chunk, 800),
	)
	var b strings.Builder
	err := provider.Chat(ctx, []aiclient.ChatMessage{
		{Role: aiclient.RoleSystem, Content: "你是知识库索引摘要助手，只输出简短一句上下文说明。"},
		{Role: aiclient.RoleUser, Content: prompt},
	}, func(d aiclient.ChatDelta) error {
		if !d.Done && d.Content != "" {
			b.WriteString(d.Content)
		}
		return nil
	})
	if err != nil {
		return ""
	}
	return truncateRunesSimple(strings.Join(strings.Fields(strings.TrimSpace(b.String())), " "), 120)
}

func hashChunkText(text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return hex.EncodeToString(sum[:])
}

func truncateRunesSimple(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max])
}
