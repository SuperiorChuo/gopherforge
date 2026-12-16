package main

import (
	"github.com/go-admin-kit/services/shared/pkg/observability"

	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/api/cc"
	"github.com/go-admin-kit/services/cc/internal/authjwt"
	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/metrics"
	"github.com/go-admin-kit/services/shared/pkg/notifyclient"
	"github.com/go-admin-kit/services/shared/pkg/wsticket"
)

func main() {
	cfg := config.Load()
	if cfg.AppEnv != "development" {
		gin.SetMode(gin.ReleaseMode)
	}

	st, err := store.Open(cfg.DSN())
	if err != nil {
		log.Fatalf("db: %v", err)
	}

	// 数据变更审计：坐席/联系人/费率/账户/质检词/风控策略与名单为单行写审计目标。管理面写
	// 方法均已收 ctx（见 internal/store），插件随事务同生共死；话单 ApplyEvent
	// 是 webhook 驱动无 actor，插件静默跳过（刻意不审计 cc_calls）。
	if err := sharedaudit.Register(st.DB(), sharedaudit.Config{Targets: []sharedaudit.Target{
		{Model: &store.Agent{}, Table: "cc_agents", TargetType: "cc_agent", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "UserID", "Extension", "DisplayName"}},
		{Model: &store.Contact{}, Table: "cc_contacts", TargetType: "cc_contact", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "Number", "Name", "Remark"}},
		{Model: &store.CCRate{}, Table: "cc_rates", TargetType: "cc_rate", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "Prefix", "Name", "RatePerMin", "BillingStep", "ConnectFee"}},
		{Model: &store.CCBillingAccount{}, Table: "cc_billing_accounts", TargetType: "cc_billing_account", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "Balance", "CreditLimit", "Status"}},
		{Model: &store.CCQcKeyword{}, Table: "cc_qc_keywords", TargetType: "cc_qc_keyword", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "Word", "Type", "Remark"}},
		// cc_bills 由 GenerateBills 批量 upsert（多租户多行），撞 MaxRows=1 保护模型，不注册。
		{Model: &store.CCAccountTxn{}, Table: "cc_account_txns", TargetType: "cc_account_txn", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "Kind", "Amount", "BalanceAfter", "OperatorID", "Remark"}},
		{Model: &store.CCRiskPolicy{}, Table: "cc_risk_policies", TargetType: "cc_risk_policy", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "OutboundStart", "OutboundEnd", "OutboundWeekdays", "MaxCallsPerNumberPerHour", "MaxCallsPerAgentPerHour", "MaxCallsPerTenantPerMin", "BlockedPrefixes", "MaxRatePerMin"}},
		{Model: &store.CCRiskListEntry{}, Table: "cc_risk_list_entries", TargetType: "cc_risk_list", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "Number", "Match", "ListType", "Remark"}},
	}}); err != nil {
		log.Fatalf("audit trail plugin registration failed: %v", err)
	}

	var wsAllowedOrigins []string
	for _, origin := range strings.Split(cfg.WSAllowedOrigins, ",") {
		if trimmed := strings.TrimSpace(origin); trimmed != "" {
			wsAllowedOrigins = append(wsAllowedOrigins, trimmed)
		}
	}

	srv := &api.Server{
		Store:            st,
		FS:               fsclient.New(cfg.FSAPIBase, cfg.FSAPIToken),
		Secret:           cfg.JWTSecret,
		WebhookSecret:    cfg.WebhookSecret,
		CDRAuth:          cfg.CDRAuth,
		CIDAuth:          cfg.CIDAuth,
		AuthVerifier:     authjwt.NewVerifier(cfg.AuthAPIBase, nil),
		WSAllowedOrigins: wsAllowedOrigins,
		ProductionMode:   cfg.ProductionMode(),
		// 实时事件通道：webhook/cdr 入库后经 hub 广播给坐席浏览器（来电弹屏底座）。
		Hub: hub.New(),
		// TTS/ASR：DB（system_settings cc.tts/cc.asr）热配置优先，env 兜底
		Speech: config.NewSpeechReader(st.DB(), config.SpeechSettings{
			TTSURL: cfg.TTSURL, TTSKey: cfg.TTSKey, TTSModel: cfg.TTSModel, TTSVoice: cfg.TTSVoice,
			ASRURL: cfg.ASRURL, ASRKey: cfg.ASRKey, ASRModel: cfg.ASRModel,
		}),
		// 语义质检 LLM：DB（cc.qc_llm → ai.provider）热配置 + CC_QC_LLM_* 覆盖 + AI_* 兜底
		QCLLM: config.NewQCLLMReader(st.DB(), config.QCLLMSettings{
			Provider: cfg.QCLLMProvider,
			BaseURL:  cfg.QCLLMURL,
			APIKey:   cfg.QCLLMKey,
			Model:    cfg.QCLLMModel,
		}, config.QCLLMSettings{
			Provider: cfg.AIProvider,
			BaseURL:  cfg.AIBaseURL,
			APIKey:   cfg.AIAPIKey,
			Model:    cfg.AIChatModel,
		}),
		// 软电话配置：DB（system_settings cc.webphone）热配置优先，env 兜底
		WebPhone:       config.NewWebPhoneReader(st.DB(), cfg.SIPDomain, cfg.SIPWSSURL, cfg.ICEServersJSON),
		InternalToken:  cfg.InternalToken,
		SIPDomain:      cfg.SIPDomain,
		SIPWSSURL:      cfg.SIPWSSURL,
		ICEServersJSON: cfg.ICEServersJSON,
		AutoQCEnabled:  cfg.AutoQCEnabled,
		WSTickets:      wsticket.NewStore(),
	}
	log.Printf("cc-service fs_api=%q webhook_signed=%v", cfg.FSAPIBase, cfg.WebhookSecret != "")

	// OpenTelemetry tracing (noop when TRACING_ENABLED != "true").
	shutdownTracing, err := observability.InitTracerFromEnv(context.Background(), "cc")
	if err != nil {
		log.Printf("cc-service tracing init failed (noop fallback): %v", err)
	}
	defer func() { _ = shutdownTracing(context.Background()) }()

	r := gin.New()
	r.Use(observability.GinTracing("cc", "request_id"))
	// HTTP 指标（GET /metrics，Prometheus 抓取）；先于 Logger 注册，抓取不刷访问日志
	metrics.Install(r)
	// 健康探针每 10s 一次；成功探测不进访问日志，失败（>=400）仍记录
	r.Use(gin.Recovery(), gin.LoggerWithConfig(gin.LoggerConfig{
		Skip: func(c *gin.Context) bool {
			p := c.Request.URL.Path
			return c.Writer.Status() < 400 &&
				(strings.HasSuffix(p, "/health/live") || strings.HasSuffix(p, "/health/ready"))
		},
	}))

	srv.RegisterRoutes(r)

	// 后台循环：余额预警/欠费自动冻结（每小时）+ 日常维护（webhook 日志清理、
	// 每月 1 号自动出账，每日）。notify 未配置时通知静默跳过，扫描与清理照常。
	loopCtx, loopCancel := context.WithCancel(context.Background())
	notify := notifyclient.New(cfg.NotifyAPIBase, cfg.NotifyInternalToken)
	go srv.RunBalanceWarnLoop(loopCtx, notify, api.BalanceWarnOptions{
		ThresholdFen: cfg.BalanceWarnFen,
		WarnUserID:   cfg.BalanceWarnUserID,
		AutoFreeze:   cfg.AutoFreeze,
	})
	go srv.RunHousekeepingLoop(loopCtx, notify, cfg.BalanceWarnUserID, cfg.WebhookLogKeepDays)
	// 录音转写异步消费（同步转写会把整段 wav 读进内存，两个并发即打爆 256M 限额）。
	// 并发上限默认 1：转写是 IO 等待型但内存与 ASR 配额都要收着走。
	go srv.RunTranscribeLoop(loopCtx, api.TranscribeWorkerOptions{
		Concurrency: cfg.TranscribeConcurrency,
	})
	go srv.RunVoiceNotifyLoop(loopCtx)
	go srv.RunSettlementLoop(loopCtx)

	httpSrv := &http.Server{
		Addr:              ":" + cfg.AppPort,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Printf("cc-service listening on :%s", cfg.AppPort)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	sh := graceful.New(graceful.WithTimeout(10 * time.Second))
	sh.Register("workers", func(ctx context.Context) error {
		loopCancel()
		return nil
	})
	sh.Register("http", func(ctx context.Context) error {
		return httpSrv.Shutdown(ctx)
	})
	if err := sh.WaitAndShutdown(); err != nil {
		log.Printf("cc graceful shutdown: %v", err)
	}
}
