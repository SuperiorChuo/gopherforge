package ai

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const GatewayKeyPrefix = "sk-gf-"

var (
	ErrGatewayKeyInvalid     = errors.New("invalid API key")
	ErrGatewayKeyRevoked     = errors.New("API key has been revoked")
	ErrGatewayKeyExpired     = errors.New("API key has expired")
	ErrGatewayScopeDenied    = errors.New("API key lacks required scope")
	ErrGatewayModelDenied    = errors.New("API key is not permitted to use this model")
	ErrGatewayAgentDenied    = errors.New("API key is not permitted to invoke this agent")
	ErrGatewayRateLimited        = errors.New("rate limit exceeded (RPM/TPM)")
	ErrGatewayBudgetExceeded     = errors.New("monthly API key budget exceeded")
	ErrGatewayConcurrencyLimited = errors.New("too many concurrent requests for this API key")
)

const defaultGatewayMaxConcurrentPerKey = 32

type apiKeyStore interface {
	Create(ctx context.Context, key *localmodel.AIApiKey) error
	ListByTenant(ctx context.Context, tenantID uint) ([]localmodel.AIApiKey, error)
	GetByID(ctx context.Context, tenantID uint, id uint64) (*localmodel.AIApiKey, error)
	GetByHash(ctx context.Context, hash string) (*localmodel.AIApiKey, error)
	Revoke(ctx context.Context, tenantID uint, id uint64, now time.Time) error
	Delete(ctx context.Context, tenantID uint, id uint64) error
	RecordSpend(ctx context.Context, id uint64, cost float64, now time.Time) error
}

// CreateGatewayKeyRequest defines inputs for creating a new sk-gf-* API key.
type CreateGatewayKeyRequest struct {
	Name          string     `json:"name" binding:"required"`
	Scopes        string     `json:"scopes"`
	AllowedModels []string   `json:"allowed_models"`
	AllowedAgents []uint64   `json:"allowed_agents"`
	RPMLimit      int        `json:"rpm_limit"`
	TPMLimit      int        `json:"tpm_limit"`
	MonthlyBudget float64    `json:"monthly_budget"`
	WebhookURL    string     `json:"webhook_url"`
	WebhookSecret string     `json:"webhook_secret"`
	ExpiresAt     *time.Time `json:"expires_at"`
}

// CreateGatewayKeyResult returns the persisted metadata and the one-time
// plaintext sk-gf-* secret.
type CreateGatewayKeyResult struct {
	Key          *localmodel.AIApiKey `json:"key"`
	PlaintextKey string               `json:"plaintext_key"`
}

// GatewayService manages tenant AI API keys, enforces RPM/TPM/budget/concurrency
// limits with pre-call reservation + post-call settlement, and dispatches signed
// completion webhooks for programmatic Agent runs.
type GatewayService struct {
	store               apiKeyStore
	redis               *goredis.Client
	mu                  sync.Mutex
	memCounters         map[string]memWindowCounter
	lastPrune           time.Time
	activeInflight      map[uint64]int
	inflightSpend       map[uint64]float64
	maxConcurrentPerKey int
	webhookPolicy       webhookx.Policy
}

type memWindowCounter struct {
	count     int64
	expiresAt time.Time
}

func NewGatewayService(db *gorm.DB, rdb *goredis.Client) *GatewayService {
	var store apiKeyStore
	if db != nil {
		store = aidao.NewAPIKeyDAO(db)
	}
	return &GatewayService{
		store:               store,
		redis:               rdb,
		memCounters:         map[string]memWindowCounter{},
		activeInflight:      map[uint64]int{},
		inflightSpend:       map[uint64]float64{},
		maxConcurrentPerKey: defaultGatewayMaxConcurrentPerKey,
	}
}

// SetMaxConcurrentPerKey adjusts the per-API-key concurrent request cap.
func (s *GatewayService) SetMaxConcurrentPerKey(n int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.maxConcurrentPerKey = n
	s.mu.Unlock()
}

func (s *GatewayService) CreateKey(ctx context.Context, tenantID, userID uint, req CreateGatewayKeyRequest) (*CreateGatewayKeyResult, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("gateway key store is unavailable")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("key name is required")
	}
	if tenantID == 0 {
		tenantID = tenant.FromContextOrDefault(ctx)
	}
	scopes := normalizeGatewayScopes(req.Scopes)
	rpm := req.RPMLimit
	if rpm < 0 {
		rpm = 0
	}
	tpm := req.TPMLimit
	if tpm < 0 {
		tpm = 0
	}
	budget := req.MonthlyBudget
	if budget < 0 {
		budget = 0
	}
	webhookURL := strings.TrimSpace(req.WebhookURL)
	if webhookURL != "" {
		if _, err := webhookx.ValidateEndpoint(ctx, webhookURL, s.webhookPolicy); err != nil {
			return nil, fmt.Errorf("invalid webhook_url: %w", err)
		}
	}

	rawBytes := make([]byte, 24)
	if _, err := rand.Read(rawBytes); err != nil {
		return nil, fmt.Errorf("generate api key: %w", err)
	}
	plaintext := GatewayKeyPrefix + hex.EncodeToString(rawBytes)
	prefix := plaintext[:14] + "..."
	hash := hashGatewayKey(plaintext)

	allowedModels := req.AllowedModels
	if allowedModels == nil {
		allowedModels = []string{}
	}
	allowedAgents := req.AllowedAgents
	if allowedAgents == nil {
		allowedAgents = []uint64{}
	}

	now := time.Now().UTC()
	rec := &localmodel.AIApiKey{
		TenantID:      tenantID,
		UserID:        userID,
		Name:          name,
		KeyPrefix:     prefix,
		KeyHash:       hash,
		Scopes:        scopes,
		AllowedModels: allowedModels,
		AllowedAgents: allowedAgents,
		RPMLimit:      rpm,
		TPMLimit:      tpm,
		MonthlyBudget: budget,
		SpentMonth:    now.Format("2006-01"),
		WebhookURL:    webhookURL,
		WebhookSecret: strings.TrimSpace(req.WebhookSecret),
		ExpiresAt:     req.ExpiresAt,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := s.store.Create(ctx, rec); err != nil {
		return nil, err
	}
	return &CreateGatewayKeyResult{Key: rec, PlaintextKey: plaintext}, nil
}

func (s *GatewayService) ListKeys(ctx context.Context, tenantID uint) ([]localmodel.AIApiKey, error) {
	if s == nil || s.store == nil {
		return []localmodel.AIApiKey{}, nil
	}
	return s.store.ListByTenant(ctx, tenantID)
}

func (s *GatewayService) RevokeKey(ctx context.Context, tenantID uint, id uint64) error {
	if s == nil || s.store == nil {
		return gorm.ErrRecordNotFound
	}
	return s.store.Revoke(ctx, tenantID, id, time.Now().UTC())
}

func (s *GatewayService) DeleteKey(ctx context.Context, tenantID uint, id uint64) error {
	if s == nil || s.store == nil {
		return gorm.ErrRecordNotFound
	}
	return s.store.Delete(ctx, tenantID, id)
}

// Authenticate validates a bearer sk-gf-* key, verifies scope, budget, and RPM.
func (s *GatewayService) Authenticate(ctx context.Context, rawKey string, requiredScope string) (*localmodel.AIApiKey, error) {
	if s == nil || s.store == nil {
		return nil, ErrGatewayKeyInvalid
	}
	rawKey = strings.TrimSpace(rawKey)
	if !strings.HasPrefix(rawKey, GatewayKeyPrefix) {
		return nil, ErrGatewayKeyInvalid
	}
	key, err := s.store.GetByHash(ctx, hashGatewayKey(rawKey))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGatewayKeyInvalid
		}
		return nil, err
	}
	now := time.Now().UTC()
	if key.RevokedAt != nil {
		return nil, ErrGatewayKeyRevoked
	}
	if key.ExpiresAt != nil && now.After(*key.ExpiresAt) {
		return nil, ErrGatewayKeyExpired
	}
	if requiredScope != "" && !GatewayKeyHasScope(key, requiredScope) {
		return nil, ErrGatewayScopeDenied
	}
	currentMonth := now.Format("2006-01")
	if key.MonthlyBudget > 0 && key.SpentMonth == currentMonth && key.SpentThisMonth >= key.MonthlyBudget {
		return nil, ErrGatewayBudgetExceeded
	}
	if key.RPMLimit > 0 {
		rpmKey := fmt.Sprintf("ai:gw:rpm:%d:%d", key.ID, now.Unix()/60)
		count, err := s.incrementCounter(ctx, rpmKey, 1, 70*time.Second)
		if err == nil && count > int64(key.RPMLimit) {
			return nil, ErrGatewayRateLimited
		}
	}
	if key.TPMLimit > 0 {
		tpmKey := fmt.Sprintf("ai:gw:tpm:%d:%d", key.ID, now.Unix()/60)
		used := s.readCounter(ctx, tpmKey)
		if used >= int64(key.TPMLimit) {
			return nil, ErrGatewayRateLimited
		}
	}
	return key, nil
}

// CheckModelAllowed verifies whether key permits modelName (empty skips pre-check).
func (s *GatewayService) CheckModelAllowed(key *localmodel.AIApiKey, modelName string) error {
	if key == nil || len(key.AllowedModels) == 0 || strings.TrimSpace(modelName) == "" {
		return nil
	}
	for _, m := range key.AllowedModels {
		if strings.EqualFold(strings.TrimSpace(m), strings.TrimSpace(modelName)) || strings.TrimSpace(m) == "*" {
			return nil
		}
	}
	return ErrGatewayModelDenied
}

// CheckResolvedModelAllowed strictly verifies the final resolved model name
// against key.AllowedModels. Unlike CheckModelAllowed, an empty resolved model
// is rejected when the key has an explicit allowlist.
func (s *GatewayService) CheckResolvedModelAllowed(key *localmodel.AIApiKey, resolvedModel string) error {
	if key == nil || len(key.AllowedModels) == 0 {
		return nil
	}
	if strings.TrimSpace(resolvedModel) == "" {
		return ErrGatewayModelDenied
	}
	return s.CheckModelAllowed(key, resolvedModel)
}

// CheckAgentAllowed verifies whether key permits agentID.
func (s *GatewayService) CheckAgentAllowed(key *localmodel.AIApiKey, agentID uint64) error {
	if key == nil || len(key.AllowedAgents) == 0 {
		return nil
	}
	for _, id := range key.AllowedAgents {
		if id == agentID {
			return nil
		}
	}
	return ErrGatewayAgentDenied
}

// GatewayReservation tracks pre-reserved TPM tokens, in-flight monthly budget,
// and a per-key concurrency slot until Settle or Release is called.
type GatewayReservation struct {
	service         *GatewayService
	key             *localmodel.AIApiKey
	tpmWindowKey    string
	estimatedTokens int
	estimatedCost   float64
	once            sync.Once
}

// ReserveRequest performs pre-call concurrency, estimated TPM, and monthly
// budget reservation so concurrent bursts cannot overshoot limits before
// upstream calls complete. Always defer res.Release() and call res.Settle(...)
// once actual usage is known.
func (s *GatewayService) ReserveRequest(
	ctx context.Context,
	key *localmodel.AIApiKey,
	estimatedTokens int,
	estimatedCost float64,
) (*GatewayReservation, error) {
	if s == nil || key == nil {
		return &GatewayReservation{}, nil
	}
	if estimatedTokens < 0 {
		estimatedTokens = 0
	}
	if estimatedCost < 0 {
		estimatedCost = 0
	}
	now := time.Now().UTC()
	currentMonth := now.Format("2006-01")

	s.mu.Lock()
	if s.activeInflight == nil {
		s.activeInflight = map[uint64]int{}
	}
	if s.inflightSpend == nil {
		s.inflightSpend = map[uint64]float64{}
	}
	capLimit := s.maxConcurrentPerKey
	if capLimit <= 0 {
		capLimit = defaultGatewayMaxConcurrentPerKey
	}
	if s.activeInflight[key.ID] >= capLimit {
		s.mu.Unlock()
		return nil, ErrGatewayConcurrencyLimited
	}
	if key.MonthlyBudget > 0 {
		spent := 0.0
		if key.SpentMonth == currentMonth {
			spent = key.SpentThisMonth
		}
		if spent+s.inflightSpend[key.ID]+estimatedCost > key.MonthlyBudget && (spent > 0 || s.inflightSpend[key.ID] > 0 || estimatedCost > key.MonthlyBudget) {
			s.mu.Unlock()
			return nil, ErrGatewayBudgetExceeded
		}
	}
	s.activeInflight[key.ID]++
	s.inflightSpend[key.ID] += estimatedCost
	s.mu.Unlock()

	var tpmKey string
	if key.TPMLimit > 0 && estimatedTokens > 0 {
		tpmKey = fmt.Sprintf("ai:gw:tpm:%d:%d", key.ID, now.Unix()/60)
		newTotal, err := s.incrementCounter(ctx, tpmKey, int64(estimatedTokens), 70*time.Second)
		if err == nil && newTotal > int64(key.TPMLimit) {
			// Roll back reservation on rejection.
			_, _ = s.incrementCounter(ctx, tpmKey, -int64(estimatedTokens), 70*time.Second)
			s.releaseInflightLocked(key.ID, estimatedCost)
			return nil, ErrGatewayRateLimited
		}
	}
	return &GatewayReservation{
		service:         s,
		key:             key,
		tpmWindowKey:    tpmKey,
		estimatedTokens: estimatedTokens,
		estimatedCost:   estimatedCost,
	}, nil
}

func (s *GatewayService) releaseInflightLocked(keyID uint64, estimatedCost float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur := s.activeInflight[keyID]; cur <= 1 {
		delete(s.activeInflight, keyID)
	} else {
		s.activeInflight[keyID] = cur - 1
	}
	if next := s.inflightSpend[keyID] - estimatedCost; next <= 1e-9 {
		delete(s.inflightSpend, keyID)
	} else {
		s.inflightSpend[keyID] = next
	}
}

// Settle reconciles reserved TPM/budget with actual token consumption and cost.
func (r *GatewayReservation) Settle(ctx context.Context, actualTokens int, actualCost float64) {
	if r == nil || r.service == nil || r.key == nil {
		return
	}
	r.once.Do(func() {
		if actualTokens < 0 {
			actualTokens = 0
		}
		if actualCost < 0 {
			actualCost = 0
		}
		now := time.Now().UTC()
		if r.key.TPMLimit > 0 {
			delta := int64(actualTokens - r.estimatedTokens)
			targetKey := r.tpmWindowKey
			if targetKey == "" {
				targetKey = fmt.Sprintf("ai:gw:tpm:%d:%d", r.key.ID, now.Unix()/60)
			}
			if delta != 0 {
				_, _ = r.service.incrementCounter(ctx, targetKey, delta, 70*time.Second)
			}
		}
		if r.service.store != nil && actualCost > 0 {
			recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			_ = r.service.store.RecordSpend(recCtx, r.key.ID, actualCost, now)
		}
		r.service.releaseInflightLocked(r.key.ID, r.estimatedCost)
	})
}

// Release frees the concurrency slot and rolls back unused reservations if
// Settle was never called (e.g., upstream error before output).
func (r *GatewayReservation) Release() {
	if r == nil || r.service == nil || r.key == nil {
		return
	}
	r.once.Do(func() {
		if r.tpmWindowKey != "" && r.estimatedTokens > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = r.service.incrementCounter(ctx, r.tpmWindowKey, -int64(r.estimatedTokens), 70*time.Second)
		}
		r.service.releaseInflightLocked(r.key.ID, r.estimatedCost)
	})
}

// RecordUsage updates TPM window counters and monthly spend for key.
func (s *GatewayService) RecordUsage(ctx context.Context, key *localmodel.AIApiKey, totalTokens int, cost float64) {
	if s == nil || key == nil {
		return
	}
	now := time.Now().UTC()
	if key.TPMLimit > 0 && totalTokens > 0 {
		tpmKey := fmt.Sprintf("ai:gw:tpm:%d:%d", key.ID, now.Unix()/60)
		_, _ = s.incrementCounter(ctx, tpmKey, int64(totalTokens), 70*time.Second)
	}
	if s.store != nil {
		recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = s.store.RecordSpend(recCtx, key.ID, cost, now)
	}
}

// DeliverAgentRunWebhook dispatches a signed webhook notification for a
// programmatic Agent Run completion.
func (s *GatewayService) DeliverAgentRunWebhook(ctx context.Context, url, secret string, payload any) error {
	url = strings.TrimSpace(url)
	if url == "" {
		return nil
	}
	if _, err := webhookx.ValidateEndpoint(ctx, url, s.webhookPolicy); err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "GopherForge-AI-Gateway/1.0")
	if strings.TrimSpace(secret) != "" {
		ts := time.Now().UTC().Unix()
		req.Header.Set("X-GopherForge-Timestamp", strconv.FormatInt(ts, 10))
		req.Header.Set("X-GopherForge-Signature", webhookx.Signature([]byte(secret), ts, body))
	}
	client := webhookx.NewClient(s.webhookPolicy, 15*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *GatewayService) pruneMemCountersLocked(now time.Time) {
	if len(s.memCounters) == 0 {
		return
	}
	if len(s.memCounters) <= 256 && now.Sub(s.lastPrune) < time.Minute {
		return
	}
	for k, v := range s.memCounters {
		if now.After(v.expiresAt) {
			delete(s.memCounters, k)
		}
	}
	s.lastPrune = now
}

func (s *GatewayService) incrementCounter(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	if s.redis != nil {
		pipe := s.redis.Pipeline()
		incr := pipe.IncrBy(ctx, key, delta)
		pipe.Expire(ctx, key, ttl)
		if _, err := pipe.Exec(ctx); err == nil {
			val := incr.Val()
			if val < 0 {
				val = 0
			}
			return val, nil
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.pruneMemCountersLocked(now)
	c := s.memCounters[key]
	if now.After(c.expiresAt) {
		c = memWindowCounter{count: 0, expiresAt: now.Add(ttl)}
	}
	c.count += delta
	if c.count < 0 {
		c.count = 0
	}
	s.memCounters[key] = c
	return c.count, nil
}

func (s *GatewayService) readCounter(ctx context.Context, key string) int64 {
	if s.redis != nil {
		if val, err := s.redis.Get(ctx, key).Int64(); err == nil {
			if val < 0 {
				return 0
			}
			return val
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.pruneMemCountersLocked(now)
	c, ok := s.memCounters[key]
	if !ok || now.After(c.expiresAt) {
		delete(s.memCounters, key)
		return 0
	}
	return c.count
}

func hashGatewayKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func normalizeGatewayScopes(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return "chat,embeddings,models,agents"
	}
	allowed := map[string]bool{"chat": true, "embeddings": true, "models": true, "agents": true, "rerank": true, "*": true}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if allowed[p] && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return "chat,embeddings,models,agents"
	}
	return strings.Join(out, ",")
}

// GatewayKeyHasScope reports whether key grants scope.
func GatewayKeyHasScope(key *localmodel.AIApiKey, scope string) bool {
	if key == nil {
		return false
	}
	scope = strings.ToLower(strings.TrimSpace(scope))
	for _, part := range strings.Split(key.Scopes, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p == "*" || p == scope {
			return true
		}
	}
	return false
}
