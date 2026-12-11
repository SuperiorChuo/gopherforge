package config

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// CCWebPhoneSettingKey system_settings 软电话配置键（热生效，环境变量兜底）。
// ValueJSON 支持字段：
//   - sip_domain: SIP 域名（可选，空则前端回落当前页面域名）
//   - wss_url:    SIP WebSocket 地址（如 wss://pbx.example.com:7443）
//   - ice_servers: RTCIceServer JSON 数组（或 JSON 字符串）；显式设为 [] 表示内网直连不走公共 STUN
const CCWebPhoneSettingKey = "cc.webphone"

// WebPhoneSettings 软电话生效配置。
type WebPhoneSettings struct {
	SIPDomain     string
	SIPWSSURL     string
	ICEServers    []map[string]any
	HasICEServers bool
}

// DefaultICEServers 未配置任何 ICE 服务器时的兜底 STUN 列表（不单一绑定 Google STUN）。
func DefaultICEServers() []map[string]any {
	return []map[string]any{
		{"urls": []string{"stun:stun.cloudflare.com:3478", "stun:stun.l.google.com:19302"}},
	}
}

// EffectiveICEServers 返回最终下发给浏览器的 ice_servers 切片（始终非 nil，支持显式 [] 覆盖）。
func (s WebPhoneSettings) EffectiveICEServers() []map[string]any {
	if s.HasICEServers {
		if len(s.ICEServers) == 0 {
			return []map[string]any{}
		}
		return cloneICEServers(s.ICEServers)
	}
	return DefaultICEServers()
}

// ParseICEServersJSON 解析 CC_ICE_SERVERS_JSON。显式传入 "[]" 返回空切片且 ok=true（允许禁用默认 STUN）。
func ParseICEServersJSON(raw string) ([]map[string]any, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	var parsed []map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return nil, false
	}
	if parsed == nil {
		return []map[string]any{}, true
	}
	return parsed, true
}

func parseICEServersAny(raw any) ([]map[string]any, bool) {
	if raw == nil {
		return nil, false
	}
	switch v := raw.(type) {
	case string:
		return ParseICEServersJSON(v)
	case []map[string]any:
		return cloneICEServers(v), true
	case []any:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, false
		}
		return ParseICEServersJSON(string(b))
	default:
		return nil, false
	}
}

func cloneICEServers(in []map[string]any) []map[string]any {
	if len(in) == 0 {
		return []map[string]any{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		return []map[string]any{}
	}
	var out []map[string]any
	if err := json.Unmarshal(b, &out); err != nil || out == nil {
		return []map[string]any{}
	}
	return out
}

// WebPhoneReader 带 30s TTL 缓存的软电话运行时配置读取器：
// system_settings['cc.webphone'] 覆盖 CC_SIP_DOMAIN / CC_SIP_WSS_URL / CC_ICE_SERVERS_JSON 环境变量。
type WebPhoneReader struct {
	db  *gorm.DB
	env WebPhoneSettings
	ttl time.Duration

	mu        sync.RWMutex
	cached    WebPhoneSettings
	expiresAt time.Time
	loaded    bool
}

// NewWebPhoneReader 创建软电话配置读取器（env 值为环境变量兜底）。
func NewWebPhoneReader(db *gorm.DB, envDomain, envWSS, envICEServersJSON string) *WebPhoneReader {
	ice, hasICE := ParseICEServersJSON(envICEServersJSON)
	return &WebPhoneReader{
		db: db,
		env: WebPhoneSettings{
			SIPDomain:     strings.TrimSpace(envDomain),
			SIPWSSURL:     strings.TrimSpace(envWSS),
			ICEServers:    ice,
			HasICEServers: hasICE,
		},
		ttl: 30 * time.Second,
	}
}

// Settings 返回当前生效的软电话配置（30s 缓存；DB 不可用时回落缓存或环境变量）。
func (r *WebPhoneReader) Settings(ctx context.Context) WebPhoneSettings {
	if r == nil {
		return WebPhoneSettings{}
	}
	now := time.Now()
	r.mu.RLock()
	if r.loaded && now.Before(r.expiresAt) {
		s := r.cached
		r.mu.RUnlock()
		return s
	}
	r.mu.RUnlock()

	s := r.env
	if r.db != nil {
		var rows []systemSettingRow
		err := r.db.WithContext(ctx).
			Where("setting_key = ?", CCWebPhoneSettingKey).
			Limit(1).
			Find(&rows).Error
		if err == nil {
			if len(rows) > 0 && rows[0].ValueJSON != nil {
				m := rows[0].ValueJSON
				s.SIPDomain = strSetting(m, "sip_domain", s.SIPDomain)
				s.SIPWSSURL = strSetting(m, "wss_url", s.SIPWSSURL)
				if rawICE, exists := m["ice_servers"]; exists {
					if parsed, ok := parseICEServersAny(rawICE); ok {
						s.ICEServers = parsed
						s.HasICEServers = true
					}
				} else if rawICEJSON, exists := m["ice_servers_json"]; exists {
					if parsed, ok := parseICEServersAny(rawICEJSON); ok {
						s.ICEServers = parsed
						s.HasICEServers = true
					}
				}
			}
		} else {
			r.mu.RLock()
			if r.loaded {
				s = r.cached
			}
			r.mu.RUnlock()
			return s
		}
	}

	r.mu.Lock()
	r.cached = s
	r.expiresAt = now.Add(r.ttl)
	r.loaded = true
	r.mu.Unlock()
	return s
}
