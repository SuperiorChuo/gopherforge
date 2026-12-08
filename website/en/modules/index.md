---
description: Capability matrix of GopherForge core platform modules and pluggable experimental business domains, owning services, and production boundaries.
---

# Module Overview & Matrix

GopherForge splits its capabilities into two layers: the **Platform Core** (1.x stable contract with forward-only migrations and unified gateway `auth-chain` auth) and **Pluggable Business Domains** (independently deployable domain services, most marked 🧪 Experimental or requiring external provider credentials).

## Platform Core

| Module | Owning Service / Package | Stability | Highlights |
|--------|--------------------------|-----------|------------|
| [Auth & Security](/en/modules/auth) | `auth` | Stable | Login captcha, dual JWT rotation, TOTP 2FA, OAuth2/OIDC server, gateway ForwardAuth |
| [RBAC](/en/modules/rbac) | `identity` + `system` | Stable | Users/roles/permissions/menus/departments/positions; API, button & 6-level data scope |
| [Multi-tenancy & Packages](/en/modules/tenant) | `identity` + `shared` | Stable | Row-level `tenant_id` isolation, permission packages, tenant quotas & lifecycle |
| [System Config & Ops](/en/modules/system) | `system` | Stable | Hot DB settings, dictionaries, notices, SMS, error codes, online users, WS, ACME edge TLS |
| [Code Generator](/en/modules/codegen) | `system` | Stable | Single/tree/master-detail table reflection and full-stack CRUD export |
| [Workflow (BPM)](/en/modules/bpm) | `bpm` | Stable | Native Go approval engine (joint/any/sequential/branches/timeouts), no-code forms, `auth-chain` |
| [Excel Import/Export](/en/modules/excel) | `shared/pkg/excel` | Stable | Streaming export, template bulk import, partial-success row errors, `ExcelImportModal` |
| [File Service](/en/modules/file) | `file` | Stable | Local / MinIO / S3-compatible storage abstraction, allowlists & thumbnails |
| [Audit Logs](/en/modules/audit) | `audit` | Stable | Operation logs, durable NATS login logs, audit diffs, security events & outbound webhooks |
| [Monitoring & Observability](/en/modules/observability) | `monitor` | Stable | Host/PG/Redis metrics, Traefik gateway governance & replay, job heartbeats, alerts, OTel |

## Business Domains (Experimental / Optional)

Domain services are decoupled from the platform core and can be trimmed per deployment. Review API and schema stability before adopting 🧪 Experimental domains in production.

| Module | Owning Service | Status & External Boundary | Highlights |
|--------|----------------|----------------------------|------------|
| [Notifications](/en/modules/notify) | `notify` | Stable / Bring your own providers | In-console inbox, multi-channel templates, delivery logs & alert webhook receiver |
| [AI & Agents](/en/modules/ai) | `ai` (embedded worker) | 🧪 Experimental / Bring your own LLM keys | AI chat, pgvector RAG, AES-GCM multi-model switching, Agent Kernel & quota controls |
| [IM Customer Support](/en/modules/im) | `im` | 🧪 Experimental | Visitor widget, agent desk, queue routing, KB feedback & sensitive-word filtering |
| [Call Center](/en/modules/cc) | `cc` + `freeswitch-cc` | 🧪 Experimental / Separate media stack | Agents, CDRs, billing reports & speech config (FreeSWITCH media stack runs separately) |
| [Sales CRM](/en/modules/crm) | `crm` | 🧪 Experimental | Leads/pools, accounts, contacts, deals, contracts, collections & BPM/IM hooks |
| [WeChat Official Accounts](/en/modules/mp) | `mp` | 🧪 Experimental / WeChat credentials | Accounts, followers, menus, materials, broadcasts & callbacks |
| [Tickets](/en/modules/ticket) | `ticket` | 🧪 Experimental | Ticket lifecycle, transitions, SLAs & participant event streams |
| [AI Visibility](/en/modules/visibility) | `visibility` | 🧪 Experimental / External search sources | Brand SEO rankings & GEO AI answer visibility analytics |
| [Payments (mock)](/en/modules/pay) | `pay` | 🧪 Mock channel only | Orders, cashier, refunds & callbacks (wire real payment gateways yourself) |

## Next Steps

- See how services and gateway auth connect → [Architecture](/en/guide/architecture)
- Check gateway conventions & OpenAPI coverage → [API Reference](/en/reference/api)
- Add your own domain service → [Extending: Add a Service](/en/guide/extend)
