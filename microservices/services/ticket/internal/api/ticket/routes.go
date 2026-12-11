package api

import (
	"github.com/gin-gonic/gin"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
)

// RegisterRoutes mounts all ticket routes.
// Gateway auth-verify intercepts at Traefik; requireUser is a bare-connect fallback.
func (s *Server) RegisterRoutes(r *gin.Engine) {
	r.GET("/api/v1/health/live", s.HealthLive)
	r.GET("/api/v1/health/ready", s.HealthReady)
	r.GET("/api/v1/ticket/health/live", s.HealthLive)
	r.GET("/api/v1/ticket/health/ready", s.HealthReady)

	r.Use(gatewayauth.RequireReadWritePermissions("ticket:read", "ticket:write"))
	r.Use(sharedaudit.AuditHeaderMiddleware())

	r.GET("/api/v1/ticket/stats", s.Stats)
	r.GET("/api/v1/ticket/analytics", s.Analytics)
	r.GET("/api/v1/ticket/export", s.ExportTicketsCSV)
	r.GET("/api/v1/ticket/sla", s.SLAPolicy)
	r.GET("/api/v1/ticket/sla/policies", s.ListSLAPolicies)
	r.PUT("/api/v1/ticket/sla/policies/:priority", s.UpsertSLAPolicy)

	r.GET("/api/v1/ticket/routing-rules", s.ListRoutingRules)
	r.POST("/api/v1/ticket/routing-rules", s.CreateRoutingRule)
	r.PUT("/api/v1/ticket/routing-rules/:id", s.UpdateRoutingRule)
	r.DELETE("/api/v1/ticket/routing-rules/:id", s.DeleteRoutingRule)

	r.GET("/api/v1/ticket/templates", s.ListTemplates)
	r.POST("/api/v1/ticket/templates", s.CreateTemplate)
	r.PUT("/api/v1/ticket/templates/:id", s.UpdateTemplate)
	r.DELETE("/api/v1/ticket/templates/:id", s.DeleteTemplate)

	r.GET("/api/v1/ticket/macros", s.ListMacros)
	r.POST("/api/v1/ticket/macros", s.CreateMacro)
	r.PUT("/api/v1/ticket/macros/:id", s.UpdateMacro)
	r.DELETE("/api/v1/ticket/macros/:id", s.DeleteMacro)

	r.POST("/api/v1/ticket/ai/triage", s.AITriage)

	r.GET("/api/v1/ticket/tickets", s.ListTickets)
	r.POST("/api/v1/ticket/tickets", s.CreateTicket)
	r.POST("/api/v1/ticket/tickets/batch", s.BatchTickets)
	r.GET("/api/v1/ticket/tickets/:id", s.GetTicket)
	r.PUT("/api/v1/ticket/tickets/:id", s.UpdateTicket)
	r.POST("/api/v1/ticket/tickets/:id/status", s.ChangeStatus)
	r.POST("/api/v1/ticket/tickets/:id/assign", s.Assign)
	r.POST("/api/v1/ticket/tickets/:id/comments", s.AddComment)
	r.POST("/api/v1/ticket/tickets/:id/apply-macro", s.ApplyMacro)
	r.POST("/api/v1/ticket/tickets/:id/merge", s.MergeTicket)
	r.POST("/api/v1/ticket/tickets/:id/rate", s.RateTicket)
	r.POST("/api/v1/ticket/tickets/:id/ai/summarize", s.AISummarizeTicket)
	r.POST("/api/v1/ticket/tickets/:id/ai/draft-reply", s.AIDraftReply)
	r.GET("/api/v1/ticket/tickets/:id/events", s.ListEvents)
}
