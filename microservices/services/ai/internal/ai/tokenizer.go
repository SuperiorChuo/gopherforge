package ai

import (
	"math"
	"strings"
	"unicode"
)

const (
	// Conservative per-image token estimate matching low/medium vision budgets.
	estimatedTokensPerImage   = 256
	estimatedTokensPerMessage = 4
)

// EstimateTextTokens estimates token count for arbitrary UTF-8 text without an
// external tokenizer dependency. CJK/Hangul/Kana runes average ~0.7 tokens per
// character across cl100k/o200k/Claude/Gemini tokenizers, while ASCII/Latin
// averages ~4 bytes per token. Always returns >= 1 for non-empty strings.
func EstimateTextTokens(text string) int {
	if strings.TrimSpace(text) == "" {
		return 0
	}
	var cjkRunes, otherBytes int
	for _, r := range text {
		if unicode.Is(unicode.Han, r) ||
			unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) ||
			unicode.Is(unicode.Hangul, r) {
			cjkRunes++
		} else {
			otherBytes += len(string(r))
		}
	}
	est := int(math.Ceil(float64(cjkRunes)*0.7)) + int(math.Ceil(float64(otherBytes)/4.0))
	if est < 1 {
		return 1
	}
	return est
}

// EstimateMessagesTokens estimates prompt tokens for a slice of ChatMessages.
func EstimateMessagesTokens(msgs []ChatMessage) int {
	if len(msgs) == 0 {
		return 0
	}
	total := 3 // conversation priming
	for _, m := range msgs {
		total += estimatedTokensPerMessage
		total += EstimateTextTokens(m.Content)
		total += EstimateTextTokens(m.Reasoning)
		total += len(m.Images) * estimatedTokensPerImage
		for _, p := range m.Parts {
			total += estimateContentPartTokens(p)
		}
	}
	return total
}

// EstimateToolRequestTokens estimates prompt tokens for a ToolChatRequest
// including messages, tool calls, multimodal parts, and tool JSON schemas.
func EstimateToolRequestTokens(req ToolChatRequest) int {
	total := 3
	for _, m := range req.Messages {
		total += estimatedTokensPerMessage
		total += EstimateTextTokens(m.Content)
		total += EstimateTextTokens(m.Reasoning)
		total += len(m.Images) * estimatedTokensPerImage
		for _, p := range m.Parts {
			total += estimateContentPartTokens(p)
		}
		for _, tc := range m.ToolCalls {
			total += 6 + EstimateTextTokens(tc.Name) + EstimateTextTokens(string(tc.Arguments))
		}
	}
	for _, t := range req.Tools {
		total += 12 + EstimateTextTokens(t.Name) + EstimateTextTokens(t.Description) + EstimateTextTokens(string(t.InputSchema))
	}
	return total
}

// EstimateEmbeddingTokens estimates total prompt tokens for batch embeddings.
func EstimateEmbeddingTokens(texts []string) int {
	total := 0
	for _, text := range texts {
		total += EstimateTextTokens(text)
	}
	return total
}

func estimateContentPartTokens(p ContentPart) int {
	switch p.Type {
	case ContentPartImageURL:
		return estimatedTokensPerImage
	case ContentPartReasoning:
		return EstimateTextTokens(p.Reasoning)
	default:
		return EstimateTextTokens(p.Text)
	}
}
