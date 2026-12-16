package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-admin-kit/services/notify/internal/model"
	"gorm.io/gorm"
)

// newTestStore 建内存库 + identity owner API mock（Phase 2C 后不再直查共享 users 表）。
// mock 预置两个租户各一个用户：user 10 → tenant 1，user 20 → tenant 2。
func newTestStore(t *testing.T, databasePath ...string) *Store {
	t.Helper()
	dsn := ":memory:"
	if len(databasePath) > 0 {
		dsn = databasePath[0]
	}
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	st, err := NewWithDB(db, "inbox")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	st.identityResolver = nil // unit tests use the HTTP owner mock, not discovery
	// identity /internal/users/contacts mock：与生产语义一致（租户过滤）。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TenantID uint64   `json:"tenant_id"`
			IDs      []uint64 `json:"ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		contacts := map[string]any{}
		for _, id := range req.IDs {
			switch {
			case id == 10 && req.TenantID == 1:
				contacts["10"] = map[string]string{"email": "alice@t1.example.com", "phone": "13800000001"}
			case id == 20 && req.TenantID == 2:
				contacts["20"] = map[string]string{"email": "bob@t2.example.com", "phone": "13800000002"}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"contacts": contacts})
	}))
	st.SetIdentity(srv.URL, "test-internal-token")
	t.Cleanup(srv.Close)
	return st
}

func TestSendRejectsCrossTenantUser(t *testing.T) {
	st := newTestStore(t)

	// user 20 属于 tenant 2；以 tenant 1 名义投递必须被拒且不落库。
	_, err := st.Send(context.Background(), SendInput{
		TenantID: 1, UserID: 20,
		Title: "跨租户测试", Content: "should not land",
	})
	if !errors.Is(err, ErrUserNotInTenant) {
		t.Fatalf("cross-tenant send err = %v, want ErrUserNotInTenant", err)
	}
	var n int64
	st.DB().Model(&model.Message{}).Count(&n)
	if n != 0 {
		t.Fatalf("messages = %d, want 0 (no cross-tenant inbox row)", n)
	}

	// 同租户正常投递不受影响。
	res, err := st.Send(context.Background(), SendInput{
		TenantID: 1, UserID: 10,
		Title: "同租户测试", Content: "ok",
	})
	if err != nil {
		t.Fatalf("same-tenant send: %v", err)
	}
	if res.Message == nil || res.Message.TenantID != 1 || res.Message.UserID != 10 {
		t.Fatalf("same-tenant message = %+v", res.Message)
	}
}

func TestSendRejectsUnknownUser(t *testing.T) {
	st := newTestStore(t)
	if _, err := st.Send(context.Background(), SendInput{TenantID: 1, UserID: 999, Title: "t"}); !errors.Is(err, ErrUserNotInTenant) {
		t.Fatalf("unknown user err = %v, want ErrUserNotInTenant", err)
	}
}

func TestSendFailsClosedWithoutIdentity(t *testing.T) {
	// No configured owner is not evidence of recipient membership.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	st, err := NewWithDB(db, "inbox")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	st.identityResolver = nil
	if _, err := st.Send(context.Background(), SendInput{TenantID: 1, UserID: 1, Title: "t"}); !errors.Is(err, ErrIdentityUnavailable) {
		t.Fatalf("unverified recipient accepted: %v", err)
	}
}

func TestGetUserContactTenantScoped(t *testing.T) {
	st := newTestStore(t)

	// 本租户用户：正常取到联系方式。
	c := st.GetUserContact(context.Background(), 1, 10)
	if c.Email != "alice@t1.example.com" || c.Phone != "13800000001" {
		t.Fatalf("own tenant contact = %+v", c)
	}

	// 跨租户：user 20 属于 tenant 2，以 tenant 1 查询必须拿不到 email/phone。
	c = st.GetUserContact(context.Background(), 1, 20)
	if c.Email != "" || c.Phone != "" {
		t.Fatalf("cross-tenant contact leaked: %+v", c)
	}

	// tenantID=0 必须 fail-closed，绝不回落租户 1 泄露联系方式。
	c = st.GetUserContact(context.Background(), 0, 10)
	if c.Email != "" || c.Phone != "" {
		t.Fatalf("zero-tenant contact leaked: %+v", c)
	}
}

func TestIMTransferHumanTemplateDeepLinkAndBackfill(t *testing.T) {
	st := newTestStore(t)

	res, err := st.Send(context.Background(), SendInput{
		TenantID:     1,
		UserID:       10,
		TemplateCode: "im.transfer_human",
		Vars:         map[string]string{"public_id": "conv-abc-123", "reason": "manual"},
	})
	if err != nil {
		t.Fatalf("send im.transfer_human: %v", err)
	}
	if res.Link != "/im/desk?cid=conv-abc-123" {
		t.Fatalf("rendered link = %q, want /im/desk?cid=conv-abc-123", res.Link)
	}
	if res.Type != "im" || res.Message == nil || res.Message.Link != "/im/desk?cid=conv-abc-123" {
		t.Fatalf("unexpected message: type=%q msg=%+v", res.Type, res.Message)
	}

	// Simulate an existing DB with legacy default "/im/desk" and a tenant custom override.
	if err := st.DB().Model(&model.Template{}).
		Where("tenant_id = ? AND code = ?", 1, "im.transfer_human").
		Update("link_tpl", "/im/desk").Error; err != nil {
		t.Fatalf("downgrade link_tpl: %v", err)
	}
	custom := model.Template{
		TenantID: 2, Code: "im.transfer_human", Channel: "inbox", Channels: "inbox", Enabled: true,
		TitleTpl: "custom", BodyTpl: "custom", LinkTpl: "/custom/im/{{public_id}}",
	}
	if err := st.DB().Create(&custom).Error; err != nil {
		t.Fatalf("create custom template: %v", err)
	}

	st.backfillDefaultTemplateLinks()

	var t1, t2 model.Template
	if err := st.DB().Where("tenant_id = ? AND code = ?", 1, "im.transfer_human").First(&t1).Error; err != nil {
		t.Fatalf("load tenant 1 template: %v", err)
	}
	if t1.LinkTpl != "/im/desk?cid={{public_id}}" {
		t.Fatalf("tenant 1 backfilled link_tpl = %q, want /im/desk?cid={{public_id}}", t1.LinkTpl)
	}
	if err := st.DB().Where("tenant_id = ? AND code = ?", 2, "im.transfer_human").First(&t2).Error; err != nil {
		t.Fatalf("load tenant 2 template: %v", err)
	}
	if t2.LinkTpl != "/custom/im/{{public_id}}" {
		t.Fatalf("custom link_tpl overwritten: got %q", t2.LinkTpl)
	}
}

func TestTypeForTemplateCodeAndNormalizeMessageType(t *testing.T) {
	cases := []struct {
		rawType string
		code    string
		want    string
	}{
		{"", "bpm.task_assigned", "bpm"},
		{"notice", "bpm.result", "bpm"},
		{"", "ops_alert", "ops_alert"},
		{"alert", "", "ops_alert"},
		{"", "cc.missed_call", "cc"},
		{"cc_billing", "", "cc"},
		{"", "ticket.overdue", "ticket"},
		{"", "im.transfer_human", "im"},
		{"", "system.upgrade", "system"},
		{"security", "login_alert", "system"},
		{"", "security_alert", "system"},
		{"", "custom.unknown", "notice"},
		{"notice", "", "notice"},
	}
	for _, tc := range cases {
		if got := NormalizeMessageType(tc.rawType, tc.code); got != tc.want {
			t.Fatalf("NormalizeMessageType(%q, %q) = %q, want %q", tc.rawType, tc.code, got, tc.want)
		}
	}

	st := newTestStore(t)
	res, err := st.Send(context.Background(), SendInput{
		TenantID:     1,
		UserID:       10,
		TemplateCode: "bpm.task_assigned",
		Vars:         map[string]string{"instance_title": "Expense", "node_name": "Manager", "task_id": "7"},
	})
	if err != nil {
		t.Fatalf("send bpm template: %v", err)
	}
	if res.Type != "bpm" || res.Message == nil || res.Message.Type != "bpm" {
		t.Fatalf("bpm type = %q msg=%+v, want bpm", res.Type, res.Message)
	}
}
