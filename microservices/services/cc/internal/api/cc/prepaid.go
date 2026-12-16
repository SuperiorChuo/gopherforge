package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	store "github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	maxPrepaidCallSec int64 = 4 * 3600
	prepaidRingGrace        = 3 * time.Minute
)

// computePrepaidQuota calculates whether a call is billable, its minimum 1-step +
// connect-fee cost (fen), and the maximum affordable duration in seconds.
func computePrepaidQuota(availFen int64, rate *store.CCRate) (paid bool, minCost int64, maxSec int64) {
	if rate == nil || (rate.RatePerMin <= 0 && rate.ConnectFee <= 0) {
		return false, 0, 0
	}
	minCost = store.BillAmount(1, rate)
	if minCost <= 0 {
		return false, 0, 0
	}
	if availFen < minCost || availFen <= 0 {
		return true, minCost, 0
	}
	if rate.RatePerMin <= 0 {
		// 仅收接通费、按分钟费率为 0：余额覆盖接通费即可放行，设 4h 兜底上限。
		return true, minCost, maxPrepaidCallSec
	}
	stepSec := int64(rate.BillingStep)
	if stepSec <= 0 {
		stepSec = 60
	}
	rem := availFen - rate.ConnectFee
	maxSteps := (rem * 60 / rate.RatePerMin) / stepSec
	if maxSteps < 1 {
		maxSteps = 1
	}
	for maxSteps > 1 && store.BillAmount(maxSteps*stepSec, rate) > availFen {
		maxSteps--
	}
	for (maxSteps+1)*stepSec <= maxPrepaidCallSec && store.BillAmount((maxSteps+1)*stepSec, rate) <= availFen {
		maxSteps++
	}
	maxSec = maxSteps * stepSec
	if maxSec > maxPrepaidCallSec {
		maxSec = maxPrepaidCallSec
	}
	if maxSec < 1 {
		maxSec = 1
	}
	return true, minCost, maxSec
}

func (s *Server) checkPrepaidAffordable(ctx context.Context, tenant uint64, rate *store.CCRate) (int64, int, string) {
	_, maxSec, status, msg := s.prepaidQuota(ctx, tenant, rate, "", nil)
	return maxSec, status, msg
}

// All cc-service replicas serialize reservations on the tenant account row.
// A blank call ID only quotes the queue; subsequent dispatch reserves the call.
func (s *Server) prepaidQuota(ctx context.Context, tenant uint64, rate *store.CCRate, callID string, softphone *internalRiskReq) (string, int64, int, string) {
	if _, err := s.Store.GetOrCreateAccount(ctx, tenant); err != nil {
		return "", 0, http.StatusInternalServerError, "load billing account failed"
	}
	var maxSec int64
	var status int
	var msg string
	err := s.Store.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var acc store.CCBillingAccount
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ?", tenant).Take(&acc).Error; err != nil {
			return err
		}
		if acc.Status == "frozen" {
			status, msg = http.StatusForbidden, "账户已冻结"
			return nil
		}
		now := time.Now()
		if callID != "" {
			var old store.CCPrepaidHold
			err := tx.Where("tenant_id = ? AND call_id = ?", tenant, callID).Take(&old).Error
			if err == nil {
				if !old.Active || old.Ended || old.Pending || !old.ExpiresAt.After(now) {
					status, msg = http.StatusConflict, "通话预占已结束"
					return nil
				}
				maxSec = old.MaxDuration
				return nil
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		var reserved int64
		if err := tx.Model(&store.CCPrepaidHold{}).Where("tenant_id = ? AND active = ? AND (pending = ? OR expires_at > ?)", tenant, true, true, now).
			Select("COALESCE(SUM(amount_fen),0)").Scan(&reserved).Error; err != nil {
			return err
		}
		paid, minCost, limit := computePrepaidQuota(acc.Balance+acc.CreditLimit-reserved, rate)
		maxSec = limit
		if paid && maxSec <= 0 {
			status, msg = http.StatusPaymentRequired, "余额不足"
			return nil
		}
		if callID == "" {
			return nil
		}
		lifetime := maxSec
		if softphone != nil {
			// Approve and record a CHANNEL_CREATE once even if another replica
			// receives the same request while the first is in progress.
			var perMin int64
			if rate != nil {
				perMin = rate.RatePerMin
			}
			from := firstNonEmpty(softphone.FromExt, "softphone")
			scoped := Server{Store: store.NewWithDB(tx)}
			decision, err := scoped.evaluateOutboundRisk(ctx, tenant, from, softphone.To, perMin, true)
			if err != nil {
				return err
			}
			if !decision.Allow {
				status, msg = decision.Status, decision.Reason
				return nil
			}
			if !paid {
				lifetime = maxPrepaidCallSec
			}
		} else if !paid {
			return nil
		}
		if softphone != nil && softphone.CallID == "" {
			lifetime = 0
		} // Old control-api cannot echo its generated UUID.
		return tx.Create(&store.CCPrepaidHold{TenantID: tenant, CallID: callID, Active: true, AmountFen: minCost, MaxDuration: maxSec, ExpiresAt: now.Add(time.Duration(lifetime)*time.Second + prepaidRingGrace)}).Error
	})
	if err != nil {
		log.Printf("cc prepaid quota: %v", err)
		return "", 0, http.StatusInternalServerError, "check prepaid reservation failed"
	}
	return callID, maxSec, status, msg
}

func (s *Server) reservePrepaid(ctx context.Context, tenant uint64, rate *store.CCRate, callID string) (string, int64, int, string) {
	if callID == "" {
		callID = uuid.NewString()
	}
	return s.prepaidQuota(ctx, tenant, rate, callID, nil)
}

// Roll back an originate that failed even when its HTTP client has disconnected.
func (s *Server) releasePrepaidReservation(tenant uint64, callID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Store.ReleaseCallHold(ctx, tenant, callID); err != nil {
		log.Printf("cc prepaid release call=%s: %v", callID, err)
	}
}
