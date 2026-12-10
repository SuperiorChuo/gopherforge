package ai

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"gorm.io/gorm"
)

type memAPIKeyStore struct {
	mu   sync.Mutex
	seq  uint64
	keys map[uint64]localmodel.AIApiKey
}

func newMemAPIKeyStore() *memAPIKeyStore {
	return &memAPIKeyStore{keys: map[uint64]localmodel.AIApiKey{}}
}

func (m *memAPIKeyStore) Create(_ context.Context, key *localmodel.AIApiKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	key.ID = m.seq
	m.keys[key.ID] = *key
	return nil
}

func (m *memAPIKeyStore) ListByTenant(_ context.Context, tenantID uint) ([]localmodel.AIApiKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []localmodel.AIApiKey
	for _, k := range m.keys {
		if k.TenantID == tenantID {
			out = append(out, k)
		}
	}
	return out, nil
}

func (m *memAPIKeyStore) GetByID(_ context.Context, tenantID uint, id uint64) (*localmodel.AIApiKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[id]
	if !ok || k.TenantID != tenantID {
		return nil, gorm.ErrRecordNotFound
	}
	return &k, nil
}

func (m *memAPIKeyStore) GetByHash(_ context.Context, hash string) (*localmodel.AIApiKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range m.keys {
		if k.KeyHash == hash {
			cp := k
			return &cp, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (m *memAPIKeyStore) Revoke(_ context.Context, tenantID uint, id uint64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[id]
	if !ok || k.TenantID != tenantID || k.RevokedAt != nil {
		return gorm.ErrRecordNotFound
	}
	k.RevokedAt = &now
	m.keys[id] = k
	return nil
}

func (m *memAPIKeyStore) Delete(_ context.Context, tenantID uint, id uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[id]
	if !ok || k.TenantID != tenantID {
		return gorm.ErrRecordNotFound
	}
	delete(m.keys, id)
	return nil
}

func (m *memAPIKeyStore) RecordSpend(_ context.Context, id uint64, cost float64, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.keys[id]
	if !ok {
		return nil
	}
	month := now.UTC().Format("2006-01")
	if k.SpentMonth == month {
		k.SpentThisMonth += cost
	} else {
		k.SpentThisMonth = cost
		k.SpentMonth = month
	}
	k.LastUsedAt = &now
	m.keys[id] = k
	return nil
}

func TestGatewayKeyLifecycleScopesRateLimitsAndBudget(t *testing.T) {
	store := newMemAPIKeyStore()
	svc := &GatewayService{store: store, memCounters: map[string]memWindowCounter{}}

	created, err := svc.CreateKey(context.Background(), 2, 10, CreateGatewayKeyRequest{
		Name:          "prod-sdk",
		Scopes:        "chat,models",
		AllowedModels: []string{"gpt-4o"},
		RPMLimit:      2,
		TPMLimit:      500,
		MonthlyBudget: 1.00,
	})
	if err != nil {
		t.Fatalf("CreateKey() error = %v", err)
	}
	if !strings.HasPrefix(created.PlaintextKey, GatewayKeyPrefix) {
		t.Fatalf("plaintext key %q missing prefix %q", created.PlaintextKey, GatewayKeyPrefix)
	}

	// Authenticate valid chat scope twice (hits RPM limit of 2 on 3rd call).
	key, err := svc.Authenticate(context.Background(), created.PlaintextKey, "chat")
	if err != nil || key.TenantID != 2 {
		t.Fatalf("Authenticate #1 failed: key=%+v err=%v", key, err)
	}
	if err := svc.CheckModelAllowed(key, "gpt-4o"); err != nil {
		t.Fatalf("allowed model rejected: %v", err)
	}
	if err := svc.CheckModelAllowed(key, "claude-3-5"); !errors.Is(err, ErrGatewayModelDenied) {
		t.Fatalf("disallowed model err = %v, want ErrGatewayModelDenied", err)
	}
	if _, err := svc.Authenticate(context.Background(), created.PlaintextKey, "agents"); !errors.Is(err, ErrGatewayScopeDenied) {
		t.Fatalf("missing scope err = %v, want ErrGatewayScopeDenied", err)
	}

	if _, err := svc.Authenticate(context.Background(), created.PlaintextKey, "models"); err != nil {
		t.Fatalf("Authenticate #2 failed: %v", err)
	}
	if _, err := svc.Authenticate(context.Background(), created.PlaintextKey, "chat"); !errors.Is(err, ErrGatewayRateLimited) {
		t.Fatalf("Authenticate #3 err = %v, want ErrGatewayRateLimited", err)
	}

	// Budget limit check with fresh key.
	budgetKey, err := svc.CreateKey(context.Background(), 2, 10, CreateGatewayKeyRequest{
		Name:          "budgeted",
		MonthlyBudget: 0.50,
		RPMLimit:      100,
	})
	if err != nil {
		t.Fatalf("CreateKey(budgeted) error = %v", err)
	}
	svc.RecordUsage(context.Background(), budgetKey.Key, 200, 0.55)
	if _, err := svc.Authenticate(context.Background(), budgetKey.PlaintextKey, "chat"); !errors.Is(err, ErrGatewayBudgetExceeded) {
		t.Fatalf("over-budget err = %v, want ErrGatewayBudgetExceeded", err)
	}

	// Revoke check.
	if err := svc.RevokeKey(context.Background(), 2, created.Key.ID); err != nil {
		t.Fatalf("RevokeKey() error = %v", err)
	}
	if _, err := svc.Authenticate(context.Background(), created.PlaintextKey, "chat"); !errors.Is(err, ErrGatewayKeyRevoked) {
		t.Fatalf("revoked key err = %v, want ErrGatewayKeyRevoked", err)
	}
}
