package redis

import (
	"context"
	"fmt"
	"sync"

	"github.com/go-admin-kit/services/shared/pkg/logger"
	goredis "github.com/redis/go-redis/v9"
)

var (
	Client *goredis.Client
)

// Config describes Redis connection settings for infrastructure services.
type Config struct {
	Host     string
	Port     int
	Password string
	DB       int
	PoolSize int
}

type StringSubscriber struct {
	cancel  context.CancelFunc
	channel string
	pubsub  *goredis.PubSub
	closeFn func() error
	once    sync.Once
	err     error
	done    chan struct{}
}

// NewStringSubscriber wraps a custom teardown callback in a StringSubscriber
// handle, allowing higher-level packages to multiplex a shared Pub/Sub
// subscription while preserving the idempotent Close lifecycle contract.
func NewStringSubscriber(closeFn func() error) *StringSubscriber {
	return &StringSubscriber{closeFn: closeFn}
}

// InitRedis initializes the process-wide Redis client.
func InitRedis(cfg Config) error {
	client, _, err := NewClient(cfg)
	if err != nil {
		return err
	}
	if client == nil {
		return fmt.Errorf("missing Redis host or Sentinel configuration")
	}
	if err := client.Ping(context.Background()).Err(); err != nil {
		_ = client.Close()
		return fmt.Errorf("failed to connect redis: %w", err)
	}
	Client = client
	logger.Info("redis connected",
		logger.String("address", client.Options().Addr),
		logger.Int("database", cfg.DB),
	)
	return nil
}

func PublishString(ctx context.Context, channel, payload string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if Client == nil {
		return fmt.Errorf("redis client is nil")
	}

	return Client.Publish(ctx, channel, payload).Err()
}

func StartSubscriber(ctx context.Context, channel string, handler func(context.Context, string)) (*StringSubscriber, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if Client == nil {
		return nil, fmt.Errorf("redis client is nil")
	}

	subCtx, cancel := context.WithCancel(ctx)
	pubsub := Client.Subscribe(subCtx, channel)
	if _, err := pubsub.Receive(subCtx); err != nil {
		cancel()
		_ = pubsub.Close()
		return nil, err
	}

	subscriber := &StringSubscriber{
		cancel:  cancel,
		channel: channel,
		pubsub:  pubsub,
		done:    make(chan struct{}),
	}

	go func() {
		defer close(subscriber.done)
		receiveChannel := pubsub.Channel()
		for {
			select {
			case <-subCtx.Done():
				return
			case message, ok := <-receiveChannel:
				if !ok {
					if logger.Logger != nil && subCtx.Err() == nil {
						logger.Warn("redis subscriber channel closed", logger.String("channel", subscriber.channel))
					}
					return
				}
				if handler != nil {
					handler(subCtx, message.Payload)
				}
			}
		}
	}()

	return subscriber, nil
}

func (s *StringSubscriber) Close() error {
	if s == nil {
		return nil
	}

	s.once.Do(func() {
		if s.closeFn != nil {
			s.err = s.closeFn()
			return
		}
		s.cancel()
		s.err = s.pubsub.Close()
		<-s.done
	})

	return s.err
}

func Close() error {
	if Client == nil {
		return nil
	}

	err := Client.Close()
	Client = nil
	return err
}
