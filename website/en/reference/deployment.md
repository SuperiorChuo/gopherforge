# Deploy the complete product

This guide deploys 16 API services, standalone `migrator`, the embedded AI worker and the React application, plus the optional **v1.1.0** dual-mode high-density core (`allinone-core`). Start the media stack (`freeswitch-cc/`) separately; Hermes control-plane endpoints in `ai-service` are soft-decommissioned (`clients/hermes-manager` remains standalone daemon source). For the source commit and image list, see the [v1.1.0 release notes](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0).

## Prerequisites

- Linux, Docker Engine **24+**, Compose v2. Start capacity planning around 8 CPU / 16 GB, then load-test your actual workload.
- A TLS domain, strong random secrets and tested database/upload backup and recovery.
- Configure `APP_ENV=production`, JWT, PostgreSQL, Redis and internal tokens from `.env.example`. Do not use example passwords.
- Bind service ports to loopback; terminate HTTPS at an upstream proxy in front of Traefik, or issue ACME HTTP-01 edge certificates via `system-service` (`/.well-known/acme-challenge`) hot-reloaded into Traefik `:443`.
- Configure your own AI, official-account, SMS and telephony providers. Included source code does not activate these integrations.
- Pay currently provides only a mock channel for isolated tests/demos. WeChat Pay and Alipay adapters are not implemented; merchant credentials alone cannot enable real payments. Keep `PAY_DEMO_MODE` disabled in production.

## Build from source

```bash
git clone --branch v1.1.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge
cp microservices/.env.example microservices/.env
# Edit security and integration settings first.
make compose-up
```

This creates the shared network, starts the separate infrastructure stack, and uses the `compose-fallback` profile for the application. The gateway defaults to `http://localhost:8000`; add TLS for production. Initial credentials are `admin` / `admin123`; change the password immediately.

## Published images

The release workflow builds **19 unique multi-architecture main-application images**: 16 API services + standalone `migrate` (`services/migrator`) + `frontend` + the dual-mode `allinone` core image (the AI worker runs embedded inside `ai-service`). Media and client delivery are separate. Dual-architecture releases started with **v0.3.0**, but always verify the actual manifests and public commit SHA for each release.

Pull the `v1.1.0` images from GHCR and start the application.

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v1.1.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
```

## Dual-mode high-density deployment (Swarm `allinone-core`)

In Docker Swarm, you can optionally deploy `microservices/docker-stack.allinone.yml` to consolidate the 6 high-frequency core domains (`auth`, `identity`, `system`, `audit`, `file`, `monitor`) into 2 HA `allinone-core` replicas:

- Reduces core platform containers from 10 to **2 (-80%)** and core memory to ~38 MiB (**-65%**).
- Core routes bypass Traefik `ForwardAuth` HTTP sub-requests via an in-process 16-shard L1 auth cache, while compatibility listeners (`8081`–`8086`, including `:8082/internal/verify`) and gRPC (`9081`–`9083` over Consul-free `dns:///`) keep the remaining 10 business microservices working unchanged.
- `SHUTDOWN_DRAIN_SECONDS=5`, `/internal/lb-health` and 1s Traefik active healthchecks deliver true zero-502 `start-first` rolling updates (`./scripts/fast-deploy.sh allinone-core`).

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v1.1.0
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core
```

## Optional components

On first use, the `storage` profile builds MinIO for Linux AMD64 or ARM64. The build needs access to Alpine packages and MinIO’s GitHub release assets. It verifies the server and `mc` by SHA-256 and uses the existing MinIO data volume.

```bash
docker compose --profile compose-fallback --profile monitoring up -d
docker compose --profile compose-fallback --profile tracing up -d
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml --profile storage up -d
```

The [complete deployment guide](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/deployment.md) includes Nginx/HTTPS and independent media/client instructions. For zero-downtime rolling updates, deploy `microservices/docker-stack.yml` in Docker Swarm (`auth-service`, `system-service` and `frontend` run 2 replicas with `start-first` rollouts). Do not expose administrative dashboards publicly.

## Upgrade and recover

- Pin the version and full public commit SHA; back up and rehearse on an isolated copy.
- For 1.0.0 → 1.1.0, preserve all published SQL files and append only forward-only hot-path and duplicate-index cleanup migrations (`perf_hot_path_indexes`, `perf_dedup_indexes`) via `release-map.json`; all new migrations explicitly reject `Down`. Never run `goose down/reset`.
- For 0.9.0 → 1.0.0, preserve all published SQL files (up to `000116`) and append only forward-only Hermes decommission and Agent Kernel v1/v2/v3 migrations (`decommission_hermes_menus_permissions`, `agent_kernel_sessions`, `agent_kernel_hitl`, `agent_kernel_hybrid_rag`) via `release-map.json`; all new migrations explicitly reject `Down`. Never run `goose down/reset`.
- For 0.8.0 → 0.9.0, freeze all **84 published monitor SQL files, with highest version `000113`**, at their existing paths and bytes, appending only `000114`–`000116`.
- Application rollback is not schema rollback. Restore the tested, matching database and application versions rather than simply selecting an old image.
- Health checks do not replace API, worker, UI, live-monitoring and required external-provider acceptance.
- Same-host isolation requires independent networks, volumes, container names, ports and credentials. Never reuse production data.

See [Upgrades](/en/reference/upgrade), [Observability](/en/modules/observability) and [Release validation](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/release-validation.md).
