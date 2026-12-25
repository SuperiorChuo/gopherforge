---
title: Multi-tenancy & Packages
description: GopherForge v2.5.0 three-layer multi-tenant isolation (DAO + GORM plugin + 7/7 PostgreSQL FORCE RLS strict), permission packages, and platform-admin tenant acting.
---

# Multi-tenancy & Packages

An enterprise SaaS foundation built in (tenant & package lifecycle hosted by `identity-service` `:8083` / gRPC `:9083`, `replicas: 2+` HA): **shared database + 9 service schemas + 3-layer `tenant_id` isolation (including 7/7 PostgreSQL `FORCE ROW LEVEL SECURITY`)**, tenant-code/subdomain login, and permission packages plus platform-only prefix guards capping per-tenant feature access.

<TopologyDiagram variant="tenant" />

## Three-Layer Defense-in-Depth Isolation

- Every tenant-scoped table carries `tenant_id` (`not null; default:1; index`, included in business unique indexes such as username uniqueness per tenant).
- **Layer 1 (Explicit request scoping)**: services bind tenant scope via **`dbscope.Tenant(db, tenantID)`**; `tenantID == 0` or a mismatch against the request tenant fails closed with **zero SQL round-trips** (`ErrTenantRequired` / `ErrTenantConflict`).
- **Layer 2 (Schema-driven GORM plugin `shared/pkg/tenant`)**: any model with a `tenant_id` column (schema-detected, no allowlist) is automatically guarded across all four lifecycle hooks:
  - **Query** (before Query/Row): automatically appends `WHERE tenant_id = ?`;
  - **Create**: stamps the active `TenantID` when zero;
  - **Update/Delete**: appends tenant scoping to existing WHERE clauses — cross-tenant writes by guessed ID hit nothing while preserving GORM's `ErrMissingWhereClause` guard.
- **Layer 3 (Driver-level 7/7 PostgreSQL `FORCE ROW LEVEL SECURITY`)**: with `GAK_RUNTIME_ROLES=1`, `scripts/ops/provision-db-roles.py` provisions 7 unprivileged `NOBYPASSRLS` roles (`gak_rt_core`/`ai`/`im`/`cc`/`bpm`/`ticket`/`notify`) and defaults **all 7/7 runtime domains to `GAK_DB_SCOPE=strict`**. `dbscope.Open` sets `gak.scope` before every SQL statement — including `Raw()` and `Exec()` — so unmarked queries bind `'deny'` (0 rows / rejected writes) and in-transaction tenant switches are refused.
- Platform-level tables (`tenants`, `tenant_packages`, `permissions`, `menus` — no `tenant_id`) are naturally exempt; background workers, pre-auth lookups, and cross-tenant admin views explicitly opt in via **`dbscope.Worker(db)` / `dbscope.System(db)` / `dbscope.WithCrossTenant(ctx)`** (see [Database & Tenancy](/en/guide/database-tenancy)).

## Login & Tenant Context

1. `tenant_code` is optional at login — empty falls back to the request subdomain (`acme.example.com` → `acme`), then to the `default` tenant. Disabled tenants are rejected.
2. The active tenant ID travels inside JWT claims.
3. After Traefik `auth-chain` verification, the gateway injects `X-Auth-Tenant-ID` (alongside `X-Auth-User-ID`, `X-Auth-Platform-Admin`, `X-Auth-Permissions`, and `X-Auth-Token-Type`) into the forwarded request, feeding DAO scoping, the GORM plugin, and PostgreSQL RLS consistently.

> Backend ports bind to loopback (`SERVICES_BIND_IP=127.0.0.1`), Traefik's `auth-sanitize` strips external `X-Auth-*` headers at the edge, and `internal-api-deny` returns `403` on `/api/v1/*/internal/*` so callers can never spoof tenant context.

## Packages = Permission Bundles

- A package caps the permission set a tenant may grant. `POST /roles/:id/permissions` verifies `assigned ⊆ package` (listing every out-of-bounds code in the error).
- **11 platform-only permission prefixes**: `platformOnlyPermissionPrefixes` (`system:tenant:`, `system:setting:`, `system:edge-cert:`, `system:codegen:`, `system:gateway:`, `monitor:gateway:`, `ai:model:`, etc.) are hard-blocked for non-default tenants during both provisioning and role assignment even when no package is bound (see [RBAC](/en/modules/rbac)).
- Exempt: platform admins; non-default tenants without a bound package remain bound by the 11 platform-only prefixes above.
- **Shrinking a package does not revoke** already-granted permissions — it only blocks new assignments so existing tenant roles never break silently.

## Walkthrough: Onboarding a New Tenant

1. **Create a package** (System → Tenant Packages): define the allowed permission code bundle.
2. **Create a tenant** (System → Tenants): set tenant code/name, bind the package, configure user limits and status.
3. **Provision tenant admins**: platform admins switch context via `X-Act-Tenant-ID` (the console's "Act as tenant" switcher) to create initial roles/users, or hand the tenant code to the tenant administrator.
4. **Verify enforcement**: attempting to grant a permission outside the tenant's package returns an explicit boundary error.

## Endpoint Quick Reference

| Method | Path | Permission | Purpose |
|--------|------|------------|---------|
| GET | `/api/v1/tenants` | `system:tenant:list` | List tenants (keyword/status filters) |
| POST | `/api/v1/tenants` | `system:tenant:create` | Create tenant (code/name/package/user limit/status) |
| GET | `/api/v1/tenants/:id` | `system:tenant:detail` | Tenant details (including user count) |
| PUT | `/api/v1/tenants/:id` | `system:tenant:update` | Update tenant |
| GET | `/api/v1/tenant-packages` | `system:tenant-package:list` | List permission packages |
| GET | `/api/v1/tenant-packages/all` | Same as above | Full package list (for selectors) |
| POST | `/api/v1/tenant-packages` | `system:tenant-package:create` | Create package |
| PUT | `/api/v1/tenant-packages/:id` | `system:tenant-package:update` | Update package |
| DELETE | `/api/v1/tenant-packages/:id` | `system:tenant-package:delete` | Delete package (rejected while tenants are bound) |

Tenant and package management pages (`/system/tenant`, `/system/tenant-packages`) are visible to platform admins only.

## Notes for Extenders

- **Adding tenant-scoped tables**: add a `TenantID uint` column and create an index containing `tenant_id` in the same migration (enforced by `check-migrations.py`); both the GORM plugin and `provision-db-roles.py` RLS policies pick it up automatically.
- **Cross-tenant & pre-auth queries**: never run unscoped queries under `strict` mode; explicitly wrap background jobs, platform views, and pre-auth lookups in `dbscope.Worker(db)` / `dbscope.System(db)` and treat each call site as security-sensitive during review.
- **Raw SQL & RLS**: while the GORM plugin does not rewrite `Raw()`/`Exec()`, production PostgreSQL `FORCE ROW LEVEL SECURITY` still enforces isolation on raw SQL. Always include `WHERE tenant_id = ?` in raw queries to use tenant indexes and keep behavior identical when local dev runs with `GAK_DB_SCOPE=off`.
