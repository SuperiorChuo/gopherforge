---
title: 认证与安全
description: GopherForge Auth v2 认证与安全体系：密码/OTP/Passkey/企业 SSO、双 JWT 轮转、TOTP 2FA、PAT、Step-Up、OAuth2/OIDC 授权服务与 Traefik auth-chain 统一验签。
---

# 认证与安全

认证由 **`auth-service`**（默认端口 `8082`，支持 `replicas: 2+` 无状态高可用、`CORE_DB_SCOPE=strict` 强制 RLS 及双模 `allinone-core` 零跳运行）承担，覆盖从多因子/无密码登录、企业单点登录（SSO）、OIDC 授权服务到网关统一验签的完整安全链路。

<TopologyDiagram variant="auth" />

恢复会话时先加载身份和权限，菜单随后更新。临时错误会自动重试两次，仍失败可手动重试或重新登录。首次改密和个人中心均要求 8–128 个 UTF-8 字节，并包含英文大写字母、小写字母和数字。

## 能力清单

- **多种登录方式**：
  - **账号密码登录**：图形验证码防爆破、Redis 限流（失败锁定阈值/窗口/时长可在控制台「系统设置 → 安全策略」热调）。
  - **邮箱 / 短信 OTP 无密码登录与重置密码**：6 位 CSPRNG 一次性验证码哈希存储（5 分钟有效、最多 5 次尝试、常量时间比对），配 IP + 目标双层限流与 60s 发送冷却（`/api/v1/auth/otp/send`、`login`、`reset-password`）。
  - **Passkey / WebAuthn 无密码登录与硬件 2FA**：支持 Touch ID、Face ID、Windows Hello 与 YubiKey 等硬件安全密钥，支持无用户名（Discoverable）一键登录、替代 6 位 TOTP 完成登录二次验证，以及 **SignCount 克隆检测**（计数回退即拒登、标记 `clone_warning` 并记录 `passkey.clone_detected` 审计事件）。
  - **多租户企业 SSO（OIDC / OAuth2）**：在「系统管理 → 企业 SSO 身份源」按租户配置外部 IdP，内置通用 OIDC、企业微信、飞书、钉钉、GitHub、Google、Keycloak、Okta 预设模板；支持带严格 SSRF 防护的 OIDC Discovery 自动填充、PKCE + 一次性 `state` 校验、JIT 自动建号与外部组→本系统角色映射，同时兼容原有环境变量 GitHub / 微信 OAuth 配置。
- **JWT 双令牌与多密钥零停机轮转**：Access + Refresh 双令牌，支持 `JWT_PREVIOUS_SECRETS` 零停机密钥轮转（当前密钥签发，当前 + 历史密钥验签）；Refresh Token 携带 `family_id`，检测已轮转旧令牌重放即整族吊销活跃会话（OAuth Security BCP）。
- **并发刷新保护**：同一页面复用刷新请求；多个标签页通过 Web Locks 或本地租约协调，服务端再用 Redis 原子消费旧 refresh token，避免重复轮转和误登出。
- **TOTP 两步验证与重放防护**：兼容 Google Authenticator 等标准客户端；TOTP 密钥经 `authsecret`（AES-256-GCM）静态加密存储并透明兼容历史明文，同时在 Redis 记录已使用的 30s `time_step`（90s TTL）防止窗口内重放。
- **个人访问令牌（PAT `gf_pat_*`）**：供 CLI / CI 自动化调用，支持作用域收敛、L1 + Redis 热路径缓存与 Pub/Sub 跨副本毫秒级失效、异步节流回写 `last_used_at` 与创建/吊销审计；在网关 ForwardAuth 与 `auth` 路由双层拦截 PAT 访问改密、2FA、Passkey、Step-Up、PAT 管理、SSO/OAuth2 密钥等高敏安全接口。
- **全平台通用 Step-Up 二次确认（`X-Step-Up-Token`）**：签发绑定 `(user_id, tenant_id, scope, jti)` 的 120s 一次性高敏确认凭证，支持 Passkey 一键确认或密码（+ TOTP）验证，强制保护边缘证书私钥导出（`edge-cert-export`）、禁用 2FA（`totp.disable`）、重置 OAuth2 客户端密钥（`oauth2.client.rotate_secret`）、创建高权限 PAT（`pat.create.privileged`）及管理企业 SSO 身份源（`sso.provider.manage`）。
- **在线用户与登录事件**：Redis 实时会话登记，支持单设备踢出与一键下线其他设备；登录事件经 NATS JetStream 持久投递 `audit` 服务落库。

## ForwardAuth：鉴权只做一次

受保护路由在 Traefik 层挂 `auth-chain`（`auth-sanitize` 先剥离外部伪造身份头，再经 `auth-verify` ForwardAuth 由 auth 服务统一验签），同时由 `internal-api-deny` 在边缘直接返回 `403` 阻断公网访问 `/api/v1/*/internal/*`，验签通过后把身份注入请求头：

| 头 | 含义 |
|----|------|
| `X-Auth-User-ID` | 已认证用户 ID |
| `X-Auth-Username` | 用户名 |
| `X-Auth-Tenant-ID` | 当前生效租户 ID |
| `X-Auth-Platform-Admin` | 平台管理员标记（`"1"` / `"0"`） |
| `X-Auth-Permissions` | 逗号分隔权限码（上限 16 KiB）或 `"*"`（PAT 已按作用域裁剪） |
| `X-Auth-Token-Type` | 凭据类型：`"jwt"` / `"cookie"` / `"pat"` |

各微服务通过共享 `shared/pkg/middleware` 信任网关注入的这些头（内网直连场景才走 Bearer JWT / Cookie 会话兜底）——鉴权逻辑集中一处，新服务零成本接入。可选控制台 Cookie 会话（`console_sessions`）使用 `HttpOnly` + `SameSite=Lax`。在 `allinone-core` 部署模式下，核心域流量走进程内零跳鉴权并复用同一套 L1 缓存与失效通道。

## 密码与静态密钥安全

- **Argon2id 自动升级与长密码支持**：密码长度放宽至 8–128 字符，新密码统一采用 **Argon2id** 哈希；登录时双读兼容历史 bcrypt 哈希并在验证通过后透明重算升级为 Argon2id。修改密码后自动吊销该用户在其他设备的活跃会话与控制台会话，同时保留当前会话不断线。
- **策略热配**：历史密码复用限制、最长有效期强制改密（`must_change_password`）等阈值在 `system_settings` 的 `security.policy` 键下热配置；WebAuthn 依赖方参数可在后台「系统设置 → 安全设置」（`security.webauthn`，兼容 `auth.webauthn`）热配置并即时广播生效，也支持 `WEBAUTHN_RP_ID`、`WEBAUTHN_RP_DISPLAY_NAME`、`WEBAUTHN_RP_ORIGINS` 环境变量兜底。
- **敏感凭据静态加密**：OIDC RS256 私钥、`users.totp_secret` 与企业 SSO `client_secret_enc` 全部经 `authsecret`（`shared/pkg/secretbox` AES-256-GCM）加密落库，API 响应绝不回传明文密钥。

## OAuth2 授权服务端 + OIDC

不只是外部身份源的客户端——GopherForge 本身就是一个完整的 **OAuth2 / OIDC 授权服务器**，第三方应用与 CLI 工具可直接「用本平台账号登录」：

- **授权模式**：`authorization_code`（+ PKCE，公开客户端强制）、`refresh_token`、`client_credentials`（服务间调用）与 **RFC 8628 设备授权流**（`urn:ietf:params:oauth:grant-type:device_code`，面向 CLI / TV / 无头设备）。
- **协议端点**：`/oauth2/authorize`（授权同意页）、`/oauth2/device_authorization`（设备码签发，配合前端 `/oauth/device` 确认页）、`/oauth2/token`、`/oauth2/introspect`、`/oauth2/revoke`、`/oauth2/userinfo`、`/oauth2/logout`（OIDC `end_session_endpoint`，校验多 `kid` `id_token_hint` 与严格 `post_logout_redirect_uri` 白名单防开放重定向）。
- **OIDC 多 `kid` 零停机轮转**：`openid` scope 签发 **RS256 `id_token`**，配 `/oauth2/.well-known/openid-configuration` 发现文档与 `/oauth2/jwks` 公钥端点。RSA-2048 密钥加密持久化在 `system_settings` 中供多副本共享，支持零停机密钥轮转（新令牌用最新活跃 `kid` 签名，JWKS 同时保留上一代公钥直至旧令牌自然过期）。
- **控制台与个人中心治理**：「系统管理 → OAuth2 应用」维护 client（回调地址 scheme 白名单、重置密钥受 Step-Up 保护）与令牌吊销；「个人中心 → 安全中心」可随时查看「已授权第三方应用」并一键撤销授权及关联令牌。
- **安全加固**（经对抗性评审）：OIDC 私钥禁止经通用 settings API 读出；`introspect` 只能内省调用方自己签发的 token；refresh 旋转防并发双花，检测到已吊销 refresh 被复用即吊销整个令牌族（OAuth Security BCP）。

## 刷新失败时的边界

浏览器会优先采用其他标签页已经发布的新 token；只有在没有可用 token、刷新租约超时，或服务端确认 refresh token 已失效时才跳转登录页。服务端的 refresh 轮转仍是一次性消费语义，调用方不要重试同一个旧 refresh token。

## 安全评审

历经多轮对抗性安全评审（供应链、时序 oracle、令牌族攻击、redirect 劫持、SSRF、WebAuthn 克隆计数等面），修复均带回归单测；发现问题请走 [SECURITY.md](https://github.com/SuperiorChuo/gopherforge/blob/main/SECURITY.md) 私下披露。
