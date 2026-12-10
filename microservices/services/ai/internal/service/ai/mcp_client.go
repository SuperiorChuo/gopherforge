package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

const (
	mcpProtocolVersion = "2025-03-26"
	mcpMaxRespBytes    = 1 << 20 // 1 MiB
)

// MCPRemoteTool represents one tool descriptor returned by MCP tools/list.
type MCPRemoteTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// MCPClient speaks Model Context Protocol JSON-RPC 2.0 over Streamable HTTP
// (supporting both application/json and text/event-stream responses) with
// SSRF-protected outbound dialing via webhookx.
type MCPClient struct {
	endpoint  string
	authToken string
	headers   map[string]string
	client    *http.Client
	sessionID string
	reqSeq    atomic.Int64
}

func NewMCPClient(endpoint, authToken string, headers map[string]string, policy webhookx.Policy, timeout time.Duration) *MCPClient {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &MCPClient{
		endpoint:  strings.TrimSpace(endpoint),
		authToken: strings.TrimSpace(authToken),
		headers:   headers,
		client:    webhookx.NewClient(policy, timeout),
	}
}

func (c *MCPClient) Initialize(ctx context.Context) error {
	params := map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "gopherforge-ai",
			"version": "2.0.0",
		},
	}
	if _, err := c.call(ctx, "initialize", params); err != nil {
		return err
	}
	// Best-effort initialized notification per MCP spec (ignore 202/204/error).
	_ = c.notify(ctx, "notifications/initialized", map[string]any{})
	return nil
}

func (c *MCPClient) ListTools(ctx context.Context) ([]MCPRemoteTool, error) {
	raw, err := c.call(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var res struct {
		Tools []MCPRemoteTool `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("decode mcp tools/list: %w", err)
	}
	return res.Tools, nil
}

func (c *MCPClient) CallTool(ctx context.Context, name string, arguments map[string]any) (json.RawMessage, error) {
	if arguments == nil {
		arguments = map[string]any{}
	}
	raw, err := c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": arguments,
	})
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (c *MCPClient) notify(ctx context.Context, method string, params any) error {
	payload, err := json.Marshal(jsonRPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return err
	}
	req, err := c.newRequest(ctx, payload)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

func (c *MCPClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.reqSeq.Add(1)
	payload, err := json.Marshal(jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, payload)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mcp %s transport error: %w", method, err)
	}
	defer resp.Body.Close()

	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		c.sessionID = sid
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, mcpMaxRespBytes))
	if err != nil {
		return nil, fmt.Errorf("read mcp %s response: %w", method, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp %s HTTP %d: %s", method, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	var rpcResp jsonRPCResponse
	if strings.Contains(contentType, "text/event-stream") {
		parsed, sseErr := parseMCPSSEBody(body)
		if sseErr != nil {
			return nil, fmt.Errorf("parse mcp %s sse: %w", method, sseErr)
		}
		rpcResp = parsed
	} else {
		if err := json.Unmarshal(body, &rpcResp); err != nil {
			return nil, fmt.Errorf("decode mcp %s json: %w", method, err)
		}
	}

	if rpcResp.Error != nil {
		return nil, fmt.Errorf("mcp %s error (%d): %s", method, rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return rpcResp.Result, nil
}

func (c *MCPClient) newRequest(ctx context.Context, payload []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.authToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.authToken)
	}
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	for k, v := range c.headers {
		k = strings.TrimSpace(k)
		if k == "" || strings.EqualFold(k, "host") || strings.EqualFold(k, "content-length") {
			continue
		}
		req.Header.Set(k, v)
	}
	return req, nil
}

func parseMCPSSEBody(body []byte) (jsonRPCResponse, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 0, 16*1024), mcpMaxRespBytes)
	var dataLines []string
	var lastResp jsonRPCResponse
	found := false

	flush := func() {
		if len(dataLines) == 0 {
			return
		}
		raw := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = dataLines[:0]
		if raw == "" || raw == "[DONE]" {
			return
		}
		var cand jsonRPCResponse
		if err := json.Unmarshal([]byte(raw), &cand); err == nil && (len(cand.Result) > 0 || cand.Error != nil) {
			lastResp = cand
			found = true
		}
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	flush()
	if !found {
		return jsonRPCResponse{}, fmt.Errorf("no json-rpc response frame found in SSE stream")
	}
	return lastResp, nil
}
