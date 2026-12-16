package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The PBX A-leg UUID identifies a reservation across service replicas and restarts.
type CCPrepaidHold struct {
	TenantID    uint64 `gorm:"primaryKey;autoIncrement:false;index:idx_cc_live_holds,priority:1"`
	CallID      string `gorm:"primaryKey;size:64"`
	AmountFen   int64
	MaxDuration int64
	Active      bool      `gorm:"not null;index:idx_cc_live_holds,priority:2"`
	Ended       bool      `gorm:"not null;default:false"`
	Pending     bool      `gorm:"not null;default:false"`
	ExpiresAt   time.Time `gorm:"not null;index:idx_cc_live_holds,priority:3;index"`
}

func (CCPrepaidHold) TableName() string { return "cc_prepaid_holds" }

// settlementDB preserves an active cross-tenant transaction scope (AcceptCDR /
// SettleCall worker transactions) so nested helpers never trigger a mid-tx
// scope change, while standalone calls strictly enforce single-tenant isolation.
func (s *Store) settlementDB(ctx context.Context, tenant uint64) *gorm.DB {
	if s.db != nil && s.db.Statement != nil && dbscope.IsCrossTenant(s.db.Statement.Context) {
		return dbscope.System(s.db.WithContext(ctx))
	}
	return dbscope.Tenant(s.db.WithContext(ctx), tenant)
}

// Record terminal signaling without giving back money for an answered call.
// If the CREATE/risk event arrives late, its UUID cannot acquire a new hold.
func (s *Store) ObserveHangup(ctx context.Context, tenant uint64, id string, unbilled bool) error {
	if tenant == 0 {
		return dbscope.ErrTenantRequired
	}
	if unbilled {
		return s.ReleaseCallHold(ctx, tenant, id)
	}
	h := CCPrepaidHold{TenantID: tenant, CallID: id, Ended: true, ExpiresAt: time.Now().Add(24 * time.Hour)}
	return s.settlementDB(ctx, tenant).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "call_id"}}, DoUpdates: clause.Assignments(map[string]any{"ended": true})}).Create(&h).Error
}

func (s *Store) ReleaseCallHold(ctx context.Context, tenant uint64, callID string) error {
	return s.closeCallHold(ctx, tenant, callID, false)
}

func (s *Store) closeCallHold(ctx context.Context, tenant uint64, callID string, settled bool) error {
	if tenant == 0 {
		return dbscope.ErrTenantRequired
	}
	// The tombstone also covers a CHANNEL_CREATE risk check arriving after hangup.
	hold := CCPrepaidHold{TenantID: tenant, CallID: callID, ExpiresAt: time.Now().Add(24 * time.Hour)}
	conflict := clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "call_id"}},
		DoUpdates: clause.Assignments(map[string]any{"active": false, "pending": false, "expires_at": hold.ExpiresAt})}
	if !settled {
		conflict.Where = clause.Where{Exprs: []clause.Expression{clause.Eq{Column: clause.Column{Table: "cc_prepaid_holds", Name: "pending"}, Value: false}}}
	}
	return s.settlementDB(ctx, tenant).Clauses(conflict).Create(&hold).Error
}

// The row is both the immutable pricing decision and the durable charge job.
// Rows for free calls also survive later tariff changes and redelivery.
type CCSettlement struct {
	CallID      string `gorm:"primaryKey;size:64"`
	TenantID    uint64 `gorm:"not null;index"`
	Direction   string `gorm:"size:16"`
	Caller      string `gorm:"size:64"`
	Callee      string `gorm:"size:64"`
	BillSec     int
	RateID      uint64
	Amount      int64
	Status      string `gorm:"size:16;not null;index:idx_cc_due_settlements,priority:1"`
	Attempts    int
	NextAttempt time.Time `gorm:"not null;index:idx_cc_due_settlements,priority:2"`
	LastError   string    `gorm:"type:text"`
	CreatedAt   time.Time
}

func (CCSettlement) TableName() string { return "cc_call_settlements" }

func BillAmount(billSec int64, rate *CCRate) int64 {
	step := int64(rate.BillingStep)
	if step <= 0 {
		step = 60
	}
	return rate.ConnectFee + ((billSec+step-1)/step)*step*rate.RatePerMin/60
}

// Commit the raw CDR, merged call and durable settlement job before acknowledging delivery.
func (s *Store) AcceptCDR(ctx context.Context, in *Call, raw string, billSec int) (*Call, error) {
	var saved *Call
	err := dbscope.System(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		st := NewWithDB(tx)
		input := *in
		var err error
		saved, err = st.ApplyEvent(ctx, "cdr.json", &input)
		if err != nil {
			return err
		}
		job := CCSettlement{CallID: saved.CallID, TenantID: saved.TenantID, Direction: saved.Direction, Caller: saved.Caller, Callee: saved.Callee, BillSec: billSec, NextAttempt: time.Now(), Status: "ignored"}
		if saved.SettlementVersion == 0 {
			job.Status = "legacy"
			// A recent pre-upgrade hangup may be seeing its first CDR. Historic
			// free calls had no charge row, and old raw logs could be purged.
			// Without positive evidence, keep the receipt for operator review.
			if saved.EndedAt != nil && saved.EndedAt.After(time.Now().Add(-24*time.Hour)) && strings.EqualFold(saved.Direction, "outbound") && billSec != 0 {
				var seen, charged int64
				if err := tx.Model(&WebhookLog{}).Where("event = ? AND call_id = ?", "cdr.json", saved.CallID).Count(&seen).Error; err != nil {
					return err
				}
				if err := tx.Model(&CCCallCharge{}).Where("call_id = ?", saved.CallID).Count(&charged).Error; err != nil {
					return err
				}
				if seen == 0 && charged == 0 {
					job.Status = "review"
					job.LastError = "pre-upgrade hangup without a recorded earlier CDR or charge"
				}
			}
		} else if (strings.EqualFold(saved.Direction, "outbound") || saved.Direction == "") && billSec != 0 {
			job.Status = "pending"
		}
		if err = st.LogWebhook(ctx, "cdr.json", saved.CallID, raw); err != nil {
			return err
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&job)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 && billSec >= 0 {
			// A redelivered complete CDR can fill missing billsec. A webhook
			// duration may include ringing and cannot substitute for this field.
			if err := tx.Model(&CCSettlement{}).Where("call_id = ? AND status = ? AND bill_sec < 0", saved.CallID, "pending").
				Updates(map[string]any{"bill_sec": billSec, "next_attempt": time.Now()}).Error; err != nil {
				return err
			}
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if job.Status == "pending" {
			return st.keepCallHold(ctx, job.TenantID, job.CallID, 0)
		}
		if strings.EqualFold(saved.Direction, "outbound") {
			return st.closeCallHold(ctx, saved.TenantID, saved.CallID, true)
		}
		return nil
	})
	return saved, err
}

// A durable CDR takes ownership of its hold. Once priced, retain the complete
// amount during retries. A missing CDR still expires on the original call limit.
func (s *Store) keepCallHold(ctx context.Context, tenant uint64, id string, amount int64) error {
	if tenant == 0 {
		return dbscope.ErrTenantRequired
	}
	hold := CCPrepaidHold{TenantID: tenant, CallID: id, AmountFen: amount, Pending: true, Active: true, ExpiresAt: time.Now().Add(24 * time.Hour)}
	changes := map[string]any{"active": true, "pending": true}
	if amount > 0 {
		changes["amount_fen"] = amount
	}
	return s.settlementDB(ctx, tenant).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "call_id"}}, DoUpdates: clause.Assignments(changes)}).Create(&hold).Error
}

func (s *Store) SettleCall(ctx context.Context, callID string) error {
	var attempts int
	var charge bool
	var settledTenant uint64
	err := dbscope.Worker(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		var job CCSettlement
		got := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("call_id = ? AND status = ? AND next_attempt <= ?", callID, "pending", time.Now()).Limit(1).Find(&job)
		if got.Error != nil || got.RowsAffected == 0 {
			return got.Error
		}
		attempts = job.Attempts
		settledTenant = job.TenantID
		if job.Amount > 0 {
			charge = true
			return nil
		}
		st := NewWithDB(tx)
		originalTenant := job.TenantID
		status, err := st.priceSettlement(ctx, &job)
		if err != nil {
			return err
		}
		settledTenant = job.TenantID
		if originalTenant != job.TenantID {
			if err := st.closeCallHold(ctx, originalTenant, callID, true); err != nil {
				return err
			}
		}
		if err := tx.Model(&job).Updates(map[string]any{"status": status, "tenant_id": job.TenantID, "direction": job.Direction, "caller": job.Caller, "callee": job.Callee, "amount": job.Amount, "rate_id": job.RateID, "last_error": ""}).Error; err != nil {
			return err
		}
		if status != "pending" {
			return st.closeCallHold(ctx, job.TenantID, callID, true)
		}
		charge = true
		return st.keepCallHold(ctx, job.TenantID, callID, job.Amount)
	})
	if err == nil && charge {
		// Debit, terminal job status and release commit together. Concurrent
		// deliveries serialize here; ChargeCall also enforces the unique call_id.
		err = dbscope.Tenant(s.db.WithContext(ctx), settledTenant).Transaction(func(tx *gorm.DB) error {
			var job CCSettlement
			got := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("call_id = ? AND status = ?", callID, "pending").Limit(1).Find(&job)
			if got.Error != nil || got.RowsAffected == 0 {
				return got.Error
			}
			st := NewWithDB(tx)
			_, err := st.ChargeCall(ctx, &CCCallCharge{TenantID: job.TenantID, CallID: job.CallID, Caller: job.Caller, Callee: job.Callee, BillSec: job.BillSec, RateID: job.RateID, Amount: job.Amount, CreatedAt: job.CreatedAt})
			if err != nil {
				return err
			}
			if err := st.closeCallHold(ctx, job.TenantID, callID, true); err != nil {
				return err
			}
			return tx.Model(&job).Updates(map[string]any{"status": "charged", "last_error": ""}).Error
		})
	}
	if err == nil {
		return nil
	}
	delay := time.Second * (1 << min(attempts, 10))
	marked := dbscope.Worker(s.db.WithContext(ctx)).Model(&CCSettlement{}).Where("call_id = ? AND status = ?", callID, "pending").
		Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"), "last_error": err.Error(), "next_attempt": time.Now().Add(delay)})
	return errors.Join(err, marked.Error)
}

func (s *Store) priceSettlement(ctx context.Context, job *CCSettlement) (string, error) {
	if job.Direction == "" || job.Callee == "" {
		var call Call
		if err := dbscope.Worker(s.db.WithContext(ctx)).Select("tenant_id", "direction", "callee", "caller").Where("call_id = ?", job.CallID).Take(&call).Error; err != nil {
			return "", err
		}
		if job.Direction == "" {
			job.Direction = call.Direction
		}
		if job.Callee == "" {
			job.Callee = call.Callee
		}
		if job.Caller == "" {
			job.Caller = call.Caller
		}
		if job.TenantID == 1 && call.TenantID > 1 {
			job.TenantID = call.TenantID
		}
	}
	if strings.EqualFold(job.Direction, "inbound") || job.BillSec == 0 {
		return "ignored", nil
	}
	if !strings.EqualFold(job.Direction, "outbound") || job.Callee == "" || job.BillSec < 0 {
		return "", errors.New("waiting for CDR billing fields")
	}
	rate, err := s.rateAt(ctx, job.TenantID, job.Callee, job.CreatedAt)
	if err != nil {
		return "", err
	}
	if rate != nil {
		job.RateID, job.Amount = rate.ID, BillAmount(int64(job.BillSec), rate)
		if job.Amount > 0 {
			return "pending", nil
		}
	}
	return "free", nil
}

func (s *Store) ReconcileSettlements(ctx context.Context) error {
	var ids []string
	db := dbscope.Worker(s.db.WithContext(ctx))
	if err := db.Model(&CCSettlement{}).Where("status = ? AND next_attempt <= ?", "pending", time.Now()).Order("next_attempt, call_id").Limit(100).Pluck("call_id", &ids).Error; err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.SettleCall(ctx, id); err != nil {
			errs = append(errs, err)
		}
	}
	prune := db.Where("pending = ? AND expires_at <= ?", false, time.Now()).Delete(&CCPrepaidHold{}).Error
	return errors.Join(append(errs, prune)...)
}

// Closing a rate version in the same transaction as an edit/deletion preserves
// the price of an accepted CDR. New rates are represented by cc_rates itself.
type CCRateVersion struct {
	ID          uint64 `gorm:"primaryKey"`
	RateID      uint64
	TenantID    uint64 `gorm:"not null;index:idx_cc_tariff_interval,priority:1"`
	Prefix      string `gorm:"size:32;not null"`
	RatePerMin  int64
	BillingStep int
	ConnectFee  int64
	ValidFrom   time.Time
	ValidUntil  time.Time `gorm:"not null;index:idx_cc_tariff_interval,priority:2"`
}

func (CCRateVersion) TableName() string { return "cc_rate_versions" }

func archiveRate(tx *gorm.DB, rate *CCRate, until time.Time) error {
	return tx.Create(&CCRateVersion{TenantID: rate.TenantID, RateID: rate.ID, Prefix: rate.Prefix,
		RatePerMin: rate.RatePerMin, BillingStep: rate.BillingStep, ConnectFee: rate.ConnectFee,
		ValidFrom: rate.UpdatedAt, ValidUntil: until}).Error
}

func (s *Store) rateAt(ctx context.Context, tenant uint64, number string, at time.Time) (*CCRate, error) {
	if tenant == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var rates []CCRate
	err := s.settlementDB(ctx, tenant).Raw(`
		SELECT id, prefix, rate_per_min, billing_step, connect_fee FROM cc_rates
		WHERE tenant_id = ? AND (updated_at IS NULL OR updated_at <= ?)
		UNION ALL
		SELECT rate_id AS id, prefix, rate_per_min, billing_step, connect_fee FROM cc_rate_versions
		WHERE tenant_id = ? AND valid_from <= ? AND valid_until > ?`, tenant, at, tenant, at, at).Scan(&rates).Error
	if err != nil {
		return nil, err
	}
	var best *CCRate
	for i := range rates {
		if strings.HasPrefix(number, rates[i].Prefix) && (best == nil || len(rates[i].Prefix) > len(best.Prefix)) {
			best = &rates[i]
		}
	}
	return best, nil
}
