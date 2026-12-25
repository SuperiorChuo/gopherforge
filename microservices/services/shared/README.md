# `shared`（全平台 Go 共享基础设施包 · `v2.5.0`）

> 架构与后端开发规范见文档站：[系统架构](https://superiorchuo.github.io/gopherforge/docs/guide/architecture.html) · [后端开发指南](https://superiorchuo.github.io/gopherforge/docs/guide/backend-dev.html) · [数据库与租户隔离](https://superiorchuo.github.io/gopherforge/docs/guide/database-tenancy.html) · [安全开发规范](https://superiorchuo.github.io/gopherforge/docs/guide/security-dev.html)。

**`microservices/services/shared/pkg/`** 是 GopherForge 单 Go Module（`github.com/go-admin-kit/services`）的公共底座，汇聚 **55 个共享包**，服务于全部 12 个业务微服务、`allinone-core` 双模入口与独立 `migrator`。所有跨服务导入边界与隔离约束由同目录下的 `arch_guard_test.go` 在 CI 中通过 Go AST 静态守护。

## 核心可复用包速览

| 分层 | 包名（`shared/pkg/*`） | 核心职责 |
|------|------------------------|----------|
| **数据隔离与连接池** | `dbscope` | 将请求租户上下文绑定至 PostgreSQL `gak.scope` 会话变量以驱动 `FORCE RLS` DefaultDeny（`GAK_DB_SCOPE=strict\|mixed\|off`），校验 `gak_rt_*` 非特权角色，提供 `Tenant()` / `Worker()` / `System()` 与有界 `PrepareStmt` LRU 配置 |
| | `tenant` | Schema 驱动的 GORM 多租户隔离插件（凡含 `tenant_id` 列的模型自动附加过滤与写入约束），提供 `FromContext` / `WithContext` 与平台级显式跨租户逃生口 `DisableScope` |
| | `fullread` | 无静默截断的全量配置/调度集读取器；PostgreSQL 下基于单事务 `NO SCROLL, WITHOUT HOLD` 游标保证一致快照且单批内存受控 |
| | `connpool` | 统一 PostgreSQL `database/sql` 连接池护栏（默认 `MaxOpenConns=10` / `MaxIdleConns=5`，支持 `DB_MAX_OPEN_CONNS` / `DB_MAX_IDLE_CONNS` 覆盖，对齐全栈多副本连接预算） |
| **鉴权与安全护栏** | `gatewayauth` | 消费 Traefik `ForwardAuth` 注入的可信 `X-Auth-*` 身份与权限头，提供 `RequireAnyPermission` / `RequireReadWritePermissions` 动作级权限中间件 |
| | `middleware` | 跨服务共享 Gin 中间件：`RequestID`、`RequestLogger`、`ErrorHandler`、`SecurityHeaders`、动态限流 `rate_limit`、防爆破 `login_limit`、健康探针与 `ServeWithGraceful` |
| | `wsticket` | 短时效一次性 WebSocket 握手票据签发与原子消费（支持 Redis 跨副本共享与本地内存回退），杜绝长效 JWT 暴露于 URL Query |
| | `webhookx` | 出站 Webhook 签名与 SSRF 防护传输层，在拨号阶段逐跳解析校验目标地址，阻断私网/回环目标、重定向绕过与 DNS Rebinding |
| **通信、选主与热配置** | `grpcx` | 内部 gRPC Server/Client 基建、进程内 `ConnPool` 复用、DNS/Consul 服务发现、重试策略、`GRPC_INTERNAL_TOKEN` 恒定时间鉴权与 OTel 传播 |
| | `tlsutil` | 服务间双向 mTLS 凭证加载与零停机热轮转工具（读取 `TLS_CERT_PATH` / `TLS_KEY_PATH` / `TLS_CA_PATH`，开发默认明文、生产可强制开启 mTLS） |
| | `leader` | 多副本单活后台任务协调器（`RunSingleton`），优先使用 PostgreSQL 会话咨询锁或 Redis 原子 CAS 租约，保障告警/结算/超时扫描零重复执行 |
| | `runtimeconfig` | 泛型运行时热配置缓存状态机（`CachedSettingReader[T]`，TTL 刷新并在故障时保留上次有效值）与跨服务 Redis Pub/Sub 失效广播 |
| **可观测与业务工具** | `observability` | OpenTelemetry 链路追踪初始化、`GinTracing` 请求 Span 中间件与出站 HTTP W3C TraceContext 注入（`InjectTraceContext`） |
| | `excel` | 基于 `excelize` `StreamWriter` 的流式 `.xlsx` 导出（自动设置 RFC 5987 下载头）与带行数上限保护的首表批量导入封装 |

> 其余配套基础包还包括 `bootstrap`、`audittrail`、`auditevents`、`authz`、`cache`、`dbschema`、`envsecret`、`graceful`、`idempotency`、`identityclient`、`jwt`、`metrics`、`natsx`、`notifyclient`、`outbox`、`secretbox`、`secretstrength` 等，均遵循“零孤立消费者”原则按需复用。

## 架构边界守护（`arch_guard_test.go`）

`shared/arch_guard_test.go` 在测试阶段扫描 `microservices/services/` 下全部 `.go` 文件，强制执行以下规则：

1. 禁止将独立伴生线 `freeswitch-cc` 或外部非微服务代码导入微服务二进制。
2. 禁止跨服务直接导入其他服务的 `internal/` 包（共享契约一律沉淀至 `shared/pkg` 或 `api/` Protobuf）。
3. 禁止 `shared/pkg` 反向依赖任何业务服务的 `internal/` 包，且禁止残留零外部消费者的孤立共享包。
4. 保护 `ai/internal/agentcore` 的模型/协议/供应商中立性，拦截 `agentadapter` 向模型透传原始存储错误及 `ai` 业务表未限定 `ai_svc.` 前缀的查询。

```bash
cd microservices/services && go test ./shared/...
```
