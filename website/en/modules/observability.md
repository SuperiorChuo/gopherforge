---
title: Monitoring & Observability
description: "GopherForge v2.5.0 observability stack: host/PG/Redis monitoring, Traefik gateway governance & replay, alert ack & maintenance silence windows, Grafana dashboards, leader.RunSingleton HA, Prometheus/OTel, and Helm ServiceMonitor."
---

# Monitoring & Observability

`monitor-service` and `platform/deploy` (including the Kubernetes Helm `ServiceMonitor`) provide a full observability stack — from health checks and distributed job heartbeats to alerting loops, Traefik gateway governance, and optional distributed tracing. Background alert evaluation, metric sampling, and scheduled jobs all run under **`leader.RunSingleton`**, safely unlocking multi-replica (`replicas: 2+`) deployments.

For a combined-core Swarm with FreeSWITCH control-api, select `prometheus.allinone-fscc.yml`. It scrapes individual tasks and alerts on replica shortages lasting three minutes or sustained loss of the ESL metric.

## Console Monitoring Pages

- **Server monitoring**: real-time CPU/memory/disk/load charts + **service-health overview** card (concurrent `/ready` probes across all services, unhealthy first, 10 s auto-refresh).
- **Gateway governance (`/monitor/gateway`)**: Traefik route/backend state, QPS/5xx/P99 trends, static diagnostics, per-route policies, and alert replay.
- **PostgreSQL monitoring**: connections, slow queries, and table sizes.
- **Redis monitoring**: memory usage, hit rate, and keyspace.
- **Scheduled jobs**: cron registry and execution logs + **distributed-job heartbeats** card.
- **Alert management (`/monitor/alerts`)**: rules, immutable event history, ack/resolve actions, and maintenance silence windows.

## Health Checks

Every service exposes `GET /api/v1/health/live` and `/ready` (including DB ping), wired into Compose/Swarm/Kubernetes probes; monitor's `/monitor/services` aggregates these probes for the overview card.

## Distributed Job Heartbeats

In-process crons, standalone workers, and host shell scripts all report liveness via `shared/pkg/jobbeat` (one call per run into `ops_job_heartbeats`). Anything silent for over 2× its configured interval is flagged stale in the console. Shell scripts join with a single `curl`.

## Metrics & Dashboards

Prometheus scrapes per-service metrics (zero-dependency `shared/pkg/metrics`: HTTP counters/error rates/latency histograms + Go runtime + DB pool) alongside `node_exporter` host metrics. Prebuilt Grafana dashboards live under `platform/deploy/grafana/` (including service overview, FreeSWITCH Call Center `fscc.json`, and million-scale IM SLO `im-realtime.json`). Start the stack with `docker compose --profile monitoring up -d`, or enable `observability.serviceMonitor.enabled=true` in the Kubernetes Helm Chart.

## Alerting Loop (Optional)

1. **Prometheus alert rules** (`platform/deploy/prometheus/rules/`): service down, low disk, high memory, and 5xx surge, with `for` windows absorbing rolling-update noise.
2. **Alertmanager**: grouping, deduplication, resolved notifications, and inhibition.
3. **In-console delivery**: webhook to `notify` (`/internal/alerts`) creates deduplicated in-console notifications. If `notify` is not running, delivery failure is logged without disrupting other components.

## Gateway Governance & Alert Replay (`/monitor/gateway`)

Platform-admin console (requiring both PlatformAdmin and `system:gateway:*` / `system:alert:*`) aggregating Traefik route/backend state, 5-minute Prometheus QPS/5xx/P99 trends, static route diagnostics, per-route IP allow/deny lists, rate limits, maintenance mode (503), and revisioned policy publish/rollback (`gateway_revisions`, optimistic locking 409) via Traefik file-provider hot reload with runtime confirmation.

Dedicated gateway alert rules support `gateway.service.unavailable`, `gateway.service.error_percent`, `gateway.service.p99_ms`, and `gateway.policy.failed` with minimum-sample thresholds, `no_data` handling, notification retries, and 30-minute incident timeline replay.

## Built-in Alert Rule Engine (In-Process, SMTP Email)

Unlike the Prometheus path above, this engine runs inside `monitor-service` with zero Prometheus dependency — evaluating operational metrics periodically with a durable state machine and SMTP email alerts.

### Metric Keys & Rules

| Metric Key | Meaning | Unit |
|------------|---------|------|
| `system.cpu.used_percent` | Host CPU utilization | percent |
| `system.memory.used_percent` | Host memory utilization | percent |
| `system.disk.used_percent` | Root filesystem utilization | percent |
| `postgres.connections.percent` | Active PostgreSQL connections / `max_connections` | percent |
| `redis.memory.used_bytes` | Redis `used_memory` | bytes |
| `redis.clients.connected` | Connected Redis clients | count |

Rules specify name, metric key, operator (`gt`/`gte`/`lt`/`lte`), threshold, duration window (seconds), severity (`info`/`warning`/`critical`), enabled flag, and recovery notifications. Stored in `monitor_svc.monitor_alert_rules` with maintenance silence windows in `monitor_alert_silences`.

### State Machine, Ack & Maintenance Silences

- `ok` → `pending` (threshold exceeded for the full duration window) → `firing`; collection failures record `error` (with `last_error`).
- Every `pending → firing` or `firing → ok` transition writes an immutable **alert event** (`monitor_alert_events`) capturing observed value, threshold, and delivery result.
- Supports **alert acknowledgment/resolution** (`POST /api/v1/monitor/alert-events/:id/ack`), **one-click rule silence** (`POST /api/v1/monitor/alert-rules/:id/silence`), and **maintenance silence windows** (`/api/v1/monitor/alert-silences`).
- Periodic evaluation runs under `leader.RunSingleton`, with manual trigger at `POST /api/v1/monitor/alert-rules/:id/evaluate` (`system:alert:evaluate`).

### SMTP Notifications

| Variable | Description |
|----------|-------------|
| `EMAIL_NOTIFICATION_ENABLED` | Master switch (default `false`) |
| `EMAIL_SMTP_HOST` / `EMAIL_SMTP_PORT` | SMTP server host & port |
| `EMAIL_SMTP_USERNAME` / `EMAIL_SMTP_PASSWORD` | SMTP authentication credentials |
| `EMAIL_SENDER` | Sender address |
| `EMAIL_ALERT_RECEIVER` / `EMAIL_ALERT_RECEIVERS` | Recipient(s), comma-separated |
| `EMAIL_USE_TLS` / `EMAIL_START_TLS` | Transport encryption mode |

When email is disabled or recipients are empty, events record `skipped`; delivery failures record `failed` with `notify_error`.

### Console UI

`/monitor/alerts` (`system:alert:list`): tabs for Alert Rules, Alert Events (with ack/resolve), and Maintenance Silences, supporting create, edit, enable/disable, manual evaluation, one-click silence, and delete.

## Distributed Tracing (Optional)

OpenTelemetry SDK is pre-wired; set `OTEL_EXPORTER_OTLP_ENDPOINT` to enable, with `request_id` propagated across logs and HTTP responses.

## Logs

Login logs (durable NATS consumption), operation logs (middleware-level with latency, `request_id`, and CSV export), and audit logs are queryable centrally via `audit-service`.
