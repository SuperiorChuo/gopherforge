package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	identityv1 "github.com/go-admin-kit/services/api/gen/identity/v1"
	"github.com/go-admin-kit/services/identity/internal/config"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openTestIdentityDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	stmts := []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, tenant_id INTEGER, username TEXT, nickname TEXT, email TEXT, phone TEXT, department_id INTEGER, status INTEGER, is_platform_admin BOOLEAN);`,
		`CREATE TABLE departments (id INTEGER PRIMARY KEY, tenant_id INTEGER, parent_id INTEGER, name TEXT, leader_user_id INTEGER, sort INTEGER, status INTEGER);`,
		`INSERT INTO users (id, tenant_id, username, nickname, email, phone, department_id, status, is_platform_admin) VALUES (1, 10, 'alice', 'Alice', 'a@t10.example', '13800000010', 100, 1, 1);`,
		`INSERT INTO users (id, tenant_id, username, nickname, email, phone, department_id, status, is_platform_admin) VALUES (2, 20, 'bob', 'Bob', 'b@t20.example', '13800000020', 200, 1, 1);`,
		`INSERT INTO departments (id, tenant_id, parent_id, name, leader_user_id, sort, status) VALUES (100, 10, 0, 'T10-Root', 1, 1, 1);`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("seed sql: %v", err)
		}
	}
	return db
}

func TestIdentityGRPCTenantScopeFailClosed(t *testing.T) {
	db := openTestIdentityDB(t)
	srv := NewIdentityGRPC(db)

	// Zero tenant_id must fail-closed with dbscope.ErrTenantRequired without hitting SQL.
	if _, err := srv.BatchUserContacts(context.Background(), &identityv1.BatchUserContactsRequest{
		TenantId: 0,
		Ids:      []uint64{1, 2},
	}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("expected ErrTenantRequired on zero tenant_id, got: %v", err)
	}
	if _, err := srv.Org(context.Background(), &identityv1.OrgRequest{TenantId: 0}); !errors.Is(err, dbscope.ErrTenantRequired) {
		t.Fatalf("expected ErrTenantRequired on Org(0), got: %v", err)
	}

	// Valid tenant 10 isolates tenant 20 user.
	res, err := srv.BatchUserContacts(context.Background(), &identityv1.BatchUserContactsRequest{
		TenantId: 10,
		Ids:      []uint64{1, 2},
	})
	if err != nil {
		t.Fatalf("BatchUserContacts(10): %v", err)
	}
	if len(res.Contacts) != 1 || res.Contacts[1] == nil || res.Contacts[2] != nil {
		t.Fatalf("expected only tenant 10 user contact, got: %+v", res.Contacts)
	}

	// BatchUserDisplayNames explicitly uses dbscope.System for global ID display lookup.
	names, err := srv.BatchUserDisplayNames(context.Background(), &identityv1.BatchUserDisplayNamesRequest{
		Ids: []uint64{1, 2},
	})
	if err != nil || names.Names[1] != "Alice" || names.Names[2] != "Bob" {
		t.Fatalf("unexpected display names: %+v, err=%v", names, err)
	}
}

func TestIdentityInternalHTTPConstantTimeAuthAndTenantGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openTestIdentityDB(t)
	api := NewInternalAPI(db)

	prev := config.Cfg.App.InternalToken
	defer func() { config.Cfg.App.InternalToken = prev }()

	r := gin.New()
	r.POST("/api/v1/internal/users/contacts", api.BatchUserContacts)
	r.GET("/api/v1/internal/org", api.Org)

	// 1. Unconfigured token -> 503
	config.Cfg.App.InternalToken = ""
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/internal/org?tenant_id=10", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when internal token empty, got %d", w.Code)
	}

	// 2. Wrong token -> 401
	config.Cfg.App.InternalToken = "test-strict-internal-secret"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/internal/org?tenant_id=10", nil)
	req.Header.Set("X-Internal-Token", "test-strict-internal-secreX")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token, got %d", w.Code)
	}

	// 3. Zero tenant_id -> 400
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/internal/users/contacts", bytes.NewBufferString(`{"tenant_id":0,"ids":[1]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Token", "test-strict-internal-secret")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on tenant_id=0, got %d", w.Code)
	}

	// 4. Valid tenant_id -> 200
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/internal/org?tenant_id=10", nil)
	req.Header.Set("X-Internal-Token", "test-strict-internal-secret")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid internal request, got %d: %s", w.Code, w.Body.String())
	}
}
