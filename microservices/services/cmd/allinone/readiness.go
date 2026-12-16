package main

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

const (
	readinessInterval = 3 * time.Second
	// Both dependency checks are bounded at five seconds each.
	readinessMaxAge = 15 * time.Second
)

type readinessSample struct {
	checked time.Time
	healthy bool
	details gin.H // immutable after publishing
}

type replicaReadiness struct {
	latest         atomic.Pointer[readinessSample]
	startingRPC    atomic.Int32
	draining       atomic.Bool
	listenerFailed atomic.Bool
	startupPassed  atomic.Bool
}

func (r *replicaReadiness) sample(ctx context.Context, check func() gin.H) {
	ticker := time.NewTicker(readinessInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		data := check()
		r.latest.Store(&readinessSample{checked: time.Now(), healthy: data["status"] == "ok", details: data})
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *replicaReadiness) status() (string, gin.H) {
	if r.draining.Load() {
		return "draining", nil
	}
	if r.listenerFailed.Load() {
		return "listener_unavailable", nil
	}
	if r.startingRPC.Load() > 0 {
		return "starting", nil
	}
	sample := r.latest.Load()
	if sample == nil {
		return "starting", nil
	}
	if time.Since(sample.checked) > readinessMaxAge {
		return "stale", nil
	}
	if !sample.healthy {
		return "degraded", sample.details
	}
	return "ok", sample.details
}

func (r *replicaReadiness) serveReadiness(c *gin.Context) {
	status, detail := r.status()
	if status == "ok" {
		response.Success(c, detail)
		return
	}
	if detail == nil {
		detail = gin.H{"status": status}
	}
	c.JSON(http.StatusServiceUnavailable, response.Response{Code: http.StatusServiceUnavailable, Message: "service unavailable", ErrorCode: response.ErrorCodeServiceUnavailable, Data: detail})
}

func (r *replicaReadiness) registerProbes(router *gin.Engine) {
	router.GET("/internal/lb-health", func(c *gin.Context) {
		status, _ := r.status()
		if status != "ok" {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		c.Status(http.StatusOK)
	})
	// Swarm waits for real readiness on startup. A later shared DB/Redis outage
	// removes the replica from traffic without restarting every healthy process.
	router.GET("/internal/startup-health", func(c *gin.Context) {
		status, _ := r.status()
		if status == "ok" {
			r.startupPassed.Store(true)
		}
		if !r.startupPassed.Load() || r.listenerFailed.Load() {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		c.Status(http.StatusOK)
	})
}
