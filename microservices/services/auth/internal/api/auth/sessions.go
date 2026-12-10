package auth

import (
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	authsvc "github.com/go-admin-kit/services/auth/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/auth/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// UserSessionItem represents one active device session owned by the current user.
type UserSessionItem struct {
	TokenID   string    `json:"token_id"`
	IP        string    `json:"ip"`
	Location  string    `json:"location"`
	Browser   string    `json:"browser"`
	OS        string    `json:"os"`
	LoginTime time.Time `json:"login_time"`
	IsCurrent bool      `json:"is_current"`
}

// UserSessionsAPI exposes self-service active session listing and revocation.
type UserSessionsAPI struct {
	onlineUsers     *systemsvc.OnlineUserService
	consoleSessions authsvc.ConsoleSessionService
}

func NewUserSessionsAPI(onlineUsers *systemsvc.OnlineUserService, consoleSessions authsvc.ConsoleSessionService) *UserSessionsAPI {
	return &UserSessionsAPI{
		onlineUsers:     onlineUsers,
		consoleSessions: consoleSessions,
	}
}

func (a *UserSessionsAPI) List(c *gin.Context) {
	userID, _, ok := currentUserAndTenant(c)
	if !ok {
		return
	}
	currentSessionID, _ := c.Get("session_id")
	currentTID, _ := currentSessionID.(string)

	raw, err := a.onlineUsers.GetUserOnlineSessionsContext(c.Request.Context(), userID)
	if err != nil {
		response.InternalServerError(c, "failed to load active sessions")
		return
	}
	items := make([]UserSessionItem, 0, len(raw))
	for _, s := range raw {
		items = append(items, UserSessionItem{
			TokenID:   s.TokenID,
			IP:        s.IP,
			Location:  s.Location,
			Browser:   s.Browser,
			OS:        s.OS,
			LoginTime: s.LoginTime,
			IsCurrent: currentTID != "" && s.TokenID == currentTID,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsCurrent != items[j].IsCurrent {
			return items[i].IsCurrent
		}
		return items[i].LoginTime.After(items[j].LoginTime)
	})
	response.Success(c, gin.H{"list": items, "total": len(items)})
}

func (a *UserSessionsAPI) RevokeOne(c *gin.Context) {
	userID, _, ok := currentUserAndTenant(c)
	if !ok {
		return
	}
	tokenID := strings.TrimSpace(c.Param("token_id"))
	if tokenID == "" {
		response.BadRequest(c, "token_id is required")
		return
	}
	revoked, err := a.onlineUsers.RevokeUserTokenContext(c.Request.Context(), userID, tokenID)
	if err != nil {
		response.InternalServerError(c, "failed to revoke session")
		return
	}
	if !revoked {
		response.NotFound(c, "session not found")
		return
	}
	_, _ = a.consoleSessions.RevokeBySessionIDContext(c.Request.Context(), tokenID)
	response.SuccessWithMessage(c, "session revoked", gin.H{"revoked": true})
}

func (a *UserSessionsAPI) RevokeOthers(c *gin.Context) {
	userID, _, ok := currentUserAndTenant(c)
	if !ok {
		return
	}
	currentSessionID, _ := c.Get("session_id")
	currentTID, _ := currentSessionID.(string)

	if err := a.onlineUsers.RevokeUserTokensExceptContext(c.Request.Context(), userID, currentTID); err != nil {
		response.InternalServerError(c, "failed to revoke other sessions")
		return
	}
	_ = a.consoleSessions.RevokeAllByUserIDContext(c.Request.Context(), userID, currentTID)
	response.SuccessWithMessage(c, "other sessions revoked", gin.H{"revoked_others": true})
}
