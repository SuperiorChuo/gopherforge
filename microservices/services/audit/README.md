# `audit-service`（合规审计链、安全事件检测与出站 Webhook · `v2.5.0`）

> 完整合规审计文档见文档站：[审计与 Webhook](https://superiorchuo.github.io/gopherforge/docs/modules/audit.html) · [安全开发规范](https://superiorchuo.github.io/gopherforge/docs/guide/security-dev.html) · [API 参考](https://superiorchuo.github.io/gopherforge/docs/reference/api.html)。

**`audit-service`**（HTTP `:8085` / 内部 gRPC `:9082`，Schema `audit_svc,public`）是 GopherForge 核心平台底座的合规审计日志归档、异常安全事件检测与企业出站 Webhook 投递服务，支持独立 `replicas: 2+` 多副本部署或合入双模 `allinone-core`（6 核合一）运行，生产启用 **`CORE_DB_SCOPE=strict`**（映射为 `GAK_DB_SCOPE=strict`，配合 `gak_rt_core` PostgreSQL `FORCE RLS` DefaultDeny）。

## 核心职责

- **防篡改审计哈希链与日志检索**：统一查询与导出登录日志（`/api/v1/login-logs`）、操作日志（`/api/v1/operation-logs`）及数据变更审计日志（`/api/v1/logs/audit`），支持 SHA-256 防篡改哈希链校验与周期封存（`verify-chain` / `seal-chain`）。
- **异步审计消费、Outbox 投递与内部 gRPC（`:9082`）**：订阅 NATS JetStream `audit.log.>`（`audit_events` 流）并同事务写入 `audit_svc` 与幂等消费回执（迁移 `000094`）；内置 `outbox` Worker 轮询 `public.outbox_events` 投递至 NATS；同时暴露 `audit.v1.AuditService/WriteLog` 内部 gRPC 端点（受 `GRPC_INTERNAL_TOKEN` 与可选 `tlsutil` mTLS 保护）。
- **分布式单活安全检测与留存清理**：经 `leader.RunSingleton`（LockID `211`）保证多副本零重复执行——消费 `auth-service` Redis 登录事件、按窗口阈值巡检高频写入/越权/异常失败并生成安全与登录风险事件（`/api/v1/security-events`、`/api/v1/login-risk-events`，联动 `notify-service` 告警），同时定时清理超期日志。
- **企业出站 Webhook 引擎**：提供多租户 Webhook 订阅配置、HMAC 签名校验（`webhookx` 防 SSRF 与 DNS Rebinding）、`secretbox` 静态密钥加密（`WEBHOOK_ENCRYPTION_KEY`）、异步重试投递 Worker 与失败记录一键重放（`/api/v1/webhooks`、`/api/v1/webhook-deliveries`）。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` / `GRPC_PORT` | `8085` / `9082` | HTTP 与内部 gRPC 端口，健康探针 `/api/v1/health/{live,ready}`，指标 `/metrics` |
| `DB_SEARCH_PATH` | `audit_svc,public` | PostgreSQL Schema 搜索路径 |
| `CORE_DB_SCOPE` / `GAK_DB_SCOPE` | `strict`（生产） | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_core` 角色） |
| `NATS_URL` | — | NATS JetStream 地址（审计事件消费与 `outbox_events` 投递） |
| `WEBHOOK_ENCRYPTION_KEY` | 空 | Webhook 签名密钥加密主密钥（32 字节 Base64，空值时禁用投递 Worker） |
| `NOTIFY_API_BASE` / `NOTIFY_INTERNAL_TOKEN` | — | 安全事件异常告警推送至 `notify-service` 的内网基址与令牌 |
| `AUDIT_LOG_RETENTION_DAYS` | 配置项默认 | 操作与登录日志自动清理留存天数 |

## 本地运行

先在 `microservices/` 目录启动独立数据栈并完成迁移，再启动本服务：

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 DB_SEARCH_PATH=audit_svc,public JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/audit && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/login-logs`、`/api/v1/operation-logs`、`/api/v1/logs/audit`、`/api/v1/security-events`、`/api/v1/login-risk-events`、`/api/v1/webhooks`、`/api/v1/webhook-deliveries`。
