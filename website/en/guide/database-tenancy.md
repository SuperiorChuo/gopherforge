---
title: Database, Migrations & Multi-Tenant Scoping
description: PostgreSQL 18 schema-per-service layout, dbscope.DefaultGORMConfig, fail-closed tenant scoping & RLS, fullread.All bounded reads, unbounded-find guard, Goose migrations, 7 runtime roles, and dbdoc generation.
---

# Database, Migrations & Multi-Tenant Scoping

GopherForge runs on a single PostgreSQL 18 (`pgvector/pgvector:0.8.7-pg18`) instance with **schema-per-service logical isolation**, **fail-closed multi-tenant scoping (application layer + PostgreSQL RLS)**, **bounded batch reads (protecting 256MB containers from OOM)**, and an **immutable forward-only Goose SQL migration pipeline**.

## 1. PostgreSQL 18 Schema Layout & GORM Configuration

### Schema-per-Service Ownership

Tables are organized into `public` plus 8 service-owned schemas. Each service sets `DB_SEARCH_PATH=<domain>_svc,public` in its DSN and explicitly qualifies schema names in SQL migrations and raw table queries:

| Schema | Owning Service(s) | Typical Table Prefixes | Production Runtime Role |
|--------|-------------------|------------------------|-------------------------|
| `public` | `auth`, `identity`, `system`, `file`, shared metadata | `users`, `roles`, `menus`, `tenants`, `outbox_events`, `goose_db_version` | `gak_rt_core` |
| `audit_svc` | `audit-service` | Audit & security event extensions | `gak_rt_core` |
| `monitor_svc` | `monitor-service` | `monitor_*`, `ops_job_heartbeats`, `ops_task_runs`, `scheduled_*` | `gak_rt_core` |
| `ai_svc` | `ai-service` | `ai_*`, `agent_*` (including pgvector embeddings) | `gak_rt_ai` |
| `im_svc` | `im-service` | `im_*` | `gak_rt_im` |
| `cc_svc` | `cc-service` | `cc_*` | `gak_rt_cc` |
| `bpm_svc` | `bpm-service` | `bpm_*` | `gak_rt_bpm` |
| `ticket_svc` | `ticket-service` | `ticket_*` | `gak_rt_ticket` |
| `notify_svc` | `notify-service` | `notify_*` (legacy `public.notify_*` preserved on upgrades) | `gak_rt_notify` |

### Shared GORM Configuration & Connection Pool Guardrails

Open connections through `dbscope.Open(dsn)` (or `database.InitDatabase(cfg)`), which applies `dbscope.DefaultGORMConfig()`:

- `PrepareStmt: true`: caches prepared statements to eliminate parse/plan round-trips on hot queries.
- `PrepareStmtMaxSize`: defaults to **`256`** (`dbscope.DefaultPrepareStmtMaxSize`), overridable via `DB_PREPARE_STMT_MAX_SIZE` so dynamic SQL shapes cannot grow memory indefinitely.
- `PrepareStmtTTL`: defaults to **`15m`** (`dbscope.DefaultPrepareStmtTTL`), overridable via `DB_PREPARE_STMT_TTL` (Go duration string such as `10m`).
- `SkipDefaultTransaction` stays **disabled** deliberately so association writes and `audittrail` callbacks commit atomically.
- Standalone domain services apply `connpool.Apply(db)` (defaults `MaxOpenConns=10`, `MaxIdleConns=5`, overridable via `DB_MAX_OPEN_CONNS` / `DB_MAX_IDLE_CONNS`) to stay within PostgreSQL's `max_connections=300` budget.

## 2. Strict Fail-Closed Tenant Isolation (`shared/pkg/dbscope`)

<TopologyDiagram variant="rls" />

Multi-tenant isolation is enforced in three cooperating layers:

1. **Explicit Request Scoping: `dbscope.Tenant(db, tenantID)`**
   - When `tenantID == 0`, returns a failed session backed by `errConnPool` carrying **`dbscope.ErrTenantRequired`** (`"dbscope: positive tenant_id required"`) with **zero SQL round-trips**.
   - When `tenantID` disagrees with an authenticated tenant already bound on `ctx`, returns **`dbscope.ErrTenantConflict`** (`"tenant argument conflicts with request"`) with **zero SQL round-trips**.
   - Otherwise binds the positive tenant ID onto `tenant.WithContext(ctx, uint(id))` for both the GORM plugin and PostgreSQL RLS.
2. **Schema-Driven GORM Plugin (`shared/pkg/tenant`)**
   - Automatically adds `<table>.tenant_id = ?` on Query / Row / Update / Delete (only when a `WHERE` clause already exists, preserving GORM's `ErrMissingWhereClause` guard) for every model whose schema has a `tenant_id` column, and stamps zero `TenantID` on Create.
3. **Driver-Level PostgreSQL RLS (`GAK_DB_SCOPE=strict|mixed`)**
   - `dbscope.Open` executes `SELECT set_config('gak.scope', $1, false)` before every `ExecContext`, `QueryContext`, `BeginTx`, and prepared-statement execution.
   - **Transaction immutability**: once a transaction begins, its scope is locked; attempting to switch tenants inside the transaction fails immediately (`"cannot change tenant inside a transaction"`).
   - **Modes**:
     - `strict` (**default for all 7/7 runtime domains**: `core`, `ticket`, `bpm`, `notify`, `cc`, `im`, `ai`): unmarked calls bind `gak.scope='deny'`, so PostgreSQL `FORCE ROW LEVEL SECURITY` returns zero rows and rejects unscoped writes.
     - `mixed` (optional compatibility mode): tenant-bound queries (including raw SQL) are isolated by RLS; legacy unmarked calls run with `'worker'`.
     - `off` (local development default): standard driver with no runtime-role check.

### Explicit, Auditable Cross-Tenant Opt-Ins

Reserve cross-tenant execution strictly for **background crons (SLA/retention), outbox dispatchers, platform-admin aggregate views, startup migrations, and pre-auth public/webhook lookups**:

| API | Behavior | Intended Use Cases |
|-----|----------|--------------------|
| `dbscope.Worker(db)` | Marks context with `WithCrossTenant` so PG RLS binds `gak.scope='worker'` | Outbox workers, SLA/retention crons, settlement & reconciliation jobs |
| `dbscope.System(db)` | Alias of `Worker(db)` clarifying platform/system intent | Platform-admin aggregate views, pre-auth tenant/webhook lookups |
| `dbscope.WithCrossTenant(ctx)` | Returns a context carrying `tenant.DisableScope(ctx)` | Passing cross-tenant intent into lower-level DAO/Service calls |
| `dbscope.RequireTenant(ctx)` | Extracts a positive tenant ID or returns `ErrTenantRequired` | Guarding service entrypoints |

### Do / Don't Examples

```go
// ✅ DO: bind dbscope.Tenant with request context on every tenant-scoped query
func (s *OrderStore) ListOrders(ctx context.Context, tenantID uint64, req pagination.PageRequest) ([]Order, int64, error) {
    base := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&Order{})
    var total int64
    if err := base.Count(&total).Error; err != nil {
        return nil, 0, err // fails closed with 0 SQL round-trips if tenantID == 0 or conflicts
    }
    var list []Order
    err := base.Order("id DESC").Scopes(pagination.Paginate(req)).Find(&list).Error
    return list, total, err
}

// ✅ DO: declare dbscope.Worker explicitly for cross-tenant crons with bounded batch sizes
func (s *OrderStore) ScanOverdue(ctx context.Context, now time.Time) ([]Order, error) {
    var batch []Order
    err := dbscope.Worker(s.db.WithContext(ctx)).
        Where("status = ? AND due_at < ?", "open", now).
        Order("id ASC").
        Limit(200).
        Find(&batch).Error
    return batch, err
}

// ❌ DON'T: silently fall back to tenant 1 or run unscoped/unbounded Find
func (s *OrderStore) BadList(ctx context.Context, tenantID uint64) ([]Order, error) {
    if tenantID == 0 {
        tenantID = 1 // DANGEROUS: masks bugs and leaks default tenant data
    }
    var list []Order
    err := s.db.Where("tenant_id = ?", tenantID).Find(&list).Error // DANGEROUS: no dbscope, no Limit
    return list, err
}
```

## 3. Bounded Reads (`fullread.All[T]`) & Unbounded-Find Guard

On `128m`–`256m` containers, unbounded `.Find(&rows)` causes OOM spikes as tables grow, while arbitrary `.Limit(5000)` silently truncates configuration or routing datasets once row counts pass 5,000.

### Choosing the Right Read Pattern

| Use Case | Recommended Pattern | Anti-Pattern |
|----------|---------------------|--------------|
| Paginated list APIs | `pagination.Paginate(req)` (capped at `100` rows/page) | `.Limit(5000)` or missing `Limit` |
| Complete config / dispatch sets | **`fullread.All[T](query)`** (256-row cursor batches) | Unbounded `.Find(&rows)` or silent `Limit(1000)` |
| Dashboards & analytics | **SQL `GROUP BY` / `COUNT` / `SUM` pushdown** | Loading full tables into Go slices to aggregate |

### How `fullread.All[T]` Works (`shared/pkg/fullread`)

- Fixed fetch size: `fullread.BatchSize = 256`.
- **PostgreSQL**: opens a `REPEATABLE READ`, `READ ONLY` transaction with `DECLARE gak_fullread_<n> NO SCROLL CURSOR WITHOUT HOLD FOR ...` and loops `FETCH FORWARD 256`. Every batch reads the same snapshot without deep `OFFSET` scans, and `PreparedStmtTX` is unwrapped locally so single-use cursor SQL never pollutes the shared prepared-statement LRU cache.
- **SQLite** (unit tests): runs inside one transaction ordered stably by primary key or `GROUP BY` columns.
- **Safety checks**: rejects queries with `LIMIT`/`OFFSET`, `Preload`, raw SQL, or `DryRun`. Any failure on a later batch (or commit) returns `nil, err` with zero partial business results.

```go
// ✅ DO: read a complete active ruleset in 256-row batches without silent truncation
rules, err := fullread.All[RoutingRule](
    dbscope.Tenant(db.WithContext(ctx), tenantID).
        Model(&RoutingRule{}).
        Where("enabled = ?", true).
        Order("priority ASC, id ASC"),
)

// ✅ DO: push analytics aggregation down into SQL GROUP BY
type StatusCount struct {
    Status string
    Total  int64
}
var stats []StatusCount
err := dbscope.Tenant(db.WithContext(ctx), tenantID).
    Model(&Ticket{}).
    Select("status, COUNT(*) AS total").
    Group("status").
    Limit(50).
    Scan(&stats).Error
```

### Automated Unbounded-Find Guard (`scripts/scan-unbounded-find.sh`)

Both the `pre-commit` hook and CI scan production Go code for `.Find(&` calls lacking `Limit`, `First`, `Take`, or `Count` in their local window:

```bash
bash scripts/scan-unbounded-find.sh                 # list all candidates in workspace
bash scripts/scan-unbounded-find.sh --against HEAD  # fail (exit 1) on new unbounded Finds vs HEAD
bash scripts/scan-unbounded-find.sh --staged        # check staged changes (used by pre-commit)
```

Only when a query is provably bounded by a finite primary-key `IN (...)` list (e.g., `<= MaxRows`) may you add a justified suppression on the `Find` line or within 8 lines above it:

```go
//nolint:unbounded-find -- primary keys are bounded by MaxRows (<= 100)
if err := query.Find(&rows).Error; err != nil { ... }
```

## 4. Goose Migrations & Production Runtime Roles

### Single Source of Truth & Atomic Number Allocation

All SQL migrations live in **`microservices/services/monitor/migrations/`** and are executed before application startup by the standalone `microservices/services/migrator` binary (`github.com/pressly/goose/v3`).

Allocate new migration numbers atomically with `scripts/new-migration.sh` to avoid parallel branch collisions:

```bash
bash scripts/new-migration.sh add_billing_invoices
# Creates microservices/services/monitor/migrations/000105_add_billing_invoices.sql via noclobber
```

### Mandatory Migration Rules

1. **Naming & Directives**: filename must match `^[0-9]{6}_[a-z0-9_]+\.sql$` and contain `-- +goose Up` (pair with `-- +goose Down` for local rehearsal, while production follows **strict forward-only** discipline — never run `down`/`reset` on released public migrations).
2. **Explicit Business Schema Qualification** (enforced by `scripts/check-migrations.py`):
   - `ai_*` / `agent_*` → `ai_svc.`
   - `bpm_*` → `bpm_svc.`
   - `cc_*` → `cc_svc.`
   - `im_*` → `im_svc.`
   - `notify_*` → `notify_svc.`
   - `ticket_*` → `ticket_svc.`
3. **Tenant Indexes & Non-Empty Audit Reasons** (enforced by `scripts/check-migrations.py`):
   - Every new table containing a `tenant_id` column MUST create an index including `tenant_id` in the same migration.
   - Any new `*_audit` or `*_approvals` table MUST NOT declare `DEFAULT ''` on its `reason` column.
4. **Concurrent Indexing**: place `-- +goose NO TRANSACTION` at the top of the file whenever using `CREATE INDEX CONCURRENTLY`.

```sql
-- +goose NO TRANSACTION
-- +goose Up
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_ticket_tickets_tenant_status
    ON ticket_svc.ticket_tickets (tenant_id, status);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS ticket_svc.idx_ticket_tickets_tenant_status;
```

### Frozen Historical Baseline (`000001..000018`)

Migrations `000001` through `000018` (released in v2.0.0–v2.2.0) have their exact SHA-256 digests frozen in **`scripts/release-migrations.py`** (`v2.2.0-frozen-baseline`). Never edit, rename, delete, or backfill historical numbers — always append forward.

```bash
# Validate naming, schema prefixes, tenant_id indexes, and audit reason rules
python3 -B scripts/check-migrations.py

# Verify 000001..000018 immutable SHA-256 baseline
python3 -B scripts/release-migrations.py
```

### `migrator` Advisory Lock, `lock_timeout=5s` & Rehearsal

`microservices/services/migrator/internal/migrate/runner.go` hardens live DDL execution with:

- **PostgreSQL Session Advisory Lock**: pins a dedicated connection to hold `SELECT pg_advisory_lock(hashtext('gopherforge_schema_migrations'))` (clearing `lock_timeout` on the lock holder so waiting on a peer migrator respects the 10-minute `ctx`), serializing concurrent release runs.
- **DDL `lock_timeout = '5s'`**: sets `SET lock_timeout = '5s'` (and DSN `connect_timeout=10 lock_timeout=5s`) before running Goose so a blocked DDL fails fast instead of piling up production traffic behind lock queues.

Rehearse migrations against a disposable database before release (automatically blocked when `APP_ENV=production`):

```bash
cd microservices/services/migrator
DB_HOST=127.0.0.1 make migrate-rehearse
```

### 7 Restricted Runtime DB Accounts & `GAK_SCHEMA_MODE=verify`

Production services should never connect as `postgres`. After migrations succeed, run the privileged reconciler `scripts/ops/provision-db-roles.py` (applying `scripts/ops/runtime-roles.sql`):

```bash
python3 scripts/ops/provision-db-roles.py --env-file microservices/.env --container go-admin-kit-postgres
```

The provisioner atomically:

1. Creates and verifies **7 unprivileged, RLS-enforced accounts** (`NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS`): `gak_rt_core`, `gak_rt_ai`, `gak_rt_im`, `gak_rt_cc`, `gak_rt_bpm`, `gak_rt_ticket`, `gak_rt_notify` (each with its own generated 64-hex password persisted to `.env`).
2. Grants least-privilege `SELECT/INSERT/UPDATE/DELETE` and sequence `USAGE/SELECT` per schema, rejecting writable `public` schema grants.
3. Enables `ROW LEVEL SECURITY` and installs `gak_scope_v1` (plus scoped `gak_global_read_v1` where required) on all `tenant_id`-scoped tables.
4. Sets `GAK_SCHEMA_MODE=verify` (so `dbschema.StartupDDL` checks `public.goose_db_version` for the required version and forbids application DDL) and defaults **all 7/7 runtime domains (`core`/`ticket`/`bpm`/`notify`/`cc`/`im`/`ai`) to `SCOPE=strict`**.

### Regenerating `reference/database.md` via `tools/dbdoc`

After applying schema migrations locally, regenerate the deterministic schema reference documentation with `microservices/tools/dbdoc`:

```bash
cd microservices/tools/dbdoc

# Regenerate Chinese schema reference
DB_HOST=127.0.0.1 DB_USER=postgres DB_PASSWORD=123456 DB_NAME=go_admin_kit \
  go run . --public --lang zh --out ../../../website/reference/database.md

# Regenerate English schema reference
DB_HOST=127.0.0.1 DB_USER=postgres DB_PASSWORD=123456 DB_NAME=go_admin_kit \
  go run . --public --lang en --out ../../../website/en/reference/database.md
```

## Next Steps

- Learn Traefik ForwardAuth, Auth v2, SSRF defenses, and audit hash chains → [Security, Auth & Audit Conventions](/en/guide/security-dev)
- Review `internal/testdb` bounded-read & failure-injection tests → [Testing, Linting & OpenAPI Contracts](/en/guide/testing-contracts)
- Browse the generated table reference → [Database Schema](/en/reference/database)
