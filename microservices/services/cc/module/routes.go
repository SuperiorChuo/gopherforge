// Package module exposes cc-service route mounting for OpenAPI generation and composition.
package module

import (
	"github.com/gin-gonic/gin"
	ccapi "github.com/go-admin-kit/services/cc/internal/api/cc"
)

// MountRoutes registers cc-service HTTP routes onto r without requiring a live DB connection.
func MountRoutes(r *gin.Engine) {
	(&ccapi.Server{}).RegisterRoutes(r)
}
