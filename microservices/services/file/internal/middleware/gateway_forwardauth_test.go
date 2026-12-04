package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
)

func TestFileForwardAuthFastPathAndFailClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/files", AuthMiddleware(), PermissionMiddleware("system:file:list"), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	reqDenied := httptest.NewRequest(http.MethodGet, "/files", nil)
	reqDenied.Header.Set(gatewayauth.HeaderUserID, "22")
	reqDenied.Header.Set(gatewayauth.HeaderUsername, "guest")
	reqDenied.Header.Set(gatewayauth.HeaderPermissions, "system:file:upload")
	wDenied := httptest.NewRecorder()
	r.ServeHTTP(wDenied, reqDenied)
	if wDenied.Code != http.StatusForbidden {
		t.Fatalf("missing permission status = %d, want 403", wDenied.Code)
	}

	reqOK := httptest.NewRequest(http.MethodGet, "/files", nil)
	reqOK.Header.Set(gatewayauth.HeaderUserID, "22")
	reqOK.Header.Set(gatewayauth.HeaderUsername, "file-user")
	reqOK.Header.Set(gatewayauth.HeaderPermissions, "system:file:list")
	wOK := httptest.NewRecorder()
	r.ServeHTTP(wOK, reqOK)
	if wOK.Code != http.StatusNoContent {
		t.Fatalf("authorized forwardauth status = %d, want 204", wOK.Code)
	}
}
