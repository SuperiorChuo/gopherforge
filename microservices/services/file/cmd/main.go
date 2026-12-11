package main

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/go-admin-kit/services/file/internal/api"
	"github.com/go-admin-kit/services/file/internal/config"
	authDAO "github.com/go-admin-kit/services/file/internal/dao/auth"
	systemDAO "github.com/go-admin-kit/services/file/internal/dao/system"
	"github.com/go-admin-kit/services/file/internal/middleware"
	localmodel "github.com/go-admin-kit/services/file/internal/model"
	"github.com/go-admin-kit/services/file/internal/pkg/runtimeconfig"
	authsvc "github.com/go-admin-kit/services/file/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/file/internal/service/system"
	authdao "github.com/go-admin-kit/services/shared/pkg/authdao"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/database"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/envsecret"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	"github.com/go-admin-kit/services/shared/pkg/redis"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	tenantscope "github.com/go-admin-kit/services/shared/pkg/tenant"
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

	return bootstrap.ListenAndServe(ctx, bootstrap.ServerOptions{
		Port:    config.Cfg.App.Port,
		Name:    config.Cfg.App.Name,
		Version: config.Cfg.App.Version,
		Env:     config.Cfg.App.Env,
		Handler: router,
	}, graceful.New(graceful.WithTimeout(15*time.Second)))
}

func registerAuthzScopedModels() {
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.File{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.OperationLog{}), authz.ScopeByOwner)
}
