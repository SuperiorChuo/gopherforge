package cluster

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/esl"
)

func TestNewPoolSingleNodeBackwardCompatibility(t *testing.T) {
	primary := esl.New("freeswitch", "8021", "test-secret")
	pool := NewPool(PoolConfig{
		DefaultESLHost: "freeswitch",
		DefaultESLPort: 8021,
		ESLPassword:    "test-secret",
		FSNodesRaw:     "",
		PrimaryClient:  primary,
	})

	nodes := pool.ListNodes()
	if len(nodes) != 1 {
		t.Fatalf("len(nodes) = %d, want 1", len(nodes))
	}
	n := nodes[0]
	if n.Name != DefaultNodeName || n.ESLHost != "freeswitch" || n.ESLPort != 8021 || n.SIPURI != "sip:freeswitch:5060" {
		t.Fatalf("unexpected default primary node: %+v", n)
	}
	if n.Status != StatusActive || !n.Healthy || n.Weight != DefaultWeight || n.MaxCalls != DefaultMaxCalls {
		t.Fatalf("unexpected default node state: %+v", n)
	}
	gotClient, err := pool.ClientForNode(DefaultNodeName)
	if err != nil || gotClient != primary {
		t.Fatalf("ClientForNode(%q) = (%v, %v), want primary client", DefaultNodeName, gotClient, err)
	}
}

func TestNewPoolParsesMultiNodeEnvSpec(t *testing.T) {
	pool := NewPool(PoolConfig{
		DefaultESLHost: "freeswitch-node-1",
		DefaultESLPort: 8021,
		ESLPassword:    "test-secret",
		FSNodesRaw:     "fs-node-1@freeswitch-node-1:8021, fs-node-2@freeswitch-node-2:8022",
	})

	nodes := pool.ListNodes()
	if len(nodes) != 2 {
		t.Fatalf("len(nodes) = %d, want 2", len(nodes))
	}
	if nodes[0].Name != "fs-node-1" || nodes[0].ESLHost != "freeswitch-node-1" || nodes[0].ESLPort != 8021 || nodes[0].SIPURI != "sip:freeswitch-node-1:5060" {
		t.Errorf("node[0] = %+v", nodes[0])
	}
	if nodes[1].Name != "fs-node-2" || nodes[1].ESLHost != "freeswitch-node-2" || nodes[1].ESLPort != 8022 || nodes[1].SIPURI != "sip:freeswitch-node-2:5060" {
		t.Errorf("node[1] = %+v", nodes[1])
	}
}

func TestSelectNodeWeightedLeastLoadAndExhaustion(t *testing.T) {
	pool := NewPool(PoolConfig{
		ESLPassword: "test-secret",
		FSNodesRaw:  "fs-node-1@fs1.local:8021,fs-node-2@fs2.local:8021",
	})
	// Configure weights: node-1 weight=100 (active_calls=10 -> ratio 0.10),
	// node-2 weight=200 (active_calls=15 -> ratio 0.075).
	if _, err := pool.UpsertNode(ClusterNode{
		Name: "fs-node-1", ESLHost: "fs1.local", ESLPort: 8021,
		Weight: 100, ActiveCalls: 10, MaxCalls: 300, Status: StatusActive, Healthy: true,
	}); err != nil {
		t.Fatalf("upsert node-1: %v", err)
	}
	if _, err := pool.UpsertNode(ClusterNode{
		Name: "fs-node-2", ESLHost: "fs2.local", ESLPort: 8021,
		Weight: 200, ActiveCalls: 15, MaxCalls: 300, Status: StatusActive, Healthy: true,
	}); err != nil {
		t.Fatalf("upsert node-2: %v", err)
	}

	picked, err := pool.SelectNode()
	if err != nil {
		t.Fatalf("SelectNode: %v", err)
	}
	if picked.Name != "fs-node-2" {
		t.Fatalf("picked = %q, want fs-node-2 (15/200 < 10/100)", picked.Name)
	}

	// Push node-2 to 25 calls (25/200 = 0.125 > 10/100 = 0.10) -> should select fs-node-1.
	if err := pool.UpdateHeartbeat("fs-node-2", true, 25, "core-2", time.Now()); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	picked, err = pool.SelectNode()
	if err != nil || picked.Name != "fs-node-1" {
		t.Fatalf("picked = (%+v, %v), want fs-node-1", picked, err)
	}

	// Drain fs-node-1 -> must select fs-node-2.
	if _, err := pool.SetDrain("fs-node-1", true); err != nil {
		t.Fatalf("SetDrain: %v", err)
	}
	picked, err = pool.SelectNode()
	if err != nil || picked.Name != "fs-node-2" {
		t.Fatalf("after drain picked = (%+v, %v), want fs-node-2", picked, err)
	}

	// Fill fs-node-2 to MaxCalls -> SelectNode returns ErrNoAvailableNode.
	if err := pool.UpdateHeartbeat("fs-node-2", true, 300, "core-2", time.Now()); err != nil {
		t.Fatalf("heartbeat full: %v", err)
	}
	if _, err := pool.SelectNode(); !errors.Is(err, ErrNoAvailableNode) {
		t.Fatalf("SelectNode when all draining/full err = %v, want ErrNoAvailableNode", err)
	}

	// Resume fs-node-1 but mark unhealthy -> still ErrNoAvailableNode.
	if _, err := pool.SetDrain("fs-node-1", false); err != nil {
		t.Fatalf("resume node-1: %v", err)
	}
	if err := pool.UpdateHeartbeat("fs-node-1", false, 0, "core-1", time.Now()); err != nil {
		t.Fatalf("unhealthy node-1: %v", err)
	}
	if _, err := pool.SelectNode(); !errors.Is(err, ErrNoAvailableNode) {
		t.Fatalf("SelectNode when unhealthy err = %v, want ErrNoAvailableNode", err)
	}
}

func TestCallBindingCapacityGuardAndHangupCleanup(t *testing.T) {
	pool := NewPool(PoolConfig{
		ESLPassword:     "test-secret",
		FSNodesRaw:      "fs-node-1@fs1.local:8021,fs-node-2@fs2.local:8021",
		MaxCallBindings: 2,
	})

	if err := pool.BindCall("call-1", "fs-node-1"); err != nil {
		t.Fatalf("bind call-1: %v", err)
	}
	if err := pool.BindCall("call-2", "fs-node-2"); err != nil {
		t.Fatalf("bind call-2: %v", err)
	}
	// Capacity guard: 3rd distinct call rejected.
	if err := pool.BindCall("call-3", "fs-node-1"); !errors.Is(err, ErrCallBindingsFull) {
		t.Fatalf("3rd bind err = %v, want ErrCallBindingsFull", err)
	}
	// Re-binding existing call updates affinity cleanly even at capacity.
	if err := pool.BindCall("call-1", "fs-node-2"); err != nil {
		t.Fatalf("rebind call-1: %v", err)
	}
	if got, ok := pool.NodeForCall("call-1"); !ok || got != "fs-node-2" {
		t.Fatalf("NodeForCall(call-1) = (%q, %v), want (fs-node-2, true)", got, ok)
	}
	n1, _ := pool.GetNode("fs-node-1")
	n2, _ := pool.GetNode("fs-node-2")
	if n1.ActiveCalls != 0 || n2.ActiveCalls != 2 {
		t.Fatalf("active calls after rebind = (%d, %d), want (0, 2)", n1.ActiveCalls, n2.ActiveCalls)
	}

	// Cleanup on hangup frees capacity and decrements node active calls.
	if !pool.UnbindCall("call-1") {
		t.Fatal("expected UnbindCall(call-1) = true")
	}
	if pool.UnbindCall("call-1") {
		t.Fatal("expected second UnbindCall(call-1) = false")
	}
	if _, ok := pool.NodeForCall("call-1"); ok {
		t.Fatal("call-1 should no longer be bound")
	}
	if err := pool.BindCall("call-3", "fs-node-1"); err != nil {
		t.Fatalf("bind call-3 after cleanup: %v", err)
	}
	if pool.BoundCallCount() != 2 {
		t.Fatalf("BoundCallCount = %d, want 2", pool.BoundCallCount())
	}

	// Reconcile drops orphaned call bindings not in active set.
	dropped := pool.ReconcileNodeCalls("fs-node-2", map[string]bool{})
	if dropped != 1 {
		t.Fatalf("ReconcileNodeCalls dropped = %d, want 1", dropped)
	}
	if pool.BoundCallCount() != 1 {
		t.Fatalf("BoundCallCount after reconcile = %d, want 1", pool.BoundCallCount())
	}
}

func TestSetDrainNotFoundAndRenderDispatcherList(t *testing.T) {
	pool := NewPool(PoolConfig{
		ESLPassword: "test-secret",
		FSNodesRaw:  "fs-node-1@freeswitch-node-1:8021,fs-node-2@freeswitch-node-2:8021",
	})
	if _, err := pool.UpsertNode(ClusterNode{
		Name: "fs-node-1", ESLHost: "freeswitch-node-1", ESLPort: 8021,
		SIPURI: "sip:freeswitch-node-1:5060", Weight: 50, MaxCalls: 300, Status: StatusActive, Healthy: true,
	}); err != nil {
		t.Fatalf("upsert 1: %v", err)
	}
	if _, err := pool.UpsertNode(ClusterNode{
		Name: "fs-node-2", ESLHost: "freeswitch-node-2", ESLPort: 8021,
		SIPURI: "sip:freeswitch-node-2:5060", Weight: 50, MaxCalls: 300, Status: StatusActive, Healthy: true,
	}); err != nil {
		t.Fatalf("upsert 2: %v", err)
	}
	if _, err := pool.UpsertNode(ClusterNode{
		Name: "fs-node-3", ESLHost: "freeswitch-node-3", ESLPort: 8021,
		SIPURI: "sip:freeswitch-node-3:5060", Weight: 50, MaxCalls: 300, Status: StatusOffline, Healthy: false,
	}); err != nil {
		t.Fatalf("upsert 3: %v", err)
	}

	if _, err := pool.SetDrain("missing-node", true); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("SetDrain missing err = %v, want ErrNodeNotFound", err)
	}

	disp := pool.RenderDispatcherList()
	if !strings.Contains(disp, "1 sip:freeswitch-node-1:5060 0 0 weight=50;maxload=300\n") ||
		!strings.Contains(disp, "1 sip:freeswitch-node-2:5060 0 0 weight=50;maxload=300\n") {
		t.Fatalf("unexpected initial dispatcher:\n%s", disp)
	}
	if strings.Contains(disp, "freeswitch-node-3") {
		t.Fatalf("offline node-3 must not appear in dispatcher:\n%s", disp)
	}

	// Drain fs-node-1 -> excluded from dispatcher list.
	if _, err := pool.SetDrain("fs-node-1", true); err != nil {
		t.Fatalf("drain fs-node-1: %v", err)
	}
	drainedDisp := pool.RenderDispatcherList()
	if strings.Contains(drainedDisp, "freeswitch-node-1") {
		t.Fatalf("drained node-1 must be excluded from dispatcher:\n%s", drainedDisp)
	}
	if !strings.Contains(drainedDisp, "1 sip:freeswitch-node-2:5060 0 0 weight=50;maxload=300\n") {
		t.Fatalf("active node-2 must remain in dispatcher:\n%s", drainedDisp)
	}

	// Metrics snapshot reflects 1 active, 1 draining, 1 offline, capacity=300.
	snap := pool.MetricsSnapshot()
	if snap.ActiveNodes != 1 || snap.DrainingNodes != 1 || snap.OfflineNodes != 1 || snap.TotalCapacity != 300 {
		t.Fatalf("unexpected metrics snapshot: %+v", snap)
	}

	// Resume fs-node-1 -> restored in dispatcher list.
	if _, err := pool.SetDrain("fs-node-1", false); err != nil {
		t.Fatalf("resume fs-node-1: %v", err)
	}
	resumedDisp := pool.RenderDispatcherList()
	if !strings.Contains(resumedDisp, "1 sip:freeswitch-node-1:5060 0 0 weight=50;maxload=300\n") {
		t.Fatalf("resumed node-1 must reappear in dispatcher:\n%s", resumedDisp)
	}
}

func TestPoolConcurrencyRaceSafety(t *testing.T) {
	pool := NewPool(PoolConfig{
		ESLPassword: "test-secret",
		FSNodesRaw:  "fs-node-1@fs1.local:8021,fs-node-2@fs2.local:8021",
	})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			callID := fmt.Sprintf("race-call-%d", idx)
			if node, err := pool.SelectNode(); err == nil {
				_ = pool.BindCall(callID, node.Name)
				_, _ = pool.NodeForCall(callID)
				_, _, _ = pool.ClientForCall(callID)
			}
			_ = pool.RenderDispatcherList()
			_ = pool.ListNodes()
			_ = pool.MetricsSnapshot()
			if idx%4 == 0 {
				_, _ = pool.SetDrain("fs-node-1", true)
				_, _ = pool.SetDrain("fs-node-1", false)
			}
			pool.UnbindCall(callID)
		}()
	}
	wg.Wait()
}
