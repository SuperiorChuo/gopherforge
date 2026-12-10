// Package module exposes ticket-service route mounting for OpenAPI generation and composition.
package module

import (
	"github.com/gin-gonic/gin"
	ticketapi "github.com/go-admin-kit/services/ticket/internal/api/ticket"
)

// MountRoutes registers ticket-service HTTP routes onto r without requiring a live DB connection.
func MountRoutes(r *gin.Engine) {
	(&ticketapi.Server{}).RegisterRoutes(r)
}
