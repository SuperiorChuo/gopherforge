// Package hub fans real-time call events out to agent browsers over WebSocket.
// 按租户分片投递：呼叫事件含主被叫号码/客户名，BroadcastTenant 只投本租户连接，
// 防跨租户泄露；BroadcastAll 仅留给无敏感字段的全局运维事件。
// 支持可选跨实例 Pub/Sub 总线（Redis Pub/Sub）：多副本部署时各副本先投本地连接，
// 再通过总线广播到其余副本，并以实例唯一 SourceID 过滤自身回环消息，防重复弹屏。
package hub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// AssistSuggestion is one real-time KB suggestion delivered via call.assist WS events.
type AssistSuggestion struct {
	DocumentID uint64  `json:"document_id"`
	Title      string  `json:"title"`
	Content    string  `json:"content"`
	Score      float64 `json:"score"`
}

// Event 是推给坐席浏览器的实时话务事件。字段与 control-api ESL webhook 对齐，
// 额外富化 CallerName（来电弹屏直接显示客户名）与 Phase 1 实时语音 AI 事件字段。
type Event struct {
	Type            string             `json:"type"` // call.ringing | call.answered | call.hangup | recording.paused | ...
	CallID          string             `json:"call_id"`
	Direction       string             `json:"direction"` // inbound | outbound
	Caller          string             `json:"caller"`
	Callee          string             `json:"callee"`
	AgentExt        string             `json:"agent_ext,omitempty"`
	AgentUserID     uint64             `json:"agent_user_id,omitempty"`
	Queue           string             `json:"queue,omitempty"`
	CallerName      string             `json:"caller_name,omitempty"`       // cc_contacts 命中的客户名，可空
	BillSec         int                `json:"bill_sec,omitempty"`          // call.hangup 时带通话时长
	RecordingPaused *bool              `json:"recording_paused,omitempty"`  // recording.paused / recording.resumed
	Digit           string             `json:"digit,omitempty"`             // call.dtmf 按键
	MOS             *float64           `json:"mos,omitempty"`               // call.hangup 通话质量 MOS
	GatewayName     string             `json:"gateway_name,omitempty"`      // SIP 中继网关名
	ID              uint64             `json:"id,omitempty"`                // call.alert / call.alert.acked
	Seq             *int               `json:"seq,omitempty"`               // call.transcript
	Speaker         string             `json:"speaker,omitempty"`           // call.transcript / call.alert
	Text            string             `json:"text,omitempty"`              // call.transcript
	IsFinal         *bool              `json:"is_final,omitempty"`          // call.transcript
	Confidence      *float64           `json:"confidence,omitempty"`        // call.transcript
	StartedMS       *int               `json:"started_ms,omitempty"`        // call.transcript
	EndedMS         *int               `json:"ended_ms,omitempty"`          // call.transcript
	Query           string             `json:"query,omitempty"`             // call.assist
	Suggestions     []AssistSuggestion `json:"suggestions,omitempty"`       // call.assist
	Kind            string             `json:"kind,omitempty"`              // call.alert
	Severity        string             `json:"severity,omitempty"`          // call.alert
	RuleName        string             `json:"rule_name,omitempty"`         // call.alert
	MatchedText     string             `json:"matched_text,omitempty"`      // call.alert
	Acknowledged    *bool              `json:"acknowledged,omitempty"`      // call.alert / call.alert.acked
	AcknowledgedBy  uint64             `json:"acknowledged_by,omitempty"`   // call.alert.acked
	AMDResult       string             `json:"amd_result,omitempty"`        // call.amd
	AMDLatencyMS    *int               `json:"amd_latency_ms,omitempty"`    // call.amd
	HangupTriggered *bool              `json:"hangup_triggered,omitempty"`  // call.amd
	Streaming       *bool              `json:"streaming,omitempty"`         // voice.stream.started / stopped
	Mode            string             `json:"mode,omitempty"`              // voice.stream.started / stopped
	CreatedAt       string             `json:"created_at,omitempty"`        // RFC3339 timestamp
	Payload         map[string]any     `json:"payload,omitempty"`           // 扩展事件载荷
	TS              int64              `json:"ts"`                          // 事件毫秒时间戳
}

// conn 是一条已鉴权的 WS 连接。send 满即视为慢消费者，广播时踢除。
type conn struct {
	userID   uint64
	tenantID uint64
	send     chan []byte
}

// Bus abstracts cross-instance event fanout (e.g. Redis Pub/Sub) so multiple
// cc-service replicas share real-time agent WebSocket notifications.
type Bus interface {
	Publish(ctx context.Context, payload []byte) error
	Subscribe(ctx context.Context, handler func(payload []byte))
}

const DefaultRedisChannel = "cc:hub:events"

type redisBus struct {
	rdb     goredis.UniversalClient
	channel string
}

// NewRedisBus constructs a Redis Pub/Sub fanout bus for Hub.
func NewRedisBus(rdb goredis.UniversalClient, channel string) Bus {
	if channel == "" {
		channel = DefaultRedisChannel
	}
	return &redisBus{rdb: rdb, channel: channel}
}

func (b *redisBus) Publish(ctx context.Context, payload []byte) error {
	return b.rdb.Publish(ctx, b.channel, payload).Err()
}

func (b *redisBus) Subscribe(ctx context.Context, handler func(payload []byte)) {
	sub := b.rdb.Subscribe(ctx, b.channel)
	defer func() { _ = sub.Close() }()
	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			handler([]byte(msg.Payload))
		}
	}
}

type wireEnvelope struct {
	SourceID string `json:"source_id"`
	Scope    string `json:"scope"` // "tenant" | "user" | "all"
	TenantID uint64 `json:"tenant_id,omitempty"`
	UserID   uint64 `json:"user_id,omitempty"`
	Event    Event  `json:"event"`
}

func newInstanceID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "cc-hub-fallback"
	}
	return hex.EncodeToString(raw[:])
}

// Hub 维护活动连接注册表，按租户分片广播。goroutine 安全。
type Hub struct {
	mu         sync.RWMutex
	conns      map[*conn]struct{}
	instanceID string
	bus        Bus
}

func New() *Hub {
	return &Hub{
		conns:      make(map[*conn]struct{}),
		instanceID: newInstanceID(),
	}
}

// EnableBus wires a cross-instance Pub/Sub bus and starts a background subscriber
// bound to ctx. Events published by this Hub carry h.instanceID and are ignored
// when echoed back from the bus.
func (h *Hub) EnableBus(ctx context.Context, bus Bus) {
	if bus == nil {
		return
	}
	h.mu.Lock()
	h.bus = bus
	h.mu.Unlock()
	go bus.Subscribe(ctx, h.handleRemoteEnvelope)
}

// EnableRedis wires Redis Pub/Sub cross-instance fanout on channel (defaults to "cc:hub:events").
func (h *Hub) EnableRedis(ctx context.Context, rdb goredis.UniversalClient, channel string) {
	if rdb == nil {
		return
	}
	h.EnableBus(ctx, NewRedisBus(rdb, channel))
}

// Register 登记一条连接（携带租户归属，BroadcastTenant 据此分片），返回其
// send 通道与注销函数。缓冲区 32：短时突发不阻塞广播；持续跟不上（满）则被踢除。
func (h *Hub) Register(userID, tenantID uint64) (<-chan []byte, func()) {
	c := &conn{userID: userID, tenantID: tenantID, send: make(chan []byte, 32)}
	h.mu.Lock()
	h.conns[c] = struct{}{}
	h.mu.Unlock()
	return c.send, func() { h.remove(c) }
}

func (h *Hub) remove(c *conn) {
	h.mu.Lock()
	if _, ok := h.conns[c]; ok {
		delete(h.conns, c)
		close(c.send)
	}
	h.mu.Unlock()
}

// BroadcastTenant 把事件序列化后只投给指定租户的连接（呼叫事件含号码/客户名，
// 必须分片防跨租户泄露）。慢消费者（send 已满）当即踢除并关闭其通道——绝不阻塞
// 调用方（webhook 是热路径）。
func (h *Hub) BroadcastTenant(tenantID uint64, ev Event) {
	h.broadcastLocal(func(c *conn) bool { return c.tenantID == tenantID }, ev)
	h.publishRemote(wireEnvelope{Scope: "tenant", TenantID: tenantID, Event: ev})
}

// BroadcastUser 定向推给指定租户下绑定了该坐席的用户连接，避免来电弹屏广播骚扰全租户。
func (h *Hub) BroadcastUser(tenantID, userID uint64, ev Event) {
	h.broadcastLocal(func(c *conn) bool { return c.tenantID == tenantID && c.userID == userID }, ev)
	h.publishRemote(wireEnvelope{Scope: "user", TenantID: tenantID, UserID: userID, Event: ev})
}

// BroadcastAll 全量广播。仅用于无敏感字段的全局运维事件（如系统公告），
// 呼叫事件一律走 BroadcastTenant。
func (h *Hub) BroadcastAll(ev Event) {
	h.broadcastLocal(func(*conn) bool { return true }, ev)
	h.publishRemote(wireEnvelope{Scope: "all", Event: ev})
}

func (h *Hub) publishRemote(env wireEnvelope) {
	h.mu.RLock()
	bus := h.bus
	env.SourceID = h.instanceID
	h.mu.RUnlock()
	if bus == nil {
		return
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return
	}
	pubCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = bus.Publish(pubCtx, raw)
}

func (h *Hub) handleRemoteEnvelope(raw []byte) {
	var env wireEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return
	}
	if env.SourceID == "" || env.SourceID == h.instanceID {
		return
	}
	switch env.Scope {
	case "tenant":
		h.broadcastLocal(func(c *conn) bool { return c.tenantID == env.TenantID }, env.Event)
	case "user":
		h.broadcastLocal(func(c *conn) bool { return c.tenantID == env.TenantID && c.userID == env.UserID }, env.Event)
	case "all":
		h.broadcastLocal(func(*conn) bool { return true }, env.Event)
	}
}

func (h *Hub) broadcastLocal(match func(*conn) bool, ev Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	var slow []*conn
	h.mu.RLock()
	for c := range h.conns {
		if !match(c) {
			continue
		}
		select {
		case c.send <- b:
		default:
			slow = append(slow, c) // 满 → 慢连接，记下待踢
		}
	}
	h.mu.RUnlock()
	for _, c := range slow {
		h.remove(c)
	}
}

// Count 返回当前活动连接数（供健康检查/调试）。
func (h *Hub) Count() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.conns)
}
