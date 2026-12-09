// Package module exposes file-service route mounting and workers for Dual-Mode
// Modular Monolith (cmd/allinone) builds without exposing internal packages.
package module

import (
	"context"
	"reflect"
	"time"

	"github.com/gin-gonic/gin"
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
	"github.com/go-admin-kit/services/shared/pkg/logger"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
)

// Mount wires file dependencies and mounts file routes onto router.
func Mount(router *gin.Engine, deps sharedapi.Dependencies) {
	if err := config.Load(); err != nil {
		logger.Warn("allinone/file: config load failed (using defaults)", logger.Err(err))
	}
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.File{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.OperationLog{}), authz.ScopeByOwner)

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

// StartWorkers starts per-replica file operation log processor and config listener.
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
			logger.Warn("allinone/file: runtime config invalidation listener failed", logger.Err(err))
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
