package agentadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// MCPResourceReaderFunc reads an MCP resource URI from a tenant's enabled MCP server.
type MCPResourceReaderFunc func(ctx context.Context, serverID uint, uri string) (any, error)

type mcpReadResourceInput struct {
	ServerID uint   `json:"server_id"`
	URI      string `json:"uri"`
}

// RegisterMCPReadResource exposes a read-only Agent tool allowing Agents to read
// MCP Resources (documents, schemas, logs, configs) from configured MCP servers.
func RegisterMCPReadResource(registry *agentcore.ToolRegistry, readFn MCPResourceReaderFunc) error {
	if registry == nil || readFn == nil {
		return fmt.Errorf("mcp_read_resource adapter is not configured")
	}
	return registry.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "mcp_read_resource",
		Description: "读取当前租户已启用 MCP Server 暴露的只读资源（Resource URI）内容",
		ReadOnly:    true,
		TimeoutMS:   15_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"server_id", "uri"},
			"properties": map[string]any{
				"server_id": map[string]any{"type": "integer", "minimum": 1},
				"uri":       map[string]any{"type": "string", "minLength": 1, "maxLength": 2000},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		if _, err := tenant.Require(ctx); err != nil {
			return nil, fmt.Errorf("mcp_read_resource requires tenant context")
		}
		decoder := json.NewDecoder(bytes.NewReader(arguments))
		decoder.DisallowUnknownFields()
		var input mcpReadResourceInput
		if err := decoder.Decode(&input); err != nil {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", fmt.Sprintf("invalid mcp_read_resource arguments: %v", err))
		}
		if err := ensureJSONEOF(decoder); err != nil {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", err.Error())
		}
		input.URI = strings.TrimSpace(input.URI)
		if input.ServerID == 0 || input.URI == "" || utf8.RuneCountInString(input.URI) > 2000 {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", "server_id must be >= 1 and uri must be 1..2000 characters")
		}
		res, err := readFn(ctx, input.ServerID, input.URI)
		if err != nil {
			if logger.Logger != nil {
				logger.Warn("agent mcp_read_resource failed",
					logger.Err(err),
					logger.Uint("server_id", input.ServerID),
					logger.String("uri", input.URI))
			}
			return nil, agentcore.NewRecoverableToolError("mcp_resource_read_failed", "failed to read MCP resource")
		}
		out, err := agentcore.NewJSONValue(res)
		if err != nil {
			return nil, err
		}
		if len(out) > 60_000 {
			return agentcore.NewJSONValue(map[string]any{
				"uri":       input.URI,
				"truncated": true,
				"preview":   string(out[:60_000]),
			})
		}
		return out, nil
	})
}
