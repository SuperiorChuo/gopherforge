// Command allinone runs GoAdminKit's core platform domains (auth, identity,
// system, audit, file, monitor) inside a single Dual-Mode Modular Monolith
// binary with one shared PostgreSQL pool, one shared Redis pool, in-process L1
// auth caching, and zero Traefik ForwardAuth network hops.
//
// Individual microservices under <svc>/cmd/main.go remain 100% intact for
// distributed multi-container deployments.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	authmod "github.com/go-admin-kit/services/auth/module"
	identitymod "github.com/go-admin-kit/services/identity/module"
	monitormod "github.com/go-admin-kit/services/monitor/module"
	"github.com/go-admin-kit/services/shared/pkg/auditevents"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/cache"
	"github.com/go-admin-kit/services/shared/pkg/database"
	"github.com/go-admin-kit/services/shared/pkg/envsecret"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/health"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/redis"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	tenantscope "github.com/go-admin-kit/services/shared/pkg/tenant"
	systemmod "github.com/go-admin-kit/services/system/module"
)

func main() {
	bootstrap.Main(run)
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func tracingOptionsFromEnv(appEnv string) bootstrap.TracingOptions {
	sampleRatio := 1.0
	if raw := strings.TrimSpace(os.Getenv("TRACING_SAMPLE_RATIO")); raw != "" {
		if parsed, parseErr := strconv.ParseFloat(raw, 64); parseErr == nil {
			sampleRatio = parsed
		}
	}
	return bootstrap.TracingOptions{
		Enabled:      strings.EqualFold(envOr("TRACING_ENABLED", "false"), "true"),
		ServiceName:  envOr("OTEL_SERVICE_NAME", envOr("TRACING_SERVICE_NAME", "go-admin-kit-allinone")),
		Environment:  envOr("TRACING_ENVIRONMENT", appEnv),
		OTLPEndpoint: envOr("TRACING_OTLP_ENDPOINT", "otel-collector:4317"),
		SampleRatio:  sampleRatio,
	}
}

func newAllInOneRouter(
	appEnv string,
	trustedProxies []string,
	allowOrigins []string,
	tracing bootstrap.TracingOptions,
	deps sharedapi.Dependencies,
	modules []string,
	ready *replicaReadiness,
) (*gin.Engine, error) {
	return bootstrap.NewRouter(bootstrap.RouterOptions{
		Env:             appEnv,
		TrustedProxies:  trustedProxies,
		RequestIDHeader: "X-Request-ID",
		Tracing: bootstrap.TracingOptions{
			Enabled:     tracing.Enabled,
			ServiceName: tracing.ServiceName,
		},
		SecurityHeaders: true,
		InstallMetrics:  true,
		DB:              deps.DB,
		BeforeRateLimit: func(r *gin.Engine) {
			ready.registerProbes(r)
			if hasModule(modules, "auth") {
				authmod.RegisterBeforeRateLimit(r, deps)
			}
			if hasModule(modules, "monitor") {
				monitormod.RegisterBeforeRateLimit(r, deps)
			}
		},
		CORS: bootstrap.CORSOptions{
			AllowOrigins:     allowOrigins,
			AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
			AllowHeaders:     []string{"Origin", "Content-Type", "Accept", "Authorization", "X-Request-ID", "X-Act-Tenant-ID", "X-Step-Up-Token", "X-Device-ID", "traceparent", "tracestate", "baggage"},
			ExposeHeaders:    []string{"Content-Length", "X-Request-ID", "X-Trace-Id"},
			AllowCredentials: true,
			MaxAgeHours:      12,
		},
	})
}

func parseCompatPorts(raw string, primaryPort int) ([]int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	seen := map[int]struct{}{primaryPort: {}}
	var ports []int
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := strconv.Atoi(part)
		if err != nil || p <= 0 || p > 65535 {
			return nil, fmt.Errorf("invalid ALLINONE_COMPAT_PORTS entry %q", part)
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		ports = append(ports, p)
	}
	return ports, nil
}

func run(ctx context.Context) error {
	defaultModules := envOr("ALLINONE_MODULES", "core")
	modulesFlag := flag.String("modules", defaultModules, "comma-separated modules to mount (default: core = auth,identity,system,audit,file,monitor)")
	flag.Parse()

	modules, err := ParseModules(*modulesFlag)
	if err != nil {
		return err
	}

	appEnv := envOr("APP_ENV", "production")
	appPort := bootstrap.EnvInt("APP_PORT", 8080)
	compatPorts, err := parseCompatPorts(os.Getenv("ALLINONE_COMPAT_PORTS"), appPort)
	if err != nil {
		return err
	}

	syncLogger := bootstrap.SetupLogger(
		envOr("LOG_FILE_PATH", "./logs/allinone.log"),
		envOr("LOG_LEVEL", "info"),
		bootstrap.EnvInt("LOG_MAX_SIZE", 50),
		bootstrap.EnvInt("LOG_MAX_BACKUPS", 3),
		bootstrap.EnvInt("LOG_MAX_AGE", 7),
	)
	defer syncLogger()

	jwtSecret := envsecret.Get("JWT_SECRET", "local-dev-secret-change-me-32-chars")
	jwtPrevSecrets := jwt.ParsePreviousSecrets(envsecret.Get("JWT_PREVIOUS_SECRETS", ""))
	jwt.SetConfig(jwt.JWTConfig{
		Secret:               jwtSecret,
		PreviousSecrets:      jwtPrevSecrets,
		Issuer:               envOr("JWT_ISSUER", "go-admin-kit"),
		AccessTokenExpire:    bootstrap.EnvInt("JWT_ACCESS_TOKEN_EXPIRE", 3600),
		RefreshTokenExpire:   bootstrap.EnvInt("JWT_REFRESH_TOKEN_EXPIRE", 86400),
		RefreshTokenRotation: strings.ToLower(envOr("JWT_REFRESH_TOKEN_ROTATION", "true")) != "false",
	})

	dbHost := envOr("DB_HOST", "go-admin-kit-postgres")
	dbPort := bootstrap.EnvInt("DB_PORT", 5432)
	dbUser := envOr("DB_USER", "postgres")
	dbPass := envsecret.Get("DB_PASSWORD", "123456")
	dbName := envOr("DB_NAME", "go_admin_kit")
	dbSSL := envOr("DB_SSLMODE", "disable")
	dsn := envOr("DATABASE_URL", fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s TimeZone=Asia/Shanghai search_path=public,monitor_svc,audit_svc",
		dbHost, dbPort, dbUser, dbPass, dbName, dbSSL,
	))

	closeDB, err := bootstrap.SetupDatabase(database.Config{
		DSN:                    dsn,
		Host:                   dbHost,
		Port:                   dbPort,
		DBName:                 dbName,
		MaxIdleConns:           bootstrap.EnvInt("DB_MAX_IDLE_CONNS", 16),
		MaxOpenConns:           bootstrap.EnvInt("DB_MAX_OPEN_CONNS", 40),
		ConnMaxLifetimeSeconds: bootstrap.EnvInt("DB_CONN_MAX_LIFETIME", 1800),
		ConnMaxIdleTimeSeconds: bootstrap.EnvInt("DB_CONN_MAX_IDLE_TIME", 300),
	})
	if err != nil {
		return err
	}
	defer closeDB()

	if err := authz.RegisterDataScopePlugin(database.DB); err != nil {
		return fmt.Errorf("data scope plugin registration failed: %w", err)
	}
	authz.SetDefaultDB(database.DB)

	if err := tenantscope.Register(database.DB); err != nil {
		return fmt.Errorf("tenant scope plugin registration failed: %w", err)
	}

	auditTargets := append(
		identitymod.AuditTargets(),
		sharedaudit.MenuTarget(&model.Menu{}),
		systemmod.EdgeCertAuditTarget(),
	)
	if err := sharedaudit.Register(database.DB, sharedaudit.Config{
		Targets: auditTargets,
	}); err != nil {
		return fmt.Errorf("audit trail plugin registration failed: %w", err)
	}

	closeRedis, err := bootstrap.SetupRedis(redis.Config{
		Host:     envOr("REDIS_HOST", "go-admin-kit-redis"),
		Port:     bootstrap.EnvInt("REDIS_PORT", 6379),
		Password: envsecret.Get("REDIS_PASSWORD", ""),
		DB:       bootstrap.EnvInt("REDIS_DB", 0),
		PoolSize: bootstrap.EnvInt("REDIS_POOL_SIZE", 64),
	})
	if err != nil {
		return err
	}
	defer closeRedis()
	authz.SetRemoteCache(authz.NewGoRedisRemoteCache(redis.Client))

	natsURL := envOr("NATS_URL", "")
	if natsURL != "" {
		if err := auditevents.Init(natsURL); err != nil {
			logger.Warn("audit events publisher init failed（回退直写）", logger.Err(err))
		}
	}

	sh := graceful.New(graceful.WithTimeout(15 * time.Second))
	lifecycleCtx, cancelLifecycle := context.WithCancel(ctx)
	defer cancelLifecycle()
	sh.Register("lifecycle-cancel", func(context.Context) error {
		cancelLifecycle()
		return nil
	})

	tracingOpts := tracingOptionsFromEnv(appEnv)
	tracingActive := false
	if tracingOpts.Enabled {
		if shutdownTracing, traceErr := bootstrap.InitTracing(ctx, tracingOpts); traceErr != nil {
			logger.Warn("tracing init failed（继续启动）", logger.Err(traceErr))
		} else {
			tracingActive = true
			if shutdownTracing != nil {
				sh.Register("tracing", shutdownTracing)
			}
		}
	}

	if stopAuthL1, l1Err := cache.StartAuthCacheInvalidationSubscriber(lifecycleCtx, redis.Client); l1Err != nil {
		logger.Warn("auth L1 cache invalidation subscriber start failed（回退直连 Redis）", logger.Err(l1Err))
	} else {
		sh.Register("auth-l1-invalidation-subscriber", func(context.Context) error {
			return stopAuthL1()
		})
	}

	deps := sharedapi.Dependencies{
		DB:    database.DB,
		Redis: redis.Client,
	}

	ready := new(replicaReadiness)
	trustedProxies := strings.Split(envOr("TRUSTED_PROXIES", "127.0.0.1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"), ",")
	allowOrigins := strings.Split(envOr("CORS_ALLOW_ORIGINS", "http://localhost:8000,http://127.0.0.1:8000"), ",")

	routerTracing := tracingOpts
	routerTracing.Enabled = tracingActive
	router, err := newAllInOneRouter(appEnv, trustedProxies, allowOrigins, routerTracing, deps, modules, ready)
	if err != nil {
		return err
	}

	if err := MountModules(router, deps, modules, ready); err != nil {
		return err
	}

	if strings.ToLower(envOr("ALLINONE_WORKERS_ENABLED", "true")) != "false" {
		stopReplicaWorkers := startPerReplicaWorkers(lifecycleCtx, deps, modules)
		sh.Register("per-replica-workers", func(context.Context) error {
			stopReplicaWorkers()
			return nil
		})
		stopSingletonWorkers := startSingletonWorkersWithLeaderElection(lifecycleCtx, deps, modules, natsURL)
		sh.Register("singleton-workers", func(context.Context) error {
			stopSingletonWorkers()
			return nil
		})
	}

	if strings.ToLower(envOr("ALLINONE_GRPC_ENABLED", "true")) != "false" {
		stopGRPC, grpcErr := startAllInOneGRPCServers(deps, modules, ready)
		if grpcErr != nil {
			return grpcErr
		}
		sh.Register("grpc-servers", func(context.Context) error {
			stopGRPC()
			return nil
		})
	}

	// Bind optional compatibility HTTP ports (e.g. 8081..8086) sharing the same
	// stateless router so remaining external microservices, Traefik auth-verify,
	// Prometheus scrapes, and monitor self-probes work with zero reconfiguration.
	for _, p := range compatPorts {
		lis, listenErr := net.Listen("tcp", fmt.Sprintf(":%d", p))
		if listenErr != nil {
			return fmt.Errorf("allinone compat port :%d listen failed: %w", p, listenErr)
		}
		compatSrv := &http.Server{
			Addr:         fmt.Sprintf(":%d", p),
			Handler:      router,
			ReadTimeout:  30 * time.Second,
			WriteTimeout: 60 * time.Second,
		}
		sh.Register(fmt.Sprintf("compat-http-%d", p), func(shutdownCtx context.Context) error {
			return compatSrv.Shutdown(shutdownCtx)
		})
		go func(port int, s *http.Server, l net.Listener) {
			if serveErr := s.Serve(l); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				ready.listenerFailed.Store(true)
				logger.Error("allinone compat http server error", logger.Int("port", port), logger.Err(serveErr))
			}
		}(p, compatSrv, lis)
	}

	go ready.sample(lifecycleCtx, health.NewWithClients(deps.DB, deps.Redis).CheckDependencies)
	logger.Info("allinone listeners configured",
		logger.String("modules", strings.Join(modules, ",")),
		logger.Int("port", appPort),
		logger.String("compat_ports", os.Getenv("ALLINONE_COMPAT_PORTS")),
	)

	drainSeconds := bootstrap.EnvInt("SHUTDOWN_DRAIN_SECONDS", 0)
	return bootstrap.ListenAndServe(ctx, bootstrap.ServerOptions{
		Port:         appPort,
		Name:         "go-admin-kit-allinone",
		Version:      "dual-mode",
		Env:          appEnv,
		Handler:      router,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
		DrainDelay:   time.Duration(drainSeconds) * time.Second,
		OnDrain:      func() { ready.draining.Store(true) },
	}, sh)
}
