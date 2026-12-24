---
title: Testing, Linting & OpenAPI Contracts
description: GopherForge backend test pyramid, internal/testdb bounded-read & failure-injection tests, 8 Go micro-benchmarks, golangci-lint v2.14.0, OpenAPI 3.1 strong DTO workflow, git hooks, and CI 28-job / Release 24-job matrices.
---

# Testing, Linting & OpenAPI Contracts

GopherForge enforces quality gates across local development, pre-commit hooks, and GitHub Actions so API drift, unbounded queries, schema mistakes, and cross-service coupling are caught automatically before merge.

## 1. Backend Test Pyramid

### Unit Tests & Race Detection

All 12 microservices, `shared`, and `migrator` run under Go's race detector (`-race`) with test caching disabled (`-count=1`):

```bash
# Full suite (12 Go services + allinone build + frontend lint/i18n/test/build + OpenAPI contract tests)
make test

# Targeted race-enabled runs inside microservices/services
cd microservices/services
go test -race -count=1 ./shared/...
go test -race -count=1 ./ticket/... ./bpm/...

# CI-aligned cross-module verification (includes tools/dbdoc and freeswitch-cc/control-api)
bash scripts/verify-product.sh all
```

Standard test doubles and integration suites:

- **Unit layer**: `github.com/DATA-DOG/go-sqlmock` or pure-Go in-memory SQLite (`github.com/glebarez/sqlite`, zero CGO) paired with `github.com/alicebob/miniredis/v2` for Redis blacklist, rate-limit, and cache invalidation tests.
- **Stateful integration layer**: `bash scripts/verify-product.sh integration` (against isolated PostgreSQL + NATS JetStream via `NATS_TEST_URL`, `NOTIFY_TEST_POSTGRES_DSN`, `TICKET_TEST_POSTGRES_DSN`) and `bash scripts/verify-product.sh object-storage` (MinIO and S3 regressions).

### `internal/testdb`: Bounded-Read & Failure-Injection Harness

`microservices/services/internal/testdb` (test-only; never imported by service entrypoints) tests `fullread.All[T]` correctness and catches regressions back to unbounded queries:

- **`testdb.Open(t, models...)`**: opens in-memory SQLite with production `PrepareStmt: true` by default and verifies on cleanup that single-use cursor SQL (`DECLARE gak_fullread_*`, `FETCH FORWARD `, `CLOSE gak_fullread_*`) never leaked into `PreparedStmtDB.Stmts`. With `GAK_FULLREAD_TEST_DSN` + `GAK_RELEASE_TEST_CONFIRM=isolated-release-database`, it provisions a random disposable PostgreSQL schema per test and drops it on cleanup.
- **`testdb.Batches(t, db, readFn)`**: intercepts every `FETCH FORWARD` / `SELECT` callback, asserting `RowsAffected <= fullread.BatchSize` (256) and at least 3 bounded fetches.
- **`testdb.FailLater(t, db, readFn)`**: injects a failure on the second batch after the first succeeds, proving no partial business result escapes.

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

### 8 Go Hot-Path Micro-Benchmark Suites

Run all 8 Go hot-path benchmarks via **`scripts/bench/run-bench.sh`**:

```bash
# Run all 8 Go micro-benchmarks with -benchmem
bash scripts/bench/run-bench.sh go

# Override sampling duration or run harness unit tests + Go benchmarks together
BENCHTIME=2s bash scripts/bench/run-bench.sh all

# Zero-dep Node HTTP read benchmark / k6 load suite
bash scripts/bench/run-bench.sh http --help
bash scripts/bench/run-bench.sh k6
```

The 8 benchmarked packages (`scripts/bench/run-bench.sh`):

| # | Package (`microservices/services/`) | Hot Path Covered |
|---|-------------------------------------|------------------|
| 1 | `./shared/pkg/runtimeconfig` | Cached runtime setting reads & invalidation fan-out |
| 2 | `./shared/pkg/observability` | OTel HTTP transport wrapping & `traceparent` injection |
| 3 | `./ticket/internal/store/ticket` | Ticket persistence & tenant-scoped lookups |
| 4 | `./bpm/internal/engine` | Workflow tree advancement & condition evaluation |
| 5 | `./im/internal/store/im` | IM conversation & message store operations |
| 6 | `./cc/internal/store/cc` | Call-center CDR & agent state persistence |
| 7 | `./notify/internal/store/notify` | Notification template rendering & dispatch queueing |
| 8 | `./ai/internal/agentcore` | Agent Kernel runtime scheduling & step transitions |

See [Benchmarks & SLO](/en/reference/benchmarks) for published baselines and targets.

### `golangci-lint v2.14.0`

The root `.golangci.yml` (v2 format) enables **`govet`**, **`ineffassign`**, **`misspell`** (US locale, allowing DB/API contract literals `cancelled`/`cancelling`), **`staticcheck`**, and **`unused`**. CI enforces **0 issues** across all Go modules and services (12 microservices + `shared` + `migrator` + `freeswitch-cc/control-api` + `microservices/tools/dbdoc`):

```bash
# Run go vet + golangci-lint + frontend oxlint + i18n check
make lint

# Run golangci-lint directly on one service with the repository config
cd microservices/services/ticket
golangci-lint run --config ../../../.golangci.yml ./...
```

## 2. OpenAPI 3.1 Strong DTO Contract Workflow

GopherForge aggregates routes from all 6 core modules + 6 horizontal engines into a single OpenAPI 3.1 document (`697` paths, `864` operations, `13` tags, `1,452` strongly typed component schemas, `100%` typed 200 responses, `0` dangling `$ref`s, `0` untyped request bodies).

### End-to-End Contract Update Steps

1. **Mount service routes**: expose routes via `module/module.go` (core domains) or `module/routes.go` (horizontal engines) and wire them in `microservices/services/monitor/cmd/openapi/main.go`.
2. **Declare strong DTO schemas (English-only!)**:
   - Add domain schemas and `METHOD /api/v1/...` route contracts in `microservices/services/monitor/internal/openapi/schemas_<domain>.go` (`schemas_auth.go`, `schemas_identity.go`, `schemas_system.go`, `schemas_audit_file.go`, `schemas_common_monitor.go`, `schemas_ai.go`, `schemas_bpm_ticket.go`, `schemas_cc.go`, `schemas_im.go`, `schemas_notify.go`).
   - **English-only guard**: `TestOpenAPIPackageHasNoHanCharacters` in `coverage_test.go` fails `go test` if any Han character appears in `internal/openapi/*.go`.
3. **Regenerate OpenAPI artifacts and frontend TypeScript types**:

```bash
# Aggregate all 12 services into monitor/docs/openapi.{json,yaml} and regenerate web/src/api/generated/schema.d.ts
make -C microservices openapi

# Or step by step:
cd microservices/services && go run ./monitor/cmd/openapi \
  -output ./monitor/docs/openapi.json \
  -yaml-output ./monitor/docs/openapi.yaml
cd microservices/web && npm run api:types
```

4. **Verify contract tests**:

```bash
# Go contract & coverage tests (English-only, zero duplicates, zero dangling refs, 100% typed ops)
cd microservices/services && go test -race -count=1 ./monitor/internal/openapi/...

# Node contract test validating openapi.json and web/src/api/generated/schema.d.ts
node --test microservices/tests/openapi-contract.test.mjs
```

::: warning Always commit regenerated `openapi.json`
Both CI (`workspace`) and Release (`gate-contract`) run `npm run api:contract` followed by `git diff --exit-code -- microservices/services/monitor/docs/openapi.json`. Uncommitted contract drift fails the build.
:::

## 3. Pre-Commit Hooks & Repository Guards

Running `make setup` installs `scripts/git-hooks/` via `git config core.hooksPath`:

| Hook / Script | Trigger | Enforced Rules |
|---------------|---------|----------------|
| `scripts/git-hooks/pre-commit` | Every `git commit` | ① Blocks staged `.env`/`.env.local` and internal ledgers; ② Scans added lines for API keys & private keys; ③ Runs incremental unbounded-Find check (`scan-unbounded-find.sh --staged`); ④ Runs `check-migrations.py` when SQL migrations are staged; ⑤ Warns on deleted `Test*` or added `t.Skip` |
| `scripts/git-hooks/commit-msg` | Every `git commit` | Strips AI-generated `Co-Authored-By` trailers automatically |
| `scripts/git-hooks/pre-push` | Every `git push` | Runs `scripts/release-hygiene.py --pre-push` across the outgoing commit range |
| `scripts/check-repo-guards.py` | Local / CI `workspace` | Traefik router parity in `docker-stack.yml`, `compose-fallback` profile gating, `index.css <= 500` lines ratchet, forbidden tracked files, stale doc refs (`--local` also verifies `core.hooksPath` and `origin=no_push`) |
| `scripts/check-migrations.py` | pre-commit / CI | Unique 6-digit versions, `-- +goose Up`, explicit `*_svc.` schemas, `tenant_id` indexes, non-empty audit `reason` |
| `scripts/release-migrations.py` | CI `hygiene` / Release | Verifies immutable SHA-256 baseline for `000001..000018` |
| `scripts/verify-checks.sh` | CI `workspace` | Runs shell syntax checks, Python guard tests (including `scripts/tests/test_helm_chart.py` Helm contracts and `scripts/tests/test_runtime_roles.py` 7/7 RLS role tests), `check-migrations.py`, `check-repo-guards.py`, `check-code-layout.sh`, and `scan-go-modules.py` |

```bash
# Run all repository guards locally before opening a PR
bash scripts/verify-checks.sh
python3 -B scripts/check-repo-guards.py --local
```

## 4. CI (28 Jobs) & Release (24 Jobs) Matrices

### CI Workflow (`.github/workflows/ci.yml` — 28 Jobs)

| Group | Jobs (Count) | Scope |
|-------|--------------|-------|
| **Ancillary Go Modules** | `ancillary-discover` (1) + `ancillary-go` (2: `freeswitch-cc/control-api`, `microservices/tools/dbdoc`) | Discovers standalone Go modules; runs build, vet, race tests, and `golangci-lint v2.14.0` |
| **Hygiene & Contracts** | `hygiene` (1), `go-mod-cache` (1), `workspace` (1), `proto-breaking` (1) | Public boundary, immutable migrations, `verify-checks.sh`, OpenAPI drift, Compose/Swarm checks, Buf proto breaking-change detection |
| **Stateful Integrations** | `object-storage-integration` (2: `minio`, `s3`) + `go-integration` (1) | Disposable MinIO/S3 object storage regressions; PostgreSQL 17 + NATS JetStream concurrency & DLQ tests |
| **Core & Domain Go Services** | `shared-module` (1) + `migrator` (1) + 12 API services (12) = **14** | Per-service `go test -race -vet=off -count=1 ./...` and `golangci-lint v2.14.0` (plus coverage on `monitor`, `auth-api` acceptance on `auth`, codegen contract on `system`) |
| **Frontend & UI Components** | `agent-components` (1) + `micro-frontend` (1) | `npm audit --audit-level=high`, `lint:i18n`, `oxlint`, unit tests, `tsc -b && vite build`, Playwright component/account/demo tests, monitoring config tests |
| **Full-Stack Isolated Acceptance** | `integration` (1) + `e2e` (1) | Dedicated single-node CI Swarm built via `docker/bake-action`, running `migration-rehearsal`, `npm run smoke:api`, and Playwright E2E through Traefik |

### Release Workflow (`.github/workflows/release.yml` — 24 Jobs)

Triggered by pushing a `vX.Y.Z` tag or manually via `workflow_dispatch` (supporting `dry_run=true` rehearsal pinned to a 40-char `expected_sha`):

| Stage | Jobs (Count) | Scope |
|-------|--------------|-------|
| **1. Metadata & Verification** | `meta` (1) | Validates SemVer tag, `CHANGELOG.md` section, public hygiene, and immutable migrations; emits image & Go shard matrices |
| **2. Pre-Release Gates** | `gate-go` (5: `services/core`, `services/platform`, `services/ai-im`, `services/biz`, `tools/dbdoc`) + `gate-web` (1) + `gate-contract` (1) = **7** | Runs `go vet`/`go test`, frontend lint/test/build/account preview, and OpenAPI + Compose contract gates pinned to `source_sha` |
| **3. Multi-Arch Build & Push** | `build-push` (**15**: 12 API services + `migrate` + `frontend` + `allinone`) | 9-way parallel `linux/amd64,linux/arm64` builds (`$BUILDPLATFORM` native cross-compile) pushed to GHCR with `vX.Y.Z`, `sha-<7char>`, and stable `latest` tags plus OCI provenance & SBOM |
| **4. GitHub Release** | `release` (1) | Re-verifies remote tag SHA, extracts `CHANGELOG.md` notes plus the 15-image deployment table, and creates or updates a draft GitHub Release |

## Next Steps

- Walk through adding a full business feature from SQL migration to UI and tests → [Extending: Add a Business Service](/en/guide/extend)
- Review published latency & throughput baselines → [Benchmarks & SLO](/en/reference/benchmarks)
- Inspect the generated OpenAPI endpoint catalog → [API Reference](/en/reference/api)
