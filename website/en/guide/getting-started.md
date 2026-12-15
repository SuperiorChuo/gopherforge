---
description: Start the GopherForge gateway, 12 API services, standalone migrator, embedded AI worker, React, PostgreSQL, Redis and NATS with Docker Compose.
---

# Run GopherForge locally {#getting-started}

Start the gateway, Go services and React console with Docker Compose, then sign in for the first time.

## Requirements

::: info Before you start
Use a separate test environment with an empty database. Install Git, Make, Docker Engine **24+** and Docker Compose v2. On macOS and Windows, use [Docker Desktop](https://www.docker.com/products/docker-desktop/).
:::

For local development without application containers, install Go **1.27.5+** and Node.js **20.19+ / 22.12+** (24 recommended).

## Start the services {#one-command-startup}

This example uses `v2.2.0`. Check the ports and credentials in `microservices/.env` before running the last command.

```bash
git clone --depth 1 --branch v2.2.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge
cp -n microservices/.env.example microservices/.env
make compose-up
```

The stack includes Traefik, 12 API services, the standalone `migrator`, the AI worker inside `ai-service`, the React 19 console, PostgreSQL, Redis and NATS. Start the call center media stack (`freeswitch-cc`) separately and configure external providers as needed.

## Check the gateway

```bash
curl -i http://127.0.0.1:8000/api/v1/health/ready
```

After the first build, check for `HTTP 200` and `data.status` equal to `ok`, then open the gateway to sign in.

| Entry | URL |
|------|------|
| Unified gateway (recommended) | http://localhost:8000 |
| Frontend direct | http://localhost:3000 |
| Health check | http://localhost:8000/api/v1/health/ready |

## Default account

| Username | Password |
|--------|------|
| `admin` | `admin123` |

::: warning Change before going live
Rotate the default password, `JWT_SECRET` and all datastore credentials in `.env`. See [Production Deployment](/en/reference/deployment).
:::

## Verify the stack

```bash
npm ci --prefix microservices/web
bash scripts/verify-product.sh all
cd microservices
docker compose --profile compose-fallback config --quiet
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml config --quiet
API_BASE_URL=http://127.0.0.1:8000/api/v1 npm run smoke:api
```

## Local dev mode (optional)

Run only the infra containers and hot-reload services/frontend on your machine:

Run the long-lived commands in three separate terminals:

```bash
# Terminal 1: dependency containers
cd microservices
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d go-admin-kit-postgres go-admin-kit-redis go-admin-kit-nats

# Terminal 2: the Go service under development (auth as an example)
cd microservices/services/auth
go run ./cmd

# Terminal 3: frontend HMR
cd microservices/web
npm ci
npm run dev
```

## Port conflicts

Defaults: frontend `3000`, gateway `8000`, PostgreSQL `5432`, Redis `6379`. Change the matching `*_PORT` in `microservices/.env`.

## Next

- How the services are split → [Architecture](/en/guide/architecture)
- Add your first business module → [Extending](/en/guide/extend)
- Or explore the [Live Demo](https://superiorchuo.github.io/gopherforge/) (frontend-only fake data, any account logs in)
