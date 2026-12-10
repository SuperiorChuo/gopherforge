<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/docs/en/">
    <img src="docs/screenshots/hero-banner.png" alt="GopherForge — Enterprise Go Microservices & Operations Platform" width="100%" />
  </a>
</p>

<p align="center">
  <strong>Open-Source Enterprise Go Microservices &amp; Horizontal Engines Scaffold</strong><br/>
  12 Independent Microservices (7 Core Platform + 5 Horizontal Engines, Optional <code>allinone-core</code>) · React 19 Liquid Glass UI · Zero-Downtime Traefik Governance
</p>

<p align="center">
  <a href="https://github.com/SuperiorChuo/gopherforge/releases/latest"><img src="https://img.shields.io/github/v/release/SuperiorChuo/gopherforge?style=flat-square&label=Release&color=4f46e5" alt="Latest Release" /></a>
  <a href="https://github.com/SuperiorChuo/gopherforge/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/SuperiorChuo/gopherforge/ci.yml?style=flat-square&label=CI" alt="CI" /></a>
  <img src="https://img.shields.io/badge/Go-1.27.5-0891b2?style=flat-square" alt="Go 1.27.5" />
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

Most Go admin scaffolds stop at monoliths and Vue templates. **GopherForge** (formerly `go-admin-kit`) is built as a pure microservices monorepo scaffold from day one — pairing a production-grade 7-service platform base with 5 reusable horizontal infrastructure engines:

| Pillar | What you get |
|---|---|
| **Microservices-First + Optional High-Density Core** | Run 12 independent Go microservices out of the box (7 core platform + 5 horizontal engines), or optionally consolidate the 6 high-frequency core services into a 2-replica HA `allinone-core` modular monolith (**-80%** core containers, **-65%** core RSS, zero `ForwardAuth` hops on core routes) with 5s pre-drain + 1s Traefik active healthcheck for true zero-502 `start-first` rollouts. |
| **Modern React Liquid Glass UI Across Desktop & Mobile** | React 19 + TypeScript + Vite 8 + Ant Design 6 featuring the Dinggao Liquid Glass visual system, dark/light dual themes, zh/en i18n, level-9 precompressed static assets, and a PWA / Capacitor mobile shell. |
| **High-Throughput Production Core Out of the Box** | 16-shard in-process L1 auth cache with Redis Pub/Sub invalidation (**-99%** auth Redis commands), native Consul-free `dns:///` gRPC discovery, RBAC with data scopes, multi-tenant packages, OAuth2/OIDC provider, Traefik gateway policy governance & alert replay, ACME edge TLS lifecycle, and a visual code generator. |
| **5 Reusable Horizontal Engines** | Decoupled, production-tested horizontal infrastructure engines (**AI Agent Infra**, **BPM Workflow & Form Builder**, **FreeSWITCH Call Center**, **IM Real-Time Messaging**, and **Ticket & SLA Engine**) with zero vertical industry lock-in — see [comparison](docs/comparison.md). |

---

## Quick Start

Requires **Docker Desktop / Docker Engine 24+**. One command brings up the shared network, stateful data stack, and application stack (data and app stacks are isolated so rebuilding services never touches database volumes):

```bash
git clone --branch v2.1.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge/microservices && cp .env.example .env
cd .. && make compose-up
```

<details>
<summary>Pull official multi-arch images from GHCR (linux/amd64 · linux/arm64, 15 images)</summary>

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.1.0
docker compose pull && docker compose up -d --no-build
```

</details>

<details>
<summary>Optional high-density mode: Swarm Dual-Mode allinone-core (2×HA core + 6 standalone microservices)</summary>

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.1.0
# Consolidates the 6 core domains (auth/identity/system/audit/file/monitor) into 2 HA zero-hop replicas
# with compat ports 8081–8086 & gRPC 9081–9083 so the remaining 6 services (notify/ai/bpm/cc/im/ticket) connect unchanged.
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

    subgraph Core["Core Platform (7 Services + Migrator)"]
        AUTH["auth · JWT / OIDC"]
        IDT["identity · RBAC / Tenant"]
        SYS["system · Config / Codegen / TLS"]
        AUD["audit · Outbox / Logs"]
        FILE["file · MinIO / Local"]
        MON["monitor · Gateway / Alerts"]
        NTF["notify · Inbox / Channels"]
        MIG["migrator · Goose Runner"]
    end

    subgraph Engines["Horizontal Engines (5 Services)"]
        AI["ai · Agent Infra / Hybrid RAG"]
        BPM["bpm · Workflow / Form Builder"]
        CC["cc · FreeSWITCH Telephony"]
        IM["im · Realtime WS Messaging"]
        TKT["ticket · Ticket & SLA Engine"]
    end

    GW -. "ForwardAuth" .-> AUTH
    GW --> Core
    GW --> Engines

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

- **Dual-mode gateway identity**: In the default 12-service mode, Traefik verifies JWT/sessions centrally via `ForwardAuth` and injects trusted `X-Auth-*` headers. In optional high-density `allinone-core` mode, the 6 core domains verify tokens in-process via a 16-shard L1 cache (eliminating the `ForwardAuth` hop) while continuing to serve `:8082/internal/verify` for the remaining 6 external services (`notify`, `ai`, `bpm`, `cc`, `im`, `ticket`).
- **Consul-free native DNS gRPC**: Internal gRPC discovery (`:9081` monitor, `:9082` audit, `:9083` identity) defaults to native `dns:///` resolution (`CONSUL_ADDR=disabled`), removing the runtime Consul dependency.
- **Standalone migration runner & v2.x forward-only migrations**: `monitor/migrations/` starts from 4 clean v2.0.0 baseline files (`000001`–`000004`, covering all 9 schemas and 73 tables) plus additive v2.1.0 migrations (`000005`–`000007` for PAT, AI Wave 2 infra, and HR Org Chart), executed independently by `migrator`.
- **Decoupled media plane**: `freeswitch-cc/` runs FreeSWITCH + Go `control-api` in its own Compose stack, controlled over HTTP with HMAC CDR webhooks.

---

## Capabilities & Architecture Scope

### Core Platform (7 Microservices + Migrator)

- **Auth & OAuth2/OIDC (`auth`)**: invite-only registration, JWT rotation/revocation, captcha, TOTP 2FA, IP/account brute-force protection, personal access tokens (`sk-gf-*`), full OAuth2 (PKCE / `client_credentials`) + OIDC (`RS256` `id_token`, JWKS).
- **RBAC, HR Org Chart & Multi-tenancy (`identity`)**: users, roles, visual permission trace graph, departments with **HR hybrid org-chart (dotted-line reporting & hiring headcounts)**, posts, menu sitemap graph, data scopes, shared-schema `tenant_id` isolation, tenant packages and per-tenant hot settings.
- **System, Edge TLS & Codegen (`system`)**: dictionaries, notices, DB hot config, SMS providers/templates, ACME HTTP-01 edge TLS lifecycle with Traefik hot reload, and visual CRUD/relation code generator.
- **Audit & Event Bus (`audit`)**: NATS JetStream batch ingestion, concurrent transactional Outbox, outbound signed webhooks, operation/login/business audit logs and retention policies.
- **File Storage & Excel I/O (`file`)**: MinIO S3 / S3-compatible cloud / local storage abstraction, HMAC signed short URLs, and Excel import/export.
- **Gateway Governance & Observability (`monitor`)**: per-route IP allow/deny lists, rate limits, maintenance mode, alert replay and rollback; built-in alert engine, distributed job heartbeats, Prometheus / Grafana / Alertmanager / Loki / OTel integration.
- **Notification Center (`notify`)**: in-console inbox, email/SMS/voice template engine, 8×16 concurrent Outbox delivery and alert routing.

### Horizontal Infrastructure Engines (5 Microservices)

| Engine | Scope |
|---|---|
| **AI Agent Infra (`ai`)** | AES-GCM encrypted multi-model routing & circuit breaker, **OpenAI-compatible `/v1/chat/completions` gateway (`sk-gf-*` keys)**, Hybrid RAG (collections, document upload/chunking, RRF + citations), **MCP (Streamable HTTP/SSE) & custom HTTP tools**, Agent Kernel (multi-turn sessions, streaming, HITL approvals) & quotas |
| **Workflow & Form Engine (`bpm`)** | Visual approval designer (**Parallel Fork/Join**, **SSRF-safe Webhook & AI pre-review nodes**, conditional routing), dynamic forms (subtables, `visibleWhen` rules, 3-state field permissions), in-approval form editing, arbitrary historical return, rate-limited remind & suspended recovery |
| **FreeSWITCH Call Center (`cc` + `freeswitch-cc`)** | **Persistent cross-page WebPhone (one-click online + global call bar)**, IVR flow graph, queues/ring groups, HTTP `Range/206` audio seeking, multi-tenant isolation, **speaker diarization & LLM semantic QC/re-evaluation**, voice notifications & outbound risk controls |
| **IM Real-Time Messaging (`im`)** | **Customizable theme/position/pre-chat visitor widget**, live agent desk (`/` quick-reply search, **AI reply suggestions**, linked ticket drawer), WebSocket + NATS multi-replica hub, skill-group queueing, vector RAG pre-answers & MinIO attachments |
| **Ticket & SLA Engine (`ticket`)** | State machine, **multi-tenant business-hours SLA (FRT + resolution + overdue escalation)**, auto-routing rules, internal team notes, multi-file attachments, one-click escalation from IM — also serves as a clean reference microservice template |

> **v2.0.0 major-version scope**: `v2.0.0` refocuses GopherForge into a clean **12-microservice platform & horizontal engines scaffold**, removing the 4 vertical business domains (`crm`, `mp`, `pay`, `visibility`) and decommissioned legacy Hermes, and resetting SQL migrations to a clean 4-file `v2.0.0` baseline for fresh deployments. For the historical full-business snapshot, check out tag [`v1.1.0`](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0). See [Upgrading](https://superiorchuo.github.io/gopherforge/docs/en/reference/upgrade).

---

## Interface Preview

<table>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/org-chart.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/org-chart-light.png" />
        <img alt="HR Organization Chart" src="docs/screenshots/org-chart.png" />
      </picture>
      <p align="center"><sub>HR Hybrid Organization Chart (GraphCanvas)</sub></p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/gateway-topology.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/gateway-topology-light.png" />
        <img alt="Traefik Gateway Topology" src="docs/screenshots/gateway-topology.png" />
      </picture>
      <p align="center"><sub>Traefik Gateway Topology &amp; Health Telemetry</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/ai-agents.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/ai-agents-light.png" />
        <img alt="AI Agent Workbench" src="docs/screenshots/ai-agents.png" />
      </picture>
      <p align="center"><sub>AI Agent Infra · Approvals / Sessions / MCP Tools</sub></p>
    </td>
    <td width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/perm-trace.png" />
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/perm-trace-light.png" />
        <img alt="Permission Trace Graph" src="docs/screenshots/perm-trace.png" />
      </picture>
      <p align="center"><sub>Visual Permission Diagnostics &amp; Decision Trace</sub></p>
    </td>
  </tr>
</table>

<details>
<summary>More console screenshots (Login / Users / Roles / PostgreSQL / Redis)</summary>
<br/>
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
</details>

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
