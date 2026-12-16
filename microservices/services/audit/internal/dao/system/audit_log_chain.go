package system

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	localmodel "github.com/go-admin-kit/services/audit/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

const (
	defaultChainVerifyLimit = 500
	maxChainVerifyLimit     = 2000
	defaultChainSealLimit   = 1000

	// auditChainAdvisoryLockNamespace isolates per-tenant audit sealing locks in Postgres pg_locks.
	auditChainAdvisoryLockNamespace int32 = 0x41554449 // "AUDI"
)

var (
	auditChainLocalMu    sync.Mutex
	auditChainTenantLock = make(map[uint]*sync.Mutex)
)

func lockLocalAuditChainTenant(tenantID uint) func() {
	auditChainLocalMu.Lock()
	mu, ok := auditChainTenantLock[tenantID]
	if !ok {
		mu = &sync.Mutex{}
		auditChainTenantLock[tenantID] = mu
	}
	auditChainLocalMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// AuditChainVerifyResult summarizes tamper-evident SHA-256 hash chain verification.
type AuditChainVerifyResult struct {
	Checked        int       `json:"checked"`
	SealedCount    int       `json:"sealed_count"`
	LegacyUnhashed int       `json:"legacy_unhashed"`
	Valid          bool      `json:"valid"`
	BrokenIDs      []uint    `json:"broken_ids"`
	HeadHash       string    `json:"head_hash"`
	VerifiedAt     time.Time `json:"verified_at"`
}

// AuditChainSealResult summarizes sealing legacy unhashed audit rows into the chain.
type AuditChainSealResult struct {
	SealedCount int       `json:"sealed_count"`
	HeadHash    string    `json:"head_hash"`
	SealedAt    time.Time `json:"sealed_at"`
}

type auditEntryHashPayloadV2 struct {
	Version    string `json:"v"`
	ID         uint   `json:"id"`
	PrevHash   string `json:"prev_hash"`
	TenantID   uint   `json:"tenant_id"`
	ActorType  string `json:"actor_type"`
	ActorID    string `json:"actor_id"`
	Action     string `json:"action"`
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	BeforeJSON string `json:"before_json"`
	AfterJSON  string `json:"after_json"`
	Summary    string `json:"summary"`
	CreatedAt  string `json:"created_at"`
}

// ComputeAuditEntryHash builds a deterministic v2 SHA-256 hex digest over canonical
// JSON linking prevHash, row ID, RFC3339Nano UTC created_at, and immutable audit fields.
func ComputeAuditEntryHash(prevHash string, row *localmodel.AuditLog) string {
	if row == nil {
		return ""
	}
	payload := auditEntryHashPayloadV2{
		Version:    "v2",
		ID:         row.ID,
		PrevHash:   prevHash,
		TenantID:   row.TenantID,
		ActorType:  row.ActorType,
		ActorID:    row.ActorID,
		Action:     row.Action,
		TargetType: row.TargetType,
		TargetID:   row.TargetID,
		BeforeJSON: canonicalAuditJSON(row.BeforeJSON),
		AfterJSON:  canonicalAuditJSON(row.AfterJSON),
		Summary:    row.Summary,
		CreatedAt:  row.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// computeAuditEntryHashV1 computes the legacy pipe-delimited v1 digest for
// backward-compatible verification of rows sealed prior to v2.
func computeAuditEntryHashV1(prevHash string, row *localmodel.AuditLog) string {
	if row == nil {
		return ""
	}
	beforeRaw := canonicalAuditJSON(row.BeforeJSON)
	afterRaw := canonicalAuditJSON(row.AfterJSON)
	payload := fmt.Sprintf(
		"v1|%s|%d|%s|%s|%s|%s|%s|%s|%s|%s",
		prevHash,
		row.TenantID,
		row.ActorType,
		row.ActorID,
		row.Action,
		row.TargetType,
		row.TargetID,
		beforeRaw,
		afterRaw,
		row.Summary,
	)
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

func matchesAuditEntryHash(row *localmodel.AuditLog) bool {
	if row == nil || row.EntryHash == "" {
		return false
	}
	if row.EntryHash == ComputeAuditEntryHash(row.PrevHash, row) {
		return true
	}
	return row.EntryHash == computeAuditEntryHashV1(row.PrevHash, row)
}

func canonicalAuditJSON(value map[string]any) string {
	if len(value) == 0 {
		return "{}"
	}
	// encoding/json sorts map keys lexicographically, producing stable canonical output.
	raw, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func normalizeChainLimit(limit, fallback int) int {
	if limit <= 0 {
		return fallback
	}
	if limit > maxChainVerifyLimit {
		return maxChainVerifyLimit
	}
	return limit
}

// VerifyChainContext checks up to limit recent audit logs for hash-chain integrity.
// Legacy rows created before chain sealing are counted in LegacyUnhashed without
// failing verification; any sealed row whose recomputed v2/v1 hash or prev_hash
// link mismatches is recorded in BrokenIDs and marks Valid=false.
func (d *AuditLogDAO) VerifyChainContext(ctx context.Context, limit int) (AuditChainVerifyResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	limit = normalizeChainLimit(limit, defaultChainVerifyLimit)

	var descRows []localmodel.AuditLog
	if err := tenant.ApplyFilter(d.dbWithContext(ctx).Model(&localmodel.AuditLog{}), ctx).
		Order("id DESC").
		Limit(limit).
		Find(&descRows).Error; err != nil {
		return AuditChainVerifyResult{}, err
	}

	result := AuditChainVerifyResult{
		Checked:    len(descRows),
		Valid:      true,
		BrokenIDs:  []uint{},
		VerifiedAt: time.Now().UTC(),
	}
	if len(descRows) == 0 {
		return result, nil
	}

	// Reverse into ascending ID order for sequential chain verification.
	rows := make([]localmodel.AuditLog, len(descRows))
	for i := range descRows {
		rows[len(descRows)-1-i] = descRows[i]
	}

	// Look up the immediately preceding sealed row before our window so partial-window
	// verification validates the boundary link accurately.
	var anchorHash string
	var hasAnchor bool
	var anchorRow localmodel.AuditLog
	anchorErr := tenant.ApplyFilter(d.dbWithContext(ctx).Model(&localmodel.AuditLog{}), ctx).
		Where("id < ? AND entry_hash <> ''", rows[0].ID).
		Order("id DESC").
		Limit(1).
		First(&anchorRow).Error
	if anchorErr == nil && anchorRow.EntryHash != "" {
		anchorHash = anchorRow.EntryHash
		hasAnchor = true
	}

	lastSealedHash := anchorHash
	seenSealed := hasAnchor

	for i := range rows {
		row := &rows[i]
		if row.EntryHash == "" {
			result.LegacyUnhashed++
			continue
		}
		result.SealedCount++
		broken := !matchesAuditEntryHash(row)
		if !broken && seenSealed && row.PrevHash != lastSealedHash {
			broken = true
		}
		if broken {
			result.Valid = false
			result.BrokenIDs = append(result.BrokenIDs, row.ID)
		}
		lastSealedHash = row.EntryHash
		seenSealed = true
		result.HeadHash = row.EntryHash
	}

	return result, nil
}

// SealChainContext seals up to limit unhashed audit log rows strictly monotonically
// (id > latestSealed.ID, in ascending ID order) onto the tenant's latest sealed hash
// head. On Postgres it acquires a per-tenant pg_advisory_xact_lock so concurrent seal
// requests cannot fork prev_hash.
func (d *AuditLogDAO) SealChainContext(ctx context.Context, limit int) (AuditChainSealResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	limit = normalizeChainLimit(limit, defaultChainSealLimit)
	lockTenantID := tenant.FromContextOrDefault(ctx)

	db := d.dbWithContext(ctx)
	if db.Dialector == nil || db.Name() != "postgres" {
		unlock := lockLocalAuditChainTenant(lockTenantID)
		defer unlock()
	}

	var res AuditChainSealResult
	err := db.Transaction(func(tx *gorm.DB) error {
		if tx.Dialector != nil && tx.Name() == "postgres" {
			tenantKey := int32(lockTenantID & 0x7fffffff)
			if err := tx.Exec("SELECT pg_advisory_xact_lock(?, ?)", auditChainAdvisoryLockNamespace, tenantKey).Error; err != nil {
				return err
			}
		}

		scoped := tenant.ApplyFilter(tx.Model(&localmodel.AuditLog{}), ctx)

		var headHash string
		var latestSealedID uint
		var latestSealed localmodel.AuditLog
		if err := scoped.Session(&gorm.Session{}).
			Where("entry_hash <> ''").
			Order("id DESC").
			Limit(1).
			First(&latestSealed).Error; err == nil {
			headHash = latestSealed.EntryHash
			latestSealedID = latestSealed.ID
		}

		unsealedQuery := scoped.Session(&gorm.Session{}).
			Where("entry_hash = '' OR entry_hash IS NULL")
		if latestSealedID > 0 {
			unsealedQuery = unsealedQuery.Where("id > ?", latestSealedID)
		}

		var unsealed []localmodel.AuditLog
		if err := unsealedQuery.
			Order("id ASC").
			Limit(limit).
			Find(&unsealed).Error; err != nil {
			return err
		}

		prevHash := headHash
		for i := range unsealed {
			row := &unsealed[i]
			entryHash := ComputeAuditEntryHash(prevHash, row)
			if err := tx.Model(&localmodel.AuditLog{}).
				Where("id = ?", row.ID).
				Updates(map[string]any{
					"prev_hash":  prevHash,
					"entry_hash": entryHash,
				}).Error; err != nil {
				return err
			}
			prevHash = entryHash
			res.SealedCount++
		}
		res.HeadHash = prevHash
		res.SealedAt = time.Now().UTC()
		return nil
	})
	return res, err
}
