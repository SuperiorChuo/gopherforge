package config

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

// DefaultTurnTTL is the default validity window for RFC TURN REST ephemeral credentials (1 hour).
const DefaultTurnTTL = 3600 * time.Second

// ICEServer matches the WebRTC RTCIceServer JSON shape returned to the WebPhone.
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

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
	TurnURLs      []string
	TurnSecret    string
	TurnTTL       time.Duration
}

// WebPhoneConfig aliases WebPhoneSettings for callers referring to the Phase 0 name.
type WebPhoneConfig = WebPhoneSettings

// ParseTurnURLs splits a comma-separated CC_TURN_URLS string into trimmed non-empty URLs.
func ParseTurnURLs(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// BuildICEServers generates RFC TURN REST (draft-uberti-behave-turn-rest-00 / coturn use-auth-secret)
// HMAC-SHA1 ephemeral TURN credentials when both TurnURLs and TurnSecret are configured.
// Returns an empty non-nil slice when TURN is not configured.
func (s WebPhoneSettings) BuildICEServers(ext string, now time.Time) []ICEServer {
	secret := strings.TrimSpace(s.TurnSecret)
	if secret == "" || len(s.TurnURLs) == 0 {
		return []ICEServer{}
	}
	urls := make([]string, 0, len(s.TurnURLs))
	for _, u := range s.TurnURLs {
		if trimmed := strings.TrimSpace(u); trimmed != "" {
			urls = append(urls, trimmed)
		}
	}
	if len(urls) == 0 {
		return []ICEServer{}
	}
	ttl := s.TurnTTL
	if ttl <= 0 {
		ttl = DefaultTurnTTL
	}
	if now.IsZero() {
		now = time.Now()
	}
	exp := now.Add(ttl).Unix()
	user := strings.TrimSpace(ext)
	if user == "" {
		user = "webphone"
	}
	username := fmt.Sprintf("%d:%s", exp, user)
	mac := hmac.New(sha1.New, []byte(secret))
	_, _ = mac.Write([]byte(username))
	credential := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return []ICEServer{{
		URLs:       urls,
		Username:   username,
		Credential: credential,
	}}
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
			TurnTTL:       DefaultTurnTTL,
		},
		ttl: 30 * time.Second,
	}
}

// WithTurn attaches environment fallback TURN settings (CC_TURN_URLS, CC_TURN_SECRET, CC_TURN_TTL_SECONDS).
func (r *WebPhoneReader) WithTurn(urls []string, secret string, ttl time.Duration) *WebPhoneReader {
	if r == nil {
		return nil
	}
	cleaned := make([]string, 0, len(urls))
	for _, u := range urls {
		if trimmed := strings.TrimSpace(u); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	if ttl <= 0 {
		ttl = DefaultTurnTTL
	}
	r.mu.Lock()
	r.env.TurnURLs = cleaned
	r.env.TurnSecret = strings.TrimSpace(secret)
	r.env.TurnTTL = ttl
	r.loaded = false
	r.mu.Unlock()
	return r
}

func parseTurnURLsAny(raw any) ([]string, bool) {
	if raw == nil {
		return nil, false
	}
	switch v := raw.(type) {
	case string:
		return ParseTurnURLs(v), true
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out, true
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					out = append(out, trimmed)
				}
			}
		}
		return out, true
	default:
		return nil, false
	}
}

func parseTurnTTLAny(raw any) (time.Duration, bool) {
	switch v := raw.(type) {
	case float64:
		if v > 0 {
			return time.Duration(int64(v)) * time.Second, true
		}
	case int:
		if v > 0 {
			return time.Duration(v) * time.Second, true
		}
	case int64:
		if v > 0 {
			return time.Duration(v) * time.Second, true
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > 0 {
			return time.Duration(n) * time.Second, true
		}
	}
	return 0, false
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
				if rawTurnURLs, exists := m["turn_urls"]; exists {
					if parsed, ok := parseTurnURLsAny(rawTurnURLs); ok {
						s.TurnURLs = parsed
					}
				}
				s.TurnSecret = strSetting(m, "turn_secret", s.TurnSecret)
				if rawTTL, exists := m["turn_ttl_seconds"]; exists {
					if ttl, ok := parseTurnTTLAny(rawTTL); ok {
						s.TurnTTL = ttl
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
