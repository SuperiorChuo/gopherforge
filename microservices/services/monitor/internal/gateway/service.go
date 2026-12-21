package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Config struct {
	TraefikURL, PrometheusURL, DynamicDir, CheckURL string
	TrustedProxies                                  []string
}

func ConfigFromEnv() Config {
	value := func(key, fallback string) string {
		if s := strings.TrimSpace(os.Getenv(key)); s != "" {
			return s
		}
		return fallback
	}
	return Config{TraefikURL: value("GATEWAY_TRAEFIK_URL", "http://go-admin-kit-gateway:8080"), PrometheusURL: value("GATEWAY_PROMETHEUS_URL", "http://go-admin-kit-prometheus:9090"), DynamicDir: os.Getenv("GATEWAY_POLICY_DYNAMIC_DIR"), CheckURL: value("GATEWAY_POLICY_CHECK_URL", "http://go-admin-kit-monitor:8081"), TrustedProxies: strings.Split(value("GATEWAY_POLICY_TRUSTED_PROXIES", "127.0.0.1/32,::1/128,172.22.0.1/32,172.28.0.0/16"), ",")}
}

type Service struct {
	db          *gorm.DB
	redis       goredis.UniversalClient
	client      *Client
	cfg         Config
	cacheMu     sync.Mutex
	cache       map[uint64][]Policy
	trendsMu    sync.Mutex
	trendsCache map[string]*trendCacheEntry
}

func NewService(db *gorm.DB, redis goredis.UniversalClient, cfg Config) *Service {
	return &Service{db: db, redis: redis, client: NewClient(cfg.TraefikURL, cfg.PrometheusURL), cfg: cfg, cache: make(map[uint64][]Policy)}
}
func (s *Service) Writable() bool {
	return s != nil && s.db != nil && s.cfg.DynamicDir != "" && s.redis != nil
}
func (s *Service) State(ctx context.Context) (State, error) {
	var state State
	if s == nil || s.db == nil {
		return state, ErrUnavailable
	}
	err := dbscope.System(s.db.WithContext(ctx)).First(&state, 1).Error
	return state, err
}
func (s *Service) policies(ctx context.Context, id uint64) ([]Policy, error) {
	if id == 0 {
		return []Policy{}, nil
	}
	s.cacheMu.Lock()
	cached, ok := s.cache[id]
	s.cacheMu.Unlock()
	if ok {
		return cached, nil
	}
	var rev Revision
	if s.db == nil {
		return nil, ErrUnavailable
	}
	if err := dbscope.System(s.db.WithContext(ctx)).First(&rev, id).Error; err != nil {
		return nil, err
	}
	var policies []Policy
	if err := json.Unmarshal([]byte(rev.PoliciesJSON), &policies); err != nil {
		return nil, err
	}
	s.cacheMu.Lock()
	if len(s.cache) >= 32 {
		s.cache = make(map[uint64][]Policy)
	}
	s.cache[id] = policies
	s.cacheMu.Unlock()
	return policies, nil
}
func (s *Service) Overview(ctx context.Context) (Overview, error) {
	out := Overview{CheckedAt: time.Now().UTC(), Routes: []RouteView{}, Policies: []Policy{}, Warnings: []string{}, Metrics: map[string]map[string]float64{}, Writable: s.Writable()}
	state, err := s.State(ctx)
	if err != nil {
		return out, err
	}
	out.State = state
	out.Policies, err = s.policies(ctx, state.DesiredVersion)
	if err != nil {
		return out, err
	}
	snap, err := s.client.Snapshot(ctx)
	if err != nil {
		out.Warnings = append(out.Warnings, "Traefik is unavailable")
	} else {
		out.Routes = routeViews(snap)
	}
	metrics, warnings := s.client.Metrics(ctx)
	out.Metrics = metrics
	out.Warnings = append(out.Warnings, warnings...)
	return out, nil
}
func (s *Service) History(ctx context.Context, before uint64) ([]Revision, error) {
	out := []Revision{}
	if s == nil || s.db == nil {
		return out, ErrUnavailable
	}
	q := dbscope.System(s.db.WithContext(ctx)).Order("id DESC").Limit(50)
	if before > 0 {
		q = q.Where("id < ?", before)
	}
	err := q.Find(&out).Error
	return out, err
}
func (s *Service) Diagnose(ctx context.Context, input DiagnosticRequest) (DiagnosticResult, error) {
	if s == nil {
		return DiagnosticResult{}, ErrUnavailable
	}
	snap, err := s.client.Snapshot(ctx)
	if err != nil {
		return DiagnosticResult{}, err
	}
	return Diagnose(snap, input)
}
func (s *Service) Publish(ctx context.Context, req PublishRequest, actor uint) (Revision, error) {
	var rev Revision
	if !s.Writable() {
		return rev, ErrUnavailable
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if len([]rune(req.Reason)) < 3 || len([]rune(req.Reason)) > 500 {
		return rev, fmt.Errorf("%w: reason must contain 3–500 characters", ErrInvalid)
	}
	if req.RollbackVersion > 0 {
		var prior Revision
		if err := dbscope.System(s.db.WithContext(ctx)).First(&prior, req.RollbackVersion).Error; err != nil {
			return rev, fmt.Errorf("%w: rollback revision not found", ErrInvalid)
		}
		if prior.Status != "applied" {
			return rev, fmt.Errorf("%w: rollback requires a previously applied revision", ErrInvalid)
		}
		if err := json.Unmarshal([]byte(prior.PoliciesJSON), &req.Policies); err != nil {
			return rev, err
		}
	}
	if req.Policies == nil {
		req.Policies = []Policy{}
	}
	snap, err := s.client.Snapshot(ctx)
	if err != nil {
		return rev, err
	}
	if _, err = Compile(snap, req.Policies, 1, s.cfg.CheckURL); err != nil {
		return rev, err
	}
	payload, err := json.Marshal(req.Policies)
	if err != nil {
		return rev, err
	}
	err = dbscope.System(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		var state State
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&state, 1).Error; err != nil {
			return err
		}
		if state.DesiredVersion != req.ExpectedVersion || state.Status == "pending" {
			return ErrConflict
		}
		rev = Revision{PoliciesJSON: string(payload), Reason: req.Reason, ActorID: actor, Status: "pending"}
		if err := tx.Create(&rev).Error; err != nil {
			return err
		}
		return tx.Model(&state).Updates(map[string]any{"desired_version": rev.ID, "status": "pending", "error": ""}).Error
	})
	return rev, err
}

// Run serializes file publishers with a database row lock, including start-first replicas.
// The desired revision commits before filesystem I/O, so a crash is retried on startup.
func (s *Service) Run(ctx context.Context) {
	if !s.Writable() {
		return
	}
	// Reconcile every 30s (down from 5s) to cut steady-state Traefik /api/rawdata polling by 6x
	// while still detecting route drift promptly; explicit publish/rollback calls Reconcile directly.
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
		if err := s.Reconcile(runCtx); err != nil && ctx.Err() == nil {
			log.Printf("gateway policy reconciliation failed: %v", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Service) Reconcile(ctx context.Context) error {
	if !s.Writable() {
		return ErrUnavailable
	}
	return dbscope.System(s.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		var state State
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "NOWAIT"}).First(&state, 1).Error; err != nil {
			return err
		}
		policies := []Policy{}
		if state.DesiredVersion > 0 {
			var rev Revision
			if err := tx.First(&rev, state.DesiredVersion).Error; err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(rev.PoliciesJSON), &policies); err != nil {
				return err
			}
		}
		snap, err := s.client.Snapshot(ctx)
		if err != nil {
			return err
		}
		config, err := Compile(snap, policies, state.DesiredVersion, s.cfg.CheckURL)
		if err == nil {
			current, readErr := os.ReadFile(filepath.Join(s.cfg.DynamicDir, "gateway-policies.yaml"))
			wrote := false
			if readErr != nil || string(current) != string(config) {
				err = atomicWrite(s.cfg.DynamicDir, config)
				wrote = err == nil
			}
			// Only poll Traefik waitApplied when we wrote new config OR current snap has not yet observed it.
			if err == nil && (wrote || !configObserved(snap, config)) {
				err = s.waitApplied(ctx, config, 8*time.Second)
			}
		}
		if err != nil {
			// Rebuild the prior policy against current sources: deleted routes must stay deleted,
			// and new authentication/TLS settings must never be reverted by a historical file.
			priorPolicies := []Policy{}
			if state.AppliedVersion > 0 {
				var priorRevision Revision
				if e := tx.First(&priorRevision, state.AppliedVersion).Error; e != nil {
					return e
				}
				if e := json.Unmarshal([]byte(priorRevision.PoliciesJSON), &priorPolicies); e != nil {
					return e
				}
			}
			prior, restoreBuildErr := safeRestore(snap, priorPolicies, state.AppliedVersion, s.cfg.CheckURL)
			if restoreBuildErr != nil {
				return errors.Join(err, restoreBuildErr)
			}
			if restoreErr := atomicWrite(s.cfg.DynamicDir, prior); restoreErr != nil {
				return errors.Join(err, restoreErr)
			}
			if restoreErr := s.waitApplied(ctx, prior, 5*time.Second); restoreErr != nil {
				return errors.Join(err, restoreErr)
			}
			message := "Gateway update rejected; prior policies restored against current routes (revoked routes excluded)"
			if state.DesiredVersion != state.AppliedVersion {
				if e := tx.Model(&Revision{}).Where("id = ?", state.DesiredVersion).Updates(map[string]any{"status": "failed", "error": message}).Error; e != nil {
					return e
				}
			}
			return tx.Model(&state).Updates(map[string]any{"desired_version": state.AppliedVersion, "status": "failed", "error": message, "applied_config": string(prior)}).Error
		}
		if state.DesiredVersion > 0 && (state.AppliedVersion != state.DesiredVersion || state.Status != "applied" || state.Error != "") {
			if err := tx.Model(&Revision{}).Where("id = ?", state.DesiredVersion).Updates(map[string]any{"status": "applied", "error": ""}).Error; err != nil {
				return err
			}
		}
		status, message := "applied", ""
		if state.Status == "failed" && state.DesiredVersion == state.AppliedVersion {
			// Rechecking an accepted config can fail temporarily. Keep a publication
			// error only if a newer revision was actually rejected after this one.
			var latest Revision
			if err := tx.Select("status").Where("id > ?", state.AppliedVersion).Order("id DESC").Limit(1).Find(&latest).Error; err != nil {
				return err
			}
			if latest.Status == "failed" {
				status, message = state.Status, state.Error
			}
		}
		if state.AppliedVersion == state.DesiredVersion && state.AppliedConfig == string(config) && state.Status == status && state.Error == message {
			return nil
		}
		return tx.Model(&state).Updates(map[string]any{"applied_version": state.DesiredVersion, "status": status, "error": message, "applied_config": string(config)}).Error
	})
}

func atomicWrite(dir string, data []byte) error {
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".gateway-*")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if err = file.Chmod(0640); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(name, filepath.Join(dir, "gateway-policies.yaml")); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	// Traefik v3.7 reads nested configs but watches only the provider root.
	// Touch this directory so its parent receives IN_ATTRIB after the atomic
	// replacement; monitor still needs write access only to its own directory.
	now := time.Now()
	if err = os.Chtimes(dir, now, now); err != nil {
		return err
	}
	return d.Sync()
}
func configObserved(snap Snapshot, data []byte) bool {
	var expected struct {
		HTTP struct {
			Routers     map[string]json.RawMessage `json:"routers"`
			Middlewares map[string]json.RawMessage `json:"middlewares"`
		} `json:"http"`
	}
	if err := json.Unmarshal(data, &expected); err != nil {
		return false
	}
	return observed(snap, expected.HTTP.Routers, expected.HTTP.Middlewares)
}

func (s *Service) waitApplied(ctx context.Context, data []byte, timeout time.Duration) error {
	var expected struct {
		HTTP struct {
			Routers     map[string]json.RawMessage `json:"routers"`
			Middlewares map[string]json.RawMessage `json:"middlewares"`
		} `json:"http"`
	}
	if err := json.Unmarshal(data, &expected); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		snap, err := s.client.Snapshot(ctx)
		if err == nil && observed(snap, expected.HTTP.Routers, expected.HTTP.Middlewares) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: gateway activation not acknowledged", ErrUnavailable)
		case <-tick.C:
		}
	}
}
func observed(s Snapshot, routers, middlewares map[string]json.RawMessage) bool {
	count := 0
	for name, r := range s.Routers {
		if r.Provider == "file" && strings.Contains(name, "gak-policy-") {
			count++
			key := strings.TrimSuffix(logicalName(r), "@file")
			raw, ok := routers[key]
			if !ok || r.Status != "enabled" {
				return false
			}
			var expected Router
			if json.Unmarshal(raw, &expected) != nil {
				return false
			}
			if r.Rule != expected.Rule || r.Service != expected.Service || r.Priority != expected.Priority {
				return false
			}
			chain := r.Middlewares
			if len(r.EntryPoints) == 1 {
				for _, ep := range s.EntryPoints {
					if ep.Name == r.EntryPoints[0] && hasPrefix(chain, ep.HTTP.Middlewares) {
						chain = chain[len(ep.HTTP.Middlewares):]
					}
				}
			}
			if !slices.Equal(chain, expected.Middlewares) || !slices.Equal(r.EntryPoints, expected.EntryPoints) {
				return false
			}
			var actualTLS, expectedTLS any
			if len(r.TLS) > 0 {
				if json.Unmarshal(r.TLS, &actualTLS) != nil {
					return false
				}
			}
			if len(expected.TLS) > 0 {
				if json.Unmarshal(expected.TLS, &expectedTLS) != nil {
					return false
				}
			}
			if !reflect.DeepEqual(actualTLS, expectedTLS) {
				return false
			}
		}
	}
	if count != len(routers) {
		return false
	}
	for name, expected := range middlewares {
		raw, ok := s.Middlewares[name+"@file"]
		if !ok {
			return false
		}
		var a, b struct {
			ForwardAuth struct {
				Address            string   `json:"address"`
				TrustForwardHeader bool     `json:"trustForwardHeader"`
				AuthRequestHeaders []string `json:"authRequestHeaders"`
			} `json:"forwardAuth"`
			Status string `json:"status"`
		}
		if json.Unmarshal(raw, &a) != nil || json.Unmarshal(expected, &b) != nil || a.Status != "enabled" || !reflect.DeepEqual(a.ForwardAuth, b.ForwardAuth) {
			return false
		}
	}
	return true
}
