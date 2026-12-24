# `im-service`（IM 实时消息与智能客服引擎 · `v2.5.0`）

> 完整架构与三档部署指南见文档站：[IM 实时消息](https://superiorchuo.github.io/gopherforge/docs/modules/im.html) · [English Guide](https://superiorchuo.github.io/gopherforge/docs/en/modules/im.html)。

**`im-service`**（默认端口 `8088`，数据隔离于 `im_svc` Schema）是 GopherForge 的百万级企业实时通讯与全渠道在线客服引擎，支持 `replicas: 2+` 无状态高可用与 **`IM_DB_SCOPE=strict`**（PostgreSQL `FORCE ROW LEVEL SECURITY` DefaultDeny，`gak_rt_im` 运行时角色）。

## 核心能力（`v2.5.0`）

- **Protocol v2 与断线零丢消息**：统一信封（`{ v: 2, type, id, request_id, conv, seq, ts, data }`，向后兼容 v1），支持 `sync(after_seq)` 增量补洞、Redis 一次性防重放票据（`shared/pkg/wsticket`）、`54s` Ping / `60s` Pong 僵尸连接清理与慢消费者自动 `server.resync`。
- **百万级三档水平扩展**：
  - **S / M 档（默认）**：`IM_TRANSPORT=embedded` + `IM_WRITE_MODE=sync`，内置 `/im/ws` 无状态多副本网关 + Redis 跨副本在线计数与 `leader.RunSingleton` 选主。
  - **L 档（百万级长连接）**：`IM_TRANSPORT=centrifugo`（支持 `hybrid` 双写零停机切流）+ `IM_WRITE_MODE=jetstream`（Redis Lua 发号 + 热缓存 + NATS JetStream + 独立 `imsink` 异步批量落库；可选 OpenSearch 检索与 ClickHouse 分析），编排模板见 `platform/deploy/k8s/im-edge/`。
- **企业富消息与音视频升级**：消息引用/回复、编辑、表情回应、`@` 提及、双端送达/已读游标（`agent_last_delivered_seq` / `visitor_last_delivered_seq`）、WebRTC 音视频通话升级、安全沙箱附件上传（防 XSS）与离线推送设备管理（APNs / FCM / Webhook，迁移 `000104`）。
- **六端官方 SDK 与全渠道闭环**：配套 `microservices/sdk/im/` Monorepo（Core / React / Widget / 小程序 / iOS / Android）、企微/公众号/钉钉/飞书 HMAC Webhook，以及与 `ai-service`（Hybrid RAG 预答与质检）、`ticket-service`（抽屉一键建单）、`cc-service`（全渠道坐席并发槽位与软电话外呼）、`notify-service` 的深度联动。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` / `SHUTDOWN_DRAIN_SECONDS` | `8088` / `5` | HTTP/WS 端口、`/api/v1/im/health/{live,ready}` 探针与滚动排空窗口 |
| `IM_DB_SCOPE` | `strict` | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_im` 角色） |
| `AUTH_API_BASE` | 空 | 内网 `auth-service` 基址，生产强制核验坐席 JWT 吊销与 RBAC 权限 |
| `REDIS_HOST` / `REDIS_PORT` / `NATS_URL` | 空 | 启用防重放票据、在线计数、单活选主、热缓存与多副本扇出 |
| `IM_TRANSPORT` / `IM_WRITE_MODE` | `embedded` / `sync` | 传输档位（`embedded`/`centrifugo`/`hybrid`）与写路径（`sync`/`jetstream`） |
| `IM_TENANT_MAX_MSG_PER_SEC` / `IM_TENANT_MAX_CONNS` | `0` / `0` | 多租户速率与并发连接 Lua 配额限流 |
| `AI_SERVICE_URL` / `AI_INTERNAL_TOKEN` | 空 | 接入 `ai-service` 统一知识库预答、会话摘要与自动质检 |

## 官网埋码与本地运行

```html
<script src="https://你的网关/im/widget/widget.js" data-app-key="demo" async></script>
```

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/im && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/im`、`/im/`；架构设计归档见 `docs/design/im-service.md`。
