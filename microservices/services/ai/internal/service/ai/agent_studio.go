package ai

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-admin-kit/services/ai/internal/agentcore"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"gorm.io/gorm"
)

const (
	defaultEvalFallbackInterval  = 5 * time.Second
	defaultMaxConcurrentEvalRuns = 4
	webhookSignatureMaxSkew      = 5 * time.Minute
	maxTriggerRenderedInputRunes = 20_000
)

var (
	ErrTriggerNotFound         = errors.New("agent trigger not found")
	ErrTriggerDisabled         = errors.New("agent trigger is disabled")
	ErrTriggerInvalidOwner     = errors.New("agent trigger has no valid owner")
	ErrWebhookSignatureInvalid = errors.New("invalid webhook signature")
	ErrWebhookPayloadTooLarge  = errors.New("webhook payload exceeds maximum input size")
	ErrEvalSuiteNotFound       = errors.New("agent eval suite not found")
	ErrEvalRunNotFound         = errors.New("agent eval run not found")
	ErrEvalConcurrencyLimit    = errors.New("too many concurrent eval runs")
)

// AgentStudioService manages Agent Triggers (schedule + webhook) and
// Agent Evaluation Suites / Batch Regression Runs.
type AgentStudioService struct {
	db     *gorm.DB
	agents *agentcore.Service
	router *ModelRouter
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

func (s *AgentStudioService) SetModelRouter(r *ModelRouter) {
	if s != nil {
		s.router = r
	}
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
	TriggerType     string // schedule | cron | webhook | event
	IntervalMinutes int
	CronExpr        string
	EventSource     string
	PinnedVersionID *uint64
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
	switch tType {
	case localmodel.AgentTriggerWebhook, localmodel.AgentTriggerCron, localmodel.AgentTriggerEvent:
	default:
		tType = localmodel.AgentTriggerSchedule
	}
	cronExpr := strings.TrimSpace(in.CronExpr)
	eventSource := strings.TrimSpace(in.EventSource)
	interval := in.IntervalMinutes
	if tType == localmodel.AgentTriggerCron {
		if cronExpr == "" {
			return nil, fmt.Errorf("cron_expr is required for cron trigger")
		}
		if _, err := parseCronSchedule(cronExpr); err != nil {
			return nil, fmt.Errorf("invalid cron_expr: %w", err)
		}
		interval = 0
	} else if tType == localmodel.AgentTriggerSchedule {
		if cronExpr != "" {
			if _, err := parseCronSchedule(cronExpr); err != nil {
				return nil, fmt.Errorf("invalid cron_expr: %w", err)
			}
		} else if interval < 5 {
			interval = 60
		}
	} else if tType == localmodel.AgentTriggerEvent {
		if eventSource == "" {
			return nil, fmt.Errorf("event_source is required for event trigger")
		}
		interval = 0
		cronExpr = ""
	} else {
		interval = 0
		cronExpr = ""
		eventSource = ""
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	var nextRun *time.Time
	token := ""
	if (tType == localmodel.AgentTriggerSchedule || tType == localmodel.AgentTriggerCron) && enabled {
		nr, err := computeNextScheduleTime(cronExpr, interval, now)
		if err != nil {
			return nil, err
		}
		nextRun = nr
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
		CronExpr:        cronExpr,
		EventSource:     eventSource,
		PinnedVersionID: in.PinnedVersionID,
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
	if cronExpr := strings.TrimSpace(in.CronExpr); cronExpr != "" && (row.TriggerType == localmodel.AgentTriggerCron || row.TriggerType == localmodel.AgentTriggerSchedule) {
		if _, err := parseCronSchedule(cronExpr); err != nil {
			return nil, fmt.Errorf("invalid cron_expr: %w", err)
		}
		row.CronExpr = cronExpr
	}
	if evSrc := strings.TrimSpace(in.EventSource); evSrc != "" && row.TriggerType == localmodel.AgentTriggerEvent {
		row.EventSource = evSrc
	}
	if in.PinnedVersionID != nil {
		if *in.PinnedVersionID == 0 {
			row.PinnedVersionID = nil
		} else {
			v := *in.PinnedVersionID
			row.PinnedVersionID = &v
		}
	}
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	if row.TriggerType == localmodel.AgentTriggerSchedule || row.TriggerType == localmodel.AgentTriggerCron {
		if row.Enabled {
			nr, err := computeNextScheduleTime(row.CronExpr, row.IntervalMinutes, now)
			if err != nil {
				return nil, err
			}
			row.NextRunAt = nr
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

// WebhookFireOptions carries optional caller-supplied delivery metadata and
// HMAC verification headers for external webhook triggers.
type WebhookFireOptions struct {
	IdempotencyKey   string
	Signature        string
	TimestampHeader  string
	RequireSignature bool
	Now              time.Time
}

// WebhookFireResult is the sanitized external response for webhook triggers.
// It deliberately omits AgentRun.Checkpoint so system instructions and internal
// prompts are never disclosed to external callers.
type WebhookFireResult struct {
	RunID     uint64    `json:"run_id"`
	AgentID   uint64    `json:"agent_id"`
	Status    string    `json:"status"`
	Reused    bool      `json:"reused"`
	CreatedAt time.Time `json:"created_at"`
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
	res, err := s.executeTriggerWithKey(ctx, &row, actorID, payload, "")
	if err != nil {
		return nil, err
	}
	return res.Run, nil
}

// FireTriggerByWebhookToken validates a webhook token and triggers the target agent run.
func (s *AgentStudioService) FireTriggerByWebhookToken(ctx context.Context, token, payload string) (*agentcore.AgentRun, error) {
	res, err := s.fireWebhookTrigger(ctx, token, []byte(payload), WebhookFireOptions{})
	if err != nil {
		return nil, err
	}
	return res.Run, nil
}

// FireTriggerByWebhookTokenWithOptions validates webhook token, optional/required HMAC
// signature, payload bounds, and caller idempotency key, returning a sanitized DTO.
func (s *AgentStudioService) FireTriggerByWebhookTokenWithOptions(
	ctx context.Context,
	token string,
	body []byte,
	opts WebhookFireOptions,
) (*WebhookFireResult, error) {
	res, err := s.fireWebhookTrigger(ctx, token, body, opts)
	if err != nil {
		return nil, err
	}
	return &WebhookFireResult{
		RunID:     res.Run.ID,
		AgentID:   res.Run.AgentDefinitionID,
		Status:    res.Run.Status,
		Reused:    res.Reused,
		CreatedAt: res.Run.CreatedAt,
	}, nil
}

func (s *AgentStudioService) fireWebhookTrigger(
	ctx context.Context,
	token string,
	body []byte,
	opts WebhookFireOptions,
) (*agentcore.CreateRunResult, error) {
	if s.agents == nil {
		return nil, fmt.Errorf("agent kernel is not available")
	}
	tok := strings.TrimSpace(token)
	if tok == "" {
		return nil, ErrTriggerNotFound
	}
	var row localmodel.AIAgentTrigger
	if err := dbscope.Worker(s.db.WithContext(ctx)).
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
		return nil, ErrTriggerDisabled
	}
	if err := verifyWebhookTriggerSignature(row.WebhookToken, body, opts); err != nil {
		return nil, err
	}
	if row.CreatedBy == 0 {
		return nil, ErrTriggerInvalidOwner
	}
	idemKey := ""
	if callerKey := strings.TrimSpace(opts.IdempotencyKey); callerKey != "" {
		sum := sha256.Sum256([]byte(callerKey))
		idemKey = fmt.Sprintf("whk-%d-%s", row.ID, hex.EncodeToString(sum[:16]))
	}
	tCtx := tenant.WithContext(ctx, row.TenantID)
	return s.executeTriggerWithKey(tCtx, &row, row.CreatedBy, string(body), idemKey)
}

func verifyWebhookTriggerSignature(secret string, body []byte, opts WebhookFireOptions) error {
	sig := strings.TrimSpace(opts.Signature)
	tsRaw := strings.TrimSpace(opts.TimestampHeader)
	if !opts.RequireSignature && sig == "" && tsRaw == "" {
		return nil
	}
	if sig == "" || tsRaw == "" {
		return ErrWebhookSignatureInvalid
	}
	ts, err := strconv.ParseInt(tsRaw, 10, 64)
	if err != nil {
		return ErrWebhookSignatureInvalid
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	skew := now.Sub(time.Unix(ts, 0))
	if skew < 0 {
		skew = -skew
	}
	if skew > webhookSignatureMaxSkew {
		return ErrWebhookSignatureInvalid
	}
	if !webhookx.Verify([]byte(secret), ts, body, sig) {
		return ErrWebhookSignatureInvalid
	}
	return nil
}

func (s *AgentStudioService) executeTriggerWithKey(
	ctx context.Context,
	row *localmodel.AIAgentTrigger,
	actorID uint64,
	payload string,
	idemKey string,
) (*agentcore.CreateRunResult, error) {
	if actorID == 0 {
		actorID = row.CreatedBy
	}
	if actorID == 0 {
		return nil, ErrTriggerInvalidOwner
	}
	input := renderTriggerInput(row.InputTemplate, payload)
	if utf8.RuneCountInString(input) > maxTriggerRenderedInputRunes {
		return nil, ErrWebhookPayloadTooLarge
	}
	key := strings.TrimSpace(idemKey)
	if key == "" {
		key = fmt.Sprintf("trig-%d-%s", row.ID, randomHexToken(12))
	}
	res, err := s.agents.CreateRun(ctx, row.AgentID, actorID, agentcore.CreateRunInput{
		Input:          input,
		VersionID:      row.PinnedVersionID,
		IdempotencyKey: key,
	})
	if err != nil {
		return nil, err
	}
	if !res.Reused {
		now := time.Now().UTC().Truncate(time.Millisecond)
		updates := map[string]any{
			"last_triggered_at": &now,
			"last_run_id":       res.Run.ID,
			"trigger_count":     gorm.Expr("trigger_count + 1"),
			"updated_at":        now,
		}
		if (row.TriggerType == localmodel.AgentTriggerSchedule || row.TriggerType == localmodel.AgentTriggerCron) && row.Enabled {
			if nr, nErr := computeNextScheduleTime(row.CronExpr, row.IntervalMinutes, now); nErr == nil && nr != nil {
				updates["next_run_at"] = nr
			}
		}
		_ = s.db.WithContext(ctx).Model(&localmodel.AIAgentTrigger{}).Where("id = ?", row.ID).Updates(updates).Error
	}
	return res, nil
}

// ---------- Eval Suites & Batch Regression ----------

type EvalSuiteInput struct {
	AgentID           uint64
	Name              string
	Description       string
	Cases             []localmodel.AgentEvalCase
	PinnedVersionID   *uint64
	DryRunSideEffects *bool
	UseLLMJudge       *bool
	CreatedBy         uint64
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
	dryRun := true
	if in.DryRunSideEffects != nil {
		dryRun = *in.DryRunSideEffects
	}
	useJudge := false
	if in.UseLLMJudge != nil {
		useJudge = *in.UseLLMJudge
	}
	row := &localmodel.AIAgentEvalSuite{
		TenantID:          tenant.FromContextOrDefault(ctx),
		AgentID:           in.AgentID,
		Name:              name,
		Description:       strings.TrimSpace(in.Description),
		CasesJSON:         string(casesBytes),
		Cases:             cases,
		PinnedVersionID:   in.PinnedVersionID,
		DryRunSideEffects: dryRun,
		UseLLMJudge:       useJudge,
		CreatedBy:         in.CreatedBy,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	if !dryRun {
		_ = s.db.WithContext(ctx).Model(row).Update("dry_run_side_effects", false).Error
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
	if in.PinnedVersionID != nil {
		if *in.PinnedVersionID == 0 {
			row.PinnedVersionID = nil
		} else {
			v := *in.PinnedVersionID
			row.PinnedVersionID = &v
		}
	}
	if in.DryRunSideEffects != nil {
		row.DryRunSideEffects = *in.DryRunSideEffects
	}
	if in.UseLLMJudge != nil {
		row.UseLLMJudge = *in.UseLLMJudge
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
	return s.StartEvalRunWithOptions(ctx, suiteID, actorID, EvalRunOptions{})
}

// StartEvalRunWithOptions supports pinning a specific version, toggling side-effect
// dry-run mocking, and enabling LLM-as-Judge grading.
func (s *AgentStudioService) StartEvalRunWithOptions(
	ctx context.Context,
	suiteID, actorID uint64,
	opts EvalRunOptions,
) (*localmodel.AIAgentEvalRun, error) {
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
	var targetVersionID uint64
	if opts.VersionID != nil && *opts.VersionID > 0 {
		targetVersionID = *opts.VersionID
	} else if suite.PinnedVersionID != nil && *suite.PinnedVersionID > 0 {
		targetVersionID = *suite.PinnedVersionID
	} else if def.LatestVersionID != nil && *def.LatestVersionID > 0 {
		targetVersionID = *def.LatestVersionID
	}
	if targetVersionID == 0 {
		return nil, agentcore.ErrNoPublishedVersion
	}

	dryRun := suite.DryRunSideEffects
	if opts.DryRunSideEffects != nil {
		dryRun = *opts.DryRunSideEffects
	}
	if opts.UseLLMJudge != nil {
		suite.UseLLMJudge = *opts.UseLLMJudge
	}

	sem := s.evalSemaphore()
	select {
	case sem <- struct{}{}:
	default:
		return nil, ErrEvalConcurrencyLimit
	}

	now := time.Now().UTC()
	leaseExp := now.Add(15 * time.Minute)
	evalRun := &localmodel.AIAgentEvalRun{
		TenantID:       suite.TenantID,
		SuiteID:        suite.ID,
		AgentID:        suite.AgentID,
		VersionID:      targetVersionID,
		Status:         localmodel.AgentEvalRunRunning,
		TotalCases:     len(suite.Cases),
		DryRun:         dryRun,
		LeaseOwner:     "eval-runner-" + randomHexToken(6),
		LeaseExpiresAt: &leaseExp,
		Attempt:        1,
		Results:        []localmodel.AgentEvalCaseResult{},
		CreatedBy:      actorID,
		StartedAt:      now,
		CreatedAt:      now,
	}
	if err := s.db.WithContext(ctx).Create(evalRun).Error; err != nil {
		<-sem
		return nil, err
	}

	tenantID := suite.TenantID
	evalRunID := evalRun.ID
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				s.finalizeEvalRunFailed(tenantID, evalRunID, fmt.Sprintf("eval run panicked: %v", rec))
			}
			<-sem
		}()
		bgCtx, cancel := context.WithTimeout(tenant.WithContext(context.Background(), tenantID), 10*time.Minute)
		defer cancel()
		_ = s.executeEvalRunWithOptions(bgCtx, evalRunID, &suite, actorID, evalRun.VersionID, evalRun.DryRun)
	}()

	return evalRun, nil
}

func (s *AgentStudioService) finalizeEvalRunFailed(tenantID uint, evalRunID uint64, reason string) {
	if s == nil || s.db == nil || evalRunID == 0 {
		return
	}
	saveCtx, cancel := context.WithTimeout(tenant.WithContext(context.Background(), tenantID), 5*time.Second)
	defer cancel()
	finished := time.Now().UTC()
	_ = s.db.WithContext(saveCtx).Model(&localmodel.AIAgentEvalRun{}).
		Where("id = ? AND status = ?", evalRunID, localmodel.AgentEvalRunRunning).
		Updates(map[string]any{
			"status":      localmodel.AgentEvalRunFailed,
			"error_msg":   reason,
			"finished_at": &finished,
		}).Error
}

// ReapStaleEvalRuns transitions orphaned eval runs left in 'running' (e.g. after
// a process crash or restart) to 'failed' so they never stay stuck indefinitely.
func (s *AgentStudioService) ReapStaleEvalRuns(ctx context.Context, staleAfter time.Duration) (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	if staleAfter <= 0 {
		staleAfter = 15 * time.Minute
	}
	now := time.Now().UTC()
	cutoff := now.Add(-staleAfter)
	res := dbscope.Worker(s.db.WithContext(ctx)).Model(&localmodel.AIAgentEvalRun{}).
		Where("status = ? AND started_at <= ?", localmodel.AgentEvalRunRunning, cutoff).
		Updates(map[string]any{
			"status":      localmodel.AgentEvalRunFailed,
			"error_msg":   "eval run interrupted before completion",
			"finished_at": &now,
		})
	return res.RowsAffected, res.Error
}

// ExecuteEvalRun runs every case in suite against the Agent Kernel, grades assertions,
// and persists the final regression report onto evalRunID.
func (s *AgentStudioService) ExecuteEvalRun(
	ctx context.Context,
	evalRunID uint64,
	suite *localmodel.AIAgentEvalSuite,
	actorID uint64,
) error {
	var versionID uint64
	dryRun := suite.DryRunSideEffects
	if evalRunID > 0 {
		var row localmodel.AIAgentEvalRun
		if err := s.db.WithContext(ctx).Select("version_id", "dry_run").Where("id = ?", evalRunID).First(&row).Error; err == nil {
			versionID = row.VersionID
			dryRun = row.DryRun
		}
	}
	return s.executeEvalRunWithOptions(ctx, evalRunID, suite, actorID, versionID, dryRun)
}

func (s *AgentStudioService) executeEvalRunWithOptions(
	ctx context.Context,
	evalRunID uint64,
	suite *localmodel.AIAgentEvalSuite,
	actorID uint64,
	versionID uint64,
	dryRun bool,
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
	var judgeScoreSum float64
	judgeScoreCount := 0
	finalStatus := localmodel.AgentEvalRunCompleted
	finalErrMsg := ""

	var pinnedVer *uint64
	if versionID > 0 {
		v := versionID
		pinnedVer = &v
	}

	for idx, tc := range suite.Cases {
		if ctx.Err() != nil {
			finalStatus = localmodel.AgentEvalRunFailed
			finalErrMsg = "eval run timed out or canceled before completing all cases"
			break
		}
		started := time.Now()
		item := localmodel.AgentEvalCaseResult{
			CaseID:   tc.ID,
			CaseName: tc.Name,
			Input:    tc.Input,
		}
		key := fmt.Sprintf("eval-%d-%d-%d", evalRunID, idx, time.Now().UnixNano())
		created, err := s.agents.CreateRun(ctx, suite.AgentID, actorID, agentcore.CreateRunInput{
			Input:          tc.Input,
			VersionID:      pinnedVer,
			DryRunTools:    dryRun,
			IdempotencyKey: key,
		})
		if err != nil {
			item.Error = err.Error()
			item.LatencyMs = time.Since(started).Milliseconds()
			results = append(results, item)
			if ctx.Err() != nil {
				finalStatus = localmodel.AgentEvalRunFailed
				finalErrMsg = "eval run timed out or canceled"
				break
			}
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
			if ctx.Err() != nil {
				finalStatus = localmodel.AgentEvalRunFailed
				finalErrMsg = "eval run timed out or canceled while waiting for case run"
				break
			}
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

		runOK := finalDetails.Run.Status == agentcore.RunSucceeded
		GradeEvalCaseResult(tc, &item, runOK)
		if runOK && suite.UseLLMJudge && strings.TrimSpace(tc.ReferenceAnswer) != "" {
			s.applyJudgeGrading(ctx, tc, &item)
			judgeScoreSum += float64(item.JudgeScore)
			judgeScoreCount++
		}
		if item.Passed {
			passedCount++
		}
		results = append(results, item)
	}

	var passRate float64
	var avgLat int64
	var avgJudge float64
	if len(results) > 0 {
		passRate = float64(passedCount) / float64(len(results))
		avgLat = totalLatency / int64(len(results))
	}
	if judgeScoreCount > 0 {
		avgJudge = judgeScoreSum / float64(judgeScoreCount)
	}
	resBytes, _ := json.Marshal(results)
	finished := time.Now().UTC()
	// Persist final status with a fresh bounded context derived via WithoutCancel
	// so an expired eval deadline never leaves the eval run stuck in 'running'.
	saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer saveCancel()
	return s.db.WithContext(saveCtx).Model(&localmodel.AIAgentEvalRun{}).
		Where("id = ?", evalRunID).
		Updates(map[string]any{
			"status":          finalStatus,
			"error_msg":       finalErrMsg,
			"passed_cases":    passedCount,
			"pass_rate":       passRate,
			"avg_latency_ms":  avgLat,
			"total_tokens":    totalTokens,
			"avg_judge_score": avgJudge,
			"results_json":    string(resBytes),
			"finished_at":     &finished,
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
