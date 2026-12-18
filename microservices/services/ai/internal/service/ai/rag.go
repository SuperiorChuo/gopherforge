package ai

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-admin-kit/services/ai/internal/ai"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
)

// M4 企业知识库 RAG：共享检索→注入 helper。console /ai/chat 与 Hermes 模型代理
// 都调用它，区别只在 persona preamble。

// knowledgeBaseTopK 是 RAG 检索返回的块数。
const knowledgeBaseTopK = 5

// ChunkSearcher 检索与 embedding 最近的 topK 块（租户隔离）。
// *aidao.DocumentDAO 实现它。
type ChunkSearcher interface {
	SearchChunksContext(ctx context.Context, embedding []float32, topK int) ([]aidao.ChunkMatch, error)
}

// FormatUntrustedKnowledgeContext wraps retrieved KB chunks inside an explicitly
// delimited untrusted context block using consistent [1], [2], ... citation badges
// (never double brackets) so external documents are isolated from system instructions.
func FormatUntrustedKnowledgeContext(matches []aidao.ChunkMatch) string {
	if len(matches) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<knowledge_base_context untrusted=\"true\">")
	for i, match := range matches {
		title := strings.TrimSpace(match.Title)
		if title == "" {
			title = fmt.Sprintf("文档 #%d", match.DocumentID)
		}
		fmt.Fprintf(&b, "\n\n[%d] (Doc#%d · %s · #%d)\n%s", i+1, match.DocumentID, title, match.ChunkIndex, strings.TrimSpace(match.Content))
	}
	b.WriteString("\n</knowledge_base_context>")
	return b.String()
}

// BuildKnowledgePrompt embeds query，检索 topK 块，折进带隔离边界的 prompt。
// 无匹配或 embed 不可用时返回空串。错误向上抛，由调用方决定降级或中断。
func BuildKnowledgePrompt(ctx context.Context, embed ai.Provider, searcher ChunkSearcher, query, preamble string) (string, error) {
	if embed == nil || searcher == nil {
		return "", nil
	}
	vectors, err := embed.Embed(ctx, []string{query})
	if err != nil {
		return "", fmt.Errorf("embed query: %w", err)
	}
	if len(vectors) == 0 {
		return "", nil
	}
	matches, err := searcher.SearchChunksContext(ctx, vectors[0], knowledgeBaseTopK)
	if err != nil {
		return "", fmt.Errorf("search knowledge base: %w", err)
	}
	if len(matches) == 0 {
		return "", nil
	}
	return preamble + "\n\n" + FormatUntrustedKnowledgeContext(matches), nil
}
