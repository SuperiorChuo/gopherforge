package dialer

import (
	"time"

	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

// SelectCallerID chooses the best eligible outbound caller-ID entry using weighted LRU:
//   - skips disabled entries
//   - auto-resets daily counter when used_date != today (Asia/Shanghai)
//   - enforces daily_limit (> 0) and cooldown_sec (> 0)
//   - picks the lowest (effective_used_today / weight), breaking ties by oldest last_used_at (nil first),
//     then higher weight, then lower ID.
//
// Returns nil when no caller-ID entry is eligible.
func SelectCallerID(pool []store.CCCallerIDPool, now time.Time) *store.CCCallerIDPool {
	if len(pool) == 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	today := now.In(store.AsiaShanghai()).Format("2006-01-02")

	var best *store.CCCallerIDPool
	var bestScore float64

	for i := range pool {
		e := pool[i]
		if !e.Enabled || e.Number == "" {
			continue
		}
		effUsed := e.UsedToday
		if e.UsedDate != today {
			effUsed = 0
		}
		if e.DailyLimit > 0 && effUsed >= e.DailyLimit {
			continue
		}
		if e.CooldownSec > 0 && e.LastUsedAt != nil {
			if now.Sub(*e.LastUsedAt) < time.Duration(e.CooldownSec)*time.Second {
				continue
			}
		}
		weight := e.Weight
		if weight <= 0 {
			weight = 1
		}
		score := float64(effUsed) / float64(weight)
		if best == nil || betterCallerID(e, score, *best, bestScore) {
			candidate := e
			candidate.UsedToday = effUsed
			candidate.UsedDate = today
			best = &candidate
			bestScore = score
		}
	}
	return best
}

func betterCallerID(a store.CCCallerIDPool, scoreA float64, b store.CCCallerIDPool, scoreB float64) bool {
	if scoreA != scoreB {
		return scoreA < scoreB
	}
	// LRU tie-break: never-used beats used; older last_used_at beats newer.
	if a.LastUsedAt == nil && b.LastUsedAt != nil {
		return true
	}
	if a.LastUsedAt != nil && b.LastUsedAt == nil {
		return false
	}
	if a.LastUsedAt != nil && b.LastUsedAt != nil && !a.LastUsedAt.Equal(*b.LastUsedAt) {
		return a.LastUsedAt.Before(*b.LastUsedAt)
	}
	if a.Weight != b.Weight {
		return a.Weight > b.Weight
	}
	return a.ID < b.ID
}
