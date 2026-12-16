// 包 kbclient 调用 ai-service 的向量检索，供 IM 机器人 RAG（M1.5）使用。
package kbclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	aiv1 "github.com/go-admin-kit/services/api/gen/ai/v1"
	"github.com/go-admin-kit/services/im/internal/store/im"
	"github.com/go-admin-kit/services/shared/pkg/grpcx"
	"github.com/go-admin-kit/services/shared/pkg/observability"
	"github.com/go-admin-kit/services/shared/pkg/resilience"
	"google.golang.org/grpc/metadata"
)

// Client 与 ai-service 的内部端点交互（KB 混合检索 + 统一 ai_models 机器人流式/视觉对话）。
// Phase 3：KB 默认 gRPC 优先（Consul 发现 ai-service），失败回退 HTTP；带 collection_id 或 Bot 对话走 HTTP。
type Client struct {
	BaseURL    string
	Token      string
	HTTP       *http.Client
	StreamHTTP *http.Client
	// MinScore 过滤较弱的余弦命中（1 - distance）。默认 0.28。
	MinScore float64
	resolver *grpcx.Resolver
	pool     *grpcx.ConnPool // Phase 4 收尾：gRPC 连接复用
	breaker  *resilience.Breaker
}

func New(baseURL, token string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	var resolver *grpcx.Resolver
	if r, err := grpcx.NewResolver(""); err == nil {
		resolver = r
	} else {
		log.Printf("kbclient: consul resolver 初始化失败（gRPC 路径禁用，仅 HTTP）: %v", err)
	}
	return &Client{
		BaseURL:    baseURL,
		Token:      strings.TrimSpace(token),
		HTTP:       &http.Client{Timeout: 12 * time.Second, Transport: observability.WrapHTTPTransport(nil)},
		StreamHTTP: &http.Client{Timeout: 90 * time.Second, Transport: observability.WrapHTTPTransport(nil)},
		MinScore:   0.28,
		resolver:   resolver,
		pool:       grpcx.NewConnPool(resolver, "ai-service"),
		breaker:    resilience.NewBreaker(5, 10*time.Second),
	}
}

func (c *Client) Enabled() bool {
	return c != nil && c.BaseURL != "" && c.Token != ""
}

type searchReq struct {
	Mode         string  `json:"mode"`
	Query        string  `json:"query"`
	TopK         int     `json:"top_k"`
	TenantID     uint64  `json:"tenant_id"`
	CollectionID *uint64 `json:"collection_id,omitempty"`
}

type match struct {
	DocumentID uint64  `json:"document_id"`
	Title      string  `json:"title"`
	ChunkIndex int     `json:"chunk_index"`
	Content    string  `json:"content"`
	Score      float64 `json:"score"`
}

type envelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		List   []match `json:"list"`
		Source string  `json:"source"`
	} `json:"data"`
}

// SearchForBot queries the owner for both vector and keyword results. Collection
// scope is enforced on both requests; the old gRPC protocol only supports tenant scope.
func (c *Client) SearchForBot(ctx context.Context, tenantID uint64, query string, topK int, collectionID *uint64) ([]store.KBHit, string, error) {
	if !c.Enabled() {
		return nil, "", errors.New("AI knowledge service is not configured")
	}
	if topK <= 0 {
		topK = 3
	}
	if collectionID != nil && *collectionID == 0 {
		collectionID = nil
	}
	var hits []store.KBHit
	var vectorErr error
	if collectionID == nil && c.resolver != nil {
		hits, vectorErr = c.searchGRPC(ctx, tenantID, query, topK)
		if vectorErr == nil && len(hits) > 0 {
			return hits, "vector", nil
		}
	}
	if collectionID != nil || c.resolver == nil || vectorErr != nil {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		hits, vectorErr = c.searchHTTP(ctx, tenantID, query, topK, collectionID, "vector")
		if vectorErr == nil && len(hits) > 0 {
			return hits, "vector", nil
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	hits, keywordErr := c.searchHTTP(ctx, tenantID, query, topK, collectionID, "keyword")
	if keywordErr != nil || (len(hits) == 0 && vectorErr != nil) {
		return nil, "", errors.Join(vectorErr, keywordErr)
	}
	if len(hits) > 0 {
		return hits, "keyword", nil
	}
	return nil, "miss", nil
}

func (c *Client) searchHTTP(ctx context.Context, tenantID uint64, query string, topK int, collectionID *uint64, mode string) ([]store.KBHit, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("kb vector client disabled")
	}
	body, _ := json.Marshal(searchReq{Query: query, TopK: topK, TenantID: tenantID, CollectionID: collectionID, Mode: mode})
	url := c.BaseURL + "/api/v1/ai/internal/kb/search"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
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
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	if env.Code != 200 || env.Data.List == nil {
		return nil, fmt.Errorf("invalid AI KB response code %d: %s", env.Code, env.Message)
	}
	minScore := c.MinScore
	if mode == "keyword" {
		minScore = 0
	}
	return filterHits(toProtoMatches(env.Data.List), minScore), nil
}

// BotMessage 是发往 ai-service 内部 bot 端点的单轮消息（支持多模态图片）。
type BotMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

// BotCompleteReq 是 POST /api/v1/ai/internal/bot/complete 的请求体。
type BotCompleteReq struct {
	TenantID     uint64       `json:"tenant_id"`
	ModelID      uint64       `json:"model_id,omitempty"`
	Model        string       `json:"model,omitempty"`
	System       string       `json:"system,omitempty"`
	Messages     []BotMessage `json:"messages"`
	Stream       bool         `json:"stream"`
	EnableTools  bool         `json:"enable_tools,omitempty"`
	CollectionID *uint64      `json:"collection_id,omitempty"`
	Temperature  *float64     `json:"temperature,omitempty"`
	MaxTokens    *int         `json:"max_tokens,omitempty"`
}

// BotToolCallEvent 表示机器人工具调用事件（透传给坐席/日志）。
type BotToolCallEvent struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Arguments  string `json:"arguments,omitempty"`
	Status     string `json:"status"`
	Result     string `json:"result,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

// BotStreamEvent 是 ai-service SSE 流中的单条事件。
type BotStreamEvent struct {
	Type      string             `json:"type"` // delta | tool_call | tool_result | done | error
	Content   string             `json:"content,omitempty"`
	Model     string             `json:"model,omitempty"`
	Message   string             `json:"message,omitempty"`
	ToolCall  *BotToolCallEvent  `json:"tool_call,omitempty"`
	ToolCalls []BotToolCallEvent `json:"tool_calls,omitempty"`
}

// BotCompleteResp 是内部 bot 调用的最终结果。
type BotCompleteResp struct {
	Content   string             `json:"content"`
	Model     string             `json:"model"`
	ToolCalls []BotToolCallEvent `json:"tool_calls,omitempty"`
}

// CompleteBot 调用 ai-service 统一模型目录（支持多厂商、Vision、流式与只读工具调用）。
func (c *Client) CompleteBot(ctx context.Context, in BotCompleteReq, onEvent func(BotStreamEvent)) (*BotCompleteResp, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("ai internal client disabled")
	}
	if in.TenantID == 0 {
		in.TenantID = 1
	}
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	endpoint := c.BaseURL + "/api/v1/ai/internal/bot/complete"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Token", c.Token)
	req.Header.Set("X-Auth-Tenant-ID", fmt.Sprintf("%d", in.TenantID))
	if in.Stream {
		req.Header.Set("Accept", "text/event-stream")
	}

	httpCli := c.StreamHTTP
	if httpCli == nil {
		httpCli = c.HTTP
	}
	if httpCli == nil {
		httpCli = &http.Client{Timeout: 90 * time.Second, Transport: observability.WrapHTTPTransport(nil)}
	}
	resp, err := httpCli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, fmt.Errorf("ai internal bot status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	if !in.Stream {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		var env struct {
			Code    int             `json:"code"`
			Message string          `json:"message"`
			Data    BotCompleteResp `json:"data"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return nil, err
		}
		if env.Code != 200 && env.Code != 0 {
			return nil, fmt.Errorf("ai internal bot code %d: %s", env.Code, env.Message)
		}
		return &env.Data, nil
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var full strings.Builder
	var modelName string
	var toolCalls []BotToolCallEvent
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev BotStreamEvent
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "delta":
			if ev.Content != "" {
				full.WriteString(ev.Content)
				if onEvent != nil {
					onEvent(ev)
				}
			}
		case "tool_call", "tool_result":
			if onEvent != nil {
				onEvent(ev)
			}
		case "done":
			if ev.Model != "" {
				modelName = ev.Model
			}
			if len(ev.ToolCalls) > 0 {
				toolCalls = ev.ToolCalls
			}
			if full.Len() == 0 && ev.Content != "" {
				full.WriteString(ev.Content)
			}
			if onEvent != nil {
				onEvent(ev)
			}
		case "error":
			msg := strings.TrimSpace(ev.Message)
			if msg == "" {
				msg = "ai stream error"
			}
			return nil, fmt.Errorf("%s", msg)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return &BotCompleteResp{
		Content:   strings.TrimSpace(full.String()),
		Model:     modelName,
		ToolCalls: toolCalls,
	}, nil
}

// searchGRPC 经 Consul 发现 + gRPC 调 ai InternalKBSearch（读类，重试瞬时故障）。
func (c *Client) searchGRPC(ctx context.Context, tenantID uint64, query string, topK int) ([]store.KBHit, error) {
	if c.resolver == nil {
		return nil, errNoResolver
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	return (resilience.Options{
		MaxRetries:     2,
		BaseDelay:      100 * time.Millisecond,
		CircuitBreaker: c.breaker,
	}).DoResult(ctx, func(ctx context.Context) ([]store.KBHit, error) {
		conn, err := c.pool.Get(ctx)
		if err != nil {
			return nil, err
		}
		searchCtx := metadata.AppendToOutgoingContext(ctx, "x-kb-search-mode", "vector")
		resp, err := aiv1.NewAiServiceClient(conn).InternalKBSearch(searchCtx, &aiv1.InternalKBSearchRequest{
			Query: query, TopK: int32(topK), TenantId: tenantID,
		})
		if err != nil {
			if grpcx.Retryable(err) {
				c.pool.Invalidate()
				return nil, err
			}
			if grpcx.IsTransient(err) {
				return nil, fmt.Errorf("%w: %w", resilience.ErrTransient, err)
			}
			return nil, fmt.Errorf("%w: %w", resilience.ErrNoRetry, err)
		}
		return filterHits(resp.GetList(), c.MinScore), nil
	})
}

// filterHits 按 MinScore 过滤 + 摘要截断，返回 IM 需要的 KBHit 列表。
func filterHits(list []*aiv1.KBSearchMatch, minScore float64) []store.KBHit {
	min := minScore
	out := make([]store.KBHit, 0, len(list))
	for _, m := range list {
		if m == nil || m.Score < min {
			continue
		}
		snippet := m.Content
		if r := []rune(snippet); len(r) > 220 {
			snippet = string(r[:220]) + "…"
		}
		out = append(out, store.KBHit{
			DocumentID: m.DocumentId,
			Title:      m.Title,
			Snippet:    snippet,
			Score:      m.Score,
		})
	}
	return out
}

// toProtoMatches 把 HTTP 响应的 match 列表转成 proto match（供 filterHits 统一处理）。
func toProtoMatches(list []match) []*aiv1.KBSearchMatch {
	out := make([]*aiv1.KBSearchMatch, 0, len(list))
	for _, m := range list {
		out = append(out, &aiv1.KBSearchMatch{
			DocumentId: m.DocumentID,
			Title:      m.Title,
			ChunkIndex: int32(m.ChunkIndex),
			Content:    m.Content,
			Score:      m.Score,
		})
	}
	return out
}

var errNoResolver = &noResolverError{}

type noResolverError struct{}

func (*noResolverError) Error() string { return "kbclient: no consul resolver" }
