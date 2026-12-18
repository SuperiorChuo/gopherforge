package hub

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"

	"github.com/nats-io/nats.go"
)

const (
	convSubjectPrefix   = "im.conv."
	agentsSubjectPrefix = "im.agents."
	agentSubjectPrefix  = "im.agent."
	queueSubjectPrefix  = "im.queue."
	supSubjectPrefix    = "im.sup."
	botCancelPrefix     = "im.bot.cancel."
)

// PubSub abstracts the cross-instance message broker (NATS in production, in-memory stub in tests).
type PubSub interface {
	Publish(subject string, data []byte) error
	Subscribe(subject string, handler func(subject string, data []byte)) (unsubscribe func() error, err error)
	Close()
}

type natsPubSub struct {
	nc *nats.Conn
}

func (n *natsPubSub) Publish(subject string, data []byte) error {
	return n.nc.Publish(subject, data)
}

func (n *natsPubSub) Subscribe(subject string, handler func(subject string, data []byte)) (func() error, error) {
	sub, err := n.nc.Subscribe(subject, func(m *nats.Msg) {
		handler(m.Subject, m.Data)
	})
	if err != nil {
		return nil, err
	}
	return sub.Unsubscribe, nil
}

func (n *natsPubSub) Close() {
	if n.nc != nil {
		n.nc.Close()
	}
}

type botCancelPayload struct {
	ConvID uint64 `json:"conv_id"`
	Token  string `json:"token"`
}

// Bridge wires Hub, AgentHub, and cross-instance bot cancellation onto a PubSub broker
// using interest-based (ref-counted 0->1 / 1->0) exact subject subscriptions instead of
// cluster-wide wildcard fan-out.
type Bridge struct {
	ps PubSub
	nc *nats.Conn // non-nil only when constructed via ConnectNATSBridge / ConnectNATS
	h  *Hub
	ah *AgentHub

	mu         sync.Mutex
	closed     bool
	convSubs   map[string]func() error
	agentSubs  map[string]func() error
	botSubStop func() error
}

// ScopeToSubject maps an AgentHub scope key to its deterministic NATS subject.
func ScopeToSubject(scope string) (string, bool) {
	parts := strings.Split(scope, ":")
	switch parts[0] {
	case "t":
		if len(parts) == 2 && parts[1] != "" {
			return agentsSubjectPrefix + parts[1], true
		}
	case "a":
		if len(parts) == 3 && parts[1] != "" && parts[2] != "" {
			return agentSubjectPrefix + parts[1] + "." + parts[2], true
		}
	case "q":
		if len(parts) == 3 && parts[1] != "" && parts[2] != "" {
			return queueSubjectPrefix + parts[1] + "." + parts[2], true
		}
	case "s":
		if len(parts) == 2 && parts[1] != "" {
			return supSubjectPrefix + parts[1], true
		}
	}
	return "", false
}

// NewBridge attaches interest-based broker routing to h and ah over ps.
func NewBridge(ps PubSub, h *Hub, ah *AgentHub, onBotCancel func(convID uint64, token string)) (*Bridge, error) {
	if ps == nil {
		return nil, errors.New("hub: nil pubsub backend")
	}
	b := &Bridge{
		ps:        ps,
		h:         h,
		ah:        ah,
		convSubs:  make(map[string]func() error),
		agentSubs: make(map[string]func() error),
	}

	if onBotCancel != nil {
		unsub, err := ps.Subscribe(botCancelPrefix+"*", func(_ string, data []byte) {
			var p botCancelPayload
			if json.Unmarshal(data, &p) == nil && p.ConvID > 0 && p.Token != "" {
				onBotCancel(p.ConvID, p.Token)
			}
		})
		if err != nil {
			return nil, err
		}
		b.botSubStop = unsub
	}

	if h != nil {
		h.SetRemote(func(key string, data []byte) error {
			return ps.Publish(convSubjectPrefix+key, data)
		})
		h.SetInterestHandler(func(key string, _ bool) {
			b.syncConvInterest(key)
		})
		for _, k := range h.ActiveKeys() {
			b.syncConvInterest(k)
		}
	}

	if ah != nil {
		ah.SetScopeRemote(func(scope string, data []byte) error {
			subj, ok := ScopeToSubject(scope)
			if !ok {
				return errors.New("hub: invalid agent scope")
			}
			return ps.Publish(subj, data)
		})
		ah.SetInterestHandler(func(scope string, _ bool) {
			b.syncAgentInterest(scope)
		})
		for _, sc := range ah.ActiveScopes() {
			b.syncAgentInterest(sc)
		}
	}

	return b, nil
}

// syncConvInterest reconciles the broker subscription for key against Hub.HasSubscribers(key).
// Lock ordering is strictly Bridge.mu -> Hub.mu (never reversed), preventing deadlocks.
func (b *Bridge) syncConvInterest(key string) {
	if b.h == nil || key == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	want := b.h.HasSubscribers(key)
	unsub, exists := b.convSubs[key]
	if want && !exists {
		k := key
		stop, err := b.ps.Subscribe(convSubjectPrefix+k, func(_ string, data []byte) {
			b.h.Dispatch(k, data)
		})
		if err == nil {
			b.convSubs[k] = stop
		}
	} else if !want && exists {
		delete(b.convSubs, key)
		_ = unsub()
	}
}

// syncAgentInterest reconciles the broker subscription for scope against AgentHub.HasScopeSubscribers(scope).
func (b *Bridge) syncAgentInterest(scope string) {
	if b.ah == nil || scope == "" {
		return
	}
	subj, ok := ScopeToSubject(scope)
	if !ok {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	want := b.ah.HasScopeSubscribers(scope)
	unsub, exists := b.agentSubs[scope]
	if want && !exists {
		sc := scope
		stop, err := b.ps.Subscribe(subj, func(_ string, data []byte) {
			b.ah.DispatchScope(sc, data)
		})
		if err == nil {
			b.agentSubs[sc] = stop
		}
	} else if !want && exists {
		delete(b.agentSubs, scope)
		_ = unsub()
	}
}

// PublishBotCancel notifies all replicas to cancel any superseded in-flight bot worker for convID.
func (b *Bridge) PublishBotCancel(convID uint64, token string) error {
	if b == nil || b.ps == nil || convID == 0 || token == "" {
		return nil
	}
	data, err := json.Marshal(botCancelPayload{ConvID: convID, Token: token})
	if err != nil {
		return err
	}
	return b.ps.Publish(botCancelPrefix+strconv.FormatUint(convID, 10), data)
}

// ActiveConvSubscriptions returns the number of currently active broker subscriptions for Hub keys.
func (b *Bridge) ActiveConvSubscriptions() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.convSubs)
}

// ActiveAgentSubscriptions returns the number of currently active broker subscriptions for AgentHub scopes.
func (b *Bridge) ActiveAgentSubscriptions() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.agentSubs)
}

// Conn returns the underlying *nats.Conn when created via ConnectNATSBridge.
func (b *Bridge) Conn() *nats.Conn {
	if b == nil {
		return nil
	}
	return b.nc
}

// Close unsubscribes all interest-tracked subjects and closes the underlying broker connection.
func (b *Bridge) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	convStops := make([]func() error, 0, len(b.convSubs))
	for k, fn := range b.convSubs {
		convStops = append(convStops, fn)
		delete(b.convSubs, k)
	}
	agentStops := make([]func() error, 0, len(b.agentSubs))
	for sc, fn := range b.agentSubs {
		agentStops = append(agentStops, fn)
		delete(b.agentSubs, sc)
	}
	botStop := b.botSubStop
	b.botSubStop = nil
	b.mu.Unlock()

	if b.h != nil {
		b.h.SetInterestHandler(nil)
		b.h.SetRemote(nil)
	}
	if b.ah != nil {
		b.ah.SetInterestHandler(nil)
		b.ah.SetScopeRemote(nil)
	}
	for _, fn := range convStops {
		_ = fn()
	}
	for _, fn := range agentStops {
		_ = fn()
	}
	if botStop != nil {
		_ = botStop()
	}
	if b.ps != nil {
		b.ps.Close()
	}
}

// ConnectNATSBridge connects to NATS and wires interest-based routing and cross-instance bot cancellation.
func ConnectNATSBridge(url string, h *Hub, ah *AgentHub, onBotCancel func(convID uint64, token string)) (*Bridge, error) {
	nc, err := nats.Connect(url,
		nats.Name("im-service"),
		nats.MaxReconnects(-1), // 永远重试
	)
	if err != nil {
		return nil, err
	}
	bridge, err := NewBridge(&natsPubSub{nc: nc}, h, ah, onBotCancel)
	if err != nil {
		nc.Close()
		return nil, err
	}
	bridge.nc = nc
	return bridge, nil
}

// ConnectNATS 将两个 hub 跨实例桥接（按兴趣动态订阅 NATS subject，向后兼容旧签名）。
func ConnectNATS(url string, h *Hub, ah *AgentHub) (*nats.Conn, error) {
	bridge, err := ConnectNATSBridge(url, h, ah, nil)
	if err != nil {
		return nil, err
	}
	return bridge.Conn(), nil
}
