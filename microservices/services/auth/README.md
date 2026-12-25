# `auth-service`（身份认证、SSO/OIDC 与网关 ForwardAuth · `v2.5.0`）

> 完整认证与安全指南见文档站：[身份认证与安全](https://superiorchuo.github.io/gopherforge/docs/modules/auth.html) · [English Guide](https://superiorchuo.github.io/gopherforge/docs/en/modules/auth.html) · [安全开发规范](https://superiorchuo.github.io/gopherforge/docs/guide/security-dev.html)。

**`auth-service`**（HTTP `:8082`，Schema `public`）是 GopherForge 核心平台底座的身份认证、令牌签发与零信任网关鉴权服务，支持独立 `replicas: 2+` 多副本部署或合入双模 `allinone-core`（6 核合一）运行，生产启用 **`CORE_DB_SCOPE=strict`**（映射为 `GAK_DB_SCOPE=strict`，配合 `gak_rt_core` PostgreSQL `FORCE RLS` DefaultDeny）。

## 核心职责

- **网关 `ForwardAuth` 与多形态凭据**：暴露内网 `GET /internal/verify` 端点（挂于限流与访问日志之前避免重复计数），配合 Traefik `auth-sanitize` 清空伪造 `X-Auth-*` 请求头后注入可信身份与权限上下文；统一支持 Access/Refresh JWT（含 `JWT_PREVIOUS_SECRETS` 平滑轮换与 Refresh Token 轮转）、控制台 Cookie 会话与个人访问令牌（PAT）。
- **MFA、Passkey 与 Step-Up 二次验证**：支持图形验证码、TOTP 动态口令（含恢复码）、WebAuthn Passkey（无密码登录与 2FA）、邮箱/OTP 验证码登录与密码重置，以及高危操作 Step-Up 二次校验（强制拒绝 PAT 绕过）。
- **企业 SSO 与 OAuth2 / OIDC 授权服务器**：支持 GitHub / 微信 OAuth 与多租户企业 OIDC/SSO 接入（含自动发现）；内置标准 OAuth2/OIDC Server（`/oauth2/authorize`、`/oauth2/token`、`/oauth2/introspect`、`/oauth2/revoke`、`/oauth2/userinfo`、`.well-known/openid-configuration`、JWKS 密钥轮换及 RFC 8628 Device Authorization）。
- **登录风控与低延迟缓存**：内置登录失败防爆破与被封 IP 解封管理（`/api/v1/login-security/*`），通过 Redis 发布登录事件供 `audit-service` 消费；敏感凭证经 `secretbox`（`AUTH_SECRET_ENCRYPTION_KEY`）加密存储，Auth L1 缓存经 Redis Pub/Sub 跨副本毫秒级失效。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` | `8082` | HTTP 监听端口，健康探针 `/api/v1/health/{live,ready}`，指标 `/metrics` |
| `CORE_DB_SCOPE` / `GAK_DB_SCOPE` | `strict`（生产） | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_core` 角色） |
| `JWT_SECRET` / `JWT_PREVIOUS_SECRETS` | — | JWT 签名主密钥（生产 ≥32 字节）与无停机轮换历史密钥列表 |
| `AUTH_SECRET_ENCRYPTION_KEY` | — | TOTP/SSO/OAuth2 客户端密钥静态加密主密钥（`secretbox`） |
| `OIDC_ISSUER_URL` | 空 | OIDC Discovery 发布的 Issuer 基址 |
| `WEBAUTHN_ENABLED` / `WEBAUTHN_RP_ID` / `WEBAUTHN_RP_ORIGINS` | `false` / 空 | 启用 Passkey 所需的 Relying Party 域名与合法来源白名单 |
| `REDIS_HOST` / `NATS_URL` | — | 会话/验证码/L1 缓存失效、登录事件发布与审计事件投递 |

## 本地运行

先在 `microservices/` 目录启动独立数据栈（PostgreSQL 18 / Redis 8 / NATS）并完成迁移，再启动本服务：

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/auth && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/login`、`/api/v1/auth/`、`/api/v1/oauth/`、`/api/v1/oauth2/`、`/api/v1/user/{me,profile,password,2fa}`、`/api/v1/login-security/`、`/api/v1/console-routes`；内网 ForwardAuth 端点 `/internal/verify` 仅对网关开放。OAuth2/OIDC 设计参考见 `docs/design/oauth2-server.md`。
