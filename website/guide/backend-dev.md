---
title: 后端工程规范与公共库
description: GopherForge Go 微服务目录布局、双模 allinone 挂载约定、bootstrap 路由与优雅退场、统一响应信封与错误码、链路透传、shared/pkg 公共库总览以及英文源码与仓库守卫。
---

# 后端工程规范与公共库

GopherForge 后端全部 12 个业务微服务、`migrator`、`cmd/allinone`、`cmd/scaffold` 与 `shared` 公共库均组织在单一 Go 模块 **`github.com/go-admin-kit/services`**（`microservices/services/go.mod`，Go `1.27.5`）下，并通过静态 AST 守卫（`shared/arch_guard_test.go`）与目录守卫（`scripts/check-code-layout.sh`）强制保证领域边界清晰、零跨服务 `internal/` 耦合。

## 1. 标准微服务目录布局与双模挂载

新服务推荐使用内置脚手架生成合规骨架：

```bash
make -C microservices new-service NAME=billing PORT=8099
# 等价于：
cd microservices/services && go run ./cmd/scaffold new service billing --port 8099
```

核心平台服务（`auth` / `identity` / `system` / `audit` / `file` / `monitor`）与横向引擎服务（`ai` / `im` / `cc` / `bpm` / `ticket` / `notify`）遵循统一分层：

```text
microservices/services/<service>/
├── cmd/
│   └── main.go                    # 独立进程入口：配置、DB/Redis、Tracing、HTTP/gRPC、优雅退出
├── module/
│   ├── module.go                  # 核心域双模导出：Init / Mount / RegisterBeforeRateLimit / StartWorkers / RegisterGRPC
│   └── routes.go                  # 横向引擎轻量导出：MountRoutes(*gin.Engine)（供 OpenAPI 聚合零 DB 采集路由）
├── internal/
│   ├── api/<domain>/              # Gin handler、请求校验、DTO 映射与 RegisterRoutes
│   ├── service/<domain>/          # 业务编排、状态机、权限与跨服务协作（核心域与 AI）
│   ├── dao/<domain>/              # 核心域数据访问层（GORM + dbscope + fullread）
│   ├── store/<domain>/            # 横向引擎持久化层（bpm/cc/im/notify/ticket）
│   ├── model/                     # 领域 GORM 模型（业务表均带 tenant_id）
│   └── config/                    # 纯环境变量 / Swarm secret 配置加载与启动校验
└── Dockerfile                     # 特殊资产服务保留独立 Dockerfile；其余共享 services/Dockerfile
```

::: warning 强制代码布局守卫（`scripts/check-code-layout.sh`）
- `cc`、`im`、`notify`、`ticket` 的 `internal/api/` 与 `internal/store/` 根目录下**禁止**平铺 `.go` 文件，必须归位至 `internal/api/<svc>/` 与 `internal/store/<svc>/`。
- `ai` 的 `internal/service/` 根目录下禁止平铺 `.go` 文件。
- 跨服务禁止 `import` 对方的 `internal/` 包（由 `shared/arch_guard_test.go` 阻断）；共享类型与传输层一律沉入 `shared/pkg/` 或 `api/gen/`。
:::

### 双模 `allinone` 挂载机制

`cmd/allinone` 仅通过每个核心域导出的 `module` 包组装完整服务，既零跳转执行进程内鉴权，又不会破坏各服务的独立部署能力：

- `module.Mount(router, deps)`：把服务 HTTP 路由挂载到共享 `*gin.Engine`（设置 `deps.SkipHealthRoutes = true` 避免重复注册 `/api/v1/health/*`）。
- `module.RegisterBeforeRateLimit(router, deps)`：在限流前注册高频内部探针（如 `auth` 的 `GET /internal/verify` 与 `monitor` 的网关策略检查）。
- `module.StartWorkers(ctx, deps)`：启动每副本监听器（缓存失效订阅、异步操作日志、WebSocket 桥接）；需要集群单例运行的任务通过 `cmd/allinone/leadership.go` 经分布式锁选主启动。
- `module.RegisterGRPC(srv, db)`：在 `:9081`（monitor）、`:9082`（audit）、`:9083`（identity）注册内部 gRPC 服务。

## 2. 路由引导、中间件顺序与优雅退场

`shared/pkg/bootstrap` 统一封装了 Gin 引擎构造、CORS、OTel 初始化与 HTTP 优雅停机。

### `bootstrap.NewRouter` 固定中间件顺序

`bootstrap.NewRouter(opts)` 按严格顺序安装中间件（`microservices/services/shared/pkg/bootstrap/bootstrap.go`）：

1. **Trusted Proxies**：`router.SetTrustedProxies(opts.TrustedProxies)`，确保 `c.ClientIP()` 在 Traefik 网关后解析到真实客户端 IP。
2. **Prometheus `/metrics`**：当 `InstallMetrics: true` 且 `METRICS_ENABLED != false` 时，最先调用 `metrics.Install(router)`（`/metrics` 自身不进日志与限流链）并绑定 `sqlDB.Stats` 连接池指标。
3. **`middleware.RequestID(header)`**：生成或透传 `X-Request-ID`，写入 `c.Set("request_id", ...)`。
4. **`observability.GinTracing(serviceName, "request_id")`**：提取上游 W3C `traceparent`/`baggage`，开启 `SpanKindServer`，写入 `c.Set("trace_id", ...)` 与响应头 `X-Trace-Id`。
5. **自定义 `MetricsMW`**（可选，如 monitor 服务扩展指标）。
6. **`middleware.SecurityHeaders(enabled, hsts)`**：注入 `X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy`、`Permissions-Policy`、`X-XSS-Protection: 0`（及可选 HSTS）。
7. **`middleware.Recovery()`**：捕获 panic 并输出结构化错误日志。
8. **`opts.BeforeRateLimit(router)`**：注册健康探针与 `/internal/verify` 等不受限流影响的内部端点。
9. **`opts.RateLimiter`**（可选）：全局或动态限流中间件。
10. **`middleware.RequestLogger()`**：Zap 结构化访问日志（自动关联 `request_id` 与 `trace_id`）。
11. **`middleware.ErrorHandler()`** + `opts.AfterError`。
12. **`bootstrap.SetupCORS(router, env, opts.CORS)`**：`development` 放行配置白名单与 `localhost`/`127.0.0.1`/`::1`；`production` 开启 `AllowCredentials: true` 时显式拒绝 `*` 通配源（fail-closed）。

### 健康探针与优雅摘流（`SHUTDOWN_DRAIN_SECONDS`）

- **健康探针（`shared/pkg/health`）**：
  - `GET /api/v1/health/live`（存活）：仅返回 `status: "alive"` 与 Go runtime 信息，不访问数据库或 Redis。
  - `GET /api/v1/health/ready`（就绪）：以 5 秒超时 ping PostgreSQL（附连接池统计）与 Redis，任一故障返回 `HTTP 503`，原始错误收敛为 `"unavailable"` 防止凭据泄漏。
  - `GET /api/v1/health/check`：返回同结构诊断快照，固定 `HTTP 200`。
- **Prometheus `/metrics`（`shared/pkg/metrics`）**：零第三方依赖暴露 `go_admin_kit_http_*`、`go_admin_kit_go_*`（基于非 STW 的 `runtime/metrics`）及 `go_admin_kit_db_*` 文本指标；Traefik 不对外路由 `/metrics`，仅限内网抓取。
- **优雅退场（`bootstrap.ListenAndServe` + `shared/pkg/graceful`）**：收到 `SIGINT`/`SIGTERM` 时先调用 `OnDrain()`（令就绪探针立即返回 `503`），等待 `SHUTDOWN_DRAIN_SECONDS` 让上游网关摘除节点，再按 LIFO 顺序关闭 HTTP server、后台 worker、tracing exporter、Redis 与 DB。

```go
drainSeconds := bootstrap.EnvInt("SHUTDOWN_DRAIN_SECONDS", 0)
return bootstrap.ListenAndServe(ctx, bootstrap.ServerOptions{
    Port:         appPort,
    Name:         "go-admin-kit-example",
    Version:      "2.5.0",
    Env:          appEnv,
    Handler:      router,
    ReadTimeout:  30 * time.Second,
    WriteTimeout: 60 * time.Second,
    DrainDelay:   time.Duration(drainSeconds) * time.Second,
    OnDrain:      func() { ready.draining.Store(true) },
}, sh)
```

## 3. 统一响应信封、错误码与跨服务链路透传

### 响应信封与结构化错误码（`shared/pkg/response`）

所有 HTTP JSON 接口统一返回 `response.Response` 信封（前端 Axios 拦截器按此自动解包）：

```json
{
  "code": 200,
  "message": "success",
  "error_code": "AUTH_STEP_UP_REQUIRED",
  "data": {}
}
```

常用辅助函数（均位于 `github.com/go-admin-kit/services/shared/pkg/response`）：

| 函数 | HTTP 状态码 | 适用场景 |
|------|-------------|----------|
| `response.Success(c, data)` | `200` | 标准成功返回 |
| `response.SuccessMasked(c, data, shouldMask)` | `200` | 对带 `mask` tag 的强类型 DTO 按权限动态脱敏 |
| `response.SuccessWithMessage(c, msg, data)` | `200` | 自定义提示文案的成功返回 |
| `response.PageSuccess(c, list, total, page, pageSize)` | `200` | 标准分页信封 `{list, total, page, page_size}`（配合 `shared/pkg/pagination` 上限 100） |
| `response.BadRequest(c, msg)` / `BadRequestWithCode(c, code, msg)` | `400` | 参数校验失败 |
| `response.Unauthorized(c, msg)` / `UnauthorizedWithCode(...)` | `401` | 缺令牌、过期、吊销（`AUTH_TOKEN_EXPIRED` 等） |
| `response.Forbidden(c, msg)` / `ForbiddenWithCode(...)` | `403` | 权限不足、需 Step-Up 复验（`AUTH_STEP_UP_REQUIRED`） |
| `response.NotFound(c, msg)` / `NotFoundWithCode(...)` | `404` | 资源不存在 |
| `response.Error(c, status, msg)` / `ErrorWithCode(...)` | 自定义 `4xx/5xx` | 通用错误返回 |
| `response.InternalServerError(c, detail)` | `500` | 写内部错误日志并向客户端仅返回脱敏 `"internal server error"` |

::: tip 业务错误码约定
稳定机器可读错误码统一声明在 `shared/pkg/response/error_codes.go`（如 `AUTH_STEP_UP_REQUIRED`、`USER_NOT_FOUND`、`AI_NOT_CONFIGURED`）。切勿将原始数据库或第三方错误直接暴露在 500 响应体中。
:::

### 服务间调用与 W3C `traceparent` 透传

1. **HTTP 内部客户端（`shared/pkg/internalhttp`）**：
   - 统一共享 `http.Transport`（`MaxIdleConns=200`、`MaxIdleConnsPerHost=100`），并经 `observability.WrapHTTPTransport` 自动创建 OTel Client Span 并注入 W3C `traceparent` / `tracestate` / `baggage`。
   - 内置 `X-Internal-Token` 注入、响应体 `1 MiB` 上限、信封自动解包，以及针对网络错误与 `429`/`5xx` 的指数退避重试（默认 `DefaultMaxRetries = 2`；非幂等操作务必传 `Options{NoRetry: true}`）。
2. **Identity Owner 客户端（`shared/pkg/identityclient`）**：
   - 优先经 `grpcx` 连接池 + `resilience.Breaker` 熔断器调用 `identity-service` gRPC（`BatchUserContacts`、`UsersByRoles`、`UserDataScope`、`DepartmentMembers`、`Org` 等），不可达时自动回退 HTTP 内部端点。
   - **架构约束**：其他服务严禁直查 `public.users`（由 `identityclient/no_direct_users_guard_test.go` 守卫）。
3. **自定义出站 HTTP 客户端**：调用 `observability.WrapHTTPTransport(base)` 或 `observability.WrapHTTPClient(client)`，无需手写 header 注入即可自动透传链路上下文且在重试间并发安全。

```go
client := internalhttp.New(notifyBaseURL, notifyInternalToken, internalhttp.Options{
    Timeout: 5 * time.Second,
    NoRetry: true, // 非幂等写操作关闭自动重试
})
var resp struct{ ID uint64 `json:"id"` }
if err := client.DoJSON(ctx, http.MethodPost, "/internal/v1/send", payload, &resp); err != nil {
    return err
}
```

## 4. `shared/pkg/*` 公共库全景参考

`microservices/services/shared/pkg/` 包含 55 个内聚公共包（`arch_guard_test.go` 禁止保留零消费者孤立包，且禁止反向导入任何服务的 `internal/`）。按职责分组如下：

### 启动、传输与可观测

| 包名 | 核心导出 / 职责 |
|------|-----------------|
| `bootstrap` | `Main`、`NewRouter`、`SetupDatabase`、`SetupRedis`、`InitTracing`、`ListenAndServe`、`EnvInt` |
| `graceful` | 信号监听与带超时的 LIFO 优雅停机协调器 `Shutdowner` |
| `health` | `/health`、`/health/live`、`/health/ready`、`/health/check` 依赖注入探针 |
| `logger` | Zap 结构化日志封装（含 lumberjack 滚动切割与 Gin writer 适配） |
| `metrics` | 零依赖 Prometheus `/metrics` 指标（HTTP 直方图、`runtime/metrics`、DB 连接池） |
| `observability` | `InitTracer` / `InitTracerFromEnv`、`GinTracing`、`WrapHTTPTransport`、`WrapHTTPClient`、`InjectTraceContext` |
| `grpcx` | 原生 `dns:///`（可选 Consul）gRPC 发现、连接池、`GRPC_INTERNAL_TOKEN` 恒定时间鉴权、生产默认禁反射、`MaxConnectionAge=5m` 与双向 mTLS 拨号（集成 `otelgrpc`） |
| `internalhttp` | 内网 HTTP 统一传输客户端（连接池、重试、信封解包、自动 tracing） |
| `identityclient` | `identity-service` owner API 统一客户端（gRPC 优先 + 熔断 + HTTP 回退） |
| `notifyclient` | 通知中心内部投递客户端封装 |
| `resilience` | 内部调用弹性层（重试、熔断器 `Breaker`、超时控制） |
| `tlsutil` | 服务间双向 mTLS 凭证构造（`LoadServerCredentials` / `LoadMutualClientCredentials`）与基于文件 `mtime` 的 `GetConfigForClient` / `GetClientCertificate` 零停机热重载 |
| `leader` | 多副本后台任务单实例选主 `RunSingleton`（PostgreSQL 会话级咨询锁 / Redis Lua 租约），支撑全部 12 服务 `replicas: 2+` 无重复执行 |

### 数据库、缓存、消息与多租户

| 包名 | 核心导出 / 职责 |
|------|-----------------|
| `database` | 进程级 GORM 初始化 `InitDatabase`（委托 `dbscope.Open` + `dbschema.StartupDDL`） |
| `dbscope` | 租户隔离 `Tenant`、`Worker`、`System`、`WithCrossTenant`、`DefaultGORMConfig` 与 PG RLS `gak.scope` 绑定 |
| `dbschema` | `StartupDDL` 门控：`GAK_SCHEMA_MODE=auto`（开发） vs `verify`（校验 goose 迁移版本 96） |
| `connpool` | 数据库连接池护栏 `Apply`（默认 `MaxOpen=10`、`MaxIdle=5`，对齐 PG `max_connections=300` 预算） |
| `fullread` | `All[T]` 有界全量读取（每批 256 行，PG `NO SCROLL CURSOR` / SQLite 事务分页） |
| `tenant` | Schema 驱动 GORM 多租户插件 `Register`、`ApplyFilter`、`DisableScope`、`FromContext` |
| `tenantctx` | 零依赖叶子包，统一 `context.Context` 租户 ID typed key（消除循环依赖） |
| `redis` | 直连与 Redis Sentinel 高可用客户端构造 `NewClient` / `InitRedis` |
| `cache` | Redis 缓存封装、16 分片 L1 鉴权缓存与 `gak:auth:invalidate` 跨副本失效订阅 |
| `natsx` | NATS JetStream 持久消费者（批量处理、AckWait、MaxDeliver 与 DLQ 转发） |
| `outbox` | 事务性 Outbox（`Insert`、`Claim` `FOR UPDATE SKIP LOCKED`、`StartWorker`、`PruneSent`） |
| `jobbeat` | 后台定时任务心跳与运行记录上报（写入 `monitor_svc.ops_*`） |
| `pagination` | `GetPageRequest` 与 `Paginate`（默认 `page_size=10`，硬上限 `MaxPageSize=100`） |
| `model` | 核心共享 GORM 模型定义（用户、角色、菜单、租户、系统设置、PAT 等） |

### 鉴权、安全与审计

| 包名 | 核心导出 / 职责 |
|------|-----------------|
| `gatewayauth` | 解析网关注入的 `X-Auth-*` / `X-Act-Tenant-ID` 头；`RequireAnyPermission`、`RequireReadWritePermissions` |
| `middleware` | `NewAuthMiddleware`、`NewPermissionMiddleware`、`NewRoleMiddleware`、`PlatformAdminMiddleware`、`RejectPATMiddleware`、`RateLimit`、`CheckLoginLimit`、`SecurityHeaders`、`RequestID`、`Recovery`、`RequestLogger` |
| `jwt` | HS256 Access/Refresh/TOTP/WS Ticket 签发、多密钥零停机轮换（`JWT_PREVIOUS_SECRETS`）、Refresh Token Family 重放吊销与 L1 黑名单 |
| `authdao` | 跨核心服务复用的用户、权限与 Console Session DAO |
| `authz` | RBAC 权限辅助与数据范围（DataScope）GORM 插件、部门树缓存 |
| `consoleauth` | Console Cookie / Bearer 会话令牌提取与校验工具 |
| `passwordhash` | `argon2id`（默认）与 `bcrypt` 密码哈希及登录时透明升级 |
| `wsticket` | 短生命周期、一次性 WebSocket 握手票据签发与核销（避免长效 JWT 出现在 URL query） |
| `webhookx` | 出站 Webhook SSRF 校验（禁止内网/保留 CIDR 与重定向）、缓存安全 `http.Transport` 及 HMAC-SHA256 签名 |
| `secretbox` | 带版本 `key_id` 的 AES-256-GCM 密文信封（用于 TOTP、OIDC、边缘证书与 Webhook 密钥） |
| `envsecret` | 敏感配置读取：优先 Docker Swarm `/run/secrets/<key>`，再回退环境变量 |
| `secretstrength` | 生产环境弱口令 / 占位密钥启动校验门禁 |
| `audittrail` | 声明式 GORM 业务审计插件（主键有界校验、前后快照脱敏、强制事务提交至 Outbox / `audit_logs`） |
| `auditevents` | 数据变更审计事件结构与 NATS 发布器 |
| `oplog` | 异步操作日志处理器与脱敏记录 |
| `mask` | 基于结构体 tag 与敏感键名的通用脱敏（邮箱、手机、Token、路径、哈希等） |

### 配置、响应与通用业务工具

| 包名 | 核心导出 / 职责 |
|------|-----------------|
| `response` | 统一响应信封与稳定 `ErrorCode` 常量 |
| `errors` | 应用错误类型 `AppError`、哨兵错误与 HTTP 状态码映射 |
| `runtimeconfig` | 泛型带 TTL 刷新与并发合并（防惊群）的 `CachedSettingReader[T]`、安全策略热配置与失效广播 |
| `setting` | 系统设置读取辅助封装 |
| `sharedapi` | 模块依赖容器 `Dependencies{DB, Redis, SkipHealthRoutes}` 与通用脱敏辅助 |
| `captcha` | 图形验证码生成与一次性核销 |
| `excel` | 基于 `excelize` StreamWriter 的有界内存 xlsx 导入导出封装 |
| `exportproof` | 导出文件防篡改完整性证明辅助 |
| `idempotency` | 请求幂等键校验与防重放中间件 |
| `ipinfo` / `iploc` | 离线 `ip2region.xdb` 与在线回退 IP 归属地解析 |
| `mailer` | SMTP 邮件投递客户端封装 |

## 5. 英文 Go 源码规范与仓库自动化守卫

### 核心包英文 Go 源码门禁

为保持公开底座日志、错误信息与 OpenAPI 契约对国际开发者友好，仓库通过 `language_test.go` 与 `coverage_test.go` 对以下目录强制禁止 Go 源文件中出现中文汉字（`\p{Han}`）：

- `shared/pkg/{cache,database,errors,logger,middleware,pagination,redis,response}/`
- `auth/internal/{api/auth,service/auth}/`
- `file/internal/pkg/upload/`
- `system/internal/service/system/`
- `monitor/internal/{api/common,api/monitor,config,dao/monitor,middleware,openapi,service/auth,service/monitor,service/system}/`
- 此外，`audit/`、`system/`、`file/`、`monitor/`、`migrator/` 新增核心代码同样应坚持**纯英文注释、日志与错误文案**（`openapi` 包内的 `TestOpenAPIPackageHasNoHanCharacters` 会在 `go test` 时直接扫全目录）。

### 仓库可执行架构与治理守卫

提交代码与 CI 阶段会自动执行三类守卫：

1. **`python3 -B scripts/check-repo-guards.py`**（可加 `--local` 校验本机 git hooks）：
   - **Traefik 服务覆盖率**：`microservices/services/*` 下每个 HTTP 服务必须在 `microservices/docker-stack.yml` 同时存在 `<svc>-service` 定义与 `traefik.http.routers.<svc>.rule`。
   - **Compose / Swarm 隔离门控**：`microservices/docker-compose.yml` 中全部 12 个业务服务及 `frontend` 必须挂 `compose-fallback` profile。
   - **前端全局样式棘轮**：`microservices/web/src/index.css` 行数严格 `<= 500` 行。
   - **敏感文件跟踪禁令**：阻止 `.env`、`.env.*`（`.env.example` 除外）与本地治理台账进入 Git。
   - **活跃文档清洁度**：阻止活跃文档残留已退役旧仓库引用。
2. **`go test ./shared/...`（`shared/arch_guard_test.go`）**：
   - 禁止导入 `freeswitch-cc` 或已退役 `monolith`。
   - 禁止跨服务导入 `internal/`、禁止 `shared/pkg` 反向导入服务 `internal/`、禁止零消费者 `shared/pkg` 包。
   - 强制 `ai/internal/agentcore` 保持模型与协议中立、`ai/internal/agentadapter` 禁止把原始 `err.Error()` 透传给 LLM 可见错误、`ai/` 中 `.Table(...)` 必须显式带 `ai_svc.` 前缀。
3. **`bash scripts/check-code-layout.sh`**：校验引擎域子包路径与前端 `web/src/api/` 域子目录规范。

## 下一步

- 深入 PostgreSQL 多 Schema、Fail-Closed 租户隔离与 Goose 迁移 → [数据库、迁移与多租户开发](/guide/database-tenancy)
- 掌握 Traefik ForwardAuth、Auth v2、SSRF 与防篡改审计链 → [安全、鉴权与审计开发规范](/guide/security-dev)
- 跑通单测、基准测试、Lint 与 OpenAPI 3.1 契约闭环 → [测试、Lint 与 OpenAPI 契约开发](/guide/testing-contracts)
