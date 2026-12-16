---
description: GopherForge gateway conventions, authentication, pagination, module endpoint references and current OpenAPI 3.1 coverage.
---

# API Reference

All GopherForge APIs go through the **Traefik gateway** with uniform conventions. This page is the hub: general rules + per-module endpoint tables + the machine-readable contract.

## General conventions

| Convention | Detail |
|------------|--------|
| Entry point | Always via the gateway: `http://<gateway>/api/v1/...` (local default `localhost:8000`) — never call service ports directly |
| Auth | `Authorization: Bearer <access_token>`; login via `POST /api/v1/login` (username/password/captcha, optional tenant code), refresh-token rotation |
| Authorization | Gateway `auth-chain` (`auth-sanitize` + ForwardAuth) injects `X-Auth-*` headers; per-endpoint permission codes enforced by service middleware (Bearer JWT fallback on direct calls) |
| Response envelope | Uniform `{ "code": 200, "message": "success", "data": ... }`; list payloads are `{ list, total }` |
| Pagination | `page` / `page_size` query params (default 1 / 10) |

## Per-module endpoint tables

Module docs maintain **endpoint tables with permission codes**, extracted from route registrations: [Auth & Security (Auth v2)](/en/modules/auth) · [RBAC](/en/modules/rbac) · [Multi-tenancy](/en/modules/tenant) · [System & Edge TLS](/en/modules/system) · [Code Generator](/en/modules/codegen) · [Audit Logs](/en/modules/audit) · [File Storage](/en/modules/file) · [Gateway & Observability](/en/modules/observability) · [Notification Center](/en/modules/notify) · [AI Agent Infra](/en/modules/ai) · [Workflow BPM](/en/modules/bpm) · [IM Messaging](/en/modules/im) · [Ticket & SLA](/en/modules/ticket) · [Call Center](/en/modules/cc).

## Machine-readable contract (OpenAPI 3.1)

- **Browse online**: [full-platform interactive OpenAPI 3.1 contract viewer](https://superiorchuo.github.io/gopherforge/docs/api-reference.html) (also built into the console at `/system/api-docs`) — reads the spec straight from the repo's main branch, always in sync with code.
- Source: [`microservices/services/monitor/docs/openapi.json`](https://github.com/SuperiorChuo/gopherforge/blob/main/microservices/services/monitor/docs/openapi.json), generated from code (`make api-contract` generates both OpenAPI and frontend TypeScript types `schema.d.ts`).
- **CI drift gate**: CI fails when contract and code diverge — the contract is enforced, not decorative.

::: tip Coverage (honestly)
The OpenAPI 3.1 contract aggregates **all 12 microservices across 13 tag groups (614+ paths)** — covering all 6 core domains (`auth`, `identity`, `system`, `audit`, `file`, `monitor`), all 6 standalone engines & notify (`notify`, `ai`, `bpm`, `im`, `ticket`, `cc`), and `common` endpoints — with accurate public vs `BearerAuth` security metadata across Auth v2 (SSO, OTP, Passkey, OIDC discovery). `monitor` and `webhooks` ship full typed schemas today, while per-domain DTO schema typing expands incrementally.
:::
