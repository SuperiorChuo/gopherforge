---
title: "系统配置与运营"
description: "GopherForge system-service 架构指南：DB 热配置与共享 Redis Pub/Sub（runtimeconfig）、配置快照脱敏预览与无损回滚、字典/公告/错误码/短信、租户级在线用户 ZSet、Webhook SSRF/HMAC 治理、ACME HTTP-01 边缘证书（/api/v1/edge-certs）与内置 OpenAPI 3.1 浏览器。"
---

# 系统配置与运营

**`system-service`** 承载平台「轻配置态」运营基础设施，核心理念是**需要在线调整的参数一律进数据库热生效，环境变量仅作兜底**；同时统一提供字典、公告、错误码、短信网关、租户级在线用户会话治理、实时通知 WebSocket、ACME HTTP-01 边缘 TLS 证书自动化签发，并在控制台系统运营菜单下联动展示 Webhook 治理与交互式 OpenAPI 3.1 文档浏览器。

## 架构与配置热生效链路

```text
  控制台 (系统设置 / 快照 / 字典 / 公告 / 短信 / 在线用户 / 边缘证书 / /system/api-docs)
        │                                                       │
        ▼                                                       ▼
  ┌──────────────────────────────────────────────┐   ┌────────────────────────────────┐
  │ system-service (Swarm 2 副本 start-first HA)  │   │ audit-service (系统运营联动)    │
  │ · system_settings + system_setting_snapshots │   │ · /api/v1/webhooks*            │
  │ · runtimeconfig 引用计数单一 Redis Pub/Sub    │   │ · webhookx SSRF 防护 + HMAC 验签│
  │ · dicts / notices / error_codes / sms_*      │   └────────────────────────────────┘
  │ · online_users:tenant:<id> 滑动 TTL ZSet      │
  │ · /api/v1/ws/notifications (wsticket)        │
  │ · /api/v1/edge-certs + /.well-known/acme...  │
  └──────────────┬─────────────────────┬─────────┘
                 │                     │
      Redis Pub/Sub (共享单连接)   Traefik 动态配置目录
      6 个 allinone 模块即时失效   :443 证书零重启热加载
```

| 能力域 | 核心设计 | 运维收益 |
|--------|----------|----------|
| DB 热配置（`runtimeconfig`） | 30s TTL 本地缓存 + Env 兜底 + **引用计数共享单条 Redis Pub/Sub 连接** | `allinone-core` 下 6 个模块共用 1 条订阅连接，配置保存毫秒级广播失效，最后订阅者退出自动释放连接 |
| 配置快照与回滚 | `system_setting_snapshots` 列表脱敏预览 + 原文落库无损回滚 | 避免误改安全策略/AI/SMTP 配置导致雪崩，回滚后自动发布失效通知 |
| 在线用户会话 | 租户隔离 ZSet（`online_users:tenant:<id>`）+ 写时裁剪 + 滑动 TTL | **彻底停止写入旧全局 `online_users` 键**，杜绝 Redis `noeviction` 下的无限泄漏，租户统计 O(1) `ZCARD` |
| 边缘 TLS 证书 | `system-service` 独占 ACME HTTP-01 挑战 + AES-256-GCM 私钥加密 | 多副本共享 `edge_acme_challenges` 表，签发后原子写入 Traefik 动态配置实现 `:443` 零重启热重载 |

## 核心能力

### 1. 运行时 DB 热配置与版本化配置快照

- **平台级与租户级双层配置**：`system_settings` 按 `分组.键`（如 `security.policy`、`ai.provider`、`email.notification`、`weather.provider`）保存 JSON 配置，控制台元数据驱动渲染表单。平台级路由 `/api/v1/system-settings` 要求**平台管理员 + `system:setting:*`**；受白名单约束的租户覆盖路由 `/api/v1/tenant-settings` 允许租户管理员配置自己的 AI / 邮件 / 天气覆盖项。
- **共享引用计数失效总线（`shared/pkg/runtimeconfig`）**：`invalidationHubManager` 将同一进程内所有模块对失效频道的订阅复用到**单条 Redis Pub/Sub 连接**，在双模 `allinone-core` 中 6 个核心模块不再各自占用独立长连接，且最后一个订阅者取消上下文时自动关闭连接，无 goroutine 泄漏。
- **配置快照、脱敏预览与无损回滚**：通过 `/api/v1/system-settings/snapshots` 创建命名快照并持久化至 `system_setting_snapshots`：查询与预览阶段经 `maskSnapshotPayload` 对密钥字段脱敏展示，执行 `POST /api/v1/system-settings/snapshots/:id/rollback` 时直接使用库中完整原始值**无损恢复**全部配置键并触发热失效。

### 2. 字典、公告、错误码与短信管理

- **字典管理**：`dict_types` + `dict_items` 二级结构，为全站下拉框与状态标签提供统一数据源（`/api/v1/dicts/:code`、`/dicts/all`）。
- **通知公告**：发布/下架管理与登录生效公告拉取（`/api/v1/notices/active`），配合 `/api/v1/notices/dashboard-summary` 输出仪表盘摘要。
- **错误码目录**：`error_codes` 支持在线编辑面向用户的业务错误文案，各服务通过 30s TTL 缓存热生效（`/api/v1/error-codes/all`），改文案无需发版。
- **短信三件套与内网发送**：渠道（可插拔 `debug` / 阿里云 / 腾讯云）+ 模板 + 发送日志；同网络业务服务（如 `notify-service`）可调用 `POST /internal/v1/sms/send`（`X-Internal-Token` 校验，`SYSTEM_INTERNAL_TOKEN` 留空返回 `503`，生产拒绝弱值与占位符），统一走租户模板校验与日志落库。

### 3. 在线用户治理与实时通知 WebSocket

- **无泄漏租户级在线用户索引**：`OnlineUserService` 写入会话（`online_user:<token_id>`）时在 Redis 事务流水线中仅维护用户级（`online_users:user:<uid>`）与租户级（`online_users:tenant:<tid>`）两个 ZSet，同步执行 **`ZRemRangeByScore("-inf", now)` 写时裁剪**与 **`ExpireNX` + `ExpireGT` 滑动 TTL**——不再向旧全局 `online_users` 写入成员，彻底消除无查询场景下僵尸成员累积导致的内存泄漏。支持租户级列表、计数与强制踢下线（`DELETE /api/v1/online-users/:token_id`）。
- **WebSocket 实时通知**：先经受鉴权的 `POST /api/v1/ws/notifications/ticket` 签发 `shared/pkg/wsticket` 一次性短期票据，再连 `GET /api/v1/ws/notifications`（由网关 `system-open` 放行），避免长期 JWT 出现在 URL 与访问日志中。

### 4. Webhook 管理（SSRF 防护与 HMAC 签名校验）

控制台「系统管理 → Webhook」面向运维统一管理出站事件订阅与投递（后端路由由 `audit-service` 挂载，权限前缀 `system:webhook:*`），底层复用 `shared/pkg/webhookx`：

- **SSRF 防护与缓存 Transport**：创建与每次拨号均解析并校验目标 IP，拦截私网、回环、链路本地、保留段 CIDR，防止 DNS Rebinding 与 30x 重定向跳入内网。
- **HMAC-SHA256 签名与在线验签器**：请求按 `v1=hex(HMAC-SHA256(secret, timestamp + "." + body))` 签名；提供 **`POST /api/v1/webhooks/verify-signature`** 供接收方在线校验签名逻辑，支持密钥轮换（`/:id/reset-secret`）、投递日志查询（`/api/v1/webhook-deliveries`）与失败重投（`/:id/redeliver`）。

### 5. 边缘 TLS 证书（ACME HTTP-01）与内置 OpenAPI 3.1 浏览器

- **ACME HTTP-01 全生命周期（`/api/v1/edge-certs`）**：`system-service` 是集群唯一的 ACME HTTP-01 边缘证书签发者，独立承接 `GET /.well-known/acme-challenge/:token`（挑战令牌落库 `edge_acme_challenges`，支持 Swarm 2 副本高可用，不与 Traefik 内置 resolver 竞争）：
  - **加密落库与双因子导出**：ACME 账户私钥与证书私钥以 **AES-256-GCM** 加密存储于 `edge_tls_certificates`；导出私钥（`POST /api/v1/edge-certs/:id/export`）要求**平台管理员 + `system:edge-cert:export` + 登录密码与 TOTP 二次验证**，并强制写入审计日志；
  - **Traefik 零重启热加载**：支持申请、签发（`issue`）、续期（`renew`）、部署（`deploy`）、指纹探测（`probe`）与异步任务追踪（`edge_cert_tasks`）；签发后原子写入 Traefik file-provider 动态配置目录，网关 `:443` 零重启热更新证书。

```text
ACME HTTP-01 自动化签发与热部署流程：
1. POST /api/v1/edge-certs → 注册域名并下发异步签发任务 (edge_cert_tasks)
2. Worker 写入 edge_acme_challenges → CA 回调 GET /.well-known/acme-challenge/:token（多副本无状态应答）
3. 签发成功 → 私钥经 AES-256-GCM 封装落库 → 原子写入 EDGE_CERT_TRAEFIK_DYNAMIC_DIR
4. Traefik file-provider 自动热加载 :443 证书 → 可选 POST /:id/probe 核对线上 TLS 指纹
```

- **内置交互式 API 文档（`/system/api-docs`）**：控制台内置 OpenAPI 3.1 浏览器，实时拉取聚合规范 `/api/v1/openapi.json`（覆盖 **615 条路径 / 767 个端点 / 13 个分组 / 1,251 个强类型组件 Schema**），支持分组筛选、端点检索与参数/响应模型查看。

## 数据模型

| 数据表 | 用途 | 关键特性 |
|--------|------|----------|
| `system_settings` / `tenant_settings` / `system_setting_snapshots` | 平台热配置、租户覆盖与版本快照 | `group.key` JSON 存取、快照脱敏预览与完整回滚 |
| `dict_types` / `dict_items` / `notices` / `error_codes` | 字典、公告与错误码目录 | 租户隔离、错误码 30s TTL 缓存热生效 |
| `sms_channels` / `sms_templates` / `sms_logs` | 短信渠道、模板与发送日志 | `debug`/阿里云/腾讯云可插拔 |
| `edge_tls_certificates` / `edge_cert_tasks` / `edge_acme_challenges` | ACME 证书、异步任务与 HTTP-01 挑战 | AES-256-GCM 加密私钥、多副本共享挑战表 |

## 核心接口与 RBAC 权限

| 分组 | 代表端点 | 权限码 |
|------|----------|--------|
| 热配置与快照 | `/api/v1/system-settings`（含 `/batch`、`/snapshots`、`/snapshots/:id/rollback`）· `/api/v1/tenant-settings` | `system:setting:{list,update,delete}`（平台级另需 PlatformAdmin） |
| 字典 / 公告 / 错误码 | `/api/v1/dict-types*` · `/dict-items*` · `/notices*` · `/error-codes*` | `system:{dict,notice,errcode}:{list,create,update,delete}` |
| 短信与内网发送 | `/api/v1/sms/{channels,templates,logs,send}` · `POST /internal/v1/sms/send` | `system:sms-*` / `system:sms:send` / `X-Internal-Token` |
| 在线用户与通知 WS | `GET /api/v1/online-users{,/count}` · `DELETE /online-users/:token_id` · `POST /ws/notifications/ticket` · `GET /ws/notifications` | `system:online-user:{list,kick}` / 登录用户 |
| Webhook 运维（`audit-service`） | `/api/v1/webhooks` · `POST /webhooks/verify-signature` · `POST /webhooks/:id/reset-secret` · `/api/v1/webhook-deliveries{,/:id/redeliver}` | `system:webhook:{list,create,update,delete,reset-secret}` |
| 边缘 TLS 证书 | `/api/v1/edge-certs`（含 `/capabilities`、`/:id/{issue,renew,deploy,probe,tasks,certificate,export,download}`） | PlatformAdmin + `system:edge-cert:{list,issue,export,delete}` |

## 配置与运维要点

| 环境变量 | 说明 |
|----------|------|
| `SYSTEM_INTERNAL_TOKEN` | 保护 `POST /internal/v1/sms/send`；为空返回 `503`，生产环境拒绝弱值或占位符 |
| `EDGE_CERT_CURRENT_KEY_ID` / `EDGE_CERT_ENCRYPTION_KEY` | ACME 账户与证书私钥 AES-256-GCM 加密当前密钥对（成对配置） |
| `EDGE_CERT_PREVIOUS_KEY_ID` / `EDGE_CERT_PREVIOUS_ENCRYPTION_KEY` | 可选旧加密密钥对，支持零停机平滑密钥轮换 |
| `EDGE_CERT_STORAGE_ROOT` / `EDGE_CERT_TRAEFIK_DYNAMIC_DIR` | 证书落盘根目录与 Traefik file-provider 动态配置目录（实现 `:443` 热重载） |
| `EDGE_CERT_WORKER_ENABLED` / `RENEW_BEFORE_DAYS` / `TASK_POLL_SECONDS` | 异步签发/续期 Worker 开关、到期前续期天数（1–60）与任务轮询间隔（1–60s） |
| `EDGE_CERT_CHALLENGE_TTL_MINUTES` | HTTP-01 挑战记录有效分钟数（5–60） |
| `EMAIL_NOTIFICATION_ENABLED` / `EMAIL_SMTP_*` | 公告邮件通知环境变量兜底（优先级低于 `system_settings` 热配置） |

### 典型排错与高可用提示

- **高可用部署**：Swarm 模式下 `system-service` 以 2 副本 `start-first` 滚动发布，依赖共享数据库表 `edge_acme_challenges` 完成无状态 HTTP-01 应答，并可通过 `/api/v1/edge-certs/:id/probe` 即时校验公网指纹。
- **Webhook 验签排查**：接收方可将收到的请求体、时间戳与签名头贴入「Webhook → 签名校验」（`POST /api/v1/webhooks/verify-signature`）即时核对算法；生产组合根严禁放开 `webhookx.Policy` 的私网/明文 HTTP 开关。
- **扩展与诊断**：`system-service` 同时托管[代码生成器](/modules/codegen)与权限菜单诊断（`/api/v1/menus/permission-diagnostics`），菜单与权限体系详见[RBAC 权限体系](/modules/rbac)，通知实时推送联动详见[通知中心](/modules/notify)。
