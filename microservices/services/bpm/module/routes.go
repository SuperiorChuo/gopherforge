// Package module exposes bpm-service route mounting for OpenAPI generation and composition.
package module

import (
	"github.com/gin-gonic/gin"
	bpmapi "github.com/go-admin-kit/services/bpm/internal/api"
)

// MountRoutes registers bpm-service HTTP routes onto r without requiring a live DB connection.
func MountRoutes(r *gin.Engine) {
	(&bpmapi.Server{}).RegisterRoutes(r)
}
