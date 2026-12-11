package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

const (
	maxPrepaidCallSec  int64 = 4 * 3600
	defaultReserveTTL        = 3 * time.Minute
)

type prepaidReservation struct {
	id        uint64
	amountFen int64
	expiresAt time.Time
}

// prepaidLedger tracks inflight outbound call budget reservations per tenant
// so concurrent originations cannot overdraw a tenant's available balance.
type prepaidLedger struct {
	mu      sync.Mutex
	nextID  uint64
	entries map[uint64][]prepaidReservation
	ttl     time.Duration
}

func (s *Server) prepaid() *prepaidLedger {
	s.prepaidOnce.Do(func() {
		if s.prepaidState == nil {
			s.prepaidState = &prepaidLedger{
				entries: make(map[uint64][]prepaidReservation),
				ttl:     defaultReserveTTL,
			}
		}
	})
	return s.prepaidState
}

func (l *prepaidLedger) pruneLocked(tenantID uint64, now time.Time) int64 {
	list := l.entries[tenantID]
	if len(list) == 0 {
		return 0
	}
	kept := list[:0]
	var total int64
	for _, r := range list {
		if now.Before(r.expiresAt) {
			kept = append(kept, r)
			total += r.amountFen
		}
	}
	if len(kept) == 0 {
		delete(l.entries, tenantID)
	} else {
		l.entries[tenantID] = kept
	}
	return total
}

// computePrepaidQuota calculates whether a call is billable, its minimum 1-step +
// connect-fee cost (fen), and the maximum affordable duration in seconds.
func computePrepaidQuota(availFen int64, rate *store.CCRate) (paid bool, minCost int64, maxSec int64) {
	if rate == nil || (rate.RatePerMin <= 0 && rate.ConnectFee <= 0) {
		return false, 0, 0
	}
	minCost = billAmount(1, rate)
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
	for maxSteps > 1 && billAmount(maxSteps*stepSec, rate) > availFen {
		maxSteps--
	}
	for (maxSteps+1)*stepSec <= maxPrepaidCallSec && billAmount((maxSteps+1)*stepSec, rate) <= availFen {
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

// checkPrepaidAffordable verifies account status and available balance (including
// active concurrent reservations) without creating a new reservation (used at queue time).
func (s *Server) checkPrepaidAffordable(ctx context.Context, tenantID uint64, rate *store.CCRate) (int64, int, string) {
	l := s.prepaid()
	l.mu.Lock()
	defer l.mu.Unlock()

	acc, err := s.Store.GetOrCreateAccount(ctx, tenantID)
	if err != nil {
		return 0, http.StatusInternalServerError, "load billing account failed"
	}
	if acc.Status == "frozen" {
		return 0, http.StatusForbidden, "账户已冻结"
	}
	reserved := l.pruneLocked(tenantID, time.Now())
	avail := acc.Balance + acc.CreditLimit - reserved
	paid, _, maxSec := computePrepaidQuota(avail, rate)
	if paid && maxSec <= 0 {
		return 0, http.StatusPaymentRequired, "余额不足"
	}
	return maxSec, 0, ""
}

// reservePrepaid atomically checks account status, effective available balance
// (minus active reservations), and reserves the minimum 1-step + connect-fee cost
// for an inflight outbound call.
func (s *Server) reservePrepaid(ctx context.Context, tenantID uint64, rate *store.CCRate) (resID uint64, maxSec int64, status int, msg string) {
	l := s.prepaid()
	l.mu.Lock()
	defer l.mu.Unlock()

	acc, err := s.Store.GetOrCreateAccount(ctx, tenantID)
	if err != nil {
		return 0, 0, http.StatusInternalServerError, "load billing account failed"
	}
	if acc.Status == "frozen" {
		return 0, 0, http.StatusForbidden, "账户已冻结"
	}
	now := time.Now()
	reserved := l.pruneLocked(tenantID, now)
	avail := acc.Balance + acc.CreditLimit - reserved
	paid, minCost, maxSec := computePrepaidQuota(avail, rate)
	if paid && maxSec <= 0 {
		return 0, 0, http.StatusPaymentRequired, "余额不足"
	}
	if paid && minCost > 0 {
		l.nextID++
		resID = l.nextID
		ttl := l.ttl
		if ttl <= 0 {
			ttl = defaultReserveTTL
		}
		l.entries[tenantID] = append(l.entries[tenantID], prepaidReservation{
			id:        resID,
			amountFen: minCost,
			expiresAt: now.Add(ttl),
		})
	}
	return resID, maxSec, 0, ""
}

// releasePrepaidReservation releases a specific reservation (e.g. when FS originate or risk check fails).
func (s *Server) releasePrepaidReservation(tenantID, resID uint64) {
	if resID == 0 {
		return
	}
	l := s.prepaid()
	l.mu.Lock()
	defer l.mu.Unlock()

	list := l.entries[tenantID]
	for i, r := range list {
		if r.id == resID {
			list = append(list[:i], list[i+1:]...)
			if len(list) == 0 {
				delete(l.entries, tenantID)
			} else {
				l.entries[tenantID] = list
			}
			return
		}
	}
}

// consumePrepaidReservation pops the oldest active reservation for a tenant when
// an outbound call settles (CDR charged or call hung up).
func (s *Server) consumePrepaidReservation(tenantID uint64) {
	l := s.prepaid()
	l.mu.Lock()
	defer l.mu.Unlock()

	_ = l.pruneLocked(tenantID, time.Now())
	list := l.entries[tenantID]
	if len(list) == 0 {
		return
	}
	if len(list) == 1 {
		delete(l.entries, tenantID)
		return
	}
	l.entries[tenantID] = list[1:]
}
