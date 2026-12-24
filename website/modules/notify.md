---
title: "通知中心"
description: "GopherForge notify-service 架构指南：统一站内信收件箱、事务外发箱（notify_outbox_jobs）原子多渠道投递、模板与深链、用户偏好与免打扰、WebSocket 实时推送及 SQL GROUP BY 投递分析。"
---

# 通知中心

**`notify-service`**（默认端口 `8095`）是 GopherForge 的统一消息与多渠道通知中心：业务告警（Prometheus Alertmanager）、安全事件（异常登录）、审批待办（BPM）、工单升级（Ticket）、IM 转人工与呼叫中心余额预警均汇聚于此，通过**事务外发箱（Transactional Outbox）**实现站内信与外部渠道的原子提交、幂等补发与死信重放。

## 架构与投递链路

```text
  audit / bpm / ticket / im / cc / Alertmanager
        │  POST /api/v1/notify/internal/{send,alerts}
        │  (X-Internal-Token == NOTIFY_INTERNAL_TOKEN)
        ▼
  ┌──────────────────────────────────────────────────────────┐
  │  notify-service (:8095)                                  │
  │  1. 模板渲染 ({{var}} + link_tpl) & 分类归一化            │
  │  2. 用户偏好 / 免打扰（DND）过滤                          │
  │  3. 单事务原子提交：notify_messages + notify_outbox_jobs  │
  │  4. Redis/WS 实时推送 → system-service WS → NotificationBell│
  └──────────────────────────┬───────────────────────────────┘
                             │  Outbox Worker 池 (dbscope.Worker)
                             │  FOR UPDATE SKIP LOCKED + 悲观续租
                             ▼
     ┌──────────┬──────────┬───────────────────────┬──────────┐
     │  Email   │   SMS    │  IM 机器人 / Webhook   │  Voice   │
     │  (SMTP)  │ (system) │ feishu/wecom/dingtalk │(cc-svc)  │
     │          │          │ slack/webhook(SSRF安全)│          │
     └──────────┴──────────┴───────────────────────┴──────────┘
                             │
                             ▼
                  notify_delivery_logs（逐次留痕）
```

| 环节 | 核心保证 | 说明 |
|------|----------|------|
| 原子落库 | `notify_messages` + `notify_outbox_jobs` 同事务提交 | 突发流量不丢外发任务，进程崩溃重启自动恢复 |
| 24 小时幂等补漏 | `(tenant_id, user_id, ref_type, ref_id, created_at)` 索引查重 | 同业务引用 + 同模板 24 小时内重发，仅补齐缺失渠道，绝不重复送达已成功渠道 |
| 多副本安全 | PostgreSQL `FOR UPDATE SKIP LOCKED` + 悲观租约（默认 1 分钟） | 多副本并发抢单不双发；部分渠道失败仅对失败渠道指数退避重试 |
| 死信与重放 | 超过 `max_attempts`（默认 5 次）置为 `dead` | 管理台支持单条重放（`:id/replay`）与批量重放（`replay-dead`），重放后立即唤醒 worker |

## 核心能力

### 1. 统一站内信与实时未读同步

- **分类标签归一化**：收件箱消息按模板与来源自动归入统一分类——`ticket`、`im`、`bpm`、`ops_alert`、`cc`、`notice`（兼容 `alert` 别名），支持按分类与仅看未读筛选。
- **实时 WebSocket 推送**：站内信写入后经实时通知总线推送至 `system-service` 的 `/api/v1/ws/notifications`（带一次性票据握手与心跳保活），顶栏 `NotificationBell` 实时弹窗并更新未读数。
- **跨视图双向未读同步**：在顶栏通知抽屉与全页通知中心任一侧执行单条已读、批量已读（`batch-read`）、全部已读（`read-all`）或批量删除（`batch-delete`），两侧未读计数与列表状态即时双向同步，并联动触发工单等业务模块徽标刷新。

### 2. 模板引擎、预览与深链路由

- **`{{var}}` 占位符渲染**：模板按 `(tenant_id, code)` 唯一键管理，支持标题（`title_tpl`）、正文（`body_tpl`）与深链（`link_tpl`）变量插值。
- **内置模板与深链**：首次访问自动为租户播种默认模板，如 `im.transfer_human` 默认生成直达会话深链 `/im/desk?cid={{public_id}}`、`ops_alert` 直达 `/monitor/alerts`、`login_alert` 直达安全日志。
- **在线预览与测试发送**：控制台提供 `POST /api/v1/notify/templates/:id/preview` 实时渲染校验变量与 `POST /api/v1/notify/templates/:id/test-send` 向当前操作者发送测试消息。

### 3. 多渠道分发与用户偏好控制

- **可插拔外部渠道**：
  - **Email**：支持 DB 热配置（`runtimeconfig`）与 `NOTIFY_SMTP_*` 环境变量兜底；未配置时明确记录 `skipped`。
  - **SMS**：通过内网 `NOTIFY_SYSTEM_SMS_URL` + `SYSTEM_INTERNAL_TOKEN` 委托 `system-service` 统一走租户短信渠道与模板；本地演示模式可选 `stub`（生产环境 `NOTIFY_DEMO_MODE=false` 强制关闭 stub，避免虚假成功记录）。
  - **IM 机器人与通用 Webhook**：内置 `feishu`、`wecom`、`dingtalk`、`slack`、`webhook` 五类通道，支持在线配置 URL/签名密钥与一键连通性测试；出站全程经 `shared/pkg/webhookx` 防护 SSRF 与 DNS Rebinding。
  - **Voice 语音外呼**：配置 `NOTIFY_CC_API_BASE` + `NOTIFY_CC_INTERNAL_TOKEN` 后，可向 `cc-service` 的 `/api/v1/cc/internal/voice-notify` 派发紧急语音播报。
- **用户级偏好与免打扰（DND）**：`notify_user_preferences` 支持按个人维度静音指定消息分类（`muted_types_json`）、关闭指定外部渠道（`disabled_channels_json`），以及配置按时区生效的夜间免打扰窗口（默认 `22:00–08:00` `Asia/Shanghai`）。

### 4. SQL `GROUP BY` 投递分析与索引

`GET /api/v1/notify/analytics` 全部在数据库端通过 **SQL `GROUP BY`** 聚合渠道成功率、Top-15 模板排行与按日投递趋势，由以下复合索引支撑低延迟查询：

- `idx_notify_delivery_logs_tenant_created (tenant_id, created_at DESC)`
- `idx_notify_delivery_logs_tenant_ch_status_created (tenant_id, channel, status, created_at DESC)`
- `idx_notify_messages_list (tenant_id, user_id, id DESC)`
- `idx_notify_outbox_jobs_claim (status, next_at, id)`

## 数据模型

| 数据表 | 用途 | 关键字段与约束 |
|--------|------|----------------|
| `notify_messages` | 用户站内信收件箱 | `tenant_id`、`user_id`、`template_code`、`type`（`ticket`/`im`/`bpm`/`ops_alert`/`cc`/`notice`）、`link`、`ref_type`、`ref_id`、`read_at` |
| `notify_templates` | 多渠道通知模板 | 联合唯一键 `ux_notify_tpl_code (tenant_id, code)`、`title_tpl`、`body_tpl`、`link_tpl`、`channels`（逗号分隔） |
| `notify_outbox_jobs` | 事务外发箱队列 | `message_id`、`channels`、`contact_email`、`contact_phone`、`payload_json`、`status`（`pending`/`dead`）、`attempts`、`max_attempts`、`next_at` |
| `notify_delivery_logs` | 外部渠道逐次投递日志 | `channel`、`target`、`status`（`sent`/`skipped`/`failed`/`stub`）、`detail`、`created_at` |
| `notify_user_preferences` | 个人通知偏好与免打扰 | 联合唯一键 `ux_notify_user_pref_tenant_user (tenant_id, user_id)`、`muted_types_json`、`disabled_channels_json`、`dnd_*` |

## 核心接口与 RBAC 权限

| 分组 | 方法与路径 | 权限/鉴权 | 说明 |
|------|------------|-----------|------|
| 个人收件箱 | `GET /api/v1/notify/messages` · `/unread-count` | 已登录用户（仅本人） | 分页查询收件箱与未读数 |
| 已读与清理 | `POST /api/v1/notify/messages/{:id/read,read-all,batch-read,batch-delete}` | 已登录用户（仅本人） | 单条/批量已读、全标已读与批量删除 |
| 偏好与渠道 | `GET/PUT /api/v1/notify/preferences` · `GET /api/v1/notify/{channels,deliveries}` | 已登录用户（仅本人） | 维护免打扰/渠道偏好，查看可用渠道与个人投递记录 |
| 模板治理 | `/api/v1/notify/templates`（CRUD）· `POST /:id/{preview,test-send}` | `notify:template:read` / `write` | 模板维护、变量预览与测试发送 |
| 投递分析 | `GET /api/v1/notify/deliveries/all` · `GET /api/v1/notify/analytics` | `notify:template:read` | 全量投递日志与 SQL `GROUP BY` 投递统计 |
| Outbox 死信运维 | `GET /api/v1/notify/outbox` · `POST /outbox/{:id/replay,replay-dead}` · `DELETE /outbox/:id` | `notify:template:read` / `write` | 排查与重放死信任务 |
| 机器人渠道 | `GET/PUT /api/v1/notify/webhook-channels` · `POST /webhook-channels/:channel/test` | `notify:template:read` / `write` | 配置与测试飞书/企微/钉钉/Slack/Webhook 机器人 |
| 内部发送 | `POST /api/v1/notify/internal/send` · `POST /api/v1/notify/internal/alerts` | `X-Internal-Token`（fail-closed） | 服务间发送通知与接收 Alertmanager 告警 |

## 跨模块集成

- **认证与审计**：登录风控检出新 IP/设备后推送 `login_alert`（见[认证与安全](/modules/auth)、[审计日志](/modules/audit)）。
- **审批流 / 工单 / IM / 呼叫中心**：审批待办与终态、工单指派与 SLA 升级、IM 转人工（带深链）、呼叫中心低余额预警与语音通知均通过内部发送契约联动（见[BPM](/modules/bpm)、[工单](/modules/ticket)、[IM](/modules/im)、[呼叫中心](/modules/cc)）。
- **监控告警**：Alertmanager 将分组去抖后的告警推送至 `/api/v1/notify/internal/alerts`，写入 `ops_alert` 分类并推送至 `NOTIFY_ALERT_USER`（默认 `1`）及已启用的外部渠道（见[监控与可观测](/modules/observability)）。

## 服务间内部发送契约示例

```text
POST /api/v1/notify/internal/send
Headers:
  X-Internal-Token: <NOTIFY_INTERNAL_TOKEN>
  Content-Type: application/json
Body:
{
  "tenant_id": 1,
  "user_ids": [12],
  "template_code": "im.transfer_human",
  "ref_type": "im_conversation",
  "ref_id": "conv_9f2a1c",
  "vars": { "public_id": "conv_9f2a1c", "reason": "访客请求人工" }
}
```

- 同一 `(tenant_id, user_id, ref_type, ref_id)` + `template_code` 在 24 小时内重发时，服务端按已投递记录自动去重，只为缺失渠道补建 Outbox 任务；
- 死信任务（`status = dead`）不会自动无限重试，需在控制台修复渠道凭据或网络后点击单条重放或「全部重放死信」。

## 配置与运维要点

| 环境变量 | 默认值 | 说明 |
|----------|--------|------|
| `APP_PORT` | `8095` | HTTP 端口（同时监听内部 gRPC `:9085`）；提供 `/api/v1/notify/health/{live,ready}` |
| `NOTIFY_INTERNAL_TOKEN` | 空 | 内部发送与告警入口鉴权密钥（边缘网关 `internal-api-deny` 阻断外部 `/api/v1/notify/internal/*` 返回 `403`）；生产环境为空或弱值时自动归零并 fail-closed |
| `NOTIFY_DB_SCOPE` | `strict` | `v2.5.0` 7/7 全域强制启用 PostgreSQL `FORCE RLS` DefaultDeny（`gak_rt_notify` 运行时角色） |
| `NOTIFY_OUTBOX_WORKERS` / `NOTIFY_OUTBOX_QUEUE` | `4` / `1024` | 外发异步 worker 并发数与有界队列配置（多副本 `2+` 下支持并发安全租约抢单与选主调度） |
| `NOTIFY_SMTP_HOST` / `PORT` / `USER` / `PASSWORD` / `FROM` | 空 / `587` | 邮件外发环境变量兜底（DB 热配置优先） |
| `NOTIFY_SYSTEM_SMS_URL` / `SYSTEM_INTERNAL_TOKEN` | 空 | 委托 `system-service` 发送真实短信 |
| `NOTIFY_CC_API_BASE` / `NOTIFY_CC_INTERNAL_TOKEN` | 空 | 委托 `cc-service` 派发 TTS 语音通知 |
| `NOTIFY_DEMO_MODE` | 非生产 `true`，生产 `false` | 控制是否允许 SMS `stub` 演示模式；生产关闭以保证未配置渠道如实报 `skipped` |

::: warning 租户上下文与后台 Worker 边界
面向用户的读写与模板治理均强制通过 `dbscope.Tenant` 按请求租户隔离；仅 Outbox 抢单 worker（`ClaimOutboxJobs`）和后台维护路径显式使用 `dbscope.Worker`，并在读取联系方式与写入投递日志时严格带回任务所属 `tenant_id`。
:::
