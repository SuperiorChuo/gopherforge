---
title: "Extending: End-to-End Business Feature Tutorial"
description: Step-by-step tutorial to add a new business domain — scaffold CLI, Goose SQL migration, dbscope + fullread store, gatewayauth + OTel API, Traefik & allinone wiring, OpenAPI 3.1 DTOs, React useTableQuery + i18n shard, and verification checklist.
---

# Extending: Add a Business Service

GopherForge keeps the core scaffold generic and plugs new business domains in as **isolated services + explicit gateway labels** sharing the same multi-tenant, OpenAPI 3.1, RBAC, and frontend conventions. This tutorial walks end-to-end through adding a new `billing` domain (`:8099`, schema `billing_svc`) from SQL migration to UI and automated checks.

## Step 0: Choose Code Generator vs Scaffold CLI

- **Standard table CRUD (single / tree / master-detail)**: open "System Tools → Code Generator" in the console to generate backend + frontend code directly from a table (see [Code Generator](/en/modules/codegen)).
- **New domain microservice**: run the built-in scaffold CLI inside the unified `microservices/services` Go module (`github.com/go-admin-kit/services` — no separate `go.mod` needed):

```bash
make -C microservices new-service NAME=billing PORT=8099
```

This generates `microservices/services/billing/` with `cmd/main.go`, `internal/config/config.go`, `internal/api/billing/{routes,server,server_test}.go`, `module/routes.go`, `Dockerfile`, and `deploy.snippet.yml`.

## Step 1: Write a Goose SQL Migration & Seed Permissions

Allocate a unique 6-digit migration number under `microservices/services/monitor/migrations/` (see [Database, Migrations & Multi-Tenant Scoping](/en/guide/database-tenancy)):

```bash
bash scripts/new-migration.sh add_billing_invoices
```

Create the table in its dedicated schema, include a `tenant_id` index in the same migration, store money in **cents (`BIGINT`)**, and idempotently seed RBAC permissions (`{domain}:{resource}:{action}`):

```sql
-- +goose Up
CREATE SCHEMA IF NOT EXISTS billing_svc;

CREATE TABLE IF NOT EXISTS billing_svc.billing_invoices (
    id          BIGSERIAL PRIMARY KEY,
    tenant_id   BIGINT NOT NULL DEFAULT 1,
    invoice_no  VARCHAR(64) NOT NULL,
    amount_fen  BIGINT NOT NULL DEFAULT 0,
    status      VARCHAR(24) NOT NULL DEFAULT 'draft',
    created_by  BIGINT NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_billing_invoices_tenant_status
    ON billing_svc.billing_invoices (tenant_id, status);
CREATE UNIQUE INDEX IF NOT EXISTS uk_billing_invoices_tenant_no
    ON billing_svc.billing_invoices (tenant_id, invoice_no);

INSERT INTO public.permissions (code, name, type, description, status, created_at, updated_at)
VALUES
    ('billing:invoice:read',  'View Invoices',   'api', 'List and inspect invoices', 1, NOW(), NOW()),
    ('billing:invoice:write', 'Manage Invoices', 'api', 'Create and update invoices', 1, NOW(), NOW())
ON CONFLICT (code) DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS billing_svc.billing_invoices;
```

Validate migration rules and apply locally:

```bash
python3 -B scripts/check-migrations.py
DB_HOST=127.0.0.1 make migrate-up
```

## Step 2: Implement Model & Store (`dbscope.Tenant` + `fullread.All`)

Place the GORM model under `internal/model/invoice.go` and persistence logic under `internal/store/billing/store.go` (matching `scripts/check-code-layout.sh`):

```go
// microservices/services/billing/internal/model/invoice.go
package model

import "time"

type Invoice struct {
	ID        uint64    `gorm:"primaryKey" json:"id"`
	TenantID  uint64    `gorm:"column:tenant_id;not null;default:1;index" json:"tenant_id"`
	InvoiceNo string    `gorm:"column:invoice_no;size:64;not null" json:"invoice_no"`
	AmountFen int64     `gorm:"column:amount_fen;not null;default:0" json:"amount_fen"`
	Status    string    `gorm:"column:status;size:24;not null;default:draft" json:"status"`
	CreatedBy uint64    `gorm:"column:created_by;not null;default:0" json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Invoice) TableName() string { return "billing_svc.billing_invoices" }
```

Always enforce **fail-closed `dbscope.Tenant`**, **`pagination.Paginate`** for list endpoints, and **`fullread.All[T]`** for complete-set reads (never unbounded `.Find` or silent `.Limit(5000)`):

```go
// microservices/services/billing/internal/store/billing/store.go
package billing

import (
	"context"

	"github.com/go-admin-kit/services/billing/internal/model"
	"github.com/go-admin-kit/services/shared/pkg/dbscope"
	"github.com/go-admin-kit/services/shared/pkg/fullread"
	"github.com/go-admin-kit/services/shared/pkg/pagination"
	"gorm.io/gorm"
)

type Store struct{ db *gorm.DB }

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) ListInvoices(ctx context.Context, tenantID uint64, status string, page pagination.PageRequest) ([]model.Invoice, int64, error) {
	q := dbscope.Tenant(s.db.WithContext(ctx), tenantID).Model(&model.Invoice{})
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.Invoice
	err := q.Order("id DESC").Scopes(pagination.Paginate(page)).Find(&items).Error
	return items, total, err
}

func (s *Store) ListAllOpenInvoices(ctx context.Context, tenantID uint64) ([]model.Invoice, error) {
	return fullread.All[model.Invoice](
		dbscope.Tenant(s.db.WithContext(ctx), tenantID).
			Model(&model.Invoice{}).
			Where("status = ?", "open").
			Order("id ASC"),
	)
}
```

Open PostgreSQL via `dbscope.Open(cfg.DSN())` and apply `connpool.Apply(db)` so `PrepareStmtMaxSize=256`, `PrepareStmtTTL=15m`, PG RLS, and pool limits are enforced automatically.

## Step 3: Build Service & Gin API (`gatewayauth` + OTel + Response Envelope)

Wire routes in `internal/api/billing/routes.go` using `gatewayauth.RequireReadWritePermissions` (or `RequireAnyPermission`) and `sharedaudit.AuditHeaderMiddleware()`, and respond through `shared/pkg/response`:

```go
// microservices/services/billing/internal/api/billing/routes.go
package billing

import (
	"github.com/gin-gonic/gin"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
)

func (s *Server) RegisterRoutes(r *gin.Engine) {
	r.GET("/api/v1/health/live", s.HealthLive)
	r.GET("/api/v1/health/ready", s.HealthReady)
	r.GET("/api/v1/billing/health/live", s.HealthLive)
	r.GET("/api/v1/billing/health/ready", s.HealthReady)

	protected := r.Group(
		"/api/v1/billing",
		gatewayauth.RequireReadWritePermissions("billing:invoice:read", "billing:invoice:write"),
		sharedaudit.AuditHeaderMiddleware(),
	)
	protected.GET("/invoices", s.ListInvoices)
	protected.POST("/invoices", s.CreateInvoice)
}
```

Extract the gateway-verified actor in handlers and emit the standard paginated envelope:

```go
func (s *Server) ListInvoices(c *gin.Context) {
	id, ok := gatewayauth.IdentityFromGinContext(c)
	if !ok {
		response.Unauthorized(c, "authentication required")
		return
	}
	page := pagination.GetPageRequest(c)
	items, total, err := s.store.ListInvoices(c.Request.Context(), uint64(id.TenantID), c.Query("status"), page)
	if err != nil {
		response.InternalServerError(c, err.Error())
		return
	}
	response.PageSuccess(c, items, total, page.Page, page.PageSize)
}
```

- Wire `observability.InitTracerFromEnv(ctx, "billing")`, `observability.GinTracing("billing", "request_id")`, and `metrics.Install(r)` in `cmd/main.go`.
- Use `shared/pkg/identityclient` and `shared/pkg/internalhttp` for intra-cluster calls (preserving W3C `traceparent` and `X-Internal-Token`), and `shared/pkg/webhookx` for any external webhook URLs.

## Step 4: Mount into Standalone Service / `allinone` & Wire Traefik

### Option A: Standalone Microservice (Recommended for Business Domains)

1. Keep `billing/module/routes.go` exporting `MountRoutes(r *gin.Engine)` (created by the scaffold CLI).
2. Add `billing-service` to **both** `microservices/docker-compose.yml` (with `profiles: [compose-fallback]` and loopback port bind) **and** `microservices/docker-stack.yml` (required by `scripts/check-repo-guards.py`):

```yaml
  billing-service:
    profiles:
      - compose-fallback
    build:
      context: ./services
      dockerfile: billing/Dockerfile
    image: ${IMAGE_PREFIX:-go-admin-kit}-billing-service:${IMAGE_TAG:-latest}
    container_name: go-admin-kit-billing
    restart: unless-stopped
    mem_limit: 128m
    cpus: "0.25"
    environment:
      APP_ENV: ${APP_ENV:-development}
      APP_PORT: 8099
      DB_SEARCH_PATH: billing_svc,public
      DB_HOST: ${GAK_DB_HOST:-go-admin-kit-postgres}
      DB_PORT: "${GAK_DB_PORT:-5432}"
      DB_USER: ${POSTGRES_USER:-postgres}
      DB_PASSWORD: ${POSTGRES_PASSWORD:-123456}
      DB_NAME: ${POSTGRES_DB:-go_admin_kit}
      TZ: ${TZ:-Asia/Shanghai}
    ports:
      - "${SERVICES_BIND_IP:-127.0.0.1}:${BILLING_SERVICE_PORT:-8099}:8099"
    labels:
      traefik.enable: "true"
      traefik.http.routers.billing.rule: "Path(`/api/v1/billing`) || PathPrefix(`/api/v1/billing/`)"
      traefik.http.routers.billing.entrypoints: web,websecure
      traefik.http.routers.billing.priority: "100"
      traefik.http.routers.billing.middlewares: auth-chain          # use auth-chain@docker in docker-stack.yml
      traefik.http.routers.billing-open.rule: "PathPrefix(`/api/v1/billing/health`)"
      traefik.http.routers.billing-open.entrypoints: web,websecure
      traefik.http.routers.billing-open.priority: "110"
      traefik.http.routers.billing-open.middlewares: auth-sanitize  # use auth-sanitize@docker in docker-stack.yml
      traefik.http.services.billing.loadbalancer.server.port: "8099"
    depends_on:
      migrate:
        condition: service_completed_successfully
    networks:
      - go-admin-kit-net
```

::: warning Most common 404 pitfall: stale Traefik router rules
Traefik routes by explicit `Path()` + trailing-slash `PathPrefix()` rules. Any new top-level path omitted from the router labels falls through to `monitor` and returns `404`.
:::

### Option B: Mounting into `cmd/allinone` (Core Platform Extensions Only)

For core platform domains, expose `Init`, `Mount`, and `StartWorkers` in `<svc>/module/module.go` and register the module in `microservices/services/cmd/allinone/router.go`.

## Step 5: Declare OpenAPI 3.1 DTOs & Regenerate `schema.d.ts`

1. Import `billingmod "github.com/go-admin-kit/services/billing/module"` in `microservices/services/monitor/cmd/openapi/main.go` and append `collectRoutes(billingmod.MountRoutes)`.
2. Create `microservices/services/monitor/internal/openapi/schemas_billing.go` (**strictly English-only — zero Han characters**), declaring `BillingInvoice`, `BillingInvoiceCreateRequest`, `BillingInvoicePageEnvelope`, and binding `GET /api/v1/billing/invoices` and `POST /api/v1/billing/invoices`, then register both maps in `schemas.go`.
3. Regenerate the OpenAPI spec and frontend TypeScript definitions:

```bash
make -C microservices openapi
cd microservices/services && go test -race -count=1 ./monitor/internal/openapi/...
node --test microservices/tests/openapi-contract.test.mjs
```

## Step 6: Build the React Page, i18n Shard & Menu Seed

> Read [Page Development](/en/frontend/page-dev), [Request Layer](/en/frontend/request), [Routing & Permissions](/en/frontend/routing), and [Internationalization](/en/frontend/i18n) for complete UI guidelines.

1. **Domain API client (must live in a subdirectory, never flat under `src/api/`)**:
   Create `microservices/web/src/api/billing/index.ts` using `request` and generated `schema.d.ts` types:

   ```ts
   import request from '@/utils/request'
   import type { components } from '@/api/generated/schema'

   export type BillingInvoice = components['schemas']['BillingInvoice']

   export function listInvoices(params: { page: number; page_size: number; status?: string }) {
     return request.get<{ list: BillingInvoice[]; total: number }>('/billing/invoices', { params })
   }

   export function createInvoice(payload: { invoice_no: string; amount_fen: number }) {
     return request.post<BillingInvoice>('/billing/invoices', payload)
   }
   ```

2. **List page (`useTableQuery` + list-page trio + `t()`)**:
   Create `microservices/web/src/pages/billing/invoices/index.tsx` using `useTableQuery` for SWR-backed queries, `TableToolbar` + filter form + `Table`, `usePermission().hasPerm('billing:invoice:write')` for button-level gating, and `t('...')` for user-visible strings.
3. **English i18n shard**:
   - Add English translations to an appropriate shard (or register a new `microservices/web/src/i18n/en/billing.json` in `EnShard`, `SHARD_LOADERS`, and `domainsForPath` in `microservices/web/src/i18n/init.ts`).
   - Run `cd microservices/web && npm run lint:i18n` to verify zero missing keys.
4. **Routing, permission map & menu seed**:
   - `microservices/web/src/router/index.tsx`: register lazy route `/billing/invoices`.
   - `microservices/web/src/router/route-permissions.ts`: map `'/billing/invoices': 'billing:invoice:read'`.
   - `microservices/services/system/internal/service/system/menu_seed.go` (or an idempotent SQL migration on `public.menus`): seed the sidebar menu entry (`system`'s `route_permissions_test.go` verifies strict parity between seeded menus and `ROUTE_PERMISSIONS`).

## Step 7: Tests & Verification Checklist

Run the full verification loop before opening a PR:

```bash
# 1. Service race tests + architecture guard + menu/route parity tests
cd microservices/services
go test -race -count=1 ./billing/... ./shared/... ./system/... ./monitor/internal/openapi/...

# 2. Repository guards (migrations, unbounded Find, layout, Traefik/Compose parity)
cd ../..
bash scripts/verify-checks.sh
bash scripts/scan-unbounded-find.sh --against HEAD

# 3. Frontend lint, i18n, unit tests, and production build
cd microservices/web
npm run lint && npm run lint:i18n && npm test && npm run build

# 4. OpenAPI contract test + container readiness probe
cd ..
node --test tests/openapi-contract.test.mjs
docker compose --profile compose-fallback up -d --build billing-service
curl -s http://127.0.0.1:8000/api/v1/billing/health/ready
```

::: tip Commit & Documentation Conventions
- Repository commits follow Chinese-only titles and bodies in Conventional style — see root `CONTRIBUTING.md`.
- Sync user-facing features or configuration changes into both ZH and EN `website/` docs and `CHANGELOG.md` (`[Unreleased]`).
:::

## Optional Integrations: BPM Approvals & Notifications

- **Approval workflows**: call `bpm-service`'s internal start endpoint via `internalhttp` and expose a terminal-state callback instead of writing custom workflow code — see [Workflow (BPM)](/en/modules/bpm).
- **Inbox / Email / SMS**: dispatch templated notifications via `shared/pkg/notifyclient` — see [Notifications](/en/modules/notify).
