package runtimeconfig

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/auth/internal/config"
	model "github.com/go-admin-kit/services/shared/pkg/model"
)

const (
	// WebAuthnSettingKey is the primary system_settings key under the Security Settings group.
	WebAuthnSettingKey = "security.webauthn"
	// LegacyWebAuthnSettingKey preserves backward compatibility with earlier auth.webauthn records.
	LegacyWebAuthnSettingKey = "auth.webauthn"
)

// WebAuthnSettings holds effective RP parameters for Passkey ceremonies.
type WebAuthnSettings struct {
	Enabled       bool
	RPID          string
	RPDisplayName string
	RPOrigins     []string
}

// WebAuthnSettingStore abstracts system_settings lookup for hot-reloading WebAuthn config.
type WebAuthnSettingStore interface {
	GetByKeyContext(ctx context.Context, key string) (*model.SystemSetting, error)
}

type WebAuthnSettingsReader interface {
	WebAuthnSettings(ctx context.Context) WebAuthnSettings
}

type CachedWebAuthnSettingsReader struct {
	ttl       time.Duration
	mu        sync.RWMutex
	cached    WebAuthnSettings
	expiresAt time.Time
	loaded    bool
}

func NewCachedWebAuthnSettingsReader(ttl time.Duration) *CachedWebAuthnSettingsReader {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &CachedWebAuthnSettingsReader{ttl: ttl}
}

var (
	webAuthnStoreMu sync.RWMutex
	webAuthnStore   WebAuthnSettingStore
)

// SetWebAuthnStore installs the system_settings store behind DefaultWebAuthnSettingsReader.
func SetWebAuthnStore(store WebAuthnSettingStore) func() {
	webAuthnStoreMu.Lock()
	prev := webAuthnStore
	webAuthnStore = store
	webAuthnStoreMu.Unlock()
	return func() {
		webAuthnStoreMu.Lock()
		webAuthnStore = prev
		webAuthnStoreMu.Unlock()
	}
}

var (
	defaultWebAuthnOnce   sync.Once
	defaultWebAuthnReader *CachedWebAuthnSettingsReader
)

func DefaultWebAuthnSettingsReader() *CachedWebAuthnSettingsReader {
	defaultWebAuthnOnce.Do(func() {
		defaultWebAuthnReader = NewCachedWebAuthnSettingsReader(30 * time.Second)
	})
	return defaultWebAuthnReader
}

func (r *CachedWebAuthnSettingsReader) Invalidate() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.loaded = false
	r.mu.Unlock()
}

func (r *CachedWebAuthnSettingsReader) Refresh(_ context.Context) error {
	r.Invalidate()
	return nil
}

func (r *CachedWebAuthnSettingsReader) WebAuthnSettings(ctx context.Context) WebAuthnSettings {
	if r == nil {
		return webAuthnFromEnvFallback()
	}
	r.mu.RLock()
	if r.loaded && time.Now().Before(r.expiresAt) {
		val := r.cached
		r.mu.RUnlock()
		return val
	}
	r.mu.RUnlock()

	val := r.load(ctx)
	r.mu.Lock()
	r.cached = val
	r.loaded = true
	r.expiresAt = time.Now().Add(r.ttl)
	r.mu.Unlock()
	return val
}

func (r *CachedWebAuthnSettingsReader) load(ctx context.Context) WebAuthnSettings {
	out := webAuthnFromEnvFallback()
	if ctx == nil {
		ctx = context.Background()
	}
	webAuthnStoreMu.RLock()
	store := webAuthnStore
	webAuthnStoreMu.RUnlock()
	if store == nil {
		return out
	}
	// Apply legacy auth.webauthn first, then let primary security.webauthn override non-empty fields.
	for _, key := range []string{LegacyWebAuthnSettingKey, WebAuthnSettingKey} {
		setting, err := store.GetByKeyContext(ctx, key)
		if err != nil || setting == nil || setting.ValueJSON == nil {
			continue
		}
		if enabled, ok := boolSetting(setting.ValueJSON["enabled"]); ok {
			out.Enabled = enabled
		}
		if rpID, ok := stringSetting(setting.ValueJSON["rp_id"]); ok && strings.TrimSpace(rpID) != "" {
			out.RPID = strings.TrimSpace(rpID)
		}
		if name, ok := stringSetting(setting.ValueJSON["rp_display_name"]); ok && strings.TrimSpace(name) != "" {
			out.RPDisplayName = strings.TrimSpace(name)
		}
		if rawOrigins, ok := setting.ValueJSON["rp_origins"]; ok {
			if origins := parseOriginsSetting(rawOrigins); len(origins) > 0 {
				out.RPOrigins = origins
			}
		}
	}
	return out
}

func webAuthnFromEnvFallback() WebAuthnSettings {
	cfg := config.Cfg.WebAuthn
	enabled := cfg.Enabled
	if cfg.RPID == "" && cfg.RPDisplayName == "" && len(cfg.RPOrigins) == 0 {
		// config.Load() not called (e.g. unit tests): default enabled unless WEBAUTHN_ENABLED explicitly set.
		enabled = true
		if raw, ok := os.LookupEnv("WEBAUTHN_ENABLED"); ok {
			if parsed, err := strconv.ParseBool(strings.TrimSpace(raw)); err == nil {
				enabled = parsed
			}
		}
	}
	rpID := strings.TrimSpace(cfg.RPID)
	if rpID == "" {
		rpID = "localhost"
	}
	name := strings.TrimSpace(cfg.RPDisplayName)
	if name == "" {
		name = "GopherForge"
	}
	origins := make([]string, 0, len(cfg.RPOrigins))
	for _, o := range cfg.RPOrigins {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}
	if len(origins) == 0 {
		origins = []string{
			"http://localhost:8000",
			"http://127.0.0.1:8000",
			"http://localhost:3000",
			"http://127.0.0.1:3000",
		}
	}
	return WebAuthnSettings{
		Enabled:       enabled,
		RPID:          rpID,
		RPDisplayName: name,
		RPOrigins:     origins,
	}
}

func parseOriginsSetting(raw any) []string {
	var out []string
	switch v := raw.(type) {
	case string:
		for _, part := range strings.FieldsFunc(v, func(r rune) bool {
			return r == ',' || r == '\n' || r == '\r' || r == ';'
		}) {
			if trimmed := strings.TrimRight(strings.TrimSpace(part), "/"); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	case []string:
		for _, part := range v {
			if trimmed := strings.TrimRight(strings.TrimSpace(part), "/"); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				if trimmed := strings.TrimRight(strings.TrimSpace(s), "/"); trimmed != "" {
					out = append(out, trimmed)
				}
			}
		}
	}
	return out
}
