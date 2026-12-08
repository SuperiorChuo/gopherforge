# System Config & Ops

The **system service** hosts operational features with one principle: **configurable parameters live in the database and hot-reload; environment variables are only fallbacks**.

## System Settings (DB Hot Config)

`system_settings` stores JSON per `group.key`; the console renders forms metadata-driven. Services read via a TTL-cached reader (~30s to take effect, no restarts). Examples include `security.policy` and `ai.provider`. Includes platform-level `/api/v1/system-settings` and allowlisted per-tenant overrides `/api/v1/tenant-settings`.

## Dictionaries

Two-level type/item structure backing dropdowns, select menus, and status tags across the console.

## Notices

Publish and retire operational announcements shown after login.

## SMS Management

Channels (pluggable providers: `debug` / Aliyun / Tencent) + templates + send logs; the `debug` provider enables zero-dependency local development.

Services on the same container network can call `POST /internal/v1/sms/send` with `tenant_id`, `mobile`, `template_code`, and `params`. The endpoint requires `X-Internal-Token`, returns 503 when `SYSTEM_INTERNAL_TOKEN` is unset, and rejects weak placeholder values in production.

## Error Codes

Edit user-facing error messages online, taking effect in ~30 seconds — no redeploy required to fix copy.

## Online Users & WebSocket Notifications

- **Online users**: view and force-logout active sessions tracked in Redis.
- **WebSocket notifications**: `/api/v1/ws/notifications` uses short-lived single-use `wsticket` handshake tokens (`system-open` route) so long-lived JWTs stay out of URL query strings.

## Edge TLS Certificates (ACME HTTP-01)

`system-service` is the sole ACME HTTP-01 owner (`/.well-known/acme-challenge` and `/api/v1/edge-certs`), encrypting ACME/certificate private keys with **AES-256-GCM**, gating private-key export behind password + TOTP verification, and writing Traefik file-provider configs for zero-restart TLS hot reload (`system-service` runs 2-replica `start-first` HA in Swarm).
