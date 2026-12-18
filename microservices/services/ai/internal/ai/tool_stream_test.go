package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAICompatStreamToolsTextAndToolCalls(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	t.Run("streams text deltas and usage", func(t *testing.T) {
		var sawStream bool
		var sawIncludeUsage bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var payload struct {
				Stream        bool `json:"stream"`
				StreamOptions *struct {
					IncludeUsage bool `json:"include_usage"`
				} `json:"stream_options"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			sawStream = payload.Stream
			sawIncludeUsage = payload.StreamOptions != nil && payload.StreamOptions.IncludeUsage
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.Join([]string{
				`data: {"choices":[{"delta":{"content":"你好"}}]}`,
				``,
				`data: {"choices":[{"delta":{"content":"，世界"}}]}`,
				``,
				`data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":5,"total_tokens":17}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n")))
		}))
		defer server.Close()

		provider := NewOpenAICompatProvider(server.URL, "k", "gpt-test", "", "")
		var chunks []string
		resp, err := provider.StreamTools(context.Background(), ToolChatRequest{
			Messages: []ToolChatMessage{{Role: RoleUser, Content: "hi"}},
		}, func(d ToolChatDelta) error {
			chunks = append(chunks, d.Content)
			return nil
		})
		if err != nil {
			t.Fatalf("StreamTools error: %v", err)
		}
		if !sawStream || !sawIncludeUsage {
			t.Fatalf("expected stream=true & include_usage=true, got %v / %v", sawStream, sawIncludeUsage)
		}
		if strings.Join(chunks, "|") != "你好|，世界" || resp.Content != "你好，世界" || resp.StopReason != "stop" {
			t.Fatalf("unexpected text stream: chunks=%v resp=%+v", chunks, resp)
		}
		if resp.Usage.PromptTokens != 12 || resp.Usage.CompletionTokens != 5 || resp.Usage.TotalTokens != 17 {
			t.Fatalf("unexpected usage: %+v", resp.Usage)
		}
	})

	t.Run("assembles multi-chunk streamed tool calls in index order", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.Join([]string{
				`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_2","type":"function","function":{"name":"calculate","arguments":"{\"expression\":"}}]}}]}`,
				``,
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"current_time","arguments":"{}"}}]}}]}`,
				``,
				`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"\"2+2\"}"}}]}}]}`,
				``,
				`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n")))
		}))
		defer server.Close()

		provider := NewOpenAICompatProvider(server.URL, "k", "gpt-test", "", "")
		resp, err := provider.StreamTools(context.Background(), ToolChatRequest{
			Messages: []ToolChatMessage{{Role: RoleUser, Content: "calc"}},
		}, nil)
		if err != nil {
			t.Fatalf("StreamTools tool_calls: %v", err)
		}
		if len(resp.ToolCalls) != 2 {
			t.Fatalf("tool calls = %d, want 2", len(resp.ToolCalls))
		}
		if resp.ToolCalls[0].ID != "call_1" || resp.ToolCalls[0].Name != "current_time" || string(resp.ToolCalls[0].Arguments) != "{}" {
			t.Fatalf("call[0] = %+v", resp.ToolCalls[0])
		}
		if resp.ToolCalls[1].ID != "call_2" || resp.ToolCalls[1].Name != "calculate" || string(resp.ToolCalls[1].Arguments) != `{"expression":"2+2"}` {
			t.Fatalf("call[1] = %+v", resp.ToolCalls[1])
		}
	})

	t.Run("surfaces upstream stream error as UpstreamError", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"error\":{\"type\":\"rate_limit\",\"message\":\"secret gateway details\"}}\n\n"))
		}))
		defer server.Close()

		provider := NewOpenAICompatProvider(server.URL, "k", "gpt-test", "", "")
		_, err := provider.StreamTools(context.Background(), ToolChatRequest{
			Messages: []ToolChatMessage{{Role: RoleUser, Content: "hi"}},
		}, nil)
		var upstream *UpstreamError
		if !errors.As(err, &upstream) {
			t.Fatalf("expected UpstreamError, got %v", err)
		}
	})
}

func TestAnthropicStreamToolsTextAndToolUse(t *testing.T) {
	t.Setenv("AI_ALLOW_PRIVATE_ENDPOINTS", "true")
	t.Run("streams text deltas and tool_use blocks", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.Join([]string{
				`event: message_start`,
				`data: {"type":"message_start","message":{"usage":{"input_tokens":21,"output_tokens":0}}}`,
				``,
				`event: content_block_start`,
				`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				``,
				`event: content_block_delta`,
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"先查"}}`,
				``,
				`event: content_block_delta`,
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"文档"}}`,
				``,
				`event: content_block_start`,
				`data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"kb_get_document","input":{}}}`,
				``,
				`event: content_block_delta`,
				`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"document_id\":"}}`,
				``,
				`event: content_block_delta`,
				`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"42}"}}`,
				``,
				`event: content_block_start`,
				`data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_2","name":"current_time","input":{}}}`,
				``,
				`event: message_delta`,
				`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":19}}`,
				``,
				`event: message_stop`,
				`data: {"type":"message_stop"}`,
				``,
			}, "\n")))
		}))
		defer server.Close()

		provider := NewAnthropicProvider(server.URL, "k", "claude-test")
		var chunks []string
		var toolDeltas int
		resp, err := provider.StreamTools(context.Background(), ToolChatRequest{
			Messages: []ToolChatMessage{{Role: RoleUser, Content: "lookup"}},
		}, func(d ToolChatDelta) error {
			if d.Content != "" {
				chunks = append(chunks, d.Content)
			}
			if d.ToolCall != nil {
				toolDeltas++
			}
			return nil
		})
		if err != nil {
			t.Fatalf("Anthropic StreamTools error: %v", err)
		}
		if toolDeltas == 0 {
			t.Fatalf("expected streamed ToolCall deltas, got 0")
		}
		if strings.Join(chunks, "|") != "先查|文档" || resp.Content != "先查文档" || resp.StopReason != "tool_use" {
			t.Fatalf("unexpected text stream: chunks=%v resp=%+v", chunks, resp)
		}
		if resp.Usage.PromptTokens != 21 || resp.Usage.CompletionTokens != 19 || resp.Usage.TotalTokens != 40 {
			t.Fatalf("unexpected usage: %+v", resp.Usage)
		}
		if len(resp.ToolCalls) != 2 {
			t.Fatalf("tool calls = %d, want 2", len(resp.ToolCalls))
		}
		if resp.ToolCalls[0].ID != "toolu_1" || string(resp.ToolCalls[0].Arguments) != `{"document_id":42}` {
			t.Fatalf("tool[0] = %+v", resp.ToolCalls[0])
		}
		if resp.ToolCalls[1].ID != "toolu_2" || string(resp.ToolCalls[1].Arguments) != `{}` {
			t.Fatalf("tool[1] = %+v", resp.ToolCalls[1])
		}
	})

	t.Run("surfaces anthropic stream error as UpstreamError", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"upstream busy\"}}\n\n"))
		}))
		defer server.Close()

		provider := NewAnthropicProvider(server.URL, "k", "claude-test")
		_, err := provider.StreamTools(context.Background(), ToolChatRequest{
			Messages: []ToolChatMessage{{Role: RoleUser, Content: "hi"}},
		}, nil)
		var upstream *UpstreamError
		if !errors.As(err, &upstream) {
			t.Fatalf("expected UpstreamError, got %v", err)
		}
	})
}
