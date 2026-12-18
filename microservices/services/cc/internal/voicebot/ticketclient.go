package voicebot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/observability"
)

const (
	ticketClientTimeout  = 4 * time.Second
	ticketMaxRespBytes   = 256 << 10
	ticketBotActorUserID = "1"
)

// TicketCreateRequest carries metadata to create a handoff ticket in ticket-service.
type TicketCreateRequest struct {
	TenantID     uint64
	Title        string
	Description  string
	Priority     string
	Category     string
	Tags         []string
	Source       string
	ContactPhone string
}

// TicketCreator abstracts best-effort ticket creation during voicebot handoff.
type TicketCreator interface {
	Enabled() bool
	CreateHandoffTicket(ctx context.Context, req TicketCreateRequest) (uint64, error)
}

// TicketClient calls ticket-service POST /api/v1/ticket/tickets on voicebot handoff.
type TicketClient struct {
	baseURL string
	http    *http.Client
}

// NewTicketClient constructs an optional HTTP ticket client; empty baseURL disables creation.
func NewTicketClient(baseURL string, httpClient *http.Client) *TicketClient {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout:   ticketClientTimeout,
			Transport: observability.WrapHTTPTransport(nil),
		}
	}
	return &TicketClient{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		http:    httpClient,
	}
}

// Enabled reports whether CC_TICKET_BASE_URL is configured.
func (c *TicketClient) Enabled() bool {
	return c != nil && c.baseURL != ""
}

// CreateHandoffTicket creates a ticket in ticket-service and returns its ticket ID.
func (c *TicketClient) CreateHandoffTicket(ctx context.Context, req TicketCreateRequest) (uint64, error) {
	if !c.Enabled() {
		return 0, nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, ticketClientTimeout)
	defer cancel()

	priority := strings.TrimSpace(req.Priority)
	if priority == "" {
		priority = "normal"
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "cc_voicebot"
	}
	category := strings.TrimSpace(req.Category)
	if category == "" {
		category = "voicebot_handoff"
	}
	tags := req.Tags
	if len(tags) == 0 {
		tags = []string{"ai-voicebot", "handoff"}
	}

	payload, err := json.Marshal(map[string]any{
		"title":         strings.TrimSpace(req.Title),
		"description":   strings.TrimSpace(req.Description),
		"priority":      priority,
		"category":      category,
		"tags":          tags,
		"source":        source,
		"contact_phone": strings.TrimSpace(req.ContactPhone),
	})
	if err != nil {
		return 0, err
	}

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL+"/api/v1/ticket/tickets", bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Auth-User-ID", ticketBotActorUserID)
	httpReq.Header.Set("X-Auth-Username", "cc-voicebot")
	httpReq.Header.Set("X-Auth-Tenant-ID", fmt.Sprintf("%d", req.TenantID))
	httpReq.Header.Set("X-Auth-Permissions", "ticket:read,ticket:write")

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, ticketMaxRespBytes))
	if err != nil {
		return 0, err
	}
	if resp.StatusCode >= 300 {
		return 0, fmt.Errorf("ticket create status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var env struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			ID     uint64 `json:"id"`
			Ticket *struct {
				ID uint64 `json:"id"`
			} `json:"ticket"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return 0, fmt.Errorf("decode ticket response: %w", err)
	}
	if env.Code != 0 && env.Code != 200 {
		return 0, fmt.Errorf("ticket response code %d: %s", env.Code, env.Message)
	}
	if env.Data.ID > 0 {
		return env.Data.ID, nil
	}
	if env.Data.Ticket != nil && env.Data.Ticket.ID > 0 {
		return env.Data.Ticket.ID, nil
	}
	return 0, fmt.Errorf("ticket response missing id")
}
