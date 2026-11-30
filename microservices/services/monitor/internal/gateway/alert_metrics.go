package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"time"
)

// These queries deliberately contain no caller-controlled labels or PromQL.
// The zero numerator is joined to observed request series only: a service with
// no 5xx series can be healthy, while an absent or idle service stays no-data.
const alertRequestIncreaseQuery = `sum by(service) (increase(traefik_service_requests_total{service=~".+@(docker|swarm)"}[5m]))`
const alertErrorPercentQuery = `100 * ((sum by(service) (increase(traefik_service_requests_total{service=~".+@(docker|swarm)",code=~"5.."}[5m])) or on(service) (0 * sum by(service) (increase(traefik_service_requests_total{service=~".+@(docker|swarm)"}[5m])))) / sum by(service) (increase(traefik_service_requests_total{service=~".+@(docker|swarm)"}[5m])))`
const alertP99MSQuery = `1000 * histogram_quantile(0.99, sum by(service,le) (rate(traefik_service_request_duration_seconds_bucket{service=~".+@(docker|swarm)"}[5m])))`

// AlertMetrics is a batch of five-minute observations keyed by the full
// Traefik service name. Missing/non-finite observations are absent, never zero.
type AlertMetrics struct {
	RequestIncrease map[string]float64
	ErrorPercent    map[string]float64
	P99MS           map[string]float64
}

// AlertServices reads only the runtime services needed by availability alerts.
// It never follows the backend URLs returned in the snapshot.
func (c *Client) AlertServices(ctx context.Context) (map[string]Upstream, error) {
	var snapshot *Snapshot
	if err := c.get(ctx, c.TraefikURL+"/api/rawdata", &snapshot); err != nil {
		return nil, err
	}
	if snapshot == nil {
		return nil, fmt.Errorf("%w: missing Traefik snapshot", ErrUnavailable)
	}
	return snapshot.Services, nil
}

// AlertMetrics collects all services in three fixed queries using one evaluation
// timestamp. HTTP limits, redirects and timeouts are enforced by Client.get.
func (c *Client) AlertMetrics(ctx context.Context) (AlertMetrics, error) {
	var result AlertMetrics
	if c.PrometheusURL == "" {
		return result, fmt.Errorf("%w: Prometheus is not configured", ErrUnavailable)
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	for _, query := range []struct {
		expression string
		values     *map[string]float64
	}{
		{alertRequestIncreaseQuery, &result.RequestIncrease},
		{alertErrorPercentQuery, &result.ErrorPercent},
		{alertP99MSQuery, &result.P99MS},
	} {
		values, err := c.alertVector(ctx, query.expression, at)
		if err != nil {
			return AlertMetrics{}, err
		}
		*query.values = values
	}
	return result, nil
}

func (c *Client) alertVector(ctx context.Context, expression, at string) (map[string]float64, error) {
	var response struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string `json:"metric"`
				Value  []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	params := url.Values{"query": {expression}, "time": {at}}
	if err := c.get(ctx, c.PrometheusURL+"/api/v1/query?"+params.Encode(), &response); err != nil {
		return nil, err
	}
	if response.Status != "success" || response.Data.ResultType != "vector" || response.Data.Result == nil {
		return nil, fmt.Errorf("%w: invalid Prometheus vector response", ErrUnavailable)
	}
	values := make(map[string]float64, len(response.Data.Result))
	seen := make(map[string]bool, len(response.Data.Result))
	for _, sample := range response.Data.Result {
		service := sample.Metric["service"]
		if service == "" {
			continue
		}
		if seen[service] {
			return nil, fmt.Errorf("%w: duplicate Prometheus service observation", ErrUnavailable)
		}
		seen[service] = true
		if len(sample.Value) != 2 {
			continue
		}
		var raw string
		if json.Unmarshal(sample.Value[1], &raw) != nil {
			continue
		}
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
			continue
		}
		values[service] = value
	}
	return values, nil
}
