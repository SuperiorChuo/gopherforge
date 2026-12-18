package hub

import (
	"encoding/json"
	"strconv"
	"sync"
)

const internalKeySuffix = ".internal"

// InternalKey returns the agent-only internal channel key for a conversation.
// Visitors are strictly forbidden from subscribing to this key.
func InternalKey(convPublicID string) string {
	return convPublicID + internalKeySuffix
}

// Hub 将会话事件扇出给 WS 订阅者。单实例使用进程内分发；
// 配置了远端发布器（NATS）时，Publish 经 broker 发出，
// 每个实例按本地订阅兴趣动态订阅/退订 NATS subject，收到后在本地分发。
type Hub struct {
	mu   sync.RWMutex
	subs map[string]map[chan []byte]func() // key(public_id 或 public_id.internal) -> (channel -> 慢消费回调)
	// remote 一旦设置，就在发布侧取代本地分发。
	remote     func(key string, b []byte) error
	onInterest func(key string, active bool)
	onFanout   func(bytes int)
	onDrop     func()
}

func New() *Hub {
	return &Hub{subs: make(map[string]map[chan []byte]func())}
}

// SetRemote 安装跨实例发布器（见 ConnectNATS / NewBridge）。
func (h *Hub) SetRemote(fn func(convPublicID string, b []byte) error) {
	h.mu.Lock()
	h.remote = fn
	h.mu.Unlock()
}

// SetInterestHandler 安装本地订阅兴趣变更回调（0->1 时 active=true，1->0 时 active=false）。
// 回调总在释放 Hub 内部锁之后触发，避免与远端订阅器产生锁顺序环。
func (h *Hub) SetInterestHandler(fn func(key string, active bool)) {
	h.mu.Lock()
	h.onInterest = fn
	h.mu.Unlock()
}

// SetObserver 安装扇出字节与慢消费丢帧观测回调（供 Prometheus 指标采集）。
func (h *Hub) SetObserver(onFanout func(bytes int), onDrop func()) {
	h.mu.Lock()
	h.onFanout = onFanout
	h.onDrop = onDrop
	h.mu.Unlock()
}

// HasSubscribers 返回 key 当前是否仍有本地订阅者。
func (h *Hub) HasSubscribers(key string) bool {
	h.mu.RLock()
	n := len(h.subs[key])
	h.mu.RUnlock()
	return n > 0
}

// ActiveKeys 返回当前有本地订阅者的所有 key 快照（供后置挂接 NATS 时对齐兴趣）。
func (h *Hub) ActiveKeys() []string {
	h.mu.RLock()
	keys := make([]string, 0, len(h.subs))
	for k, set := range h.subs {
		if len(set) > 0 {
			keys = append(keys, k)
		}
	}
	h.mu.RUnlock()
	return keys
}

func (h *Hub) Subscribe(convPublicID string) chan []byte {
	return h.SubscribeWithSlow(convPublicID, nil)
}

// SubscribeWithSlow 订阅会话事件；当通道满无法投递时异步触发 onSlow（如通知客户端 resync 并断连）。
func (h *Hub) SubscribeWithSlow(convPublicID string, onSlow func()) chan []byte {
	ch := make(chan []byte, 32)
	h.mu.Lock()
	if h.subs[convPublicID] == nil {
		h.subs[convPublicID] = make(map[chan []byte]func())
	}
	h.subs[convPublicID][ch] = onSlow
	becameActive := len(h.subs[convPublicID]) == 1
	interestFn := h.onInterest
	h.mu.Unlock()

	if becameActive && interestFn != nil {
		interestFn(convPublicID, true)
	}
	return ch
}

// SubscribeInternalWithSlow 订阅仅坐席可见的会话内部通道（内部备注、访客实时输入预览等）。
func (h *Hub) SubscribeInternalWithSlow(convPublicID string, onSlow func()) chan []byte {
	return h.SubscribeWithSlow(InternalKey(convPublicID), onSlow)
}

func (h *Hub) Unsubscribe(convPublicID string, ch chan []byte) {
	var (
		becameInactive bool
		interestFn     func(string, bool)
	)
	h.mu.Lock()
	if set, ok := h.subs[convPublicID]; ok {
		if _, exists := set[ch]; exists {
			delete(set, ch)
			if len(set) == 0 {
				delete(h.subs, convPublicID)
				becameInactive = true
				interestFn = h.onInterest
			}
			close(ch)
		}
	}
	h.mu.Unlock()

	if becameInactive && interestFn != nil {
		interestFn(convPublicID, false)
	}
}

// UnsubscribeInternal 退订会话内部通道。
func (h *Hub) UnsubscribeInternal(convPublicID string, ch chan []byte) {
	h.Unsubscribe(InternalKey(convPublicID), ch)
}

func (h *Hub) Publish(convPublicID string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	h.mu.RLock()
	remote := h.remote
	h.mu.RUnlock()
	if remote != nil {
		if remote(convPublicID, b) == nil {
			return // 本地投递经由 broker 订阅完成
		}
		// broker 不可用：降级为本地分发，让幸存的单个实例继续工作
	}
	h.Dispatch(convPublicID, b)
}

// PublishInternal 发布仅坐席可见的会话内部事件（绝不会送达访客订阅通道）。
func (h *Hub) PublishInternal(convPublicID string, v any) {
	h.Publish(InternalKey(convPublicID), v)
}

// Dispatch 只投递给本地订阅者（broker 接收路径）。
func (h *Hub) Dispatch(convPublicID string, b []byte) {
	var (
		delivered  int
		dropped    int
		slowCbs    []func()
		onFanoutFn func(int)
		onDropFn   func()
	)
	h.mu.RLock()
	onFanoutFn = h.onFanout
	onDropFn = h.onDrop
	for ch, onSlow := range h.subs[convPublicID] {
		select {
		case ch <- b:
			delivered++
		default:
			dropped++
			if onSlow != nil {
				slowCbs = append(slowCbs, onSlow)
			}
		}
	}
	h.mu.RUnlock()

	if delivered > 0 && onFanoutFn != nil {
		onFanoutFn(delivered * len(b))
	}
	if dropped > 0 && onDropFn != nil {
		for i := 0; i < dropped; i++ {
			onDropFn()
		}
	}
	for _, cb := range slowCbs {
		cb()
	}
}

// ---------- Directed AgentHub ----------

// Scope key constructors (all strictly scoped by normalized tenantID):
//   - TenantScope:     "t:<tenant>"              -> tenant-wide events (presence.updated, etc.)
//   - AgentScope:      "a:<tenant>:<agentID>"    -> events directed to a specific assigned agent
//   - QueueScope:      "q:<tenant>:<skillGroup>" -> events for a skill group queue (0 = default/untagged)
//   - SupervisorScope: "s:<tenant>"              -> tenant-wide supervisor observation stream

func TenantScope(tenantID uint64) string {
	return "t:" + strconv.FormatUint(normalizeTenant(tenantID), 10)
}

func AgentScope(tenantID, agentUserID uint64) string {
	return "a:" + strconv.FormatUint(normalizeTenant(tenantID), 10) + ":" + strconv.FormatUint(agentUserID, 10)
}

func QueueScope(tenantID, skillGroupID uint64) string {
	return "q:" + strconv.FormatUint(normalizeTenant(tenantID), 10) + ":" + strconv.FormatUint(skillGroupID, 10)
}

func SupervisorScope(tenantID uint64) string {
	return "s:" + strconv.FormatUint(normalizeTenant(tenantID), 10)
}

// AgentSubSpec describes the directed scopes an agent WebSocket connection subscribes to.
type AgentSubSpec struct {
	TenantID      uint64
	AgentUserID   uint64
	SkillGroupIDs []uint64
	Supervisor    bool
}

// AgentHub 将工作台级别的更新按作用域（租户、坐席定向、技能组队列、主管）定向分发，
// 保证严格跨租户隔离，同时消除全租户 O(N) 广播风暴。
type AgentHub struct {
	mu           sync.RWMutex
	subs         map[string]map[chan []byte]func() // scope -> (channel -> 慢消费回调)
	legacyRemote func(tenantID uint64, b []byte) error
	scopeRemote  func(scope string, b []byte) error
	onInterest   func(scope string, active bool)
	onFanout     func(bytes int)
	onDrop       func()
}

func NewAgentHub() *AgentHub {
	return &AgentHub{subs: make(map[string]map[chan []byte]func())}
}

// normalizeTenant 将零值/遗留 tenant 映射到默认租户（id=1），
// 与 authjwt.NormalizeTenantID 保持一致，使发布与订阅两侧口径一致。
func normalizeTenant(id uint64) uint64 {
	if id == 0 {
		return 1
	}
	return id
}

// SetRemote 安装向后兼容的租户级远端发布器（旧调用方/单元测试使用）。
func (h *AgentHub) SetRemote(fn func(tenantID uint64, b []byte) error) {
	h.mu.Lock()
	h.legacyRemote = fn
	h.mu.Unlock()
}

// SetScopeRemote 安装多作用域跨实例发布器（NATSBridge 使用）。
func (h *AgentHub) SetScopeRemote(fn func(scope string, b []byte) error) {
	h.mu.Lock()
	h.scopeRemote = fn
	h.mu.Unlock()
}

// SetInterestHandler 安装本地作用域兴趣变更回调（0->1 active=true，1->0 active=false）。
func (h *AgentHub) SetInterestHandler(fn func(scope string, active bool)) {
	h.mu.Lock()
	h.onInterest = fn
	h.mu.Unlock()
}

// SetObserver 安装扇出字节与慢消费丢帧观测回调。
func (h *AgentHub) SetObserver(onFanout func(bytes int), onDrop func()) {
	h.mu.Lock()
	h.onFanout = onFanout
	h.onDrop = onDrop
	h.mu.Unlock()
}

// HasScopeSubscribers 返回指定作用域当前是否仍有本地订阅者。
func (h *AgentHub) HasScopeSubscribers(scope string) bool {
	h.mu.RLock()
	n := len(h.subs[scope])
	h.mu.RUnlock()
	return n > 0
}

// ActiveScopes 返回当前有本地订阅者的所有作用域快照。
func (h *AgentHub) ActiveScopes() []string {
	h.mu.RLock()
	scopes := make([]string, 0, len(h.subs))
	for sc, set := range h.subs {
		if len(set) > 0 {
			scopes = append(scopes, sc)
		}
	}
	h.mu.RUnlock()
	return scopes
}

// Subscribe 订阅租户级通道（向后兼容接口）。
func (h *AgentHub) Subscribe(tenantID uint64) chan []byte {
	return h.SubscribeWithSlow(tenantID, nil)
}

func (h *AgentHub) SubscribeWithSlow(tenantID uint64, onSlow func()) chan []byte {
	scope := TenantScope(tenantID)
	ch := make(chan []byte, 32)
	h.mu.Lock()
	if h.subs[scope] == nil {
		h.subs[scope] = make(map[chan []byte]func())
	}
	h.subs[scope][ch] = onSlow
	becameActive := len(h.subs[scope]) == 1
	interestFn := h.onInterest
	h.mu.Unlock()

	if becameActive && interestFn != nil {
		interestFn(scope, true)
	}
	return ch
}

func (h *AgentHub) Unsubscribe(tenantID uint64, ch chan []byte) {
	scope := TenantScope(tenantID)
	var (
		becameInactive bool
		interestFn     func(string, bool)
	)
	h.mu.Lock()
	if set, ok := h.subs[scope]; ok {
		if _, exists := set[ch]; exists {
			delete(set, ch)
			if len(set) == 0 {
				delete(h.subs, scope)
				becameInactive = true
				interestFn = h.onInterest
			}
			close(ch)
		}
	}
	h.mu.Unlock()

	if becameInactive && interestFn != nil {
		interestFn(scope, false)
	}
}

// SubscribeAgent 为单条坐席 WS 连接订阅定向作用域集合（租户、个人、默认队列、所属技能组、可选主管），
// 共用同一接收通道并返回幂等 unsub 函数。
func (h *AgentHub) SubscribeAgent(spec AgentSubSpec, onSlow func()) (chan []byte, func()) {
	tid := normalizeTenant(spec.TenantID)
	scopes := make([]string, 0, 4+len(spec.SkillGroupIDs))
	seen := make(map[string]struct{}, 4+len(spec.SkillGroupIDs))
	addScope := func(sc string) {
		if _, ok := seen[sc]; ok {
			return
		}
		seen[sc] = struct{}{}
		scopes = append(scopes, sc)
	}
	addScope(TenantScope(tid))
	if spec.AgentUserID > 0 {
		addScope(AgentScope(tid, spec.AgentUserID))
	}
	addScope(QueueScope(tid, 0))
	for _, sgID := range spec.SkillGroupIDs {
		if sgID > 0 {
			addScope(QueueScope(tid, sgID))
		}
	}
	if spec.Supervisor {
		addScope(SupervisorScope(tid))
	}

	ch := make(chan []byte, 64)
	activated := make([]string, 0, len(scopes))
	h.mu.Lock()
	for _, sc := range scopes {
		if h.subs[sc] == nil {
			h.subs[sc] = make(map[chan []byte]func())
		}
		h.subs[sc][ch] = onSlow
		if len(h.subs[sc]) == 1 {
			activated = append(activated, sc)
		}
	}
	interestFn := h.onInterest
	h.mu.Unlock()

	if interestFn != nil {
		for _, sc := range activated {
			interestFn(sc, true)
		}
	}

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			deactivated := make([]string, 0, len(scopes))
			h.mu.Lock()
			for _, sc := range scopes {
				if set, ok := h.subs[sc]; ok {
					delete(set, ch)
					if len(set) == 0 {
						delete(h.subs, sc)
						deactivated = append(deactivated, sc)
					}
				}
			}
			close(ch)
			fn := h.onInterest
			h.mu.Unlock()

			if fn != nil {
				for _, sc := range deactivated {
					fn(sc, false)
				}
			}
		})
	}
	return ch, unsub
}

// Publish 只把 v 扇出给该租户的租户级通道（如 presence.updated）。
// tenantID 必须取自事件所属实体（会话/坐席声明），绝不能取自载荷本身。
func (h *AgentHub) Publish(tenantID uint64, v any) {
	tid := normalizeTenant(tenantID)
	scope := TenantScope(tid)
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	h.mu.RLock()
	scopeRemote := h.scopeRemote
	legacyRemote := h.legacyRemote
	h.mu.RUnlock()
	if scopeRemote != nil {
		if scopeRemote(scope, b) == nil {
			return
		}
	} else if legacyRemote != nil {
		if legacyRemote(tid, b) == nil {
			return
		}
	}
	h.DispatchScope(scope, b)
}

// PublishScopes 定向发布到一组作用域（如指定坐席 + 主管，或指定技能组 + 主管）。
// 本地直投自动按 channel 去重，同一连接最多收到一次；远端模式逐作用域投递。
func (h *AgentHub) PublishScopes(scopes []string, v any) {
	if len(scopes) == 0 {
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	uniq := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, sc := range scopes {
		if sc == "" {
			continue
		}
		if _, ok := seen[sc]; ok {
			continue
		}
		seen[sc] = struct{}{}
		uniq = append(uniq, sc)
	}
	if len(uniq) == 0 {
		return
	}

	h.mu.RLock()
	scopeRemote := h.scopeRemote
	h.mu.RUnlock()
	if scopeRemote != nil {
		var fallback []string
		for _, sc := range uniq {
			if scopeRemote(sc, b) != nil {
				fallback = append(fallback, sc)
			}
		}
		if len(fallback) > 0 {
			h.dispatchScopes(fallback, b)
		}
		return
	}
	h.dispatchScopes(uniq, b)
}

// PublishToAgent 定向投递给租户内指定坐席。
func (h *AgentHub) PublishToAgent(tenantID, agentUserID uint64, v any) {
	if agentUserID == 0 {
		return
	}
	h.PublishScopes([]string{AgentScope(tenantID, agentUserID)}, v)
}

// PublishToQueue 定向投递给租户内指定技能组队列（0 表示默认队列）。
func (h *AgentHub) PublishToQueue(tenantID, skillGroupID uint64, v any) {
	h.PublishScopes([]string{QueueScope(tenantID, skillGroupID)}, v)
}

// Dispatch 投递给租户级本地订阅者（向后兼容接口）。
func (h *AgentHub) Dispatch(tenantID uint64, b []byte) {
	h.DispatchScope(TenantScope(tenantID), b)
}

// DispatchScope 投递给指定作用域的本地订阅者（broker 接收路径）。
func (h *AgentHub) DispatchScope(scope string, b []byte) {
	h.dispatchScopes([]string{scope}, b)
}

func (h *AgentHub) dispatchScopes(scopes []string, b []byte) {
	var (
		delivered  int
		dropped    int
		slowCbs    []func()
		onFanoutFn func(int)
		onDropFn   func()
	)
	var seen map[chan []byte]struct{}
	if len(scopes) > 1 {
		seen = make(map[chan []byte]struct{})
	}

	h.mu.RLock()
	onFanoutFn = h.onFanout
	onDropFn = h.onDrop
	for _, scope := range scopes {
		for ch, onSlow := range h.subs[scope] {
			if seen != nil {
				if _, dup := seen[ch]; dup {
					continue
				}
				seen[ch] = struct{}{}
			}
			select {
			case ch <- b:
				delivered++
			default:
				dropped++
				if onSlow != nil {
					slowCbs = append(slowCbs, onSlow)
				}
			}
		}
	}
	h.mu.RUnlock()

	if delivered > 0 && onFanoutFn != nil {
		onFanoutFn(delivered * len(b))
	}
	if dropped > 0 && onDropFn != nil {
		for i := 0; i < dropped; i++ {
			onDropFn()
		}
	}
	for _, cb := range slowCbs {
		cb()
	}
}
