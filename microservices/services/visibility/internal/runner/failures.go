package runner

import (
	"fmt"
	"log"
	"time"

	"github.com/go-admin-kit/services/visibility/internal/model"
)

const maxTrackedUnpersistedFailures = 256

// Best effort: if storage is entirely unavailable the row can remain running;
// log the failed terminal write, remember the ID for immediate submit-time
// self-healing once storage recovers, and let startup recovery remain the
// outer safety net. Never turn a failed result/progress/completion write into
// a successful after-hook.
func (r *Runner) failGeoRun(tenantID, runID uint64, reason string) {
	log.Printf("geo run %d failed: %s", runID, reason)
	if err := r.store.UpdateGeoRun(tenantID, runID, map[string]any{"status": "failed", "error": taskError(reason), "finished_at": r.currentTime()}); err != nil {
		log.Printf("geo run %d persist failure state: %v", runID, err)
		r.recordUnpersistedGeoFailure(runID, reason)
		return
	}
	r.clearUnpersistedGeoFailure(runID)
}

func (r *Runner) failSerpTask(tenantID, taskID uint64, reason string) {
	log.Printf("serp task %d failed: %s", taskID, reason)
	if err := r.store.UpdateSerpTask(tenantID, taskID, map[string]any{"status": "failed", "error": taskError(reason), "finished_at": r.currentTime()}); err != nil {
		log.Printf("serp task %d persist failure state: %v", taskID, err)
		r.recordUnpersistedSerpFailure(taskID, reason)
		return
	}
	r.clearUnpersistedSerpFailure(taskID)
}

func (r *Runner) currentTime() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *Runner) recordUnpersistedGeoFailure(runID uint64, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unpersistedGeo == nil {
		r.unpersistedGeo = map[uint64]string{}
	}
	if len(r.unpersistedGeo) >= maxTrackedUnpersistedFailures {
		clear(r.unpersistedGeo)
	}
	r.unpersistedGeo[runID] = reason
}

func (r *Runner) clearUnpersistedGeoFailure(runID uint64) {
	r.mu.Lock()
	delete(r.unpersistedGeo, runID)
	r.mu.Unlock()
}

func (r *Runner) recordUnpersistedSerpFailure(taskID uint64, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.unpersistedSerp == nil {
		r.unpersistedSerp = map[uint64]string{}
	}
	if len(r.unpersistedSerp) >= maxTrackedUnpersistedFailures {
		clear(r.unpersistedSerp)
	}
	r.unpersistedSerp[taskID] = reason
}

func (r *Runner) clearUnpersistedSerpFailure(taskID uint64) {
	r.mu.Lock()
	delete(r.unpersistedSerp, taskID)
	r.mu.Unlock()
}

// recoverStaleGeoRunLocked inspects an existing DB running row when no local
// goroutine owns the tenant. If this runner previously failed to persist its
// failure state, or the row has aged past staleAfter, it transitions the row
// to failed so the tenant is never permanently deadlocked by a zombie run.
// Caller must hold r.mu.
func (r *Runner) recoverStaleGeoRunLocked(tenantID uint64, existing *model.GeoRun) (bool, error) {
	if existing == nil {
		return false, nil
	}
	reason, recover := r.unpersistedGeo[existing.ID]
	if !recover && r.staleAfter > 0 && !existing.CreatedAt.IsZero() && r.currentTime().Sub(existing.CreatedAt) >= r.staleAfter {
		reason = fmt.Sprintf("任务超过 %s 未完成且无活跃执行者，自动标记失败并恢复", r.staleAfter)
		recover = true
	}
	if !recover {
		return false, nil
	}
	if err := r.store.UpdateGeoRun(tenantID, existing.ID, map[string]any{
		"status":      "failed",
		"error":       taskError(reason),
		"finished_at": r.currentTime(),
	}); err != nil {
		return false, fmt.Errorf("recover stale geo run %d: %w", existing.ID, err)
	}
	delete(r.unpersistedGeo, existing.ID)
	log.Printf("geo run %d auto-recovered from stale running state: %s", existing.ID, reason)
	return true, nil
}

// recoverStaleSerpTaskLocked is the SERP counterpart of recoverStaleGeoRunLocked.
// Caller must hold r.mu.
func (r *Runner) recoverStaleSerpTaskLocked(tenantID uint64, existing *model.SerpTask) (bool, error) {
	if existing == nil {
		return false, nil
	}
	reason, recover := r.unpersistedSerp[existing.ID]
	if !recover && r.staleAfter > 0 && !existing.CreatedAt.IsZero() && r.currentTime().Sub(existing.CreatedAt) >= r.staleAfter {
		reason = fmt.Sprintf("任务超过 %s 未完成且无活跃执行者，自动标记失败并恢复", r.staleAfter)
		recover = true
	}
	if !recover {
		return false, nil
	}
	if err := r.store.UpdateSerpTask(tenantID, existing.ID, map[string]any{
		"status":      "failed",
		"error":       taskError(reason),
		"finished_at": r.currentTime(),
	}); err != nil {
		return false, fmt.Errorf("recover stale serp task %d: %w", existing.ID, err)
	}
	delete(r.unpersistedSerp, existing.ID)
	log.Printf("serp task %d auto-recovered from stale running state: %s", existing.ID, reason)
	return true, nil
}

func taskError(text string) string {
	runes := []rune(text)
	if len(runes) > 512 {
		return string(runes[:512])
	}
	return text
}
