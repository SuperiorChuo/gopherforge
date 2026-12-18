package ai

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

type stubResilientProvider struct {
	name      string
	chatFn    func(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error
	embedFn   func(ctx context.Context, texts []string) ([][]float32, error)
	embedUFn  func(ctx context.Context, texts []string) ([][]float32, Usage, error)
}

func (s *stubResilientProvider) Name() string { return s.name }
func (s *stubResilientProvider) Chat(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error {
	if s.chatFn != nil {
		return s.chatFn(ctx, msgs, onDelta)
	}
	return onDelta(ChatDelta{Content: "ok", Done: true})
}
func (s *stubResilientProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if s.embedFn != nil {
		return s.embedFn(ctx, texts)
	}
	return [][]float32{{0.1}}, nil
}
func (s *stubResilientProvider) GenerateImage(context.Context, string, ImageOptions) (ImageResult, error) {
	return ImageResult{}, nil
}

type stubUsageEmbedProvider struct {
	*stubResilientProvider
}

func (s *stubUsageEmbedProvider) EmbedWithUsage(ctx context.Context, texts []string) ([][]float32, Usage, error) {
	return s.embedUFn(ctx, texts)
}

func TestIsRetryableProviderErrorStrictEOF(t *testing.T) {
	if !IsRetryableProviderError(io.EOF) {
		t.Fatal("expected io.EOF to be retryable")
	}
	if !IsRetryableProviderError(io.ErrUnexpectedEOF) {
		t.Fatal("expected io.ErrUnexpectedEOF to be retryable")
	}
	if IsRetryableProviderError(errors.New("schema has unexpected eof token literal")) {
		t.Fatal("expected non-sentinel string containing 'eof' NOT to be retryable")
	}
	if IsRetryableProviderError(newUpstreamStatusError(400, "bad request")) {
		t.Fatal("expected HTTP 400 not retryable")
	}
	if !IsRetryableProviderError(newUpstreamStatusError(429, "rate limited")) {
		t.Fatal("expected HTTP 429 retryable")
	}
}

func TestResilientProviderHonorsRetryAfterAndCaps(t *testing.T) {
	var sleeps []time.Duration
	calls := 0
	p := &stubResilientProvider{
		name: "openai",
		chatFn: func(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error {
			calls++
			if calls == 1 {
				return newUpstreamStatusErrorWithRetryAfter(429, 4*time.Second, "rate limited")
			}
			if calls == 2 {
				return newUpstreamStatusErrorWithRetryAfter(429, 90*time.Second, "rate limited long")
			}
			_ = onDelta(ChatDelta{Content: "recovered"})
			return onDelta(ChatDelta{Done: true})
		},
	}

	rp := NewResilientProvider([]RouteCandidate{{Key: "m1", ModelID: 1, ModelName: "gpt-4o", Provider: p}}, ResilientConfig{
		MaxRetries:    2,
		BaseDelay:     50 * time.Millisecond,
		MaxRetryAfter: 10 * time.Second,
		Breakers:      NewCircuitBreakerRegistry(5, time.Minute),
		Latency:       NewLatencyTracker(0.3),
		sleepFunc: func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			return nil
		},
	})

	var out string
	err := rp.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "hi"}}, func(d ChatDelta) error {
		out += d.Content
		return nil
	})
	if err != nil {
		t.Fatalf("Chat err = %v", err)
	}
	if out != "recovered" || calls != 3 {
		t.Fatalf("out=%q calls=%d", out, calls)
	}
	if len(sleeps) != 2 || sleeps[0] != 4*time.Second || sleeps[1] != 10*time.Second {
		t.Fatalf("sleeps = %v, want [4s 10s]", sleeps)
	}
}

func TestResilientProviderRouteAttributionAndLatencyOnFailover(t *testing.T) {
	primary := &stubResilientProvider{
		name: "openai",
		chatFn: func(context.Context, []ChatMessage, func(ChatDelta) error) error {
			return newUpstreamStatusError(503, "primary down")
		},
	}
	secondary := &stubResilientProvider{
		name: "anthropic",
		chatFn: func(ctx context.Context, msgs []ChatMessage, onDelta func(ChatDelta) error) error {
			_ = onDelta(ChatDelta{Content: "from backup"})
			return onDelta(ChatDelta{Done: true})
		},
	}

	lat := NewLatencyTracker(0.5)
	var servedID uint64
	rp := NewResilientProvider([]RouteCandidate{
		{Key: "model:1", ModelID: 1, ModelName: "primary-gpt", ProviderName: "openai", Provider: primary},
		{Key: "model:2", ModelID: 2, ModelName: "backup-claude", ProviderName: "anthropic", Provider: secondary},
	}, ResilientConfig{
		MaxRetries: 0,
		BaseDelay:  time.Millisecond,
		Breakers:   NewCircuitBreakerRegistry(3, time.Minute),
		Latency:    lat,
		OnServed: func(_ context.Context, cand RouteCandidate) {
			servedID = cand.ModelID
		},
	})

	ctx, attr := WithRouteAttribution(context.Background())
	var out string
	if err := rp.Chat(ctx, []ChatMessage{{Role: RoleUser, Content: "hello"}}, func(d ChatDelta) error {
		out += d.Content
		return nil
	}); err != nil {
		t.Fatalf("Chat failover err = %v", err)
	}
	snap := attr.Snapshot()
	if out != "from backup" || !snap.FailoverUsed || snap.ModelID != 2 || snap.ModelName != "backup-claude" || snap.Provider != "anthropic" || snap.Attempts != 2 {
		t.Fatalf("unexpected attribution: out=%q snap=%+v", out, snap)
	}
	if servedID != 2 {
		t.Fatalf("servedID = %d, want 2", servedID)
	}
	if ms, ok := lat.ScoreMs("model:2"); !ok || ms <= 0 {
		t.Fatalf("expected latency score recorded for model:2, got ok=%v ms=%v", ok, ms)
	}
}

func TestResilientProviderEmbedWithUsageAndOverallTimeout(t *testing.T) {
	up := &stubUsageEmbedProvider{
		stubResilientProvider: &stubResilientProvider{
			name: "openai",
			embedUFn: func(_ context.Context, texts []string) ([][]float32, Usage, error) {
				return [][]float32{{1, 2}}, Usage{PromptTokens: 42, TotalTokens: 42}, nil
			},
		},
	}
	rp := NewResilientProvider([]RouteCandidate{{Key: "embed:1", ModelID: 9, ModelName: "text-embedding-3-small", Provider: up}}, ResilientConfig{
		Breakers: NewCircuitBreakerRegistry(3, time.Minute),
		Latency:  NewLatencyTracker(0.3),
	})
	ctx, attr := WithRouteAttribution(context.Background())
	vecs, usage, err := rp.EmbedWithUsage(ctx, []string{"test"})
	if err != nil {
		t.Fatalf("EmbedWithUsage err = %v", err)
	}
	if len(vecs) != 1 || usage.PromptTokens != 42 || usage.Estimated {
		t.Fatalf("unexpected embed result: vecs=%d usage=%+v", len(vecs), usage)
	}
	if attr.Snapshot().ModelID != 9 {
		t.Fatalf("attribution = %+v, want ModelID=9", attr.Snapshot())
	}

	slow := &stubResilientProvider{
		name: "openai",
		chatFn: func(ctx context.Context, _ []ChatMessage, _ func(ChatDelta) error) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}
	rpTimeout := NewResilientProvider([]RouteCandidate{{Key: "slow", Provider: slow}}, ResilientConfig{
		MaxRetries:     0,
		OverallTimeout: 30 * time.Millisecond,
		Breakers:       NewCircuitBreakerRegistry(3, time.Minute),
	})
	if err := rpTimeout.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "hi"}}, func(ChatDelta) error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
}
