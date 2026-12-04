package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	"github.com/go-admin-kit/services/shared/pkg/tenant"
)

func TestIdentityForwardAuthFastPathAndFailClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/users", AuthMiddleware(), PermissionMiddleware("system:user:list"), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"tenant": tenant.FromContext(c.Request.Context())})
	})

	reqDenied := httptest.NewRequest(http.MethodGet, "/users", nil)
	reqDenied.Header.Set(gatewayauth.HeaderUserID, "15")
	reqDenied.Header.Set(gatewayauth.HeaderUsername, "viewer")
	reqDenied.Header.Set(gatewayauth.HeaderTenantID, "2")
	reqDenied.Header.Set(gatewayauth.HeaderPermissions, "system:role:list")
	wDenied := httptest.NewRecorder()
	r.ServeHTTP(wDenied, reqDenied)
	if wDenied.Code != http.StatusForbidden {
		t.Fatalf("missing permission status = %d, want 403", wDenied.Code)
	}

	reqOK := httptest.NewRequest(http.MethodGet, "/users", nil)
	reqOK.Header.Set(gatewayauth.HeaderUserID, "15")
	reqOK.Header.Set(gatewayauth.HeaderUsername, "admin")
	reqOK.Header.Set(gatewayauth.HeaderTenantID, "2")
	reqOK.Header.Set(gatewayauth.HeaderPermissions, "system:user:list")
	wOK := httptest.NewRecorder()
	r.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusOK {
		t.Fatalf("authorized forwardauth status = %d, want 200; body=%s", wOK.Code, wOK.Body.String())
	}
}
