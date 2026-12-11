package api

// 号码识客聚合测试：验证 cc_contacts 联系人备注与近 5 通历史话单聚合，以及鉴权/参数校验。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-admin-kit/services/cc/internal/store/cc"
)

// authGet 打一个带网关鉴权头的 GET，返回解出的 envelope data。
func authGet(t *testing.T, r http.Handler, path string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("X-Auth-User-ID", "1")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w, env.Data
}

func TestLookupAggregates(t *testing.T) {
	srv, r := newTestServer(t, "")

	// contact 备注名（cc_contacts）
	if _, err := srv.Store.UpsertContact(context.Background(), &store.Contact{TenantID: 1, Number: "13800000000", Name: "老王", Remark: "VIP"}); err != nil {
		t.Fatalf("upsert contact: %v", err)
	}
	// 一通历史话单（caller 命中）
	if _, err := srv.Store.ApplyEvent(context.Background(), "cdr.json", &store.Call{
		TenantID: 1, CallID: "c-hist-1", Direction: "inbound",
		Caller: "13800000000", Callee: "1000", AgentExt: "1000", Status: "hangup", DurationSec: 30,
	}); err != nil {
		t.Fatalf("apply call: %v", err)
	}

	// 1) contact + 历史命中
	w, data := authGet(t, r, "/api/v1/cc/lookup?number=13800000000")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	contact, _ := data["contact"].(map[string]any)
	if contact == nil || contact["name"] != "老王" || contact["remark"] != "VIP" {
		t.Fatalf("contact = %v, want name=老王 remark=VIP", data["contact"])
	}
	recent, _ := data["recent_calls"].([]any)
	if len(recent) != 1 {
		t.Fatalf("recent_calls = %d, want 1", len(recent))
	}

	// 2) 号码只有联系人、无历史（remark 为空串）
	if _, err := srv.Store.UpsertContact(context.Background(), &store.Contact{TenantID: 1, Number: "13900000000", Name: "小李"}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	_, data = authGet(t, r, "/api/v1/cc/lookup?number=13900000000")
	if contact, _ := data["contact"].(map[string]any); contact == nil || contact["name"] != "小李" || contact["remark"] != "" {
		t.Fatalf("contact = %v, want name=小李 remark=\"\"", data["contact"])
	}

	// 3) 完全陌生号码：全空
	_, data = authGet(t, r, "/api/v1/cc/lookup?number=15000000000")
	if data["contact"] != nil {
		t.Fatalf("stranger lookup not empty: %+v", data)
	}
	if recent, _ := data["recent_calls"].([]any); len(recent) != 0 {
		t.Fatalf("stranger recent_calls = %d, want 0", len(recent))
	}
}

func TestLookupRequiresNumberAndAuth(t *testing.T) {
	_, r := newTestServer(t, "")
	// 缺鉴权
	req := httptest.NewRequest(http.MethodGet, "/api/v1/cc/lookup?number=1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no auth: status = %d, want 401", w.Code)
	}
	// 缺 number
	w, _ = authGet(t, r, "/api/v1/cc/lookup?number=")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty number: status = %d, want 400", w.Code)
	}
}

// postCDR 直投一条 mod_json_cdr 话单（无 Basic，CDRAuth 空=放行）。
func postCDR(t *testing.T, r http.Handler, vars map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"variables": vars})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/cc/cdr", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}
