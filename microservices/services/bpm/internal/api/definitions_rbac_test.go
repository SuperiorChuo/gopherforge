package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func sampleRBACNodeTree() map[string]any {
	return map[string]any{
		"version": 1,
		"start": map[string]any{
			"id": "n-start", "name": "发起", "type": "start",
			"next": map[string]any{
				"id": "n-a1", "name": "审批", "type": "approval",
				"multiMode": "OR",
				"assignee":  map[string]any{"type": "users", "userIds": []uint64{2}},
			},
		},
	}
}

func TestDefinitionEndpointsRequireRBAC(t *testing.T) {
	r, _ := newTestServer(t)

	// 先由具备权限的管理员创建并发布一条定义，再新建一条草稿供各类端点负向鉴权使用。
	creatorHdr := asUserWithPerms("1", "bpm:definition:create")
	publisherHdr := asUserWithPerms("1", "bpm:definition:publish")
	updaterHdr := asUserWithPerms("1", "bpm:definition:update")
	readerHdr := asUserWithPerms("3", "bpm:definition:list")

	w, env := call(t, r, http.MethodPost, "/api/v1/bpm/definitions", map[string]any{
		"key": "rbac_flow", "name": "权限测试流程", "biz_type": "demo", "node_tree": sampleRBACNodeTree(),
	}, creatorHdr)
	if w.Code != http.StatusOK {
		t.Fatalf("create active def: %d %s", w.Code, w.Body.String())
	}
	var activeDef struct{ ID uint64 `json:"id"` }
	_ = json.Unmarshal(env.Data, &activeDef)

	if w, _ := call(t, r, http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/publish", activeDef.ID), nil, publisherHdr); w.Code != http.StatusOK {
		t.Fatalf("publish active def: %d %s", w.Code, w.Body.String())
	}

	w, env = call(t, r, http.MethodPost, "/api/v1/bpm/definitions", map[string]any{
		"key": "rbac_draft", "name": "权限草稿流程", "biz_type": "demo", "node_tree": sampleRBACNodeTree(),
	}, creatorHdr)
	if w.Code != http.StatusOK {
		t.Fatalf("create draft def: %d %s", w.Code, w.Body.String())
	}
	var draftDef struct{ ID uint64 `json:"id"` }
	_ = json.Unmarshal(env.Data, &draftDef)

	allEndpoints := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"list", http.MethodGet, "/api/v1/bpm/definitions", nil},
		{"create", http.MethodPost, "/api/v1/bpm/definitions", map[string]any{"key": "evil_flow", "name": "恶意流程", "node_tree": sampleRBACNodeTree()}},
		{"active-by-key", http.MethodGet, "/api/v1/bpm/definitions/keys/rbac_flow/active", nil},
		{"get", http.MethodGet, fmt.Sprintf("/api/v1/bpm/definitions/%d", activeDef.ID), nil},
		{"update", http.MethodPut, fmt.Sprintf("/api/v1/bpm/definitions/%d", draftDef.ID), map[string]any{"name": "篡改名称"}},
		{"delete", http.MethodDelete, fmt.Sprintf("/api/v1/bpm/definitions/%d", draftDef.ID), nil},
		{"publish", http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/publish", draftDef.ID), nil},
		{"new-version", http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/new-version", activeDef.ID), nil},
		{"suspend", http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/suspend", activeDef.ID), nil},
	}

	t.Run("unauthenticated caller gets 401 on all definition routes", func(t *testing.T) {
		for _, ep := range allEndpoints {
			w, _ := call(t, r, ep.method, ep.path, ep.body, nil)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s without auth: got %d, want 401 (%s)", ep.name, w.Code, w.Body.String())
			}
		}
	})

	t.Run("normal tenant user without bpm:definition:* gets 403 on all definition routes", func(t *testing.T) {
		for _, hdr := range []map[string]string{
			asUser("2"),
			asUserWithPerms("2", "ticket:read,dashboard.view"),
		} {
			for _, ep := range allEndpoints {
				w, _ := call(t, r, ep.method, ep.path, ep.body, hdr)
				if w.Code != http.StatusForbidden {
					t.Errorf("%s with hdr %v: got %d, want 403 (%s)", ep.name, hdr, w.Code, w.Body.String())
				}
			}
		}
	})

	t.Run("list-only user can read definitions but gets 403 on all mutations", func(t *testing.T) {
		for _, ep := range allEndpoints {
			w, _ := call(t, r, ep.method, ep.path, ep.body, readerHdr)
			if ep.method == http.MethodGet {
				if w.Code != http.StatusOK {
					t.Errorf("%s with bpm:definition:list: got %d, want 200 (%s)", ep.name, w.Code, w.Body.String())
				}
			} else if w.Code != http.StatusForbidden {
				t.Errorf("%s with bpm:definition:list: got %d, want 403 (%s)", ep.name, w.Code, w.Body.String())
			}
		}
	})

	t.Run("granular action permissions enforce separation between create/update/publish", func(t *testing.T) {
		// create 权限不能 update/publish/suspend/delete/new-version
		for _, tc := range []struct {
			method string
			path   string
			body   any
		}{
			{http.MethodPut, fmt.Sprintf("/api/v1/bpm/definitions/%d", draftDef.ID), map[string]any{"name": "x"}},
			{http.MethodDelete, fmt.Sprintf("/api/v1/bpm/definitions/%d", draftDef.ID), nil},
			{http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/publish", draftDef.ID), nil},
			{http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/new-version", activeDef.ID), nil},
			{http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/suspend", activeDef.ID), nil},
		} {
			if w, _ := call(t, r, tc.method, tc.path, tc.body, creatorHdr); w.Code != http.StatusForbidden {
				t.Errorf("creator %s %s: got %d, want 403", tc.method, tc.path, w.Code)
			}
		}

		// update 权限不能 create 或 publish，但允许 update/new-version/suspend/delete
		if w, _ := call(t, r, http.MethodPost, "/api/v1/bpm/definitions", map[string]any{
			"key": "denied_by_update", "name": "x", "node_tree": sampleRBACNodeTree(),
		}, updaterHdr); w.Code != http.StatusForbidden {
			t.Errorf("updater POST /definitions: got %d, want 403", w.Code)
		}
		if w, _ := call(t, r, http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/publish", draftDef.ID), nil, updaterHdr); w.Code != http.StatusForbidden {
			t.Errorf("updater publish: got %d, want 403", w.Code)
		}
		if w, _ := call(t, r, http.MethodPut, fmt.Sprintf("/api/v1/bpm/definitions/%d", draftDef.ID), map[string]any{"name": "合法编辑"}, updaterHdr); w.Code != http.StatusOK {
			t.Errorf("updater PUT /definitions/:id: got %d, want 200 (%s)", w.Code, w.Body.String())
		}
		if w, _ := call(t, r, http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/new-version", activeDef.ID), nil, updaterHdr); w.Code != http.StatusOK {
			t.Errorf("updater new-version: got %d, want 200 (%s)", w.Code, w.Body.String())
		}
		if w, _ := call(t, r, http.MethodPost, fmt.Sprintf("/api/v1/bpm/definitions/%d/suspend", activeDef.ID), nil, updaterHdr); w.Code != http.StatusOK {
			t.Errorf("updater suspend: got %d, want 200 (%s)", w.Code, w.Body.String())
		}
		if w, _ := call(t, r, http.MethodDelete, fmt.Sprintf("/api/v1/bpm/definitions/%d", draftDef.ID), nil, updaterHdr); w.Code != http.StatusOK {
			t.Errorf("updater delete draft: got %d, want 200 (%s)", w.Code, w.Body.String())
		}

		// 普通租户用户依然可以访问个人发起/待办接口（无回归）
		if w, _ := call(t, r, http.MethodGet, "/api/v1/bpm/startable", nil, asUser("2")); w.Code != http.StatusOK {
			t.Errorf("normal user GET /startable: got %d, want 200", w.Code)
		}
		if w, _ := call(t, r, http.MethodGet, "/api/v1/bpm/tasks/todo", nil, asUser("2")); w.Code != http.StatusOK {
			t.Errorf("normal user GET /tasks/todo: got %d, want 200", w.Code)
		}
	})
}
