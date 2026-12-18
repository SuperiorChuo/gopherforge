---
title: "IM Real-Time Messaging"
description: "Architecture guide for GopherForge im-service: Protocol v2 with Redis anti-replay tickets, S/M/L million-scale architecture (embedded WS, Centrifugo edge, NATS JetStream + Sink), rich messaging & WebRTC call upgrade, offline push devices (000104), SLO alerts, and 6-platform IM SDK Monorepo."
---

# IM Real-Time Messaging

**`im-service`** (default port `8088`) powers GopherForge's million-scale live messaging and customer support engine, shipping an embeddable visitor widget (`/im/widget`), standalone visitor page (`/im/visitor`), and SDK-powered real-time agent desk (`/im/desk`). Upgraded in `v2.4.0` (migration `000104`), it delivers **Protocol v2 lossless gap recovery, stateless multi-replica HA, Centrifugo edge + NATS JetStream/Sink async write pipelines, enterprise rich messaging & WebRTC call upgrades, offline push & omnichannel webhooks**, a **6-platform IM SDK Monorepo**, and 3-tier deployment with SLO observability.

## Architecture & Real-Time Pipeline

```text
  6-Platform IM SDK (Web / React / Widget / Miniprogram / iOS / Android)    Omnichannel Webhooks (WeCom/DingTalk/Feishu)
       │ Protocol v2 (?v=2&ticket=) · Redis anti-replay · Cell routing                     │ HMAC-SHA256 verified
       └──────────────────────────────┬────────────────────────────────────────────────────┘
                                      ▼
        ┌────────────────────────────────────────────────────────────────────────────┐
        │ Edge: S/M embedded /im/ws  │  L-tier Centrifugo (/internal/im/centrifugo/*)│
        └────────────────────────────┬───────────────────────────────────────────────┘
                                     ▼
        ┌────────────────────────────────────────────────────────────────────────────┐
        │  im-service (im-logic :8088 · stateless multi-replica HA · leader lease)   │
        │  · Protocol v2 (sync(after_seq) / slow-consumer resync / Ping 54s·Pong 60s)│
        │  · Write path: sync (S/M default) | jetstream (L: Redis Lua seq + R3 cache)│
        │  · Governance: tenant quotas / Cell directory / 1s supervisor coalescing   │
        │  · Features: rich msgs (reply/edit/react/@mention/delivered) / WebRTC / Push│
        └───────────┬──────────────────────────┬────────────────────────┬────────────┘
                    │                          │                        │
            Redis + PostgreSQL        NATS JetStream → imsink    ai / notify / ticket / cc
          HotCache + singleflight     Batch PG / OpenSearch /     Hybrid RAG / Tickets / Voice
          Anti-replay / presence / quotas  ClickHouse analytics
```

| Boundary | Security & Resilience | Details |
|----------|-----------------------|---------|
| Visitor & Omnichannel Auth | Site `app_key` + HMAC secret + `allowed_origins` + single-use `/visitor/ws/ticket` | Visitors receive IM-scoped guest tokens (never console JWTs); omnichannel webhooks verify HMAC-SHA256 using per-site `AppSecret` |
| Agent Auth & Anti-Replay | 60s single-use `wsticket` (Redis cross-replica anti-replay) + `auth-service /internal/verify` | Verifies revocation and `im:agent:access` / `im:admin:manage` fail-closed in production; forged `X-Auth-*` headers are rejected |
| 3-Tier Transport & HA | `embedded` / `centrifugo` / `hybrid` + Redis presence counters & single-instance leader lease | Supports `SHUTDOWN_DRAIN_SECONDS` graceful drain; `hybrid` dual-write enables zero-downtime M-to-L tier migration |
| Tenant Isolation & Quotas | `dbscope.Tenant` vs `dbscope.Worker` + Redis Lua per-tenant rate/connection caps | All reads/writes are strictly tenant-scoped; L-tier quotas protect shared clusters from noisy neighbors |

## Key Capabilities

### 1. Protocol v2, Stateless HA & Enterprise Rich Messaging (Migration `000104`)

- **Protocol v2 Envelope & Lossless Sync**: `/im/ws` and Centrifugo proxies share the Protocol v2 wire envelope (`{ v: 2, type, id, request_id, conv, seq, ts, data }`) while maintaining full v1 compatibility. Reconnecting clients issue `sync(after_seq)` for zero-message-loss gap recovery; `54s` Ping / `60s` Pong heartbeats reclaim stale sockets, and slow-consumer drops trigger automatic `server.resync`.
- **Rich Messages & Delivery Cursors**: Migration `000104_im_million_scale_rich_and_push.sql` adds quote/reply (`reply_to_seq`), edit timestamps (`edited_at`), and emoji `reactions` to `im_messages`, plus delivery receipt cursors (`agent_last_delivered_seq`, `visitor_last_delivered_seq`) on `im_conversations`. Also supports `@`mentions (`agent.mention`), agent-only internal notes (`visibility=internal`), recall, message feedback, `/` quick replies, and on-demand translation.
- **WebRTC Voice/Video Call Upgrade**: Elevates active text conversations to real-time voice/video calls via `POST /api/v1/im/conversations/:public_id/call/invite` and signaling events (`call.{invite,accept,reject,hangup,signal}`), reusing `IM_ICE_SERVERS_JSON` / `CC_ICE_SERVERS_JSON` (coturn TURN) for NAT traversal.
- **Offline Push Devices & Omnichannel Webhooks**: Adds `im_push_devices` with `POST /api/v1/im/push/devices` and `DELETE /api/v1/im/push/devices/:token` supporting **APNs, FCM, Harmony, and Webhook** push delivery, plus `POST /api/v1/im/channels/:channel/webhook` for WeCom, WeChat MP, DingTalk, Feishu, and generic signed webhooks.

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
    "content": { "text": "Verified your order; click the call button above to switch to voice." }
  }
}
```

### 2. Three-Tier Million-Scale Architecture, Async Write Path & SLO Monitoring

| Tier | Target Connections | `IM_TRANSPORT` / `IM_WRITE_MODE` | Deployment Manifests |
|------|--------------------|----------------------------------|----------------------|
| **S (Single Node)** | ≤ 10k | `embedded` / `sync` (default, zero extra deps) | `microservices/docker-compose.yml` |
| **M (Cluster)** | ≤ 100k | `embedded` / `sync` (multi-replica + Redis + NATS interest fan-out) | `microservices/docker-stack.yml` |
| **L (Enterprise 1M+)** | **≥ 1,000,000** | `centrifugo` (`hybrid` during cutover) / `jetstream` | Swarm: `docker-stack.im-edge.yml`<br>K8s: `platform/deploy/k8s/im-edge/{centrifugo,im-logic,im-sink}.yaml` |

- **JetStream Async Write Path & HotCache**: Setting `IM_WRITE_MODE=jetstream` allocates monotonic `seq` and 52-bit JS-safe IDs atomically via Redis Lua, acknowledges immediately after NATS JetStream R3 persistence, and populates Redis `HotCache` with `singleflight` coalescing so reconnect storms resolve `sync(after_seq)` with zero DB hits (automatically falling back to sync PG writes if Redis/JetStream blips).
- **Dedicated `imsink` & Storage/Search Blueprints**: Deploy `imsink` (or set `IM_SINK_IN_PROCESS=true` for mid-size clusters) to consume `IM_EVENTS` for batched idempotent PostgreSQL upserts, OpenSearch indexing (`IM_SEARCH_BACKEND=opensearch` with PG fallback), and ClickHouse analytics. Blueprints live in `platform/deploy/im-storage/{pg-partitioning.sql,clickhouse-schema.sql,opensearch-mapping.json}`.
- **Multi-Tenant Quotas, Cell Routing & SLO Observability**: Enforces per-tenant message-rate and connection quotas; routes mega-tenants or regional sites to dedicated Cells via `IM_CELL_DIRECTORY_JSON` and `GET /api/v1/im/routing/cell`; coalesces supervisor metrics into 1-second `supervisor.metrics` frames; ships Prometheus `im_realtime_slo` alerts (P99 latency `>200ms`, slow-consumer drops, `sync` error rate, JetStream fallback, HotCache hit ratio, quota rejections), a Grafana dashboard (`im-realtime.json`, UID `gak-im-realtime`), and the `imbench` load generator.

### 3. Multi-Platform IM SDK Monorepo

`microservices/sdk/im/` unifies six client platforms—and powers both `/im/desk` and the embeddable visitor widget—sharing Protocol v2, `AutoRealtimeTransport` (seamless embedded WS ↔ Centrifugo switching), full-jitter exponential reconnect, `MessageOutbox` idempotency, and `ConversationStore`:

| Package / Directory | Target Platform | Highlights |
|---------------------|-----------------|------------|
| `packages/core` (`@gopherforge/im-sdk-core`) | Cross-platform TS/JS | `AutoRealtimeTransport`, `MessageOutbox`, `ConversationStore`, rich messaging/receipts/`@`mentions, WebRTC signaling |
| `packages/react` (`@gopherforge/im-sdk-react`) | Agent Desk / React Web | `useImClient` / `useConversation` hooks powering `/im/desk` |
| `packages/widget` (`@gopherforge/im-widget`) | Embeddable Visitor Widget | Zero-dep bundle to `web-widget/widget-frame.js` with replies, edits, reactions, delivery ticks & call upgrade |
| `packages/miniprogram` (`@gopherforge/im-sdk-miniprogram`) | WeChat / Alipay / UniApp | Bridges `wx.connectSocket`, local storage, app lifecycle & network state |
| `native/ios` (`GopherForgeIM`) | iOS 15+ (Swift SPM) | Zero-dependency `URLSessionWebSocketTask` Protocol v2 client + APNs device registration |
| `native/android` (`com.gopherforge.im`) | Android API 24+ (Kotlin) | OkHttp WebSocket Protocol v2 client + FCM device registration |

### 4. Site Governance, XSS-Safe Attachments & Unified AI / SLA

- **Site Controls & Supervisor Desk**: Manage `im_sites` (`app_key`, on-demand HMAC secret `/:id/secret`, `allowed_origins`, widget theme/pre-chat/business hours), hot-reloaded sensitive word rules (`mask` / `block`), skill-group routing, transfers, forced supervisor `takeover`, and visitor profiles/history/bans.
- **Stored-XSS Defense for Attachments**: `GET /im/uploads/*key` always sends `X-Content-Type-Options: nosniff` and `Content-Security-Policy: default-src 'none'; sandbox`; only safe raster images and audio/video serve `inline`, while HTML, SVG, and documents force `Content-Disposition: attachment`. Supports MinIO with local read fallback.
- **Unified AI Search, Bounded Semaphores & Exact SLA**: Delegates RAG bot replies, `suggest-reply`, summaries, and auto-QA to `ai-service` via `AI_INTERNAL_TOKEN` behind `cap=16` semaphores and `45s` timeouts (`2 MiB` vision cap), capturing misses into `im_kb_misses`. `LastVisitorWaitingTimes` uses `SELECT DISTINCT ON (conversation_id)` to prevent SLA timer truncation.

## Data Model

| Table (`im_svc` schema) | Purpose | Key Columns & Behavior |
|-------------------------|---------|------------------------|
| `im_sites` / `im_visitors` | Embedded sites & visitor profiles | `app_key`, HMAC secret, `allowed_origins`, notes/tags/ban |
| `im_skill_groups` / `im_agent_skills` / `im_agent_presence` | Skill routing & presence | Group weights; Redis cross-replica active connection counters |
| `im_conversations` | Conversations & cursors | `public_id`, status, CSAT, `000104` adds `agent_last_delivered_seq` / `visitor_last_delivered_seq` |
| `im_messages` | Message log & rich fields | `client_msg_id` idempotency, monotonic `seq`, `visibility`, `000104` adds `reply_to_seq` / `edited_at` / `reactions` |
| `im_push_devices` | Offline push tokens (`000104`) | `actor_type`/`actor_id`, `platform` (`apns`/`fcm`/`harmony`/`webhook`), unique `device_token` |
| `im_quick_replies` / `im_sensitive_words` / `im_kb_misses` / `im_kb_daily_stats` | Macros, filters & KB feedback | Hot-reloaded word rules, unanswered topics & RAG hit stats |

## Core API Endpoints & RBAC Permissions

| Group | Representative Endpoints | Permission / Auth |
|-------|--------------------------|-------------------|
| Visitor, Rich Msgs & Calls | `GET /api/v1/im/{routing/cell,widget/config}` · `POST /visitor/{session,ws/ticket}` · `/conversations/:public_id/{messages,read,delivered,call/invite,transfer_human,rating}` · `PUT /messages/:id` · `POST /messages/:id/{reactions,recall,feedback}` · `POST /attachments` | Origin allowlist + Guest token + Rate limit |
| Omnichannel & Push | `POST /api/v1/im/channels/:channel/webhook` · `POST /api/v1/im/push/devices` · `DELETE /api/v1/im/push/devices/:token` | Site HMAC signature / Visitor or Agent auth |
| Agent Desk & WS | `POST /api/v1/im/ws/ticket` · `GET /im/ws` · `GET /api/v1/im/agent/{me,conversations,queue,online}` · `PUT /agent/presence` · `POST /conversations/:public_id/{accept,transfer,takeover,close,read}` | `im:agent:access` or `im:admin:manage` |
| AI, QA & Customer 360 | `POST /api/v1/im/agent/conversations/:public_id/{summary,qa,suggest-reply}` · `/agent/translate` · `/conversations/:public_id/{visitor,visitor-note,visitor-contact,visitor-tags,visitor-ban,visitor-history}` · `/agent/{stats,stats/export,low-ratings,qa-reports,supervisor/overview,kb-misses,kb-stats,messages/search,quick-replies}` | `im:agent:access` or `im:admin:manage` |
| Admin & Edge Proxy | `/api/v1/im/admin/{sites,sites/:id/secret,sensitive-words,skill-groups,agent-skills}` · `POST /internal/im/centrifugo/{connect,subscribe,rpc,disconnect}` | `im:admin:manage` / `X-IM-Proxy-Token` (internal only) |

## Site Embedding & Cross-Module Loop

- **One-Line Site Snippet**: Register your domain in `allowed_origins` under **IM Support → Sites** and paste the snippet (rendered in an isolated iframe backed by `@gopherforge/im-widget`):

```html
<script src="https://your-gateway/im/widget/widget.js" data-app-key="your-app-key" async></script>
```

- **Customer 360 ↔ Tickets ↔ Call Center ↔ Notifications**: Agents open `TicketDetailDrawer` inside `/im/desk`, click-to-dial through the [FreeSWITCH Call Center](/en/modules/cc) WebPhone, or upgrade live chats directly to WebRTC voice/video. Human handoffs push `/im/desk?cid={{public_id}}` deep links via [Notifications](/en/modules/notify), and desktop `⌘K` searches active conversations.

## Configuration & Operations

| Environment Variable | Default | Purpose |
|----------------------|---------|---------|
| `APP_PORT` / `SHUTDOWN_DRAIN_SECONDS` | `8088` / `5` | HTTP/WS port, `/api/v1/im/health/{live,ready}` probes & graceful drain window |
| `AUTH_API_BASE` | empty | Internal `auth-service` URL for JWT revocation and RBAC verification (required in production) |
| `REDIS_HOST` / `REDIS_PORT` / `NATS_URL` | empty | Enables anti-replay WS tickets, presence counters, leader election, HotCache & NATS fan-out |
| `IM_TRANSPORT` / `IM_CENTRIFUGO_*` | `embedded` / empty | Edge transport mode: `embedded` (S/M) \| `centrifugo` (L 1M+ conns) \| `hybrid` (zero-downtime cutover) |
| `IM_WRITE_MODE` / `IM_HOT_CACHE_SIZE` / `IM_SINK_IN_PROCESS` | `sync` / `100` / `false` | `jetstream` enables async writes & HotCache; run standalone `imsink` or enable in-process sink |
| `IM_SEARCH_BACKEND` / `IM_OPENSEARCH_URL` / `IM_CLICKHOUSE_URL` | `pg` / empty / empty | Optional OpenSearch full-text search (PG fallback) and ClickHouse analytics |
| `IM_TENANT_MAX_MSG_PER_SEC` / `IM_TENANT_MAX_CONNS` / `IM_CELL_DIRECTORY_JSON` | `0` / `0` / empty | Per-tenant message/connection quotas and dedicated Cell routing directory |
| `IM_PUSH_WEBHOOK_URL` / `IM_FCM_SERVER_KEY` / `IM_APNS_ENDPOINT` / `IM_ICE_SERVERS_JSON` | empty | Offline mobile push channels and WebRTC STUN/TURN configuration |
| `IM_STORAGE_TYPE` / `AI_INTERNAL_TOKEN` / `IM_IDLE_CLOSE_MINUTES` / `IM_RETENTION_DAYS` | `local` / empty / `30` / `180` | Attachment backend (`minio` for prod), unified AI KB search & idle/retention lifecycle |
