package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"reflect"
	"time"

	"gorm.io/gorm"

	identityv1 "github.com/go-admin-kit/services/api/gen/identity/v1"
	"github.com/go-admin-kit/services/identity/internal/api"
	"github.com/go-admin-kit/services/identity/internal/config"
	authDAO "github.com/go-admin-kit/services/identity/internal/dao/auth"
	systemDAO "github.com/go-admin-kit/services/identity/internal/dao/system"
	"github.com/go-admin-kit/services/identity/internal/middleware"
	localmodel "github.com/go-admin-kit/services/identity/internal/model"
	"github.com/go-admin-kit/services/identity/internal/pkg/runtimeconfig"
	authsvc "github.com/go-admin-kit/services/identity/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/identity/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/auditevents"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	authdao "github.com/go-admin-kit/services/shared/pkg/authdao"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/cache"
	"github.com/go-admin-kit/services/shared/pkg/database"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/grpcx"
	"github.com/go-admin-kit/services/shared/pkg/envsecret"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/redis"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	tenantscope "github.com/go-admin-kit/services/shared/pkg/tenant"
)

// startGRPCServer 启动 owner API gRPC 服务并注册 Consul（Phase 3）。
func startGRPCServer(ctx context.Context, grpcPort int, db *gorm.DB) (cleanup func(), err error) {
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", grpcPort))
	if err != nil {
		return nil, fmt.Errorf("grpc listen: %w", err)
	}
	srv := grpcx.NewServer()
	identityv1.RegisterIdentityServiceServer(srv, api.NewIdentityGRPC(db))
	go func() { _ = srv.Serve(lis) }()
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
		ServiceName: "identity-service",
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
	if err := tenantscope.Register(database.DB); err != nil {
		return fmt.Errorf("tenant scope plugin registration failed: %w", err)
	}
	if err := sharedaudit.Register(database.DB, sharedaudit.Config{
		Targets: []sharedaudit.Target{
			sharedaudit.UserTarget(&localmodel.User{}),
			sharedaudit.RoleTarget(&model.Role{}),
			sharedaudit.DepartmentTarget(&localmodel.Department{}),
		},
	}); err != nil {
		return fmt.Errorf("audit trail plugin registration failed: %w", err)
	}

	// Phase 2D：审计事件化——init 发布器（NATS 配置后走事件，否则回退直写）。
	if err := auditevents.Init(config.Cfg.NATS.URL); err != nil {
		logger.Warn("audit events publisher init failed（回退直写）", logger.Err(err))
	}
	consoleSessionService := authsvc.NewConsoleSessionServiceWithDB(database.DB)
	middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{
		Users:           authDAO.NewUserDAO(database.DB),
		Permissions:     authdao.NewPermissionDAO(database.DB),
		ConsoleSessions: &consoleSessionService,
	})
	authz.SetPersistence(authz.Persistence{
		Users:       sharedUserStore{inner: authDAO.NewUserDAO(database.DB)},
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

	if stopAuthL1, l1Err := cache.StartAuthCacheInvalidationSubscriber(lifecycleCtx, redis.Client); l1Err != nil {
		logger.Warn("auth L1 cache invalidation subscriber start failed（回退直连 Redis）", logger.Err(l1Err))
	} else {
		defer func() {
			if err := stopAuthL1(); err != nil {
				logger.Warn("auth L1 cache invalidation subscriber close failed", logger.Err(err))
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

	// Phase 3：owner API gRPC server（经 Consul 发现，供 notify/visibility/crm/bpm 调）。
	grpcPort := bootstrap.EnvInt("GRPC_PORT", 9083)
	grpcCleanup, err := startGRPCServer(ctx, grpcPort, database.DB)
	if err != nil {
		return fmt.Errorf("grpc server start failed: %w", err)
	}

	if config.Cfg.App.InternalToken == "" {
		logger.Warn("INTERNAL_TOKEN 未配置——owner 内部 API（/internal/*）将全部 fail-closed 503")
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

func registerAuthzScopedModels() {
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.User{}), authz.ScopeByUserEntity)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.File{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.OperationLog{}), authz.ScopeByOwner)
}

type sharedUserStore struct {
	inner interface {
		GetUserWithRolesContext(ctx context.Context, id uint) (*localmodel.User, error)
	}
}

func (s sharedUserStore) GetUserWithRolesContext(ctx context.Context, id uint) (*model.User, error) {
	user, err := s.inner.GetUserWithRolesContext(ctx, id)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, nil
	}
	return &model.User{
		ID:           user.ID,
		TenantID:     user.TenantID,
		Username:     user.Username,
		DepartmentID: user.DepartmentID,
		Roles:        user.Roles,
	}, nil
}
