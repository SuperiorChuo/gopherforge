package runtimeconfig

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/notify/internal/channel"
	"gorm.io/gorm"
)

// SMTPSettingKey and EmailSettingKey unify the legacy notify key (`notification.smtp`)
// and core platform key (`notification.email`) so editing SMTP once in System Settings
// takes effect across auth password reset, monitor alerts, and notify-service.
const (
	SMTPSettingKey  = "notification.smtp"
	EmailSettingKey = "notification.email"
)

// SMTPReader reads system_settings (notification.email + notification.smtp) with TTL cache and env fallback.
type SMTPReader struct {
	db  *gorm.DB
	env channel.SMTPConfig
	ttl time.Duration

	mu      sync.RWMutex
	cached  channel.SMTPConfig
	expires time.Time
	loaded  bool
}

func NewSMTPReader(db *gorm.DB, env channel.SMTPConfig, ttl time.Duration) *SMTPReader {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &SMTPReader{db: db, env: env, ttl: ttl}
}

type settingRow struct {
	SettingKey string         `gorm:"column:setting_key"`
	ValueJSON  map[string]any `gorm:"column:value_json;type:json;serializer:json"`
}

// Current merges env <- notification.email <- notification.smtp so both console
// setting pages stay seamlessly synchronized.
func (r *SMTPReader) Current(ctx context.Context) channel.SMTPConfig {
	if r == nil {
		return channel.SMTPConfig{}
	}
	now := time.Now()
	r.mu.RLock()
	if r.loaded && now.Before(r.expires) {
		cfg := r.cached
		r.mu.RUnlock()
		return cfg
	}
	r.mu.RUnlock()

	cfg := r.env
	if r.db != nil {
		var rows []settingRow
		err := r.db.WithContext(ctx).Table("system_settings").
			Select("setting_key, value_json").
			Where("setting_key IN ?", []string{EmailSettingKey, SMTPSettingKey}).
			Limit(2).
			Find(&rows).Error
		switch {
		case err == nil:
			byKey := make(map[string]map[string]any, len(rows))
			for _, row := range rows {
				byKey[row.SettingKey] = row.ValueJSON
			}
			// Apply shared platform email setting first, then override with explicit notify.smtp if present.
			if v, ok := byKey[EmailSettingKey]; ok {
				cfg = applySMTPSetting(cfg, v)
			}
			if v, ok := byKey[SMTPSettingKey]; ok {
				cfg = applySMTPSetting(cfg, v)
			}
		case errors.Is(err, gorm.ErrRecordNotFound):
			// env fallback
		default:
			r.mu.RLock()
			if r.loaded {
				cached := r.cached
				r.mu.RUnlock()
				return cached
			}
			r.mu.RUnlock()
			return cfg
		}
	}

	r.mu.Lock()
	r.cached = cfg
	r.expires = now.Add(r.ttl)
	r.loaded = true
	r.mu.Unlock()
	return cfg
}

func applySMTPSetting(cfg channel.SMTPConfig, v map[string]any) channel.SMTPConfig {
	if v == nil {
		return cfg
	}
	cfg.Host = strSettingAny(v, cfg.Host, "host", "smtp_host")
	cfg.Port = portSettingAny(v, cfg.Port, "port", "smtp_port")
	cfg.User = strSettingAny(v, cfg.User, "user", "username")
	cfg.Password = strSettingAny(v, cfg.Password, "password")
	cfg.From = strSettingAny(v, cfg.From, "from", "sender")
	if b, ok := v["use_tls"].(bool); ok {
		cfg.UseTLS = b
	}
	if b, ok := v["start_tls"].(bool); ok {
		cfg.StartTLS = b
	}
	if b, isBool := v["enabled"].(bool); isBool && !b {
		cfg.Host = "" // disabled
	}
	return cfg
}

func strSettingAny(v map[string]any, fallback string, keys ...string) string {
	for _, key := range keys {
		if raw, isStr := v[key].(string); isStr {
			if trimmed := strings.TrimSpace(raw); trimmed != "" {
				return trimmed
			}
		}
	}
	return fallback
}

func portSettingAny(v map[string]any, fallback string, keys ...string) string {
	for _, key := range keys {
		switch val := v[key].(type) {
		case string:
			if trimmed := strings.TrimSpace(val); trimmed != "" {
				return trimmed
			}
		case float64:
			if val > 0 {
				return strconv.Itoa(int(val))
			}
		case int:
			if val > 0 {
				return strconv.Itoa(val)
			}
		}
	}
	return fallback
}
