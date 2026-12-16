# Monitoring & Observability

The **monitor service** and `platform/deploy` configs provide a full observability stack — from health checks and distributed job heartbeats to alerting loops, Traefik gateway governance, and optional tracing.

For a combined-core Swarm with FreeSWITCH control-api, select `prometheus.allinone-fscc.yml`. It scrapes individual tasks and alerts on replica shortages lasting three minutes or sustained loss of the ESL metric.

## Console Monitoring Pages

- **Server monitoring**: real-time CPU/memory/disk/load charts + **service-health overview** card (concurrent `/ready` probes across all services, unhealthy first, 10 s auto-refresh).
- **Gateway governance (`/monitor/gateway`)**: Traefik route/backend state, QPS/5xx/P99 trends, static diagnostics, per-route policies, and alert replay.
- **PostgreSQL monitoring**: connections, slow queries, and table sizes.
- **Redis monitoring**: memory usage, hit rate, and keyspace.
- **Scheduled jobs**: cron registry and execution logs + **distributed-job heartbeats** card.
- **Alert management (`/monitor/alerts`)**: rules and immutable event history backed by the built-in alert rule engine.

## Health Checks

Every service exposes `GET /api/v1/health/live` and `/ready` (including DB ping), wired into Compose health checks; monitor's `/monitor/services` aggregates these probes for the overview card.

## Distributed Job Heartbeats

In-process crons, standalone workers, and host shell scripts all report liveness via `shared/pkg/jobbeat` (one call per run into `ops_job_heartbeats`). Anything silent for over 2× its configured interval is flagged stale in the console. Shell scripts join with a single `curl`.

## Metrics & Dashboards

Prometheus scrapes per-service metrics (zero-dependency `shared/pkg/metrics`: HTTP counters/error rates/latency histograms + Go runtime + DB pool) alongside `node_exporter` host metrics. Prebuilt Grafana dashboards live under `platform/deploy/`; start the stack with `docker compose --profile monitoring up -d`.

## Alerting Loop (Optional)

1. **Prometheus alert rules** (`platform/deploy/prometheus/rules/`): service down, low disk, high memory, and 5xx surge, with `for` windows absorbing rolling-update noise.
2. **Alertmanager**: grouping, deduplication, resolved notifications, and inhibition.
3. **In-console delivery**: webhook to `notify` (`/internal/alerts`) creates deduplicated in-console notifications. If `notify` is not running, delivery failure is logged without disrupting other components.

## Gateway Governance & Alert Replay

Platform-admin console at `/monitor/gateway` aggregating Traefik route/backend state, 5-minute Prometheus QPS/5xx/P99 trends, static route diagnostics, per-route IP allow/deny lists, rate limits, maintenance mode (503), and revisioned policy publish/rollback via Traefik file-provider hot reload with runtime confirmation.

Dedicated gateway alert rules support `gateway.service.unavailable`, `gateway.service.error_percent`, `gateway.service.p99_ms`, and `gateway.policy.failed` with minimum-sample thresholds, `no_data` handling, notification retries, and 30-minute incident timeline replay.

## Built-in Alert Rule Engine

Unlike the Prometheus path above, this engine runs inside the monitor process with no Prometheus dependency:

- **Metrics evaluated**: CPU / memory / disk / PostgreSQL connections / Redis memory & clients.
- **Durable state machine**: `ok` → `pending` (threshold exceeded for the duration window) → `firing` → `resolved`, storing rules and immutable events in `monitor_alert_rules` / `monitor_alert_events`.
- **Manual evaluation & management**: managed at `/monitor/alerts` (permission `system:alert:list`) with manual trigger via `POST /api/v1/monitor/alert-rules/:id/evaluate` (`system:alert:evaluate`).
- **SMTP email notifications (optional)**: configure `EMAIL_NOTIFICATION_ENABLED`, `EMAIL_SMTP_HOST` / `EMAIL_SMTP_PORT` / `EMAIL_SMTP_USERNAME` / `EMAIL_SMTP_PASSWORD`, `EMAIL_SENDER`, `EMAIL_ALERT_RECEIVER` / `EMAIL_ALERT_RECEIVERS`, `EMAIL_USE_TLS` / `EMAIL_START_TLS`. When disabled or missing recipients, events record `skipped`; delivery failures record `failed` with `notify_error`.

## Distributed Tracing (Optional)

OpenTelemetry SDK is pre-wired; set `OTEL_EXPORTER_OTLP_ENDPOINT` to enable, with `request_id` propagated across logs and HTTP responses.

## Logs

Login logs (durable NATS consumption), operation logs (middleware-level with latency, `request_id`, and CSV export), and audit logs are queryable centrally via the `audit` service.
