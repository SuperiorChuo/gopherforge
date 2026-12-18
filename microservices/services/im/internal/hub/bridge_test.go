package hub

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// memBroker is a hermetic in-process PubSub broker implementing NATS exact & trailing-*
// subject matching for multi-replica unit and integration tests.
type memBroker struct {
	mu   sync.RWMutex
	next int
	subs map[int]memSub
}

type memSub struct {
	subject string
	handler func(subject string, data []byte)
}

func newMemBroker() *memBroker {
	return &memBroker{subs: make(map[int]memSub)}
}

func subjectMatch(pattern, subj string) bool {
	if pattern == subj {
		return true
	}
	if strings.HasSuffix(pattern, ".*") {
		prefix := strings.TrimSuffix(pattern, "*")
		if strings.HasPrefix(subj, prefix) {
			rest := strings.TrimPrefix(subj, prefix)
			return rest != "" && !strings.Contains(rest, ".")
		}
	}
	return false
}

func (b *memBroker) Publish(subject string, data []byte) error {
	cp := append([]byte(nil), data...)
	b.mu.RLock()
	matched := make([]func(string, []byte), 0)
	for _, s := range b.subs {
		if subjectMatch(s.subject, subject) {
			matched = append(matched, s.handler)
		}
	}
	b.mu.RUnlock()
	for _, h := range matched {
		h(subject, cp)
	}
	return nil
}

func (b *memBroker) Subscribe(subject string, handler func(subject string, data []byte)) (func() error, error) {
	b.mu.Lock()
	b.next++
	id := b.next
	b.subs[id] = memSub{subject: subject, handler: handler}
	b.mu.Unlock()
	return func() error {
		b.mu.Lock()
		delete(b.subs, id)
		b.mu.Unlock()
		return nil
	}, nil
}

func (b *memBroker) Close() {}

func TestBridgeInterestBasedSubscriptionsAndCleanup(t *testing.T) {
	broker := newMemBroker()
	hubA, agentA := New(), NewAgentHub()
	hubB, agentB := New(), NewAgentHub()

	brA, err := NewBridge(broker, hubA, agentA, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer brA.Close()
	brB, err := NewBridge(broker, hubB, agentB, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer brB.Close()

	if brA.ActiveConvSubscriptions() != 0 || brB.ActiveConvSubscriptions() != 0 {
		t.Fatalf("expected 0 initial conv subscriptions, got A=%d B=%d",
			brA.ActiveConvSubscriptions(), brB.ActiveConvSubscriptions())
	}

	// Subscribe 2 clients on Replica A to conv-1 -> exactly 1 broker subscription on A, 0 on B.
	ch1 := hubA.Subscribe("conv-1")
	ch2 := hubA.Subscribe("conv-1")
	if brA.ActiveConvSubscriptions() != 1 {
		t.Fatalf("expected 1 conv sub on A, got %d", brA.ActiveConvSubscriptions())
	}
	if brB.ActiveConvSubscriptions() != 0 {
		t.Fatalf("expected 0 conv subs on B, got %d", brB.ActiveConvSubscriptions())
	}

	// Publish on Replica B -> both clients on Replica A receive it.
	hubB.Publish("conv-1", map[string]string{"type": "message.new", "hello": "world"})
	for idx, ch := range []chan []byte{ch1, ch2} {
		select {
		case got := <-ch:
			if !strings.Contains(string(got), "world") {
				t.Fatalf("client %d unexpected payload: %s", idx, got)
			}
		case <-time.After(time.Second):
			t.Fatalf("client %d timed out waiting for cross-replica publish", idx)
		}
	}

	// Unsubscribe first client -> broker sub must remain active.
	hubA.Unsubscribe("conv-1", ch1)
	if brA.ActiveConvSubscriptions() != 1 {
		t.Fatalf("expected conv sub to stay active while 1 client remains, got %d", brA.ActiveConvSubscriptions())
	}
	// Unsubscribe last client -> broker sub must be cleaned up (1->0).
	hubA.Unsubscribe("conv-1", ch2)
	if brA.ActiveConvSubscriptions() != 0 {
		t.Fatalf("expected 0 conv subs after last client left, got %d", brA.ActiveConvSubscriptions())
	}
}

func TestBridgeDirectedAgentRoutingAndInternalIsolation(t *testing.T) {
	broker := newMemBroker()
	hubA, agentA := New(), NewAgentHub()
	hubB, agentB := New(), NewAgentHub()

	brA, err := NewBridge(broker, hubA, agentA, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer brA.Close()
	brB, err := NewBridge(broker, hubB, agentB, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer brB.Close()

	// Agent 10 (skill group 5) on Replica A
	ch10, unsub10 := agentA.SubscribeAgent(AgentSubSpec{TenantID: 1, AgentUserID: 10, SkillGroupIDs: []uint64{5}}, nil)
	defer unsub10()
	// Agent 20 (skill group 6) on Replica B
	ch20, unsub20 := agentB.SubscribeAgent(AgentSubSpec{TenantID: 1, AgentUserID: 20, SkillGroupIDs: []uint64{6}}, nil)
	defer unsub20()
	// Supervisor 99 on Replica B
	chSup, unsubSup := agentB.SubscribeAgent(AgentSubSpec{TenantID: 1, AgentUserID: 99, Supervisor: true}, nil)
	defer unsubSup()

	// Directed publish to Agent 10 + Supervisor from Replica B.
	agentB.PublishScopes([]string{AgentScope(1, 10), SupervisorScope(1)}, map[string]string{"evt": "for-agent-10"})
	for name, ch := range map[string]chan []byte{"agent10": ch10, "sup99": chSup} {
		select {
		case got := <-ch:
			if !strings.Contains(string(got), "for-agent-10") {
				t.Fatalf("%s unexpected payload: %s", name, got)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s did not receive directed event", name)
		}
	}
	select {
	case leak := <-ch20:
		t.Fatalf("unrelated agent 20 received leaked directed event: %s", leak)
	case <-time.After(80 * time.Millisecond):
	}

	// Queue publish to SkillGroup 5 -> Agent 10 receives, Agent 20 does NOT.
	agentB.PublishToQueue(1, 5, map[string]string{"evt": "queue-sg5"})
	select {
	case got := <-ch10:
		if !strings.Contains(string(got), "queue-sg5") {
			t.Fatalf("agent10 unexpected queue payload: %s", got)
		}
	case <-time.After(time.Second):
		t.Fatal("agent10 did not receive skill group 5 queue event")
	}
	select {
	case leak := <-ch20:
		t.Fatalf("agent 20 (sg6) received sg5 queue event: %s", leak)
	case <-time.After(80 * time.Millisecond):
	}

	// Internal conversation channel isolation: visitor on Hub("conv-z") MUST NOT receive PublishInternal("conv-z").
	visCh := hubA.Subscribe("conv-z")
	defer hubA.Unsubscribe("conv-z", visCh)
	agentIntCh := hubB.SubscribeInternalWithSlow("conv-z", nil)
	defer hubB.UnsubscribeInternal("conv-z", agentIntCh)

	hubA.PublishInternal("conv-z", map[string]string{"secret": "whisper-only"})
	select {
	case got := <-agentIntCh:
		if !strings.Contains(string(got), "whisper-only") {
			t.Fatalf("internal watcher unexpected payload: %s", got)
		}
	case <-time.After(time.Second):
		t.Fatal("internal watcher did not receive cross-replica internal event")
	}
	select {
	case leak := <-visCh:
		t.Fatalf("visitor leaked internal whisper event: %s", leak)
	case <-time.After(80 * time.Millisecond):
	}
}

func TestBridgeCrossReplicaBotCancel(t *testing.T) {
	broker := newMemBroker()
	gotCh := make(chan struct {
		convID uint64
		token  string
	}, 2)

	brA, err := NewBridge(broker, New(), NewAgentHub(), func(convID uint64, token string) {
		gotCh <- struct {
			convID uint64
			token  string
		}{convID, token}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer brA.Close()

	brB, err := NewBridge(broker, New(), NewAgentHub(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer brB.Close()

	if err := brB.PublishBotCancel(777, "tok-newer"); err != nil {
		t.Fatalf("PublishBotCancel error = %v", err)
	}
	select {
	case ev := <-gotCh:
		if ev.convID != 777 || ev.token != "tok-newer" {
			t.Fatalf("unexpected bot cancel event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("replica A did not receive cross-replica bot cancel")
	}
}
