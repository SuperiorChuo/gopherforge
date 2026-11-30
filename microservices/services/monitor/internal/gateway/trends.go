package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

// TrendPoint keeps missing samples explicit so clients never connect outages or
// interpret an absent histogram as zero latency. Timestamp is Unix milliseconds.
type TrendPoint struct {
	Timestamp    int64    `json:"timestamp"`
	QPS          *float64 `json:"qps"`
	ErrorPercent *float64 `json:"error_percent"`
	P99MS        *float64 `json:"p99_ms"`
}
type Trends struct {
	Service     string       `json:"service"`
	Range       string       `json:"range"`
	Start       int64        `json:"start"`
	End         int64        `json:"end"`
	StepSeconds int64        `json:"step_seconds"`
	Points      []TrendPoint `json:"points"`
}
type trendWindow struct{ duration, step time.Duration }

var trendWindows = map[string]trendWindow{
	"1h":  {time.Hour, 30 * time.Second},
	"6h":  {6 * time.Hour, 2 * time.Minute},
	"24h": {24 * time.Hour, 5 * time.Minute},
}
var trendServiceName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,160}@(docker|swarm)$`)

type trendCacheEntry struct {
	ready   chan struct{}
	expires time.Time
	value   Trends
	err     error
}

// Trends accepts only bounded presets and a literal service label. The cache
// bounds cardinality, deduplicates concurrent requests and respects cancellation.
func (s *Service) Trends(ctx context.Context, service, rng string) (Trends, error) {
	return s.cachedTrends(ctx, service, rng, time.Time{})
}

// A zero end selects the rolling window. Replay passes the fixed end from an
// event snapshot, keeping the trigger at the middle sample even off the minute.
func (s *Service) cachedTrends(ctx context.Context, service, rng string, end time.Time) (Trends, error) {
	window, ok := trendWindows[rng]
	if !ok || (service != "" && !trendServiceName.MatchString(service)) {
		return Trends{}, fmt.Errorf("%w: invalid trend service or range", ErrInvalid)
	}
	if s == nil || s.client == nil {
		return Trends{}, ErrUnavailable
	}
	now := time.Now()
	key := service + "/" + rng
	if end.IsZero() {
		end = now.Truncate(window.step)
	} else {
		key += "/" + strconv.FormatInt(end.Unix(), 10)
	}
	s.trendsMu.Lock()
	if s.trendsCache == nil {
		s.trendsCache = make(map[string]*trendCacheEntry)
	}
	if entry := s.trendsCache[key]; entry != nil && (entry.expires.IsZero() || time.Now().Before(entry.expires)) {
		s.trendsMu.Unlock()
		select {
		case <-ctx.Done():
			return Trends{}, ctx.Err()
		case <-entry.ready:
			return entry.value, entry.err
		}
	}
	for k, entry := range s.trendsCache {
		if !entry.expires.IsZero() && !time.Now().Before(entry.expires) {
			delete(s.trendsCache, k)
		}
	}
	if len(s.trendsCache) >= 64 {
		s.trendsMu.Unlock()
		return Trends{}, ErrUnavailable
	}
	entry := &trendCacheEntry{ready: make(chan struct{})}
	s.trendsCache[key] = entry
	s.trendsMu.Unlock()
	value, err := s.client.trends(ctx, service, rng, end, now)
	s.trendsMu.Lock()
	entry.value, entry.err = value, err
	entry.expires = time.Now().Add(30 * time.Second)
	if err != nil {
		delete(s.trendsCache, key)
	}
	close(entry.ready)
	s.trendsMu.Unlock()
	return value, err
}

func (c *Client) trends(ctx context.Context, service, rng string, windowEnd, availableThrough time.Time) (Trends, error) {
	window, ok := trendWindows[rng]
	if !ok || (service != "" && !trendServiceName.MatchString(service)) {
		return Trends{}, ErrInvalid
	}
	if c.PrometheusURL == "" {
		return Trends{}, ErrUnavailable
	}
	end := windowEnd.Unix()
	start, step := end-int64(window.duration/time.Second), int64(window.step/time.Second)
	out := Trends{Service: service, Range: rng, Start: start * 1000, End: end * 1000, StepSeconds: step, Points: make([]TrendPoint, int((end-start)/step)+1)}
	for i := range out.Points {
		out.Points[i].Timestamp = (start + int64(i)*step) * 1000
	}
	queryEnd := min(end, availableThrough.Unix())
	if queryEnd < start {
		return out, nil
	}
	selector := `service=~".+@(docker|swarm)"`
	if service != "" {
		selector = "service=" + strconv.Quote(service)
	}
	requests := `sum(rate(traefik_service_requests_total{` + selector + `}[5m]))`
	errors := `sum(rate(traefik_service_requests_total{` + selector + `,code=~"5.."}[5m]))`
	queries := []string{
		requests,
		`100 * ((` + errors + `) or (0 * ` + requests + `)) / (` + requests + `)`,
		`1000 * histogram_quantile(0.99, sum by(le) (rate(traefik_service_request_duration_seconds_bucket{` + selector + `}[5m])))`,
	}
	type result struct {
		metric int
		values map[int64]float64
		err    error
	}
	results := make(chan result, len(queries))
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	for i, expression := range queries {
		go func(metric int, query string) {
			values, err := c.trendMatrix(ctx, query, start, queryEnd, step)
			results <- result{metric, values, err}
		}(i, expression)
	}
	for range queries {
		var r result
		select {
		case <-ctx.Done():
			return Trends{}, fmt.Errorf("%w: trend query timeout", ErrUnavailable)
		case r = <-results:
		}
		if r.err != nil {
			return Trends{}, r.err
		}
		for timestamp, value := range r.values {
			index := int((timestamp - start) / step)
			p := &out.Points[index]
			switch r.metric {
			case 0:
				p.QPS = &value
			case 1:
				p.ErrorPercent = &value
			case 2:
				p.P99MS = &value
			}
		}
	}
	return out, nil
}

func (c *Client) trendMatrix(ctx context.Context, expression string, start, end, step int64) (map[int64]float64, error) {
	var response struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Values [][]json.RawMessage `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	params := url.Values{"query": {expression}, "start": {strconv.FormatInt(start, 10)}, "end": {strconv.FormatInt(end, 10)}, "step": {strconv.FormatInt(step, 10)}}
	if err := c.get(ctx, c.PrometheusURL+"/api/v1/query_range?"+params.Encode(), &response); err != nil {
		return nil, err
	}
	if response.Status != "success" || response.Data.ResultType != "matrix" || response.Data.Result == nil || len(response.Data.Result) > 1 {
		return nil, fmt.Errorf("%w: invalid Prometheus trend response", ErrUnavailable)
	}
	values := make(map[int64]float64)
	seen := make(map[int64]bool)
	for _, series := range response.Data.Result {
		if len(series.Values) > int((end-start)/step)+1 {
			return nil, fmt.Errorf("%w: too many trend samples", ErrUnavailable)
		}
		for _, sample := range series.Values {
			var timestamp float64
			var raw string
			if len(sample) != 2 || json.Unmarshal(sample[0], &timestamp) != nil || json.Unmarshal(sample[1], &raw) != nil || math.IsNaN(timestamp) || math.IsInf(timestamp, 0) {
				return nil, fmt.Errorf("%w: invalid trend sample", ErrUnavailable)
			}
			at := int64(timestamp)
			if float64(at) != timestamp || at < start || at > end || (at-start)%step != 0 || seen[at] {
				return nil, fmt.Errorf("%w: invalid trend timestamp", ErrUnavailable)
			}
			seen[at] = true
			value, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
				continue
			}
			values[at] = value
		}
	}
	return values, nil
}
