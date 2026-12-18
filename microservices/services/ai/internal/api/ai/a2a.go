package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// A2AAgentCard follows the Agent-to-Agent (A2A) discovery card schema so external
// orchestrators can inspect capabilities and skills of a published GopherForge Agent.
type A2AAgentCard struct {
	Name               string         `json:"name"`
	Description        string         `json:"description"`
	URL                string         `json:"url"`
	Version            string         `json:"version"`
	ProtocolVersion    string         `json:"protocolVersion"`
	Capabilities       map[string]any `json:"capabilities"`
	DefaultInputModes  []string       `json:"defaultInputModes"`
	DefaultOutputModes []string       `json:"defaultOutputModes"`
	Skills             []A2ASkill     `json:"skills"`
}

type A2ASkill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags,omitempty"`
}

func (h *Handler) buildA2AAgentCard(ctx context.Context, c *gin.Context, agentID uint64, endpointPath string) (*A2AAgentCard, error) {
	def, err := h.agents.GetDefinition(ctx, agentID)
	if err != nil {
		return nil, err
	}
	verStr := "0.0.0"
	skills := []A2ASkill{
		{
			ID:          def.AgentKey,
			Name:        def.Name,
			Description: def.Description,
			Tags:        []string{"agent"},
		},
	}
	if versions, vErr := h.agents.ListVersions(ctx, agentID); vErr == nil && len(versions) > 0 {
		latest := versions[0]
		verStr = fmt.Sprintf("v%d", latest.Version)
		if names, tErr := latest.ToolNames(); tErr == nil {
			for _, tn := range names {
				skills = append(skills, A2ASkill{
					ID:          "tool:" + tn,
					Name:        tn,
					Description: "Enabled tool capability: " + tn,
					Tags:        []string{"tool"},
				})
			}
		}
	}
	scheme := "http"
	if c.Request != nil && (c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")) {
		scheme = "https"
	}
	host := ""
	if c.Request != nil {
		host = c.Request.Host
	}
	rpcURL := endpointPath
	if host != "" {
		rpcURL = scheme + "://" + host + endpointPath
	}
	return &A2AAgentCard{
		Name:               def.Name,
		Description:        def.Description,
		URL:                rpcURL,
		Version:            verStr,
		ProtocolVersion:    "0.2",
		Capabilities:       map[string]any{"streaming": false, "pushNotifications": false, "stateTransitionHistory": true},
		DefaultInputModes:  []string{"text"},
		DefaultOutputModes: []string{"text"},
		Skills:             skills,
	}, nil
}

// GetAgentCard serves the A2A Agent Card for authenticated console callers.
// GET /api/v1/ai/a2a/agents/:id/agent-card.json
func (h *Handler) GetAgentCard(c *gin.Context) {
	if !h.requireAgentService(c) {
		return
	}
	id, ok := parseAgentID(c, "id")
	if !ok {
		return
	}
	card, err := h.buildA2AAgentCard(c.Request.Context(), c, id, fmt.Sprintf("/api/v1/ai/gateway/v1/a2a/agents/%d", id))
	if err != nil {
		writeAgentError(c, err)
		return
	}
	response.Success(c, card)
}

// GatewayGetAgentCard serves the A2A Agent Card via external Gateway API key auth.
// GET /v1/a2a/agents/:id/agent-card.json & /api/v1/ai/gateway/v1/a2a/agents/:id/agent-card.json
func (h *Handler) GatewayGetAgentCard(c *gin.Context) {
	key, tCtx, ok := h.authenticateGateway(c, "agents")
	if !ok {
		return
	}
	if h.agents == nil {
		openAIError(c, http.StatusServiceUnavailable, "server_error", "agents_unavailable", "agent kernel unavailable")
		return
	}
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_agent_id", "invalid agent id")
		return
	}
	if err := h.gateway.CheckAgentAllowed(key, id); err != nil {
		openAIError(c, http.StatusForbidden, "permission_error", "agent_denied", "api key is not permitted for this agent")
		return
	}
	card, err := h.buildA2AAgentCard(tCtx, c, id, fmt.Sprintf("/api/v1/ai/gateway/v1/a2a/agents/%d", id))
	if err != nil {
		openAIError(c, http.StatusNotFound, "invalid_request_error", "agent_not_found", err.Error())
		return
	}
	c.JSON(http.StatusOK, card)
}

type a2aRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func a2aRPCError(c *gin.Context, id any, code int, msg string) {
	c.JSON(http.StatusOK, gin.H{
		"jsonrpc": "2.0",
		"id":      id,
		"error": gin.H{
			"code":    code,
			"message": msg,
		},
	})
}

func mapRunStatusToA2AState(status string) string {
	switch status {
	case agentcore.RunQueued:
		return "submitted"
	case agentcore.RunRunning, agentcore.RunCancelling, agentcore.RunWaitingSubAgent:
		return "working"
	case agentcore.RunWaitingApproval:
		return "input-required"
	case agentcore.RunSucceeded:
		return "completed"
	case agentcore.RunCancelled:
		return "canceled"
	case agentcore.RunFailed:
		return "failed"
	default:
		return "unknown"
	}
}

func formatA2ATask(run *agentcore.AgentRun) gin.H {
	state := mapRunStatusToA2AState(run.Status)
	task := gin.H{
		"id":        strconv.FormatUint(run.ID, 10),
		"sessionId": run.SessionID,
		"status": gin.H{
			"state":     state,
			"timestamp": run.UpdatedAt,
		},
	}
	if run.Output != "" {
		task["artifacts"] = []gin.H{
			{
				"name": "response",
				"parts": []gin.H{
					{"type": "text", "text": run.Output},
				},
			},
		}
	}
	if run.ErrorMessage != "" {
		task["status"].(gin.H)["message"] = gin.H{
			"role":  "agent",
			"parts": []gin.H{{"type": "text", "text": run.ErrorMessage}},
		}
	}
	return task
}

// GatewayA2ARPC handles A2A JSON-RPC 2.0 requests (tasks/send, tasks/get, tasks/cancel).
// POST /v1/a2a/agents/:id & /api/v1/ai/gateway/v1/a2a/agents/:id
func (h *Handler) GatewayA2ARPC(c *gin.Context) {
	key, tCtx, ok := h.authenticateGateway(c, "agents")
	if !ok {
		return
	}
	if h.agents == nil {
		openAIError(c, http.StatusServiceUnavailable, "server_error", "agents_unavailable", "agent kernel unavailable")
		return
	}
	agentID, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || agentID == 0 {
		openAIError(c, http.StatusBadRequest, "invalid_request_error", "invalid_agent_id", "invalid agent id")
		return
	}
	if err := h.gateway.CheckAgentAllowed(key, agentID); err != nil {
		openAIError(c, http.StatusForbidden, "permission_error", "agent_denied", "api key is not permitted for this agent")
		return
	}

	var req a2aRPCRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		a2aRPCError(c, nil, -32700, "parse error")
		return
	}
	actorID := uint64(key.UserID)
	if actorID == 0 {
		actorID = 1
	}

	switch strings.TrimSpace(req.Method) {
	case "tasks/send":
		var params struct {
			ID      string `json:"id"`
			Message struct {
				Role  string `json:"role"`
				Parts []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"message"`
			Input string `json:"input"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			a2aRPCError(c, req.ID, -32602, "invalid params")
			return
		}
		var parts []string
		for _, p := range params.Message.Parts {
			if strings.TrimSpace(p.Text) != "" {
				parts = append(parts, strings.TrimSpace(p.Text))
			}
		}
		inputText := strings.TrimSpace(strings.Join(parts, "\n"))
		if inputText == "" {
			inputText = strings.TrimSpace(params.Input)
		}
		if inputText == "" {
			a2aRPCError(c, req.ID, -32602, "message text is required")
			return
		}
		idemKey := ""
		if strings.TrimSpace(params.ID) != "" {
			idemKey = "a2a-" + strings.TrimSpace(params.ID)
		}
		res, err := h.agents.CreateRun(tCtx, agentID, actorID, agentcore.CreateRunInput{
			Input:          inputText,
			IdempotencyKey: idemKey,
		})
		if err != nil {
			a2aRPCError(c, req.ID, -32000, err.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  formatA2ATask(res.Run),
		})

	case "tasks/get":
		var params struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			a2aRPCError(c, req.ID, -32602, "invalid params")
			return
		}
		runID, parseErr := strconv.ParseUint(strings.TrimSpace(params.ID), 10, 64)
		if parseErr != nil || runID == 0 {
			a2aRPCError(c, req.ID, -32602, "valid numeric task id is required")
			return
		}
		run, err := h.agents.GetRun(tCtx, runID)
		if err != nil {
			a2aRPCError(c, req.ID, -32001, err.Error())
			return
		}
		if run.AgentDefinitionID != agentID {
			a2aRPCError(c, req.ID, -32001, "task not found for this agent")
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  formatA2ATask(run),
		})

	case "tasks/cancel":
		var params struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			a2aRPCError(c, req.ID, -32602, "invalid params")
			return
		}
		runID, parseErr := strconv.ParseUint(strings.TrimSpace(params.ID), 10, 64)
		if parseErr != nil || runID == 0 {
			a2aRPCError(c, req.ID, -32602, "valid numeric task id is required")
			return
		}
		existing, err := h.agents.GetRun(tCtx, runID)
		if err != nil || existing.AgentDefinitionID != agentID {
			a2aRPCError(c, req.ID, -32001, "task not found for this agent")
			return
		}
		run, err := h.agents.CancelRun(tCtx, runID)
		if err != nil {
			a2aRPCError(c, req.ID, -32000, err.Error())
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  formatA2ATask(run),
		})

	default:
		a2aRPCError(c, req.ID, -32601, "method not found")
	}
}
