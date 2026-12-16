---
title: "IM 实时消息"
description: "GopherForge im-service 架构指南：可嵌入访客浮窗与站点鉴权、坐席实时 WebSocket 与心跳保活、技能组路由、附件防 XSS 沙箱、统一 AI 知识库检索与有界并发信号量、无截断 SLA 计时及全渠道闭环。"
---

# IM 实时消息

**`im-service`**（默认端口 `8088`）是 GopherForge 的实时在线客服与消息引擎，内置可嵌入访客浮窗（`/im/widget`）、访客独立页（`/im/visitor`）与坐席实时工作台（`/im/desk`），打通站点嵌入治理、技能组排队、实时双工 WebSocket、附件防 XSS 安全交付、统一 AI 知识库检索与质检闭环。

## 架构与实时通信链路

```text
  外部网站 (widget.js / /im/visitor)              控制台坐席 (/im/desk · ⌘K)
     │ guest token + Origin 白名单                  │ 60s 一次性 WS 票据 + auth /internal/verify
     └──────────────┬───────────────────────────────┘
                    ▼
        ┌───────────────────────────────────────────────────┐
        │  im-service (:8088)                               │
        │  · /im/ws (Ping 54s / Pong 60s + 会话鉴权缓存)     │
        │  · NATS 多副本 WS 扇出 (NATS_URL)                  │
        │  · 技能组路由 / 排队 / 转接 / 主管接管 / 敏感词过滤 │
        │  · 附件安全交付 (nosniff + sandbox CSP)           │
        │  · 有界异步池：Bot/QA 信号量 cap=16, 45s 超时      │
        └──────────┬─────────────────────┬──────────────────┘
                   │                     │
      ai-service (AI_INTERNAL_TOKEN)   notify-service / ticket / cc
      KBVector 混合检索 + Bot/QA 补全   转人工深链 / TicketDetailDrawer / 外呼
```

| 边界 | 安全与高可用机制 | 说明 |
|------|------------------|------|
| 访客鉴权 | 站点 `app_key` + HMAC Secret + `allowed_origins` 白名单 | 访客签发独立 guest token（非控制台 JWT），仅能访问本人会话；公开写入/上传端点全部限流 |
| 坐席鉴权 | 60 秒一次性 `wsticket` + `auth-service /internal/verify` 核验 | 强校验吊销状态与 `im:agent:access` / `im:admin:manage` 权限，生产缺失验证器 fail-closed，伪造 `X-Auth-*` 头无效 |
| 实时保活与扇出 | `wsPongWait=60s` / `wsPingPeriod=54s` + NATS 广播 | 自动断开僵尸连接并清理活跃坐席计数；配置 `NATS_URL` 后支持多副本跨实例实时同步 |
| 租户隔离 | `dbscope.Tenant` vs `dbscope.Worker` | 全部访客与坐席查询按站点/操作者 `tenant_id` 强制隔离；空闲超时关闭与过期清理走受控后台路径 |

## 核心能力

### 1. 站点管理与可嵌入访客组件

- **零侵入站点接入**：管理台维护 `im_sites`（`app_key`、通过独立接口 `GET /api/v1/im/admin/sites/:id/secret` 按需查看 HMAC 密钥、允许来源白名单、欢迎语、主题色/浮窗位置/快捷提问/留资表单、机器人开关与营业时间），复制嵌入代码即可上线。
- **访客名片、历史与禁言**：坐席侧栏支持实时编辑访客备注（`visitor-note`）、联系方式（`visitor-contact`）、标签（`visitor-tags`），调阅同一访客全部历史会话（`visitor-history`），并对恶意访客一键禁言/封禁（`visitor-ban`）。

### 2. 坐席工作台、技能组与主管协同

- **技能组与排队路由**：管理台通过 `useUserNameMap` 驱动的可搜索用户 `<Select>` 配置技能组（`im_skill_groups`）与坐席权重/上限（`im_agent_skills`），支持访客自动分配、排队接入（`accept`）、转接指定坐席/技能组（`transfer`）、主管实时监控总览（`supervisor/overview`）与**主管强行接管**（`takeover`）。
- **消息语义与内部备注**：支持文本/图片/文件消息、`client_msg_id` 幂等去重、已读回执、消息撤回、坐席内部协同备注（`visibility=internal`，访客不可见）、`/` 斜杠快捷回复（`im_quick_replies`）及实时文本翻译（`POST /api/v1/im/agent/translate`）。
- **WebSocket 协议帧与心跳**：`/im/ws` 使用统一 JSON 帧（`type` / `request_id` / `payload`），发送载荷包含 `conversation_public_id`、`client_msg_id`、`msg_type`、`visibility` 与 `content`，同时支持输入中提示（`typing` + `preview`）；服务端按 `54s` 发送 Ping、超过 `60s` 未收 Pong 即主动断链并回收会话鉴权缓存与在线计数。
- **热生效敏感词库**：`im_sensitive_words` 支持按租户配置 `mask`（星号脱敏）与 `block`（直接拦截）规则并提供在线测试端点（`/sensitive-words/test`），进程内缓存热生效。

```json
{
  "type": "send",
  "request_id": "req-1001",
  "payload": {
    "conversation_public_id": "conv_9f2a1c",
    "client_msg_id": "cli-8841a",
    "msg_type": "text",
    "visibility": "internal",
    "content": { "text": "已核对订单状态，建议转售后工单跟进" }
  }
}
```

### 3. 附件防存储型 XSS 安全交付

`GET /im/uploads/*key` 对所有访客与坐席上传附件实施纵深防御（`attachments.go`）：

- 强制响应 `X-Content-Type-Options: nosniff` 与 **`Content-Security-Policy: default-src 'none'; sandbox`**；
- 按文件扩展名白名单推导 MIME，**仅对安全光栅图片与音视频放行 `inline`**，HTML/SVG/脚本/文档等其余类型一律强制 **`Content-Disposition: attachment`**，杜绝存储型 XSS 风险；
- 支持本地磁盘与 MinIO 对象存储（`IM_STORAGE_TYPE=minio`），并保留旧本地目录的平滑读回退。

### 4. AI 统一检索、有界并发信号量与无截断 SLA 计时

- **统一 `KBVector` 检索与补全**：IM 不再维护独立向量库，机器人问答、坐席智能回复建议（`suggest-reply`）、会话摘要（`summary`）与自动质检（`qa`）统一经 `KBVector` 调用 `ai-service` 的 `/api/v1/ai/internal/{kb/search,bot/complete}`（`AI_INTERNAL_TOKEN` 鉴权）；未命中问题自动沉淀至 `im_kb_misses` 供运营回流补库。
- **有界并发与视觉图体积保护**：后台异步机器人回复、自动 AI 质检与转人工通知均受独立**信号量并发上限 `16`** 与 **`45s` 上下文超时**保护（饱和时快速降级不拖垮主进程）；传入多模态视觉模型的图片强制实施 **`2 MiB` 上限**（`maxBotVisionImageBytes = 2 << 20`）。
- **低分与 AI 质检中心**：汇聚访客低分评价（`/low-ratings`）与 AI 质检报告（`/qa-reports`），高风险会话异步推送告警通知。
- **消除 SLA 截断的精确等待计时**：`LastVisitorWaitingTimes` 在 PostgreSQL 上使用 **`SELECT DISTINCT ON (conversation_id)`**（在 SQLite 上自动回退窗口函数 **`ROW_NUMBER() OVER (PARTITION BY conversation_id ORDER BY seq DESC)`**），批量准确获取每条会话最新未回复访客消息时间，彻底消除旧版全表限行带来的 SLA 计时截断问题。

## 数据模型

| 数据表 | 用途 | 关键字段与说明 |
|--------|------|----------------|
| `im_sites` | 嵌入站点与组件配置 | `tenant_id`、`app_key`、HMAC secret、`allowed_origins`、机器人与浮窗配置 |
| `im_visitors` | 访客档案与风控状态 | 匿名访客标识、联系方式、备注、标签、禁言标记 |
| `im_skill_groups` / `im_agent_skills` / `im_agent_presence` | 技能组、坐席技能与在线状态 | 技能组路由权重、坐席活跃 WS 计数自动维护在线/离线 |
| `im_conversations` / `im_messages` | 会话主表与消息流水 | `public_id`、排队/接入/关闭状态、满意度评分、`client_msg_id` 幂等键、单调 `seq`、`visibility` |
| `im_quick_replies` / `im_sensitive_words` | 快捷回复与敏感词词库 | 团队/个人话术、热生效 `mask` / `block` 规则 |
| `im_kb_misses` / `im_kb_daily_stats` | 知识库未命中回流与日统计 | 追踪问答缺口与 RAG 命中率 |

## 核心接口与 RBAC 权限

| 分组 | 代表端点 | 权限 / 鉴权 |
|------|----------|-------------|
| 访客与组件 | `GET /api/v1/im/widget/config` · `POST /visitor/session` · `POST /conversations` · `GET/POST /conversations/:public_id/messages` · `POST /attachments` · `POST /conversations/:public_id/{transfer_human,read,rating}` | 站点 Origin 白名单 + Guest Token + 限流 |
| 坐席实时工作台 | `POST /api/v1/im/ws/ticket` · `GET /im/ws` · `GET /api/v1/im/agent/{me,conversations,queue,online}` · `POST /conversations/:public_id/{accept,transfer,takeover,close,read}` | `im:agent:access` 或 `im:admin:manage` |
| 坐席 AI 与访客 360 | `POST /api/v1/im/agent/conversations/:public_id/{summary,qa,suggest-reply}` · `GET/PUT /conversations/:public_id/{visitor,visitor-note,visitor-contact,visitor-tags,visitor-ban,visitor-history}` · `GET /messages/search` | `im:agent:access` 或 `im:admin:manage` |
| 统计、质检与回流 | `GET /api/v1/im/agent/{stats,stats/export,low-ratings,qa-reports,supervisor/overview,kb-misses,kb-stats}` · `/quick-replies` | `im:agent:access` 或 `im:admin:manage` |
| 管理面配置 | `/api/v1/im/admin/sites`（含 `/:id/secret`）· `/admin/sensitive-words`（含 `/test`）· `/admin/skill-groups` · `/admin/agent-skills` | `im:admin:manage` |

## 站点嵌入与上线走查

1. **新建站点与 Origin 白名单**：在控制台「IM 客服 → 站点管理」创建站点，填写业务网站域名到 `allowed_origins`，按需配置欢迎语、机器人开关与浮窗主题。
2. **一行代码埋码嵌入**：将生成的脚本插入业务站点页面底部（聊天窗口运行于隔离 iframe，不污染宿主样式）：

```html
<script src="https://your-gateway/im/widget/widget.js" data-app-key="your-app-key" async></script>
```

3. **技能组与坐席就绪**：在「技能组管理」中绑定客服账号，坐席打开 `/im/desk` 后前端自动调用 `POST /api/v1/im/ws/ticket` 换取 60 秒一次性票据并建立 `/im/ws` 长连接；最后一条连接断开时服务端自动将坐席状态置为离线。
4. **人机协同与质检闭环**：访客消息先经机器人调用 `ai-service` Hybrid RAG 应答；转人工后按技能组排队接入，结束会话自动触发有界并发 AI 质检，未命中问题沉淀到 `im_kb_misses` 闭环优化知识库。

## 跨模块闭环

- **客户 360 ↔ 工单 ↔ 呼叫中心**：坐席在 `/im/desk` 侧栏内直接打开共享 `TicketDetailDrawer` 查阅或为访客一键建单（关联 `conversation_public_id` 与 `im_visitor_id`），并可对访客手机号一键拉起[呼叫中心](/modules/cc)软电话外呼。
- **通知中心深链**：访客转人工时经 `NOTIFY_INTERNAL_TOKEN` 推送 `im.transfer_human` 通知，携带 `/im/desk?cid={{public_id}}` 深链直达对应会话（见[通知中心](/modules/notify)）。
- **`⌘K` 全局检索**：拥有 `im:agent:access` 权限的坐席可在桌面端 `⌘K` 命令面板中实时检索会话并跳转工作台。

## 配置与运维要点

| 环境变量 | 默认值 | 说明 |
|----------|--------|------|
| `APP_PORT` | `8088` | HTTP 与 WebSocket 端口；提供 `/api/v1/im/health/{live,ready}` |
| `AUTH_API_BASE` | 空 | 内网 `auth-service` 基址，供 `/im/ws` 与混合端点核验 JWT 吊销与 RBAC（生产必填） |
| `NATS_URL` | 空 | 配置后启用多副本跨实例 WebSocket 事件广播 |
| `IM_STORAGE_TYPE` / `UPLOAD_MINIO_*` | `local` | 附件存储引擎，生产建议切换 `minio` 并替换默认凭据 |
| `AI_SERVICE_URL` / `AI_INTERNAL_TOKEN` | `http://ai-service:8087` / 空 | 启用统一 Hybrid RAG 知识库检索与机器人/质检 LLM 补全 |
| `IM_IDLE_CLOSE_MINUTES` / `IM_RETENTION_DAYS` | `30` / `180` | 空闲自动关单时长（分）与已关闭会话硬清理保留天数（`0` 关闭） |
