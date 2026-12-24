---
title: Upgrading
description: GopherForge SemVer versioning policy, image upgrade workflow, and forward-only upgrade notes from v2.0.0 through v2.5.0 (7/7 RLS strict, Kubernetes Helm, and gRPC mTLS).
---

# Upgrading

## Versioning Policy

- Follows [SemVer](https://semver.org/): from **1.0.0** onward the core platform and stable public APIs remain backward-compatible, while breaking changes and `Experimental` domain evolutions are documented in the [changelog](/en/changelog) and here.
- Database migrations use goose and are **forward-only** — always back up before upgrading and verify schema compatibility before rolling back application images.
- Every formal release ships a GitHub Release (generated from `CHANGELOG.md`) and versioned multi-arch GHCR images.

## General procedure (image-based, v0.2.0+)

Pin the source and images to the same release tag. This example uses [v2.5.0](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.5.0).

```bash
cd /opt/gopherforge/microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.5.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
```

Application rollback is not database rollback. Verify schema compatibility first; otherwise restore matching database and application backups using the rehearsed recovery plan. Source builds: select the target tag, then `make compose-up`.

## Upgrading from 2.4.0 to 2.5.0

**Zero new SQL migrations (schema remains at `000104`)** — 100% backward-compatible with `v2.4.0` databases, the 12-service topology, and dual-mode `allinone-core`:

- **7/7 Full-Stack PostgreSQL RLS `strict` by default**: `scripts/ops/provision-db-roles.py` now defaults all 7 restricted runtime domains (`core`, `ticket`, `bpm`, `notify`, `cc`, `im`, `ai`) to `GAK_DB_SCOPE=strict` (`FORCE ROW LEVEL SECURITY` DefaultDeny). Before upgrading, ensure any custom DAO queries explicitly bind `dbscope.Tenant` or `dbscope.System`/`Worker` (see [Database & Tenancy](/en/guide/database-tenancy)).
- **Internal gRPC mutual-TLS hot rotation & `GRPC_INTERNAL_TOKEN`**: production clusters should set a strong random `GRPC_INTERNAL_TOKEN` with `GRPC_AUTH_REQUIRED=1`. On Kubernetes, deploy the new official dual-mode Helm Chart (`platform/deploy/helm/go-admin-kit/` + `values-prod.yaml`) to enable `cert-manager` internal CA & workload mTLS rotation (`templates/grpc-mtls.yaml`) with zero-restart certificate reloading in Go `tlsutil`/`grpcx`.
- **Full-stack multi-replica HA across all 12 services**: `cc-service` adds Redis Pub/Sub cross-replica WebSocket broadcast and anti-replay tickets, while `monitor`/`audit`/`cc`/`ticket`/`bpm` background loops run under `leader.RunSingleton`, unlocking `replicas: 2+` across Swarm and Helm. Traefik gateways across Compose, Swarm, and Helm also enforce `internal-api-deny` on `/api/v1/*/internal/*`.
- **Post-upgrade verification**: confirm all services converge at `2/2` replicas, `/api/v1/health/ready` and per-domain readiness endpoints return `200`, external probes to `/api/v1/ai/internal/health` return `403`, and logs show zero `SQLSTATE 42501` / RLS errors.

## Upgrading from 2.3.0 to 2.4.0

Fully backward-compatible with the frozen `v2.0.0`–`v2.3.0` SQL baseline (`000001`–`000018`), the 12-service topology, and optional `allinone-core` deployments:

- **7 forward-only migrations (`000098`–`000104`)**: take a PostgreSQL backup and rehearse on an isolated copy first; standalone `migrator` applies them in order:
  - `000098_cc_quality_recording_compliance.sql`: per-call MOS/jitter/loss/PDD quality metrics, privacy-pause stereo recordings, and MinIO/S3 compliance archival metadata.
  - `000099_cc_realtime_voice_ai.sql`: real-time voice AI streaming, agent copilot transcripts/suggestions, and sentiment/compliance alert tables.
  - `000100_cc_acd_predictive_dialer.sql`: distributed ACD skill matrices, routing rules, predictive dialer state, and weighted LRU caller-ID pools.
  - `000101_cc_ai_voicebot.sql`: AI voicebot definitions, call session/tool traces, and warm-transfer handoff records.
  - `000102_ai_agent_foundation_upgrade.sql`: Agent Kernel v4 scoped memory, release channels, RAG v2 Chinese tokenization/multi-dimension HNSW async ingest jobs (`ai_kb_ingest_jobs`), and visual DAG workflows (`ai_workflows` / `ai_workflow_runs`).
  - `000103_cc_sip_cluster_domains.sql`: stateless multi-node FreeSWITCH cluster state, SBC topology, and per-tenant SIP domain concurrency quotas.
  - `000104_im_million_scale_rich_and_push.sql`: IM rich-message columns (reply/edit/reactions/`@` mentions), dual delivery cursors (`agent_last_delivered_seq` / `visitor_last_delivered_seq`), and offline push device registrations (`im_push_devices`).
- **Call Center & IM upgrade notes**:
  - When using Call Center, upgrade `freeswitch-cc` (`control-api`, `voicegw`, and optional Kamailio/`rtpengine` SBC stack) before running migrations `000098`–`000104` and upgrading `cc-service`. Existing single-node topologies remain unchanged.
  - IM continues to default to `embedded` WebSocket transport and direct writes (zero-config upgrade). Clusters targeting L-tier million-scale fanout or zero-downtime cutover can opt into `IM_TRANSPORT=hybrid|centrifugo` and `IM_WRITE_MODE=jetstream` (with standalone `imsink`).
- **OpenAPI 3.1 & tenant isolation**:
  - OpenAPI 3.1 expands to **697 paths / 864 operations / 13 tags / 1,452 schemas** (100% strongly typed) with synchronized frontend `schema.d.ts`.
  - Strict `dbscope` tenant isolation is enforced across all services; audit any custom background jobs to ensure explicit tenant scoping.
- **Post-upgrade verification**: confirm `migrator` reached version `000104`, verify `/api/v1/health/ready`, `/system/api-docs`, AI Assistant & Agent Studio, IM Protocol v2 connections, and Call Center workbench & quality dashboards.

## Upgrading from 2.2.0 to 2.3.0

Fully backward-compatible with the frozen `v2.0.0`–`v2.2.0` SQL baseline (`000001`–`000018`), the 12-service topology, and optional `allinone-core` deployments:

- **5 forward-only migrations (`000093`–`000097`)**: preserves the frozen `000001`–`000018` SQL bytes and reserves legacy sequence numbers `19`–`92`. Take a PostgreSQL backup and rehearse on an isolated copy first; standalone `migrator` (now guarded by a PostgreSQL advisory lock) applies them in order:
  - `000093_cc_call_settlement.sql`: atomic CDR and call-settlement job persistence, per-call-ID deduplication, and concurrent quota leak protection.
  - `000094_audit_event_receipts.sql`: transactional JetStream consumer receipt deduplication table for audit ingestion.
  - `000095_ai_schedule_occurrences.sql`: scheduled-timestamp deduplication and retry tracking for AI Agent triggers.
  - `000096_runtime_schema.sql`: consolidates service-owned runtime tables under migration management.
  - `000097_legacy_schema_parity.sql`: backfills KB URL sync, alert ack/silence, config snapshot, and audit hash-chain columns on legacy databases.
- **Call Center upgrade order (important)**: when using the Call Center domain, **upgrade FreeSWITCH `control-api` first, then run migrations `000093`–`000097` and upgrade `cc-service`**. Historical completed CDRs remain at version `0` and are never retroactively charged.
- **Opt-in HA, DR, and least-privilege accounts**: default single-host Compose and Swarm topologies upgrade in place without config changes. Production clusters can opt into PostgreSQL physical standby / PITR / offsite encrypted backup pull & isolated restore drills, Redis Sentinel, multi-node dual-stack Swarm rollout/rollback bundles, and 7 restricted database runtime accounts. Note that `ticket` and `bpm` now reject tenantless queries by default—audit any custom background callers before upgrading.
- **OpenAPI 3.1, route-split i18n, and platform updates**:
  - OpenAPI 3.1 reaches 100% strongly-typed coverage (615 paths / 767 operations / 1,251 schemas) with regenerated `schema.d.ts` and an interactive `/system/api-docs` console menu.
  - English translations are split into 9 route-level lazy chunks (`en/core` initial payload **-85.5%**, 0 kB overhead for Chinese), with 132 missed English translations resolved.
  - Password validation on first login and profile pages now enforces **8–128 UTF-8 bytes** plus uppercase, lowercase, and digit requirements; `allinone-core` adds OTel tracing middleware, W3C `traceparent` propagation, readiness/liveness probe separation, and per-module leader election.
- **Post-upgrade verification**: confirm `migrator` reached version `000097`, check `/api/v1/health/live`, `/api/v1/health/ready`, `/system/api-docs`, Call Center settlement, real-time notification category sync, and Prometheus/Grafana telemetry.

## Upgrading from 2.1.0 to 2.2.0

Fully backward-compatible with the `v2.0.0` / `v2.1.0` clean schema baseline, 12-service topology, and optional `allinone-core` deployment:

- **11 forward-only migrations (`000008`–`000018`)**: take a `pg_dump` backup and rehearse on an isolated copy first; `migrator` applies them automatically in order:
  - **Auth v2 (`000008_auth_sso_otp_oidc.sql`, `000009_auth_passkey_stepup.sql`)**: adds multi-tenant enterprise SSO identity providers (`auth_identity_providers`), email/SMS OTP passwordless login & password reset, OIDC `end_session` & RFC 8628 device flow, Passkey/WebAuthn credentials (`user_webauthn_credentials`), and platform-wide Step-Up verification. In production, configure `AUTH_SECRET_ENCRYPTION_KEY` (envelope encryption for OIDC private keys, TOTP secrets, and SSO secrets) and verify Passkey Relying Party settings (`security.webauthn` hot setting or `WEBAUTHN_RP_*`).
  - **12-module upgrades (`000010`–`000018`)**: AI image generation & Agent Studio / RAG recall debugger (`000010`, `000014`), IM Customer 360 / auto-QC / KB misses (`000011`, `000012`), Ticket Kanban / templates / CSAT (`000013`), BPM delegation rules & timeout escalation (`000015`), CC wrap-up / outbound campaigns / 4D QC & agent status logs (`000016`), Notify per-user DND preferences & Monitor alert ack/silence windows (`000017`), and Audit tamper-evident hash chain / System config snapshots / File orphan cleanup (`000018`).
- **Auth security behavior changes**: new passwords hash with Argon2id (legacy bcrypt hashes transparently upgrade on login); refresh tokens enforce family revocation on rotated token reuse; disabling 2FA, resetting OAuth2 client secrets, creating privileged PATs, and modifying enterprise SSO IdPs require Step-Up verification.
- **Post-upgrade verification**: confirm `migrator` reached version `000018`, verify `/api/v1/health/ready`, test Auth v2 (SSO / OTP / Passkey / Step-Up), and check the OpenAPI 3.1 contract explorer (`/system/api-docs`).

## Upgrading from 2.0.0 to 2.1.0

Fully backward-compatible; appends 3 forward-only migrations (`000005_personal_access_tokens.sql`, `000006_ai_wave2_infra.sql`, `000007_hr_org_chart.sql`) introducing Personal Access Tokens, AI Wave 2 (OpenAI-compatible gateway, Hybrid RAG, MCP tools, Agent approvals), HR hybrid org-chart & headcounts, unified `GraphCanvas` visualizations, and deep horizontal engine enhancements across Ticket, IM, CC, and BPM.

## v2.0.0 Breaking Major Release (12-Service Pure Scaffold + 4-File Clean SQL Baseline)

**`v2.0.0` is a breaking major release designed for fresh database initialization and does not support in-place schema upgrades from `v1.x`:**

- **Clean scaffold scope (12 microservices = 7 platform core + 5 horizontal engines)**: removes the 4 vertical business domains (`crm`, `mp`, `pay`, `visibility`) and legacy Hermes (`clients/hermes-manager`, 3D office pages, Three.js dependencies), keeping all 7 platform core services (`auth`, `identity`, `system`, `audit`, `file`, `monitor`, `notify`) and 5 pluggable horizontal engines (`ai`, `bpm`, `cc`+`freeswitch-cc`, `im`, `ticket`).
- **4-file clean SQL baseline**: resets `microservices/services/monitor/migrations/` from 89 incremental files to 4 clean baseline files (`000001_init_core_schema.sql` through `000004_init_seed_data.sql`) covering `public` + 8 service schemas (73 SQL-managed tables), SHA-256 frozen in `scripts/release-migrations.py`.
- **15 multi-arch GHCR images**: 12 API services + standalone `migrate` + `frontend` (14 Compose images) + optional dual-mode `allinone` (6-in-1 2×HA core + 6 independent microservices).
- **Which version to choose**:
  - Starting a new project on a clean microservices + AI/BPM/CC/IM/Ticket scaffold → deploy **`v2.0.0`** on a fresh database (`migrate` runs the 4 baseline SQL files automatically).
  - Running `v1.x` in production with legacy CRM / WeChat OA / mock Payments / AI Visibility tables → remain on the **`v1.1.0`** historical snapshot, or migrate core identity/config records into a fresh `v2.0.0` database in an isolated environment.

## Upgrading from 1.0.0 to 1.1.0

Fully backward-compatible with existing APIs, gRPC contracts, and classic 16-service deployments:

- **Two forward-only performance migrations**: appends `perf_hot_path_indexes` (hot-path composite indexes) and `perf_dedup_indexes` (drops 225 exact historical duplicate indexes and adds a pending partial index on `pay_svc.pay_callback_jobs`). Both are forward-only (`Down` explicitly rejected) and touch no business rows.
- **Optional dual-mode `allinone-core`**: the release matrix expands to **19 multi-arch images** (adding `go-admin-kit-allinone`). Existing Compose / Swarm setups upgrade in place with zero config changes; to opt into high-density Swarm mode (2×HA core + 10 business services), see [Deployment](/en/reference/deployment#dual-mode-high-density-deployment-swarm-allinone-core).
- **Consul-free DNS discovery & container log defaults**: Swarm defaults to `CONSUL_ADDR=disabled`, `GRPC_DISCOVERY_MODE=dns`, and `LOG_FILE_ENABLED=false` (relying on Docker `json-file` rotation). Override in `.env` if your cluster still relies on Consul.
- **Liquid Glass UI & static precompression**: applies automatically on frontend rollout with Nginx `gzip_static` serving level-9 precompressed assets; the payment service remains `mock`-channel only.

## Upgrading from 0.9.0 to 1.0.0

- **Agent Kernel v1/v2/v3 (sessions, HITL approvals & hybrid RRF)**: appends three forward-only migrations (`agent_kernel_sessions`, `agent_kernel_hitl`, `agent_kernel_hybrid_rag`) adding session state, approval gating and `ai_document_chunks.tsv` GIN full-text indexing. Ensure `pgvector` is enabled and rehearse on an isolated copy first.

- **Standalone `migrator` service**: goose migrations and rehearsals moved out of `monitor` into `microservices/services/migrator`, expanding the image matrix from 17 to **18 unique images** (new standalone `migrate` image; SQL files remain in `monitor/migrations/`).
- **Bootstrap & gateway `ForwardAuth` convergence**: `shared/pkg/bootstrap` and `shared/pkg/middleware` unify service lifecycle and dual-mode auth; all protected routes (including `bpm`) now attach `auth-chain` (`auth-sanitize` + `auth-verify`) at Traefik.
- **`system-service` 2-replica HA**: `docker-stack.yml` runs `system-service` with 2 replicas and `start-first` zero-downtime rollouts.
- **Hermes control-plane soft-offline**: removes `/ai/hermes/*` API routes and `/hermes/*` console menus; adds migration `decommission_hermes_menus_permissions` to clean menus and `ai:hermes:*` permissions while preserving historical `hermes_*` tables. AI governance consolidates around generic models, usage and quotas.
- **Single-repo convergence**: `website/`, live Demo mode and bilingual READMEs are maintained directly in the single microservices monorepo; legacy downstream repos are retired.
- **Payment scope unchanged**: `pay-service` still provides only the isolated `mock` channel in `1.0.0`; keep `PAY_DEMO_MODE` disabled in production (real payment channels are slated for `1.1.0`).

## Upgrading from 0.8.0 to 0.9.0

- **Freeze history**: preserve the paths and bytes of all 84 published monitor SQL files, whose highest version is `000113`, and all other published SQL. Historical numbering has gaps: 84 is the file count, not the highest migration number.
- **Append only three gateway migrations**: `000114_gateway_governance.sql` adds gateway policy revisions, state, menus and permissions; `000115_gateway_alerting.sql` adds service targets, minimum samples, the no-data state and notification retry fields; `000116_gateway_alert_replay.sql` preserves event associations after rule deletion and adds the replay index. This brings monitor to 87 SQL files with highest version `000116`.
- **Do not run database down/reset**: all three new migrations explicitly reject `Down`. Back up the database, uploads, configuration and secrets first. Rehearse a populated 0.8.0 upgrade and recovery on an isolated copy; recover using the pre-upgrade backup and matching application version, rather than running an old image against the new schema.
- **Verify gateway and session flows**: check gateway menus/permissions, policy publication, service targets and alert history, failed-notification retries, event replay, and existing cookie, WS-ticket and request-refresh behavior. Health checks do not replace this acceptance work.

## 0.7.0 → 0.8.0 notes

- Complete business scope: 16 API services and an AI worker. Recheck capacity, routing, permissions and external-provider configuration.
- Preserve every published SQL path and byte; append 32 forward-only migrations. Never overwrite historical migrations with a different source tree.
- Back up and rehearse populated upgrades, menus/permissions, sequences, APIs, worker, UI and monitoring on an isolated copy. Never run production `goose down/reset`.
- Media and client products start separately. Included code does not activate payment, SMS, AI or telephony providers.
- A candidate is not a release; verify image, Release and Pages status separately.

## 0.6.0 → 0.7.0 notes

1. **Source builders: Go toolchain baseline raised to Go 1.27.0**. Workspace and module directives are unified; shared resilience calls adopt Go 1.27 `Options.DoResult[T]` generic methods. Official image deployments are unaffected.
2. **Frontend CSS route splitting and component decoupling**. Auth, dashboard, monitor and log styles load on-demand with routes; BPM designer and SMS management components are decoupled while preserving API compatibility.
3. **Shared foundation convergence**. Database, cache, Redis, captcha, health check, tracing and runtime config packages are unified under `shared/pkg`.

## 0.5.0 → 0.6.0 notes

1. **Edge Certificate V2 & private key encryption**. ACME credentials and certificate keys use AES-256-GCM envelope encryption. Issued certificates are dynamically hot-reloaded by Traefik without restart.
2. **Runtime & storage baselines**. PostgreSQL 18, Redis 8, NATS 2.12, Traefik 3.7, Prometheus 3.13 and Grafana 13. Back up via `pg_dump` before upgrading.
3. **gRPC contracts & Consul service discovery**. Inter-service communication adopts Consul discovery and connection-pooled gRPC clients.

## 0.4.0 → 0.5.0 notes

1. **Password reset email flow**. Added `POST /password/forgot` and `POST /password/reset` endpoints (migration `000060`).
2. **Tenant storage quota**. Added `tenant_packages.storage_quota_mb` field (migration `000061`).
3. **Audit log CSV export**. Streamed UTF-8 BOM CSV export supported.

## 0.3.0 → 0.4.0 notes

1. **Unified Task Center**. Ledger and heartbeat monitoring for discrete cross-service executions.
2. **Notification templates**. Centralized template management for in-app inbox, email and SMS.

## 0.2.0 → 0.3.0 notes

No breaking changes; in order of impact:

1. **Security dependency upgrades** (the main reason to move): grpc 1.82.1 (GHSA-hrxh-6v49-42gf) and x/crypto 0.54 / x/net 0.56 in bpm (the 2026-07-25 ssh/agent/knownhosts + html/idna HIGH CVEs). v0.2.0 images still carry the vulnerable versions.
2. **Stricter bpm weak-credential detection** (the only observable behavior change): in production, `dev-`-prefixed tokens (e.g. a `dev-xxx` `BPM_INTERNAL_TOKEN`) are now treated as placeholders and fail closed — internal endpoints return 503. Switch to a strong random token before upgrading if you actually use that shape.
3. **New audit log retention policy** (opt-in, off by default): set `AUDIT_LOG_RETENTION_DAYS=N` to enable; unset = identical behavior to 0.2.0. See [Audit Logs](/en/modules/audit).
4. **Official images are multi-arch from this release** (`linux/amd64` + `linux/arm64`) — no more local builds on arm64.

## 0.1.0 → 0.2.0 notes

1. **Weak production credentials now refuse to start** (most likely to bite): `APP_ENV=production` validates `JWT_SECRET` (≥32 chars), DB/Redis passwords, object-storage keys (s3/minio mode) and, when enabled, OAuth/SMTP secrets. Fix `.env` before upgrading — the error names the offending variable.
2. **Compose split into two stacks**: stateful services moved to `docker-compose.infra.yml` (project `go-admin-kit-infra`), joined via the external `go-admin-kit-net` network (`make compose-up` creates it). Volume names unchanged — zero data migration.
3. **New bpm-service** (approval workflow): new service, tables (migrations auto-run) and gateway routes. Skip `BPM_INTERNAL_TOKEN` if unused — internal endpoints just return 503.
4. **Versioned image names**: `${IMAGE_PREFIX:-go-admin-kit}-<service>:${IMAGE_TAG:-latest}` — identical behaviour when unset; enables ghcr deployment and tag-based rollback.
5. **Go toolchain 1.26.5** for source builds (`toolchain` directive; the `go` language version is unchanged, so downstream modules aren't forced up).
6. New opt-in features: OAuth2/OIDC server (PKCE, introspection, JWKS), ops panel (job heartbeats / service health / alerting), add-sign & delegation in BPM, service `/metrics`, department leaders, a Kubernetes guide.

## Release candidates

`-rc.N` prereleases are preview-only: changelog sections optional, `latest` image untouched. Production tracks stable tags only.
