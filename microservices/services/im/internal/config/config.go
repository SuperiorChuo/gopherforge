package config

import (
	"github.com/go-admin-kit/services/shared/pkg/envsecret"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	secretstrength "github.com/go-admin-kit/services/shared/pkg/secretstrength"
)

type Config struct {
	AppPort     string
	AppEnv      string
	DBHost      string
	DBPort      string
	DBUser      string
	DBPassword  string
	DBName      string
	DBSSLMode   string
	JWTSecret   string
	CORSOrigins []string
	UploadDir   string

	// 附件存储："local"（默认）或 "minio"。
	// MinIO 设置复用栈级 UPLOAD_MINIO_* 变量。
	StorageType    string
	MinIOEndpoint  string
	MinIOAccessKey string
	MinIOSecretKey string
	MinIOBucket    string
	MinIOUseSSL    bool

	// NATSURL 开启跨实例 WS 扇出；为空则仅进程内分发。
	NATSURL string

	// Redis 可选配置：多副本部署时提供跨实例 WS 票据防重放、坐席连接计数与领导者租约；
	// 未配置时优雅降级为单实例内存模式（保留单机 Compose 可用性）。
	RedisHost     string
	RedisPort     int
	RedisPassword string
	RedisDB       int

	// ShutdownDrainSeconds 优雅关闭期间等待存量 WS/HTTP 排空的秒数。
	ShutdownDrainSeconds int

	// 实时接入层传输档位：embedded（默认 S/M 档）| centrifugo（L 档百万连接）| hybrid（双写平滑迁移）
	IMTransport           string
	CentrifugoAPIURL      string
	CentrifugoPublicURL   string
	CentrifugoAPIKey      string
	CentrifugoTokenSecret string
	CentrifugoProxyToken  string
	CentrifugoTokenTTLSec int

	// Milestone 4 写入解耦、热缓存与可插拔检索配置：
	// IM_WRITE_MODE: sync（默认 S/M 档）| jetstream（L 档 Redis seq + JetStream R3 + 批量落库）
	IMWriteMode        string
	HotCacheSize       int
	JetStreamReplicas  int
	JetStreamBatchSize int
	JetStreamFlushMs   int
	IMSearchBackend    string // pg（默认）| opensearch
	OpenSearchURL      string
	OpenSearchIndex    string
	OpenSearchAPIKey   string

	// Milestone 5 企业级租户配额、Cell 路由目录与主管合帧配置：
	// 默认 0 / 空，确保单机 Compose 零门槛可用；L 档百万并发按需开启。
	TenantMaxMsgPerSec          int
	TenantMaxConns              int
	TenantQuotasJSON            string
	CellDirectoryJSON           string
	SupervisorMetricsIntervalMs int

	// 离线移动推送、全渠道 Webhook、WebRTC 通话升级与内置 Sink 配置（均可选）：
	PushWebhookURL           string
	PushWebhookToken         string
	FCMEndpoint              string
	FCMServerKey             string
	APNSEndpoint             string
	APNSAuthToken            string
	OmnichannelCallbacksJSON string
	ICEServersJSON           string
	ClickHouseURL            string
	ClickHouseDB             string
	ClickHouseUser           string
	ClickHousePassword       string
	SinkInProcess            bool

	// RetentionDays 在会话关闭满该天数后硬删除（含消息和
	// 附件对象）。0 表示永久保留。
	RetentionDays int

	// IdleCloseMinutes 在无消息持续该时长时自动关闭已分配/排队中的会话
	// （reason=timeout）。0 表示禁用。
	IdleCloseMinutes int

	// SensitiveWords 是逗号分隔的屏蔽词列表；文本消息中命中的子串
	// 在持久化前会被 * 遮盖。空值表示禁用。
	SensitiveWords []string

	// AI / bot（M4）— OpenAI 兼容；key 为空则使用本地 stub。
	AIEnabled      bool
	AIBaseURL      string
	AIAPIKey       string
	AIModel        string
	AISystemPrompt string
	AITimeout      time.Duration

	// AI 服务向量知识库检索（M1.5）。token 为空则禁用向量路径。
	AIServiceURL    string
	AIInternalToken string

	// 通知中心（站内信）。token 为空则禁用转人工收件箱推送。
	NotifyAPIBase       string
	NotifyInternalToken string

	// AuthAPIBase auth-service 内网基址（如 http://go-admin-kit-auth:8082），
	// 供 /im/ws 与 im-open 坐席端点核验 JWT 吊销与 im:agent:access 权限。
	AuthAPIBase string
}

func Load() Config {
	c := build()
	if err := validate(c); err != nil {
		log.Fatalf("config: %v", err)
	}
	for _, w := range sanitize(&c) {
		log.Printf("WARNING: %s", w)
	}
	return c
}

func build() Config {
	timeoutSec := EnvInt("AI_TIMEOUT_SEC", 45)
	return Config{
		AppPort:    getenv("APP_PORT", "8088"),
		AppEnv:     getenv("APP_ENV", "development"),
		DBHost:     getenv("DB_HOST", "127.0.0.1"),
		DBPort:     getenv("DB_PORT", "5432"),
		DBUser:     getenv("DB_USER", "postgres"),
		DBPassword: getSecret("DB_PASSWORD", "123456"),
		DBName:     getenv("DB_NAME", "go_admin_kit"),
		DBSSLMode:  getenv("DB_SSLMODE", "disable"),
		JWTSecret:  getSecret("JWT_SECRET", "local-dev-secret-change-me-32-chars"),
		UploadDir:  getenv("IM_UPLOAD_DIR", "./uploads"),

		StorageType:    strings.ToLower(getenv("IM_STORAGE_TYPE", "local")),
		MinIOEndpoint:  getenv("UPLOAD_MINIO_ENDPOINT", ""),
		MinIOAccessKey: getSecret("UPLOAD_MINIO_ACCESS_KEY", ""),
		MinIOSecretKey: getSecret("UPLOAD_MINIO_SECRET_KEY", ""),
		MinIOBucket:    getenv("UPLOAD_MINIO_BUCKET", "go-admin-kit"),
		MinIOUseSSL:    EnvBool("UPLOAD_MINIO_USE_SSL", false),

		NATSURL: getenv("NATS_URL", ""),

		RedisHost:            getenv("REDIS_HOST", ""),
		RedisPort:            EnvInt("REDIS_PORT", 6379),
		RedisPassword:        getSecret("REDIS_PASSWORD", ""),
		RedisDB:              EnvInt("REDIS_DB", 0),
		ShutdownDrainSeconds: EnvInt("SHUTDOWN_DRAIN_SECONDS", 5),

		IMTransport:           strings.ToLower(getenv("IM_TRANSPORT", "embedded")),
		CentrifugoAPIURL:      strings.TrimRight(getenv("IM_CENTRIFUGO_API_URL", ""), "/"),
		CentrifugoPublicURL:   getenv("IM_CENTRIFUGO_PUBLIC_URL", "/im/edge/connection/websocket"),
		CentrifugoAPIKey:      getSecret("IM_CENTRIFUGO_API_KEY", ""),
		CentrifugoTokenSecret: getSecret("IM_CENTRIFUGO_TOKEN_SECRET", ""),
		CentrifugoProxyToken:  getSecret("IM_CENTRIFUGO_PROXY_TOKEN", ""),
		CentrifugoTokenTTLSec: EnvInt("IM_CENTRIFUGO_TOKEN_TTL_SEC", 900),

		IMWriteMode:        strings.ToLower(getenv("IM_WRITE_MODE", "sync")),
		HotCacheSize:       EnvInt("IM_HOT_CACHE_SIZE", 100),
		JetStreamReplicas:  EnvInt("IM_JETSTREAM_REPLICAS", 1),
		JetStreamBatchSize: EnvInt("IM_JETSTREAM_BATCH_SIZE", 100),
		JetStreamFlushMs:   EnvInt("IM_JETSTREAM_FLUSH_MS", 50),
		IMSearchBackend:    strings.ToLower(getenv("IM_SEARCH_BACKEND", "pg")),
		OpenSearchURL:      strings.TrimRight(getenv("IM_OPENSEARCH_URL", ""), "/"),
		OpenSearchIndex:    getenv("IM_OPENSEARCH_INDEX", "im-messages"),
		OpenSearchAPIKey:   getSecret("IM_OPENSEARCH_API_KEY", ""),

		TenantMaxMsgPerSec:          EnvInt("IM_TENANT_MAX_MSG_PER_SEC", 0),
		TenantMaxConns:              EnvInt("IM_TENANT_MAX_CONNS", 0),
		TenantQuotasJSON:            getenv("IM_TENANT_QUOTAS_JSON", ""),
		CellDirectoryJSON:           getenv("IM_CELL_DIRECTORY_JSON", ""),
		SupervisorMetricsIntervalMs: EnvInt("IM_SUPERVISOR_METRICS_INTERVAL_MS", 1000),

		PushWebhookURL:           getenv("IM_PUSH_WEBHOOK_URL", ""),
		PushWebhookToken:         getSecret("IM_PUSH_WEBHOOK_TOKEN", ""),
		FCMEndpoint:              getenv("IM_FCM_ENDPOINT", ""),
		FCMServerKey:             getSecret("IM_FCM_SERVER_KEY", ""),
		APNSEndpoint:             getenv("IM_APNS_ENDPOINT", ""),
		APNSAuthToken:            getSecret("IM_APNS_AUTH_TOKEN", ""),
		OmnichannelCallbacksJSON: getenv("IM_OMNICHANNEL_CALLBACKS_JSON", ""),
		ICEServersJSON:           getenv("IM_ICE_SERVERS_JSON", getenv("CC_ICE_SERVERS_JSON", "")),
		ClickHouseURL:            strings.TrimRight(getenv("IM_CLICKHOUSE_URL", ""), "/"),
		ClickHouseDB:             getenv("IM_CLICKHOUSE_DB", "im_analytics"),
		ClickHouseUser:           getenv("IM_CLICKHOUSE_USER", ""),
		ClickHousePassword:       getSecret("IM_CLICKHOUSE_PASSWORD", ""),
		SinkInProcess:            EnvBool("IM_SINK_IN_PROCESS", false),

		RetentionDays:    EnvInt("IM_RETENTION_DAYS", 180),
		IdleCloseMinutes: EnvInt("IM_IDLE_CLOSE_MINUTES", 30),
		SensitiveWords:   splitCSV(getenv("IM_SENSITIVE_WORDS", "")),
		CORSOrigins:      splitCSV(getenv("CORS_ALLOW_ORIGINS", "http://localhost:8000,http://localhost:3000,http://127.0.0.1:3000")),

		// 默认开启，使 bot_serving 路径在 stub 离线时也能工作。
		AIEnabled:      EnvBool("AI_ENABLED", true),
		AIBaseURL:      getenv("AI_BASE_URL", getenv("OPENAI_BASE_URL", "https://api.openai.com")),
		AIAPIKey:       getSecret("AI_API_KEY", getSecret("OPENAI_API_KEY", "")),
		AIModel:        getenv("AI_MODEL", getenv("OPENAI_MODEL", "gpt-4o-mini")),
		AISystemPrompt: getenv("AI_SYSTEM_PROMPT", ""),
		AITimeout:      time.Duration(timeoutSec) * time.Second,

		AIServiceURL:    getenv("AI_SERVICE_URL", "http://ai-service:8087"),
		AIInternalToken: getSecret("AI_INTERNAL_TOKEN", ""),

		NotifyAPIBase:       getenv("NOTIFY_API_BASE", "http://go-admin-kit-notify:8095"),
		NotifyInternalToken: getSecret("NOTIFY_INTERNAL_TOKEN", ""),

		AuthAPIBase: strings.TrimRight(getenv("AUTH_API_BASE", ""), "/"),
	}
}

// validate 只硬拦"没有降级语义"的配置：JWT_SECRET 与 DB_PASSWORD。密钥不对
// 就没有能安全退化的行为，只能拒绝启动。口径与 auth、monitor 等核心服务一致
// （占位符黑名单 + 弱值黑名单 + 32 位门槛）。轻量服务不引 shared 依赖
// （Docker 构建上下文只含本服务目录），故为本地副本。
//
// 其余鉴权密钥一律不阻断启动，改为在使用点 fail closed 或降级告警（见
// sanitize）：阻断启动会把"少配一个可选 token"放大成整个服务起不来。
func validate(c Config) error {
	if !isProductionEnv(c.AppEnv) {
		return nil
	}
	issues := make([]string, 0)

	if !isStrongSecret(c.JWTSecret, 32) {
		issues = append(issues, "JWT_SECRET must be at least 32 characters and must not use a default or placeholder value")
	}
	if isWeakCredential(c.DBPassword) {
		issues = append(issues, "DB_PASSWORD must not be empty, default, weak, or placeholder")
	}

	if len(issues) > 0 {
		return fmt.Errorf("production safety checks failed: %s", strings.Join(issues, "; "))
	}
	return nil
}

// sanitize 生产环境下处理"配了等于没配"的密钥（空/占位符/弱值），返回需要打
// WARNING 的说明；一律不阻断启动。
//
// 两类区别对待：
//   - 入站鉴权闸门（别人拿凭据来调我）：显式归零，让使用点既有的"空=拒绝"
//     分支 fail closed，绝不拿开发占位符当真凭据校验。
//   - 出站凭据（我拿凭据去调别人）：只告警不归零。抹掉只会悄悄断掉功能，
//     安全与否取决于接收方是否校验，不该由调用方单方面降级。
func sanitize(c *Config) []string {
	if !isProductionEnv(c.AppEnv) {
		return nil
	}
	warnings := make([]string, 0)
	describe := func(name, value, consequence string) string {
		if strings.TrimSpace(value) != "" {
			return name + " is a placeholder or weak value; " + consequence
		}
		return name + " is not set; " + consequence
	}
	notice := func(name, value, consequence string) {
		if isWeakCredential(value) {
			warnings = append(warnings, describe(name, value, consequence))
		}
	}
	notice("AI_INTERNAL_TOKEN", c.AIInternalToken, "vector KB search may be rejected by ai-service")
	notice("NOTIFY_INTERNAL_TOKEN", c.NotifyInternalToken, "inbox push may be rejected by notify-service")
	// MinIO 凭据只在附件真的走 MinIO 时才有意义。这里刻意只告警不归零：
	// 抹掉会让 NewMinIO 连接失败并静默回落本地盘，已上传的附件从此读不到——
	// 弱凭据要在 infra 侧换掉，不该由 im 单方面把存储降级。
	if c.StorageType == "minio" {
		notice("UPLOAD_MINIO_ACCESS_KEY", c.MinIOAccessKey, "attachment storage is using well-known default credentials")
		notice("UPLOAD_MINIO_SECRET_KEY", c.MinIOSecretKey, "attachment storage is using well-known default credentials")
	}
	return warnings
}

// ProductionMode 供使用点判断是否要 fail closed。
func (c Config) ProductionMode() bool { return isProductionEnv(c.AppEnv) }

// 凭证校验函数已迁移至 shared/pkg/secretstrength，此处保留薄包装以兼容调用方。
// 原 IM 特有的 dev-im-ai-internal-token / dev-notify-internal-token 占位符已纳入共享包统一维护。
var (
	isProductionEnv    = secretstrength.IsProductionEnv
	isStrongSecret     = secretstrength.IsStrongSecret
	isWeakCredential   = secretstrength.IsWeakCredential
	isPlaceholderValue = secretstrength.IsPlaceholderValue
)

func (c Config) DSN() string {
	dsn := "host=" + c.DBHost +
		" user=" + c.DBUser +
		" password=" + c.DBPassword +
		" dbname=" + c.DBName +
		" port=" + c.DBPort +
		" sslmode=" + c.DBSSLMode +
		" TimeZone=Asia/Shanghai"
	// Phase 2B：schema-per-service——search_path 读 DB_SEARCH_PATH env（空则不追加）
	if sp := os.Getenv("DB_SEARCH_PATH"); sp != "" {
		dsn += " search_path=" + sp
	}
	return dsn
}

func getSecret(key, fallback string) string {
	return envsecret.Get(key, fallback)
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func EnvInt(k string, def int) int {
	v := os.Getenv(k)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func EnvBool(k string, def bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(k)))
	if v == "" {
		return def
	}
	switch v {
	case "1", "true", "yes", "on", "y":
		return true
	case "0", "false", "no", "off", "n":
		return false
	default:
		return def
	}
}
