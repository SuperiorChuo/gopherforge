package agentadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	"github.com/go-admin-kit/services/shared/pkg/observability"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

// ServiceHealthEndpoint names one internal microservice health check URL.
type ServiceHealthEndpoint struct {
	Name string
	URL  string
}

// DefaultServiceHealthEndpoints returns the canonical internal DNS service names
// and readiness probe paths matching Docker Compose, Swarm, and Kubernetes Helm deployments.
func DefaultServiceHealthEndpoints() []ServiceHealthEndpoint {
	return []ServiceHealthEndpoint{
		{Name: "allinone-core", URL: "http://go-admin-kit-allinone:8080/internal/lb-health"},
		{Name: "ai-service", URL: "http://127.0.0.1:8087/api/v1/health/ready"},
		{Name: "notify-service", URL: "http://go-admin-kit-notify:8095/api/v1/notify/health/ready"},
		{Name: "im-service", URL: "http://go-admin-kit-im:8088/api/v1/im/health/ready"},
		{Name: "ticket-service", URL: "http://go-admin-kit-ticket:8094/api/v1/ticket/health/ready"},
		{Name: "bpm-service", URL: "http://go-admin-kit-bpm:8096/api/v1/bpm/health/ready"},
		{Name: "cc-service", URL: "http://go-admin-kit-cc:8089/api/v1/cc/health/ready"},
	}
}

// RegisterMonitorServicesHealth registers a read-only platform observability
// tool that probes internal microservice /health endpoints concurrently.
func RegisterMonitorServicesHealth(registry *agentcore.ToolRegistry, endpoints []ServiceHealthEndpoint) error {
	if registry == nil {
		return fmt.Errorf("monitor_services_health registry is nil")
	}
	if len(endpoints) == 0 {
		endpoints = DefaultServiceHealthEndpoints()
	}
	httpClient := &http.Client{Timeout: 2500 * time.Millisecond, Transport: observability.WrapHTTPTransport(nil)}

	return registry.Register(agentcore.ToolDefinition{
		Schema:      agentcore.ToolSpecSchema,
		Name:        "monitor_services_health",
		Description: "探测平台各核心微服务（allinone-core / ai / notify / im / ticket / bpm / cc）的实时健康状态与延迟",
		ReadOnly:    true,
		TimeoutMS:   8_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"service": map[string]any{"type": "string", "maxLength": 64},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		var in struct {
			Service string `json:"service,omitempty"`
		}
		if len(bytes.TrimSpace(arguments)) > 0 {
			if err := decodeStrictToolArgs(arguments, "monitor_services_health", &in); err != nil {
				return nil, err
			}
		}
		filter := strings.ToLower(strings.TrimSpace(in.Service))
		targets := make([]ServiceHealthEndpoint, 0, len(endpoints))
		for _, ep := range endpoints {
			if filter == "" || strings.Contains(strings.ToLower(ep.Name), filter) {
				targets = append(targets, ep)
			}
		}

		type serviceStatus struct {
			Name       string `json:"name"`
			Healthy    bool   `json:"healthy"`
			StatusCode int    `json:"status_code,omitempty"`
			LatencyMS  int64  `json:"latency_ms"`
			Error      string `json:"error,omitempty"`
		}
		results := make([]serviceStatus, len(targets))
		var wg sync.WaitGroup
		for idx, target := range targets {
			wg.Add(1)
			go func(i int, ep ServiceHealthEndpoint) {
				defer wg.Done()
				started := time.Now()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep.URL, nil)
				if err != nil {
					results[i] = serviceStatus{Name: ep.Name, Healthy: false, Error: err.Error()}
					return
				}
				resp, err := httpClient.Do(req)
				lat := time.Since(started).Milliseconds()
				if err != nil {
					results[i] = serviceStatus{Name: ep.Name, Healthy: false, LatencyMS: lat, Error: err.Error()}
					return
				}
				defer resp.Body.Close()
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				results[i] = serviceStatus{
					Name:       ep.Name,
					Healthy:    resp.StatusCode >= 200 && resp.StatusCode < 300,
					StatusCode: resp.StatusCode,
					LatencyMS:  lat,
				}
			}(idx, target)
		}
		wg.Wait()

		healthyCount := 0
		for _, r := range results {
			if r.Healthy {
				healthyCount++
			}
		}
		return agentcore.NewJSONValue(map[string]any{
			"total":     len(results),
			"healthy":   healthyCount,
			"unhealthy": len(results) - healthyCount,
			"services":  results,
		})
	})
}

// RegisterNotifySendInbox registers an approval-gated tool that sends an
// internal station inbox notification via notify-service.
func RegisterNotifySendInbox(registry *agentcore.ToolRegistry, baseURL, internalToken string) error {
	if registry == nil {
		return fmt.Errorf("notify_send_inbox registry is nil")
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "http://go-admin-kit-notify:8095"
	}
	httpClient := &http.Client{Timeout: 8 * time.Second, Transport: observability.WrapHTTPTransport(nil)}

	return registry.Register(agentcore.ToolDefinition{
		Schema:           agentcore.ToolSpecSchema,
		Name:             "notify_send_inbox",
		Description:      "【需人工审批】通过消息中心向当前租户内的指定用户发送站内通知",
		ReadOnly:         false,
		RequiresApproval: true,
		TimeoutMS:        12_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"user_ids", "title", "content"},
			"properties": map[string]any{
				"user_ids": map[string]any{
					"type":     "array",
					"minItems": 1,
					"maxItems": 20,
					"items":    map[string]any{"type": "integer", "minimum": 1},
				},
				"title":   map[string]any{"type": "string", "minLength": 1, "maxLength": 120},
				"content": map[string]any{"type": "string", "minLength": 1, "maxLength": 4000},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		tenantID, err := tenant.Require(ctx)
		if err != nil {
			return nil, fmt.Errorf("notify_send_inbox requires tenant context")
		}
		if strings.TrimSpace(internalToken) == "" {
			return nil, agentcore.NewRecoverableToolError("notify_unconfigured", "NOTIFY_INTERNAL_TOKEN is not configured")
		}
		var in struct {
			UserIDs []uint `json:"user_ids"`
			Title   string `json:"title"`
			Content string `json:"content"`
		}
		if err := decodeStrictToolArgs(arguments, "notify_send_inbox", &in); err != nil {
			return nil, err
		}
		if len(in.UserIDs) == 0 || strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Content) == "" {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", "user_ids, title, and content are required")
		}

		meta, _ := agentcore.ToolExecutionMetaFromContext(ctx)
		payload := map[string]any{
			"tenant_id": tenantID,
			"user_ids":  in.UserIDs,
			"title":     strings.TrimSpace(in.Title),
			"content":   strings.TrimSpace(in.Content),
		}
		if idem := strings.TrimSpace(meta.IdempotencyKey); idem != "" {
			payload["ref_type"] = "ai_agent_tool"
			payload["ref_id"] = idem
		}
		body, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/v1/notify/internal/send", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Internal-Token", internalToken)
		if idem := strings.TrimSpace(meta.IdempotencyKey); idem != "" {
			req.Header.Set("Idempotency-Key", idem)
			req.Header.Set("X-Idempotency-Key", idem)
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, agentcore.NewRecoverableToolError("notify_unreachable", "notify-service is temporarily unreachable")
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16_384))
		if resp.StatusCode >= 400 {
			return nil, agentcore.NewRecoverableToolError("notify_rejected", fmt.Sprintf("notify-service rejected request (HTTP %d)", resp.StatusCode))
		}
		var parsed any
		if json.Unmarshal(raw, &parsed) == nil {
			return agentcore.NewJSONValue(map[string]any{"sent": true, "response": parsed})
		}
		return agentcore.NewJSONValue(map[string]any{"sent": true, "status": resp.StatusCode})
	})
}

// RegisterBPMStartProcess registers an approval-gated tool that starts a BPM
// approval workflow instance via bpm-service's internal API.
func RegisterBPMStartProcess(registry *agentcore.ToolRegistry, baseURL, internalToken string) error {
	if registry == nil {
		return fmt.Errorf("bpm_start_process registry is nil")
	}
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "http://go-admin-kit-bpm:8096"
	}
	httpClient := &http.Client{Timeout: 10 * time.Second, Transport: observability.WrapHTTPTransport(nil)}

	return registry.Register(agentcore.ToolDefinition{
		Schema:           agentcore.ToolSpecSchema,
		Name:             "bpm_start_process",
		Description:      "【需人工审批】通过审批流引擎（BPM）发起一个内部业务审批流程实例",
		ReadOnly:         false,
		RequiresApproval: true,
		TimeoutMS:        15_000,
		InputSchema: agentcore.MustJSONValue(map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"definition_key", "title"},
			"properties": map[string]any{
				"definition_key": map[string]any{"type": "string", "minLength": 1, "maxLength": 64},
				"title":          map[string]any{"type": "string", "minLength": 1, "maxLength": 200},
				"variables":      map[string]any{"type": "object"},
			},
		}),
	}, func(ctx context.Context, arguments agentcore.JSONValue) (agentcore.JSONValue, error) {
		tenantID, err := tenant.Require(ctx)
		if err != nil {
			return nil, fmt.Errorf("bpm_start_process requires tenant context")
		}
		if strings.TrimSpace(internalToken) == "" {
			return nil, agentcore.NewRecoverableToolError("bpm_unconfigured", "BPM_INTERNAL_TOKEN is not configured")
		}
		var in struct {
			DefinitionKey string         `json:"definition_key"`
			Title         string         `json:"title"`
			Variables     map[string]any `json:"variables,omitempty"`
		}
		if err := decodeStrictToolArgs(arguments, "bpm_start_process", &in); err != nil {
			return nil, err
		}
		if strings.TrimSpace(in.DefinitionKey) == "" || strings.TrimSpace(in.Title) == "" {
			return nil, agentcore.NewRecoverableToolError("invalid_arguments", "definition_key and title are required")
		}
		meta, _ := agentcore.ToolExecutionMetaFromContext(ctx)
		initiatorID := meta.ActorID
		if initiatorID == 0 {
			initiatorID = 1
		}
		bizID := fmt.Sprintf("agent-run-%d-%d", meta.RunID, time.Now().Unix())
		if meta.IdempotencyKey != "" {
			bizID = meta.IdempotencyKey
		}

		body, _ := json.Marshal(map[string]any{
			"definition_key":  strings.TrimSpace(in.DefinitionKey),
			"title":           strings.TrimSpace(in.Title),
			"biz_type":        "ai_agent",
			"biz_id":          bizID,
			"initiator_id":    initiatorID,
			"variables":       in.Variables,
			"idempotency_key": meta.IdempotencyKey,
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/v1/bpm/internal/instances", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Internal-Token", internalToken)
		req.Header.Set("X-Tenant-ID", fmt.Sprintf("%d", tenantID))
		if meta.IdempotencyKey != "" {
			req.Header.Set("Idempotency-Key", meta.IdempotencyKey)
			req.Header.Set("X-Idempotency-Key", meta.IdempotencyKey)
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, agentcore.NewRecoverableToolError("bpm_unreachable", "bpm-service is temporarily unreachable")
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16_384))
		if resp.StatusCode >= 400 {
			return nil, agentcore.NewRecoverableToolError("bpm_rejected", fmt.Sprintf("bpm-service rejected request (HTTP %d)", resp.StatusCode))
		}
		var parsed any
		if json.Unmarshal(raw, &parsed) == nil {
			return agentcore.NewJSONValue(map[string]any{"started": true, "response": parsed})
		}
		return agentcore.NewJSONValue(map[string]any{"started": true, "status": resp.StatusCode})
	})
}
