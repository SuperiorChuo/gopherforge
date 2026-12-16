---
title: "System Config & Ops"
description: "Architecture guide for GopherForge system-service: DB hot settings with shared Redis Pub/Sub (runtimeconfig), versioned snapshots with lossless rollback, dicts/notices/error codes/SMS, tenant-scoped Redis online users, SSRF-safe Webhooks, ACME HTTP-01 Edge TLS (/api/v1/edge-certs), and built-in OpenAPI 3.1 Explorer."
---

# System Config & Ops

**`system-service`** powers GopherForge's runtime operations plane around one rule: **configurable parameters live in the database and hot-reload, while environment variables act only as fallbacks**. It hosts dictionaries, notices, hot error codes, SMS delivery, tenant-scoped online user tracking, WebSocket notification fan-out, and ACME HTTP-01 Edge TLS lifecycle automation, alongside Webhook governance and the built-in interactive OpenAPI 3.1 Explorer under the System Ops menu.

## Architecture & Hot-Reload Flow

```text
  Console (Settings / Snapshots / Dicts / Notices / SMS / Online Users / Edge Certs / /system/api-docs)
        │                                                            │
        ▼                                                            ▼
  ┌────────────────────────────────────────────────┐   ┌────────────────────────────────┐
  │ system-service (Swarm 2-replica start-first HA)│   │ audit-service (Ops surface)    │
  │ · system_settings + system_setting_snapshots   │   │ · /api/v1/webhooks*            │
  │ · runtimeconfig ref-counted single Redis PubSub│   │ · webhookx SSRF + HMAC verify  │
  │ · dicts / notices / error_codes / sms_*        │   └────────────────────────────────┘
  │ · online_users:tenant:<id> sliding-TTL ZSet    │
  │ · /api/v1/ws/notifications (wsticket)          │
  │ · /api/v1/edge-certs + /.well-known/acme...    │
  └──────────────┬───────────────────────┬─────────┘
                 │                       │
      Redis Pub/Sub (single conn)   Traefik dynamic config dir
      Shared by 6 allinone modules  :443 zero-restart TLS reload
```

| Capability | Core Design | Operational Benefit |
|------------|-------------|---------------------|
| DB Hot Config (`runtimeconfig`) | 30s TTL cache + env fallback + **ref-counted single Redis Pub/Sub connection** | All 6 `allinone-core` modules share one Redis subscription; changes invalidate in milliseconds and tear down cleanly when idle |
| Setting Snapshots | `system_setting_snapshots` with redacted previews + full DB rollback | Safe change management for security/AI/SMTP settings with lossless rollback and instant invalidation |
| Online Users | Tenant-scoped ZSet (`online_users:tenant:<id>`) + write-side prune + sliding TTL | **Zero writes to legacy global `online_users`**; prevents unbounded growth under Redis `noeviction` with O(1) `ZCARD` |
| Edge TLS Certs | Sole ACME HTTP-01 owner + AES-256-GCM key encryption | Multi-replica safe via `edge_acme_challenges`; atomic Traefik file-provider writes reload `:443` without restarts |

## Key Capabilities

### 1. Runtime DB Hot Settings & Versioned Snapshots

- **Platform & Allowlisted Tenant Settings**: `system_settings` stores JSON by `group.key` (`security.policy`, `ai.provider`, `email.notification`, `weather.provider`) rendered via metadata-driven forms. Platform endpoints (`/api/v1/system-settings`) require **Platform Admin + `system:setting:*`**, while `/api/v1/tenant-settings` allows tenant admins to override allowlisted AI, email, and weather keys.
- **Ref-Counted Shared Invalidation Bus (`shared/pkg/runtimeconfig`)**: `invalidationHubManager` multiplexes every module's invalidation listener onto **one shared Redis Pub/Sub connection** per process—eliminating 6× connection overhead in `allinone-core` and releasing the connection automatically when the last subscriber detaches.
- **Versioned Snapshots (`system_setting_snapshots`)**: Operators capture named configuration snapshots via `/api/v1/system-settings/snapshots`. List and preview responses mask sensitive fields via `maskSnapshotPayload`, while `POST /api/v1/system-settings/snapshots/:id/rollback` restores unmasked persisted values for **lossless rollback** and publishes invalidations immediately.

### 2. Dictionaries, Notices, Error Codes & SMS Management

- **Dictionaries**: Two-level `dict_types` and `dict_items` backing dropdowns and status tags across the console (`/api/v1/dicts/:code`, `/dicts/all`).
- **Notices**: Publish/retire operational announcements (`/api/v1/notices/active`) and dashboard summary rollups (`/api/v1/notices/dashboard-summary`).
- **Error-Code Catalog**: `error_codes` allows editing user-facing error copy online with 30s TTL hot reload (`/api/v1/error-codes/all`) — no redeploy required.
- **SMS Providers, Templates & Internal Send**: Pluggable `debug` / Aliyun / Tencent channels, templates, and send logs. Same-network services call `POST /internal/v1/sms/send` (`X-Internal-Token`; returns `503` when `SYSTEM_INTERNAL_TOKEN` is unset and rejects weak/placeholder secrets in production), reusing tenant template checks and logging.

### 3. Online User Management & Notification WebSocket

- **Leak-Free Tenant-Scoped Redis ZSets**: `OnlineUserService` updates per-user (`online_users:user:<uid>`) and per-tenant (`online_users:tenant:<tid>`) ZSets inside a single Redis `TxPipeline` with **write-side `ZRemRangeByScore("-inf", now)` pruning** and **sliding TTL (`ExpireNX` + `ExpireGT`)**. New writes never populate the legacy global `online_users` key, preventing unbounded ZSet leaks under Redis `noeviction`. Supports tenant-isolated listing, counts, and forced kick (`DELETE /api/v1/online-users/:token_id`).
- **Real-Time Notification WebSocket**: Clients mint a single-use `shared/pkg/wsticket` token via authenticated `POST /api/v1/ws/notifications/ticket` before upgrading `GET /api/v1/ws/notifications` (routed through Traefik `system-open`), keeping long-lived JWTs out of URLs and access logs.

### 4. Webhooks Management (SSRF-Safe Transport & HMAC Verifier)

Under the System Ops console (`system:webhook:*` permissions, served by `audit-service` on `/api/v1/webhooks*` and `/api/v1/webhook-deliveries*`), outbound event webhooks run on `shared/pkg/webhookx`:

- **SSRF-Safe Cached Transport**: Resolves and validates IPs on registration and every dial, blocking private, loopback, link-local, and reserved CIDRs to defeat DNS rebinding and redirect SSRF.
- **HMAC Signing & Built-In Signature Verifier**: Signs payloads as `v1=hex(HMAC-SHA256(secret, timestamp + "." + body))`, exposes **`POST /api/v1/webhooks/verify-signature`** for receiver debugging, and supports secret rotation (`/:id/reset-secret`), delivery logs (`/api/v1/webhook-deliveries`), and manual redelivery (`/:id/redeliver`).

### 5. ACME HTTP-01 Edge TLS (`/api/v1/edge-certs`) & OpenAPI 3.1 Explorer

- **ACME HTTP-01 Lifecycle (`/api/v1/edge-certs`)**: `system-service` is the cluster's sole ACME HTTP-01 issuer (`GET /.well-known/acme-challenge/:token` backed by `edge_acme_challenges` for 2-replica HA, never conflicting with Traefik's built-in resolver):
  - **AES-256-GCM Storage & Step-Up Export**: ACME account and certificate private keys are encrypted at rest with **AES-256-GCM**. Exporting private keys (`POST /api/v1/edge-certs/:id/export`) enforces **Platform Admin + `system:edge-cert:export` + password & TOTP verification** plus mandatory audit logging.
  - **Zero-Restart Traefik Hot Reload**: Full workflow (`issue`, `renew`, `deploy`, `probe`, `tasks`, `certificate`) writes Traefik file-provider configs atomically so `:443` reloads TLS certificates with zero downtime.

```text
ACME HTTP-01 Issuance & Hot-Reload Flow:
1. POST /api/v1/edge-certs → register domain and enqueue async task (edge_cert_tasks)
2. Worker persists edge_acme_challenges → CA hits GET /.well-known/acme-challenge/:token (stateless across replicas)
3. Certificate issued → private key sealed with AES-256-GCM → atomic write to EDGE_CERT_TRAEFIK_DYNAMIC_DIR
4. Traefik file-provider hot-reloads :443 TLS → optional POST /:id/probe verifies live TLS fingerprint
```

- **Built-In `/system/api-docs` OpenAPI 3.1 Explorer**: Renders the aggregated `/api/v1/openapi.json` specification (**615 paths / 767 endpoints / 13 groups / 1,251 strongly typed schemas**) directly inside the console for live exploration and contract inspection.

## Data Model

| Tables | Purpose | Key Properties |
|--------|---------|----------------|
| `system_settings` / `tenant_settings` / `system_setting_snapshots` | Platform hot config, tenant overrides & snapshots | `group.key` JSON store, redacted snapshot preview + lossless rollback |
| `dict_types` / `dict_items` / `notices` / `error_codes` | Dictionaries, announcements & error catalog | Tenant-scoped; 30s TTL hot reload for error copy |
| `sms_channels` / `sms_templates` / `sms_logs` | SMS providers, templates & send logs | Pluggable `debug` / Aliyun / Tencent providers |
| `edge_tls_certificates` / `edge_cert_tasks` / `edge_acme_challenges` | ACME certificates, async tasks & HTTP-01 tokens | AES-256-GCM encrypted keys; DB-shared challenges for multi-replica HA |

## Core API Endpoints & RBAC Permissions

| Group | Representative Endpoints | Permission |
|-------|--------------------------|------------|
| Hot Config & Snapshots | `/api/v1/system-settings` (incl. `/batch`, `/snapshots`, `/snapshots/:id/rollback`) · `/api/v1/tenant-settings` | `system:setting:{list,update,delete}` (PlatformAdmin for platform level) |
| Dicts / Notices / Errors | `/api/v1/dict-types*` · `/dict-items*` · `/notices*` · `/error-codes*` | `system:{dict,notice,errcode}:{list,create,update,delete}` |
| SMS & Internal Send | `/api/v1/sms/{channels,templates,logs,send}` · `POST /internal/v1/sms/send` | `system:sms-*` / `system:sms:send` / `X-Internal-Token` |
| Online Users & WS | `GET /api/v1/online-users{,/count}` · `DELETE /online-users/:token_id` · `POST /ws/notifications/ticket` · `GET /ws/notifications` | `system:online-user:{list,kick}` / authenticated user |
| Webhooks (`audit-service`) | `/api/v1/webhooks` · `POST /webhooks/verify-signature` · `POST /webhooks/:id/reset-secret` · `/api/v1/webhook-deliveries{,/:id/redeliver}` | `system:webhook:{list,create,update,delete,reset-secret}` |
| Edge TLS Certificates | `/api/v1/edge-certs` (incl. `/capabilities`, `/:id/{issue,renew,deploy,probe,tasks,certificate,export,download}`) | PlatformAdmin + `system:edge-cert:{list,issue,export,delete}` |

## Configuration & Operations

| Environment Variable | Purpose |
|----------------------|---------|
| `SYSTEM_INTERNAL_TOKEN` | Secures `POST /internal/v1/sms/send`; unset returns `503`, weak/placeholder values rejected in production |
| `EDGE_CERT_CURRENT_KEY_ID` / `EDGE_CERT_ENCRYPTION_KEY` | Active AES-256-GCM key pair encrypting ACME account and certificate private keys |
| `EDGE_CERT_PREVIOUS_KEY_ID` / `EDGE_CERT_PREVIOUS_ENCRYPTION_KEY` | Optional previous key pair for zero-downtime key rotation |
| `EDGE_CERT_STORAGE_ROOT` / `EDGE_CERT_TRAEFIK_DYNAMIC_DIR` | Certificate storage root and Traefik file-provider dynamic config directory (`:443` hot reload) |
| `EDGE_CERT_WORKER_ENABLED` / `RENEW_BEFORE_DAYS` / `TASK_POLL_SECONDS` | Async issue/renew worker toggle, renewal lead days (1–60), and poll interval (1–60s) |
| `EDGE_CERT_CHALLENGE_TTL_MINUTES` | HTTP-01 challenge retention window in minutes (5–60) |
| `EMAIL_NOTIFICATION_ENABLED` / `EMAIL_SMTP_*` | Fallback SMTP settings for notice emails (overridden by hot-reloaded `system_settings`) |

### High Availability & Troubleshooting

- **Multi-Replica HA**: In Swarm deployments, `system-service` runs 2 replicas with `start-first` rolling updates; DB-backed `edge_acme_challenges` keeps HTTP-01 responses stateless across replicas, and `/api/v1/edge-certs/:id/probe` verifies live TLS fingerprints.
- **Webhook Signature Debugging**: Receivers can validate payload/timestamp/signature headers via `POST /api/v1/webhooks/verify-signature`; keep `webhookx.Policy` private-IP and HTTP allowances disabled in production composition roots.
- **Related Modules**: `system-service` also serves the [Code Generator](/en/modules/codegen) and menu permission diagnostics (`/api/v1/menus/permission-diagnostics`); see [RBAC](/en/modules/rbac) and [Notifications](/en/modules/notify) for related integrations.
