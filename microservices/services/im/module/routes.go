// Package module exposes im-service route mounting for OpenAPI generation and composition.
package module

import (
	"github.com/gin-gonic/gin"
	imapi "github.com/go-admin-kit/services/im/internal/api/im"
)

// MountRoutes registers im-service HTTP routes onto r without requiring a live DB connection.
func MountRoutes(r *gin.Engine) {
	(&imapi.Server{}).RegisterRoutes(r)
}
