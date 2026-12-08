package agentcore

import "sync"

const (
	// StreamFrameDelta carries an ephemeral text delta from an in-flight model step.
	StreamFrameDelta = "delta"
	// StreamFrameNotify wakes subscribed SSE handlers to poll newly committed DB events.
	StreamFrameNotify = "notify"
)

// RunStreamFrame is one ephemeral notification delivered by RunStreamHub.
type RunStreamFrame struct {
	Kind        string
	RunID       uint64
	StepOrdinal int
	Delta       string
}

type runStreamKey struct {
	tenantID uint
	runID    uint64
}

type runStreamSub struct {
	ch chan RunStreamFrame
}

// RunStreamHub fans out ephemeral live model deltas and durable-event wakeup
// signals from the Worker to connected SSE clients without writing per-token
// rows to PostgreSQL. Sends are strictly non-blocking so slow clients can
// never stall worker progress.
type RunStreamHub struct {
	mu   sync.RWMutex
	subs map[runStreamKey]map[*runStreamSub]struct{}
}

func NewRunStreamHub() *RunStreamHub {
	return &RunStreamHub{
		subs: make(map[runStreamKey]map[*runStreamSub]struct{}),
	}
}

func (h *RunStreamHub) Subscribe(tenantID uint, runID uint64) (<-chan RunStreamFrame, func()) {
	if h == nil || tenantID == 0 || runID == 0 {
		return nil, func() {}
	}
	sub := &runStreamSub{ch: make(chan RunStreamFrame, 128)}
	key := runStreamKey{tenantID: tenantID, runID: runID}
	h.mu.Lock()
	group := h.subs[key]
	if group == nil {
		group = make(map[*runStreamSub]struct{})
		h.subs[key] = group
	}
	group[sub] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			h.mu.Lock()
			if group := h.subs[key]; group != nil {
				delete(group, sub)
				if len(group) == 0 {
					delete(h.subs, key)
				}
			}
			h.mu.Unlock()
		})
	}
	return sub.ch, unsubscribe
}

func (h *RunStreamHub) PublishDelta(tenantID uint, runID uint64, stepOrdinal int, delta string) {
	if h == nil || delta == "" || tenantID == 0 || runID == 0 {
		return
	}
	h.broadcast(runStreamKey{tenantID: tenantID, runID: runID}, RunStreamFrame{
		Kind:        StreamFrameDelta,
		RunID:       runID,
		StepOrdinal: stepOrdinal,
		Delta:       delta,
	})
}

func (h *RunStreamHub) Notify(tenantID uint, runID uint64) {
	if h == nil || tenantID == 0 || runID == 0 {
		return
	}
	h.broadcast(runStreamKey{tenantID: tenantID, runID: runID}, RunStreamFrame{
		Kind:  StreamFrameNotify,
		RunID: runID,
	})
}

func (h *RunStreamHub) broadcast(key runStreamKey, frame RunStreamFrame) {
	h.mu.RLock()
	group := h.subs[key]
	if len(group) == 0 {
		h.mu.RUnlock()
		return
	}
	for sub := range group {
		select {
		case sub.ch <- frame:
		default:
			// Drop when subscriber buffer is saturated; authoritative state is
			// always persisted in PostgreSQL and replayed on step completion.
		}
	}
	h.mu.RUnlock()
}

func (h *RunStreamHub) activeSubscriptions() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	total := 0
	for _, group := range h.subs {
		total += len(group)
	}
	return total
}
