// Package edge provides a pluggable real-time edge delivery abstraction so IM
// deployments can seamlessly switch between:
//   - embedded:   built-in Go WebSocket Hub + NATS (S-tier single-host & M-tier <=100k)
//   - centrifugo: Centrifugo edge cluster via HTTP API + JWT tokens + proxy RPCs (L-tier >=1M)
//   - hybrid:     dual publish to both embedded and Centrifugo for zero-downtime migration
package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-admin-kit/services/im/internal/hub"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/golang-jwt/jwt/v5"
)

const (
	ModeEmbedded   = "embedded"
	ModeCentrifugo = "centrifugo"
	ModeHybrid     = "hybrid"
)

// NormalizeMode normalizes IM_TRANSPORT into one of embedded | centrifugo | hybrid.
func NormalizeMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ModeCentrifugo:
		return ModeCentrifugo
	case ModeHybrid:
		return ModeHybrid
	default:
		return ModeEmbedded
	}
}

// Publisher abstracts real-time fan-out across embedded WebSockets and Centrifugo edge clusters.
type Publisher interface {
	Mode() string
	PublishConv(convPublicID string, event any)
	PublishConvInternal(convPublicID string, event any)
	PublishAgentScopes(scopes []string, event any)
	PublishTenant(tenantID uint64, event any)
}

// ---------- Canonical Centrifugo Channel Mapping ----------

// ConvChannel returns the public conversation channel name (`im:conv:<pid>`).
func ConvChannel(convPublicID string) string {
	return "im:conv:" + convPublicID
}

// ConvInternalChannel returns the agent-only internal conversation channel (`im:conv:<pid>:internal`).
func ConvInternalChannel(convPublicID string) string {
	return "im:conv:" + convPublicID + ":internal"
}

// TenantChannel returns the tenant-wide agent channel (`im:tenant:<tid>`).
func TenantChannel(tenantID uint64) string {
	if tenantID == 0 {
		tenantID = 1
	}
	return "im:tenant:" + strconv.FormatUint(tenantID, 10)
}

// AgentChannel returns the personal directed agent channel (`im:agent:<tid>:<uid>`).
func AgentChannel(tenantID, agentUserID uint64) string {
	if tenantID == 0 {
		tenantID = 1
	}
	return "im:agent:" + strconv.FormatUint(tenantID, 10) + ":" + strconv.FormatUint(agentUserID, 10)
}

// QueueChannel returns the skill-group queue channel (`im:queue:<tid>:<sgid>`).
func QueueChannel(tenantID, skillGroupID uint64) string {
	if tenantID == 0 {
		tenantID = 1
	}
	return "im:queue:" + strconv.FormatUint(tenantID, 10) + ":" + strconv.FormatUint(skillGroupID, 10)
}

// SupervisorChannel returns the tenant supervisor channel (`im:sup:<tid>`).
func SupervisorChannel(tenantID uint64) string {
	if tenantID == 0 {
		tenantID = 1
	}
	return "im:sup:" + strconv.FormatUint(tenantID, 10)
}

// ScopeToChannel maps a hub.AgentHub scope key (`t:<tid>`, `a:<tid>:<uid>`, `q:<tid>:<sg>`, `s:<tid>`)
// to its corresponding Centrifugo channel name.
func ScopeToChannel(scope string) (string, bool) {
	parts := strings.Split(scope, ":")
	switch parts[0] {
	case "t":
		if len(parts) == 2 && parts[1] != "" {
			return "im:tenant:" + parts[1], true
		}
	case "a":
		if len(parts) == 3 && parts[1] != "" && parts[2] != "" {
			return "im:agent:" + parts[1] + ":" + parts[2], true
		}
	case "q":
		if len(parts) == 3 && parts[1] != "" && parts[2] != "" {
			return "im:queue:" + parts[1] + ":" + parts[2], true
		}
	case "s":
		if len(parts) == 2 && parts[1] != "" {
			return "im:sup:" + parts[1], true
		}
	}
	return "", false
}

// AgentServerChannels computes the server-side auto-subscribed Centrifugo channels for an agent,
// eliminating client subscribe storms on reconnect.
func AgentServerChannels(tenantID, agentUserID uint64, skillGroupIDs []uint64, supervisor bool) []string {
	if tenantID == 0 {
		tenantID = 1
	}
	channels := make([]string, 0, 4+len(skillGroupIDs))
	seen := make(map[string]struct{}, 4+len(skillGroupIDs))
	add := func(ch string) {
		if _, ok := seen[ch]; ok {
			return
		}
		seen[ch] = struct{}{}
		channels = append(channels, ch)
	}
	add(TenantChannel(tenantID))
	if agentUserID > 0 {
		add(AgentChannel(tenantID, agentUserID))
	}
	add(QueueChannel(tenantID, 0))
	for _, sgID := range skillGroupIDs {
		if sgID > 0 {
			add(QueueChannel(tenantID, sgID))
		}
	}
	if supervisor {
		add(SupervisorChannel(tenantID))
	}
	return channels
}

// ---------- Centrifugo Connection JWT ----------

// ClientInfo is embedded into Centrifugo connection JWTs and forwarded on proxy callbacks.
type ClientInfo struct {
	Role       string `json:"role"` // "visitor" | "agent"
	TenantID   uint64 `json:"tenant_id,omitempty"`
	SiteID     uint64 `json:"site_id,omitempty"`
	UserID     uint64 `json:"user_id"`
	Username   string `json:"username,omitempty"`
	Supervisor bool   `json:"supervisor,omitempty"`
}

// ConnectionClaims matches Centrifugo's standard HS256 connection JWT schema.
type ConnectionClaims struct {
	Info     ClientInfo `json:"info"`
	Channels []string   `json:"channels,omitempty"`
	jwt.RegisteredClaims
}

// SubjectForClient builds a canonical Centrifugo user subject (`agent:<tid>:<uid>` or `visitor:<site>:<vid>`).
func SubjectForClient(info ClientInfo) string {
	if info.Role == realtime.RoleVisitor {
		return fmt.Sprintf("visitor:%d:%d", info.SiteID, info.UserID)
	}
	tid := info.TenantID
	if tid == 0 {
		tid = 1
	}
	return fmt.Sprintf("agent:%d:%d", tid, info.UserID)
}

// ParseSubject decodes a canonical Centrifugo subject back into (role, scopeID, userID).
func ParseSubject(sub string) (role string, scopeID uint64, userID uint64, ok bool) {
	parts := strings.Split(strings.TrimSpace(sub), ":")
	if len(parts) != 3 {
		return "", 0, 0, false
	}
	if parts[0] != realtime.RoleAgent && parts[0] != realtime.RoleVisitor {
		return "", 0, 0, false
	}
	a, err1 := strconv.ParseUint(parts[1], 10, 64)
	b, err2 := strconv.ParseUint(parts[2], 10, 64)
	if err1 != nil || err2 != nil || b == 0 {
		return "", 0, 0, false
	}
	return parts[0], a, b, true
}

// MintConnectionToken signs a Centrifugo HS256 connection JWT.
func MintConnectionToken(secret string, info ClientInfo, channels []string, ttl time.Duration) (string, error) {
	if strings.TrimSpace(secret) == "" {
		return "", errors.New("edge: centrifugo token secret is empty")
	}
	if info.UserID == 0 {
		return "", errors.New("edge: user_id is required")
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	now := time.Now()
	claims := ConnectionClaims{
		Info:     info,
		Channels: channels,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   SubjectForClient(info),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

// ParseConnectionToken validates a Centrifugo HS256 connection JWT (used in tests & proxy verification).
func ParseConnectionToken(secret, raw string) (*ConnectionClaims, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("edge: centrifugo token secret is empty")
	}
	tok, err := jwt.ParseWithClaims(strings.TrimSpace(raw), &ConnectionClaims{}, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	c, ok := tok.Claims.(*ConnectionClaims)
	if !ok || !tok.Valid {
		return nil, errors.New("edge: invalid connection token")
	}
	return c, nil
}

// ---------- Embedded Publisher (S / M Tier) ----------

// EmbeddedPublisher delegates directly to the in-process Hub & AgentHub (plus NATS bridge).
type EmbeddedPublisher struct {
	Hub      *hub.Hub
	AgentHub *hub.AgentHub
}

func (p *EmbeddedPublisher) Mode() string { return ModeEmbedded }

func (p *EmbeddedPublisher) PublishConv(convPublicID string, event any) {
	if p != nil && p.Hub != nil && convPublicID != "" {
		p.Hub.Publish(convPublicID, event)
	}
}

func (p *EmbeddedPublisher) PublishConvInternal(convPublicID string, event any) {
	if p != nil && p.Hub != nil && convPublicID != "" {
		p.Hub.PublishInternal(convPublicID, event)
	}
}

func (p *EmbeddedPublisher) PublishAgentScopes(scopes []string, event any) {
	if p != nil && p.AgentHub != nil && len(scopes) > 0 {
		p.AgentHub.PublishScopes(scopes, event)
	}
}

func (p *EmbeddedPublisher) PublishTenant(tenantID uint64, event any) {
	if p != nil && p.AgentHub != nil {
		p.AgentHub.Publish(tenantID, event)
	}
}

// ---------- Centrifugo HTTP API Publisher (L Tier) ----------

// CentrifugoConfig holds connection settings for a Centrifugo v5/v6 cluster.
type CentrifugoConfig struct {
	APIURL      string // e.g. http://go-admin-kit-centrifugo:8000
	PublicURL   string // e.g. /im/edge/connection/websocket or wss://im-edge.example.com/connection/websocket
	APIKey      string
	TokenSecret string
	ProxyToken  string
	TokenTTL    time.Duration
	HTTPClient  *http.Client
}

// CentrifugoPublisher publishes normalized Protocol v2 envelopes to Centrifugo over its HTTP Server API.
type CentrifugoPublisher struct {
	apiBase     string
	publicURL   string
	apiKey      string
	tokenSecret string
	tokenTTL    time.Duration
	client      *http.Client
}

// NewCentrifugoPublisher creates a Centrifugo HTTP API publisher with pooled keep-alive transport.
func NewCentrifugoPublisher(cfg CentrifugoConfig) *CentrifugoPublisher {
	cli := cfg.HTTPClient
	if cli == nil {
		cli = &http.Client{
			Timeout: 3 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        128,
				MaxIdleConnsPerHost: 64,
				IdleConnTimeout:     60 * time.Second,
			},
		}
	}
	ttl := cfg.TokenTTL
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	pubURL := strings.TrimSpace(cfg.PublicURL)
	if pubURL == "" {
		pubURL = "/im/edge/connection/websocket"
	}
	return &CentrifugoPublisher{
		apiBase:     strings.TrimRight(strings.TrimSpace(cfg.APIURL), "/"),
		publicURL:   pubURL,
		apiKey:      strings.TrimSpace(cfg.APIKey),
		tokenSecret: strings.TrimSpace(cfg.TokenSecret),
		tokenTTL:    ttl,
		client:      cli,
	}
}

func (c *CentrifugoPublisher) Mode() string { return ModeCentrifugo }

// PublicEndpoint returns the client-facing Centrifugo WebSocket URL/path.
func (c *CentrifugoPublisher) PublicEndpoint() string {
	if c == nil {
		return ""
	}
	return c.publicURL
}

// TokenTTL returns the lifetime of signed Centrifugo connection JWTs.
func (c *CentrifugoPublisher) TokenTTL() time.Duration {
	if c == nil || c.tokenTTL <= 0 {
		return 15 * time.Minute
	}
	return c.tokenTTL
}

// MintToken signs a Centrifugo connection JWT for the given client identity and auto-subscribed channels.
func (c *CentrifugoPublisher) MintToken(info ClientInfo, channels []string) (string, error) {
	if c == nil {
		return "", errors.New("edge: centrifugo publisher not configured")
	}
	return MintConnectionToken(c.tokenSecret, info, channels, c.tokenTTL)
}

func (c *CentrifugoPublisher) encodeV2(event any) (json.RawMessage, bool) {
	raw, err := json.Marshal(event)
	if err != nil {
		return nil, false
	}
	v2 := realtime.FormatBroadcastFrame(realtime.ProtocolV2, raw)
	return json.RawMessage(v2), true
}

func (c *CentrifugoPublisher) PublishConv(convPublicID string, event any) {
	if c == nil || c.apiBase == "" || convPublicID == "" {
		return
	}
	data, ok := c.encodeV2(event)
	if !ok {
		return
	}
	c.publishChannels([]string{ConvChannel(convPublicID)}, data)
}

func (c *CentrifugoPublisher) PublishConvInternal(convPublicID string, event any) {
	if c == nil || c.apiBase == "" || convPublicID == "" {
		return
	}
	data, ok := c.encodeV2(event)
	if !ok {
		return
	}
	c.publishChannels([]string{ConvInternalChannel(convPublicID)}, data)
}

func (c *CentrifugoPublisher) PublishAgentScopes(scopes []string, event any) {
	if c == nil || c.apiBase == "" || len(scopes) == 0 {
		return
	}
	channels := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, sc := range scopes {
		ch, ok := ScopeToChannel(sc)
		if !ok {
			continue
		}
		if _, dup := seen[ch]; dup {
			continue
		}
		seen[ch] = struct{}{}
		channels = append(channels, ch)
	}
	if len(channels) == 0 {
		return
	}
	data, ok := c.encodeV2(event)
	if !ok {
		return
	}
	c.publishChannels(channels, data)
}

func (c *CentrifugoPublisher) PublishTenant(tenantID uint64, event any) {
	if c == nil || c.apiBase == "" {
		return
	}
	data, ok := c.encodeV2(event)
	if !ok {
		return
	}
	c.publishChannels([]string{TenantChannel(tenantID)}, data)
}

func (c *CentrifugoPublisher) publishChannels(channels []string, data json.RawMessage) {
	var (
		endpoint string
		body     any
	)
	if len(channels) == 1 {
		endpoint = c.apiBase + "/api/publish"
		body = struct {
			Channel string          `json:"channel"`
			Data    json.RawMessage `json:"data"`
		}{Channel: channels[0], Data: data}
	} else {
		endpoint = c.apiBase + "/api/broadcast"
		body = struct {
			Channels []string        `json:"channels"`
			Data     json.RawMessage `json:"data"`
		}{Channels: channels, Data: data}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("X-API-Key", c.apiKey)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		log.Printf("im edge centrifugo publish %s failed: %v", endpoint, err)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		log.Printf("im edge centrifugo publish %s status=%d", endpoint, resp.StatusCode)
	}
}

// ---------- Hybrid Publisher (Zero-Downtime M -> L Migration) ----------

// HybridPublisher fans out to both EmbeddedPublisher (legacy /im/ws clients) and
// CentrifugoPublisher (edge clients) simultaneously so both tiers interoperate seamlessly.
type HybridPublisher struct {
	Embedded   *EmbeddedPublisher
	Centrifugo *CentrifugoPublisher
}

func (h *HybridPublisher) Mode() string { return ModeHybrid }

func (h *HybridPublisher) PublishConv(convPublicID string, event any) {
	if h.Embedded != nil {
		h.Embedded.PublishConv(convPublicID, event)
	}
	if h.Centrifugo != nil {
		h.Centrifugo.PublishConv(convPublicID, event)
	}
}

func (h *HybridPublisher) PublishConvInternal(convPublicID string, event any) {
	if h.Embedded != nil {
		h.Embedded.PublishConvInternal(convPublicID, event)
	}
	if h.Centrifugo != nil {
		h.Centrifugo.PublishConvInternal(convPublicID, event)
	}
}

func (h *HybridPublisher) PublishAgentScopes(scopes []string, event any) {
	if h.Embedded != nil {
		h.Embedded.PublishAgentScopes(scopes, event)
	}
	if h.Centrifugo != nil {
		h.Centrifugo.PublishAgentScopes(scopes, event)
	}
}

func (h *HybridPublisher) PublishTenant(tenantID uint64, event any) {
	if h.Embedded != nil {
		h.Embedded.PublishTenant(tenantID, event)
	}
	if h.Centrifugo != nil {
		h.Centrifugo.PublishTenant(tenantID, event)
	}
}
