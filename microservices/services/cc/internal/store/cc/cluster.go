package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"gorm.io/gorm"
)

// ErrInvalidFsNodeStatus is returned when a cluster node status is outside active|draining|offline.
var ErrInvalidFsNodeStatus = errors.New("invalid fs node status: must be active, draining, or offline")

// SipDomain configures a tenant's isolated SIP domain, SBC WSS entry, RTP relay profile, and concurrency quotas.
type SipDomain struct {
	ID                 uint64    `gorm:"primaryKey" json:"id"`
	TenantID           uint64    `gorm:"not null;uniqueIndex:ux_cc_sip_domains_tenant" json:"tenant_id"`
	Domain             string    `gorm:"size:128;not null;uniqueIndex:ux_cc_sip_domains_domain" json:"domain"`
	DisplayName        string    `gorm:"size:128;not null;default:''" json:"display_name"`
	MaxConcurrentCalls int       `gorm:"not null;default:50" json:"max_concurrent_calls"`
	MaxRegistrations   int       `gorm:"not null;default:100" json:"max_registrations"`
	SBCWSSURL          string    `gorm:"column:sbc_wss_url;size:256;not null;default:''" json:"sbc_wss_url"`
	RTPProfile         string    `gorm:"column:rtp_profile;size:32;not null;default:'rtpengine'" json:"rtp_profile"`
	Enabled            bool      `gorm:"not null;default:true" json:"enabled"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func (SipDomain) TableName() string { return "cc_sip_domains" }

// FsNode represents a stateless FreeSWITCH media node managed in the cluster topology.
type FsNode struct {
	ID              uint64     `gorm:"primaryKey" json:"id"`
	Name            string     `gorm:"size:64;not null;uniqueIndex:ux_cc_fs_nodes_name" json:"name"`
	ESLHost         string     `gorm:"column:esl_host;size:128;not null" json:"esl_host"`
	ESLPort         int        `gorm:"column:esl_port;not null;default:8021" json:"esl_port"`
	SIPURI          string     `gorm:"column:sip_uri;size:128;not null;default:''" json:"sip_uri"`
	Weight          int        `gorm:"not null;default:100" json:"weight"`
	Status          string     `gorm:"size:24;not null;default:'active'" json:"status"`
	ActiveCalls     int        `gorm:"not null;default:0" json:"active_calls"`
	MaxCalls        int        `gorm:"not null;default:300" json:"max_calls"`
	Region          string     `gorm:"size:64;not null;default:'default'" json:"region"`
	LastHeartbeatAt *time.Time `gorm:"column:last_heartbeat_at" json:"last_heartbeat_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (FsNode) TableName() string { return "cc_fs_nodes" }

// ValidFsNodeStatus checks whether status is one of active|draining|offline.
func ValidFsNodeStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active", "draining", "offline":
		return true
	default:
		return false
	}
}

// NormalizeRTPProfile validates and normalizes an RTP relay profile (rtpengine|direct|coturn).
func NormalizeRTPProfile(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "rtpengine":
		return "rtpengine", true
	case "direct", "coturn":
		return strings.ToLower(strings.TrimSpace(raw)), true
	default:
		return "", false
	}
}

// ---------- Tenant-Scoped SIP Domain & Active Calls ----------

// GetSipDomain loads a tenant's SIP domain configuration. Returns gorm.ErrRecordNotFound when unconfigured.
func (s *Store) GetSipDomain(ctx context.Context, tenantID uint64) (*SipDomain, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	var d SipDomain
	if err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Where("tenant_id = ?", tenantID).
		First(&d).Error; err != nil {
		return nil, err
	}
	return &d, nil
}

// UpsertSipDomain creates or updates the caller tenant's SIP domain and concurrency quota settings.
func (s *Store) UpsertSipDomain(ctx context.Context, tenantID uint64, item *SipDomain) (*SipDomain, error) {
	if tenantID == 0 {
		return nil, dbscope.ErrTenantRequired
	}
	if item == nil {
		return nil, errors.New("sip domain item is required")
	}

	domain := TruncateRunes(strings.ToLower(strings.TrimSpace(item.Domain)), 128)
	displayName := TruncateRunes(strings.TrimSpace(item.DisplayName), 128)
	sbcWSSURL := TruncateRunes(strings.TrimSpace(item.SBCWSSURL), 256)
	rtpProfile, ok := NormalizeRTPProfile(item.RTPProfile)
	if !ok {
		rtpProfile = "rtpengine"
	}
	maxCalls := item.MaxConcurrentCalls
	if maxCalls <= 0 {
		maxCalls = 50
	}
	maxRegs := item.MaxRegistrations
	if maxRegs <= 0 {
		maxRegs = 100
	}

	db := dbscope.Tenant(s.db.WithContext(ctx), tenantID)
	for attempt := 0; attempt < 2; attempt++ {
		var existing SipDomain
		err := db.Where("tenant_id = ?", tenantID).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			toCreate := SipDomain{
				TenantID:           tenantID,
				Domain:             domain,
				DisplayName:        displayName,
				MaxConcurrentCalls: maxCalls,
				MaxRegistrations:   maxRegs,
				SBCWSSURL:          sbcWSSURL,
				RTPProfile:         rtpProfile,
				Enabled:            item.Enabled,
			}
			if cerr := db.Create(&toCreate).Error; cerr != nil {
				if isUniqueViolation(cerr) {
					// Distinguish a same-tenant upsert race from a cross-tenant duplicate domain conflict.
					var check SipDomain
					if checkErr := db.Where("tenant_id = ?", tenantID).First(&check).Error; checkErr == nil {
						continue
					}
				}
				return nil, cerr
			}
			return &toCreate, nil
		}
		if err != nil {
			return nil, err
		}

		now := time.Now().UTC()
		updates := map[string]any{
			"domain":               domain,
			"display_name":         displayName,
			"max_concurrent_calls": maxCalls,
			"max_registrations":    maxRegs,
			"sbc_wss_url":          sbcWSSURL,
			"rtp_profile":          rtpProfile,
			"enabled":              item.Enabled,
			"updated_at":           now,
		}
		if uerr := db.Model(&SipDomain{}).Where("tenant_id = ? AND id = ?", tenantID, existing.ID).Updates(updates).Error; uerr != nil {
			return nil, uerr
		}
		var out SipDomain
		if ferr := db.Where("tenant_id = ? AND id = ?", tenantID, existing.ID).First(&out).Error; ferr != nil {
			return nil, ferr
		}
		return &out, nil
	}
	return nil, fmt.Errorf("upsert sip domain for tenant %d: concurrent conflict retry exhausted", tenantID)
}

// CountTenantActiveCalls returns the number of live (ringing or answered, not yet ended) calls for a tenant.
func (s *Store) CountTenantActiveCalls(ctx context.Context, tenantID uint64) (int, error) {
	if tenantID == 0 {
		return 0, dbscope.ErrTenantRequired
	}
	var count int64
	err := dbscope.Tenant(s.db.WithContext(ctx), tenantID).
		Model(&Call{}).
		Where("tenant_id = ? AND status IN ? AND ended_at IS NULL", tenantID, []string{"ringing", "answered"}).
		Count(&count).Error
	if err != nil {
		return 0, err
	}
	return int(count), nil
}

// ---------- Platform-Admin SIP Domains Overview & FreeSWITCH Cluster Nodes ----------

// ListAllSipDomains lists all tenants' SIP domain configurations for platform-admin overview.
func (s *Store) ListAllSipDomains(ctx context.Context) ([]SipDomain, error) {
	items, err := fullread.All[SipDomain](dbscope.System(s.db.WithContext(ctx)).
		Order("tenant_id ASC, id ASC"))
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []SipDomain{}
	}
	return items, nil
}

// ListFsNodes returns all configured FreeSWITCH media nodes ordered by routing weight descending.
func (s *Store) ListFsNodes(ctx context.Context) ([]FsNode, error) {
	items, err := fullread.All[FsNode](dbscope.System(s.db.WithContext(ctx)).
		Order("weight DESC, id ASC"))
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []FsNode{}
	}
	return items, nil
}

// GetFsNode loads a single FreeSWITCH media node by ID.
func (s *Store) GetFsNode(ctx context.Context, id uint64) (*FsNode, error) {
	var node FsNode
	if err := dbscope.System(s.db.WithContext(ctx)).Where("id = ?", id).First(&node).Error; err != nil {
		return nil, err
	}
	return &node, nil
}

// CreateFsNode persists a new FreeSWITCH media node with normalized defaults.
func (s *Store) CreateFsNode(ctx context.Context, node *FsNode) error {
	if node == nil {
		return errors.New("fs node is required")
	}
	node.Name = TruncateRunes(strings.TrimSpace(node.Name), 64)
	node.ESLHost = TruncateRunes(strings.TrimSpace(node.ESLHost), 128)
	if node.ESLPort <= 0 {
		node.ESLPort = 8021
	}
	node.SIPURI = TruncateRunes(strings.TrimSpace(node.SIPURI), 128)
	if node.SIPURI == "" && node.ESLHost != "" {
		node.SIPURI = TruncateRunes(fmt.Sprintf("sip:%s:5060", node.ESLHost), 128)
	}
	if node.Weight <= 0 {
		node.Weight = 100
	}
	node.Status = strings.ToLower(strings.TrimSpace(node.Status))
	if node.Status == "" {
		node.Status = "active"
	}
	if !ValidFsNodeStatus(node.Status) {
		return ErrInvalidFsNodeStatus
	}
	if node.MaxCalls <= 0 {
		node.MaxCalls = 300
	}
	node.Region = TruncateRunes(strings.TrimSpace(node.Region), 64)
	if node.Region == "" {
		node.Region = "default"
	}
	return dbscope.System(s.db.WithContext(ctx)).Create(node).Error
}

// UpdateFsNode updates an existing FreeSWITCH media node by ID.
func (s *Store) UpdateFsNode(ctx context.Context, id uint64, node *FsNode) (*FsNode, error) {
	if node == nil {
		return nil, errors.New("fs node is required")
	}
	existing, err := s.GetFsNode(ctx, id)
	if err != nil {
		return nil, err
	}

	updates := map[string]any{
		"updated_at": time.Now().UTC(),
	}
	if name := TruncateRunes(strings.TrimSpace(node.Name), 64); name != "" {
		updates["name"] = name
	}
	if host := TruncateRunes(strings.TrimSpace(node.ESLHost), 128); host != "" {
		updates["esl_host"] = host
	}
	if node.ESLPort > 0 {
		updates["esl_port"] = node.ESLPort
	}
	if uri := TruncateRunes(strings.TrimSpace(node.SIPURI), 128); uri != "" {
		updates["sip_uri"] = uri
	}
	if node.Weight > 0 {
		updates["weight"] = node.Weight
	}
	if status := strings.ToLower(strings.TrimSpace(node.Status)); status != "" {
		if !ValidFsNodeStatus(status) {
			return nil, ErrInvalidFsNodeStatus
		}
		updates["status"] = status
	}
	if node.MaxCalls > 0 {
		updates["max_calls"] = node.MaxCalls
	}
	if region := TruncateRunes(strings.TrimSpace(node.Region), 64); region != "" {
		updates["region"] = region
	}
	if node.ActiveCalls > 0 {
		updates["active_calls"] = node.ActiveCalls
	}
	if node.LastHeartbeatAt != nil {
		updates["last_heartbeat_at"] = node.LastHeartbeatAt
	}

	if err := dbscope.System(s.db.WithContext(ctx)).Model(&FsNode{}).
		Where("id = ?", existing.ID).
		Updates(updates).Error; err != nil {
		return nil, err
	}
	return s.GetFsNode(ctx, existing.ID)
}

// DeleteFsNode removes a FreeSWITCH media node by ID.
func (s *Store) DeleteFsNode(ctx context.Context, id uint64) error {
	res := dbscope.System(s.db.WithContext(ctx)).Where("id = ?", id).Delete(&FsNode{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// SetFsNodeStatus transitions a FreeSWITCH media node to active|draining|offline.
func (s *Store) SetFsNodeStatus(ctx context.Context, id uint64, status string) (*FsNode, error) {
	norm := strings.ToLower(strings.TrimSpace(status))
	if !ValidFsNodeStatus(norm) {
		return nil, ErrInvalidFsNodeStatus
	}
	res := dbscope.System(s.db.WithContext(ctx)).Model(&FsNode{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status":     norm,
			"updated_at": time.Now().UTC(),
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return s.GetFsNode(ctx, id)
}
