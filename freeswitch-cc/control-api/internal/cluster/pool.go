// Package cluster manages a multi-node FreeSWITCH ESL pool with weighted
// least-load selection, bounded call-to-node affinity tracking, node draining,
// and Kamailio dispatcher.list generation.
package cluster

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/esl"
)

const (
	StatusActive   = "active"
	StatusDraining = "draining"
	StatusOffline  = "offline"

	DefaultNodeName        = "fs-node-1"
	DefaultESLHost         = "127.0.0.1"
	DefaultESLPort         = 8021
	DefaultSIPPort         = 5060
	DefaultWeight          = 100
	DefaultMaxCalls        = 300
	DefaultRegion          = "default"
	DefaultMaxCallBindings = 100000

	maxWeight   = 10000
	maxCapacity = 100000
)

var (
	ErrInvalidNode        = errors.New("invalid cluster node")
	ErrNodeNotFound       = errors.New("cluster node not found")
	ErrNoAvailableNode    = errors.New("no available active FreeSWITCH cluster node")
	ErrCallBindingsFull   = errors.New("cluster call binding table is at capacity")
	ErrInvalidCallBinding = errors.New("invalid call binding")

	nodeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	regionRe   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	hostLabel  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	sipURIRe   = regexp.MustCompile(`^sips?:[A-Za-z0-9._:\[\]-]{1,180}(;transport=(udp|tcp|tls|ws|wss))?$`)
)

// ClusterNode represents a single FreeSWITCH media node managed by control-api.
type ClusterNode struct {
	Name            string     `json:"name"`
	ESLHost         string     `json:"esl_host"`
	ESLPort         int        `json:"esl_port"`
	SIPURI          string     `json:"sip_uri"`
	Weight          int        `json:"weight"`
	Status          string     `json:"status"`
	ActiveCalls     int        `json:"active_calls"`
	MaxCalls        int        `json:"max_calls"`
	Region          string     `json:"region"`
	Healthy         bool       `json:"healthy"`
	CoreUUID        string     `json:"core_uuid,omitempty"`
	LastHeartbeatAt *time.Time `json:"last_heartbeat_at,omitempty"`
}

// MetricsSummary aggregates cluster state for Prometheus gauges.
type MetricsSummary struct {
	ActiveNodes      int
	DrainingNodes    int
	OfflineNodes     int
	TotalActiveCalls int
	TotalCapacity    int
}

// PoolConfig configures a new multi-node FreeSWITCH ESL pool.
type PoolConfig struct {
	DefaultESLHost  string
	DefaultESLPort  int
	ESLPassword     string
	FSNodesRaw      string
	PrimaryClient   *esl.Client
	MaxCallBindings int
	NowFn           func() time.Time
}

type nodeEntry struct {
	node   ClusterNode
	client *esl.Client
}

// Pool manages N FreeSWITCH ClusterNodes, their ESL clients, and bounded
// callUUID -> nodeName bindings in a concurrency-safe manner.
type Pool struct {
	mu              sync.RWMutex
	eslPassword     string
	maxCallBindings int
	nowFn           func() time.Time
	nodes           map[string]*nodeEntry
	callNodes       map[string]string
}

// NewPool initializes a Pool from PoolConfig. When FSNodesRaw is empty, it
// registers a backward-compatible default primary node (`fs-node-1`) backed by
// DefaultESLHost/DefaultESLPort and PrimaryClient.
func NewPool(cfg PoolConfig) *Pool {
	maxBindings := cfg.MaxCallBindings
	if maxBindings <= 0 {
		maxBindings = DefaultMaxCallBindings
	}
	nowFn := cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	defaultHost := strings.TrimSpace(cfg.DefaultESLHost)
	if defaultHost == "" {
		defaultHost = DefaultESLHost
	}
	defaultPort := cfg.DefaultESLPort
	if defaultPort <= 0 || defaultPort > 65535 {
		defaultPort = DefaultESLPort
	}

	p := &Pool{
		eslPassword:     cfg.ESLPassword,
		maxCallBindings: maxBindings,
		nowFn:           nowFn,
		nodes:           make(map[string]*nodeEntry),
		callNodes:       make(map[string]string),
	}

	parsed := ParseNodesSpec(cfg.FSNodesRaw, defaultPort)
	if len(parsed) == 0 {
		primary := ClusterNode{
			Name:     DefaultNodeName,
			ESLHost:  defaultHost,
			ESLPort:  defaultPort,
			SIPURI:   defaultSIPURI(defaultHost),
			Weight:   DefaultWeight,
			Status:   StatusActive,
			MaxCalls: DefaultMaxCalls,
			Region:   DefaultRegion,
			Healthy:  true,
		}
		client := cfg.PrimaryClient
		if client == nil {
			client = esl.New(primary.ESLHost, strconv.Itoa(primary.ESLPort), cfg.ESLPassword)
		}
		p.nodes[primary.Name] = &nodeEntry{node: primary, client: client}
		return p
	}

	for _, n := range parsed {
		var client *esl.Client
		if cfg.PrimaryClient != nil && n.ESLHost == defaultHost && n.ESLPort == defaultPort {
			client = cfg.PrimaryClient
		} else {
			client = esl.New(n.ESLHost, strconv.Itoa(n.ESLPort), cfg.ESLPassword)
		}
		p.nodes[n.Name] = &nodeEntry{node: n, client: client}
	}
	return p
}

// ParseNodesSpec parses a comma-separated CC_FS_NODES string of the form
// `fs-node-1@freeswitch-node-1:8021,fs-node-2@freeswitch-node-2:8021` (also
// tolerating omitted `name@` or `:port`). Invalid entries are skipped safely.
func ParseNodesSpec(raw string, defaultPort int) []ClusterNode {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if defaultPort <= 0 || defaultPort > 65535 {
		defaultPort = DefaultESLPort
	}
	parts := strings.Split(raw, ",")
	out := make([]ClusterNode, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for i, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" || hasControlChars(token) {
			continue
		}
		var name, hostPort string
		if at := strings.IndexByte(token, '@'); at >= 0 {
			name = strings.TrimSpace(token[:at])
			hostPort = strings.TrimSpace(token[at+1:])
		} else {
			name = fmt.Sprintf("fs-node-%d", i+1)
			hostPort = token
		}
		if !ValidateNodeName(name) || seen[name] {
			continue
		}
		host, port, ok := splitHostPortDefault(hostPort, defaultPort)
		if !ok || !ValidateHost(host) {
			continue
		}
		seen[name] = true
		out = append(out, ClusterNode{
			Name:     name,
			ESLHost:  host,
			ESLPort:  port,
			SIPURI:   defaultSIPURI(host),
			Weight:   DefaultWeight,
			Status:   StatusActive,
			MaxCalls: DefaultMaxCalls,
			Region:   DefaultRegion,
			Healthy:  true,
		})
	}
	return out
}

// ListNodes returns defensive copies of all registered nodes sorted by Name.
func (p *Pool) ListNodes() []ClusterNode {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]ClusterNode, 0, len(p.nodes))
	for _, entry := range p.nodes {
		out = append(out, cloneNode(entry.node))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

// GetNode returns a defensive copy of the named node.
func (p *Pool) GetNode(name string) (*ClusterNode, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	entry, ok := p.nodes[name]
	if !ok {
		return nil, false
	}
	cp := cloneNode(entry.node)
	return &cp, true
}

// UpsertNode validates and registers or updates a cluster node.
func (p *Pool) UpsertNode(in ClusterNode) (*ClusterNode, error) {
	normalized, err := normalizeNode(in)
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if existing, ok := p.nodes[normalized.Name]; ok {
		// Preserve runtime telemetry when not explicitly replaced.
		if normalized.CoreUUID == "" {
			normalized.CoreUUID = existing.node.CoreUUID
		}
		if normalized.LastHeartbeatAt == nil && existing.node.LastHeartbeatAt != nil {
			ts := *existing.node.LastHeartbeatAt
			normalized.LastHeartbeatAt = &ts
		}
		client := existing.client
		if existing.node.ESLHost != normalized.ESLHost || existing.node.ESLPort != normalized.ESLPort || client == nil {
			client = esl.New(normalized.ESLHost, strconv.Itoa(normalized.ESLPort), p.eslPassword)
		}
		existing.node = normalized
		existing.client = client
		cp := cloneNode(existing.node)
		return &cp, nil
	}

	client := esl.New(normalized.ESLHost, strconv.Itoa(normalized.ESLPort), p.eslPassword)
	p.nodes[normalized.Name] = &nodeEntry{
		node:   normalized,
		client: client,
	}
	cp := cloneNode(normalized)
	return &cp, nil
}

// DeleteNode removes a cluster node and any call bindings associated with it.
func (p *Pool) DeleteNode(name string) error {
	if !ValidateNodeName(name) {
		return fmt.Errorf("%w: invalid node name", ErrInvalidNode)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.nodes[name]; !ok {
		return ErrNodeNotFound
	}
	delete(p.nodes, name)
	for callUUID, boundNode := range p.callNodes {
		if boundNode == name {
			delete(p.callNodes, callUUID)
		}
	}
	return nil
}

// SetDrain atomically switches a node between `draining` and `active`.
func (p *Pool) SetDrain(name string, drain bool) (*ClusterNode, error) {
	if !ValidateNodeName(name) {
		return nil, fmt.Errorf("%w: invalid node name", ErrInvalidNode)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.nodes[name]
	if !ok {
		return nil, ErrNodeNotFound
	}
	if drain {
		entry.node.Status = StatusDraining
	} else {
		entry.node.Status = StatusActive
	}
	cp := cloneNode(entry.node)
	return &cp, nil
}

// SelectNode picks the healthiest `active` node with `active_calls < max_calls`
// using weighted least-load scoring (`active_calls / max(1, weight)`).
func (p *Pool) SelectNode() (*ClusterNode, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	var best *ClusterNode
	for _, entry := range p.nodes {
		n := &entry.node
		if n.Status != StatusActive || !n.Healthy {
			continue
		}
		if n.MaxCalls <= 0 || n.ActiveCalls >= n.MaxCalls {
			continue
		}
		if best == nil || isBetterCandidate(n, best) {
			best = n
		}
	}
	if best == nil {
		return nil, ErrNoAvailableNode
	}
	cp := cloneNode(*best)
	return &cp, nil
}

// isBetterCandidate compares two eligible active nodes using exact
// cross-multiplication for `active_calls / max(1, weight)`, breaking ties by
// higher weight, lower active_calls, and lexicographical name.
func isBetterCandidate(a, b *ClusterNode) bool {
	wa := int64(maxInt(1, a.Weight))
	wb := int64(maxInt(1, b.Weight))
	lhs := int64(a.ActiveCalls) * wb
	rhs := int64(b.ActiveCalls) * wa
	if lhs != rhs {
		return lhs < rhs
	}
	if wa != wb {
		return wa > wb
	}
	if a.ActiveCalls != b.ActiveCalls {
		return a.ActiveCalls < b.ActiveCalls
	}
	return a.Name < b.Name
}

// BindCall associates callUUID with nodeName inside the bounded call map and
// adjusts ActiveCalls counters on known nodes.
func (p *Pool) BindCall(callUUID, nodeName string) error {
	callUUID = strings.TrimSpace(callUUID)
	nodeName = strings.TrimSpace(nodeName)
	if callUUID == "" || nodeName == "" || hasControlChars(callUUID) || !ValidateNodeName(nodeName) {
		return ErrInvalidCallBinding
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if prev, exists := p.callNodes[callUUID]; exists {
		if prev == nodeName {
			return nil
		}
		if prevEntry, ok := p.nodes[prev]; ok && prevEntry.node.ActiveCalls > 0 {
			prevEntry.node.ActiveCalls--
		}
		if nextEntry, ok := p.nodes[nodeName]; ok {
			nextEntry.node.ActiveCalls++
		}
		p.callNodes[callUUID] = nodeName
		return nil
	}

	if len(p.callNodes) >= p.maxCallBindings {
		return ErrCallBindingsFull
	}
	p.callNodes[callUUID] = nodeName
	if entry, ok := p.nodes[nodeName]; ok {
		entry.node.ActiveCalls++
	}
	return nil
}

// NodeForCall returns the cluster node name currently bound to callUUID.
func (p *Pool) NodeForCall(callUUID string) (string, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	name, ok := p.callNodes[callUUID]
	return name, ok
}

// UnbindCall removes callUUID from the call map (e.g. on hangup) and decrements
// the bound node's ActiveCalls counter.
func (p *Pool) UnbindCall(callUUID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	nodeName, ok := p.callNodes[callUUID]
	if !ok {
		return false
	}
	delete(p.callNodes, callUUID)
	if entry, exists := p.nodes[nodeName]; exists && entry.node.ActiveCalls > 0 {
		entry.node.ActiveCalls--
	}
	return true
}

// BoundCallCount returns the number of currently tracked call-to-node bindings.
func (p *Pool) BoundCallCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.callNodes)
}

// ReconcileNodeCalls drops any tracked call bindings on nodeName that are no
// longer present in activeUUIDs.
func (p *Pool) ReconcileNodeCalls(nodeName string, activeUUIDs map[string]bool) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	removed := 0
	for callUUID, bound := range p.callNodes {
		if bound != nodeName || activeUUIDs[callUUID] {
			continue
		}
		delete(p.callNodes, callUUID)
		removed++
		if entry, ok := p.nodes[nodeName]; ok && entry.node.ActiveCalls > 0 {
			entry.node.ActiveCalls--
		}
	}
	return removed
}

// UpdateHeartbeat updates a node's health, active call count, core UUID, and
// heartbeat timestamp. Passing activeCalls < 0 leaves ActiveCalls unchanged.
func (p *Pool) UpdateHeartbeat(name string, healthy bool, activeCalls int, coreUUID string, at time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.nodes[name]
	if !ok {
		return ErrNodeNotFound
	}
	entry.node.Healthy = healthy
	if activeCalls >= 0 {
		entry.node.ActiveCalls = activeCalls
	}
	if trimmed := strings.TrimSpace(coreUUID); trimmed != "" {
		entry.node.CoreUUID = trimmed
	}
	if at.IsZero() {
		at = p.nowFn().UTC()
	} else {
		at = at.UTC()
	}
	entry.node.LastHeartbeatAt = &at
	return nil
}

// ClientForNode returns the ESL client backing a named node.
func (p *Pool) ClientForNode(name string) (*esl.Client, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	entry, ok := p.nodes[name]
	if !ok {
		return nil, ErrNodeNotFound
	}
	return entry.client, nil
}

// ClientForCall returns the ESL client for the node bound to callUUID, falling
// back to SelectNode() when unbound.
func (p *Pool) ClientForCall(callUUID string) (*esl.Client, string, error) {
	p.mu.RLock()
	if nodeName, ok := p.callNodes[callUUID]; ok {
		if entry, exists := p.nodes[nodeName]; exists && entry.client != nil {
			client := entry.client
			p.mu.RUnlock()
			return client, nodeName, nil
		}
	}
	p.mu.RUnlock()

	selected, err := p.SelectNode()
	if err != nil {
		return nil, "", err
	}
	client, err := p.ClientForNode(selected.Name)
	if err != nil {
		return nil, "", err
	}
	return client, selected.Name, nil
}

// RenderDispatcherList renders a Kamailio dispatcher.list containing ONLY
// healthy `active` (non-draining, non-offline) nodes sorted by name.
func (p *Pool) RenderDispatcherList() string {
	p.mu.RLock()
	eligible := make([]ClusterNode, 0, len(p.nodes))
	for _, entry := range p.nodes {
		n := entry.node
		if n.Status != StatusActive || !n.Healthy {
			continue
		}
		eligible = append(eligible, n)
	}
	p.mu.RUnlock()

	sort.Slice(eligible, func(i, j int) bool {
		return eligible[i].Name < eligible[j].Name
	})

	var b strings.Builder
	b.WriteString("# Kamailio dispatcher.list generated by control-api\n")
	b.WriteString("# setid destination flags priority attrs\n")
	for _, n := range eligible {
		uri := n.SIPURI
		if uri == "" {
			uri = defaultSIPURI(n.ESLHost)
		}
		w := maxInt(1, n.Weight)
		maxLoad := n.MaxCalls
		if maxLoad <= 0 {
			maxLoad = DefaultMaxCalls
		}
		fmt.Fprintf(&b, "1 %s 0 0 weight=%d;maxload=%d\n", uri, w, maxLoad)
	}
	return b.String()
}

// MetricsSnapshot computes node counts by status, total active calls, and total
// active healthy capacity for Prometheus metrics exposition.
func (p *Pool) MetricsSnapshot() MetricsSummary {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var s MetricsSummary
	for _, entry := range p.nodes {
		n := entry.node
		switch n.Status {
		case StatusActive:
			s.ActiveNodes++
			if n.Healthy && n.MaxCalls > 0 {
				s.TotalCapacity += n.MaxCalls
			}
		case StatusDraining:
			s.DrainingNodes++
		case StatusOffline:
			s.OfflineNodes++
		}
		if n.ActiveCalls > 0 {
			s.TotalActiveCalls += n.ActiveCalls
		}
	}
	return s
}

// ValidateNodeName reports whether name is a safe cluster node identifier.
func ValidateNodeName(name string) bool {
	if hasControlChars(name) {
		return false
	}
	return nodeNameRe.MatchString(name)
}

// ValidateHost reports whether host is a valid hostname, IPv4, or IPv6 literal.
func ValidateHost(host string) bool {
	if host == "" || len(host) > 253 || hasControlChars(host) {
		return false
	}
	if strings.ContainsAny(host, " \t/\\;@") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return true
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// ValidateSIPURI reports whether uri is a safe SIP URI suitable for Kamailio dispatcher.list.
func ValidateSIPURI(uri string) bool {
	if uri == "" || hasControlChars(uri) || strings.ContainsAny(uri, " \t\r\n") {
		return false
	}
	return sipURIRe.MatchString(uri)
}

// ValidateStatus reports whether status is active, draining, or offline.
func ValidateStatus(status string) bool {
	return status == StatusActive || status == StatusDraining || status == StatusOffline
}

// ValidateRegion reports whether region is a safe identifier.
func ValidateRegion(region string) bool {
	if hasControlChars(region) {
		return false
	}
	return regionRe.MatchString(region)
}

func normalizeNode(in ClusterNode) (ClusterNode, error) {
	out := in
	out.Name = strings.TrimSpace(in.Name)
	out.ESLHost = strings.TrimSpace(in.ESLHost)
	out.SIPURI = strings.TrimSpace(in.SIPURI)
	out.Status = strings.ToLower(strings.TrimSpace(in.Status))
	out.Region = strings.TrimSpace(in.Region)
	out.CoreUUID = strings.TrimSpace(in.CoreUUID)

	if !ValidateNodeName(out.Name) {
		return ClusterNode{}, fmt.Errorf("%w: invalid name", ErrInvalidNode)
	}
	if !ValidateHost(out.ESLHost) {
		return ClusterNode{}, fmt.Errorf("%w: invalid esl_host", ErrInvalidNode)
	}
	if out.ESLPort == 0 {
		out.ESLPort = DefaultESLPort
	}
	if out.ESLPort < 1 || out.ESLPort > 65535 {
		return ClusterNode{}, fmt.Errorf("%w: esl_port must be 1..65535", ErrInvalidNode)
	}
	if out.SIPURI == "" {
		out.SIPURI = defaultSIPURI(out.ESLHost)
	}
	if !ValidateSIPURI(out.SIPURI) {
		return ClusterNode{}, fmt.Errorf("%w: invalid sip_uri", ErrInvalidNode)
	}
	if out.Weight == 0 {
		out.Weight = DefaultWeight
	}
	if out.Weight < 1 || out.Weight > maxWeight {
		return ClusterNode{}, fmt.Errorf("%w: weight must be 1..%d", ErrInvalidNode, maxWeight)
	}
	if out.MaxCalls == 0 {
		out.MaxCalls = DefaultMaxCalls
	}
	if out.MaxCalls < 1 || out.MaxCalls > maxCapacity {
		return ClusterNode{}, fmt.Errorf("%w: max_calls must be 1..%d", ErrInvalidNode, maxCapacity)
	}
	if out.ActiveCalls < 0 {
		return ClusterNode{}, fmt.Errorf("%w: active_calls must be >= 0", ErrInvalidNode)
	}
	if out.Status == "" {
		out.Status = StatusActive
	}
	if !ValidateStatus(out.Status) {
		return ClusterNode{}, fmt.Errorf("%w: status must be active, draining, or offline", ErrInvalidNode)
	}
	if out.Region == "" {
		out.Region = DefaultRegion
	}
	if !ValidateRegion(out.Region) {
		return ClusterNode{}, fmt.Errorf("%w: invalid region", ErrInvalidNode)
	}
	if hasControlChars(out.CoreUUID) {
		return ClusterNode{}, fmt.Errorf("%w: invalid core_uuid", ErrInvalidNode)
	}
	return out, nil
}

func defaultSIPURI(host string) string {
	return "sip:" + net.JoinHostPort(host, strconv.Itoa(DefaultSIPPort))
}

func splitHostPortDefault(hostPort string, defaultPort int) (string, int, bool) {
	if strings.Contains(hostPort, ":") {
		h, pStr, err := net.SplitHostPort(hostPort)
		if err != nil {
			// Could be a bare IPv6 literal without port.
			if ip := net.ParseIP(hostPort); ip != nil {
				return hostPort, defaultPort, true
			}
			return "", 0, false
		}
		port, err := strconv.Atoi(pStr)
		if err != nil || port < 1 || port > 65535 {
			return "", 0, false
		}
		return h, port, true
	}
	return hostPort, defaultPort, true
}

func cloneNode(n ClusterNode) ClusterNode {
	cp := n
	if n.LastHeartbeatAt != nil {
		ts := *n.LastHeartbeatAt
		cp.LastHeartbeatAt = &ts
	}
	return cp
}

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
