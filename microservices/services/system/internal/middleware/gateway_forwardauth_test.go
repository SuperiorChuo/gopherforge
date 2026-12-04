package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
)

func TestSystemForwardAuthFastPathAndPlatformGate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/edge-certs", AuthMiddleware(), PlatformAdminMiddleware(), PermissionMiddleware("system:edge-cert:list"), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	reqTenant := httptest.NewRequest(http.MethodGet, "/edge-certs", nil)
	reqTenant.Header.Set(gatewayauth.HeaderUserID, "10")
	reqTenant.Header.Set(gatewayauth.HeaderUsername, "tenant-op")
	reqTenant.Header.Set(gatewayauth.HeaderTenantID, "3")
	reqTenant.Header.Set(gatewayauth.HeaderPlatformAdmin, "false")
	reqTenant.Header.Set(gatewayauth.HeaderPermissions, "*")
	wTenant := httptest.NewRecorder()
	r.ServeHTTP(wTenant, reqTenant)
	if wTenant.Code != http.StatusForbidden {
		t.Fatalf("non-platform forwardauth status = %d, want 403", wTenant.Code)
	}

	reqPlatform := httptest.NewRequest(http.MethodGet, "/edge-certs", nil)
	reqPlatform.Header.Set(gatewayauth.HeaderUserID, "1")
	reqPlatform.Header.Set(gatewayauth.HeaderUsername, "root")
	reqPlatform.Header.Set(gatewayauth.HeaderTenantID, "1")
	reqPlatform.Header.Set(gatewayauth.HeaderPlatformAdmin, "true")
	reqPlatform.Header.Set(gatewayauth.HeaderPermissions, "system:edge-cert:list")
	wPlatform := httptest.NewRecorder()
	r.ServeHTTP(wPlatform, reqPlatform)
	if wPlatform.Code != http.StatusNoContent {
		t.Fatalf("platform forwardauth status = %d, want 204; body=%s", wPlatform.Code, wPlatform.Body.String())
	}
}
