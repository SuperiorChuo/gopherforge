package ai

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

const allowPrivateEndpointsEnv = "AI_ALLOW_PRIVATE_ENDPOINTS"

type outboundClientCacheKey struct {
	allowHTTP    bool
	allowPrivate bool
	timeout      time.Duration
}

var (
	outboundPolicyMu       sync.RWMutex
	outboundPolicyOverride *webhookx.Policy

	outboundClientsMu sync.Mutex
	outboundClients   = make(map[outboundClientCacheKey]*http.Client)
)

// OutboundPolicy returns the SSRF protection policy for upstream AI provider
// and discovery HTTP calls. Private, loopback, and link-local destinations are
// blocked by default; operators running local LLM servers (e.g. Ollama/vLLM)
// can opt in via AI_ALLOW_PRIVATE_ENDPOINTS=true.
func OutboundPolicy() webhookx.Policy {
	outboundPolicyMu.RLock()
	override := outboundPolicyOverride
	outboundPolicyMu.RUnlock()
	if override != nil {
		return *override
	}
	allowPrivate := strings.EqualFold(strings.TrimSpace(os.Getenv(allowPrivateEndpointsEnv)), "true")
	return webhookx.Policy{
		AllowHTTP:    true,
		AllowPrivate: allowPrivate,
	}
}

// SetOutboundPolicyForTest overrides the AI outbound SSRF policy and returns a
// restore callback. Intended for tests talking to local httptest servers.
func SetOutboundPolicyForTest(policy webhookx.Policy) func() {
	outboundPolicyMu.Lock()
	prev := outboundPolicyOverride
	copied := policy
	outboundPolicyOverride = &copied
	outboundPolicyMu.Unlock()
	return func() {
		outboundPolicyMu.Lock()
		outboundPolicyOverride = prev
		outboundPolicyMu.Unlock()
	}
}

// ValidateEndpointURL validates rawURL against the active AI outbound SSRF policy.
func ValidateEndpointURL(ctx context.Context, rawURL string) error {
	_, err := webhookx.ValidateEndpoint(ctx, rawURL, OutboundPolicy())
	return err
}

// NewOutboundHTTPClient returns an SSRF-protected http.Client configured with
// the active AI outbound policy and timeout.
func NewOutboundHTTPClient(timeout time.Duration) *http.Client {
	return newOutboundHTTPClientWithPolicy(OutboundPolicy(), timeout)
}

func newOutboundHTTPClientWithPolicy(policy webhookx.Policy, timeout time.Duration) *http.Client {
	if policy.Resolver != nil {
		return webhookx.NewClient(policy, timeout)
	}
	key := outboundClientCacheKey{
		allowHTTP:    policy.AllowHTTP,
		allowPrivate: policy.AllowPrivate,
		timeout:      timeout,
	}
	outboundClientsMu.Lock()
	defer outboundClientsMu.Unlock()
	if client, ok := outboundClients[key]; ok {
		return client
	}
	client := webhookx.NewClient(policy, timeout)
	outboundClients[key] = client
	return client
}
