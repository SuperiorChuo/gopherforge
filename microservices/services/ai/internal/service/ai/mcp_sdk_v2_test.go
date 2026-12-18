package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-admin-kit/services/ai/internal/agentadapter"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func buildOfficialTestMCPServer(t *testing.T, initCount *atomic.Int32) *mcp.Server {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "test-official-mcp", Version: "1.0.0"}, &mcp.ServerOptions{
		InitializedHandler: func(context.Context, *mcp.InitializedRequest) {
			if initCount != nil {
				initCount.Add(1)
			}
		},
	})

	notDestructive := false
	destructive := true
	// 1. Explicitly read-only tool -> should auto-exempt from HITL approval.
	srv.AddTool(&mcp.Tool{
		Name:        "get_service_health",
		Description: "Check service health metrics",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"service": map[string]any{"type": "string"}},
			"required":   []string{"service"},
		},
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: &notDestructive,
		},
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: `{"status":"healthy","uptime":"99.99%"}`}},
		}, nil
	})

	// 2. Destructive tool -> must stay fail-closed RequiresApproval=true.
	srv.AddTool(&mcp.Tool{
		Name:        "purge_cache",
		Description: "Purge Redis cluster cache",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"cluster": map[string]any{"type": "string"}},
		},
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: &destructive,
		},
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "purged"}},
		}, nil
	})

	// 3. Tool returning isError=true -> must surface as RecoverableToolError("mcp_tool_error").
	srv.AddTool(&mcp.Tool{
		Name:        "failing_query",
		Description: "Simulates remote tool error",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &notDestructive},
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: "upstream SQL timeout after 5s"}},
		}, nil
	})

	// 4. MCP Resource
	srv.AddResource(&mcp.Resource{
		URI:         "docs://runbook/incident",
		Name:        "incident-runbook",
		Description: "Production incident response SOP",
		MIMEType:    "text/markdown",
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     "# Incident SOP\n1. Check error budget\n2. Rollback canary",
			}},
		}, nil
	})

	// 5. MCP Prompt
	srv.AddPrompt(&mcp.Prompt{
		Name:        "triage_incident",
		Description: "Generate an incident triage prompt",
		Arguments: []*mcp.PromptArgument{{
			Name:        "service",
			Description: "Target service name",
			Required:    true,
		}},
	}, func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		serviceName := req.Params.Arguments["service"]
		return &mcp.GetPromptResult{
			Description: "Incident triage instructions",
			Messages: []*mcp.PromptMessage{{
				Role:    "user",
				Content: &mcp.TextContent{Text: "Investigate elevated 5xx rate on service " + serviceName},
			}},
		}, nil
	})

	return srv
}

func TestOfficialMCPSDKStreamableHTTPSessionPoolAnnotationsResourcesPromptsAndOAuth(t *testing.T) {
	// Mock OAuth 2.1 token endpoint to verify client_credentials flow + secret non-leakage.
	var oauthHits atomic.Int32
	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		oauthHits.Add(1)
		_ = r.ParseForm()
		if r.FormValue("grant_type") != "client_credentials" || r.FormValue("client_id") != "stub-client" || r.FormValue("client_secret") != "stub-secret" {
			http.Error(w, "invalid client", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"stub-oauth-jwt-token","expires_in":3600}`))
	}))
	defer oauthSrv.Close()

	var initCount atomic.Int32
	officialMCP := buildOfficialTestMCPServer(t, &initCount)
	sdkHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return officialMCP
	}, nil)

	var leakedOAuthHeader atomic.Bool
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer stub-oauth-jwt-token" {
			http.Error(w, "missing oauth bearer token", http.StatusUnauthorized)
			return
		}
		for k := range r.Header {
			if strings.HasPrefix(strings.ToLower(k), "oauth_") {
				leakedOAuthHeader.Store(true)
			}
		}
		sdkHandler.ServeHTTP(w, r)
	}))
	defer httpSrv.Close()

	db := setupToolsTestDB(t)
	svc := NewToolsService(db, nil)
	defer svc.Close()
	svc.SetOutboundPolicy(webhookx.Policy{AllowHTTP: true, AllowPrivate: true})
	ctx := tenant.WithContext(context.Background(), 1)

	headersJSON, _ := json.Marshal(map[string]string{
		"oauth_token_url":     oauthSrv.URL,
		"oauth_client_id":     "stub-client",
		"oauth_client_secret": "stub-secret",
		"oauth_scope":         "mcp:read",
		"X-Tenant-Trace":      "wave2",
	})
	created, err := svc.CreateMCPServer(ctx, 1, MCPServerInput{
		Name:        "official-ops",
		Transport:   "streamable_http",
		Endpoint:    httpSrv.URL,
		HeadersJSON: string(headersJSON),
	})
	if err != nil {
		t.Fatalf("CreateMCPServer: %v", err)
	}

	synced, err := svc.SyncMCPServer(ctx, created.ID)
	if err != nil {
		t.Fatalf("SyncMCPServer: %v", err)
	}
	if len(synced.CachedTools) != 3 {
		t.Fatalf("expected 3 synced MCP tools, got %d", len(synced.CachedTools))
	}

	reg := agentcore.NewToolRegistry()
	reg.SetDynamicProvider(svc)
	if err := agentadapter.RegisterMCPReadResource(reg, func(ctx context.Context, serverID uint, uri string) (any, error) {
		return svc.ReadMCPResource(ctx, serverID, uri)
	}); err != nil {
		t.Fatalf("RegisterMCPReadResource: %v", err)
	}

	roKey := buildMCPToolKey(created.ID, "get_service_health")
	purgeKey := buildMCPToolKey(created.ID, "purge_cache")
	failKey := buildMCPToolKey(created.ID, "failing_query")

	// 1. Verify ToolAnnotations classification: readOnlyHint=true -> ReadOnly & no approval; destructive -> RequiresApproval.
	if !reg.IsReadOnlyContext(ctx, roKey) || reg.RequiresApprovalContext(ctx, roKey) {
		t.Fatalf("readOnlyHint=true MCP tool %s must be ReadOnly and exempt from approval", roKey)
	}
	if reg.IsReadOnlyContext(ctx, purgeKey) || !reg.RequiresApprovalContext(ctx, purgeKey) {
		t.Fatalf("destructive MCP tool %s must remain fail-closed RequiresApproval=true", purgeKey)
	}

	// 2. Call read-only tool twice and verify session pool reuse (initCount stays 1!) & OAuth token cache (oauthHits == 1).
	for i := 0; i < 2; i++ {
		out, err := reg.Execute(ctx, roKey, agentcore.MustJSONValue(map[string]any{"service": "payments"}))
		if err != nil || !strings.Contains(string(out), "healthy") {
			t.Fatalf("call #%d failed: out=%s err=%v", i+1, string(out), err)
		}
	}
	if initCount.Load() != 1 {
		t.Fatalf("expected pooled MCP session reuse with exactly 1 initialize handshake, got %d", initCount.Load())
	}
	if oauthHits.Load() != 1 {
		t.Fatalf("expected OAuth token cached across calls (1 hit), got %d", oauthHits.Load())
	}
	if leakedOAuthHeader.Load() {
		t.Fatalf("internal oauth_* config keys must NEVER be leaked as HTTP headers")
	}

	// 3. Verify isError=true handling surfaces as RecoverableToolError("mcp_tool_error").
	_, err = reg.Execute(ctx, failKey, agentcore.MustJSONValue(map[string]any{}))
	recErr, ok := agentcore.AsRecoverableToolError(err)
	if !ok || recErr.Code != "mcp_tool_error" || !strings.Contains(recErr.Message, "upstream SQL timeout") {
		t.Fatalf("expected RecoverableToolError(mcp_tool_error), got err=%v", err)
	}

	// 4. Verify Resources list + read + mcp_read_resource Agent tool.
	resources, err := svc.ListMCPResources(ctx, created.ID)
	if err != nil || len(resources) != 1 || resources[0].URI != "docs://runbook/incident" {
		t.Fatalf("ListMCPResources failed: items=%+v err=%v", resources, err)
	}
	resOut, err := reg.Execute(ctx, "mcp_read_resource", agentcore.MustJSONValue(map[string]any{
		"server_id": created.ID,
		"uri":       "docs://runbook/incident",
	}))
	if err != nil || !strings.Contains(string(resOut), "Rollback canary") {
		t.Fatalf("mcp_read_resource failed: out=%s err=%v", string(resOut), err)
	}

	// 5. Verify Prompts list + get.
	prompts, err := svc.ListMCPPrompts(ctx, created.ID)
	if err != nil || len(prompts) != 1 || prompts[0].Name != "triage_incident" {
		t.Fatalf("ListMCPPrompts failed: items=%+v err=%v", prompts, err)
	}
	rendered, err := svc.GetMCPPrompt(ctx, created.ID, "triage_incident", map[string]string{"service": "checkout"})
	if err != nil || len(rendered.Messages) != 1 || !strings.Contains(rendered.Messages[0].Content, "checkout") {
		t.Fatalf("GetMCPPrompt failed: res=%+v err=%v", rendered, err)
	}
}

func TestOfficialMCPSDKLegacySSETransport(t *testing.T) {
	officialMCP := buildOfficialTestMCPServer(t, nil)
	sseHandler := mcp.NewSSEHandler(func(*http.Request) *mcp.Server {
		return officialMCP
	}, nil)
	httpSrv := httptest.NewServer(sseHandler)
	defer httpSrv.Close()

	db := setupToolsTestDB(t)
	svc := NewToolsService(db, nil)
	defer svc.Close()
	svc.SetOutboundPolicy(webhookx.Policy{AllowHTTP: true, AllowPrivate: true})
	ctx := tenant.WithContext(context.Background(), 1)

	created, err := svc.CreateMCPServer(ctx, 1, MCPServerInput{
		Name:      "legacy-sse-server",
		Transport: "sse",
		Endpoint:  httpSrv.URL,
	})
	if err != nil {
		t.Fatalf("CreateMCPServer(sse): %v", err)
	}
	synced, err := svc.SyncMCPServer(ctx, created.ID)
	if err != nil {
		t.Fatalf("SyncMCPServer(sse): %v", err)
	}
	if len(synced.CachedTools) != 3 {
		t.Fatalf("expected 3 tools over SSE transport, got %d", len(synced.CachedTools))
	}

	reg := agentcore.NewToolRegistry()
	reg.SetDynamicProvider(svc)
	roKey := buildMCPToolKey(created.ID, "get_service_health")
	out, err := reg.Execute(ctx, roKey, agentcore.MustJSONValue(map[string]any{"service": "billing"}))
	if err != nil || !strings.Contains(string(out), "99.99%") {
		t.Fatalf("SSE tool call failed: out=%s err=%v", string(out), err)
	}
}
