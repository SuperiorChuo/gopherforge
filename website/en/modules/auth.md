---
title: Auth & Security
description: "GopherForge Auth v2 authentication & security suite: Password/OTP/Passkey/Enterprise SSO, dual JWT rotation, TOTP 2FA, PATs, Step-Up, OAuth2/OIDC server, and Traefik auth-chain verification."
---

# Auth & Security

The **`auth-service`** (HTTP `:8082`, stateless `replicas: 2+` HA, `CORE_DB_SCOPE=strict` PostgreSQL `FORCE RLS`, and optional zero-hop `allinone-core` mode) owns the end-to-end authentication chain — from passwordless/MFA sign-in, enterprise SSO, and OIDC identity issuance to unified gateway verification.

<TopologyDiagram variant="auth" />

Session recovery loads identity and permissions independently of menus. After two retries for temporary errors, you can retry manually or sign in again. Required and voluntary password changes both require 8–128 UTF-8 bytes including ASCII uppercase, lowercase and a digit.

## Capabilities

- **Multiple sign-in methods**:
  - **Password login** with captcha and Redis-backed rate limiting (lockout threshold/window hot-configurable under "System Settings → Security Policy").
  - **Email / SMS OTP passwordless login & password reset**: 6-digit CSPRNG one-time codes stored hashed (5-minute TTL, max 5 attempts, constant-time compare) with dual per-IP and per-target rate limiting plus 60s send cooldown (`/api/v1/auth/otp/send`, `login`, `reset-password`).
  - **Passkey / WebAuthn passwordless login & hardware 2FA**: supports Touch ID, Face ID, Windows Hello, and hardware security keys (YubiKey) for discoverable usernameless login, one-tap 2FA alternative to TOTP codes, and **SignCount clone detection** (rejects regressions, flags `clone_warning`, and emits `passkey.clone_detected` audit logs).
  - **Tenant-scoped Enterprise SSO (OIDC / OAuth2)**: managed per tenant under "System → Enterprise SSO", with presets for generic OIDC, WeCom, Feishu, DingTalk, GitHub, Google, Keycloak, and Okta; includes SSRF-protected OIDC Discovery auto-fill, PKCE + one-time `state` verification, JIT user provisioning, and external group-to-role mapping, while preserving legacy env-based GitHub/WeChat OAuth compatibility.
- **Dual JWT tokens & zero-downtime key rotation**: Access + Refresh tokens with `JWT_PREVIOUS_SECRETS` multi-key verification for zero-downtime secret rotation; Refresh Tokens carry `family_id` so replaying a previously rotated token revokes the entire token family's active sessions (OAuth Security BCP).
- **Concurrent-refresh protection**: one page reuses its in-flight refresh request; multiple tabs coordinate through Web Locks or a local lease, while the server atomically consumes the old refresh token in Redis to prevent duplicate rotation and false logouts.
- **TOTP two-factor with replay protection**: compatible with standard authenticator apps; secrets are encrypted at rest via `authsecret` (AES-256-GCM) with transparent legacy plaintext compatibility, and consumed 30-second `time_step` values are recorded in Redis (90s TTL) to block replay within the validity window.
- **Personal Access Tokens (PAT `gf_pat_*`)**: scoped CLI/automation tokens with hot-path L1 + Redis caching, Redis Pub/Sub cross-replica invalidation, async throttled `last_used_at` write-back, create/revoke audit trails, and dual-layer blocking (ForwardAuth + auth route middleware) preventing PATs from invoking sensitive account-security endpoints.
- **Platform-wide Step-Up verification (`X-Step-Up-Token`)**: issues single-use 120s tokens bound to `(user_id, tenant_id, scope, jti)` via one-tap Passkey or Password (+ TOTP), enforcing fresh confirmation on edge certificate key export (`edge-cert-export`), disabling 2FA (`totp.disable`), rotating OAuth2 client secrets (`oauth2.client.rotate_secret`), creating privileged PATs (`pat.create.privileged`), and mutating enterprise SSO IdPs (`sso.provider.manage`).
- **Online users & login events**: Redis session tracking with single-session and revoke-others controls; durable login audit events delivered via NATS JetStream.

## ForwardAuth: authenticate once

Protected routes attach Traefik's `auth-chain` (`auth-sanitize` strips forged headers first, then `auth-verify` ForwardAuth), while `internal-api-deny` returns edge `403` for external `/api/v1/*/internal/*` requests. The auth service verifies credentials and injects 6 trusted identity headers:

| Header | Meaning |
|--------|---------|
| `X-Auth-User-ID` | Verified numeric user ID |
| `X-Auth-Username` | Verified username |
| `X-Auth-Tenant-ID` | Active tenant ID |
| `X-Auth-Platform-Admin` | Platform admin flag (`"1"` / `"0"`) |
| `X-Auth-Permissions` | Comma-separated permission codes (max 16 KiB) or `"*"` (PAT-scoped) |
| `X-Auth-Token-Type` | Credential type: `"jwt"`, `"cookie"`, or `"pat"` |

Downstream services read these headers via `shared/pkg/middleware` (Bearer JWT / Cookie fallback only on direct internal calls), so new services get auth for free. Optional console cookie sessions (`console_sessions`) use `HttpOnly` + `SameSite=Lax`. In `allinone-core` mode, core traffic uses in-process zero-hop verification sharing the same L1 cache and invalidation channel.

## Password & secret-at-rest security

- **Argon2id auto-upgrade & 128-character passwords**: passwords support 8–128 characters and new passwords hash with **Argon2id**; existing bcrypt hashes verify seamlessly and transparently upgrade to Argon2id on successful login. Changing a password automatically revokes other active sessions and console sessions while keeping the caller's current session usable.
- **Hot-configurable policies**: password-history reuse limits and max-age forced rotation (`must_change_password`) are hot-configurable under `security.policy`; WebAuthn RP settings can be hot-configured in the admin console under System Settings → Security Settings (`security.webauthn`, backward-compatible with `auth.webauthn`) with instant invalidation, falling back to `WEBAUTHN_RP_ID`, `WEBAUTHN_RP_DISPLAY_NAME`, and `WEBAUTHN_RP_ORIGINS`.
- **At-rest encryption**: OIDC RS256 private keys, `users.totp_secret`, and tenant SSO `client_secret_enc` are encrypted at rest via `authsecret` (`shared/pkg/secretbox` AES-256-GCM); plaintext secrets are never returned in API responses.

## OAuth2 authorization server + OIDC

Beyond acting as an external SSO client, GopherForge is a full **OAuth2 / OIDC authorization server** — third-party apps and CLIs can "sign in with your platform account":

- **Grant types**: `authorization_code` (+ PKCE, enforced for public clients), `refresh_token`, `client_credentials` (service-to-service), and **RFC 8628 Device Authorization Grant** (`urn:ietf:params:oauth:grant-type:device_code`) for CLIs and headless devices.
- **Protocol endpoints**: `/oauth2/authorize` (consent page), `/oauth2/device_authorization` (device code issuance paired with `/oauth/device`), `/oauth2/token`, `/oauth2/introspect`, `/oauth2/revoke`, `/oauth2/userinfo`, and `/oauth2/logout` (OIDC `end_session_endpoint` verifying multi-`kid` `id_token_hint` and strictly allowlisted `post_logout_redirect_uri` to prevent open redirects).
- **OIDC multi-`kid` zero-downtime rotation**: the `openid` scope issues **RS256 `id_token`** JWTs with `/oauth2/.well-known/openid-configuration` discovery and `/oauth2/jwks`. RSA-2048 keys persist encrypted in `system_settings` for multi-replica sharing and support zero-downtime rotation (new tokens sign with the active `kid` while JWKS keeps the previous public key for verification).
- **Console & self-service governance**: "System → OAuth2 Apps" manages clients (redirect-URI scheme allowlist, Step-Up protected secret rotation) and token revocation; users can review and revoke their authorized third-party apps from "Profile → Security Center".
- **Hardening** (from adversarial review): the OIDC private key cannot be read through the generic settings API; `introspect` only inspects tokens issued to the caller; refresh rotation guards against concurrent double-spend, and reuse of a revoked refresh token revokes the whole token family (OAuth Security BCP).

## Refresh failure boundary

The browser first adopts a newer token pair published by another tab. It redirects to login only when no usable pair remains, the refresh lease times out, or the server confirms that the refresh token is invalid. Server-side rotation is still a one-time consume operation; callers must not retry the same old refresh token.

## Security review

The auth surface has been through several rounds of adversarial security review (supply chain, timing oracles, token-family attacks, redirect hijacking, SSRF, WebAuthn clone counters); fixes ship with regression tests. Please report issues privately per [SECURITY.md](https://github.com/SuperiorChuo/gopherforge/blob/main/SECURITY.md).
