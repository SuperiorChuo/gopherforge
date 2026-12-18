package acd

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

// SkillEntry captures one skill proficiency/priority binding for an agent.
type SkillEntry struct {
	SkillID     uint64
	Proficiency int
	Priority    int
	QueueID     uint64
}

// AgentCandidate aggregates one agent's live omnichannel capacity and skill bindings.
type AgentCandidate struct {
	Capacity store.CCACDAgentCapacity
	Skills   []SkillEntry
}

// RouteInput holds all pure inputs required to select the best available agent for a waiting call.
type RouteInput struct {
	Queue             store.CCACDQueue
	Call              WaitingCall
	Candidates        []AgentCandidate
	StickyAgentUserID uint64
	RoundRobinCursor  uint64
	Now               time.Time
}

// CanAcceptVoice checks the Omnichannel Unified Capacity Gate for an incoming voice call:
// the agent must be ready, have available voice slot capacity, and not be blocked by active IM
// sessions when voice_blocks_im is enabled.
func CanAcceptVoice(c store.CCACDAgentCapacity) bool {
	if strings.ToLower(strings.TrimSpace(c.State)) != "ready" {
		return false
	}
	if c.MaxVoiceSlots <= 0 || c.ActiveVoiceSlots >= c.MaxVoiceSlots {
		return false
	}
	if c.VoiceBlocksIM && c.ActiveIMSlots > 0 {
		return false
	}
	return true
}

// CanAcceptIM checks the Omnichannel Unified Capacity Gate for an incoming IM session.
func CanAcceptIM(c store.CCACDAgentCapacity) bool {
	if strings.ToLower(strings.TrimSpace(c.State)) != "ready" {
		return false
	}
	if c.MaxIMSlots <= 0 || c.ActiveIMSlots >= c.MaxIMSlots {
		return false
	}
	if c.VoiceBlocksIM && c.ActiveVoiceSlots > 0 {
		return false
	}
	return true
}

// SelectAgent chooses the highest-scoring eligible agent according to the queue strategy,
// sticky agent preference, skill requirements, and omnichannel capacity gate.
// Returns (nil, "") when no eligible agent is available.
func SelectAgent(in RouteInput) (*AgentCandidate, string) {
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}

	// Determine whether this queue has explicit agent bindings (queue_id == Queue.ID).
	hasQueueSpecificBindings := false
	if in.Queue.ID > 0 {
		for _, cand := range in.Candidates {
			if candidateBoundToQueue(cand, in.Queue.ID) {
				hasQueueSpecificBindings = true
				break
			}
		}
	}

	eligible := make([]AgentCandidate, 0, len(in.Candidates))
	for _, cand := range in.Candidates {
		if strings.TrimSpace(cand.Capacity.Extension) == "" {
			continue
		}
		if !CanAcceptVoice(cand.Capacity) {
			continue
		}
		if hasQueueSpecificBindings && !candidateBoundToQueue(cand, in.Queue.ID) {
			continue
		}
		if !satisfiesRequiredSkills(cand, in.Queue.ID, in.Call.RequiredSkillIDs) {
			continue
		}
		eligible = append(eligible, cand)
	}
	if len(eligible) == 0 {
		return nil, ""
	}

	strategy, ok := store.NormalizeACDStrategy(in.Queue.Strategy)
	if !ok {
		strategy = "longest_idle"
	}

	// Sticky Agent Routing: prefer the last agent who answered this caller within sticky_agent_days.
	if in.StickyAgentUserID > 0 && (strategy == "sticky_first" || in.Queue.StickyAgentDays > 0) {
		for i := range eligible {
			if eligible[i].Capacity.UserID == in.StickyAgentUserID {
				picked := eligible[i]
				return &picked, "sticky_first"
			}
		}
	}

	switch strategy {
	case "skill_weighted":
		bestIdx := 0
		bestScore := skillWeightedScore(eligible[0], in.Queue.ID, in.Call.RequiredSkillIDs, now)
		bestIdle := idleSince(eligible[0].Capacity)
		for i := 1; i < len(eligible); i++ {
			sc := skillWeightedScore(eligible[i], in.Queue.ID, in.Call.RequiredSkillIDs, now)
			idle := idleSince(eligible[i].Capacity)
			if sc > bestScore ||
				(sc == bestScore && idle.Before(bestIdle)) ||
				(sc == bestScore && idle.Equal(bestIdle) && eligible[i].Capacity.UserID < eligible[bestIdx].Capacity.UserID) {
				bestIdx = i
				bestScore = sc
				bestIdle = idle
			}
		}
		picked := eligible[bestIdx]
		return &picked, "skill_weighted"

	case "round_robin":
		sort.Slice(eligible, func(i, j int) bool {
			return eligible[i].Capacity.UserID < eligible[j].Capacity.UserID
		})
		idx := int(in.RoundRobinCursor % uint64(len(eligible)))
		picked := eligible[idx]
		return &picked, "round_robin"

	default: // longest_idle & sticky_first fallback
		bestIdx := 0
		bestIdle := idleSince(eligible[0].Capacity)
		for i := 1; i < len(eligible); i++ {
			idle := idleSince(eligible[i].Capacity)
			if idle.Before(bestIdle) ||
				(idle.Equal(bestIdle) && eligible[i].Capacity.UserID < eligible[bestIdx].Capacity.UserID) {
				bestIdx = i
				bestIdle = idle
			}
		}
		picked := eligible[bestIdx]
		return &picked, "longest_idle"
	}
}

func candidateBoundToQueue(cand AgentCandidate, queueID uint64) bool {
	for _, sk := range cand.Skills {
		if sk.QueueID == queueID {
			return true
		}
	}
	return false
}

func candidateSkillMap(cand AgentCandidate, queueID uint64) map[uint64]SkillEntry {
	out := make(map[uint64]SkillEntry, len(cand.Skills))
	// Global skills (queue_id == 0) apply first; queue-specific skills override them.
	for _, sk := range cand.Skills {
		if sk.QueueID == 0 {
			out[sk.SkillID] = sk
		}
	}
	if queueID > 0 {
		for _, sk := range cand.Skills {
			if sk.QueueID == queueID {
				out[sk.SkillID] = sk
			}
		}
	}
	return out
}

func satisfiesRequiredSkills(cand AgentCandidate, queueID uint64, required []uint64) bool {
	if len(required) == 0 {
		return true
	}
	m := candidateSkillMap(cand, queueID)
	for _, reqID := range required {
		if reqID == 0 {
			continue
		}
		if _, ok := m[reqID]; !ok {
			return false
		}
	}
	return true
}

func skillWeightedScore(cand AgentCandidate, queueID uint64, required []uint64, now time.Time) float64 {
	m := candidateSkillMap(cand, queueID)
	var profSum float64
	minPriority := 100
	if len(required) > 0 {
		for _, reqID := range required {
			if sk, ok := m[reqID]; ok {
				profSum += float64(sk.Proficiency)
				if sk.Priority < minPriority {
					minPriority = sk.Priority
				}
			}
		}
	} else {
		for _, sk := range m {
			profSum += float64(sk.Proficiency)
			if sk.Priority < minPriority {
				minPriority = sk.Priority
			}
		}
	}
	idleSec := now.Sub(idleSince(cand.Capacity)).Seconds()
	if idleSec < 0 {
		idleSec = 0
	}
	idleBonus := math.Min(idleSec, 3600) * 0.1
	priorityBonus := float64(100-minPriority) * 0.5
	if priorityBonus < 0 {
		priorityBonus = 0
	}
	return profSum*100.0 + priorityBonus + idleBonus
}

func idleSince(c store.CCACDAgentCapacity) time.Time {
	t := c.StateChangedAt
	if c.LastCallEndedAt != nil {
		if t.IsZero() || c.LastCallEndedAt.After(t) {
			t = *c.LastCallEndedAt
		}
	}
	return t
}
