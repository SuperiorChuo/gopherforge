---
title: "Code Generator"
description: "GopherForge Code Generator (v2.5.0): generate 10–11 full-stack CRUD files (Go layers, unit tests, AntD v6 + i18n, Playwright E2E, permission migration, optional Traefik snippet) for single, tree, or master-detail tables."
---

# Code Generator

Hosted by **`system-service`** (HTTP `:8084`, `replicas: 2+` HA, `CORE_DB_SCOPE=strict`, introspecting PostgreSQL via `dbscope.System(db)`): pick a table, configure fields, and generate full-stack CRUD code compliant with `v2.5.0` repository conventions (Go layers, unit tests, AntD v6 + `useTranslation()` React page, Playwright E2E spec, i18n snippet, and migration SQL). Console entry: "System → Code Generator" (`/system/codegen`).

<TopologyDiagram variant="codegen" />

## Three modes

| Mode | For | Conventions & output |
|------|------|----------|
| **Single table** | Plain entities | Standard list page + modal form + CRUD API + Go unit test + Playwright E2E |
| **Tree table** | Hierarchies (departments, categories) | Pick parent field (self-referencing, 0 = root), display field, optional sort field; extra `GET /tree` endpoint; delete rejected while children exist |
| **Master-detail** | Order-plus-lines style 1:N | Pick detail table + FK field (auto-suggested); create/update **replace detail rows in one transaction**; detail columns auto-derived |

## Flow (3-step wizard)

1. **Pick a table** — reflected from the database (write your migration first; system tables such as `goose_db_version` are excluded automatically).
2. **Configure fields & target options** — enter module name (lowercase, drives routes/paths), page title, mode, optional **target microservice (`TargetService`, defaults to `system`)**, and **data-scope filtering hook (`EnableDataScope`)**, then configure each column:

   | Option | Description |
   |--------|------|
   | Display label (`label`) | Table header & form label (defaults to column name) |
   | List column (`in_list`) | Whether to show in the data table |
   | Search filter (`in_search`) | Whether to emit a filter field (checked for string columns by default) |
   | Form input (`in_form`) | Whether to render in create/edit modals |
   | Required (`required`) | Frontend form validation flag (**not enforced server-side**—add Go validation manually for hard constraints) |

   Audit columns (`id / created_at / updated_at / deleted_at`) and server-managed `tenant_id` are excluded automatically. Widgets are inferred from types and bindings: numbers → `InputNumber`, booleans → `Switch`, dictionary or FK bindings → `Select`, everything else → `Input`.
3. **Preview, download or write** — inspect diffs per file, download `codegen-<module>.zip`, or write directly in development.

## Delivery modes

| Mode | Description |
|------|------|
| **Preview** | Inspect every generated file and exact diffs against existing wiring files |
| **Download ZIP** | Export the full bundle (`codegen-<module>.zip`) to apply manually |
| **Write into repository** | Writes generated files to disk and patches wiring files — **disabled by default**, see safety warning below |

::: warning Repository write is high-risk and off by default
Enabling it requires all four: `CODEGEN_WRITE_ENABLED=true`, `CODEGEN_REPO_ROOT` pointing at a real repo root, a platform-admin caller, and the `system:codegen:write` permission. Paths are canonicalised (symlinks resolved) and anything escaping the root is rejected (`..`, absolute paths, volume names, backslashes, NUL); writes go through staging + backup + locking.

**Enable in development only** — in production keep it off and use the ZIP download so changes go through normal code review.
:::

A repository snapshot is baked into the image (only the source files the generator reads/patches), so preview and download work out of the box without mounting the host repo.

## Output (10–11 full-stack files)

Generates the exact layered structure used across `v2.5.0` — **10 files** by default, plus an 11th Traefik routing snippet whenever `TargetService != "system"`:

```text
microservices/services/<target>/internal/model/<module>.go                 # GORM model
microservices/services/<target>/internal/dao/<target>/<module>.go          # DAO with bounded .Limit()
microservices/services/<target>/internal/service/<target>/<module>.go      # Service (+ optional data scope hook)
microservices/services/<target>/internal/service/<target>/<module>_test.go # Go unit test scaffold
microservices/services/<target>/internal/api/<target>/<module>.go          # HTTP handler
microservices/web/src/api/<module>.ts                                      # Axios wrapper
microservices/web/src/pages/system/<module>/index.tsx                      # React 19 + AntD v6 + useTranslation() page
microservices/web/e2e/<module>-flow.spec.ts                                # Playwright E2E smoke test
microservices/web/src/i18n/locales/<module>.codegen.json                   # English i18n shard snippet
microservices/services/monitor/migrations/000000_codegen_<module>.sql      # Permission & menu migration template
microservices/services/<target>/<module>.traefik.yml                       # Generated when TargetService != "system"
```

Beyond new files, the generator also **patches four wiring points**: service route registration, the frontend route table, the sidebar layout, and the menu seed. Write mode applies them automatically; download mode displays the exact diffs in preview for manual merge (renumber the placeholder `000000` migration prefix to your next free slot, e.g. `000105`).

Generated code follows every house convention (response envelope, bounded `.Limit(...)` DAO pagination, `tenant_id` / `dbscope`, permission codes, AntD v6 + `useTranslation()`).

## Type mapping

| PostgreSQL | Go | TypeScript |
|------------|----|------------|
| int / bigint / smallint / serial* | `int64` | `number` |
| numeric / decimal / float / double / real | `float64` | `number` |
| bool / boolean | `bool` | `boolean` |
| timestamp* / date / datetime* | `time.Time` | `string` |
| everything else (text / varchar / json…) | `string` | `string` |

Identifier conversion preserves standard acronyms (`id → ID`, `url → URL`, `ip → IP`, `api → API`).

## Relations & dictionaries

- **Many-to-one (`M2Os`)**: Declare foreign-key target tables and display columns to emit relation loading and frontend `<Select>` dropdowns.
- **Many-to-many (`M2Ms`)**: Declare the join table and both foreign keys — generated code handles association CRUD plus multi-select tags in the UI.
- **Dictionary bindings**: Dictionary-bound columns render as dropdowns rather than plain text inputs.
- **Master-detail**: 1:N detail rows are replaced transactionally on create/update.

## Known limits

- No arbitrary multi-table JOIN generation (use master-detail for 1:N, `M2Os` for N:1, `M2Ms` for N:M; write custom SQL for anything else);
- `required` generates frontend form validation only;
- The permission migration ships with a placeholder `000000` number that you must renumber before applying.

## Endpoints

| Method | Path | Permission |
|--------|------|------------|
| GET | `/api/v1/codegen/capabilities` | `system:codegen:list` |
| GET | `/api/v1/codegen/tables` · `/tables/:name/columns` · `/tables/:name/schema` | `system:codegen:list` |
| POST | `/api/v1/codegen/preview` · `/download` | `system:codegen:generate` |
| POST | `/api/v1/codegen/write` | `system:codegen:write` + platform admin + both server switches |
