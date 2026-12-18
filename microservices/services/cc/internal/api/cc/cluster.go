package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"gorm.io/gorm"
)

var (
	clusterNodeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	clusterHostRe     = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]{1,128}$`)
	sipDomainRFCRe    = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
)

// ClusterTopology aggregates SBC, rtpengine, and FreeSWITCH media cluster state for platform ops.
type ClusterTopology struct {
	SBCEnabled        bool           `json:"sbc_enabled"`
	SBCHost           string         `json:"sbc_host"`
	SBCWSSURL         string         `json:"sbc_wss_url"`
	RTPEngineEnabled  bool           `json:"rtpengine_enabled"`
	RTPEngineHost     string         `json:"rtpengine_host"`
	TotalNodes        int            `json:"total_nodes"`
	ActiveNodes       int            `json:"active_nodes"`
	DrainingNodes     int            `json:"draining_nodes"`
	OfflineNodes      int            `json:"offline_nodes"`
	TotalActiveCalls  int            `json:"total_active_calls"`
	TotalMaxCalls     int            `json:"total_max_calls"`
	UtilizationPct    float64        `json:"utilization_pct"`
	DispatcherPreview string         `json:"dispatcher_preview"`
	Nodes             []store.FsNode `json:"nodes"`
}

func validateSIPURI(raw string) bool {
	uri := strings.TrimSpace(raw)
	if uri == "" || len(uri) > 128 || strings.ContainsAny(uri, " \t\r\n") {
		return false
	}
	lower := strings.ToLower(uri)
	if strings.HasPrefix(lower, "sip:") {
		return len(uri) > len("sip:")
	}
	if strings.HasPrefix(lower, "sips:") {
		return len(uri) > len("sips:")
	}
	return false
}

func validateWSSURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 256 || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "wss" || scheme == "ws") && u.Host != ""
}

func isMissingTableError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such table") ||
		(strings.Contains(msg, "relation") && strings.Contains(msg, "does not exist")) ||
		strings.Contains(msg, "sqlstate 42p01")
}

// loadClusterNodes loads configured FreeSWITCH nodes from DB and merges best-effort live stats from control-api.
func (s *Server) loadClusterNodes(ctx context.Context, fsTimeout time.Duration) ([]store.FsNode, error) {
	var nodes []store.FsNode
	if s.Store != nil {
		var err error
		nodes, err = s.Store.ListFsNodes(ctx)
		if err != nil {
			return nil, err
		}
	}
	if nodes == nil {
		nodes = []store.FsNode{}
	}

	if s.FS != nil && s.FS.Enabled() {
		fsCtx, cancel := context.WithTimeout(ctx, fsTimeout)
		liveNodes, fsErr := s.FS.ListClusterNodes(fsCtx)
		cancel()
		if fsErr == nil && len(liveNodes) > 0 {
			liveByName := make(map[string]fsclient.ClusterNodeStatus, len(liveNodes))
			for _, ln := range liveNodes {
				liveByName[ln.Name] = ln
			}
			if len(nodes) > 0 {
				for i := range nodes {
					if live, found := liveByName[nodes[i].Name]; found {
						nodes[i].ActiveCalls = live.ActiveCalls
						if live.LastHeartbeatAt != nil {
							ts := *live.LastHeartbeatAt
							nodes[i].LastHeartbeatAt = &ts
						}
						if live.MaxCalls > 0 && nodes[i].MaxCalls <= 0 {
							nodes[i].MaxCalls = live.MaxCalls
						}
						if strings.EqualFold(live.Status, "offline") && nodes[i].Status == "active" {
							nodes[i].Status = "offline"
						}
					}
				}
			} else {
				for _, live := range liveNodes {
					status := strings.ToLower(strings.TrimSpace(live.Status))
					if !store.ValidFsNodeStatus(status) {
						status = "active"
					}
					var hb *time.Time
					if live.LastHeartbeatAt != nil {
						ts := *live.LastHeartbeatAt
						hb = &ts
					}
					nodes = append(nodes, store.FsNode{
						Name:            live.Name,
						ESLHost:         live.ESLHost,
						ESLPort:         live.ESLPort,
						SIPURI:          live.SIPURI,
						Weight:          live.Weight,
						Status:          status,
						ActiveCalls:     live.ActiveCalls,
						MaxCalls:        live.MaxCalls,
						Region:          live.Region,
						LastHeartbeatAt: hb,
					})
				}
			}
		}
	}
	return nodes, nil
}

// renderKamailioDispatcher generates Kamailio dispatcher.list entries from currently active FreeSWITCH nodes.
func renderKamailioDispatcher(nodes []store.FsNode) string {
	var b strings.Builder
	b.WriteString("# Kamailio dispatcher.list (setid destination flags priority attrs)\n")
	activeCount := 0
	for _, n := range nodes {
		if !strings.EqualFold(strings.TrimSpace(n.Status), "active") {
			continue
		}
		uri := strings.TrimSpace(n.SIPURI)
		if uri == "" {
			host := strings.TrimSpace(n.ESLHost)
			if host == "" {
				continue
			}
			uri = fmt.Sprintf("sip:%s:5060", host)
		}
		weight := n.Weight
		if weight <= 0 {
			weight = 100
		}
		maxLoad := n.MaxCalls
		if maxLoad <= 0 {
			maxLoad = 300
		}
		_, _ = fmt.Fprintf(&b, "1 %s 0 0 weight=%d;maxload=%d\n", uri, weight, maxLoad)
		activeCount++
	}
	if activeCount == 0 {
		b.WriteString("# No active FreeSWITCH nodes available\n")
	}
	return b.String()
}

func (s *Server) buildClusterTopology(nodes []store.FsNode) ClusterTopology {
	if nodes == nil {
		nodes = []store.FsNode{}
	}
	var activeNodes, drainingNodes, offlineNodes int
	var totalActiveCalls, totalMaxCalls int
	for _, n := range nodes {
		if n.ActiveCalls > 0 {
			totalActiveCalls += n.ActiveCalls
		}
		switch strings.ToLower(strings.TrimSpace(n.Status)) {
		case "active":
			activeNodes++
			if n.MaxCalls > 0 {
				totalMaxCalls += n.MaxCalls
			}
		case "draining":
			drainingNodes++
		default:
			offlineNodes++
		}
	}
	var utilPct float64
	if totalMaxCalls > 0 {
		utilPct = math.Round(float64(totalActiveCalls)*10000/float64(totalMaxCalls)) / 100
	}
	return ClusterTopology{
		SBCEnabled:        s.SBCEnabled,
		SBCHost:           strings.TrimSpace(s.SBCHost),
		SBCWSSURL:         strings.TrimSpace(s.SBCWSSURL),
		RTPEngineEnabled:  s.RTPEngineEnabled,
		RTPEngineHost:     strings.TrimSpace(s.RTPEngineHost),
		TotalNodes:        len(nodes),
		ActiveNodes:       activeNodes,
		DrainingNodes:     drainingNodes,
		OfflineNodes:      offlineNodes,
		TotalActiveCalls:  totalActiveCalls,
		TotalMaxCalls:     totalMaxCalls,
		UtilizationPct:    utilPct,
		DispatcherPreview: renderKamailioDispatcher(nodes),
		Nodes:             nodes,
	}
}

// WriteClusterMetrics renders Prometheus metrics for the FreeSWITCH cluster and tenant quota rejections.
func (s *Server) WriteClusterMetrics(ctx context.Context, w io.Writer) {
	if s == nil || w == nil {
		return
	}
	mCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	nodes, err := s.loadClusterNodes(mCtx, 500*time.Millisecond)
	if err != nil {
		nodes = []store.FsNode{}
	}
	topo := s.buildClusterTopology(nodes)

	_, _ = fmt.Fprintf(w, "# HELP cc_cluster_nodes_total Number of FreeSWITCH cluster nodes by status.\n")
	_, _ = fmt.Fprintf(w, "# TYPE cc_cluster_nodes_total gauge\n")
	_, _ = fmt.Fprintf(w, "cc_cluster_nodes_total{status=\"active\"} %d\n", topo.ActiveNodes)
	_, _ = fmt.Fprintf(w, "cc_cluster_nodes_total{status=\"draining\"} %d\n", topo.DrainingNodes)
	_, _ = fmt.Fprintf(w, "cc_cluster_nodes_total{status=\"offline\"} %d\n", topo.OfflineNodes)
	_, _ = fmt.Fprintf(w, "# HELP cc_cluster_active_calls Total active calls across the FreeSWITCH cluster.\n")
	_, _ = fmt.Fprintf(w, "# TYPE cc_cluster_active_calls gauge\n")
	_, _ = fmt.Fprintf(w, "cc_cluster_active_calls %d\n", topo.TotalActiveCalls)
	_, _ = fmt.Fprintf(w, "# HELP cc_cluster_capacity_calls Total concurrent call capacity across active FreeSWITCH nodes.\n")
	_, _ = fmt.Fprintf(w, "# TYPE cc_cluster_capacity_calls gauge\n")
	_, _ = fmt.Fprintf(w, "cc_cluster_capacity_calls %d\n", topo.TotalMaxCalls)
	_, _ = fmt.Fprintf(w, "# HELP cc_tenant_call_limit_rejected_total Total outbound calls rejected by tenant concurrent call quota.\n")
	_, _ = fmt.Fprintf(w, "# TYPE cc_tenant_call_limit_rejected_total counter\n")
	_, _ = fmt.Fprintf(w, "cc_tenant_call_limit_rejected_total %d\n", s.tenantCallLimitRejected.Load())
}

// ---------- Platform-Admin FreeSWITCH Cluster Endpoints ----------

// ListClusterNodes handles GET /api/v1/cc/cluster/nodes (platform admin only).
func (s *Server) ListClusterNodes(c *gin.Context) {
	if _, authorized := s.requirePlatformAdmin(c); !authorized {
		return
	}
	nodes, err := s.loadClusterNodes(c.Request.Context(), 2*time.Second)
	if err != nil {
		fail(c, http.StatusInternalServerError, "list cluster nodes failed")
		return
	}
	ok(c, gin.H{"items": nodes})
}

type fsNodeCreateReq struct {
	Name     string `json:"name"`
	ESLHost  string `json:"esl_host"`
	ESLPort  int    `json:"esl_port"`
	SIPURI   string `json:"sip_uri"`
	Weight   int    `json:"weight"`
	Status   string `json:"status"`
	MaxCalls int    `json:"max_calls"`
	Region   string `json:"region"`
}

// CreateClusterNode handles POST /api/v1/cc/cluster/nodes (platform admin only).
func (s *Server) CreateClusterNode(c *gin.Context) {
	if _, authorized := s.requirePlatformAdmin(c); !authorized {
		return
	}
	var req fsNodeCreateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if !clusterNodeNameRe.MatchString(name) {
		fail(c, http.StatusBadRequest, "invalid node name")
		return
	}
	eslHost := strings.TrimSpace(req.ESLHost)
	if !clusterHostRe.MatchString(eslHost) {
		fail(c, http.StatusBadRequest, "invalid esl_host")
		return
	}
	eslPort := req.ESLPort
	if eslPort == 0 {
		eslPort = 8021
	} else if eslPort < 1 || eslPort > 65535 {
		fail(c, http.StatusBadRequest, "esl_port must be between 1 and 65535")
		return
	}
	sipURI := strings.TrimSpace(req.SIPURI)
	if sipURI != "" && !validateSIPURI(sipURI) {
		fail(c, http.StatusBadRequest, "invalid sip_uri")
		return
	}
	weight := req.Weight
	if weight == 0 {
		weight = 100
	} else if weight < 1 || weight > 10000 {
		fail(c, http.StatusBadRequest, "weight must be between 1 and 10000")
		return
	}
	maxCalls := req.MaxCalls
	if maxCalls == 0 {
		maxCalls = 300
	} else if maxCalls < 1 || maxCalls > 100000 {
		fail(c, http.StatusBadRequest, "max_calls must be between 1 and 100000")
		return
	}
	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status == "" {
		status = "active"
	} else if !store.ValidFsNodeStatus(status) {
		fail(c, http.StatusBadRequest, "status must be active, draining, or offline")
		return
	}

	node := &store.FsNode{
		Name:     name,
		ESLHost:  eslHost,
		ESLPort:  eslPort,
		SIPURI:   sipURI,
		Weight:   weight,
		Status:   status,
		MaxCalls: maxCalls,
		Region:   strings.TrimSpace(req.Region),
	}
	ctx := c.Request.Context()
	if err := s.Store.CreateFsNode(ctx, node); err != nil {
		if isDuplicateError(err) {
			fail(c, http.StatusConflict, "cluster node name already exists")
			return
		}
		fail(c, http.StatusInternalServerError, "create cluster node failed")
		return
	}

	if s.FS != nil && s.FS.Enabled() {
		syncCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if _, syncErr := s.FS.UpsertClusterNode(syncCtx, fsclient.ClusterNodeUpsertRequest{
			Name:     node.Name,
			ESLHost:  node.ESLHost,
			ESLPort:  node.ESLPort,
			SIPURI:   node.SIPURI,
			Weight:   node.Weight,
			Status:   node.Status,
			MaxCalls: node.MaxCalls,
			Region:   node.Region,
		}); syncErr != nil {
			log.Printf("cc cluster: sync upsert node=%s failed: %v", node.Name, syncErr)
		}
		cancel()
	}

	ok(c, gin.H{"node": node})
}

// UpdateClusterNode handles PUT /api/v1/cc/cluster/nodes/:id (platform admin only).
func (s *Server) UpdateClusterNode(c *gin.Context) {
	if _, authorized := s.requirePlatformAdmin(c); !authorized {
		return
	}
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Name     *string `json:"name"`
		ESLHost  *string `json:"esl_host"`
		ESLPort  *int    `json:"esl_port"`
		SIPURI   *string `json:"sip_uri"`
		Weight   *int    `json:"weight"`
		Status   *string `json:"status"`
		MaxCalls *int    `json:"max_calls"`
		Region   *string `json:"region"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}

	patch := &store.FsNode{}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if !clusterNodeNameRe.MatchString(name) {
			fail(c, http.StatusBadRequest, "invalid node name")
			return
		}
		patch.Name = name
	}
	if req.ESLHost != nil {
		host := strings.TrimSpace(*req.ESLHost)
		if !clusterHostRe.MatchString(host) {
			fail(c, http.StatusBadRequest, "invalid esl_host")
			return
		}
		patch.ESLHost = host
	}
	if req.ESLPort != nil {
		if *req.ESLPort < 1 || *req.ESLPort > 65535 {
			fail(c, http.StatusBadRequest, "esl_port must be between 1 and 65535")
			return
		}
		patch.ESLPort = *req.ESLPort
	}
	if req.SIPURI != nil {
		uri := strings.TrimSpace(*req.SIPURI)
		if uri != "" && !validateSIPURI(uri) {
			fail(c, http.StatusBadRequest, "invalid sip_uri")
			return
		}
		patch.SIPURI = uri
	}
	if req.Weight != nil {
		if *req.Weight < 1 || *req.Weight > 10000 {
			fail(c, http.StatusBadRequest, "weight must be between 1 and 10000")
			return
		}
		patch.Weight = *req.Weight
	}
	if req.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*req.Status))
		if !store.ValidFsNodeStatus(st) {
			fail(c, http.StatusBadRequest, "status must be active, draining, or offline")
			return
		}
		patch.Status = st
	}
	if req.MaxCalls != nil {
		if *req.MaxCalls < 1 || *req.MaxCalls > 100000 {
			fail(c, http.StatusBadRequest, "max_calls must be between 1 and 100000")
			return
		}
		patch.MaxCalls = *req.MaxCalls
	}
	if req.Region != nil {
		patch.Region = strings.TrimSpace(*req.Region)
	}

	ctx := c.Request.Context()
	existing, err := s.Store.GetFsNode(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "cluster node not found")
			return
		}
		fail(c, http.StatusInternalServerError, "load cluster node failed")
		return
	}

	updated, err := s.Store.UpdateFsNode(ctx, id, patch)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "cluster node not found")
			return
		}
		if isDuplicateError(err) {
			fail(c, http.StatusConflict, "cluster node name already exists")
			return
		}
		if errors.Is(err, store.ErrInvalidFsNodeStatus) {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		fail(c, http.StatusInternalServerError, "update cluster node failed")
		return
	}

	if s.FS != nil && s.FS.Enabled() {
		syncCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if existing.Name != updated.Name {
			_ = s.FS.DeleteClusterNode(syncCtx, existing.Name)
		}
		if _, syncErr := s.FS.UpsertClusterNode(syncCtx, fsclient.ClusterNodeUpsertRequest{
			Name:     updated.Name,
			ESLHost:  updated.ESLHost,
			ESLPort:  updated.ESLPort,
			SIPURI:   updated.SIPURI,
			Weight:   updated.Weight,
			Status:   updated.Status,
			MaxCalls: updated.MaxCalls,
			Region:   updated.Region,
		}); syncErr != nil {
			log.Printf("cc cluster: sync update node=%s failed: %v", updated.Name, syncErr)
		}
		cancel()
	}

	ok(c, gin.H{"node": updated})
}

// DeleteClusterNode handles DELETE /api/v1/cc/cluster/nodes/:id (platform admin only).
func (s *Server) DeleteClusterNode(c *gin.Context) {
	if _, authorized := s.requirePlatformAdmin(c); !authorized {
		return
	}
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	ctx := c.Request.Context()
	existing, err := s.Store.GetFsNode(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "cluster node not found")
			return
		}
		fail(c, http.StatusInternalServerError, "load cluster node failed")
		return
	}
	if err := s.Store.DeleteFsNode(ctx, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "cluster node not found")
			return
		}
		fail(c, http.StatusInternalServerError, "delete cluster node failed")
		return
	}

	if s.FS != nil && s.FS.Enabled() {
		syncCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if syncErr := s.FS.DeleteClusterNode(syncCtx, existing.Name); syncErr != nil {
			log.Printf("cc cluster: sync delete node=%s failed: %v", existing.Name, syncErr)
		}
		cancel()
	}

	ok(c, gin.H{"deleted": true})
}

// DrainClusterNode handles POST /api/v1/cc/cluster/nodes/:id/drain (platform admin only).
// Body `{ "drain"?: bool }` defaults to true; false resumes node to `active`.
func (s *Server) DrainClusterNode(c *gin.Context) {
	if _, authorized := s.requirePlatformAdmin(c); !authorized {
		return
	}
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		fail(c, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Drain *bool `json:"drain"`
	}
	if c.Request.Body != nil {
		if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
			fail(c, http.StatusBadRequest, "invalid body")
			return
		}
	}
	drain := true
	if req.Drain != nil {
		drain = *req.Drain
	}
	status := "draining"
	if !drain {
		status = "active"
	}

	ctx := c.Request.Context()
	updated, err := s.Store.SetFsNodeStatus(ctx, id, status)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			fail(c, http.StatusNotFound, "cluster node not found")
			return
		}
		fail(c, http.StatusInternalServerError, "update cluster node status failed")
		return
	}

	if s.FS != nil && s.FS.Enabled() {
		syncCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		if _, syncErr := s.FS.DrainClusterNode(syncCtx, updated.Name, drain); syncErr != nil {
			log.Printf("cc cluster: sync drain node=%s drain=%v failed: %v", updated.Name, drain, syncErr)
		}
		cancel()
	}

	ok(c, gin.H{"node": updated})
}

// GetClusterTopology handles GET /api/v1/cc/cluster/topology (platform admin only).
func (s *Server) GetClusterTopology(c *gin.Context) {
	if _, authorized := s.requirePlatformAdmin(c); !authorized {
		return
	}
	nodes, err := s.loadClusterNodes(c.Request.Context(), 2*time.Second)
	if err != nil {
		fail(c, http.StatusInternalServerError, "load cluster topology failed")
		return
	}
	ok(c, gin.H{"topology": s.buildClusterTopology(nodes)})
}

// ListAllSipDomains handles GET /api/v1/cc/cluster/sip-domains (platform admin only).
func (s *Server) ListAllSipDomains(c *gin.Context) {
	if _, authorized := s.requirePlatformAdmin(c); !authorized {
		return
	}
	items, err := s.Store.ListAllSipDomains(c.Request.Context())
	if err != nil {
		fail(c, http.StatusInternalServerError, "list sip domains failed")
		return
	}
	ok(c, gin.H{"items": items})
}

// ---------- Tenant SIP Domain & Concurrency Quota Endpoints ----------

// GetTenantSipDomain handles GET /api/v1/cc/sip-domain.
// Returns `{ domain: null, active_calls: N }` (HTTP 200) when unconfigured.
func (s *Server) GetTenantSipDomain(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	ctx := c.Request.Context()
	domain, err := s.Store.GetSipDomain(ctx, agent.TenantID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			domain = nil
		} else {
			fail(c, http.StatusInternalServerError, "load sip domain failed")
			return
		}
	}
	activeCalls, err := s.Store.CountTenantActiveCalls(ctx, agent.TenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "count active calls failed")
		return
	}
	ok(c, gin.H{
		"domain":       domain,
		"active_calls": activeCalls,
	})
}

type sipDomainUpsertReq struct {
	Domain             string `json:"domain"`
	DisplayName        string `json:"display_name"`
	MaxConcurrentCalls int    `json:"max_concurrent_calls"`
	MaxRegistrations   int    `json:"max_registrations"`
	SBCWSSURL          string `json:"sbc_wss_url"`
	RTPProfile         string `json:"rtp_profile"`
	Enabled            *bool  `json:"enabled"`
}

// UpsertTenantSipDomain handles PUT /api/v1/cc/sip-domain.
func (s *Server) UpsertTenantSipDomain(c *gin.Context) {
	agent, authorized := s.requireAgent(c)
	if !authorized {
		return
	}
	var req sipDomainUpsertReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	domain := strings.ToLower(strings.TrimSpace(req.Domain))
	if domain == "" || len(domain) > 128 || !sipDomainRFCRe.MatchString(domain) {
		fail(c, http.StatusBadRequest, "invalid sip domain (must be a valid RFC FQDN)")
		return
	}
	if req.MaxConcurrentCalls < 1 || req.MaxConcurrentCalls > 10000 {
		fail(c, http.StatusBadRequest, "max_concurrent_calls must be between 1 and 10000")
		return
	}
	if req.MaxRegistrations < 1 || req.MaxRegistrations > 50000 {
		fail(c, http.StatusBadRequest, "max_registrations must be between 1 and 50000")
		return
	}
	sbcWSSURL := strings.TrimSpace(req.SBCWSSURL)
	if sbcWSSURL != "" && !validateWSSURL(sbcWSSURL) {
		fail(c, http.StatusBadRequest, "sbc_wss_url must be a valid ws:// or wss:// URL")
		return
	}
	rtpProfile, okProfile := store.NormalizeRTPProfile(req.RTPProfile)
	if !okProfile {
		fail(c, http.StatusBadRequest, "rtp_profile must be rtpengine, direct, or coturn")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	saved, err := s.Store.UpsertSipDomain(c.Request.Context(), agent.TenantID, &store.SipDomain{
		Domain:             domain,
		DisplayName:        strings.TrimSpace(req.DisplayName),
		MaxConcurrentCalls: req.MaxConcurrentCalls,
		MaxRegistrations:   req.MaxRegistrations,
		SBCWSSURL:          sbcWSSURL,
		RTPProfile:         rtpProfile,
		Enabled:            enabled,
	})
	if err != nil {
		if isDuplicateError(err) {
			fail(c, http.StatusConflict, "sip domain is already in use")
			return
		}
		fail(c, http.StatusInternalServerError, "save sip domain failed")
		return
	}
	ok(c, gin.H{"domain": saved})
}
