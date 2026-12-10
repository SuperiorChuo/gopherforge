package runtimeconfig

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-admin-kit/services/notify/internal/channel"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// WebhooksSettingKey stores Feishu / WeCom / DingTalk / Slack / Generic webhook
// configurations in system_settings.
const WebhooksSettingKey = "notification.webhooks"

// WebhooksReader reads notification.webhooks from system_settings with TTL cache and env fallback.
type WebhooksReader struct {
	db  *gorm.DB
	env channel.WebhookBotConfigs
	ttl time.Duration

	mu      sync.RWMutex
	cached  channel.WebhookBotConfigs
	expires time.Time
	loaded  bool
}

// WebhookConfigsFromEnv builds env-level defaults for IM bot / webhook channels.
func WebhookConfigsFromEnv() channel.WebhookBotConfigs {
	makeCfg := func(urlEnv, secEnv string) channel.WebhookChannelConfig {
		u := strings.TrimSpace(os.Getenv(urlEnv))
		return channel.WebhookChannelConfig{
			Enabled: u != "",
			URL:     u,
			Secret:  strings.TrimSpace(os.Getenv(secEnv)),
		}
	}
	return channel.WebhookBotConfigs{
		Feishu:   makeCfg("NOTIFY_FEISHU_WEBHOOK_URL", "NOTIFY_FEISHU_WEBHOOK_SECRET"),
		WeCom:    makeCfg("NOTIFY_WECOM_WEBHOOK_URL", "NOTIFY_WECOM_WEBHOOK_SECRET"),
		DingTalk: makeCfg("NOTIFY_DINGTALK_WEBHOOK_URL", "NOTIFY_DINGTALK_WEBHOOK_SECRET"),
		Slack:    makeCfg("NOTIFY_SLACK_WEBHOOK_URL", "NOTIFY_SLACK_WEBHOOK_SECRET"),
		Webhook:  makeCfg("NOTIFY_GENERIC_WEBHOOK_URL", "NOTIFY_GENERIC_WEBHOOK_SECRET"),
	}
}

func NewWebhooksReader(db *gorm.DB, env channel.WebhookBotConfigs, ttl time.Duration) *WebhooksReader {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &WebhooksReader{db: db, env: env, ttl: ttl}
}

func (r *WebhooksReader) Current(ctx context.Context) channel.WebhookBotConfigs {
	if r == nil {
		return channel.WebhookBotConfigs{}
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
		var row settingRow
		err := r.db.WithContext(ctx).Table("system_settings").
			Select("setting_key, value_json").
			Where("setting_key = ?", WebhooksSettingKey).
			Take(&row).Error
		switch {
		case err == nil && row.ValueJSON != nil:
			cfg = mergeWebhookConfigs(cfg, row.ValueJSON)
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

// Save persists webhook channel settings into system_settings and invalidates the local cache immediately.
func (r *WebhooksReader) Save(ctx context.Context, next channel.WebhookBotConfigs) error {
	if r == nil || r.db == nil {
		return errors.New("settings store unavailable")
	}
	// Preserve existing secrets if caller sent masked placeholder "********".
	current := r.Current(ctx)
	preserve := func(cur, incoming *channel.WebhookChannelConfig) {
		if strings.TrimSpace(incoming.Secret) == "********" {
			incoming.Secret = cur.Secret
		}
	}
	preserve(&current.Feishu, &next.Feishu)
	preserve(&current.WeCom, &next.WeCom)
	preserve(&current.DingTalk, &next.DingTalk)
	preserve(&current.Slack, &next.Slack)
	preserve(&current.Webhook, &next.Webhook)

	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	now := time.Now()
	record := map[string]any{
		"setting_key": WebhooksSettingKey,
		"value_json":  string(raw),
		"updated_at":  now,
	}
	if err := r.db.WithContext(ctx).Table("system_settings").
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "setting_key"}},
			DoUpdates: clause.Assignments(map[string]any{"value_json": string(raw), "updated_at": now}),
		}).
		Create(record).Error; err != nil {
		return err
	}
	r.mu.Lock()
	r.cached = next
	r.expires = now.Add(r.ttl)
	r.loaded = true
	r.mu.Unlock()
	return nil
}

func mergeWebhookConfigs(base channel.WebhookBotConfigs, v map[string]any) channel.WebhookBotConfigs {
	raw, err := json.Marshal(v)
	if err != nil {
		return base
	}
	var parsed channel.WebhookBotConfigs
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return base
	}
	overlay := func(dst, src channel.WebhookChannelConfig, present bool) channel.WebhookChannelConfig {
		if !present {
			return dst
		}
		if strings.TrimSpace(src.URL) != "" {
			dst.URL = strings.TrimSpace(src.URL)
		}
		if strings.TrimSpace(src.Secret) != "" {
			dst.Secret = strings.TrimSpace(src.Secret)
		}
		dst.Enabled = src.Enabled
		return dst
	}
	_, hasFeishu := v["feishu"]
	_, hasWeCom := v["wecom"]
	_, hasDingTalk := v["dingtalk"]
	_, hasSlack := v["slack"]
	_, hasWebhook := v["webhook"]
	base.Feishu = overlay(base.Feishu, parsed.Feishu, hasFeishu)
	base.WeCom = overlay(base.WeCom, parsed.WeCom, hasWeCom)
	base.DingTalk = overlay(base.DingTalk, parsed.DingTalk, hasDingTalk)
	base.Slack = overlay(base.Slack, parsed.Slack, hasSlack)
	base.Webhook = overlay(base.Webhook, parsed.Webhook, hasWebhook)
	return base
}
