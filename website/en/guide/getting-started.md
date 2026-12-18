---
title: Run GopherForge locally
description: Start the GopherForge gateway, 12 API services, standalone migrator, embedded AI worker, React, PostgreSQL, Redis and NATS with Docker Compose, or pick All-in-One, local dev, or demo mode.
---

# Run GopherForge locally {#getting-started}

Start the gateway, Go microservices, and React 19 console with Docker Compose, then complete your first sign-in, password rotation, and smoke verification.

## Choose Your Mode

Pick the workflow that best matches what you are doing:

| Mode | Best For | Requirements | Entry Command |
|------|----------|--------------|---------------|
| **Compose Full-Stack (Recommended)** | Full 12-service experience with Traefik gateway and end-to-end API smoke | Docker Engine **24+**, Compose v2, Make | `make compose-up` |
| **All-in-One Core Binary** | Fast single-process debugging or compact hosting of the 6 core domains (`auth`/`identity`/`system`/`audit`/`file`/`monitor`) | Infra stack + Go **1.27.5+** | `make -C microservices dev-allinone` / `dev-air` |
| **Hybrid Local Dev** | Containerized PG/Redis/NATS with host Go debugger + Vite HMR | Infra stack + Go **1.27.5+** + Node.js **24** | `compose-infra` + `go run` + `npm run dev` (see [Local Dev Guide](/en/guide/local-dev)) |
| **Static Demo Mode** | Exploring the UI or building frontend screens offline with zero backend | Node.js **20.19+ / 22.12+** (24 recommended) | `VITE_DEMO=1 npm run dev` or [Live Demo](https://superiorchuo.github.io/gopherforge/) |

## Requirements

::: info Before you start
Use a separate test environment with an empty database. Install Git, Make, Docker Engine **24+** and Docker Compose v2. On macOS and Windows, use [Docker Desktop](https://www.docker.com/products/docker-desktop/).
:::

For local development without application containers, also install Go **1.27.5+** and Node.js **20.19+ / 22.12+** (**24** recommended).

## Start the services {#one-command-startup}

This example uses `v2.4.0`. Review the ports and credentials in `microservices/.env` (on Docker Desktop for Mac, also set `DOCKER_SOCK=/var/run/docker.sock.raw`), then run:

```bash
git clone --depth 1 --branch v2.4.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge
make setup
cp -n microservices/.env.example microservices/.env
make compose-up
```

`make compose-up` creates the shared `go-admin-kit-net` network, starts the stateful `go-admin-kit-infra` stack (PostgreSQL 18 + pgvector, Redis 8, NATS JetStream), and launches the application stack (`--profile compose-fallback`): Traefik gateway, standalone `migrator`, 12 API services (AI worker embedded in `ai-service`), and the React 19 console. Start the call center media stack (`freeswitch-cc`) separately via `make fs-up`, and configure external AI / SMS / telephony providers as needed.

::: tip Stopping apps preserves your data
Run `make compose-down` to stop application containers while keeping PostgreSQL, Redis, and NATS volumes untouched in `go-admin-kit-infra`.
:::

## Check the gateway & first sign-in

```bash
curl -i http://127.0.0.1:8000/api/v1/health/ready
```

After the first build, verify `HTTP 200` with `data.status` equal to `ok`, then open the gateway:

| Entry | URL | Notes |
|-------|-----|-------|
| Unified gateway (recommended) | http://localhost:8000 | Traefik entrypoint with `auth-chain` and frontend routing |
| Frontend direct | http://localhost:3000 | Container Nginx port |
| Health check | http://localhost:8000/api/v1/health/ready | Live PostgreSQL & Redis readiness check |
| Traefik dashboard | `http://127.0.0.1:8090` | Loopback-only router & middleware inspector |

### Default account & mandatory password change

| Username | Password | Notes |
|----------|----------|-------|
| `admin` | `admin123` | Built-in platform super admin (local dev only) |

::: warning First-login password change & production rotation
- When `DEFAULT_ADMIN_FORCE_CHANGE_PASSWORD=true` is enabled (or for newly created / password-reset accounts carrying `must_change_password: true`), the console **forces a password change on first login** before unlocking business routes. Password aging (`PASSWORD_MAX_AGE_DAYS=90`) and history (`PASSWORD_HISTORY_COUNT=5`) are active by default.
- Before going live, change the default password and rotate `JWT_SECRET`, `POSTGRES_PASSWORD`, `REDIS_PASSWORD`, `INTERNAL_TOKEN`, and `ENCRYPTION_KEY` in `microservices/.env`. See [Production Deployment](/en/reference/deployment).
:::

## Smoke-test checklist

Verify source guards, Compose configs, and live gateway APIs after startup:

```bash
# 1. Install frontend deps and run source verification (Go build/vet/race + checks)
npm ci --prefix microservices/web
bash scripts/verify-product.sh all

# 2. Validate both Compose stacks
cd microservices
docker compose --profile compose-fallback config --quiet
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml config --quiet

# 3. End-to-end API smoke through Traefik (CAPTCHA, login, RBAC, core CRUD)
API_BASE_URL=http://127.0.0.1:8000/api/v1 npm run smoke:api
```

| Check | Expected Result |
|-------|-----------------|
| `make status` | `postgres`, `redis`, `nats`, `gateway`, all 12 API services, and `frontend` show `Up (healthy)` |
| `curl -s http://127.0.0.1:8000/api/v1/health/ready` | `HTTP 200`, `data.status == "ok"`, both `database` and `redis` healthy |
| Open `http://localhost:8000` in browser | CAPTCHA renders, `admin` / `admin123` signs in, sidebar menus load |
| `npm run smoke:api` | All smoke assertions pass with exit code `0` |

## Local dev mode (quick start)

Run only the infra containers while hot-reloading the Go backend (`cmd/allinone` or a single service) and Vite frontend (`:5174`) in three terminals:

```bash
# Terminal 1: stateful infra containers
make -C microservices compose-infra

# Terminal 2: dual-mode allinone core (or a single service such as make -C microservices dev-auth)
DB_HOST=127.0.0.1 REDIS_HOST=127.0.0.1 NATS_URL=nats://127.0.0.1:4222 make -C microservices dev-allinone

# Terminal 3: frontend HMR (pointing directly at local allinone :8080; omit VITE_DEV_API_TARGET when using Traefik)
cd microservices/web
npm ci
VITE_DEV_API_TARGET=http://127.0.0.1:8080 npm run dev
```

For full port tables, Air live reload, single-service commands, and troubleshooting, read [Local Development & Debugging](/en/guide/local-dev).

## Port conflicts

Defaults: frontend `3000` (Vite dev `5174`), gateway `8000` / `18443`, Traefik dashboard `8090`, PostgreSQL `5432`, Redis `6379`, NATS `4222`. Override the matching `*_PORT` variables in `microservices/.env`.

## Developer Documentation Map

| Goal | Recommended Guide |
|------|-------------------|
| Understand the 12 services, request chain, and topologies | [Architecture](/en/guide/architecture) |
| Hybrid local dev, Air reload, port map & FreeSWITCH media debugging | [Local Development & Debugging](/en/guide/local-dev) |
| Go service layout, `bootstrap` router & all 54 `shared/pkg` packages | [Backend Engineering & Shared Packages](/en/guide/backend-dev) |
| Multi-schema PostgreSQL, `dbscope` tenancy, `fullread` & Goose migrations | [Database, Migrations & Multi-Tenant Scoping](/en/guide/database-tenancy) |
| ForwardAuth, Auth v2, SSRF protection & audit hash chains | [Security, Auth & Audit Conventions](/en/guide/security-dev) |
| Test pyramid, 8 micro-benchmarks, linters & OpenAPI 3.1 contracts | [Testing, Linting & OpenAPI Contracts](/en/guide/testing-contracts) |
| Build a complete new business feature end-to-end | [Extending: Add a Business Service](/en/guide/extend) |
| Frontend architecture, page conventions, i18n & Playwright tests | [Frontend Overview](/en/frontend/overview) · [i18n](/en/frontend/i18n) · [Frontend Testing](/en/frontend/testing) |
| Explore built-in modules & horizontal engines | [Modules Overview](/en/modules/) · [Live Demo](https://superiorchuo.github.io/gopherforge/) |
