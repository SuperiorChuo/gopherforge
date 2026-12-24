---
title: "Notifications"
description: "Architecture guide for GopherForge notify-service: unified in-app inbox, transactional outbox (notify_outbox_jobs), multi-channel dispatch, templates & deep links, user preferences, WebSocket push, and SQL GROUP BY analytics."
---

# Notifications

**`notify-service`** (default port `8095`) is GopherForge's unified inbox and multi-channel notification hub. Operational alerts (Prometheus Alertmanager), security events (abnormal logins), BPM approvals, ticket escalations, IM human handoffs, and call center low-balance alerts all converge here through a **Transactional Outbox** guaranteeing atomic persistence, idempotent retries, and dead-letter replay.

## Architecture & Delivery Pipeline

```text
  audit / bpm / ticket / im / cc / Alertmanager
        │  POST /api/v1/notify/internal/{send,alerts}
        │  (X-Internal-Token == NOTIFY_INTERNAL_TOKEN)
        ▼
  ┌──────────────────────────────────────────────────────────┐
  │  notify-service (:8095)                                  │
  │  1. Template rendering ({{var}} + link_tpl) & category   │
  │  2. User preference & DND quiet-hours filtering          │
  │  3. Single TX commit: notify_messages + notify_outbox_jobs│
  │  4. Realtime push → system-service WS → NotificationBell │
  └──────────────────────────┬───────────────────────────────┘
                             │  Outbox worker pool (dbscope.Worker)
                             │  FOR UPDATE SKIP LOCKED + lease renewal
                             ▼
     ┌──────────┬──────────┬───────────────────────┬──────────┐
     │  Email   │   SMS    │  IM Bots / Webhooks   │  Voice   │
     │  (SMTP)  │ (system) │ feishu/wecom/dingtalk │(cc-svc)  │
     │          │          │ slack/webhook (SSRF)  │          │
     └──────────┴──────────┴───────────────────────┴──────────┘
                             │
                             ▼
                  notify_delivery_logs (per-attempt audit)
```

| Stage | Guarantee | Details |
|-------|-----------|---------|
| Atomic Commit | `notify_messages` + `notify_outbox_jobs` in one DB TX | Burst traffic never drops outbound jobs; restarts resume automatically |
| 24h Idempotent Catch-Up | Deduped via `(tenant_id, user_id, ref_type, ref_id, created_at)` | Retrying with the same reference and template within 24 hours enqueues only missing channels |
| Multi-Replica Safety | PostgreSQL `FOR UPDATE SKIP LOCKED` + lease (default 1 min) | Prevents duplicate sends across replicas; partial failures back off only failed channels |
| Dead-Letter Replay | Marked `dead` after `max_attempts` (default 5) | Operators inspect and replay single (`:id/replay`) or all dead jobs (`replay-dead`), immediately waking idle workers |

## Key Capabilities

### 1. Unified Inbox & Bidirectional Unread Sync

- **Normalized Categories**: Inbox messages are tagged into canonical categories — `ticket`, `im`, `bpm`, `ops_alert`, `cc`, and `notice` (`alert` aliases to `ops_alert`) — supporting category tabs and unread-only filters.
- **Real-Time WebSocket Push**: New inbox records fan out through `system-service`'s `/api/v1/ws/notifications` channel (protected by single-use handshake tickets and Ping/Pong heartbeats) straight into the header `NotificationBell`.
- **Cross-View Unread Synchronization**: Marking items read (`:id/read`, `batch-read`, `read-all`) or deleting (`batch-delete`) in either the bell drawer or the full Notifications page synchronizes unread badges bidirectionally across views and triggers downstream badge refreshes (e.g., pending ticket counters).

### 2. Templates, Live Preview & Deep Links

- **Variable Rendering**: Templates are uniquely keyed by `(tenant_id, code)` and render `{{var}}` placeholders across `title_tpl`, `body_tpl`, and `link_tpl`.
- **Built-In Deep Links**: Default templates are auto-seeded per tenant, including `im.transfer_human` linking directly to `/im/desk?cid={{public_id}}`, `ops_alert` linking to `/monitor/alerts`, and `login_alert` linking to login security logs.
- **Preview & Test-Send**: Operators can dry-run template variable substitution via `POST /api/v1/notify/templates/:id/preview` and dispatch test notifications to themselves via `POST /api/v1/notify/templates/:id/test-send`.

### 3. Multi-Channel Dispatch & User Preferences

- **Pluggable External Channels**:
  - **Email**: Hot-reloaded from DB settings (`runtimeconfig`) with `NOTIFY_SMTP_*` env fallback; unconfigured SMTP logs `skipped`.
  - **SMS**: Calls `system-service` over the internal network (`NOTIFY_SYSTEM_SMS_URL` + `SYSTEM_INTERNAL_TOKEN`) to reuse tenant SMS channels, templates, and logs. `stub` mode is disabled in production (`NOTIFY_DEMO_MODE=false`) so missing providers honestly log `skipped`.
  - **IM Bots & Webhooks**: Native adapters for `feishu`, `wecom`, `dingtalk`, `slack`, and generic `webhook` with console config, signing secrets, connectivity test endpoint, and SSRF protection via `shared/pkg/webhookx`.
  - **Voice Calls**: Enqueues urgent TTS voice calls via `cc-service` (`/api/v1/cc/internal/voice-notify`) when `NOTIFY_CC_API_BASE` and `NOTIFY_CC_INTERNAL_TOKEN` are set.
- **Per-User Preferences & Quiet Hours (DND)**: `notify_user_preferences` lets each user mute categories (`muted_types_json`), opt out of channels (`disabled_channels_json`), and configure timezone-aware Do-Not-Disturb windows (default `22:00–08:00` `Asia/Shanghai`).

### 4. SQL `GROUP BY` Delivery Analytics & Indexes

`GET /api/v1/notify/analytics` computes per-channel success rates, top-15 template volumes, and daily delivery trends directly via **SQL `GROUP BY`** queries backed by composite indexes:

- `idx_notify_delivery_logs_tenant_created (tenant_id, created_at DESC)`
- `idx_notify_delivery_logs_tenant_ch_status_created (tenant_id, channel, status, created_at DESC)`
- `idx_notify_messages_list (tenant_id, user_id, id DESC)`
- `idx_notify_outbox_jobs_claim (status, next_at, id)`

## Data Model

| Table | Purpose | Key Columns & Constraints |
|-------|---------|---------------------------|
| `notify_messages` | Per-user inbox | `tenant_id`, `user_id`, `template_code`, `type` (`ticket`/`im`/`bpm`/`ops_alert`/`cc`/`notice`), `link`, `ref_type`, `ref_id`, `read_at` |
| `notify_templates` | Multi-channel templates | Unique `ux_notify_tpl_code (tenant_id, code)`, `title_tpl`, `body_tpl`, `link_tpl`, `channels` (CSV) |
| `notify_outbox_jobs` | Durable transactional outbox | `message_id`, `channels`, `contact_email`, `contact_phone`, `payload_json`, `status` (`pending`/`dead`), `attempts`, `max_attempts`, `next_at` |
| `notify_delivery_logs` | External delivery audit log | `channel`, `target`, `status` (`sent`/`skipped`/`failed`/`stub`), `detail`, `created_at` |
| `notify_user_preferences` | User opt-outs & DND | Unique `ux_notify_user_pref_tenant_user (tenant_id, user_id)`, `muted_types_json`, `disabled_channels_json`, `dnd_*` |

## Core API Endpoints & RBAC Permissions

| Group | Method & Path | Permission / Auth | Purpose |
|-------|---------------|-------------------|---------|
| User Inbox | `GET /api/v1/notify/messages` · `/unread-count` | Authenticated user (self) | Paginated inbox listing and unread count |
| Read & Cleanup | `POST /api/v1/notify/messages/{:id/read,read-all,batch-read,batch-delete}` | Authenticated user (self) | Single/batch read, mark-all-read, and batch delete |
| Preferences & Channels | `GET/PUT /api/v1/notify/preferences` · `GET /api/v1/notify/{channels,deliveries}` | Authenticated user (self) | Manage DND/opt-outs, check channel availability, view own delivery logs |
| Template Admin | `/api/v1/notify/templates` (CRUD) · `POST /:id/{preview,test-send}` | `notify:template:read` / `write` | Manage templates, preview interpolation, and test-send |
| Delivery Analytics | `GET /api/v1/notify/deliveries/all` · `GET /api/v1/notify/analytics` | `notify:template:read` | Tenant-wide delivery logs and SQL `GROUP BY` metrics |
| Outbox DLQ Ops | `GET /api/v1/notify/outbox` · `POST /outbox/{:id/replay,replay-dead}` · `DELETE /outbox/:id` | `notify:template:read` / `write` | Inspect, replay, or delete dead-letter jobs |
| Bot Webhooks | `GET/PUT /api/v1/notify/webhook-channels` · `POST /webhook-channels/:channel/test` | `notify:template:read` / `write` | Configure and probe Feishu/WeCom/DingTalk/Slack/Webhook bots |
| Internal Ingress | `POST /api/v1/notify/internal/send` · `POST /api/v1/notify/internal/alerts` | `X-Internal-Token` (fail-closed) | Service-to-service dispatch and Alertmanager alert receiver |

## Cross-Module Integrations

- **Auth & Audit**: Login risk detection sends `login_alert` inbox notifications on new IP/device logins (see [Auth & Security](/en/modules/auth), [Audit Logs](/en/modules/audit)).
- **BPM / Tickets / IM / Call Center**: Approval tasks, ticket escalations, IM human handoffs (with deep links), and CC balance alerts/voice notifications all use the internal send contract (see [BPM](/en/modules/bpm), [Tickets](/en/modules/ticket), [IM](/en/modules/im), [Call Center](/en/modules/cc)).
- **Monitoring Alerts**: Alertmanager forwards grouped alerts to `/api/v1/notify/internal/alerts`, routing into `ops_alert` for `NOTIFY_ALERT_USER` (default `1`) and enabled external channels (see [Monitoring & Observability](/en/modules/observability)).

## Internal Service-to-Service Send Contract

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
  "vars": { "public_id": "conv_9f2a1c", "reason": "Visitor requested agent" }
}
```

- Retrying the same `(tenant_id, user_id, ref_type, ref_id)` and `template_code` within 24 hours deduplicates against existing logs and enqueues only missing channels.
- Dead-letter jobs (`status = dead`) stop retrying automatically; once provider credentials or connectivity are fixed, operators trigger single or bulk dead-letter replay from the console.

## Configuration & Operations

| Environment Variable | Default | Purpose |
|----------------------|---------|---------|
| `APP_PORT` | `8095` | HTTP port (plus internal gRPC `:9085`); exposes `/api/v1/notify/health/{live,ready}` |
| `NOTIFY_INTERNAL_TOKEN` | empty | Auth secret for internal send & alert endpoints (edge `internal-api-deny` blocks external `/api/v1/notify/internal/*` with `403`); fails closed if weak/unset in production |
| `NOTIFY_DB_SCOPE` | `strict` | Enforces `v2.5.0` 7/7 PostgreSQL `FORCE RLS` DefaultDeny (`gak_rt_notify` runtime role) |
| `NOTIFY_OUTBOX_WORKERS` / `NOTIFY_OUTBOX_QUEUE` | `4` / `1024` | Outbox worker pool concurrency and bounded queue size (lease-safe across `2+` HA replicas) |
| `NOTIFY_SMTP_HOST` / `PORT` / `USER` / `PASSWORD` / `FROM` | empty / `587` | Fallback SMTP credentials (DB hot config takes priority) |
| `NOTIFY_SYSTEM_SMS_URL` / `SYSTEM_INTERNAL_TOKEN` | empty | Delegates SMS sending to `system-service` |
| `NOTIFY_CC_API_BASE` / `NOTIFY_CC_INTERNAL_TOKEN` | empty | Delegates TTS voice notifications to `cc-service` |
| `NOTIFY_DEMO_MODE` | `true` non-prod, `false` prod | Controls SMS `stub` mode; disabled in production so missing providers log `skipped` |

::: warning Tenant Scope vs. Outbox Workers
All user-facing and admin queries enforce `dbscope.Tenant` isolation. Only the background outbox claimer (`ClaimOutboxJobs`) and maintenance workers explicitly invoke `dbscope.Worker`, while strictly preserving each job's `tenant_id` when resolving contacts and writing delivery logs.
:::
