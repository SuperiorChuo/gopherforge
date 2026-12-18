package realtime

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/metrics"
)

const (
	RoleVisitor = "visitor"
	RoleAgent   = "agent"

	DisconnectNormal       = "normal"
	DisconnectReadError    = "read_error"
	DisconnectWriteError   = "write_error"
	DisconnectSlowConsumer = "slow_consumer"
	DisconnectShutdown     = "shutdown"

	DropSourceHub      = "hub"
	DropSourceAgentHub = "agent_hub"
	DropSourceConnOut  = "conn_out"

	HubKindConv  = "conv"
	HubKindAgent = "agent"
)

var deliveryLatencyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.2, 0.5, 1, 2.5, 5}

type roleVersionKey struct {
	role    string
	version string
}

type disconnectKey struct {
	role   string
	reason string
}

type Metrics struct {
	activeConns     sync.Map // roleVersionKey -> *atomic.Int64
	totalConns      sync.Map // roleVersionKey -> *atomic.Uint64
	disconnects     sync.Map // disconnectKey -> *atomic.Uint64
	droppedFrames   sync.Map // source string -> *atomic.Uint64
	fanoutBytes     sync.Map // hub kind string -> *atomic.Uint64
	syncRequestsOK  atomic.Uint64
	syncRequestsErr atomic.Uint64
	syncMessages    atomic.Uint64

	deliveryCount      atomic.Uint64
	deliveryTotalNanos atomic.Int64
	deliveryBuckets    []atomic.Uint64
}

func newMetrics() *Metrics {
	return &Metrics{
		deliveryBuckets: make([]atomic.Uint64, len(deliveryLatencyBuckets)),
	}
}

var defaultMetrics = newMetrics()

// DefaultMetrics returns the process-wide IM real-time metrics recorder.
func DefaultMetrics() *Metrics {
	return defaultMetrics
}

// RegisterMetrics wires the IM real-time collector into the shared /metrics endpoint.
func RegisterMetrics() {
	metrics.RegisterCollector("im_realtime", func(b *strings.Builder) {
		defaultMetrics.WritePrometheus(b)
	})
}

func (m *Metrics) gauge(table *sync.Map, key any) *atomic.Int64 {
	if v, ok := table.Load(key); ok {
		return v.(*atomic.Int64)
	}
	g := &atomic.Int64{}
	actual, _ := table.LoadOrStore(key, g)
	return actual.(*atomic.Int64)
}

func (m *Metrics) counter(table *sync.Map, key any) *atomic.Uint64 {
	if v, ok := table.Load(key); ok {
		return v.(*atomic.Uint64)
	}
	c := &atomic.Uint64{}
	actual, _ := table.LoadOrStore(key, c)
	return actual.(*atomic.Uint64)
}

func (m *Metrics) RecordConnect(role string, version int) {
	k := roleVersionKey{role: role, version: VersionLabel(version)}
	m.gauge(&m.activeConns, k).Add(1)
	m.counter(&m.totalConns, k).Add(1)
}

func (m *Metrics) RecordDisconnect(role string, version int, reason string) {
	k := roleVersionKey{role: role, version: VersionLabel(version)}
	m.gauge(&m.activeConns, k).Add(-1)
	if reason == "" {
		reason = DisconnectNormal
	}
	m.counter(&m.disconnects, disconnectKey{role: role, reason: reason}).Add(1)
}

func (m *Metrics) RecordDroppedFrame(source string) {
	m.counter(&m.droppedFrames, source).Add(1)
}

func (m *Metrics) RecordFanoutBytes(hubKind string, n int) {
	if n <= 0 {
		return
	}
	m.counter(&m.fanoutBytes, hubKind).Add(uint64(n))
}

func (m *Metrics) RecordSync(ok bool, messageCount int) {
	if ok {
		m.syncRequestsOK.Add(1)
		if messageCount > 0 {
			m.syncMessages.Add(uint64(messageCount))
		}
	} else {
		m.syncRequestsErr.Add(1)
	}
}

func (m *Metrics) RecordDeliveryLatency(d time.Duration) {
	if d < 0 {
		d = 0
	}
	m.deliveryCount.Add(1)
	m.deliveryTotalNanos.Add(d.Nanoseconds())
	secs := d.Seconds()
	for i, bound := range deliveryLatencyBuckets {
		if secs <= bound {
			m.deliveryBuckets[i].Add(1)
		}
	}
}

// ActiveConnections returns the active WS gauge for a given role and version (used by tests/diagnostics).
func (m *Metrics) ActiveConnections(role string, version int) int64 {
	k := roleVersionKey{role: role, version: VersionLabel(version)}
	if v, ok := m.activeConns.Load(k); ok {
		return v.(*atomic.Int64).Load()
	}
	return 0
}

// DroppedFrames returns the total dropped frame count for a source (used by tests/diagnostics).
func (m *Metrics) DroppedFrames(source string) uint64 {
	if v, ok := m.droppedFrames.Load(source); ok {
		return v.(*atomic.Uint64).Load()
	}
	return 0
}

func (m *Metrics) WritePrometheus(b *strings.Builder) {
	b.WriteString("# HELP go_admin_kit_im_ws_connections Active IM WebSocket connections by role and protocol version.\n")
	b.WriteString("# TYPE go_admin_kit_im_ws_connections gauge\n")
	for _, role := range []string{RoleVisitor, RoleAgent} {
		for _, ver := range []string{"v1", "v2"} {
			var cur int64
			if v, ok := m.activeConns.Load(roleVersionKey{role: role, version: ver}); ok {
				cur = v.(*atomic.Int64).Load()
			}
			fmt.Fprintf(b, "go_admin_kit_im_ws_connections{role=%q,version=%q} %d\n", role, ver, cur)
		}
	}

	b.WriteString("# HELP go_admin_kit_im_ws_connections_total Total IM WebSocket connections accepted.\n")
	b.WriteString("# TYPE go_admin_kit_im_ws_connections_total counter\n")
	for _, role := range []string{RoleVisitor, RoleAgent} {
		for _, ver := range []string{"v1", "v2"} {
			var total uint64
			if v, ok := m.totalConns.Load(roleVersionKey{role: role, version: ver}); ok {
				total = v.(*atomic.Uint64).Load()
			}
			fmt.Fprintf(b, "go_admin_kit_im_ws_connections_total{role=%q,version=%q} %d\n", role, ver, total)
		}
	}

	b.WriteString("# HELP go_admin_kit_im_ws_disconnects_total Total IM WebSocket disconnections by role and reason.\n")
	b.WriteString("# TYPE go_admin_kit_im_ws_disconnects_total counter\n")
	for _, role := range []string{RoleVisitor, RoleAgent} {
		for _, reason := range []string{
			DisconnectNormal, DisconnectReadError, DisconnectWriteError,
			DisconnectSlowConsumer, DisconnectShutdown,
		} {
			var total uint64
			if v, ok := m.disconnects.Load(disconnectKey{role: role, reason: reason}); ok {
				total = v.(*atomic.Uint64).Load()
			}
			fmt.Fprintf(b, "go_admin_kit_im_ws_disconnects_total{role=%q,reason=%q} %d\n", role, reason, total)
		}
	}

	b.WriteString("# HELP go_admin_kit_im_ws_dropped_frames_total Total IM frames dropped due to slow consumers.\n")
	b.WriteString("# TYPE go_admin_kit_im_ws_dropped_frames_total counter\n")
	for _, src := range []string{DropSourceHub, DropSourceAgentHub, DropSourceConnOut} {
		fmt.Fprintf(b, "go_admin_kit_im_ws_dropped_frames_total{source=%q} %d\n", src, m.DroppedFrames(src))
	}

	b.WriteString("# HELP go_admin_kit_im_ws_fanout_bytes_total Total bytes fanned out by IM hubs.\n")
	b.WriteString("# TYPE go_admin_kit_im_ws_fanout_bytes_total counter\n")
	for _, kind := range []string{HubKindConv, HubKindAgent} {
		var total uint64
		if v, ok := m.fanoutBytes.Load(kind); ok {
			total = v.(*atomic.Uint64).Load()
		}
		fmt.Fprintf(b, "go_admin_kit_im_ws_fanout_bytes_total{hub=%q} %d\n", kind, total)
	}

	b.WriteString("# HELP go_admin_kit_im_ws_sync_requests_total Total IM WebSocket sync(after_seq) requests.\n")
	b.WriteString("# TYPE go_admin_kit_im_ws_sync_requests_total counter\n")
	fmt.Fprintf(b, "go_admin_kit_im_ws_sync_requests_total{status=\"ok\"} %d\n", m.syncRequestsOK.Load())
	fmt.Fprintf(b, "go_admin_kit_im_ws_sync_requests_total{status=\"error\"} %d\n", m.syncRequestsErr.Load())

	b.WriteString("# HELP go_admin_kit_im_ws_sync_messages_total Total messages replayed via IM sync(after_seq).\n")
	b.WriteString("# TYPE go_admin_kit_im_ws_sync_messages_total counter\n")
	fmt.Fprintf(b, "go_admin_kit_im_ws_sync_messages_total %d\n", m.syncMessages.Load())

	count := m.deliveryCount.Load()
	b.WriteString("# HELP go_admin_kit_im_ws_delivery_latency_seconds IM WS message send-to-ack latency histogram.\n")
	b.WriteString("# TYPE go_admin_kit_im_ws_delivery_latency_seconds histogram\n")
	for i, bound := range deliveryLatencyBuckets {
		fmt.Fprintf(b, "go_admin_kit_im_ws_delivery_latency_seconds_bucket{le=\"%s\"} %d\n", formatFloatBucket(bound), m.deliveryBuckets[i].Load())
	}
	fmt.Fprintf(b, "go_admin_kit_im_ws_delivery_latency_seconds_bucket{le=\"+Inf\"} %d\n", count)
	fmt.Fprintf(b, "go_admin_kit_im_ws_delivery_latency_seconds_sum %.6f\n", float64(m.deliveryTotalNanos.Load())/float64(time.Second))
	fmt.Fprintf(b, "go_admin_kit_im_ws_delivery_latency_seconds_count %d\n", count)
}

func formatFloatBucket(v float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", v), "0"), ".")
}
