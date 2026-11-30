package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	localmodel "github.com/go-admin-kit/services/monitor/internal/model"
)

type stubNotifier struct {
	status string
	err    string
	called int
}

func (s *stubNotifier) NotifyContext(_ context.Context, _ *localmodel.MonitorAlertRule, _ *localmodel.MonitorAlertEvent) AlertNotification {
	s.called++
	return AlertNotification{Status: s.status, Error: s.err, NotifiedAt: time.Now().UTC()}
}

func alertEventFixture() *localmodel.MonitorAlertEvent {
	now := time.Now().UTC()
	ruleID := uint(7)
	return &localmodel.MonitorAlertEvent{
		ID:        11,
		RuleID:    &ruleID,
		RuleName:  "High CPU",
		Metric:    "system.cpu.used_percent",
		Severity:  "critical",
		Status:    AlertEventFiring,
		Value:     95,
		Threshold: 90,
		Message:   "cpu above threshold",
		CreatedAt: now,
	}
}

func TestMultiChannelNotifierFansOutToRuleChannels(t *testing.T) {
	email := &stubNotifier{status: AlertNotifySkipped}
	wecom := &stubNotifier{status: AlertNotifySent}
	notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{"email": email, "wecom": wecom}}

	rule := &localmodel.MonitorAlertRule{NotifyChannels: localmodel.NotifyChannelList{"wecom"}}
	result := notifier.NotifyContext(context.Background(), rule, alertEventFixture())

	if email.called != 0 || wecom.called != 1 {
		t.Fatalf("email called %d times, wecom %d; want 0 and 1", email.called, wecom.called)
	}
	if result.Status != AlertNotifySent {
		t.Fatalf("result = %#v, want sent", result)
	}
}

func TestMultiChannelNotifierEmptyChannelsUsesAll(t *testing.T) {
	email := &stubNotifier{status: AlertNotifySkipped}
	wecom := &stubNotifier{status: AlertNotifySent}
	notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{"email": email, "wecom": wecom}}

	result := notifier.NotifyContext(context.Background(), &localmodel.MonitorAlertRule{}, alertEventFixture())

	if email.called != 1 || wecom.called != 1 {
		t.Fatalf("email called %d, wecom %d; want both once", email.called, wecom.called)
	}
	if result.Status != AlertNotifySent {
		t.Fatalf("result = %#v, want sent when any channel delivers", result)
	}
}

func TestMultiChannelNotifierAggregates(t *testing.T) {
	t.Run("all skipped -> skipped", func(t *testing.T) {
		notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{
			"email": &stubNotifier{status: AlertNotifySkipped},
			"wecom": &stubNotifier{status: AlertNotifySkipped},
		}}
		result := notifier.NotifyContext(context.Background(), &localmodel.MonitorAlertRule{}, alertEventFixture())
		if result.Status != AlertNotifySkipped {
			t.Fatalf("result = %#v, want skipped", result)
		}
	})

	t.Run("failed wins over skipped", func(t *testing.T) {
		notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{
			"email": &stubNotifier{status: AlertNotifySkipped},
			"wecom": &stubNotifier{status: AlertNotifyFailed, err: "webhook 500"},
		}}
		result := notifier.NotifyContext(context.Background(), &localmodel.MonitorAlertRule{}, alertEventFixture())
		if result.Status != AlertNotifyFailed || result.Error == "" {
			t.Fatalf("result = %#v, want failed with error", result)
		}
	})

	t.Run("failed wins over sent", func(t *testing.T) {
		notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{
			"email": &stubNotifier{status: AlertNotifyFailed, err: "smtp down"},
			"wecom": &stubNotifier{status: AlertNotifySent},
		}}
		result := notifier.NotifyContext(context.Background(), &localmodel.MonitorAlertRule{}, alertEventFixture())
		if result.Status != AlertNotifyFailed || !strings.Contains(result.Error, "email: smtp down") {
			t.Fatalf("result = %#v, want failed with email error", result)
		}
	})
}

func TestMultiChannelNotifierRetriesOnlyFailedChannels(t *testing.T) {
	email := &stubNotifier{status: AlertNotifySent}
	webhook := &stubNotifier{status: AlertNotifyFailed, err: "HTTP 503"}
	notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{"email": email, "webhook": webhook}}
	rule := &localmodel.MonitorAlertRule{NotifyChannels: localmodel.NotifyChannelList{"email", "webhook", "email", "webhook"}}
	event := alertEventFixture()

	first := notifier.NotifyContext(context.Background(), rule, event)
	if first.Status != AlertNotifyFailed || !strings.Contains(first.Error, "webhook: HTTP 503") ||
		!reflect.DeepEqual(first.DeliveredChannels, []string{"email"}) {
		t.Fatalf("partial result = %#v, want failed with email delivered", first)
	}
	if email.called != 1 || webhook.called != 1 {
		t.Fatalf("first calls email=%d webhook=%d, want 1 each", email.called, webhook.called)
	}
	if len(event.DeliveredChannels) != 0 {
		t.Fatal("notifier mutated the event before persistence")
	}

	event.DeliveredChannels = localmodel.NotifyChannelList(first.DeliveredChannels)
	webhook.status, webhook.err = AlertNotifySent, ""
	second := notifier.NotifyContext(context.Background(), rule, event)
	if second.Status != AlertNotifySent || second.Error != "" ||
		!reflect.DeepEqual(second.DeliveredChannels, []string{"email", "webhook"}) {
		t.Fatalf("retry result = %#v, want both channels delivered", second)
	}
	if email.called != 1 || webhook.called != 2 {
		t.Fatalf("retry calls email=%d webhook=%d, want 1 and 2", email.called, webhook.called)
	}

	event.DeliveredChannels = localmodel.NotifyChannelList(second.DeliveredChannels)
	third := notifier.NotifyContext(context.Background(), rule, event)
	if third.Status != AlertNotifySent || third.Error != "" ||
		!reflect.DeepEqual(third.DeliveredChannels, second.DeliveredChannels) || email.called != 1 || webhook.called != 2 {
		t.Fatalf("completed event resent: result=%#v email=%d webhook=%d", third, email.called, webhook.called)
	}
}

func TestMultiChannelNotifierSelectionFailures(t *testing.T) {
	for _, tc := range []struct {
		name       string
		channels   localmodel.NotifyChannelList
		providers  map[string]AlertNotifier
		wantStatus string
		wantError  string
	}{
		{"unknown with successful channel", localmodel.NotifyChannelList{"email", "bogus"}, map[string]AlertNotifier{"email": &stubNotifier{status: AlertNotifySent}}, AlertNotifyFailed, "bogus"},
		{"missing explicit provider", localmodel.NotifyChannelList{"webhook"}, nil, AlertNotifyFailed, "webhook"},
		{"unconfigured explicit provider", localmodel.NotifyChannelList{"email", "webhook"}, map[string]AlertNotifier{"email": &stubNotifier{status: AlertNotifySent}, "webhook": &stubNotifier{status: AlertNotifySkipped}}, AlertNotifyFailed, "webhook"},
		{"failure without provider detail", localmodel.NotifyChannelList{"webhook"}, map[string]AlertNotifier{"webhook": &stubNotifier{status: AlertNotifyFailed}}, AlertNotifyFailed, "webhook"},
		{"all defaults unconfigured", nil, nil, AlertNotifySkipped, "not configured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notifier := &MultiChannelNotifier{channels: tc.providers}
			result := notifier.NotifyContext(context.Background(), &localmodel.MonitorAlertRule{NotifyChannels: tc.channels}, alertEventFixture())
			if result.Status != tc.wantStatus || !strings.Contains(result.Error, tc.wantError) {
				t.Fatalf("result = %#v, want %s and %q", result, tc.wantStatus, tc.wantError)
			}
		})
	}
}

func TestMultiChannelNotifierPreservesDeliveredOrder(t *testing.T) {
	event := alertEventFixture()
	event.DeliveredChannels = localmodel.NotifyChannelList{"wecom", "wecom", "email"}
	webhook := &stubNotifier{status: AlertNotifySent}
	notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{"webhook": webhook}}
	rule := &localmodel.MonitorAlertRule{NotifyChannels: localmodel.NotifyChannelList{"email", "webhook", "webhook"}}
	result := notifier.NotifyContext(context.Background(), rule, event)
	if result.Status != AlertNotifySent || !reflect.DeepEqual(result.DeliveredChannels, []string{"wecom", "email", "webhook"}) || webhook.called != 1 {
		t.Fatalf("result=%#v webhook calls=%d, want stable merged successes", result, webhook.called)
	}
}

func TestMultiChannelNotifierNilInputs(t *testing.T) {
	email := &stubNotifier{status: AlertNotifySent}
	notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{"email": email}}
	if result := notifier.NotifyContext(context.Background(), nil, alertEventFixture()); result.Status != AlertNotifySent {
		t.Fatalf("nil rule = %#v, want default channels", result)
	}
	if result := notifier.NotifyContext(context.Background(), nil, nil); result.Status != AlertNotifySkipped || email.called != 1 {
		t.Fatalf("nil event = %#v, email calls=%d; want skipped without sending", result, email.called)
	}
	var absent *MultiChannelNotifier
	if result := absent.NotifyContext(context.Background(), nil, alertEventFixture()); result.Status != AlertNotifySkipped {
		t.Fatalf("nil notifier = %#v, want skipped", result)
	}
}

type contextNotifierFunc func(context.Context, *localmodel.MonitorAlertRule, *localmodel.MonitorAlertEvent) AlertNotification

func (f contextNotifierFunc) NotifyContext(ctx context.Context, rule *localmodel.MonitorAlertRule, event *localmodel.MonitorAlertEvent) AlertNotification {
	return f(ctx, rule, event)
}

func TestMultiChannelNotifierKeepsCallerContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	notifier := &MultiChannelNotifier{channels: map[string]AlertNotifier{
		"email": contextNotifierFunc(func(got context.Context, _ *localmodel.MonitorAlertRule, _ *localmodel.MonitorAlertEvent) AlertNotification {
			if got != ctx || got.Err() != context.Canceled {
				t.Fatal("caller cancellation context was replaced")
			}
			return AlertNotification{Status: AlertNotifyFailed, Error: got.Err().Error()}
		}),
	}}
	result := notifier.NotifyContext(ctx, nil, alertEventFixture())
	if result.Status != AlertNotifyFailed || !strings.Contains(result.Error, context.Canceled.Error()) {
		t.Fatalf("result = %#v, want cancellation failure", result)
	}
}

func TestStationNotifier(t *testing.T) {
	var gotPath, gotToken string
	var gotPayload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotToken = r.Header.Get("X-Internal-Token")
		_ = json.NewDecoder(r.Body).Decode(&gotPayload)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	notifier := &StationNotifier{baseURL: server.URL, token: "secret-token", client: server.Client(), now: time.Now}
	result := notifier.NotifyContext(context.Background(), nil, alertEventFixture())

	if result.Status != AlertNotifySent {
		t.Fatalf("result = %#v, want sent", result)
	}
	if gotPath != "/api/v1/notify/internal/alerts" {
		t.Errorf("path = %q, want notify internal alerts", gotPath)
	}
	if gotToken != "secret-token" {
		t.Errorf("token = %q, want secret-token", gotToken)
	}
	alerts, ok := gotPayload["alerts"].([]any)
	if !ok || len(alerts) != 1 {
		t.Fatalf("payload alerts = %#v, want one alert", gotPayload["alerts"])
	}
}

func TestStationNotifierSkippedWhenUnconfigured(t *testing.T) {
	notifier := &StationNotifier{baseURL: "", token: "", client: http.DefaultClient, now: time.Now}
	result := notifier.NotifyContext(context.Background(), nil, alertEventFixture())
	if result.Status != AlertNotifySkipped {
		t.Fatalf("result = %#v, want skipped when unconfigured", result)
	}
}

func TestStationNotifierFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()

	notifier := &StationNotifier{baseURL: server.URL, token: "t", client: server.Client(), now: time.Now}
	result := notifier.NotifyContext(context.Background(), nil, alertEventFixture())
	if result.Status != AlertNotifyFailed {
		t.Fatalf("result = %#v, want failed on HTTP 502", result)
	}
}

func TestWeComNotifier(t *testing.T) {
	var gotPayload map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotPayload)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	notifier := &WeComNotifier{webhook: server.URL, client: server.Client(), now: time.Now}
	result := notifier.NotifyContext(context.Background(), nil, alertEventFixture())

	if result.Status != AlertNotifySent {
		t.Fatalf("result = %#v, want sent", result)
	}
	if gotPayload["msgtype"] != "markdown" {
		t.Fatalf("payload msgtype = %v, want markdown", gotPayload["msgtype"])
	}
}

func TestWeComNotifierSkippedWhenUnconfigured(t *testing.T) {
	notifier := &WeComNotifier{webhook: "", client: http.DefaultClient, now: time.Now}
	result := notifier.NotifyContext(context.Background(), nil, alertEventFixture())
	if result.Status != AlertNotifySkipped {
		t.Fatalf("result = %#v, want skipped", result)
	}
}

func TestRateSourceReportsPerSecondDelta(t *testing.T) {
	current := 1000.0
	raw := func(context.Context) (float64, error) { return current, nil }
	rs := &rateSource{raw: raw, prev: 1000, prevAt: time.Now().Add(-5 * time.Second), init: true}

	current = 1500 // 5s 内 +500 → ~100/s
	got, err := rs.value(context.Background())
	if err != nil {
		t.Fatalf("value error = %v", err)
	}
	if got < 90 || got > 110 {
		t.Fatalf("rate = %v, want ~100 (500 over 5s)", got)
	}

	// 计数回退（重启/重置）时记 0，不产生负速率
	current = 200
	got, err = rs.value(context.Background())
	if err != nil || got < 0 {
		t.Fatalf("after counter reset rate = %v err %v, want >= 0", got, err)
	}
}
