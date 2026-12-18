---
title: "IM 实时消息"
description: "GopherForge im-service 架构指南：Protocol v2 与 Redis 防重放票据、S/M/L 三档百万级实时底座（内置 WS / Centrifugo / NATS JetStream+Sink）、企业富消息与 WebRTC 通话升级、离线推送设备管理（000104）、SLO 告警与六端 IM SDK Monorepo。"
---

# IM 实时消息

**`im-service`**（默认端口 `8088`）是 GopherForge 的百万级实时客服与消息引擎，内置访客嵌入组件（`/im/widget`）、访客独立页（`/im/visitor`）与全面基于统一 SDK 构建的坐席工作台（`/im/desk`）。在 `v2.4.0`（迁移 `000104`）中落地 **Protocol v2 零丢消息补偿、无状态多副本 HA、Centrifugo 边缘接入与 NATS JetStream/Sink 异步写路径、企业富消息与音视频通话升级、离线推送与全渠道 Webhook**，并配套六端 **IM SDK Monorepo** 与三档编排/SLO 监控体系。

## 架构与实时通信链路

```text
  全端 IM SDK (Web / React / Widget / 小程序 / iOS / Android)        全渠道 Webhook (企微/公众号/钉钉/飞书)
       │ Protocol v2 (?v=2&ticket=) · Redis 防重放票据 · Cell 路由                  │ HMAC-SHA256 验签
       └──────────────────────────────┬────────────────────────────────────────────┘
                                      ▼
        ┌─────────────────────────────────────────────────────────────────────────┐
        │ 接入层：S/M 档内置 /im/ws  │  L 档 Centrifugo 边缘 (/internal/im/centrifugo/*) │
        └─────────────────────────────┬───────────────────────────────────────────┘
                                      ▼
        ┌─────────────────────────────────────────────────────────────────────────┐
        │  im-service (im-logic :8088 · 无状态多副本 HA · 单实例选主)              │
        │  · 协议 v2 (sync(after_seq) 补偿 / 慢消费者 resync / Ping 54s·Pong 60s)  │
        │  · 写路径：sync (默认 S/M) | jetstream (L 档 Redis Lua seq + R3 + 热缓存)│
        │  · 治理：多租户配额限流 / Cell 路由目录 / 主管 1s 合帧 / 附件防 XSS 沙箱 │
        │  · 能力：富消息(引用/编辑/表情/@提及/送达游标) / WebRTC 通话 / 离线推送  │
        └───────────┬──────────────────────────┬────────────────────────┬─────────┘
                    │                          │                        │
            Redis + PostgreSQL        NATS JetStream → imsink    ai / notify / ticket / cc
          HotCache + singleflight     PG 批量落库 / OpenSearch /   Hybrid RAG / 工单 / 软电话
          防重放票据 / 在线计数 / 配额       ClickHouse 分析
```

| 边界 | 安全与高可用机制 | 说明 |
|------|------------------|------|
| 访客与全渠道鉴权 | 站点 `app_key` + HMAC Secret + `allowed_origins` 白名单 + 一次性访客票据（`/visitor/ws/ticket`） | 访客使用独立 guest token（非控制台 JWT）且受限于本人会话；全渠道回调按站点 `AppSecret` 做 HMAC-SHA256 验签 |
| 坐席鉴权与防重放 | 60 秒一次性 `wsticket`（Redis 跨副本防重放）+ `auth-service /internal/verify` | 强校验吊销状态与 `im:agent:access` / `im:admin:manage` 权限，生产缺失验证器 fail-closed，伪造 `X-Auth-*` 头无效 |
| 三档接入与无状态 HA | `embedded` / `centrifugo` / `hybrid` + Redis 跨副本在线计数与单实例选主 | 滚动发布支持 `SHUTDOWN_DRAIN_SECONDS` 优雅排空；`hybrid` 模式双写实现 M 档向 L 档零停机切流 |
| 租户隔离与配额 | `dbscope.Tenant` vs `dbscope.Worker` + Redis Lua 租户限流 | 全部读写按 `tenant_id` 强隔离；L 档支持按租户限制每秒消息吞吐与并发长连接，防范噪声邻居 |

## 核心能力

### 1. Protocol v2、无状态 HA 与企业富消息（迁移 `000104`）

- **Protocol v2 统一信封与断线零丢消息**：`/im/ws` 与 Centrifugo 代理共用 Protocol v2 信封（`{ v: 2, type, id, request_id, conv, seq, ts, data }`）并 100% 向后兼容 v1；断线重连后客户端发起 `sync(after_seq)` 增量补洞，服务端按 `54s` Ping / `60s` Pong 清理僵尸连接，并对慢消费者丢帧自动触发 `server.resync`。
- **企业富消息与送达回执**：迁移 `000104_im_million_scale_rich_and_push.sql` 为 `im_messages` 补充引用回复（`reply_to_seq`）、消息编辑时间（`edited_at`）与表情回应（`reactions`），为 `im_conversations` 补充送达游标（`agent_last_delivered_seq`、`visitor_last_delivered_seq`）；同时支持坐席 `@`提及（`agent.mention`）、内部协同备注（`visibility=internal`）、消息撤回、点赞/点踩反馈、`/` 快捷回复与实时文本翻译。
- **WebRTC 语音/视频通话升级**：支持在文本会话内一键升级至实时音视频通话（`POST /api/v1/im/conversations/:public_id/call/invite` 及信令帧 `call.{invite,accept,reject,hangup,signal}`），复用 `IM_ICE_SERVERS_JSON` / `CC_ICE_SERVERS_JSON`（coturn TURN）穿透 NAT。
- **离线移动推送与全渠道 Webhook**：迁移 `000104` 新增 `im_push_devices` 表记录设备令牌，支持 `POST /api/v1/im/push/devices` 与 `DELETE /api/v1/im/push/devices/:token` 管理 **APNs / FCM / Harmony / Webhook** 推送通道；新增 `POST /api/v1/im/channels/:channel/webhook` 统一接入企业微信、微信公众号、钉钉、飞书与通用 Webhook。

```json
{
  "v": 2,
  "type": "message.send",
  "request_id": "req-2048",
  "conv": "conv_9f2a1c",
  "data": {
    "client_msg_id": "cli-8841a",
    "msg_type": "text",
    "visibility": "public",
    "reply_to_seq": 42,
    "content": { "text": "已核对订单状态，可点击上方通话按钮直接语音沟通" }
  }
}
```

### 2. 百万级三档扩展架构、异步写路径与 SLO 监控

| 档位 | 目标连接规模 | `IM_TRANSPORT` / `IM_WRITE_MODE` | 编排入口 |
|------|--------------|----------------------------------|----------|
| **S 单机档** | ≤ 1 万连接 | `embedded` / `sync`（默认，零额外依赖） | `microservices/docker-compose.yml` |
| **M 集群档** | ≤ 10 万连接 | `embedded` / `sync`（多副本 + Redis + NATS 按兴趣订阅） | `microservices/docker-stack.yml` |
| **L 企业百万档** | **≥ 100 万连接** | `centrifugo`（切流期 `hybrid`）/ `jetstream` | Swarm：`docker-stack.im-edge.yml`<br>K8s：`platform/deploy/k8s/im-edge/{centrifugo,im-logic,im-sink}.yaml` |

- **JetStream 异步写路径与热缓存防打穿**：L 档开启 `IM_WRITE_MODE=jetstream` 后，由 Redis Lua 原子分配单调 `seq` 与 52 位 JS 安全 ID，同步落盘 NATS JetStream R3 即刻 `ack` 并刷新 Redis `HotCache`（配合 `singleflight` 合并重连风暴查询，热窗内 `sync(after_seq)` 零 DB 压力）；Redis/JetStream 瞬断自动回退同步 PG 写入。
- **独立 `imsink` 与存储/检索蓝图**：独立 `imsink` Worker（或中规模下 `IM_SINK_IN_PROCESS=true`）消费 `IM_EVENTS` 批量幂等写入 PostgreSQL、OpenSearch（`IM_SEARCH_BACKEND=opensearch`，不可用自动降级 PG）与 ClickHouse；配套提供 `platform/deploy/im-storage/{pg-partitioning.sql,clickhouse-schema.sql,opensearch-mapping.json}`。
- **多租户治理、Cell 路由与 SLO 观测**：支持按租户配置消息速率与并发连接上限，超大规模或出海租户通过 `IM_CELL_DIRECTORY_JSON` 与 `GET /api/v1/im/routing/cell` 路由至独立 Cell；主管看板高频事件以 `1000ms` 合帧推送 `supervisor.metrics`；内置 `im_realtime_slo` Prometheus 告警组（监控 P99 延迟 `>200ms`、慢消费者丢帧、`sync` 错误率、JetStream 降级、热缓存命中率与租户拒流）、Grafana 实时大盘（`im-realtime.json`，UID `gak-im-realtime`）及 `imbench` 压测工具。

### 3. 全端 IM SDK Monorepo

仓库新建统一 SDK 工作区 `microservices/sdk/im/`，坐席工作台（`/im/desk`）与访客嵌入组件均已切换至统一 SDK，共用 Protocol v2、`AutoRealtimeTransport`（内置 WS 与 Centrifugo 自动透明切换）、指数退避全抖动重连、`MessageOutbox` 幂等发件箱与 `ConversationStore`：

| 包 / 目录 | 目标端 | 核心能力 |
|-----------|--------|----------|
| `packages/core` (`@gopherforge/im-sdk-core`) | 全平台 TS/JS | `AutoRealtimeTransport`、`MessageOutbox`、`ConversationStore`、富消息/送达回执/`@`提及、WebRTC 信令 |
| `packages/react` (`@gopherforge/im-sdk-react`) | 坐席台 / Web React | `useImClient` / `useConversation` Hooks，驱动 `/im/desk` 实时工作台 |
| `packages/widget` (`@gopherforge/im-widget`) | 官网嵌入访客组件 | 零依赖构建至 `web-widget/widget-frame.js`，支持引用、编辑、表情、双勾与通话升级 |
| `packages/miniprogram` (`@gopherforge/im-sdk-miniprogram`) | 微信 / 支付宝 / UniApp 小程序 | 桥接 `wx.connectSocket`、本地存储与前后台/网络状态事件 |
| `native/ios` (`GopherForgeIM`) | iOS 15+ (Swift SPM) | 零三方依赖 `URLSessionWebSocketTask` Protocol v2 客户端 + APNs 设备注册 |
| `native/android` (`com.gopherforge.im`) | Android API 24+ (Kotlin) | OkHttp WebSocket Protocol v2 客户端 + FCM 设备注册 |

### 4. 站点治理、附件防 XSS 与统一 AI / SLA 闭环

- **站点接入与坐席协同**：`im_sites` 管理 `app_key`、按需查看 HMAC 密钥（`/:id/secret`）、`allowed_origins` 白名单、主题色/留资表单/营业时间与热生效敏感词库（`mask` / `block`）；坐席侧栏支持技能组排队、转接、主管强行接管（`takeover`）、访客备注/标签/历史/禁言。
- **附件防存储型 XSS 沙箱**：`GET /im/uploads/*key` 强制下发 `X-Content-Type-Options: nosniff` 与 `Content-Security-Policy: default-src 'none'; sandbox`，仅安全光栅图片与音视频放行 `inline`，HTML/SVG/文档一律强制 `attachment`；支持 MinIO 与本地平滑回退。
- **统一 AI 检索、有界并发与无截断 SLA**：机器人问答、坐席回复建议（`suggest-reply`）、会话摘要与自动质检统一经 `AI_INTERNAL_TOKEN` 复用 `ai-service` Hybrid RAG，受信号量上限 `16` 与 `45s` 超时保护（视觉图上限 `2 MiB`），未命中问题自动沉淀至 `im_kb_misses`；`LastVisitorWaitingTimes` 使用 `SELECT DISTINCT ON (conversation_id)` 消除 SLA 计时截断。

## 数据模型

| 数据表（`im_svc` schema） | 用途 | 关键字段与说明 |
|---------------------------|------|----------------|
| `im_sites` / `im_visitors` | 嵌入站点配置与访客档案 | `app_key`、HMAC secret、`allowed_origins`、备注/标签/禁言 |
| `im_skill_groups` / `im_agent_skills` / `im_agent_presence` | 技能组路由与在线状态 | 技能组权重、Redis 跨副本活跃连接计数 |
| `im_conversations` | 会话主表与游标状态 | `public_id`、状态、满意度、`000104` 新增 `agent_last_delivered_seq` / `visitor_last_delivered_seq` |
| `im_messages` | 消息流水与富消息字段 | `client_msg_id` 幂等键、单调 `seq`、`visibility`、`000104` 新增 `reply_to_seq` / `edited_at` / `reactions` |
| `im_push_devices` | 离线推送设备令牌（`000104`） | `actor_type`/`actor_id`、`platform`（`apns`/`fcm`/`harmony`/`webhook`）、唯一 `device_token` |
| `im_quick_replies` / `im_sensitive_words` / `im_kb_misses` / `im_kb_daily_stats` | 话术、敏感词与知识回流 | 热生效过滤规则、RAG 未命中缺口与日统计 |

## 核心接口与 RBAC 权限

| 分组 | 代表端点 | 权限 / 鉴权 |
|------|----------|-------------|
| 访客、富消息与通话 | `GET /api/v1/im/{routing/cell,widget/config}` · `POST /visitor/{session,ws/ticket}` · `/conversations/:public_id/{messages,read,delivered,call/invite,transfer_human,rating}` · `PUT /messages/:id` · `POST /messages/:id/{reactions,recall,feedback}` · `POST /attachments` | Origin 白名单 + Guest Token + 限流 |
| 全渠道与离线推送 | `POST /api/v1/im/channels/:channel/webhook` · `POST /api/v1/im/push/devices` · `DELETE /api/v1/im/push/devices/:token` | 站点 HMAC 验签 / 访客或坐席身份 |
| 坐席实时工作台 | `POST /api/v1/im/ws/ticket` · `GET /im/ws` · `GET /api/v1/im/agent/{me,conversations,queue,online}` · `PUT /agent/presence` · `POST /conversations/:public_id/{accept,transfer,takeover,close,read}` | `im:agent:access` 或 `im:admin:manage` |
| AI、质检与访客 360 | `POST /api/v1/im/agent/conversations/:public_id/{summary,qa,suggest-reply}` · `/agent/translate` · `/conversations/:public_id/{visitor,visitor-note,visitor-contact,visitor-tags,visitor-ban,visitor-history}` · `/agent/{stats,stats/export,low-ratings,qa-reports,supervisor/overview,kb-misses,kb-stats,messages/search,quick-replies}` | `im:agent:access` 或 `im:admin:manage` |
| 管理面与边缘代理 | `/api/v1/im/admin/{sites,sites/:id/secret,sensitive-words,skill-groups,agent-skills}` · `POST /internal/im/centrifugo/{connect,subscribe,rpc,disconnect}` | `im:admin:manage` / `X-IM-Proxy-Token`（内网隔离） |

## 站点嵌入与跨模块闭环

- **一行代码接入官网**：在「IM 客服 → 站点管理」配置 `allowed_origins` 后粘贴脚本（隔离 iframe 渲染，底层由 `@gopherforge/im-widget` 驱动）：

```html
<script src="https://your-gateway/im/widget/widget.js" data-app-key="your-app-key" async></script>
```

- **客户 360 ↔ 工单 ↔ 呼叫中心 ↔ 通知**：坐席在 `/im/desk` 内可直接打开 `TicketDetailDrawer` 建单、对访客手机号一键拉起[呼叫中心](/modules/cc)软电话或直接在聊天窗口发起 WebRTC 通话升级；转人工通过 `NOTIFY_INTERNAL_TOKEN` 推送 `/im/desk?cid={{public_id}}` 深链通知（见[通知中心](/modules/notify)）；桌面端 `⌘K` 支持实时检索会话。

## 配置与运维要点

| 环境变量 | 默认值 | 说明 |
|----------|--------|------|
| `APP_PORT` / `SHUTDOWN_DRAIN_SECONDS` | `8088` / `5` | 服务端口、健康探针 `/api/v1/im/health/{live,ready}` 与优雅排空时长 |
| `AUTH_API_BASE` | 空 | 内网 `auth-service` 基址，供 `/im/ws` 与坐席端点核验 JWT 吊销与 RBAC（生产必填） |
| `REDIS_HOST` / `REDIS_PORT` / `NATS_URL` | 空 | 配置后启用跨副本 WS 票据防重放、在线计数、选主、热缓存与 NATS 多副本事件扇出 |
| `IM_TRANSPORT` / `IM_CENTRIFUGO_*` | `embedded` / 空 | 接入传输档位：`embedded`（S/M）\| `centrifugo`（L 档百万连接）\| `hybrid`（零停机双写切流） |
| `IM_WRITE_MODE` / `IM_HOT_CACHE_SIZE` / `IM_SINK_IN_PROCESS` | `sync` / `100` / `false` | `jetstream` 开启异步写路径与热缓存；独立部署 `imsink` 或中小规模启用进程内 Sink |
| `IM_SEARCH_BACKEND` / `IM_OPENSEARCH_URL` / `IM_CLICKHOUSE_URL` | `pg` / 空 / 空 | 可选 OpenSearch 检索与 ClickHouse 统计分析（不可用自动降级 PG） |
| `IM_TENANT_MAX_MSG_PER_SEC` / `IM_TENANT_MAX_CONNS` / `IM_CELL_DIRECTORY_JSON` | `0` / `0` / 空 | 多租户速率与并发连接配额限流及超大租户 Cell 路由目录 |
| `IM_PUSH_WEBHOOK_URL` / `IM_FCM_SERVER_KEY` / `IM_APNS_ENDPOINT` / `IM_ICE_SERVERS_JSON` | 空 | 离线移动推送通道与 WebRTC 通话升级 TURN/STUN 配置 |
| `IM_STORAGE_TYPE` / `AI_INTERNAL_TOKEN` / `IM_IDLE_CLOSE_MINUTES` / `IM_RETENTION_DAYS` | `local` / 空 / `30` / `180` | 附件存储（生产建议 `minio`）、统一 AI 知识检索与会话空闲关闭/清理周期 |
