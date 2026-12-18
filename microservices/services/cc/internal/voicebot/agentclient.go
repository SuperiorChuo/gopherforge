// Package voicebot orchestrates Phase 4 AI Voicebot sessions:
// streaming LLM + Agent Kernel tool calling, sentence-chunked TTS -> FreeSWITCH playback,
// low-latency customer barge-in interruption, and seamless ACD + Ticket handoff.
package voicebot

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/observability"
)

const (
	agentMaxRespBytes     = 4 << 20
	agentSSEInitialBuf    = 64 * 1024
	agentSSEMaxLineBytes  = 2 << 20
	agentDefaultReqHeader = 30 * time.Second
)

// ChatMessage is one turn sent to ai-service POST /api/v1/ai/internal/bot/complete.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ToolCallEvent mirrors ai-service ChatToolCallEvent over SSE or JSON responses.
type ToolCallEvent struct {
	ID         string `json:"id,omitempty"`
	Name       string `json:"name"`
	Arguments  string `json:"arguments,omitempty"`
	Status     string `json:"status,omitempty"` // running | done | error
	Result     string `json:"result,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

// CompleteRequest configures a single stateless voicebot completion with optional tool calling.
type CompleteRequest struct {
	TenantID     uint64
	AgentID      uint64
	ModelID      uint64
	Model        string
	System       string
	Messages     []ChatMessage
	Stream       bool
	EnableTools  bool
	CollectionID *uint64
	Temperature  *float64
	MaxTokens    *int
}

// StreamCallbacks receives incremental SSE deltas and live Agent Kernel tool-call events.
type StreamCallbacks struct {
	OnDelta      func(delta string) error
	OnToolCall   func(tc ToolCallEvent)
	OnToolResult func(tc ToolCallEvent)
}

// CompleteResult carries the final reply, resolved model name, and captured tool calls.
type CompleteResult struct {
	Content   string
	Model     string
	ToolCalls []ToolCallEvent
}

// BotCompleter abstracts ai-service completion for deterministic unit tests.
type BotCompleter interface {
	Enabled() bool
	Complete(ctx context.Context, req CompleteRequest, cb StreamCallbacks) (*CompleteResult, error)
}

// AgentClient calls ai-service POST /api/v1/ai/internal/bot/complete with OTel propagation.
type AgentClient struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewAgentClient constructs a streaming-capable ai-service bot client.
func NewAgentClient(baseURL, internalToken string, httpClient *http.Client) *AgentClient {
	if httpClient == nil {
		tr := &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ResponseHeaderTimeout: agentDefaultReqHeader,
			MaxIdleConns:          32,
			IdleConnTimeout:       60 * time.Second,
		}
		httpClient = &http.Client{
			// Streaming SSE lifetime is governed by the caller's request context.
			Transport: observability.WrapHTTPTransport(tr),
		}
	}
	return &AgentClient{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(internalToken),
		http:    httpClient,
	}
}

// Enabled reports whether ai-service internal bot completion is configured.
func (c *AgentClient) Enabled() bool {
	return c != nil && c.baseURL != "" && c.token != ""
}

type botCompletePayload struct {
	TenantID     uint64        `json:"tenant_id"`
	ModelID      uint64        `json:"model_id,omitempty"`
	Model        string        `json:"model,omitempty"`
	System       string        `json:"system,omitempty"`
	Messages     []ChatMessage `json:"messages"`
	Stream       bool          `json:"stream"`
	EnableTools  bool          `json:"enable_tools"`
	CollectionID *uint64       `json:"collection_id,omitempty"`
	Temperature  *float64      `json:"temperature,omitempty"`
	MaxTokens    *int          `json:"max_tokens,omitempty"`
}

// Complete executes a streaming SSE or JSON completion against ai-service.
func (c *AgentClient) Complete(ctx context.Context, req CompleteRequest, cb StreamCallbacks) (*CompleteResult, error) {
	if !c.Enabled() {
		return nil, errors.New("voicebot agent client is not configured")
	}
	if len(req.Messages) == 0 {
		return nil, errors.New("messages are required")
	}

	payload := botCompletePayload{
		TenantID:     req.TenantID,
		ModelID:      req.ModelID,
		Model:        strings.TrimSpace(req.Model),
		System:       req.System,
		Messages:     req.Messages,
		Stream:       req.Stream,
		EnableTools:  req.EnableTools,
		CollectionID: req.CollectionID,
		Temperature:  req.Temperature,
		MaxTokens:    req.MaxTokens,
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/ai/internal/bot/complete", bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if req.Stream {
		httpReq.Header.Set("Accept", "text/event-stream, application/json")
	}
	httpReq.Header.Set("X-Internal-Token", c.token)
	httpReq.Header.Set("X-Auth-Tenant-ID", fmt.Sprintf("%d", req.TenantID))

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		errRaw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return nil, fmt.Errorf("ai bot complete status %d: %s", resp.StatusCode, strings.TrimSpace(string(errRaw)))
	}

	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if strings.Contains(ct, "text/event-stream") {
		return parseSSECompletion(ctx, resp.Body, cb)
	}
	return parseJSONCompletion(resp.Body, cb)
}

func parseJSONCompletion(r io.Reader, cb StreamCallbacks) (*CompleteResult, error) {
	raw, err := io.ReadAll(io.LimitReader(r, agentMaxRespBytes))
	if err != nil {
		return nil, err
	}
	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Content   string          `json:"content"`
			Model     string          `json:"model"`
			ToolCalls []ToolCallEvent `json:"tool_calls"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("decode ai bot response: %w", err)
	}
	if env.Code != 0 && env.Code != 200 {
		return nil, fmt.Errorf("ai bot response code %d: %s", env.Code, env.Message)
	}
	for _, tc := range env.Data.ToolCalls {
		if cb.OnToolResult != nil {
			cb.OnToolResult(tc)
		}
	}
	if env.Data.Content != "" && cb.OnDelta != nil {
		if err := cb.OnDelta(env.Data.Content); err != nil {
			return nil, err
		}
	}
	return &CompleteResult{
		Content:   env.Data.Content,
		Model:     env.Data.Model,
		ToolCalls: env.Data.ToolCalls,
	}, nil
}

func parseSSECompletion(ctx context.Context, r io.Reader, cb StreamCallbacks) (*CompleteResult, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, agentSSEInitialBuf), agentSSEMaxLineBytes)

	var contentBuf strings.Builder
	res := &CompleteResult{}
	toolIdx := make(map[string]int)

	upsertTool := func(tc ToolCallEvent) {
		key := tc.ID
		if key == "" {
			key = tc.Name
		}
		if idx, exists := toolIdx[key]; exists && idx >= 0 && idx < len(res.ToolCalls) {
			prev := res.ToolCalls[idx]
			if tc.Name != "" {
				prev.Name = tc.Name
			}
			if tc.Arguments != "" {
				prev.Arguments = tc.Arguments
			}
			if tc.Status != "" {
				prev.Status = tc.Status
			}
			if tc.Result != "" {
				prev.Result = tc.Result
			}
			if tc.Error != "" {
				prev.Error = tc.Error
			}
			if tc.DurationMS > 0 {
				prev.DurationMS = tc.DurationMS
			}
			res.ToolCalls[idx] = prev
			return
		}
		toolIdx[key] = len(res.ToolCalls)
		res.ToolCalls = append(res.ToolCalls, tc)
	}

	for scanner.Scan() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev struct {
			Type      string          `json:"type"`
			Content   string          `json:"content"`
			Model     string          `json:"model"`
			Message   string          `json:"message"`
			ToolCall  *ToolCallEvent  `json:"tool_call"`
			ToolCalls []ToolCallEvent `json:"tool_calls"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "delta":
			if ev.Content != "" {
				contentBuf.WriteString(ev.Content)
				if cb.OnDelta != nil {
					if err := cb.OnDelta(ev.Content); err != nil {
						return nil, err
					}
				}
			}
		case "tool_call":
			if ev.ToolCall != nil {
				upsertTool(*ev.ToolCall)
				if cb.OnToolCall != nil {
					cb.OnToolCall(*ev.ToolCall)
				}
			}
		case "tool_result":
			if ev.ToolCall != nil {
				upsertTool(*ev.ToolCall)
				if cb.OnToolResult != nil {
					cb.OnToolResult(*ev.ToolCall)
				}
			}
		case "done":
			if ev.Content != "" {
				res.Content = ev.Content
			}
			if ev.Model != "" {
				res.Model = ev.Model
			}
			if len(ev.ToolCalls) > 0 {
				res.ToolCalls = ev.ToolCalls
			}
		case "error":
			msg := strings.TrimSpace(ev.Message)
			if msg == "" {
				msg = "stream completion error"
			}
			return nil, errors.New(msg)
		}
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("read ai bot stream: %w", err)
	}
	if res.Content == "" {
		res.Content = contentBuf.String()
	}
	return res, nil
}
