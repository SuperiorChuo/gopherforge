package bootstrap

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
)

func TestSetupCORSAllowsLocalDevelopmentOrigins(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	SetupCORS(router, "development", CORSOptions{
		AllowOrigins:     []string{"http://127.0.0.1:3002"},
		AllowMethods:     []string{http.MethodGet, http.MethodOptions},
		AllowHeaders:     []string{"Origin", "Content-Type"},
		AllowCredentials: true,
		MaxAgeHours:      12,
	})
	router.GET("/probe", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set("Origin", "http://127.0.0.1:5173")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:5173" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want http://127.0.0.1:5173", got)
	}
}

func TestSetupCORSProductionDisallowsWildcardWithCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	SetupCORS(router, "production", CORSOptions{
		AllowOrigins:     []string{"*"},
		AllowMethods:     []string{http.MethodGet},
		AllowCredentials: true,
	})
	router.GET("/probe", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want empty when wildcard+credentials disallowed", got)
	}
}

func TestEnvIntAndConfigureGinWriters(t *testing.T) {
	t.Setenv("TEST_BOOTSTRAP_PORT", "9091")
	if got := EnvInt("TEST_BOOTSTRAP_PORT", 8080); got != 9091 {
		t.Fatalf("EnvInt() = %d, want 9091", got)
	}
	t.Setenv("TEST_BOOTSTRAP_PORT", "not-a-number")
	if got := EnvInt("TEST_BOOTSTRAP_PORT", 8080); got != 8080 {
		t.Fatalf("EnvInt(invalid) = %d, want 8080", got)
	}

	origMode := gin.Mode()
	origOut := gin.DefaultWriter
	origErr := gin.DefaultErrorWriter
	t.Cleanup(func() {
		gin.SetMode(origMode)
		gin.DefaultWriter = origOut
		gin.DefaultErrorWriter = origErr
	})

	ConfigureGinWriters("production")
	if gin.Mode() != gin.ReleaseMode || gin.DefaultWriter != io.Discard || gin.DefaultErrorWriter != io.Discard {
		t.Fatal("ConfigureGinWriters(production) did not configure release mode and discard writers")
	}
}

func TestStopOperationLogProcessor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(done)
	}()
	if err := StopOperationLogProcessor(cancel, done, time.Second); err != nil {
		t.Fatalf("StopOperationLogProcessor() error = %v", err)
	}

	if err := StopOperationLogProcessor(nil, make(chan struct{}), 10*time.Millisecond); err == nil {
		t.Fatal("StopOperationLogProcessor() expected timeout error")
	}
}

func TestServeHTTPServerDrainsInFlightRequests(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-release
			w.WriteHeader(http.StatusNoContent)
		}),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	srvErr := make(chan error, 1)
	go func() {
		srvErr <- ServeHTTPServer(ctx, srv, ln, graceful.New(graceful.WithTimeout(time.Second)))
	}()

	clientErr := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			clientErr <- err
			return
		}
		_ = resp.Body.Close()
		clientErr <- nil
	}()

	<-started
	cancel()
	close(release)

	if err := <-clientErr; err != nil {
		t.Fatalf("client error = %v", err)
	}
	if err := <-srvErr; err != nil {
		t.Fatalf("ServeHTTPServer() error = %v", err)
	}
}
