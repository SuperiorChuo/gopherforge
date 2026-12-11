package main

import (
	"context"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/auth/internal/api"
	"github.com/go-admin-kit/services/auth/internal/config"
	authDAO "github.com/go-admin-kit/services/auth/internal/dao/auth"
	systemDAO "github.com/go-admin-kit/services/auth/internal/dao/system"
	"github.com/go-admin-kit/services/auth/internal/events"
	"github.com/go-admin-kit/services/auth/internal/middleware"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
	"github.com/go-admin-kit/services/auth/internal/pkg/runtimeconfig"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	"github.com/go-admin-kit/services/shared/pkg/auditevents"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	authdao "github.com/go-admin-kit/services/shared/pkg/authdao"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/cache"
	"github.com/go-admin-kit/services/shared/pkg/captcha"
	"github.com/go-admin-kit/services/shared/pkg/database"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/redis"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
)

func main() {
	bootstrap.Main(run)
}

func run(ctx context.Context) error {
	if err := config.Load(); err != nil {
		return fmt.Errorf("config load failed: %w", err)
	}
	jwt.SetConfig(jwt.JWTConfig{
		Secret:               config.Cfg.JWT.Secret,
		PreviousSecrets:      config.Cfg.JWT.PreviousSecrets,
		Issuer:               config.Cfg.JWT.Issuer,
		AccessTokenExpire:    config.Cfg.JWT.AccessTokenExpire,
		RefreshTokenExpire:   config.Cfg.JWT.RefreshTokenExpire,
		RefreshTokenRotation: config.Cfg.JWT.RefreshTokenRotation,
	})
	if err := authsecret.Configure(
		config.Cfg.Security.AuthSecretKeyID,
		config.Cfg.Security.AuthSecretEncryptionKey,
		config.Cfg.Security.AuthSecretPreviousKeys,
		config.Cfg.JWT.Secret,
	); err != nil {
		return fmt.Errorf("auth secretbox init failed: %w", err)
	}

	logCfg := config.Cfg.Logger
	logger.InitLogger(logCfg.FilePath, logCfg.Level, logCfg.MaxSize, logCfg.MaxBackups, logCfg.MaxAge)

	sh := graceful.New(graceful.WithTimeout(10 * time.Second))

	sh.Register("logger", func(ctx context.Context) error {
		return logger.Sync()
	})

	logger.Info("initializing database")
	if err := database.InitDatabase(database.Config{
		DSN:                    config.Cfg.Database.GetDSN(),
		Host:                   config.Cfg.Database.Host,
		Port:                   config.Cfg.Database.Port,
		DBName:                 config.Cfg.Database.DBName,
		MaxIdleConns:           config.Cfg.Database.MaxIdleConns,
		MaxOpenConns:           config.Cfg.Database.MaxOpenConns,
		ConnMaxLifetimeSeconds: config.Cfg.Database.ConnMaxLifetimeSeconds,
		ConnMaxIdleTimeSeconds: config.Cfg.Database.ConnMaxIdleTimeSeconds,
	}); err != nil {
		return fmt.Errorf("database initialization failed: %w", err)
	}
	if err := sharedaudit.Register(database.DB, sharedaudit.Config{
		Targets: []sharedaudit.Target{sharedaudit.UserTarget(&model.User{})},
	}); err != nil {
		return fmt.Errorf("audit trail plugin registration failed: %w", err)
	}

	if err := auditevents.Init(config.Cfg.NATS.URL); err != nil {
		logger.Warn("audit events publisher init failed（回退直写）", logger.Err(err))
	}

	consoleSessionService := authsvc.NewConsoleSessionServiceWithDB(database.DB)
	middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{
		Users:           authDAO.NewUserDAO(database.DB),
		Permissions:     authdao.NewPermissionDAO(database.DB),
		ConsoleSessions: &consoleSessionService,
	})
	runtimeconfig.SetSecurityPolicyStore(systemDAO.NewSettingDAO(database.DB))
	runtimeconfig.SetEmailNotificationStore(systemDAO.NewSettingDAO(database.DB))
	runtimeconfig.SetWebAuthnStore(systemDAO.NewSettingDAO(database.DB))

	sh.Register("database", func(ctx context.Context) error {
		return database.Close()
	})

	logger.Info("initializing redis")
	if err := redis.InitRedis(redis.Config{
		Host:     config.Cfg.Redis.Host,
		Port:     config.Cfg.Redis.Port,
		Password: config.Cfg.Redis.Password,
		DB:       config.Cfg.Redis.DB,
		PoolSize: config.Cfg.Redis.PoolSize,
	}); err != nil {
		return fmt.Errorf("redis initialization failed: %w", err)
	}
	jwt.SetRedis(redis.Client)
	captcha.SetStore(cache.NewCacheService())
	sh.Register("redis", func(ctx context.Context) error {
		return redis.Close()
	})

	lifecycleCtx, cancelLifecycle := context.WithCancel(ctx)
	sh.Register("lifecycle-cancel", func(ctx context.Context) error {
		cancelLifecycle()
		return nil
	})

	if err := runtimeconfig.DefaultSecurityPolicyReader().Refresh(ctx); err != nil {
		logger.Warn("security policy warmup failed", logger.Err(err))
	}

	runtimeConfigListener, err := runtimeconfig.StartInvalidationListener(lifecycleCtx)
	if err != nil {
		logger.Warn("runtime config invalidation listener start failed", logger.Err(err))
	} else {
		sh.Register("runtime-config-listener", func(ctx context.Context) error {
			return runtimeConfigListener.Close()
		})
	}

	if stopAuthL1, l1Err := cache.StartAuthCacheInvalidationSubscriber(lifecycleCtx, redis.Client); l1Err != nil {
		logger.Warn("auth L1 cache invalidation subscriber start failed（回退直连 Redis）", logger.Err(l1Err))
	} else {
		sh.Register("auth-l1-invalidation-subscriber", func(ctx context.Context) error {
			return stopAuthL1()
		})
	}

	publisher, err := events.ConnectRedis(redis.Client)
	if err != nil {
		logger.Warn("redis event publisher connect failed, auth events disabled", logger.Err(err))
	} else if publisher != nil {
		events.SetDefault(publisher)
		logger.Info("redis event publishing enabled")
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
		sh.Register("tracing", func(ctx context.Context) error {
			return shutdownTracing(ctx)
		})
	}

	deps := sharedapi.Dependencies{DB: database.DB, Redis: redis.Client}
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
		BeforeRateLimit: func(r *gin.Engine) {
			// Traefik ForwardAuth subrequest runs on every protected API call;
			// mount before RateLimiter/RequestLogger/CORS to avoid double-counting
			// rate_limit:<ip> with downstream services and double access logging.
			api.RegisterVerifyRouteWithDeps(r, deps)
		},
		RateLimiter: middleware.DynamicRateLimit(runtimeconfig.DefaultSecurityPolicyReader()),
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
	api.SetupAPIRoutesWithDeps(router, deps)

	return bootstrap.ListenAndServe(ctx, bootstrap.ServerOptions{
		Port:         config.Cfg.App.Port,
		Name:         config.Cfg.App.Name,
		Version:      config.Cfg.App.Version,
		Env:          config.Cfg.App.Env,
		Handler:      router,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}, sh)
}
