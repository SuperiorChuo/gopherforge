package runtimeconfig

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	goredis "github.com/redis/go-redis/v9"
)

func setupInvalidationTestRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()

	store, err := miniredis.Run()
	if err != nil {
		t.Fatalf("start miniredis: %v", err)
	}
	previousClient := redisstore.Client
	redisstore.Client = goredis.NewClient(&goredis.Options{Addr: store.Addr()})
	t.Cleanup(func() {
		_ = redisstore.Client.Close()
		redisstore.Client = previousClient
		store.Close()
	})
	return store
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for !cond() {
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", desc)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestInvalidationHandlerPublishesOnlySupportedKeys(t *testing.T) {
	setupInvalidationTestRedis(t)

	var calls atomic.Int32
	handler := InvalidationHandler{
		IsSupported: func(key string) bool { return key == "security.policy" },
		Refresh: func(context.Context, string) error {
			calls.Add(1)
			return nil
		},
	}
	subscriber, err := handler.Start(context.Background())
	if err != nil {
		t.Fatalf("start handler: %v", err)
	}
	defer func() { _ = subscriber.Close() }()

	if err := handler.Publish(context.Background(), "unknown"); err != nil {
		t.Fatalf("unsupported publish: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("unsupported key refresh calls = %d, want 0", got)
	}
}

func TestInvalidationHandlerStartsAndRefreshesSupportedPayload(t *testing.T) {
	setupInvalidationTestRedis(t)

	var calls atomic.Int32
	handler := InvalidationHandler{
		IsSupported: func(key string) bool { return key == "security.policy" },
		Refresh: func(_ context.Context, key string) error {
			if key != "security.policy" {
				t.Errorf("refresh key = %q, want security.policy", key)
			}
			calls.Add(1)
			return nil
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	subscriber, err := handler.Start(ctx)
	if err != nil {
		t.Fatalf("start handler: %v", err)
	}
	defer func() { _ = subscriber.Close() }()

	if err := handler.Publish(ctx, "security.policy"); err != nil {
		t.Fatalf("publish supported key: %v", err)
	}
	waitUntil(t, time.Second, "supported payload refresh", func() bool {
		return calls.Load() == 1
	})

	if err := handler.Publish(ctx, "unknown"); err != nil {
		t.Fatalf("publish unsupported key: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("refresh calls = %d, want 1", got)
	}
}

func TestInvalidationHandlerFailsClosedWithoutKeyFilter(t *testing.T) {
	setupInvalidationTestRedis(t)

	handler := InvalidationHandler{}
	if err := handler.Publish(context.Background(), "security.policy"); err != nil {
		t.Fatalf("nil filter publish: %v", err)
	}
}

func TestInvalidationHandlerDeduplicatesSharedSubscriptionAcrossModules(t *testing.T) {
	setupInvalidationTestRedis(t)

	var startCalls atomic.Int32
	origStart := startRedisSubscriber
	startRedisSubscriber = func(ctx context.Context, channel string, handler func(context.Context, string)) (*redisstore.StringSubscriber, error) {
		startCalls.Add(1)
		return origStart(ctx, channel, handler)
	}
	t.Cleanup(func() {
		startRedisSubscriber = origStart
	})

	const moduleCount = 6
	var (
		securityHits [moduleCount]atomic.Int32
		emailHits    [moduleCount]atomic.Int32
		cancels      = make([]context.CancelFunc, moduleCount)
		subs         = make([]*redisstore.StringSubscriber, moduleCount)
		startErrs    = make([]error, moduleCount)
		wg           sync.WaitGroup
	)

	// Start all 6 module listeners concurrently to exercise race-free dedup.
	startGate := make(chan struct{})
	for i := range moduleCount {
		idx := i
		ctx, cancel := context.WithCancel(context.Background())
		cancels[idx] = cancel
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startGate
			h := InvalidationHandler{
				IsSupported: func(key string) bool {
					if key == "security.policy" {
						return true
					}
					return key == "email.notification" && idx < 2
				},
				Refresh: func(_ context.Context, key string) error {
					switch key {
					case "security.policy":
						securityHits[idx].Add(1)
					case "email.notification":
						emailHits[idx].Add(1)
					}
					return nil
				},
			}
			subs[idx], startErrs[idx] = h.Start(ctx)
		}()
	}
	close(startGate)
	wg.Wait()

	for i, err := range startErrs {
		if err != nil {
			t.Fatalf("module %d Start() error = %v", i, err)
		}
		defer func(sub *redisstore.StringSubscriber) { _ = sub.Close() }(subs[i])
	}

	if got := startCalls.Load(); got != 1 {
		t.Fatalf("underlying StartSubscriber calls = %d, want 1", got)
	}
	numSub, err := redisstore.Client.PubSubNumSub(context.Background(), InvalidationChannel).Result()
	if err != nil {
		t.Fatalf("PUBSUB NUMSUB: %v", err)
	}
	if got := numSub[InvalidationChannel]; got != 1 {
		t.Fatalf("redis PUBSUB NUMSUB = %d, want 1", got)
	}

	if err := redisstore.PublishString(context.Background(), InvalidationChannel, "security.policy"); err != nil {
		t.Fatalf("publish security.policy: %v", err)
	}
	waitUntil(t, time.Second, "all 6 modules receive security.policy", func() bool {
		for i := range moduleCount {
			if securityHits[i].Load() < 1 {
				return false
			}
		}
		return true
	})

	if err := redisstore.PublishString(context.Background(), InvalidationChannel, "email.notification"); err != nil {
		t.Fatalf("publish email.notification: %v", err)
	}
	waitUntil(t, time.Second, "2 modules receive email.notification", func() bool {
		return emailHits[0].Load() == 1 && emailHits[1].Load() == 1
	})
	for i := 2; i < moduleCount; i++ {
		if got := emailHits[i].Load(); got != 0 {
			t.Fatalf("module %d received unsupported email.notification %d times", i, got)
		}
	}

	// Cancel 5 of 6 subscriber contexts: the shared Redis subscription must remain
	// active and keep notifying the remaining live subscriber.
	for i := range moduleCount - 1 {
		cancels[i]()
	}
	waitUntil(t, time.Second, "first 5 subscribers detached", func() bool {
		invalidationHubs.mu.Lock()
		hub := invalidationHubs.hubs[invalidationHubKey{client: redisstore.Client, channel: InvalidationChannel}]
		invalidationHubs.mu.Unlock()
		if hub == nil {
			return false
		}
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.subs) == 1
	})

	if err := redisstore.PublishString(context.Background(), InvalidationChannel, "security.policy"); err != nil {
		t.Fatalf("publish second security.policy: %v", err)
	}
	waitUntil(t, time.Second, "last surviving module receives second security.policy", func() bool {
		return securityHits[moduleCount-1].Load() == 2
	})
	for i := range moduleCount - 1 {
		if got := securityHits[i].Load(); got != 1 {
			t.Fatalf("canceled module %d hit count = %d, want 1", i, got)
		}
	}

	// Cancel the last subscriber context without calling Close(): hub must tear
	// down and close the single Redis Pub/Sub connection automatically.
	cancels[moduleCount-1]()
	waitUntil(t, time.Second, "hub teardown after last context cancel", func() bool {
		if invalidationHubs.activeCount() != 0 {
			return false
		}
		counts, err := redisstore.Client.PubSubNumSub(context.Background(), InvalidationChannel).Result()
		return err == nil && counts[InvalidationChannel] == 0
	})

	// A subsequent Start after teardown must cleanly open a new shared subscription.
	var reopenedHits atomic.Int32
	reopenCtx, reopenCancel := context.WithCancel(context.Background())
	defer reopenCancel()
	reopened, err := (InvalidationHandler{
		IsSupported: func(key string) bool { return key == "security.policy" },
		Refresh: func(context.Context, string) error {
			reopenedHits.Add(1)
			return nil
		},
	}).Start(reopenCtx)
	if err != nil {
		t.Fatalf("reopened Start() error = %v", err)
	}
	defer func() { _ = reopened.Close() }()

	if got := startCalls.Load(); got != 2 {
		t.Fatalf("underlying StartSubscriber calls after reopen = %d, want 2", got)
	}
	if err := redisstore.PublishString(context.Background(), InvalidationChannel, "security.policy"); err != nil {
		t.Fatalf("publish after reopen: %v", err)
	}
	waitUntil(t, time.Second, "reopened subscriber receives message", func() bool {
		return reopenedHits.Load() == 1
	})
}

func TestInvalidationHandlerCloseDetachesOnlyClosedSubscriber(t *testing.T) {
	setupInvalidationTestRedis(t)

	var hitsA, hitsB atomic.Int32
	subA, err := (InvalidationHandler{
		IsSupported: func(key string) bool { return key == "k" },
		Refresh: func(context.Context, string) error {
			hitsA.Add(1)
			return nil
		},
	}).Start(context.Background())
	if err != nil {
		t.Fatalf("start A: %v", err)
	}
	subB, err := (InvalidationHandler{
		IsSupported: func(key string) bool { return key == "k" },
		Refresh: func(context.Context, string) error {
			hitsB.Add(1)
			return nil
		},
	}).Start(context.Background())
	if err != nil {
		t.Fatalf("start B: %v", err)
	}

	if err := subA.Close(); err != nil {
		t.Fatalf("close A: %v", err)
	}
	// Closing A twice must remain idempotent.
	if err := subA.Close(); err != nil {
		t.Fatalf("second close A: %v", err)
	}

	if err := redisstore.PublishString(context.Background(), InvalidationChannel, "k"); err != nil {
		t.Fatalf("publish k: %v", err)
	}
	waitUntil(t, time.Second, "subscriber B receives k after A closed", func() bool {
		return hitsB.Load() == 1
	})
	if got := hitsA.Load(); got != 0 {
		t.Fatalf("closed subscriber A hits = %d, want 0", got)
	}

	if err := subB.Close(); err != nil {
		t.Fatalf("close B: %v", err)
	}
	if got := invalidationHubs.activeCount(); got != 0 {
		t.Fatalf("active hubs after closing last subscriber = %d, want 0", got)
	}
}

func TestInvalidationHandlerSeparatesDistinctChannelsAndHandlesErrors(t *testing.T) {
	store := setupInvalidationTestRedis(t)

	// Already-canceled context fails fast without registering a hub.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (InvalidationHandler{}).Start(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ctx Start() err = %v, want context.Canceled", err)
	}

	// Distinct channels on the same client keep distinct subscriptions.
	sub1, err := (InvalidationHandler{Channel: "chan-one"}).Start(context.Background())
	if err != nil {
		t.Fatalf("start chan-one: %v", err)
	}
	sub2, err := (InvalidationHandler{Channel: "chan-two"}).Start(context.Background())
	if err != nil {
		t.Fatalf("start chan-two: %v", err)
	}
	if got := invalidationHubs.activeCount(); got != 2 {
		t.Fatalf("active hubs for 2 distinct channels = %d, want 2", got)
	}
	_ = sub1.Close()
	_ = sub2.Close()
	if got := invalidationHubs.activeCount(); got != 0 {
		t.Fatalf("active hubs after close = %d, want 0", got)
	}

	// Distinct Redis client instances on the same channel keep distinct hubs.
	firstClient := redisstore.Client
	secondClient := goredis.NewClient(&goredis.Options{Addr: store.Addr()})
	t.Cleanup(func() { _ = secondClient.Close() })

	subClientA, err := (InvalidationHandler{}).Start(context.Background())
	if err != nil {
		t.Fatalf("start on first client: %v", err)
	}
	redisstore.Client = secondClient
	subClientB, err := (InvalidationHandler{}).Start(context.Background())
	redisstore.Client = firstClient
	if err != nil {
		_ = subClientA.Close()
		t.Fatalf("start on second client: %v", err)
	}
	if got := invalidationHubs.activeCount(); got != 2 {
		t.Fatalf("active hubs for 2 distinct clients = %d, want 2", got)
	}
	_ = subClientA.Close()
	_ = subClientB.Close()
	if got := invalidationHubs.activeCount(); got != 0 {
		t.Fatalf("active hubs after closing distinct clients = %d, want 0", got)
	}

	// Failed StartSubscriber removes failed hub entry so subsequent recovery works.
	wantErr := errors.New("subscribe failed")
	origStart := startRedisSubscriber
	var failOnce atomic.Bool
	failOnce.Store(true)
	startRedisSubscriber = func(ctx context.Context, channel string, handler func(context.Context, string)) (*redisstore.StringSubscriber, error) {
		if failOnce.Swap(false) {
			return nil, wantErr
		}
		return origStart(ctx, channel, handler)
	}
	t.Cleanup(func() {
		startRedisSubscriber = origStart
	})

	if _, err := (InvalidationHandler{}).Start(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("first Start() err = %v, want %v", err, wantErr)
	}
	if got := invalidationHubs.activeCount(); got != 0 {
		t.Fatalf("active hubs after failed Start() = %d, want 0", got)
	}

	recovered, err := (InvalidationHandler{}).Start(context.Background())
	if err != nil {
		t.Fatalf("recovered Start() err = %v", err)
	}
	_ = recovered.Close()

	// Nil Redis client returns an error cleanly.
	savedClient := redisstore.Client
	redisstore.Client = nil
	t.Cleanup(func() {
		redisstore.Client = savedClient
		_ = store
	})
	if _, err := (InvalidationHandler{}).Start(context.Background()); err == nil {
		t.Fatal("expected error when redis client is nil")
	}
}
