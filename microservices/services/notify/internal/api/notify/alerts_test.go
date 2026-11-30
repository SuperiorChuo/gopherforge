package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	notifyv1 "github.com/go-admin-kit/services/api/gen/notify/v1"
	"github.com/go-admin-kit/services/notify/internal/channel"
	"github.com/go-admin-kit/services/notify/internal/model"
	"github.com/go-admin-kit/services/notify/internal/store/notify"
	"gorm.io/gorm"
)

func newAlertsServer(t *testing.T) (*Server, *gin.Engine) {
	t.Helper()
	mockNoDiscovery(t)
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	st, err := store.NewWithDB(db, "inbox")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"contacts":{"1":{"email":"","phone":""}}}`))
	}))
	t.Cleanup(identity.Close)
	st.SetIdentity(identity.URL, "test-token")
	srv := &Server{Store: st, InternalToken: "tkn", AlertUserID: 1}
	r := gin.New()
	r.POST("/api/v1/notify/internal/alerts", srv.ReceiveAlerts)
	return srv, r
}

func postAlerts(r http.Handler, body, tokenHeader, bearer string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/notify/internal/alerts", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if tokenHeader != "" {
		req.Header.Set("X-Internal-Token", tokenHeader)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

const amPayload = `{"status":"firing","alerts":[{
  "status":"firing",
  "labels":{"alertname":"ServiceDown","severity":"critical","job":"go-admin-kit-services","service":"cc"},
  "annotations":{"summary":"cc-service target down"},
  "startsAt":"2026-07-23T10:00:00Z",
  "fingerprint":"abc123"}]}`

// Exercise both alert entry points through the durable outbox and the real HTTP
// voice adapter. Every address and contact is a loopback fixture; no call is placed.
func TestAlertVoiceDelivery(t *testing.T) {
	for _, entry := range []string{"HTTP", "gRPC"} {
		for _, channels := range []string{"voice", "inbox,voice"} {
			t.Run(entry+"/"+channels, func(t *testing.T) {
				srv, router := newAlertsServer(t)
				identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte(`{"contacts":{"1":{"email":"","phone":"+12025550123"}}}`))
				}))
				t.Cleanup(identity.Close)
				srv.Store.SetIdentity(identity.URL, "test-token")
				update := srv.Store.DB().Model(&model.Template{}).Where("tenant_id = ? AND code = ?", 1, "ops_alert").Updates(map[string]any{
					"channels": channels, "body_tpl": "{{status}}: {{alertname}}: {{summary}}",
				})
				if update.Error != nil || update.RowsAffected != 1 {
					t.Fatalf("configure ops_alert: rows=%d err=%v", update.RowsAffected, update.Error)
				}

				type voiceRequest struct {
					To      string `json:"to"`
					Text    string `json:"text"`
					RefType string `json:"ref_type"`
				}
				var mu sync.Mutex
				var received []voiceRequest
				sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodPost || r.URL.Path != "/api/v1/cc/internal/voice-notify" ||
						r.Header.Get("X-Internal-Token") != "fixture-voice-token" || r.Header.Get("X-Tenant-ID") != "1" {
						t.Errorf("unexpected voice request: %s %s headers=%v", r.Method, r.URL.Path, r.Header)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					var req voiceRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Errorf("decode voice body: %v", err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					mu.Lock()
					received = append(received, req)
					mu.Unlock()
					w.WriteHeader(http.StatusOK)
				}))
				t.Cleanup(sink.Close)
				voice := channel.NewCCVoice(sink.URL, "fixture-voice-token")
				voice.Client = sink.Client()
				srv.Outbox = NewOutbox(srv.Store, &channel.Dispatcher{Voice: voice}, OutboxOptions{Workers: 1, Timeout: time.Second})
				shutdown := func() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if err := srv.Outbox.Shutdown(ctx); err != nil {
						t.Errorf("outbox shutdown: %v", err)
					}
				}
				t.Cleanup(shutdown)

				send := func(status string, wantCreated, wantSkipped int) {
					t.Helper()
					body := strings.ReplaceAll(amPayload, `"status":"firing"`, `"status":"`+status+`"`)
					var created, skipped int
					if entry == "HTTP" {
						w := postAlerts(router, body, "tkn", "")
						var response struct {
							Data struct {
								Created int `json:"created"`
								Skipped int `json:"skipped"`
							} `json:"data"`
						}
						if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusOK {
							t.Fatalf("HTTP alert: code=%d body=%s err=%v", w.Code, w.Body.String(), err)
						}
						created, skipped = response.Data.Created, response.Data.Skipped
					} else {
						var payload amWebhook
						if err := json.Unmarshal([]byte(body), &payload); err != nil {
							t.Fatal(err)
						}
						a := payload.Alerts[0]
						response, err := NewNotifyGRPC(srv).InternalAlert(context.Background(), &notifyv1.InternalAlertRequest{
							Status: status, Alerts: []*notifyv1.InternalAlertItem{{Status: a.Status, Labels: a.Labels, Annotations: a.Annotations, StartsAt: a.StartsAt, Fingerprint: a.Fingerprint}},
						})
						if err != nil {
							t.Fatal(err)
						}
						created, skipped = int(response.Created), int(response.Skipped)
					}
					if created != wantCreated || skipped != wantSkipped {
						t.Fatalf("%s created=%d skipped=%d, want %d/%d", status, created, skipped, wantCreated, wantSkipped)
					}
				}
				for _, status := range []string{"firing", "resolved"} {
					send(status, 1, 0)
					// Existing Store.Send dedupe relies on an inbox Message. Pure voice
					// has no dedupe record; fixing that store contract is a separate task.
					if channels == "inbox,voice" {
						send(status, 0, 1)
					}
				}
				shutdown()
				mu.Lock()
				got := append([]voiceRequest(nil), received...)
				mu.Unlock()
				if len(got) != 2 {
					t.Fatalf("voice sink received %d requests, want firing + resolved (2)", len(got))
				}
				for i, status := range []string{"firing", "resolved"} {
					if got[i].To != "+12025550123" || got[i].RefType != "ops_alert" || got[i].Text != status+": ServiceDown: cc-service target down" {
						t.Fatalf("voice request[%d] = %#v", i, got[i])
					}
				}
				var delivered, pending int64
				if err := srv.Store.DB().Model(&model.DeliveryLog{}).Where("channel = ? AND status = ?", "voice", "queued").Count(&delivered).Error; err != nil {
					t.Fatal(err)
				}
				if err := srv.Store.DB().Model(&model.OutboxJob{}).Count(&pending).Error; err != nil {
					t.Fatal(err)
				}
				if delivered != 2 || pending != 0 {
					t.Fatalf("voice delivery logs=%d pending=%d, want 2/0", delivered, pending)
				}
				t.Logf("%s %s: loopback voice requests=%d, queued receipts=%d, pending=%d", entry, channels, len(got), delivered, pending)
			})
		}
	}
}

func TestReceiveAlertsAuthDualTrack(t *testing.T) {
	_, r := newAlertsServer(t)
	if w := postAlerts(r, amPayload, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("no auth: %d, want 401", w.Code)
	}
	if w := postAlerts(r, amPayload, "wrong", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad token: %d, want 401", w.Code)
	}
	if w := postAlerts(r, amPayload, "", "tkn"); w.Code != http.StatusOK {
		t.Fatalf("bearer auth: %d body=%s", w.Code, w.Body.String())
	}
}

func TestReceiveAlertsCreatesInboxAndDedupes(t *testing.T) {
	srv, r := newAlertsServer(t)

	if w := postAlerts(r, amPayload, "tkn", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"created":1`) {
		t.Fatalf("first post: %d body=%s", w.Code, w.Body.String())
	}
	// Alertmanager repeat_interval 重复推送：同 fingerprint+status+startsAt 去重。
	if w := postAlerts(r, amPayload, "tkn", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"skipped":1`) {
		t.Fatalf("repeat post: %d body=%s", w.Code, w.Body.String())
	}
	// 恢复是新 ref，单独通知。
	resolved := strings.ReplaceAll(amPayload, `"status":"firing"`, `"status":"resolved"`)
	if w := postAlerts(r, resolved, "tkn", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"created":1`) {
		t.Fatalf("resolved post: %d body=%s", w.Code, w.Body.String())
	}

	var msgs []model.Message
	srv.Store.DB().Order("id ASC").Find(&msgs)
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want 2 (firing + resolved)", len(msgs))
	}
	if msgs[0].TemplateCode != "ops_alert" || msgs[1].TemplateCode != "ops_alert" {
		t.Fatalf("template codes = %q/%q, want ops_alert", msgs[0].TemplateCode, msgs[1].TemplateCode)
	}
	if !strings.Contains(msgs[0].Title, "告警") || !strings.Contains(msgs[0].Title, "ServiceDown") {
		t.Fatalf("firing title = %q", msgs[0].Title)
	}
	// 正文走 ops_alert 模板（summary 字段；Alertmanager 载荷普遍只带 summary 不带 description）。
	if !strings.Contains(msgs[0].Content, "cc-service target down") {
		t.Fatalf("firing content = %q, want summary detail", msgs[0].Content)
	}
	if !strings.Contains(msgs[1].Title, "ServiceDown") {
		t.Fatalf("resolved title = %q", msgs[1].Title)
	}
}
