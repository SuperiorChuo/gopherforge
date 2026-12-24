---
title: Kubernetes & Helm Enterprise Deployment
description: Official GopherForge v2.5.0 dual-mode Kubernetes Helm Chart (platform/deploy/helm/go-admin-kit) deployment guide covering allinone and microservices topologies, values-prod.yaml hardening, cert-manager internal gRPC mTLS hot rotation, 7/7 PostgreSQL RLS strict, edge internal-api-deny, and HPA/PDB/NetworkPolicy.
---

# Kubernetes & Helm Enterprise Deployment

Starting with `v2.5.0`, GopherForge ships an official enterprise Helm Chart under `platform/deploy/helm/go-admin-kit/` (`Chart.yaml` version `2.5.0` / `appVersion: "v2.5.0"`), ready for **k3s, self-managed Kubernetes, and managed clusters (EKS, GKE, AKS, ACK, TKE)**. If you operate 1–3 Linux hosts without Kubernetes operations overhead, start with the Docker Compose / Dual-Mode Swarm playbook in [Production Deployment](/en/reference/deployment); use this guide when targeting Kubernetes autoscaling and zero-trust cluster governance. For low-level Compose-to-K8s resource mappings, see [docs/deploy-k8s.md](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/deploy-k8s.md).

<TopologyDiagram variant="kubernetes" />

## Quick Install (Three Profiles)

By default the chart deploys `topology.mode=allinone` (2 HA replicas of `allinone-core` consolidating the 6 core domains + 6 independent business microservices + `frontend` + a `migrator` pre-install/pre-upgrade hook) using the multi-architecture `v2.5.0` GHCR images:

```bash
# 1. Evaluation / staging install (allinone-core 2x HA + business engines)
helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace

# 2. Hardened production overlay (GAK_SCHEMA_MODE=verify, 7/7 RLS strict, Redis Sentinel, NetworkPolicy, HPA/PDB/ServiceMonitor)
# Pre-provision the secret named in security.existingSecret (default: go-admin-kit-prod-secrets) via ExternalSecrets / Vault / kubectl
helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace \
  -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml

# 3. Hardened production + automated cert-manager internal gRPC mTLS with zero-restart leaf rotation
helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace \
  -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml \
  --set security.grpcMtls.enabled=true
```

::: tip Switching to 12 standalone microservices
If you prefer independent Deployments and per-service scaling for `auth`, `identity`, `system`, `audit`, `file`, and `monitor` as well, pass `--set topology.mode=microservices`. All 12 API services default to `replicas: 2` with `PodDisruptionBudget` enabled.
:::

## Dual-Mode Topology & Chart Manifest Layout

| Template | Managed Resources & Responsibilities |
|---|---|
| `templates/allinone-core.yaml` | `allinone-core` Deployment when `topology.mode=allinone` (serving 6 core domains over HTTP `:8080`–`:8086` and internal gRPC `:9081`–`:9083`) |
| `templates/deployments.yaml` | Independent business microservices (`ai`, `im`, `cc`, `bpm`, `ticket`, `notify`), `frontend`, and the 6 standalone core Deployments in `microservices` mode (all non-root with `readinessProbe` / `livenessProbe`) |
| `templates/services.yaml` | ClusterIP Services matching Compose container names (`go-admin-kit-*`, requiring zero env var changes) plus Headless Services (`go-admin-kit-identity-headless`, `go-admin-kit-ai-headless`) for multi-replica gRPC `round_robin` |
| `templates/migrator-job.yaml` | Helm `pre-install,pre-upgrade` hook Job running the dedicated `go-admin-kit-migrate:v2.5.0` image under a PostgreSQL advisory lock |
| `templates/traefik-ingressroute.yaml` | Traefik CRD `IngressRoute` + `Middleware` chain: `auth-sanitize` (header stripping) → `auth-verify` (forwarding all 6 `X-Auth-*` headers) → `auth-chain`, plus priority-500 `internal-api-deny` (`noop@internal`) edge blocking |
| `templates/grpc-mtls.yaml` | `cert-manager.io/v1` self-bootstrapped internal CA (`Issuer` + `Certificate`) and workload mutual-TLS leaf certificate (ECDSA P-256, `rotationPolicy: Always`) covering every internal gRPC Service SAN |
| `templates/networkpolicy.yaml` | Isolates east-west internal gRPC ports (`:9081`–`:9087`) to in-cluster workload Pods only, blocking direct ingress-controller or cross-namespace access |
| `templates/hpa-pdb.yaml` | `HorizontalPodAutoscaler` and `PodDisruptionBudget` (`minAvailable: 1` by default; `minAvailable: 2` for `allinoneCore` in `values-prod.yaml`) |
| `templates/servicemonitor.yaml` | Prometheus Operator `ServiceMonitor` (`15s` scrape interval) for automatic telemetry discovery |
| `templates/configmap.yaml` / `secret.yaml` | Non-secret runtime config and secret plumbing (production binds `security.existingSecret` to ExternalSecrets / Vault) |

## Production Hardening Baseline (`values-prod.yaml`)

`values-prod.yaml` turns on every enterprise defense-in-depth guardrail out of the box:

| Hardening Layer | Key Helm Values | Production Behavior |
|---|---|---|
| **External Secrets** | `security.existingSecret: go-admin-kit-prod-secrets` | Keeps credentials out of Helm releases by referencing a Vault / ExternalSecrets-managed Kubernetes Secret |
| **Schema Drift Lock** | `global.schemaMode: verify` | Startup verifies `public.goose_db_version` matches the expected migration and forbids runtime application DDL |
| **7/7 PG RLS `strict`** | `security.runtimeRoles.enabled: true` (all 7 domains `scope: strict`) | `core`, `ai`, `notify`, `im`, `cc`, `bpm`, and `ticket` connect as unprivileged `NOBYPASSRLS` roles (`gak_rt_*`) with DefaultDeny (`gak.scope='deny'`) on unscoped queries |
| **East-West gRPC Auth** | `security.grpcAuthRequired: true` | Fails closed on startup if `GRPC_INTERNAL_TOKEN` is missing; enforces constant-time `x-internal-token` validation on Unary/Stream RPCs and disables gRPC Reflection in `production` |
| **Edge Internal Deny** | `security.blockExternalInternalAPIs: true` | Priority-500 Traefik `IngressRoute` blocks external traffic to `/api/v1/internal/*` and `/api/v1/{ai,bpm,notify,cc}/internal/*` via `noop@internal` |
| **Stateful Infra** | `externalInfra.postgres.sslMode: require`, `redis.sentinelEnabled: true`, `storage.type: s3` | Recommended managed PostgreSQL 18 (with `pgvector`), 3-node Redis Sentinel, and S3-compatible object storage |
| **Elastic HA & Telemetry** | `allinoneCore.replicas: 3`, `networkPolicy.enabled: true`, `observability.serviceMonitor.enabled: true` | Starts at 3 core replicas (HPA 3–10, PDB `minAvailable: 2`), 5% OTel tracing sample ratio, and 15s Prometheus scraping |

## Automated `cert-manager` Internal gRPC mTLS & Zero-Restart Rotation

Enabling `--set security.grpcMtls.enabled=true` renders `templates/grpc-mtls.yaml` and mounts `/etc/gak/grpc-tls` (read-only Secret volume) into every gRPC-enabled Pod:

1. **Automated Certificate Lifecycle**:
   - Bootstraps an internal self-signed CA (`caDuration: 87600h` / 10y, or point `security.grpcMtls.certManager.existingIssuerName` at your enterprise Vault / Step-CA `ClusterIssuer`);
   - Issues an ECDSA P-256 leaf certificate with both `server auth` and `client auth` Extended Key Usages (`duration: 2160h` / 90d, `renewBefore: 360h` / 15d, `rotationPolicy: Always`), covering `go-admin-kit-{allinone,monitor,audit,identity,notify,bpm,ai}`, corresponding `*-headless` names, and cluster FQDNs.
2. **Zero-Restart Go Hot Reload**:
   - Pods automatically receive `GRPC_TLS_REQUIRED=1`, `TLS_CERT_PATH=/etc/gak/grpc-tls/tls.crt`, `TLS_KEY_PATH=/etc/gak/grpc-tls/tls.key`, and `TLS_CA_PATH=/etc/gak/grpc-tls/ca.crt`;
   - `shared/pkg/tlsutil` and `shared/pkg/grpcx` track certificate file `mtime` and hot-reload both server credentials (`GetConfigForClient`) and client mutual credentials (`GetClientCertificate`) plus CA pools on every TLS handshake — renewing secrets seamlessly without Pod restarts.

## Multi-Replica gRPC Load Balancing & Million-Scale IM

- **gRPC Connection Rebalancing**: `grpcx.NewServer` enables `MaxConnectionAge=5m` by default so long-lived HTTP/2 connections periodically rebalance across new Pods. For strict per-RPC `round_robin` on high-traffic gRPC services (`identity`, `ai`), `templates/services.yaml` exposes Headless Services (`clusterIP: None`) compatible with native `GRPC_DISCOVERY_MODE=dns` and `CONSUL_ADDR=disabled`.
- **L-Tier IM Edge**: For million-scale IM fanout, pair this chart with Centrifugo StatefulSets and `IM_TRANSPORT=hybrid|centrifugo` + `IM_WRITE_MODE=jetstream` + `imsink` as documented in [IM Real-Time Messaging](/en/modules/im).

## Contract Tests & Manifest Rendering Verification

`scripts/tests/test_helm_chart.py` verifies all 12 service definitions, `replicas >= 2`, complete 6-header `auth-sanitize`/`auth-verify` parity, `internal-api-deny`, `NetworkPolicy` gRPC port isolation, 7/7 `strict` runtime roles, and `cert-manager` mTLS mounts:

```bash
# Run Helm chart contract tests locally
python3 -m unittest scripts/tests/test_helm_chart.py -v

# Render full hardened production + mTLS manifests for inspection
helm template go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit \
  -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml \
  --set security.grpcMtls.enabled=true > /tmp/gak-rendered.yaml
```
