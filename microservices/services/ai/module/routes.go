// Package module exposes ai-service route mounting for OpenAPI generation and composition.
package module

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/ai/internal/api"
	aihandler "github.com/go-admin-kit/services/ai/internal/api/ai"
	aiservice "github.com/go-admin-kit/services/ai/internal/service/ai"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
)

// MountRoutes registers ai-service HTTP routes onto r without requiring a live DB connection.
func MountRoutes(r *gin.Engine) {
	handler := aihandler.NewHandler(
		func(context.Context) aihandler.StatusInfo { return aihandler.StatusInfo{} },
		aiservice.ChatService{},
		aiservice.KnowledgeService{},
		aiservice.InsightService{},
	)
	api.SetupRoutesWithDeps(
		r,
		sharedapi.Dependencies{},
		handler,
		aihandler.NewAIModelHandler(nil),
		aihandler.NewAIUsageHandler(nil),
		aihandler.NewAIQuotaHandler(nil),
	)
}
