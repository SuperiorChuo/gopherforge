package gateway

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	goredis "github.com/redis/go-redis/v9"
)

// Redis TIME gives all monitor replicas the same clock. Revisions share the bucket
// key so republishing cannot reset a client's quota. A token is one request.
var bucketScript = goredis.NewScript(`
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + tonumber(t[2]) / 1000
local rate, burst = tonumber(ARGV[1]), tonumber(ARGV[2])
local old = redis.call('HMGET', KEYS[1], 'tokens', 'time')
local tokens = tonumber(old[1]) or burst
local last = tonumber(old[2]) or now
tokens = math.min(burst, tokens + math.max(0, now-last)*rate/1000)
local allowed = 0
if tokens >= 1 then tokens = tokens-1; allowed = 1 end
redis.call('HSET', KEYS[1], 'tokens', tokens, 'time', now)
redis.call('PEXPIRE', KEYS[1], math.ceil(burst/rate*1000)+1000)
return allowed
`)

// clientIP walks Traefik's sanitized and appended forwarding chain from the right.
// An untrusted hop terminates the walk, so caller-controlled leftmost values cannot win.
func clientIP(remote, forwarded string, trusted []string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	isTrusted := func(ip netip.Addr) bool {
		for _, raw := range trusted {
			p, err := parsePrefix(strings.TrimSpace(raw))
			if err == nil && p.Contains(ip.Unmap()) {
				return true
			}
		}
		return false
	}
	peer = peer.Unmap()
	if !isTrusted(peer) {
		return peer, true
	}
	if len(forwarded) > 4096 {
		return netip.Addr{}, false
	}
	hops := strings.Split(forwarded, ",")
	if len(hops) > 32 {
		return netip.Addr{}, false
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return netip.Addr{}, false
		}
		ip = ip.Unmap()
		if !isTrusted(ip) || i == 0 {
			return ip, true
		}
	}
	return peer, true
}
func allowedIP(p Policy, ip netip.Addr) bool {
	contains := func(list []string) bool {
		for _, raw := range list {
			prefix, err := parsePrefix(raw)
			if err == nil && prefix.Contains(ip) {
				return true
			}
		}
		return false
	}
	if contains(p.DenyCIDRs) {
		return false
	}
	return len(p.AllowCIDRs) == 0 || contains(p.AllowCIDRs)
}
func (s *Service) Check(c *gin.Context) {
	// This path is only mounted on the service's internal port, outside /api.
	c.Header("Cache-Control", "no-store")
	version, err := strconv.ParseUint(c.Param("version"), 10, 64)
	if err != nil || version == 0 {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	policies, err := s.policies(ctx, version)
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	var policy *Policy
	for i := range policies {
		if digest(policies[i].Router) == c.Param("key") {
			policy = &policies[i]
			break
		}
	}
	if policy == nil || !policy.Enabled {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	if policy.Maintenance {
		c.Header("Retry-After", "60")
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "Service temporarily under maintenance"})
		return
	}
	ip, ok := clientIP(c.Request.RemoteAddr, c.GetHeader("X-Forwarded-For"), s.cfg.TrustedProxies)
	if !ok || !allowedIP(*policy, ip) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": 403, "message": "Access denied by gateway policy"})
		return
	}
	if policy.RequestsPerSecond > 0 {
		if s.redis == nil {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		key := "gateway:bucket:" + digest(policy.Router) + ":" + digest(ip.String())
		allowed, err := bucketScript.Run(ctx, s.redis, []string{key}, policy.RequestsPerSecond, policy.Burst).Int()
		if err != nil {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		if allowed != 1 {
			c.Header("Retry-After", "1")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"code": 429, "message": "Gateway request rate exceeded"})
			return
		}
	}
	c.Status(http.StatusNoContent)
}
