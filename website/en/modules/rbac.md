---
title: "RBAC & Org Structure"
description: "GopherForge RBAC system (v2.5.0): user-role-permission hierarchy, API/button/6-tier data scopes, HR org chart (user_departments / dept_headcounts), Permission Trace Graph diagnostics, platform-only permission isolation, and Excel bulk import/export."
---

# RBAC

Full **user–role–permission** RBAC provided by **`identity-service`** (HTTP `:8083` / internal gRPC mTLS `:9083`) and **`system-service`** (HTTP `:8084`) under `replicas: 2+` HA and `CORE_DB_SCOPE=strict` PostgreSQL `FORCE RLS` across three granularities (API, button, and data), enhanced in `v2.5.0` with an HR multi-department org chart and headcount planner, interactive permission diagnostics graph, and platform-reserved permission isolation.

<TopologyDiagram variant="rbac" />

## Building blocks

| Object | Notes |
|------|------|
| Users | Multi-department assignments (`user_departments` primary/secondary), multiple positions, enable/disable, strong password policy, Excel import/export |
| Roles | Permission set + 6-level data scope; `super_admin` bypasses checks |
| Permissions | Code convention `{domain}:{resource}:{action}` (e.g., `system:user:create`); platform-only prefixes are isolated from standard tenants |
| Menus | Seeded tree filtered by role; drives the sidebar |
| Departments & Org Chart | Tree with a leader (`leader_user_id`, used by the workflow "department leader" rule) and headcount targets (`dept_headcounts`); interactive org chart via `GraphCanvas` (`GET /api/v1/departments/org-chart`) |
| Positions | Many-to-many with users, selectable in the user form |

## Three granularities

**1. API level** — route middleware verifies the user's permission set, cached in a Redis Set (`user:permissions:<userID>`, 1 h TTL, DB fallback across `users → user_roles → roles → role_permissions → permissions` on miss). `super_admin` and the `*` / `*:*:*` wildcard codes bypass.

**2. Button level** — the frontend `usePermission()` hook controls visibility:

```tsx
const { hasPerm } = usePermission()

{hasPerm('system:user:create') && (
  <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>New user</Button>
)}
{hasPerm('system:user:delete') && (
  <Popconfirm title="Delete this user?" onConfirm={() => handleDelete(record.id)}>
    <Button type="link" danger>Delete</Button>
  </Popconfirm>
)}
```

**3. Data level (data scope)** — the role's `data_scope` is applied by a GORM plugin before list queries (users, files, login/operation logs). Six tiers:

| Value | Scope |
|------|------|
| `all` | All tenant data |
| `department` | Own department only |
| `department_tree` | Own department and all sub-departments |
| `self` | Own records only (default for new roles) |
| `custom` | Explicit department list (`role_data_scope_departments`) |
| `none` | No data visibility |

## Permission diagnostics graph & platform-only isolation

- **Permission Trace Graph (`/system/permission-diagnostics`)**: Administrators holding `system:permission:diagnose` can pick any user + permission code on the interactive `PermissionTraceGraph` (`GraphCanvas`) to trace the exact **User → Role → Permission → Tenant Package Filter → Data Scope** evaluation path and debug access denials in seconds.
- **Platform-only permission prefixes (`platformOnlyPermissionPrefixes`)**: 11 sensitive operator prefixes (`system:tenant:`, `system:tenant-package:`, `system:setting:`, `system:edge-cert:`, `system:codegen:`, `system:gateway:`, `system:monitor:`, `system:job:`, `system:alert:`, `monitor:gateway:`, `ai:model:`) are hard-blocked for non-default tenants during both provisioning and role assignment—even when no tenant package is bound.

## Walkthrough: onboard a teammate

1. **Create a department & headcount** (System → Departments / Org Chart): Add a node under the parent department, configure headcount targets (`dept_headcounts`), and assign a leader if you use the BPM "department leader" rule.
2. **Create a role** (System → Roles): Tick permission points in the tree and select a data scope (e.g., `department_tree`).
3. **Create the user** (System → Users): Enter username and initial password (**8–128 characters containing uppercase, lowercase, and a digit**), attach primary/secondary departments and positions, and assign the role. For bulk onboarding use Excel import below.
4. **Verify & diagnose**: Log in as the new user—only permitted menus render, unauthorized buttons stay hidden, and list rows respect data scope. If anything surprises you, open `/system/permission-diagnostics` to inspect the full resolution graph.

> Permission caches have a 1-hour TTL, but assigning role permissions actively invalidates affected user caches so updates take effect immediately.

## Excel bulk import / export

| Endpoint | Permission | Notes |
|------|--------|------|
| `GET /api/v1/users/import-template` | `system:user:create` | Download `.xlsx` template |
| `POST /api/v1/users/import` | `system:user:create` | Multipart upload (field `file`, ≤ 5 MB) |
| `GET /api/v1/users/export` | `system:user:list` | Export filtered by caller's data scope |

Template columns: username* (unique per tenant), nickname, initial password (leave blank to auto-generate a strong password; manual values must be **8–128 characters with uppercase, lowercase, and a digit**), email, phone, department name (must exist), and status (enabled/disabled). **Partial-success semantics**: a failing row never aborts valid rows; per-row error details are returned for UI review.

## Endpoint quick reference

Six resource groups share the same CRUD shape (`list / create / update / delete` permission codes); representative endpoints:

| Method | Path | Permission | Purpose |
|------|------|--------|------|
| GET | `/api/v1/users` | `system:user:list` | Paginated user list (with data scope) |
| POST | `/api/v1/users` | `system:user:create` | Create user (enforces password strength) |
| PUT | `/api/v1/users/:id` | `system:user:update` | Update user |
| PUT | `/api/v1/users/:id/status` | `system:user:update` | Enable / disable user |
| POST | `/api/v1/users/:id/roles` | `system:user:update` | Assign user roles |
| GET | `/api/v1/roles` · `/roles/all` | `system:role:list` | Paginated roles / full dropdown |
| POST | `/api/v1/roles/:id/permissions` | `system:role:update` | Assign role permissions (bounded by tenant package & platform prefixes; see [Multi-tenancy](/en/modules/tenant)) |
| GET | `/api/v1/permissions/tree` | `system:permission:list` | Permission tree |
| GET | `/api/v1/menus/tree` | `system:menu:list` | Menu tree |
| GET | `/api/v1/departments/tree` · `/departments/org-chart` | `system:department:list` | Department tree & HR org chart (headcount & secondary depts) |
| GET | `/api/v1/posts` | `system:post:list` | Position list |

CRUD endpoints for roles, permissions, departments, and positions mirror users (`POST /api/v1/roles` with `system:role:create`, `DELETE /api/v1/permissions/:id` with `system:permission:delete`, etc.). See the full OpenAPI contract (`make api-contract`).

## Default seed

Initial migrations seed `super_admin` (all permissions, `all` data scope) plus a read-only default role, top-level menus (Dashboard, System, Monitor, Profile), and system sub-menus (Users, Roles, Permissions, Permission Diagnostics, Menus, Departments, Files, Dictionaries, Notices, Online Users, Operation Logs, Login Logs). Default dev credentials are `admin / admin123` (must be rotated in production to comply with the strong password policy).

## Advice for extenders

- Seed new permission codes via SQL migration and grant them to `super_admin`; if a capability is platform-operator-only, register its prefix in `platformOnlyPermissionPrefixes` so tenant admins can never receive it.
- Never hard-code role names in business logic—`super_admin` bypass is handled centrally by middleware; business code checks permission codes only.
- Follow the `{domain}:{resource}:{action}` convention consistently across backend handlers and frontend `usePermission()` calls.
