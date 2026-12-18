package agentcore

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	goredis "github.com/redis/go-redis/v9"
)

const (
	redisWorkWakeupChannel = "ai:agent:work:wakeup"
	natsWorkWakeupSubject  = "ai.agent.work.wakeup"
)

// WorkNotifier signals idle agent workers immediately when a Run is queued,
// resumed from approval, woken from a sub-agent, or cancelled, reducing
// scheduling latency from seconds of polling to sub-10ms without busy-looping.
type WorkNotifier interface {
	Notify(ctx context.Context)
	WaitCh() <-chan struct{}
}

// LocalWorkNotifier provides single-process non-blocking wakeup fan-out.
type LocalWorkNotifier struct {
	ch chan struct{}
}

// NewLocalWorkNotifier creates an in-process WorkNotifier with buffered wakeup
// tokens so one enqueued Run wakes one idle worker without thundering herd.
func NewLocalWorkNotifier() *LocalWorkNotifier {
	return &LocalWorkNotifier{ch: make(chan struct{}, 64)}
}

func (n *LocalWorkNotifier) Notify(_ context.Context) {
	if n == nil {
		return
	}
	select {
	case n.ch <- struct{}{}:
	default:
	}
}

func (n *LocalWorkNotifier) WaitCh() <-chan struct{} {
	if n == nil {
		return nil
	}
	return n.ch
}

// RedisWorkNotifier combines instant local wakeup with Redis Pub/Sub relay so
// multi-replica workers wake up immediately when another replica enqueues work.
type RedisWorkNotifier struct {
	local      *LocalWorkNotifier
	rdb        *goredis.Client
	instanceID string
	pubCh      chan struct{}
	closeOnce  sync.Once
}

// NewRedisWorkNotifier creates a cluster-aware WorkNotifier backed by Redis Pub/Sub.
// If rdb is nil, it degrades cleanly to local-only notification.
func NewRedisWorkNotifier(ctx context.Context, rdb *goredis.Client) *RedisWorkNotifier {
	n := &RedisWorkNotifier{
		local:      NewLocalWorkNotifier(),
		rdb:        rdb,
		instanceID: uuid.NewString(),
	}
	if rdb == nil {
		return n
	}
	if ctx == nil {
		ctx = context.Background()
	}
	n.pubCh = make(chan struct{}, 16)
	go n.runPublisher(ctx)
	go n.runSubscriber(ctx)
	return n
}

func (n *RedisWorkNotifier) Notify(_ context.Context) {
	if n == nil {
		return
	}
	n.local.Notify(context.Background())
	if n.pubCh != nil {
		select {
		case n.pubCh <- struct{}{}:
		default:
		}
	}
}

func (n *RedisWorkNotifier) WaitCh() <-chan struct{} {
	if n == nil {
		return nil
	}
	return n.local.WaitCh()
}

func (n *RedisWorkNotifier) runPublisher(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.pubCh:
			pubCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			_ = n.rdb.Publish(pubCtx, redisWorkWakeupChannel, n.instanceID).Err()
			cancel()
		}
	}
}

func (n *RedisWorkNotifier) runSubscriber(ctx context.Context) {
	backoff := 200 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return
		}
		ps := n.rdb.Subscribe(ctx, redisWorkWakeupChannel)
		if _, err := ps.Receive(ctx); err != nil {
			_ = ps.Close()
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 5*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = 200 * time.Millisecond
		msgCh := ps.Channel(goredis.WithChannelSize(32))
		closed := false
		for !closed {
			select {
			case <-ctx.Done():
				_ = ps.Close()
				return
			case msg, ok := <-msgCh:
				if !ok {
					closed = true
					break
				}
				if msg.Payload != n.instanceID {
					n.local.Notify(context.Background())
				}
			}
		}
		_ = ps.Close()
	}
}

// NATSWorkNotifier combines instant local wakeup with NATS Core pub/sub relay
// so multi-replica workers wake up immediately across a NATS mesh.
type NATSWorkNotifier struct {
	local      *LocalWorkNotifier
	nc         *nats.Conn
	instanceID string
	sub        *nats.Subscription
}

// NewNATSWorkNotifier creates a NATS-backed WorkNotifier. If nc is nil, it
// degrades cleanly to local-only notification.
func NewNATSWorkNotifier(ctx context.Context, nc *nats.Conn) *NATSWorkNotifier {
	n := &NATSWorkNotifier{
		local:      NewLocalWorkNotifier(),
		nc:         nc,
		instanceID: uuid.NewString(),
	}
	if nc == nil {
		return n
	}
	sub, err := nc.Subscribe(natsWorkWakeupSubject, func(msg *nats.Msg) {
		if string(msg.Data) != n.instanceID {
			n.local.Notify(context.Background())
		}
	})
	if err == nil {
		n.sub = sub
		if ctx != nil {
			go func() {
				<-ctx.Done()
				_ = sub.Unsubscribe()
			}()
		}
	}
	return n
}

func (n *NATSWorkNotifier) Notify(_ context.Context) {
	if n == nil {
		return
	}
	n.local.Notify(context.Background())
	if n.nc != nil {
		_ = n.nc.Publish(natsWorkWakeupSubject, []byte(n.instanceID))
	}
}

func (n *NATSWorkNotifier) WaitCh() <-chan struct{} {
	if n == nil {
		return nil
	}
	return n.local.WaitCh()
}
