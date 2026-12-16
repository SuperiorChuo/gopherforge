// Package gatewayauth enforces identity and permissions asserted by the
// trusted ForwardAuth hop at the HTTP gateway.
package gatewayauth

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

const (
	HeaderUserID        = "X-Auth-User-ID"
	HeaderUsername      = "X-Auth-Username"
	HeaderTenantID      = "X-Auth-Tenant-ID"
	HeaderPlatformAdmin = "X-Auth-Platform-Admin"
	HeaderPermissions   = "X-Auth-Permissions"
	HeaderTokenType     = "X-Auth-Token-Type"
	HeaderActTenantID   = "X-Act-Tenant-ID"

	// ContextKeyTrusted marks a Gin context populated from trusted ForwardAuth headers.
	ContextKeyTrusted = "gateway_auth_trusted"
	// ContextKeyTokenType records the credential class ("jwt", "cookie", "pat").
	ContextKeyTokenType = "auth_token_type"

	TokenTypeJWT    = "jwt"
	TokenTypeCookie = "cookie"
	TokenTypePAT    = "pat"
)

// Identity carries the verified actor propagated by gateway ForwardAuth.
type Identity struct {
	UserID        uint
	Username      string
	TenantID      uint
	PlatformAdmin bool
	TokenType     string
}

// IdentityFromGinContext extracts a ForwardAuth-verified actor from request headers.
func IdentityFromGinContext(c *gin.Context) (Identity, bool) {
	rawUID := strings.TrimSpace(c.GetHeader(HeaderUserID))
	if rawUID == "" {
		return Identity{}, false
	}
	uid, err := strconv.ParseUint(rawUID, 10, 64)
	if err != nil || uid == 0 {
		return Identity{}, false
	}
	tenantID := uint(1)
	if rawTenant := strings.TrimSpace(c.GetHeader(HeaderTenantID)); rawTenant != "" {
		if tid, err := strconv.ParseUint(rawTenant, 10, 64); err == nil && tid > 0 {
			tenantID = uint(tid)
		}
	}
	rawPlatform := strings.TrimSpace(c.GetHeader(HeaderPlatformAdmin))
	platformAdmin := rawPlatform == "1" || strings.EqualFold(rawPlatform, "true")
	tokenType := strings.ToLower(strings.TrimSpace(c.GetHeader(HeaderTokenType)))
	if tokenType == TokenTypePAT {
		if _, wildcard := HasAnyPermission(c.GetHeader(HeaderPermissions)); !wildcard {
			platformAdmin = false
		}
	}
	if platformAdmin {
		if rawAct := strings.TrimSpace(c.GetHeader(HeaderActTenantID)); rawAct != "" {
			if actID, err := strconv.ParseUint(rawAct, 10, 64); err == nil && actID > 0 {
				tenantID = uint(actID)
			}
		}
	}
	return Identity{
		UserID:        uint(uid),
		Username:      strings.TrimSpace(c.GetHeader(HeaderUsername)),
		TenantID:      tenantID,
		PlatformAdmin: platformAdmin,
		TokenType:     tokenType,
	}, true
}

// ParsePermissions returns a set of permission codes from the trusted header.
func ParsePermissions(header string) map[string]struct{} {
	permissions := make(map[string]struct{})
	for _, code := range strings.Split(header, ",") {
		code = strings.TrimSpace(code)
		if code != "" {
			permissions[code] = struct{}{}
		}
	}
	return permissions
}

// HasAnyPermission evaluates required permissions against the ForwardAuth header
// without allocating a map or slice on the hot path.
func HasAnyPermission(header string, required ...string) (allowed bool, superAdmin bool) {
	if header == "" {
		return false, false
	}
	matched := false
	for rest := header; rest != ""; {
		var code string
		if idx := strings.IndexByte(rest, ','); idx >= 0 {
			code = strings.TrimSpace(rest[:idx])
			rest = rest[idx+1:]
		} else {
			code = strings.TrimSpace(rest)
			rest = ""
		}
		if code == "" {
			continue
		}
		if code == "*" || code == "*:*:*" {
			return true, true
		}
		if !matched {
			for _, req := range required {
				if code == req {
					matched = true
					break
				}
			}
		}
	}
	return matched, false
}

// RequireAnyPermission allows a request with any required permission. The
// wildcard is emitted only for super_admin by auth-service.
func RequireAnyPermission(required ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.TrimSpace(c.GetHeader(HeaderUserID)) == "" {
			response.Unauthorized(c, "authentication required")
			c.Abort()
			return
		}
		if allowed, _ := HasAnyPermission(c.GetHeader(HeaderPermissions), required...); allowed {
			c.Next()
			return
		}
		response.Error(c, http.StatusForbidden, "insufficient permissions")
		c.Abort()
	}
}

// RequireReadWritePermissions selects a permission by HTTP semantics. Read
// methods require readPermission; state-changing methods require writePermission.
func RequireReadWritePermissions(readPermission, writePermission string) gin.HandlerFunc {
	readMW := RequireAnyPermission(readPermission)
	writeMW := RequireAnyPermission(writePermission)
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodOptions {
			c.Next()
			return
		}
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
			readMW(c)
			return
		}
		writeMW(c)
	}
}
