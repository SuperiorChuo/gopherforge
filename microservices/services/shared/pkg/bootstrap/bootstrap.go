// Package bootstrap centralizes process startup, Gin router construction,
// CORS setup, OpenTelemetry tracer initialization, and graceful HTTP shutdown
// shared across microservices.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/database"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	sharedmetrics "github.com/go-admin-kit/services/shared/pkg/metrics"
	sharedmw "github.com/go-admin-kit/services/shared/pkg/middleware"
	"github.com/go-admin-kit/services/shared/pkg/observability"
	"github.com/go-admin-kit/services/shared/pkg/redis"
	"gorm.io/gorm"
)

// CORSOptions configures cross-origin middleware behavior.
type CORSOptions struct {
	AllowOrigins     []string
	AllowMethods     []string
	AllowHeaders     []string
	ExposeHeaders    []string
	AllowCredentials bool
	MaxAgeHours      int
}

// TracingOptions configures OpenTelemetry exporter startup.
type TracingOptions struct {
	Enabled      bool
	ServiceName  string
	Environment  string
	OTLPEndpoint string
	SampleRatio  float64
}

// RouterOptions configures shared HTTP engine initialization.
type RouterOptions struct {
	Env              string
	TrustedProxies   []string
	RequestIDHeader  string
	Tracing          TracingOptions
	SecurityHeaders  bool
	SecurityHSTS     bool
	InstallMetrics   bool
	DB               *gorm.DB
	MetricsMW        gin.HandlerFunc
	BeforeRateLimit  func(*gin.Engine)
	RateLimiter      gin.HandlerFunc
	AfterError       []gin.HandlerFunc
	CORS             CORSOptions
}

// Main runs the service entrypoint function and exits non-zero on error.
func Main(run func(context.Context) error) {
	if err := run(context.Background()); err != nil {
		if logger.Logger != nil {
			logger.Error("server exited with error", logger.Err(err))
		} else {
			_, _ = fmt.Fprintf(os.Stderr, "server exited with error: %v\n", err)
		}
		os.Exit(1)
	}
}

// EnvInt parses an integer environment variable or returns fallback when unset or invalid.
func EnvInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return parsed
}

// IsLocalDevelopmentOrigin returns true for localhost or loopback HTTP(S) origins.
func IsLocalDevelopmentOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme == "" || parsed.Hostname() == "" {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}

	switch strings.ToLower(parsed.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// SetupCORS attaches CORS middleware tailored for development vs production environments.
func SetupCORS(router *gin.Engine, env string, opts CORSOptions) {
	corsConfig := cors.Config{
		AllowMethods:     opts.AllowMethods,
		AllowHeaders:     opts.AllowHeaders,
		ExposeHeaders:    opts.ExposeHeaders,
		AllowCredentials: opts.AllowCredentials,
		MaxAge:           time.Duration(opts.MaxAgeHours) * time.Hour,
	}

	if env == "development" {
		allowedOrigins := make(map[string]struct{}, len(opts.AllowOrigins))
		for _, origin := range opts.AllowOrigins {
			allowedOrigins[strings.TrimSpace(origin)] = struct{}{}
		}
		corsConfig.AllowOrigins = nil
		corsConfig.AllowOriginFunc = func(origin string) bool {
			if _, ok := allowedOrigins[origin]; ok {
				return true
			}
			return IsLocalDevelopmentOrigin(origin)
		}
		router.Use(cors.New(corsConfig))
		return
	}

	if opts.AllowCredentials {
		if len(opts.AllowOrigins) == 1 && opts.AllowOrigins[0] == "*" {
			if logger.Logger != nil {
				logger.Warn("production CORS cannot use '*' with credentials enabled")
			}
			corsConfig.AllowOrigins = nil
			corsConfig.AllowOriginFunc = func(string) bool { return false }
		} else {
			corsConfig.AllowOrigins = opts.AllowOrigins
		}
	} else if len(opts.AllowOrigins) == 1 && opts.AllowOrigins[0] == "*" {
		corsConfig.AllowAllOrigins = true
	} else {
		corsConfig.AllowOrigins = opts.AllowOrigins
	}

	router.Use(cors.New(corsConfig))
}

// ConfigureGinWriters aligns Gin's mode and log writers with the runtime environment.
func ConfigureGinWriters(env string) {
	if env == "production" {
		gin.SetMode(gin.ReleaseMode)
		gin.DefaultWriter = io.Discard
		gin.DefaultErrorWriter = io.Discard
		return
	}

	gin.DefaultWriter = logger.NewGinWriter()
	gin.DefaultErrorWriter = logger.NewGinErrorWriter()
}

// PrintStartupBanner prints startup coordinates and emits the structured server_started log.
func PrintStartupBanner(name, version, env string, port int) {
	fmt.Printf("\n%s v%s\nEnvironment: %s\nServer: http://localhost:%d\nAPI: http://localhost:%d/api/v1\n\n",
		name, version, env, port, port)
	if logger.Logger != nil {
		logger.Info("server started",
			logger.String("app", name),
			logger.String("version", version),
			logger.String("env", env),
			logger.Int("port", port),
		)
	}
}

// StopOperationLogProcessor cancels the async oplog loop and waits up to timeout for it to drain.
func StopOperationLogProcessor(cancel context.CancelFunc, done <-chan struct{}, timeout time.Duration) error {
	if cancel != nil {
		cancel()
	}
	if done == nil {
		return nil
	}
	if timeout <= 0 {
		<-done
		return nil
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		return fmt.Errorf("operation log processor shutdown timed out after %s", timeout)
	}
}

// SetupLogger initializes the global logger and returns a Sync cleanup function.
func SetupLogger(filePath, level string, maxSize, maxBackups, maxAge int) func() {
	logger.InitLogger(filePath, level, maxSize, maxBackups, maxAge)
	return func() {
		_ = logger.Sync()
	}
}

// SetupDatabase connects to PostgreSQL and returns a safe deferred close hook.
func SetupDatabase(cfg database.Config) (func(), error) {
	if logger.Logger != nil {
		logger.Info("initializing database")
	}
	if err := database.InitDatabase(cfg); err != nil {
		return nil, fmt.Errorf("database initialization failed: %w", err)
	}
	return func() {
		if err := database.Close(); err != nil && logger.Logger != nil {
			logger.Error("database close failed", logger.Err(err))
		}
	}, nil
}

// SetupRedis connects to Redis, binds jwt.SetRedis, and returns a safe deferred close hook.
func SetupRedis(cfg redis.Config) (func(), error) {
	if logger.Logger != nil {
		logger.Info("initializing redis")
	}
	if err := redis.InitRedis(cfg); err != nil {
		return nil, fmt.Errorf("redis initialization failed: %w", err)
	}
	jwt.SetRedis(redis.Client)
	return func() {
		if err := redis.Close(); err != nil && logger.Logger != nil {
			logger.Error("redis close failed", logger.Err(err))
		}
	}, nil
}

// InitTracing initializes OpenTelemetry tracing and returns a deferred shutdown callback.
func InitTracing(ctx context.Context, cfg TracingOptions) (func(context.Context) error, error) {
	shutdownTracing, err := observability.InitTracer(ctx, observability.Config{
		Enabled:      cfg.Enabled,
		ServiceName:  cfg.ServiceName,
		Environment:  cfg.Environment,
		OTLPEndpoint: cfg.OTLPEndpoint,
		SampleRatio:  cfg.SampleRatio,
	})
	if err != nil {
		return nil, fmt.Errorf("tracing initialization failed: %w", err)
	}
	if cfg.Enabled && logger.Logger != nil {
		logger.Info("tracing enabled",
			logger.String("service", cfg.ServiceName),
			logger.String("env", cfg.Environment),
			logger.String("otlp", cfg.OTLPEndpoint),
			logger.Any("sample_ratio", cfg.SampleRatio),
		)
	}
	return shutdownTracing, nil
}

// NewRouter builds a Gin engine with standard observability, security, recovery, rate limit, and CORS middlewares.
func NewRouter(opts RouterOptions) (*gin.Engine, error) {
	ConfigureGinWriters(opts.Env)

	router := gin.New()
	if len(opts.TrustedProxies) > 0 {
		if err := router.SetTrustedProxies(opts.TrustedProxies); err != nil {
			return nil, fmt.Errorf("trusted proxy config failed: %w", err)
		}
	}

	if opts.InstallMetrics {
		sharedmetrics.Install(router)
		if opts.DB != nil {
			if sqlDB, err := opts.DB.DB(); err == nil {
				sharedmetrics.SetDBStats(sqlDB.Stats)
			}
		}
	}

	router.Use(sharedmw.RequestID(opts.RequestIDHeader))
	if opts.Tracing.Enabled {
		router.Use(observability.GinTracing(opts.Tracing.ServiceName, sharedmw.RequestIDKey))
	}
	if opts.MetricsMW != nil {
		router.Use(opts.MetricsMW)
	}
	router.Use(sharedmw.SecurityHeaders(opts.SecurityHeaders, opts.SecurityHSTS))
	router.Use(sharedmw.Recovery())
	if opts.BeforeRateLimit != nil {
		opts.BeforeRateLimit(router)
	}
	if opts.RateLimiter != nil {
		router.Use(opts.RateLimiter)
	}
	router.Use(sharedmw.RequestLogger())
	router.Use(sharedmw.ErrorHandler())
	for _, mw := range opts.AfterError {
		if mw != nil {
			router.Use(mw)
		}
	}
	SetupCORS(router, opts.Env, opts.CORS)

	return router, nil
}

// ServeHTTPServer couples an HTTP server and listener to the graceful shutdown coordinator.
func ServeHTTPServer(ctx context.Context, server *http.Server, listener net.Listener, sh *graceful.Shutdowner) error {
	if sh == nil {
		sh = graceful.New(graceful.WithTimeout(15 * time.Second))
	}
	serverErr := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serverErr <- err
	}()
	sh.Register("http-server", func(shutdownCtx context.Context) error {
		return server.Shutdown(shutdownCtx)
	})

	select {
	case err := <-serverErr:
		return errors.Join(err, sh.Shutdown())
	case <-ctx.Done():
		if err := sh.Shutdown(); err != nil {
			return err
		}
		return <-serverErr
	}
}

// ServerOptions configures TCP binding, graceful pre-drain, and HTTP server timeouts for ListenAndServe.
type ServerOptions struct {
	Port         int
	Name         string
	Version      string
	Env          string
	Handler      http.Handler
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	DrainDelay   time.Duration
	OnDrain      func()
}

// ListenAndServe binds an HTTP server on cfg.Port, logs the startup banner, and shuts down gracefully on SIGINT/SIGTERM or ctx cancel.
func ListenAndServe(ctx context.Context, cfg ServerOptions, sh *graceful.Shutdowner) error {
	addr := fmt.Sprintf(":%d", cfg.Port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("server listen failed: %w", err)
	}
	server := &http.Server{
		Addr:         addr,
		Handler:      cfg.Handler,
		ReadTimeout:  cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout,
	}
	PrintStartupBanner(cfg.Name, cfg.Version, cfg.Env, cfg.Port)
	signalCtx, stopSignals := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	if logger.Logger != nil {
		logger.Info("server listening", logger.String("addr", addr))
	}
	serveCtx := signalCtx
	if cfg.DrainDelay > 0 || cfg.OnDrain != nil {
		var cancelServe context.CancelFunc
		serveCtx, cancelServe = context.WithCancel(context.Background())
		go func() {
			<-signalCtx.Done()
			if cfg.OnDrain != nil {
				cfg.OnDrain()
			}
			if cfg.DrainDelay > 0 {
				if logger.Logger != nil {
					logger.Info("graceful pre-drain active", logger.String("delay", cfg.DrainDelay.String()))
				}
				timer := time.NewTimer(cfg.DrainDelay)
				<-timer.C
			}
			cancelServe()
		}()
	}
	if err := ServeHTTPServer(serveCtx, server, listener, sh); err != nil {
		return fmt.Errorf("server start failed: %w", err)
	}
	return nil
}
