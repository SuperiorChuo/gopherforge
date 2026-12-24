---
title: Security, Auth & Audit Conventions
description: Traefik auth-chain ForwardAuth & trusted headers, gatewayauth & platform isolation, Auth v2 refresh-family revocation/Step-Up/PAT/TOTP/SSO/OAuth2, webhookx SSRF defense, safe attachments, AI key rules, and tamper-evident audit hash chains.
---

# Security, Auth & Audit Conventions

GopherForge enforces four security invariants across every service: **fail-closed defaults**, **centralized gateway verification with explicit downstream authorization**, **strict credential privilege boundaries**, and **verifiable tamper-evident audit trails**.

## 1. Traefik `auth-chain` ForwardAuth & Trusted Headers

### Gateway Sanitization & ForwardAuth Flow

Both the `web` (`:80`) and `websecure` (`:443`) Traefik entrypoints run `auth-sanitize@docker` unconditionally, stripping any client-supplied `X-Auth-*` headers. Protected routes additionally attach **`auth-chain`** (`auth-chain` in Compose, `auth-chain@docker` in Swarm):

```text
auth-chain = auth-sanitize (strips forged external X-Auth-* headers)
           → auth-verify (ForwardAuth -> http://go-admin-kit-auth:8082/internal/verify)
           → forwards request with trusted identity headers to backend service
```

::: danger Never expose backend service ports directly to untrusted networks
Because backend services trust gateway-injected `X-Auth-*` headers, `microservices/docker-compose.yml` binds all backend ports to **`SERVICES_BIND_IP=127.0.0.1`** by default. Never set `SERVICES_BIND_IP=0.0.0.0` on public hosts, and always keep `auth-sanitize` on open bypass routers (such as `im-open` and `cc-open`).
:::

### Trusted Identity Headers (`shared/pkg/gatewayauth`)

| Header | Meaning | Notes |
|--------|---------|-------|
| `X-Auth-User-ID` | Verified actor user ID (positive integer) | Missing or invalid value fails closed (`401`) |
| `X-Auth-Username` | Verified username | Used for audit attribution and structured logs |
| `X-Auth-Tenant-ID` | Actor's tenant ID | Normalized to `1` when omitted |
| `X-Auth-Platform-Admin` | Platform operator flag (`1` / `true`) | **Automatically forced to `false` for scoped PATs** |
| `X-Auth-Permissions` | Comma-separated permission codes | Wildcard `*` / `*:*:*` is emitted only for `super_admin` by `auth-service` |
| `X-Auth-Token-Type` | Credential class: `jwt`, `cookie`, or `pat` | Checked by `RejectPATMiddleware` and `PlatformAdminMiddleware` |
| `X-Act-Tenant-ID` | Target tenant override for platform admins | **Honored ONLY when `PlatformAdmin == true`**; ignored for regular tenant actors |

### Downstream Authorization & Platform Isolation

1. **Horizontal engines (`gatewayauth`)**:
   - `gatewayauth.RequireAnyPermission("ticket:read", "ticket:manage")`: requires at least one matching code.
   - `gatewayauth.RequireReadWritePermissions("billing:read", "billing:write")`: enforces `readPermission` on `GET`/`HEAD` and `writePermission` on mutating methods (allowing `OPTIONS`).
   - `id, ok := gatewayauth.IdentityFromGinContext(c)`: safely parses `UserID`, `TenantID`, `PlatformAdmin`, and `TokenType`.
2. **Core services (`shared/pkg/middleware`)**:
   - `middleware.NewAuthMiddleware(opts)`: trusts ForwardAuth headers when `TrustForwardAuth: true` and falls back to Bearer JWT / Console Cookie validation for internal calls, attaching `tenant_id` and `platform_admin` to `c.Request.Context()`.
   - `middleware.PlatformAdminMiddleware()`: restricts endpoints to platform operators and **blocks non-wildcard PATs**.
   - `middleware.RejectPATMiddleware()`: rejects `gf_pat_*` on high-sensitivity account security routes (password change, 2FA, PAT CRUD, OAuth2 secret rotation).
3. **Platform-Only Permission Prefix Isolation (`platformOnlyPermissionPrefixes`)**:
   In `identity/internal/service/system/tenant.go`, 11 prefixes are reserved exclusively for platform operators and are **never granted to newly provisioned tenants** (even when no tenant package is bound):

   ```go
   // identity/internal/service/system/tenant.go
   var platformOnlyPermissionPrefixes = []string{
       "system:tenant:",
       "system:tenant-package:",
       "system:setting:",
       "system:edge-cert:",
       "system:codegen:",
       "system:gateway:",
       "system:monitor:",
       "system:job:",
       "system:alert:",
       "monitor:gateway:",
       "ai:model:",
   }
   ```

   Any new platform-wide management route must attach `PlatformAdminMiddleware()` and register its prefix in `platformOnlyPermissionPrefixes`.

## 2. Auth v2 Developer Integration

### Refresh Token Family Revocation

- `shared/pkg/jwt` embeds a shared `fid` (`FamilyID`) into every Access and Refresh token pair issued at login.
- With `JWT_REFRESH_TOKEN_ROTATION=true` (default), refreshing atomically claims the previous refresh `jti` via Redis `SETNX` (`ConsumeTokenID`).
- Replaying an already-rotated or revoked refresh token triggers `jwt.RevokeRefreshFamilyOnReplayContext`, blacklisting the entire family (`fid:<familyID>`), invalidating both attacker and victim tokens, and emitting an `auth.refresh_token.replay_detected` audit record.
- Zero-downtime signing key rotation is supported via comma-separated `JWT_PREVIOUS_SECRETS` (new tokens always sign with `JWT_SECRET`; verification falls back to previous secrets only on signature mismatch).

### Step-Up Auth for Sensitive Operations

Sensitive operations require a single-use **`X-Step-Up-Token`** (`stepup_...`, TTL **`120s`**). Only the SHA-256 digest is stored in Redis, and `ConsumeTokenContext` burns it atomically via **`GETDEL`** even on binding mismatch so attackers cannot probe or replay it.

Built-in scopes (`auth/internal/service/auth/step_up_general.go`):

| Scope Constant | Wire Value | Protected Action |
|----------------|------------|------------------|
| `StepUpScopeEdgeCertExport` | `edge-cert-export` | Exporting edge TLS private keys |
| `StepUpScopeTOTPDisable` | `totp.disable` | Disabling 2FA |
| `StepUpScopeOAuth2ClientRotateSec` | `oauth2.client.rotate_secret` | Rotating OAuth2 client secrets |
| `StepUpScopePATCreatePrivileged` | `pat.create.privileged` | Minting wildcard, admin, or mutating PATs |
| `StepUpScopeSSOProviderManage` | `sso.provider.manage` | Creating/updating/deleting enterprise SSO providers |

Integration flow:

1. Call `GET /api/v1/auth/step-up/methods` to discover available factors (`passkey`, `password_totp`, `password`).
2. Complete password(+TOTP) or WebAuthn Passkey verification to obtain `step_up_token`.
3. Send `X-Step-Up-Token: stepup_...` on the sensitive API request. Missing or invalid tokens return `HTTP 403` with error code `AUTH_STEP_UP_REQUIRED`.

### Personal Access Token (PAT) Scope Boundaries

- PATs carry the **`gf_pat_`** prefix; only their SHA-256 hash is persisted, and the plaintext is shown once at creation.
- **Privilege containment**:
  - Scoped (non-wildcard) PATs cannot pass `PlatformAdminMiddleware()` or `NewRoleMiddleware(...)`.
  - `RejectPATMiddleware()` blocks all PATs on account security management endpoints.
  - `IsPrivilegedPATScopes` flags empty/wildcard scopes, `admin:`/`system:`/`auth:`/`ai:model:` prefixes, and mutating suffixes (`:create`, `:update`, `:write`, `:delete`, `:manage`, `:admin`, `:export`, `:reset`, `:publish`, `:approve`, `:run`), requiring `pat.create.privileged` Step-Up verification before minting.

### TOTP Replay Protection & Secret Sealing

- TOTP seeds are sealed at rest with `secretbox` (AES-256-GCM via `AUTH_SECRET_ENCRYPTION_KEY`).
- Verification identifies the exact matched 30-second `time_step` (within `±1` skew) and records `auth:totp:used:v1:<userID>:<matchedStep>` via Redis `SETNX` with a **`90s`** TTL to prevent same-window replay. Redis errors fail closed.
- The 8 single-use recovery codes are stored as `bcrypt` hashes and marked used upon consumption.

### Enterprise SSO & OAuth2 Tenant Scoping

- **SSO (`auth/internal/service/auth/sso.go`)**:
  - Generates single-use `state` (10m TTL), PKCE S256 verifier, and random **`nonce`**.
  - `validateIDTokenClaims` strictly validates **`exp`** (rejecting missing or >30s expired tokens), **`aud`** (must include `provider.ClientID`), **`iss`**, and **`nonce`**, with an explicit algorithm allowlist.
  - **Account-takeover guard**: matching an existing tenant user by email is permitted **ONLY when the IdP asserts `email_verified: true`**.
  - Discovery, token, userinfo, and JWKS HTTP calls enforce SSRF checks and a `1 MiB` response cap.
- **OAuth2 Server (`auth/internal/service/auth/oauth2_server.go`, `oauth2_client.go`)**:
  - `checkClientTenantAccess` enforces `client.TenantID == actorTenantID` on authorization, code exchange, and refresh — allowing cross-tenant access only for explicitly global clients (`client.TenantID == 0`) or platform admins.
  - `redirect_uri` validation rejects fragments and allows only `http`/`https` or reverse-DNS mobile custom schemes (blocking `javascript:` and `data:` redirect XSS).

## 3. Outbound SSRF Protection (`shared/pkg/webhookx`)

Whenever a service makes outbound HTTP calls to user- or tenant-configured URLs (webhooks, alert receivers, AI tool callbacks), **never use bare `http.DefaultClient`** — use **`shared/pkg/webhookx`**:

- **Secure defaults**: `webhookx.Policy{AllowHTTP: false, AllowPrivate: false}` (must remain `false` in production).
- **DNS rebinding & private-range blocking**:
  - Call `webhookx.ValidateEndpoint(ctx, rawURL, policy)` before persisting endpoints (enforces HTTPS, forbids userinfo/fragments, resolves and checks all IPs).
  - At request time, `webhookx.NewClient(policy, timeout)` re-resolves and checks every dial target inside `DialContext` against loopback, private, link-local, multicast, and reserved CIDRs (`0.0.0.0/8`, `100.64.0.0/10`, `169.254.0.0/16`, `fc00::/7`, `fe80::/10`, etc.) and dials the validated IP directly.
- **No proxies or redirects**: sets `Proxy: nil` and returns `http.ErrUseLastResponse` from `CheckRedirect` (blocking redirect hops to cloud metadata `169.254.169.254`).
- **Cached keep-alive transports + tracing**: when `policy.Resolver == nil`, transports are cached per policy key and wrapped with `observability.WrapHTTPTransport`, preserving warm TCP/TLS pools and W3C trace propagation without leaking transports.
- **HMAC-SHA256 signing**: compute `v1=hex(HMAC-SHA256(secret, timestamp + "." + body))` via `webhookx.Signature(...)` and verify in constant time via `webhookx.Verify(...)`.

```go
policy := webhookx.Policy{
    AllowHTTP:    false, // HTTPS required in production
    AllowPrivate: false, // blocks loopback, RFC1918, link-local, metadata IPs
}
if _, err := webhookx.ValidateEndpoint(ctx, targetURL, policy); err != nil {
    return err
}
client := webhookx.NewClient(policy, 10*time.Second)
sig := webhookx.Signature(secretBytes, now.Unix(), payload)
req, _ := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
req.Header.Set("Content-Type", "application/json")
req.Header.Set("X-Webhook-Timestamp", strconv.FormatInt(now.Unix(), 10))
req.Header.Set("X-Webhook-Signature", sig)
resp, err := client.Do(req)
```

## 4. Safe File Serving & AI Key Non-Leakage Rules

### Safe Uploads & Attachment Serving

- **Bounded upload streams**: cap every multipart and chunk upload with **`http.MaxBytesReader`** (e.g., `file/internal/api/system/chunked_upload.go`) and **`io.LimitReader(body, maxBytes+1)`** so oversized payloads cannot exhaust container RAM.
- **Stored-XSS defense on downloads**:
  - `file/internal/api/system/file.go` emits `Content-Disposition: attachment; filename=...` on file downloads (stripping CR/LF).
  - Preview-capable attachment handlers (`im/internal/api/im/attachments.go`) always set:
    - `X-Content-Type-Options: nosniff`
    - `Content-Security-Policy: default-src 'none'; sandbox`
    - `Cache-Control: private, max-age=31536000, immutable`
    - Only allowlisted raster image / audio / video MIME types use `inline`; everything else (HTML, SVG, active documents) is forced to `attachment`.
- **Signed URLs**: `/uploads` and `/im/uploads` verify HMAC-SHA256 expiring signatures (`UPLOAD_URL_SIGN_SECRET`, `UPLOAD_URL_SIGN_TTL_SECONDS`, default `900s`).

### AI Key & Tool Error Non-Leakage

1. **Mandatory encryption at rest**: `ai-service` encrypts stored provider API keys and tool tokens with AES-256-GCM; in `APP_ENV=production`, startup fails unless `ENCRYPTION_KEY` is exactly 32 bytes.
2. **Response redaction**: `APIKeyIV`, `KeyHash`, and `WebhookSecret` are tagged `json:"-"`; model read APIs replace `api_key` with `"********"` (`mask.RedactedValue`) and blank `APIKeyIV`.
3. **Endpoint-swap exfiltration guard (`ErrAPIKeyRequiredOnEndpointChange`)**: changing `base_url` or `provider` on a model with an existing stored key REQUIRES supplying a new explicit `api_key`, blocking attacks that repoint a model at an attacker-controlled server to steal the decrypted key.
4. **LLM tool error hygiene**: `shared/arch_guard_test.go` forbids passing raw backend `err.Error()` to model-visible `NewRecoverableToolError(...)` in `ai/internal/agentadapter/`.

## 5. Tamper-Evident Audit Hash Chains & Transactional Outbox Receipts

End-to-end audit durability and tamper detection combine **`shared/pkg/audittrail`**, **`shared/pkg/outbox`**, and **`audit-service`**:

1. **Atomic business write + outbox (`shared/pkg/audittrail`)**:
   - The GORM plugin enforces a single primary key, active transaction, bounded PK predicates (`MaxRows`), and redacted `BeforeJSON`/`AfterJSON` snapshots before commit.
   - When `public.outbox_events` is present, audit events are inserted into the outbox **inside the same database transaction** as the business mutation.
2. **Idempotent receipt deduplication (`audit/internal/events/consumer.go`)**:
   - The outbox worker claims rows across replicas with PostgreSQL `FOR UPDATE SKIP LOCKED` and publishes to NATS JetStream (`audit_events`, deterministic `MessageID = gak.outbox.<id>`).
   - `audit-service` inserts **`public.audit_event_receipts (consumer, event_id) ON CONFLICT DO NOTHING RETURNING event_id`** inside the same transaction as `audit_logs` / `operation_logs`, guaranteeing redelivery after crashes never duplicates audit rows.
3. **Per-tenant SHA-256 hash chain (`audit/internal/dao/system/audit_log_chain.go`)**:
   - `SealChainContext` acquires a per-tenant PostgreSQL transaction lock **`SELECT pg_advisory_xact_lock(0x41554449, tenantKey)`** so concurrent sealing calls cannot fork `prev_hash`.
   - Unsealed rows are chained strictly in ascending `id` order using canonical JSON (`v2`, `id`, `prev_hash`, `tenant_id`, `actor_*`, `action`, `target_*`, `before_json`, `after_json`, `summary`, UTC `RFC3339Nano` `created_at`) hashed with SHA-256 into `entry_hash`.
   - `VerifyChainContext` verifies every sealed row in the window (anchored to the immediately preceding sealed row's `entry_hash`), returning `Valid: false` and exact `BrokenIDs` if any row or link was altered.

## 6. East-West Zero-Trust (gRPC Auth, Mutual-TLS Hot Rotation) & Edge Internal Deny

Starting with `v2.5.0`, both east-west service-to-service RPCs and north-south gateway edges enforce zero-trust defaults:

### Internal gRPC Token Auth & Reflection Lock (`shared/pkg/grpcx`)

- **Constant-time metadata authentication**: `grpcx.NewServer` and `grpcx.Dial` install Unary and Stream interceptors that attach `x-internal-token` metadata and verify `GRPC_INTERNAL_TOKEN` using `subtle.ConstantTimeCompare`.
- **Fail-closed startup**: setting `GRPC_AUTH_REQUIRED=1` refuses to start gRPC servers or dialers whenever `GRPC_INTERNAL_TOKEN` is empty.
- **Reflection disabled in production**: `reflection.Register` is disabled automatically when `APP_ENV=production` to prevent internal service enumeration (override explicitly with `GRPC_REFLECTION_ENABLED=1` only during controlled diagnostics).

### Mutual TLS & Zero-Restart Certificate Rotation (`shared/pkg/tlsutil`)

- **Mutual certificate verification**: setting `TLS_CERT_PATH`, `TLS_KEY_PATH`, `TLS_CA_PATH` (plus optional `TLS_SERVER_NAME`) with `GRPC_TLS_REQUIRED=1` enforces `tls.RequireAndVerifyClientCert` on servers while clients present workload certificates via `DialWithMutualTLS`.
- **Zero-restart hot reload**: `tlsutil`'s `dynamicBundle` tracks PEM file `mtime` and swaps leaf certificates and CA pools atomically inside `GetConfigForClient` (server) and `GetClientCertificate` (client) handshake hooks. Paired with the Helm Chart's `cert-manager` manifest (`platform/deploy/helm/go-admin-kit/templates/grpc-mtls.yaml`), leaf certificates rotate cleanly without Pod restarts (see [Kubernetes & Helm Deployment](/en/reference/kubernetes)).

### Traefik Edge `internal-api-deny` Guard

- Across Docker Compose (`docker-compose.yml`), Swarm (`docker-stack.yml` / `docker-stack.allinone.yml`), and Kubernetes Helm (`templates/traefik-ingressroute.yaml`), priority `500`/`510` edge rules route external requests matching `/api/v1/internal/*`, `/api/v1/ai/internal/*`, `/api/v1/bpm/internal/*`, `/api/v1/notify/internal/*`, or `/api/v1/cc/internal/voice-notify*` through `internal-api-deny` (`ipAllowList: 127.0.0.1/32`) to `noop@internal`, returning **`403`** at the edge.

## Next Steps

- Review testing, benchmarks, linters, and OpenAPI 3.1 contracts → [Testing, Linting & OpenAPI Contracts](/en/guide/testing-contracts)
- Build a new feature end-to-end following these standards → [Extending: Add a Business Service](/en/guide/extend)
- Explore product security & audit capabilities → [Auth & Security](/en/modules/auth) · [Audit Logs](/en/modules/audit)
