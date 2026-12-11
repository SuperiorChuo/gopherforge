// Package module exposes auth-service's route registration, in-process
// verification middleware, and lifecycle workers for Dual-Mode Modular Monolith
// (cmd/allinone) builds without leaking auth/internal packages across service boundaries.
package module

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/auth/internal/api"
	"github.com/go-admin-kit/services/auth/internal/api/verify"
	"github.com/go-admin-kit/services/auth/internal/config"
	authDAO "github.com/go-admin-kit/services/auth/internal/dao/auth"
	systemDAO "github.com/go-admin-kit/services/auth/internal/dao/system"
	"github.com/go-admin-kit/services/auth/internal/events"
	"github.com/go-admin-kit/services/auth/internal/middleware"
	"github.com/go-admin-kit/services/auth/internal/pkg/authsecret"
	"github.com/go-admin-kit/services/auth/internal/pkg/runtimeconfig"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	authdao "github.com/go-admin-kit/services/shared/pkg/authdao"
	"github.com/go-admin-kit/services/shared/pkg/cache"
	"github.com/go-admin-kit/services/shared/pkg/captcha"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
)

// Init loads auth configuration and wires auth persistence stores for all-in-one mode.
func Init(deps sharedapi.Dependencies) {
	if err := config.Load(); err != nil {
		logger.Warn("allinone/auth: config load failed (using defaults)", logger.Err(err))
	}
	if err := authsecret.Configure(
		config.Cfg.Security.AuthSecretKeyID,
		config.Cfg.Security.AuthSecretEncryptionKey,
		config.Cfg.Security.AuthSecretPreviousKeys,
		config.Cfg.JWT.Secret,
	); err != nil {
		logger.Warn("allinone/auth: secretbox init failed (using fallback)", logger.Err(err))
	}
	if deps.DB != nil {
		sessions := authsvc.NewConsoleSessionServiceWithDB(deps.DB)
		middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{
			Users:           authDAO.NewUserDAO(deps.DB),
			Permissions:     authdao.NewPermissionDAO(deps.DB),
			ConsoleSessions: &sessions,
		})
		runtimeconfig.SetSecurityPolicyStore(systemDAO.NewSettingDAO(deps.DB))
		runtimeconfig.SetEmailNotificationStore(systemDAO.NewSettingDAO(deps.DB))
		runtimeconfig.SetWebAuthnStore(systemDAO.NewSettingDAO(deps.DB))
	}
	if deps.Redis != nil {
		captcha.SetStore(cache.NewCacheService())
	}
}

// RegisterBeforeRateLimit mounts GET /internal/verify before rate limiting and
// in-process auth middleware so external microservices routed through Traefik
// ForwardAuth (auth-verify@docker) continue working with zero rate-limit interference.
func RegisterBeforeRateLimit(router *gin.Engine, deps sharedapi.Dependencies) {
	Init(deps)
	api.RegisterVerifyRouteWithDeps(router, deps)
}

// StartWorkers starts auth's per-replica listeners and login event publisher.
func StartWorkers(ctx context.Context, deps sharedapi.Dependencies) func() {
	var cleanups []func()
	if deps.DB != nil {
		_ = runtimeconfig.DefaultSecurityPolicyReader().Refresh(ctx)
	}
	if deps.Redis != nil {
		if listener, err := runtimeconfig.StartInvalidationListener(ctx); err != nil {
			logger.Warn("allinone/auth: runtime config invalidation listener failed", logger.Err(err))
		} else {
			cleanups = append(cleanups, func() { _ = listener.Close() })
		}
		if pub, err := events.ConnectRedis(deps.Redis); err != nil {
			logger.Warn("allinone/auth: redis event publisher connect failed", logger.Err(err))
		} else if pub != nil {
			events.SetDefault(pub)
		}
	}
	return func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}
}

// InProcessAuthMiddleware returns the zero-hop in-process verification
// middleware equivalent to Traefik ForwardAuth -> auth:/internal/verify.
func InProcessAuthMiddleware(deps sharedapi.Dependencies) gin.HandlerFunc {
	var h *verify.Handler
	if deps.DB != nil {
		sessions := authsvc.NewConsoleSessionServiceWithDB(deps.DB)
		h = verify.NewHandler(&sessions, authDAO.NewUserDAO(deps.DB), authdao.NewPermissionDAO(deps.DB)).
			WithPATService(authsvc.NewPATServiceWithDeps(deps.DB, deps.Redis))
	} else {
		h = verify.NewHandler(nil, nil, nil)
	}
	return h.InProcessAuthMiddleware()
}

// Mount registers auth HTTP routes onto the shared router.
func Mount(router *gin.Engine, deps sharedapi.Dependencies) {
	Init(deps)
	api.SetupAPIRoutesWithDeps(router, deps)
}
