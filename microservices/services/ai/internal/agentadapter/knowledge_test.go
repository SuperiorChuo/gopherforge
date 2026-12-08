package agentadapter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

func TestKnowledgeSearchSpecHashRemainsImmutableAndSupportsHybridEnvelope(t *testing.T) {
	registry := agentcore.NewToolRegistry()
	if err := RegisterKnowledgeSearch(registry, func(ctx context.Context, query string, topK int) (any, error) {
		return KnowledgeHybridOutput{
			Matches:       []map[string]any{{"document_id": 2, "title": "退款指南", "chunk_index": 0, "content": "退款说明", "score": 0.95}},
			Mode:          "hybrid",
			EffectiveMode: "keyword",
			Degraded:      true,
			Terms:         []string{"退款"},
			Citations:     []map[string]any{{"document_id": 2, "citation": "[Doc#2 · 退款指南 · #0]", "snippet": "退款说明"}},
		}, nil
	}); err != nil {
		t.Fatalf("RegisterKnowledgeSearch() error = %v", err)
	}

	defs := registry.Definitions()
	if len(defs) != 1 {
		t.Fatalf("len(defs) = %d, want 1", len(defs))
	}

	// Verify immutable ToolDefinition contract matching Agent Kernel v1/v2 versions.
	expectedDef := agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "knowledge_search",
		Description: "在当前租户知识库中检索与问题相关的片段",
		ReadOnly:    true,
		TimeoutMS:   15_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"query"},
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "minLength": 1, "maxLength": 2000},
				"top_k": map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
			},
		}),
	}
	gotEncoded, err := json.Marshal(defs[0])
	if err != nil {
		t.Fatalf("marshal got def: %v", err)
	}
	wantEncoded, err := json.Marshal(expectedDef)
	if err != nil {
		t.Fatalf("marshal want def: %v", err)
	}
	gotHash := sha256.Sum256(gotEncoded)
	wantHash := sha256.Sum256(wantEncoded)
	if hex.EncodeToString(gotHash[:]) != hex.EncodeToString(wantHash[:]) {
		t.Fatalf("knowledge_search ToolSpecSHA256 drifted!\ngot:  %s\nwant: %s", gotEncoded, wantEncoded)
	}

	ctx := tenant.WithContext(context.Background(), 1)
	rawOut, err := registry.Execute(ctx, "knowledge_search", agentcore.MustJSONValue(map[string]any{"query": "退款", "top_k": 3}))
	if err != nil {
		t.Fatalf("Execute(knowledge_search) error = %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawOut, &parsed); err != nil {
		t.Fatalf("unmarshal tool output: %v", err)
	}
	if parsed["effective_mode"] != "keyword" || parsed["degraded"] != true {
		t.Fatalf("expected flat hybrid metadata in output, got: %v", parsed)
	}
	if _, ok := parsed["citations"].([]any); !ok {
		t.Fatalf("expected top-level citations slice, got: %v", parsed)
	}
}
