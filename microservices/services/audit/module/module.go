// Package module exposes audit-service route mounting, gRPC registration, and
// singleton/replica background workers for Dual-Mode Modular Monolith (cmd/allinone)
// builds without exposing internal packages.
package module

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	auditv1 "github.com/go-admin-kit/services/api/gen/audit/v1"
	"github.com/go-admin-kit/services/audit/internal/api"
	"github.com/go-admin-kit/services/audit/internal/config"
	authDAO "github.com/go-admin-kit/services/audit/internal/dao/auth"
	systemDAO "github.com/go-admin-kit/services/audit/internal/dao/system"
	"github.com/go-admin-kit/services/audit/internal/events"
	"github.com/go-admin-kit/services/audit/internal/middleware"
	localmodel "github.com/go-admin-kit/services/audit/internal/model"
	"github.com/go-admin-kit/services/audit/internal/pkg/runtimeconfig"
	authsvc "github.com/go-admin-kit/services/audit/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/audit/internal/service/system"
	authdao "github.com/go-admin-kit/services/shared/pkg/authdao"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/notifyclient"
	"github.com/go-admin-kit/services/shared/pkg/outbox"
	"github.com/go-admin-kit/services/shared/pkg/secretbox"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
	"github.com/nats-io/nats.go"
	"google.golang.org/grpc"
	"gorm.io/gorm"
)

var (
	webhookMu      sync.Mutex
	webhookKeyring *secretbox.Keyring
	webhookPolicy  webhookx.Policy
)

// Mount wires audit dependencies and mounts audit routes onto router.
func Mount(router *gin.Engine, deps sharedapi.Dependencies) {
	if err := config.Load(); err != nil {
		logger.Warn("allinone/audit: config load failed (using defaults)", logger.Err(err))
	}
	authz.RegisterScopedModel(reflect.TypeOf(model.File{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.OperationLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginRiskEvent{}), authz.ScopeByOwner)

	var kr *secretbox.Keyring
	if key, err := config.WebhookEncryptionKey(config.Cfg); err != nil {
		logger.Warn("allinone/audit: webhook encryption key load failed", logger.Err(err))
	} else if len(key) == 32 {
		kr, err = secretbox.NewKeyring(secretbox.Key{ID: config.Cfg.Webhook.KeyID, Material: key})
		clear(key)
		if err != nil {
			logger.Warn("allinone/audit: webhook keyring init failed", logger.Err(err))
		}
	}
	pol := webhookx.Policy{
		AllowHTTP:    config.Cfg.Webhook.AllowHTTP,
		AllowPrivate: config.Cfg.Webhook.AllowPrivate,
	}
	systemsvc.ConfigureWebhookDefaults(kr, pol)
	webhookMu.Lock()
	webhookKeyring = kr
	webhookPolicy = pol
	webhookMu.Unlock()

	if deps.DB != nil {
		sessions := authsvc.NewConsoleSessionServiceWithDB(deps.DB)
		middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{
			Users:           authDAO.NewUserDAO(deps.DB),
			Permissions:     authdao.NewPermissionDAO(deps.DB),
			ConsoleSessions: &sessions,
		})
		runtimeconfig.SetSecurityPolicyStore(systemDAO.NewSettingDAO(deps.DB))
	}
	api.SetupRoutesWithDeps(router, deps)
}

// RegisterGRPC registers the audit gRPC server onto srv.
func RegisterGRPC(srv *grpc.Server, db *gorm.DB) {
	if srv != nil && db != nil {
		auditv1.RegisterAuditServiceServer(srv, api.NewAuditGRPC(db))
	}
}

// StartWorkers starts per-replica audit operation log processor and config listener.
func StartWorkers(ctx context.Context, deps sharedapi.Dependencies) func() {
	var cleanups []func()
	if deps.DB != nil {
		opCtx, cancelOp := context.WithCancel(ctx)
		opSvc := systemsvc.NewOperationLogServiceWithDB(deps.DB)
		opDone := middleware.StartOperationLogProcessor(opCtx, &opSvc)
		cleanups = append(cleanups, func() {
			_ = bootstrap.StopOperationLogProcessor(cancelOp, opDone, 5*time.Second)
		})
		_ = runtimeconfig.DefaultSecurityPolicyReader().Refresh(ctx)
	}
	if deps.Redis != nil {
		if listener, err := runtimeconfig.StartInvalidationListener(ctx); err != nil {
			logger.Warn("allinone/audit: runtime config invalidation listener failed", logger.Err(err))
		} else {
			cleanups = append(cleanups, func() { _ = listener.Close() })
		}
	}
	return func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}
}

// StartSingletonWorkers starts leader-only audit background workers: NATS
// JetStream audit/operation-log consumer, transactional outbox publisher,
// Redis login event consumer, webhook delivery worker, log retention cleaner,
// and security event detector.
func StartSingletonWorkers(ctx context.Context, deps sharedapi.Dependencies, natsURL string) func() {
	var cleanups []func()
	if deps.DB == nil {
		return func() {}
	}

	workerCtx, cancel := context.WithCancel(ctx)
	cleanups = append(cleanups, cancel)

	notifyClient := notifyclient.New(config.Cfg.Notify.APIBase, config.Cfg.Notify.Token)
	opSvc := systemsvc.NewOperationLogServiceWithDB(deps.DB)
	loginLogSvc := systemsvc.NewLoginLogServiceWithDB(deps.DB).WithNotifier(notifyClient)

	if deps.Redis != nil {
		if consumer, err := events.StartRedisLoginConsumer(workerCtx, deps.Redis, &loginLogSvc); err != nil {
			logger.Warn("allinone/audit: redis login consumer start failed", logger.Err(err))
		} else if consumer != nil {
			cleanups = append(cleanups, consumer.Close)
		}
	}

	if natsURL != "" {
		if stopConsumer, err := events.StartConsumer(workerCtx, natsURL, deps.DB); err != nil {
			logger.Warn("allinone/audit: NATS audit consumer start failed", logger.Err(err))
		} else if stopConsumer != nil {
			cleanups = append(cleanups, stopConsumer)
		}
		if stopOutbox, err := startOutboxWorker(workerCtx, natsURL, deps.DB); err != nil {
			logger.Warn("allinone/audit: outbox worker start failed", logger.Err(err))
		} else if stopOutbox != nil {
			cleanups = append(cleanups, stopOutbox)
		}
	}

	systemsvc.StartLogRetentionCleaner(workerCtx, deps.DB, &opSvc, &loginLogSvc, systemsvc.LogRetentionOptions{
		RetentionDays: config.Cfg.Retention.LogRetentionDays,
		ScanInterval:  time.Duration(config.Cfg.Retention.LogRetentionScanIntervalSeconds) * time.Second,
	})

	webhookMu.Lock()
	kr := webhookKeyring
	pol := webhookPolicy
	webhookMu.Unlock()
	if worker := systemsvc.StartWebhookWorker(workerCtx, deps.DB, kr, systemsvc.WebhookWorkerOptions{
		ScanInterval:   time.Duration(config.Cfg.Webhook.ScanIntervalSeconds) * time.Second,
		BatchSize:      config.Cfg.Webhook.BatchSize,
		MaxAttempts:    config.Cfg.Webhook.MaxAttempts,
		RequestTimeout: time.Duration(config.Cfg.Webhook.RequestTimeoutSeconds) * time.Second,
		Policy:         pol,
	}); worker != nil {
		logger.Info("allinone/audit: webhook delivery worker enabled")
	}

	systemsvc.StartSecurityEventDetector(workerCtx, deps.DB, notifyClient, systemsvc.SecurityDetectorOptions{
		ScanInterval:        60 * time.Second,
		Window:              10 * time.Minute,
		WriteThreshold:      config.Cfg.SecurityDetect.WriteThreshold,
		PermissionThreshold: config.Cfg.SecurityDetect.PermissionThreshold,
		FailureThreshold:    config.Cfg.SecurityDetect.FailureThreshold,
		NotifyUserID:        1,
		NotifyURL:           "/system/security-events",
	})

	return func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}
}

func startOutboxWorker(ctx context.Context, natsURL string, db *gorm.DB) (func(), error) {
	nc, err := nats.Connect(natsURL,
		nats.Name("allinone-outbox-worker"),
		nats.MaxReconnects(-1),
		nats.Timeout(3*time.Second),
	)
	if err != nil {
		return nil, fmt.Errorf("nats connect: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("jetstream: %w", err)
	}
	if _, err := js.StreamInfo("audit_events"); err != nil {
		if _, err := js.AddStream(&nats.StreamConfig{
			Name:      "audit_events",
			Subjects:  []string{"audit.log.>", "operation.log.>"},
			Storage:   nats.FileStorage,
			Retention: nats.LimitsPolicy,
			MaxAge:    7 * 24 * time.Hour,
		}); err != nil {
			nc.Close()
			return nil, fmt.Errorf("ensure stream: %w", err)
		}
	}
	pub := outbox.PublisherFunc(func(ctx context.Context, event outbox.Event) error {
		_, err := js.Publish(event.Subject, event.Payload, nats.MsgId(event.MessageID()), nats.Context(ctx))
		return err
	})
	stop := outbox.StartWorker(ctx, db, pub, outbox.Options{
		PollInterval: 2 * time.Second,
		BatchSize:    256,
		MaxAttempts:  8,
		Logger: func(format string, args ...any) {
			logger.Info(fmt.Sprintf(format, args...))
		},
	})
	return func() {
		stop()
		nc.Close()
	}, nil
}
