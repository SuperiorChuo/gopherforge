package channel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

func TestBuildMultipartMIMEIncludesHTMLAndPlain(t *testing.T) {
	raw := string(buildMultipartMIME("GopherForge <no-reply@example.com>", "alice@example.com", "工单告警", "Line1\nLine2", buildHTMLBody("工单告警", "Line1\nLine2", "https://example.com/ticket/1")))
	for _, want := range []string{
		"multipart/alternative",
		"Content-Type: text/plain; charset=UTF-8",
		"Content-Type: text/html; charset=UTF-8",
		"=?UTF-8?B?",
		"https://example.com/ticket/1",
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("MIME output missing %q:\n%s", want, raw)
		}
	}
}

func TestDynamicWebhookSenderDeliversFormattedProviders(t *testing.T) {
	received := map[string]map[string]any{}
	var webhookSig string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ch := strings.TrimPrefix(r.URL.Path, "/")
		body, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		received[ch] = m
		if ch == "webhook" {
			webhookSig = r.Header.Get("X-GopherForge-Signature")
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	cfg := WebhookBotConfigs{
		Feishu:   WebhookChannelConfig{Enabled: true, URL: srv.URL + "/feishu", Secret: "sec-f"},
		WeCom:    WebhookChannelConfig{Enabled: true, URL: srv.URL + "/wecom"},
		DingTalk: WebhookChannelConfig{Enabled: true, URL: srv.URL + "/dingtalk", Secret: "sec-d"},
		Slack:    WebhookChannelConfig{Enabled: true, URL: srv.URL + "/slack"},
		Webhook:  WebhookChannelConfig{Enabled: true, URL: srv.URL + "/webhook", Secret: "sec-w"},
	}

	sender := NewDynamicWebhookSender(
		func(context.Context) WebhookBotConfigs { return cfg },
		webhookx.Policy{AllowHTTP: true, AllowPrivate: true},
	)
	disp := &Dispatcher{Webhooks: sender}
	results := disp.DeliverExternal(context.Background(), WebhookChannelNames, Contact{}, Payload{
		TenantID:     1,
		TemplateCode: "ops_alert",
		Title:        "CPU High",
		Content:      "node-1 cpu 95%",
		Link:         "https://ops.example.com/alerts",
	})

	if len(results) != len(WebhookChannelNames) {
		t.Fatalf("expected %d results, got %d", len(WebhookChannelNames), len(results))
	}
	for _, r := range results {
		if r.Status != "sent" {
			t.Fatalf("channel %s status = %q detail = %q, want sent", r.Channel, r.Status, r.Detail)
		}
	}
	if received["feishu"]["msg_type"] != "interactive" || received["feishu"]["sign"] == "" {
		t.Fatalf("unexpected feishu payload: %+v", received["feishu"])
	}
	if received["wecom"]["msgtype"] != "markdown" {
		t.Fatalf("unexpected wecom payload: %+v", received["wecom"])
	}
	if received["dingtalk"]["msgtype"] != "markdown" {
		t.Fatalf("unexpected dingtalk payload: %+v", received["dingtalk"])
	}
	if received["slack"]["text"] == nil {
		t.Fatalf("unexpected slack payload: %+v", received["slack"])
	}
	if !strings.HasPrefix(webhookSig, "v1=") {
		t.Fatalf("expected signed generic webhook header, got %q", webhookSig)
	}
}

func TestDynamicWebhookSenderRejectsPrivateIPUnderStrictPolicy(t *testing.T) {
	sender := NewDynamicWebhookSender(
		func(context.Context) WebhookBotConfigs {
			return WebhookBotConfigs{
				Webhook: WebhookChannelConfig{Enabled: true, URL: "http://127.0.0.1:18080/hook"},
			}
		},
		webhookx.Policy{}, // strict production policy
	)
	if _, err := sender.Send(context.Background(), "webhook", Payload{Title: "x"}); err == nil {
		t.Fatal("expected SSRF policy rejection for loopback HTTP URL")
	}
}
