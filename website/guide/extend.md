---
title: 二次开发：端到端新增业务模块
description: 从脚手架生成、Goose SQL 迁移、dbscope 租户隔离与 fullread 持久层、gatewayauth + OTel 路由、网关与 allinone 挂载、OpenAPI 3.1 强 DTO 到 React 前端页面、i18n 分片与全量验收的完整实战指南。
---

# 二次开发：端到端新增业务模块

GopherForge 的扩展原则是：**底座保持通用，业务以独立领域服务 + 网关声明接入**，同时与 OpenAPI 3.1、多租户隔离、权限菜单与前端三件套保持同一套工程标准。本文以新增一个 `billing`（账单域，监听 `:8099`，Schema `billing_svc`）为例，完整走通从数据库迁移到前端页面与自动化验收的 8 个步骤。

## 第 0 步：先选代码生成器还是脚手架 CLI

- **标准表 CRUD（单表 / 树表 / 主子表）**：直接在控制台「系统工具 → 代码生成」选表配置字段，一键导出符合仓库规范的前后端代码（详见[代码生成器](/modules/codegen)）。
- **独立业务微服务**：使用仓库内置脚手架在统一模块 `microservices/services`（`github.com/go-admin-kit/services`，无需另建 `go.mod`）内生成完整骨架：

```bash
make -C microservices new-service NAME=billing PORT=8099
```

该命令会在 `microservices/services/billing/` 下生成 `cmd/main.go`、`internal/config/config.go`、`internal/api/billing/{routes,server,server_test}.go`、`module/routes.go`、`Dockerfile` 与 `deploy.snippet.yml`。

## 第 1 步：编写 Goose SQL 迁移与权限点种子

使用原子领号脚本在迁移唯一真源 `microservices/services/monitor/migrations/` 中创建迁移文件（详见[数据库、迁移与多租户开发](/guide/database-tenancy)）：

```bash
bash scripts/new-migration.sh add_billing_invoices
```

编辑生成的 `0000XX_add_billing_invoices.sql`：业务表必须建在专属 Schema、带 `tenant_id` 索引、金额统一以**分（`BIGINT`）**存储，并同步幂等播种 RBAC 权限码（约定 `{domain}:{resource}:{action}`）：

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
    ('billing:invoice:read',  '账单查看', 'api', '查询账单列表与详情', 1, NOW(), NOW()),
    ('billing:invoice:write', '账单管理', 'api', '创建与更新账单',     1, NOW(), NOW())
ON CONFLICT (code) DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS billing_svc.billing_invoices;
```

执行静态校验并应用迁移：

```bash
python3 -B scripts/check-migrations.py
DB_HOST=127.0.0.1 make migrate-up
```

## 第 2 步：编写 Model 与 Store（`dbscope.Tenant` + `fullread.All`）

将模型放在 `internal/model/invoice.go`，持久化层放在 `internal/store/billing/store.go`（遵守 `scripts/check-code-layout.sh` 域子包规范）：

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

在 Store 中坚持三条硬规范：**`dbscope.Tenant` Fail-Closed 隔离**、列表查询走 **`pagination.Paginate`**、必须读取完整集合时走 **`fullread.All[T]`**（杜绝无界 `.Find` 与静默 `.Limit(5000)`）：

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

初始化数据库时使用 `dbscope.Open(cfg.DSN())` + `connpool.Apply(db)`，确保自动应用 `PrepareStmtMaxSize=256`、`PrepareStmtTTL=15m`、PG RLS 与连接池护栏。

## 第 3 步：编写 Service 与 Gin API（`gatewayauth` + OTel + 统一信封）

在 `internal/api/billing/routes.go` 中接入 `gatewayauth.RequireReadWritePermissions`（或细粒度 `RequireAnyPermission`）与 `sharedaudit.AuditHeaderMiddleware()`；响应统一走 `shared/pkg/response`：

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

Handler 从受信任网关注入头提取身份，并以标准分页信封返回：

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

- 在 `cmd/main.go` 中接入 `observability.InitTracerFromEnv(ctx, "billing")`、`observability.GinTracing("billing", "request_id")` 与 `metrics.Install(r)`。
- 如需调 `identity-service` 或 `notify-service`，分别复用 `shared/pkg/identityclient` 与 `shared/pkg/internalhttp`（自动透传 W3C `traceparent` 与 `X-Internal-Token`）；如需调外部 Webhook，务必走 `shared/pkg/webhookx`。

## 第 4 步：挂载运行形态与 Traefik 网关标签

### 方式 A：独立微服务接入（推荐业务域）

1. 确认 `billing/module/routes.go` 导出 `MountRoutes(r *gin.Engine)`（脚手架已生成）。
2. 将 `billing-service` 同时补入 **`microservices/docker-compose.yml`**（必须带 `profiles: [compose-fallback]` 与 `127.0.0.1` 回环绑定）和 **`microservices/docker-stack.yml`**（满足 `scripts/check-repo-guards.py` 双文件守卫）：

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
      traefik.http.routers.billing.middlewares: auth-chain          # Swarm stack 中写 auth-chain@docker
      traefik.http.routers.billing-open.rule: "PathPrefix(`/api/v1/billing/health`)"
      traefik.http.routers.billing-open.entrypoints: web,websecure
      traefik.http.routers.billing-open.priority: "110"
      traefik.http.routers.billing-open.middlewares: auth-sanitize  # Swarm stack 中写 auth-sanitize@docker
      traefik.http.services.billing.loadbalancer.server.port: "8099"
    depends_on:
      migrate:
        condition: service_completed_successfully
    networks:
      - go-admin-kit-net
```

::: warning 最常见 404 原因：未同步 Traefik router rule
Traefik 采用显式 `Path()` + 带尾部斜杠的 `PathPrefix()` 路由清单。若新增了顶级路径却未更新 compose / stack 标签，请求会落到 `monitor` 兜底路由返回 404。
:::

### 方式 B：合入 `cmd/allinone`（仅限核心平台扩展）

若扩展属于核心底座域，可在模块下提供 `module/module.go`（导出 `Init` / `Mount` / `StartWorkers`）并在 `microservices/services/cmd/allinone/router.go` 的 `coreModules` 与 `MountModules` 中注册。

## 第 5 步：补充 OpenAPI 3.1 强 DTO 并生成 `schema.d.ts`

1. 在 `microservices/services/monitor/cmd/openapi/main.go` 中导入 `billingmod "github.com/go-admin-kit/services/billing/module"` 并追加 `collectRoutes(billingmod.MountRoutes)`。
2. 在 `microservices/services/monitor/internal/openapi/schemas_billing.go`（**必须全英文，无汉字**）中声明 `BillingInvoice`、`BillingInvoiceCreateRequest`、`BillingInvoicePageEnvelope` 等组件 Schema，并把 `GET /api/v1/billing/invoices` 与 `POST /api/v1/billing/invoices` 绑定到对应请求/响应 `$ref`，最后在 `schemas.go` 的 `domainSchemaSets()` / `domainContractSets()` 注册。
3. 生成规范与前端 TypeScript 契约并验证：

```bash
make -C microservices openapi
cd microservices/services && go test -race -count=1 ./monitor/internal/openapi/...
node --test microservices/tests/openapi-contract.test.mjs
```

## 第 6 步：接入 React 前端、i18n 分片与菜单权限

> 完整前端约定见[页面开发规范](/frontend/page-dev)、[请求层](/frontend/request)、[路由与权限](/frontend/routing)与[国际化指南](/frontend/i18n)。

1. **领域 API 封装（必须放子目录，禁止平铺在 `src/api/` 根下）**：
   创建 `microservices/web/src/api/billing/index.ts`，复用 `request` 与生成的 `schema.d.ts` 类型：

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

2. **列表页组件（`useTableQuery` + 列表页三件套 + `t()`）**：
   新建 `microservices/web/src/pages/billing/invoices/index.tsx`，使用 `useTableQuery` 管理请求/SWR 缓存、`usePermission().hasPerm('billing:invoice:write')` 控制按钮级显隐，并以 message-as-key 方式调用 `t('新建账单')`。
3. **英文 i18n 分片**：
   - 将新增文案写入对应英文分片（如新建 `microservices/web/src/i18n/en/billing.json` 并在 `microservices/web/src/i18n/init.ts` 的 `EnShard`、`SHARD_LOADERS` 与 `domainsForPath` 注册，或归入既有领域分片）。
   - 运行 `cd microservices/web && npm run lint:i18n` 验证零缺失 key。
4. **前端路由、权限守卫与后端菜单种子**：
   - `microservices/web/src/router/index.tsx`：添加懒加载路由 `/billing/invoices`。
   - `microservices/web/src/router/route-permissions.ts`：添加 `'/billing/invoices': 'billing:invoice:read'`。
   - `microservices/services/system/internal/service/system/menu_seed.go`（或通过 SQL 迁移幂等写入 `public.menus`）：添加对应菜单项（注意 `system` 服务的 `route_permissions_test.go` 会自动校验菜单种子与 `ROUTE_PERMISSIONS` 严格一致）。

## 第 7 步：测试、守卫与上线验收清单

按以下顺序跑完端到端验证：

```bash
# 1. 新服务单测（含竞态）+ 架构守卫 + 菜单路由防漂移测试
cd microservices/services
go test -race -count=1 ./billing/... ./shared/... ./system/... ./monitor/internal/openapi/...

# 2. 全仓静态守卫（迁移规则、无界 Find、目录布局、Traefik/Compose 一致性）
cd ../..
bash scripts/verify-checks.sh
bash scripts/scan-unbounded-find.sh --against HEAD

# 3. 前端 lint、i18n、单测与生产构建
cd microservices/web
npm run lint && npm run lint:i18n && npm test && npm run build

# 4. OpenAPI 契约测试与容器实跑探测
cd ..
node --test tests/openapi-contract.test.mjs
docker compose --profile compose-fallback up -d --build billing-service
curl -s http://127.0.0.1:8000/api/v1/billing/health/ready
```

::: tip 提交与文档同步规范
- 本仓库提交标题与正文均要求**全中文**、Conventional 风格（如 `功能（账单服务）：新增账单管理微服务与前端页面`），详见仓库根 `CONTRIBUTING.md`。
- 面向用户的能力或环境变量变更需同步更新 `website/` 文档站（中英双语）与 `CHANGELOG.md` 的 `[Unreleased]` 段落。
:::

## 进阶：接入 BPM 审批流与站内信通知

- **业务挂审批**：无需自研审批状态机——通过 `internalhttp` 调用 `bpm-service` 的 `/internal` 发起端点并注册终态回调即可自动获得会签/或签/超时提醒/流转图能力，详见[审批流 · 业务表单模式接入](/modules/bpm)。
- **发站内信 / 邮件 / 短信**：复用 `shared/pkg/notifyclient` 调用 `notify-service` 模板投递端点，详见[通知中心](/modules/notify)。
