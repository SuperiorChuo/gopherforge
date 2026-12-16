// Package aiclient calls ai-service internal endpoints for Ticket AI Copilot
// (triage, timeline summarization, and KB-grounded reply drafting).
package aiclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/observability"
)

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		HTTP:    &http.Client{Timeout: 35 * time.Second, Transport: observability.WrapHTTPTransport(nil)},
	}
}

func (c *Client) Enabled() bool {
	return c != nil && c.BaseURL != "" && c.Token != ""
}

type KBHit struct {
	DocumentID uint64  `json:"document_id"`
	Title      string  `json:"title"`
	ChunkIndex int     `json:"chunk_index"`
	Content    string  `json:"content"`
	Score      float64 `json:"score"`
}

func (c *Client) SearchKB(ctx context.Context, tenantID uint64, query string, topK int) ([]KBHit, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("ai client disabled")
	}
	if topK <= 0 {
		topK = 3
	}
	payload, _ := json.Marshal(map[string]any{
		"query":     query,
		"top_k":     topK,
		"tenant_id": tenantID,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/v1/ai/internal/kb/search", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Token", c.Token)
	req.Header.Set("X-Auth-Tenant-ID", fmt.Sprintf("%d", tenantID))

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ai kb search status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			List []KBHit `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	return env.Data.List, nil
}

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type CompleteResp struct {
	Content string `json:"content"`
	Model   string `json:"model"`
}

func (c *Client) Complete(ctx context.Context, tenantID uint64, system string, messages []Message) (*CompleteResp, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("ai client disabled")
	}
	payload, _ := json.Marshal(map[string]any{
		"tenant_id": tenantID,
		"system":    system,
		"messages":  messages,
		"stream":    false,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/v1/ai/internal/bot/complete", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Token", c.Token)
	req.Header.Set("X-Auth-Tenant-ID", fmt.Sprintf("%d", tenantID))

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ai complete status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var env struct {
		Code    int          `json:"code"`
		Message string       `json:"message"`
		Data    CompleteResp `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if env.Code != 200 {
		return nil, fmt.Errorf("ai complete error %d: %s", env.Code, env.Message)
	}
	return &env.Data, nil
}
