---
title: API Reference & OpenAPI 3.1 Specification
description: GopherForge aggregated OpenAPI 3.1.0 contract (615 paths, 767 operations, 1,251 schemas), Traefik auth-chain gateway headers, public/Bearer/PAT/Step-Up routes, response envelopes, error codes, and SDK contract workflow.
---

# API Reference & OpenAPI 3.1 Specification

All 12 GopherForge microservices are exposed exclusively through the **Traefik gateway** (`http://localhost:8000/api/v1/...` locally, or port `18100` in standard Swarm setups) — clients must never call individual service ports directly. This reference covers the **v2.3.0 aggregated OpenAPI 3.1.0 contract**, Traefik `auth-chain` headers, four-tier route security, unified envelopes and error codes, and the strongly typed SDK/contract workflow.

## OpenAPI 3.1 Coverage Overview (`v2.3.0`)

| Metric | Verified Value (`openapi.json`) | Enforcement & Notes |
|---|---:|---|
| Specification & Version | OpenAPI `3.1.0` / `v2.3.0` | `GopherForge Platform API`, aggregating all 12 microservices |
| Paths / Operations | **`615` paths / `767` operations** | `62` public operations (`security` omitted) + `705` `BearerAuth`-protected operations |
| Domain Tags & Schemas | **`13` tags / `1,251` component schemas** | Covers all 6 core modules + 6 standalone business/notify engines + `common` |
| Typing Completeness | **100% typed `200` responses / 100% typed request bodies / `0` dangling `$ref`** | Asserted on every run by `openapi-contract.test.mjs` and Go `coverage_test.go` |
| Wire Footprint | `2.14 MiB` uncompressed → **`92.9 KiB` gzipped** | `Accept-Encoding: gzip` cuts payload by 95.8% (see [Benchmarks](/en/reference/benchmarks)) |

**Interactive Viewers & Live Contract**:

- **Built-In Console UI**: Open `/system/api-docs` inside the admin console (or `GET /api/v1/docs` via the gateway).
- **Public Scalar Reference**: [GopherForge Interactive OpenAPI 3.1 Reference](https://superiorchuo.github.io/gopherforge/docs/api-reference.html) (`website/public/api-reference.html` reads straight from `main`, zero-copy and always in sync).
- **Live Runtime Spec**: `GET /api/v1/openapi.json`; canonical repository source at [`microservices/services/monitor/docs/openapi.json`](https://github.com/SuperiorChuo/gopherforge/blob/main/microservices/services/monitor/docs/openapi.json) (paired with `openapi.yaml`).

## Gateway Auth Chain (`auth-chain`) & Header Conventions

At the Traefik entrypoint, every incoming request first passes `auth-sanitize` to unconditionally strip client-spoofed `X-Auth-*` headers. Authenticated service routes attach **`auth-chain`** (`auth-sanitize` + `auth-verify` ForwardAuth calling `http://go-admin-kit-auth:8082/internal/verify`):

- **Uniform Enforcement Across All Services**: Every business microservice (`identity`, `system`, `audit`, `file`, `monitor`, `notify`, `ai`, `bpm`, `im`, `ticket`, `cc`) routes protected APIs through `auth-chain`, with downstream service middleware enforcing per-endpoint RBAC permission codes (and falling back to Bearer JWT verification on internal calls).
- **Zero-Hop Execution in `allinone-core`**: In dual-mode `allinone-core`, the 6 core domains run `InProcessAuthMiddleware` (`verify.go`) in memory with identical header stripping, token verification, PAT scope narrowing, and 16-shard L1 permission caching — eliminating external `ForwardAuth` HTTP sub-requests.
- **Anonymous Pass-Through & Fail-Closed Downstream**: Credential-free requests pass `verify` with HTTP `200` so public routes work cleanly, while protected downstream handlers reject missing `X-Auth-User-ID` with HTTP `401`.

### Gateway-Injected Trusted Context Headers (`X-Auth-*`)

These **6 headers** are stripped on ingress by `auth-sanitize` and injected upstream only after `auth-verify` (or `InProcessAuthMiddleware`) validates the caller's credentials:

| Header | Value Semantics | Notes |
|---|---|---|
| `X-Auth-User-ID` | Verified numeric user ID | Absent on unauthenticated requests |
| `X-Auth-Username` | Verified username | Used for audit trails, operation logs, and session binding |
| `X-Auth-Tenant-ID` | Normalized active tenant ID (default `1`) | Overridable via `X-Act-Tenant-ID` for platform administrators |
| `X-Auth-Platform-Admin` | `"1"` or `"0"` | For PATs, `"1"` is emitted only if the user is a platform admin **and** the PAT holds wildcard `*` scope |
| `X-Auth-Permissions` | Sorted comma-separated permission codes (max `16 KiB`), or `"*"` for `super_admin` | For PATs, pre-intersected with granted PAT scopes via `RestrictPermissionsHeader` |
| `X-Auth-Token-Type` | Credential class: `"jwt"`, `"cookie"`, or `"pat"` | Lets downstream distinguish console sessions from PATs (role checks use `X-Auth-Permissions: *` plus Redis/DB role cache and deny scoped PATs) |

### Client Request & Distributed Tracing Headers

| Header | Direction | Purpose & Rules |
|---|---|---|
| `Authorization` | Request | `Bearer <access_token>` or Personal Access Token `Bearer gf_pat_<token>`; browser console also supports HttpOnly session cookies |
| `X-Act-Tenant-ID` | Request | Allows platform admins to act inside another tenant ID; ignored for regular users and non-wildcard scoped PATs |
| `X-Step-Up-Token` | Request | Single-use `120s` fresh-verification token (`stepup_*`) bound to `(user_id, tenant_id, scope)` for sensitive actions |
| `X-Device-ID` | Request | Anonymous client device fingerprint used for new-device detection and login risk auditing |
| `traceparent` / `tracestate` / `baggage` | Request | W3C Trace Context propagated across gateway, Go microservices, and outbound webhooks |
| `X-Trace-Id` | Response | Active trace ID echoed back to clients for direct Loki log and Jaeger trace lookup |

## Route Security Tiers: Public, Bearer, PAT & Step-Up

| Security Tier | Credential Requirement | Coverage & Representative Endpoints |
|---|---|---|
| **Public Routes** (62 ops) | Unauthenticated (`security` omitted in OpenAPI) | Auth v2 entry (`/api/v1/login`, `/api/v1/auth/login`, `/api/v1/login/2fa/verify`, `/api/v1/register`, `/api/v1/refresh`, `/api/v1/captcha*`, `/api/v1/password/forgot\|reset`, `/api/v1/auth/otp/*`, `/api/v1/auth/passkeys/status\|login/*\|2fa/*`, `/api/v1/auth/sso/providers\|{slug}/authorize\|callback`, `/api/v1/oauth/providers\|github/*\|wechat/*`), OIDC/OAuth2 discovery & token endpoints (`/api/v1/oauth2/.well-known/openid-configuration`, `jwks`, `token`, `introspect`, `revoke`, `logout`, `device_authorization`), probes/docs/ACME (`/api/v1/health*`, per-engine `/health/*`, `/api/v1/metrics*`, `/api/v1/openapi.json`, `/api/v1/docs`, `/.well-known/acme-challenge/{token}`), IM visitor/widget (`/api/v1/im/widget/config`, `/api/v1/im/visitor/*`), and CC external callbacks (`/api/v1/cc/webhook` HMAC, `/api/v1/cc/cdr` and `/api/v1/cc/cid` Basic/Token) |
| **Protected Business Routes** (705 ops) | `BearerAuth` (JWT access token or active console cookie) | All management and business APIs; authenticated by `auth-chain` and authorized per endpoint via RBAC permission codes, role data scopes, and tenant isolation |
| **Personal Access Tokens** (`gf_pat_*`) | `Authorization: Bearer gf_pat_...` | Designed for automation and CI; effective permissions are `user_permissions ∩ pat_scopes`; scoped PATs cannot use `X-Act-Tenant-ID` or satisfy role-based middleware. **Strictly blocked (`403`) at both ForwardAuth and `RejectPATMiddleware` on account-security endpoints**: `/user/password`, `/user/2fa/*`, `/user/tokens*`, mutating `/user/sessions/*`, `/oauth/bind\|unbind`, `/auth/step-up/*`, `/auth/passkeys/*`, `/auth/sso/admin/*`, mutating `/auth/oauth2/consents/*`, `/oauth2/authorize`, `/oauth2/jwks/rotate`, `/oauth2/device/*`, `/oauth2/clients/*/reset-secret`, `/users/*/password\|reset-password` |
| **Step-Up Protected Routes** | `BearerAuth` + single-use `X-Step-Up-Token` | Query factors via `GET /api/v1/auth/step-up/methods`, then verify via `POST /api/v1/auth/step-up/verify` (password + optional TOTP) or Passkey (`POST /api/v1/auth/step-up/passkey/begin\|finish`) for a `120s` single-use token (consumed atomically via Redis `GETDEL`). Missing, expired, or scope-mismatched tokens return `HTTP 403` with `error_code: "AUTH_STEP_UP_REQUIRED"`. Five defined scopes: `edge-cert-export` (export edge TLS private key), `totp.disable` (disable 2FA), `oauth2.client.rotate_secret` (reset OAuth2 client secret), `pat.create.privileged` (create wildcard/admin/mutating PAT), `sso.provider.manage` (manage enterprise SSO providers) |

## Unified Response Envelope, Pagination & Error Codes

Every JSON API returns the unified `ApiResponse` envelope. Paginated list endpoints accept `page` (default `1`) and `page_size` (default `10`) query parameters and serialize via `response.PageSuccess`:

```json
// Single-resource success (HTTP 200)
{ "code": 200, "message": "success", "data": { "id": 1, "username": "admin" } }

// Paginated list success (HTTP 200)
{ "code": 200, "message": "success", "data": { "list": [], "total": 42, "page": 1, "page_size": 10 } }

// Structured error (HTTP 401 / 403 / 400 / 404 / 429 / 500)
{ "code": 401, "message": "Token has been revoked", "error_code": "AUTH_TOKEN_REVOKED" }
```

### HTTP Status Mapping & Stable `error_code` Catalog

Display copy can be customized live in the console's Error Code Management UI; programmatic clients must always branch on the stable `error_code` field (defined in `microservices/services/shared/pkg/response/error_codes.go`):

| HTTP Status | Default `error_code` | Representative Domain `error_code` Values | Client Handling |
|---:|---|---|---|
| `400` | `BAD_REQUEST` | `AUTH_INVALID_CAPTCHA`, `AUTH_PASSWORD_VALIDATION_FAILED`, `AUTH_PASSWORD_RECENTLY_USED`, `FILE_TOO_LARGE`, `FILE_TYPE_NOT_ALLOWED` | Fix request payload, password policy compliance, or upload limits |
| `401` | `UNAUTHORIZED` | `AUTH_HEADER_MISSING`, `AUTH_HEADER_INVALID`, `AUTH_TOKEN_EXPIRED`, `AUTH_TOKEN_INVALID`, `AUTH_TOKEN_REVOKED`, `AUTH_INVALID_CREDENTIALS`, `AUTH_TOTP_INVALID`, `CONSOLE_LOGIN_REQUIRED` | Rotate via `/api/v1/refresh` on expiry; re-authenticate on revocation/invalid token |
| `403` | `FORBIDDEN` | `AUTH_STEP_UP_REQUIRED`, `AUTH_USER_DISABLED`, `FILE_NOT_FOUND_OR_PERMISSION_DENIED` | Launch Step-Up flow on `AUTH_STEP_UP_REQUIRED`; otherwise verify RBAC grants or PAT restrictions |
| `404` | `NOT_FOUND` | `USER_NOT_FOUND`, `ROLE_NOT_FOUND`, `MENU_NOT_FOUND`, `AI_CONVERSATION_NOT_FOUND`, `AI_DOCUMENT_NOT_FOUND` | Verify resource ID and active tenant context |
| `429` | `TOO_MANY_REQUESTS` | `RATE_LIMITED`, `LOGIN_LOCKED` | Back off per `Retry-After` (Traefik defaults to 100 req/s per IP, burst 200) |
| `500` / `503` | `INTERNAL_SERVER_ERROR` / `SERVICE_UNAVAILABLE` | `AI_NOT_CONFIGURED`, `AI_PROVIDER_ERROR` | Correlate `X-Trace-Id` in Loki/Jaeger or check upstream provider settings |

## All 13 Domain Tags Directory

Counts match `microservices/services/monitor/docs/openapi.json` (`v2.3.0`) exactly, totaling **615 paths / 767 operations**. Follow the module links for permission-annotated endpoint tables:

| OpenAPI Tag | Paths | Operations | Primary Path Prefixes | Module Documentation |
|---|---:|---:|---|---|
| `auth` | 63 | 72 | `/api/v1/auth/*`, `/api/v1/login*`, `/api/v1/oauth*`, `/api/v1/oauth2/*`, `/api/v1/captcha*` | [Auth & Security (Auth v2)](/en/modules/auth) |
| `identity` | 35 | 58 | `/api/v1/users*`, `/api/v1/roles*`, `/api/v1/permissions*`, `/api/v1/departments*`, `/api/v1/posts*`, `/api/v1/tenants*`, `/api/v1/tenant-packages*` | [RBAC](/en/modules/rbac) · [Multi-tenancy](/en/modules/tenant) |
| `system` | 97 | 130 | `/api/v1/menus*`, `/api/v1/dicts*`, `/api/v1/system-settings*`, `/api/v1/notices*`, `/api/v1/sms/*`, `/api/v1/webhooks*`, `/api/v1/edge-certs*`, `/api/v1/codegen/*`, `/api/v1/user/*` | [System & Edge TLS](/en/modules/system) · [Code Generator](/en/modules/codegen) |
| `audit` | 26 | 26 | `/api/v1/login-logs*`, `/api/v1/operation-logs*`, `/api/v1/logs/audit`, `/api/v1/security-events*`, `/api/v1/online-users*` | [Audit Logs](/en/modules/audit) |
| `file` | 22 | 23 | `/api/v1/files*` (chunked uploads, presigned transfer, avatars, generic export) | [File Storage](/en/modules/file) · [Excel Import/Export](/en/modules/excel) |
| `monitor` | 44 | 53 | `/api/v1/monitor/*` (host/DB/Redis telemetry, gateway policies, alert rules, scheduled jobs) | [Observability & Gateway](/en/modules/observability) |
| `notify` | 25 | 30 | `/api/v1/notify/*` (inbox, multi-channel templates, DND preferences, outbox & delivery analytics) | [Notification Center](/en/modules/notify) |
| `ai` | 71 | 92 | `/api/v1/ai/*` (models, quotas, Hybrid RAG knowledge base, chat, Agent Kernel & evals) | [AI Agent Infra](/en/modules/ai) |
| `bpm` | 37 | 43 | `/api/v1/bpm/*` (definitions, instances, approval tasks, delegation, timeout escalation & CC) | [Workflow BPM](/en/modules/bpm) |
| `im` | 60 | 68 | `/api/v1/im/*`, `/im/ws` (visitor widget, agent desk, customer 360, QA & knowledge gaps) | [IM Messaging](/en/modules/im) |
| `ticket` | 27 | 35 | `/api/v1/ticket/*` (state machine, kanban, macros/templates, business-hour SLA & CSAT) | [Ticket & SLA](/en/modules/ticket) |
| `cc` | 97 | 126 | `/api/v1/cc/*` (WebPhone, FreeSWITCH control, billing, outbound risk control & 4D QA) | [Call Center](/en/modules/cc) |
| `common` | 11 | 11 | `/api/v1/health*`, `/api/v1/metrics*`, `/api/v1/openapi.json`, `/api/v1/docs`, `/api/v1/ip/*` | [Observability & Gateway](/en/modules/observability) |

## Real-Time Protocols (WebSocket / SSE) & AI Gateway

Beyond REST JSON APIs, the Traefik gateway exposes three real-time and compatibility channels:

| Channel | Ticket / Auth Mechanism | Representative Endpoints |
|---|---|---|
| **Notification WebSocket** | Exchange Bearer auth for a short-lived one-shot ticket first (never leak long-lived JWTs in WS query strings) | `POST /api/v1/ws/notifications/ticket` → `GET /api/v1/ws/notifications` |
| **IM Support WebSocket** | Agents and visitors mint one-shot tickets before upgrading (annotated with `x-websocket: true` in OpenAPI) | `POST /api/v1/im/agent/ws/ticket`, `POST /api/v1/im/ws/ticket` → `GET /im/ws` |
| **Call Center WebSocket** | Agents mint one-shot tickets for real-time screen-pop and agent state sync (`x-websocket: true`) | `POST /api/v1/cc/ws/ticket` → `GET /api/v1/cc/ws` |
| **AI SSE & OpenAI-Compatible Gateway** | Console chat/Agent streams use `BearerAuth`; external OpenAI-compatible SDKs call the dedicated `ai-gateway` route with API keys | `/v1/chat/completions`, `/v1/embeddings`, `/v1/models`, `/v1/agents/*`, `/api/v1/ai/gateway/*` |

## End-to-End Call Recipes (Login, Pagination, Step-Up & PAT)

```bash
GATEWAY="http://localhost:8000"

# 1) Authenticate to obtain access_token (optional tenant_code & X-Device-ID)
curl -fsS -X POST "$GATEWAY/api/v1/login" \
  -H "Content-Type: application/json" \
  -H "X-Device-ID: dev-cli-01" \
  -d '{"username":"admin","password":"<PASSWORD>","tenant_code":"default"}'

# 2) Query a paginated collection (platform admins may pass X-Act-Tenant-ID)
curl -fsS "$GATEWAY/api/v1/users?page=1&page_size=10" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "X-Act-Tenant-ID: 1"

# 3) Step-Up flow: mint a single-use 120s X-Step-Up-Token, then create a privileged PAT
STEP_UP=$(curl -fsS -X POST "$GATEWAY/api/v1/auth/step-up/verify" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"scope":"pat.create.privileged","current_password":"<PASSWORD>"}' \
  | jq -r '.data.step_up_token')

curl -fsS -X POST "$GATEWAY/api/v1/user/tokens" \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H "X-Step-Up-Token: $STEP_UP" \
  -H "Content-Type: application/json" \
  -d '{"name":"ci-automation","scopes":["system:user:write"],"expires_in_days":30}'
```

## SDK & OpenAPI Contract Workflow

GopherForge treats the aggregated OpenAPI 3.1 spec as the single source of truth for frontend TypeScript types and CI drift checks. Whenever you add or modify an endpoint, follow this four-step loop:

1. **Register Strongly Typed Go DTOs & Route Contracts**: Add schemas and `routeContract` entries in the matching domain file under `microservices/services/monitor/internal/openapi/schemas_*.go` (`schemas_auth.go`, `schemas_identity.go`, `schemas_system.go`, `schemas_audit_file.go`, `schemas_common_monitor.go`, `schemas_ai.go`, `schemas_notify.go`, `schemas_bpm_ticket.go`, `schemas_im.go`, `schemas_cc.go`). Contract metadata must stay English-only (enforced by `TestOpenAPIPackageHasNoHanCharacters`).
2. **Regenerate OpenAPI 3.1 & Frontend TypeScript Types**: Refresh `openapi.json`, `openapi.yaml`, and `microservices/web/src/api/generated/schema.d.ts`.
3. **Run Go Coverage & Node Contract Gates**: Verify 100% typed request/response schemas, zero duplicate definitions, and zero dangling `$ref` pointers.
4. **Commit Synced Artifacts**: The CI drift gate fails immediately if live routes diverge from `openapi.json` or `schema.d.ts`.

```bash
# 1) Aggregate all 12 services into openapi.json / openapi.yaml and sync frontend schema.d.ts
make -C microservices openapi

# 2) Or regenerate frontend TypeScript types standalone
cd microservices/web && npm run api:types

# 3) Run Go OpenAPI coverage tests and the Node contract test gate
(cd microservices/services && go test ./monitor/internal/openapi/...)
node --test microservices/tests/openapi-contract.test.mjs
```

Frontend and TypeScript consumers can import the generated `paths` and `components["schemas"]` directly instead of hand-maintaining duplicate DTOs:

```ts
import type { components, paths } from '@/api/generated/schema'

type LoginBody = components['schemas']['LoginRequest']
type SystemUser = components['schemas']['SystemUser']
type ListUsersResponse = paths['/api/v1/users']['get']['responses']['200']['content']['application/json']
```

::: tip Production Consumption Tip
Always send `Accept-Encoding: gzip` when fetching `/api/v1/openapi.json` (reducing wire transfer from `2.14 MiB` to `92.9 KiB`). For high-concurrency portals or SDK generators, cache behind a CDN or fetch the pinned release tag's static `openapi.json` directly from the repository.
:::
