package channel

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type smsProbe struct {
	enabled bool
	name    string
	err     error
	calls   int
	phone   string
	payload Payload
}

func (s *smsProbe) Enabled() bool { return s.enabled }
func (s *smsProbe) Name() string  { return s.name }
func (s *smsProbe) Send(ctx context.Context, phone string, p Payload) error {
	s.calls++
	s.phone = phone
	s.payload = p
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.err
}

func TestDispatcherSMSOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, status                     string
		enabled, phone, called, canceled bool
		err                              error
	}{
		{"disabled", "skipped", false, true, false, false, nil},
		{"missing phone", "skipped", true, false, false, false, nil},
		{"system", "sent", true, true, true, false, nil},
		{"failure", "failed", true, true, true, false, errors.New("provider rejected")},
		{"stub", "stub", true, true, true, false, nil},
		{"canceled", "failed", true, true, true, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender := &smsProbe{enabled: tc.enabled, name: tc.name, err: tc.err}
			contact := Contact{Phone: "  "}
			if tc.phone {
				contact.Phone = " 13800000002 "
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			p := Payload{TenantID: 2, TemplateCode: "sms.contract", Params: map[string]string{"name": "alice"}, Title: "hello"}
			got := (&Dispatcher{SMS: sender}).DeliverExternal(ctx, []string{"inbox", "sms"}, contact, p)
			if len(got) != 1 || got[0].Channel != "sms" || got[0].Status != tc.status || (sender.calls == 1) != tc.called {
				t.Fatalf("result=%+v calls=%d", got, sender.calls)
			}
			if tc.called && (sender.phone != "13800000002" || sender.payload.TenantID != 2 || sender.payload.TemplateCode != p.TemplateCode || sender.payload.Params["name"] != "alice" || got[0].Target != sender.phone) {
				t.Fatalf("payload/contact changed: %+v %+v", sender, got)
			}
			if tc.status == "stub" && !strings.Contains(got[0].Detail, "未真实投递") {
				t.Fatalf("stub claims delivery: %+v", got)
			}
			if tc.err != nil && got[0].Detail != tc.err.Error() {
				t.Fatalf("hidden provider failure: %+v", got)
			}
		})
	}
	if got := (&Dispatcher{}).DeliverExternal(context.Background(), []string{"sms"}, Contact{}, Payload{}); len(got) != 1 || got[0].Status != "skipped" {
		t.Fatalf("nil provider=%+v", got)
	}
}

func TestSystemSMSRejectsHTTPAndEnvelopeFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		httpStatus int
	}{
		{"http", `{"code":200,"data":{"status":"success"}}`, 503},
		{"envelope", `{"code":500,"message":"rejected","data":{"status":"success"}}`, 200},
		{"missing code", `{"data":{"status":"success"}}`, 200},
		{"business", `{"code":200,"data":{"status":"failure","error":"provider rejected"}}`, 200},
		{"missing status", `{"code":200,"data":{}}`, 200},
		{"malformed", `{broken`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.httpStatus)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			if err := NewSystemSMS(srv.URL, "test-token", srv.Client()).Send(context.Background(), "13800000002", Payload{TenantID: 2, TemplateCode: "sms.contract"}); err == nil {
				t.Fatalf("failure reported success: %s", tc.body)
			}
		})
	}
}

func TestSystemSMSValidationAndCancellationDoNotCallProvider(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"code":200,"data":{"status":"success"}}`))
	}))
	defer srv.Close()
	sender := NewSystemSMS(srv.URL, "test-token", srv.Client())
	for _, tc := range []struct {
		phone string
		p     Payload
	}{{" ", Payload{TenantID: 2, TemplateCode: "sms.contract"}}, {"13800000002", Payload{TemplateCode: "sms.contract"}}, {"13800000002", Payload{TenantID: 2}}} {
		if err := sender.Send(context.Background(), tc.phone, tc.p); err == nil {
			t.Fatal("invalid payload accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sender.Send(ctx, "13800000002", Payload{TenantID: 2, TemplateCode: "sms.contract"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled send=%v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("invalid requests reached provider: %d", calls.Load())
	}
	if err := NewSystemSMS("", "", nil).Send(context.Background(), "13800000002", Payload{}); err == nil {
		t.Fatal("disabled sender succeeded")
	}
}
