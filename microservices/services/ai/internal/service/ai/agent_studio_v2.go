package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

var standardCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

func parseCronSchedule(expr string) (cron.Schedule, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, fmt.Errorf("empty cron expression")
	}
	return standardCronParser.Parse(expr)
}

func computeNextScheduleTime(cronExpr string, intervalMinutes int, from time.Time) (*time.Time, error) {
	if strings.TrimSpace(cronExpr) != "" {
		sched, err := parseCronSchedule(cronExpr)
		if err != nil {
			return nil, fmt.Errorf("invalid cron_expr: %w", err)
		}
		nr := sched.Next(from.UTC()).UTC().Truncate(time.Millisecond)
		return &nr, nil
	}
	if intervalMinutes <= 0 {
		return nil, nil
	}
	nr := from.UTC().Add(time.Duration(intervalMinutes) * time.Minute).Truncate(time.Millisecond)
	return &nr, nil
}

// DispatchEventTriggers fires all enabled event triggers matching eventSource in the current tenant.
func (s *AgentStudioService) DispatchEventTriggers(
	ctx context.Context,
	eventSource string,
	payload string,
	actorID uint64,
) ([]*agentcore.AgentRun, error) {
	if s.agents == nil {
		return nil, fmt.Errorf("agent kernel is not available")
	}
	src := strings.TrimSpace(eventSource)
	if src == "" {
		return nil, fmt.Errorf("event_source is required")
	}
	var triggers []localmodel.AIAgentTrigger
	if err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND trigger_type = ? AND event_source = ? AND enabled = ?",
			tenant.FromContextOrDefault(ctx), localmodel.AgentTriggerEvent, src, true).
		Order("id ASC").Limit(50).Find(&triggers).Error; err != nil {
		return nil, err
	}
	runs := make([]*agentcore.AgentRun, 0, len(triggers))
	for i := range triggers {
		res, err := s.executeTriggerWithKey(ctx, &triggers[i], actorID, payload, "")
		if err != nil {
			continue
		}
		if res != nil && res.Run != nil {
			runs = append(runs, res.Run)
		}
	}
	return runs, nil
}

// EvalRunOptions customizes a single batch regression run.
type EvalRunOptions struct {
	VersionID         *uint64 `json:"version_id,omitempty"`
	DryRunSideEffects *bool   `json:"dry_run_side_effects,omitempty"`
	UseLLMJudge       *bool   `json:"use_llm_judge,omitempty"`
}

func (s *AgentStudioService) applyJudgeGrading(ctx context.Context, tc localmodel.AgentEvalCase, item *localmodel.AgentEvalCaseResult) {
	score, reason, mode := s.judgeAnswer(ctx, tc.Input, tc.ReferenceAnswer, item.Output)
	item.JudgeScore = score
	item.JudgeReason = reason
	item.JudgeMode = mode
	// Blend deterministic assertion score with semantic judge score (50/50).
	item.Score = (item.Score + score) / 2
	if score < 60 {
		item.Passed = false
	}
}

func (s *AgentStudioService) judgeAnswer(ctx context.Context, input, reference, actual string) (int, string, string) {
	if s.router != nil {
		if chatProvider, _, err := s.router.ResolveProvider(ctx, 0, "", localmodel.AIOperationChat); err == nil && chatProvider != nil {
			prompt := fmt.Sprintf(
				"You are an objective AI evaluation judge.\nQuestion: %s\nReference Answer: %s\nActual Answer: %s\n\nScore the actual answer from 0 to 100 on factual accuracy and completeness compared to the reference answer. Return ONLY JSON: {\"score\": <int 0-100>, \"reason\": \"<brief reason>\"}",
				truncateString(input, 1000), truncateString(reference, 1500), truncateString(actual, 2000),
			)
			temp := 0.0
			maxTok := 200
			judgeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			judgeCtx = aiclient.WithChatOptions(judgeCtx, aiclient.ChatOptions{Temperature: &temp, MaxTokens: &maxTok})
			var contentBuf strings.Builder
			err := chatProvider.Chat(judgeCtx, []aiclient.ChatMessage{
				{Role: aiclient.RoleSystem, Content: "Return valid JSON only with fields score (0-100) and reason."},
				{Role: aiclient.RoleUser, Content: prompt},
			}, func(d aiclient.ChatDelta) error {
				if d.Content != "" {
					contentBuf.WriteString(d.Content)
				}
				return nil
			})
			if err == nil {
				if parsedScore, parsedReason, ok := parseJudgeJSON(contentBuf.String()); ok {
					return parsedScore, parsedReason, "llm"
				}
			}
		}
	}
	// Deterministic fallback using Wave 3 Chinese+English search token F1 overlap.
	score := lexicalOverlapScore(reference, actual)
	reason := fmt.Sprintf("lexical overlap with reference answer (%d%%)", score)
	return score, reason, "lexical"
}

func parseJudgeJSON(raw string) (int, string, bool) {
	trimmed := strings.TrimSpace(raw)
	if idx := strings.Index(trimmed, "{"); idx >= 0 {
		if end := strings.LastIndex(trimmed, "}"); end > idx {
			trimmed = trimmed[idx : end+1]
		}
	}
	var payload struct {
		Score  float64 `json:"score"`
		Reason string  `json:"reason"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return 0, "", false
	}
	score := int(payload.Score + 0.5)
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	return score, strings.TrimSpace(payload.Reason), true
}

func lexicalOverlapScore(reference, actual string) int {
	refTokens := SegmentTokens(reference, 256)
	actTokens := SegmentTokens(actual, 256)
	if len(refTokens) == 0 || len(actTokens) == 0 {
		return 0
	}
	refSet := make(map[string]struct{}, len(refTokens))
	for _, t := range refTokens {
		refSet[t] = struct{}{}
	}
	actSet := make(map[string]struct{}, len(actTokens))
	for _, t := range actTokens {
		actSet[t] = struct{}{}
	}
	inter := 0
	for t := range refSet {
		if _, ok := actSet[t]; ok {
			inter++
		}
	}
	if inter == 0 {
		return 0
	}
	prec := float64(inter) / float64(len(actSet))
	rec := float64(inter) / float64(len(refSet))
	f1 := 2 * prec * rec / (prec + rec)
	score := int(f1*100 + 0.5)
	if score > 100 {
		score = 100
	}
	return score
}

func truncateString(s string, maxRunes int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes])
}

// ---------- Eval Regression Comparison ----------

type EvalCaseComparison struct {
	CaseID          string `json:"case_id"`
	CaseName        string `json:"case_name,omitempty"`
	BasePassed      bool   `json:"base_passed"`
	TargetPassed    bool   `json:"target_passed"`
	BaseScore       int    `json:"base_score"`
	TargetScore     int    `json:"target_score"`
	ScoreDelta      int    `json:"score_delta"`
	BaseLatencyMs   int64  `json:"base_latency_ms"`
	TargetLatencyMs int64  `json:"target_latency_ms"`
	Status          string `json:"status"` // "regressed" | "improved" | "unchanged"
}

type EvalRunComparison struct {
	BaseRunID          uint64               `json:"base_run_id"`
	TargetRunID        uint64               `json:"target_run_id"`
	BaseVersionID      uint64               `json:"base_version_id"`
	TargetVersionID    uint64               `json:"target_version_id"`
	BasePassRate       float64              `json:"base_pass_rate"`
	TargetPassRate     float64              `json:"target_pass_rate"`
	PassRateDelta      float64              `json:"pass_rate_delta"`
	AvgJudgeScoreDelta float64              `json:"avg_judge_score_delta"`
	AvgLatencyDeltaMs  int64                `json:"avg_latency_delta_ms"`
	TokenDelta         int64                `json:"token_delta"`
	RegressedCount     int                  `json:"regressed_count"`
	ImprovedCount      int                  `json:"improved_count"`
	UnchangedCount     int                  `json:"unchanged_count"`
	Cases              []EvalCaseComparison `json:"cases"`
}

// CompareEvalRuns performs a case-by-case regression comparison between a baseline
// eval run and a candidate target eval run (for example, v1 vs v2).
func (s *AgentStudioService) CompareEvalRuns(ctx context.Context, baseRunID, targetRunID uint64) (*EvalRunComparison, error) {
	baseRun, err := s.GetEvalRun(ctx, baseRunID)
	if err != nil {
		return nil, err
	}
	targetRun, err := s.GetEvalRun(ctx, targetRunID)
	if err != nil {
		return nil, err
	}
	baseByID := make(map[string]localmodel.AgentEvalCaseResult, len(baseRun.Results))
	for _, r := range baseRun.Results {
		baseByID[r.CaseID] = r
	}
	targetByID := make(map[string]localmodel.AgentEvalCaseResult, len(targetRun.Results))
	order := make([]string, 0, len(targetRun.Results))
	seen := map[string]bool{}
	for _, r := range baseRun.Results {
		if !seen[r.CaseID] {
			seen[r.CaseID] = true
			order = append(order, r.CaseID)
		}
	}
	for _, r := range targetRun.Results {
		targetByID[r.CaseID] = r
		if !seen[r.CaseID] {
			seen[r.CaseID] = true
			order = append(order, r.CaseID)
		}
	}

	comp := &EvalRunComparison{
		BaseRunID:          baseRun.ID,
		TargetRunID:        targetRun.ID,
		BaseVersionID:      baseRun.VersionID,
		TargetVersionID:    targetRun.VersionID,
		BasePassRate:       baseRun.PassRate,
		TargetPassRate:     targetRun.PassRate,
		PassRateDelta:      targetRun.PassRate - baseRun.PassRate,
		AvgJudgeScoreDelta: targetRun.AvgJudgeScore - baseRun.AvgJudgeScore,
		AvgLatencyDeltaMs:  targetRun.AvgLatencyMs - baseRun.AvgLatencyMs,
		TokenDelta:         targetRun.TotalTokens - baseRun.TotalTokens,
		Cases:              make([]EvalCaseComparison, 0, len(order)),
	}
	for _, cid := range order {
		b := baseByID[cid]
		t := targetByID[cid]
		name := t.CaseName
		if name == "" {
			name = b.CaseName
		}
		delta := t.Score - b.Score
		status := "unchanged"
		if (b.Passed && !t.Passed) || delta <= -10 {
			status = "regressed"
			comp.RegressedCount++
		} else if (!b.Passed && t.Passed) || delta >= 10 {
			status = "improved"
			comp.ImprovedCount++
		} else {
			comp.UnchangedCount++
		}
		comp.Cases = append(comp.Cases, EvalCaseComparison{
			CaseID:          cid,
			CaseName:        name,
			BasePassed:      b.Passed,
			TargetPassed:    t.Passed,
			BaseScore:       b.Score,
			TargetScore:     t.Score,
			ScoreDelta:      delta,
			BaseLatencyMs:   b.LatencyMs,
			TargetLatencyMs: t.LatencyMs,
			Status:          status,
		})
	}
	return comp, nil
}
