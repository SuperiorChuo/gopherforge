package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
)

func TestAuditForwardAuthFastPathAndFailClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/login-logs", AuthMiddleware(), PermissionMiddleware("system:log:login"), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	reqDenied := httptest.NewRequest(http.MethodGet, "/login-logs", nil)
	reqDenied.Header.Set(gatewayauth.HeaderUserID, "8")
	reqDenied.Header.Set(gatewayauth.HeaderUsername, "operator")
	reqDenied.Header.Set(gatewayauth.HeaderPermissions, "system:user:list")
	wDenied := httptest.NewRecorder()
	r.ServeHTTP(wDenied, reqDenied)
	if wDenied.Code != http.StatusForbidden {
		t.Fatalf("missing permission status = %d, want 403", wDenied.Code)
	}

	reqOK := httptest.NewRequest(http.MethodGet, "/login-logs", nil)
	reqOK.Header.Set(gatewayauth.HeaderUserID, "8")
	reqOK.Header.Set(gatewayauth.HeaderUsername, "auditor")
	reqOK.Header.Set(gatewayauth.HeaderPermissions, "system:log:login")
	wOK := httptest.NewRecorder()
	r.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusNoContent {
		t.Fatalf("authorized forwardauth status = %d, want 204", wOK.Code)
	}
}
