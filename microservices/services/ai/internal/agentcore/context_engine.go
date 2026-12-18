package agentcore

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode"
)

const (
	compactionTriggerRatio  = 0.75
	compactionKeepTailMsgs  = 4
	maxCompactionsPerRun    = 8
	maxCompactionSummaryLen = 8 * 1024
)

// estimateKernelTextTokens mirrors CJK-aware token estimation (~0.7 tok/CJK
// rune, ~4 bytes/other token) without introducing cross-package dependencies.
func estimateKernelTextTokens(text string) int {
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

// EstimateContextTokens estimates total prompt tokens for checkpoint messages
// plus tool JSON schemas.
func EstimateContextTokens(messages []Message, tools []ToolDefinition) int {
	total := 3
	for _, m := range messages {
		total += 4 + estimateKernelTextTokens(m.Content) + estimateKernelTextTokens(m.Reasoning)
		for _, tc := range m.ToolCalls {
			total += 6 + estimateKernelTextTokens(tc.Name) + estimateKernelTextTokens(string(tc.Arguments))
		}
	}
	for _, t := range tools {
		total += 12 + estimateKernelTextTokens(t.Name) + estimateKernelTextTokens(t.Description) + estimateKernelTextTokens(string(t.InputSchema))
	}
	return total
}

func effectiveContextWindow(spec AgentSpec) int {
	if spec.ContextWindowTokens > 0 {
		return spec.ContextWindowTokens
	}
	return defaultContextWindowTokens
}

func shouldCompactContext(spec AgentSpec, cp Checkpoint, tools []ToolDefinition) bool {
	if len(cp.PendingToolCalls) > 0 || cp.CompactionCount >= maxCompactionsPerRun {
		return false
	}
	// Need at least system + older slice + tail messages.
	if len(cp.Messages) <= compactionKeepTailMsgs+2 {
		return false
	}
	threshold := int(float64(effectiveContextWindow(spec)) * compactionTriggerRatio)
	if threshold < 200 {
		threshold = 200
	}
	return EstimateContextTokens(cp.Messages, tools) >= threshold
}

// findCompactionSplit returns the split index separating older middle messages
// (indices [1, split)) from the preserved recent tail (indices [split, len)).
// It avoids splitting an assistant(tool_calls) message from its tool results.
func findCompactionSplit(messages []Message) int {
	if len(messages) <= compactionKeepTailMsgs+2 {
		return 0
	}
	split := len(messages) - compactionKeepTailMsgs
	if split < 2 {
		return 0
	}
	// Walk backward if split lands on a tool result so tool_call + tool_result stay together.
	for split > 2 && messages[split].Role == "tool" {
		split--
	}
	if split <= 2 {
		return 0
	}
	return split
}

type compactionResult struct {
	messages          []Message
	beforeMessages    int
	afterMessages     int
	beforeTokens      int
	afterTokens       int
	inputTokens       int
	outputTokens      int
	cost              float64
	extractiveApplied bool
}

func (w *Worker) runContextCompaction(
	ctx context.Context,
	run AgentRun,
	version AgentVersion,
	spec AgentSpec,
	cp Checkpoint,
	tools []ToolDefinition,
) (compactionResult, bool) {
	split := findCompactionSplit(cp.Messages)
	if split <= 2 {
		return compactionResult{}, false
	}
	beforeTokens := EstimateContextTokens(cp.Messages, tools)
	older := cp.Messages[1:split]
	tail := cp.Messages[split:]

	var transcript strings.Builder
	for _, m := range older {
		transcript.WriteString("[")
		transcript.WriteString(m.Role)
		if m.ToolCallID != "" {
			transcript.WriteString(":")
			transcript.WriteString(m.ToolCallID)
		}
		transcript.WriteString("] ")
		if m.Content != "" {
			transcript.WriteString(truncate(m.Content, 1500))
		}
		if len(m.ToolCalls) > 0 {
			names := make([]string, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				names = append(names, tc.Name)
			}
			transcript.WriteString(" (called tools: ")
			transcript.WriteString(strings.Join(names, ", "))
			transcript.WriteString(")")
		}
		transcript.WriteString("\n")
	}

	summaryReq := ModelRequest{
		ModelID: version.ModelID,
		ActorID: run.RequestedBy,
		RunID:   run.ID,
		Messages: []Message{
			{
				Role: "system",
				Content: "You are a context compaction assistant. Summarize the earlier conversation and tool results into concise bullet points preserving all key facts, entity IDs, decisions, errors, and open questions. Do not invent facts.",
			},
			{
				Role:    "user",
				Content: "Summarize these earlier turns for continuation:\n\n" + truncate(transcript.String(), 24_000),
			},
		},
	}

	summaryText := ""
	extractive := false
	var inputTok, outputTok int
	var cost float64
	resp, err := completeModelSafely(w.models, ctx, summaryReq, nil)
	if err == nil && strings.TrimSpace(resp.Content) != "" {
		summaryText = truncate(strings.TrimSpace(resp.Content), maxCompactionSummaryLen)
		inputTok = resp.Usage.InputTokens
		outputTok = resp.Usage.OutputTokens
		cost = resp.Usage.Cost
	} else {
		extractive = true
		summaryText = buildExtractiveSummary(older)
	}

	compacted := make([]Message, 0, 2+len(tail))
	compacted = append(compacted, cp.Messages[0])
	compacted = append(compacted, Message{
		Role:    "user",
		Content: "[Compacted Context Summary of earlier turns]\n" + summaryText,
	})
	compacted = append(compacted, cloneMessages(tail)...)

	afterTokens := EstimateContextTokens(compacted, tools)
	return compactionResult{
		messages:          compacted,
		beforeMessages:    len(cp.Messages),
		afterMessages:     len(compacted),
		beforeTokens:      beforeTokens,
		afterTokens:       afterTokens,
		inputTokens:       inputTok,
		outputTokens:      outputTok,
		cost:              cost,
		extractiveApplied: extractive,
	}, true
}

func buildExtractiveSummary(older []Message) string {
	var lines []string
	for _, m := range older {
		snippet := strings.TrimSpace(strings.ReplaceAll(m.Content, "\n", " "))
		if snippet == "" && len(m.ToolCalls) > 0 {
			names := make([]string, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				names = append(names, tc.Name)
			}
			snippet = "called tools: " + strings.Join(names, ", ")
		}
		if snippet == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("- %s: %s", m.Role, truncate(snippet, 240)))
		if len(lines) >= 16 {
			break
		}
	}
	if len(lines) == 0 {
		return "Earlier turns compacted."
	}
	return truncate(strings.Join(lines, "\n"), maxCompactionSummaryLen)
}
