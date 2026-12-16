package ai

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"gorm.io/gorm"
)

const (
	defaultEvalFallbackInterval  = 5 * time.Second
	defaultMaxConcurrentEvalRuns = 4
)

var (
	ErrTriggerNotFound      = errors.New("agent trigger not found")
	ErrEvalSuiteNotFound    = errors.New("agent eval suite not found")
	ErrEvalRunNotFound      = errors.New("agent eval run not found")
	ErrEvalConcurrencyLimit = errors.New("too many concurrent eval runs")
)

// AgentStudioService manages Agent Triggers (schedule + webhook) and
// Agent Evaluation Suites / Batch Regression Runs.
type AgentStudioService struct {
	db     *gorm.DB
	agents *agentcore.Service
	// PollInterval controls eval polling cadence when RunStreamHub is unavailable (overridable in tests).
	PollInterval time.Duration
	// FallbackInterval controls the slow safety ticker when subscribed to RunStreamHub (default 5s).
	FallbackInterval time.Duration
	// CaseTimeout bounds waiting time for each eval case run.
	CaseTimeout time.Duration
	// MaxConcurrentEvalRuns caps concurrent async StartEvalRun executions (default 4).
	MaxConcurrentEvalRuns int

	evalSemOnce sync.Once
	evalSem     chan struct{}
}

func NewAgentStudioService(db *gorm.DB, agents *agentcore.Service) *AgentStudioService {
	return &AgentStudioService{
		db:                    db,
		agents:                agents,
		PollInterval:          defaultEvalFallbackInterval,
		FallbackInterval:      defaultEvalFallbackInterval,
		CaseTimeout:           90 * time.Second,
		MaxConcurrentEvalRuns: defaultMaxConcurrentEvalRuns,
	}
}

func (s *AgentStudioService) evalSemaphore() chan struct{} {
	s.evalSemOnce.Do(func() {
		capVal := s.MaxConcurrentEvalRuns
		if capVal <= 0 {
			capVal = defaultMaxConcurrentEvalRuns
		}
		s.evalSem = make(chan struct{}, capVal)
	})
	return s.evalSem
}

func randomHexToken(bytesLen int) string {
	b := make([]byte, bytesLen)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------- Triggers ----------

type TriggerInput struct {
	AgentID         uint64
	Name            string
	Description     string
	TriggerType     string // schedule | webhook
	IntervalMinutes int
	InputTemplate   string
	Enabled         *bool
	CreatedBy       uint64
}

func (s *AgentStudioService) ListTriggers(ctx context.Context, agentID uint64) ([]localmodel.AIAgentTrigger, error) {
	q := s.db.WithContext(ctx).Model(&localmodel.AIAgentTrigger{}).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx))
	if agentID > 0 {
		q = q.Where("agent_id = ?", agentID)
	}
	var list []localmodel.AIAgentTrigger
	err := q.Order("id DESC").Limit(200).Find(&list).Error
	return list, err
}

func (s *AgentStudioService) CreateTrigger(ctx context.Context, in TriggerInput) (*localmodel.AIAgentTrigger, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || in.AgentID == 0 {
		return nil, fmt.Errorf("agent_id and name are required")
	}
	if s.agents != nil {
		if _, err := s.agents.GetDefinition(ctx, in.AgentID); err != nil {
			return nil, err
		}
	}
	tType := strings.ToLower(strings.TrimSpace(in.TriggerType))
	if tType != localmodel.AgentTriggerWebhook {
		tType = localmodel.AgentTriggerSchedule
	}
	interval := in.IntervalMinutes
	if tType == localmodel.AgentTriggerSchedule && interval < 5 {
		interval = 60
	}
	if tType == localmodel.AgentTriggerWebhook {
		interval = 0
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	var nextRun *time.Time
	token := ""
	if tType == localmodel.AgentTriggerSchedule && enabled {
		nr := now.Add(time.Duration(interval) * time.Minute)
		nextRun = &nr
	}
	if tType == localmodel.AgentTriggerWebhook {
		token = "whk_" + randomHexToken(24)
	}
	row := &localmodel.AIAgentTrigger{
		TenantID:        tenant.FromContextOrDefault(ctx),
		AgentID:         in.AgentID,
		Name:            name,
		Description:     strings.TrimSpace(in.Description),
		TriggerType:     tType,
		IntervalMinutes: interval,
		WebhookToken:    token,
		InputTemplate:   strings.TrimSpace(in.InputTemplate),
		Enabled:         enabled,
		NextRunAt:       nextRun,
		CreatedBy:       in.CreatedBy,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	if !enabled {
		_ = s.db.WithContext(ctx).Model(row).Update("enabled", false).Error
	}
	return row, nil
}

func (s *AgentStudioService) UpdateTrigger(ctx context.Context, id uint64, in TriggerInput) (*localmodel.AIAgentTrigger, error) {
	var row localmodel.AIAgentTrigger
	if err := s.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTriggerNotFound
		}
		return nil, err
	}
	if name := strings.TrimSpace(in.Name); name != "" {
		row.Name = name
	}
	row.Description = strings.TrimSpace(in.Description)
	if in.InputTemplate != "" {
		row.InputTemplate = strings.TrimSpace(in.InputTemplate)
	}
	if row.TriggerType == localmodel.AgentTriggerSchedule && in.IntervalMinutes >= 5 {
		row.IntervalMinutes = in.IntervalMinutes
	}
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	if row.TriggerType == localmodel.AgentTriggerSchedule {
		if row.Enabled {
			nr := now.Add(time.Duration(row.IntervalMinutes) * time.Minute)
			row.NextRunAt = &nr
		} else {
			row.NextRunAt = nil
		}
	}
	row.UpdatedAt = now
	if err := s.db.WithContext(ctx).Save(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *AgentStudioService) DeleteTrigger(ctx context.Context, id uint64) error {
	res := s.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		Delete(&localmodel.AIAgentTrigger{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrTriggerNotFound
	}
	return nil
}

func renderTriggerInput(template, payload string) string {
	tpl := strings.TrimSpace(template)
	pay := strings.TrimSpace(payload)
	if tpl == "" {
		if pay != "" {
			return pay
		}
		return "Scheduled trigger execution"
	}
	if strings.Contains(tpl, "{{payload}}") {
		return strings.ReplaceAll(tpl, "{{payload}}", pay)
	}
	if pay != "" {
		return tpl + "\n\nPayload:\n" + pay
	}
	return tpl
}

// FireTriggerByID manually or programmatically fires an existing trigger.
func (s *AgentStudioService) FireTriggerByID(ctx context.Context, id, actorID uint64, payload string) (*agentcore.AgentRun, error) {
	if s.agents == nil {
		return nil, fmt.Errorf("agent kernel is not available")
	}
	var row localmodel.AIAgentTrigger
	if err := s.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTriggerNotFound
		}
		return nil, err
	}
	return s.executeTrigger(ctx, &row, actorID, payload)
}

// FireTriggerByWebhookToken validates a webhook token and triggers the target agent run.
func (s *AgentStudioService) FireTriggerByWebhookToken(ctx context.Context, token, payload string) (*agentcore.AgentRun, error) {
	if s.agents == nil {
		return nil, fmt.Errorf("agent kernel is not available")
	}
	tok := strings.TrimSpace(token)
	if tok == "" {
		return nil, ErrTriggerNotFound
	}
	var row localmodel.AIAgentTrigger
	if err := s.db.WithContext(ctx).
		Where("webhook_token = ? AND trigger_type = ?", tok, localmodel.AgentTriggerWebhook).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrTriggerNotFound
		}
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(row.WebhookToken), []byte(tok)) != 1 {
		return nil, ErrTriggerNotFound
	}
	if !row.Enabled {
		return nil, fmt.Errorf("trigger is disabled")
	}
	actor := row.CreatedBy
	if actor == 0 {
		actor = 1
	}
	tCtx := tenant.WithContext(ctx, row.TenantID)
	return s.executeTrigger(tCtx, &row, actor, payload)
}

func (s *AgentStudioService) executeTrigger(ctx context.Context, row *localmodel.AIAgentTrigger, actorID uint64, payload string) (*agentcore.AgentRun, error) {
	if actorID == 0 {
		actorID = row.CreatedBy
	}
	if actorID == 0 {
		actorID = 1
	}
	input := renderTriggerInput(row.InputTemplate, payload)
	key := fmt.Sprintf("trig-%d-%d", row.ID, time.Now().UnixNano())
	res, err := s.agents.CreateRun(ctx, row.AgentID, actorID, agentcore.CreateRunInput{
		Input:          input,
		IdempotencyKey: key,
	})
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	updates := map[string]any{
		"last_triggered_at": &now,
		"last_run_id":       res.Run.ID,
		"trigger_count":     gorm.Expr("trigger_count + 1"),
		"updated_at":        now,
	}
	if row.TriggerType == localmodel.AgentTriggerSchedule && row.Enabled && row.IntervalMinutes > 0 {
		nr := now.Add(time.Duration(row.IntervalMinutes) * time.Minute)
		updates["next_run_at"] = &nr
	}
	_ = s.db.WithContext(ctx).Model(&localmodel.AIAgentTrigger{}).Where("id = ?", row.ID).Updates(updates).Error
	return res.Run, nil
}

// ---------- Eval Suites & Batch Regression ----------

type EvalSuiteInput struct {
	AgentID     uint64
	Name        string
	Description string
	Cases       []localmodel.AgentEvalCase
	CreatedBy   uint64
}

func normalizeEvalCases(in []localmodel.AgentEvalCase) []localmodel.AgentEvalCase {
	out := make([]localmodel.AgentEvalCase, 0, len(in))
	for i, c := range in {
		inp := strings.TrimSpace(c.Input)
		if inp == "" {
			continue
		}
		id := strings.TrimSpace(c.ID)
		if id == "" {
			id = fmt.Sprintf("case-%d", i+1)
		}
		out = append(out, localmodel.AgentEvalCase{
			ID:                id,
			Name:              strings.TrimSpace(c.Name),
			Input:             inp,
			ExpectedKeywords:  cleanTags(c.ExpectedKeywords),
			ForbiddenKeywords: cleanTags(c.ForbiddenKeywords),
			ExpectedTools:     cleanTags(c.ExpectedTools),
			ReferenceAnswer:   strings.TrimSpace(c.ReferenceAnswer),
		})
		if len(out) >= 50 {
			break
		}
	}
	return out
}

func (s *AgentStudioService) ListEvalSuites(ctx context.Context, agentID uint64) ([]localmodel.AIAgentEvalSuite, error) {
	q := s.db.WithContext(ctx).Model(&localmodel.AIAgentEvalSuite{}).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx))
	if agentID > 0 {
		q = q.Where("agent_id = ?", agentID)
	}
	var list []localmodel.AIAgentEvalSuite
	if err := q.Order("id DESC").Limit(200).Find(&list).Error; err != nil {
		return nil, err
	}
	for i := range list {
		list[i].HydrateCases()
	}
	return list, nil
}

func (s *AgentStudioService) CreateEvalSuite(ctx context.Context, in EvalSuiteInput) (*localmodel.AIAgentEvalSuite, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || in.AgentID == 0 {
		return nil, fmt.Errorf("agent_id and name are required")
	}
	cases := normalizeEvalCases(in.Cases)
	if len(cases) == 0 {
		return nil, fmt.Errorf("at least one eval case with non-empty input is required")
	}
	casesBytes, _ := json.Marshal(cases)
	now := time.Now().UTC()
	row := &localmodel.AIAgentEvalSuite{
		TenantID:    tenant.FromContextOrDefault(ctx),
		AgentID:     in.AgentID,
		Name:        name,
		Description: strings.TrimSpace(in.Description),
		CasesJSON:   string(casesBytes),
		Cases:       cases,
		CreatedBy:   in.CreatedBy,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

func (s *AgentStudioService) UpdateEvalSuite(ctx context.Context, id uint64, in EvalSuiteInput) (*localmodel.AIAgentEvalSuite, error) {
	var row localmodel.AIAgentEvalSuite
	if err := s.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrEvalSuiteNotFound
		}
		return nil, err
	}
	if name := strings.TrimSpace(in.Name); name != "" {
		row.Name = name
	}
	row.Description = strings.TrimSpace(in.Description)
	if len(in.Cases) > 0 {
		cases := normalizeEvalCases(in.Cases)
		if len(cases) == 0 {
			return nil, fmt.Errorf("at least one valid eval case is required")
		}
		casesBytes, _ := json.Marshal(cases)
		row.CasesJSON = string(casesBytes)
		row.Cases = cases
	} else {
		row.HydrateCases()
	}
	row.UpdatedAt = time.Now().UTC()
	if err := s.db.WithContext(ctx).Save(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *AgentStudioService) DeleteEvalSuite(ctx context.Context, id uint64) error {
	res := s.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		Delete(&localmodel.AIAgentEvalSuite{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrEvalSuiteNotFound
	}
	return nil
}

func (s *AgentStudioService) ListEvalRuns(ctx context.Context, suiteID, agentID uint64) ([]localmodel.AIAgentEvalRun, error) {
	q := s.db.WithContext(ctx).Model(&localmodel.AIAgentEvalRun{}).
		Where("tenant_id = ?", tenant.FromContextOrDefault(ctx))
	if suiteID > 0 {
		q = q.Where("suite_id = ?", suiteID)
	}
	if agentID > 0 {
		q = q.Where("agent_id = ?", agentID)
	}
	var list []localmodel.AIAgentEvalRun
	if err := q.Order("id DESC").Limit(50).Find(&list).Error; err != nil {
		return nil, err
	}
	for i := range list {
		list[i].HydrateResults()
	}
	return list, nil
}

func (s *AgentStudioService) GetEvalRun(ctx context.Context, id uint64) (*localmodel.AIAgentEvalRun, error) {
	var row localmodel.AIAgentEvalRun
	if err := s.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", id, tenant.FromContextOrDefault(ctx)).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrEvalRunNotFound
		}
		return nil, err
	}
	row.HydrateResults()
	return &row, nil
}

// StartEvalRun creates an eval run record and executes all cases asynchronously.
func (s *AgentStudioService) StartEvalRun(ctx context.Context, suiteID, actorID uint64) (*localmodel.AIAgentEvalRun, error) {
	if s.agents == nil {
		return nil, fmt.Errorf("agent kernel is not available")
	}
	var suite localmodel.AIAgentEvalSuite
	if err := s.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ?", suiteID, tenant.FromContextOrDefault(ctx)).
		First(&suite).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrEvalSuiteNotFound
		}
		return nil, err
	}
	suite.HydrateCases()
	if len(suite.Cases) == 0 {
		return nil, fmt.Errorf("eval suite has no test cases")
	}
	def, err := s.agents.GetDefinition(ctx, suite.AgentID)
	if err != nil {
		return nil, err
	}
	if def.LatestVersionID == nil || *def.LatestVersionID == 0 {
		return nil, agentcore.ErrNoPublishedVersion
	}

	sem := s.evalSemaphore()
	select {
	case sem <- struct{}{}:
	default:
		return nil, ErrEvalConcurrencyLimit
	}

	now := time.Now().UTC()
	evalRun := &localmodel.AIAgentEvalRun{
		TenantID:   suite.TenantID,
		SuiteID:    suite.ID,
		AgentID:    suite.AgentID,
		VersionID:  *def.LatestVersionID,
		Status:     localmodel.AgentEvalRunRunning,
		TotalCases: len(suite.Cases),
		Results:    []localmodel.AgentEvalCaseResult{},
		CreatedBy:  actorID,
		StartedAt:  now,
		CreatedAt:  now,
	}
	if err := s.db.WithContext(ctx).Create(evalRun).Error; err != nil {
		<-sem
		return nil, err
	}

	tenantID := suite.TenantID
	evalRunID := evalRun.ID
	go func() {
		defer func() { <-sem }()
		bgCtx, cancel := context.WithTimeout(tenant.WithContext(context.Background(), tenantID), 10*time.Minute)
		defer cancel()
		_ = s.ExecuteEvalRun(bgCtx, evalRunID, &suite, actorID)
	}()

	return evalRun, nil
}

// ExecuteEvalRun runs every case in suite against the Agent Kernel, grades assertions,
// and persists the final regression report onto evalRunID.
func (s *AgentStudioService) ExecuteEvalRun(
	ctx context.Context,
	evalRunID uint64,
	suite *localmodel.AIAgentEvalSuite,
	actorID uint64,
) error {
	if actorID == 0 {
		actorID = 1
	}
	caseTimeout := s.CaseTimeout
	if caseTimeout <= 0 {
		caseTimeout = 90 * time.Second
	}

	results := make([]localmodel.AgentEvalCaseResult, 0, len(suite.Cases))
	passedCount := 0
	var totalLatency int64
	var totalTokens int64

	for idx, tc := range suite.Cases {
		started := time.Now()
		item := localmodel.AgentEvalCaseResult{
			CaseID:   tc.ID,
			CaseName: tc.Name,
			Input:    tc.Input,
		}
		key := fmt.Sprintf("eval-%d-%d-%d", evalRunID, idx, time.Now().UnixNano())
		created, err := s.agents.CreateRun(ctx, suite.AgentID, actorID, agentcore.CreateRunInput{
			Input:          tc.Input,
			IdempotencyKey: key,
		})
		if err != nil {
			item.Error = err.Error()
			item.LatencyMs = time.Since(started).Milliseconds()
			results = append(results, item)
			continue
		}
		item.RunID = created.Run.ID

		// Subscribe to RunStreamHub and wake immediately on terminal events, keeping
		// only a slow safety fallback ticker instead of 500ms GetRunDetails polling.
		runTenantID := created.Run.TenantID
		if runTenantID == 0 {
			runTenantID = tenant.FromContextOrDefault(ctx)
		}
		finalDetails := s.waitForEvalRun(ctx, runTenantID, created.Run.ID, caseTimeout)

		item.LatencyMs = time.Since(started).Milliseconds()
		if finalDetails == nil || finalDetails.Run.ID == 0 {
			item.Error = "timeout waiting for agent run"
			results = append(results, item)
			continue
		}

		item.Output = finalDetails.Run.Output
		if finalDetails.Run.Status != agentcore.RunSucceeded {
			if finalDetails.Run.ErrorMessage != "" {
				item.Error = finalDetails.Run.ErrorMessage
			} else {
				item.Error = "run status: " + finalDetails.Run.Status
			}
		}

		var caseTokens int64
		for _, st := range finalDetails.Steps {
			caseTokens += int64(st.InputTokens + st.OutputTokens)
		}
		item.TotalTokens = caseTokens
		totalTokens += caseTokens
		totalLatency += item.LatencyMs

		usedToolSet := map[string]bool{}
		for _, call := range finalDetails.ToolCalls {
			if !usedToolSet[call.ToolName] {
				usedToolSet[call.ToolName] = true
				item.UsedTools = append(item.UsedTools, call.ToolName)
			}
		}

		GradeEvalCaseResult(tc, &item, finalDetails.Run.Status == agentcore.RunSucceeded)
		if item.Passed {
			passedCount++
		}
		results = append(results, item)
	}

	var passRate float64
	var avgLat int64
	if len(results) > 0 {
		passRate = float64(passedCount) / float64(len(results))
		avgLat = totalLatency / int64(len(results))
	}
	resBytes, _ := json.Marshal(results)
	finished := time.Now().UTC()
	return s.db.WithContext(ctx).Model(&localmodel.AIAgentEvalRun{}).
		Where("id = ?", evalRunID).
		Updates(map[string]any{
			"status":         localmodel.AgentEvalRunCompleted,
			"passed_cases":   passedCount,
			"pass_rate":      passRate,
			"avg_latency_ms": avgLat,
			"total_tokens":   totalTokens,
			"results_json":   string(resBytes),
			"finished_at":    &finished,
		}).Error
}

// waitForEvalRun waits for a single agent run to reach a terminal state or waiting_approval.
// When RunStreamHub is configured, it subscribes and wakes immediately on terminal run
// notifications, using a single-query GetRun check and only fetching full GetRunDetails once.
// A slow safety fallback ticker guards against missed notifications or nil hubs.
func (s *AgentStudioService) waitForEvalRun(
	ctx context.Context,
	tenantID uint,
	runID uint64,
	caseTimeout time.Duration,
) *agentcore.RunDetails {
	waitCtx, cancel := context.WithTimeout(ctx, caseTimeout)
	defer cancel()

	var streamCh <-chan agentcore.RunStreamFrame
	if hub := s.agents.StreamHub(); hub != nil && tenantID > 0 {
		var unsub func()
		streamCh, unsub = hub.Subscribe(tenantID, runID)
		defer unsub()
	}

	fallbackInterval := s.FallbackInterval
	if streamCh == nil {
		if s.PollInterval > 0 {
			fallbackInterval = s.PollInterval
		}
	}
	if fallbackInterval <= 0 {
		fallbackInterval = defaultEvalFallbackInterval
	}

	checkDone := func() (*agentcore.RunDetails, bool) {
		run, err := s.agents.GetRun(waitCtx, runID)
		if err != nil || run == nil || run.ID == 0 {
			return nil, false
		}
		if !run.IsTerminal() && run.Status != agentcore.RunWaitingApproval {
			return nil, false
		}
		det, derr := s.agents.GetRunDetails(waitCtx, runID)
		if derr == nil && det != nil && det.Run.ID > 0 {
			return det, true
		}
		return &agentcore.RunDetails{Run: *run}, true
	}

	// Check once right after subscribing to close any race where the run
	// finished before Subscribe registered on the hub.
	if det, done := checkDone(); done {
		return det
	}

	ticker := time.NewTicker(fallbackInterval)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			return nil
		case frame, ok := <-streamCh:
			if !ok {
				streamCh = nil
				continue
			}
			if frame.Kind != agentcore.StreamFrameNotify {
				continue
			}
			// Known intermediate step notifications don't need a DB round-trip.
			if frame.EventType != "" && !frame.IsTerminalEvalEvent() {
				continue
			}
			if det, done := checkDone(); done {
				return det
			}
		case <-ticker.C:
			if det, done := checkDone(); done {
				return det
			}
		}
	}
}

// GradeEvalCaseResult evaluates keyword, forbidden-term, and tool-usage assertions.
func GradeEvalCaseResult(tc localmodel.AgentEvalCase, item *localmodel.AgentEvalCaseResult, runSucceeded bool) {
	lowerOut := strings.ToLower(item.Output)
	usedSet := map[string]bool{}
	for _, u := range item.UsedTools {
		usedSet[strings.ToLower(u)] = true
	}

	totalChecks := 1 + len(tc.ExpectedKeywords) + len(tc.ForbiddenKeywords) + len(tc.ExpectedTools)
	passedChecks := 0
	if runSucceeded {
		passedChecks++
	}
	for _, kw := range tc.ExpectedKeywords {
		if strings.Contains(lowerOut, strings.ToLower(kw)) {
			item.MatchedKeywords = append(item.MatchedKeywords, kw)
			passedChecks++
		} else {
			item.MissingKeywords = append(item.MissingKeywords, kw)
		}
	}
	for _, fk := range tc.ForbiddenKeywords {
		if strings.Contains(lowerOut, strings.ToLower(fk)) {
			item.HitForbidden = append(item.HitForbidden, fk)
		} else {
			passedChecks++
		}
	}
	for _, tool := range tc.ExpectedTools {
		if usedSet[strings.ToLower(tool)] {
			passedChecks++
		} else {
			item.MissingTools = append(item.MissingTools, tool)
		}
	}

	if totalChecks > 0 {
		item.Score = int(float64(passedChecks) * 100.0 / float64(totalChecks))
	}
	item.Passed = runSucceeded &&
		len(item.MissingKeywords) == 0 &&
		len(item.HitForbidden) == 0 &&
		len(item.MissingTools) == 0
}
