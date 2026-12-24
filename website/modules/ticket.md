---
title: "工单与 SLA 引擎"
description: "GopherForge ticket-service 架构指南：工单全生命周期、SLA 策略与 2 分钟锁安全超时升级、条件自动分单、模板/宏、AI 协同、SQL GROUP BY 分析与全渠道闭环。"
---

# 工单与 SLA 引擎

**`ticket-service`**（默认端口 `8094`）是 GopherForge 的横向工单与 SLA 引擎，覆盖工单创建、条件分单、流转协同、SLA 计时与自动升级、批量处理、工单合并、满意度评价、AI 辅助处置以及多维 SQL 聚合统计，全程默认强制租户隔离。

## 架构与处理链路

工单既支持控制台/移动端手工发起，也与 IM 客服、呼叫中心共享上下文软关联（不设跨库外键），并通过持久化任务表向通知中心可靠投递指派与超时提醒：

```text
  控制台 / /m/tickets / ⌘K / IM 工作台 / CC 弹屏
                        │
                        ▼
        Traefik auth-chain (ticket:read / ticket:write)
                        │
                        ▼
      ┌─────────────────────────────────────────────┐
      │  ticket-service (:8094)                     │
      │  · 路由规则自动分单 → SLA 策略计算 FRT/DueAt  │
      │  · 状态机 + 追加式事件流 (ticket_events)      │
      │  · 2 分钟后台调度：单次策略预取 + 锁安全升级   │
      │  · AI 辅助：triage / summarize / draft-reply │
      └──────────┬───────────────────────┬──────────┘
                 │                       │
      ai-service (AI_INTERNAL_TOKEN)   notify-service (NOTIFY_INTERNAL_TOKEN)
      智能分流 / 摘要 / 草拟回复        ticket_notification_jobs 幂等重试投递
```

| 层级 | 核心机制 | 说明 |
|------|----------|------|
| 网关与鉴权 | `gatewayauth.RequireReadWritePermissions("ticket:read", "ticket:write")` | Traefik `auth-chain` 注入身份与权限头，内网直连回退 Bearer JWT 校验 |
| 租户隔离 | `dbscope.Tenant` + PostgreSQL `FORCE RLS`（`TICKET_DB_SCOPE=strict`） | 业务查询与应用+数据库双层拒绝无租户上下文请求；仅后台升级扫描与通知出队显式走 `dbscope.Worker`（`gak_rt_ticket` 最小权限角色） |
| 多副本高可用 | `leader.RunSingleton`（Redis 租约选主） | `replicas: 2+` 部署时，2 分钟 SLA 升级扫描与通知出队由单活 Leader 独占执行，主副本失联自动故障转移 |
| 审计留痕 | `ticket_events` + `sharedaudit.AuditHeaderMiddleware` | 所有状态变更、评论、宏操作、合并、升级与评价均追加时间线；历史读取采用 `fullread.All` 有界全读 |
| 异步通知 | `ticket_notification_jobs`（`dedupe_key` 唯一索引） | 持久化租约队列，按去重键防重投，失败指数退避重试 |

## 核心能力

### 1. 全生命周期、批量操作、合并与评价

- **四态流转与字段维度**：状态机覆盖 `open` → `in_progress` → `resolved` → `closed`，支持四档优先级（`low` / `normal` / `high` / `urgent`）、业务分类（`category`）、来源（`manual` / `im` / `call` / `other`）以及最多 12 个去重规范化标签（`tags_json`）。
- **评论、内部备注与附件**：公开回复首次触发时自动回填 `first_response_at`（用于 FRT 考核）；标记 `is_internal=true` 的团队协同备注**不计入**首次公开响应时间；评论支持多文件附件元数据（`attachments_json`）。
- **批量操作与父子/合并**：`POST /api/v1/ticket/tickets/batch` 支持批量改状态、改优先级、改分类或批量指派；支持 `parent_ticket_id` 父子工单关联与 `POST /api/v1/ticket/tickets/:id/merge` 合并重复工单（记录 `merged_into_id` 与 `merged` 事件）。
- **满意度评价（CSAT）**：工单解决或关闭后支持通过 `POST /api/v1/ticket/tickets/:id/rate` 记录评分（`rating_score`）与评语，纳入服务质量统计。

### 2. SLA 策略引擎与 2 分钟锁安全超时升级

- **按优先级配置 SLA**：每租户可针对 `urgent` / `high` / `normal` / `low` 分别配置首次响应目标（`frt_minutes`，默认 15 / 60 / 240 / 480 分钟）、解决时限（`resolution_minutes`）、仅工作日历开关（`business_hours_only`，周一至周五 `09:00–18:00` 顺延计算）与升级接收人（`escalate_to_user_id`）。
- **2 分钟后台升级任务（`leader.RunSingleton` 多副本安全）**：`cmd/main.go` 通过 Redis 分布式租约选主启动 `2 * time.Minute` 周期调度执行 `EscalateOverdueTickets(ctx, 50)`（支持 `replicas: 2+` 无重复触发）：
  1. **单次预取有效策略**：先筛选 `enabled = true AND escalate_to_user_id > 0` 的租户策略，按租户精确匹配候选超时工单，避免无策略租户占满批次额度。
  2. **保存前锁安全重检**：事务内复核工单仍处于 `open` / `in_progress`、尚未升级（`escalated_at IS NULL`）且 `due_at` 已过，已关闭、延期或已升级的工单绝不重复指派，同时写入 `escalated` 事件与升级通知任务。

### 3. 自动分单、模板、宏与 AI 辅助

- **条件自动分单规则**：新建未指定负责人的工单按 `sort ASC, id ASC` 顺序匹配 `ticket_routing_rules`（优先级、分类、来源、标题/正文关键词），命中即自动指派。
- **工单模板与一键宏**：`ticket_templates` 预填标题、正文、优先级、分类、标签与默认负责人；`ticket_macros` 支持团队（`team`）或个人（`personal`）范围，一键组合「公开回复/内部备注 + 改状态/优先级/分类 + 追加标签 + 转派」。
- **AI 辅助处置**：接入 `ai-service` 提供三类能力——新建前智能分流（`POST /api/v1/ticket/ai/triage` 推荐优先级与分类）、时间线一键摘要（`POST /api/v1/ticket/tickets/:id/ai/summarize`，结果写回 `ai_summary`）以及草拟回复建议（`POST /api/v1/ticket/tickets/:id/ai/draft-reply`）。

### 4. SQL `GROUP BY` 分析与复合索引

`GET /api/v1/ticket/analytics` 与 `GET /api/v1/ticket/stats` 将 CSAT 分布、优先级/来源/分类分布、热门标签、日趋势与坐席排行榜全部下推到数据库 **SQL `GROUP BY` + `LIMIT`** 聚合，避免把整表工单加载到 Go 内存。服务启动时确保以下热点复合索引就位：

- `idx_ticket_tickets_tenant_status_due (tenant_id, status, due_at)`
- `idx_ticket_tickets_tenant_assignee_status (tenant_id, assignee_user_id, status)`
- `idx_ticket_tickets_tenant_created (tenant_id, created_at)`
- `idx_ticket_tickets_tenant_merged_status (tenant_id, merged_into_id, status)`
- `idx_ticket_tickets_active_due (due_at) WHERE status IN ('open', 'in_progress') AND due_at IS NOT NULL`（部分索引加速 SLA 扫描）
- `idx_ticket_events_tenant_ticket_id (tenant_id, ticket_id, id)`

## 数据模型

| 数据表 | 用途 | 关键字段与约束 |
|--------|------|----------------|
| `ticket_tickets` | 工单主表 | `tenant_id`、`ticket_no`（租户内可读编号如 `TK-12`）、`status`、`priority`、`due_at`、`first_response_due_at`、`escalated_at`、`merged_into_id`、`rating_score`、`ai_summary` |
| `ticket_events` | 追加式时间线与审计事件 | `kind`（`created` / `comment` / `status_change` / `assign` / `update` / `escalated` / `merged` / `macro` / `rated`）、`is_internal`、`attachments_json` |
| `ticket_sla_policies` | 租户分优先级 SLA 策略 | 联合唯一键 `uk_ticket_sla_tenant_priority (tenant_id, priority)`、`frt_minutes`、`resolution_minutes`、`business_hours_only`、`escalate_to_user_id` |
| `ticket_routing_rules` | 条件自动分单规则 | `priority_filter`、`category_filter`、`source_filter`、`keyword_contains`、`assign_user_id`、`sort` |
| `ticket_templates` | 工单创建模板 | `default_title`、`default_body`、`default_priority`、`default_tags_json`、`default_assignee_id` |
| `ticket_macros` | 一键处置宏 | `reply_content`、`is_internal`、`set_status`、`set_priority`、`add_tags_json`、`scope`（`team` / `personal`） |
| `ticket_notification_jobs` | 通知持久化外发队列 | `dedupe_key` 唯一索引、`status`、`attempts`、`next_at`（复合索引 `idx_ticket_notify_due`） |

## 核心接口与 RBAC 权限

所有业务路由统一要求读权限 `ticket:read`（`GET`）或写权限 `ticket:write`（`POST` / `PUT` / `DELETE`）：

| 分组 | 方法与路径 | 权限码 | 说明 |
|------|------------|--------|------|
| 工单读写 | `GET /api/v1/ticket/tickets` · `POST /api/v1/ticket/tickets` | `ticket:read` / `ticket:write` | 分页列表（支持状态/优先级/负责人/关键词筛选）与建单 |
| 单据详情 | `GET /api/v1/ticket/tickets/:id` · `PUT /api/v1/ticket/tickets/:id` | `ticket:read` / `ticket:write` | 详情查询与字段编辑 |
| 流转与协同 | `POST /api/v1/ticket/tickets/:id/{status,assign,comments,apply-macro,merge,rate}` | `ticket:write` | 状态流转、指派、评论/内部备注、套用宏、合并、CSAT 评价 |
| 批量与事件 | `POST /api/v1/ticket/tickets/batch` · `GET /api/v1/ticket/tickets/:id/events` | `ticket:write` / `ticket:read` | 批量更新与 `fullread.All` 有界时间线拉取 |
| SLA 与分单 | `GET /api/v1/ticket/sla/policies` · `PUT /api/v1/ticket/sla/policies/:priority` | `ticket:read` / `ticket:write` | 查询与保存分优先级 SLA 策略（含工作日历与升级人） |
| 规则/模板/宏 | `/api/v1/ticket/{routing-rules,templates,macros}`（CRUD） | `ticket:read` / `ticket:write` | 自动分单规则、创建模板与处置宏管理 |
| AI 辅助 | `POST /api/v1/ticket/ai/triage` · `POST /api/v1/ticket/tickets/:id/ai/{summarize,draft-reply}` | `ticket:write` | 智能分流、时间线摘要与草拟回复 |
| 统计与导出 | `GET /api/v1/ticket/stats` · `/analytics` · `/export` | `ticket:read` | 看板指标、SQL `GROUP BY` 分析与 CSV 导出（见[Excel 导入导出](/modules/excel)） |

## 跨模块联动与多端入口

- **IM 客服 ↔ 工单抽屉**：坐席工作台内嵌共享组件 `TicketDetailDrawer`，可直接为当前访客会话建单或展开历史工单详情（通过 `conversation_public_id` 与 `im_visitor_id` 关联，见[IM 实时消息](/modules/im)）。
- **呼叫中心一键外呼**：工单携带 `contact_phone` 时，抽屉内可直接拉起全局软电话点击外呼（见[FreeSWITCH 呼叫中心](/modules/cc)）；来电弹屏也可回查对应客户工单。
- **通知中心实时刷新**：工单指派与 SLA 超时通过 `ticket_notification_jobs` 推送至[通知中心](/modules/notify)，前端 `NotificationBell` 收到 WebSocket 事件后派发 `ticket-stats-refresh` 即时更新待办角标。
- **移动端与全局检索**：移动工作台提供 `/m/tickets` 与 `/m/tickets/:id` 完整建单/接单/回复流；桌面端 `⌘K`（`CommandPalette`）支持在具备 `ticket:read` 权限时按工单号/标题静默检索直达。

## 典型操作走查：从接入到超时升级闭环

1. **配置 SLA 与自动分单**：在「工单治理」弹窗为 `urgent` / `high` / `normal` / `low` 设定 FRT、解决时限、是否仅计工作日历（`09:00–18:00`）与升级接收人；再添加关键词/分类分单规则。
2. **多渠道建单**：客服可在控制台、移动端 `/m/tickets`、IM 工作台 `TicketDetailDrawer` 或呼叫中心来电弹屏建单，可选套用模板一键预填字段；未指定负责人时按规则顺序自动分单并按 SLA 策略算出 `first_response_due_at` 与 `due_at`。
3. **协同处置与 AI 提效**：坐席先用内部备注协同排查（不触发 FRT），再借助「AI 摘要」压缩长事件流、「AI 草拟回复」或一键「宏」完成公开回复、改状态与追加标签；重复工单通过 `merge` 合并留痕。
4. **超时保护与闭环复盘**：若超过 `due_at` 仍未解决，2 分钟后台扫描单次预取策略并锁安全重检后自动升级转派，经 `ticket_notification_jobs` 推送站内信；解决关闭后采集 CSAT 评分，在分析看板按 SQL `GROUP BY` 复盘坐席绩效。

## 配置与运维要点

| 环境变量 | 默认值 | 说明 |
|----------|--------|------|
| `APP_PORT` | `8094` | HTTP 服务端口；提供 `/api/v1/ticket/health/{live,ready}` 探针 |
| `DB_SEARCH_PATH` | 空 | 可选 schema-per-service 隔离路径（默认 `ticket_svc`） |
| `TICKET_DB_SCOPE` | `strict` | `v2.5.0` 7/7 全域强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_ticket` 运行时角色） |
| `NOTIFY_API_BASE` / `NOTIFY_INTERNAL_TOKEN` | `http://go-admin-kit-notify:8095` / 空 | 任一为空时静默关闭超时/指派站内信推送，不阻断服务启动 |
| `AI_SERVICE_URL` / `AI_INTERNAL_TOKEN` | `http://ai-service:8087` / 空 | 配置后启用分流、摘要与草拟回复能力 |
| `JWT_SECRET` / `DB_PASSWORD` | — | 生产环境（`APP_ENV=production`）强校验，弱值或占位符直接拒绝启动 |

::: tip 运维提示
- 租户数据隔离已全面收口为 fail-closed：新增后台扫描逻辑若需跨租户巡检，必须显式使用 `dbscope.Worker(db)` 并在提交事务时切回目标 `tenant_id`。
- `ticket_tickets` 仅通过 `customer_id` / `conversation_public_id` / `contact_phone` 保存软引用，允许按需单独启用或关闭 IM 与呼叫中心服务。
:::
