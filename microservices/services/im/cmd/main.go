package main

import (
	"github.com/go-admin-kit/services/shared/pkg/observability"

	"context"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/api/im"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/im/internal/bot"
	"github.com/go-admin-kit/services/im/internal/config"
	"github.com/go-admin-kit/services/im/internal/edge"
	"github.com/go-admin-kit/services/im/internal/enterprise"
	"github.com/go-admin-kit/services/im/internal/hub"
	"github.com/go-admin-kit/services/im/internal/kbclient"
	"github.com/go-admin-kit/services/im/internal/model"
	"github.com/go-admin-kit/services/im/internal/pipeline"
	"github.com/go-admin-kit/services/im/internal/realtime"
	"github.com/go-admin-kit/services/im/internal/search"
	"github.com/go-admin-kit/services/im/internal/sensitive"
	"github.com/go-admin-kit/services/im/internal/settings"
	"github.com/go-admin-kit/services/im/internal/sink"
	"github.com/go-admin-kit/services/im/internal/storage"
	"github.com/go-admin-kit/services/im/internal/store/im"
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
	// 数据变更审计：站点/技能组/坐席技能/快捷回复/敏感词为单行写审计目标。
	// 会话与消息为高频写（MaxRows=1 不适用），不注册；presence 为心跳写不注册。
	if err := sharedaudit.Register(st.DB(), sharedaudit.Config{Targets: []sharedaudit.Target{
		{Model: &model.Site{}, Table: "im_sites", TargetType: "im_site", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "Name", "AppKey", "AllowedOrigins", "WelcomeText", "Status", "BotEnabled"}},
		{Model: &model.SkillGroup{}, Table: "im_skill_groups", TargetType: "im_skill_group", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "Name", "Code", "Strategy", "Status"}},
		// im_agent_skills 无 tenant_id 列（租户通过 skill_group_id 间接归属），插件要求直接列，不注册。
		{Model: &model.QuickReply{}, Table: "im_quick_replies", TargetType: "im_quick_reply", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "Title", "Content", "Sort", "CreatedBy"}},
		{Model: &model.SensitiveWord{}, Table: "im_sensitive_words", TargetType: "im_sensitive_word", TenantField: "tenant_id",
			SnapshotFields: []string{"ID", "TenantID", "Word", "Action", "Tag", "Status", "CreatedBy"}},
	}}); err != nil {
		log.Fatalf("audit trail plugin registration failed: %v", err)
	}

	// 控制台「系统设置 → AI 服务」(ai.provider) 覆盖环境变量，30s TTL 内热生效。
	aiSettings := settings.NewAIProviderReader(st.DB(), 30*time.Second)
	botClient := bot.NewDynamic(bot.Config{
		Enabled:      cfg.AIEnabled,
		BaseURL:      cfg.AIBaseURL,
		APIKey:       cfg.AIAPIKey,
		Model:        cfg.AIModel,
		Timeout:      cfg.AITimeout,
		SystemPrompt: cfg.AISystemPrompt,
	}, func(ctx context.Context) bot.Overrides {
		s := aiSettings.Get(ctx)
		return bot.Overrides{
			Provider:  s.Provider,
			BaseURL:   s.BaseURL,
			APIKey:    s.APIKey,
			ChatModel: s.ChatModel,
		}
	})
	log.Printf("im bot provider=%s ai_enabled=%v", botClient.Name(), cfg.AIEnabled)

	var attStorage storage.Store = storage.NewLocal(cfg.UploadDir)
	if cfg.StorageType == "minio" {
		if m, err := storage.NewMinIO(context.Background(), storage.MinIOConfig{
			Endpoint:  cfg.MinIOEndpoint,
			AccessKey: cfg.MinIOAccessKey,
			SecretKey: cfg.MinIOSecretKey,
			Bucket:    cfg.MinIOBucket,
			UseSSL:    cfg.MinIOUseSSL,
		}); err != nil {
			// 附件是次要能力：MinIO 不可用降级本地盘，不拖垮消息主链路
			log.Printf("im storage: minio unavailable, falling back to local: %v", err)
		} else {
			attStorage = m
		}
	}
	log.Printf("im attachment storage=%s", attStorage.Type())

	convHub := hub.New()
	agentHub := hub.NewAgentHub()
	rtMetrics := realtime.DefaultMetrics()
	realtime.RegisterMetrics()
	// Fanout bytes are measured at hub dispatch; slow-consumer drops are counted once in ws.go triggerSlowResync.
	convHub.SetObserver(
		func(n int) { rtMetrics.RecordFanoutBytes(realtime.HubKindConv, n) },
		nil,
	)
	agentHub.SetObserver(
		func(n int) { rtMetrics.RecordFanoutBytes(realtime.HubKindAgent, n) },
		nil,
	)

	// 可选 Redis：多副本模式下提供跨实例 WS 票据防重放与坐席连接计数；
	// 未配置或不可达时优雅降级为单实例内存状态（保留单机 Compose 可用性）。
	var redisClient *goredis.Client
	if cli, isSentinel, rerr := sharedredis.NewClient(sharedredis.Config{
		Host:     cfg.RedisHost,
		Port:     cfg.RedisPort,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDB,
	}); rerr != nil {
		log.Printf("im redis: config error, falling back to single-node memory state: %v", rerr)
	} else if cli != nil {
		pctx, pcancel := context.WithTimeout(context.Background(), 3*time.Second)
		if perr := cli.Ping(pctx).Err(); perr != nil {
			log.Printf("im redis: unavailable (sentinel=%v), falling back to single-node memory state: %v", isSentinel, perr)
			_ = cli.Close()
		} else {
			redisClient = cli
			log.Printf("im redis: connected (sentinel=%v db=%d)", isSentinel, cfg.RedisDB)
		}
		pcancel()
	}

	var kbVec *kbclient.Client
	if cfg.AIInternalToken != "" {
		kbVec = kbclient.New(cfg.AIServiceURL, cfg.AIInternalToken)
		log.Printf("im kb vector: enabled via %s", cfg.AIServiceURL)
	} else {
		log.Printf("im kb vector: disabled (set AI_INTERNAL_TOKEN to enable)")
	}

	var notifyCli *notifyclient.Client
	if cfg.NotifyInternalToken != "" {
		notifyCli = notifyclient.New(cfg.NotifyAPIBase, cfg.NotifyInternalToken)
		log.Printf("im notify: enabled → %s", cfg.NotifyAPIBase)
	} else {
		log.Printf("im notify: disabled (set NOTIFY_INTERNAL_TOKEN to enable)")
	}

	embeddedEdge := &edge.EmbeddedPublisher{Hub: convHub, AgentHub: agentHub}
	var edgePub edge.Publisher = embeddedEdge
	var centEdge *edge.CentrifugoPublisher
	transportMode := edge.NormalizeMode(cfg.IMTransport)
	if transportMode != edge.ModeEmbedded {
		if cfg.CentrifugoAPIURL == "" || cfg.CentrifugoTokenSecret == "" {
			log.Printf("im edge: IM_TRANSPORT=%s requires IM_CENTRIFUGO_API_URL and IM_CENTRIFUGO_TOKEN_SECRET; falling back to embedded", transportMode)
			transportMode = edge.ModeEmbedded
		} else {
			centEdge = edge.NewCentrifugoPublisher(edge.CentrifugoConfig{
				APIURL:      cfg.CentrifugoAPIURL,
				PublicURL:   cfg.CentrifugoPublicURL,
				APIKey:      cfg.CentrifugoAPIKey,
				TokenSecret: cfg.CentrifugoTokenSecret,
				ProxyToken:  cfg.CentrifugoProxyToken,
				TokenTTL:    time.Duration(cfg.CentrifugoTokenTTLSec) * time.Second,
			})
			if transportMode == edge.ModeHybrid {
				edgePub = &edge.HybridPublisher{Embedded: embeddedEdge, Centrifugo: centEdge}
			} else {
				edgePub = centEdge
			}
			log.Printf("im edge: transport=%s centrifugo_api=%s public_endpoint=%s",
				transportMode, cfg.CentrifugoAPIURL, centEdge.PublicEndpoint())
		}
	} else {
		log.Printf("im edge: transport=embedded (built-in WS + NATS)")
	}

	var searcher search.Searcher = &search.PGSearcher{Store: st}
	if cfg.IMSearchBackend == search.BackendOpenSearch && cfg.OpenSearchURL != "" {
		searcher = search.NewOpenSearchClient(search.OpenSearchConfig{
			BaseURL:  cfg.OpenSearchURL,
			Index:    cfg.OpenSearchIndex,
			APIKey:   cfg.OpenSearchAPIKey,
			Fallback: searcher,
		})
		log.Printf("im search: backend=opensearch url=%s index=%s (with pg fallback)", cfg.OpenSearchURL, cfg.OpenSearchIndex)
	} else {
		log.Printf("im search: backend=pg")
	}

	// Milestone 5 企业级多租户配额、Cell 路由目录与主管 1s 合帧聚合器
	tenantQuotaOverrides, qerr := enterprise.ParseTenantQuotasJSON(cfg.TenantQuotasJSON)
	if qerr != nil {
		log.Printf("im enterprise: invalid IM_TENANT_QUOTAS_JSON, ignoring overrides: %v", qerr)
	}
	quotaMgr := enterprise.NewQuotaManager(enterprise.QuotaConfig{
		Redis:     redisClient,
		KeyPrefix: "gak:im:quota:",
		DefaultQuota: enterprise.TenantQuota{
			MaxMsgPerSec:   cfg.TenantMaxMsgPerSec,
			MaxConnections: cfg.TenantMaxConns,
		},
		Overrides: tenantQuotaOverrides,
	})
	quotaMgr.RegisterMetrics()

	cellDir, cerr := enterprise.ParseCellDirectory(cfg.CellDirectoryJSON)
	if cerr != nil {
		log.Printf("im enterprise: invalid IM_CELL_DIRECTORY_JSON, falling back to default cell: %v", cerr)
		cellDir = enterprise.NewCellDirectory(enterprise.CellRoute{CellID: "default"})
	}

	supAggInterval := time.Duration(cfg.SupervisorMetricsIntervalMs) * time.Millisecond
	if supAggInterval <= 0 {
		supAggInterval = time.Second
	}
	supAgg := enterprise.NewSupervisorAggregator(supAggInterval, func(tid uint64, frame enterprise.SupervisorMetricsFrame) {
		edgePub.PublishAgentScopes([]string{hub.SupervisorScope(tid)}, gin.H{
			"type":    realtime.TypeSupervisorMetrics,
			"id":      realtime.NextEventID(time.Now()),
			"payload": frame,
		})
	})
	quotaMgr.OnRejected = func(tid uint64, _ string) {
		supAgg.RecordQuotaReject(tid)
	}

	pushDisp := enterprise.NewPushDispatcher(enterprise.PushConfig{
		WebhookURL:    cfg.PushWebhookURL,
		WebhookToken:  cfg.PushWebhookToken,
		FCMEndpoint:   cfg.FCMEndpoint,
		FCMServerKey:  cfg.FCMServerKey,
		APNSEndpoint:  cfg.APNSEndpoint,
		APNSAuthToken: cfg.APNSAuthToken,
	})
	pushDisp.RegisterMetrics()

	omniRelay, oerr := enterprise.ParseOmnichannelCallbacks(cfg.OmnichannelCallbacksJSON)
	if oerr != nil {
		log.Printf("im enterprise: invalid IM_OMNICHANNEL_CALLBACKS_JSON, disabling outbound callbacks: %v", oerr)
	}

	srv := &api.Server{
		Store:                st,
		Hub:                  convHub,
		AgentHub:             agentHub,
		Edge:                 edgePub,
		Centrifugo:           centEdge,
		CentrifugoProxyToken: cfg.CentrifugoProxyToken,
		Searcher:             searcher,
		Quotas:               quotaMgr,
		Cells:                cellDir,
		SupervisorAgg:        supAgg,
		Push:                 pushDisp,
		Omnichannel:          omniRelay,
		ICEServersJSON:       cfg.ICEServersJSON,
		Secret:               cfg.JWTSecret,
		Bot:             botClient,
		BotSystemPrompt: cfg.AISystemPrompt,
		AIEnabled:       cfg.AIEnabled,
		KBVector:        kbVec,
		Notify:          notifyCli,
		Storage:         attStorage,
		UploadDir:       cfg.UploadDir,
		Limits:          api.DefaultLimits(),
		SensitiveWords:  cfg.SensitiveWords,
		Sensitive:       sensitive.NewCache(st),
		WSTickets:       wsticket.NewStoreWithRedis(redisClient, "gak:im:wsticket:"),
		AgentConns:      realtime.NewAgentConnTracker(redisClient, "gak:im:agent:conns:", 90*time.Second),
		AuthVerifier:    authjwt.NewVerifier(cfg.AuthAPIBase, nil),
		ProductionMode:  cfg.ProductionMode(),
	}
	var natsBridge *hub.Bridge
	if cfg.NATSURL != "" {
		if br, err := hub.ConnectNATSBridge(cfg.NATSURL, convHub, agentHub, srv.CancelLocalBotWorkerIfOther); err != nil {
			// 广播降级为进程内直投，仅单实例可用
			log.Printf("im hub: nats unavailable, in-process fan-out only: %v", err)
		} else {
			natsBridge = br
			srv.BotCancelPublish = br.PublishBotCancel
			log.Printf("im hub: nats connected with interest-based routing (%s)", cfg.NATSURL)
		}
	}

	// Milestone 4 写入管线与 Redis 热缓存：
	//   - 热缓存：只要连上 Redis 即自动启用，吸收重连风暴 sync(after_seq) 流量
	//   - 写路径：IM_WRITE_MODE=jetstream 且 Redis + NATS JetStream 就绪时走异步批量落库；否则回落同步写 PG
	hotCache := pipeline.NewHotCache(redisClient, cfg.HotCacheSize)
	var seqAlloc *pipeline.SeqAllocator
	if redisClient != nil {
		seqAlloc = pipeline.NewSeqAllocator(redisClient, nil)
	}
	var streamBackend pipeline.StreamBackend
	var jsEventSource sink.EventConsumerSource
	writeMode := pipeline.NormalizeWriteMode(cfg.IMWriteMode)
	if natsBridge != nil && natsBridge.Conn() != nil && (writeMode == pipeline.WriteModeJetStream || cfg.SinkInProcess) {
		jsb, jerr := pipeline.NewNATSJetStreamBackend(context.Background(), natsBridge.Conn(), pipeline.JetStreamConfig{
			Replicas: cfg.JetStreamReplicas,
		})
		if jerr != nil {
			log.Printf("im pipeline: jetstream unavailable, falling back to sync write mode: %v", jerr)
			writeMode = pipeline.WriteModeSync
		} else {
			streamBackend = jsb
			jsEventSource = jsb
		}
	}
	writePipe := pipeline.NewWritePipeline(pipeline.Config{
		WriteMode:     writeMode,
		Store:         st,
		Seq:           seqAlloc,
		HotCache:      hotCache,
		Stream:        streamBackend,
		BatchSize:     cfg.JetStreamBatchSize,
		FlushInterval: time.Duration(cfg.JetStreamFlushMs) * time.Millisecond,
	})
	writePipe.RegisterMetrics()
	srv.Pipeline = writePipe
	log.Printf("im pipeline: write_mode=%s hot_cache=%v", writePipe.Mode(), hotCache.Enabled())
	if len(cfg.SensitiveWords) > 0 {
		log.Printf("im sensitive words: %d env fallback entries (console word list managed in DB)", len(cfg.SensitiveWords))
	}

	// 单实例领导者选举后台任务（PG session advisory lock 优先，Redis lease 兜底，单机直跑），
	// 防止多副本同时重复扫描空闲关闭与归档清理。
	workerCtx, cancelWorkers := context.WithCancel(context.Background())
	var workerWG sync.WaitGroup
	stopSupAgg := supAgg.Start(workerCtx)
	var stopPersister func()
	var sinkStops []func()
	if writePipe.Mode() == pipeline.WriteModeJetStream {
		stopFn, perr := writePipe.StartPersister(workerCtx)
		if perr != nil {
			log.Printf("im pipeline: start batch persister failed: %v", perr)
		} else {
			stopPersister = stopFn
			log.Printf("im pipeline: jetstream batch persister started (batch=%d flush=%dms)", cfg.JetStreamBatchSize, cfg.JetStreamFlushMs)
		}
	}
	if cfg.SinkInProcess && jsEventSource != nil {
		sinkStats := sink.NewStats()
		sinkStats.RegisterMetrics()
		if cfg.OpenSearchURL != "" {
			if stFn, err := sink.StartRunner(workerCtx, jsEventSource, sink.NewOpenSearchSink(sink.OpenSearchSinkConfig{
				BaseURL: cfg.OpenSearchURL, Index: cfg.OpenSearchIndex, APIKey: cfg.OpenSearchAPIKey,
			}), sinkStats, cfg.JetStreamBatchSize, 500*time.Millisecond); err == nil {
				sinkStops = append(sinkStops, stFn)
				log.Printf("im sink (in-process): opensearch active -> %s", cfg.OpenSearchURL)
			}
		}
		if cfg.ClickHouseURL != "" {
			if stFn, err := sink.StartRunner(workerCtx, jsEventSource, sink.NewClickHouseSink(sink.ClickHouseSinkConfig{
				BaseURL: cfg.ClickHouseURL, Database: cfg.ClickHouseDB, Username: cfg.ClickHouseUser, Password: cfg.ClickHousePassword,
			}), sinkStats, cfg.JetStreamBatchSize, 500*time.Millisecond); err == nil {
				sinkStops = append(sinkStops, stFn)
				log.Printf("im sink (in-process): clickhouse active -> %s", cfg.ClickHouseURL)
			}
		}
	}
	sqlDB, _ := st.DB().DB()
	driverName := st.DB().Dialector.Name()

	// 空闲超时自动关闭：每分钟扫一轮，关掉长时间无消息的 queued/assigned 会话
	if cfg.IdleCloseMinutes > 0 {
		idle := time.Duration(cfg.IdleCloseMinutes) * time.Minute
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			leader.RunSingleton(workerCtx, leader.Options{
				Name:       "im-idle-close",
				LockID:     101,
				DB:         sqlDB,
				DriverName: driverName,
				Redis:      redisClient,
			}, func(leaderCtx context.Context) {
				tick := time.NewTicker(time.Minute)
				defer tick.Stop()
				for {
					select {
					case <-leaderCtx.Done():
						return
					case <-tick.C:
						closed, err := st.CloseIdleConversations(idle, 100)
						if err != nil {
							log.Printf("im idle-close: %v", err)
							continue
						}
						for i := range closed {
							conv := &closed[i]
							srv.PublishConversationPatchToAllParties(conv, false)
						}
						if len(closed) > 0 {
							log.Printf("im idle-close: closed %d conversations (idle > %s)", len(closed), idle)
						}
					}
				}
			})
		}()
		log.Printf("im idle-close: %d minutes (singleton leader)", cfg.IdleCloseMinutes)
	}

	// 保留期清理：每日一次，删除超期 closed 会话（消息 + MinIO/本地附件对象）
	if cfg.RetentionDays > 0 {
		retention := time.Duration(cfg.RetentionDays) * 24 * time.Hour
		workerWG.Add(1)
		go func() {
			defer workerWG.Done()
			leader.RunSingleton(workerCtx, leader.Options{
				Name:       "im-retention",
				LockID:     102,
				DB:         sqlDB,
				DriverName: driverName,
				Redis:      redisClient,
			}, func(leaderCtx context.Context) {
				runPurge := func() {
					res, err := st.PurgeExpired(retention, 500)
					if err != nil {
						log.Printf("im retention: purge error: %v", err)
					} else if res.Conversations > 0 {
						log.Printf("im retention: purged %d conversations, %d messages, %d attachments",
							res.Conversations, res.Messages, len(res.AttachmentKeys))
					}
					if res != nil {
						for _, key := range res.AttachmentKeys {
							if leaderCtx.Err() != nil {
								return
							}
							if err := attStorage.Delete(leaderCtx, key); err != nil {
								log.Printf("im retention: delete attachment %s: %v", key, err)
							}
						}
					}
				}
				runPurge()
				tick := time.NewTicker(24 * time.Hour)
				defer tick.Stop()
				for {
					select {
					case <-leaderCtx.Done():
						return
					case <-tick.C:
						runPurge()
					}
				}
			})
		}()
		log.Printf("im retention: %d days (closed conversations, singleton leader)", cfg.RetentionDays)
	}

	// OpenTelemetry 链路追踪（TRACING_ENABLED != "true" 时为空操作 noop）。
	shutdownTracing, err := observability.InitTracerFromEnv(context.Background(), "im")
	if err != nil {
		log.Printf("tracing init: %v", err)
	}

	r := gin.New()
	r.Use(observability.GinTracing("im", "request_id"))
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
	r.Use(sharedaudit.AuditHeaderMiddleware())

	srv.RegisterRoutes(r)

	// 访客 H5（M1，非嵌入）
	r.StaticFile("/im/visitor", "./web-visitor/index.html")
	r.Static("/im/visitor/static", "./web-visitor")

	// 网页嵌入组件（M2）
	// Gin 不允许 /im/widget/*filepath 与精确路径共存，demo 页直接走 /im/widget/demo.html
	r.Static("/im/widget", "./web-widget")
	// 附件下载由 RegisterRoutes 的 /im/uploads/*key 处理（对象存储 + 本地回源）

	httpSrv := &http.Server{Addr: ":" + cfg.AppPort, Handler: r}
	go func() {
		log.Printf("im-service listening on :%s", cfg.AppPort)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	// LIFO 优雅关闭顺序：先排空 WebSocket (发 server.reconnect 抖动 + 1001)，再排空 HTTP，
	// 随后停止后台 singleton cron 释放领导者锁，最后关闭 NATS/Redis/Tracing。
	drainWindow := time.Duration(cfg.ShutdownDrainSeconds) * time.Second
	if drainWindow <= 0 {
		drainWindow = 5 * time.Second
	}
	sh := graceful.New(graceful.WithTimeout(10 * time.Second))
	sh.Register("tracing", func(ctx context.Context) error {
		return shutdownTracing(ctx)
	})
	if redisClient != nil {
		sh.Register("redis", func(_ context.Context) error {
			return redisClient.Close()
		})
	}
	if natsBridge != nil {
		sh.Register("nats", func(_ context.Context) error {
			natsBridge.Close()
			return nil
		})
	}
	sh.Register("workers", func(ctx context.Context) error {
		cancelWorkers()
		done := make(chan struct{})
		go func() {
			stopSupAgg()
			for _, sf := range sinkStops {
				sf()
			}
			if stopPersister != nil {
				stopPersister()
			}
			workerWG.Wait()
			close(done)
		}()
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	sh.Register("http", func(ctx context.Context) error {
		return httpSrv.Shutdown(ctx)
	})
	sh.Register("websocket-drain", func(ctx context.Context) error {
		drainCtx, cancel := context.WithTimeout(ctx, drainWindow)
		defer cancel()
		return srv.DrainWebSockets(drainCtx)
	})
	if err := sh.WaitAndShutdown(); err != nil {
		log.Printf("im graceful shutdown: %v", err)
	}
}
