package gateway

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClearingPoliciesOmitsStandaloneEmptyCollections(t *testing.T) {
	for _, policies := range [][]Policy{nil, {{Router: "file@swarm", Enabled: false}}} {
		raw, err := Compile(fixtureSnapshot(), policies, 1, "http://monitor")
		if err != nil {
			t.Fatal(err)
		}
		var document map[string]json.RawMessage
		if err := json.Unmarshal(raw, &document); err != nil {
			t.Fatal(err)
		}
		// Traefik v3.7 file-provider rejects {"http":{"routers":{},"middlewares":{}}}.
		if len(document) != 0 {
			t.Fatalf("cleared policy must leave no standalone collections: %s", raw)
		}
	}
}

func TestOverlayCannotTieHigherPriorityAuthenticationRoute(t *testing.T) {
	s := fixtureSnapshot()
	r := s.Routers["web-file@swarm"]
	r.Name = "admin-files@swarm"
	r.Priority = 101
	r.Rule = "PathPrefix(`/api/v1/files/admin`)"
	r.Middlewares = []string{"strict-auth@docker"}
	s.Routers[r.Name] = r
	_, err := Compile(s, []Policy{{Router: "file@swarm", Enabled: true}}, 1, "http://monitor")
	if err == nil {
		t.Fatal("overlay could bypass higher-priority authentication")
	}
}
func TestRestoreCannotResurrectDeletedOrProtectedRoutes(t *testing.T) {
	policies := []Policy{{Router: "file@swarm", Enabled: true, Maintenance: true}}
	for _, revoke := range []string{"deleted", "protected", "new priority conflict"} {
		t.Run(revoke, func(t *testing.T) {
			s := fixtureSnapshot()
			switch revoke {
			case "deleted":
				s.Routers = map[string]Router{}
			case "protected":
				for n, r := range s.Routers {
					r.Rule = "PathPrefix(`/api/v1/login`)"
					s.Routers[n] = r
				}
			case "new priority conflict":
				r := s.Routers["web-file@swarm"]
				r.Name = "strict@swarm"
				r.Priority = 101
				s.Routers[r.Name] = r
			}
			raw, err := safeRestore(s, policies, 1, "http://monitor")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "gak-policy-") {
				t.Fatalf("revoked route restored: %s", raw)
			}
		})
	}
}
func TestActivationRequiresOrderedMiddlewareTLSAndEntrypoints(t *testing.T) {
	base := fixtureSnapshot()
	raw, err := Compile(base, []Policy{{Router: "file@swarm", Enabled: true}}, 1, "http://monitor")
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		HTTP struct {
			Routers     map[string]json.RawMessage `json:"routers"`
			Middlewares map[string]json.RawMessage `json:"middlewares"`
		} `json:"http"`
	}
	if err = json.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	makeObserved := func() Snapshot {
		s := Snapshot{Routers: map[string]Router{}, Middlewares: map[string]json.RawMessage{}}
		for n, raw := range config.HTTP.Routers {
			var r Router
			_ = json.Unmarshal(raw, &r)
			r.Name = n + "@file"
			r.Provider = "file"
			r.Status = "enabled"
			s.Routers[r.Name] = r
		}
		for n, raw := range config.HTTP.Middlewares {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			m["status"] = "enabled"
			s.Middlewares[n+"@file"], _ = json.Marshal(m)
		}
		return s
	}
	if !observed(makeObserved(), config.HTTP.Routers, config.HTTP.Middlewares) {
		t.Fatal("matching configuration rejected")
	}
	for _, mutate := range []string{"chain", "tls", "entrypoint"} {
		t.Run(mutate, func(t *testing.T) {
			s := makeObserved()
			for name, r := range s.Routers {
				switch mutate {
				case "chain":
					r.Middlewares[0], r.Middlewares[1] = r.Middlewares[1], r.Middlewares[0]
				case "tls":
					r.TLS = json.RawMessage(`{"options":"strict@file"}`)
				case "entrypoint":
					r.EntryPoints = []string{"different"}
				}
				s.Routers[name] = r
				break
			}
			if observed(s, config.HTTP.Routers, config.HTTP.Middlewares) {
				t.Fatal("stale configuration acknowledged")
			}
		})
	}
}
