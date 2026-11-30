// Package gateway provides a bounded control plane for existing Traefik routes.
package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

var (
	ErrConflict    = errors.New("gateway revision conflict")
	ErrInvalid     = errors.New("invalid gateway policy")
	ErrUnavailable = errors.New("gateway control plane unavailable")
)

// Policy never accepts a destination URL or arbitrary Traefik configuration.
type Policy struct {
	Router            string   `json:"router"`
	Enabled           bool     `json:"enabled"`
	RequestsPerSecond int      `json:"requests_per_second"`
	Burst             int      `json:"burst"`
	AllowCIDRs        []string `json:"allow_cidrs"`
	DenyCIDRs         []string `json:"deny_cidrs"`
	Maintenance       bool     `json:"maintenance"`
}

type Revision struct {
	ID           uint64    `json:"id" gorm:"primaryKey"`
	PoliciesJSON string    `json:"-" gorm:"column:policies_json"`
	Reason       string    `json:"reason"`
	ActorID      uint      `json:"actor_id"`
	CreatedAt    time.Time `json:"created_at"`
	Status       string    `json:"status"`
	Error        string    `json:"error"`
}

func (Revision) TableName() string { return "gateway_revisions" }

type State struct {
	ID             uint      `json:"-" gorm:"primaryKey"`
	DesiredVersion uint64    `json:"desired_version"`
	AppliedVersion uint64    `json:"applied_version"`
	Status         string    `json:"status"`
	Error          string    `json:"error"`
	AppliedConfig  string    `json:"-"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (State) TableName() string { return "gateway_state" }

type PublishRequest struct {
	ExpectedVersion uint64   `json:"expected_version"`
	Policies        []Policy `json:"policies"`
	Reason          string   `json:"reason"`
	RollbackVersion uint64   `json:"rollback_version"`
}

type Router struct {
	Name        string          `json:"name"`
	Rule        string          `json:"rule"`
	RuleSyntax  string          `json:"ruleSyntax,omitempty"`
	Service     string          `json:"service"`
	EntryPoints []string        `json:"entryPoints"`
	Middlewares []string        `json:"middlewares"`
	Priority    int             `json:"priority"`
	TLS         json.RawMessage `json:"tls,omitempty"`
	Status      string          `json:"status"`
	Provider    string          `json:"provider"`
}

type EntryPoint struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	HTTP    struct {
		Middlewares []string `json:"middlewares"`
	} `json:"http"`
}

type Upstream struct {
	Status       string            `json:"status"`
	ServerStatus map[string]string `json:"serverStatus"`
	UsedBy       []string          `json:"usedBy"`
}

type Snapshot struct {
	Routers     map[string]Router          `json:"routers"`
	Services    map[string]Upstream        `json:"services"`
	Middlewares map[string]json.RawMessage `json:"middlewares"`
	EntryPoints []EntryPoint               `json:"entrypoints"`
}

type RouteView struct {
	Router           string   `json:"router"`
	Rule             string   `json:"rule"`
	Service          string   `json:"service"`
	EntryPoints      []string `json:"entrypoints"`
	Middlewares      []string `json:"middlewares"`
	Priority         int      `json:"priority"`
	Status           string   `json:"status"`
	Managed          bool     `json:"managed"`
	Protected        bool     `json:"protected"`
	Instances        int      `json:"instances"`
	HealthyInstances int      `json:"healthy_instances"`
}

type Overview struct {
	CheckedAt time.Time                     `json:"checked_at"`
	Routes    []RouteView                   `json:"routes"`
	Metrics   map[string]map[string]float64 `json:"metrics"`
	Warnings  []string                      `json:"warnings"`
	State     State                         `json:"state"`
	Policies  []Policy                      `json:"policies"`
	Writable  bool                          `json:"writable"`
}

func digest(value string) string {
	h := sha256.Sum256([]byte(value))
	return hex.EncodeToString(h[:12])
}
func qualified(name, provider string) string {
	if strings.Contains(name, "@") {
		return name
	}
	return name + "@" + provider
}
func provider(name string) string { _, p, _ := strings.Cut(name, "@"); return p }

// Traefik may split a provider router into one runtime router per entrypoint.
func logicalName(r Router) string {
	name := r.Name
	if len(r.EntryPoints) == 1 {
		name = strings.TrimPrefix(name, r.EntryPoints[0]+"-")
	}
	return name
}

func validatePolicies(policies []Policy) error {
	if len(policies) > 100 {
		return fmt.Errorf("%w: at most 100 routes", ErrInvalid)
	}
	seen := make(map[string]bool)
	for _, p := range policies {
		if p.Router == "" || len(p.Router) > 160 || seen[p.Router] {
			return fmt.Errorf("%w: duplicate or empty route", ErrInvalid)
		}
		seen[p.Router] = true
		if p.RequestsPerSecond < 0 || p.RequestsPerSecond > 100000 || p.Burst < 0 || p.Burst > 100000 || (p.RequestsPerSecond > 0 && p.Burst < 1) || (p.RequestsPerSecond == 0 && p.Burst != 0) {
			return fmt.Errorf("%w: rate must be 1–100000 with burst, or both zero", ErrInvalid)
		}
		for _, list := range [][]string{p.AllowCIDRs, p.DenyCIDRs} {
			if len(list) > 128 {
				return fmt.Errorf("%w: at most 128 CIDRs per list", ErrInvalid)
			}
			for _, raw := range list {
				if _, err := parsePrefix(raw); err != nil {
					return fmt.Errorf("%w: invalid IP/CIDR %q", ErrInvalid, raw)
				}
			}
		}
	}
	return nil
}
func parsePrefix(raw string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(raw); err == nil {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(raw)
	if err != nil || p.Addr().Is4In6() {
		return netip.Prefix{}, fmt.Errorf("invalid CIDR")
	}
	return p.Masked(), nil
}
