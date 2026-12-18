package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"sync"
	"time"
)

var toolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

type registeredTool struct {
	definition ToolDefinition
	execute    ToolExecutor
	hash       string
}

// DynamicToolProvider resolves tenant-scoped dynamic tools (such as synced MCP
// server tools or tenant custom HTTP/Webhook tools) on demand.
type DynamicToolProvider interface {
	Definitions(ctx context.Context) ([]ToolDefinition, error)
	Lookup(ctx context.Context, name string) (ToolDefinition, ToolExecutor, string, error)
}

// ToolRegistry is server-owned; clients can grant registered names (or enabled
// tenant-level MCP / custom tools validated by the server) but cannot supply
// arbitrary executable code in a Run request.
type ToolRegistry struct {
	mu      sync.RWMutex
	tools   map[string]registeredTool
	dynamic DynamicToolProvider
}

func NewToolRegistry() *ToolRegistry {
	return &ToolRegistry{tools: make(map[string]registeredTool)}
}

// SetDynamicProvider attaches a tenant-aware dynamic tool resolver (MCP + custom HTTP tools).
func (r *ToolRegistry) SetDynamicProvider(provider DynamicToolProvider) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.dynamic = provider
	r.mu.Unlock()
}

func (r *ToolRegistry) getDynamicProvider() DynamicToolProvider {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.dynamic
}

func validateDynamicDefinition(definition ToolDefinition) (ToolDefinition, error) {
	if !toolNamePattern.MatchString(definition.Name) {
		return ToolDefinition{}, fmt.Errorf("%w: invalid dynamic tool name %q", ErrValidation, definition.Name)
	}
	if definition.Schema == "" {
		definition.Schema = ToolSpecSchema
	}
	if definition.Schema != ToolSpecSchema || (!definition.ReadOnly && !definition.RequiresApproval) {
		return ToolDefinition{}, ErrUnsafeTool
	}
	if definition.TimeoutMS <= 0 || definition.TimeoutMS > 60_000 || !isJSONObject(definition.InputSchema) {
		return ToolDefinition{}, fmt.Errorf("%w: invalid dynamic tool contract", ErrValidation)
	}
	definition.InputSchema = definition.InputSchema.Clone()
	return definition, nil
}

func (r *ToolRegistry) Register(definition ToolDefinition, execute ToolExecutor) error {
	if execute == nil || !toolNamePattern.MatchString(definition.Name) {
		return fmt.Errorf("%w: invalid tool registration", ErrValidation)
	}
	if definition.Schema == "" {
		definition.Schema = ToolSpecSchema
	}
	if definition.Schema != ToolSpecSchema || (!definition.ReadOnly && !definition.RequiresApproval) {
		return ErrUnsafeTool
	}
	if definition.TimeoutMS <= 0 || definition.TimeoutMS > 60_000 || !isJSONObject(definition.InputSchema) {
		return fmt.Errorf("%w: invalid tool contract", ErrValidation)
	}
	// Keep the server-owned contract independent from the caller's mutable
	// byte slice; published version hashes must not change behind the registry's
	// back.
	definition.InputSchema = definition.InputSchema.Clone()
	encoded, err := json.Marshal(definition)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(encoded)

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[definition.Name]; exists {
		return fmt.Errorf("%w: duplicate tool %s", ErrConflict, definition.Name)
	}
	r.tools[definition.Name] = registeredTool{definition: definition, execute: execute, hash: hex.EncodeToString(digest[:])}
	return nil
}

func (r *ToolRegistry) Definitions() []ToolDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]ToolDefinition, 0, len(r.tools))
	for _, tool := range r.tools {
		definition := tool.definition
		definition.InputSchema = definition.InputSchema.Clone()
		result = append(result, definition)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

// DefinitionsContext merges built-in server tools with the current tenant's
// dynamic tools (MCP synced tools + enabled custom HTTP tools).
func (r *ToolRegistry) DefinitionsContext(ctx context.Context) []ToolDefinition {
	base := r.Definitions()
	dyn := r.getDynamicProvider()
	if dyn == nil || ctx == nil {
		return base
	}
	dynDefs, err := dyn.Definitions(ctx)
	if err != nil || len(dynDefs) == 0 {
		return base
	}
	seen := make(map[string]bool, len(base))
	for _, d := range base {
		seen[d.Name] = true
	}
	for _, d := range dynDefs {
		if seen[d.Name] {
			continue
		}
		validDef, valErr := validateDynamicDefinition(d)
		if valErr != nil {
			continue
		}
		seen[validDef.Name] = true
		base = append(base, validDef)
	}
	sort.Slice(base, func(i, j int) bool { return base[i].Name < base[j].Name })
	return base
}

func (r *ToolRegistry) Resolve(names []string) ([]ToolDefinition, error) {
	return r.ResolveContext(context.Background(), names)
}

func (r *ToolRegistry) ResolveContext(ctx context.Context, names []string) ([]ToolDefinition, error) {
	seen := make(map[string]struct{}, len(names))
	result := make([]ToolDefinition, 0, len(names))
	dyn := r.getDynamicProvider()
	for _, name := range names {
		if _, duplicate := seen[name]; duplicate {
			return nil, fmt.Errorf("%w: duplicate tool %s", ErrValidation, name)
		}
		r.mu.RLock()
		tool, exists := r.tools[name]
		r.mu.RUnlock()
		if exists {
			seen[name] = struct{}{}
			definition := tool.definition
			definition.InputSchema = definition.InputSchema.Clone()
			result = append(result, definition)
			continue
		}
		if dyn != nil && ctx != nil {
			dynDef, exec, _, err := dyn.Lookup(ctx, name)
			if err == nil && exec != nil {
				validDef, valErr := validateDynamicDefinition(dynDef)
				if valErr != nil {
					return nil, valErr
				}
				seen[name] = struct{}{}
				result = append(result, validDef)
				continue
			}
		}
		return nil, fmt.Errorf("%w: %s", ErrToolNotFound, name)
	}
	return result, nil
}

func (r *ToolRegistry) SpecHash(name string) (string, error) {
	return r.SpecHashContext(context.Background(), name)
}

func (r *ToolRegistry) SpecHashContext(ctx context.Context, name string) (string, error) {
	r.mu.RLock()
	tool, exists := r.tools[name]
	dyn := r.dynamic
	r.mu.RUnlock()
	if exists {
		return tool.hash, nil
	}
	if dyn != nil && ctx != nil {
		dynDef, exec, hash, err := dyn.Lookup(ctx, name)
		if err == nil && exec != nil {
			if hash != "" {
				return hash, nil
			}
			validDef, valErr := validateDynamicDefinition(dynDef)
			if valErr != nil {
				return "", valErr
			}
			encoded, mErr := json.Marshal(validDef)
			if mErr != nil {
				return "", mErr
			}
			digest := sha256.Sum256(encoded)
			return hex.EncodeToString(digest[:]), nil
		}
	}
	return "", fmt.Errorf("%w: %s", ErrToolNotFound, name)
}

func (r *ToolRegistry) RequiresApproval(name string) bool {
	return r.RequiresApprovalContext(context.Background(), name)
}

func (r *ToolRegistry) RequiresApprovalContext(ctx context.Context, name string) bool {
	r.mu.RLock()
	tool, exists := r.tools[name]
	dyn := r.dynamic
	r.mu.RUnlock()
	if exists {
		return tool.definition.RequiresApproval
	}
	if dyn != nil && ctx != nil {
		dynDef, exec, _, err := dyn.Lookup(ctx, name)
		if err == nil && exec != nil {
			return dynDef.RequiresApproval || !dynDef.ReadOnly
		}
	}
	return false
}

// IsReadOnlyContext reports whether name is registered as a strictly read-only,
// non-approval tool eligible for parallel batch execution.
func (r *ToolRegistry) IsReadOnlyContext(ctx context.Context, name string) bool {
	r.mu.RLock()
	tool, exists := r.tools[name]
	dyn := r.dynamic
	r.mu.RUnlock()
	if exists {
		return tool.definition.ReadOnly && !tool.definition.RequiresApproval
	}
	if dyn != nil && ctx != nil {
		dynDef, exec, _, err := dyn.Lookup(ctx, name)
		if err == nil && exec != nil {
			return dynDef.ReadOnly && !dynDef.RequiresApproval
		}
	}
	return false
}

func isJSONObject(value JSONValue) bool {
	if !json.Valid(value) || len(value) == 0 || string(value) == "null" {
		return false
	}
	var object map[string]json.RawMessage
	return json.Unmarshal(value, &object) == nil && object != nil
}

func (r *ToolRegistry) Execute(ctx context.Context, name string, arguments JSONValue) (result JSONValue, err error) {
	// 工具实现是服务端代码，但 panic 不应拖垮整个 Worker 进程；将其
	// 收敛为普通工具失败，交给 Run 的租约/账本路径处理。
	defer func() {
		if recover() != nil {
			result = nil
			err = fmt.Errorf("tool %s panicked", name)
		}
	}()
	r.mu.RLock()
	tool, exists := r.tools[name]
	dyn := r.dynamic
	r.mu.RUnlock()
	if !exists {
		if dyn == nil {
			return nil, fmt.Errorf("%w: %s", ErrToolNotFound, name)
		}
		dynDef, dynExec, _, lookupErr := dyn.Lookup(ctx, name)
		if lookupErr != nil || dynExec == nil {
			return nil, fmt.Errorf("%w: %s", ErrToolNotFound, name)
		}
		validDef, valErr := validateDynamicDefinition(dynDef)
		if valErr != nil {
			return nil, valErr
		}
		tool = registeredTool{definition: validDef, execute: dynExec}
	}
	if !json.Valid(arguments) {
		return nil, fmt.Errorf("%w: invalid JSON arguments", ErrValidation)
	}
	if len(tool.definition.InputSchema) > 0 {
		if schemaErr := ValidateJSONAgainstSchema(arguments, tool.definition.InputSchema); schemaErr != nil {
			return nil, NewRecoverableToolError("invalid_arguments", schemaErr.Error())
		}
	}
	deadline := time.Duration(tool.definition.TimeoutMS) * time.Millisecond
	toolCtx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	result, err = tool.execute(toolCtx, arguments.Clone())
	if err != nil {
		return nil, err
	}
	if !json.Valid(result) {
		return nil, fmt.Errorf("tool %s returned invalid JSON", name)
	}
	if len(result) > maxToolResultBytes {
		return nil, fmt.Errorf("tool %s result exceeds 64 KiB", name)
	}
	return result, nil
}
