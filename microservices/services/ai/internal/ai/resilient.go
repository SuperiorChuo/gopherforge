package ai

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/resilience"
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

// RouteCandidate pairs a Provider with an identifier used for circuit-breaker
// tracking and diagnostics.
type RouteCandidate struct {
	Key      string
	Provider Provider
}

// ResilientConfig controls retry/backoff and circuit-breaker behavior.
type ResilientConfig struct {
	MaxRetries int
	BaseDelay  time.Duration
	Breakers   *CircuitBreakerRegistry
}

// ResilientProvider wraps one or more ordered RouteCandidates with 429/5xx
// exponential backoff retries, per-route circuit breakers, and automatic
// failover when the primary candidate is unhealthy.
type ResilientProvider struct {
	candidates []RouteCandidate
	maxRetries int
	baseDelay  time.Duration
	breakers   *CircuitBreakerRegistry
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
	breakers := cfg.Breakers
	if breakers == nil {
		breakers = DefaultBreakerRegistry
	}
	filtered := make([]RouteCandidate, 0, len(candidates))
	for _, c := range candidates {
		if c.Provider != nil {
			filtered = append(filtered, c)
		}
	}
	return &ResilientProvider{
		candidates: filtered,
		maxRetries: maxRetries,
		baseDelay:  baseDelay,
		breakers:   breakers,
	}
}

func (p *ResilientProvider) Name() string {
	if len(p.candidates) == 0 {
		return "openai"
	}
	return p.candidates[0].Provider.Name()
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
		strings.Contains(lower, "eof") ||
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
		if unwrapped := errors.Unwrap(err); unwrapped != nil {
			// Strip the ErrNoRetry wrapper while keeping UpstreamError intact.
			if inner := stripNoRetryPrefix(err); inner != nil {
				return inner
			}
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

// Chat executes streaming chat with retry/failover BEFORE any delta has been
// emitted to the caller. Once streaming output has begun, errors are returned
// directly to avoid duplicating partial tokens.
func (p *ResilientProvider) Chat(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error {
	if len(p.candidates) == 0 {
		return fmt.Errorf("no AI provider configured")
	}
	var lastErr error
	for i, cand := range p.candidates {
		emitted := false
		err := resilience.Do(ctx, resilience.Options{
			MaxRetries:     p.maxRetries,
			BaseDelay:      p.baseDelay,
			CircuitBreaker: p.breakers.Get(cand.Key),
		}, func(callCtx context.Context) error {
			callEmitted := false
			callErr := cand.Provider.Chat(callCtx, msgs, func(d ChatDelta) error {
				if d.Content != "" {
					callEmitted = true
					emitted = true
				}
				return onDelta(d)
			})
			if callErr == nil {
				return nil
			}
			if callEmitted {
				// Never retry or fail over after bytes were streamed to the caller.
				return fmt.Errorf("%w: %w", resilience.ErrNoRetry, callErr)
			}
			return wrapForResilience(callErr)
		})
		if err == nil {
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
	if len(p.candidates) == 0 {
		return nil, fmt.Errorf("no AI embedding provider configured")
	}
	var lastErr error
	for i, cand := range p.candidates {
		var result [][]float32
		err := resilience.Do(ctx, resilience.Options{
			MaxRetries:     p.maxRetries,
			BaseDelay:      p.baseDelay,
			CircuitBreaker: p.breakers.Get(cand.Key),
		}, func(callCtx context.Context) error {
			vecs, callErr := cand.Provider.Embed(callCtx, texts)
			if callErr != nil {
				return wrapForResilience(callErr)
			}
			result = vecs
			return nil
		})
		if err == nil {
			return result, nil
		}
		lastErr = unwrapResilienceError(err)
		if !shouldFailover(err, i, len(p.candidates)) {
			return nil, lastErr
		}
	}
	return nil, lastErr
}

// GenerateImage executes image generation with retry and ordered failover.
func (p *ResilientProvider) GenerateImage(ctx context.Context, prompt string, opts ImageOptions) (ImageResult, error) {
	if len(p.candidates) == 0 {
		return ImageResult{}, fmt.Errorf("no AI image provider configured")
	}
	var lastErr error
	for i, cand := range p.candidates {
		var result ImageResult
		err := resilience.Do(ctx, resilience.Options{
			MaxRetries:     p.maxRetries,
			BaseDelay:      p.baseDelay,
			CircuitBreaker: p.breakers.Get(cand.Key),
		}, func(callCtx context.Context) error {
			res, callErr := cand.Provider.GenerateImage(callCtx, prompt, opts)
			if callErr != nil {
				return wrapForResilience(callErr)
			}
			result = res
			return nil
		})
		if err == nil {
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
	var lastErr error
	for i, cand := range p.candidates {
		tp, ok := cand.Provider.(ToolCallingProvider)
		if !ok {
			lastErr = fmt.Errorf("provider %s does not support structured tool calls", cand.Provider.Name())
			continue
		}
		var result ToolChatResponse
		err := resilience.Do(ctx, resilience.Options{
			MaxRetries:     p.maxRetries,
			BaseDelay:      p.baseDelay,
			CircuitBreaker: p.breakers.Get(cand.Key),
		}, func(callCtx context.Context) error {
			res, callErr := tp.CompleteTools(callCtx, request)
			if callErr != nil {
				return wrapForResilience(callErr)
			}
			result = res
			return nil
		})
		if err == nil {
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
// the first text delta is emitted.
func (p *ResilientProvider) StreamTools(
	ctx context.Context,
	request ToolChatRequest,
	onDelta func(ToolChatDelta) error,
) (ToolChatResponse, error) {
	if len(p.candidates) == 0 {
		return ToolChatResponse{}, fmt.Errorf("no AI provider configured")
	}
	var lastErr error
	for i, cand := range p.candidates {
		stp, ok := cand.Provider.(StreamingToolCallingProvider)
		if !ok {
			if tp, hasSync := cand.Provider.(ToolCallingProvider); hasSync {
				res, err := p.completeToolsCandidate(ctx, cand, tp, request)
				if err == nil {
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
		err := resilience.Do(ctx, resilience.Options{
			MaxRetries:     p.maxRetries,
			BaseDelay:      p.baseDelay,
			CircuitBreaker: p.breakers.Get(cand.Key),
		}, func(callCtx context.Context) error {
			callEmitted := false
			res, callErr := stp.StreamTools(callCtx, request, func(delta ToolChatDelta) error {
				if delta.Content != "" {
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
			result = res
			return nil
		})
		if err == nil {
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
) (ToolChatResponse, error) {
	var result ToolChatResponse
	err := resilience.Do(ctx, resilience.Options{
		MaxRetries:     p.maxRetries,
		BaseDelay:      p.baseDelay,
		CircuitBreaker: p.breakers.Get(cand.Key),
	}, func(callCtx context.Context) error {
		res, callErr := tp.CompleteTools(callCtx, request)
		if callErr != nil {
			return wrapForResilience(callErr)
		}
		result = res
		return nil
	})
	return result, err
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
