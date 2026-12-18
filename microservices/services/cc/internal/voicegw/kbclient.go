package voicegw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/go-admin-kit/services/shared/pkg/observability"
)

const (
	kbAssistTimeout      = 3 * time.Second
	kbAssistDefaultTopK  = 3
	kbAssistMaxRespBytes = 512 << 10
	kbAssistMaxSnippet   = 240
)

// KBClient queries ai-service internal hybrid knowledge base search for live agent assist.
type KBClient struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewKBClient creates a lightweight HTTP KB client with OTel traceparent propagation and 3s timeout.
func NewKBClient(baseURL, internalToken string, httpClient *http.Client) *KBClient {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout:   kbAssistTimeout,
			Transport: observability.WrapHTTPTransport(nil),
		}
	}
	return &KBClient{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(internalToken),
		http:    httpClient,
	}
}

// Enabled reports whether ai-service KB search is configured.
func (c *KBClient) Enabled() bool {
	return c != nil && c.baseURL != "" && c.token != ""
}

// Search invokes POST /api/v1/ai/internal/kb/search in hybrid mode scoped to tenantID.
func (c *KBClient) Search(ctx context.Context, tenantID uint64, query string, topK int) ([]hub.AssistSuggestion, error) {
	if !c.Enabled() {
		return nil, nil
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}
	if topK <= 0 || topK > 10 {
		topK = kbAssistDefaultTopK
	}
	reqCtx, cancel := context.WithTimeout(ctx, kbAssistTimeout)
	defer cancel()

	body, err := json.Marshal(map[string]any{
		"query":     query,
		"top_k":     topK,
		"tenant_id": tenantID,
		"mode":      "hybrid",
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL+"/api/v1/ai/internal/kb/search", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Token", c.token)
	req.Header.Set("X-Auth-Tenant-ID", fmt.Sprintf("%d", tenantID))

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, kbAssistMaxRespBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ai kb search status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			List []struct {
				DocumentID uint64  `json:"document_id"`
				Title      string  `json:"title"`
				Content    string  `json:"content"`
				Score      float64 `json:"score"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("decode ai kb response: %w", err)
	}
	if env.Code != 200 && env.Code != 0 {
		return nil, fmt.Errorf("ai kb response code %d: %s", env.Code, env.Message)
	}
	out := make([]hub.AssistSuggestion, 0, len(env.Data.List))
	for _, m := range env.Data.List {
		snippet := strings.TrimSpace(m.Content)
		if len([]rune(snippet)) > kbAssistMaxSnippet {
			snippet = store.TruncateRunes(snippet, kbAssistMaxSnippet) + "…"
		}
		out = append(out, hub.AssistSuggestion{
			DocumentID: m.DocumentID,
			Title:      strings.TrimSpace(m.Title),
			Content:    snippet,
			Score:      m.Score,
		})
	}
	return out, nil
}
