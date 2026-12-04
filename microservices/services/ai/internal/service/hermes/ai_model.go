package service

import (
	"github.com/go-admin-kit/services/ai/internal/dao"
	"github.com/go-admin-kit/services/ai/internal/pkg"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
)

// 通用模型、用量与配额服务已迁至 internal/service/ai；保留类型别名与构造转发，
// 供软下线保留的 Hermes 代码及既有单测继续编译通过。
type (
	AIModelService      = aisvc.AIModelService
	AIModelUsagePricing = aisvc.AIModelUsagePricing
	AIUsageService      = aisvc.AIUsageService
	AIQuotaService      = aisvc.AIQuotaService
)

func NewAIModelService(modelDAO *dao.AIModelDAO, encryptor *pkg.Encryptor) *AIModelService {
	return aisvc.NewAIModelService(modelDAO, encryptor)
}

func NewAIUsageService(usageDAO *dao.AIUsageLogDAO) *AIUsageService {
	return aisvc.NewAIUsageService(usageDAO)
}

func NewAIQuotaService(quotaDAO *dao.AIQuotaDAO) *AIQuotaService {
	return aisvc.NewAIQuotaService(quotaDAO)
}
