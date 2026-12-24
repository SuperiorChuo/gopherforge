---
title: 测试、Lint 与 OpenAPI 契约开发
description: GopherForge 后端测试金字塔、internal/testdb 有界读与故障注入、8 组 Go 微基准测试、golangci-lint v2.14.0、OpenAPI 3.1 强 DTO 契约生成、git hooks 守卫与 CI 28-job / Release 24-job 矩阵总览。
---

# 测试、Lint 与 OpenAPI 契约开发

GopherForge 把质量门禁直接内置到日常开发与 CI/Release 流水线中：任何 API 路径、Schema DTO、数据库迁移或依赖边界的漂移都会在本地提交前或 Pull Request 中被机器精确拦截。

## 1. 后端测试金字塔

### 单元测试与竞态检测

所有 12 个 Go 微服务、`shared` 与 `migrator` 统一运行在竞态检测器（`-race`）和关闭缓存（`-count=1`）下：

```bash
# 全量测试（Go 12 服务 + allinone 编译 + 前端 lint/i18n/test/build + OpenAPI 契约测试）
make test

# 在 microservices/services 下针对单个服务或全包跑竞态测试
cd microservices/services
go test -race -count=1 ./shared/...
go test -race -count=1 ./ticket/... ./bpm/...

# 与 CI 一致的跨模块产品验证入口（含 tools/dbdoc 与 freeswitch-cc/control-api）
bash scripts/verify-product.sh all
```

测试依赖组合约定：

- **SQL Mock / 纯内存 SQLite**：DAO 与 Store 单测普遍采用 `github.com/DATA-DOG/go-sqlmock` 或纯 Go SQLite（`github.com/glebarez/sqlite`，零 CGO 依赖），搭配 `github.com/alicebob/miniredis/v2` 验证 Redis 黑名单、限流与缓存失效逻辑。
- **隔离真实集成测试**：PostgreSQL 并发写/审计与 NATS JetStream 持久消费/DLQ 回归通过 `bash scripts/verify-product.sh integration`（传入 `NATS_TEST_URL`、`NOTIFY_TEST_POSTGRES_DSN`、`TICKET_TEST_POSTGRES_DSN`）与 `bash scripts/verify-product.sh object-storage`（MinIO / S3 回归）在独立临时环境执行。

### `internal/testdb`：有界读回归与故障注入

`microservices/services/internal/testdb` 专为验证 `fullread.All[T]` 与无界查询回归设计（仅允许被测试代码导入）：

- **`testdb.Open(t, models...)`**：默认打开内存 SQLite 并开启与生产一致的 `PrepareStmt: true`；测试结束时自动审计 `PreparedStmtDB.Stmts`，一旦发现一次性游标 SQL（`DECLARE gak_fullread_*` / `FETCH FORWARD ` / `CLOSE gak_fullread_*`）泄漏进预编译缓存即失败。传入精确的隔离 PG DSN（`GAK_FULLREAD_TEST_DSN` + `GAK_RELEASE_TEST_CONFIRM=isolated-release-database`）时，为每条用例创建随机临时 Schema 并在清理时 `DROP SCHEMA CASCADE`。
- **`testdb.Batches(t, db, readFn)`**：拦截每条 `FETCH FORWARD` / `SELECT` 回调，断言单次抓取行数严格 `<= fullread.BatchSize`（256）且至少发生 3 次分批抓取，防止日后回退成单次大 `Find`。
- **`testdb.FailLater(t, db, readFn)`**：在首批成功返回后、第二批读取时注入错误，验证业务层绝不泄漏半成品结果。

```go
func TestListAllRulesBounded(t *testing.T) {
    db := testdb.Open(t, &RoutingRule{})
    seedRules(t, db, 600) // > 2 * fullread.BatchSize

    testdb.Batches(t, db, func() {
        got, err := store.ListAllActive(ctx, 1)
        if err != nil || len(got) != 600 {
            t.Fatalf("got %d rules, err=%v", len(got), err)
        }
    })

    testdb.FailLater(t, db, func() {
        got, err := store.ListAllActive(ctx, 1)
        if err == nil || len(got) != 0 {
            t.Fatalf("expected error and zero partial results, got %d err=%v", len(got), err)
        }
    })
}
```

### 8 组 Go 热路径微基准测试与压测套件

仓库提供统一基准测试脚本 **`scripts/bench/run-bench.sh`**，覆盖 8 个核心热路径包：

```bash
# 运行全部 8 组 Go 微基准测试（带 -benchmem）
bash scripts/bench/run-bench.sh go

# 自定义单次基准采样时间，或同时跑 HTTP 基准工具单测
BENCHTIME=2s bash scripts/bench/run-bench.sh all

# 零依赖 Node 只读 HTTP 基准 / k6 压测套件
bash scripts/bench/run-bench.sh http --help
bash scripts/bench/run-bench.sh k6
```

8 组 Go 微基准包清单（`scripts/bench/run-bench.sh`）：

| 编号 | 包路径（`microservices/services/` 下） | 覆盖热路径 |
|------|----------------------------------------|------------|
| 1 | `./shared/pkg/runtimeconfig` | 运行时热配置缓存读取与失效广播 |
| 2 | `./shared/pkg/observability` | OTel HTTP Transport 包装与 `traceparent` 注入 |
| 3 | `./ticket/internal/store/ticket` | 工单持久层与租户作用域查询 |
| 4 | `./bpm/internal/engine` | 审批流节点树推进与条件求值引擎 |
| 5 | `./im/internal/store/im` | IM 会话与消息读写热路径 |
| 6 | `./cc/internal/store/cc` | 呼叫中心话单与坐席状态持久化 |
| 7 | `./notify/internal/store/notify` | 通知模板渲染与投递入队 |
| 8 | `./ai/internal/agentcore` | Agent Kernel 运行时调度与状态流转 |

完整 SLO 与基线数据见[性能基线与 SLO](/reference/benchmarks)。

### `golangci-lint v2.14.0` 静态检查

仓库根目录 `.golangci.yml`（v2 配置格式）启用 **`govet`**、**`ineffassign`**、**`misspell`**（美式英语，保留 DB/API 契约词 `cancelled`/`cancelling`）、**`staticcheck`** 与 **`unused`**，并在 CI 中覆盖全部 Go 模块与服务包（12 个微服务 + `shared` + `migrator` + `freeswitch-cc/control-api` + `microservices/tools/dbdoc`，要求 **0 issues**）：

```bash
# 统一运行 go vet + golangci-lint + 前端 oxlint + i18n 检查
make lint

# 手动对指定目录以 CI 相同配置检查
cd microservices/services/ticket
golangci-lint run --config ../../../.golangci.yml ./...
```

## 2. OpenAPI 3.1 强 DTO 契约工作流

GopherForge 采用**路由采集 + 显式强类型领域 Schema** 聚合生成全平台 OpenAPI 3.1 规范（覆盖 6 核心模块 + 6 横向引擎，`697` 路径、`864` 操作、`13` 标签、`1,452` 强类型组件 Schema，要求 100% 响应强类型、0 悬空 `$ref`、0 非类型化请求体）。

### 标准契约更新闭环

1. **挂载服务路由**：确保服务通过 `module/module.go`（核心域）或 `module/routes.go`（横向引擎）导出路由，并在 `microservices/services/monitor/cmd/openapi/main.go` 中注册。
2. **编写强类型 DTO Schema（纯英文！）**：
   - 在 `microservices/services/monitor/internal/openapi/schemas_<domain>.go`（如 `schemas_auth.go`、`schemas_identity.go`、`schemas_system.go`、`schemas_audit_file.go`、`schemas_common_monitor.go`、`schemas_ai.go`、`schemas_bpm_ticket.go`、`schemas_cc.go`、`schemas_im.go`、`schemas_notify.go`）声明请求与响应 DTO，并将其绑定到对应 `METHOD /api/v1/...` 契约条目。
   - **英文强制约束**：`coverage_test.go` 中的 `TestOpenAPIPackageHasNoHanCharacters` 会拒绝 `internal/openapi/*.go` 中任何中文字符。
3. **重新生成 OpenAPI JSON/YAML 与前端 TypeScript 类型**：

```bash
# 一步聚合 12 服务生成 monitor/docs/openapi.json + openapi.yaml，并生成 web/src/api/generated/schema.d.ts
make -C microservices openapi

# 或分开执行：
cd microservices/services && go run ./monitor/cmd/openapi \
  -output ./monitor/docs/openapi.json \
  -yaml-output ./monitor/docs/openapi.yaml
cd microservices/web && npm run api:types
```

4. **运行契约与覆盖率测试**：

```bash
# Go 侧：无中文、无重复 Schema、无悬空 $ref、全操作 100% 强类型响应/请求校验
cd microservices/services && go test -race -count=1 ./monitor/internal/openapi/...

# Node 侧：校验 openapi.json 聚合完整性与 web/src/api/generated/schema.d.ts 结构
node --test microservices/tests/openapi-contract.test.mjs
```

::: warning 提交前务必同步提交 `openapi.json`
CI 的 `workspace` 作业与 Release 的 `gate-contract` 作业会重新执行 `npm run api:contract` 并检查 `git diff --exit-code -- microservices/services/monitor/docs/openapi.json`。修改了后端路由却未重新生成并提交契约文件会直接阻断合并。
:::

## 3. Git Hooks 与仓库守卫矩阵

通过 `make setup`（执行 `./scripts/install-git-hooks.sh`）将仓库钩子路径指向 `scripts/git-hooks/`：

| 钩子 / 脚本 | 触发时机 | 检查内容 |
|-------------|----------|----------|
| `scripts/git-hooks/pre-commit` | 每次 `git commit` | ① 拦截 `.env`/`.env.local` 与本地台账；② 正则扫描真实云/AI/GitHub 密钥与私钥；③ 增量扫描暂存区无界 GORM `Find`（`scan-unbounded-find.sh --staged`）；④ 暂存迁移 SQL 时触发 `check-migrations.py`；⑤ 软告警删除 `Test*` 或新增 `t.Skip` |
| `scripts/git-hooks/commit-msg` | 每次 `git commit` | 自动剥离 AI 工具追加的 `Co-Authored-By` trailer |
| `scripts/git-hooks/pre-push` | 每次 `git push` | 调用 `scripts/release-hygiene.py --pre-push` 扫描待推送历史边界 |
| `scripts/check-repo-guards.py` | 本地 / CI `workspace` | Traefik 路由覆盖率、Compose `compose-fallback` 隔离、`index.css <= 500` 行棘轮、敏感文件跟踪禁令、活跃文档清洁度（加 `--local` 附加检查 `core.hooksPath` 与 `origin=no_push`） |
| `scripts/check-migrations.py` | pre-commit / CI | 6 位版本号唯一性、`-- +goose Up`、业务表 `*_svc.` Schema 前缀、`tenant_id` 索引与审计表 `reason` 非空默认 |
| `scripts/release-migrations.py` | CI `hygiene` / Release | 冻结 `000001..000018` 历史 SQL SHA-256 不可变性 |
| `scripts/verify-checks.sh` | CI `workspace` | 一次性汇总脚本语法、Python 回归单测（含 `scripts/tests/test_helm_chart.py` Helm 契约与 `scripts/tests/test_runtime_roles.py` 7/7 RLS 角色测试）、`check-migrations.py`、`check-repo-guards.py`、`check-code-layout.sh` 与 `scan-go-modules.py` |

```bash
# 本地提交前一键运行全部仓库守卫
bash scripts/verify-checks.sh
python3 -B scripts/check-repo-guards.py --local
```

## 4. CI（28 Jobs）与 Release（24 Jobs）流水线总览

### CI 流水线（`.github/workflows/ci.yml`，共 28 个执行作业）

| 分组 | 作业（数量） | 验证内容 |
|------|--------------|----------|
| **辅助 Go 模块** | `ancillary-discover` (1) + `ancillary-go` (2：`freeswitch-cc/control-api`、`microservices/tools/dbdoc`) | 自动发现独立 Go 模块，执行 build/vet/race 测试与 `golangci-lint v2.14.0` |
| **仓库与契约守卫** | `hygiene` (1)、`go-mod-cache` (1)、`workspace` (1)、`proto-breaking` (1) | 公开边界、不可变迁移历史、`verify-checks.sh`、OpenAPI 零漂移、Compose/Swarm 校验、Buf Proto 破坏性变更检测 |
| **有状态集成回归** | `object-storage-integration` (2：`minio`、`s3`) + `go-integration` (1) | 临时 MinIO/S3 对象存储回归；PostgreSQL 17 + NATS JetStream 并发与 DLQ 回归 |
| **核心与领域 Go 服务** | `shared-module` (1) + `migrator` (1) + 12 个业务服务 (12) = **14** | 逐模块运行 `go test -race -vet=off -count=1 ./...` 与 `golangci-lint v2.14.0`（`monitor` 另输出覆盖率，`auth` 跑 `auth-api` 验收，`system` 跑 `codegen` 契约测试） |
| **前端与组件测试** | `agent-components` (1) + `micro-frontend` (1) | `npm audit --audit-level=high`、`lint:i18n`、`oxlint`、Node 单测、`tsc -b && vite build`、Playwright 组件/账号/Demo 回归与监控配置校验 |
| **全栈隔离验收** | `integration` (1) + `e2e` (1) | 在独立单节点 CI Swarm 上通过 `docker/bake-action` 构建全栈镜像，执行 `migration-rehearsal`、`npm run smoke:api` 与全链路 Playwright E2E |

### Release 流水线（`.github/workflows/release.yml`，共 24 个执行作业）

推送 `vX.Y.Z` tag 或通过 `workflow_dispatch`（支持 `dry_run=true` 演练与 40 位 `expected_sha` 精确锁定）触发：

| 阶段 | 作业（数量） | 说明 |
|------|--------------|------|
| **1. 元数据与历史校验** | `meta` (1) | 校验 SemVer tag 与 `CHANGELOG.md` 版本段落，执行公开卫生与迁移基线校验，动态生成服务镜像矩阵与 Go 分片矩阵 |
| **2. 发布前门禁** | `gate-go` (5：`services/core`、`services/platform`、`services/ai-im`、`services/biz`、`tools/dbdoc`) + `gate-web` (1) + `gate-contract` (1) = **7** | 按固定 `source_sha` 并行执行 Go `vet/test`、前端测试/构建/账号预览、OpenAPI 与 Compose 契约校验 |
| **3. 双架构镜像构建推送** | `build-push` (**15**：12 个 API 服务 + `migrate` + `frontend` + `allinone`) | 9 路并发构建 `linux/amd64,linux/arm64` 双架构镜像（`$BUILDPLATFORM` 原生交叉编译），推送 `vX.Y.Z`、`sha-<7位>` 与正式版 `latest` 至 GHCR，并附加 OCI Provenance 与 SBOM |
| **4. 创建 Release** | `release` (1) | 复核远端 tag 未漂移，从 `CHANGELOG.md` 提取对应段落与 15 镜像部署清单，创建（或幂等更新）GitHub Release 草稿 |

## 下一步

- 动手完成一个新业务模块从 SQL 迁移到前端页面与测试的端到端实战 → [二次开发：新增业务功能](/guide/extend)
- 查阅性能压测基线与 SLO → [性能基线与 SLO](/reference/benchmarks)
- 查看完整 API 契约说明 → [API 参考](/reference/api)
