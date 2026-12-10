package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

const (
	defaultJobWebhookTimeout   = 30 * time.Second
	maxJobWebhookResponseBytes = 512
)

var (
	ErrInvalidWebhookTarget = errors.New("invalid webhook invoke target")
	ErrUnsafeWebhookTarget  = errors.New("unsafe webhook invoke target")
)

type jobWebhookTarget struct {
	Method string
	URL    string
}

func defaultJobWebhookPolicy() webhookx.Policy {
	return webhookx.Policy{
		AllowHTTP:    envBoolTrue("MONITOR_JOB_WEBHOOK_ALLOW_HTTP"),
		AllowPrivate: envBoolTrue("MONITOR_JOB_WEBHOOK_ALLOW_PRIVATE"),
	}
}

func envBoolTrue(key string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return v == "1" || v == "true" || v == "yes"
}

func parseWebhookInvokeTarget(raw string) (*jobWebhookTarget, bool, error) {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)

	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return &jobWebhookTarget{Method: http.MethodPost, URL: trimmed}, true, nil
	}
	if !strings.HasPrefix(lower, "webhook:") {
		return nil, false, nil
	}

	rest := strings.TrimSpace(trimmed[len("webhook:"):])
	restLower := strings.ToLower(rest)
	if strings.HasPrefix(restLower, "https://") || strings.HasPrefix(restLower, "http://") {
		return &jobWebhookTarget{Method: http.MethodPost, URL: rest}, true, nil
	}

	methodPart, urlPart, found := strings.Cut(rest, ":")
	if !found {
		return nil, true, fmt.Errorf("%w: expected webhook:<METHOD>:<URL>", ErrInvalidWebhookTarget)
	}
	method := strings.ToUpper(strings.TrimSpace(methodPart))
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return nil, true, fmt.Errorf("%w: unsupported HTTP method %q", ErrInvalidWebhookTarget, method)
	}
	targetURL := strings.TrimSpace(urlPart)
	targetURLLower := strings.ToLower(targetURL)
	if !strings.HasPrefix(targetURLLower, "https://") && !strings.HasPrefix(targetURLLower, "http://") {
		return nil, true, fmt.Errorf("%w: URL must start with https:// or http://", ErrInvalidWebhookTarget)
	}
	return &jobWebhookTarget{Method: method, URL: targetURL}, true, nil
}

func validateWebhookTarget(raw string, policy webhookx.Policy) (*jobWebhookTarget, error) {
	target, isWebhook, err := parseWebhookInvokeTarget(raw)
	if err != nil {
		return nil, err
	}
	if !isWebhook {
		return nil, fmt.Errorf("%w: %s", ErrUnknownInvokeTarget, raw)
	}

	parsed, err := url.Parse(target.URL)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" {
		return nil, ErrInvalidWebhookTarget
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" && (!policy.AllowHTTP || scheme != "http") {
		return nil, fmt.Errorf("%w: HTTPS is required", ErrInvalidWebhookTarget)
	}

	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if !policy.AllowPrivate {
		if ip := net.ParseIP(host); ip != nil {
			if _, ipErr := webhookx.ValidateEndpoint(context.Background(), target.URL, policy); ipErr != nil {
				if errors.Is(ipErr, webhookx.ErrUnsafeEndpoint) {
					return nil, ErrUnsafeWebhookTarget
				}
				return nil, ErrInvalidWebhookTarget
			}
		} else if isObviouslyLocalHost(host) {
			return nil, ErrUnsafeWebhookTarget
		}
	}

	return target, nil
}

func isObviouslyLocalHost(host string) bool {
	if host == "localhost" || host == "metadata" || host == "metadata.google.internal" {
		return true
	}
	return strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal")
}

func executeWebhookTarget(
	ctx context.Context,
	job localmodel.ScheduledJob,
	trigger string,
	target *jobWebhookTarget,
	policy webhookx.Policy,
	timeout time.Duration,
	secret string,
) (string, error) {
	if _, err := webhookx.ValidateEndpoint(ctx, target.URL, policy); err != nil {
		if errors.Is(err, webhookx.ErrUnsafeEndpoint) {
			return "", ErrUnsafeWebhookTarget
		}
		return "", fmt.Errorf("%w: %v", ErrInvalidWebhookTarget, err)
	}
	if timeout <= 0 {
		timeout = defaultJobWebhookTimeout
	}

	var (
		bodyBytes []byte
		body      io.Reader
	)
	switch target.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch:
		payload := map[string]any{
			"event":        "scheduled_job.triggered",
			"job_id":       job.ID,
			"job_name":     job.Name,
			"group_name":   job.GroupName,
			"trigger":      trigger,
			"triggered_at": time.Now().UTC().Format(time.RFC3339),
		}
		var err error
		bodyBytes, err = json.Marshal(payload)
		if err != nil {
			return "", err
		}
		body = bytes.NewReader(bodyBytes)
	}

	req, err := http.NewRequestWithContext(ctx, target.Method, target.URL, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "GopherForge-Cron/1.0")
	req.Header.Set("X-GopherForge-Job-ID", strconv.FormatUint(uint64(job.ID), 10))
	if job.Name != "" {
		req.Header.Set("X-GopherForge-Job-Name", job.Name)
	}
	if trigger != "" {
		req.Header.Set("X-GopherForge-Trigger", trigger)
	}
	if len(bodyBytes) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if trimmedSecret := strings.TrimSpace(secret); trimmedSecret != "" {
		ts := time.Now().UTC().Unix()
		req.Header.Set("X-GopherForge-Timestamp", strconv.FormatInt(ts, 10))
		req.Header.Set("X-GopherForge-Signature", webhookx.Signature([]byte(trimmedSecret), ts, bodyBytes))
	}

	client := webhookx.NewClient(policy, timeout)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	snippetBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxJobWebhookResponseBytes))
	snippet := strings.Join(strings.Fields(string(snippetBytes)), " ")
	suffix := ""
	if snippet != "" {
		suffix = " - " + snippet
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("webhook returned HTTP %d%s", resp.StatusCode, suffix)
	}
	return fmt.Sprintf("HTTP %d %s%s", resp.StatusCode, target.Method, suffix), nil
}
