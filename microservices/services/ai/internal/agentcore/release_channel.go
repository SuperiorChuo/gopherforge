package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

// AgentReleaseChannel controls version routing channels (stable / canary / draft)
// for an AgentDefinition without altering the immutable AgentVersion ledger.
type AgentReleaseChannel struct {
	ID                uint64    `gorm:"primaryKey" json:"id"`
	TenantID          uint      `gorm:"column:tenant_id;not null;index" json:"tenant_id"`
	AgentDefinitionID uint64    `gorm:"column:agent_definition_id;not null;uniqueIndex:idx_agent_release_channels_def" json:"agent_definition_id"`
	StableVersionID   *uint64   `gorm:"column:stable_version_id" json:"stable_version_id,omitempty"`
	CanaryVersionID   *uint64   `gorm:"column:canary_version_id" json:"canary_version_id,omitempty"`
	CanaryWeight      int       `gorm:"column:canary_weight;not null;default:0" json:"canary_weight"`
	DraftVersionID    *uint64   `gorm:"column:draft_version_id" json:"draft_version_id,omitempty"`
	UpdatedBy         uint64    `gorm:"column:updated_by;not null" json:"updated_by"`
	UpdatedAt         time.Time `gorm:"column:updated_at" json:"updated_at"`
}

func (AgentReleaseChannel) TableName() string { return "agent_release_channels" }

// SetReleaseChannelInput updates the release channel pointers and canary rollout weight.
type SetReleaseChannelInput struct {
	StableVersionID *uint64 `json:"stable_version_id,omitempty"`
	CanaryVersionID *uint64 `json:"canary_version_id,omitempty"`
	CanaryWeight    int     `json:"canary_weight"`
	DraftVersionID  *uint64 `json:"draft_version_id,omitempty"`
}

func (r *Repository) GetReleaseChannel(ctx context.Context, definitionID uint64) (*AgentReleaseChannel, error) {
	tenantID, err := tenantIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	var ch AgentReleaseChannel
	err = r.db.WithContext(ctx).
		Where("tenant_id = ? AND agent_definition_id = ?", tenantID, definitionID).
		First(&ch).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		// Gracefully tolerate databases that haven't auto-migrated the table yet.
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "no such table") || strings.Contains(lower, "does not exist") {
			return nil, nil
		}
		return nil, err
	}
	return &ch, nil
}

func (r *Repository) UpsertReleaseChannel(ctx context.Context, ch *AgentReleaseChannel) (*AgentReleaseChannel, error) {
	tenantID, err := tenantIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	now := r.now().UTC()
	var saved AgentReleaseChannel
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing AgentReleaseChannel
		findErr := tx.Where("tenant_id = ? AND agent_definition_id = ?", tenantID, ch.AgentDefinitionID).
			First(&existing).Error
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			saved = AgentReleaseChannel{
				TenantID:          tenantID,
				AgentDefinitionID: ch.AgentDefinitionID,
				StableVersionID:   ch.StableVersionID,
				CanaryVersionID:   ch.CanaryVersionID,
				CanaryWeight:      ch.CanaryWeight,
				DraftVersionID:    ch.DraftVersionID,
				UpdatedBy:         ch.UpdatedBy,
				UpdatedAt:         now,
			}
			return tx.Create(&saved).Error
		}
		updates := map[string]any{
			"stable_version_id": ch.StableVersionID,
			"canary_version_id": ch.CanaryVersionID,
			"canary_weight":     ch.CanaryWeight,
			"draft_version_id":  ch.DraftVersionID,
			"updated_by":        ch.UpdatedBy,
			"updated_at":        now,
		}
		if err := tx.Model(&AgentReleaseChannel{}).
			Where("tenant_id = ? AND id = ?", tenantID, existing.ID).
			Updates(updates).Error; err != nil {
			return err
		}
		saved = existing
		saved.StableVersionID = ch.StableVersionID
		saved.CanaryVersionID = ch.CanaryVersionID
		saved.CanaryWeight = ch.CanaryWeight
		saved.DraftVersionID = ch.DraftVersionID
		saved.UpdatedBy = ch.UpdatedBy
		saved.UpdatedAt = now
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

// GetReleaseChannel returns the effective release channels for an Agent definition.
func (s *Service) GetReleaseChannel(ctx context.Context, definitionID uint64) (*AgentReleaseChannel, error) {
	if !validDatabaseID(definitionID) {
		return nil, ErrValidation
	}
	def, err := s.repository.GetDefinition(ctx, definitionID)
	if err != nil {
		return nil, err
	}
	ch, err := s.repository.GetReleaseChannel(ctx, definitionID)
	if err != nil {
		return nil, err
	}
	if ch != nil {
		return ch, nil
	}
	return &AgentReleaseChannel{
		TenantID:          def.TenantID,
		AgentDefinitionID: def.ID,
		StableVersionID:   def.LatestVersionID,
		CanaryWeight:      0,
		UpdatedBy:         def.CreatedBy,
		UpdatedAt:         def.UpdatedAt,
	}, nil
}

// SetReleaseChannel validates version ownership and persists stable/canary/draft channel pointers.
func (s *Service) SetReleaseChannel(ctx context.Context, definitionID, actorID uint64, input SetReleaseChannelInput) (*AgentReleaseChannel, error) {
	if !validDatabaseID(definitionID) || !validDatabaseID(actorID) {
		return nil, ErrValidation
	}
	if input.CanaryWeight < 0 || input.CanaryWeight > 100 {
		return nil, fmt.Errorf("%w: canary_weight must be between 0 and 100", ErrValidation)
	}
	if input.CanaryWeight > 0 && (input.CanaryVersionID == nil || *input.CanaryVersionID == 0) {
		return nil, fmt.Errorf("%w: canary_version_id is required when canary_weight > 0", ErrValidation)
	}
	if _, err := s.repository.GetDefinition(ctx, definitionID); err != nil {
		return nil, err
	}
	validateVersion := func(vid *uint64) error {
		if vid == nil || *vid == 0 {
			return nil
		}
		if !validDatabaseID(*vid) {
			return ErrValidation
		}
		ver, err := s.repository.GetVersion(ctx, *vid)
		if err != nil {
			return err
		}
		if ver.AgentDefinitionID != definitionID {
			return fmt.Errorf("%w: version does not belong to agent definition", ErrValidation)
		}
		return nil
	}
	if err := validateVersion(input.StableVersionID); err != nil {
		return nil, err
	}
	if err := validateVersion(input.CanaryVersionID); err != nil {
		return nil, err
	}
	if err := validateVersion(input.DraftVersionID); err != nil {
		return nil, err
	}
	return s.repository.UpsertReleaseChannel(ctx, &AgentReleaseChannel{
		AgentDefinitionID: definitionID,
		StableVersionID:   normalizeOptionalID(input.StableVersionID),
		CanaryVersionID:   normalizeOptionalID(input.CanaryVersionID),
		CanaryWeight:      input.CanaryWeight,
		DraftVersionID:    normalizeOptionalID(input.DraftVersionID),
		UpdatedBy:         actorID,
	})
}

func normalizeOptionalID(id *uint64) *uint64 {
	if id == nil || *id == 0 {
		return nil
	}
	v := *id
	return &v
}

// resolveVersionForRun picks the target immutable AgentVersion for a new run:
// 1. Explicit pinned VersionID (e.g. eval suite or pinned trigger)
// 2. Explicit Channel ("stable" | "canary" | "draft" | "latest")
// 3. Configured AgentReleaseChannel (weighted canary rollout -> stable -> LatestVersionID)
func (s *Service) resolveVersionForRun(ctx context.Context, def *AgentDefinition, input CreateRunInput) (*AgentVersion, error) {
	if input.VersionID != nil && *input.VersionID > 0 {
		if !validDatabaseID(*input.VersionID) {
			return nil, ErrValidation
		}
		ver, err := s.repository.GetVersion(ctx, *input.VersionID)
		if err != nil {
			return nil, err
		}
		if ver.AgentDefinitionID != def.ID {
			return nil, fmt.Errorf("%w: pinned version does not belong to agent", ErrValidation)
		}
		return ver, nil
	}

	channel := strings.ToLower(strings.TrimSpace(input.Channel))
	if channel != "" && channel != "latest" && channel != "stable" && channel != "canary" && channel != "draft" {
		return nil, fmt.Errorf("%w: unsupported release channel %q", ErrValidation, input.Channel)
	}

	var ch *AgentReleaseChannel
	if channel != "latest" {
		if loaded, err := s.repository.GetReleaseChannel(ctx, def.ID); err == nil {
			ch = loaded
		}
	}

	var targetID uint64
	switch channel {
	case "latest":
		if def.LatestVersionID != nil {
			targetID = *def.LatestVersionID
		}
	case "canary":
		if ch != nil && ch.CanaryVersionID != nil && *ch.CanaryVersionID > 0 {
			targetID = *ch.CanaryVersionID
		}
	case "draft":
		if ch != nil && ch.DraftVersionID != nil && *ch.DraftVersionID > 0 {
			targetID = *ch.DraftVersionID
		}
	case "stable":
		if ch != nil && ch.StableVersionID != nil && *ch.StableVersionID > 0 {
			targetID = *ch.StableVersionID
		} else if def.LatestVersionID != nil {
			targetID = *def.LatestVersionID
		}
	default:
		if ch != nil {
			if ch.CanaryVersionID != nil && *ch.CanaryVersionID > 0 && ch.CanaryWeight > 0 {
				if canaryBucket(input.IdempotencyKey) < ch.CanaryWeight {
					targetID = *ch.CanaryVersionID
				}
			}
			if targetID == 0 && ch.StableVersionID != nil && *ch.StableVersionID > 0 {
				targetID = *ch.StableVersionID
			}
		}
		if targetID == 0 && def.LatestVersionID != nil {
			targetID = *def.LatestVersionID
		}
	}

	if targetID == 0 {
		return nil, ErrNoPublishedVersion
	}
	ver, err := s.repository.GetVersion(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if ver.AgentDefinitionID != def.ID {
		return nil, ErrNoPublishedVersion
	}
	return ver, nil
}

func canaryBucket(seed string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(seed))
	return int(h.Sum32() % 100)
}

// ---------- Version Diff ----------

type VersionSummary struct {
	ID        uint64    `json:"id"`
	Version   int       `json:"version"`
	ModelID   uint64    `json:"model_id"`
	CreatedAt time.Time `json:"created_at"`
}

type DiffLine struct {
	Kind   string `json:"kind"` // "context" | "add" | "remove"
	LineNo int    `json:"line_no"`
	Text   string `json:"text"`
}

type FieldChange struct {
	Field string `json:"field"`
	From  any    `json:"from"`
	To    any    `json:"to"`
}

type AgentVersionDiff struct {
	FromVersion      VersionSummary `json:"from_version"`
	ToVersion        VersionSummary `json:"to_version"`
	ModelChanged     bool           `json:"model_changed"`
	ToolsAdded       []string       `json:"tools_added"`
	ToolsRemoved     []string       `json:"tools_removed"`
	InstructionsDiff []DiffLine     `json:"instructions_diff"`
	ConfigChanges    []FieldChange  `json:"config_changes"`
}

// CompareVersions computes a structured diff between two published versions of an Agent.
func (s *Service) CompareVersions(ctx context.Context, definitionID, fromVersionID, toVersionID uint64) (*AgentVersionDiff, error) {
	if !validDatabaseID(definitionID) || !validDatabaseID(fromVersionID) || !validDatabaseID(toVersionID) {
		return nil, ErrValidation
	}
	if _, err := s.repository.GetDefinition(ctx, definitionID); err != nil {
		return nil, err
	}
	fromVer, err := s.repository.GetVersion(ctx, fromVersionID)
	if err != nil {
		return nil, err
	}
	toVer, err := s.repository.GetVersion(ctx, toVersionID)
	if err != nil {
		return nil, err
	}
	if fromVer.AgentDefinitionID != definitionID || toVer.AgentDefinitionID != definitionID {
		return nil, fmt.Errorf("%w: versions do not belong to agent definition", ErrValidation)
	}
	fromSpec, err := fromVer.DecodeSpec()
	if err != nil {
		return nil, err
	}
	toSpec, err := toVer.DecodeSpec()
	if err != nil {
		return nil, err
	}

	diff := &AgentVersionDiff{
		FromVersion: VersionSummary{
			ID: fromVer.ID, Version: fromVer.Version, ModelID: fromVer.ModelID, CreatedAt: fromVer.CreatedAt,
		},
		ToVersion: VersionSummary{
			ID: toVer.ID, Version: toVer.Version, ModelID: toVer.ModelID, CreatedAt: toVer.CreatedAt,
		},
		ModelChanged:     fromVer.ModelID != toVer.ModelID,
		ToolsAdded:       []string{},
		ToolsRemoved:     []string{},
		InstructionsDiff: computeLineDiff(fromVer.Instructions, toVer.Instructions),
		ConfigChanges:    []FieldChange{},
	}

	fromTools := map[string]bool{}
	for _, t := range fromSpec.Tools {
		fromTools[t] = true
	}
	toTools := map[string]bool{}
	for _, t := range toSpec.Tools {
		toTools[t] = true
		if !fromTools[t] {
			diff.ToolsAdded = append(diff.ToolsAdded, t)
		}
	}
	for _, t := range fromSpec.Tools {
		if !toTools[t] {
			diff.ToolsRemoved = append(diff.ToolsRemoved, t)
		}
	}
	sort.Strings(diff.ToolsAdded)
	sort.Strings(diff.ToolsRemoved)

	addChange := func(field string, a, b any) {
		if fmt.Sprint(a) != fmt.Sprint(b) {
			diff.ConfigChanges = append(diff.ConfigChanges, FieldChange{Field: field, From: a, To: b})
		}
	}
	addChange("model_id", fromSpec.ModelID, toSpec.ModelID)
	addChange("max_steps", fromSpec.MaxSteps, toSpec.MaxSteps)
	addChange("timeout_seconds", fromSpec.TimeoutSeconds, toSpec.TimeoutSeconds)
	addChange("max_model_turns", fromSpec.MaxModelTurns, toSpec.MaxModelTurns)
	addChange("max_tool_calls", fromSpec.MaxToolCalls, toSpec.MaxToolCalls)
	addChange("max_tokens_budget", fromSpec.MaxTokensBudget, toSpec.MaxTokensBudget)
	addChange("max_cost_budget", fromSpec.MaxCostBudget, toSpec.MaxCostBudget)
	addChange("context_window_tokens", fromSpec.ContextWindowTokens, toSpec.ContextWindowTokens)
	addChange("memory_enabled", fromSpec.MemoryEnabled, toSpec.MemoryEnabled)
	addChange("reasoning_effort", fromSpec.ReasoningEffort, toSpec.ReasoningEffort)
	addChange("enable_prompt_cache", fromSpec.EnablePromptCache, toSpec.EnablePromptCache)
	addChange("allowed_sub_agents", fromSpec.AllowedSubAgents, toSpec.AllowedSubAgents)
	if strings.TrimSpace(string(fromSpec.OutputSchema)) != strings.TrimSpace(string(toSpec.OutputSchema)) {
		diff.ConfigChanges = append(diff.ConfigChanges, FieldChange{
			Field: "output_schema",
			From:  strings.TrimSpace(string(fromSpec.OutputSchema)),
			To:    strings.TrimSpace(string(toSpec.OutputSchema)),
		})
	}
	return diff, nil
}

func computeLineDiff(fromText, toText string) []DiffLine {
	a := strings.Split(strings.ReplaceAll(fromText, "\r\n", "\n"), "\n")
	b := strings.Split(strings.ReplaceAll(toText, "\r\n", "\n"), "\n")
	if len(a) > 400 || len(b) > 400 {
		// Fallback for very large prompts to keep O(N*M) bounded.
		out := make([]DiffLine, 0, len(a)+len(b))
		for i, line := range a {
			out = append(out, DiffLine{Kind: "remove", LineNo: i + 1, Text: line})
		}
		for i, line := range b {
			out = append(out, DiffLine{Kind: "add", LineNo: i + 1, Text: line})
		}
		return out
	}
	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	out := make([]DiffLine, 0, n+m)
	i, j := 0, 0
	for i < n && j < m {
		if a[i] == b[j] {
			out = append(out, DiffLine{Kind: "context", LineNo: j + 1, Text: a[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			out = append(out, DiffLine{Kind: "remove", LineNo: i + 1, Text: a[i]})
			i++
		} else {
			out = append(out, DiffLine{Kind: "add", LineNo: j + 1, Text: b[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, DiffLine{Kind: "remove", LineNo: i + 1, Text: a[i]})
	}
	for ; j < m; j++ {
		out = append(out, DiffLine{Kind: "add", LineNo: j + 1, Text: b[j]})
	}
	return out
}

// ---------- Prompt Playground ----------

// PlaygroundInput runs an ephemeral draft configuration without mutating any
// AgentDefinition, AgentVersion, or durable Run table.
type PlaygroundInput struct {
	Instructions      string    `json:"instructions"`
	ModelID           uint64    `json:"model_id"`
	Tools             []string  `json:"tools"`
	Input             string    `json:"input"`
	History           []Message `json:"history,omitempty"`
	MaxSteps          int       `json:"max_steps,omitempty"`
	DryRunTools       *bool     `json:"dry_run_tools,omitempty"`
	ReasoningEffort   string    `json:"reasoning_effort,omitempty"`
	EnablePromptCache bool      `json:"enable_prompt_cache,omitempty"`
	OutputSchema      JSONValue `json:"output_schema,omitempty"`
}

type PlaygroundStep struct {
	Kind         string    `json:"kind"` // "model" | "tool"
	Name         string    `json:"name"`
	Content      string    `json:"content,omitempty"`
	Reasoning    string    `json:"reasoning,omitempty"`
	Arguments    JSONValue `json:"arguments,omitempty"`
	Result       JSONValue `json:"result,omitempty"`
	DryRun       bool      `json:"dry_run,omitempty"`
	InputTokens  int       `json:"input_tokens,omitempty"`
	OutputTokens int       `json:"output_tokens,omitempty"`
	DurationMs   int64     `json:"duration_ms"`
}

type PlaygroundResult struct {
	Output            string           `json:"output"`
	Reasoning         string           `json:"reasoning,omitempty"`
	Steps             []PlaygroundStep `json:"steps"`
	TotalInputTokens  int              `json:"total_input_tokens"`
	TotalOutputTokens int              `json:"total_output_tokens"`
	TotalCost         float64          `json:"total_cost"`
	DurationMs        int64            `json:"duration_ms"`
}

// RunPlayground executes a bounded, non-persistent ReAct loop so prompt authors
// can iterate before publishing a new AgentVersion. Mutating / approval-required
// tools are never executed with live side effects inside Playground.
func (s *Service) RunPlayground(ctx context.Context, actorID uint64, input PlaygroundInput) (*PlaygroundResult, error) {
	if !validDatabaseID(actorID) || !validDatabaseID(input.ModelID) {
		return nil, ErrValidation
	}
	input.Instructions = strings.TrimSpace(input.Instructions)
	input.Input = strings.TrimSpace(input.Input)
	if input.Instructions == "" || utf8.RuneCountInString(input.Instructions) > 20_000 ||
		input.Input == "" || utf8.RuneCountInString(input.Input) > 20_000 {
		return nil, ErrValidation
	}
	maxSteps := input.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 4
	}
	if maxSteps > 8 {
		maxSteps = 8
	}
	dryRun := true
	if input.DryRunTools != nil {
		dryRun = *input.DryRunTools
	}

	toolDefs, err := s.tools.ResolveContext(ctx, input.Tools)
	if err != nil {
		return nil, err
	}
	if err := s.models.Validate(ctx, input.ModelID, len(toolDefs) > 0); err != nil {
		return nil, err
	}
	allowedTools := make(map[string]bool, len(toolDefs))
	for _, td := range toolDefs {
		allowedTools[td.Name] = true
	}

	messages := make([]Message, 0, 2+len(input.History))
	messages = append(messages, Message{Role: "system", Content: input.Instructions})
	for _, h := range input.History {
		if h.Role == "user" || h.Role == "assistant" {
			messages = append(messages, Message{Role: h.Role, Content: h.Content})
		}
	}
	messages = append(messages, Message{Role: "user", Content: input.Input})

	started := time.Now()
	out := &PlaygroundResult{Steps: []PlaygroundStep{}}
	var reasoningParts []string

	for stepIdx := 0; stepIdx < maxSteps; stepIdx++ {
		t0 := time.Now()
		resp, err := s.models.Complete(ctx, ModelRequest{
			ModelID:           input.ModelID,
			ActorID:           actorID,
			RunID:             0,
			Messages:          messages,
			Tools:             toolDefs,
			OutputSchema:      input.OutputSchema,
			ReasoningEffort:   strings.ToLower(strings.TrimSpace(input.ReasoningEffort)),
			EnablePromptCache: input.EnablePromptCache,
		})
		if err != nil {
			return nil, err
		}
		out.TotalInputTokens += resp.Usage.InputTokens
		out.TotalOutputTokens += resp.Usage.OutputTokens
		out.TotalCost += resp.Usage.Cost
		if strings.TrimSpace(resp.Reasoning) != "" {
			reasoningParts = append(reasoningParts, strings.TrimSpace(resp.Reasoning))
		}
		out.Steps = append(out.Steps, PlaygroundStep{
			Kind:         StepKindModel,
			Name:         fmt.Sprintf("turn-%d", stepIdx+1),
			Content:      resp.Content,
			Reasoning:    resp.Reasoning,
			InputTokens:  resp.Usage.InputTokens,
			OutputTokens: resp.Usage.OutputTokens,
			DurationMs:   time.Since(t0).Milliseconds(),
		})
		messages = append(messages, Message{
			Role:      "assistant",
			Content:   resp.Content,
			Reasoning: resp.Reasoning,
			ToolCalls: resp.ToolCalls,
		})
		if len(resp.ToolCalls) == 0 {
			out.Output = resp.Content
			break
		}
		for _, tc := range resp.ToolCalls {
			toolStart := time.Now()
			var res JSONValue
			mocked := false
			if !allowedTools[tc.Name] {
				res, _ = NewJSONValue(map[string]any{"ok": false, "error": "tool not granted in playground"})
			} else if s.tools.RequiresApprovalContext(ctx, tc.Name) {
				mocked = true
				msg := "Side-effect tool mocked in Playground dry-run mode."
				if !dryRun {
					msg = "Side-effect tool requires HITL approval in production; skipped in Playground."
				}
				res, _ = NewJSONValue(map[string]any{
					"ok":        dryRun,
					"dry_run":   true,
					"mocked":    true,
					"tool":      tc.Name,
					"arguments": json.RawMessage(tc.Arguments),
					"message":   msg,
				})
			} else {
				execCtx := WithToolExecutionMeta(ctx, ToolExecutionMeta{
					ActorID:        actorID,
					IdempotencyKey: fmt.Sprintf("playground-%d-%s", time.Now().UnixNano(), tc.ID),
				})
				execRes, execErr := s.tools.Execute(execCtx, tc.Name, tc.Arguments)
				if execErr != nil {
					res, _ = NewJSONValue(map[string]any{"ok": false, "error": execErr.Error()})
				} else {
					res = execRes
				}
			}
			out.Steps = append(out.Steps, PlaygroundStep{
				Kind:       StepKindTool,
				Name:       tc.Name,
				Arguments:  tc.Arguments,
				Result:     res,
				DryRun:     mocked,
				DurationMs: time.Since(toolStart).Milliseconds(),
			})
			messages = append(messages, Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    string(res),
			})
		}
		if stepIdx == maxSteps-1 {
			out.Output = resp.Content
		}
	}
	out.Reasoning = strings.Join(reasoningParts, "\n\n")
	out.DurationMs = time.Since(started).Milliseconds()
	return out, nil
}
