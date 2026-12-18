package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

func setupToolsTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&localmodel.AIMCPServer{}, &localmodel.AICustomTool{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestToolsServiceMCPSyncAndDynamicExecution(t *testing.T) {
	// Mock MCP server speaking Streamable HTTP (JSON for initialize & tools/list, SSE for tools/call).
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mcp-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     int64          `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		switch req.Method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Mcp-Session-Id", "sess-123")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26","capabilities":{"tools":{}}}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"search-issues","description":"Search GitHub issues","inputSchema":{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}}]}}`))
		case "tools/call":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":3,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"found 2 issues\"}]}}\n\n"))
		default:
			http.Error(w, "unknown method", http.StatusBadRequest)
		}
	}))
	defer mcpSrv.Close()

	db := setupToolsTestDB(t)
	svc := NewToolsService(db, nil)
	ctx := tenant.WithContext(context.Background(), 1)

	// Default production policy must reject loopback SSRF endpoint.
	if _, err := svc.CreateMCPServer(ctx, 1, MCPServerInput{
		Name:     "blocked",
		Endpoint: mcpSrv.URL,
	}); !errors.Is(err, webhookx.ErrUnsafeEndpoint) {
		t.Fatalf("expected SSRF block for loopback MCP server, got %v", err)
	}

	// Allow loopback for test execution.
	svc.SetOutboundPolicy(webhookx.Policy{AllowHTTP: true, AllowPrivate: true})

	srv, err := svc.CreateMCPServer(ctx, 1, MCPServerInput{
		Name:      "github",
		Endpoint:  mcpSrv.URL,
		AuthToken: "mcp-secret",
	})
	if err != nil {
		t.Fatalf("CreateMCPServer() error = %v", err)
	}
	if srv.AuthToken != "********" {
		t.Fatalf("expected masked auth_token, got %q", srv.AuthToken)
	}

	synced, err := svc.SyncMCPServer(ctx, srv.ID)
	if err != nil {
		t.Fatalf("SyncMCPServer() error = %v", err)
	}
	if len(synced.CachedTools) != 1 || synced.CachedTools[0].Name != "search-issues" {
		t.Fatalf("unexpected cached tools: %+v", synced.CachedTools)
	}
	toolKey := synced.CachedTools[0].ToolKey

	// Wire into agentcore.ToolRegistry and verify resolve + HITL flag + execution!
	reg := agentcore.NewToolRegistry()
	reg.SetDynamicProvider(svc)

	defs := reg.DefinitionsContext(ctx)
	if len(defs) != 1 || defs[0].Name != toolKey || !defs[0].RequiresApproval {
		t.Fatalf("unexpected dynamic definitions: %+v", defs)
	}
	if !reg.RequiresApprovalContext(ctx, toolKey) {
		t.Fatalf("MCP tool must require HITL approval by default")
	}

	out, err := reg.Execute(ctx, toolKey, agentcore.MustJSONValue(map[string]any{"q": "bug"}))
	if err != nil {
		t.Fatalf("reg.Execute(MCP tool) error = %v", err)
	}
	if !strings.Contains(string(out), "found 2 issues") {
		t.Fatalf("unexpected MCP execution output: %s", string(out))
	}
}

func TestToolsServiceCustomHTTPTool(t *testing.T) {
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Query().Get("sku") != "GF-200" {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		if r.Header.Get("X-Custom") != "ok" {
			http.Error(w, "missing header", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sku":"GF-200","stock":42}`))
	}))
	defer apiSrv.Close()

	db := setupToolsTestDB(t)
	svc := NewToolsService(db, nil)
	svc.SetOutboundPolicy(webhookx.Policy{AllowHTTP: true, AllowPrivate: true})
	ctx := tenant.WithContext(context.Background(), 1)

	noApproval := false
	created, err := svc.CreateCustomTool(ctx, 1, CustomToolInput{
		Name:             "inventory_lookup",
		Description:      "查询 SKU 库存",
		Method:           "GET",
		Endpoint:         apiSrv.URL,
		HeadersJSON:      `{"X-Custom":"ok"}`,
		RequiresApproval: &noApproval,
	})
	if err != nil {
		t.Fatalf("CreateCustomTool() error = %v", err)
	}
	if created.RequiresApproval {
		t.Fatalf("GET tool with requires_approval=false should remain read-only")
	}

	// Non-GET tool must force requires_approval=true for HITL safety.
	postTool, err := svc.CreateCustomTool(ctx, 1, CustomToolInput{
		Name:             "order_refund",
		Description:      "发起退款",
		Method:           "POST",
		Endpoint:         apiSrv.URL,
		RequiresApproval: &noApproval,
	})
	if err != nil {
		t.Fatalf("CreateCustomTool(POST) error = %v", err)
	}
	if !postTool.RequiresApproval {
		t.Fatalf("POST custom tool must enforce requires_approval=true")
	}

	reg := agentcore.NewToolRegistry()
	reg.SetDynamicProvider(svc)
	out, err := reg.Execute(ctx, "inventory_lookup", agentcore.MustJSONValue(map[string]any{"sku": "GF-200"}))
	if err != nil {
		t.Fatalf("Execute(inventory_lookup) error = %v", err)
	}
	if !strings.Contains(string(out), `"stock":42`) {
		t.Fatalf("unexpected custom tool output: %s", string(out))
	}
}

func TestSideEffectToolsPropagateIdempotencyKeyToMCPAndCustomHTTP(t *testing.T) {
	var gotMCPHeader, gotMCPMetaKey string
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     int64          `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		switch req.Method {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26","capabilities":{"tools":{}}}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"create-ticket","description":"Create ticket","inputSchema":{"type":"object"}}]}}`))
		case "tools/call":
			gotMCPHeader = r.Header.Get("Idempotency-Key")
			if meta, ok := req.Params["_meta"].(map[string]any); ok {
				gotMCPMetaKey, _ = meta["idempotencyKey"].(string)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"created"}]}}`))
		}
	}))
	defer mcpSrv.Close()

	var gotHTTPHeader, gotHTTPXHeader string
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHTTPHeader = r.Header.Get("Idempotency-Key")
		gotHTTPXHeader = r.Header.Get("X-Idempotency-Key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"refunded":true}`))
	}))
	defer httpSrv.Close()

	db := setupToolsTestDB(t)
	svc := NewToolsService(db, nil)
	svc.SetOutboundPolicy(webhookx.Policy{AllowHTTP: true, AllowPrivate: true})
	baseCtx := tenant.WithContext(context.Background(), 1)

	srv, err := svc.CreateMCPServer(baseCtx, 1, MCPServerInput{Name: "ops", Endpoint: mcpSrv.URL})
	if err != nil {
		t.Fatal(err)
	}
	synced, err := svc.SyncMCPServer(baseCtx, srv.ID)
	if err != nil || len(synced.CachedTools) != 1 {
		t.Fatalf("sync mcp: %+v err=%v", synced, err)
	}
	if _, err := svc.CreateCustomTool(baseCtx, 1, CustomToolInput{
		Name:        "refund_post",
		Description: "退款",
		Method:      "POST",
		Endpoint:    httpSrv.URL,
	}); err != nil {
		t.Fatal(err)
	}

	reg := agentcore.NewToolRegistry()
	reg.SetDynamicProvider(svc)

	mcpCtx := agentcore.WithToolExecutionMeta(baseCtx, agentcore.ToolExecutionMeta{RunID: 7, ActorID: 3, IdempotencyKey: "idem-mcp-001"})
	if _, err := reg.Execute(mcpCtx, synced.CachedTools[0].ToolKey, agentcore.MustJSONValue(map[string]any{})); err != nil {
		t.Fatalf("execute mcp: %v", err)
	}
	if gotMCPHeader != "idem-mcp-001" || gotMCPMetaKey != "idem-mcp-001" {
		t.Fatalf("MCP idempotency = header:%q meta:%q, want idem-mcp-001", gotMCPHeader, gotMCPMetaKey)
	}

	httpCtx := agentcore.WithToolExecutionMeta(baseCtx, agentcore.ToolExecutionMeta{RunID: 7, ActorID: 3, IdempotencyKey: "idem-http-002"})
	if _, err := reg.Execute(httpCtx, "refund_post", agentcore.MustJSONValue(map[string]any{"order_id": "O-1"})); err != nil {
		t.Fatalf("execute custom http: %v", err)
	}
	if gotHTTPHeader != "idem-http-002" || gotHTTPXHeader != "idem-http-002" {
		t.Fatalf("HTTP idempotency = (%q, %q), want idem-http-002", gotHTTPHeader, gotHTTPXHeader)
	}
}
