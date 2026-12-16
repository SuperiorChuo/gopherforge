package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPermissionDiagnosticRoutesAreRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	sqlDB, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("open sqlmock: %v", err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("open gorm: %v", err)
	}

	router := gin.New()
	SetupRoutesWithDeps(router, sharedapi.Dependencies{DB: db})
	wanted := map[string]bool{
		"GET /api/v1/permissions/diagnose/options": false,
		"POST /api/v1/permissions/diagnose":        false,
	}
	for _, route := range router.Routes() {
		key := route.Method + " " + route.Path
		if _, ok := wanted[key]; ok {
			wanted[key] = true
		}
	}
	for route, registered := range wanted {
		if !registered {
			t.Fatalf("%s is not registered", route)
		}
	}
}

func TestResetUserPasswordRouteRejectsPAT(t *testing.T) {
	gin.SetMode(gin.TestMode)
	sqlDB, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("open sqlmock: %v", err)
	}
	defer sqlDB.Close()
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("open gorm: %v", err)
	}

	router := gin.New()
	SetupRoutesWithDeps(router, sharedapi.Dependencies{DB: db})

	for _, tc := range []struct {
		name      string
		tokenType string
		authHdr   string
	}{
		{name: "forwardauth pat token type", tokenType: gatewayauth.TokenTypePAT},
		{name: "raw pat bearer header", authHdr: "Bearer gf_pat_test_dummy_reset_password_token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/v1/users/9/password", strings.NewReader(`{"password":"NewPassword123!"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(gatewayauth.HeaderUserID, "1")
			req.Header.Set(gatewayauth.HeaderUsername, "root")
			req.Header.Set(gatewayauth.HeaderTenantID, "1")
			req.Header.Set(gatewayauth.HeaderPlatformAdmin, "1")
			req.Header.Set(gatewayauth.HeaderPermissions, "system:user:update")
			if tc.tokenType != "" {
				req.Header.Set(gatewayauth.HeaderTokenType, tc.tokenType)
			}
			if tc.authHdr != "" {
				req.Header.Set("Authorization", tc.authHdr)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusForbidden {
				t.Fatalf("PUT /api/v1/users/9/password with PAT = %d, want 403; body=%s", w.Code, w.Body.String())
			}
		})
	}
}
