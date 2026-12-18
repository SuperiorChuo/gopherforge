package api

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/cluster"
	"github.com/gin-gonic/gin"
)

// Phase 3: Multi-node FreeSWITCH cluster pool management API (`/v1/cluster/*`)
// and Prometheus metrics synchronization.

type clusterNodeUpsertReq struct {
	Name        string `json:"name" binding:"required"`
	ESLHost     string `json:"esl_host" binding:"required"`
	ESLPort     int    `json:"esl_port"`
	SIPURI      string `json:"sip_uri"`
	Weight      int    `json:"weight"`
	Status      string `json:"status"`
	ActiveCalls *int   `json:"active_calls"`
	MaxCalls    int    `json:"max_calls"`
	Region      string `json:"region"`
	Healthy     *bool  `json:"healthy"`
	CoreUUID    string `json:"core_uuid"`
}

type clusterNodeDrainReq struct {
	Drain *bool `json:"drain"`
}

// ClusterPool returns the server's multi-node ESL pool, lazily initializing a
// backward-compatible pool from s.Cfg and s.ESL when not explicitly injected.
func (s *Server) ClusterPool() *cluster.Pool {
	s.clusterMu.Lock()
	defer s.clusterMu.Unlock()
	if s.Cluster == nil {
		port, err := strconv.Atoi(strings.TrimSpace(s.Cfg.ESLPort))
		if err != nil || port <= 0 {
			port = cluster.DefaultESLPort
		}
		s.Cluster = cluster.NewPool(cluster.PoolConfig{
			DefaultESLHost: s.Cfg.ESLHost,
			DefaultESLPort: port,
			ESLPassword:    s.Cfg.ESLPassword,
			FSNodesRaw:     s.Cfg.FSNodes,
			PrimaryClient:  s.ESL,
		})
	}
	return s.Cluster
}

// SyncClusterMetrics pushes current cluster pool counts and capacity to
// Prometheus gauges (`fscc_cluster_*`).
func (s *Server) SyncClusterMetrics() {
	if s == nil || s.Metrics == nil {
		return
	}
	snap := s.ClusterPool().MetricsSnapshot()
	if s.Metrics.ClusterNodesTotal != nil {
		s.Metrics.ClusterNodesTotal.WithLabelValues(cluster.StatusActive).Set(float64(snap.ActiveNodes))
		s.Metrics.ClusterNodesTotal.WithLabelValues(cluster.StatusDraining).Set(float64(snap.DrainingNodes))
		s.Metrics.ClusterNodesTotal.WithLabelValues(cluster.StatusOffline).Set(float64(snap.OfflineNodes))
	}
	if s.Metrics.ClusterActiveCallsTotal != nil {
		s.Metrics.ClusterActiveCallsTotal.Set(float64(snap.TotalActiveCalls))
	}
	if s.Metrics.ClusterCapacityTotal != nil {
		s.Metrics.ClusterCapacityTotal.Set(float64(snap.TotalCapacity))
	}
}

// HandleClusterEvent maintains call-to-node bindings on ESL lifecycle events,
// cleaning up call affinity on CHANNEL_HANGUP_COMPLETE and syncing gauges.
func (s *Server) HandleClusterEvent(ev map[string]string) {
	if s == nil || ev == nil {
		return
	}
	switch ev["Event-Name"] {
	case "CHANNEL_HANGUP_COMPLETE":
		callUUID := strings.TrimSpace(ev["Unique-ID"])
		if callUUID != "" && s.ClusterPool().UnbindCall(callUUID) {
			s.SyncClusterMetrics()
		}
	}
}

// listClusterNodes handles GET /v1/cluster/nodes.
func (s *Server) listClusterNodes(c *gin.Context) {
	nodes := s.ClusterPool().ListNodes()
	s.SyncClusterMetrics()
	c.JSON(http.StatusOK, gin.H{"nodes": nodes})
}

// upsertClusterNode handles POST /v1/cluster/nodes.
func (s *Server) upsertClusterNode(c *gin.Context) {
	var req clusterNodeUpsertReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name and esl_host are required"})
		return
	}

	pool := s.ClusterPool()
	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status == "" {
		status = cluster.StatusActive
	}

	healthy := status != cluster.StatusOffline
	activeCalls := 0
	if existing, ok := pool.GetNode(strings.TrimSpace(req.Name)); ok {
		activeCalls = existing.ActiveCalls
		if req.Healthy == nil && status != cluster.StatusOffline {
			if existing.Status == cluster.StatusOffline && status == cluster.StatusActive {
				healthy = true
			} else {
				healthy = existing.Healthy
			}
		}
	}
	if req.Healthy != nil {
		healthy = *req.Healthy
	}
	if req.ActiveCalls != nil {
		activeCalls = *req.ActiveCalls
	}

	node, err := pool.UpsertNode(cluster.ClusterNode{
		Name:        req.Name,
		ESLHost:     req.ESLHost,
		ESLPort:     req.ESLPort,
		SIPURI:      req.SIPURI,
		Weight:      req.Weight,
		Status:      status,
		ActiveCalls: activeCalls,
		MaxCalls:    req.MaxCalls,
		Region:      req.Region,
		Healthy:     healthy,
		CoreUUID:    req.CoreUUID,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.SyncClusterMetrics()
	c.JSON(http.StatusOK, gin.H{"node": node})
}

// deleteClusterNode handles DELETE /v1/cluster/nodes/:name.
func (s *Server) deleteClusterNode(c *gin.Context) {
	name := strings.TrimSpace(c.Param("name"))
	if err := s.ClusterPool().DeleteNode(name); err != nil {
		if errors.Is(err, cluster.ErrNodeNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.SyncClusterMetrics()
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

// drainClusterNode handles POST /v1/cluster/nodes/:name/drain.
// Optional JSON body `{ "drain": bool }`; defaults to `true` when omitted.
func (s *Server) drainClusterNode(c *gin.Context) {
	name := strings.TrimSpace(c.Param("name"))
	var req clusterNodeDrainReq
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
			return
		}
	}
	drain := req.Drain == nil || *req.Drain

	node, err := s.ClusterPool().SetDrain(name, drain)
	if err != nil {
		if errors.Is(err, cluster.ErrNodeNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.SyncClusterMetrics()
	c.JSON(http.StatusOK, gin.H{"node": node})
}

// getClusterDispatcher handles GET /v1/cluster/dispatcher and returns
// Kamailio `dispatcher.list` plain text containing only healthy active nodes.
func (s *Server) getClusterDispatcher(c *gin.Context) {
	list := s.ClusterPool().RenderDispatcherList()
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(list))
}
