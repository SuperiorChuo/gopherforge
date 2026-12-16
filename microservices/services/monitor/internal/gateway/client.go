package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/observability"
)

type Client struct {
	TraefikURL, PrometheusURL string
	HTTP                      *http.Client
}

func NewClient(traefik, prometheus string) *Client {
	return &Client{strings.TrimRight(traefik, "/"), strings.TrimRight(prometheus, "/"), &http.Client{Timeout: 5 * time.Second, Transport: observability.WrapHTTPTransport(nil), CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *Client) get(ctx context.Context, address string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%w: upstream connection failed", ErrUnavailable)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%w: upstream HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if err != nil || len(data) > 4*1024*1024 {
		return fmt.Errorf("%w: upstream response too large or incomplete", ErrUnavailable)
	}
	if err = json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%w: malformed upstream JSON", ErrUnavailable)
	}
	return nil
}
func (c *Client) Snapshot(ctx context.Context) (Snapshot, error) {
	var s Snapshot
	if err := c.get(ctx, c.TraefikURL+"/api/rawdata", &s); err != nil {
		return s, err
	}
	if err := c.get(ctx, c.TraefikURL+"/api/entrypoints", &s.EntryPoints); err != nil {
		return s, err
	}
	for name, r := range s.Routers {
		r.Name = name
		r.Provider = provider(name)
		s.Routers[name] = r
	}
	return s, nil
}
func (c *Client) Metrics(ctx context.Context) (map[string]map[string]float64, []string) {
	result := map[string]map[string]float64{}
	warnings := []string{}
	queries := []struct{ name, query string }{
		{"qps", `sum by(service) (rate(traefik_service_requests_total[5m]))`},
		{"error_rate", `sum by(service) (rate(traefik_service_requests_total{code=~"5.."}[5m])) / sum by(service) (rate(traefik_service_requests_total[5m]))`},
		{"p99_ms", `1000 * histogram_quantile(0.99, sum by(service,le) (rate(traefik_service_request_duration_seconds_bucket[5m])))`},
	}
	if c.PrometheusURL == "" {
		return result, []string{"Prometheus is not configured"}
	}
	for _, q := range queries {
		var resp struct {
			Status string `json:"status"`
			Data   struct {
				Result []struct {
					Metric map[string]string `json:"metric"`
					Value  []json.RawMessage `json:"value"`
				} `json:"result"`
			} `json:"data"`
		}
		err := c.get(ctx, c.PrometheusURL+"/api/v1/query?query="+url.QueryEscape(q.query), &resp)
		if err != nil || resp.Status != "success" {
			warnings = append(warnings, "Metrics unavailable: "+q.name)
			continue
		}
		for _, v := range resp.Data.Result {
			if len(v.Value) != 2 {
				continue
			}
			var raw string
			if json.Unmarshal(v.Value[1], &raw) != nil {
				continue
			}
			n, err := strconv.ParseFloat(raw, 64)
			if err != nil || raw == "NaN" || strings.Contains(raw, "Inf") {
				continue
			}
			service := v.Metric["service"]
			if result[service] == nil {
				result[service] = map[string]float64{}
			}
			result[service][q.name] = n
		}
	}
	return result, warnings
}
func routeViews(s Snapshot) []RouteView {
	groups := map[string]*RouteView{}
	for _, r := range s.Routers {
		if r.Provider == "internal" {
			continue
		}
		key := logicalName(r)
		service := qualified(r.Service, r.Provider)
		if existing := groups[key]; existing != nil {
			existing.EntryPoints = append(existing.EntryPoints, r.EntryPoints...)
			continue
		}
		upstream := s.Services[service]
		healthy := 0
		for _, state := range upstream.ServerStatus {
			if state == "UP" {
				healthy++
			}
		}
		groups[key] = &RouteView{Router: key, Rule: r.Rule, Service: service, EntryPoints: append([]string{}, r.EntryPoints...), Middlewares: r.Middlewares, Priority: r.Priority, Status: r.Status, Protected: !canGovern(r), Managed: strings.Contains(key, "gak-policy-"), Instances: len(upstream.ServerStatus), HealthyInstances: healthy}
	}
	out := make([]RouteView, 0, len(groups))
	for _, r := range groups {
		sort.Strings(r.EntryPoints)
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Router < out[j].Router })
	return out
}
