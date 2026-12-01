package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

func fixtureSnapshot() Snapshot {
	s := Snapshot{Routers: map[string]Router{}, Services: map[string]Upstream{}, Middlewares: map[string]json.RawMessage{}}
	for _, ep := range []string{"web", "websecure"} {
		e := EntryPoint{Name: ep}
		e.HTTP.Middlewares = []string{"auth-sanitize@docker", "gateway-ratelimit@docker"}
		s.EntryPoints = append(s.EntryPoints, e)
		r := Router{Name: ep + "-file@swarm", Rule: "PathPrefix(`/api/v1/files`)", Service: "file", EntryPoints: []string{ep}, Middlewares: []string{"auth-sanitize@docker", "gateway-ratelimit@docker", "auth-chain@docker"}, Priority: 100, Status: "enabled", Provider: "swarm"}
		if ep == "websecure" {
			r.TLS = json.RawMessage(`{"options":"default"}`)
		}
		s.Routers[r.Name] = r
	}
	return s
}
func TestCompilerPreservesEntryPointsAuthenticationAndProvider(t *testing.T) {
	s := fixtureSnapshot()
	p := []Policy{{Router: "file@swarm", Enabled: true, Maintenance: true}}
	raw, err := Compile(s, p, 7, "http://monitor:8081")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		HTTP struct {
			Routers     map[string]Router          `json:"routers"`
			Middlewares map[string]json.RawMessage `json:"middlewares"`
		} `json:"http"`
	}
	if err = json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.HTTP.Routers) != 2 {
		t.Fatalf("HTTP and HTTPS required: %s", raw)
	}
	for _, r := range data.HTTP.Routers {
		if r.Service != "file@swarm" || r.Priority != 101 || len(r.Middlewares) != 2 || r.Middlewares[0] != "auth-chain@docker" {
			t.Fatalf("lost routing/auth or doubled global rate limit: %+v", r)
		}
		if r.EntryPoints[0] == "websecure" && len(r.TLS) == 0 {
			t.Fatal("TLS lost")
		}
	}
	if !strings.Contains(string(raw), "/check/7/") {
		t.Fatal("revision not bound")
	}
}
func TestCompilerProtectsAdministrativePathsAndBroadPrefixes(t *testing.T) {
	rules := []string{"PathPrefix(`/api`)", "PathPrefix(`/api/v1/m`)", "PathPrefix(`/api/v1/auth`)", "PathPrefix(`/api/v1/monitor`)", "PathPrefix(`/api/v1/files`) || PathPrefix(`/api/v1/login`)", "!PathPrefix(`/api/v1/files`)"}
	for _, rule := range rules {
		t.Run(rule, func(t *testing.T) {
			s := fixtureSnapshot()
			for n, r := range s.Routers {
				r.Rule = rule
				s.Routers[n] = r
			}
			_, err := Compile(s, []Policy{{Router: "file@swarm", Enabled: true}}, 1, "http://monitor")
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("protected rule accepted: %v", err)
			}
		})
	}
	s := fixtureSnapshot()
	for n, r := range s.Routers {
		r.Service = "auth"
		s.Routers[n] = r
	}
	if _, err := Compile(s, []Policy{{Router: "file@swarm", Enabled: true}}, 1, "http://monitor"); err == nil {
		t.Fatal("auth destination accepted")
	}
}
func TestPolicyValidation(t *testing.T) {
	tests := []Policy{{Router: "r", RequestsPerSecond: -1}, {Router: "r", RequestsPerSecond: 5}, {Router: "r", Burst: 1}, {Router: "r", AllowCIDRs: []string{"0.0.0.0/0;whoami"}}, {Router: "r", DenyCIDRs: []string{"::ffff:192.0.2.0/120"}}}
	for _, p := range tests {
		if err := validatePolicies([]Policy{p}); err == nil {
			t.Fatalf("invalid policy accepted: %+v", p)
		}
	}
	if err := validatePolicies([]Policy{{Router: "r", RequestsPerSecond: 5, Burst: 10, AllowCIDRs: []string{"192.0.2.1", "2001:db8::/32"}}}); err != nil {
		t.Fatal(err)
	}
}
func TestForwardedIPAndDenyPrecedence(t *testing.T) {
	trusted := []string{"172.28.0.0/16", "127.0.0.1/32"}
	for _, tc := range []struct{ remote, xff, want string }{{"172.28.0.5:1", "192.0.2.99, 198.51.100.2", "198.51.100.2"}, {"172.28.0.5:1", "198.51.100.2, 127.0.0.1", "198.51.100.2"}, {"203.0.113.2:1", "192.0.2.99", "203.0.113.2"}} {
		ip, ok := clientIP(tc.remote, tc.xff, trusted)
		if !ok || ip.String() != tc.want {
			t.Fatalf("spoofable IP: %v %v", ip, ok)
		}
	}
	if _, ok := clientIP("172.28.0.5:1", "bad", trusted); ok {
		t.Fatal("invalid IP accepted")
	}
	p := Policy{AllowCIDRs: []string{"192.0.2.0/24"}, DenyCIDRs: []string{"192.0.2.8"}}
	if allowedIP(p, netip.MustParseAddr("192.0.2.8")) || !allowedIP(p, netip.MustParseAddr("192.0.2.9")) {
		t.Fatal("deny precedence failed")
	}
}
func TestEnforcementRateSharedAcrossReplicasAndRevisions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mr := miniredis.RunT(t)
	redis := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer redis.Close()
	p := Policy{Router: "file@swarm", Enabled: true, RequestsPerSecond: 1, Burst: 2}
	a := NewService(nil, redis, Config{})
	b := NewService(nil, redis, Config{})
	a.cache[1] = []Policy{p}
	b.cache[2] = []Policy{p}
	hit := func(s *Service, v int) int {
		r := gin.New()
		r.GET("/check/:version/:key", s.Check)
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", fmt.Sprintf("/check/%d/%s", v, digest(p.Router)), nil)
		req.RemoteAddr = "192.0.2.5:42"
		r.ServeHTTP(w, req)
		return w.Code
	}
	if hit(a, 1) != 204 || hit(b, 2) != 204 || hit(a, 1) != 429 {
		t.Fatal("replica/revision budget not shared")
	}
	p.Maintenance = true
	b.cache[3] = []Policy{p}
	if hit(b, 3) != 503 {
		t.Fatal("maintenance must return503")
	}
	p.Maintenance = false
	p.DenyCIDRs = []string{"192.0.2.0/24"}
	b.cache[4] = []Policy{p}
	if hit(b, 4) != 403 {
		t.Fatal("denied IP must return403")
	}
	redis.Close()
	p.DenyCIDRs = nil
	b.cache[5] = []Policy{p}
	if hit(b, 5) != 503 {
		t.Fatal("Redis outage must fail closed")
	}
}
func TestRouteDiagnosticsDoesNotGuessUnknownMatchers(t *testing.T) {
	s := fixtureSnapshot()
	r := s.Routers["web-file@swarm"]
	r.Name = "special@swarm"
	r.Rule = "Header(`X-Test`, `yes`)"
	s.Routers[r.Name] = r
	result, err := Diagnose(s, DiagnosticRequest{URL: "http://example.test/api/v1/files"})
	if err != nil || len(result.Matches) != 1 || !result.Ambiguous || len(result.Unsupported) != 1 {
		t.Fatalf("%+v %v", result, err)
	}
}

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "db.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&State{}, &Revision{}); err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&State{ID: 1, Status: "applied"}).Error; err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	return db
}
func TestPublicationRecoveryConflictAndRollback(t *testing.T) {
	dir := t.TempDir()
	db := testDB(t)
	mr := miniredis.RunT(t)
	redis := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer redis.Close()
	var mu sync.Mutex
	broken := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		snap := fixtureSnapshot()
		if broken {
			for n, route := range snap.Routers {
				route.Service = "auth"
				snap.Routers[n] = route
			}
		}
		raw, _ := os.ReadFile(filepath.Join(dir, "gateway-policies.yaml"))
		var config struct {
			HTTP struct {
				Routers     map[string]Router         `json:"routers"`
				Middlewares map[string]map[string]any `json:"middlewares"`
			} `json:"http"`
		}
		_ = json.Unmarshal(raw, &config)
		for n, route := range config.HTTP.Routers {
			route.Name = n + "@file"
			route.Provider = "file"
			route.Status = "enabled"
			snap.Routers[route.Name] = route
		}
		for n, m := range config.HTTP.Middlewares {
			m["status"] = "enabled"
			data, _ := json.Marshal(m)
			snap.Middlewares[n+"@file"] = data
		}
		if r.URL.Path == "/api/entrypoints" {
			_ = json.NewEncoder(w).Encode(snap.EntryPoints)
		} else {
			_ = json.NewEncoder(w).Encode(snap)
		}
	}))
	defer server.Close()
	cfg := Config{TraefikURL: server.URL, DynamicDir: dir, CheckURL: "http://monitor:8081"}
	s := NewService(db, redis, cfg)
	ctx := context.Background()
	p := Policy{Router: "file@swarm", Enabled: true, Maintenance: true}
	rev, err := s.Publish(ctx, PublishRequest{Policies: []Policy{p}, Reason: "maintenance test"}, 42)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Publish(ctx, PublishRequest{Policies: []Policy{p}, Reason: "stale publish"}, 42); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale publish: %v", err)
	}
	// A new process observes the durable pending revision and restores publication.
	s = NewService(db, redis, cfg)
	if err = s.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	state, _ := s.State(ctx)
	if state.AppliedVersion != rev.ID || state.Status != "applied" {
		t.Fatalf("not acknowledged: %+v", state)
	}
	clear, err := s.Publish(ctx, PublishRequest{ExpectedVersion: rev.ID, Policies: []Policy{}, Reason: "clear policies"}, 42)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	rollback, err := s.Publish(ctx, PublishRequest{ExpectedVersion: clear.ID, RollbackVersion: rev.ID, Reason: "rollback prior"}, 42)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	state, _ = s.State(ctx)
	if state.AppliedVersion != rollback.ID {
		t.Fatal("rollback was not a new audited revision")
	}
	// Source changed between validation and application: reject and restore last acknowledged file.
	next, err := s.Publish(ctx, PublishRequest{ExpectedVersion: rollback.ID, Policies: []Policy{p}, Reason: "source changed"}, 42)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	broken = true
	mu.Unlock()
	if err = s.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	state, _ = s.State(ctx)
	var failed Revision
	db.First(&failed, next.ID)
	if state.Status != "failed" || state.AppliedVersion != rollback.ID || failed.Status != "failed" {
		t.Fatalf("failure not restored: %+v %+v", state, failed)
	}
}

func TestReconcileSettledPublicationStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/entrypoints" {
			_ = json.NewEncoder(w).Encode([]EntryPoint{})
			return
		}
		_ = json.NewEncoder(w).Encode(Snapshot{})
	}))
	defer server.Close()
	redis := goredis.NewClient(&goredis.Options{Addr: miniredis.RunT(t).Addr()})
	defer redis.Close()

	for _, tc := range []struct {
		name       string
		applied    uint64
		lastFailed uint64
		want       string
	}{
		{"empty bootstrap recovered", 0, 0, "applied"},
		{"accepted revision recovered", 6, 5, "applied"},
		{"newer rejected publication retained", 6, 7, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testDB(t)
			const failure = "Gateway update rejected; prior policies restored against current routes (revoked routes excluded)"
			if tc.applied > 0 {
				if err := db.Create(&Revision{ID: tc.applied, PoliciesJSON: "[]", Status: "applied"}).Error; err != nil {
					t.Fatal(err)
				}
			}
			if tc.lastFailed > 0 {
				if err := db.Create(&Revision{ID: tc.lastFailed, PoliciesJSON: "[]", Status: "failed", Error: failure}).Error; err != nil {
					t.Fatal(err)
				}
			}
			state := State{ID: 1, DesiredVersion: tc.applied, AppliedVersion: tc.applied, AppliedConfig: "{}", Status: "failed", Error: failure}
			if err := db.Save(&state).Error; err != nil {
				t.Fatal(err)
			}
			service := NewService(db, redis, Config{TraefikURL: server.URL, DynamicDir: t.TempDir()})
			ctx := context.Background()
			if err := service.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			got, err := service.State(ctx)
			if err != nil || got.Status != tc.want || (got.Error != "") != (tc.want == "failed") || got.AppliedVersion != tc.applied || got.DesiredVersion != tc.applied {
				t.Fatalf("reconciled status=%q error=%q desired=%d applied=%d, want status=%q version=%d (read error %v)", got.Status, got.Error, got.DesiredVersion, got.AppliedVersion, tc.want, tc.applied, err)
			}
			if tc.lastFailed > 0 {
				var revision Revision
				if err := db.First(&revision, tc.lastFailed).Error; err != nil || revision.Status != "failed" || revision.Error != failure {
					t.Fatalf("rejected revision changed: %+v, %v", revision, err)
				}
			}
		})
	}
}
