package runtimeconfig

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	goredis "github.com/redis/go-redis/v9"
)

func setupBenchInvalidationHub(b *testing.B, channel string, subCount int) (func(context.Context, string), *atomic.Uint64) {
	b.Helper()

	prevClient := redisstore.Client
	prevStart := startRedisSubscriber

	client := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:0"})
	redisstore.Client = client

	var dispatchFn func(context.Context, string)
	startRedisSubscriber = func(_ context.Context, _ string, handler func(context.Context, string)) (*redisstore.StringSubscriber, error) {
		dispatchFn = handler
		return redisstore.NewStringSubscriber(func() error { return nil }), nil
	}

	var refreshed atomic.Uint64
	subs := make([]*redisstore.StringSubscriber, 0, subCount)
	ctx := context.Background()

	for i := range subCount {
		idx := i
		h := InvalidationHandler{
			Channel: channel,
			IsSupported: func(key string) bool {
				if key == "security.policy" {
					return true
				}
				return key == "email.notification" && idx%2 == 0
			},
			Refresh: func(context.Context, string) error {
				refreshed.Add(1)
				return nil
			},
		}
		sub, err := h.Start(ctx)
		if err != nil {
			b.Fatalf("start subscriber %d: %v", idx, err)
		}
		subs = append(subs, sub)
	}

	if dispatchFn == nil {
		b.Fatal("expected dispatch callback to be registered")
	}

	b.Cleanup(func() {
		for _, sub := range subs {
			_ = sub.Close()
		}
		startRedisSubscriber = prevStart
		redisstore.Client = prevClient
		_ = client.Close()
	})

	return dispatchFn, &refreshed
}

func BenchmarkInvalidationHubDispatch(b *testing.B) {
	for _, subCount := range []int{1, 6, 32} {
		b.Run(fmt.Sprintf("subs=%d", subCount), func(b *testing.B) {
			channel := fmt.Sprintf("bench:runtimeconfig:dispatch:%d", subCount)
			dispatch, refreshed := setupBenchInvalidationHub(b, channel, subCount)
			ctx := context.Background()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				dispatch(ctx, "security.policy")
			}
			b.StopTimer()

			if refreshed.Load() != uint64(b.N)*uint64(subCount) {
				b.Fatalf("refreshed = %d, want %d", refreshed.Load(), uint64(b.N)*uint64(subCount))
			}
		})
	}
}

func BenchmarkInvalidationHubDispatchFiltered(b *testing.B) {
	const subCount = 6
	dispatch, refreshed := setupBenchInvalidationHub(b, "bench:runtimeconfig:filtered", subCount)
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			dispatch(ctx, "email.notification")
		} else {
			dispatch(ctx, "unrelated.setting")
		}
	}
	b.StopTimer()

	if refreshed.Load() == 0 && b.N > 0 {
		b.Fatal("expected filtered refreshes to run")
	}
}

func BenchmarkInvalidationHubDispatchParallel(b *testing.B) {
	const subCount = 6
	dispatch, refreshed := setupBenchInvalidationHub(b, "bench:runtimeconfig:parallel", subCount)
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			dispatch(ctx, "security.policy")
		}
	})
	b.StopTimer()

	if refreshed.Load() != uint64(b.N)*uint64(subCount) {
		b.Fatalf("refreshed = %d, want %d", refreshed.Load(), uint64(b.N)*uint64(subCount))
	}
}
