// Package dialer implements the progressive and predictive outbound dialer,
// adaptive pacing with abandon-rate redline throttling, call-window guards,
// and weighted LRU outbound caller-ID pool rotation.
package dialer

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

const (
	minASRFloor          = 0.15
	defaultPacingRatio   = 1.5
	maxPacingRatio       = 4.0
	defaultAbandonTarget = 3.0 // 3.0% FTC/regulatory abandon redline
)

// PacingInput holds all pure telemetry inputs for one dialer pacing calculation.
type PacingInput struct {
	DialMode              string
	IdleAgents            int
	ActiveDials           int
	MaxConcurrency        int
	ConfiguredPacingRatio float64
	TargetAbandonRate     float64 // percentage points (e.g. 3.0 = 3%)
	AnswerRatePct         float64 // 0..100
	AbandonRatePct        float64 // 0..100
	SampleCount           int
}

// PacingResult reports how many additional outbound legs to originate on this tick.
type PacingResult struct {
	CallsToOriginate     int
	DesiredConcurrency   int
	EffectivePacingRatio float64
	Throttled            bool
}

// NormalizeDialMode validates and normalizes a campaign dial_mode string.
func NormalizeDialMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "preview":
		return "preview", true
	case "progressive", "predictive":
		return strings.ToLower(strings.TrimSpace(raw)), true
	default:
		return "", false
	}
}

// CalculatePacing computes target outbound concurrency and calls to originate now:
//   - preview: always 0 auto-dials (agents manually claim leads).
//   - progressive: desired = min(idle_agents, max_concurrency) at 1.0x.
//   - predictive: desired = clamp(ceil(idle_agents / max(asr, 0.15) * pacing_ratio), idle_agents, max_concurrency);
//     automatically throttles down to 1.0x progressive whenever abandon_rate_pct >= target_abandon_rate.
func CalculatePacing(in PacingInput) PacingResult {
	mode, ok := NormalizeDialMode(in.DialMode)
	if !ok || mode == "preview" || in.IdleAgents <= 0 {
		return PacingResult{
			CallsToOriginate:     0,
			DesiredConcurrency:   0,
			EffectivePacingRatio: 1.0,
			Throttled:            false,
		}
	}

	maxConc := in.MaxConcurrency
	if maxConc <= 0 {
		maxConc = in.IdleAgents
	}
	active := in.ActiveDials
	if active < 0 {
		active = 0
	}

	if mode == "progressive" {
		desired := in.IdleAgents
		if desired > maxConc {
			desired = maxConc
		}
		toDial := desired - active
		if toDial < 0 {
			toDial = 0
		}
		return PacingResult{
			CallsToOriginate:     toDial,
			DesiredConcurrency:   desired,
			EffectivePacingRatio: 1.0,
			Throttled:            false,
		}
	}

	// Predictive mode
	targetAbandon := in.TargetAbandonRate
	if targetAbandon <= 0 {
		targetAbandon = defaultAbandonTarget
	}
	if in.AbandonRatePct > 0 && in.AbandonRatePct >= targetAbandon {
		desired := in.IdleAgents
		if desired > maxConc {
			desired = maxConc
		}
		toDial := desired - active
		if toDial < 0 {
			toDial = 0
		}
		return PacingResult{
			CallsToOriginate:     toDial,
			DesiredConcurrency:   desired,
			EffectivePacingRatio: 1.0,
			Throttled:            true,
		}
	}

	ratio := in.ConfiguredPacingRatio
	if ratio <= 0 {
		ratio = defaultPacingRatio
	}
	if ratio < 1.0 {
		ratio = 1.0
	}
	if ratio > maxPacingRatio {
		ratio = maxPacingRatio
	}

	asr := in.AnswerRatePct / 100.0
	if in.AnswerRatePct <= 0 && in.SampleCount == 0 {
		// Cold start before dial outcomes accumulate: dial gently at configured ratio without 1/0.15 burst.
		asr = 1.0
	} else if asr < minASRFloor {
		asr = minASRFloor
	} else if asr > 1.0 {
		asr = 1.0
	}

	desired := int(math.Ceil(float64(in.IdleAgents) / asr * ratio))
	if desired < in.IdleAgents {
		desired = in.IdleAgents
	}
	if desired > maxConc {
		desired = maxConc
	}
	toDial := desired - active
	if toDial < 0 {
		toDial = 0
	}
	effRatio := store.Round2(float64(desired) / float64(in.IdleAgents))
	return PacingResult{
		CallsToOriginate:     toDial,
		DesiredConcurrency:   desired,
		EffectivePacingRatio: effRatio,
		Throttled:            false,
	}
}

// InCallWindow checks whether now falls within [startHHMM, endHHMM) in now's timezone.
// Both strings empty means unrestricted (24/7). Supports overnight windows (e.g. 22:00..06:00).
// Malformed or half-configured windows fail closed (return false).
func InCallWindow(now time.Time, startHHMM, endHHMM string) bool {
	start := strings.TrimSpace(startHHMM)
	end := strings.TrimSpace(endHHMM)
	if start == "" && end == "" {
		return true
	}
	if start == "" || end == "" {
		return false
	}
	sh, sm, sok := parseHHMM(start)
	eh, em, eok := parseHHMM(end)
	if !sok || !eok {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	from := sh*60 + sm
	to := eh*60 + em
	if from == to {
		return true
	}
	if from < to {
		return cur >= from && cur < to
	}
	return cur >= from || cur < to
}

func parseHHMM(raw string) (int, int, bool) {
	parts := strings.Split(raw, ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}
