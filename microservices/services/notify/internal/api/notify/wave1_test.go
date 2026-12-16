package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/notify/internal/model"
	"github.com/go-admin-kit/services/notify/internal/store/notify"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

func TestTemplateCRUDAutoSeedAndOutboxDLQReplay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	st, err := store.NewWithDB(db, "inbox")
	if err != nil {
		t.Fatalf("store: %v", err)
	}

	// 1. Auto-seed default templates for new tenant 2 on ListTemplates.
	list, err := st.ListTemplates(2)
	if err != nil || len(list) == 0 {
		t.Fatalf("expected auto-seeded templates for tenant 2, got len=%d err=%v", len(list), err)
	}
	for _, tpl := range list {
		if tpl.TenantID != 2 {
			t.Fatalf("expected tenant_id=2, got %d", tpl.TenantID)
		}
	}

	srv := &Server{Store: st}
	r := gin.New()
	srv.RegisterRoutes(r)

	authHeaders := func(req *http.Request) {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(gatewayauth.HeaderUserID, "1")
		req.Header.Set(gatewayauth.HeaderUsername, "admin")
		req.Header.Set(gatewayauth.HeaderTenantID, "2")
		req.Header.Set(gatewayauth.HeaderPlatformAdmin, "1")
		req.Header.Set(gatewayauth.HeaderPermissions, "notify:template:read,notify:template:write")
	}

	// 2. Create custom template with Feishu + Slack channels.
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/notify/templates",
		bytes.NewBufferString(`{"code":"custom.deploy","title_tpl":"发布完成 {{env}}","body_tpl":"版本 {{ver}} 已上线","channels":"inbox,feishu,slack"}`))
	authHeaders(createReq)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, createReq)
	if w.Code != http.StatusOK {
		t.Fatalf("CreateTemplate status=%d body=%s", w.Code, w.Body.String())
	}
	var createResp struct {
		Data struct {
			ID       uint64 `json:"id"`
			Channels string `json:"channels"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &createResp)
	if createResp.Data.ID == 0 || createResp.Data.Channels != "inbox,feishu,slack" {
		t.Fatalf("unexpected created template: %+v", createResp.Data)
	}

	// 3. Delete custom template.
	delReq := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/v1/notify/templates/%d", createResp.Data.ID), nil)
	authHeaders(delReq)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, delReq)
	if w.Code != http.StatusOK {
		t.Fatalf("DeleteTemplate status=%d body=%s", w.Code, w.Body.String())
	}

	// 4. Outbox DLQ list + replay.
	deadJob := model.OutboxJob{
		TenantID: 2, UserID: 1, TemplateCode: "ops_alert", Channels: "feishu",
		PayloadJSON: `{"Title":"Alert"}`, Status: "dead", Attempts: 5, MaxAttempts: 5,
		LastError: "timeout", NextAt: time.Now(),
	}
	if err := db.Create(&deadJob).Error; err != nil {
		t.Fatalf("seed dead outbox job: %v", err)
	}

	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/notify/outbox?status=dead", nil)
	authHeaders(listReq)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, listReq)
	if w.Code != http.StatusOK {
		t.Fatalf("ListOutboxJobs status=%d body=%s", w.Code, w.Body.String())
	}

	replayReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/notify/outbox/%d/replay", deadJob.ID), nil)
	authHeaders(replayReq)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, replayReq)
	if w.Code != http.StatusOK {
		t.Fatalf("ReplayOutboxJob status=%d body=%s", w.Code, w.Body.String())
	}

	var refreshed model.OutboxJob
	if err := db.First(&refreshed, deadJob.ID).Error; err != nil {
		t.Fatalf("reload job: %v", err)
	}
	if refreshed.Status != "pending" || refreshed.Attempts != 0 {
		t.Fatalf("expected replayed job pending/attempts=0, got status=%s attempts=%d", refreshed.Status, refreshed.Attempts)
	}
}

func TestPublishRealtimeMessageBroadcastsOnRedisChannel(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	sub := rdb.Subscribe(context.Background(), NotificationRedisChannel)
	defer sub.Close()
	if _, err := sub.Receive(context.Background()); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	srv := &Server{RedisClient: rdb}
	srv.publishRealtimeMessage(context.Background(), 42, 99, "ticket", "新工单", "请处理", "/ticket?id=7")

	select {
	case msg := <-sub.Channel():
		var payload realtimePayload
		if err := json.Unmarshal([]byte(msg.Payload), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if payload.ID != "inbox-99" || payload.UserID != 42 || payload.Type != "ticket" {
			t.Fatalf("unexpected realtime payload: %+v", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Redis realtime notification")
	}
}

func TestTypeForCodeAndRealtimeCategories(t *testing.T) {
	codeCases := map[string]string{
		"bpm.task_assigned": "bpm",
		"ops_alert":         "ops_alert",
		"cc.missed":         "cc",
		"ticket.overdue":    "ticket",
		"im.transfer_human": "im",
		"system.notice":     "system",
		"login_alert":       "system",
		"custom.other":      "notice",
	}
	for code, want := range codeCases {
		if got := typeForCode(code); got != want {
			t.Fatalf("typeForCode(%q) = %q, want %q", code, got, want)
		}
	}

	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	sub := rdb.Subscribe(context.Background(), NotificationRedisChannel)
	defer sub.Close()
	if _, err := sub.Receive(context.Background()); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	srv := &Server{RedisClient: rdb}
	publishCases := []struct {
		inType string
		want   string
	}{
		{"bpm", "bpm"},
		{"alert", "ops_alert"},
		{"cc_billing", "cc"},
		{"ticket", "ticket"},
		{"im", "im"},
		{"security", "system"},
	}
	for i, tc := range publishCases {
		srv.publishRealtimeMessage(context.Background(), 7, uint64(100+i), tc.inType, "title", "content", "/link")
		select {
		case msg := <-sub.Channel():
			var payload realtimePayload
			if err := json.Unmarshal([]byte(msg.Payload), &payload); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if payload.Type != tc.want {
				t.Fatalf("publishRealtimeMessage(%q) emitted type=%q, want %q", tc.inType, payload.Type, tc.want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for realtime category %q", tc.want)
		}
	}
}

func TestReadAndDeleteEndpointsBroadcastInboxSync(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	sub := rdb.Subscribe(context.Background(), NotificationRedisChannel)
	defer sub.Close()
	if _, err := sub.Receive(context.Background()); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	srv, r := coreServer(t)
	srv.RedisClient = rdb

	msgs := []model.Message{
		{TenantID: 1, UserID: 10, Title: "m1", Type: "bpm"},
		{TenantID: 1, UserID: 10, Title: "m2", Type: "ops_alert"},
		{TenantID: 1, UserID: 10, Title: "m3", Type: "cc"},
	}
	for i := range msgs {
		if err := srv.Store.DB().Create(&msgs[i]).Error; err != nil {
			t.Fatalf("seed message %d: %v", i, err)
		}
	}

	expectSync := func(wantAction string) {
		t.Helper()
		select {
		case msg := <-sub.Channel():
			var payload realtimePayload
			if err := json.Unmarshal([]byte(msg.Payload), &payload); err != nil {
				t.Fatalf("unmarshal sync payload: %v", err)
			}
			if payload.Type != "inbox_sync" || payload.Content != wantAction || payload.UserID != 10 || !strings.HasPrefix(payload.ID, "inbox-sync-") {
				t.Fatalf("unexpected sync payload = %+v, want action=%q user=10", payload, wantAction)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for inbox_sync %q", wantAction)
		}
	}

	userRequest(t, r, http.MethodPost, fmt.Sprintf("/api/v1/notify/messages/%d/read", msgs[0].ID), "", 10, 1, "", http.StatusOK)
	expectSync("read")

	userRequest(t, r, http.MethodPost, "/api/v1/notify/messages/batch-read", fmt.Sprintf(`{"ids":[%d]}`, msgs[1].ID), 10, 1, "", http.StatusOK)
	expectSync("batch_read")

	userRequest(t, r, http.MethodPost, "/api/v1/notify/messages/read-all", "", 10, 1, "", http.StatusOK)
	expectSync("read_all")

	userRequest(t, r, http.MethodPost, "/api/v1/notify/messages/batch-delete", fmt.Sprintf(`{"ids":[%d]}`, msgs[2].ID), 10, 1, "", http.StatusOK)
	expectSync("batch_delete")
}

func TestReceiveAlertsPublishesRealtimeOpsAlert(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer mr.Close()
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	defer rdb.Close()

	sub := rdb.Subscribe(context.Background(), NotificationRedisChannel)
	defer sub.Close()
	if _, err := sub.Receive(context.Background()); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	srv, r := newAlertsServer(t)
	srv.RedisClient = rdb

	w := postAlerts(r, amPayload, "tkn", "")
	if w.Code != http.StatusOK {
		t.Fatalf("postAlerts status=%d body=%s", w.Code, w.Body.String())
	}

	select {
	case msg := <-sub.Channel():
		var payload realtimePayload
		if err := json.Unmarshal([]byte(msg.Payload), &payload); err != nil {
			t.Fatalf("unmarshal alert realtime payload: %v", err)
		}
		if payload.Type != "ops_alert" || payload.UserID != 1 || !strings.HasPrefix(payload.ID, "inbox-") {
			t.Fatalf("unexpected alert realtime payload: %+v", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ops_alert realtime push")
	}
}
