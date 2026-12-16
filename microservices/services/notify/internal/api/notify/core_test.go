package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/notify/internal/channel"
	"github.com/go-admin-kit/services/notify/internal/model"
	"gorm.io/gorm"
)

// Keep tests on loopback even if the developer environment configures Consul.
func mockNoDiscovery(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	t.Setenv("CONSUL_HTTP_ADDR", srv.URL)
}

func coreServer(t *testing.T) (*Server, *gin.Engine) {
	t.Helper()
	srv, _ := newInternalSendServer(t)
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tenant uint64   `json:"tenant_id"`
			IDs    []uint64 `json:"ids"`
		}
		if r.URL.Path != "/api/v1/internal/users/contacts" || r.Header.Get("X-Internal-Token") != "test-token" || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		contacts := map[string]any{}
		for _, id := range req.IDs {
			if (req.Tenant == 1 && id == 10) || (req.Tenant == 2 && id == 20) {
				contacts[strconv.FormatUint(id, 10)] = map[string]string{"email": "test@example.invalid", "phone": "13800000002"}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"contacts": contacts})
	}))
	t.Cleanup(identity.Close)
	srv.Store.SetIdentity(identity.URL, "test-token")
	r := gin.New()
	srv.RegisterRoutes(r)
	return srv, r
}

func userRequest(t *testing.T, r http.Handler, method, path, body string, user, tenant uint64, perm string, want int, platformAdmin ...bool) json.RawMessage {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if user > 0 {
		req.Header.Set("X-Auth-User-ID", fmt.Sprint(user))
		req.Header.Set("X-Auth-Tenant-ID", fmt.Sprint(tenant))
	}
	req.Header.Set("X-Auth-Permissions", perm)
	if len(platformAdmin) > 0 && platformAdmin[0] {
		req.Header.Set("X-Auth-Platform-Admin", "1")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var envelope struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil || w.Code != want || envelope.Code != want {
		t.Fatalf("%s %s: HTTP=%d body=%s want=%d err=%v", method, path, w.Code, w.Body.String(), want, err)
	}
	return envelope.Data
}

func apiTemplate(t *testing.T, srv *Server, tenant uint64, code, channels string) model.Template {
	t.Helper()
	tpl := model.Template{TenantID: tenant, Code: code, TitleTpl: "hello {{name}}", BodyTpl: "body {{name}}", LinkTpl: "/{{name}}", Channels: channels, Enabled: true}
	if err := srv.Store.DB().Create(&tpl).Error; err != nil {
		t.Fatal(err)
	}
	return tpl
}

func TestTemplateRoutesEnforceOwnershipAndPermission(t *testing.T) {
	srv, r := coreServer(t)
	global := apiTemplate(t, srv, 1, "route.global", "inbox")
	own := apiTemplate(t, srv, 2, "route.own", "inbox")
	other := apiTemplate(t, srv, 3, "route.other", "inbox")
	path := "/api/v1/notify/templates/" + fmt.Sprint(own.ID)
	userRequest(t, r, "GET", path, "", 0, 0, "", 401)
	userRequest(t, r, "GET", path, "", 20, 2, "", 403)
	userRequest(t, r, "PUT", path, `{}`, 20, 2, "notify:template:read", 403)
	userRequest(t, r, "GET", path, "", 20, 2, "notify:template:read", 200)
	userRequest(t, r, "PUT", path, `{"title_tpl":"changed","channels":"inbox,sms"}`, 20, 2, "notify:template:write", 200)
	var got model.Template
	if err := srv.Store.DB().First(&got, own.ID).Error; err != nil || got.TitleTpl != "changed" || got.BodyTpl != own.BodyTpl || got.Channels != "inbox,sms" {
		t.Fatalf("template update: %+v %v", got, err)
	}
	for _, id := range []uint64{global.ID, other.ID} {
		userRequest(t, r, "PUT", "/api/v1/notify/templates/"+fmt.Sprint(id), `{"title_tpl":"stolen"}`, 20, 2, "notify:template:write", 404)
	}
	userRequest(t, r, "GET", "/api/v1/notify/templates/"+fmt.Sprint(global.ID), "", 20, 2, "notify:template:read", 200)
	userRequest(t, r, "GET", "/api/v1/notify/templates/"+fmt.Sprint(other.ID), "", 20, 2, "notify:template:read", 404)
	for _, tc := range []struct{ suffix, body string }{{"bad", `{}`}, {fmt.Sprint(own.ID), `{broken`}, {fmt.Sprint(own.ID), `{"body_tpl":" "}`}} {
		userRequest(t, r, "PUT", "/api/v1/notify/templates/"+tc.suffix, tc.body, 20, 2, "notify:template:write", 400)
	}
	preview := userRequest(t, r, "POST", path+"/preview", `{"vars":{"name":"rendered"}}`, 20, 2, "notify:template:write", 200)
	if !strings.Contains(string(preview), `"content":"body rendered"`) {
		t.Fatalf("preview: %s", preview)
	}
}

func TestTemplateTestSendPreservesSMSContractAndLogs(t *testing.T) {
	for _, status := range []string{"success", "failure"} {
		t.Run(status, func(t *testing.T) {
			srv, r := coreServer(t)
			tpl := apiTemplate(t, srv, 2, "sms.smoke", "inbox,sms")
			requests := make(chan map[string]any, 1)
			system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var payload map[string]any
				if req.Header.Get("X-Internal-Token") != "sms-test-token" || json.NewDecoder(req.Body).Decode(&payload) != nil {
					w.WriteHeader(400)
					return
				}
				requests <- payload
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": map[string]any{"status": status, "error": "provider rejected"}})
			}))
			t.Cleanup(system.Close)
			srv.Dispatcher = &channel.Dispatcher{SMS: channel.NewSystemSMS(system.URL, "sms-test-token", system.Client())}
			data := userRequest(t, r, "POST", fmt.Sprintf("/api/v1/notify/templates/%d/test-send", tpl.ID), `{"user_id":10,"vars":{"name":"alice"}}`, 20, 2, "notify:template:write", 200)
			select {
			case payload := <-requests:
				params, _ := payload["params"].(map[string]any)
				if payload["tenant_id"] != float64(2) || payload["template_code"] != tpl.Code || payload["mobile"] != "13800000002" || params["name"] != "alice" {
					t.Fatalf("SMS contract: %#v", payload)
				}
			default:
				t.Fatalf("SMS was never called: %s", data)
			}
			want := "sent"
			if status == "failure" {
				want = "failed"
			}
			var result struct {
				Message   model.Message    `json:"message"`
				Delivered []channel.Result `json:"delivered"`
			}
			if err := json.Unmarshal(data, &result); err != nil || result.Message.ID == 0 || result.Message.TenantID != 2 || result.Message.UserID != 20 || result.Message.Title != "hello alice" || len(result.Delivered) != 1 || result.Delivered[0].Status != want {
				t.Fatalf("test send result: %s err=%v", data, err)
			}
			logs, err := srv.Store.ListDeliveryLogs(2, 20, 20)
			if err != nil || len(logs) != 1 || logs[0].MessageID != result.Message.ID || logs[0].TemplateCode != tpl.Code || logs[0].Status != want || logs[0].RefType != "template_test" || logs[0].RefID == "" {
				t.Fatalf("SMS logs: %+v %v", logs, err)
			}
		})
	}
}

func TestInternalSendVoiceOnlyAndUnavailableQueue(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		t.Run(fmt.Sprint(unavailable), func(t *testing.T) {
			srv, r := coreServer(t)
			// No voice provider: a real queued job must produce a truthful skipped log.
			srv.Dispatcher = &channel.Dispatcher{}
			if !unavailable {
				srv.Outbox = NewOutbox(srv.Store, srv.Dispatcher, OutboxOptions{Workers: 1, QueueSize: 8})
				t.Cleanup(func() {
					ctx, cancel := context.WithTimeout(context.Background(), time.Second)
					defer cancel()
					if err := srv.Outbox.Shutdown(ctx); err != nil {
						t.Error(err)
					}
				})
			}
			w := postInternalSend(r, `{"tenant_id":2,"user_ids":[20,10],"title":"voice only","channels":["voice"],"ref_type":"voice_test","ref_id":"1"}`)
			var result struct {
				Code int                                              `json:"code"`
				Data struct{ Created, Rejected, Queued, Dropped int } `json:"data"`
			}
			wantQ, wantD := 1, 0
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || result.Code != 200 || result.Data.Created != 1 || result.Data.Rejected != 1 || result.Data.Queued != wantQ || result.Data.Dropped != wantD {
				t.Fatalf("voice result=%s err=%v", w.Body.String(), err)
			}
			if unavailable {
				var jobs int64
				if err := srv.Store.DB().Model(&model.OutboxJob{}).Where("ref_id = ?", "1").Count(&jobs).Error; err != nil || jobs != 1 {
					t.Fatalf("persist without running worker: jobs=%d err=%v", jobs, err)
				}
			}
			if !unavailable {
				if err := srv.Outbox.Shutdown(context.Background()); err != nil {
					t.Fatal(err)
				}
				logs, err := srv.Store.ListDeliveryLogs(2, 20, 20)
				if err != nil || len(logs) != 1 || logs[0].Channel != "voice" || logs[0].Status != "skipped" || logs[0].MessageID != 0 || logs[0].RefID != "1" {
					t.Fatalf("voice logs=%+v err=%v", logs, err)
				}
			}
		})
	}
}

func TestInternalSendIdentityFailureIsUnavailable(t *testing.T) {
	srv, r := coreServer(t)
	tpl := apiTemplate(t, srv, 2, "identity.failure", "inbox")
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer identity.Close()
	srv.Store.SetIdentity(identity.URL, "test-token")
	w := postInternalSend(r, `{"tenant_id":2,"user_id":20,"title":"must not send"}`)
	var result struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 503 || result.Code != 503 {
		t.Fatalf("unavailable identity hidden: %d %s %v", w.Code, w.Body.String(), err)
	}
	userRequest(t, r, "POST", fmt.Sprintf("/api/v1/notify/templates/%d/test-send", tpl.ID), `{}`, 20, 2, "notify:template:write", 503)
	var count int64
	if err := srv.Store.DB().Model(&model.Message{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("unverified messages=%d %v", count, err)
	}
}

func TestSendStorageFailuresAreServerErrors(t *testing.T) {
	for _, endpoint := range []string{"internal", "test-send"} {
		for _, stage := range []string{"template", "dedupe", "write"} {
			t.Run(endpoint+"/"+stage, func(t *testing.T) {
				srv, r := coreServer(t)
				tpl := apiTemplate(t, srv, 2, "storage.failure", "inbox,sms")
				srv.Outbox = NewOutbox(srv.Store, &channel.Dispatcher{}, OutboxOptions{Workers: 1, QueueSize: 4})
				t.Cleanup(func() {
					if err := srv.Outbox.Shutdown(context.Background()); err != nil {
						t.Error(err)
					}
				})
				queries := 0
				inject := func(tx *gorm.DB) {
					if stage == "template" && tx.Statement.Table == "notify_templates" {
						queries++
						if endpoint == "test-send" && queries == 1 {
							return
						}
						tx.AddError(errors.New("injected template read failure"))
					}
					if stage == "dedupe" && tx.Statement.Table == "notify_messages" {
						tx.AddError(errors.New("injected dedupe read failure"))
					}
				}
				if err := srv.Store.DB().Callback().Query().Before("gorm:query").Register("test:storage_failure", inject); err != nil {
					t.Fatal(err)
				}
				if err := srv.Store.DB().Callback().Create().Before("gorm:create").Register("test:write_failure", func(tx *gorm.DB) {
					if stage == "write" && tx.Statement.Table == "notify_messages" {
						tx.AddError(errors.New("injected write failure"))
					}
				}); err != nil {
					t.Fatal(err)
				}
				if endpoint == "internal" {
					w := postInternalSend(r, `{"tenant_id":2,"user_id":20,"template_code":"storage.failure","ref_type":"test","ref_id":"error"}`)
					var response struct {
						Code int `json:"code"`
					}
					if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 503 || response.Code != 503 {
						t.Errorf("storage failure classified as client error: %d %s err=%v", w.Code, w.Body.String(), err)
					}
				} else {
					userRequest(t, r, "POST", fmt.Sprintf("/api/v1/notify/templates/%d/test-send", tpl.ID), `{}`, 20, 2, "notify:template:write", 503)
				}
				if err := srv.Store.DB().Callback().Query().Remove("test:storage_failure"); err != nil {
					t.Fatal(err)
				}
				var count int64
				if err := srv.Store.DB().Model(&model.Message{}).Count(&count).Error; err != nil || count != 0 || srv.Outbox.enqueued.Load() != 0 {
					t.Fatalf("failed storage accepted messages=%d queued=%d err=%v", count, srv.Outbox.enqueued.Load(), err)
				}
			})
		}
	}
}

func TestInvalidAndDisabledSendRemainClientErrors(t *testing.T) {
	srv, r := coreServer(t)
	tpl := apiTemplate(t, srv, 2, "disabled", "inbox")
	if err := srv.Store.DB().Model(&tpl).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"tenant_id":2,"user_id":20}`, `{"tenant_id":2,"user_id":20,"template_code":"disabled","title":"bypass"}`} {
		w := postInternalSend(r, body)
		if w.Code != 400 {
			t.Fatalf("client error reclassified: %d %s", w.Code, w.Body.String())
		}
	}
	userRequest(t, r, "POST", fmt.Sprintf("/api/v1/notify/templates/%d/test-send", tpl.ID), `{}`, 20, 2, "notify:template:write", 400)
}

func TestExternalSMSFailureIsQueuedThenLoggedAndSelfScoped(t *testing.T) {
	srv, r := coreServer(t)
	tpl := apiTemplate(t, srv, 2, "sms.async", "sms")
	payloads := make(chan map[string]any, 1)
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var payload map[string]any
		if req.Header.Get("X-Internal-Token") != "sms-test-token" || json.NewDecoder(req.Body).Decode(&payload) != nil {
			w.WriteHeader(400)
			return
		}
		payloads <- payload
		_, _ = w.Write([]byte(`{"code":200,"data":{"status":"failure","error":"provider rejected"}}`))
	}))
	defer system.Close()
	srv.Dispatcher = &channel.Dispatcher{SMS: channel.NewSystemSMS(system.URL, "sms-test-token", system.Client())}
	srv.Outbox = NewOutbox(srv.Store, srv.Dispatcher, OutboxOptions{Workers: 1, QueueSize: 4})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := srv.Outbox.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	w := postInternalSend(r, `{"tenant_id":2,"user_ids":[20,10],"template_code":"sms.async","vars":{"name":"alice"},"ref_type":"ticket","ref_id":"event-1"}`)
	var response struct {
		Code int `json:"code"`
		Data struct {
			Created, Rejected, Queued, Dropped int
			Delivered                          []channel.Result
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || response.Code != 200 || response.Data.Created != 1 || response.Data.Rejected != 1 || response.Data.Queued != 1 || response.Data.Dropped != 0 || len(response.Data.Delivered) != 0 {
		t.Fatalf("accepted is not sent: %s %v", w.Body.String(), err)
	}
	if err := srv.Outbox.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-payloads:
		params, _ := payload["params"].(map[string]any)
		if payload["tenant_id"] != float64(2) || payload["template_code"] != tpl.Code || params["name"] != "alice" {
			t.Fatalf("async SMS contract=%#v", payload)
		}
	default:
		t.Fatal("SMS was not attempted")
	}
	logs, err := srv.Store.ListDeliveryLogs(2, 20, 20)
	if err != nil || len(logs) != 1 || logs[0].Status != "failed" || logs[0].MessageID != 0 || logs[0].RefID != "event-1" || !strings.Contains(logs[0].Detail, "provider rejected") {
		t.Fatalf("async failure logs=%+v %v", logs, err)
	}
	// Add another user's and another tenant's entries to test the HTTP log boundary.
	srv.Store.SaveDeliveryLogs(2, 10, 0, "other", "test", "other", []channel.Result{{Channel: "email", Status: "sent"}})
	srv.Store.SaveDeliveryLogs(1, 20, 0, "other", "test", "other", []channel.Result{{Channel: "email", Status: "sent"}})
	data := userRequest(t, r, "GET", "/api/v1/notify/deliveries", "", 20, 2, "", 200)
	var listed struct {
		List []model.DeliveryLog `json:"list"`
	}
	if err := json.Unmarshal(data, &listed); err != nil || len(listed.List) != 1 || listed.List[0].ID != logs[0].ID {
		t.Fatalf("self deliveries=%s %v", data, err)
	}
	data = userRequest(t, r, "GET", "/api/v1/notify/deliveries/all?channel=sms&status=failed&keyword=sms.async", "", 20, 2, "*", 200, true)
	var all struct {
		List  []model.DeliveryLog `json:"list"`
		Total int                 `json:"total"`
	}
	if err := json.Unmarshal(data, &all); err != nil || all.Total != 1 || len(all.List) != 1 || all.List[0].ID != logs[0].ID {
		t.Fatalf("admin deliveries=%s %v", data, err)
	}
}

type scriptedExternalSender struct {
	send func(context.Context, string, channel.Payload) error
}

func (*scriptedExternalSender) Enabled() bool { return true }
func (*scriptedExternalSender) Name() string  { return "test-local" }
func (s *scriptedExternalSender) Send(ctx context.Context, target string, p channel.Payload) error {
	return s.send(ctx, target, p)
}

func TestTemplateMixedChannelOutcomesContinueAfterFailure(t *testing.T) {
	for _, emailFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("email_failure_%v", emailFails), func(t *testing.T) {
			srv, r := coreServer(t)
			tpl := apiTemplate(t, srv, 2, "mixed.channels", "inbox,email,sms,voice")
			calls := map[string]int{}
			sender := func(name string, fail bool) *scriptedExternalSender {
				return &scriptedExternalSender{send: func(_ context.Context, target string, p channel.Payload) error {
					calls[name]++
					wantTarget := "13800000002"
					if name == "email" {
						wantTarget = "test@example.invalid"
					}
					if target != wantTarget || p.TenantID != 2 || p.TemplateCode != tpl.Code || p.Params["name"] != "alice" || p.Title != "hello alice" {
						t.Errorf("%s payload target=%s p=%+v", name, target, p)
					}
					if fail {
						return fmt.Errorf("%s rejected", name)
					}
					return nil
				}}
			}
			srv.Dispatcher = &channel.Dispatcher{Email: sender("email", emailFails), SMS: sender("sms", true), Voice: sender("voice", false)}
			data := userRequest(t, r, "POST", fmt.Sprintf("/api/v1/notify/templates/%d/test-send", tpl.ID), `{"vars":{"name":"alice"}}`, 20, 2, "notify:template:write", 200)
			var response struct {
				Delivered []channel.Result `json:"delivered"`
				Message   *model.Message   `json:"message"`
			}
			if err := json.Unmarshal(data, &response); err != nil || response.Message == nil || response.Message.ID == 0 || len(response.Delivered) != 3 {
				t.Fatalf("mixed response=%s %v", data, err)
			}
			want := map[string]string{"email": "sent", "sms": "failed", "voice": "queued"}
			if emailFails {
				want["email"] = "failed"
			}
			for _, result := range response.Delivered {
				if want[result.Channel] != result.Status || calls[result.Channel] != 1 {
					t.Errorf("partial outcome=%+v calls=%v", result, calls)
				}
			}
			logs, err := srv.Store.ListDeliveryLogs(2, 20, 20)
			if err != nil || len(logs) != 3 {
				t.Fatalf("mixed logs=%+v %v", logs, err)
			}
			for _, log := range logs {
				if log.Status != want[log.Channel] || log.MessageID != response.Message.ID || log.TemplateCode != tpl.Code {
					t.Errorf("mixed log=%+v", log)
				}
			}
		})
	}
}

func TestInboxRoutesAreSelfScoped(t *testing.T) {
	srv, r := coreServer(t)
	msgs := []model.Message{{TenantID: 2, UserID: 20, Title: "own"}, {TenantID: 2, UserID: 10, Title: "other user"}, {TenantID: 1, UserID: 20, Title: "other tenant"}}
	if err := srv.Store.DB().Create(&msgs).Error; err != nil {
		t.Fatal(err)
	}
	userRequest(t, r, "GET", "/api/v1/notify/messages", "", 0, 0, "", 401)
	data := userRequest(t, r, "GET", "/api/v1/notify/messages?unread=1", "", 20, 2, "", 200)
	var list struct {
		List  []model.Message `json:"list"`
		Total int             `json:"total"`
	}
	if err := json.Unmarshal(data, &list); err != nil || list.Total != 1 || len(list.List) != 1 || list.List[0].ID != msgs[0].ID {
		t.Fatalf("inbox=%s err=%v", data, err)
	}
	for _, msg := range msgs {
		userRequest(t, r, "POST", fmt.Sprintf("/api/v1/notify/messages/%d/read", msg.ID), "", 20, 2, "", 200)
	}
	for i, msg := range msgs {
		var got model.Message
		if err := srv.Store.DB().First(&got, msg.ID).Error; err != nil || (got.ReadAt != nil) != (i == 0) {
			t.Fatalf("read scope: %+v %v", got, err)
		}
	}
	userRequest(t, r, "POST", "/api/v1/notify/messages/0/read", "", 20, 2, "", 400)
	data = userRequest(t, r, "GET", "/api/v1/notify/messages/unread-count", "", 20, 2, "", 200)
	if !strings.Contains(string(data), `"count":0`) {
		t.Fatalf("count=%s", data)
	}
	userRequest(t, r, "POST", "/api/v1/notify/messages/read-all", "", 20, 2, "", 200)
	userRequest(t, r, "GET", "/api/v1/notify/deliveries/all", "", 20, 2, "notify:template:read", 403)
}
