---
description: Common questions about GopherForge startup, ports, Apple Silicon, migrations, production configuration, monitoring and BPM integration.
---

# FAQ

## Startup & Runtime

### Where is my database container after `make compose-up`?

The stack is split in two: stateful services (PostgreSQL/Redis/NATS/MinIO) live in a separate infra stack under the fixed project name `go-admin-kit-infra`. `docker compose down` only stops the app stack — data is never touched. Inspect or reset the data stack explicitly:

```bash
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml ps
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml down -v   # ⚠️ wipes volumes
```

Always pass `-p go-admin-kit-infra` when operating the infra stack.

### Port conflicts?

Change `FRONTEND_PORT` / `GATEWAY_PORT` / `POSTGRES_PORT` / `REDIS_PORT` in `microservices/.env` (defaults 3000/8000/5432/6379).

### Apple Silicon?

Local builds fully support arm64 — set `DOCKER_SOCK=/var/run/docker.sock.raw` in `.env` for Docker Desktop. Official ghcr images ship **`linux/arm64` from `v0.3.0`** (v0.2.0 and earlier are amd64-only; build those locally).

### The migrate container exited — is that normal?

Yes. It's a one-shot job using the standalone `migrator` image (`services/migrator`): wait for PG (up to 30 retries) → run goose migrations from `monitor/migrations/` → exit 0. Services wait for it via `service_completed_successfully`. A non-zero exit is the actual failure signal.

### Which health check endpoints should probes use?

Use `GET /api/v1/health/ready` (through the gateway at `http://localhost:8000/api/v1/health/ready`) and `GET /api/v1/health/live` for core services; horizontal engines also expose `/api/v1/{bpm,im,cc,ticket,notify}/health/ready`. Swarm and Kubernetes liveness/readiness probes call these endpoints directly.

### Is NATS optional?

No — login audit logging depends on it (auth publishes login events; audit consumes them durably).

## Production

### Production startup is rejected with a config error?

That's the **weak-credential & zero-trust guard**, not a bug. Under `APP_ENV=production`, startup validates these settings and prints the offending key:

| Setting | Validation Rule |
|---------|----------------|
| `JWT_SECRET` | Always required: ≥ 32 chars and non-placeholder |
| `POSTGRES_PASSWORD` | Always required: non-empty and not a weak value like `123456` |
| `REDIS_PASSWORD` | Always required on Redis-backed services: non-weak value |
| `GRPC_INTERNAL_TOKEN` | Required when `GRPC_AUTH_REQUIRED=1`: non-empty, non-placeholder |
| `TLS_CERT_PATH` / `TLS_KEY_PATH` / `TLS_CA_PATH` | Required when `GRPC_TLS_REQUIRED=1`: valid readable PEM files |
| Object-storage access/secret key | Validated only when `UPLOAD_STORAGE_TYPE=s3/minio` (`minioadmin` rejected) |
| OAuth `CLIENT_SECRET` | Validated only when OAuth is enabled |
| SMTP password | Validated only when email delivery with SMTP AUTH is enabled |

### What is the default account? Do I need to change it?

`admin / admin123` for local development only. In production, change the password immediately after first login under **System → Users** (also tracked in the go-live checklist).

### No geo location in login logs?

Download the offline IP database: `scripts/download-ip2region.sh`, then restart `system-service` and `audit-service`. Without it the service degrades to an online lookup.

### CSRF protection?

**No general CSRF-token layer** — a documented boundary. The SPA primarily uses `Authorization: Bearer` headers, and optional console cookie sessions (`console_sessions`) use `HttpOnly` + `SameSite=Lax`. Assess cookie-authenticated write operations for your deployment and add explicit CSRF tokens or Origin checks if needed.

### Where is `/metrics`?

Reachable only inside the container network (the gateway does not route it). Enable the monitoring profile for Prometheus/Grafana; `METRICS_ENABLED=false` turns it off.

## Features & Testing

### BPM internal endpoints return 503?

`BPM_INTERNAL_TOKEN` is unset or still a placeholder — fail-closed by design. Configure a strong random token on both sides.

### How do I run smoke tests?

```bash
cd microservices
npm run test:smoke:unit && npm run test:contract              # Runs locally without containers
API_BASE_URL=http://127.0.0.1:8000/api/v1 npm run smoke:api   # Requires gateway to be ready
```

`smoke:api` includes a captcha solver and runs the full captcha → login → API smoke sequence automatically.

### Looking for more?

More: [Deployment](/en/reference/deployment) · [Kubernetes & Helm](/en/reference/kubernetes) · [Upgrading](/en/reference/upgrade) · [Extending](/en/guide/extend) · [GitHub Issues](https://github.com/SuperiorChuo/gopherforge/issues)
