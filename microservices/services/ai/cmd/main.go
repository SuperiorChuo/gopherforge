package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/ai/internal/agentadapter"
	"github.com/go-admin-kit/services/ai/internal/agentcore"
	aiclient "github.com/go-admin-kit/services/ai/internal/ai"
	"github.com/go-admin-kit/services/ai/internal/api"
	aihandler "github.com/go-admin-kit/services/ai/internal/api/ai"
	"github.com/go-admin-kit/services/ai/internal/config"
	"github.com/go-admin-kit/services/ai/internal/dao"
	aidao "github.com/go-admin-kit/services/ai/internal/dao/ai"
	authDAO "github.com/go-admin-kit/services/ai/internal/dao/auth"
	systemDAO "github.com/go-admin-kit/services/ai/internal/dao/system"
	"github.com/go-admin-kit/services/ai/internal/middleware"
	localmodel "github.com/go-admin-kit/services/ai/internal/model"
	"github.com/go-admin-kit/services/ai/internal/pkg"
	"github.com/go-admin-kit/services/ai/internal/pkg/runtimeconfig"
	aisvc "github.com/go-admin-kit/services/ai/internal/service/ai"
	authsvc "github.com/go-admin-kit/services/ai/internal/service/auth"
	systemsvc "github.com/go-admin-kit/services/ai/internal/service/system"
	aiv1 "github.com/go-admin-kit/services/api/gen/ai/v1"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/bootstrap"
	"github.com/go-admin-kit/services/shared/pkg/database"
	"github.com/go-admin-kit/services/shared/pkg/dbschema"
	"github.com/go-admin-kit/services/shared/pkg/envsecret"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/grpcx"
	"github.com/go-admin-kit/services/shared/pkg/identityclient"
	"github.com/go-admin-kit/services/shared/pkg/jwt"
	"github.com/go-admin-kit/services/shared/pkg/logger"
	model "github.com/go-admin-kit/services/shared/pkg/model"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"github.com/go-admin-kit/services/shared/pkg/redis"
	sharedapi "github.com/go-admin-kit/services/shared/pkg/sharedapi"
	tenantscope "github.com/go-admin-kit/services/shared/pkg/tenant"
	"github.com/go-admin-kit/services/shared/pkg/webhookx"
)

func main() {
	bootstrap.Main(run)
}

func run(ctx context.Context) error {
	if err := config.Load(); err != nil {
		return fmt.Errorf("config load failed: %w", err)
	}
	jwt.SetConfig(jwt.JWTConfig{
		Secret:               config.Cfg.JWT.Secret,
		PreviousSecrets:      jwt.ParsePreviousSecrets(envsecret.Get("JWT_PREVIOUS_SECRETS", "")),
		Issuer:               config.Cfg.JWT.Issuer,
		AccessTokenExpire:    config.Cfg.JWT.AccessTokenExpire,
		RefreshTokenExpire:   config.Cfg.JWT.RefreshTokenExpire,
		RefreshTokenRotation: config.Cfg.JWT.RefreshTokenRotation,
	})

	logCfg := config.Cfg.Logger
	defer bootstrap.SetupLogger(logCfg.FilePath, logCfg.Level, logCfg.MaxSize, logCfg.MaxBackups, logCfg.MaxAge)()

	closeDB, err := bootstrap.SetupDatabase(database.Config{
		DSN:                    config.Cfg.Database.GetDSN(),
		Host:                   config.Cfg.Database.Host,
		Port:                   config.Cfg.Database.Port,
		DBName:                 config.Cfg.Database.DBName,
		MaxIdleConns:           config.Cfg.Database.MaxIdleConns,
		MaxOpenConns:           config.Cfg.Database.MaxOpenConns,
		ConnMaxLifetimeSeconds: config.Cfg.Database.ConnMaxLifetimeSeconds,
		ConnMaxIdleTimeSeconds: config.Cfg.Database.ConnMaxIdleTimeSeconds,
	})
	if err != nil {
		return err
	}
	if err := authz.RegisterDataScopePlugin(database.DB); err != nil {
		return fmt.Errorf("data scope plugin registration failed: %w", err)
	}
	authz.SetDefaultDB(database.DB)
	registerAuthzScopedModels()
	if err := tenantscope.Register(database.DB); err != nil {
		return fmt.Errorf("tenant scope plugin registration failed: %w", err)
	}
	consoleSessionService := authsvc.NewConsoleSessionServiceWithDB(database.DB)
	middleware.SetAuthMiddlewareDependencies(middleware.AuthMiddlewareDependencies{
		Users:           authDAO.NewUserDAO(database.DB),
		Permissions:     authDAO.NewPermissionDAO(database.DB),
		ConsoleSessions: &consoleSessionService,
	})
	authz.SetPersistence(authz.Persistence{
		Users:       authDAO.NewUserDAO(database.DB),
		Permissions: authDAO.NewPermissionDAO(database.DB),
		DataScope:   authz.NewDatabaseDataScopeStore(database.DB),
	})
	runtimeconfig.SetSecurityPolicyStore(systemDAO.NewSettingDAO(database.DB))
	runtimeconfig.SetAIProviderStore(systemDAO.NewSettingDAO(database.DB))
	defer closeDB()

	closeRedis, err := bootstrap.SetupRedis(redis.Config{
		Host:     config.Cfg.Redis.Host,
		Port:     config.Cfg.Redis.Port,
		Password: config.Cfg.Redis.Password,
		DB:       config.Cfg.Redis.DB,
		PoolSize: config.Cfg.Redis.PoolSize,
	})
	if err != nil {
		return err
	}
	authz.SetRemoteCache(authz.NewGoRedisRemoteCache(redis.Client))
	defer closeRedis()

	lifecycleCtx, cancelLifecycle := context.WithCancel(ctx)
	defer cancelLifecycle()

	// Persist operation logs for the admin CRUD this service now owns.
	operationLogService := systemsvc.NewOperationLogServiceWithDB(database.DB)
	operationLogDone := middleware.StartOperationLogProcessor(lifecycleCtx, &operationLogService)
	defer func() {
		if err := bootstrap.StopOperationLogProcessor(cancelLifecycle, operationLogDone, 5*time.Second); err != nil {
			logger.Warn("operation log processor shutdown timeout", logger.Err(err))
		}
	}()

	// Warm up the runtime security policy cache; failures fall back to the
	// static config defaults on first request.
	if err := runtimeconfig.DefaultSecurityPolicyReader().Refresh(ctx); err != nil {
		logger.Warn("security policy warmup failed", logger.Err(err))
	}

	runtimeConfigListener, err := runtimeconfig.StartInvalidationListener(lifecycleCtx)
	if err != nil {
		logger.Warn("runtime config invalidation listener start failed", logger.Err(err))
	} else {
		defer func() {
			if err := runtimeConfigListener.Close(); err != nil {
				logger.Warn("runtime config invalidation listener close failed", logger.Err(err))
			}
		}()
	}

	tracingCfg := config.Cfg.Observability.Tracing
	shutdownTracing, err := bootstrap.InitTracing(ctx, bootstrap.TracingOptions{
		Enabled:      tracingCfg.Enabled,
		ServiceName:  tracingCfg.ServiceName,
		Environment:  tracingCfg.Environment,
		OTLPEndpoint: tracingCfg.OTLPEndpoint,
		SampleRatio:  tracingCfg.SampleRatio,
	})
	if err != nil {
		return err
	}
	if tracingCfg.Enabled {
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := shutdownTracing(ctx); err != nil {
				logger.Error("tracing shutdown failed", logger.Err(err))
			}
		}()
	}

	router, err := bootstrap.NewRouter(bootstrap.RouterOptions{
		Env:             config.Cfg.App.Env,
		TrustedProxies:  config.Cfg.Security.TrustedProxies,
		RequestIDHeader: config.Cfg.Observability.RequestIDHeader,
		Tracing: bootstrap.TracingOptions{
			Enabled:     tracingCfg.Enabled,
			ServiceName: tracingCfg.ServiceName,
		},
		SecurityHeaders: config.Cfg.Security.Headers.Enabled,
		SecurityHSTS:    config.Cfg.Security.Headers.HSTS,
		InstallMetrics:  true,
		DB:              database.DB,
		RateLimiter:     middleware.DynamicRateLimit(runtimeconfig.DefaultSecurityPolicyReader()),
		AfterError:      []gin.HandlerFunc{sharedaudit.AuditHeaderMiddleware()},
		CORS: bootstrap.CORSOptions{
			AllowOrigins:     config.Cfg.CORS.AllowOrigins,
			AllowMethods:     config.Cfg.CORS.AllowMethods,
			AllowHeaders:     config.Cfg.CORS.AllowHeaders,
			ExposeHeaders:    config.Cfg.CORS.ExposeHeaders,
			AllowCredentials: config.Cfg.CORS.AllowCredentials,
			MaxAgeHours:      config.Cfg.CORS.MaxAge,
		},
	})
	if err != nil {
		return err
	}

	// 初始化加密器（用于 API Key 加密存储）
	encryptor, err := pkg.NewEncryptor(config.Cfg.Encryption.Key)
	if err != nil {
		return fmt.Errorf("encryptor initialization failed: %w", err)
	}

	// 初始化 AI 模型配置管理
	modelDAO := dao.NewAIModelDAO(database.DB)
	usageLogDAO := dao.NewAIUsageLogDAO(database.DB)
	quotaDAO := dao.NewAIQuotaDAO(database.DB)

	modelService := aisvc.NewAIModelService(modelDAO, encryptor)
	usageService := aisvc.NewAIUsageService(usageLogDAO)
	quotaService := aisvc.NewAIQuotaService(quotaDAO)

	// 配额检查中间件：必须挂载在 /api/v1/ai 的 AuthMiddleware 之后，才能读到 user_id / tenant_id。
	quotaChecker := middleware.NewAIQuotaChecker(quotaService, usageLogDAO, database.DB)

	// Assemble the AI provider stack. Settings resolve per request from the
	// ai.provider system setting layered over AI_* env vars, so console edits
	// apply without a restart. An unconfigured provider keeps the service
	// running (health checks included) while AI endpoints return 503.
	aiSettingsReader := runtimeconfig.DefaultAIProviderReader()
	if err := aiSettingsReader.Refresh(ctx); err != nil {
		logger.Warn("AI provider settings warmup failed", logger.Err(err))
	}
	resolveAIOptions := func(ctx context.Context) aiclient.Options {
		s := aiSettingsReader.AIProviderSettings(ctx)
		return aiclient.Options{
			Provider:      s.Provider,
			BaseURL:       s.BaseURL,
			APIKey:        s.APIKey,
			ChatModel:     s.ChatModel,
			EmbedModel:    s.EmbedModel,
			ImageModel:    s.ImageModel,
			EmbedProvider: s.EmbedProvider,
			EmbedBaseURL:  s.EmbedBaseURL,
			EmbedAPIKey:   s.EmbedAPIKey,
		}
	}
	providers := aiclient.NewDynamicProviders(resolveAIOptions)
	modelRouter := aisvc.NewModelRouter(modelService, providers)
	modelRouter.SetRedis(redis.Client)
	configuredFunc := func(ctx context.Context) bool {
		return aiSettingsReader.AIProviderSettings(ctx).Configured() || modelRouter.HasConfiguredModel(ctx, "")
	}
	knowledgeSvc := aisvc.NewKnowledgeServiceWithDB(database.DB, providers)
	knowledgeSvc.SetModelRouter(modelRouter)
	knowledgeSvc.SetUsageService(usageService)
	insightSvc := aisvc.NewInsightServiceWithDB(database.DB, providers)
	insightSvc.SetModelRouter(modelRouter)
	configureSchema, err := dbschema.StartupDDL(database.DB)
	if err != nil {
		return err
	}
	if configureSchema {
		if err := database.DB.AutoMigrate(
			&localmodel.AIGeneratedImage{},
			&localmodel.AIMessageFeedback{},
			&localmodel.AIAgentTrigger{},
			&localmodel.AIAgentEvalSuite{},
			&localmodel.AIAgentEvalRun{},
			&localmodel.AgentMemory{},
			&localmodel.AIDocumentChunk{},
			&localmodel.AIKBIngestJob{},
			&localmodel.AIWorkflow{},
			&localmodel.AIWorkflowRun{},
			&agentcore.AgentReleaseChannel{},
		); err != nil {
			logger.Warn("ai studio automigrate failed", logger.Err(err))
		}
		if err := aidao.EnsureKBV2SchemaIndexes(database.DB); err != nil {
			logger.Warn("kb v2 index ensure failed", logger.Err(err))
		}
	}
	imageStore := aisvc.NewImageStore(database.DB)
	handler := aihandler.NewHandler(
		func(ctx context.Context) aihandler.StatusInfo {
			s := aiSettingsReader.AIProviderSettings(ctx)
			providerName := s.Provider
			if providerName != "anthropic" && providerName != "azure" {
				providerName = "openai" // factory 对未知/空名回落 OpenAI 兼容客户端
			}
			return aihandler.StatusInfo{
				Configured: s.Configured(),
				Provider:   providerName,
				ChatModel:  s.ChatModel,
				EmbedModel: s.EmbedModel,
				ImageModel: s.ImageModel,
			}
		},
		aisvc.NewChatServiceWithDB(database.DB, providers),
		knowledgeSvc,
		insightSvc,
	)
	handler.SetModelRouter(modelRouter)
	handler.SetImageStore(imageStore)
	identityAPIBase := strings.TrimSpace(os.Getenv("IDENTITY_API_BASE"))
	if identityAPIBase == "" {
		identityAPIBase = "http://go-admin-kit-identity:8083"
	}
	if idClient, err := identityclient.New(identityAPIBase, envsecret.Get("INTERNAL_TOKEN", "")); err == nil {
		handler.SetIdentityClient(idClient)
	} else {
		logger.Warn("ai identity client initialization failed", logger.Err(err))
	}
	// Phase 3：ai 知识库检索 gRPC server（Consul 发现，供 im 机器人 RAG 调）。
	go startAiGRPC(knowledgeSvc, configuredFunc)
	if !aiSettingsReader.AIProviderSettings(ctx).Configured() {
		logger.Warn("AI provider is not configured; AI endpoints return 503 until an API key is set in system settings or AI_API_KEY")
	}

	// 注入 usage service 到 handler（用于自动记录 AI 调用）
	handler.SetUsageService(usageService)
	handler.SetModelService(modelService)
	handler.SetGatewayService(aisvc.NewGatewayService(database.DB, redis.Client))
	toolsService := aisvc.NewToolsService(database.DB, encryptor)
	defer toolsService.Close()
	handler.SetToolsService(toolsService)

	modelHandler := aihandler.NewAIModelHandler(modelService)
	usageHandler := aihandler.NewAIUsageHandler(usageService)
	quotaHandler := aihandler.NewAIQuotaHandler(quotaService)

	// 通用配额守卫：按 tenant/user 判定，与控制台自身的 AI 配额同一套配置。
	aiQuotaGuard := aisvc.NewQuotaGuard(quotaService, usageLogDAO, time.Now)

	// Agent Kernel 仅依赖通用 Port。模型目录、配额、用量和知识库都在组合根
	// 适配；agentcore 不导入 Hermes、供应商协议或具体 Runtime。
	agentTools := agentcore.NewToolRegistry()
	if err := agentadapter.RegisterKnowledgeSearch(agentTools, func(ctx context.Context, query string, topK int) (any, error) {
		res, err := knowledgeSvc.SearchWithOptions(ctx, aisvc.HybridSearchRequest{
			Query: query,
			TopK:  topK,
		})
		if err != nil {
			return nil, err
		}
		return agentadapter.KnowledgeHybridOutput{
			Matches:        res.Matches,
			Mode:           res.Mode,
			EffectiveMode:  res.EffectiveMode,
			Degraded:       res.Degraded,
			DegradedReason: res.DegradedReason,
			Terms:          res.Terms,
			Citations:      res.Citations,
		}, nil
	}); err != nil {
		return fmt.Errorf("agent knowledge tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterKnowledgeAgenticSearch(agentTools, func(ctx context.Context, in agentadapter.KnowledgeAgenticSearchInput) (any, error) {
		return knowledgeSvc.AgenticSearch(ctx, aisvc.AgenticSearchRequest{
			Query:        in.Query,
			TopK:         in.TopK,
			CollectionID: in.CollectionID,
			Tags:         in.Tags,
			MinScore:     in.MinScore,
			MaxHops:      in.MaxHops,
		})
	}); err != nil {
		return fmt.Errorf("agent kb_agentic_search tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterKnowledgeListDocuments(agentTools, func(ctx context.Context, page, pageSize int) ([]agentadapter.KnowledgeDocumentSummary, int64, error) {
		docs, total, err := knowledgeSvc.ListDocuments(ctx, pagination.PageRequest{Page: page, PageSize: pageSize})
		if err != nil {
			return nil, 0, err
		}
		summaries := make([]agentadapter.KnowledgeDocumentSummary, 0, len(docs))
		for _, doc := range docs {
			summaries = append(summaries, agentadapter.KnowledgeDocumentSummary{
				ID: doc.ID, Title: doc.Title, ChunkCount: doc.ChunkCount, UpdatedAt: doc.UpdatedAt,
			})
		}
		return summaries, total, nil
	}); err != nil {
		return fmt.Errorf("agent kb_list_documents tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterKnowledgeGetDocument(agentTools, func(ctx context.Context, documentID uint) (*agentadapter.KnowledgeDocumentDetail, error) {
		doc, err := knowledgeSvc.GetDocument(ctx, documentID)
		if err != nil {
			return nil, err
		}
		return &agentadapter.KnowledgeDocumentDetail{
			ID: doc.ID, Title: doc.Title, Content: doc.Content, ChunkCount: doc.ChunkCount, UpdatedAt: doc.UpdatedAt,
		}, nil
	}); err != nil {
		return fmt.Errorf("agent kb_get_document tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterAIUsageSummary(agentTools, func(ctx context.Context, startTime, endTime time.Time, tenantID uint64) (*agentadapter.TenantUsageSummary, error) {
		summary, err := usageService.GetUsageSummary(ctx, startTime, endTime, nil, &tenantID)
		if err != nil {
			return nil, err
		}
		if summary == nil {
			return &agentadapter.TenantUsageSummary{}, nil
		}
		return &agentadapter.TenantUsageSummary{
			TotalRequests:   summary.TotalRequests,
			SuccessRequests: summary.SuccessRequests,
			TotalTokens:     summary.TotalTokens,
			TotalCost:       summary.TotalCost,
		}, nil
	}, time.Now); err != nil {
		return fmt.Errorf("agent ai_usage_summary tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterCurrentTime(agentTools, time.Now); err != nil {
		return fmt.Errorf("agent current_time tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterCalculator(agentTools); err != nil {
		return fmt.Errorf("agent calculate tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterKnowledgeSaveDocument(agentTools, func(ctx context.Context, title, content string, uploaderID uint) (*agentadapter.KnowledgeDocumentSaveResult, error) {
		var (
			res *aisvc.CreateDocumentResult
			err error
		)
		if execMeta, ok := agentcore.ToolExecutionMetaFromContext(ctx); ok && strings.TrimSpace(execMeta.IdempotencyKey) != "" {
			res, err = knowledgeSvc.CreateDocumentIdempotent(
				ctx, title, content, uploaderID,
				"agent_tool", "agent-tool:"+strings.TrimSpace(execMeta.IdempotencyKey),
			)
		} else {
			res, err = knowledgeSvc.CreateDocument(ctx, title, content, uploaderID)
		}
		if err != nil {
			return nil, err
		}
		return &agentadapter.KnowledgeDocumentSaveResult{ID: res.ID, ChunkCount: res.ChunkCount}, nil
	}); err != nil {
		return fmt.Errorf("agent kb_save_document tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterMonitorServicesHealth(agentTools, nil); err != nil {
		return fmt.Errorf("agent monitor_services_health tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterNotifySendInbox(agentTools, os.Getenv("NOTIFY_API_BASE"), os.Getenv("NOTIFY_INTERNAL_TOKEN")); err != nil {
		return fmt.Errorf("agent notify_send_inbox tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterBPMStartProcess(agentTools, os.Getenv("BPM_API_BASE"), os.Getenv("BPM_INTERNAL_TOKEN")); err != nil {
		return fmt.Errorf("agent bpm_start_process tool registration failed: %w", err)
	}
	generateAndPersistImage := func(ctx context.Context, in agentadapter.GenerateImageToolInput) (agentadapter.GenerateImageToolResult, error) {
		explicitModel := in.ModelID > 0 || in.Model != ""
		if !explicitModel && !modelRouter.HasConfiguredModel(ctx, localmodel.AIOperationImage) {
			legacy := aiSettingsReader.AIProviderSettings(ctx)
			if !legacy.Configured() || legacy.Provider == "anthropic" {
				return agentadapter.GenerateImageToolResult{}, fmt.Errorf(
					"当前未配置支持生图（image）能力的模型，请在「AI 模型配置」中启用生图模型（或为模型勾选混合 image 能力）",
				)
			}
		}
		imgRes, resolvedModel, err := insightSvc.GenerateImageWithModel(ctx, in.Prompt, aiclient.ImageOptions{
			Size: in.Size,
			N:    in.N,
		}, in.ModelID, in.Model)
		if err != nil {
			return agentadapter.GenerateImageToolResult{}, err
		}
		meta := agentadapter.ChatConversationMetaFromContext(ctx)
		if meta.UserID == 0 {
			if execMeta, ok := agentcore.ToolExecutionMetaFromContext(ctx); ok {
				meta.UserID = uint(execMeta.ActorID)
			}
		}
		urls := imageStore.PersistImageResult(ctx, meta.UserID, meta.ConversationID, resolvedModel, in.Prompt, imgRes)
		items := make([]agentadapter.GeneratedImageItem, 0, len(urls))
		for _, u := range urls {
			items = append(items, agentadapter.GeneratedImageItem{
				URL:    u,
				Prompt: in.Prompt,
				Model:  resolvedModel,
				Size:   in.Size,
			})
		}
		return agentadapter.GenerateImageToolResult{
			Images: items,
			Model:  resolvedModel,
		}, nil
	}
	if err := agentadapter.RegisterGenerateImage(agentTools, generateAndPersistImage); err != nil {
		return fmt.Errorf("agent generate_image tool registration failed: %w", err)
	}
	memoryService := aisvc.NewMemoryService(database.DB, modelRouter)
	if err := agentadapter.RegisterMemoryTools(agentTools, memoryService); err != nil {
		return fmt.Errorf("agent memory tool registration failed: %w", err)
	}
	if err := agentadapter.RegisterMCPReadResource(agentTools, func(ctx context.Context, serverID uint, uri string) (any, error) {
		return toolsService.ReadMCPResource(ctx, serverID, uri)
	}); err != nil {
		return fmt.Errorf("agent mcp_read_resource tool registration failed: %w", err)
	}
	handler.SetMemoryService(memoryService)
	agentTools.SetDynamicProvider(toolsService)
	handler.SetToolRegistry(agentTools)
	handler.SetChatImageGenerator(generateAndPersistImage)
	agentModels := agentadapter.NewModelPort(
		func(ctx context.Context, modelID uint64) (*agentadapter.ModelConfig, error) {
			configuredModel, err := modelService.GetModel(ctx, modelID)
			if err != nil {
				return nil, err
			}
			return &agentadapter.ModelConfig{
				ID: configuredModel.ID, Name: configuredModel.Name, Provider: configuredModel.Provider,
				BaseURL: configuredModel.BaseURL, APIKey: configuredModel.APIKey,
				Enabled:        configuredModel.Status == localmodel.AIModelStatusEnabled,
				ModelConfig:    configuredModel.ModelConfig,
				CostPer1KInput: configuredModel.CostPer1KInput, CostPer1KOutput: configuredModel.CostPer1KOutput,
			}, nil
		},
		func(ctx context.Context, actorID uint64, tenantID uint) error {
			return aiQuotaGuard.Check(ctx, uint(actorID), tenantID)
		},
		func(ctx context.Context, record agentadapter.UsageRecord) error {
			promptTokens, completionTokens, totalTokens, latencyMS := record.InputTokens, record.OutputTokens, record.TotalTokens, record.LatencyMS
			userID, tenantID := record.ActorID, uint64(record.TenantID)
			return usageService.RecordUsage(ctx, &localmodel.AIUsageLog{
				ModelID: record.ModelID, ModelName: record.ModelName, UserID: &userID, TenantID: &tenantID,
				Operation: localmodel.AIOperationAgent, PromptTokens: &promptTokens, CompletionTokens: &completionTokens,
				TotalTokens: &totalTokens, Cost: record.Cost, LatencyMs: &latencyMS, Status: record.Status,
				ErrorMsg: record.ErrorMessage, RequestID: fmt.Sprintf("agent-run-%d", record.RunID), CreatedAt: time.Now().UTC(),
			})
		},
		func(err error) { logger.Warn("agent usage record failed", logger.Err(err)) },
	)
	agentStreamHub := agentcore.NewRunStreamHubWithRedis(lifecycleCtx, redis.Client)
	agentWorkNotifier := agentcore.NewRedisWorkNotifier(lifecycleCtx, redis.Client)
	agentRepository := agentcore.NewRepository(database.DB)
	agentService := agentcore.NewService(agentRepository, agentModels, agentTools)
	agentService.SetStreamHub(agentStreamHub)
	agentService.SetWorkNotifier(agentWorkNotifier)
	agentService.SetMemoryProvider(memoryService)
	handler.SetAgentService(agentService)
	studioService := aisvc.NewAgentStudioService(database.DB, agentService)
	studioService.SetModelRouter(modelRouter)
	handler.SetAgentStudioService(studioService)
	workflowService := aisvc.NewWorkflowService(database.DB, agentService, agentTools, modelRouter)
	handler.SetWorkflowService(workflowService)

	// Background loop: durable KB ingestion / embedding-migration worker
	kbIngestWorker := aisvc.NewKBIngestWorker(&knowledgeSvc, aisvc.KBIngestWorkerConfig{
		PollInterval:  2 * time.Second,
		LeaseDuration: 2 * time.Minute,
		URLPolicy:     webhookx.Policy{AllowHTTP: true, AllowPrivate: false},
		OnError:       func(err error) { logger.Warn("kb ingest worker job failed", logger.Err(err)) },
	})
	go kbIngestWorker.Run(lifecycleCtx)

	// Background loop: periodic URL document incremental sync (every 5m)
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		policy := webhookx.Policy{AllowHTTP: true, AllowPrivate: false}
		for {
			select {
			case <-lifecycleCtx.Done():
				return
			case <-ticker.C:
				checked, synced := knowledgeSvc.SyncDueURLDocuments(lifecycleCtx, policy, 20)
				if synced > 0 {
					logger.Info("kb url auto-sync completed", logger.Int("checked", checked), logger.Int("synced", synced))
				}
			}
		}
	}()

	// Background loop: Agent scheduled triggers & stale eval run reaper
	go func() {
		if reaped, err := studioService.ReapStaleEvalRuns(lifecycleCtx, 15*time.Minute); err == nil && reaped > 0 {
			logger.Warn("reaped stale agent eval runs on startup", logger.Int("count", int(reaped)))
		}
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-lifecycleCtx.Done():
				return
			case <-ticker.C:
				if fired := studioService.FireDueScheduledTriggers(lifecycleCtx, 20); fired > 0 {
					logger.Info("agent scheduled triggers fired", logger.Int("fired", fired))
				}
				if reaped, err := studioService.ReapStaleEvalRuns(lifecycleCtx, 15*time.Minute); err == nil && reaped > 0 {
					logger.Warn("reaped stale agent eval runs", logger.Int("count", int(reaped)))
				}
			}
		}
	}()
	workerConcurrency := bootstrap.EnvInt("AGENT_WORKER_CONCURRENCY", 8)
	if workerConcurrency < 1 {
		workerConcurrency = 1
	} else if workerConcurrency > 64 {
		workerConcurrency = 64
	}
	for i := 0; i < workerConcurrency; i++ {
		agentWorker := agentcore.NewWorker(agentRepository, agentModels, agentTools, agentcore.WorkerConfig{
			PollInterval: 2 * time.Second, LeaseDuration: 30 * time.Second,
			StreamHub: agentStreamHub, WorkNotifier: agentWorkNotifier,
			OnError: func(err error) { logger.Warn("agent worker iteration failed", logger.Err(err)) },
		})
		go agentWorker.Run(lifecycleCtx)
	}

	api.SetupRoutesWithDeps(
		router,
		sharedapi.Dependencies{DB: database.DB, Redis: redis.Client},
		handler,
		modelHandler,
		usageHandler,
		quotaHandler,
		quotaChecker.CheckQuota(),
	)

	return bootstrap.ListenAndServe(ctx, bootstrap.ServerOptions{
		Port:    config.Cfg.App.Port,
		Name:    config.Cfg.App.Name,
		Version: config.Cfg.App.Version,
		Env:     config.Cfg.App.Env,
		Handler: router,
	}, graceful.New(graceful.WithTimeout(15*time.Second)))
}

// startAiGRPC 启动 ai 知识库检索 gRPC 服务并注册 Consul（Phase 3）。
// CONSUL_ADDR=disabled 时跳过注册；注册失败仅告警不阻断 HTTP。
func startAiGRPC(knowledge aisvc.KnowledgeService, configured func(context.Context) bool) {
	port := bootstrap.EnvInt("GRPC_PORT", 9087)
	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		logger.Warn("ai grpc listen failed", logger.Err(err))
		return
	}
	grpcSrv := grpcx.NewServer()
	aiv1.RegisterAiServiceServer(grpcSrv, api.NewAiGRPC(knowledge, configured))
	go func() { _ = grpcSrv.Serve(lis) }()
	logger.Info("ai grpc server started", logger.Int("port", port))

	if consulAddr := os.Getenv("CONSUL_ADDR"); consulAddr != "disabled" {
		host := grpcx.LocalIP()
		if host == "" {
			host = "127.0.0.1"
		}
		if deregister, regErr := grpcx.Register(consulAddr, grpcx.Instance{
			ServiceName: "ai-service",
			Host:        host,
			Port:        port,
		}); regErr == nil {
			defer deregister()
		}
	}
	select {}
}

func registerAuthzScopedModels() {
	authz.RegisterScopedModel(reflect.TypeOf(model.File{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.LoginLog{}), authz.ScopeByOwner)
	authz.RegisterScopedModel(reflect.TypeOf(localmodel.OperationLog{}), authz.ScopeByOwner)
}
