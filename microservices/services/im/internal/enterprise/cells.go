package enterprise

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// CellRoute describes the regional / dedicated IM Cell endpoints serving a tenant or app_key.
// Mega-tenants (≥100k concurrent) can be isolated onto a dedicated Centrifugo + im-logic Cell
// while ordinary tenants share the default Cell.
type CellRoute struct {
	CellID             string `json:"cell_id"`
	Region             string `json:"region,omitempty"`
	APIBase            string `json:"api_base,omitempty"`
	WSEndpoint         string `json:"ws_endpoint,omitempty"`
	CentrifugoEndpoint string `json:"centrifugo_endpoint,omitempty"`
}

type cellDirectoryJSON struct {
	Default CellRoute            `json:"default"`
	Tenants map[string]CellRoute `json:"tenants"`
	AppKeys map[string]CellRoute `json:"app_keys"`
}

// CellDirectory maps tenants and app_keys to their assigned IM Cell.
type CellDirectory struct {
	mu           sync.RWMutex
	defaultRoute CellRoute
	byTenant     map[uint64]CellRoute
	byAppKey     map[string]CellRoute
}

// NewCellDirectory creates a directory with a default cell route.
func NewCellDirectory(defaultRoute CellRoute) *CellDirectory {
	if strings.TrimSpace(defaultRoute.CellID) == "" {
		defaultRoute.CellID = "default"
	}
	return &CellDirectory{
		defaultRoute: defaultRoute,
		byTenant:     make(map[uint64]CellRoute),
		byAppKey:     make(map[string]CellRoute),
	}
}

// ParseCellDirectory parses IM_CELL_DIRECTORY_JSON into a CellDirectory.
// Empty input returns a valid single-cell default directory.
func ParseCellDirectory(raw string) (*CellDirectory, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return NewCellDirectory(CellRoute{CellID: "default"}), nil
	}
	var cfg cellDirectoryJSON
	if err := json.Unmarshal([]byte(trimmed), &cfg); err != nil {
		return nil, fmt.Errorf("parse IM_CELL_DIRECTORY_JSON: %w", err)
	}
	dir := NewCellDirectory(cfg.Default)
	for k, route := range cfg.Tenants {
		tid, err := strconv.ParseUint(strings.TrimSpace(k), 10, 64)
		if err != nil || tid == 0 {
			continue
		}
		dir.SetTenantCell(tid, route)
	}
	for appKey, route := range cfg.AppKeys {
		dir.SetAppKeyCell(appKey, route)
	}
	return dir, nil
}

// SetTenantCell assigns a tenant to a specific Cell.
func (d *CellDirectory) SetTenantCell(tenantID uint64, route CellRoute) {
	if d == nil || tenantID == 0 {
		return
	}
	if strings.TrimSpace(route.CellID) == "" {
		route.CellID = fmt.Sprintf("cell-t%d", tenantID)
	}
	d.mu.Lock()
	d.byTenant[tenantID] = route
	d.mu.Unlock()
}

// SetAppKeyCell assigns a widget app_key to a specific Cell.
func (d *CellDirectory) SetAppKeyCell(appKey string, route CellRoute) {
	if d == nil {
		return
	}
	key := strings.TrimSpace(appKey)
	if key == "" {
		return
	}
	if strings.TrimSpace(route.CellID) == "" {
		route.CellID = "cell-" + key
	}
	d.mu.Lock()
	d.byAppKey[key] = route
	d.mu.Unlock()
}

// Resolve returns the CellRoute for (tenantID, appKey).
// Resolution order: app_key override -> tenant override -> default Cell.
func (d *CellDirectory) Resolve(tenantID uint64, appKey string) CellRoute {
	if d == nil {
		return CellRoute{CellID: "default"}
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if key := strings.TrimSpace(appKey); key != "" {
		if r, ok := d.byAppKey[key]; ok {
			return r
		}
	}
	if tenantID > 0 {
		if r, ok := d.byTenant[tenantID]; ok {
			return r
		}
	}
	return d.defaultRoute
}
