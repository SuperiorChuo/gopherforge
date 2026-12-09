---
description: Capability matrix of GopherForge's 7 core platform services and 5 horizontal infrastructure engines, owning services, and production boundaries.
---

# Module Overview & Matrix

GopherForge v2.0.0 focuses cleanly on two layers: **Platform Core (7 microservices)** (stable contract with a clean 4-file v2.0.0 database baseline and unified gateway `auth-chain` auth) and **Horizontal Infrastructure Engines (5 pluggable microservices)** (composable cross-industry capabilities with zero vertical business baggage).

## Platform Core (7 Microservices)

| Module | Owning Service / Package | Stability | Highlights |
|--------|--------------------------|-----------|------------|
| [Auth & Security](/en/modules/auth) | `auth` | Stable | Login captcha, dual JWT rotation, TOTP 2FA, OAuth2/OIDC server, gateway ForwardAuth |
| [RBAC](/en/modules/rbac) | `identity` + `system` | Stable | Users/roles/permissions/menus/departments/positions; API, button & 6-level data scope |
| [Multi-tenancy & Packages](/en/modules/tenant) | `identity` + `shared` | Stable | Row-level `tenant_id` isolation, permission packages, tenant quotas & lifecycle |
| [System Config & Ops](/en/modules/system) | `system` | Stable | Hot DB settings, dictionaries, notices, SMS, error codes, online users, WS, ACME edge TLS |
| [Code Generator](/en/modules/codegen) | `system` | Stable | Single/tree/master-detail table reflection and full-stack CRUD export |
| [Excel Import/Export](/en/modules/excel) | `shared/pkg/excel` | Stable | Streaming export, template bulk import, partial-success row errors, `ExcelImportModal` |
| [File Service](/en/modules/file) | `file` | Stable | Local / MinIO / S3-compatible storage abstraction, allowlists & thumbnails |
| [Audit Logs](/en/modules/audit) | `audit` | Stable | Operation logs, durable NATS login logs, audit diffs, security events & outbound webhooks |
| [Monitoring & Observability](/en/modules/observability) | `monitor` | Stable | Host/PG/Redis metrics, Traefik gateway governance & replay, job heartbeats, alerts, OTel |
| [Notifications](/en/modules/notify) | `notify` | Stable / Bring your own providers | In-console inbox, multi-channel templates, delivery logs & alert webhook receiver |

## Horizontal Infrastructure Engines (5 Microservices)

These five engines are independently deployable horizontal capabilities that can be mixed and matched per deployment:

| Module | Owning Service | Status & External Boundary | Highlights |
|--------|----------------|----------------------------|------------|
| [AI Agent Infra](/en/modules/ai) | `ai` (embedded worker) | 🧪 Engine / Bring your own LLM keys | AES-GCM multi-model switching, usage & quotas, pgvector Hybrid RAG, Agent Kernel runtime |
| [Workflow (BPM)](/en/modules/bpm) | `bpm` | Stable | Native Go approval engine (joint/any/sequential/branches/timeouts), no-code forms, `auth-chain` |
| [Call Center (CC)](/en/modules/cc) | `cc` + `freeswitch-cc` | 🧪 Engine / Separate media stack | Agents, skill groups, IVR/queues, CDRs & billing reports, contacts & blacklist (separate FreeSWITCH media stack) |
| [Instant Messaging (IM)](/en/modules/im) | `im` | 🧪 Engine | Visitor widget, agent desk, WebSocket messaging, queue routing, KB feedback & ticket handoff |
| [Ticket Engine](/en/modules/ticket) | `ticket` | 🧪 Engine / Reference service template | Ticket lifecycle, transitions, SLAs & event streams (also serves as the reference template for new services) |

> Legacy vertical business modules (CRM, WeChat OA, mock Payments, AI Visibility, and legacy Hermes) remain preserved in the [`v1.1.0`](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0) milestone snapshot so `v2.0.0` stays a clean scaffold.

## Next Steps

- See how services and gateway auth connect → [Architecture](/en/guide/architecture)
- Check gateway conventions & OpenAPI coverage → [API Reference](/en/reference/api)
- Add your own domain service → [Extending: Add a Service](/en/guide/extend)
