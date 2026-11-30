package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
	jwtpkg "github.com/go-admin-kit/services/shared/pkg/jwt"
)

func TestGatewayPlatformGateRejectsTenantWildcardAndAcceptsPlatform(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/gateway", AuthMiddleware(), PlatformAdminMiddleware(), PermissionMiddleware("system:gateway:list"), func(c *gin.Context) { c.Status(204) })
	for _, tc := range []struct {
		platform string
		want     int
	}{{"false", 403}, {"true", 204}} {
		req := httptest.NewRequest(http.MethodGet, "/gateway", nil)
		req.Header.Set(gatewayauth.HeaderUserID, "88")
		req.Header.Set(gatewayauth.HeaderUsername, "ops")
		req.Header.Set(gatewayauth.HeaderTenantID, "2")
		req.Header.Set(gatewayauth.HeaderPermissions, "*")
		req.Header.Set("X-Auth-Platform-Admin", tc.platform)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("platform=%s got=%d body=%s", tc.platform, w.Code, w.Body.String())
		}
	}
}
func TestGatewayPlatformGateUsesJWTClaimNotForgedHeader(t *testing.T) {
	setAuthMiddlewareJWTConfig(t)
	r := gin.New()
	r.GET("/gateway", AuthMiddleware(), PlatformAdminMiddleware(), func(c *gin.Context) { c.Status(204) })
	for _, platform := range []bool{false, true} {
		token, _, err := jwtpkg.GenerateTokenWithTenantPlatformAndAccessTTL(42, "operator", 1, platform, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/gateway", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Auth-Platform-Admin", "true")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		want := 403
		if platform {
			want = 204
		}
		if w.Code != want {
			t.Fatalf("claim=%v got=%d body=%s", platform, w.Code, w.Body.String())
		}
	}
}
