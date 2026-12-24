---
title: Backend Engineering & Shared Packages
description: Standard Go microservice layout, dual-mode allinone mounting, bootstrap router & graceful shutdown, unified response envelope, tracing propagation, full shared/pkg reference, and architecture guards.
---

# Backend Engineering & Shared Packages

All 12 GopherForge microservices, `migrator`, `cmd/allinone`, `cmd/scaffold`, and the `shared` library live inside a single Go module: **`github.com/go-admin-kit/services`** (`microservices/services/go.mod`, Go `1.27.5`). Domain boundaries are enforced continuously by AST tests (`shared/arch_guard_test.go`) and repository guards (`scripts/check-code-layout.sh`, `scripts/check-repo-guards.py`).

## 1. Standard Go Microservice Layout & Dual-Mode Mounting

Generate a compliant skeleton for any new service with the built-in scaffold CLI:

```bash
make -C microservices new-service NAME=billing PORT=8099
# Equivalent to:
cd microservices/services && go run ./cmd/scaffold new service billing --port 8099
```

Both core platform services (`auth`, `identity`, `system`, `audit`, `file`, `monitor`) and horizontal engines (`ai`, `im`, `cc`, `bpm`, `ticket`, `notify`) share a consistent internal structure:

```text
microservices/services/<service>/
├── cmd/
│   └── main.go                    # Standalone entrypoint: config, DB/Redis, tracing, HTTP/gRPC, graceful shutdown
├── module/
│   ├── module.go                  # Core dual-mode hooks: Init / Mount / RegisterBeforeRateLimit / StartWorkers / RegisterGRPC
│   └── routes.go                  # Engine route hook: MountRoutes(*gin.Engine) for zero-DB OpenAPI aggregation
├── internal/
│   ├── api/<domain>/              # Gin handlers, request binding, DTO mapping, RegisterRoutes
│   ├── service/<domain>/          # Business orchestration, state machines, cross-service coordination
│   ├── dao/<domain>/              # Core persistence layer (GORM + dbscope + fullread)
│   ├── store/<domain>/            # Engine persistence layer (bpm/cc/im/notify/ticket)
│   ├── model/                     # Domain GORM models (business tables carry tenant_id)
│   └── config/                    # Env / Swarm-secret config loader and startup validation
└── Dockerfile                     # Custom asset services keep a local Dockerfile; others share services/Dockerfile
```

::: warning Enforced Code Layout Guard (`scripts/check-code-layout.sh`)
- `cc`, `im`, `notify`, and `ticket` MUST NOT place `.go` files directly under `internal/api/` or `internal/store/` — place them inside `internal/api/<svc>/` and `internal/store/<svc>/`.
- `ai` MUST NOT place `.go` files directly under `internal/service/`.
- Cross-service imports of another service's `internal/` packages are blocked by `shared/arch_guard_test.go`; promote shared contracts to `shared/pkg/` or `api/gen/`.
:::

### Dual-Mode `cmd/allinone` Mounting

`cmd/allinone` composes the 6 core domains solely through each service's `module/` package, preserving 100% standalone deployability while removing network ForwardAuth hops:

- `module.Mount(router, deps)`: registers domain HTTP routes onto the shared `*gin.Engine` (setting `deps.SkipHealthRoutes = true` so `/api/v1/health/*` is mounted once at the composition root).
- `module.RegisterBeforeRateLimit(router, deps)`: registers low-latency internal probes before rate limiting (such as `auth`'s `GET /internal/verify` and `monitor`'s gateway policy endpoint).
- `module.StartWorkers(ctx, deps)`: runs per-replica listeners (cache invalidation, async oplog, WS bridge); cluster-singleton jobs run behind distributed leader election in `cmd/allinone/leadership.go`.
- `module.RegisterGRPC(srv, db)`: binds internal gRPC servers on `:9081` (monitor), `:9082` (audit), and `:9083` (identity).

## 2. Router Bootstrap, Middleware Order & Graceful Shutdown

`shared/pkg/bootstrap` centralizes Gin initialization, CORS policy, OpenTelemetry startup, and pre-drain HTTP shutdown.

### Exact Middleware Order in `bootstrap.NewRouter`

`bootstrap.NewRouter(opts)` (`microservices/services/shared/pkg/bootstrap/bootstrap.go`) wires middleware in a deterministic order:

1. **Trusted Proxies**: `router.SetTrustedProxies(opts.TrustedProxies)` so `c.ClientIP()` resolves real clients behind Traefik.
2. **Prometheus `/metrics`**: when `InstallMetrics: true` and `METRICS_ENABLED != false`, installs `metrics.Install(router)` first (keeping `/metrics` outside logging and rate limits) and attaches `sqlDB.Stats`.
3. **`middleware.RequestID(header)`**: propagates or generates `X-Request-ID` and stores `request_id` on Gin context.
4. **`observability.GinTracing(serviceName, "request_id")`**: extracts W3C `traceparent`/`baggage`, opens a `SpanKindServer` span, sets `trace_id`, and writes the `X-Trace-Id` response header.
5. **Optional `MetricsMW`**: service-specific metric middleware when needed.
6. **`middleware.SecurityHeaders(enabled, hsts)`**: sets `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy`, `Permissions-Policy`, `X-XSS-Protection: 0`, and optional HSTS.
7. **`middleware.Recovery()`**: recovers panics into structured error logs.
8. **`opts.BeforeRateLimit(router)`**: registers health probes and internal endpoints exempt from rate limiting.
9. **`opts.RateLimiter`** (optional): static or dynamic runtime-config rate limiting.
10. **`middleware.RequestLogger()`**: structured Zap access logs correlated with `request_id` and `trace_id`.
11. **`middleware.ErrorHandler()`** followed by `opts.AfterError`.
12. **`bootstrap.SetupCORS(router, env, opts.CORS)`**: in `development`, allows configured origins plus `localhost`/`127.0.0.1`/`::1`; in `production`, rejects wildcard `*` whenever `AllowCredentials: true` (fail-closed).

### Health Probes, Prometheus `/metrics` & `SHUTDOWN_DRAIN_SECONDS`

- **Probes (`shared/pkg/health`)**:
  - `GET /api/v1/health/live`: process liveness only (zero DB/Redis I/O).
  - `GET /api/v1/health/ready`: pings PostgreSQL (with pool stats) and Redis with a 5s timeout each; returns `HTTP 503` on failure and redacts raw backend errors to `"unavailable"`.
  - `GET /api/v1/health/check`: returns the same dependency snapshot with `HTTP 200`.
- **Prometheus `/metrics` (`shared/pkg/metrics`)**: zero-dependency exposition of `go_admin_kit_http_*`, non-STW `runtime/metrics` (`go_admin_kit_go_*`), and DB pool stats (`go_admin_kit_db_*`). Never exposed through Traefik; scraped internally only.
- **Graceful Shutdown (`bootstrap.ListenAndServe` + `shared/pkg/graceful`)**: on `SIGINT`/`SIGTERM`, invokes `OnDrain()` (flipping readiness to `503`), waits `SHUTDOWN_DRAIN_SECONDS` so load balancers drain connections, then shuts down HTTP listeners, workers, tracing, Redis, and DB in LIFO order.

```go
drainSeconds := bootstrap.EnvInt("SHUTDOWN_DRAIN_SECONDS", 0)
return bootstrap.ListenAndServe(ctx, bootstrap.ServerOptions{
    Port:         appPort,
    Name:         "go-admin-kit-example",
    Version:      "2.5.0",
    Env:          appEnv,
    Handler:      router,
    ReadTimeout:  30 * time.Second,
    WriteTimeout: 60 * time.Second,
    DrainDelay:   time.Duration(drainSeconds) * time.Second,
    OnDrain:      func() { ready.draining.Store(true) },
}, sh)
```

## 3. Unified Response Envelope, Error Codes & Trace Propagation

### Response Envelope & Structured Error Codes (`shared/pkg/response`)

All JSON endpoints emit `response.Response`, which the frontend Axios interceptor unwraps automatically:

```json
{
  "code": 200,
  "message": "success",
  "error_code": "AUTH_STEP_UP_REQUIRED",
  "data": {}
}
```

Standard helpers in `github.com/go-admin-kit/services/shared/pkg/response`:

| Helper | HTTP Status | Usage |
|--------|-------------|-------|
| `response.Success(c, data)` | `200` | Standard success payload |
| `response.SuccessMasked(c, data, shouldMask)` | `200` | Clones and masks typed DTO structs tagged with `mask` |
| `response.SuccessWithMessage(c, msg, data)` | `200` | Success payload with custom message |
| `response.PageSuccess(c, list, total, page, pageSize)` | `200` | Standard pagination `{list, total, page, page_size}` (pair with `shared/pkg/pagination`, capped at 100) |
| `response.BadRequest(c, msg)` / `BadRequestWithCode(c, code, msg)` | `400` | Validation or input errors |
| `response.Unauthorized(c, msg)` / `UnauthorizedWithCode(...)` | `401` | Missing, expired, or revoked credentials (`AUTH_TOKEN_EXPIRED`, etc.) |
| `response.Forbidden(c, msg)` / `ForbiddenWithCode(...)` | `403` | Insufficient RBAC permissions or missing Step-Up token (`AUTH_STEP_UP_REQUIRED`) |
| `response.NotFound(c, msg)` / `NotFoundWithCode(...)` | `404` | Missing resource |
| `response.Error(c, status, msg)` / `ErrorWithCode(...)` | Custom `4xx/5xx` | Generic error helper |
| `response.InternalServerError(c, detail)` | `500` | Logs `detail` internally and returns sanitized `"internal server error"` to callers |

::: tip Machine-Readable Error Codes
Declare stable `ErrorCode` constants in `shared/pkg/response/error_codes.go` (e.g., `AUTH_STEP_UP_REQUIRED`, `USER_NOT_FOUND`, `AI_NOT_CONFIGURED`). Never leak raw SQL or upstream driver strings in HTTP 500 payloads.
:::

### Inter-Service Calls & W3C `traceparent` Propagation

1. **Internal HTTP Client (`shared/pkg/internalhttp`)**:
   - Shares a tuned `http.Transport` (`MaxIdleConns=200`, `MaxIdleConnsPerHost=100`) wrapped in `observability.WrapHTTPTransport` to emit OTel client spans and inject W3C `traceparent` / `tracestate` / `baggage`.
   - Injects `X-Internal-Token`, caps response bodies at `1 MiB`, decodes `{code, message, data}`, and retries transient network errors / `429` / `5xx` with exponential backoff (`DefaultMaxRetries = 2`; set `Options{NoRetry: true}` for non-idempotent mutations).
2. **Identity Owner Client (`shared/pkg/identityclient`)**:
   - Calls `identity-service` over gRPC (`grpcx` pool + `resilience.Breaker` circuit breaker) with automatic HTTP internal fallback (`BatchUserContacts`, `UsersByRoles`, `UserDataScope`, `DepartmentMembers`, `Org`).
   - **Boundary guard**: non-identity services MUST NOT query `public.users` directly (enforced by `identityclient/no_direct_users_guard_test.go`).
3. **Custom Outbound HTTP Clients**: wrap transports with `observability.WrapHTTPTransport(base)` or `observability.WrapHTTPClient(client)` so W3C trace propagation stays race-free across retries.

```go
client := internalhttp.New(notifyBaseURL, notifyInternalToken, internalhttp.Options{
    Timeout: 5 * time.Second,
    NoRetry: true, // disable retries on non-idempotent writes
})
var resp struct{ ID uint64 `json:"id"` }
if err := client.DoJSON(ctx, http.MethodPost, "/internal/v1/send", payload, &resp); err != nil {
    return err
}
```

## 4. Complete Reference of `shared/pkg/*`

`microservices/services/shared/pkg/` houses 55 focused packages. `shared/arch_guard_test.go` forbids zero-consumer orphan packages and upward imports into any service's `internal/`.

### Bootstrap, Transport & Observability

| Package | Key Exports & Responsibilities |
|---------|--------------------------------|
| `bootstrap` | `Main`, `NewRouter`, `SetupDatabase`, `SetupRedis`, `InitTracing`, `ListenAndServe`, `EnvInt` |
| `graceful` | Signal-aware LIFO graceful shutdown coordinator `Shutdowner` |
| `health` | Dependency-injected `/health`, `/health/live`, `/health/ready`, `/health/check` handlers |
| `logger` | Structured Zap logger with lumberjack rotation and Gin writer adapters |
| `metrics` | Zero-dependency Prometheus `/metrics` (HTTP histograms, non-STW `runtime/metrics`, DB pool stats) |
| `observability` | `InitTracer` / `InitTracerFromEnv`, `GinTracing`, `WrapHTTPTransport`, `WrapHTTPClient`, `InjectTraceContext` |
| `grpcx` | Native `dns:///` (optional Consul) gRPC discovery, pool, constant-time `GRPC_INTERNAL_TOKEN` auth interceptors, reflection lock in production, `MaxConnectionAge=5m`, mutual-TLS dialer, and `otelgrpc` server factory |
| `internalhttp` | Pooled internal HTTP client with retries, envelope decoding, and automatic tracing |
| `identityclient` | Unified client for `identity-service` owner APIs (gRPC + breaker + HTTP fallback) |
| `notifyclient` | Internal notification center delivery client |
| `resilience` | Retry, circuit breaker (`Breaker`), and timeout primitives |
| `tlsutil` | Mutual-TLS server/client credentials (`LoadServerCredentials` / `LoadMutualClientCredentials`) with `mtime`-based zero-restart reload via `GetConfigForClient` and `GetClientCertificate` |
| `leader` | Multi-replica singleton worker election (`RunSingleton` over PostgreSQL advisory locks or Redis Lua leases), unlocking `replicas: 2+` across all 12 services |

### Database, Caching, Messaging & Multi-Tenancy

| Package | Key Exports & Responsibilities |
|---------|--------------------------------|
| `database` | Process-wide GORM initialization (`InitDatabase` via `dbscope.Open` + `dbschema.StartupDDL`) |
| `dbscope` | Fail-closed `Tenant`, `Worker`, `System`, `WithCrossTenant`, `DefaultGORMConfig`, and PG RLS `gak.scope` binding |
| `dbschema` | `StartupDDL` gate: `GAK_SCHEMA_MODE=auto` (dev) vs `verify` (checks Goose version 96) |
| `connpool` | `Apply` connection pool guardrails (defaults `MaxOpen=10`, `MaxIdle=5`, aligned to PG `max_connections=300`) |
| `fullread` | `All[T]` bounded complete-set reader (256-row batches via PG `NO SCROLL CURSOR` or SQLite paged tx) |
| `tenant` | Schema-driven GORM tenant plugin (`Register`, `ApplyFilter`, `DisableScope`, `FromContext`) |
| `tenantctx` | Zero-dependency leaf package holding the canonical tenant context key (avoids import cycles) |
| `redis` | Direct and Redis Sentinel failover client builder (`NewClient` / `InitRedis`) |
| `cache` | Redis cache service, 16-shard L1 auth cache, and `gak:auth:invalidate` pub/sub subscriber |
| `natsx` | NATS JetStream durable consumer with batching, `AckWait`, `MaxDeliver`, and DLQ routing |
| `outbox` | Transactional outbox (`Insert`, `Claim` with `FOR UPDATE SKIP LOCKED`, `StartWorker`, `PruneSent`) |
| `jobbeat` | Scheduled job heartbeat and run-status reporting (`monitor_svc.ops_*`) |
| `pagination` | `GetPageRequest` and `Paginate` (`DefaultPageSize=10`, hard cap `MaxPageSize=100`) |
| `model` | Shared core GORM models (users, roles, menus, tenants, settings, PATs) |

### Auth, Security & Audit

| Package | Key Exports & Responsibilities |
|---------|--------------------------------|
| `gatewayauth` | ForwardAuth header extraction (`X-Auth-*`, `X-Act-Tenant-ID`), `RequireAnyPermission`, `RequireReadWritePermissions` |
| `middleware` | `NewAuthMiddleware`, `NewPermissionMiddleware`, `NewRoleMiddleware`, `PlatformAdminMiddleware`, `RejectPATMiddleware`, `RateLimit`, `CheckLoginLimit`, `SecurityHeaders`, `RequestID`, `Recovery`, `RequestLogger` |
| `jwt` | HS256 token minting, zero-downtime key rotation (`JWT_PREVIOUS_SECRETS`), refresh token family revocation, and L1 blacklist |
| `authdao` | Reusable user, permission, and console session DAOs for core services |
| `authz` | RBAC permission helpers, DataScope GORM plugin, and department tree caching |
| `consoleauth` | Console cookie and Bearer token extraction helpers |
| `passwordhash` | `argon2id` (default) and `bcrypt` password hashing with transparent login upgrade |
| `wsticket` | Short-lived, single-use WebSocket handshake tickets (keeps long-lived JWTs out of URL query strings) |
| `webhookx` | SSRF-hardened outbound webhook validator/transport (blocks private/reserved CIDRs & redirects) + HMAC-SHA256 signing |
| `secretbox` | Versioned `key_id` AES-256-GCM secret envelope (TOTP, OIDC, edge certs, webhooks) |
| `envsecret` | Secret loader preferring Docker Swarm `/run/secrets/<key>` over environment variables |
| `secretstrength` | Production startup guard rejecting weak/placeholder credentials |
| `audittrail` | Declarative GORM business audit plugin (bounded PK checks, masked before/after snapshots, transactional outbox writes) |
| `auditevents` | Audit event DTOs and NATS publisher |
| `oplog` | Async operation-log processor and sanitizer |
| `mask` | Struct-tag and key-based redaction (email, phone, token, path, IP, hash) |

### Configuration, Responses & Utilities

| Package | Key Exports & Responsibilities |
|---------|--------------------------------|
| `response` | Unified JSON envelope and machine-readable `ErrorCode` catalog |
| `errors` | `AppError`, sentinel errors, and HTTP status mapping |
| `runtimeconfig` | Generic TTL-cached, herd-coalesced `CachedSettingReader[T]`, security policy hot-reload, and invalidation |
| `setting` | Shared system setting reader helpers |
| `sharedapi` | Composition root `Dependencies{DB, Redis, SkipHealthRoutes}` and response masking utilities |
| `captcha` | Image CAPTCHA generation and single-use verification |
| `excel` | Bounded-memory xlsx import/export via `excelize` StreamWriter |
| `exportproof` | Tamper-evident export integrity proofs |
| `idempotency` | Request idempotency-key middleware |
| `ipinfo` / `iploc` | Offline `ip2region.xdb` with online fallback geolocation lookup |
| `mailer` | SMTP email sender |

## 5. English-Only Go Source Rule & Repository Guards

### English-Only Go Source Enforcement

To keep public core logs, errors, and OpenAPI schemas clean for global contributors, `language_test.go` and `coverage_test.go` fail `go test` if Han characters (`\p{Han}`) appear in guarded packages:

- `shared/pkg/{cache,database,errors,logger,middleware,pagination,redis,response}/`
- `auth/internal/{api/auth,service/auth}/`
- `file/internal/pkg/upload/`
- `system/internal/service/system/`
- `monitor/internal/{api/common,api/monitor,config,dao/monitor,middleware,openapi,service/auth,service/monitor,service/system}/`
- Keep all new Go comments, logs, and error strings in `audit/`, `system/`, `file/`, `monitor/`, and `migrator/` strictly in English (`TestOpenAPIPackageHasNoHanCharacters` enforces this across the entire `openapi` package).

### Automated Architecture & Hygiene Guards

Three executable suites run locally and in CI:

1. **`python3 -B scripts/check-repo-guards.py`** (add `--local` to verify local git hooks):
   - **Traefik parity**: every HTTP service under `microservices/services/*` must declare both `<svc>-service` and `traefik.http.routers.<svc>.rule` in `microservices/docker-stack.yml`.
   - **Compose/Swarm isolation**: all 12 application services and `frontend` in `microservices/docker-compose.yml` must carry the `compose-fallback` profile.
   - **CSS ratchet**: `microservices/web/src/index.css` must stay `<= 500` lines.
   - **Tracked secret ban**: rejects `.env`, `.env.*` (except `.env.example`), and internal tracking files.
   - **Active doc cleanliness**: blocks stale references to retired repositories.
2. **`go test ./shared/...` (`shared/arch_guard_test.go`)**:
   - Blocks imports of `freeswitch-cc` or retired `monolith`.
   - Blocks cross-service `internal/` imports, `shared/pkg` upward imports, and zero-consumer `shared/pkg` packages.
   - Enforces `ai/internal/agentcore` provider/protocol neutrality, bans raw `err.Error()` leaks into `agentadapter` recoverable tool errors, and requires `ai_svc.` schema qualification on `ai/` `.Table(...)` calls.
3. **`bash scripts/check-code-layout.sh`**: validates domain sub-packages for Go engines and frontend `web/src/api/<domain>/` layout.

## Next Steps

- Deep-dive into schemas, fail-closed tenant scoping, and Goose migrations → [Database, Migrations & Multi-Tenant Scoping](/en/guide/database-tenancy)
- Master ForwardAuth, Auth v2, SSRF protection, and audit hash chains → [Security, Auth & Audit Conventions](/en/guide/security-dev)
- Review the test pyramid, linters, and OpenAPI 3.1 contract loop → [Testing, Linting & OpenAPI Contracts](/en/guide/testing-contracts)
