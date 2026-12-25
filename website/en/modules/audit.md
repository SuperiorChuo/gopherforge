---
title: Audit Logs
description: "GopherForge v2.5.0 audit logging suite: operation logs, transactional NATS JetStream login logs with receipt deduplication, SHA-256 tamper-evident hash chain, leader.RunSingleton HA retention, and strict RLS."
---

# Audit Logs

`audit-service` (HTTP `:8085` / internal gRPC mTLS `:9082`, `audit_svc` & `public` schemas, stateless `replicas: 2+` HA) centralizes three log streams: **operation logs** (mutating API requests by default; `OPLOG_RECORD_READ_METHODS=false` can be toggled on for read calls), **login logs** (auth events), and **business audit logs** (structured before/after snapshots sealed by a per-tenant SHA-256 hash chain), alongside SSRF-safe outbound Webhook governance. Retention pruning and anomaly detection run under `leader.RunSingleton` for multi-replica HA, and database reads/writes enforce `CORE_DB_SCOPE=strict` PostgreSQL `FORCE RLS`.

<TopologyDiagram variant="audit" />

## Three Log Streams

| Kind | Table | Captured Data |
|------|-------|---------------|
| Operation | `operation_logs` | Actor, module/action, method + path, masked request/response bodies, status, IP, UA, latency, `request_id` |
| Login | `login_logs` | User, method (Password / OTP / Passkey / Enterprise SSO / GitHub / WeChat / TOTP), outcome + reason, IP + geo, device/OS/browser |
| Business audit | `audit_logs` | Actor, action, target type/ID, structured before/after JSON diff, summary, tamper-evident `prev_hash` / `entry_hash` |

## Collection Pipeline (Transactional Outbox & Receipt Deduplication)

- **Operation logs (async HTTP middleware)**: captures mutating requests by default (`OPLOG_RECORD_READ_METHODS=false`), masks sensitive keys (`password`, `token`, etc.), buffers in memory (capacity 1,000), and persists asynchronously (2s DB timeout) so write failures never disrupt business requests; noisy paths (`/api/v1/health`, `/api/v1/captcha`) are excluded.
- **Login logs & transactional Outbox (NATS JetStream + receipts)**: `auth` publishes login events and `shared/pkg/audittrail` inserts business audit entries into `public.outbox_events` in the same DB transaction as the business mutation. `audit-service` consumes from JetStream and inserts **`public.audit_event_receipts (consumer, event_id) ON CONFLICT DO NOTHING`** inside the same transaction as the log row — guaranteeing zero duplicate rows across crash redeliveries.

## Transactional Core Table Audit & SHA-256 Hash Chain

- **Same-transaction strong consistency (on by default)**: single-row CRUD on `users`, `roles`, `departments`, and `menus` is captured via `shared/pkg/audittrail` inside the write transaction with recursive sensitive-field redaction — if audit insertion fails, the business transaction rolls back (fail-closed).
- **Per-tenant SHA-256 tamper-evident hash chain & compliance export**:
  - `POST /api/v1/logs/audit/seal-chain` acquires a per-tenant `pg_advisory_xact_lock` and chains unsealed rows in `id ASC` order using canonical JSON SHA-256 digests (`prev_hash` → `entry_hash`);
  - `GET /api/v1/logs/audit/verify-chain` validates sealed chain continuity and returns `valid: false` with exact `broken_ids` if any row or link was altered;
  - Compliance exports emit an **`X-Audit-Export-SHA256`** integrity header.

## Tenant Isolation

Audit records stamp the **requesting tenant**, and list / summary / filter / verify endpoints are enforced under **`CORE_DB_SCOPE=strict`** PostgreSQL `FORCE RLS` — admins cannot inspect other tenants' trails. Ops retention pruning and security anomaly detection run explicitly under `dbscope.Worker` coordinated by `leader.RunSingleton`.

## IP Geolocation

Login logs resolve geolocation via offline `ip2region` first (`scripts/download-ip2region.sh` downloads `ip2region.xdb` ~11 MB, kept out of Git), falling back to ip-api.com (1h cache); private/loopback IPs are labeled internal. Missing the offline DB degrades gracefully without blocking startup.

## Console Pages

| Page | Path | Capabilities |
|------|------|--------------|
| Operation Logs | `/system/operation-log` | Filter by user/method/path/module/status/date range, inspect masked request/response bodies, export CSV |
| Login Logs | `/system/login-log` | Filter by user/IP/outcome/method/time; **geographic distribution map** and **7-day login trend** |
| Audit Logs | `/system/audit-log` | Keyword + action + dynamic target facets, structured before/after diff, one-click hash-chain seal & verify, compliance export |

## Endpoint Quick Reference

| Method | Path | Permission | Purpose |
|--------|------|------------|---------|
| GET | `/api/v1/operation-logs` (+`/:id`, `/stats`, `/export`) | `system:log:operation` | Operation log list, detail, stats & CSV export |
| DELETE | `/api/v1/operation-logs/clear` | `system:log:operation:clear` | Purge records older than `days` |
| GET | `/api/v1/login-logs` (+`/stats`, `/trend`; personal `/my`, `/last`) | `system:log:login` | Login logs, stats & trends |
| DELETE | `/api/v1/login-logs/clear` | `system:log:login` | Purge records older than `days` |
| GET | `/api/v1/logs/audit` · `/export` | `system:log:audit` | Business audit logs (structured diff & facets) & compliance CSV/JSON export (`X-Audit-Export-SHA256`) |
| POST / GET | `/api/v1/logs/audit/seal-chain` · `/verify-chain` | `system:log:audit` | Seal and verify per-tenant SHA-256 hash chain |
| GET / POST | `/api/v1/webhooks*` · `/webhook-deliveries*` | `system:webhook:*` | SSRF-safe outbound Webhooks, HMAC-SHA256 verifier & redelivery (see [System Config](/en/modules/system)) |

## Retention & Cleanup

Two paths:

- **Automatic retention policy**: set `AUDIT_LOG_RETENTION_DAYS=N` (default `0` = off, never deletes implicitly) so `audit-service` prunes operation/login logs older than N days daily across all tenants under `leader.RunSingleton`, reporting `audit.log_retention` heartbeats via `jobbeat` (interval tuned via `AUDIT_LOG_RETENTION_SCAN_INTERVAL_SECONDS`).
- **Manual cleanup**: `DELETE …/clear?days=N` exposed in the console with tenant and RBAC scoping.

**Business audit logs (`audit_logs`) are deliberately excluded from automatic pruning** — they serve as the compliance trail. NATS stream messages expire independently after 7 days.

## For Extenders

Attach the shared operation-log middleware to record HTTP mutations automatically; for business-level changes, use `shared/pkg/audittrail` (transactional outbox) or insert `audit_logs` (`before_json`/`after_json` + summary) so records appear automatically in the Audit Logs UI and SHA-256 hash chain.
