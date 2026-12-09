// Package module exposes identity-service route mounting, gRPC registration,
// and background workers for Dual-Mode Modular Monolith (cmd/allinone) builds
// without exposing internal packages.
package module

import (
	"context"
	"reflect"
	"time"

	"github.com/gin-gonic/gin"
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
	authdao "github.com/go-admin-kit/services/shared/pkg/authdao"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	"google.golang.org/grpc"
	"gorm.io/gorm"
)

type sharedUserStore struct {
	inner interface {
		GetUserWithRolesContext(ctx context.Context, id uint) (*localmodel.User, error)
	}
}

func (s sharedUserStore) GetUserWithRolesContext(ctx context.Context, id uint) (*model.User, error) {
	user, err := s.inner.GetUserWithRolesContext(ctx, id)
	if err != nil || user == nil {
		return nil, err
	}
	return &model.User{
		ID:           user.ID,
		TenantID:     user.TenantID,
		Username:     user.Username,
		DepartmentID: user.DepartmentID,
		Roles:        user.Roles,
	}, nil
}

// AuditTargets returns identity's audited GORM targets (users, roles, departments)
// using identity's full model definitions (including LeaderUserID on Department).
func AuditTargets() []sharedaudit.Target {
	return []sharedaudit.Target{
		sharedaudit.UserTarget(&localmodel.User{}),
		sharedaudit.RoleTarget(&model.Role{}),
		sharedaudit.DepartmentTarget(&localmodel.Department{}),
	}
}

// Mount wires identity dependencies and mounts identity routes onto router.
func Mount(router *gin.Engine, deps sharedapi.Dependencies) {
	if err := config.Load(); err != nil {
		logger.Warn("allinone/identity: config load failed (using defaults)", logger.Err(err))
	}
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.User{}), authz.ScopeByUserEntity)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.File{}), authz.ScopeByOwner)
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
		authz.SetDefaultDB(deps.DB)
		authz.SetPersistence(authz.Persistence{
			Users:       sharedUserStore{inner: userDAO},
			Permissions: permDAO,
			DataScope:   authz.NewDatabaseDataScopeStore(deps.DB),
		})
		runtimeconfig.SetSecurityPolicyStore(systemDAO.NewSettingDAO(deps.DB))
	}
	if deps.Redis != nil {
		authz.SetRemoteCache(authz.NewGoRedisRemoteCache(deps.Redis))
	}
	api.SetupRoutesWithDeps(router, deps)
}

// RegisterGRPC registers the identity owner gRPC server onto srv.
func RegisterGRPC(srv *grpc.Server, db *gorm.DB) {
	if srv != nil && db != nil {
		identityv1.RegisterIdentityServiceServer(srv, api.NewIdentityGRPC(db))
	}
}

// StartWorkers starts per-replica identity background processors and cache invalidation listeners.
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
		if listener, err := authz.StartDepartmentTreeInvalidationListener(ctx); err != nil {
			logger.Warn("allinone/identity: dept tree invalidation listener failed", logger.Err(err))
		} else {
			cleanups = append(cleanups, func() { _ = listener.Close() })
		}
		if listener, err := runtimeconfig.StartInvalidationListener(ctx); err != nil {
			logger.Warn("allinone/identity: runtime config invalidation listener failed", logger.Err(err))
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
