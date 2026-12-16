package agentcore

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func BenchmarkRunStreamHubPublishDelta(b *testing.B) {
	for _, subCount := range []int{1, 8, 32} {
		b.Run(fmt.Sprintf("subs=%d", subCount), func(b *testing.B) {
			hub := NewRunStreamHub()
			stop := make(chan struct{})
			unsubs := make([]func(), 0, subCount)
			var wg sync.WaitGroup
			var received atomic.Uint64

			for range subCount {
				ch, unsub := hub.Subscribe(1, 1001)
				unsubs = append(unsubs, unsub)
				wg.Add(1)
				go func(frames <-chan RunStreamFrame) {
					defer wg.Done()
					for {
						select {
						case <-stop:
							return
						case <-frames:
							received.Add(1)
						}
					}
				}(ch)
			}

			b.Cleanup(func() {
				close(stop)
				for _, unsub := range unsubs {
					unsub()
				}
				wg.Wait()
			})

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				hub.PublishDelta(1, 1001, 1, "token-chunk")
			}
			b.StopTimer()

			if received.Load() == 0 && b.N > 0 {
				// Subscribers drain asynchronously; at least verify hub remained active.
				if hub.ActiveSubscriptions() != subCount {
					b.Fatalf("ActiveSubscriptions = %d, want %d", hub.ActiveSubscriptions(), subCount)
				}
			}
		})
	}
}

func BenchmarkRunStreamHubPublishDeltaSaturatedDrop(b *testing.B) {
	const subCount = 16
	hub := NewRunStreamHub()
	unsubs := make([]func(), 0, subCount)
	for range subCount {
		_, unsub := hub.Subscribe(1, 2002)
		unsubs = append(unsubs, unsub)
	}
	b.Cleanup(func() {
		for _, unsub := range unsubs {
			unsub()
		}
	})

	// Pre-fill all subscriber channel buffers so every publish exercises the non-blocking drop path.
	for range 128 {
		hub.PublishDelta(1, 2002, 1, "warmup")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hub.PublishDelta(1, 2002, 1, "token-drop-nonblocking")
	}
}

func BenchmarkRunStreamHubConcurrentFanOut(b *testing.B) {
	const (
		runCount       = 8
		subsPerRun     = 4
		benchTenantID  = uint(7)
	)
	hub := NewRunStreamHub()
	stop := make(chan struct{})
	unsubs := make([]func(), 0, runCount*subsPerRun)
	var wg sync.WaitGroup

	for r := uint64(1); r <= runCount; r++ {
		for range subsPerRun {
			ch, unsub := hub.Subscribe(benchTenantID, r)
			unsubs = append(unsubs, unsub)
			wg.Add(1)
			go func(frames <-chan RunStreamFrame) {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					case <-frames:
					}
				}
			}(ch)
		}
	}

	b.Cleanup(func() {
		close(stop)
		for _, unsub := range unsubs {
			unsub()
		}
		wg.Wait()
	})

	var seq atomic.Uint64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := seq.Add(1)
			runID := (n % runCount) + 1
			if n%8 == 0 {
				hub.NotifyEvent(benchTenantID, runID, EventStepCompleted)
			} else {
				hub.PublishDelta(benchTenantID, runID, int(n%4)+1, "delta")
			}
		}
	})
}
