# `ticket-service`（企业客服工单、SLA 引擎与 AI Copilot · `v2.5.0`）

> 完整工单模块文档见文档站：[工单与 SLA 引擎](https://superiorchuo.github.io/gopherforge/docs/modules/ticket.html) · [API 参考](https://superiorchuo.github.io/gopherforge/docs/reference/api.html)。

**`ticket-service`**（HTTP `:8094`，Schema `ticket_svc,public`）是 GopherForge 的多租户客服工单流转、SLA 自动监控与 AI 辅助处理引擎。该服务不合入 `allinone-core`，在 `allinone` 与 `microservices` 两种拓扑下均独立以 `replicas: 2+` 部署，生产启用 **`TICKET_DB_SCOPE=strict`**（映射为 `GAK_DB_SCOPE=strict`，配合 `gak_rt_ticket` PostgreSQL `FORCE RLS` DefaultDeny）。

## 核心能力（`v2.5.0`）

- **工单全生命周期与全渠道联动**：覆盖工单创建（支持由 `im-service` 客服抽屉与 `cc-service` VoiceBot 交接关联建单）、状态流转、指派、评论与事件时间线（`ticket_tickets` 与 `ticket_events` 全量接入 `audittrail` 审计）、工单合并（`merge`）、满意度评价（`rate`）、批量操作与 CSV 导出。
- **SLA 策略、智能路由与自动化宏**：支持按优先级配置 SLA 策略（`/api/v1/ticket/sla/policies/:priority`）、条件路由规则（`/api/v1/ticket/routing-rules`）、标准化模板（`/api/v1/ticket/templates`）及一键回复宏（`/api/v1/ticket/macros` + `apply-macro`）。
- **单活 SLA 巡检与持久化通知 Outbox**：经 `leader.RunSingleton`（LockID `231`）每 2 分钟单活扫描即将到期（按优先级 SLA 比例动态裁剪预警窗）与已逾期工单，自动触发逾期升级（`EscalateOverdueTickets`）；通知投递通过持久化 Outbox Worker（单行租约抢占、指数退避、最多重试 8 次）向 `notify-service` 发送站内信。
- **AI 工单副驾驶与运营分析**：可选联动 `ai-service`（未配置令牌时优雅回落规则模式），提供智能分诊（`/api/v1/ticket/ai/triage`）、工单摘要（`ai/summarize`）与回复草稿生成（`ai/draft-reply`），并内置统计与运营分析报表（`/api/v1/ticket/stats`、`/analytics`）。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` | `8094` | HTTP 监听端口，探针 `/api/v1/ticket/health/{live,ready}`，指标 `/metrics` |
| `DB_SEARCH_PATH` | `ticket_svc,public` | PostgreSQL Schema 搜索路径 |
| `TICKET_DB_SCOPE` / `GAK_DB_SCOPE` | `strict`（生产） | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_ticket` 角色） |
| `NOTIFY_API_BASE` / `NOTIFY_INTERNAL_TOKEN` | `http://go-admin-kit-notify:8095` | 启用 SLA 预警/逾期与变更通知 Outbox 投递 |
| `AI_SERVICE_URL` / `AI_INTERNAL_TOKEN` | `http://ai-service:8087` | 启用 AI 分诊、摘要与回复草稿（未配置时自动降级为规则模式） |

## 本地运行

先在 `microservices/` 目录启动独立数据栈并完成迁移，再启动本服务：

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 DB_SEARCH_PATH=ticket_svc,public JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/ticket && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/ticket`。
