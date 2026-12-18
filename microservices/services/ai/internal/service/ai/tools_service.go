package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/ai/internal/pkg"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

var (
	ErrMCPServerNotFound  = errors.New("MCP server not found")
	ErrCustomToolNotFound = errors.New("custom tool not found")
	ErrInvalidToolConfig  = errors.New("invalid tool configuration")

	customToolNameRegex = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)
	mcpSlugRegex        = regexp.MustCompile(`[^a-z0-9_]+`)
)

// ToolsService manages tenant MCP servers and custom HTTP/Webhook tools, and
// implements agentcore.DynamicToolProvider so Agents can discover and invoke
// them safely with SSRF and HITL approval guards.
type ToolsService struct {
	mcpDAO    *aidao.MCPServerDAO
	customDAO *aidao.CustomToolDAO
	encryptor *pkg.Encryptor
	policy    webhookx.Policy
	mcpPool   *MCPSessionPool
}

func NewToolsService(db *gorm.DB, encryptor *pkg.Encryptor) *ToolsService {
	allowPrivate := strings.EqualFold(strings.TrimSpace(os.Getenv("AI_TOOLS_ALLOW_PRIVATE")), "true")
	return &ToolsService{
		mcpDAO:    aidao.NewMCPServerDAO(db),
		customDAO: aidao.NewCustomToolDAO(db),
		encryptor: encryptor,
		policy:    webhookx.Policy{AllowHTTP: true, AllowPrivate: allowPrivate},
		mcpPool:   NewMCPSessionPool(mcpDefaultPoolIdleTTL),
	}
}

// Close releases all pooled MCP client sessions cleanly on service shutdown.
func (s *ToolsService) Close() {
	if s != nil && s.mcpPool != nil {
		s.mcpPool.CloseAll()
	}
}

// SetOutboundPolicy overrides the outbound SSRF policy (used in tests with httptest).
func (s *ToolsService) SetOutboundPolicy(policy webhookx.Policy) {
	if s != nil {
		s.policy = policy
	}
}

// MCPServerInput creates or updates a tenant MCP server.
type MCPServerInput struct {
	Name        string `json:"name" binding:"required"`
	Transport   string `json:"transport"`
	Endpoint    string `json:"endpoint" binding:"required"`
	HeadersJSON string `json:"headers_json"`
	AuthToken   string `json:"auth_token"`
	Enabled     *bool  `json:"enabled"`
}

// CustomToolInput creates or updates a tenant custom HTTP/Webhook tool.
type CustomToolInput struct {
	Name             string         `json:"name" binding:"required"`
	Description      string         `json:"description" binding:"required"`
	Method           string         `json:"method"`
	Endpoint         string         `json:"endpoint" binding:"required"`
	HeadersJSON      string         `json:"headers_json"`
	InputSchema      map[string]any `json:"input_schema"`
	TimeoutSec       int            `json:"timeout_sec"`
	RequiresApproval *bool          `json:"requires_approval"`
	Enabled          *bool          `json:"enabled"`
}

func (s *ToolsService) maskMCPServer(row localmodel.AIMCPServer) localmodel.AIMCPServer {
	if row.AuthToken != "" {
		row.AuthToken = "********"
	}
	if row.CachedTools == nil {
		row.CachedTools = []localmodel.MCPToolCacheItem{}
	}
	return row
}

func (s *ToolsService) decryptToken(cipherText, iv string) (string, error) {
	if cipherText == "" {
		return "", nil
	}
	if iv == "" || s.encryptor == nil {
		return cipherText, nil
	}
	return s.encryptor.Decrypt(cipherText, iv)
}

func (s *ToolsService) encryptToken(plain string) (string, string, error) {
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return "", "", nil
	}
	if s.encryptor == nil {
		return plain, "", nil
	}
	return s.encryptor.Encrypt(plain)
}

func parseHeadersJSON(raw string) (map[string]string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return map[string]string{}, "{}", nil
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, "", fmt.Errorf("%w: headers_json must be a JSON string map", ErrInvalidToolConfig)
	}
	if m == nil {
		m = map[string]string{}
	}
	canon, _ := json.Marshal(m)
	return m, string(canon), nil
}

// ---- MCP Server CRUD & Sync ----

func (s *ToolsService) ListMCPServers(ctx context.Context) ([]localmodel.AIMCPServer, error) {
	rows, err := s.mcpDAO.ListContext(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]localmodel.AIMCPServer, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.maskMCPServer(r))
	}
	return out, nil
}

func (s *ToolsService) CreateMCPServer(ctx context.Context, userID uint, in MCPServerInput) (*localmodel.AIMCPServer, error) {
	name := strings.TrimSpace(in.Name)
	endpoint := strings.TrimSpace(in.Endpoint)
	if name == "" || endpoint == "" {
		return nil, fmt.Errorf("%w: name and endpoint are required", ErrInvalidToolConfig)
	}
	if _, err := webhookx.ValidateEndpoint(ctx, endpoint, s.policy); err != nil {
		return nil, err
	}
	_, headersCanon, err := parseHeadersJSON(in.HeadersJSON)
	if err != nil {
		return nil, err
	}
	transport := strings.TrimSpace(in.Transport)
	if transport == "" {
		transport = "streamable_http"
	}
	if transport != "streamable_http" && transport != "sse" {
		return nil, fmt.Errorf("%w: transport must be streamable_http or sse", ErrInvalidToolConfig)
	}
	encToken, iv, err := s.encryptToken(in.AuthToken)
	if err != nil {
		return nil, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := time.Now()
	row := &localmodel.AIMCPServer{
		TenantID:    tenant.FromContextOrDefault(ctx),
		Name:        name,
		Transport:   transport,
		Endpoint:    endpoint,
		HeadersJSON: headersCanon,
		AuthToken:   encToken,
		AuthTokenIV: iv,
		Enabled:     enabled,
		CachedTools: []localmodel.MCPToolCacheItem{},
		CreatedBy:   userID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.mcpDAO.CreateContext(ctx, row); err != nil {
		return nil, err
	}
	masked := s.maskMCPServer(*row)
	return &masked, nil
}

func (s *ToolsService) UpdateMCPServer(ctx context.Context, id uint, in MCPServerInput) (*localmodel.AIMCPServer, error) {
	existing, err := s.mcpDAO.GetContext(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMCPServerNotFound
		}
		return nil, err
	}
	endpoint := strings.TrimSpace(in.Endpoint)
	if _, err := webhookx.ValidateEndpoint(ctx, endpoint, s.policy); err != nil {
		return nil, err
	}
	_, headersCanon, err := parseHeadersJSON(in.HeadersJSON)
	if err != nil {
		return nil, err
	}
	transport := strings.TrimSpace(in.Transport)
	if transport == "" {
		transport = existing.Transport
	}
	existing.Name = strings.TrimSpace(in.Name)
	existing.Transport = transport
	existing.Endpoint = endpoint
	existing.HeadersJSON = headersCanon
	if in.Enabled != nil {
		existing.Enabled = *in.Enabled
	}
	if strings.TrimSpace(in.AuthToken) != "" && strings.TrimSpace(in.AuthToken) != "********" {
		enc, iv, encErr := s.encryptToken(in.AuthToken)
		if encErr != nil {
			return nil, encErr
		}
		existing.AuthToken = enc
		existing.AuthTokenIV = iv
	}
	existing.UpdatedAt = time.Now()
	if err := s.mcpDAO.UpdateContext(ctx, existing); err != nil {
		return nil, err
	}
	s.mcpPool.Invalidate(id)
	masked := s.maskMCPServer(*existing)
	return &masked, nil
}

func (s *ToolsService) DeleteMCPServer(ctx context.Context, id uint) error {
	err := s.mcpDAO.DeleteContext(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrMCPServerNotFound
	}
	if err == nil {
		s.mcpPool.Invalidate(id)
	}
	return err
}

// SyncMCPServer connects to an MCP server via the official MCP Go SDK, runs
// initialize + tools/list, caches tools and ToolAnnotations hints, and seeds
// the live session pool for subsequent low-latency tool calls.
func (s *ToolsService) SyncMCPServer(ctx context.Context, id uint) (*localmodel.AIMCPServer, error) {
	srv, err := s.mcpDAO.GetContext(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMCPServerNotFound
		}
		return nil, err
	}
	if _, err := webhookx.ValidateEndpoint(ctx, srv.Endpoint, s.policy); err != nil {
		return nil, err
	}
	token, err := s.decryptToken(srv.AuthToken, srv.AuthTokenIV)
	if err != nil {
		return nil, err
	}
	headers, _, err := parseHeadersJSON(srv.HeadersJSON)
	if err != nil {
		return nil, err
	}
	if oauthURL := strings.TrimSpace(headers["oauth_token_url"]); oauthURL != "" {
		if _, err := webhookx.ValidateEndpoint(ctx, oauthURL, s.policy); err != nil {
			return nil, fmt.Errorf("invalid oauth_token_url: %w", err)
		}
	}

	syncCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	s.mcpPool.Invalidate(srv.ID)
	client := NewMCPClientWithTransport(srv.Transport, srv.Endpoint, token, headers, s.policy, 15*time.Second)
	now := time.Now()
	if initErr := client.Initialize(syncCtx); initErr != nil {
		_ = client.Close()
		srv.LastError = initErr.Error()
		srv.UpdatedAt = now
		_ = s.mcpDAO.UpdateContext(ctx, srv)
		return nil, initErr
	}
	remoteTools, listErr := client.ListTools(syncCtx)
	if listErr != nil {
		_ = client.Close()
		srv.LastError = listErr.Error()
		srv.UpdatedAt = now
		_ = s.mcpDAO.UpdateContext(ctx, srv)
		return nil, listErr
	}
	cfgHash := mcpServerConfigHash(srv.Transport, srv.Endpoint, token, headers)
	s.mcpPool.Store(srv.ID, cfgHash, client)

	cached := make([]localmodel.MCPToolCacheItem, 0, len(remoteTools))
	for _, rt := range remoteTools {
		schema := rt.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		cached = append(cached, localmodel.MCPToolCacheItem{
			Name:            rt.Name,
			ToolKey:         buildMCPToolKey(srv.ID, rt.Name),
			Description:     strings.TrimSpace(rt.Description),
			InputSchema:     schema,
			ReadOnlyHint:    rt.ReadOnlyHint,
			DestructiveHint: rt.DestructiveHint,
			IdempotentHint:  rt.IdempotentHint,
			OpenWorldHint:   rt.OpenWorldHint,
		})
	}
	srv.CachedTools = cached
	srv.LastSyncedAt = &now
	srv.LastError = ""
	srv.UpdatedAt = now
	if err := s.mcpDAO.UpdateContext(ctx, srv); err != nil {
		return nil, err
	}
	masked := s.maskMCPServer(*srv)
	return &masked, nil
}

func (s *ToolsService) getMCPSession(ctx context.Context, srv localmodel.AIMCPServer) (*MCPClient, error) {
	if _, err := webhookx.ValidateEndpoint(ctx, srv.Endpoint, s.policy); err != nil {
		return nil, err
	}
	token, err := s.decryptToken(srv.AuthToken, srv.AuthTokenIV)
	if err != nil {
		return nil, err
	}
	headers, _, err := parseHeadersJSON(srv.HeadersJSON)
	if err != nil {
		return nil, err
	}
	if oauthURL := strings.TrimSpace(headers["oauth_token_url"]); oauthURL != "" {
		if _, err := webhookx.ValidateEndpoint(ctx, oauthURL, s.policy); err != nil {
			return nil, fmt.Errorf("invalid oauth_token_url: %w", err)
		}
	}
	cfgHash := mcpServerConfigHash(srv.Transport, srv.Endpoint, token, headers)
	return s.mcpPool.GetOrConnect(ctx, srv.ID, cfgHash, func(dialCtx context.Context) (*MCPClient, error) {
		client := NewMCPClientWithTransport(srv.Transport, srv.Endpoint, token, headers, s.policy, 20*time.Second)
		if err := client.Initialize(dialCtx); err != nil {
			_ = client.Close()
			return nil, err
		}
		return client, nil
	})
}

func (s *ToolsService) loadEnabledMCPServer(ctx context.Context, serverID uint) (*localmodel.AIMCPServer, error) {
	srv, err := s.mcpDAO.GetContext(ctx, serverID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMCPServerNotFound
		}
		return nil, err
	}
	if !srv.Enabled {
		return nil, fmt.Errorf("%w: MCP server %d is disabled", ErrInvalidToolConfig, serverID)
	}
	return srv, nil
}

// ListMCPResources returns available MCP resources from serverID.
func (s *ToolsService) ListMCPResources(ctx context.Context, serverID uint) ([]MCPResourceItem, error) {
	srv, err := s.loadEnabledMCPServer(ctx, serverID)
	if err != nil {
		return nil, err
	}
	client, err := s.getMCPSession(ctx, *srv)
	if err != nil {
		return nil, err
	}
	items, err := client.ListResources(ctx)
	if err != nil {
		s.mcpPool.Invalidate(srv.ID)
		client, dialErr := s.getMCPSession(ctx, *srv)
		if dialErr != nil {
			return nil, err
		}
		return client.ListResources(ctx)
	}
	return items, nil
}

// ReadMCPResource reads one resource URI from serverID.
func (s *ToolsService) ReadMCPResource(ctx context.Context, serverID uint, uri string) (*MCPResourceContentResult, error) {
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return nil, fmt.Errorf("%w: resource uri is required", ErrInvalidToolConfig)
	}
	srv, err := s.loadEnabledMCPServer(ctx, serverID)
	if err != nil {
		return nil, err
	}
	client, err := s.getMCPSession(ctx, *srv)
	if err != nil {
		return nil, err
	}
	res, err := client.ReadResource(ctx, uri)
	if err != nil {
		s.mcpPool.Invalidate(srv.ID)
		client, dialErr := s.getMCPSession(ctx, *srv)
		if dialErr != nil {
			return nil, err
		}
		return client.ReadResource(ctx, uri)
	}
	return res, nil
}

// ListMCPPrompts lists prompt templates exposed by serverID.
func (s *ToolsService) ListMCPPrompts(ctx context.Context, serverID uint) ([]MCPPromptItem, error) {
	srv, err := s.loadEnabledMCPServer(ctx, serverID)
	if err != nil {
		return nil, err
	}
	client, err := s.getMCPSession(ctx, *srv)
	if err != nil {
		return nil, err
	}
	items, err := client.ListPrompts(ctx)
	if err != nil {
		s.mcpPool.Invalidate(srv.ID)
		client, dialErr := s.getMCPSession(ctx, *srv)
		if dialErr != nil {
			return nil, err
		}
		return client.ListPrompts(ctx)
	}
	return items, nil
}

// GetMCPPrompt renders a prompt template exposed by serverID.
func (s *ToolsService) GetMCPPrompt(ctx context.Context, serverID uint, name string, args map[string]string) (*MCPPromptResult, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("%w: prompt name is required", ErrInvalidToolConfig)
	}
	srv, err := s.loadEnabledMCPServer(ctx, serverID)
	if err != nil {
		return nil, err
	}
	client, err := s.getMCPSession(ctx, *srv)
	if err != nil {
		return nil, err
	}
	res, err := client.GetPrompt(ctx, name, args)
	if err != nil {
		s.mcpPool.Invalidate(srv.ID)
		client, dialErr := s.getMCPSession(ctx, *srv)
		if dialErr != nil {
			return nil, err
		}
		return client.GetPrompt(ctx, name, args)
	}
	return res, nil
}

func buildMCPToolKey(serverID uint, remoteName string) string {
	slug := strings.ToLower(strings.TrimSpace(remoteName))
	slug = mcpSlugRegex.ReplaceAllString(slug, "_")
	slug = strings.Trim(slug, "_")
	if slug == "" {
		slug = "tool"
	}
	prefix := fmt.Sprintf("mcp_%d_", serverID)
	maxSlug := 64 - len(prefix)
	if len(slug) > maxSlug {
		slug = slug[:maxSlug]
	}
	return prefix + slug
}

// ---- Custom HTTP/Webhook Tool CRUD ----

func (s *ToolsService) ListCustomTools(ctx context.Context) ([]localmodel.AICustomTool, error) {
	rows, err := s.customDAO.ListContext(ctx)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return []localmodel.AICustomTool{}, nil
	}
	return rows, nil
}

func normalizeCustomToolInput(ctx context.Context, policy webhookx.Policy, in CustomToolInput) (string, string, string, map[string]any, int, bool, bool, error) {
	name := strings.TrimSpace(in.Name)
	if !customToolNameRegex.MatchString(name) {
		return "", "", "", nil, 0, false, false, fmt.Errorf("%w: tool name must match ^[a-z][a-z0-9_]{1,63}$", ErrInvalidToolConfig)
	}
	if strings.HasPrefix(name, "mcp_") {
		return "", "", "", nil, 0, false, false, fmt.Errorf("%w: custom tool name cannot start with mcp_", ErrInvalidToolConfig)
	}
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = http.MethodPost
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return "", "", "", nil, 0, false, false, fmt.Errorf("%w: unsupported HTTP method %q", ErrInvalidToolConfig, method)
	}
	endpoint := strings.TrimSpace(in.Endpoint)
	if _, err := webhookx.ValidateEndpoint(ctx, endpoint, policy); err != nil {
		return "", "", "", nil, 0, false, false, err
	}
	_, headersCanon, err := parseHeadersJSON(in.HeadersJSON)
	if err != nil {
		return "", "", "", nil, 0, false, false, err
	}
	schema := in.InputSchema
	if len(schema) == 0 {
		schema = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	timeoutSec := in.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 15
	}
	if timeoutSec > 60 {
		timeoutSec = 60
	}
	requiresApproval := true
	if in.RequiresApproval != nil {
		requiresApproval = *in.RequiresApproval
	}
	// Safety invariant: non-GET mutations MUST always require HITL approval.
	if method != http.MethodGet {
		requiresApproval = true
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	return name, method, headersCanon, schema, timeoutSec, requiresApproval, enabled, nil
}

func (s *ToolsService) CreateCustomTool(ctx context.Context, userID uint, in CustomToolInput) (*localmodel.AICustomTool, error) {
	name, method, headersCanon, schema, timeoutSec, requiresApproval, enabled, err := normalizeCustomToolInput(ctx, s.policy, in)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	row := &localmodel.AICustomTool{
		TenantID:         tenant.FromContextOrDefault(ctx),
		Name:             name,
		Description:      strings.TrimSpace(in.Description),
		Method:           method,
		Endpoint:         strings.TrimSpace(in.Endpoint),
		HeadersJSON:      headersCanon,
		InputSchema:      schema,
		TimeoutSec:       timeoutSec,
		RequiresApproval: requiresApproval,
		Enabled:          enabled,
		CreatedBy:        userID,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if err := s.customDAO.CreateContext(ctx, row); err != nil {
		return nil, err
	}
	return row, nil
}

func (s *ToolsService) UpdateCustomTool(ctx context.Context, id uint, in CustomToolInput) (*localmodel.AICustomTool, error) {
	existing, err := s.customDAO.GetContext(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCustomToolNotFound
		}
		return nil, err
	}
	name, method, headersCanon, schema, timeoutSec, requiresApproval, enabled, err := normalizeCustomToolInput(ctx, s.policy, in)
	if err != nil {
		return nil, err
	}
	existing.Name = name
	existing.Description = strings.TrimSpace(in.Description)
	existing.Method = method
	existing.Endpoint = strings.TrimSpace(in.Endpoint)
	existing.HeadersJSON = headersCanon
	existing.InputSchema = schema
	existing.TimeoutSec = timeoutSec
	existing.RequiresApproval = requiresApproval
	existing.Enabled = enabled
	existing.UpdatedAt = time.Now()
	if err := s.customDAO.UpdateContext(ctx, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *ToolsService) DeleteCustomTool(ctx context.Context, id uint) error {
	err := s.customDAO.DeleteContext(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrCustomToolNotFound
	}
	return err
}

// ---- agentcore.DynamicToolProvider implementation ----

func (s *ToolsService) Definitions(ctx context.Context) ([]agentcore.ToolDefinition, error) {
	if s == nil {
		return nil, nil
	}
	var out []agentcore.ToolDefinition

	if servers, err := s.mcpDAO.ListEnabledContext(ctx); err == nil {
		for _, srv := range servers {
			for _, item := range srv.CachedTools {
				out = append(out, s.mcpToolDefinition(srv, item))
			}
		}
	}
	if customTools, err := s.customDAO.ListEnabledContext(ctx); err == nil {
		for _, ct := range customTools {
			out = append(out, s.customToolDefinition(ct))
		}
	}
	return out, nil
}

func (s *ToolsService) Lookup(ctx context.Context, name string) (agentcore.ToolDefinition, agentcore.ToolExecutor, string, error) {
	if s == nil {
		return agentcore.ToolDefinition{}, nil, "", agentcore.ErrToolNotFound
	}
	if strings.HasPrefix(name, "mcp_") {
		return s.lookupMCPTool(ctx, name)
	}
	ct, err := s.customDAO.GetByNameContext(ctx, name)
	if err != nil {
		return agentcore.ToolDefinition{}, nil, "", agentcore.ErrToolNotFound
	}
	def := s.customToolDefinition(*ct)
	hash := hashToolDefinition(def)
	ctCopy := *ct
	exec := func(execCtx context.Context, args agentcore.JSONValue) (agentcore.JSONValue, error) {
		return s.executeCustomTool(execCtx, ctCopy, args)
	}
	return def, exec, hash, nil
}

func (s *ToolsService) lookupMCPTool(ctx context.Context, toolKey string) (agentcore.ToolDefinition, agentcore.ToolExecutor, string, error) {
	parts := strings.SplitN(toolKey, "_", 3)
	if len(parts) < 3 {
		return agentcore.ToolDefinition{}, nil, "", agentcore.ErrToolNotFound
	}
	srvID64, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil || srvID64 == 0 {
		return agentcore.ToolDefinition{}, nil, "", agentcore.ErrToolNotFound
	}
	srv, err := s.mcpDAO.GetContext(ctx, uint(srvID64))
	if err != nil || !srv.Enabled {
		return agentcore.ToolDefinition{}, nil, "", agentcore.ErrToolNotFound
	}
	for _, item := range srv.CachedTools {
		if item.ToolKey == toolKey || buildMCPToolKey(srv.ID, item.Name) == toolKey {
			def := s.mcpToolDefinition(*srv, item)
			hash := hashToolDefinition(def)
			srvCopy := *srv
			remoteName := item.Name
			exec := func(execCtx context.Context, args agentcore.JSONValue) (agentcore.JSONValue, error) {
				return s.executeMCPTool(execCtx, srvCopy, remoteName, args)
			}
			return def, exec, hash, nil
		}
	}
	return agentcore.ToolDefinition{}, nil, "", agentcore.ErrToolNotFound
}

func (s *ToolsService) mcpToolDefinition(srv localmodel.AIMCPServer, item localmodel.MCPToolCacheItem) agentcore.ToolDefinition {
	toolKey := item.ToolKey
	if toolKey == "" {
		toolKey = buildMCPToolKey(srv.ID, item.Name)
	}
	schema := item.InputSchema
	if len(schema) == 0 {
		schema = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	desc := strings.TrimSpace(item.Description)
	if desc == "" {
		desc = fmt.Sprintf("MCP 工具 %s", item.Name)
	}
	// Only MCP tools explicitly annotated readOnlyHint=true and not destructive
	// bypass HITL approval (and become eligible for parallel read-only batching).
	// Unannotated or mutating MCP tools remain fail-closed with RequiresApproval=true.
	readOnly := item.ReadOnlyHint && (item.DestructiveHint == nil || !*item.DestructiveHint)
	requiresApproval := !readOnly
	return agentcore.ToolDefinition{
		Schema:           agentcore.ToolSpecSchema,
		Name:             toolKey,
		Description:      fmt.Sprintf("[MCP:%s] %s", srv.Name, desc),
		ReadOnly:         readOnly,
		RequiresApproval: requiresApproval,
		TimeoutMS:        25_000,
		InputSchema:      agentcore.MustJSONValue(schema),
	}
}

func (s *ToolsService) customToolDefinition(ct localmodel.AICustomTool) agentcore.ToolDefinition {
	schema := ct.InputSchema
	if len(schema) == 0 {
		schema = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	timeoutMS := ct.TimeoutSec * 1000
	if timeoutMS <= 0 {
		timeoutMS = 15_000
	}
	if timeoutMS > 60_000 {
		timeoutMS = 60_000
	}
	readOnly := strings.EqualFold(ct.Method, http.MethodGet) && !ct.RequiresApproval
	requiresApproval := ct.RequiresApproval || !readOnly
	desc := strings.TrimSpace(ct.Description)
	if requiresApproval && !strings.Contains(desc, "审批") {
		desc = "【需审批】" + desc
	}
	return agentcore.ToolDefinition{
		Schema:           agentcore.ToolSpecSchema,
		Name:             ct.Name,
		Description:      desc,
		ReadOnly:         readOnly,
		RequiresApproval: requiresApproval,
		TimeoutMS:        timeoutMS,
		InputSchema:      agentcore.MustJSONValue(schema),
	}
}

func hashToolDefinition(def agentcore.ToolDefinition) string {
	encoded, _ := json.Marshal(def)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (s *ToolsService) executeMCPTool(ctx context.Context, srv localmodel.AIMCPServer, remoteName string, args agentcore.JSONValue) (agentcore.JSONValue, error) {
	if _, err := webhookx.ValidateEndpoint(ctx, srv.Endpoint, s.policy); err != nil {
		return nil, agentcore.NewRecoverableToolError("unsafe_endpoint", err.Error())
	}
	var argMap map[string]any
	if len(bytes.TrimSpace(args)) > 0 {
		if err := json.Unmarshal(args, &argMap); err != nil {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", err.Error())
		}
	}
	var rpcMeta map[string]any
	callCtx := ctx
	if execMeta, ok := agentcore.ToolExecutionMetaFromContext(ctx); ok && strings.TrimSpace(execMeta.IdempotencyKey) != "" {
		idem := strings.TrimSpace(execMeta.IdempotencyKey)
		callCtx = withMCPRequestHeaders(ctx, map[string]string{
			"Idempotency-Key":   idem,
			"X-Idempotency-Key": idem,
		})
		rpcMeta = map[string]any{"idempotencyKey": idem}
	}

	client, err := s.getMCPSession(callCtx, srv)
	if err != nil {
		return nil, agentcore.NewRecoverableToolError("mcp_init_failed", err.Error())
	}
	raw, err := client.CallToolWithMeta(callCtx, remoteName, argMap, rpcMeta)
	if err != nil {
		var toolErr *MCPToolResultError
		if errors.As(err, &toolErr) {
			return nil, agentcore.NewRecoverableToolError("mcp_tool_error", toolErr.Error())
		}
		// Stale pooled session: invalidate and retry once with a fresh session.
		s.mcpPool.Invalidate(srv.ID)
		freshClient, dialErr := s.getMCPSession(callCtx, srv)
		if dialErr != nil {
			return nil, agentcore.NewRecoverableToolError("mcp_call_failed", err.Error())
		}
		raw, err = freshClient.CallToolWithMeta(callCtx, remoteName, argMap, rpcMeta)
		if err != nil {
			if errors.As(err, &toolErr) {
				return nil, agentcore.NewRecoverableToolError("mcp_tool_error", toolErr.Error())
			}
			return nil, agentcore.NewRecoverableToolError("mcp_call_failed", err.Error())
		}
	}
	if len(raw) > 60_000 {
		raw = raw[:60_000]
		return agentcore.NewJSONValue(map[string]any{
			"truncated": true,
			"preview":   string(raw),
		})
	}
	if !json.Valid(raw) {
		return agentcore.NewJSONValue(map[string]any{"output": string(raw)})
	}
	return agentcore.JSONValue(raw), nil
}

func (s *ToolsService) executeCustomTool(ctx context.Context, ct localmodel.AICustomTool, args agentcore.JSONValue) (agentcore.JSONValue, error) {
	u, err := webhookx.ValidateEndpoint(ctx, ct.Endpoint, s.policy)
	if err != nil {
		return nil, agentcore.NewRecoverableToolError("unsafe_endpoint", err.Error())
	}
	headers, _, err := parseHeadersJSON(ct.HeadersJSON)
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(ct.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	client := webhookx.NewClient(s.policy, timeout)

	targetURL := u.String()
	var bodyReader io.Reader
	if strings.EqualFold(ct.Method, http.MethodGet) {
		var argMap map[string]any
		if len(bytes.TrimSpace(args)) > 0 && json.Unmarshal(args, &argMap) == nil && len(argMap) > 0 {
			q := u.Query()
			for k, v := range argMap {
				q.Set(k, fmt.Sprint(v))
			}
			uCopy := *u
			uCopy.RawQuery = url.Values(q).Encode()
			targetURL = uCopy.String()
		}
	} else {
		bodyReader = bytes.NewReader(args)
	}

	req, err := http.NewRequestWithContext(ctx, strings.ToUpper(ct.Method), targetURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(ct.Method, http.MethodGet) {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "GopherForge-Agent-Tool/2.0")
	for k, v := range headers {
		k = strings.TrimSpace(k)
		if k == "" || strings.EqualFold(k, "host") || strings.EqualFold(k, "content-length") {
			continue
		}
		req.Header.Set(k, v)
	}
	if execMeta, ok := agentcore.ToolExecutionMetaFromContext(ctx); ok && strings.TrimSpace(execMeta.IdempotencyKey) != "" {
		idem := strings.TrimSpace(execMeta.IdempotencyKey)
		req.Header.Set("Idempotency-Key", idem)
		req.Header.Set("X-Idempotency-Key", idem)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, agentcore.NewRecoverableToolError("http_request_failed", err.Error())
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 48_000))
	if err != nil {
		return nil, agentcore.NewRecoverableToolError("http_read_failed", err.Error())
	}
	if resp.StatusCode >= 400 {
		return nil, agentcore.NewRecoverableToolError(
			fmt.Sprintf("http_%d", resp.StatusCode),
			strings.TrimSpace(string(respBytes)),
		)
	}
	var parsed any
	if json.Unmarshal(respBytes, &parsed) == nil {
		return agentcore.NewJSONValue(map[string]any{
			"status": resp.StatusCode,
			"data":   parsed,
		})
	}
	return agentcore.NewJSONValue(map[string]any{
		"status": resp.StatusCode,
		"body":   string(respBytes),
	})
}
