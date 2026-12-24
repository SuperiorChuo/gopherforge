---
aside: false
description: "GopherForge v2.5.0 architecture overview: 12 HA multi-replica API microservices (7 platform core + 5 horizontal engines), dual-mode allinone-core & Kubernetes Helm Chart, 7/7 PostgreSQL RLS strict, mutual-TLS hot-rotating internal gRPC, Kamailio SBC call center, AI Agent Kernel v4, and IM million-scale engine."
---

<script setup lang="ts">
import { computed } from 'vue'
import { useData, withBase } from 'vitepress'

const { isDark } = useData()
const baseArchitectureUrl = withBase('/architecture/gopherforge-system-architecture.html')
const architectureDemoUrl = computed(
  () => `${baseArchitectureUrl}?theme=${isDark.value ? 'dark' : 'light'}&lang=en&embed=1`,
)
const architectureFullUrl = computed(
  () => `${baseArchitectureUrl}?theme=${isDark.value ? 'dark' : 'light'}&lang=en`,
)
</script>

# Architecture

GopherForge `v2.5.0` splits its backend cleanly into **12 domain microservices** (7 core platform services + 5 horizontal infrastructure engines) with an AI worker embedded in `ai-service`, a standalone `migrator` runner for database migrations and rehearsals, and `shared` packages (unified `bootstrap`, `middleware`, 16-shard L1 auth cache, Redis anti-replay WebSocket tickets, `leader.RunSingleton` leader election, 7/7 `dbscope` PostgreSQL RLS enforcement, zero-downtime mutual-TLS + token internal gRPC, and Consul-free `dns:///` discovery). An optional **dual-mode modular monolith (`cmd/allinone`)** and official **Kubernetes Helm Chart (`platform/deploy/helm/go-admin-kit/`)** consolidate the 6 high-frequency core domains into 2+ HA replicas while unlocking `2+` HA replicas across all 12 microservices.

Across `v2.4.0`–`v2.5.0`, both the platform foundation and all three real-time/AI engines reached full enterprise production topologies: the **platform foundation** delivers dual-mode Helm deployment, edge `/api/v1/*/internal/*` blocking, `cert-manager` internal gRPC mTLS, and **7/7 PostgreSQL RLS `strict` (DefaultDeny)**; **FreeSWITCH Call Center** adds Kamailio 5.8 SBC + `rtpengine` + stateless multi-node FreeSWITCH clustering + real-time VoiceGW / AI Voicebot / Redis distributed ACD; **AI Agent Infra** upgrades to Model Fabric + Agent Kernel v4 + RAG v2 + Workflow Canvas; and **IM Messaging** introduces WebSocket Protocol v2 + stateless HA gateways + optional Centrifugo / NATS JetStream + Sink async persistence + a multi-platform SDK Monorepo. External LLM/SMS/telephony providers remain user-configured.

## Interactive v2.5.0 Full-Stack Architecture

Explore the complete GopherForge `v2.5.0` **12 microservices + `migrator` + dual-mode `allinone-core`** topology below. Toggle between **Classic 12 Services** and **Dual-Mode `allinone-core`**, highlight security/data flows (Edge Auth & `403` Deny, East-West gRPC mTLS, 7/7 PG RLS `strict`, SBC Voice & Realtime), click any node to inspect ports, schema, RLS role, and HA details, or export as SVG.

<div class="architecture-demo">
  <iframe
    class="architecture-demo__frame"
    :src="architectureDemoUrl"
    title="GopherForge interactive system architecture"
    loading="lazy"
    sandbox="allow-scripts allow-downloads allow-popups"
    allowfullscreen
  />
  <div class="architecture-demo__actions">
    <a :href="architectureFullUrl" target="_blank" rel="noopener noreferrer">Open full screen</a>
  </div>
</div>

## v2.5.0 Platform & Horizontal Engines Topology

```mermaid
flowchart TB
  Web["Admin Console / Mobile / IM SDKs / WebPhone"]
  Traefik["Traefik Gateway (:8000 · auth-chain ForwardAuth · Rate Limit · ACME TLS)"]
  Core["7 Core Platform Services (auth / identity / system / audit / file / monitor / notify or allinone-core)"]
  AI["ai-service (Model Fabric · Agent Kernel v4 · RAG v2 · Workflow Canvas)"]
  IM["im-service (Protocol v2 · Stateless HA · Optional Centrifugo · JetStream/Sink)"]
  CC["cc-service (VoiceGW · AI Voicebot · Redis Distributed ACD · Predictive Dialer)"]
  Biz["bpm-service / ticket-service (Approval Workflows & Ticket SLA)"]
  SBC["Kamailio 5.8 Edge SBC + rtpengine + Stateless Multi-Node FreeSWITCH Cluster"]
  Data["PostgreSQL 18 (pgvector · public + 8 Schemas · 000001–000104) · Redis 8 · NATS JetStream · MinIO/S3"]

  Web -->|"HTTP / SSE / WS v2"| Traefik
  Web -.->|"SIP / WSS / WebRTC"| SBC
  Traefik --> Core
  Traefik --> AI
  Traefik --> IM
  Traefik --> CC
  Traefik --> Biz
  SBC <-->|"xml_curl / Multi-Node ESL / audio_stream"| CC
  CC <-->|"Agent SSE / KB Assist / Auto-Ticket"| AI
  CC <-->|"Omnichannel Capacity Gate & Click-to-Dial"| IM
  CC <-->|"Screen-Pop & Handoff Ticketing"| Biz
  Core --> Data
  AI --> Data
  IM --> Data
  CC --> Data
  Biz --> Data
```

## Services (12 Microservices + Standalone Migrator)

| Service | Layer | Responsibility |
|------|------|------|
| **auth** | Platform Core | Login, JWT access/refresh issuing & revocation, captcha, TOTP, Passkeys/Step-Up, PATs, OAuth2/OIDC & enterprise SSO, gateway ForwardAuth verification |
| **identity** | Platform Core | Users, roles, permissions, departments, positions, tenants & packages, data scopes, tenant isolation GORM plugin |
| **system** | Platform Core | Menus, dictionaries, notices, hot-reloadable system & tenant settings, online users, WebSocket notifications, SMS, error codes, code generator, ACME HTTP-01 edge TLS |
| **audit** | Platform Core | Login/operation/tamper-evident audit logs, security & risk events, outbound webhooks; consumes login events durably from NATS JetStream with transactional receipts |
| **file** | Platform Core | Upload/download with local / MinIO / any S3-compatible storage, chunked upload & presigned transfer |
| **monitor** | Platform Core | Server/PostgreSQL/Redis monitoring, Traefik gateway governance & alert replay, cron jobs, health checks, Prometheus metrics; holds the shared goose SQL source of truth and aggregated OpenAPI 3.1 contract |
| **notify** | Platform Core | In-console inbox, multi-channel notification templates, DND preferences, transactional outbox & alert webhook receiver |
| **migrator** | Standalone Job | Standalone database migration & rehearsal runner (`services/migrator`), serially applying all forward-only goose SQL migrations (`000001`–`000104`) from `monitor/migrations/` before services start |
| **allinone-core** (optional dual-mode) | Dual-Mode | High-density dual-mode core runner (`services/cmd/allinone`) consolidating `auth`/`identity`/`system`/`audit`/`file`/`monitor` into 2×HA zero-hop replicas with compat ports 8081–8086, gRPC 9081–9083, and Redis leader election |
| **ai** | Horizontal Engine | **AI Agent Foundation (Wave 1–4)**: Model Fabric (OpenAI Responses / Anthropic / Gemini / Rerank multi-active circuit-breaking router), Agent Kernel v4 (context engine, sub-agents, persistent memory, release channels, A2A, schema validation & OTel tracing), RAG v2 hybrid/agentic search, visual workflow canvas & direct Agent chat — see [AI Agent Infra](/en/modules/ai) |
| **bpm** | Horizontal Engine | Lightweight approval workflow engine & no-code forms — see [Workflow](/en/modules/bpm) |
| **cc** | Horizontal Engine | **FreeSWITCH Call Center Control Plane (Phase 0–4)**: Kamailio 5.8 SBC + `rtpengine` + stateless multi-node FS cluster (`mod_xml_curl` / multi-node ESL pool), per-call MOS & MinIO archival, real-time VoiceGW streaming ASR/copilot/AMD, Go+Redis distributed ACD & predictive dialer, AI Voicebot (`<50ms` barge-in & seamless handoff), multi-tenant SIP domains & atomic prepaid settlement — see [Call Center](/en/modules/cc) |
| **im** | Horizontal Engine | **Million-Scale IM Engine**: WebSocket Protocol v2 (Redis anti-replay tickets), stateless HA gateways, optional Centrifugo edge fan-out & NATS JetStream + Sink async write path, rich messages / `@`mentions / reactions / voice-video call upgrade / delivery receipts / push devices, 3-tier deployment & multi-platform IM SDK Monorepo — see [IM Messaging](/en/modules/im) |
| **ticket** | Horizontal Engine | Ticket & SLA engine (state machine, kanban, macros, business-hour SLA & reference microservice template) — see [Ticket & SLA](/en/modules/ticket) |
| **shared** | Shared Library | 55 shared packages within the same Go module (`bootstrap`, `middleware`, `dbscope`, `leader`, `grpcx`, `tlsutil`, `audittrail`, `tenant`, `metrics`, `wsticket`, etc.), not a service |

## Request path

```text
Browser / Multi-Platform SDKs
  └─▶ Traefik gateway :8000
        ├─ auth-sanitize (always strips forged X-Auth-* headers at entrypoint)
        ├─ internal-api-deny (priority 500, rejects /api/v1/*/internal/* via noop@internal)
        ├─ auth-chain (auth-verify ForwardAuth ─▶ auth verifies & injects all 6 X-Auth-* headers)
        └─ routes by PathPrefix ─▶ 12 API services (+ optional Centrifugo / AI Gateway)
                                     └─ trust gateway-injected X-Auth-* headers via
                                        shared/pkg/middleware

SIP / WebRTC Media Path (freeswitch-cc cluster mode)
  └─▶ Kamailio 5.8 Edge SBC (:5060/:5061/:7443) ◄──ng :22222──► rtpengine (DTLS-SRTP ↔ RTP)
        └─ dispatcher probing & failover ─▶ Stateless FreeSWITCH Cluster
                                               ├─ mod_xml_curl / JSON ESL ◄─► control-api (:8090)
                                               └─ mod_audio_stream (HMAC WS) ─▶ cc-service VoiceGW / VoiceBot
```

Security conventions: host ports bind loopback only, all external HTTP/WS traffic flows through Traefik, and Compose / Swarm / Helm edge gateways all enforce `internal-api-deny` (`noop@internal`) returning `403` on external `/api/v1/internal/*` and `/api/v1/{ai,bpm,notify,cc}/internal/*` probes. Cluster-mode SIP/WebRTC media terminates at Kamailio SBC + `rtpengine` with `topoh` topology hiding so FreeSWITCH nodes stay private. In classic mode all protected services (including `bpm`) attach `auth-chain` (`auth-sanitize` + `auth-verify`); in `allinone-core` mode the 6 core domains verify JWTs in-process via the 16-shard L1 cache (with Redis Pub/Sub `gak:auth:invalidate` cross-replica invalidation) and continue serving `:8082/internal/verify` for the remaining 6 independent microservices. East-west internal traffic uses `X-Internal-Token`, HMAC-SHA256 signatures (CC Webhook / `mod_audio_stream`), and native Consul-free `dns:///` gRPC hardened with `GRPC_INTERNAL_TOKEN` constant-time metadata auth (`GRPC_AUTH_REQUIRED=1`), production reflection off by default, and zero-restart mutual TLS (`tlsutil`/`grpcx` + Helm `cert-manager` `templates/grpc-mtls.yaml`).

## Data layer

- **PostgreSQL 18** (pgvector image), one shared database logically partitioned into `public` + 8 service schemas (`audit_svc`, `monitor_svc`, `ai_svc`, `bpm_svc`, `cc_svc`, `im_svc`, `ticket_svc`, `notify_svc`).
- **Single migration source of truth (`000001`–`000104`)**: all SQL migrations live under `services/monitor/migrations/` and are executed by the standalone `migrator` under a PostgreSQL advisory lock and `lock_timeout = '5s'`. Migrations `000001`–`000018` form the **frozen `v2.0.0`–`v2.2.0` release baseline** (SHA-256 locked by `scripts/release-migrations.py`), followed by forward-only incremental versions up to `000104` (covering `000093`–`000097` settlement/isolation and `v2.4.0` `000098`–`000104` CC/AI/IM upgrades — see [Database Schema](/en/reference/database) and [Database & Tenancy](/en/guide/database-tenancy)).
- **Redis 8**: rate limiting, online users, token blacklist, permission cache, single-use Step-Up verification, IM WebSocket v2 anti-replay tickets & hot message cache, plus CC distributed ACD ZSet queues, omnichannel agent state, and Lua leader leases.
- **NATS JetStream**: decouples login events from `auth` to `audit` (durable consumption with transactional receipts) and optionally powers IM's `IM_WRITE_MODE=jetstream` async write path + `im-sink` persistence (falling back automatically to direct PostgreSQL writes on disruption).
- **MinIO / S3 Object Storage**: stores `file-service` uploads and async compliant Call Center stereo recording archives (SHA-256 checksums, retention expiry, and HTTP `Range`/`206` seekable playback).

## Runtime isolation and recovery

The standalone `migrator` applies versions up to `000104`. Set `GAK_RUNTIME_ROLES=1` in the Swarm deployment environment file to provision seven unprivileged, RLS-enforced database logins after migration. Services verify the schema with `GAK_SCHEMA_MODE=verify` and forbid runtime DDL. Existing notification tables keep their location; fresh installations use `notify_svc`.

| Domain | Database & Runtime Behavior |
| --- | --- |
| **All 7/7 runtime domains (`strict` default)** | `core`, `ticket`, `bpm`, `notify`, `cc`, `im`, and `ai` run under unprivileged `NOBYPASSRLS` roles with `GAK_DB_SCOPE=strict` (`FORCE ROW LEVEL SECURITY` DefaultDeny). Unscoped queries bind `gak.scope='deny'` (0 rows / rejected writes); pre-auth lookups and background loops explicitly opt in via `dbscope.System` / `dbscope.Worker`. |
| **Full-stack 12-service HA (`2+` replicas)** | `cc-service` fans out WebSocket events across replicas via Redis Pub/Sub with anti-replay tickets, and `monitor`/`audit`/`cc`/`ticket`/`bpm` background loops run under `leader.RunSingleton` (PG advisory lock / Redis lease), unlocking `replicas: 2+` across Swarm and Helm. |
| IM knowledge search & CC copilot | `ai-service` executes tenant-scoped Hybrid RAG and keyword lookups; IM creates a knowledge gap only after both checks confirm zero matches. |

Core replicas receive traffic once dependencies and listeners are ready. Modules elect workers using PostgreSQL session locks or Redis Lua leases. The audit consumer commits each receipt and record together. Scheduled AI triggers reuse the same run after restart for a given trigger and scheduled instant.

Offsite disaster-recovery hosts can pull `age`-encrypted PostgreSQL archives and asset snapshots over SSH: each archive is verified against its decrypted SHA-256 digest before publication, while the decryption identity key is kept offline separately. Monitor retention capacity on the receiving host because source pruning does not delete offsite copies.

### Multi-host deployment and failover drills

PostgreSQL and Redis run on one host by default. See `scripts/ops/ha/README.md` in the repository for multi-host deployment steps and isolated drills (validated across full restore, PG standby promotion, Redis Sentinel, and PITR drills).

| Component | Activation and acceptance |
| --- | --- |
| PostgreSQL | Initialize a physical standby on an empty volume on another host. Pause writes, fence the old primary and check WAL replay before manual promotion. Set `GAK_DB_HOST` and `GAK_DB_PORT` for application services, migrations and role provisioning. |
| Redis | Run one data node and one Sentinel on each of three independent hosts. Applications discover the primary with a restricted account and authenticate separately to Redis. Migrate active sessions and token revocations before cutover. |
| Swarm | `swarm-ha.py` renders the core and business stacks with pinned image digests. Operators deploy after preflight confirms at least two eligible nodes, shared storage and per-node reports. Verify actual task placement and health after rollout. |
| FreeSWITCH Media Cluster | Deploy Kamailio SBC + `rtpengine` + multi-node stateless FreeSWITCH via `freeswitch-cc/docker-compose.cluster.yml` or `docker-stack.cluster.yml`, and verify drain/failover/recovery with `freeswitch-cc/scripts/cluster-drill.sh`. |

Plan redundancy separately for the gateway, messaging and object storage. Keep encrypted off-host backups because physical replication also propagates accidental deletions.

### Single-host recovery and rollout safeguards

| Operation | Tools and limitations |
| --- | --- |
| Resource usage | `scripts/ops/resource-report.py` groups samples by service. 100% CPU represents one logical core. `monitor-quota.py` previews limits for five monitoring components and can restore the recorded limits. |
| Database recovery | `scripts/ops/restore-drill.sh` restores the primary and paired call-center archives in separate containers. Any SQL error fails the drill. Point-in-time recovery requires a physical base, continuous WAL, bounded slot retention and a trusted connection. See `scripts/ops/pitr/README.md`. |
| Offsite files & messages | Reuses the database backup's `age` encryption identity to store encrypted uploads, MinIO objects, and JetStream snapshots on an offsite host. Pause writes when a cross-system consistent snapshot is required. |
| Rollback | Single-host rollouts check gateway responses before and after updates. A timeout or automatic rollback stops the next update. Preview `swarm-ha.py rollback` with both bundles and their node reports before applying a managed stack rollback. Database migrations remain in place. |

## Frontend

React 19 + TypeScript + Vite 8 + Ant Design 6, Redux Toolkit, production React Compiler optimization, Axios interceptors unwrapping the `{code, message, data}` envelope with transparent token refresh, dual dark/light themes, and 9 route-split lazy English translation bundles.

Dedicated **Frontend** documentation (stack, directory layout, request layer, routing & permissions, page conventions, state & theme, demo mode) lives under the [Frontend](/en/frontend/overview) section of the nav. **Read [Page Development](/en/frontend/page-dev) before writing a new page** — the shared list-page trio and component conventions will save you rework.

## Observability (Opt-In)

Prometheus metrics and Grafana dashboards live under `platform/deploy/` (covering gateway, host/DB/Redis, FreeSWITCH MOS/VoiceGW/ACD/Voicebot/Cluster, and IM real-time SLO alerts); OpenTelemetry + Jaeger tracing toggles via environment variables. Every service exposes `/api/v1/health/live` and `/ready`.

## CI gates

Per-service `go test` + `go vet` + zero-lint gates, frontend lint/build/audit, plus three distinctive gates: **OpenAPI contract drift detection** (697 paths / 864 operations / 1,452 schemas), **migration rehearsal** (`000001`–`000104` on a clean database plus frozen `000001`–`000018` SHA-256 baseline check), and full-stack **API smoke + end-to-end UI regression**.

<style scoped>
.architecture-demo {
  margin: 24px 0 40px;
  overflow: hidden;
  border: 1px solid var(--vp-c-divider);
  border-radius: 16px;
  background: var(--vp-c-bg-soft);
  box-shadow: var(--gf-shadow), inset 0 1px 0 rgba(255, 255, 255, 0.06);
}

.architecture-demo__frame {
  display: block;
  width: 100%;
  height: min(74vh, 760px);
  min-height: 620px;
  border: 0;
  color-scheme: light dark;
}

.architecture-demo__actions {
  display: flex;
  justify-content: flex-end;
  padding: 10px 14px;
  border-top: 1px solid var(--vp-c-divider);
}

.architecture-demo__actions a {
  color: var(--vp-c-brand-1);
  font-size: 14px;
  font-weight: 600;
  text-decoration: none;
}

.architecture-demo__actions a:hover {
  color: var(--vp-c-brand-2);
}

@media (max-width: 639px) {
  .architecture-demo {
    margin-right: -20px;
    margin-left: -20px;
    border-right: 0;
    border-left: 0;
    border-radius: 0;
  }

  .architecture-demo__frame {
    height: 540px;
    min-height: 540px;
  }
}
</style>
