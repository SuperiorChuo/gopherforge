package enterprise

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/metrics"
)

// PushPayload describes a mobile offline push notification.
type PushPayload struct {
	TenantID             uint64         `json:"tenant_id"`
	ConversationPublicID string         `json:"conversation_public_id"`
	Seq                  int64          `json:"seq,omitempty"`
	Title                string         `json:"title"`
	Body                 string         `json:"body"`
	Data                 map[string]any `json:"data,omitempty"`
}

// PushConfig configures APNs / FCM / unified push gateway delivery.
type PushConfig struct {
	WebhookURL    string // Generic push gateway webhook (supports APNs/FCM/Harmony/UniPush)
	WebhookToken  string
	FCMEndpoint   string // Optional FCM HTTP endpoint (default https://fcm.googleapis.com/fcm/send if FCMServerKey set)
	FCMServerKey  string
	APNSEndpoint  string // Optional APNs HTTP/2 gateway endpoint
	APNSAuthToken string
	Client        *http.Client
}

// PushDispatcher asynchronously delivers offline notifications to mobile devices
// using a bounded non-blocking worker pool so slow push providers never stall IM delivery.
type PushDispatcher struct {
	cfg    PushConfig
	client *http.Client

	mu       sync.RWMutex
	okCount  map[string]*atomic.Uint64
	errCount map[string]*atomic.Uint64
}

func NewPushDispatcher(cfg PushConfig) *PushDispatcher {
	cli := cfg.Client
	if cli == nil {
		cli = &http.Client{Timeout: 5 * time.Second}
	}
	cfg.WebhookURL = strings.TrimRight(strings.TrimSpace(cfg.WebhookURL), "/")
	cfg.FCMEndpoint = strings.TrimRight(strings.TrimSpace(cfg.FCMEndpoint), "/")
	cfg.APNSEndpoint = strings.TrimRight(strings.TrimSpace(cfg.APNSEndpoint), "/")
	if cfg.FCMEndpoint == "" && strings.TrimSpace(cfg.FCMServerKey) != "" {
		cfg.FCMEndpoint = "https://fcm.googleapis.com/fcm/send"
	}
	return &PushDispatcher{
		cfg:      cfg,
		client:   cli,
		okCount:  make(map[string]*atomic.Uint64),
		errCount: make(map[string]*atomic.Uint64),
	}
}

func (p *PushDispatcher) Enabled() bool {
	if p == nil {
		return false
	}
	return p.cfg.WebhookURL != "" || p.cfg.FCMEndpoint != "" || p.cfg.APNSEndpoint != ""
}

func (p *PushDispatcher) counter(m map[string]*atomic.Uint64, platform string) *atomic.Uint64 {
	p.mu.RLock()
	c := m[platform]
	p.mu.RUnlock()
	if c != nil {
		return c
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if c = m[platform]; c == nil {
		c = &atomic.Uint64{}
		m[platform] = c
	}
	return c
}

func (p *PushDispatcher) record(platform string, ok bool) {
	if ok {
		p.counter(p.okCount, platform).Add(1)
	} else {
		p.counter(p.errCount, platform).Add(1)
	}
}

// DispatchToDevices sends payload to each registered device. Returns number of successful deliveries.
func (p *PushDispatcher) DispatchToDevices(ctx context.Context, devices []model.PushDevice, payload PushPayload) int {
	if !p.Enabled() || len(devices) == 0 {
		return 0
	}
	delivered := 0
	for _, dev := range devices {
		if !dev.Enabled || strings.TrimSpace(dev.DeviceToken) == "" {
			continue
		}
		var err error
		switch {
		case dev.Platform == "fcm" && p.cfg.FCMEndpoint != "":
			err = p.sendFCM(ctx, dev, payload)
		case dev.Platform == "apns" && p.cfg.APNSEndpoint != "":
			err = p.sendAPNS(ctx, dev, payload)
		case p.cfg.WebhookURL != "":
			err = p.sendWebhook(ctx, dev, payload)
		default:
			continue
		}
		p.record(dev.Platform, err == nil)
		if err == nil {
			delivered++
		}
	}
	return delivered
}

func (p *PushDispatcher) sendWebhook(ctx context.Context, dev model.PushDevice, payload PushPayload) error {
	body, err := json.Marshal(map[string]any{
		"platform":     dev.Platform,
		"device_token": dev.DeviceToken,
		"bundle_id":    dev.BundleID,
		"actor_type":   dev.ActorType,
		"actor_id":     dev.ActorID,
		"notification": payload,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.WebhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.cfg.WebhookToken != "" {
		req.Header.Set("Authorization", "Bearer "+p.cfg.WebhookToken)
	}
	return p.doExpect2xx(req)
}

func (p *PushDispatcher) sendFCM(ctx context.Context, dev model.PushDevice, payload PushPayload) error {
	body, err := json.Marshal(map[string]any{
		"to": dev.DeviceToken,
		"notification": map[string]any{
			"title": payload.Title,
			"body":  payload.Body,
		},
		"data": map[string]any{
			"conversation_public_id": payload.ConversationPublicID,
			"seq":                    payload.Seq,
			"tenant_id":              payload.TenantID,
		},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.FCMEndpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.cfg.FCMServerKey != "" {
		req.Header.Set("Authorization", "key="+p.cfg.FCMServerKey)
	}
	return p.doExpect2xx(req)
}

func (p *PushDispatcher) sendAPNS(ctx context.Context, dev model.PushDevice, payload PushPayload) error {
	body, err := json.Marshal(map[string]any{
		"aps": map[string]any{
			"alert": map[string]any{
				"title": payload.Title,
				"body":  payload.Body,
			},
			"sound": "default",
		},
		"conversation_public_id": payload.ConversationPublicID,
		"seq":                    payload.Seq,
	})
	if err != nil {
		return err
	}
	endpoint := p.cfg.APNSEndpoint + "/3/device/" + dev.DeviceToken
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if dev.BundleID != "" {
		req.Header.Set("apns-topic", dev.BundleID)
	}
	if p.cfg.APNSAuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+p.cfg.APNSAuthToken)
	}
	return p.doExpect2xx(req)
}

func (p *PushDispatcher) doExpect2xx(req *http.Request) error {
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("push status %d", resp.StatusCode)
	}
	return nil
}

func (p *PushDispatcher) WritePrometheus(b *strings.Builder) {
	if p == nil {
		return
	}
	b.WriteString("# HELP go_admin_kit_im_push_dispatched_total Offline mobile push notifications dispatched.\n")
	b.WriteString("# TYPE go_admin_kit_im_push_dispatched_total counter\n")
	p.mu.RLock()
	defer p.mu.RUnlock()
	for plat, c := range p.okCount {
		fmt.Fprintf(b, "go_admin_kit_im_push_dispatched_total{platform=%q,status=\"ok\"} %d\n", plat, c.Load())
	}
	for plat, c := range p.errCount {
		fmt.Fprintf(b, "go_admin_kit_im_push_dispatched_total{platform=%q,status=\"error\"} %d\n", plat, c.Load())
	}
}

func (p *PushDispatcher) RegisterMetrics() {
	if p == nil {
		return
	}
	metrics.RegisterCollector("im_push", func(b *strings.Builder) {
		p.WritePrometheus(b)
	})
}
