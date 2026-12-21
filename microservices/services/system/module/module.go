// Package module exposes system-service route mounting and background workers
// for Dual-Mode Modular Monolith (cmd/allinone) builds without exposing internal packages.
package module

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	authdao "github.com/go-admin-kit/services/shared/pkg/authdao"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/exportproof"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/secretbox"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	tenantscope "github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/system/internal/api"
	systemAPI "github.com/go-admin-kit/services/system/internal/api/system"
	"github.com/go-admin-kit/services/system/internal/config"
	authDAO "github.com/go-admin-kit/services/system/internal/dao/auth"
	systemDAO "github.com/go-admin-kit/services/system/internal/dao/system"
	"github.com/go-admin-kit/services/system/internal/edgecert"
	"github.com/go-admin-kit/services/system/internal/middleware"
	localmodel "github.com/go-admin-kit/services/system/internal/model"
	"github.com/go-admin-kit/services/system/internal/pkg/runtimeconfig"
	authsvc "github.com/go-admin-kit/services/system/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/system/internal/service/system"
	"gorm.io/gorm"
)

var (
	edgeCertMu  sync.Mutex
	edgeCertSvc *edgecert.Service
)

// EdgeCertAuditTarget returns the audittrail target for edge TLS certificates.
func EdgeCertAuditTarget() sharedaudit.Target {
	return sharedaudit.EdgeTLSCertificateTarget(&edgecert.Certificate{})
}

func buildEdgeCertificateRuntime(cfg config.EdgeCertConfig, db *gorm.DB) (*edgecert.Service, error) {
	currentID, currentMaterial, previousID, previousMaterial, err := cfg.KeyMaterials()
	if err != nil {
		return nil, err
	}
	defer clear(currentMaterial)
	defer clear(previousMaterial)

	var keyring *secretbox.Keyring
	if currentID != "" {
		previous := make([]secretbox.Key, 0, 1)
		if previousID != "" {
			previous = append(previous, secretbox.Key{ID: previousID, Material: previousMaterial})
		}
		keyring, err = secretbox.NewKeyring(
			secretbox.Key{ID: currentID, Material: currentMaterial},
			previous...,
		)
		if err != nil {
			return nil, fmt.Errorf("initialize edge certificate keyring: %w", err)
		}
	}

	var deployer *edgecert.FileDeployer
	if cfg.StorageRoot != "" && cfg.TraefikDynamicDir != "" {
		deployer = &edgecert.FileDeployer{
			CertDir:           cfg.StorageRoot,
			DynamicConfigDir:  cfg.TraefikDynamicDir,
			ContainerCertDir:  cfg.StorageRoot,
			GatewayTLSAddress: cfg.GatewayTLSAddress,
			ProbeTimeout:      5 * time.Second,
		}
	}
	issuer := edgecert.ACMEIssuer{
		ChallengeTTL: time.Duration(cfg.ChallengeTTLMinutes) * time.Minute,
	}
	service := edgecert.NewService(db, keyring, issuer, deployer)
	service.RenewBefore = time.Duration(cfg.RenewBeforeDays) * 24 * time.Hour
	service.WorkerEnabled = cfg.WorkerEnabled
	service.ClearLegacySecrets = cfg.ClearLegacySecrets
	return service, nil
}

// Mount wires system dependencies and mounts system routes onto router.
func Mount(router *gin.Engine, deps sharedapi.Dependencies) {
	if err := config.Load(); err != nil {
		logger.Warn("allinone/system: config load failed (using defaults)", logger.Err(err))
	}
	authz.RegisterScopedModel(reflect.TypeOf(model.File{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.OperationLog{}), authz.ScopeByOwner)

	if deps.DB != nil {
		sessions := authsvc.NewConsoleSessionServiceWithDB(deps.DB)
		userDAO := authDAO.NewUserDAO(deps.DB)
		permDAO := authdao.NewPermissionDAO(deps.DB)
		middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{
			Users:           userDAO,
			Permissions:     permDAO,
			ConsoleSessions: &sessions,
		})
		authz.SetPersistence(authz.Persistence{
			Users:       userDAO,
			Permissions: permDAO,
			DataScope:   authz.NewDatabaseDataScopeStore(deps.DB),
		})
		runtimeconfig.SetSecurityPolicyStore(systemDAO.NewSettingDAO(deps.DB))
		runtimeconfig.SetErrorCodeStore(systemDAO.NewErrCodeDAO(deps.DB))

		if svc, err := buildEdgeCertificateRuntime(config.Cfg.EdgeCert, deps.DB); err != nil {
			logger.Warn("allinone/system: edge certificate runtime disabled", logger.Err(err))
		} else if svc != nil {
			initCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			if err := svc.MigrateLegacySecrets(initCtx); err != nil {
				logger.Warn("allinone/system: edge certificate legacy migration failed", logger.Err(err))
			}
			if err := svc.ValidateSecurityState(initCtx); err != nil {
				logger.Warn("allinone/system: edge certificate security validation failed", logger.Err(err))
			}
			cancel()
			systemAPI.ConfigureEdgeCertAPI(svc, exportproof.NewStore(deps.Redis))
			edgeCertMu.Lock()
			edgeCertSvc = svc
			edgeCertMu.Unlock()
		}
	}
	api.SetupRoutesWithDeps(router, deps)
}

// StartWorkers starts per-replica system workers (notification Redis->WS bridge,
// operation log processor, runtime config invalidation listener).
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
		if err := systemAPI.StartNotificationRedisBridge(ctx, systemsvc.DefaultNotificationBroadcaster()); err != nil {
			logger.Warn("allinone/system: notification redis bridge start failed", logger.Err(err))
		} else {
			cleanups = append(cleanups, func() { _ = systemAPI.StopNotificationRedisBridge() })
		}
		if listener, err := runtimeconfig.StartInvalidationListener(ctx); err != nil {
			logger.Warn("allinone/system: runtime config invalidation listener failed", logger.Err(err))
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

// StartSingletonWorkers starts leader-only system tasks (idempotent default
// menu bootstrap and Edge TLS certificate issuance/renewal worker).
func StartSingletonWorkers(ctx context.Context, deps sharedapi.Dependencies) func() {
	if deps.DB == nil {
		return func() {}
	}
	menuBootstrapCtx := sharedaudit.WithTenantID(
		sharedaudit.WithActor(tenantscope.DisableScope(ctx), "system", "allinone/system-bootstrap"),
		1,
	)
	if menuResult, err := systemsvc.BootstrapDefaultMenusContext(menuBootstrapCtx, deps.DB); err != nil {
		logger.Warn("allinone/system: default menu bootstrap failed", logger.Err(err))
	} else if menuResult.Menus > 0 {
		logger.Info("allinone/system: default menus bootstrapped", logger.Int("menus", menuResult.Menus))
	}

	edgeCertMu.Lock()
	svc := edgeCertSvc
	edgeCertMu.Unlock()
	if svc == nil || !config.Cfg.EdgeCert.WorkerEnabled {
		return func() {}
	}

	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	worker := edgecert.NewWorker(svc, "")
	if config.Cfg.EdgeCert.TaskPollSeconds > 0 {
		worker.PollInterval = time.Duration(config.Cfg.EdgeCert.TaskPollSeconds) * time.Second
	}
	worker.OnError = func(err error) {
		logger.Error("allinone/system: edge certificate worker task failed", logger.Err(err))
	}
	go func() {
		defer close(done)
		_ = worker.Run(workerCtx)
	}()

	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
}
