<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/docs/en/">
    <picture>
      <source media="(max-width: 655px) and (prefers-color-scheme: dark)" srcset="docs/screenshots/hero-banner-en-mobile-dark.png" />
      <source media="(max-width: 655px)" srcset="docs/screenshots/hero-banner-en-mobile.png" />
      <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/hero-banner-en-dark.png" />
      <img src="docs/screenshots/hero-banner-en.png" alt="GopherForge · Open-source Go microservices and React admin console" width="100%" />
    </picture>
  </a>
</p>

<p align="center">
  <a href="#quick-start"><strong>Quick Start</strong></a>
  &nbsp;·&nbsp;
  <a href="https://superiorchuo.github.io/gopherforge/"><strong>Live Demo</strong></a>
  &nbsp;·&nbsp;
  <a href="https://superiorchuo.github.io/gopherforge/docs/en/"><strong>Docs</strong></a>
  &nbsp;·&nbsp;
  <a href="https://github.com/SuperiorChuo/gopherforge/wiki/GopherForge-Wiki"><strong>Wiki</strong></a>
  &nbsp;·&nbsp;
  <a href="README.md"><strong>中文</strong></a>
</p>

<p align="center">
  <a href="https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.2.0"><img src="https://img.shields.io/badge/release-v2.2.0-2563D8?style=flat&amp;labelColor=474E58" alt="Release v2.2.0" /></a>
  <img src="https://img.shields.io/badge/Go-1.27.5-087F98?style=flat&amp;labelColor=474E58" alt="Go 1.27.5" />
  <img src="https://img.shields.io/badge/React-19-1878B5?style=flat&amp;labelColor=474E58" alt="React 19" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-228053?style=flat&amp;labelColor=474E58" alt="MIT License" /></a>
</p>

**GopherForge** gives you seven platform services and five business modules for building an admin console. Start with users, roles, tenants and audit logs. Add approvals, tickets, messaging, a call center or an AI assistant as needed.

## Quick Start

Use an isolated Linux test environment with Git, Make, Docker Engine 24+ and Docker Compose v2. Start with a fresh data volume. Compose sets up PostgreSQL and runs migrations on first launch.

```bash
git clone --depth 1 --branch v2.2.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge
cp -n microservices/.env.example microservices/.env
# Check ports and secrets in microservices/.env before starting.
make compose-up
```

Open `http://localhost:8000` on the test host. Sign in with the development account `admin` / `admin123` and change the password immediately. [Full setup guide →](https://superiorchuo.github.io/gopherforge/docs/en/guide/getting-started.html)

## Console Preview

<p align="center">
  <a href="https://superiorchuo.github.io/gopherforge/">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/dashboard.png" />
      <img src="docs/screenshots/dashboard-light.png" alt="GopherForge admin console" width="100%" />
    </picture>
  </a>
  <br/>
  <sub>The live demo uses sample data in your browser. Use fictional credentials.</sub>
</p>

## Services at a Glance

| Group | Services |
| --- | --- |
| [Platform](#core-platform-7-microservices--migrator) | Authentication, identity and access, system settings, audit logs, files, monitoring, notifications |
| [Business modules](#horizontal-infrastructure-engines-5-microservices) | AI assistant, workflow approvals, call center, messaging, tickets |
| [Database migrations](microservices/services/migrator) | A dedicated `migrator` job named `migrate` in Compose |

<details>
<summary>Explore the repository</summary>

```text
gopherforge/
├── microservices/
│   ├── services/                  # Go services, shared packages, API contracts and migrator
│   ├── web/                       # React admin console, mobile shell and static demo
│   ├── docker-compose.yml         # API services, migrations, gateway and frontend
│   ├── docker-compose.infra.yml   # PostgreSQL, Redis, NATS and optional MinIO
│   ├── docker-stack.yml           # Swarm deployment for the individual services
│   └── docker-stack.allinone.yml  # Optional combined core
├── website/                       # English and Chinese VitePress docs
├── freeswitch-cc/                 # FreeSWITCH media stack and control API
├── platform/deploy/               # Monitoring and tracing configuration
└── docs/                          # Architecture, operations and security guides
```

</details>

## Startup Options and Endpoints

`make compose-up` creates a shared network and starts PostgreSQL, Redis and NATS before building the application. `make compose-down` removes the application containers and leaves the data stack running. For the alternatives below, prepare `microservices/.env` as shown in [Quick Start](#quick-start) and start from the repository root.

<details>
<summary>Run Docker Compose without Make</summary>

```bash
cd microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
docker compose --profile compose-fallback up -d --build
```

</details>

<details>
<summary>Pull prebuilt images from GHCR</summary>

The [release workflow](.github/workflows/release.yml) targets 15 images for `linux/amd64` and `linux/arm64`. Compose uses 14 of them. Swarm can use the separate `allinone` image. Check the [release notes](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.2.0) for image and platform availability.

```bash
make -C microservices compose-infra
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.2.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
```

</details>

<details>
<summary>Run six core services together on Swarm</summary>

This command deploys just two replicas of `allinone-core`. Set up Swarm, the shared overlay network, the data stack and migrations first. Deploy the gateway, frontend, `notify` and five business modules separately. Keep each core route assigned to a single deployment mode.

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.2.0
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core
```

See [docs/deployment.md](docs/deployment.md) and the [Deployment Guide](https://superiorchuo.github.io/gopherforge/docs/en/reference/deployment.html).

</details>

<details>
<summary>Debug a Go service and the React app locally</summary>

Configure each process to use the test environment. Run each command in a separate terminal from the repository root.

```bash
# 1. Start the data stack.
make -C microservices compose-infra

# 2. Start the service under development.
cd microservices/services/auth && go run ./cmd

# 3. Start Vite with hot module replacement.
cd microservices/web && npm ci && npm run dev
```

See [local development](LOCAL_SETUP.md) for dependencies and verification steps.

</details>

| Entrypoint | Default URL | Notes |
|---|---|---|
| **Unified Gateway (recommended)** | `http://localhost:8000` | Console and API via Traefik |
| **Frontend Direct** | `http://localhost:3000` | Static bundle (route via gateway in production) |
| **Readiness Probe** | `http://localhost:8000/api/v1/health/ready` | Service & dependency readiness check |

> Production hardening (HTTPS, secret rotation, backups, rollback rehearsal) → [Deployment Guide](https://superiorchuo.github.io/gopherforge/docs/en/reference/deployment.html).

---

## Why GopherForge

GopherForge (formerly `go-admin-kit`) combines independent Go services with a shared React console for desktop and mobile.

| Design | What you can use |
| --- | --- |
| Deployment | Run 12 API services separately or use two replicas of `allinone-core` to combine six services. Traefik supports active health checks and Swarm supports `start-first` updates. |
| User interface | React 19, TypeScript, Vite 8 and Ant Design 6 with light and dark themes, Chinese and English translations, precompressed assets and a PWA / Capacitor mobile shell. |
| Access and operations | A 16-shard local authorization cache with Redis Pub/Sub invalidation, DNS-based gRPC discovery, RBAC, tenant packages, OAuth2/OIDC, gateway policies, alert replay, ACME certificates and a visual code generator. |
| Extensions | Use approvals, tickets, messaging, telephony and AI separately. See the [comparison](docs/comparison.md). |

---

## Architecture

```mermaid
flowchart LR
    Client["Web / Mobile / Widget"] --> GW["Traefik Gateway :8000"]

    subgraph Core["Core Platform (7 Services)"]
        AUTH["auth · JWT / OIDC"]
        IDT["identity · RBAC / Tenant"]
        SYS["system · Config / Codegen / TLS"]
        AUD["audit · Outbox / Logs"]
        FILE["file · MinIO / Local"]
        MON["monitor · Gateway / Alerts"]
        NTF["notify · Inbox / Channels"]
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

    MIG["migrator · Goose Runner"] --> PG
    Core --- PG & RD
    AUTH -- "Events" --> NATS --> AUD
    FILE --- S3
    CC <--> FS
```

- **Dual-mode gateway identity**: In the default 12-service mode, Traefik verifies JWT/sessions centrally via `ForwardAuth` and injects trusted `X-Auth-*` headers. In optional high-density `allinone-core` mode, the 6 core domains verify tokens in-process via a 16-shard L1 cache (eliminating the `ForwardAuth` hop) while continuing to serve `:8082/internal/verify` for the remaining 6 external services (`notify`, `ai`, `bpm`, `cc`, `im`, `ticket`).
- **Consul-free native DNS gRPC**: Internal gRPC discovery (`:9081` monitor, `:9082` audit, `:9083` identity) defaults to native `dns:///` resolution (`CONSUL_ADDR=disabled`), removing the runtime Consul dependency.
- **Database migrations** run through `migrator`. The [SQL directory](microservices/services/monitor/migrations) contains the four v2.0.0 baseline files (`000001`–`000004`) and forward migrations through `000018` in v2.2.0.
- **Decoupled media plane**: `freeswitch-cc/` runs FreeSWITCH + Go `control-api` in its own Compose stack, controlled over HTTP with HMAC CDR webhooks.

---

## Capabilities & Architecture Scope

### Core Platform (7 Microservices + Migrator)

- **Auth & OAuth2/OIDC (`auth`)**: invite-only registration, JWT rotation/revocation, captcha, TOTP 2FA, IP/account brute-force protection, personal access tokens (`gf_pat_*`), full OAuth2 (PKCE / `client_credentials`) + OIDC (`RS256` `id_token`, JWKS).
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

> **v2.0.0 major-version scope**: `v2.0.0` refocuses GopherForge into a clean **12-microservice platform & horizontal engines scaffold**, removing the 4 vertical business domains (`crm`, `mp`, `pay`, `visibility`) and decommissioned legacy Hermes, and resetting SQL migrations to a clean 4-file `v2.0.0` baseline for fresh deployments. For the historical full-business snapshot, check out tag [`v1.1.0`](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0). See [Upgrading](https://superiorchuo.github.io/gopherforge/docs/en/reference/upgrade.html).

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
<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/redis.png" />
    <img alt="Redis monitoring" src="docs/screenshots/redis-light.png" width="85%" />
  </picture>
</p>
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

- [Latest release](https://github.com/SuperiorChuo/gopherforge/releases/latest) · [Changelog](CHANGELOG.md) · [CI](https://github.com/SuperiorChuo/gopherforge/actions/workflows/ci.yml)
- **Docs**: [Getting Started](https://superiorchuo.github.io/gopherforge/docs/en/guide/getting-started.html) · [Architecture](https://superiorchuo.github.io/gopherforge/docs/en/guide/architecture.html) · [Deployment](https://superiorchuo.github.io/gopherforge/docs/en/reference/deployment.html) · [Upgrading](https://superiorchuo.github.io/gopherforge/docs/en/reference/upgrade.html) · [FAQ](https://superiorchuo.github.io/gopherforge/docs/en/reference/faq.html)
- **Contributing**: [CONTRIBUTING.md](CONTRIBUTING.md) (commit subject and body must be written in Chinese) · [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) · [docs/sync-policy.md](docs/sync-policy.md)
- **Security**: see [SECURITY.md](SECURITY.md). Replace default credentials, `JWT_SECRET`, DB/Redis/MinIO secrets and tighten `CORS_ALLOW_ORIGINS` before production use. Note that optional cookie sessions use `HttpOnly` + `SameSite=Lax` without a general CSRF-token layer; assess cookie-authenticated writes for your deployment.

## License

[MIT](LICENSE)
