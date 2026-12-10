package channel

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

// WebhookChannelNames lists all supported IM / generic webhook channels.
var WebhookChannelNames = []string{"feishu", "wecom", "dingtalk", "slack", "webhook"}

// IsWebhookChannel reports whether name is one of the supported bot/webhook channels.
func IsWebhookChannel(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "feishu", "wecom", "dingtalk", "slack", "webhook":
		return true
	default:
		return false
	}
}

// WebhookChannelConfig holds URL + optional signing secret for a single bot/webhook channel.
type WebhookChannelConfig struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	Secret  string `json:"secret,omitempty"`
}

// WebhookBotConfigs groups all IM bot and generic webhook channel settings.
type WebhookBotConfigs struct {
	Feishu   WebhookChannelConfig `json:"feishu"`
	WeCom    WebhookChannelConfig `json:"wecom"`
	DingTalk WebhookChannelConfig `json:"dingtalk"`
	Slack    WebhookChannelConfig `json:"slack"`
	Webhook  WebhookChannelConfig `json:"webhook"`
}

func (c WebhookBotConfigs) Get(ch string) WebhookChannelConfig {
	switch strings.ToLower(strings.TrimSpace(ch)) {
	case "feishu":
		return c.Feishu
	case "wecom":
		return c.WeCom
	case "dingtalk":
		return c.DingTalk
	case "slack":
		return c.Slack
	case "webhook":
		return c.Webhook
	default:
		return WebhookChannelConfig{}
	}
}

// WebhookSender delivers formatted payloads to IM bot / generic webhook channels.
type WebhookSender interface {
	ChannelEnabled(ch string) bool
	Send(ctx context.Context, ch string, p Payload) (target string, err error)
}

// DynamicWebhookSender resolves WebhookBotConfigs per call (DB hot-reload + env fallback)
// and enforces SSRF safety through shared/pkg/webhookx.
type DynamicWebhookSender struct {
	resolve func(context.Context) WebhookBotConfigs
	policy  webhookx.Policy
	client  *http.Client
}

func NewDynamicWebhookSender(resolve func(context.Context) WebhookBotConfigs, policy webhookx.Policy) *DynamicWebhookSender {
	return &DynamicWebhookSender{
		resolve: resolve,
		policy:  policy,
		client:  webhookx.NewClient(policy, 10*time.Second),
	}
}

func (s *DynamicWebhookSender) ChannelEnabled(ch string) bool {
	if s == nil || s.resolve == nil {
		return false
	}
	cfg := s.resolve(context.Background()).Get(ch)
	return cfg.Enabled && strings.TrimSpace(cfg.URL) != ""
}

func (s *DynamicWebhookSender) Send(ctx context.Context, ch string, p Payload) (string, error) {
	if s == nil || s.resolve == nil {
		return "", fmt.Errorf("webhook sender not configured")
	}
	ch = strings.ToLower(strings.TrimSpace(ch))
	cfg := s.resolve(ctx).Get(ch)
	rawURL := strings.TrimSpace(cfg.URL)
	if !cfg.Enabled || rawURL == "" {
		return "", fmt.Errorf("%s channel disabled", ch)
	}
	parsed, err := webhookx.ValidateEndpoint(ctx, rawURL, s.policy)
	if err != nil {
		return maskWebhookURL(rawURL), err
	}

	now := time.Now()
	endpoint := parsed.String()
	body, extraHeaders, err := buildWebhookPayload(ch, cfg.Secret, p, now)
	if err != nil {
		return maskWebhookURL(rawURL), err
	}
	if ch == "dingtalk" && strings.TrimSpace(cfg.Secret) != "" {
		endpoint = appendDingTalkSign(endpoint, cfg.Secret, now.UnixMilli())
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return maskWebhookURL(rawURL), err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "GopherForge-Notify/1.1")
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return maskWebhookURL(rawURL), err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return maskWebhookURL(rawURL), fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return maskWebhookURL(rawURL), nil
}

func buildWebhookPayload(ch, secret string, p Payload, now time.Time) ([]byte, map[string]string, error) {
	text := strings.TrimSpace(p.Title)
	if content := strings.TrimSpace(p.Content); content != "" {
		text += "\n" + content
	}
	if link := strings.TrimSpace(p.Link); link != "" {
		text += "\n链接: " + link
	}

	switch ch {
	case "feishu":
		body := map[string]any{
			"msg_type": "interactive",
			"card": map[string]any{
				"header": map[string]any{
					"title": map[string]any{"tag": "plain_text", "content": p.Title},
				},
				"elements": []map[string]any{
					{
						"tag": "markdown",
						"content": func() string {
							if p.Link != "" {
								return p.Content + "\n\n[查看详情](" + p.Link + ")"
							}
							return p.Content
						}(),
					},
				},
			},
		}
		if sec := strings.TrimSpace(secret); sec != "" {
			ts := strconv.FormatInt(now.Unix(), 10)
			body["timestamp"] = ts
			body["sign"] = feishuSign(sec, ts)
		}
		raw, err := json.Marshal(body)
		return raw, nil, err

	case "wecom":
		md := fmt.Sprintf("### %s\n%s", p.Title, p.Content)
		if p.Link != "" {
			md += fmt.Sprintf("\n> 链接：%s", p.Link)
		}
		raw, err := json.Marshal(map[string]any{
			"msgtype":  "markdown",
			"markdown": map[string]any{"content": md},
		})
		return raw, nil, err

	case "dingtalk":
		md := fmt.Sprintf("### %s\n\n%s", p.Title, p.Content)
		if p.Link != "" {
			md += fmt.Sprintf("\n\n[查看详情](%s)", p.Link)
		}
		raw, err := json.Marshal(map[string]any{
			"msgtype":  "markdown",
			"markdown": map[string]any{"title": p.Title, "text": md},
		})
		return raw, nil, err

	case "slack":
		mrkdwn := fmt.Sprintf("*%s*\n%s", p.Title, p.Content)
		if p.Link != "" {
			mrkdwn += "\n" + p.Link
		}
		raw, err := json.Marshal(map[string]any{
			"text": text,
			"blocks": []map[string]any{
				{
					"type": "section",
					"text": map[string]any{"type": "mrkdwn", "text": mrkdwn},
				},
			},
		})
		return raw, nil, err

	default: // generic webhook
		ts := now.Unix()
		raw, err := json.Marshal(map[string]any{
			"event":         p.TemplateCode,
			"tenant_id":     p.TenantID,
			"title":         p.Title,
			"content":       p.Content,
			"link":          p.Link,
			"params":        p.Params,
			"timestamp":     ts,
			"timestamp_iso": now.UTC().Format(time.RFC3339),
		})
		if err != nil {
			return nil, nil, err
		}
		headers := map[string]string{
			"X-GopherForge-Timestamp": strconv.FormatInt(ts, 10),
		}
		if sec := strings.TrimSpace(secret); sec != "" {
			headers["X-GopherForge-Signature"] = webhookx.Signature([]byte(sec), ts, raw)
		}
		return raw, headers, nil
	}
}

func feishuSign(secret, timestamp string) string {
	strToSign := timestamp + "\n" + secret
	mac := hmac.New(sha256.New, []byte(strToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func appendDingTalkSign(endpoint, secret string, tsMillis int64) string {
	ts := strconv.FormatInt(tsMillis, 10)
	strToSign := ts + "\n" + secret
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(strToSign))
	sign := url.QueryEscape(base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	sep := "?"
	if strings.Contains(endpoint, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%stimestamp=%s&sign=%s", endpoint, sep, ts, sign)
}

func maskWebhookURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "webhook"
	}
	return u.Scheme + "://" + u.Host + "/..."
}
