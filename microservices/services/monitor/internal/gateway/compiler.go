package gateway

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

func safePath(value string) bool {
	if value == "/uploads" || strings.HasPrefix(value, "/uploads/") {
		return true
	}
	if !strings.HasPrefix(value, "/api/v1/") {
		return false
	}
	part := strings.Split(strings.TrimPrefix(value, "/api/v1/"), "/")[0]
	if part == "" || strings.ContainsAny(value, "%\\") {
		return false
	}
	for _, protected := range []string{"auth", "login", "register", "refresh", "logout", "captcha", "oauth", "oauth2", "password", "user", "users", "roles", "permissions", "departments", "tenants", "posts", "tenant-packages", "console-routes", "menus", "dict-types", "dict-items", "dicts", "notices", "system-settings", "online-users", "ws", "system", "codegen", "sms", "error-codes", "edge-certs", "monitor", "health", "metrics", "login-security"} {
		if strings.HasPrefix(protected, part) || strings.HasPrefix(part, protected) {
			return false
		}
	}
	return true
}
func ruleBounded(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return ruleBounded(e.X)
	case *ast.BinaryExpr:
		if e.Op == token.LAND {
			return ruleBounded(e.X) || ruleBounded(e.Y)
		}
		if e.Op == token.LOR {
			return ruleBounded(e.X) && ruleBounded(e.Y)
		}
	case *ast.CallExpr:
		f, ok := e.Fun.(*ast.Ident)
		if !ok || (f.Name != "Path" && f.Name != "PathPrefix") || len(e.Args) == 0 {
			return false
		}
		for _, a := range e.Args {
			l, ok := a.(*ast.BasicLit)
			if !ok {
				return false
			}
			v, err := strconv.Unquote(l.Value)
			if err != nil || !safePath(v) {
				return false
			}
		}
		return true
	}
	return false
}
func canGovern(r Router) bool {
	if r.Provider != "docker" && r.Provider != "swarm" {
		return false
	}
	base, _, _ := strings.Cut(r.Service, "@")
	switch base {
	case "auth", "identity", "system", "monitor", "frontend", "api", "dashboard", "":
		return false
	}
	if r.Status != "enabled" || r.Priority <= 0 || r.Priority >= 1000000 {
		return false
	}
	if r.RuleSyntax != "" && r.RuleSyntax != "default" && r.RuleSyntax != "v3" {
		return false
	}
	expr, err := parser.ParseExpr(r.Rule)
	return err == nil && ruleBounded(expr)
}

// Compile references provider-owned services; it never copies container IPs.
// Runtime entrypoint middleware is removed from the copy because Traefik prepends it again.
func Compile(s Snapshot, policies []Policy, version uint64, checkURL string) ([]byte, error) {
	if err := validatePolicies(policies); err != nil {
		return nil, err
	}
	routers := map[string]any{}
	middlewares := map[string]any{}
	for _, p := range policies {
		found := false
		for _, r := range s.Routers {
			if logicalName(r) != p.Router {
				continue
			}
			found = true
			if !canGovern(r) {
				return nil, fmt.Errorf("%w: protected or unsupported router %s", ErrInvalid, p.Router)
			}
			if !p.Enabled {
				continue
			}
			// A tie with a different higher-priority router could bypass its auth chain.
			for _, other := range s.Routers {
				if other.Provider == "file" && strings.Contains(other.Name, "gak-policy-") {
					continue
				}
				if other.Priority == r.Priority+1 && sharedEntryPoint(r.EntryPoints, other.EntryPoints) {
					return nil, fmt.Errorf("%w: overlay priority conflicts with %s", ErrInvalid, other.Name)
				}
			}
			name := "gak-policy-" + digest(r.Name)
			chain := append([]string{}, r.Middlewares...)
			if len(r.EntryPoints) == 1 {
				for _, ep := range s.EntryPoints {
					if ep.Name == r.EntryPoints[0] && hasPrefix(chain, ep.HTTP.Middlewares) {
						chain = chain[len(ep.HTTP.Middlewares):]
					}
				}
			}
			for i, m := range chain {
				chain[i] = qualified(m, r.Provider)
			}
			gate := "gak-policy-" + digest(p.Router)
			chain = append(chain, gate+"@file")
			config := map[string]any{"rule": r.Rule, "priority": r.Priority + 1, "entryPoints": r.EntryPoints, "service": qualified(r.Service, r.Provider), "middlewares": chain}
			if len(r.TLS) > 0 && string(r.TLS) != "null" {
				var tls map[string]any
				if err := json.Unmarshal(r.TLS, &tls); err != nil {
					return nil, err
				}
				if option, ok := tls["options"].(string); ok && option != "default" && option != "" {
					tls["options"] = qualified(option, r.Provider)
				}
				config["tls"] = tls
			}
			routers[name] = config
			middlewares[gate] = map[string]any{"forwardAuth": map[string]any{"address": strings.TrimRight(checkURL, "/") + "/internal/gateway/check/" + strconv.FormatUint(version, 10) + "/" + digest(p.Router), "trustForwardHeader": true, "authRequestHeaders": []string{"X-Forwarded-For"}}}
		}
		if !found && p.Enabled {
			return nil, fmt.Errorf("%w: route disappeared: %s", ErrInvalid, p.Router)
		}
	}
	// Traefik's file decoder rejects empty router/middleware maps as standalone
	// elements. An empty document clears this provider contribution safely.
	if len(routers) == 0 {
		return []byte("{}"), nil
	}
	return json.Marshal(map[string]any{"http": map[string]any{"routers": routers, "middlewares": middlewares}})
}
func sharedEntryPoint(a, b []string) bool {
	for _, left := range a {
		for _, right := range b {
			if left == right {
				return true
			}
		}
	}
	return false
}

// safeRestore drops revoked, protected or conflicting routes before rebuilding an older policy set.
func safeRestore(s Snapshot, policies []Policy, version uint64, checkURL string) ([]byte, error) {
	kept := []Policy{}
	for _, p := range policies {
		if !p.Enabled {
			continue
		}
		if _, err := Compile(s, []Policy{p}, version, checkURL); err == nil {
			kept = append(kept, p)
		}
	}
	return Compile(s, kept, version, checkURL)
}

func hasPrefix(values, prefix []string) bool {
	if len(prefix) > len(values) {
		return false
	}
	for i, v := range prefix {
		if values[i] != v {
			return false
		}
	}
	return true
}

type DiagnosticRequest struct {
	URL    string `json:"url"`
	Method string `json:"method"`
}
type DiagnosticResult struct {
	Matches     []RouteView `json:"matches"`
	Unsupported []string    `json:"unsupported"`
	Ambiguous   bool        `json:"ambiguous"`
}

func Diagnose(s Snapshot, input DiagnosticRequest) (DiagnosticResult, error) {
	out := DiagnosticResult{Matches: []RouteView{}, Unsupported: []string{}}
	u, err := url.ParseRequestURI(input.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return out, fmt.Errorf("%w: absolute HTTP(S) URL required", ErrInvalid)
	}
	if input.Method == "" {
		input.Method = http.MethodGet
	}
	input.Method = strings.ToUpper(input.Method)
	views := routeViews(s)
	for _, v := range views {
		ep := "web"
		if u.Scheme == "https" {
			ep = "websecure"
		}
		hasEP := false
		for _, e := range v.EntryPoints {
			if e == ep {
				hasEP = true
			}
		}
		if !hasEP {
			continue
		}
		expr, err := parser.ParseExpr(v.Rule)
		if err != nil {
			out.Unsupported = append(out.Unsupported, v.Router)
			continue
		}
		match, known := matchRule(expr, u, input.Method)
		if !known {
			out.Unsupported = append(out.Unsupported, v.Router)
		} else if match {
			out.Matches = append(out.Matches, v)
		}
	}
	sort.Slice(out.Matches, func(i, j int) bool { return out.Matches[i].Priority > out.Matches[j].Priority })
	out.Ambiguous = len(out.Unsupported) > 0 || (len(out.Matches) > 1 && out.Matches[0].Priority == out.Matches[1].Priority)
	return out, nil
}
func matchRule(expr ast.Expr, u *url.URL, method string) (bool, bool) {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return matchRule(e.X, u, method)
	case *ast.UnaryExpr:
		if e.Op == token.NOT {
			m, k := matchRule(e.X, u, method)
			return !m, k
		}
	case *ast.BinaryExpr:
		a, ak := matchRule(e.X, u, method)
		b, bk := matchRule(e.Y, u, method)
		if e.Op == token.LAND {
			if (ak && !a) || (bk && !b) {
				return false, true
			}
			return a && b, ak && bk
		}
		if e.Op == token.LOR {
			if (ak && a) || (bk && b) {
				return true, true
			}
			return false, ak && bk
		}
	case *ast.CallExpr:
		f, ok := e.Fun.(*ast.Ident)
		if !ok {
			return false, false
		}
		for _, arg := range e.Args {
			literal, ok := arg.(*ast.BasicLit)
			if !ok {
				return false, false
			}
			v, err := strconv.Unquote(literal.Value)
			if err != nil {
				return false, false
			}
			switch f.Name {
			case "Host":
				if strings.EqualFold(u.Hostname(), v) {
					return true, true
				}
			case "Path":
				if u.Path == v {
					return true, true
				}
			case "PathPrefix":
				if strings.HasPrefix(u.Path, v) {
					return true, true
				}
			case "Method":
				if method == v {
					return true, true
				}
			default:
				return false, false
			}
		}
		return false, true
	}
	return false, false
}
