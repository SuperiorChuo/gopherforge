package agentcore

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

type streamingFakeModel struct {
	chunks []string
}

func (m *streamingFakeModel) Validate(context.Context, uint64, bool) error { return nil }

func (m *streamingFakeModel) Complete(context.Context, ModelRequest) (ModelResponse, error) {
	return ModelResponse{Content: strings.Join(m.chunks, ""), StopReason: "stop"}, nil
}

func (m *streamingFakeModel) CompleteStream(_ context.Context, _ ModelRequest, onDelta func(string)) (ModelResponse, error) {
	for _, chunk := range m.chunks {
		if onDelta != nil {
			onDelta(chunk)
		}
	}
	return ModelResponse{Content: strings.Join(m.chunks, ""), StopReason: "stop"}, nil
}

func TestWorkerStreamsDeltasThroughRunStreamHub(t *testing.T) {
	repo := newTestRepository(t)
	models := &streamingFakeModel{chunks: []string{"流式", "增量", "输出"}}
	tools := NewToolRegistry()
	hub := NewRunStreamHub()
	svc := NewService(repo, models, tools)
	svc.SetStreamHub(hub)
	worker := NewWorker(repo, models, tools, WorkerConfig{
		ID:            "worker-stream",
		LeaseDuration: time.Minute,
		StreamHub:     hub,
	})

	ctx := tenant.WithContext(context.Background(), 21)
	def, err := svc.CreateDefinition(ctx, 3, CreateDefinitionInput{AgentKey: "stream_bot", Name: "Stream Bot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishVersion(ctx, def.ID, 3, PublishVersionInput{
		Instructions: "stream reply", ModelID: 1, MaxSteps: 4, TimeoutSeconds: 60,
	}); err != nil {
		t.Fatal(err)
	}
	created, err := svc.CreateRun(ctx, def.ID, 3, CreateRunInput{Input: "hello", IdempotencyKey: "stream-1"})
	if err != nil {
		t.Fatal(err)
	}

	ch, unsub := hub.Subscribe(21, created.Run.ID)
	defer unsub()
	if hub.activeSubscriptions() != 1 {
		t.Fatalf("activeSubscriptions = %d, want 1", hub.activeSubscriptions())
	}

	var mu sync.Mutex
	var deltas []string
	var notifies int
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case frame := <-ch:
				mu.Lock()
				if frame.Kind == StreamFrameDelta {
					deltas = append(deltas, frame.Delta)
				} else if frame.Kind == StreamFrameNotify {
					notifies++
				}
				mu.Unlock()
			case <-time.After(150 * time.Millisecond):
				return
			}
		}
	}()

	if worked, err := worker.RunOnce(context.Background()); err != nil || !worked {
		t.Fatalf("worker RunOnce worked=%v err=%v", worked, err)
	}
	<-done

	mu.Lock()
	gotDeltas := strings.Join(deltas, "|")
	gotNotifies := notifies
	mu.Unlock()

	if gotDeltas != "流式|增量|输出" {
		t.Fatalf("deltas = %q, want %q", gotDeltas, "流式|增量|输出")
	}
	if gotNotifies == 0 {
		t.Fatal("expected at least one wakeup notify frame")
	}

	unsub()
	if hub.activeSubscriptions() != 0 {
		t.Fatalf("activeSubscriptions after unsub = %d, want 0", hub.activeSubscriptions())
	}
}
