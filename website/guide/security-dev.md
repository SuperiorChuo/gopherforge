---
title: 安全、鉴权与审计开发规范
description: Traefik auth-chain ForwardAuth 与受信任身份头、gatewayauth 与平台隔离、Auth v2 令牌族吊销/Step-Up/PAT/TOTP/SSO/OAuth2 集成、webhookx 出站 SSRF 防护、安全附件与 AI 密钥防泄漏以及防篡改审计哈希链。
---

# 安全、鉴权与审计开发规范

GopherForge 的安全架构坚持 **Fail-Closed（默认拒绝）**、**网关集中验签 + 下游显式鉴权**、**凭据最小权限边界**与**可验证审计留痕**四大原则。本文面向后端与全栈开发者，系统梳理新增接口或集成外部系统时必须遵守的安全规范。

## 1. Traefik `auth-chain` ForwardAuth 与受信任头

### 网关入口链路与头清洗

Traefik 网关在 `web`（`:80`）与 `websecure`（`:443`）入口上默认全局挂载 `auth-sanitize@docker`：无条件清空任何外部请求自带的 `X-Auth-*` 头。受保护的业务路由再挂载组合链 **`auth-chain`**（Compose 为 `auth-chain`，Swarm 为 `auth-chain@docker`）：

```text
auth-chain = auth-sanitize (剥离伪造 X-Auth-*)
           → auth-verify (ForwardAuth -> http://go-admin-kit-auth:8082/internal/verify)
           → 注入受信任身份头转发下游业务服务
```

::: danger 禁止直接把业务服务端口暴露到公网
因为下游业务服务信任网关注入的 `X-Auth-*` 头，`microservices/docker-compose.yml` 默认将所有业务服务端口绑定到 **`SERVICES_BIND_IP=127.0.0.1`**。切勿在公网或不可信内网将 `SERVICES_BIND_IP` 改为 `0.0.0.0`；公开直通路由（如 `im-open`、`cc-open`）必须保留 `auth-sanitize` 中间件。
:::

### 受信任身份头清单（`shared/pkg/gatewayauth`）

| HTTP Header | 含义 | 说明 |
|-------------|------|------|
| `X-Auth-User-ID` | 已认证用户 ID（正整数） | 缺失或非正数时下游拒绝认证 |
| `X-Auth-Username` | 已认证用户名 | 用于审计操作人归因与日志记录 |
| `X-Auth-Tenant-ID` | 用户归属租户 ID | 未设时默认归一化为 `1` |
| `X-Auth-Platform-Admin` | 平台管理员标识（`1` / `true`） | **受限 Scope PAT 会自动强制降权为 `false`** |
| `X-Auth-Permissions` | 逗号分隔权限码集合 | 仅 `super_admin` 角色由 `auth-service` 签发 `*` / `*:*:*` 通配 |
| `X-Auth-Token-Type` | 凭据类别：`jwt` / `cookie` / `pat` | 供 `RejectPATMiddleware` 与 `PlatformAdminMiddleware` 执行凭据边界检查 |
| `X-Act-Tenant-ID` | 平台管理员切换目标租户 ID | **仅当 `PlatformAdmin == true` 时生效**；普通租户请求头将被直接忽略 |

### 路由级鉴权与平台级隔离

1. **轻量横向服务（`gatewayauth`）**：
   - `gatewayauth.RequireAnyPermission("ticket:read", "ticket:manage")`：校验至少具备任一权限码。
   - `gatewayauth.RequireReadWritePermissions("billing:read", "billing:write")`：按 HTTP 语义自动分流（`GET`/`HEAD` 要求读权限，`POST`/`PUT`/`PATCH`/`DELETE` 要求写权限，`OPTIONS` 放行）。
   - `id, ok := gatewayauth.IdentityFromGinContext(c)`：在 Handler 中安全提取已解析的 `UserID`、`TenantID`、`PlatformAdmin`、`TokenType`。
2. **核心服务（`shared/pkg/middleware`）**：
   - `middleware.NewAuthMiddleware(opts)`：当 `TrustForwardAuth: true` 时优先消费受信任头，未经过网关时回落验证 Bearer JWT / Console Cookie，并将 `tenant_id` 与 `platform_admin` 写入 `c.Request.Context()`。
   - `middleware.PlatformAdminMiddleware()`：仅放行平台管理员，并**显式拒绝非通配符 PAT** 访问平台管理接口。
   - `middleware.RejectPATMiddleware()`：阻断 `gf_pat_*` 访问高危账户安全端点（改密、2FA、PAT 管理、OAuth2 密钥轮换等）。
3. **平台专属权限前缀隔离（`platformOnlyPermissionPrefixes`）**：
   在 `identity/internal/service/system/tenant.go` 中，以下 11 个前缀严格保留给平台运维人员，**新租户初始化（即使未绑定套餐）也绝不会被分配**：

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

   新增平台级管理接口时，路由必须挂 `PlatformAdminMiddleware()`，且权限码前缀需纳入 `platformOnlyPermissionPrefixes`。

## 2. Auth v2 开发者集成规范

GopherForge Auth v2 完整覆盖令牌族轮换、Step-Up 二次核验、PAT 边界、TOTP 防重放、企业 SSO 与 OAuth2 服务端多租户隔离。

### Refresh Token 令牌族（Family）防重放吊销

- `shared/pkg/jwt` 为每次登录生成的 Access / Refresh Token 注入统一 `fid`（`FamilyID`）。
- 开启 `JWT_REFRESH_TOKEN_ROTATION=true`（默认开启）时，每次刷新通过 Redis `SETNX` 原子核销旧 Refresh Token 的 `jti`（`ConsumeTokenID`）。
- 一旦检测到已轮换或已吊销的 Refresh Token 被重放，`jwt.RevokeRefreshFamilyOnReplayContext` 会立即拉黑整条令牌族（`fid:<familyID>`），使攻击者与被盗会话全部失效，并向审计日志写入 `auth.refresh_token.replay_detected` 事件。
- 支持零停机密钥轮换：`JWT_PREVIOUS_SECRETS` 配置逗号分隔的旧签名密钥，签发始终用当前 `JWT_SECRET`，验签在签名失败时回退校验旧密钥。

### Step-Up Auth（敏感操作二次核验）

对高危操作强制要求短生命周期一次性 `X-Step-Up-Token`（TTL 固定 **`120s`**，前缀 `stepup_`，在 Redis 中仅存 SHA-256 摘要，校验时通过 **`GETDEL`** 原子消费——哪怕绑定不匹配也会当场销毁防探测）。

内置受保护 Scope（`auth/internal/service/auth/step_up_general.go`）：

| Scope 常量 | 值 | 受保护场景 |
|------------|----|------------|
| `StepUpScopeEdgeCertExport` | `edge-cert-export` | 导出边缘 TLS 证书私钥 |
| `StepUpScopeTOTPDisable` | `totp.disable` | 关闭两步验证 |
| `StepUpScopeOAuth2ClientRotateSec` | `oauth2.client.rotate_secret` | 轮换 OAuth2 客户端密钥 |
| `StepUpScopePATCreatePrivileged` | `pat.create.privileged` | 创建含通配/管理/写操作权限的高危 PAT |
| `StepUpScopeSSOProviderManage` | `sso.provider.manage` | 增改删企业 SSO 身份提供商 |

前端或调用方集成顺序：

1. `GET /api/v1/auth/step-up/methods` 获取当前用户可用因子（`passkey` / `password_totp` / `password`）。
2. 调用密码校验或 Passkey WebAuthn 核验端点换取 `step_up_token`。
3. 携带请求头 `X-Step-Up-Token: stepup_...` 调用目标高危端点；若缺失或失效，后端返回 `HTTP 403` 与错误码 `AUTH_STEP_UP_REQUIRED`。

### Personal Access Token（PAT）作用域边界

- PAT 统一以 **`gf_pat_`** 为前缀，数据库仅存 SHA-256 哈希，明文仅创建瞬间返回一次。
- **权限交集与降权**：
  - 受限 Scope 的 PAT 无法满足 `PlatformAdminMiddleware()` 或 `NewRoleMiddleware(...)` 检查，防止低权限脚本令牌越权提升为角色/平台级操作。
  - `RejectPATMiddleware()` 全局禁止 PAT 调用账户安全管理端点。
  - 创建含通配符、`admin:`/`system:`/`auth:`/`ai:model:` 前缀或 `:create`/`:update`/`:write`/`:delete`/`:manage`/`:admin`/`:export`/`:reset`/`:publish`/`:approve`/`:run` 后缀的 PAT 时，`IsPrivilegedPATScopes` 会自动强制要求 `pat.create.privileged` Step-Up 复验。

### TOTP 防重放与密钥静态加密

- TOTP 密钥落库前经 `secretbox`（AES-256-GCM，`AUTH_SECRET_ENCRYPTION_KEY`）加密封存。
- 校验 6 位动态码时，定位具体命中的 30 秒 `time_step`（允许 `±1` 偏移），并以 Redis 键 `auth:totp:used:v1:<userID>:<matchedStep>` 执行 `SETNX`（TTL **`90s`**），阻断同一时间窗口内的验证码重放；Redis 异常时 fail-closed 拒绝通过。
- 8 枚一次性恢复码按 `bcrypt` 哈希存储，核销后即失效。

### 企业 SSO（OIDC / OAuth2）与 OAuth2 Server 租户边界

- **SSO 登录安全校验（`auth/internal/service/auth/sso.go`）**：
  - 授权请求自动生成一次性 `state`（TTL 10 分钟）、PKCE S256 与随机 **`nonce`**。
  - ID Token 校验强制检查 **`exp`**（缺失或超 30s 偏移即拒绝）、**`aud`**（必须匹配 `provider.ClientID`）、**`iss`** 与 **`nonce`**；仅允许白名单签名算法。
  - **邮箱自动关联防账户劫持**：仅当外部 IdP 显式返回 **`email_verified: true`** 时，才允许按同租户邮箱关联已有账号，杜绝未验证邮箱接管目标账户。
  - 外部 IdP 发现/Token/JWKS/UserInfo 请求全部走 SSRF 防护与 `1 MiB` 响应体上限。
- **OAuth2 服务端租户隔离（`auth/internal/service/auth/oauth2_server.go` & `oauth2_client.go`）**：
  - `checkClientTenantAccess` 强制要求操作人租户与 `client.TenantID` 一致，仅当客户端显式声明为全局客户端（`client.TenantID == 0`）或操作人为平台管理员时才允许跨租户授权，授权码与刷新令牌换取阶段同样二次复核租户绑定。
  - 回调地址 `redirect_uri` 禁止含 fragment，且协议白名单仅允许 `http`/`https` 或反向域名格式的移动端自定义 scheme（拒绝 `javascript:` / `data:` 防止跳转型 XSS）。

## 3. 出站 SSRF 防护（`shared/pkg/webhookx`）

凡业务需要向用户或租户配置的 URL 发起出站 HTTP 请求（开放平台 Webhook、告警推送、AI 工具回调等），**严禁直接使用裸 `http.DefaultClient`**，必须使用 **`shared/pkg/webhookx`**：

- **安全默认策略**：`webhookx.Policy{AllowHTTP: false, AllowPrivate: false}`（生产环境强制保持双 `false`）。
- **DNS 重绑定与私网拦截**：
  - 保存配置前调用 `webhookx.ValidateEndpoint(ctx, rawURL, policy)` 校验协议（仅 `https`）、禁止内嵌用户信息与 fragment，并解析校验全部 IP。
  - 真实发起请求时，`webhookx.NewClient(policy, timeout)` 在自定义 `DialContext` 中**再次解析并逐一拦截**回环、私有网段、链路本地及保留 CIDR（`0.0.0.0/8`、`100.64.0.0/10`、`169.254.0.0/16`、`fc00::/7`、`fe80::/10` 等），直接拨号已校验 IP，消除 TOCTOU DNS Rebinding。
- **禁止代理与重定向**：`Proxy: nil`，`CheckRedirect` 返回 `http.ErrUseLastResponse`（防止 302 跳转内网元数据地址 `169.254.169.254`）。
- **连接池复用与链路透传**：当 `policy.Resolver == nil` 时，底层经 `observability.WrapHTTPTransport` 包装的 `http.Transport` 按策略键缓存复用 TCP/TLS Keep-Alive 连接池，避免每次发送重建 transport 泄漏句柄。
- **请求签名**：使用 `webhookx.Signature(secret, timestamp, body)` 计算 `v1=hex(HMAC-SHA256(secret, timestamp + "." + body))`，接收端用 `webhookx.Verify(...)` 恒定时间比对。

```go
policy := webhookx.Policy{
    AllowHTTP:    false, // 生产强制 HTTPS
    AllowPrivate: false, // 禁止内网/回环/云元数据地址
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

## 4. 安全文件上传、附件响应与 AI 密钥防泄漏

### 文件上传与安全附件输出

- **上传体积硬上限**：所有上传与外部响应读取必须组合 **`http.MaxBytesReader`**（如 `file/internal/api/system/chunked_upload.go`）与 **`io.LimitReader(body, maxBytes+1)`**，防止超大 multipart 或恶意流耗尽容器内存。
- **附件下载防存储型 XSS**：
  - 普通文件下载（`file/internal/api/system/file.go`）统一设置 `Content-Disposition: attachment; filename=...`（清理换行符并按 RFC 编码）。
  - IM 等需预览图片的附件端点（`im/internal/api/im/attachments.go`）强制下发：
    - `X-Content-Type-Options: nosniff`
    - `Content-Security-Policy: default-src 'none'; sandbox`
    - `Cache-Control: private, max-age=31536000, immutable`
    - 仅白名单光栅图片/音视频放行 `inline`，其余类型（含 HTML、SVG、PDF 脚本载体）一律强制 `attachment`。
- **签名 URL**：`/uploads` 与 `/im/uploads` 使用 HMAC-SHA256 时效签名（`UPLOAD_URL_SIGN_SECRET` / `UPLOAD_URL_SIGN_TTL_SECONDS`，默认 900s）。

### AI 密钥与工具错误防泄漏规范

1. **静态加密强制校验**：`ai-service` 通过 AES-256-GCM 加密供应商 `api_key` 与工具凭证；`APP_ENV=production` 时未设置恰好 32 字节的 `ENCRYPTION_KEY` 会直接拒绝启动。
2. **响应与序列化脱敏**：`APIKeyIV`、`KeyHash`、`WebhookSecret` 等字段全部标 `json:"-"`；管理端接口返回模型详情时自动将 `api_key` 替换为 `"********"`（`mask.RedactedValue`）并清空 `APIKeyIV`。
3. **防端点劫持窃取密钥（`ErrAPIKeyRequiredOnEndpointChange`）**：修改已存密钥模型的 `base_url` 或 `provider` 时，必须显式重新提交新的 `api_key`，防止攻击者把模型指向自控服务器以窃取库中明文密钥。
4. **Agent 工具错误防泄密**：`shared/arch_guard_test.go` 静态检查 `ai/internal/agentadapter/`，禁止将后端/数据库原始 `err.Error()` 传给模型可见的 `NewRecoverableToolError(...)`（防止提示词注入或异常信息暴露内部拓扑与 SQL）。

## 5. 防篡改审计哈希链与事务性 Outbox 回执

GopherForge 的核心数据变更审计由 **`shared/pkg/audittrail`**、**`shared/pkg/outbox`** 与 **`audit-service`** 构成端到端防丢失、防篡改闭环：

1. **业务写入与 Outbox 同事务（`shared/pkg/audittrail`）**：
   - `audittrail` GORM 插件要求白名单表必须存在单一主键、操作必须在事务内、更新/删除必须带有限主键条件（单次上限 `MaxRows`），并在事务提交前截取并脱敏 `BeforeJSON` / `AfterJSON` 快照。
   - 当 `public.outbox_events` 就绪时，审计事件与业务修改**在同一数据库事务中写入 Outbox**，避免「业务成功但审计丢失」或「业务回滚却写出脏审计」。
2. **Outbox 投递与幂等回执（`audit/internal/events/consumer.go`）**：
   - Outbox Worker 用 PostgreSQL `FOR UPDATE SKIP LOCKED` 多副本安全抢占并推送至 NATS JetStream（`audit_events` 流，固定 `MessageID = gak.outbox.<id>`）。
   - `audit-service` 消费端在同一事务中写入 **`public.audit_event_receipts (consumer, event_id) ON CONFLICT DO NOTHING RETURNING event_id`** 与对应的 `audit_logs` / `operation_logs` 行：即使进程在 JetStream ACK 前崩溃重投，也绝不产生重复审计行。
3. **租户级防篡改 SHA-256 哈希链（`audit/internal/dao/system/audit_log_chain.go`）**：
   - `SealChainContext` 在 PostgreSQL 事务内按租户获取 **`SELECT pg_advisory_xact_lock(0x41554449, tenantKey)`**，杜绝并发封存导致 `prev_hash` 分叉。
   - 严格按 `id ASC` 将未封存记录链接到租户最新 `head_hash`，对规范化 JSON 载荷（含 `v2`、`id`、`prev_hash`、`tenant_id`、`actor_*`、`action`、`target_*`、`before_json`、`after_json`、`summary`、UTC `RFC3339Nano` `created_at`）计算 SHA-256 写入 `entry_hash`。
   - `VerifyChainContext` 按升序校验窗口内全部已封存记录（含窗口前一条锚点记录的 `prev_hash` 连续性），一旦任何字段或链接被篡改，返回 `Valid: false` 及具体的 `BrokenIDs`。

## 6. 东西向零信任（内部 gRPC 鉴权、双向 mTLS 热轮转）与边缘内部路径阻断

自 `v2.5.0` 起，服务间东西向通信与网关南北向边缘同步收口，形成零信任纵深防线：

### 内部 gRPC 令牌鉴权与生产禁反射（`shared/pkg/grpcx`）

- **恒定时间元数据鉴权**：`grpcx.NewServer` 与 `grpcx.Dial` 内置 Unary / Stream 拦截器，自动在 gRPC metadata 的 `x-internal-token` 头携带并使用 `subtle.ConstantTimeCompare` 校验 `GRPC_INTERNAL_TOKEN`。
- **缺失即拒绝启动**：生产环境启用 `GRPC_AUTH_REQUIRED=1` 时，若未配置 `GRPC_INTERNAL_TOKEN`，gRPC 服务端/客户端初始化将直接 fail-closed 返回错误并阻止服务启动。
- **生产默认关闭 gRPC Server Reflection**：当 `APP_ENV=production` 时默认禁用 `reflection.Register`（避免内网拓扑/Protobuf 定义被枚举）；仅在显式设置 `GRPC_REFLECTION_ENABLED=1` 时开启。

### 内部 gRPC 双向 mTLS 与证书零停机热轮转（`shared/pkg/tlsutil`）

- **双向证书校验**：当配置 `TLS_CERT_PATH`、`TLS_KEY_PATH`、`TLS_CA_PATH`（以及可选 `TLS_SERVER_NAME`）并启用 `GRPC_TLS_REQUIRED=1` 时，服务端采用 `tls.RequireAndVerifyClientCert` 强制校验调用方身份，客户端通过 `DialWithMutualTLS` 呈递客户端工作负载证书。
- **免重启热重载**：`tlsutil.dynamicBundle` 按文件 `mtime` 轻量检测磁盘证书变化，并在服务端 `GetConfigForClient` 与客户端 `GetClientCertificate` 握手回调中原子切换新证书与 CA 根池。配合 Kubernetes Helm 内置的 `cert-manager` 清单（`platform/deploy/helm/go-admin-kit/templates/grpc-mtls.yaml`），证书到期前自动续期并在零重启下平滑生效（详见 [Kubernetes 与 Helm 企业级部署](/reference/kubernetes)）。

### Traefik 边缘 `internal-api-deny` 内部路径阻断

- Compose（`docker-compose.yml`）、Swarm（`docker-stack.yml` / `docker-stack.allinone.yml`）与 Helm（`templates/traefik-ingressroute.yaml`）统一在 Traefik 网关配置最高优先级（`500` / `510`）路由规则：凡外部进入 `/api/v1/internal/*`、`/api/v1/ai/internal/*`、`/api/v1/bpm/internal/*`、`/api/v1/notify/internal/*` 或 `/api/v1/cc/internal/voice-notify*` 的请求一律交由 `internal-api-deny` 中间件（`ipAllowList: 127.0.0.1/32`）与 `noop@internal` 直接拦截返回 **`403`**，避免内部 HTTP 接口在边缘误暴露。

## 下一步

- 了解自动化测试、静态检查与 OpenAPI 契约门禁 → [测试、Lint 与 OpenAPI 契约开发](/guide/testing-contracts)
- 按端到端教程实战接入一个完整新业务模块 → [二次开发：新增业务功能](/guide/extend)
- 查看认证与审计功能说明 → [认证与安全](/modules/auth) · [审计日志](/modules/audit)
