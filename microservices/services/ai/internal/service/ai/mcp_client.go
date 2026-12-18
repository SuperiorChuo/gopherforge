package ai

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	mcpClientProtocolVersion = "2025-11-25"
	mcpMaxRespBytes          = 1 << 20 // 1 MiB
	mcpMaxErrorRunes         = 1000
	mcpDefaultPoolIdleTTL    = 5 * time.Minute
)

// MCPRemoteTool represents one tool descriptor returned by MCP tools/list,
// including optional MCP ToolAnnotations hints.
type MCPRemoteTool struct {
	Name            string         `json:"name"`
	Description     string         `json:"description"`
	InputSchema     map[string]any `json:"inputSchema"`
	ReadOnlyHint    bool           `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool          `json:"destructiveHint,omitempty"`
	IdempotentHint  bool           `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool          `json:"openWorldHint,omitempty"`
}

// MCPResourceItem represents one MCP resource exposed by resources/list.
type MCPResourceItem struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MIMEType    string `json:"mime_type,omitempty"`
	Size        int64  `json:"size,omitempty"`
}

// MCPResourceContent represents one content chunk returned by resources/read.
type MCPResourceContent struct {
	URI      string `json:"uri"`
	MIMEType string `json:"mime_type,omitempty"`
	Text     string `json:"text,omitempty"`
	BlobB64  string `json:"blob_base64,omitempty"`
}

// MCPResourceContentResult wraps all content blocks from resources/read.
type MCPResourceContentResult struct {
	URI      string               `json:"uri"`
	Contents []MCPResourceContent `json:"contents"`
}

// MCPPromptArgument describes an argument accepted by an MCP prompt template.
type MCPPromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// MCPPromptItem represents one prompt template returned by prompts/list.
type MCPPromptItem struct {
	Name        string              `json:"name"`
	Title       string              `json:"title,omitempty"`
	Description string              `json:"description,omitempty"`
	Arguments   []MCPPromptArgument `json:"arguments,omitempty"`
}

// MCPPromptMessage represents a rendered message returned by prompts/get.
type MCPPromptMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// MCPPromptResult is the rendered output of prompts/get.
type MCPPromptResult struct {
	Name        string             `json:"name"`
	Description string             `json:"description,omitempty"`
	Messages    []MCPPromptMessage `json:"messages"`
}

// MCPToolResultError signals that an MCP server executed a tool call and
// explicitly returned isError=true inside CallToolResult.
type MCPToolResultError struct {
	Tool    string
	Message string
}

func (e *MCPToolResultError) Error() string {
	if e == nil {
		return "mcp tool returned error"
	}
	return fmt.Sprintf("mcp tool %s error: %s", e.Tool, e.Message)
}

type mcpReqHeadersCtxKey struct{}

// withMCPRequestHeaders attaches per-call HTTP headers (such as Idempotency-Key)
// onto ctx so pooled MCP sessions propagate them on individual RPC requests.
func withMCPRequestHeaders(ctx context.Context, headers map[string]string) context.Context {
	if len(headers) == 0 {
		return ctx
	}
	copied := make(map[string]string, len(headers))
	for k, v := range headers {
		copied[k] = v
	}
	return context.WithValue(ctx, mcpReqHeadersCtxKey{}, copied)
}

func mcpRequestHeadersFromContext(ctx context.Context) map[string]string {
	if ctx == nil {
		return nil
	}
	h, _ := ctx.Value(mcpReqHeadersCtxKey{}).(map[string]string)
	return h
}

// oauth2ClientCredentials caches an OAuth 2.1 client_credentials bearer token
// fetched through an SSRF-protected HTTP client.
type oauth2ClientCredentials struct {
	tokenURL     string
	clientID     string
	clientSecret string
	scope        string
	httpClient   *http.Client

	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

func (o *oauth2ClientCredentials) Token(ctx context.Context) (string, error) {
	if o == nil || o.tokenURL == "" {
		return "", nil
	}
	o.mu.Lock()
	if o.token != "" && time.Now().Before(o.expiresAt) {
		tok := o.token
		o.mu.Unlock()
		return tok, nil
	}
	o.mu.Unlock()

	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", o.clientID)
	form.Set("client_secret", o.clientSecret)
	if o.scope != "" {
		form.Set("scope", o.scope)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("build oauth token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch oauth token: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", fmt.Errorf("read oauth token response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("oauth token endpoint HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || strings.TrimSpace(parsed.AccessToken) == "" {
		return "", fmt.Errorf("oauth token response missing access_token")
	}
	ttl := time.Duration(parsed.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if ttl > 30*time.Second {
		ttl -= 30 * time.Second
	}
	o.mu.Lock()
	o.token = strings.TrimSpace(parsed.AccessToken)
	o.expiresAt = time.Now().Add(ttl)
	tok := o.token
	o.mu.Unlock()
	return tok, nil
}

type mcpHeaderRoundTripper struct {
	base      http.RoundTripper
	authToken string
	oauth     *oauth2ClientCredentials
	headers   map[string]string
}

func (rt *mcpHeaderRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	for k, v := range rt.headers {
		k = strings.TrimSpace(k)
		if k == "" || strings.EqualFold(k, "host") || strings.EqualFold(k, "content-length") {
			continue
		}
		// Never leak internal OAuth config directives as outbound headers.
		if strings.HasPrefix(strings.ToLower(k), "oauth_") {
			continue
		}
		clone.Header.Set(k, v)
	}
	for k, v := range mcpRequestHeadersFromContext(req.Context()) {
		k = strings.TrimSpace(k)
		if k == "" || strings.EqualFold(k, "host") || strings.EqualFold(k, "content-length") {
			continue
		}
		clone.Header.Set(k, v)
	}
	if rt.authToken != "" && clone.Header.Get("Authorization") == "" {
		clone.Header.Set("Authorization", "Bearer "+rt.authToken)
	} else if rt.oauth != nil && clone.Header.Get("Authorization") == "" {
		tok, err := rt.oauth.Token(req.Context())
		if err != nil {
			return nil, err
		}
		if tok != "" {
			clone.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	return rt.base.RoundTrip(clone)
}

// MCPClient wraps the official Model Context Protocol Go SDK (v1.9) with
// SSRF-protected outbound dialing, Streamable HTTP + legacy SSE transports,
// Bearer & OAuth 2.1 client_credentials authentication, and reusable sessions.
type MCPClient struct {
	transportName string
	endpoint      string
	authToken     string
	headers       map[string]string
	policy        webhookx.Policy
	timeout       time.Duration
	httpClient    *http.Client

	mu      sync.Mutex
	client  *mcp.Client
	session *mcp.ClientSession
}

// NewMCPClient creates a Streamable HTTP MCP client backed by the official SDK.
func NewMCPClient(endpoint, authToken string, headers map[string]string, policy webhookx.Policy, timeout time.Duration) *MCPClient {
	return NewMCPClientWithTransport("streamable_http", endpoint, authToken, headers, policy, timeout)
}

// NewMCPClientWithTransport creates an MCP client supporting both
// "streamable_http" and legacy "sse" transports over an SSRF-protected http.Client.
func NewMCPClientWithTransport(transportName, endpoint, authToken string, headers map[string]string, policy webhookx.Policy, timeout time.Duration) *MCPClient {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	transportName = strings.ToLower(strings.TrimSpace(transportName))
	if transportName == "" {
		transportName = "streamable_http"
	}
	baseClient := webhookx.NewClient(policy, timeout)
	baseRT := baseClient.Transport
	if baseRT == nil {
		baseRT = http.DefaultTransport
	}

	var oauth *oauth2ClientCredentials
	if tokenURL := strings.TrimSpace(headers["oauth_token_url"]); tokenURL != "" {
		clientID := strings.TrimSpace(headers["oauth_client_id"])
		clientSecret := strings.TrimSpace(headers["oauth_client_secret"])
		if clientID != "" && clientSecret != "" {
			oauth = &oauth2ClientCredentials{
				tokenURL:     tokenURL,
				clientID:     clientID,
				clientSecret: clientSecret,
				scope:        strings.TrimSpace(headers["oauth_scope"]),
				httpClient:   webhookx.NewClient(policy, 10*time.Second),
			}
		}
	}

	wrappedHTTP := &http.Client{
		Timeout: timeout,
		Transport: &mcpHeaderRoundTripper{
			base:      baseRT,
			authToken: strings.TrimSpace(authToken),
			oauth:     oauth,
			headers:   headers,
		},
		CheckRedirect: baseClient.CheckRedirect,
	}
	// Legacy SSE transport holds a long-lived GET stream open across calls, so
	// request deadlines must come from per-call contexts rather than Client.Timeout.
	if transportName == "sse" {
		wrappedHTTP.Timeout = 0
	}

	return &MCPClient{
		transportName: transportName,
		endpoint:      strings.TrimSpace(endpoint),
		authToken:     strings.TrimSpace(authToken),
		headers:       headers,
		policy:        policy,
		timeout:       timeout,
		httpClient:    wrappedHTTP,
	}
}

// Initialize connects and completes the MCP handshake via the official Go SDK.
// Calling Initialize on an already-connected client is a no-op.
func (c *MCPClient) Initialize(ctx context.Context) error {
	c.mu.Lock()
	if c.session != nil {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()

	sdkClient := mcp.NewClient(&mcp.Implementation{
		Name:    "gopherforge-ai",
		Version: "2.0.0",
	}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{},
	})

	var transport mcp.Transport
	switch c.transportName {
	case "sse":
		transport = &mcp.SSEClientTransport{
			Endpoint:   c.endpoint,
			HTTPClient: c.httpClient,
		}
	default:
		transport = &mcp.StreamableClientTransport{
			Endpoint:             c.endpoint,
			HTTPClient:           c.httpClient,
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}
	}

	session, err := sdkClient.Connect(ctx, transport, &mcp.ClientSessionOptions{
		ProtocolVersion: mcpClientProtocolVersion,
	})
	if err != nil {
		return fmt.Errorf("mcp connect (%s): %w", c.transportName, err)
	}

	c.mu.Lock()
	if c.session != nil {
		c.mu.Unlock()
		_ = session.Close()
		return nil
	}
	c.client = sdkClient
	c.session = session
	c.mu.Unlock()
	return nil
}

// Close gracefully terminates the underlying MCP session.
func (c *MCPClient) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	sess := c.session
	c.session = nil
	c.client = nil
	c.mu.Unlock()
	if sess != nil {
		return sess.Close()
	}
	return nil
}

func (c *MCPClient) ensureSession(ctx context.Context) (*mcp.ClientSession, error) {
	c.mu.Lock()
	sess := c.session
	c.mu.Unlock()
	if sess != nil {
		return sess, nil
	}
	if err := c.Initialize(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session == nil {
		return nil, errors.New("mcp session unavailable")
	}
	return c.session, nil
}

// ListTools fetches all tools (following cursor pagination) with ToolAnnotations.
func (c *MCPClient) ListTools(ctx context.Context) ([]MCPRemoteTool, error) {
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}
	var tools []MCPRemoteTool
	cursor := ""
	for page := 0; page < 20; page++ {
		res, err := sess.ListTools(ctx, &mcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, fmt.Errorf("mcp tools/list: %w", err)
		}
		for _, t := range res.Tools {
			if t == nil {
				continue
			}
			item := MCPRemoteTool{
				Name:        t.Name,
				Description: t.Description,
				InputSchema: normalizeSchemaMap(t.InputSchema),
			}
			if t.Annotations != nil {
				item.ReadOnlyHint = t.Annotations.ReadOnlyHint
				item.IdempotentHint = t.Annotations.IdempotentHint
				if t.Annotations.DestructiveHint != nil {
					v := *t.Annotations.DestructiveHint
					item.DestructiveHint = &v
				}
				if t.Annotations.OpenWorldHint != nil {
					v := *t.Annotations.OpenWorldHint
					item.OpenWorldHint = &v
				}
			}
			tools = append(tools, item)
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return tools, nil
}

func (c *MCPClient) CallTool(ctx context.Context, name string, arguments map[string]any) (json.RawMessage, error) {
	return c.CallToolWithMeta(ctx, name, arguments, nil)
}

// CallToolWithMeta executes tools/call via the official SDK, inspects res.IsError
// explicitly so failed tools are never returned as silent success, and returns
// normalized JSON output.
func (c *MCPClient) CallToolWithMeta(ctx context.Context, name string, arguments map[string]any, meta map[string]any) (json.RawMessage, error) {
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	params := &mcp.CallToolParams{
		Name:      name,
		Arguments: arguments,
	}
	if len(meta) > 0 {
		params.Meta = mcp.Meta(meta)
	}
	res, err := sess.CallTool(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("mcp tools/call %s: %w", name, err)
	}
	if res == nil {
		return json.RawMessage(`{}`), nil
	}
	if res.IsError {
		errText := extractMCPContentText(res.Content)
		if errText == "" {
			errText = "remote MCP tool returned isError=true"
		}
		if runes := []rune(errText); len(runes) > mcpMaxErrorRunes {
			errText = string(runes[:mcpMaxErrorRunes]) + "..."
		}
		return nil, &MCPToolResultError{Tool: name, Message: errText}
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return nil, fmt.Errorf("encode mcp tools/call result: %w", err)
	}
	if len(raw) > mcpMaxRespBytes {
		return nil, fmt.Errorf("mcp tools/call result exceeds %d bytes", mcpMaxRespBytes)
	}
	return raw, nil
}

// ListResources returns available resources from the MCP server via resources/list.
func (c *MCPClient) ListResources(ctx context.Context) ([]MCPResourceItem, error) {
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}
	var items []MCPResourceItem
	cursor := ""
	for page := 0; page < 20; page++ {
		res, err := sess.ListResources(ctx, &mcp.ListResourcesParams{Cursor: cursor})
		if err != nil {
			return nil, fmt.Errorf("mcp resources/list: %w", err)
		}
		for _, r := range res.Resources {
			if r == nil {
				continue
			}
			items = append(items, MCPResourceItem{
				URI:         r.URI,
				Name:        r.Name,
				Title:       r.Title,
				Description: r.Description,
				MIMEType:    r.MIMEType,
				Size:        r.Size,
			})
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return items, nil
}

// ReadResource reads a resource URI from the MCP server via resources/read.
func (c *MCPClient) ReadResource(ctx context.Context, uri string) (*MCPResourceContentResult, error) {
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return nil, fmt.Errorf("resource uri is required")
	}
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}
	res, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return nil, fmt.Errorf("mcp resources/read: %w", err)
	}
	out := &MCPResourceContentResult{
		URI:      uri,
		Contents: make([]MCPResourceContent, 0, len(res.Contents)),
	}
	for _, rc := range res.Contents {
		if rc == nil {
			continue
		}
		item := MCPResourceContent{
			URI:      rc.URI,
			MIMEType: rc.MIMEType,
			Text:     rc.Text,
		}
		if len(rc.Blob) > 0 {
			blob := rc.Blob
			if len(blob) > 256*1024 {
				blob = blob[:256*1024]
			}
			item.BlobB64 = base64.StdEncoding.EncodeToString(blob)
		}
		out.Contents = append(out.Contents, item)
	}
	return out, nil
}

// ListPrompts lists prompt templates exposed by the MCP server via prompts/list.
func (c *MCPClient) ListPrompts(ctx context.Context) ([]MCPPromptItem, error) {
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}
	var items []MCPPromptItem
	cursor := ""
	for page := 0; page < 20; page++ {
		res, err := sess.ListPrompts(ctx, &mcp.ListPromptsParams{Cursor: cursor})
		if err != nil {
			return nil, fmt.Errorf("mcp prompts/list: %w", err)
		}
		for _, p := range res.Prompts {
			if p == nil {
				continue
			}
			args := make([]MCPPromptArgument, 0, len(p.Arguments))
			for _, a := range p.Arguments {
				if a == nil {
					continue
				}
				args = append(args, MCPPromptArgument{
					Name:        a.Name,
					Description: a.Description,
					Required:    a.Required,
				})
			}
			items = append(items, MCPPromptItem{
				Name:        p.Name,
				Title:       p.Title,
				Description: p.Description,
				Arguments:   args,
			})
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return items, nil
}

// GetPrompt resolves an MCP prompt template with arguments via prompts/get.
func (c *MCPClient) GetPrompt(ctx context.Context, name string, arguments map[string]string) (*MCPPromptResult, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("prompt name is required")
	}
	sess, err := c.ensureSession(ctx)
	if err != nil {
		return nil, err
	}
	res, err := sess.GetPrompt(ctx, &mcp.GetPromptParams{
		Name:      name,
		Arguments: arguments,
	})
	if err != nil {
		return nil, fmt.Errorf("mcp prompts/get: %w", err)
	}
	out := &MCPPromptResult{
		Name:        name,
		Description: res.Description,
		Messages:    make([]MCPPromptMessage, 0, len(res.Messages)),
	}
	for _, m := range res.Messages {
		if m == nil {
			continue
		}
		out.Messages = append(out.Messages, MCPPromptMessage{
			Role:    string(m.Role),
			Content: extractSingleMCPContentText(m.Content),
		})
	}
	return out, nil
}

func normalizeSchemaMap(raw any) map[string]any {
	if raw == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	if m, ok := raw.(map[string]any); ok {
		return m
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return m
}

func extractMCPContentText(contents []mcp.Content) string {
	var parts []string
	for _, c := range contents {
		if s := extractSingleMCPContentText(c); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func extractSingleMCPContentText(c mcp.Content) string {
	if c == nil {
		return ""
	}
	switch v := c.(type) {
	case *mcp.TextContent:
		return strings.TrimSpace(v.Text)
	case *mcp.EmbeddedResource:
		if v.Resource != nil && v.Resource.Text != "" {
			return strings.TrimSpace(v.Resource.Text)
		}
	case *mcp.ResourceLink:
		return strings.TrimSpace(v.URI)
	}
	if raw, err := json.Marshal(c); err == nil {
		return string(raw)
	}
	return ""
}

// MCPSessionPool caches initialized MCPClient sessions per serverID with
// config-fingerprint validation and idle TTL eviction so repeated tool/resource
// calls reuse live MCP sessions without re-handshaking every call.
type MCPSessionPool struct {
	mu      sync.Mutex
	entries map[uint]*mcpPoolEntry
	idleTTL time.Duration
}

type mcpPoolEntry struct {
	configHash string
	client     *MCPClient
	lastUsed   time.Time
}

// NewMCPSessionPool builds a pooled MCP session manager.
func NewMCPSessionPool(idleTTL time.Duration) *MCPSessionPool {
	if idleTTL <= 0 {
		idleTTL = mcpDefaultPoolIdleTTL
	}
	return &MCPSessionPool{
		entries: make(map[uint]*mcpPoolEntry),
		idleTTL: idleTTL,
	}
}

func mcpServerConfigHash(transport, endpoint, authToken string, headers map[string]string) string {
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	_, _ = io.WriteString(h, transport+"\x00"+endpoint+"\x00"+authToken+"\x00")
	for _, k := range keys {
		_, _ = io.WriteString(h, k+"="+headers[k]+"\x00")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// GetOrConnect returns an active cached MCPClient for serverID or dials a fresh one.
func (p *MCPSessionPool) GetOrConnect(
	ctx context.Context,
	serverID uint,
	configHash string,
	dial func(context.Context) (*MCPClient, error),
) (*MCPClient, error) {
	if p == nil {
		return dial(ctx)
	}
	now := time.Now()
	p.mu.Lock()
	if entry, ok := p.entries[serverID]; ok {
		if entry.configHash == configHash && now.Sub(entry.lastUsed) <= p.idleTTL && entry.client != nil {
			entry.lastUsed = now
			client := entry.client
			p.mu.Unlock()
			return client, nil
		}
		old := entry.client
		delete(p.entries, serverID)
		p.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
	} else {
		p.mu.Unlock()
	}

	client, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	p.Store(serverID, configHash, client)
	return client, nil
}

// Store installs or replaces the cached session for serverID.
func (p *MCPSessionPool) Store(serverID uint, configHash string, client *MCPClient) {
	if p == nil || client == nil {
		return
	}
	p.mu.Lock()
	var old *MCPClient
	if prev, ok := p.entries[serverID]; ok && prev.client != client {
		old = prev.client
	}
	p.entries[serverID] = &mcpPoolEntry{
		configHash: configHash,
		client:     client,
		lastUsed:   time.Now(),
	}
	p.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

// Invalidate closes and evicts any cached session for serverID.
func (p *MCPSessionPool) Invalidate(serverID uint) {
	if p == nil {
		return
	}
	p.mu.Lock()
	entry, ok := p.entries[serverID]
	if ok {
		delete(p.entries, serverID)
	}
	p.mu.Unlock()
	if ok && entry.client != nil {
		_ = entry.client.Close()
	}
}

// CloseAll closes every cached MCP session cleanly on shutdown.
func (p *MCPSessionPool) CloseAll() {
	if p == nil {
		return
	}
	p.mu.Lock()
	old := make([]*MCPClient, 0, len(p.entries))
	for id, entry := range p.entries {
		if entry.client != nil {
			old = append(old, entry.client)
		}
		delete(p.entries, id)
	}
	p.mu.Unlock()
	for _, c := range old {
		_ = c.Close()
	}
}
