package enterprise

import (
	"context"
	"sync"
	"time"
)

// SupervisorMetricsFrame is a 1-second coalesced telemetry snapshot delivered to a tenant's
// supervisor channel (`im:sup:<tid>` / `s:<tid>`), eliminating per-message monitor fan-out storms.
type SupervisorMetricsFrame struct {
	TenantID     uint64 `json:"tenant_id"`
	WindowMs     int64  `json:"window_ms"`
	TS           int64  `json:"ts"`
	MessagesIn   int64  `json:"messages_in"`
	MessagesOut  int64  `json:"messages_out"`
	QueueEvents  int64  `json:"queue_events"`
	Mentions     int64  `json:"mentions"`
	QuotaRejects int64  `json:"quota_rejects"`
}

type tenantMetricBucket struct {
	messagesIn   int64
	messagesOut  int64
	queueEvents  int64
	mentions     int64
	quotaRejects int64
}

// SupervisorAggregator batches high-frequency per-tenant operational events and emits at most
// one `supervisor.metrics` frame per tenant per flush interval (default 1 second).
type SupervisorAggregator struct {
	interval time.Duration
	emit     func(tenantID uint64, frame SupervisorMetricsFrame)

	mu      sync.Mutex
	buckets map[uint64]*tenantMetricBucket
}

// NewSupervisorAggregator creates a 1-second (or custom interval) coalescing aggregator.
func NewSupervisorAggregator(interval time.Duration, emit func(tenantID uint64, frame SupervisorMetricsFrame)) *SupervisorAggregator {
	if interval <= 0 {
		interval = time.Second
	}
	return &SupervisorAggregator{
		interval: interval,
		emit:     emit,
		buckets:  make(map[uint64]*tenantMetricBucket),
	}
}

func (a *SupervisorAggregator) bucket(tenantID uint64) *tenantMetricBucket {
	if tenantID == 0 {
		tenantID = 1
	}
	b := a.buckets[tenantID]
	if b == nil {
		b = &tenantMetricBucket{}
		a.buckets[tenantID] = b
	}
	return b
}

// RecordMessage records a visitor ("visitor") or agent/bot message for the current window.
func (a *SupervisorAggregator) RecordMessage(tenantID uint64, senderType string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	b := a.bucket(tenantID)
	if senderType == "visitor" {
		b.messagesIn++
	} else {
		b.messagesOut++
	}
	a.mu.Unlock()
}

// RecordQueueEvent records a queue state change (queued/assigned/transferred).
func (a *SupervisorAggregator) RecordQueueEvent(tenantID uint64) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.bucket(tenantID).queueEvents++
	a.mu.Unlock()
}

// RecordMention records an agent @mention alert.
func (a *SupervisorAggregator) RecordMention(tenantID uint64, count int) {
	if a == nil || count <= 0 {
		return
	}
	a.mu.Lock()
	a.bucket(tenantID).mentions += int64(count)
	a.mu.Unlock()
}

// RecordQuotaReject records a tenant quota rejection.
func (a *SupervisorAggregator) RecordQuotaReject(tenantID uint64) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.bucket(tenantID).quotaRejects++
	a.mu.Unlock()
}

// FlushNow drains all accumulated tenant buckets and emits one frame per active tenant.
func (a *SupervisorAggregator) FlushNow() int {
	if a == nil || a.emit == nil {
		return 0
	}
	a.mu.Lock()
	if len(a.buckets) == 0 {
		a.mu.Unlock()
		return 0
	}
	snap := a.buckets
	a.buckets = make(map[uint64]*tenantMetricBucket, len(snap))
	a.mu.Unlock()

	nowMs := time.Now().UnixMilli()
	winMs := a.interval.Milliseconds()
	emitted := 0
	for tid, b := range snap {
		if b.messagesIn == 0 && b.messagesOut == 0 && b.queueEvents == 0 && b.mentions == 0 && b.quotaRejects == 0 {
			continue
		}
		a.emit(tid, SupervisorMetricsFrame{
			TenantID:     tid,
			WindowMs:     winMs,
			TS:           nowMs,
			MessagesIn:   b.messagesIn,
			MessagesOut:  b.messagesOut,
			QueueEvents:  b.queueEvents,
			Mentions:     b.mentions,
			QuotaRejects: b.quotaRejects,
		})
		emitted++
	}
	return emitted
}

// Start runs the periodic flush loop until ctx is cancelled or stop is invoked.
func (a *SupervisorAggregator) Start(ctx context.Context) func() {
	if a == nil {
		return func() {}
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(a.interval)
		defer tick.Stop()
		for {
			select {
			case <-runCtx.Done():
				a.FlushNow()
				return
			case <-tick.C:
				a.FlushNow()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}
