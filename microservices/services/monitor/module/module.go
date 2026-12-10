// Package module exposes monitor-service route mounting, gRPC registration,
// and singleton/replica background workers for Dual-Mode Modular Monolith
// (cmd/allinone) builds without exposing internal packages.
package module

import (
	"context"
	"os"
	"reflect"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	monitorv1 "github.com/go-admin-kit/services/api/gen/monitor/v1"
	"github.com/go-admin-kit/services/monitor/internal/api"
	monitorapi "github.com/go-admin-kit/services/monitor/internal/api/monitor"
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
	"github.com/go-admin-kit/services/shared/pkg/logger"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	"google.golang.org/grpc"
)

var (
	monMu     sync.Mutex
	cfgLoaded bool
	sharedGW  *gateway.Service
)

func ensureConfigLoaded() {
	monMu.Lock()
	defer monMu.Unlock()
	if cfgLoaded {
		return
	}
	cfgLoaded = true
	configPath := os.Getenv("CONFIG_FILE")
	if configPath == "" {
		configPath = "./configs/config.yaml"
	}
	if err := config.LoadConfig(configPath); err != nil {
		logger.Warn("allinone/monitor: config yaml load skipped", logger.String("path", configPath), logger.Err(err))
	}
}

func ensureGatewayService(deps sharedapi.Dependencies) *gateway.Service {
	monMu.Lock()
	defer monMu.Unlock()
	if sharedGW != nil {
		return sharedGW
	}
	if deps.DB != nil {
		sharedGW = gateway.NewService(deps.DB, deps.Redis, gateway.ConfigFromEnv())
	}
	return sharedGW
}

// RegisterBeforeRateLimit registers /internal/gateway/check/:version/:key before
// rate limiting and in-process auth middleware so Traefik gateway policy checks
// never consume global API quotas.
func RegisterBeforeRateLimit(router *gin.Engine, deps sharedapi.Dependencies) {
	ensureConfigLoaded()
	if gwSvc := ensureGatewayService(deps); gwSvc != nil {
		router.GET("/internal/gateway/check/:version/:key", gwSvc.Check)
	}
}

// Mount wires monitor dependencies and mounts monitor routes onto router.
func Mount(router *gin.Engine, deps sharedapi.Dependencies) {
	ensureConfigLoaded()
	authz.RegisterScopedModel(reflect.TypeOf(model.File{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.OperationLog{}), authz.ScopeByOwner)

	if deps.DB != nil {
		middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{
			Users:           authDAO.NewUserDAO(deps.DB),
			Permissions:     authdao.NewPermissionDAO(deps.DB),
			ConsoleSessions: authsvc.NewConsoleSessionServiceWithDB(deps.DB),
		})
		runtimeconfig.SetSecurityPolicyStore(systemDAO.NewSettingDAO(deps.DB))
	}
	api.SetupRoutesWithGateway(router, deps, ensureGatewayService(deps))
}

// RegisterGRPC registers the monitor summary gRPC server onto srv.
func RegisterGRPC(srv *grpc.Server) {
	if srv != nil {
		monitorv1.RegisterMonitorServiceServer(srv, monitorapi.NewMonitorGRPC())
	}
}

// StartWorkers starts per-replica monitor operation log processor and config listener.
func StartWorkers(ctx context.Context, deps sharedapi.Dependencies) func() {
	var cleanups []func()
	if deps.DB != nil {
		opCtx, cancelOp := context.WithCancel(ctx)
		opSvc := systemSvc.NewOperationLogServiceWithDB(deps.DB)
		opDone := middleware.StartOperationLogProcessor(opCtx, &opSvc)
		cleanups = append(cleanups, func() {
			_ = bootstrap.StopOperationLogProcessor(cancelOp, opDone, 5*time.Second)
		})
	}
	if deps.Redis != nil {
		if listener, err := runtimeconfig.StartInvalidationListener(ctx); err != nil {
			logger.Warn("allinone/monitor: runtime config invalidation listener failed", logger.Err(err))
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

// StartSingletonWorkers starts leader-only monitor background schedulers:
// cron job runner, alert evaluator, metric sampler, and gateway policy reconciler.
func StartSingletonWorkers(ctx context.Context, deps sharedapi.Dependencies) func() {
	if deps.DB == nil {
		return func() {}
	}
	workerCtx, cancel := context.WithCancel(ctx)
	gwSvc := ensureGatewayService(deps)
	gwDone := make(chan struct{})
	go func() {
		defer close(gwDone)
		if gwSvc != nil {
			gwSvc.Run(workerCtx)
		}
	}()

	jobScheduler := monitorSvc.InitJobServiceWithRedis(deps.DB, deps.Redis)
	alertSvc := monitorSvc.NewAlertService(deps.DB, deps.Redis)
	alertEval := monitorSvc.StartAlertEvaluator(workerCtx, alertSvc, monitorSvc.DefaultAlertEvaluationInterval)
	metricSampler := monitorSvc.StartMetricSampler(
		workerCtx,
		monitorSvc.NewDefaultAlertMetricCollector(deps.DB, deps.Redis),
		monitordao.NewMetricSampleDAO(deps.DB),
		monitorSvc.DefaultSamplingInterval,
	)

	return func() {
		cancel()
		shutdownCtx, cancelTimeout := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelTimeout()
		if err := alertEval.Shutdown(shutdownCtx); err != nil {
			logger.Warn("allinone/monitor: alert evaluator shutdown timeout", logger.Err(err))
		}
		if err := metricSampler.Shutdown(shutdownCtx); err != nil {
			logger.Warn("allinone/monitor: metric sampler shutdown timeout", logger.Err(err))
		}
		if jobScheduler != nil {
			if doneCtx := jobScheduler.Shutdown(); doneCtx != nil {
				select {
				case <-doneCtx.Done():
				case <-shutdownCtx.Done():
				}
			}
		}
		select {
		case <-gwDone:
		case <-shutdownCtx.Done():
		}
	}
}
