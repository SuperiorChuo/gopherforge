---
description: Capability matrix of GopherForge v2.5.0's 7 core platform services and 5 horizontal infrastructure engines, multi-replica HA, 7/7 RLS strict, and production boundaries.
---

# Module Overview & Matrix

GopherForge `v2.5.0` organizes its capabilities into two clean layers: **Platform Core (7 HA multi-replica microservices)** (forward-only migrations `000001`–`000104`, unified gateway `auth-chain` + `internal-api-deny`, mutual-TLS internal gRPC, and 7/7 PostgreSQL RLS `strict`) and **Horizontal Infrastructure Engines (5 pluggable HA microservices)** (composable cross-industry engines with zero vertical business baggage).

## Platform Core (7 Microservices)

| Module | Owning Service / Package | Stability | Highlights |
|--------|--------------------------|-----------|------------|
| [Auth & Security](/en/modules/auth) | `auth` | Stable | Auth v2 (Password/OTP/Passkey/WebAuthn/Enterprise SSO), dual JWT rotation, TOTP 2FA, PATs, Step-Up, OAuth2/OIDC server, ForwardAuth |
| [RBAC](/en/modules/rbac) | `identity` + `system` | Stable | Users/roles/permissions/menus/departments/positions, HR hybrid org-chart canvas, permission trace graph, API/button & 6-level data scope |
| [Multi-tenancy & Packages](/en/modules/tenant) | `identity` + `shared` | Stable | 3-layer isolation (DAO + GORM plugin + 7/7 PostgreSQL `FORCE RLS` `strict`), permission packages & `X-Act-Tenant-ID` acting |
| [System Config & Ops](/en/modules/system) | `system` | Stable | Hot DB settings & rollback snapshots, dicts, notices, SMS, error codes, online users, WS, ACME edge TLS, OpenAPI 3.1 explorer |
| [Code Generator](/en/modules/codegen) | `system` | Stable | Single/tree/master-detail schema reflection exporting 10+ full-stack Go/React/test/i18n/Traefik files |
| [Excel Import/Export](/en/modules/excel) | `shared/pkg/excel` | Stable | Streaming export, template bulk import, partial-success row errors, `ExcelImportModal` |
| [File Service](/en/modules/file) | `file` | Stable | Local / MinIO / S3-compatible storage abstraction, chunked/presigned uploads, allowlists & orphan cleanup |
| [Audit Logs](/en/modules/audit) | `audit` | Stable | Operation logs, durable NATS login logs with transactional receipts, SHA-256 tamper-evident hash chain, compliance export & outbound webhooks |
| [Monitoring & Observability](/en/modules/observability) | `monitor` | Stable | Host/PG/Redis metrics, Traefik gateway topology & replay, alert ack/silence windows, job heartbeats, Prometheus/OTel & `leader.RunSingleton` |
| [Notifications](/en/modules/notify) | `notify` | Stable / Bring your own providers | In-console inbox, multi-channel templates, per-user DND preferences, transactional outbox & alert webhook receiver |

## Horizontal Infrastructure Engines (5 Microservices)

All five engines are independently deployable horizontal capabilities unlocked for `replicas: 2+` multi-replica HA:

| Module | Owning Service | Status & External Boundary | Highlights |
|--------|----------------|----------------------------|------------|
| [AI Agent Infra](/en/modules/ai) | `ai` (embedded worker) | 🧪 Engine / Bring your own LLM keys | Model Fabric multi-provider router, Agent Kernel v4 (memory/sub-agents/MCP/A2A/evals), RAG v2 hybrid search, visual DAG workflow canvas |
| [Workflow (BPM)](/en/modules/bpm) | `bpm` | Stable | Native Go approval engine (parallel gateways/joint/any/webhooks/AI pre-review/delegation/escalation), no-code forms, A4 print, `auth-chain` |
| [Call Center (CC)](/en/modules/cc) | `cc` + `freeswitch-cc` | 🧪 Engine / Separate media stack | Kamailio SBC + stateless FS cluster, MOS & compliant recordings, VoiceGW copilot, distributed ACD & predictive dialer, AI Voicebots, Redis cross-replica WS hub |
| [Instant Messaging (IM)](/en/modules/im) | `im` | 🧪 Engine | Protocol v2 lossless gap recovery, stateless HA, optional Centrifugo + JetStream/Sink pipelines, rich messages/push & 6-platform IM SDK |
| [Ticket Engine](/en/modules/ticket) | `ticket` | 🧪 Engine / Reference service template | Ticket state machine, kanban, macros, business-hour SLA escalation, CSAT & leader election (also serves as the reference template for new services) |

> Legacy vertical business modules (CRM, WeChat OA, mock Payments, AI Visibility, and legacy Hermes) remain preserved in the [`v1.1.0`](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0) milestone snapshot so v2 stays a clean enterprise scaffold.

## Next Steps

- See how services, 7/7 RLS, and zero-trust gateway auth connect → [Architecture](/en/guide/architecture)
- Check gateway conventions & 697-path OpenAPI 3.1 coverage → [API Reference](/en/reference/api)
- Deploy with Docker Swarm or Kubernetes Helm → [Production Deployment](/en/reference/deployment) · [Kubernetes & Helm](/en/reference/kubernetes)
- Add your own domain service → [Extending: Add a Service](/en/guide/extend)
