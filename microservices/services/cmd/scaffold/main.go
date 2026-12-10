// Command scaffold generates a GopherForge-compliant microservice skeleton
// (Dual-Mode module/routes.go, cmd/main.go, config, RBAC API, unit tests,
// multi-stage Dockerfile, and Traefik docker-compose snippet).
//
// Usage:
//
//	go run ./cmd/scaffold new service <name> --port 8099 [--dir .]
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
)

var serviceNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,24}$`)

type ServiceSpec struct {
	Name        string
	Pkg         string
	Title       string
	Port        int
	RoutePrefix string
	SchemaName  string
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "scaffold: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) < 3 || args[0] != "new" || args[1] != "service" {
		return errors.New("usage: scaffold new service <name> [--port 8099] [--prefix /api/v1/<name>] [--dir .]")
	}
	name := strings.TrimSpace(args[2])
	fs := flag.NewFlagSet("new-service", flag.ContinueOnError)
	port := fs.Int("port", 8099, "HTTP listen port for the new microservice")
	prefix := fs.String("prefix", "", "HTTP route prefix (default: /api/v1/<name>)")
	dir := fs.String("dir", ".", "services root directory where <name>/ will be created")
	force := fs.Bool("force", false, "overwrite existing files if present")
	if err := fs.Parse(args[3:]); err != nil {
		return err
	}

	spec, err := BuildServiceSpec(name, *port, *prefix)
	if err != nil {
		return err
	}
	created, err := GenerateService(*dir, spec, *force)
	if err != nil {
		return err
	}
	fmt.Printf("Scaffolded GopherForge microservice %q (%d files):\n", spec.Name, len(created))
	for _, p := range created {
		fmt.Printf("  - %s\n", p)
	}
	fmt.Printf("\nNext steps:\n")
	fmt.Printf("  1. Run unit tests:   go test ./%s/...\n", spec.Name)
	fmt.Printf("  2. Register OpenAPI: import %smod \"github.com/go-admin-kit/services/%s/module\" in monitor/cmd/openapi/main.go\n", spec.Pkg, spec.Name)
	fmt.Printf("  3. Add to Compose:   merge %s/deploy.snippet.yml into microservices/docker-compose.yml\n", spec.Name)
	return nil
}

func BuildServiceSpec(name string, port int, routePrefix string) (ServiceSpec, error) {
	if !serviceNameRe.MatchString(name) {
		return ServiceSpec{}, fmt.Errorf("invalid service name %q: must match %s", name, serviceNameRe.String())
	}
	if port < 1024 || port > 65535 {
		return ServiceSpec{}, fmt.Errorf("invalid port %d: must be between 1024 and 65535", port)
	}
	pkg := strings.ReplaceAll(name, "-", "")
	schema := strings.ReplaceAll(name, "-", "_") + "_svc"
	prefix := strings.TrimRight(strings.TrimSpace(routePrefix), "/")
	if prefix == "" {
		prefix = "/api/v1/" + name
	}
	parts := strings.Split(name, "-")
	for i, part := range parts {
		if part != "" {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
	}
	return ServiceSpec{
		Name:        name,
		Pkg:         pkg,
		Title:       strings.Join(parts, ""),
		Port:        port,
		RoutePrefix: prefix,
		SchemaName:  schema,
	}, nil
}

func GenerateService(servicesDir string, spec ServiceSpec, force bool) ([]string, error) {
	base := filepath.Join(servicesDir, spec.Name)
	if !force {
		if _, err := os.Stat(base); err == nil {
			return nil, fmt.Errorf("target directory %s already exists (use --force to overwrite)", base)
		}
	}

	files := map[string]string{
		"cmd/main.go":                             tplMain,
		"internal/config/config.go":               tplConfig,
		"internal/api/" + spec.Pkg + "/routes.go": tplRoutes,
		"internal/api/" + spec.Pkg + "/server.go": tplServer,
		"internal/api/" + spec.Pkg + "/server_test.go": tplServerTest,
		"module/routes.go":                        tplModule,
		"Dockerfile":                              tplDockerfile,
		"deploy.snippet.yml":                      tplDeploySnippet,
	}

	created := make([]string, 0, len(files))
	for rel, body := range files {
		tpl, err := template.New(rel).Parse(body)
		if err != nil {
			return nil, fmt.Errorf("parse template %s: %w", rel, err)
		}
		var buf bytes.Buffer
		if err := tpl.Execute(&buf, spec); err != nil {
			return nil, fmt.Errorf("render %s: %w", rel, err)
		}
		target := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", target, err)
		}
		if err := os.WriteFile(target, buf.Bytes(), 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", target, err)
		}
		created = append(created, filepath.Join(spec.Name, rel))
	}
	return created, nil
}

const tplConfig = `package config

import (
	"fmt"
	"os"
	"strings"
)

type Config struct {
	AppEnv       string
	AppPort      string
	DBHost       string
	DBPort       string
	DBUser       string
	DBPassword   string
	DBName       string
	DBSSLMode    string
	DBSearchPath string
}

func Load() Config {
	return Config{
		AppEnv:       envOr("APP_ENV", "development"),
		AppPort:      envOr("APP_PORT", "{{.Port}}"),
		DBHost:       envOr("DB_HOST", "go-admin-kit-postgres"),
		DBPort:       envOr("DB_PORT", "5432"),
		DBUser:       envOr("DB_USER", "postgres"),
		DBPassword:   envOr("DB_PASSWORD", "123456"),
		DBName:       envOr("DB_NAME", "go_admin_kit"),
		DBSSLMode:    envOr("DB_SSLMODE", "disable"),
		DBSearchPath: envOr("DB_SEARCH_PATH", "{{.SchemaName}},public"),
	}
}

func (c Config) DSN() string {
	if raw := strings.TrimSpace(os.Getenv("DATABASE_URL")); raw != "" {
		return raw
	}
	return fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s TimeZone=Asia/Shanghai search_path=%s",
		c.DBHost, c.DBPort, c.DBUser, c.DBPassword, c.DBName, c.DBSSLMode, c.DBSearchPath,
	)
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
`

const tplRoutes = `package {{.Pkg}}

import (
	"github.com/gin-gonic/gin"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
)

// RegisterRoutes mounts all {{.Name}}-service HTTP routes onto r.
func (s *Server) RegisterRoutes(r *gin.Engine) {
	r.GET("/api/v1/health/live", s.HealthLive)
	r.GET("/api/v1/health/ready", s.HealthReady)
	r.GET("{{.RoutePrefix}}/health/live", s.HealthLive)
	r.GET("{{.RoutePrefix}}/health/ready", s.HealthReady)

	protected := r.Group(
		"{{.RoutePrefix}}",
		gatewayauth.RequireReadWritePermissions("{{.Name}}:read", "{{.Name}}:write"),
		sharedaudit.AuditHeaderMiddleware(),
	)
	protected.GET("/items", s.ListItems)
	protected.POST("/items", s.CreateItem)
}
`

const tplServer = `package {{.Pkg}}

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"gorm.io/gorm"
)

type Item struct {
	ID        uint64    ` + "`json:\"id\"`" + `
	TenantID  uint64    ` + "`json:\"tenant_id\"`" + `
	Name      string    ` + "`json:\"name\"`" + `
	CreatedAt time.Time ` + "`json:\"created_at\"`" + `
}

type Server struct {
	DB    *gorm.DB
	mu    sync.RWMutex
	items []Item
}

func ok(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": data})
}

func fail(c *gin.Context, status int, msg string) {
	c.JSON(status, gin.H{"code": status, "message": msg})
}

func (s *Server) HealthLive(c *gin.Context) {
	ok(c, gin.H{"status": "alive", "service": "{{.Name}}-service", "time": time.Now().Format(time.RFC3339)})
}

func (s *Server) HealthReady(c *gin.Context) {
	if s.DB != nil {
		sqlDB, err := s.DB.DB()
		if err != nil {
			fail(c, http.StatusServiceUnavailable, "database unavailable")
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		if err := sqlDB.PingContext(ctx); err != nil {
			fail(c, http.StatusServiceUnavailable, "database unavailable")
			return
		}
	}
	ok(c, gin.H{"status": "ready", "service": "{{.Name}}-service"})
}

func (s *Server) ListItems(c *gin.Context) {
	id, hasID := gatewayauth.IdentityFromGinContext(c)
	if !hasID {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Item, 0)
	for _, item := range s.items {
		if item.TenantID == id.TenantID {
			out = append(out, item)
		}
	}
	ok(c, gin.H{"list": out, "total": len(out)})
}

func (s *Server) CreateItem(c *gin.Context) {
	id, hasID := gatewayauth.IdentityFromGinContext(c)
	if !hasID {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req struct {
		Name string ` + "`json:\"name\" binding:\"required\"`" + `
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	s.mu.Lock()
	item := Item{
		ID:        uint64(len(s.items) + 1),
		TenantID:  id.TenantID,
		Name:      req.Name,
		CreatedAt: time.Now(),
	}
	s.items = append(s.items, item)
	s.mu.Unlock()
	ok(c, item)
}
`

const tplServerTest = `package {{.Pkg}}

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
)

func TestHealthAndTenantIsolatedItems(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Server{}).RegisterRoutes(r)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "{{.RoutePrefix}}/health/live", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("health/live = %d, want 200", w.Code)
	}

	// Unauthenticated write must be rejected.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "{{.RoutePrefix}}/items", bytes.NewBufferString(` + "`{\"name\":\"alpha\"}`" + `)))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated POST = %d, want 401", w.Code)
	}

	// Authenticated request with required write permission succeeds.
	req := httptest.NewRequest(http.MethodPost, "{{.RoutePrefix}}/items", bytes.NewBufferString(` + "`{\"name\":\"alpha\"}`" + `))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(gatewayauth.HeaderUserID, "1")
	req.Header.Set(gatewayauth.HeaderUsername, "admin")
	req.Header.Set(gatewayauth.HeaderTenantID, "1")
	req.Header.Set(gatewayauth.HeaderPermissions, "{{.Name}}:read,{{.Name}}:write")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("authenticated POST = %d, want 200 (%s)", w.Code, w.Body.String())
	}
}
`

const tplModule = `// Package module exposes {{.Name}}-service route mounting for OpenAPI aggregation.
package module

import (
	"github.com/gin-gonic/gin"
	{{.Pkg}}api "github.com/go-admin-kit/services/{{.Name}}/internal/api/{{.Pkg}}"
)

// MountRoutes registers {{.Name}}-service HTTP routes onto r without requiring a live DB connection.
func MountRoutes(r *gin.Engine) {
	(&{{.Pkg}}api.Server{}).RegisterRoutes(r)
}
`

const tplMain = `package main

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	{{.Pkg}}api "github.com/go-admin-kit/services/{{.Name}}/internal/api/{{.Pkg}}"
	"github.com/go-admin-kit/services/{{.Name}}/internal/config"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/metrics"
	"github.com/go-admin-kit/services/shared/pkg/observability"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func main() {
	cfg := config.Load()
	if cfg.AppEnv != "development" {
		gin.SetMode(gin.ReleaseMode)
	}

	db, err := gorm.Open(postgres.Open(cfg.DSN()), &gorm.Config{})
	if err != nil {
		log.Fatalf("db connect failed: %v", err)
	}

	shutdownTracing, err := observability.InitTracerFromEnv(context.Background(), "{{.Name}}")
	if err != nil {
		log.Printf("{{.Name}}-service tracing init failed (noop fallback): %v", err)
	}
	defer func() { _ = shutdownTracing(context.Background()) }()

	r := gin.New()
	r.Use(observability.GinTracing("{{.Name}}", "request_id"))
	metrics.Install(r)
	r.Use(gin.Recovery(), gin.LoggerWithConfig(gin.LoggerConfig{
		Skip: func(c *gin.Context) bool {
			p := c.Request.URL.Path
			return c.Writer.Status() < 400 &&
				(strings.HasSuffix(p, "/health/live") || strings.HasSuffix(p, "/health/ready"))
		},
	}))

	srv := &{{.Pkg}}api.Server{DB: db}
	srv.RegisterRoutes(r)

	httpSrv := &http.Server{
		Addr:              ":" + cfg.AppPort,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Printf("{{.Name}}-service listening on :%s", cfg.AppPort)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	sh := graceful.New(graceful.WithTimeout(10 * time.Second))
	sh.Register("http", func(ctx context.Context) error {
		return httpSrv.Shutdown(ctx)
	})
	if err := sh.WaitAndShutdown(); err != nil {
		log.Printf("{{.Name}} graceful shutdown: %v", err)
	}
}
`

const tplDockerfile = `ARG MAIN_SRC=builder
FROM golang:1.27-alpine AS builder
WORKDIR /app
ENV GOPROXY=https://goproxy.cn,direct
ENV GOSUMDB=sum.golang.google.cn
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -o main ./{{.Name}}/cmd/main.go

FROM alpine:3.24 AS prebuilt
COPY {{.Name}}/.bin/main /app/main

FROM ${MAIN_SRC} AS main-src

FROM alpine:3.24
WORKDIR /app
RUN apk add --no-cache tzdata wget \
    && addgroup -S app && adduser -S app -G app \
    && chown -R app:app /app
COPY --from=main-src --chown=app:app /app/main .
USER app
EXPOSE {{.Port}}
CMD ["./main"]
`

const tplDeploySnippet = `# Merge into microservices/docker-compose.yml under services:
  {{.Name}}-service:
    build:
      context: ./services
      dockerfile: {{.Name}}/Dockerfile
    image: ${IMAGE_PREFIX:-go-admin-kit}-{{.Name}}-service:${IMAGE_TAG:-latest}
    container_name: go-admin-kit-{{.Name}}
    restart: unless-stopped
    mem_limit: 256m
    cpus: "0.5"
    environment:
      APP_ENV: ${APP_ENV:-development}
      APP_PORT: {{.Port}}
      DB_HOST: ${DB_HOST:-go-admin-kit-postgres}
      DB_PORT: ${DB_PORT:-5432}
      DB_USER: ${DB_USER:-postgres}
      DB_PASSWORD: ${DB_PASSWORD:-123456}
      DB_NAME: ${DB_NAME:-go_admin_kit}
      DB_SEARCH_PATH: {{.SchemaName}},public
      TZ: ${TZ:-Asia/Shanghai}
    labels:
      traefik.enable: "true"
      traefik.http.routers.{{.Name}}.rule: "PathPrefix(` + "`{{.RoutePrefix}}`" + `)"
      traefik.http.routers.{{.Name}}.entrypoints: web,websecure
      traefik.http.routers.{{.Name}}.middlewares: auth-chain
      traefik.http.services.{{.Name}}.loadbalancer.server.port: "{{.Port}}"
    networks:
      - go-admin-kit-net
    healthcheck:
      test: ["CMD-SHELL", "wget -qO- http://127.0.0.1:{{.Port}}/api/v1/health/live >/dev/null || exit 1"]
      interval: 10s
      timeout: 5s
      retries: 5
`
