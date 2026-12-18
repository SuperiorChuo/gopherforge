package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/resilience"
)

const (
	defaultResilientOverallTimeout = 3 * time.Minute
	defaultMaxRetryAfterWait       = 15 * time.Second
	defaultMaxBackoff              = 10 * time.Second
)

// CircuitBreakerRegistry holds per-model circuit breakers shared across calls
// so repeated 429/5xx failures on a primary endpoint trigger immediate failover.
type CircuitBreakerRegistry struct {
	mu        sync.Mutex
	threshold int
	cooldown  time.Duration
	breakers  map[string]*resilience.Breaker
}

// NewCircuitBreakerRegistry creates a registry with default threshold=3 and
// cooldown=30s when zero values are supplied.
func NewCircuitBreakerRegistry(threshold int, cooldown time.Duration) *CircuitBreakerRegistry {
	if threshold <= 0 {
		threshold = 3
	}
	if cooldown <= 0 {
		cooldown = 30 * time.Second
	}
	return &CircuitBreakerRegistry{
		threshold: threshold,
		cooldown:  cooldown,
		breakers:  make(map[string]*resilience.Breaker),
	}
}

// DefaultBreakerRegistry is shared across the process for model routing.
var DefaultBreakerRegistry = NewCircuitBreakerRegistry(3, 30*time.Second)

// Get returns or initializes the circuit breaker for a given route key.
func (r *CircuitBreakerRegistry) Get(key string) *resilience.Breaker {
	if r == nil || strings.TrimSpace(key) == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.breakers[key]
	if !ok {
		b = resilience.NewBreaker(r.threshold, r.cooldown)
		r.breakers[key] = b
	}
	return b
}

// IsOpen reports whether key's circuit breaker is currently open without
// mutating breaker state.
func (r *CircuitBreakerRegistry) IsOpen(key string) bool {
	if r == nil || strings.TrimSpace(key) == "" {
		return false
	}
	r.mu.Lock()
	b, ok := r.breakers[key]
	r.mu.Unlock()
	if !ok || b == nil {
		return false
	}
	return !b.Allow()
}

// LatencyTracker maintains an exponentially weighted moving average (EWMA) of
// per-route latency (TTFT or completion duration in milliseconds) for adaptive
// lowest-latency candidate selection.
type LatencyTracker struct {
	mu    sync.RWMutex
	alpha float64
	ewma  map[string]float64
}

// NewLatencyTracker creates an EWMA tracker with smoothing factor alpha in (0,1].
func NewLatencyTracker(alpha float64) *LatencyTracker {
	if alpha <= 0 || alpha > 1 {
		alpha = 0.3
	}
	return &LatencyTracker{
		alpha: alpha,
		ewma:  make(map[string]float64),
	}
}

// DefaultLatencyTracker is shared across the process for latency-aware routing.
var DefaultLatencyTracker = NewLatencyTracker(0.3)

// Record folds a latency observation for key into its EWMA score.
func (t *LatencyTracker) Record(key string, d time.Duration) {
	if t == nil || strings.TrimSpace(key) == "" || d < 0 {
		return
	}
	ms := float64(d.Microseconds()) / 1000.0
	if ms < 0.1 {
		ms = 0.1
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if prev, ok := t.ewma[key]; ok {
		t.ewma[key] = t.alpha*ms + (1-t.alpha)*prev
	} else {
		t.ewma[key] = ms
	}
}

// ScoreMs returns the current EWMA latency in milliseconds for key.
func (t *LatencyTracker) ScoreMs(key string) (float64, bool) {
	if t == nil || strings.TrimSpace(key) == "" {
		return 0, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	v, ok := t.ewma[key]
	return v, ok
}

// RouteAttribution records which candidate actually served a ResilientProvider
// request so downstream usage logging and billing attribute failover calls to
// the real served model rather than the primary candidate.
type RouteAttribution struct {
	mu           sync.Mutex
	CandidateKey string
	ModelID      uint64
	ModelName    string
	Provider     string
	FailoverUsed bool
	Attempts     int
	TTFTMs       int
}

// RouteAttributionSnapshot is an immutable value copy of RouteAttribution.
type RouteAttributionSnapshot struct {
	CandidateKey string
	ModelID      uint64
	ModelName    string
	Provider     string
	FailoverUsed bool
	Attempts     int
	TTFTMs       int
}

func (a *RouteAttribution) record(cand RouteCandidate, failover bool, attempts int, ttftMs int) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.CandidateKey = cand.Key
	a.ModelID = cand.ModelID
	a.ModelName = cand.ModelName
	if cand.ProviderName != "" {
		a.Provider = cand.ProviderName
	} else if cand.Provider != nil {
		a.Provider = cand.Provider.Name()
	}
	a.FailoverUsed = failover
	a.Attempts = attempts
	a.TTFTMs = ttftMs
}

// Snapshot returns a race-safe value copy of the attribution metadata.
func (a *RouteAttribution) Snapshot() RouteAttributionSnapshot {
	if a == nil {
		return RouteAttributionSnapshot{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return RouteAttributionSnapshot{
		CandidateKey: a.CandidateKey,
		ModelID:      a.ModelID,
		ModelName:    a.ModelName,
		Provider:     a.Provider,
		FailoverUsed: a.FailoverUsed,
		Attempts:     a.Attempts,
		TTFTMs:       a.TTFTMs,
	}
}

type routeAttributionContextKey struct{}

// WithRouteAttribution attaches a RouteAttribution recorder to ctx. If one is
// already attached, the existing instance is returned.
func WithRouteAttribution(ctx context.Context) (context.Context, *RouteAttribution) {
	if ctx == nil {
		ctx = context.Background()
	}
	if existing := RouteAttributionFromContext(ctx); existing != nil {
		return ctx, existing
	}
	attr := &RouteAttribution{}
	return context.WithValue(ctx, routeAttributionContextKey{}, attr), attr
}

// RouteAttributionFromContext returns the RouteAttribution attached to ctx, if any.
func RouteAttributionFromContext(ctx context.Context) *RouteAttribution {
	if ctx == nil {
		return nil
	}
	attr, _ := ctx.Value(routeAttributionContextKey{}).(*RouteAttribution)
	return attr
}

// RouteCandidate pairs a Provider with routing, billing, and circuit-breaker metadata.
type RouteCandidate struct {
	Key          string
	ModelID      uint64
	ModelName    string
	ProviderName string
	Weight       int
	Provider     Provider
}

// ResilientConfig controls retry/backoff, deadlines, circuit breakers, and telemetry.
type ResilientConfig struct {
	MaxRetries     int
	BaseDelay      time.Duration
	MaxRetryAfter  time.Duration
	OverallTimeout time.Duration
	Breakers       *CircuitBreakerRegistry
	Latency        *LatencyTracker
	OnServed       func(ctx context.Context, cand RouteCandidate)
	sleepFunc      func(ctx context.Context, d time.Duration) error
}

// ResilientProvider wraps one or more ordered RouteCandidates with 429/5xx
// Retry-After + exponential backoff retries, per-route circuit breakers, EWMA
// latency recording, and automatic failover when the primary candidate is unhealthy.
type ResilientProvider struct {
	candidates     []RouteCandidate
	maxRetries     int
	baseDelay      time.Duration
	maxRetryAfter  time.Duration
	overallTimeout time.Duration
	breakers       *CircuitBreakerRegistry
	latency        *LatencyTracker
	onServed       func(ctx context.Context, cand RouteCandidate)
	sleepFunc      func(ctx context.Context, d time.Duration) error
}

// NewResilientProvider builds a resilient routing provider. At least one
// candidate should be provided.
func NewResilientProvider(candidates []RouteCandidate, cfg ResilientConfig) *ResilientProvider {
	maxRetries := cfg.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	baseDelay := cfg.BaseDelay
	if baseDelay <= 0 {
		baseDelay = 250 * time.Millisecond
	}
	maxRetryAfter := cfg.MaxRetryAfter
	if maxRetryAfter <= 0 {
		maxRetryAfter = defaultMaxRetryAfterWait
	}
	breakers := cfg.Breakers
	if breakers == nil {
		breakers = DefaultBreakerRegistry
	}
	latency := cfg.Latency
	if latency == nil {
		latency = DefaultLatencyTracker
	}
	sleepFn := cfg.sleepFunc
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}
	filtered := make([]RouteCandidate, 0, len(candidates))
	for _, c := range candidates {
		if c.Provider != nil {
			filtered = append(filtered, c)
		}
	}
	return &ResilientProvider{
		candidates:     filtered,
		maxRetries:     maxRetries,
		baseDelay:      baseDelay,
		maxRetryAfter:  maxRetryAfter,
		overallTimeout: cfg.OverallTimeout,
		breakers:       breakers,
		latency:        latency,
		onServed:       cfg.OnServed,
		sleepFunc:      sleepFn,
	}
}

func (p *ResilientProvider) Name() string {
	if len(p.candidates) == 0 {
		return "openai"
	}
	return p.candidates[0].Provider.Name()
}

func (p *ResilientProvider) withOverallDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if p.overallTimeout > 0 {
		return context.WithTimeout(ctx, p.overallTimeout)
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		return context.WithTimeout(ctx, defaultResilientOverallTimeout)
	}
	return ctx, func() {}
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// IsRetryableProviderError reports whether err represents a transient provider
// failure (HTTP 408/429/5xx or network transport error) eligible for retry and
// failover. Client errors (400/401/403/404/422) and caller cancellations are
// not retryable.
func IsRetryableProviderError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, resilience.ErrCircuitOpen) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var upstream *UpstreamError
	if errors.As(err, &upstream) {
		code := upstream.StatusCode
		if code == 408 || code == 429 || (code >= 500 && code <= 599) {
			return true
		}
		if code >= 400 && code < 500 {
			return false
		}
		// Fallback parse for legacy formatted messages without StatusCode.
		msg := upstream.Error()
		for _, status := range []string{"status 429", "status 500", "status 502", "status 503", "status 504"} {
			if strings.Contains(msg, status) {
				return true
			}
		}
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "connection reset") ||
		strings.Contains(lower, "broken pipe") ||
		strings.Contains(lower, "connection refused")
}

func wrapForResilience(err error) error {
	if err == nil {
		return nil
	}
	if IsRetryableProviderError(err) {
		return err
	}
	return fmt.Errorf("%w: %w", resilience.ErrNoRetry, err)
}

func unwrapResilienceError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, resilience.ErrNoRetry) {
		if inner := stripNoRetryPrefix(err); inner != nil {
			return inner
		}
	}
	return err
}

func stripNoRetryPrefix(err error) error {
	var upstream *UpstreamError
	if errors.As(err, &upstream) {
		return upstream
	}
	return err
}

// doCandidate runs fn against one candidate with circuit breaking, exponential
// backoff + jitter, and Retry-After header respect. Returns total attempts and error.
func (p *ResilientProvider) doCandidate(
	ctx context.Context,
	cand RouteCandidate,
	fn func(callCtx context.Context) error,
) (int, error) {
	cb := p.breakers.Get(cand.Key)
	var lastErr error
	attempts := 0

	for attempt := 0; attempt <= p.maxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return attempts, err
		}
		if cb != nil && !cb.Allow() {
			return attempts, resilience.ErrCircuitOpen
		}
		attempts++
		err := fn(ctx)
		if err == nil {
			if cb != nil {
				cb.Success()
			}
			return attempts, nil
		}
		lastErr = err
		noRetry := errors.Is(err, resilience.ErrNoRetry)
		transientNoRetry := errors.Is(err, resilience.ErrTransient)
		if cb != nil && !noRetry {
			cb.Failure()
		}
		if noRetry || transientNoRetry || attempt >= p.maxRetries {
			break
		}

		wait := p.retryDelay(attempt, err)
		if sleepErr := p.sleepFunc(ctx, wait); sleepErr != nil {
			return attempts, sleepErr
		}
	}
	return attempts, lastErr
}

func (p *ResilientProvider) retryDelay(attempt int, err error) time.Duration {
	var upstream *UpstreamError
	if errors.As(err, &upstream) && upstream.RetryAfter > 0 {
		wait := upstream.RetryAfter
		if wait > p.maxRetryAfter {
			wait = p.maxRetryAfter
		}
		return wait
	}
	delay := p.baseDelay * time.Duration(1<<attempt)
	if delay > defaultMaxBackoff || delay <= 0 {
		delay = defaultMaxBackoff
	}
	var jitter time.Duration
	if delay >= 4 {
		jitter = time.Duration(rand.Int63n(int64(delay / 4)))
	}
	return delay + jitter
}

func (p *ResilientProvider) recordSuccess(
	ctx context.Context,
	cand RouteCandidate,
	candIndex int,
	totalAttempts int,
	ttft time.Duration,
) {
	p.latency.Record(cand.Key, ttft)
	if attr := RouteAttributionFromContext(ctx); attr != nil {
		attr.record(cand, candIndex > 0, totalAttempts, int(ttft.Milliseconds()))
	}
	if p.onServed != nil {
		p.onServed(ctx, cand)
	}
}

// Chat executes streaming chat with retry/failover BEFORE any delta has been
// emitted to the caller. Once streaming output has begun, errors are returned
// directly to avoid duplicating partial tokens.
func (p *ResilientProvider) Chat(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error {
	if len(p.candidates) == 0 {
		return fmt.Errorf("no AI provider configured")
	}
	ctx, cancel := p.withOverallDeadline(ctx)
	defer cancel()

	var lastErr error
	totalAttempts := 0
	for i, cand := range p.candidates {
		emitted := false
		var firstTokenDur time.Duration
		attempts, err := p.doCandidate(ctx, cand, func(callCtx context.Context) error {
			callEmitted := false
			started := time.Now()
			callErr := cand.Provider.Chat(callCtx, msgs, func(d ChatDelta) error {
				if d.Content != "" || d.Reasoning != "" {
					if !callEmitted {
						firstTokenDur = time.Since(started)
					}
					callEmitted = true
					emitted = true
				}
				return onDelta(d)
			})
			if callErr == nil {
				if !callEmitted {
					firstTokenDur = time.Since(started)
				}
				return nil
			}
			if callEmitted {
				// Never retry or fail over after bytes were streamed to the caller.
				return fmt.Errorf("%w: %w", resilience.ErrNoRetry, callErr)
			}
			return wrapForResilience(callErr)
		})
		totalAttempts += attempts
		if err == nil {
			p.recordSuccess(ctx, cand, i, totalAttempts, firstTokenDur)
			return nil
		}
		lastErr = unwrapResilienceError(err)
		if emitted || !shouldFailover(err, i, len(p.candidates)) {
			return lastErr
		}
	}
	return lastErr
}

// Embed executes embeddings with retry and ordered failover.
func (p *ResilientProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	vecs, _, err := p.EmbedWithUsage(ctx, texts)
	return vecs, err
}

// EmbedWithUsage executes embeddings with retry, failover, attribution, and
// token usage reporting (using upstream usage or local estimation).
func (p *ResilientProvider) EmbedWithUsage(ctx context.Context, texts []string) ([][]float32, Usage, error) {
	if len(p.candidates) == 0 {
		return nil, Usage{}, fmt.Errorf("no AI embedding provider configured")
	}
	ctx, cancel := p.withOverallDeadline(ctx)
	defer cancel()

	var lastErr error
	totalAttempts := 0
	for i, cand := range p.candidates {
		var result [][]float32
		var usage Usage
		var dur time.Duration
		attempts, err := p.doCandidate(ctx, cand, func(callCtx context.Context) error {
			started := time.Now()
			if up, ok := cand.Provider.(UsageEmbeddingProvider); ok {
				vecs, u, callErr := up.EmbedWithUsage(callCtx, texts)
				if callErr != nil {
					return wrapForResilience(callErr)
				}
				dur = time.Since(started)
				result = vecs
				usage = u
				return nil
			}
			vecs, callErr := cand.Provider.Embed(callCtx, texts)
			if callErr != nil {
				return wrapForResilience(callErr)
			}
			dur = time.Since(started)
			result = vecs
			est := EstimateEmbeddingTokens(texts)
			usage = Usage{PromptTokens: est, TotalTokens: est, Estimated: true}
			return nil
		})
		totalAttempts += attempts
		if err == nil {
			p.recordSuccess(ctx, cand, i, totalAttempts, dur)
			return result, usage, nil
		}
		lastErr = unwrapResilienceError(err)
		if !shouldFailover(err, i, len(p.candidates)) {
			return nil, Usage{}, lastErr
		}
	}
	return nil, Usage{}, lastErr
}

// GenerateImage executes image generation with retry and ordered failover.
func (p *ResilientProvider) GenerateImage(ctx context.Context, prompt string, opts ImageOptions) (ImageResult, error) {
	if len(p.candidates) == 0 {
		return ImageResult{}, fmt.Errorf("no AI image provider configured")
	}
	ctx, cancel := p.withOverallDeadline(ctx)
	defer cancel()

	var lastErr error
	totalAttempts := 0
	for i, cand := range p.candidates {
		var result ImageResult
		var dur time.Duration
		attempts, err := p.doCandidate(ctx, cand, func(callCtx context.Context) error {
			started := time.Now()
			res, callErr := cand.Provider.GenerateImage(callCtx, prompt, opts)
			if callErr != nil {
				return wrapForResilience(callErr)
			}
			dur = time.Since(started)
			result = res
			return nil
		})
		totalAttempts += attempts
		if err == nil {
			p.recordSuccess(ctx, cand, i, totalAttempts, dur)
			return result, nil
		}
		lastErr = unwrapResilienceError(err)
		if !shouldFailover(err, i, len(p.candidates)) {
			return ImageResult{}, lastErr
		}
	}
	return ImageResult{}, lastErr
}

// CompleteTools executes non-streaming tool calling with retry and failover.
func (p *ResilientProvider) CompleteTools(ctx context.Context, request ToolChatRequest) (ToolChatResponse, error) {
	if len(p.candidates) == 0 {
		return ToolChatResponse{}, fmt.Errorf("no AI provider configured")
	}
	ctx, cancel := p.withOverallDeadline(ctx)
	defer cancel()

	var lastErr error
	totalAttempts := 0
	for i, cand := range p.candidates {
		tp, ok := cand.Provider.(ToolCallingProvider)
		if !ok {
			lastErr = fmt.Errorf("provider %s does not support structured tool calls", cand.Provider.Name())
			continue
		}
		var result ToolChatResponse
		var dur time.Duration
		attempts, err := p.doCandidate(ctx, cand, func(callCtx context.Context) error {
			started := time.Now()
			res, callErr := tp.CompleteTools(callCtx, request)
			if callErr != nil {
				return wrapForResilience(callErr)
			}
			dur = time.Since(started)
			result = res
			return nil
		})
		totalAttempts += attempts
		if err == nil {
			p.recordSuccess(ctx, cand, i, totalAttempts, dur)
			return result, nil
		}
		lastErr = unwrapResilienceError(err)
		if !shouldFailover(err, i, len(p.candidates)) {
			return ToolChatResponse{}, lastErr
		}
	}
	return ToolChatResponse{}, lastErr
}

// StreamTools executes streaming tool calling with retry and failover before
// the first text, reasoning, or tool-call delta is emitted.
func (p *ResilientProvider) StreamTools(
	ctx context.Context,
	request ToolChatRequest,
	onDelta func(ToolChatDelta) error,
) (ToolChatResponse, error) {
	if len(p.candidates) == 0 {
		return ToolChatResponse{}, fmt.Errorf("no AI provider configured")
	}
	ctx, cancel := p.withOverallDeadline(ctx)
	defer cancel()

	var lastErr error
	totalAttempts := 0
	for i, cand := range p.candidates {
		stp, ok := cand.Provider.(StreamingToolCallingProvider)
		if !ok {
			if tp, hasSync := cand.Provider.(ToolCallingProvider); hasSync {
				started := time.Now()
				attempts, res, err := p.completeToolsCandidate(ctx, cand, tp, request)
				totalAttempts += attempts
				if err == nil {
					p.recordSuccess(ctx, cand, i, totalAttempts, time.Since(started))
					if res.Content != "" && onDelta != nil {
						_ = onDelta(ToolChatDelta{Content: res.Content})
					}
					return res, nil
				}
				lastErr = unwrapResilienceError(err)
				if !shouldFailover(err, i, len(p.candidates)) {
					return ToolChatResponse{}, lastErr
				}
				continue
			}
			lastErr = fmt.Errorf("provider %s does not support structured tool calls", cand.Provider.Name())
			continue
		}
		emitted := false
		var result ToolChatResponse
		var firstTokenDur time.Duration
		attempts, err := p.doCandidate(ctx, cand, func(callCtx context.Context) error {
			callEmitted := false
			started := time.Now()
			res, callErr := stp.StreamTools(callCtx, request, func(delta ToolChatDelta) error {
				if delta.Content != "" || delta.Reasoning != "" || delta.ToolCall != nil {
					if !callEmitted {
						firstTokenDur = time.Since(started)
					}
					callEmitted = true
					emitted = true
				}
				if onDelta != nil {
					return onDelta(delta)
				}
				return nil
			})
			if callErr != nil {
				if callEmitted {
					return fmt.Errorf("%w: %w", resilience.ErrNoRetry, callErr)
				}
				return wrapForResilience(callErr)
			}
			if !callEmitted {
				firstTokenDur = time.Since(started)
			}
			result = res
			return nil
		})
		totalAttempts += attempts
		if err == nil {
			p.recordSuccess(ctx, cand, i, totalAttempts, firstTokenDur)
			return result, nil
		}
		lastErr = unwrapResilienceError(err)
		if emitted || !shouldFailover(err, i, len(p.candidates)) {
			return ToolChatResponse{}, lastErr
		}
	}
	return ToolChatResponse{}, lastErr
}

func (p *ResilientProvider) completeToolsCandidate(
	ctx context.Context,
	cand RouteCandidate,
	tp ToolCallingProvider,
	request ToolChatRequest,
) (int, ToolChatResponse, error) {
	var result ToolChatResponse
	attempts, err := p.doCandidate(ctx, cand, func(callCtx context.Context) error {
		res, callErr := tp.CompleteTools(callCtx, request)
		if callErr != nil {
			return wrapForResilience(callErr)
		}
		result = res
		return nil
	})
	return attempts, result, err
}

func shouldFailover(err error, index, total int) bool {
	if index+1 >= total {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, resilience.ErrCircuitOpen) {
		return true
	}
	return !errors.Is(err, resilience.ErrNoRetry)
}
