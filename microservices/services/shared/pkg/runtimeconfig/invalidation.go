// Package runtimeconfig contains shared infrastructure for runtime setting
// invalidation. Setting keys and refresh behavior remain owned by each service.
package runtimeconfig

import (
	"context"
	"fmt"
	"sync"

	redisstore "github.com/go-admin-kit/services/shared/pkg/redis"
	goredis "github.com/redis/go-redis/v9"
)

// InvalidationChannel is the cross-service channel used for runtime setting
// cache invalidations. Every service may subscribe to the same channel while
// only handling the keys it actually consumes.
const InvalidationChannel = "go_admin_kit:runtime_config:invalidate"

// InvalidationHandler binds service-owned key filtering and refresh behavior to
// the shared Redis lifecycle. A nil IsSupported function means no key is
// supported, which keeps an incompletely wired handler fail-closed.
type InvalidationHandler struct {
	Channel     string
	IsSupported func(string) bool
	Refresh     func(context.Context, string) error
}

// Publish sends a supported setting key to the shared invalidation channel.
// Unsupported keys are ignored so a service cannot publish a setting it does
// not own.
func (h InvalidationHandler) Publish(ctx context.Context, key string) error {
	if !h.supported(key) {
		return nil
	}
	return redisstore.PublishString(ctx, h.channel(), key)
}

// Start subscribes to the shared invalidation channel and refreshes supported
// keys. Callers sharing the same Redis client and channel share a single
// in-process Pub/Sub subscription via a ref-counted fan-out hub, avoiding
// redundant Redis connections in multi-module hosts such as allinone. Refresh
// errors intentionally remain best-effort, matching the existing service
// behavior: the next TTL expiry or explicit read retries.
func (h InvalidationHandler) Start(ctx context.Context) (*redisstore.StringSubscriber, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client := redisstore.Client
	if client == nil {
		return nil, fmt.Errorf("redis client is nil")
	}
	return invalidationHubs.subscribe(ctx, client, h.channel(), h)
}

func (h InvalidationHandler) channel() string {
	if h.Channel == "" {
		return InvalidationChannel
	}
	return h.Channel
}

func (h InvalidationHandler) supported(key string) bool {
	return h.IsSupported != nil && h.IsSupported(key)
}

var (
	startRedisSubscriber = redisstore.StartSubscriber
	invalidationHubs     = &invalidationHubManager{
		hubs: make(map[invalidationHubKey]*invalidationHub),
	}
)

type invalidationHubKey struct {
	client  *goredis.Client
	channel string
}

// invalidationHubManager owns one shared Redis Pub/Sub hub per (client, channel).
// Lock ordering invariant: manager.mu MUST always be acquired before hub.mu.
type invalidationHubManager struct {
	mu   sync.Mutex
	hubs map[invalidationHubKey]*invalidationHub
}

type invalidationSubscription struct {
	id      uint64
	ctx     context.Context
	cancel  context.CancelFunc
	handler InvalidationHandler
	done    chan struct{}
}

type invalidationHub struct {
	key     invalidationHubKey
	manager *invalidationHubManager

	ready chan struct{}
	err   error

	mu         sync.Mutex
	pending    int
	nextID     uint64
	subs       map[uint64]*invalidationSubscription
	underlying *redisstore.StringSubscriber
	closing    bool
	closeErr   error
	closed     chan struct{}
}

func (m *invalidationHubManager) subscribe(
	ctx context.Context,
	client *goredis.Client,
	channel string,
	handler InvalidationHandler,
) (*redisstore.StringSubscriber, error) {
	key := invalidationHubKey{client: client, channel: channel}

	m.mu.Lock()
	hub, exists := m.hubs[key]
	isCreator := false
	if !exists {
		hub = &invalidationHub{
			key:     key,
			manager: m,
			ready:   make(chan struct{}),
			subs:    make(map[uint64]*invalidationSubscription),
			closed:  make(chan struct{}),
		}
		hub.pending = 1
		m.hubs[key] = hub
		isCreator = true
	} else {
		hub.mu.Lock()
		hub.pending++
		hub.mu.Unlock()
	}
	m.mu.Unlock()

	if isCreator {
		sub, err := startRedisSubscriber(context.Background(), channel, hub.dispatch)
		if err != nil {
			m.mu.Lock()
			hub.mu.Lock()
			hub.err = err
			hub.pending--
			if m.hubs[key] == hub {
				delete(m.hubs, key)
			}
			hub.closing = true
			close(hub.closed)
			hub.mu.Unlock()
			m.mu.Unlock()
			close(hub.ready)
			return nil, err
		}

		hub.mu.Lock()
		hub.underlying = sub
		hub.mu.Unlock()
		close(hub.ready)
	} else {
		select {
		case <-hub.ready:
		case <-ctx.Done():
			_ = hub.releasePending()
			return nil, ctx.Err()
		}
		if hub.err != nil {
			_ = hub.releasePending()
			return nil, hub.err
		}
	}

	if err := ctx.Err(); err != nil {
		_ = hub.releasePending()
		return nil, err
	}

	subCtx, subCancel := context.WithCancel(ctx)
	watchDone := make(chan struct{})

	m.mu.Lock()
	hub.mu.Lock()
	hub.pending--
	hub.nextID++
	id := hub.nextID
	hub.subs[id] = &invalidationSubscription{
		id:      id,
		ctx:     subCtx,
		cancel:  subCancel,
		handler: handler,
		done:    watchDone,
	}
	hub.mu.Unlock()
	m.mu.Unlock()

	go func() {
		defer close(watchDone)
		defer subCancel()
		<-subCtx.Done()
		_ = hub.unsubscribe(id)
	}()

	return redisstore.NewStringSubscriber(func() error {
		subCancel()
		err := hub.unsubscribe(id)
		<-watchDone
		return err
	}), nil
}

func (m *invalidationHubManager) activeCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.hubs)
}

func (h *invalidationHub) dispatch(_ context.Context, payload string) {
	h.mu.Lock()
	targets := make([]*invalidationSubscription, 0, len(h.subs))
	for _, sub := range h.subs {
		if sub.ctx.Err() == nil {
			targets = append(targets, sub)
		}
	}
	h.mu.Unlock()

	for _, sub := range targets {
		if sub.ctx.Err() != nil {
			continue
		}
		if sub.handler.supported(payload) && sub.handler.Refresh != nil {
			_ = sub.handler.Refresh(sub.ctx, payload)
		}
	}
}

func (h *invalidationHub) releasePending() error {
	var underlying *redisstore.StringSubscriber
	shouldClose := false
	waitClosed := false

	h.manager.mu.Lock()
	h.mu.Lock()
	if h.pending > 0 {
		h.pending--
	}
	if len(h.subs) == 0 && h.pending == 0 && h.underlying != nil && !h.closing {
		h.closing = true
		if h.manager.hubs[h.key] == h {
			delete(h.manager.hubs, h.key)
		}
		underlying = h.underlying
		shouldClose = true
	} else if h.closing {
		waitClosed = true
	}
	h.mu.Unlock()
	h.manager.mu.Unlock()

	if shouldClose {
		return h.closeUnderlying(underlying)
	}
	if waitClosed {
		<-h.closed
		return h.closeErr
	}
	return nil
}

func (h *invalidationHub) unsubscribe(id uint64) error {
	var underlying *redisstore.StringSubscriber
	shouldClose := false
	waitClosed := false

	h.manager.mu.Lock()
	h.mu.Lock()
	delete(h.subs, id)
	if len(h.subs) == 0 && h.pending == 0 && !h.closing {
		h.closing = true
		if h.manager.hubs[h.key] == h {
			delete(h.manager.hubs, h.key)
		}
		underlying = h.underlying
		shouldClose = true
	} else if h.closing {
		waitClosed = true
	}
	h.mu.Unlock()
	h.manager.mu.Unlock()

	if shouldClose {
		return h.closeUnderlying(underlying)
	}
	if waitClosed {
		<-h.closed
		return h.closeErr
	}
	return nil
}

func (h *invalidationHub) closeUnderlying(underlying *redisstore.StringSubscriber) error {
	var err error
	if underlying != nil {
		err = underlying.Close()
	}
	h.closeErr = err
	close(h.closed)
	return err
}
