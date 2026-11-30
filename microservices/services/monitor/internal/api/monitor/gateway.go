package monitor

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/monitor/internal/gateway"
	"github.com/go-admin-kit/services/monitor/internal/middleware"
	"github.com/go-admin-kit/services/shared/pkg/response"
	"gorm.io/gorm"
)

type GatewayAPI struct{ service *gateway.Service }

func NewGatewayAPIWithService(service *gateway.Service) *GatewayAPI {
	return &GatewayAPI{service: service}
}
func registerGatewayRoutes(r *gin.RouterGroup, service *gateway.Service) {
	a := NewGatewayAPIWithService(service)
	group := r.Group("/monitor/gateway", middleware.PlatformAdminMiddleware())
	group.GET("", middleware.PermissionMiddleware("system:gateway:list"), a.Overview)
	group.GET("/trends", middleware.PermissionMiddleware("system:gateway:list"), a.Trends)
	group.GET("/alert-events/:id/replay", middleware.PermissionMiddleware("system:gateway:list"), a.AlertReplay)
	group.GET("/revisions", middleware.PermissionMiddleware("system:gateway:list"), a.History)
	group.POST("/diagnose", middleware.PermissionMiddleware("system:gateway:list"), a.Diagnose)
	group.POST("/revisions", middleware.PermissionMiddleware("system:gateway:publish"), a.Publish)
}
func (a *GatewayAPI) Overview(c *gin.Context) {
	if a.service == nil {
		a.fail(c, gateway.ErrUnavailable)
		return
	}
	data, err := a.service.Overview(c.Request.Context())
	if err != nil {
		a.fail(c, err)
		return
	}
	response.Success(c, data)
}
func (a *GatewayAPI) Trends(c *gin.Context) {
	data, err := a.service.Trends(c.Request.Context(), c.Query("service"), c.DefaultQuery("range", "1h"))
	if err != nil {
		if errors.Is(err, gateway.ErrInvalid) {
			response.BadRequest(c, "invalid gateway trend service or range")
			return
		}
		a.fail(c, err)
		return
	}
	response.Success(c, data)
}
func (a *GatewayAPI) AlertReplay(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 63)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid gateway alert event id")
		return
	}
	data, err := a.service.AlertReplay(c.Request.Context(), id)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.NotFound(c, "gateway alert event not found")
	case errors.Is(err, gateway.ErrInvalid):
		response.BadRequest(c, "replay requires a gateway 5xx or P99 alert event")
	case err != nil:
		a.fail(c, err)
	default:
		response.Success(c, data)
	}
}
func (a *GatewayAPI) History(c *gin.Context) {
	before, err := strconv.ParseUint(c.DefaultQuery("before", "0"), 10, 64)
	if err != nil {
		response.BadRequest(c, "invalid history cursor")
		return
	}
	rows, err := a.service.History(c.Request.Context(), before)
	if err != nil {
		a.fail(c, err)
		return
	}
	response.Success(c, gin.H{"list": rows})
}
func (a *GatewayAPI) Publish(c *gin.Context) {
	var req gateway.PublishRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256*1024)
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "invalid gateway policy request")
		return
	}
	rev, err := a.service.Publish(c.Request.Context(), req, c.GetUint("user_id"))
	if err != nil {
		a.fail(c, err)
		return
	}
	response.Success(c, rev)
}
func (a *GatewayAPI) Diagnose(c *gin.Context) {
	var req gateway.DiagnosticRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "invalid route diagnostic request")
		return
	}
	result, err := a.service.Diagnose(c.Request.Context(), req)
	if err != nil {
		a.fail(c, err)
		return
	}
	response.Success(c, result)
}
func (a *GatewayAPI) fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gateway.ErrInvalid):
		response.BadRequest(c, "Invalid gateway policy: check protected routes, IP ranges, rate and change reason")
	case errors.Is(err, gateway.ErrConflict):
		response.Error(c, http.StatusConflict, "Gateway policy changed or a publication is pending; refresh and retry")
	case errors.Is(err, gateway.ErrUnavailable):
		response.Error(c, http.StatusServiceUnavailable, "Gateway control plane is unavailable")
	default:
		internalServerError(c, "Gateway operation failed", err)
	}
}
