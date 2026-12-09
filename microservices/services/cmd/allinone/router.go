package main

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/gin-gonic/gin"
	auditmod "github.com/go-admin-kit/services/audit/module"
	authmod "github.com/go-admin-kit/services/auth/module"
	filemod "github.com/go-admin-kit/services/file/module"
	identitymod "github.com/go-admin-kit/services/identity/module"
	monitormod "github.com/go-admin-kit/services/monitor/module"
	"github.com/go-admin-kit/services/shared/pkg/health"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	systemmod "github.com/go-admin-kit/services/system/module"
)

var coreModules = []string{"auth", "identity", "system", "audit", "file", "monitor"}

var draining atomic.Bool

// BeginDrain marks this allinone replica as draining so load-balancer health
// probes (/internal/lb-health and /api/v1/health/ready) immediately return 503
// while in-flight and late-arriving business requests continue succeeding 200.
func BeginDrain() {
	draining.Store(true)
}

// RegisterLBHealthRoute mounts the zero-log, zero-DB load-balancer probe
// endpoint before rate-limiting and access logging.
func RegisterLBHealthRoute(router *gin.Engine) {
	router.GET("/internal/lb-health", func(c *gin.Context) {
		if draining.Load() {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		c.Status(http.StatusOK)
	})
}

// ParseModules resolves the requested module list ("core" / "" -> all 6 core
// platform modules; otherwise comma-separated module names).
func ParseModules(spec string) ([]string, error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" || strings.EqualFold(trimmed, "core") || strings.EqualFold(trimmed, "all") {
		out := make([]string, len(coreModules))
		copy(out, coreModules)
		return out, nil
	}
	allowed := make(map[string]struct{}, len(coreModules))
	for _, m := range coreModules {
		allowed[m] = struct{}{}
	}
	seen := make(map[string]struct{}, len(coreModules))
	var out []string
	for _, part := range strings.Split(trimmed, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			continue
		}
		if _, ok := allowed[name]; !ok {
			return nil, fmt.Errorf("allinone: unknown module %q (supported: %s)", name, strings.Join(coreModules, ","))
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("allinone: empty module list")
	}
	return out, nil
}

// MountModules attaches the shared health endpoints, zero-hop in-process auth
// verification middleware, and each selected domain module onto router.
func MountModules(router *gin.Engine, deps sharedapi.Dependencies, modules []string) error {
	// Register health routes once at the composition root.
	healthAPI := health.NewWithClients(deps.DB, deps.Redis)
	rootAPI := router.Group("/api/v1")
	rootAPI.GET("/health", healthAPI.Health)
	rootAPI.GET("/health/check", healthAPI.HealthCheck)
	rootAPI.GET("/health/live", healthAPI.Liveness)
	rootAPI.GET("/health/ready", func(c *gin.Context) {
		if draining.Load() {
			c.JSON(http.StatusServiceUnavailable, gin.H{"code": http.StatusServiceUnavailable, "status": "draining"})
			return
		}
		healthAPI.Readiness(c)
	})

	// Zero-hop in-process authentication: replaces Traefik ForwardAuth HTTP
	// sub-request with in-memory JWT + L1 cache verification.
	router.Use(authmod.InProcessAuthMiddleware(deps))

	modDeps := deps
	modDeps.SkipHealthRoutes = true

	for _, name := range modules {
		switch name {
		case "auth":
			authmod.Mount(router, modDeps)
		case "identity":
			identitymod.Mount(router, modDeps)
		case "system":
			systemmod.Mount(router, modDeps)
		case "audit":
			auditmod.Mount(router, modDeps)
		case "file":
			filemod.Mount(router, modDeps)
		case "monitor":
			monitormod.Mount(router, modDeps)
		default:
			return fmt.Errorf("allinone: unsupported module %q", name)
		}
	}
	return nil
}
