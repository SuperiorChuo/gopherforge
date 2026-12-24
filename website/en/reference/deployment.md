---
title: Production Deployment & HA Operations
description: Production deployment topologies (Compose, Dual-Mode Swarm, Multi-Node HA), zero-downtime rolling and resource tuning, hot-update and rollback SOPs, HA/DR drills, and observability hardening for GopherForge.
---

# Production Deployment & HA Operations

This handbook covers production deployment and day-2 operations for **12 API microservices** (7 platform core + 5 horizontal engines), the standalone `migrator`, the AI worker embedded inside `ai-service`, the React console, and the optional **dual-mode high-density core (`allinone-core`)**. Start the FreeSWITCH media stack (`freeswitch-cc/`) separately. See the [v2.5.0 release notes](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.5.0), the repository [complete deployment guide](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/deployment.md), and the official Kubernetes Helm Chart ([platform/deploy/helm/go-admin-kit/](https://github.com/SuperiorChuo/gopherforge/tree/main/platform/deploy/helm/go-admin-kit) / [K8s guide](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/deploy-k8s.md)) for commit hashes, Helm mTLS values, and Nginx/HTTPS examples.

## Prerequisites

- **Host & Runtime**: Linux, Docker Engine **24+**, Compose v2. Start capacity planning around 4–8 vCPU / 8–16 GB RAM, then load-test your actual workload (see [Benchmarks & SLO Baseline](/en/reference/benchmarks)).
- **Secrets & Environment**: Copy `microservices/.env.example` to `microservices/.env` (`chmod 600`), set `APP_ENV=production`, generate a strong `JWT_SECRET` (≥ 32 random chars, e.g. `openssl rand -base64 48`), and assign unique credentials for PostgreSQL, Redis, internal service tokens, and MinIO/Grafana when enabled. Never ship example passwords.
- **Networking & TLS**: Keep `SERVICES_BIND_IP=127.0.0.1` so backend services, databases, and observability UIs are never exposed publicly. Terminate HTTPS at an upstream proxy in front of Traefik, or issue ACME HTTP-01 certificates via `system-service` (`/.well-known/acme-challenge`) hot-reloaded into Traefik `:443`.
- **Integrations & First Login**: Configure your own AI, SMS, and telephony provider credentials; included source code does not activate external links. Change the initial `admin` / `admin123` password immediately.

## Deployment Topologies Comparison

The release workflow builds **15 unique multi-architecture main-application images** (`linux/amd64,linux/arm64` — dual-architecture builds started with **v0.3.0**, though always verify the manifests and public commit SHA for each release): 12 API services + standalone `migrate` (`services/migrator`) + `frontend` (**14 Compose core images**) + the dual-mode `allinone` image.

| Topology | Orchestration / Tooling | Image & Service Footprint | Best For | Operational Traits |
|---|---|---|---|---|
| **Single-Host Docker Compose** | `microservices/docker-compose.yml` + `docker-compose.infra.yml` | **14 main-app images** (12 API + `migrate` + `frontend`) + separate infra stack | Staging, evaluation, straightforward single-node deploys | App stack `down/up/rebuild` never touches stateful infra containers; both stacks share `go-admin-kit-net` (`172.28.0.0/16`) |
| **Dual-Mode Docker Swarm (Recommended)** | `microservices/docker-stack.allinone.yml` + `docker-stack.yml` | Uses the **15 GHCR release images** (incl. `allinone`); `gak-core_allinone-core` (2 replicas) + 7 `gak_*` services | **8–16 GB RAM production hosts** needing zero-downtime rollouts | Consolidates 6 core domains into 2 HA replicas: core containers `10 → 2` (**-80%**), core RSS ~38 MiB (**-65%**) |
| **Kubernetes Helm (Enterprise Cloud-Native)** | `platform/deploy/helm/go-admin-kit/` + `values-prod.yaml` | Dual-mode `allinone` or `microservices` with `2+` HA replicas, PDB/HPA, NetworkPolicy & `cert-manager` gRPC mTLS | **Production K8s clusters** needing strict tenancy & zero-trust encryption | One-click `GRPC_TLS_REQUIRED=1` + `GRPC_AUTH_REQUIRED=1`, edge `internal-api-deny`, and 7/7 RLS `strict` |
| **Multi-Node HA Swarm** | `scripts/ops/ha/swarm-ha.py` | Digest-pinned private registry dual-stack bundle (`gak-core.json` + `gak.json`) | ≥ 2 `gak.app=ha` nodes for host-level fault tolerance | Shared RW mounts (NFS/CephFS/GlusterFS), per-node evidence & preflight gates, transactional dual-stack rollback; blocks single-host scripts |

### Single-Host Docker Compose Quick Start

```bash
# Option A: Build from source (creates network -> starts infra -> launches app with compose-fallback)
git clone --branch v2.5.0 https://github.com/SuperiorChuo/gopherforge.git /opt/gopherforge
cd /opt/gopherforge
cp microservices/.env.example microservices/.env && chmod 600 microservices/.env
# Edit production security settings first
make compose-up

# Option B: Pull published GHCR multi-arch images (pin IMAGE_TAG, skip local builds)
cd /opt/gopherforge/microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.5.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
```

## Dual-mode high-density deployment (Swarm `allinone-core`)

For production Docker Swarm hosts, deploy `microservices/docker-stack.allinone.yml` to consolidate the 6 high-frequency core domains (`auth`, `identity`, `system`, `audit`, `file`, `monitor`) into 2 HA `gak-core_allinone-core` replicas alongside the 7 full-HA `2`-replica `gak_*` services from `docker-stack.yml` (`ai`, `im`, `cc`, `ticket`, `notify`, `bpm`, and `frontend` — all unlocked for multi-replica HA via Redis Pub/Sub fanout and `leader.RunSingleton`):

- **Zero-Hop In-Process Auth**: Traefik routes core domains directly to `allinone-core:8080`, where a 16-shard in-process L1 auth cache (invalidated across replicas over Redis Pub/Sub `gak:auth:invalidate`) verifies tokens in memory without external `ForwardAuth` HTTP sub-requests.
- **100% Standalone Service Compatibility**: `allinone-core` advertises network aliases `go-admin-kit-{allinone,auth,identity,system,audit,file,monitor}`, compatibility HTTP listeners `8081`–`8086` (including `:8082/internal/verify`), and internal gRPC listeners `9081`–`9083` over Consul-free `dns:///` (`CONSUL_ADDR=disabled`). A Redis distributed leader lease (`gak:allinone:workers:leader`) keeps singleton workers (NATS audit consumer, outbox, webhooks, EdgeCert, alerts, jobs) running on one replica only.
- **Lossless Return to Split Core**: Return to 6 standalone core services anytime via `ALLOW_LEGACY_CORE_COEXIST=1`.

```bash
cd /opt/gopherforge/microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.5.0

# 1) Deploy 2x HA dual-mode core stack (stack name: gak-core)
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core

# 2) Optional lossless switch back to 6 standalone core services:
ALLOW_LEGACY_CORE_COEXIST=1 bash ../scripts/swarm-redeploy.sh \
  auth-service identity-service system-service audit-service file-service monitor-service \
  && docker stack rm gak-core
```

### Multi-Node HA Swarm Release Pipeline

Multi-node deployments are managed by `scripts/ops/ha/swarm-ha.py`, requiring at least two Ready/Active Linux nodes labeled `gak.app=ha`, private registry digest pins (`@sha256:...`), and consistent absolute shared RW mount paths (`core_uploads`, `im_uploads`, `edge_cert`):

```bash
umask 077
tool=scripts/ops/ha/swarm-ha.py
release=/srv/gak-release/release-01

# 1) Render digest-pinned dual-stack manifests (0600 permissions, preserves $ escapes)
python3 "$tool" render --plan /srv/gak-release/source.json \
  --env-file /srv/gak-release/production.env --out "$release"

# 2) Collect local node evidence on each candidate node (digests, mounts, TCP probes)
python3 /srv/gak-release/swarm-ha.py node-check \
  --plan /srv/gak-release/plan.json --out "/srv/gak-release/$(hostname)-before.json"

# 3) Run manager preflight gate, deploy both stacks, and verify live replicas & gateway
python3 "$tool" preflight --plan "$release/plan.json" --nodes /srv/gak-release/before
docker stack deploy --detach=false --resolve-image never --with-registry-auth -c "$release/gak-core.json" gak-core
docker stack deploy --detach=false --resolve-image never --with-registry-auth -c "$release/gak.json" gak
python3 "$tool" verify --plan "$release/plan.json" --nodes /srv/gak-release/after \
  --gateway-url https://admin.example.org

# 4) Protected dual-stack rollback (preview first, then apply with journal lock)
python3 "$tool" rollback --current /srv/gak-release/release-02/plan.json \
  --current-nodes /srv/gak-release/check-current \
  --plan "$release/plan.json" --nodes /srv/gak-release/check-good \
  --gateway-url https://admin.example.org --apply --journal /srv/gak-release/rollback.json
```

::: warning Multi-Node Lock Safety
Services deployed by `swarm-ha.py` carry the `gak.ha.release` label. Both `scripts/swarm-redeploy.sh` and `scripts/ops/rollback.sh` inspect this label before taking action and refuse to run, preventing single-host `:latest` commands from wiping digest pins, shared mounts, or placement constraints.
:::

## Zero-Downtime Rolling & Resource Tuning

| Area | Setting / Mechanism | Production Value & Rationale |
|---|---|---|
| **Rolling & Drain** | `order` / `parallelism` / `delay` / `failure_action` | `start-first`, `parallelism: 1`, `delay: 3s`, `failure_action: rollback`; paired with `stop_grace_period: 25s` (`15s` for `frontend`) and `SHUTDOWN_DRAIN_SECONDS=5` so in-flight requests drain before termination |
| **Active Probing** | Traefik LB Healthcheck | `allinone-core` probed every `1s` on `/internal/lb-health` (`monitor: 45s`); standalone services probed every `2s` on `/api/v1/health/live` (`monitor: 5s`), achieving zero-502 rollouts |
| **Go Runtime & Caps** | `GOMAXPROCS` / `GOMEMLIMIT` / Limits | `allinone-core`: `GOMAXPROCS=4`, `GOMEMLIMIT=512MiB` (`4.0 CPU / 576M` limit); standalone services: `GOMAXPROCS=2`, `GOMEMLIMIT=230MiB` (`2.0 CPU / 256M` limit), with `LOG_FILE_ENABLED=false` and Docker `json-file` rotation |
| **DB Pool Headroom** | `DB_MAX_OPEN_CONNS` vs `max_connections` | PostgreSQL 18 runs with `max_connections=300` (`shared_buffers=1GB`, `effective_cache_size=3GB`); `allinone-core` sets `DB_MAX_OPEN_CONNS=25` (`DB_MAX_IDLE_CONNS=12`, `REDIS_POOL_SIZE=64`), preserving headroom for standalone services, `migrator`, `psql`, and exporters |
| **Redis Memory Guard** | `--maxmemory` / `--maxmemory-policy` | `512mb` with **`noeviction`** (never `volatile-lru` — prevents evicting JWT revocation blacklists, one-shot WS tickets, or rate-limit keys under memory pressure); AOF enabled with default RDB disabled (`--save ""`) to avoid `BGSAVE` fork memory spikes |
| **Migration Locking** | `migrator` advisory lock + timeout | Holds a dedicated session lock (`pg_advisory_lock(hashtext('gopherforge_schema_migrations'))`) to serialize concurrent runs, plus `SET lock_timeout = '5s'` and `connect_timeout=10` so DDL never stalls production queries |
| **Least-Privilege DB Roles** | `GAK_RUNTIME_ROLES=1` | Paired with `GAK_SCHEMA_MODE=verify`, `scripts/ops/provision-db-roles.py` reconciles **7 restricted non-superuser login roles** (`gak_rt_core`, `ai`, `im`, `cc`, `bpm`, `ticket`, `notify`), defaulting **all 7/7 runtime domains to `strict` (DefaultDeny)** tenant isolation (uses `--via-compose` via `docker-compose.role-client.yml` for external PG writers) |

## Hot Update, Verification & Rollback SOP

Standard single-host Swarm releases follow a four-step loop: pre-deploy snapshot → fast build & rolling update → automated digest verification → instant rollback if needed.

```bash
# 1) Snapshot running Swarm images to :prev on the target host (inside microservices/)
../scripts/ops/rollback.sh snapshot

# 2) Fast-path deploy: local Go cross-compile (linux/amd64) or frontend build -> sync -> Swarm rollout
./scripts/fast-deploy.sh allinone-core
./scripts/fast-deploy.sh frontend ai-service

# 3) Or run container-native builds and explicit stack sync on the target host
bash scripts/swarm-redeploy.sh frontend                  # Scoped rollout without touching other services
bash scripts/swarm-redeploy.sh --sync-all allinone-core  # Propagate .env updates across the whole stack
bash scripts/swarm-redeploy.sh --repair-gateway allinone-core  # Bypass failed pre-rollout ingress probe when repairing gateway

# 4) Two-phase pre-validated rollback (supports --dry-run, :prev, or pinned version tags)
../scripts/ops/rollback.sh rollback --dry-run allinone-core cc-service
../scripts/ops/rollback.sh rollback allinone-core cc-service
../scripts/ops/rollback.sh rollback --tag v2.2.0 --pull allinone-core
```

- **Automated Verification & Audit Trail**: `swarm-redeploy.sh` runs `swarm-ha.py probe` before and after rollouts (bounded by `GAK_ROLLOUT_TIMEOUT`, default `900s`), then executes `scripts/verify-deployment.py` to confirm `BUILD_INFO.json` (`source_sha256`), live `/version.json` on gateway and frontend ports, and exact image digests across every running Swarm replica before appending to `deploy-log.jsonl`.
- **Rollback Boundary**: Rolling back container images is **not** a database schema rollback. Starting with `v2.0.0`, migrations use 4 clean baseline SQL files (`000001`–`000004`) followed by forward-only increments (reaching `000104` in `v2.4.0`). When an older image is incompatible with new schema changes, restore a rehearsed matching database backup and application release together (see [Upgrades](/en/reference/upgrade)).

## High Availability, Backup & Disaster Recovery

### Backup & Offsite Encrypted Pull Pipeline

1. **Daily Logical Backups (`scripts/ops/pg-backup.sh`)**: Runs `pg_dumpall` for `go-admin-kit-postgres` (`main`, required) and `fscc-postgres` (`fscc`, optional), validates `PIPESTATUS`, `gzip -t`, and uncompressed byte minimums (`MIN_UNCOMPRESSED_BYTES`), writes atomically, and **only prunes archives older than `RETAIN_DAYS` (default 7) when the entire run succeeds** so failed backups never erase healthy history. Supports `BACKUP_STAMP` release snapshots and optional `OFFSITE_RSYNC_TARGET`.
2. **Isolated Restore Drills (`scripts/ops/restore-drill.sh` / `restore-verify.py`)**: Boots ephemeral `--network=none` PostgreSQL containers to restore either the latest scheduled dump or an explicit tagged snapshot (`--stamp pre-v2.3.0-...`), asserting zero SQL errors, `goose_db_version`, schema/table counts, and seed/business row checks before removing all scratch resources.
3. **Offsite Encrypted Backup Pull (Full Media Coverage)**:
   - **Database Dumps (`scripts/ops/pg-pull.py`)**: Pulls completed dumps over strict-host-key SSH directly into `age` encryption, binding the source SHA-256 into the ciphertext filename and decrypt-verifying the complete stream on the offsite receiver.
   - **PITR Physical Archives (`scripts/ops/pitr/age-pull.sh`)**: Pulls self-contained base backups plus sealed WAL tar streams into `.tar.age` ciphertext, authenticating `cluster`, `backup_manifest`, `base.tar`, `pg_wal.tar`, and sealed WAL segments.
   - **Uploads, MinIO & NATS JetStream (`scripts/ops/assets/assets.py`, `pull.py`, `minio.go`)**: Captures local upload volumes (`core` + `im`), non-versioned MinIO buckets/objects, and JetStream streams/consumers as offsite encrypted archives, with `--drill` isolated replay verifying object digests and stream sequences.

### Opt-In HA & PITR Components

- **PostgreSQL 18 / pgvector Streaming Standby & Fenced Promotion (`scripts/ops/ha/pg-standby.sh`, `pg-docker-drill.sh`)**: Provides `init` (`pg_basebackup` + `pg_verifybackup` + `max_connections=300` parity), `status`, `source-position`, and controlled `promote`. Refuses promotion if cluster system ID, timeline, replay LSN, old-primary unreachability, or operator fencing evidence fails validation.
- **PostgreSQL PITR (`scripts/ops/pitr/pitr.sh`, `retention.py`, `docker-drill.sh`)**: Uses a bounded physical replication slot (rejects unlimited `max_slot_wal_keep_size=-1`) with `pg_receivewal --synchronous`. Restores to microsecond UTC boundaries in an isolated empty volume, leaving the instance `paused` and read-only for verification; retention pruning requires a recorded read-only restore receipt.
- **Redis 8 Sentinel HA (`scripts/ops/ha/redis-ha.py`)**: Offers `render` (1 primary + 2 replicas + 3 Sentinels, `min-replicas-to-write 1`, separate credentials for data, Sentinel admin, and restricted `gak-discovery` user) and isolated `drill`. Swarm apps opt in via `docker-stack.sentinel.yml` and `docker-stack.allinone.sentinel.yml`.

### Field-Tested Drill Timings & RTO Summary

Measured in [docs/ha-drill-report.md](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/ha-drill-report.md) (`v2.3.0`, shared multi-project Linux Docker host, `--pull=never`, isolated `--network=none`/`--internal`, **0 leftover containers/networks/volumes**):

| Drill | Entry Script | Measured Duration / RTO | RPO Semantics | Key Verification Outcome |
|---|---|---|---|---|
| **Full Backup Restore** | `scripts/ops/restore-drill.sh` | **`93.9s`** (`main` 16.00 MiB + `fscc` 13.52 KiB) | Point-of-backup snapshot (daily cron + tagged pre-release) | `main` 30/30 + `fscc` 10/10 checks PASS; 0 SQL errors; `goose_db_version=97` |
| **PG Streaming Standby & Promote** | `scripts/ops/ha/pg-docker-drill.sh` | **`178.0s`** (full build, `pg_verifybackup`, 4 fencing guards & `pg_promote`) | Controlled switchover **`0 B`** (zero replay lag) | `streaming` confirmed, read-only enforced, 3 bad-promote guards blocked, vector write verified |
| **Redis Sentinel Failover** | `scripts/ops/ha/redis-ha.py drill` | Host failure **`8.7s`** (`36.2s` total); process failure **`71.6s`** (`99.0s` total) | Async replication (`min-replicas-to-write 1`, 0 loss on synced replicas) | Surviving quorum elected primary, old key intact, new write replicated, `gak-discovery` admin denied |
| **PG Point-in-Time Recovery (PITR)** | `scripts/ops/pitr/docker-drill.sh` | **`88.1s`** (base, WAL seal, export/import & target recovery) | Microsecond UTC commit boundary within sealed WAL | Excluded post-incident commit, `vector` intact, `paused` + read-only + `max_connections=300` |

## Observability Stack, Edge TLS & Security Checklist

```bash
# Start full metrics, logging & tracing stack (Prometheus, Alertmanager, Node Exporter, Loki, Promtail, Grafana, OTel, Jaeger)
docker compose --profile compose-fallback --profile monitoring up -d

# Optional MinIO object storage in the separate infra stack (built per arch with SHA-256 verification for server & mc)
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml --profile storage up -d
```

- **Prometheus (`v3.16.0`, 7d / 8GB retention)**: Ships **31 rules** (15 alerting + 16 recording across `platform/deploy/prometheus/rules/alerts.yml` and `rules/profiles/allinone-fscc.yml`) and 3 config profiles selectable via `PROMETHEUS_CONFIG_FILE`: `prometheus.yml` (Compose), `prometheus.swarm.yml` (DNS SD scraping `tasks.gak-core_allinone-core:8080` and standalone Swarm tasks), and `prometheus.allinone-fscc.yml` (adds FreeSWITCH ESL & replica inventory checks). `postgres-exporter` disables heavy per-table scan collectors and `redis-exporter` disables `LATENCY HISTOGRAM` and `CONFIG GET` to avoid load spikes.
- **Logging & Hardened Tracing**: Promtail (`3.6.11`) ships all container `stdout` to Loki (`3.7.11`, 7-day retention). OTel Collector (`0.166.0`) runs `memory_limiter` (256 MiB) + `batch` → `otlp/jaeger` only (**no `debug` exporter**, preventing log floods and payload leakage). Jaeger v2 (`2.23.0`) binds strictly to loopback (`127.0.0.1:16686`) and is **never routed via Traefik `/jaeger`** because `auth-chain` permits anonymous pass-through.
- **Traefik Edge TLS & Security Headers**: Traefik `v3.8.1` attaches `auth-sanitize` → per-IP rate limit (100 req/s avg, burst 200) → security headers (CSP, `nosniff`, `SAMEORIGIN`, `Referrer-Policy`) → gzip compression on both `:80` and `:443`. `system-service` / `allinone-core` is the sole ACME HTTP-01 owner, writing certs atomically to `/var/lib/go-admin-kit/edgecert/traefik-dynamic` for live Traefik reload. Enable `GATEWAY_HSTS_SECONDS=31536000` and `GATEWAY_HTTPS_REDIRECT_SCHEME=https` only after trusted certificates are active.

### Production Security & Go-Live Checklist

- [ ] Rotate the default `admin` / `admin123` password, configure strong random `JWT_SECRET`, `AUTH_SECRET_ENCRYPTION_KEY`, `ENCRYPTION_KEY`, `GRPC_INTERNAL_TOKEN` (with `GRPC_AUTH_REQUIRED=1`, plus `cert-manager` mTLS on Kubernetes), and create Swarm secrets (`go-admin-kit-edge-cert-encryption-key`, `go-admin-kit-webhook-encryption-key`).
- [ ] Restrict `CORS_ALLOW_ORIGINS` to real HTTPS origins, confirm edge `internal-api-deny` returns `403` on `/api/v1/ai/internal/health`, keep all admin/datastore ports (Traefik `:8090`, Prometheus `:9090`, Alertmanager `:9093`, Grafana `:3003`, Jaeger `:16686`, PG/Redis/NATS/MinIO) on `127.0.0.1` or private networks, and disable Grafana anonymous Viewer before exposing it outside trusted networks.
- [ ] Confirm `GAK_RUNTIME_ROLES=1` with 7/7 `*_DB_SCOPE=strict`, schedule daily backups (`scripts/ops/install-ops-cron.sh`) plus offsite encrypted pull jobs, and complete at least one isolated `restore-drill.sh` rehearsal before go-live.
- [ ] Validate readiness and SLOs end to end (`curl --fail http://127.0.0.1:8000/api/v1/health/ready` and `BASE_URL=http://127.0.0.1:8000 bash scripts/slo-probe.sh`), verifying APIs, AI worker, console UI, metrics scraping, and any external providers.

Further reading: [Kubernetes & Helm](/en/reference/kubernetes) · [Upgrades](/en/reference/upgrade) · [Benchmarks & SLO Baseline](/en/reference/benchmarks) · [Observability](/en/modules/observability) · [Release Validation](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/release-validation.md).
