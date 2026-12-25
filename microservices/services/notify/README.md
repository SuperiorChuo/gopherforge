# `notify-service`（统一消息中心与多通道 Outbox 投递 · `v2.5.0`）

> 完整通知模块文档见文档站：[统一消息通知](https://superiorchuo.github.io/gopherforge/docs/modules/notify.html) · [API 参考](https://superiorchuo.github.io/gopherforge/docs/reference/api.html)。

**`notify-service`**（HTTP `:8095` / 内部 gRPC `:9085`，Schema `notify_svc,public`）是 GopherForge 核心平台的统一站内信与多通道异步外发引擎。该服务不合入 `allinone-core`，在 `allinone` 与 `microservices` 两种拓扑下均独立以 `replicas: 2+` 部署，生产启用 **`NOTIFY_DB_SCOPE=strict`**（映射为 `GAK_DB_SCOPE=strict`，配合 `gak_rt_notify` PostgreSQL `FORCE RLS` DefaultDeny）。

## 核心职责

- **多通道异步 Outbox 投递**：统一支持站内信（`inbox`，经 Redis 桥接推送前端 WebSocket）、SMTP 邮件（支持 `system_settings` `notify.smtp` 30s 热配置与环境变量兜底）、短信（经 `system-service` `/internal/v1/sms/send` 投递，生产环境自动禁用 stub）、语音通知（经 `cc-service` `/api/v1/cc/internal/voice-notify` 入队）及多通道 IM 机器人 Webhook（受 `webhookx` SSRF 防护与 30s 热刷新保护）。阻塞外呼统一移入有界异步 Outbox Worker，并提供 DLQ 列表、单条重放与死信批量重放（`/api/v1/notify/outbox/*`）。
- **模板管理、个人偏好与送达分析**：支持消息模板 CRUD（接入 `audittrail` 审计）、变量预览与测试发送（`/api/v1/notify/templates/*`）、用户级接收偏好设置（`/api/v1/notify/preferences`）、未读数与批量已读/删除，以及全量投递日志与通道送达分析（`/api/v1/notify/analytics`）。
- **统一内部发信与告警接入（HTTP + gRPC `:9085`）**：提供 `POST /api/v1/notify/internal/send`、`POST /api/v1/notify/internal/alerts`（Alertmanager/监控告警入站）与 `notify.v1.NotifyService`（`InternalSend` / `InternalAlert`，受 `GRPC_INTERNAL_TOKEN` 与可选 `tlsutil` mTLS 保护），并通过 `identity-service` 内部契约解析收件人联系方式。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` / `GRPC_PORT` | `8095` / `9085` | HTTP 与内部 gRPC 端口，探针 `/api/v1/notify/health/{live,ready}`，指标 `/metrics` |
| `DB_SEARCH_PATH` | `notify_svc,public` | PostgreSQL Schema 搜索路径 |
| `NOTIFY_DB_SCOPE` / `GAK_DB_SCOPE` | `strict`（生产） | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_notify` 角色） |
| `NOTIFY_INTERNAL_TOKEN` / `GRPC_INTERNAL_TOKEN` | 空 | 内部发信 HTTP 与 gRPC 鉴权令牌（生产空值 fail-closed） |
| `IDENTITY_API_BASE` / `INTERNAL_TOKEN` | `http://go-admin-kit-identity:8083` | 调用 `identity-service` 解析收件人联系方式与租户校验 |
| `NOTIFY_SYSTEM_SMS_URL` / `SYSTEM_INTERNAL_TOKEN` | 空 | 对接 `system-service` 统一短信发送流水线 |
| `NOTIFY_CC_API_BASE` / `NOTIFY_CC_INTERNAL_TOKEN` | 空 | 对接 `cc-service` 语音外呼通知队列 |
| `NOTIFY_SMTP_*` / `NOTIFY_OUTBOX_WORKERS` | 空 / `4` | SMTP 兜底配置与异步外发 Worker 并发度 |

## 本地运行

先在 `microservices/` 目录启动独立数据栈并完成迁移，再启动本服务：

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 DB_SEARCH_PATH=notify_svc,public JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/notify && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/notify`（边缘路由默认拦截 `/api/v1/notify/internal/*` 返回 `403`）。
