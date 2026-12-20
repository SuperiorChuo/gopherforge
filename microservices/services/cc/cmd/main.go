package main

import (
	"github.com/go-admin-kit/services/shared/pkg/observability"

	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/cc/internal/acd"
	"github.com/go-admin-kit/services/cc/internal/api/cc"
	"github.com/go-admin-kit/services/cc/internal/authjwt"
	"github.com/go-admin-kit/services/cc/internal/config"
	"github.com/go-admin-kit/services/cc/internal/dialer"
	"github.com/go-admin-kit/services/cc/internal/fsclient"
	"github.com/go-admin-kit/services/cc/internal/hub"
	ccstorage "github.com/go-admin-kit/services/cc/internal/storage"
	"github.com/go-admin-kit/services/cc/internal/store/cc"
	"github.com/go-admin-kit/services/cc/internal/voicebot"
	"github.com/go-admin-kit/services/cc/internal/voicegw"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/graceful"
	"github.com/go-admin-kit/services/shared/pkg/leader"
	"github.com/go-admin-kit/services/shared/pkg/metrics"
	"github.com/go-admin-kit/services/shared/pkg/notifyclient"
	sharedredis "github.com/go-admin-kit/services/shared/pkg/redis"
	"github.com/go-admin-kit/services/shared/pkg/wsticket"
	goredis "github.com/redis/go-redis/v9"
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

	var recStore ccstorage.RecordingStore
	if cfg.RecordingArchiveEnabled && cfg.RecordingMinIOEndpoint != "" {
		initCtx, initCancel := context.WithTimeout(context.Background(), 5*time.Second)
		ms, msErr := ccstorage.NewMinIO(initCtx, ccstorage.MinIOConfig{
			Endpoint:  cfg.RecordingMinIOEndpoint,
			AccessKey: cfg.RecordingMinIOAccessKey,
			SecretKey: cfg.RecordingMinIOSecretKey,
			Bucket:    cfg.RecordingMinIOBucket,
			UseSSL:    cfg.RecordingMinIOUseSSL,
		})
		initCancel()
		if msErr != nil {
			log.Printf("WARNING: cc recording archive MinIO init failed (falling back to control-api streaming): %v", msErr)
		} else {
			recStore = ms
			log.Printf("cc-service recording archive enabled: minio bucket=%q retention_days=%d", cfg.RecordingMinIOBucket, cfg.RecordingRetentionDays)
		}
	}

	fsClient := fsclient.New(cfg.FSAPIBase, cfg.FSAPIToken)
	turnTTL := time.Duration(cfg.TurnTTLSeconds) * time.Second
	if turnTTL <= 0 {
		turnTTL = config.DefaultTurnTTL
	}

	var acdRedis *goredis.Client
	if cfg.RedisHost != "" {
		rc, _, rerr := sharedredis.NewClient(sharedredis.Config{
			Host:     cfg.RedisHost,
			Port:     cfg.RedisPort,
			Password: cfg.RedisPassword,
			DB:       cfg.RedisDB,
			PoolSize: 16,
		})
		if rerr != nil {
			log.Printf("WARNING: cc redis client init failed (falling back to in-memory ACD/WS state): %v", rerr)
		} else if rc != nil {
			pingCtx, pingCancel := context.WithTimeout(context.Background(), 3*time.Second)
			if perr := rc.Ping(pingCtx).Err(); perr != nil {
				log.Printf("WARNING: cc redis ping failed (falling back to in-memory ACD/WS state): %v", perr)
				_ = rc.Close()
			} else {
				acdRedis = rc
			}
			pingCancel()
		}
	}
	var ticketStore *wsticket.Store
	if acdRedis != nil {
		ticketStore = wsticket.NewStoreWithRedis(acdRedis, "cc:wsticket:")
	} else {
		ticketStore = wsticket.NewStore()
	}

	srv := &api.Server{
		Store:            st,
		FS:               fsClient,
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
		WebPhone:       config.NewWebPhoneReader(st.DB(), cfg.SIPDomain, cfg.SIPWSSURL, cfg.ICEServersJSON).WithTurn(cfg.TurnURLs, cfg.TurnSecret, turnTTL),
		InternalToken:  cfg.InternalToken,
		SIPDomain:      cfg.SIPDomain,
		SIPWSSURL:      cfg.SIPWSSURL,
		ICEServersJSON: cfg.ICEServersJSON,
		TurnURLs:       cfg.TurnURLs,
		TurnSecret:     cfg.TurnSecret,
		TurnTTL:        turnTTL,
		AutoQCEnabled:    cfg.AutoQCEnabled,
		RecordingStore:   recStore,
		WSTickets:        ticketStore,
		SBCEnabled:       cfg.SBCEnabled,
		SBCHost:          cfg.SBCHost,
		SBCWSSURL:        cfg.SBCWSSURL,
		RTPEngineEnabled: cfg.RTPEngineEnabled,
		RTPEngineHost:    cfg.RTPEngineHost,
	}
	if recStore != nil {
		srv.RecordingArchiver = api.NewRecordingArchiver(st, fsClient, recStore, api.RecordingArchiverOptions{
			RetentionDays: cfg.RecordingRetentionDays,
		})
	}
	streamASR := voicegw.NewStreamingASR(voicegw.ASRFactoryConfig{
		Provider: cfg.StreamASRProvider,
		WSURL:    cfg.StreamASRWSURL,
		APIKey:   cfg.StreamASRAPIKey,
		Model:    cfg.StreamASRModel,
		SpeechFn: srv.Speech.Settings,
	})
	kbClient := voicegw.NewKBClient(cfg.AIServiceBaseURL, cfg.AIInternalToken, nil)

	acdState := acd.NewStateBackend(acdRedis)
	srv.ACD = acd.NewEngine(acd.EngineConfig{
		Store: st,
		State: acdState,
		FS:    fsClient,
		Hub:   srv.Hub,
	})
	srv.Dialer = dialer.NewWorker(dialer.WorkerConfig{
		Store: st,
		ACD:   srv.ACD,
		State: acdState,
		FS:    fsClient,
		Hub:   srv.Hub,
	})
	voicebotAgent := voicebot.NewAgentClient(cfg.AIServiceBaseURL, cfg.AIInternalToken, nil)
	voicebotTTS := voicebot.NewOpenAITTSSynthesizer(srv.Speech.Settings, nil)
	voicebotTicket := voicebot.NewTicketClient(cfg.TicketBaseURL, nil)
	srv.VoiceBot = voicebot.NewEngine(voicebot.EngineConfig{
		Store:  st,
		FS:     fsClient,
		Hub:    srv.Hub,
		ACD:    srv.ACD,
		Agent:  voicebotAgent,
		TTS:    voicebotTTS,
		Ticket: voicebotTicket,
	})
	srv.VoiceGW = voicegw.NewGateway(voicegw.GatewayConfig{
		Store:      st,
		Hub:        srv.Hub,
		ASR:        streamASR,
		KB:         kbClient,
		FS:         fsClient,
		MaxStreams: cfg.VoiceMaxStreams,
		OnAMD: func(ctx context.Context, tenantID uint64, callID, amdResult string) {
			srv.Dialer.OnCallEvent(ctx, "call.amd", tenantID, callID, map[string]any{"amd_result": amdResult})
		},
		OnCustomerAudio: srv.VoiceBot.OnCustomerAudioActivity,
		OnTranscript:    srv.VoiceBot.OnLiveTranscript,
	})
	log.Printf("cc-service fs_api=%q webhook_signed=%v voice_asr=%s kb_assist=%v voicebot_ai=%v voicebot_ticket=%v max_streams=%d acd_redis=%v",
		cfg.FSAPIBase, cfg.WebhookSecret != "", streamASR.Name(), kbClient.Enabled(), voicebotAgent.Enabled(), voicebotTicket.Enabled(), cfg.VoiceMaxStreams, acdRedis != nil)

	// OpenTelemetry tracing (noop when TRACING_ENABLED != "true").
	shutdownTracing, err := observability.InitTracerFromEnv(context.Background(), "cc")
	if err != nil {
		log.Printf("cc-service tracing init failed (noop fallback): %v", err)
	}
	defer func() { _ = shutdownTracing(context.Background()) }()

	r := gin.New()
	r.Use(observability.GinTracing("cc", "request_id"))
	// HTTP 指标（GET /metrics，Prometheus 抓取）；先于 Logger 注册，抓取不刷访问日志
	if metrics.Enabled() {
		r.GET(metrics.Path, func(c *gin.Context) {
			var b strings.Builder
			rendered := metrics.Render()
			b.WriteString(rendered)
			if len(rendered) > 0 && !strings.HasSuffix(rendered, "\n") {
				b.WriteByte('\n')
			}
			srv.VoiceGW.WriteMetrics(&b)
			srv.ACD.WriteMetrics(&b)
			srv.Dialer.WriteMetrics(&b)
			srv.VoiceBot.WriteMetrics(&b)
			srv.WriteClusterMetrics(c.Request.Context(), &b)
			c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(b.String()))
		})
		r.Use(metrics.Middleware())
	}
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
	// 每月 1 号自动出账，每日）。多副本下经 PG 咨询锁 / Redis 选主单实例执行，
	// 坐席弹屏事件经 Redis Pub/Sub 跨副本扇出。
	loopCtx, loopCancel := context.WithCancel(context.Background())
	if acdRedis != nil {
		srv.Hub.EnableRedis(loopCtx, acdRedis, hub.DefaultRedisChannel)
	}
	sqlDB, _ := st.DB().DB()
	driverName := st.DB().Name()
	notify := notifyclient.New(cfg.NotifyAPIBase, cfg.NotifyInternalToken)
	go leader.RunSingleton(loopCtx, leader.Options{
		Name: "cc-singleton-workers", LockID: 221, DB: sqlDB, DriverName: driverName, Redis: acdRedis, Logger: log.Printf,
	}, func(leaderCtx context.Context) {
		go srv.RunBalanceWarnLoop(leaderCtx, notify, api.BalanceWarnOptions{
			ThresholdFen: cfg.BalanceWarnFen,
			WarnUserID:   cfg.BalanceWarnUserID,
			AutoFreeze:   cfg.AutoFreeze,
		})
		go srv.RunHousekeepingLoop(leaderCtx, notify, cfg.BalanceWarnUserID, cfg.WebhookLogKeepDays)
		go srv.RunVoiceNotifyLoop(leaderCtx)
		srv.RunSettlementLoop(leaderCtx)
	})
	// 录音转写异步消费（CAS 抢单，多副本安全）。
	go srv.RunTranscribeLoop(loopCtx, api.TranscribeWorkerOptions{
		Concurrency: cfg.TranscribeConcurrency,
	})
	go srv.ACD.Start(loopCtx)
	go srv.Dialer.Start(loopCtx)
	if srv.RecordingArchiver != nil {
		srv.RecordingArchiver.Start(loopCtx)
	}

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
	sh.Register("voicegw", func(ctx context.Context) error {
		srv.VoiceGW.CloseAll()
		srv.VoiceBot.CloseAll()
		return nil
	})
	sh.Register("workers", func(ctx context.Context) error {
		loopCancel()
		if acdRedis != nil {
			_ = acdRedis.Close()
		}
		return nil
	})
	sh.Register("http", func(ctx context.Context) error {
		return httpSrv.Shutdown(ctx)
	})
	if err := sh.WaitAndShutdown(); err != nil {
		log.Printf("cc graceful shutdown: %v", err)
	}
}
