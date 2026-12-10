// Package module exposes notify-service route mounting for OpenAPI generation and composition.
package module

import (
	"github.com/gin-gonic/gin"
	notifyapi "github.com/go-admin-kit/services/notify/internal/api/notify"
)

// MountRoutes registers notify-service HTTP routes onto r without requiring a live DB connection.
func MountRoutes(r *gin.Engine) {
	(&notifyapi.Server{}).RegisterRoutes(r)
}
