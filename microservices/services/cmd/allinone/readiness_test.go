package main

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/health"
	goredis "github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
)

type healthDB struct{ pool *sql.DB }

func (d healthDB) DB() (*sql.DB, error) { return d.pool, nil }

func TestReplicaProbesCacheDependencyAndListenerState(t *testing.T) {
	pool, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	redis := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: redis.Addr()})
	defer client.Close()
	healthAPI := health.NewWithClients(healthDB{pool}, client)
	ready := new(replicaReadiness)
	r := gin.New()
	ready.registerProbes(r)
	r.GET("/ready", ready.serveReadiness)
	probe := func(path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d (%s)", path, w.Code, want, w.Body.String())
		}
	}
	// Run exactly one real pass of the normal sampler; probes never call these clients.
	refresh := func() {
		ctx, cancel := context.WithCancel(context.Background())
		ready.sample(ctx, func() gin.H { defer cancel(); return healthAPI.CheckDependencies() })
	}
	probe("/internal/lb-health", 503)
	probe("/internal/startup-health", 503)
	mock.ExpectPing()
	refresh()
	ready.startingRPC.Add(1)
	probe("/internal/startup-health", 503)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	done := make(chan struct{})
	go func() { defer close(done); serveInternalGRPC(srv, listener, "identity", ready) }()
	defer srv.Stop()
	deadline := time.Now().Add(time.Second)
	for ready.startingRPC.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	for i := 0; i < 10; i++ {
		probe("/internal/lb-health", 200)
		probe("/ready", 200)
	}
	probe("/internal/startup-health", 200)
	mock.ExpectPing().WillReturnError(errors.New("temporary DB outage"))
	refresh()
	probe("/internal/lb-health", 503)
	probe("/ready", 503)
	probe("/internal/startup-health", 200)
	mock.ExpectPing()
	refresh()
	probe("/internal/lb-health", 200)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("gRPC listener did not stop")
	}
	probe("/internal/lb-health", 503)
	probe("/ready", 503)
	probe("/internal/startup-health", 503)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestReadinessRejectsStaleSampleAndDrainsImmediately(t *testing.T) {
	r := new(replicaReadiness)
	r.latest.Store(&readinessSample{checked: time.Now().Add(-2 * readinessMaxAge), healthy: true})
	if got, _ := r.status(); got != "stale" {
		t.Fatal(got)
	}
	r.latest.Store(&readinessSample{checked: time.Now(), healthy: true})
	r.draining.Store(true)
	if got, _ := r.status(); got != "draining" {
		t.Fatal(got)
	}
}

func TestPostgresDisconnectDrainsOnlyAffectedReplica(t *testing.T) {
	dsn := os.Getenv("ALLINONE_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set ALLINONE_TEST_POSTGRES_DSN to run the dependency failover test")
	}
	redis := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: redis.Addr()})
	defer client.Close()
	pools := [2]*sql.DB{}
	replicas := [2]*replicaReadiness{new(replicaReadiness), new(replicaReadiness)}
	for i := range pools {
		pool, err := sql.Open("pgx", dsn)
		if err != nil {
			t.Fatal(err)
		}
		pools[i] = pool
		defer pool.Close()
	}
	sample := func(i int) {
		ctx, cancel := context.WithCancel(context.Background())
		replicas[i].sample(ctx, func() gin.H {
			defer cancel()
			return health.NewWithClients(healthDB{pools[i]}, client).CheckDependencies()
		})
	}
	for i := range replicas {
		sample(i)
		if status, _ := replicas[i].status(); status != "ok" {
			t.Fatalf("initial replica %d readiness %s", i, status)
		}
	}
	// Disconnect only the first replica's DB pool. Both instances still have Redis and HTTP.
	if err := pools[0].Close(); err != nil {
		t.Fatal(err)
	}
	sample(0)
	sample(1)
	if status, _ := replicas[0].status(); status != "degraded" {
		t.Fatalf("disconnected replica %s", status)
	}
	if status, _ := replicas[1].status(); status != "ok" {
		t.Fatalf("healthy replica %s", status)
	}
}
