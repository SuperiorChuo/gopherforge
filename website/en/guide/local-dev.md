---
title: Local Development & Debugging
description: Set up Go 1.27+, Node 20+, and Docker Engine 24+, start only the infra stack, debug backends via cmd/allinone or individual services alongside Vite HMR, and integrate freeswitch-cc locally.
---

# Local Development & Debugging

This guide is for backend and full-stack engineers writing code, running tests, and hot-reloading GopherForge locally. GopherForge separates **stateful infrastructure** (`microservices/docker-compose.infra.yml`: PostgreSQL 18 + pgvector, Redis 8, NATS JetStream, MinIO) from **stateless applications**, letting you switch freely between the single-process `cmd/allinone` core binary, individual domain microservices, or the full Docker Compose stack.

## 1. Prerequisites & Repository Bootstrap

| Tool | Minimum / Recommended | Purpose |
|------|-----------------------|---------|
| **Go** | `1.27.5+` | Build and test the unified `microservices/services` module and `tools/dbdoc` |
| **Node.js / npm** | `20.19+` / `22.12+` (**24** recommended) | React 19 console dev server, OpenAPI TS generation, and contract tests |
| **Docker Engine & Compose v2** | Docker Engine **24+** | Run stateful infra containers and Traefik gateway (Docker Desktop on macOS / Windows) |
| **GNU Make** | 3.81+ | Unified targets in the root `Makefile` and `microservices/Makefile` |
| **Air** (optional) | Latest | Live reload for `cmd/allinone` using `microservices/services/.air.toml` |
| **golangci-lint** (optional) | `v2.14.0` | Local static analysis matching CI |

After cloning, run the one-time bootstrap at the repository root:

```bash
# Install managed git hooks (core.hooksPath=scripts/git-hooks) and copy root .env
make setup

# Copy the microservices environment template
cp -n microservices/.env.example microservices/.env
```

### Key `.env` Variables (`microservices/.env`)

| Variable | Default | Purpose |
|----------|---------|---------|
| `APP_ENV` | `development` | Setting `production` enforces strict secret & config checks (`shared/pkg/secretstrength`) |
| `COMPOSE_PROFILES` | `compose-fallback` | Gates application services in single-host Compose so they never collide with Swarm replicas |
| `GATEWAY_PORT` / `GATEWAY_TLS_PORT` | `8000` / `18443` | Unified Traefik HTTP / HTTPS entrypoints |
| `GATEWAY_DASHBOARD_PORT` | `8090` | Loopback-only Traefik API/dashboard port (`127.0.0.1:8090`) |
| `POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB` | `postgres` / `123456` / `go_admin_kit` | PostgreSQL 18 credentials; override target host/port uniformly via `GAK_DB_HOST` / `GAK_DB_PORT` |
| `JWT_SECRET` | `local-dev-secret-change-me-32-chars` | JWT signing key; rotate without downtime via comma-separated `JWT_PREVIOUS_SECRETS` |
| `INTERNAL_TOKEN` | empty (disabled) | Intra-product shared token for identity owner APIs (`openssl rand -hex 32`) |
| `GRPC_INTERNAL_TOKEN` / `GRPC_AUTH_REQUIRED` | empty / `0` | Constant-time internal gRPC metadata auth token; production sets `GRPC_AUTH_REQUIRED=1` (fail-closed) and optionally `GRPC_TLS_REQUIRED=1` for mutual TLS |
| `NOTIFY_INTERNAL_TOKEN` / `SYSTEM_INTERNAL_TOKEN` | empty | Shared tokens for internal notify and SMS delivery endpoints |
| `CORE_DB_SCOPE` … `AI_DB_SCOPE` (7 domains) | `off` (prod `strict`) | Driver-level PostgreSQL RLS mode; `provision-db-roles.py` defaults all 7 domains to `strict` (DefaultDeny) |
| `ENCRYPTION_KEY` | empty (dev fallback) | AES-256-GCM key for stored AI provider API keys; must be exactly 32 bytes in `production` |
| `DOCKER_SOCK` | `/var/run/docker.sock` | On **Docker Desktop for Mac**, set `/var/run/docker.sock.raw` for Traefik Docker discovery |
| `SERVICES_BIND_IP` | `127.0.0.1` | Host bind IP for backend ports; defaults to loopback so callers cannot bypass gateway `X-Auth-*` sanitization |

::: warning Never commit real `.env` files
`scripts/git-hooks/pre-commit` and `scripts/check-repo-guards.py` block staged `.env` / `.env.local` files and real secret patterns. Only `.env.example` belongs in Git.
:::

## 2. Start Only the Infrastructure Stack

When running Go services directly on your host or from an IDE debugger, bring up only the stateful dependencies:

```bash
# Option A: create shared network and start infra stack via Make
make -C microservices compose-infra

# Option B: explicit commands (add --profile storage for MinIO)
cd microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
# Optional MinIO object storage (for file / im attachment development):
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml --profile storage up -d
```

::: danger Always pass `-p go-admin-kit-infra`
Never omit `-p go-admin-kit-infra`. If `COMPOSE_PROJECT_NAME=go-admin-kit` is exported in your shell, omitting `-p` merges the infra and application projects, causing orphan container warnings or fresh empty volumes.
:::

### Infra Containers & Loopback Ports

| Container | Image | Host Port (`127.0.0.1`) | Role |
|-----------|-------|-------------------------|------|
| `go-admin-kit-postgres` | `pgvector/pgvector:0.8.7-pg18` | `5432` | PostgreSQL 18 + pgvector + `pg_stat_statements` (`max_connections=300`) |
| `go-admin-kit-redis` | `redis:8-alpine` | `6379` | Rate limits, sessions, JWT blacklist, L1 invalidation pub/sub (AOF + `noeviction`) |
| `go-admin-kit-nats` | `nats:2.15-alpine` | `4222` | NATS JetStream (audit event pipeline, cross-replica IM broadcast) |
| `go-admin-kit-consul` | `hashicorp/consul:1.22.7` | `8500` / `8600` | Optional service discovery (internal gRPC defaults to native `dns:///`) |
| `go-admin-kit-minio` (`--profile storage`) | Local MinIO build | `9000` (API) / `9001` (Console) | S3-compatible object storage (dev credentials `minioadmin` / `minioadmin`) |
| `go-admin-kit-postgres-exporter` / `redis-exporter` | Exporter images | `9187` / `9121` | Prometheus metrics exporters |

If you also want the Traefik gateway (`:8000`) running in front of local services:

```bash
cd microservices
docker compose up -d gateway
```

### Apply Database Migrations

Core tables and seed rows are managed by the standalone `migrator` tool from `microservices/services/monitor/migrations/`:

```bash
# Inspect migration status
make migrate-status

# Apply pending migrations against local PostgreSQL
DB_HOST=127.0.0.1 make migrate-up
```

## 3. Running the Backend: `cmd/allinone` vs Individual Microservices

All 12 microservices, `shared`, `migrator`, `cmd/allinone`, and `cmd/scaffold` live inside a single Go module (`microservices/services/go.mod`, wired via `microservices/go.work`).

### Mode A: `cmd/allinone` Single-Process Debugging (Recommended for Core Domains)

`cmd/allinone` mounts the 6 core platform domains (`auth`, `identity`, `system`, `audit`, `file`, `monitor`) in one binary with a shared PostgreSQL/Redis pool and zero-hop 16-shard in-process L1 auth verification:

```bash
# Direct run (default: core = all 6 core modules, primary port :8080)
cd microservices/services
APP_ENV=development \
DB_HOST=127.0.0.1 \
REDIS_HOST=127.0.0.1 \
NATS_URL=nats://127.0.0.1:4222 \
APP_PORT=8080 \
ALLINONE_COMPAT_PORTS=8081,8082,8083,8084,8085,8086 \
go run ./cmd/allinone

# Or via Make / Air live reload (watches .go, .yaml, .yml, .sql)
DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 make -C microservices dev-allinone
DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 make -C microservices dev-air
```

Useful `cmd/allinone` flags and environment switches:

- `--modules` / `ALLINONE_MODULES`: defaults to `core` (`auth,identity,system,audit,file,monitor`); pass a subset such as `-modules=auth,identity` for faster focused iteration.
- `ALLINONE_COMPAT_PORTS`: binds extra HTTP compatibility listeners (e.g., `8081,8082,8083,8084,8085,8086`) sharing the same Gin router so external services and Traefik `auth-verify` work unchanged.
- `ALLINONE_GRPC_ENABLED`: defaults to `true`, binding internal gRPC ports `:9081` (monitor), `:9082` (audit), and `:9083` (identity), overridable via `ALLINONE_GRPC_*_PORT`.
- `ALLINONE_WORKERS_ENABLED`: defaults to `true`, running per-replica listeners and leader-elected singleton workers; set `false` when debugging pure HTTP endpoints.

### Mode B: Running an Individual Domain Microservice

When working on a horizontal engine (`ai`, `im`, `cc`, `bpm`, `ticket`, `notify`) or isolating one core service, run its `cmd` entrypoint directly with the matching `DB_SEARCH_PATH` and `APP_PORT`:

```bash
# Core services via Make shortcuts
DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 make -C microservices dev-auth
DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 DB_SEARCH_PATH=monitor_svc,public make -C microservices dev-backend

# ticket-service (:8094)
cd microservices/services
APP_ENV=development APP_PORT=8094 DB_HOST=127.0.0.1 DB_SEARCH_PATH=ticket_svc,public \
  go run ./ticket/cmd/main.go

# bpm-service (:8096)
cd microservices/services
APP_ENV=development APP_PORT=8096 DB_HOST=127.0.0.1 DB_SEARCH_PATH=bpm_svc,public \
  IDENTITY_API_BASE=http://127.0.0.1:8083 \
  go run ./bpm/cmd/main.go

# ai-service (:8087, includes embedded Agent worker)
cd microservices/services
APP_ENV=development APP_PORT=8087 DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 \
  DB_SEARCH_PATH=ai_svc,public IDENTITY_API_BASE=http://127.0.0.1:8083 \
  go run ./ai/cmd/main.go
```

### Port Map & Health Probes for All 12 Microservices

| Service | Default Port | Port Env Var | `DB_SEARCH_PATH` | Live / Ready Probes | Local Run Command (`microservices/services`) |
|---------|--------------|--------------|------------------|---------------------|----------------------------------------------|
| `monitor` | `8081` | `BACKEND_PORT` | `monitor_svc,public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./monitor/cmd/main.go` |
| `auth` | `8082` | `AUTH_SERVICE_PORT` | `public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./auth/cmd` |
| `identity` | `8083` | `IDENTITY_SERVICE_PORT` | `public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./identity/cmd` |
| `system` | `8084` | `SYSTEM_SERVICE_PORT` | `public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./system/cmd` |
| `audit` | `8085` | `AUDIT_SERVICE_PORT` | `audit_svc,public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./audit/cmd` |
| `file` | `8086` | `FILE_SERVICE_PORT` | `public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./file/cmd` |
| `ai` | `8087` | `AI_SERVICE_PORT` | `ai_svc,public` | `/api/v1/health/live` · `/api/v1/health/ready` | `go run ./ai/cmd/main.go` |
| `im` | `8088` | `IM_SERVICE_PORT` | `im_svc,public` | `/api/v1/im/health/live` · `/api/v1/im/health/ready` | `go run ./im/cmd/main.go` |
| `cc` | `8089` | `CC_SERVICE_PORT` | `cc_svc,public` | `/api/v1/cc/health/live` · `/api/v1/cc/health/ready` | `go run ./cc/cmd/main.go` |
| `ticket` | `8094` | `TICKET_SERVICE_PORT` | `ticket_svc,public` | `/api/v1/ticket/health/live` · `/api/v1/ticket/health/ready` | `go run ./ticket/cmd/main.go` |
| `notify` | `8095` | `NOTIFY_SERVICE_PORT` | `notify_svc,public` | `/api/v1/notify/health/live` · `/api/v1/notify/health/ready` | `go run ./notify/cmd/main.go` |
| `bpm` | `8096` | `BPM_SERVICE_PORT` | `bpm_svc,public` | `/api/v1/bpm/health/live` · `/api/v1/bpm/health/ready` | `go run ./bpm/cmd/main.go` |

Inspect running containers, ports, and recent logs:

```bash
make status          # runs microservices/scripts/dev-status.mjs
make logs            # runs microservices/scripts/dev-logs.mjs
curl -s http://127.0.0.1:8080/api/v1/health/ready | jq .
```

::: tip Liveness vs Readiness Semantics
- `/health/live` verifies only that the Go HTTP process is alive (zero DB/Redis pings) so transient dependency blips do not cause restart storms.
- `/health/ready` probes PostgreSQL and Redis (5s timeout each) and returns `HTTP 503` whenever a dependency is degraded or `SHUTDOWN_DRAIN_SECONDS` pre-drain is active.
- `cmd/allinone` additionally serves `/internal/lb-health` and `/internal/startup-health` backed by a 3s background sampler (15s staleness window) for Swarm/LB gating.
:::

## 4. Running the Frontend & Vite Proxy

The React 19 + TypeScript + Vite 8 console lives in `microservices/web/` and listens on **`:5174`** by default (`npm run dev:lan` binds `0.0.0.0:13200` for LAN/mobile testing):

```bash
cd microservices/web
npm ci
npm run dev
# Or from the repository root:
make dev-frontend
```

### Vite Proxy & Dev Env Vars (`microservices/web/vite.config.ts`)

| Variable | Default | Behavior |
|----------|---------|----------|
| `VITE_DEV_PORT` | `5174` | Local Vite HMR port |
| `VITE_DEV_API_TARGET` | `http://localhost:8000` | Proxies `/api` and `/im` (with `ws: true`) to Traefik or a local `allinone` instance (e.g., `http://127.0.0.1:8080`) |
| `VITE_DEMO` | unset | Set to `1` to disable proxying and run fully offline with in-memory demo data (see [Demo Mode](/en/frontend/demo)) |

Point Vite directly at a local `allinone` process without Traefik:

```bash
cd microservices/web
VITE_DEV_API_TARGET=http://127.0.0.1:8080 npm run dev
```

Work on UI completely offline (no Docker, PostgreSQL, or Redis required):

```bash
cd microservices/web
VITE_DEMO=1 npm run dev
```

## 5. FreeSWITCH Media-Plane Development (`freeswitch-cc`)

The FreeSWITCH media plane lives in `freeswitch-cc/` as an independent stack controlled by `cc-service` through `control-api` (Go + ESL):

```bash
# Via root Makefile
make fs-up
make fs-down

# Or explicitly
cd freeswitch-cc
cp -n .env.example .env
docker compose up -d --build
```

### Media-Plane Ports & Integration Tips

| Component | Endpoint | Notes |
|-----------|----------|-------|
| FreeSWITCH SIP | `UDP/TCP 5060` | Register a SIP softphone (Linphone / Zoiper) on extensions `1000`–`1003`; dial `5000` for the demo queue |
| WebPhone SIP WS | `ws://localhost:5066` (dev) / `wss://<domain>:7443` (prod) | Injected into the console at runtime via `CC_SIP_DOMAIN` / `CC_SIP_WSS_URL` in `microservices/.env` |
| `control-api` | `http://localhost:8090` | Protected by `X-CC-Token` (except `/health` and `/metrics`); adjust `GATEWAY_DASHBOARD_PORT` if both run on the same host |
| Media PostgreSQL | `localhost:5434` | Separate port from the main platform DB (`5432`) |

Verify media-plane readiness:

```bash
curl -s http://127.0.0.1:8090/health | jq .
curl -s -H "X-CC-Token: <CC_API_TOKEN>" http://127.0.0.1:8090/ready | jq .
```

::: warning Asymmetric Credential Variable Names
`mod_json_cdr` pushes CDRs via HTTP Basic Auth (`user:pass`). In `microservices/.env` the variable is **`CC_CDR_AUTH`**, whereas in `freeswitch-cc/.env` the same value is named **`CC_CDR_CRED`**. Both sides must match identically, as must `CC_WEBHOOK_SECRET`.
:::

## 6. Common Local Troubleshooting

| Symptom | Likely Cause | Fix |
|---------|--------------|-----|
| `gateway` fails on macOS with `permission denied` reading Docker socket | Docker Desktop for Mac denies in-container reads of `/var/run/docker.sock` | Set `DOCKER_SOCK=/var/run/docker.sock.raw` in `microservices/.env` and restart `gateway` |
| Host `go run` fails with `lookup go-admin-kit-postgres` | Default `DB_HOST` / `REDIS_HOST` assume Docker DNS names | Pass `DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 NATS_URL=nats://127.0.0.1:4222` when running on the host |
| New endpoint returns `404` through `:8000` | Traefik routes by explicit `Path()` / `PathPrefix()` rules; unmatched paths fall through to `monitor` | Update router labels in both `microservices/docker-compose.yml` and `microservices/docker-stack.yml` (use trailing `/` on `PathPrefix`) |
| Direct curl to a single service returns `401 Unauthorized` | Services expect gateway ForwardAuth `X-Auth-*` headers or a valid Bearer JWT fallback | Route through Traefik `:8000`, run `cmd/allinone`, or include `Authorization: Bearer <token>` |
| `relation "ai_..." does not exist` | Missing `DB_SEARCH_PATH` falls back to `public` | Set `DB_SEARCH_PATH=<domain>_svc,public` (e.g., `ai_svc,public`) when starting a domain service |
| Port collision on `5432` / `6379` / `8000` / `8090` | Local DB/Redis or `freeswitch-cc` already bound the port | Override the corresponding `*_PORT` in `microservices/.env` (e.g., `GATEWAY_DASHBOARD_PORT=18091`) |
| `go test` fails with `contains non-English source text` | Package is enforced by `language_test.go` | Keep Go comments and source strings in English in guarded packages (see [Backend Engineering & Shared Packages](/en/guide/backend-dev)) |

## Next Steps

- Learn the standard Go microservice layout and `shared/pkg` catalog → [Backend Engineering & Shared Packages](/en/guide/backend-dev)
- Master PostgreSQL schemas, `dbscope`, `fullread`, and Goose migrations → [Database, Migrations & Multi-Tenant Scoping](/en/guide/database-tenancy)
- Explore the test pyramid, linters, and OpenAPI 3.1 workflow → [Testing, Linting & OpenAPI Contracts](/en/guide/testing-contracts)
