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
  <a href="https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.5.0"><img src="https://img.shields.io/badge/release-v2.5.0-2563D8?style=flat&amp;labelColor=474E58" alt="Release v2.5.0" /></a>
  <img src="https://img.shields.io/badge/Go-1.27.5-087F98?style=flat&amp;labelColor=474E58" alt="Go 1.27.5" />
  <img src="https://img.shields.io/badge/React-19-1878B5?style=flat&amp;labelColor=474E58" alt="React 19" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-228053?style=flat&amp;labelColor=474E58" alt="MIT License" /></a>
</p>

**GopherForge** gives you seven platform services and five business modules for building an admin console. Start with users, roles, tenants and audit logs. Add approvals, tickets, messaging, a call center or an AI assistant as needed.

## Quick Start

Use an isolated Linux test environment with Git, Make, Docker Engine 24+ and Docker Compose v2. Start with a fresh data volume. Compose sets up PostgreSQL and runs migrations on first launch.

```bash
git clone --depth 1 --branch v2.5.0 https://github.com/SuperiorChuo/gopherforge.git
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
├── platform/deploy/               # Dual-mode Kubernetes Helm Chart (helm/go-admin-kit/), monitoring & tracing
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

The [release workflow](.github/workflows/release.yml) targets 15 images for `linux/amd64` and `linux/arm64`. Compose uses 14 of them. Swarm can use the separate `allinone` image. Check the [release notes](https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.5.0) for image and platform availability.

```bash
make -C microservices compose-infra
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v2.5.0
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
export IMAGE_TAG=v2.5.0
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core
```

See [docs/deployment.md](docs/deployment.md) and the [Deployment Guide](https://superiorchuo.github.io/gopherforge/docs/en/reference/deployment.html).

</details>

<details>
<summary>Deploy on Kubernetes with the official dual-mode Helm Chart</summary>

`platform/deploy/helm/go-admin-kit/` provides an enterprise dual-mode Helm Chart switching cleanly between `allinone` (`allinone-core` 2+ HA + 6 engines) and `microservices` (12 standalone HA services), complete with automated `cert-manager` internal gRPC mutual TLS (`templates/grpc-mtls.yaml`), `NetworkPolicy`, HPA, PDB, `ServiceMonitor`, and edge `internal-api-deny` (`403`).

```bash
helm upgrade --install go-admin-kit platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace \
  -f platform/deploy/helm/go-admin-kit/values-prod.yaml \
  --set topology.mode=allinone \
  --set security.grpcMtls.enabled=true
```

See the [Helm Chart README](platform/deploy/helm/go-admin-kit/README.md) and the [Kubernetes & Helm Guide](https://superiorchuo.github.io/gopherforge/docs/en/reference/kubernetes.html) for full rollout, mTLS rotation, and rollback workflows.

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
| Deployment | Run 12 API services separately or use two replicas of `allinone-core` to combine six services. The Swarm stack uses `start-first` updates, a five-second drain period and one-second Traefik health checks. |
| User interface | React 19, TypeScript, Vite 8 and Ant Design 6 with the Dinggao Liquid Glass design, light and dark themes, Chinese and English translations, level-9 gzip precompression and a PWA / Capacitor mobile shell. |
| Authentication | **Auth v2** supports multi-tenant enterprise SSO, passwordless email and SMS OTP, Passkey/WebAuthn, Step-Up verification, OAuth2/OIDC device flow and RP-initiated logout. |
| Access and operations | A 16-shard L1 authorization cache uses Redis Pub/Sub to invalidate entries across replicas. Services use DNS-based gRPC discovery, RBAC data scopes and tenant packages. Operations teams can configure Traefik policies, silence and replay alerts, verify the audit hash chain, restore configuration snapshots, manage ACME certificates and generate code visually. |
| Extensions | Use approvals, tickets, messaging, telephony and AI separately. See the [comparison](docs/comparison.md). |

The [deployment guide](website/en/reference/deployment.md) reports a drop from 10 to 2 core containers (80% fewer) and about 65% lower memory use for the core services. The [changelog](CHANGELOG.md) reports over 99% fewer Redis commands for frequently repeated authentication checks. Measure your own workload before sizing a deployment.

## Architecture

> Explore the full 12-service / dual-mode `allinone-core` topology interactively: [v2.5.0 Interactive Architecture Diagram →](https://superiorchuo.github.io/gopherforge/docs/architecture/gopherforge-system-architecture.html?lang=en)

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

- **Edge zero-trust & dual-mode gateway identity**: Traefik runs `auth-sanitize` on ingress to strip forged `X-Auth-*` headers and deploys `internal-api-deny` (`noop@internal` returning `403` on external `/api/v1/*/internal/*` probes) across Compose, Swarm, and Helm. In classic 12-service mode, `auth-chain` verifies tokens via `ForwardAuth`; in `allinone-core` mode, the 6 core domains verify tokens in-process via a 16-shard L1 cache while continuing to serve `:8082/internal/verify` for the remaining 6 services.
- **East-west zero-trust gRPC (mTLS + Token) & Consul-free DNS**: Internal gRPC (`:9081` monitor, `:9082` audit, `:9083` identity) uses native `dns:///` resolution (`CONSUL_ADDR=disabled`) hardened with `GRPC_INTERNAL_TOKEN`, production reflection off by default, and zero-restart mutual TLS hot rotation (`tlsutil`/`grpcx` + Helm `cert-manager`).
- **7/7 PostgreSQL RLS `strict` & full-stack `2+` HA**: All 7 service domains (`core`, `ticket`, `bpm`, `notify`, `cc`, `im`, `ai`) enforce database-level `FORCE ROW LEVEL SECURITY` (DefaultDeny) under least-privilege `gak_rt_*` roles, while `leader.RunSingleton` and `cc` Redis Pub/Sub Hub unlock `replicas: 2+` HA across all 12 services.
- **Database migrations** run through `migrator`. The [SQL directory](microservices/services/monitor/migrations) contains the four v2.0.0 baseline files (`000001`–`000004`, nine schemas including `public` and 73 tables). Forward-only migrations `000005`–`000018` cover personal access tokens, AI Wave 2 and Agent Studio, the HR org chart, **Auth v2 SSO/OTP/OIDC/Passkey/Step-Up**, and v2.2.0 updates across the 12 modules; `000093`–`000097` add atomic call-center settlement, audit event receipts, AI schedule deduplication, runtime schema convergence, and legacy schema parity; `000098`–`000104` deliver the `v2.4.0` 5-phase FreeSWITCH call-center upgrade, AI Agent Foundation Waves 1–4, and IM million-scale rich messaging & offline push.
- **Decoupled media plane**: `freeswitch-cc/` runs a stateless multi-node FreeSWITCH media cluster with Kamailio SBC, `rtpengine`, `coturn`, Go `control-api` (JSON ESL pool + `mod_xml_curl`), and `voicegw` real-time voice AI, reporting signed HMAC CDRs and call-quality telemetry.

---

## Capabilities & Architecture Scope

### Core Platform (7 Microservices + Migrator)

- **Auth v2 & OAuth2/OIDC (`auth`)**: invite-only registration, multi-key JWT rotation & refresh-token family revocation, Argon2id upgrades, CAPTCHA, account and IP login limits, TOTP 2FA with replay protection, **multi-tenant enterprise SSO (OIDC/OAuth2 + 8 presets)**, **email/SMS OTP passwordless login**, **Passkey / WebAuthn passwordless & hardware 2FA**, **platform-wide Step-Up verification**, personal access tokens (`gf_pat_*`), full OAuth2/OIDC (PKCE, `client_credentials`, RS256 `id_token`, RFC 8628 device flow, `end_session`, zero-downtime multi-`kid` JWKS rotation).
- **RBAC, HR Org Chart & Multi-tenancy (`identity`)**: users, roles, visual permission trace graph, departments with **HR hybrid org-chart (dotted-line reporting & hiring headcounts)**, posts, menu sitemap graph, data scopes, shared-schema `tenant_id` isolation, tenant packages and per-tenant hot settings.
- **System, Edge TLS & Codegen (`system`)**: dictionaries, notices, DB hot config with **versioned config snapshots & rollback**, SMS providers/templates, Webhook HMAC debugger & redelivery, ACME HTTP-01 edge TLS lifecycle with Traefik hot reload, and **Ant Design v6 + i18n + Playwright E2E visual code generator for CRUD and related tables**.
- **Audit & Event Bus (`audit`)**: NATS JetStream batch ingestion, concurrent transactional Outbox, outbound signed webhooks, **tamper-evident SHA-256 hash chain & compliance exports**, field-level before/after diff, operation/login/business audit logs and retention policies.
- **File Storage & Excel I/O (`file`)**: MinIO S3 / S3-compatible cloud / local storage abstraction, **5MB resumable chunked uploads (WebCrypto SHA-256 instant upload) & orphan cleanup**, HMAC signed short URLs, safe inline preview, and Excel import/export.
- **Gateway Governance & Observability (`monitor`)**: per-route IP allow/deny lists, rate limits, maintenance mode, alert replay and rollback; built-in alert engine (**on-call ack, one-click silence, scheduled maintenance silence windows**), distributed job heartbeats, Prometheus / Grafana / Alertmanager / Loki / OTel integration.
- **Notification Center (`notify`)**: in-console inbox, email/SMS/voice/bot template engine, **per-user preferences & overnight DND quiet hours**, delivery analytics, 8×16 concurrent Outbox delivery and alert routing.

### Horizontal Infrastructure Engines (5 Microservices)

| Engine | Scope |
|---|---|
| **AI Agent Infra (`ai`)** | **Model Fabric multi-provider routing (OpenAI Responses / Gemini / Anthropic Cache & Thinking + circuit breaker)**, multi-protocol gateway (`/v1/{chat/completions,responses,messages,embeddings,rerank,a2a}` + `sk-gf-*`), **RAG v2 (zero-CGO CJK + multi-dim HNSW + chunk-diff async ingest/OCR + Agentic RAG)**, **Agent Kernel v4 (parallel read tools, HITL write barriers, JSON Schema self-heal, 75% context compaction, long-term memory, sub-agents, official MCP Go SDK, OTel)**, **visual AI DAG Workflow Canvas**, direct agent chat & template-driven Studio (release channels / Playground / LLM-as-Judge) |
| **Workflow & Form Engine (`bpm`)** | Visual approval designer (**Parallel Fork/Join**, **SSRF-safe Webhook & AI pre-review nodes**, conditional routing), dynamic forms (subtables, `visibleWhen` rules, 3-state field permissions), **time-window delegation rules, timeout escalation, batch approvals, A4 print archive & bottleneck analytics**, in-approval editing, return to previous steps, rate-limited reminders, suspend and resume |
| **FreeSWITCH Call Center (`cc` + `freeswitch-cc`)** | **5-phase FreeSWITCH upgrade**: full-event JSON ESL / stateless `mod_xml_curl` / per-call MOS & `coturn` / dual-channel privacy-pause recording with MinIO archiving; **live AI voice copilot (`voicegw` streaming ASR, KB script hints, compliance/sentiment alerts & sub-second streaming AMD)**; **Go+Redis distributed ACD, voice+IM omnichannel agent capacity, predictive dialer & caller-ID pool**; **AI voicebot (`<50ms` barge-in + auto-summary/ticket handoff)**; **Kamailio 5.8 SBC / `rtpengine` stateless multi-node cluster & per-tenant SIP domains** |
| **IM Real-Time Messaging (`im`)** | **Million-scale real-time core (Protocol v2 `sync(after_seq)`, Redis anti-replay tickets, 3-tier embedded WS / Centrifugo edge / JetStream+Sink writes & SLO monitoring)**, **enterprise rich messages (replies, edits, reactions, `@`mentions, delivery cursors)**, **WebRTC voice/video call upgrade**, omnichannel webhooks & offline push devices, **6-platform IM SDK Monorepo (Core / React / Widget / Miniprogram / iOS / Android)**, SDK-powered agent desk & unified AI RAG/QA loop |
| **Ticket & SLA Engine (`ticket`)** | State machine, **drag-and-drop Kanban, templates, quick macros & bulk actions**, **AI copilot triage/summary, CSAT ratings & analytics**, **multi-tenant business-hours SLA (FRT + resolution + overdue escalation)**, auto-routing rules, internal notes, multi-file attachments, one-click escalation from IM — also serves as a clean reference microservice template |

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
| **Gateway & Messaging** | Traefik (ForwardAuth & dynamic policies) · NATS JetStream · Centrifugo · Kamailio SBC / rtpengine · gRPC / Protobuf · OpenAPI 3.1 (697 paths / 864 ops / 1,452 schemas) · SIP.js |
| **Observability & Storage** | Prometheus · Grafana · Alertmanager · Loki / Promtail · OpenTelemetry / Jaeger · MinIO S3 |
| **Delivery & CI** | Docker Compose · Docker Swarm (`start-first`) · Kubernetes (Helm v3 + `cert-manager`) · GitHub Actions · Playwright E2E |

---

## Documentation, Security & Contributing

- [Latest release](https://github.com/SuperiorChuo/gopherforge/releases/latest) · [Changelog](CHANGELOG.md) · [CI](https://github.com/SuperiorChuo/gopherforge/actions/workflows/ci.yml)
- **Docs**: [Getting Started](https://superiorchuo.github.io/gopherforge/docs/en/guide/getting-started.html) · [Architecture](https://superiorchuo.github.io/gopherforge/docs/en/guide/architecture.html) · [Interactive Diagram](https://superiorchuo.github.io/gopherforge/docs/architecture/gopherforge-system-architecture.html?lang=en) · [OpenAPI 3.1](https://superiorchuo.github.io/gopherforge/docs/api-reference.html?lang=en) · [Deployment](https://superiorchuo.github.io/gopherforge/docs/en/reference/deployment.html) · [Kubernetes & Helm](https://superiorchuo.github.io/gopherforge/docs/en/reference/kubernetes.html) · [Benchmarks & SLO](https://superiorchuo.github.io/gopherforge/docs/en/reference/benchmarks.html) · [Upgrading](https://superiorchuo.github.io/gopherforge/docs/en/reference/upgrade.html) · [FAQ](https://superiorchuo.github.io/gopherforge/docs/en/reference/faq.html)
- **Contributing**: [CONTRIBUTING.md](CONTRIBUTING.md) (commit subject and body must be written in Chinese) · [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) · [docs/sync-policy.md](docs/sync-policy.md)
- **Security**: see [SECURITY.md](SECURITY.md). Replace default credentials, `JWT_SECRET`, DB/Redis/MinIO secrets and tighten `CORS_ALLOW_ORIGINS` before production use. Note that optional cookie sessions use `HttpOnly` + `SameSite=Lax` without a general CSRF-token layer; assess cookie-authenticated writes for your deployment.

## License

[MIT](LICENSE)
