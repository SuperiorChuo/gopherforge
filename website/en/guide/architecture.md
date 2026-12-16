---
aside: false
description: Overview of GopherForge's 12 API services (7 platform core + 5 horizontal engines), standalone migrator, shared bootstrap/auth middleware, and gateway ForwardAuth.
---

<script setup lang="ts">
import { computed } from 'vue'
import { useData, withBase } from 'vitepress'

const { isDark } = useData()
const baseArchitectureUrl = withBase('/architecture/gopherforge-system-architecture.html')
const architectureDemoUrl = computed(
  () => `${baseArchitectureUrl}?theme=${isDark.value ? 'dark' : 'light'}&embed=1`,
)
const architectureFullUrl = computed(
  () => `${baseArchitectureUrl}?theme=${isDark.value ? 'dark' : 'light'}`,
)
</script>

# Architecture

GopherForge v2.0.0 splits its backend cleanly into **12 domain microservices** (7 core platform services + 5 horizontal infrastructure engines) with an AI worker embedded in `ai-service`, a standalone `migrator` runner for database migrations and rehearsals, and `shared` packages (unified `bootstrap`, `middleware`, 16-shard L1 auth cache, and Consul-free `dns:///` gRPC discovery). An optional **dual-mode modular monolith (`cmd/allinone`)** consolidates the 6 high-frequency core domains (`auth`, `identity`, `system`, `audit`, `file`, `monitor`) into 2 HA replicas while preserving strict module boundaries and full compatibility with the remaining 6 independent microservices. The FreeSWITCH media stack (`freeswitch-cc/`) runs separately; external LLM/SMS/telephony providers are user-configured.

## Interactive platform subset

This diagram shows the seven foundation services; the table below defines the complete 12-service v2.0.0 scope.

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

## Services (12 Microservices + Standalone Migrator)

| Service | Layer | Responsibility |
|------|------|------|
| **auth** | Platform Core | Login, JWT access/refresh issuing & revocation, captcha, TOTP, OAuth2/OIDC, gateway ForwardAuth verification |
| **identity** | Platform Core | Users, roles, permissions, departments, positions, tenants & packages, data scopes, tenant isolation GORM plugin |
| **system** | Platform Core | Menus, dictionaries, notices, hot-reloadable system & tenant settings, online users, WebSocket notifications, SMS, error codes, code generator, ACME HTTP-01 edge TLS |
| **audit** | Platform Core | Login/operation/audit logs, security & risk events, outbound webhooks; consumes login events from NATS durably |
| **file** | Platform Core | Upload/download with local / MinIO / any S3-compatible storage |
| **monitor** | Platform Core | Server/PostgreSQL/Redis monitoring, Traefik gateway governance & alert replay, cron jobs, health checks, Prometheus metrics; holds the shared goose SQL source of truth and gateway fallback route |
| **notify** | Platform Core | In-console inbox, multi-channel notification templates, delivery logs & alert webhook receiver |
| **migrator** | Standalone Job | Standalone database migration & rehearsal runner (`services/migrator`), executing the 4-file v2.0.0 clean baseline goose SQL from `monitor/migrations/` before services start |
| **allinone-core** (optional dual-mode) | Dual-Mode | High-density dual-mode core runner (`services/cmd/allinone`) consolidating `auth`/`identity`/`system`/`audit`/`file`/`monitor` into 2×HA zero-hop replicas with compat ports 8081–8086, gRPC 9081–9083, and Redis leader election |
| **ai** | Horizontal Engine | AI Agent Infra: AES-GCM multi-model hot-switching, usage & quotas, pgvector Hybrid RAG, Agent Kernel with embedded worker |
| **bpm** | Horizontal Engine | Lightweight approval workflow engine & no-code forms — see [Workflow](/en/modules/bpm) |
| **cc** | Horizontal Engine | FreeSWITCH call-center control plane: agents, skill groups, IVR/queues, CDRs, billing reports, local contacts & speech configuration |
| **im** | Horizontal Engine | Real-time WebSocket messaging, visitor widget, agent desk, queue routing, KB feedback & ticket handoff |
| **ticket** | Horizontal Engine | Ticket & SLA engine (event stream, transitions, and reference microservice template) |
| **shared** | Shared Library | Shared packages within the same Go module (`bootstrap`, `middleware`, `audittrail`, `tenant`, `metrics`, etc.), not a service |

## Request path

```
Browser
  └─▶ Traefik gateway :8000
        ├─ auth-sanitize (always strips forged X-Auth-* headers at entrypoint)
        ├─ auth-chain (auth-verify ForwardAuth ─▶ auth verifies & injects X-Auth-* headers)
        └─ routes by PathPrefix ─▶ 12 API services
                                     └─ trust gateway-injected X-Auth-* headers via
                                        shared/pkg/middleware
```

Security conventions: host ports bind loopback only, all external traffic goes through the gateway; in classic mode all protected services (including `bpm`) attach `auth-chain` (`auth-sanitize` + `auth-verify`), while in `allinone-core` mode the 6 core domains verify JWTs in-process via the 16-shard L1 cache (with Redis Pub/Sub `gak:auth:invalidate` cross-replica invalidation) and continue serving `:8082/internal/verify` for the remaining 6 independent microservices; internal service-to-service calls use `X-Internal-Token` and native Consul-free `dns:///` gRPC discovery.

## Data layer

- **PostgreSQL 18** (pgvector image), one shared database logically partitioned into `public` + 8 service schemas (`audit_svc`, `monitor_svc`, `ai_svc`, `bpm_svc`, `cc_svc`, `im_svc`, `ticket_svc`, `notify_svc`).
- **Single migration source of truth**: v2.0.0 resets to 4 clean baseline goose SQL files under `services/monitor/migrations/` (`000001`–`000004`), executed by the standalone `migrator` (`migrate` container); horizontal engines scope their self-managed tables into their dedicated schema via `DB_SEARCH_PATH`.
- **Redis 8**: rate limiting, online users, token blacklist, permission cache.
- **NATS JetStream**: decouples login events from auth to audit (durable consumption).

## Runtime isolation and recovery

The standalone migrator applies versions 94–96. Set `GAK_RUNTIME_ROLES=1` in the Swarm deployment environment file to provision seven database logins after migration. Services verify the schema with `GAK_SCHEMA_MODE=verify`. Existing notification tables keep their location. Fresh installations use `notify_svc`.

| Domain | Database behavior |
| --- | --- |
| Ticket and BPM | Strict mode requires a tenant. Background scans explicitly request worker access. |
| Core, AI, CC, IM and notifications | Mixed mode protects calls with a tenant, including raw SQL. Legacy calls without context retain worker access within their grants. |
| IM knowledge search | The AI service handles both vector and keyword search within one tenant and collection. Only two confirmed empty results create a knowledge gap. |

Core replicas receive traffic once dependencies and listeners are ready. Each module elects a worker using a PostgreSQL session lock. The audit consumer commits each receipt and record together. Scheduled AI triggers reuse the same run after restart for a given trigger and scheduled instant.

On macOS, run `scripts/ops/install-pg-pull-macos.sh user@host` with Go and verified SSH access. The user agent writes encrypted archives under `~/Library/Application Support/GoAdminKit/pg-pull/archives` after verifying the decrypted SHA-256 digest. Protect a separate offline copy of `~/.config/gak-backup/identity.agekey`. Monitor available space because source retention never deletes local copies.

### Multi-host deployment and failover drills

PostgreSQL and Redis run on one host by default. See `scripts/ops/ha/README.md` in the repository for the deployment steps and isolated drills. The drills use temporary data on separate networks. Recovery time after a physical host failure requires a multi-host test.

| Component | Activation and acceptance |
| --- | --- |
| PostgreSQL | Initialize a physical standby on an empty volume on another host. Pause writes, fence the old primary and check WAL replay before manual promotion. Set `GAK_DB_HOST` and `GAK_DB_PORT` for application services, migrations and role provisioning. |
| Redis | Run one data node and one Sentinel on each of three independent hosts. Applications discover the primary with a restricted account and authenticate separately to Redis. Migrate active sessions and token revocations before cutover. |
| Swarm | `swarm-ha.py` renders the core and business stacks with pinned image digests. Operators deploy after preflight confirms at least two eligible nodes, shared storage and per-node reports. Verify actual task placement and health after rollout. |

Plan redundancy separately for the gateway, messaging and object storage. Keep encrypted off-host backups because physical replication also propagates accidental deletions.

### Single-host recovery and rollout safeguards

| Operation | Tools and limitations |
| --- | --- |
| Resource usage | `scripts/ops/resource-report.py` groups samples by service. 100% CPU represents one logical core. `monitor-quota.py` previews limits for five monitoring components and can restore the recorded limits. |
| Database recovery | `scripts/ops/restore-drill.sh` restores the primary and paired call-center archives in separate containers. Any SQL error fails the drill. Point-in-time recovery requires a physical base, continuous WAL, bounded slot retention and a trusted connection. See `scripts/ops/pitr/README.md`. |
| Files and messages | `scripts/ops/assets/install-macos.sh` reuses the database backup's age identity. It stores encrypted uploads, MinIO objects and JetStream snapshots in the Mac user's private directory. Pause writes for a consistent snapshot across systems. |
| Rollback | Single-host rollouts check gateway responses before and after updates. A timeout or automatic rollback stops the next update. Preview `swarm-ha.py rollback` with both bundles and their node reports before applying a managed stack rollback. Database migrations remain in place. |

## Frontend

React 19 + TypeScript + Vite 8 + Ant Design 6, Redux Toolkit, Axios interceptors unwrapping the `{code, message, data}` envelope with transparent token refresh. Dual dark/light themes.

Dedicated **Frontend** documentation (stack, directory layout, request layer, routing & permissions, page conventions, state & theme, demo mode) lives under the [Frontend](/en/frontend/overview) section of the nav. **Read [Page Development](/en/frontend/page-dev) before writing a new page** — the shared list-page trio and component conventions will save you rework.

## CI gates

Per-service `go test` + `go vet`, frontend lint/build/audit, plus three distinctive gates: **OpenAPI contract drift detection**, **migration rehearsal** on a clean database, and a full-stack **smoke + Playwright E2E** job.

<style scoped>
.architecture-demo {
  margin: 24px 0 40px;
  overflow: hidden;
  border: 1px solid var(--gf-glass-border);
  border-radius: 16px;
  background: var(--vp-c-bg-soft);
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
