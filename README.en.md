<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/docs/en/">
    <img src="docs/screenshots/hero-banner.png" alt="GopherForge — Enterprise Go Microservices & Operations Platform" width="100%" />
  </a>
</p>

<p align="center">
  <strong>Open-Source Enterprise Go Microservices &amp; Operations Platform</strong><br/>
  Dual-Mode Core (16 Services or High-Density <code>allinone-core</code>) · React 19 Liquid Glass UI · Zero-Downtime Traefik Governance · Pluggable Domains
</p>

<p align="center">
  <a href="https://github.com/SuperiorChuo/gopherforge/releases/latest"><img src="https://img.shields.io/github/v/release/SuperiorChuo/gopherforge?style=flat-square&label=Release&color=4f46e5" alt="Latest Release" /></a>
  <a href="https://github.com/SuperiorChuo/gopherforge/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/SuperiorChuo/gopherforge/ci.yml?style=flat-square&label=CI" alt="CI" /></a>
  <img src="https://img.shields.io/badge/Go-1.27.4-0891b2?style=flat-square" alt="Go 1.27.4" />
  <img src="https://img.shields.io/badge/React-19-2563eb?style=flat-square" alt="React 19" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-334155?style=flat-square" alt="MIT License" /></a>
</p>

<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/"><strong>Live Demo</strong></a>
  &nbsp;·&nbsp;
  <a href="https://superiorchuo.github.io/gopherforge/docs/en/"><strong>Documentation</strong></a>
  &nbsp;·&nbsp;
  <a href="#quick-start"><strong>Quick Start</strong></a>
  &nbsp;·&nbsp;
  <a href="CHANGELOG.md"><strong>Changelog</strong></a>
  &nbsp;·&nbsp;
  <a href="README.md"><strong>中文文档</strong></a>
</p>

<br/>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dashboard.png" />
    <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/dashboard-light.png" />
    <img alt="GopherForge Console Overview" src="docs/screenshots/dashboard.png" width="100%" />
  </picture>
  <sub>Automatically adapts to your GitHub light/dark theme · Live Demo runs on front-end mock data (any credentials work)</sub>
</p>

---

## Why GopherForge

Most Go admin scaffolds stop at monoliths and Vue templates. **GopherForge** (formerly `go-admin-kit`) is built as a unified microservices monorepo from day one — pairing a production-grade platform core with independently trimmable business domains:

| Pillar | What you get |
|---|---|
| **Dual-Mode Architecture & True Zero-Downtime** | Run the exact same codebase either as 16 independent microservices or with the 6 core platform services consolidated into a 2-replica HA `allinone-core` modular monolith (**-80%** core containers, **-65%** core RSS, zero `ForwardAuth` hops on core routes). Graceful 5s pre-drain + 1s Traefik active healthcheck deliver true zero-502 `start-first` rollouts. |
| **Modern React Liquid Glass UI Across Desktop & Mobile** | React 19 + TypeScript + Vite 8 + Ant Design 6 featuring the Dinggao Liquid Glass visual system, dark/light dual themes, zh/en i18n, level-9 precompressed static assets, and a PWA / Capacitor mobile shell. |
| **High-Throughput Production Core Out of the Box** | 16-shard in-process L1 auth cache with Redis Pub/Sub invalidation (**-99%** auth Redis commands), native Consul-free `dns:///` gRPC discovery, RBAC with data scopes, multi-tenant packages, OAuth2/OIDC provider, BPM workflow + form builder, Traefik gateway policy governance & alert replay, ACME edge TLS lifecycle, and a visual code generator. |
| **Layered & Trimmable Business Domains** | Clean separation between the platform base and business domains (AI, IM support, FreeSWITCH call center, CRM, social/OA, tickets, SEO/GEO visibility) — see [comparison](docs/comparison.md). |

---

## Quick Start

Requires **Docker Desktop / Docker Engine 24+**. One command brings up the shared network, stateful data stack, and application stack (data and app stacks are isolated so rebuilding services never touches database volumes):

```bash
git clone --branch v1.1.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge/microservices && cp .env.example .env
cd .. && make compose-up
```

<details>
<summary>Pull official multi-arch images from GHCR (linux/amd64 · linux/arm64, 19 images)</summary>

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v1.1.0
docker compose pull && docker compose up -d --no-build
```

</details>

<details>
<summary>High-density production mode: Swarm Dual-Mode allinone-core (2×HA core + 10 business microservices)</summary>

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v1.1.0
# Consolidates the 6 core domains (auth/identity/system/audit/file/monitor) into 2 HA zero-hop replicas
# with compat ports 8081–8086 & gRPC 9081–9083 so the remaining 10 business services connect unchanged.
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core
```

See [docs/deployment.md](docs/deployment.md) and the [Deployment Guide](https://superiorchuo.github.io/gopherforge/docs/en/reference/deployment).

</details>

<details>
<summary>Without make: equivalent three Docker Compose commands</summary>

```bash
cd microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
docker compose --profile compose-fallback up -d --build
```

</details>

| Entrypoint | Default URL | Notes |
|---|---|---|
| **Unified Gateway (recommended)** | `http://localhost:8000` | Local dev credentials: `admin` / `admin123` |
| **Frontend Direct** | `http://localhost:3000` | Static bundle (route via gateway in production) |
| **Readiness Probe** | `http://localhost:8000/api/v1/health/ready` | Service & dependency readiness check |

> Production hardening (HTTPS, secret rotation, backups, rollback rehearsal) → [Deployment Guide](https://superiorchuo.github.io/gopherforge/docs/en/reference/deployment).

---

## Architecture

```mermaid
flowchart LR
    Client["Web / Mobile / Widget"] --> GW["Traefik Gateway :8000"]

    subgraph Core["Core Platform"]
        AUTH["auth · JWT / OIDC"]
        IDT["identity · RBAC / Tenant"]
        SYS["system · Config / Codegen / TLS"]
        AUD["audit · Outbox / Logs"]
        FILE["file · MinIO / Local"]
        MON["monitor · Gateway / Alerts"]
        MIG["migrator · Goose Runner"]
        BPM["bpm · Workflow Engine"]
        NTF["notify · Inbox / Channels"]
        AI["ai · Models / KB / Agent"]
        PAY["pay · Mock Channel"]
    end

    subgraph Domains["Pluggable Business Domains (Experimental)"]
        IM["im · Support"]
        CC["cc · Call Center"]
        CRM["crm · Sales"]
        MP["mp · Social / OA"]
        TKT["ticket · SLA"]
        VIS["visibility · SEO / GEO"]
    end

    GW -. "ForwardAuth" .-> AUTH
    GW --> Core
    GW --> Domains

    subgraph Infra["Shared Data & Media"]
        PG[("PostgreSQL 18 + pgvector")]
        RD[("Redis 8")]
        NATS["NATS JetStream"]
        S3["MinIO S3"]
        FS["freeswitch-cc · Independent Compose"]
    end

    Core --- PG & RD
    AUTH -- "Events" --> NATS --> AUD
    FILE --- S3
    CC <--> FS
```

- **Dual-mode gateway identity**: In classic 16-service mode, Traefik verifies JWT/sessions centrally via `ForwardAuth` and injects trusted `X-Auth-*` headers. In high-density `allinone-core` mode, the 6 core domains verify tokens in-process via a 16-shard L1 cache (eliminating the `ForwardAuth` hop) while continuing to serve `:8082/internal/verify` for the remaining 10 external business microservices.
- **Consul-free native DNS gRPC**: Internal gRPC discovery (`:9081` monitor, `:9082` audit, `:9083` identity) defaults to native `dns:///` resolution (`CONSUL_ADDR=disabled`), removing the runtime Consul dependency.
- **Standalone migration runner**: `monitor/migrations/` holds the goose SQL source of truth while `migrator` executes versioned upgrades and rehearsals independently (forward-only for public upgrades).
- **Decoupled media plane**: `freeswitch-cc/` runs FreeSWITCH + Go `control-api` in its own Compose stack, controlled over HTTP with HMAC CDR webhooks.

---

## Capabilities & Boundaries

### Core Platform

- **Auth & OAuth2/OIDC**: invite-only registration, JWT rotation/revocation, captcha, TOTP 2FA, IP/account brute-force protection, full OAuth2 (PKCE / `client_credentials`) + OIDC (`RS256` `id_token`, JWKS).
- **RBAC & Multi-tenancy**: users, roles, permissions with diagnostics, departments, posts, menus, data scopes, shared-schema `tenant_id` isolation, tenant packages and per-tenant hot settings.
- **System, Edge TLS & Codegen**: dictionaries, notices, DB hot config, SMS providers/templates, webhooks, ACME HTTP-01 edge TLS lifecycle with Traefik hot reload, visual CRUD/relation code generator, MinIO/local files and Excel I/O.
- **BPM Workflow**: visual approval designer, no-code form builder with field-level permissions, parallel/sequential/conditional routing, delegation, timeout actions and terminal callbacks.
- **Gateway Governance & Observability**: per-route IP allow/deny lists, rate limits, maintenance mode, alert replay and rollback; built-in alert engine, distributed job heartbeats, Prometheus / Grafana / Alertmanager / Loki / OTel integration.
- **AI & Notifications**: AES-GCM encrypted multi-model management, pgvector KB, embedded agent worker, token usage & quotas; in-console inbox, email/SMS/webhook templates.

### Pluggable Business Domains

| Domain | Scope | Maturity |
|---|---|---|
| **IM Support** | Embeddable widget, live agent desk, RAG bot pre-answers, customer 360, QA & sensitive-word filtering | `Experimental` |
| **Call Center (CC)** | WebPhone, IVR, queues/ring groups, recordings & ASR QA, outbound risk controls & billing (requires `freeswitch-cc` + `CC_FS_API_BASE`) | `Experimental` |
| **Sales CRM** | Lead distribution, automated customer pool recycling, drag-and-drop deal pipeline, contracts/payments wired into BPM | `Experimental` |
| **Social & WeChat OA** | Multi-account OA management, AI article generation, fans/menus, multi-channel publishing exports | `Experimental` |
| **Tickets** | State machine, assignment, comments, SLA tracking, one-click escalation from IM | `Experimental` |
| **SEO & AI Visibility** | Brand/competitor tracking, SERP monitoring, GEO LLM mention & recommendation analysis | `Experimental` |
| **Payments** | Order/refund state machine, idempotent creation, hosted cashier & webhook retry (**mock channel only — WeChat/Alipay adapters are not implemented**) | `Mock only` |

> **v1.x compatibility**: Core platform modules and stable APIs follow SemVer backward compatibility from `1.0.0` onward (`1.1.0` preserves 100% compatibility with existing APIs and classic 16-service deployments); `Experimental` domains and the `Mock only` payment channel may still evolve. Rehearse upgrades on an isolated copy before upgrading production — see [Upgrading](https://superiorchuo.github.io/gopherforge/docs/en/reference/upgrade).

---

## Interface Preview

<table>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/login.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/login-light.png" />
        <img alt="Login & 2FA" src="docs/screenshots/login.png" />
      </picture>
      <p align="center"><sub>Login, Multi-tenant &amp; 2FA</sub></p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/users.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/users-light.png" />
        <img alt="User Management" src="docs/screenshots/users.png" />
      </picture>
      <p align="center"><sub>Users &amp; Organization Directory</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/roles.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/roles-light.png" />
        <img alt="Role & Data Scope" src="docs/screenshots/roles.png" />
      </picture>
      <p align="center"><sub>Roles &amp; Data Scope Control</sub></p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/mysql.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/mysql-light.png" />
        <img alt="PostgreSQL Monitoring" src="docs/screenshots/mysql.png" />
      </picture>
      <p align="center"><sub>PostgreSQL &amp; Resource Monitoring</sub></p>
    </td>
  </tr>
</table>

---

## Tech Stack

| Layer | Technologies |
|---|---|
| **Backend & Data** | Go 1.27 · Gin 1.12 · GORM 1.31 / pgx · PostgreSQL 18 (pgvector) · Redis 8 · goose |
| **Frontend & Mobile** | React 19 · TypeScript · Vite 8 · Ant Design 6 · Redux Toolkit · React Router 7 · i18next · Capacitor 8 |
| **Gateway & Messaging** | Traefik (ForwardAuth & dynamic policies) · NATS JetStream · gRPC / Protobuf · OpenAPI 3.1 · SIP.js |
| **Observability & Storage** | Prometheus · Grafana · Alertmanager · Loki / Promtail · OpenTelemetry / Jaeger · MinIO S3 |
| **Delivery & CI** | Docker Compose · Docker Swarm (`start-first`) · GitHub Actions · Playwright E2E |

---

## Documentation, Security & Contributing

- **Docs**: [Getting Started](https://superiorchuo.github.io/gopherforge/docs/en/guide/getting-started) · [Architecture](https://superiorchuo.github.io/gopherforge/docs/en/guide/architecture) · [Deployment](https://superiorchuo.github.io/gopherforge/docs/en/reference/deployment) · [Upgrading](https://superiorchuo.github.io/gopherforge/docs/en/reference/upgrade) · [FAQ](https://superiorchuo.github.io/gopherforge/docs/en/reference/faq)
- **Contributing**: [CONTRIBUTING.md](CONTRIBUTING.md) (commit subject and body must be written in Chinese) · [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) · [docs/sync-policy.md](docs/sync-policy.md)
- **Security**: see [SECURITY.md](SECURITY.md). Replace default credentials, `JWT_SECRET`, DB/Redis/MinIO secrets and tighten `CORS_ALLOW_ORIGINS` before production use. Note that optional cookie sessions use `HttpOnly` + `SameSite=Lax` without a general CSRF-token layer; assess cookie-authenticated writes for your deployment.

## License

[MIT](LICENSE)
