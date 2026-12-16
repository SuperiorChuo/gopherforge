package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	aimod "github.com/go-admin-kit/services/ai/module"
	auditmod "github.com/go-admin-kit/services/audit/module"
	authmod "github.com/go-admin-kit/services/auth/module"
	bpmmod "github.com/go-admin-kit/services/bpm/module"
	ccmod "github.com/go-admin-kit/services/cc/module"
	filemod "github.com/go-admin-kit/services/file/module"
	identitymod "github.com/go-admin-kit/services/identity/module"
	immod "github.com/go-admin-kit/services/im/module"
	"github.com/go-admin-kit/services/monitor/internal/openapi"
	monitormod "github.com/go-admin-kit/services/monitor/module"
	notifymod "github.com/go-admin-kit/services/notify/module"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	systemmod "github.com/go-admin-kit/services/system/module"
	ticketmod "github.com/go-admin-kit/services/ticket/module"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func collectRoutes(mount func(*gin.Engine)) []gin.RouteInfo {
	r := gin.New()
	mount(r)
	return r.Routes()
}

func main() {
	output := flag.String("output", "./docs/openapi.json", "OpenAPI JSON output path")
	yamlOutput := flag.String("yaml-output", "", "Optional OpenAPI YAML output path")
	title := flag.String("title", "GopherForge Platform API", "OpenAPI document title")
	version := flag.String("version", openapi.DefaultSpecVersion, "OpenAPI document version")
	server := flag.String("server", "http://localhost:18100", "OpenAPI server URL")
	flag.Parse()

	gin.SetMode(gin.ReleaseMode)

	// Open an isolated in-memory SQLite handle so DB-backed route groups in core
	// modules register without needing a live PostgreSQL instance.
	dummyDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "open dry-run db failed: %v\n", err)
		os.Exit(1)
	}
	if sqlDB, sqlErr := dummyDB.DB(); sqlErr == nil {
		defer sqlDB.Close()
	}

	deps := sharedapi.Dependencies{DB: dummyDB}
	var routes []gin.RouteInfo

	// 1. Core platform domains (allinone-core)
	routes = append(routes, collectRoutes(func(r *gin.Engine) { authmod.Mount(r, deps) })...)
	routes = append(routes, collectRoutes(func(r *gin.Engine) { identitymod.Mount(r, deps) })...)
	routes = append(routes, collectRoutes(func(r *gin.Engine) { systemmod.Mount(r, deps) })...)
	routes = append(routes, collectRoutes(func(r *gin.Engine) { auditmod.Mount(r, deps) })...)
	routes = append(routes, collectRoutes(func(r *gin.Engine) { filemod.Mount(r, deps) })...)
	routes = append(routes, collectRoutes(func(r *gin.Engine) { monitormod.Mount(r, deps) })...)

	// 2. Horizontal platform engines
	routes = append(routes, collectRoutes(aimod.MountRoutes)...)
	routes = append(routes, collectRoutes(notifymod.MountRoutes)...)
	routes = append(routes, collectRoutes(bpmmod.MountRoutes)...)
	routes = append(routes, collectRoutes(immod.MountRoutes)...)
	routes = append(routes, collectRoutes(ticketmod.MountRoutes)...)
	routes = append(routes, collectRoutes(ccmod.MountRoutes)...)

	spec := openapi.BuildSpec(routes, openapi.Options{
		Title:   *title,
		Version: *version,
		Server:  *server,
	})

	payload, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "marshal openapi spec failed: %v\n", err)
		os.Exit(1)
	}

	if err := os.MkdirAll(filepath.Dir(*output), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "create output directory failed: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*output, append(payload, '\n'), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write openapi spec failed: %v\n", err)
		os.Exit(1)
	}

	if *yamlOutput != "" {
		var generic any
		if err := json.Unmarshal(payload, &generic); err != nil {
			fmt.Fprintf(os.Stderr, "convert spec for yaml failed: %v\n", err)
			os.Exit(1)
		}
		yamlBytes, err := yaml.Marshal(generic)
		if err != nil {
			fmt.Fprintf(os.Stderr, "marshal openapi yaml failed: %v\n", err)
			os.Exit(1)
		}
		if err := os.MkdirAll(filepath.Dir(*yamlOutput), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "create yaml output directory failed: %v\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile(*yamlOutput, yamlBytes, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write openapi yaml failed: %v\n", err)
			os.Exit(1)
		}
	}

	fmt.Printf("Generated OpenAPI %s spec with %d paths across %d tags -> %s\n",
		spec.OpenAPI, len(spec.Paths), len(spec.Tags), *output)
}
