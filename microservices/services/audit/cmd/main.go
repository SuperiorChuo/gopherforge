package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"reflect"
	"time"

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
	"github.com/go-admin-kit/services/shared/pkg/database"
	"github.com/go-admin-kit/services/shared/pkg/envsecret"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/grpcx"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/leader"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/notifyclient"
	"github.com/go-admin-kit/services/shared/pkg/outbox"
	"github.com/go-admin-kit/services/shared/pkg/redis"
	"github.com/go-admin-kit/services/shared/pkg/secretbox"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	tenantscope "github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"

	auditv1 "github.com/go-admin-kit/services/api/gen/audit/v1"
	"github.com/nats-io/nats.go"
	"gorm.io/gorm"
)

// startGRPCServer 启动 gRPC 服务并注册 Consul（Phase 1 服务发现试点）。
// CONSUL_ADDR=disabled 时跳过注册（本机/单测不依赖 Consul）；注册失败仅告警不阻断 HTTP。
func startGRPCServer(ctx context.Context, grpcPort int) (cleanup func(), err error) {
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", grpcPort))
	if err != nil {
		return nil, fmt.Errorf("grpc listen: %w", err)
	}
	srv := grpcx.NewServer()
	auditv1.RegisterAuditServiceServer(srv, api.NewAuditGRPC(database.DB))
	go func() {
		_ = srv.Serve(lis) // 退出时 GracefulStop 接管
	}()
	logger.Info("grpc server started", logger.Int("port", grpcPort))

	consulAddr := os.Getenv("CONSUL_ADDR")
	if consulAddr == "disabled" {
		return func() { srv.GracefulStop() }, nil
	}
	host := grpcx.LocalIP()
	if host == "" {
		host = "127.0.0.1"
	}
	deregister, regErr := grpcx.Register(consulAddr, grpcx.Instance{
		ServiceName: "audit-service",
		Host:        host,
		Port:        grpcPort,
	})
	if regErr != nil {
		logger.Warn("consul register failed（跳过，HTTP 不受影响）", logger.Err(regErr))
	}
	return func() {
		if deregister != nil {
			deregister()
		}
		srv.GracefulStop()
	}, nil
}

func main() {
	bootstrap.Main(run)
}

func run(ctx context.Context) error {
	if err := config.Load(); err != nil {
		return fmt.Errorf("config load failed: %w", err)
	}
	jwt.SetConfig(jwt.JWTConfig{
		Secret:               config.Cfg.JWT.Secret,
		PreviousSecrets:      jwt.ParsePreviousSecrets(envsecret.Get("JWT_PREVIOUS_SECRETS", "")),
		Issuer:               config.Cfg.JWT.Issuer,
		AccessTokenExpire:    config.Cfg.JWT.AccessTokenExpire,
		RefreshTokenExpire:   config.Cfg.JWT.RefreshTokenExpire,
		RefreshTokenRotation: config.Cfg.JWT.RefreshTokenRotation,
	})

	logCfg := config.Cfg.Logger
	defer bootstrap.SetupLogger(logCfg.FilePath, logCfg.Level, logCfg.MaxSize, logCfg.MaxBackups, logCfg.MaxAge)()

	closeDB, err := bootstrap.SetupDatabase(database.Config{
		DSN:                    config.Cfg.Database.GetDSN(),
		Host:                   config.Cfg.Database.Host,
		Port:                   config.Cfg.Database.Port,
		DBName:                 config.Cfg.Database.DBName,
		MaxIdleConns:           config.Cfg.Database.MaxIdleConns,
		MaxOpenConns:           config.Cfg.Database.MaxOpenConns,
		ConnMaxLifetimeSeconds: config.Cfg.Database.ConnMaxLifetimeSeconds,
		ConnMaxIdleTimeSeconds: config.Cfg.Database.ConnMaxIdleTimeSeconds,
	})
	if err != nil {
		return err
	}
	if err := authz.RegisterDataScopePlugin(database.DB); err != nil {
		return fmt.Errorf("data scope plugin registration failed: %w", err)
	}
	authz.SetDefaultDB(database.DB)
	registerAuthzScopedModels()
	webhookKey, err := config.WebhookEncryptionKey(config.Cfg)
	if err != nil {
		return err
	}
	var webhookKeyring *secretbox.Keyring
	if len(webhookKey) == 32 {
		webhookKeyring, err = secretbox.NewKeyring(secretbox.Key{ID: config.Cfg.Webhook.KeyID, Material: webhookKey})
		clear(webhookKey)
		if err != nil {
			return fmt.Errorf("initialize webhook keyring: %w", err)
		}
	}
	webhookPolicy := webhookx.Policy{AllowHTTP: config.Cfg.Webhook.AllowHTTP, AllowPrivate: config.Cfg.Webhook.AllowPrivate}
	systemsvc.ConfigureWebhookDefaults(webhookKeyring, webhookPolicy)
	// Phase 2D：审计事件消费者（订阅 audit.log.> 写 audit_svc）。
	// Phase 5：Outbox worker——投递 public.outbox_events → NATS（业务方同事务写入）。
	if natsURL := config.Cfg.NATS.URL; natsURL != "" {
		stopConsumer, err := events.StartConsumer(ctx, natsURL, database.DB)
		if err != nil {
			logger.Warn("audit events consumer start failed（跳过，直写审计不受影响）", logger.Err(err))
		} else {
			defer stopConsumer()
			logger.Info("audit events consumer started", logger.String("nats", natsURL))
		}
		if stopWorker, err := startOutboxWorker(ctx, natsURL, database.DB); err != nil {
			logger.Warn("outbox worker start failed（事务 Outbox 投递暂停）", logger.Err(err))
		} else if stopWorker != nil {
			defer stopWorker()
			logger.Info("outbox worker started")
		}
	}
	if err := tenantscope.Register(database.DB); err != nil {
		return fmt.Errorf("tenant scope plugin registration failed: %w", err)
	}
	consoleSessionService := authsvc.NewConsoleSessionServiceWithDB(database.DB)
	middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{
		Users:           authDAO.NewUserDAO(database.DB),
		Permissions:     authdao.NewPermissionDAO(database.DB),
		ConsoleSessions: &consoleSessionService,
	})
	authz.SetPersistence(authz.Persistence{
		Users:       authDAO.NewUserDAO(database.DB),
		Permissions: authdao.NewPermissionDAO(database.DB),
		DataScope:   authz.NewDatabaseDataScopeStore(database.DB),
	})
	runtimeconfig.SetSecurityPolicyStore(systemDAO.NewSettingDAO(database.DB))
	defer closeDB()

	closeRedis, err := bootstrap.SetupRedis(redis.Config{
		Host:     config.Cfg.Redis.Host,
		Port:     config.Cfg.Redis.Port,
		Password: config.Cfg.Redis.Password,
		DB:       config.Cfg.Redis.DB,
		PoolSize: config.Cfg.Redis.PoolSize,
	})
	if err != nil {
		return err
	}
	authz.SetRemoteCache(authz.NewGoRedisRemoteCache(redis.Client))
	defer closeRedis()

	lifecycleCtx, cancelLifecycle := context.WithCancel(ctx)
	defer cancelLifecycle()

	// Persist operation logs for the admin CRUD this service now owns.
	operationLogService := systemsvc.NewOperationLogServiceWithDB(database.DB)
	operationLogDone := middleware.StartOperationLogProcessor(lifecycleCtx, &operationLogService)
	defer func() {
		if err := bootstrap.StopOperationLogProcessor(cancelLifecycle, operationLogDone, 5*time.Second); err != nil {
			logger.Warn("operation log processor shutdown timeout", logger.Err(err))
		}
	}()

	// Consume auth-service login events, log retention cleaner, and security event detector
	// under singleton leader election so multi-replica audit-service never double-consumes or double-alerts.
	loginNotify := notifyclient.New(config.Cfg.Notify.APIBase, config.Cfg.Notify.Token)
	loginLogService := systemsvc.NewLoginLogServiceWithDB(database.DB).WithNotifier(loginNotify)
	notifyClient := notifyclient.New(config.Cfg.Notify.APIBase, config.Cfg.Notify.Token)
	sqlDB, _ := database.DB.DB()
	singletonDone := make(chan struct{})
	go func() {
		defer close(singletonDone)
		leader.RunSingleton(lifecycleCtx, leader.Options{
			Name:       "audit-singleton-workers",
			LockID:     211,
			DB:         sqlDB,
			DriverName: database.DB.Name(),
			Redis:      redis.Client,
		}, func(leaderCtx context.Context) {
			authEventConsumer, err := events.StartRedisLoginConsumer(leaderCtx, redis.Client, &loginLogService)
			if err != nil {
				logger.Warn("redis login event consumer start failed, login logs disabled", logger.Err(err))
			} else if authEventConsumer != nil {
				defer authEventConsumer.Close()
				logger.Info("redis login event consumer enabled")
			}
			if systemsvc.StartLogRetentionCleaner(leaderCtx, database.DB, &operationLogService, &loginLogService, systemsvc.LogRetentionOptions{
				RetentionDays: config.Cfg.Retention.LogRetentionDays,
				ScanInterval:  time.Duration(config.Cfg.Retention.LogRetentionScanIntervalSeconds) * time.Second,
			}) {
				logger.Info("log retention cleaner enabled",
					logger.Int("retention_days", config.Cfg.Retention.LogRetentionDays))
			}
			systemsvc.StartSecurityEventDetector(leaderCtx, database.DB, notifyClient, systemsvc.SecurityDetectorOptions{
				ScanInterval:        60 * time.Second,
				Window:              10 * time.Minute,
				WriteThreshold:      config.Cfg.SecurityDetect.WriteThreshold,
				PermissionThreshold: config.Cfg.SecurityDetect.PermissionThreshold,
				FailureThreshold:    config.Cfg.SecurityDetect.FailureThreshold,
				NotifyUserID:        1,
				NotifyURL:           "/system/security-events",
			})
			<-leaderCtx.Done()
		})
	}()
	defer func() {
		cancelLifecycle()
		<-singletonDone
	}()

	if worker := systemsvc.StartWebhookWorker(lifecycleCtx, database.DB, webhookKeyring, systemsvc.WebhookWorkerOptions{
		ScanInterval:   time.Duration(config.Cfg.Webhook.ScanIntervalSeconds) * time.Second,
		BatchSize:      config.Cfg.Webhook.BatchSize,
		MaxAttempts:    config.Cfg.Webhook.MaxAttempts,
		RequestTimeout: time.Duration(config.Cfg.Webhook.RequestTimeoutSeconds) * time.Second,
		Policy:         webhookPolicy,
	}); worker != nil {
		logger.Info("webhook delivery worker enabled")
	} else {
		logger.Warn("webhook delivery disabled: WEBHOOK_ENCRYPTION_KEY is not configured")
	}

	// Refresh cached department trees when another instance (or the monolith)
	// changes departments.
	departmentTreeListener, err := authz.StartDepartmentTreeInvalidationListener(lifecycleCtx)
	if err != nil {
		logger.Warn("department tree invalidation listener start failed", logger.Err(err))
	} else {
		defer func() {
			if err := departmentTreeListener.Close(); err != nil {
				logger.Warn("department tree invalidation listener close failed", logger.Err(err))
			}
		}()
	}

	// Warm up the runtime security policy cache; failures fall back to the
	// static config defaults on first request.
	if err := runtimeconfig.DefaultSecurityPolicyReader().Refresh(ctx); err != nil {
		logger.Warn("security policy warmup failed", logger.Err(err))
	}

	runtimeConfigListener, err := runtimeconfig.StartInvalidationListener(lifecycleCtx)
	if err != nil {
		logger.Warn("runtime config invalidation listener start failed", logger.Err(err))
	} else {
		defer func() {
			if err := runtimeConfigListener.Close(); err != nil {
				logger.Warn("runtime config invalidation listener close failed", logger.Err(err))
			}
		}()
	}

	tracingCfg := config.Cfg.Observability.Tracing
	shutdownTracing, err := bootstrap.InitTracing(ctx, bootstrap.TracingOptions{
		Enabled:      tracingCfg.Enabled,
		ServiceName:  tracingCfg.ServiceName,
		Environment:  tracingCfg.Environment,
		OTLPEndpoint: tracingCfg.OTLPEndpoint,
		SampleRatio:  tracingCfg.SampleRatio,
	})
	if err != nil {
		return err
	}
	if tracingCfg.Enabled {
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := shutdownTracing(ctx); err != nil {
				logger.Error("tracing shutdown failed", logger.Err(err))
			}
		}()
	}

	router, err := bootstrap.NewRouter(bootstrap.RouterOptions{
		Env:             config.Cfg.App.Env,
		TrustedProxies:  config.Cfg.Security.TrustedProxies,
		RequestIDHeader: config.Cfg.Observability.RequestIDHeader,
		Tracing: bootstrap.TracingOptions{
			Enabled:     tracingCfg.Enabled,
			ServiceName: tracingCfg.ServiceName,
		},
		SecurityHeaders: config.Cfg.Security.Headers.Enabled,
		SecurityHSTS:    config.Cfg.Security.Headers.HSTS,
		InstallMetrics:  true,
		DB:              database.DB,
		RateLimiter:     middleware.DynamicRateLimit(runtimeconfig.DefaultSecurityPolicyReader()),
		CORS: bootstrap.CORSOptions{
			AllowOrigins:     config.Cfg.CORS.AllowOrigins,
			AllowMethods:     config.Cfg.CORS.AllowMethods,
			AllowHeaders:     config.Cfg.CORS.AllowHeaders,
			ExposeHeaders:    config.Cfg.CORS.ExposeHeaders,
			AllowCredentials: config.Cfg.CORS.AllowCredentials,
			MaxAgeHours:      config.Cfg.CORS.MaxAge,
		},
	})
	if err != nil {
		return err
	}
	api.SetupRoutesWithDeps(router, sharedapi.Dependencies{DB: database.DB, Redis: redis.Client})

	grpcPort := bootstrap.EnvInt("GRPC_PORT", 9082)
	grpcCleanup, err := startGRPCServer(ctx, grpcPort)
	if err != nil {
		return fmt.Errorf("grpc server start failed: %w", err)
	}

	sh := graceful.New(graceful.WithTimeout(15 * time.Second))
	if grpcCleanup != nil {
		sh.Register("grpc", func(ctx context.Context) error {
			grpcCleanup()
			return nil
		})
	}
	return bootstrap.ListenAndServe(ctx, bootstrap.ServerOptions{
		Port:    config.Cfg.App.Port,
		Name:    config.Cfg.App.Name,
		Version: config.Cfg.App.Version,
		Env:     config.Cfg.App.Env,
		Handler: router,
	}, sh)
}

// startOutboxWorker 连接 NATS JetStream，轮询 outbox_events 并同步 Publish。
// 生产方（如 crm 开启 outbox.EnableTransactional）在业务事务内写入该表。
func startOutboxWorker(ctx context.Context, natsURL string, db *gorm.DB) (func(), error) {
	if natsURL == "" || db == nil {
		return nil, nil
	}
	nc, err := nats.Connect(natsURL,
		nats.Name("audit-outbox-worker"),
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
	// 与 auditevents 同 stream，确保 audit.log.> 与 operation.log.> 均可投递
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

func registerAuthzScopedModels() {
	authz.RegisterScopedModel(reflect.TypeOf(model.File{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.OperationLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginRiskEvent{}), authz.ScopeByOwner)
}
