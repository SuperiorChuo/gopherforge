package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"reflect"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/monitor/internal/api"
	"github.com/go-admin-kit/services/monitor/internal/config"
	authDAO "github.com/go-admin-kit/services/monitor/internal/dao/auth"
	monitordao "github.com/go-admin-kit/services/monitor/internal/dao/monitor"
	systemDAO "github.com/go-admin-kit/services/monitor/internal/dao/system"
	"github.com/go-admin-kit/services/monitor/internal/gateway"
	"github.com/go-admin-kit/services/monitor/internal/middleware"
	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"github.com/go-admin-kit/services/monitor/internal/pkg/runtimeconfig"
	authsvc "github.com/go-admin-kit/services/monitor/internal/service/auth"
	monitorSvc "github.com/go-admin-kit/services/monitor/internal/service/monitor"
	systemSvc "github.com/go-admin-kit/services/monitor/internal/service/system"
	authdao "github.com/go-admin-kit/services/shared/pkg/authdao"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/database"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/grpcx"
	"github.com/go-admin-kit/services/shared/pkg/leader"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/redis"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"

	monitorv1 "github.com/go-admin-kit/services/api/gen/monitor/v1"
	monitorapi "github.com/go-admin-kit/services/monitor/internal/api/monitor"
)

// @title           Go Admin Kit API
// @version         1.0
// @description     A Gin + GORM + Redis admin backend starter.
// @host            localhost:8081
// @BasePath        /api/v1
// @securityDefinitions.apikey Bearer
// @in              header
// @name            Authorization
// @description     Type "Bearer" followed by a space and JWT token.

func setupCORS(router *gin.Engine) {
	cfg := config.Cfg.CORS
	bootstrap.SetupCORS(router, config.Cfg.App.Env, bootstrap.CORSOptions{
		AllowOrigins:     cfg.AllowOrigins,
		AllowMethods:     cfg.AllowMethods,
		AllowHeaders:     cfg.AllowHeaders,
		ExposeHeaders:    cfg.ExposeHeaders,
		AllowCredentials: cfg.AllowCredentials,
		MaxAgeHours:      cfg.MaxAge,
	})
}

func configureGinWriters(env string) {
	bootstrap.ConfigureGinWriters(env)
}

// serveHTTPServer delegates to shared/pkg/bootstrap while preserving monitor/cmd test hooks.
func serveHTTPServer(ctx context.Context, server *http.Server, listener net.Listener, sh *graceful.Shutdowner) error {
	return bootstrap.ServeHTTPServer(ctx, server, listener, sh)
}

func startDepartmentTreeInvalidationListener(ctx context.Context) (io.Closer, error) {
	return authz.StartDepartmentTreeInvalidationListener(ctx)
}

func startRuntimeConfigInvalidationListener(ctx context.Context) (*redis.StringSubscriber, error) {
	return runtimeconfig.StartInvalidationListener(ctx)
}

func stopOperationLogProcessor(cancel context.CancelFunc, done <-chan struct{}, timeout time.Duration) error {
	return bootstrap.StopOperationLogProcessor(cancel, done, timeout)
}

type jobSchedulerShutdowner interface {
	Shutdown() context.Context
}

func shutdownJobScheduler(scheduler jobSchedulerShutdowner, timeout time.Duration) error {
	if scheduler == nil {
		return nil
	}
	ctx := scheduler.Shutdown()
	if ctx == nil {
		return nil
	}
	if timeout <= 0 {
		<-ctx.Done()
		return nil
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil
	case <-timer.C:
		return fmt.Errorf("job scheduler shutdown timed out after %s", timeout)
	}
}

// startGRPCServer 启动 gRPC 服务并注册 Consul（Phase 1 服务发现试点）。
// CONSUL_ADDR=disabled 时跳过注册（本机/单测不依赖 Consul）；注册失败仅告警不阻断 HTTP。
func startGRPCServer(ctx context.Context, grpcPort int) (cleanup func(), err error) {
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", grpcPort))
	if err != nil {
		return nil, fmt.Errorf("grpc listen: %w", err)
	}
	srv := grpcx.NewServer()
	monitorv1.RegisterMonitorServiceServer(srv, monitorapi.NewMonitorGRPC())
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
		ServiceName: "monitor-service",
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
	configPath := os.Getenv("CONFIG_FILE")
	if configPath == "" {
		configPath = "./configs/config.yaml"
	}
	if err := config.LoadConfig(configPath); err != nil {
		return fmt.Errorf("config load failed: %w", err)
	}
	if err := config.Validate(); err != nil {
		return fmt.Errorf("config validation failed: %w", err)
	}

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
	middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{
		Users:           authDAO.NewUserDAO(database.DB),
		Permissions:     authdao.NewPermissionDAO(database.DB),
		ConsoleSessions: authsvc.NewConsoleSessionServiceWithDB(database.DB),
	})
	authz.SetPersistence(authz.Persistence{
		Users:       authDAO.NewUserDAO(database.DB),
		Permissions: authdao.NewPermissionDAO(database.DB),
		DataScope:   authz.NewDatabaseDataScopeStore(database.DB),
	})
	runtimeconfig.SetSecurityPolicyStore(systemDAO.NewSettingDAO(database.DB))
	defer closeDB()

	lifecycleCtx, cancelLifecycle := context.WithCancel(ctx)
	defer cancelLifecycle()
	operationLogService := systemSvc.NewOperationLogServiceWithDB(database.DB)
	operationLogDone := middleware.StartOperationLogProcessor(lifecycleCtx, &operationLogService)
	defer func() {
		if err := stopOperationLogProcessor(cancelLifecycle, operationLogDone, 5*time.Second); err != nil {
			logger.Warn("operation log processor shutdown timeout", logger.Err(err))
		}
	}()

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

	departmentTreeListener, err := startDepartmentTreeInvalidationListener(lifecycleCtx)
	if err != nil {
		logger.Warn("department tree invalidation listener start failed", logger.Err(err))
	} else {
		defer func() {
			if err := departmentTreeListener.Close(); err != nil {
				logger.Warn("department tree invalidation listener close failed", logger.Err(err))
			}
		}()
	}

	runtimeConfigListener, err := startRuntimeConfigInvalidationListener(lifecycleCtx)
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

	gatewayService := gateway.NewService(database.DB, redis.Client, gateway.ConfigFromEnv())
	gatewayCtx, cancelGateway := context.WithCancel(lifecycleCtx)
	gatewayDone := make(chan struct{})
	go func() { defer close(gatewayDone); gatewayService.Run(gatewayCtx) }()
	defer func() { cancelGateway(); <-gatewayDone }()

	var metricsMW gin.HandlerFunc
	if config.Cfg.Observability.MetricsEnabled {
		metricsMW = middleware.Metrics()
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
		MetricsMW:       metricsMW,
		BeforeRateLimit: func(r *gin.Engine) {
			// Internal enforcement must not consume the console's global request quota.
			r.GET("/internal/gateway/check/:version/:key", gatewayService.Check)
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
	jobScheduler := monitorSvc.InitJobServiceWithRedis(database.DB, redis.Client)
	alertService := monitorSvc.NewAlertService(database.DB, redis.Client)
	sqlDB, _ := database.DB.DB()
	singletonDone := make(chan struct{})
	go func() {
		defer close(singletonDone)
		leader.RunSingleton(lifecycleCtx, leader.Options{
			Name:       "monitor-singleton-workers",
			LockID:     201,
			DB:         sqlDB,
			DriverName: database.DB.Name(),
			Redis:      redis.Client,
		}, func(leaderCtx context.Context) {
			alertEvaluator := monitorSvc.StartAlertEvaluator(leaderCtx, alertService, monitorSvc.DefaultAlertEvaluationInterval)
			metricSampler := monitorSvc.StartMetricSampler(
				leaderCtx,
				monitorSvc.NewDefaultAlertMetricCollector(database.DB, redis.Client),
				monitordao.NewMetricSampleDAO(database.DB),
				monitorSvc.DefaultSamplingInterval,
			)
			<-leaderCtx.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := alertEvaluator.Shutdown(shutdownCtx); err != nil {
				logger.Warn("alert evaluator shutdown timeout", logger.Err(err))
			}
			if err := metricSampler.Shutdown(shutdownCtx); err != nil {
				logger.Warn("metric sampler shutdown timeout", logger.Err(err))
			}
		})
	}()
	api.SetupRoutesWithGateway(router, sharedapi.Dependencies{DB: database.DB, Redis: redis.Client}, gatewayService)
	defer func() {
		cancelLifecycle()
		<-singletonDone
	}()
	defer func() {
		if err := shutdownJobScheduler(jobScheduler, 5*time.Second); err != nil {
			logger.Warn("job scheduler shutdown timeout", logger.Err(err))
		}
	}()

	grpcPort := bootstrap.EnvInt("GRPC_PORT", 9081)
	grpcCleanup, err := startGRPCServer(ctx, grpcPort)
	if err != nil {
		return fmt.Errorf("grpc server start failed: %w", err)
	}

	port := config.Cfg.App.Port
	server := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: router}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return fmt.Errorf("server listen failed: %w", err)
	}
	bootstrap.PrintStartupBanner(config.Cfg.App.Name, config.Cfg.App.Version, config.Cfg.App.Env, port)
	sh := graceful.New(graceful.WithTimeout(15 * time.Second))
	if grpcCleanup != nil {
		sh.Register("grpc", func(ctx context.Context) error {
			grpcCleanup()
			return nil
		})
	}
	signalCtx, stopSignals := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	logger.Info("server listening", logger.String("addr", server.Addr))
	if err := serveHTTPServer(signalCtx, server, listener, sh); err != nil {
		return fmt.Errorf("server start failed: %w", err)
	}
	return nil
}

func registerAuthzScopedModels() {
	authz.RegisterScopedModel(reflect.TypeOf(model.File{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.OperationLog{}), authz.ScopeByOwner)
}
