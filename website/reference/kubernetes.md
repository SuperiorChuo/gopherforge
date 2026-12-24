---
title: Kubernetes 与 Helm 企业级部署
description: GopherForge v2.5.0 官方双模 Kubernetes Helm Chart（platform/deploy/helm/go-admin-kit）部署指南：覆盖 allinone 与 microservices 双拓扑、values-prod.yaml 生产加固、cert-manager 内部 gRPC 双向 mTLS 热轮转、7/7 PostgreSQL RLS strict、Traefik 边缘阻断与 HPA/PDB/NetworkPolicy。
---

# Kubernetes 与 Helm 企业级部署

自 `v2.5.0` 起，仓库内置官方企业级 Helm Chart（`platform/deploy/helm/go-admin-kit/`，`Chart.yaml` 版本 `2.5.0` / `appVersion: "v2.5.0"`），支持 **k3s / 自建 K8s / 云托管集群（EKS、ACK、TKE、GKE）**一键交付。若仅使用 1–3 台 Linux 主机，优先参考 [生产部署与高可用运维指南](/reference/deployment) 的 Docker Compose / Swarm 双模路线；需要 K8s 弹性伸缩与零信任网格治理时使用本指南。完整底层迁移映射另见仓库 [docs/deploy-k8s.md](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/deploy-k8s.md)。

<TopologyDiagram variant="kubernetes" />

## 快速安装（三种档位）

Helm Chart 默认采用 `topology.mode=allinone`（6 核合一 `allinone-core` 双副本 + 6 独立业务微服务 + `frontend` + `migrator` 预安装 Hook），镜像默认指向 GHCR `v2.5.0` 多架构正式版：

```bash
# 1. 开发/评估快速安装（默认 allinone-core 2 副本 + 业务微服务）
helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace

# 2. 企业生产加固安装（强制 GAK_SCHEMA_MODE=verify、7/7 RLS strict、Redis Sentinel、NetworkPolicy、HPA/PDB/ServiceMonitor）
# 需先通过 ExternalSecrets / Vault / kubectl 创建 security.existingSecret 指定的 Secret（默认 go-admin-kit-prod-secrets）
helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace \
  -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml

# 3. 生产加固 + 一键开启 cert-manager 内部 gRPC 双向 mTLS 与证书自动热轮转（免重启 Pod）
helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace \
  -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml \
  --set security.grpcMtls.enabled=true
```

::: tip 切换 12 独立微服务拓扑
如集群资源充裕、希望将 `auth` / `identity` / `system` / `audit` / `file` / `monitor` 也拆为独立 Deployment 按服务粒度水平扩缩，只需追加 `--set topology.mode=microservices`（默认全部 12 个 API 服务均为 `replicas: 2` 且启用 `PodDisruptionBudget`）。
:::

## 双模拓扑与 Chart 清单结构

| 模板文件 | 负责资源与作用 |
|---|---|
| `templates/allinone-core.yaml` | `topology.mode=allinone` 时的 `allinone-core` Deployment（兼容 6 个核心域 HTTP `:8080`–`:8086` 与 gRPC `:9081`–`:9083`） |
| `templates/deployments.yaml` | 独立业务微服务（`ai`/`im`/`cc`/`bpm`/`ticket`/`notify`）、`frontend`，以及 `microservices` 模式的 6 个核心服务 Deployment（全部非 root、只读安全上下文、`readinessProbe`/`livenessProbe`） |
| `templates/services.yaml` | 沿用 Compose 容器名的 ClusterIP Service（`go-admin-kit-*`，环境变量零改动）与用于多副本 gRPC `round_robin` 均衡的 Headless Service（`go-admin-kit-identity-headless`、`go-admin-kit-ai-headless`） |
| `templates/migrator-job.yaml` | 使用独立 `go-admin-kit-migrate:v2.5.0` 镜像的 Helm `pre-install,pre-upgrade` Hook Job（带 PostgreSQL 咨询锁与有界重试） |
| `templates/traefik-ingressroute.yaml` | Traefik CRD `IngressRoute` + `Middleware`：`auth-sanitize`（清洗伪造头）→ `auth-verify`（透传完整 6 项 `X-Auth-*` 头）→ `auth-chain` 链式鉴权，以及最高优先级 `internal-api-deny`（`noop@internal`）边缘阻断 |
| `templates/grpc-mtls.yaml` | `cert-manager.io/v1` 自举内部根 CA（`Issuer` + `Certificate`）与覆盖全量 gRPC 服务 DNS SAN 的工作负载双向 mTLS 证书（ECDSA P-256、`rotationPolicy: Always`） |
| `templates/networkpolicy.yaml` | 默认隔离东西向流量：仅放通集群内业务 Pod 访问内部 gRPC 端口（`:9081`–`:9087`），严禁 Ingress 控制器或外部命名空间直连 gRPC 端口 |
| `templates/hpa-pdb.yaml` | `HorizontalPodAutoscaler`（CPU 弹性扩缩）与 `PodDisruptionBudget`（默认 `minAvailable: 1`，生产 `allinoneCore` 为 `minAvailable: 2`） |
| `templates/servicemonitor.yaml` | Prometheus Operator `ServiceMonitor`（默认 `15s` 抓取间隔），自动对接全服务指标 |
| `templates/configmap.yaml` / `secret.yaml` | 非敏感配置注入与 Secret 托管（生产通过 `security.existingSecret` 接入 Vault / ExternalSecrets） |

## 生产加固基线（`values-prod.yaml`）

`values-prod.yaml` 将所有企业级纵深防御项一键拉满：

| 加固维度 | 关键 Helm 配置项 | 生产行为 |
|---|---|---|
| **外部密钥托管** | `security.existingSecret: go-admin-kit-prod-secrets` | 不在 Helm Release 内明文保存密码，对接 ExternalSecrets / Vault / SealedSecrets |
| **Schema 防漂移** | `global.schemaMode: verify` | 业务 Pod 启动校验 `public.goose_db_version`，严禁运行期执行任何 DDL |
| **7/7 全域 PG RLS `strict`** | `security.runtimeRoles.enabled: true`（7 域全 `scope: strict`） | `core`/`ai`/`notify`/`im`/`cc`/`bpm`/`ticket` 全部使用非特权 `NOBYPASSRLS` 角色 `gak_rt_*`，无租户查询默认 `gak.scope='deny'` |
| **东西向 gRPC 令牌** | `security.grpcAuthRequired: true` | `grpcx` 启动时强校验 `GRPC_INTERNAL_TOKEN`，缺配即拒绝启动，所有 Unary/Stream RPC 恒定时间校验 `x-internal-token`；`APP_ENV=production` 自动关闭 gRPC Reflection |
| **边缘内部路径阻断** | `security.blockExternalInternalAPIs: true` | Traefik `IngressRoute` 优先级 500 拦截 `/api/v1/internal/*` 及 `/api/v1/{ai,bpm,notify,cc}/internal/*`，经 `noop@internal` 直接拒绝外部访问 |
| **高可用底座** | `externalInfra.postgres.sslMode: require`、`redis.sentinelEnabled: true`、`storage.type: s3` | 生产推荐云 RDS PostgreSQL 18（启用 `pgvector`）、Redis Sentinel 三节点与兼容 S3 对象存储 |
| **弹性与监控** | `allinoneCore.replicas: 3`、`networkPolicy.enabled: true`、`observability.serviceMonitor.enabled: true` | 3 副本起步（HPA 3–10、PDB `minAvailable: 2`）、0.05 采样率 OTel 链路追踪与 15s Prometheus 指标抓取 |

## `cert-manager` 内部 gRPC 双向 mTLS 与零停机热轮转

开启 `--set security.grpcMtls.enabled=true` 后，Chart 会自动编排 `templates/grpc-mtls.yaml` 并向所有含 gRPC 的 Pod 挂载 `/etc/gak/grpc-tls`（只读 Secret 卷）：

1. **证书自动签发与续期**：
   - 默认创建自签名内部 CA（`caDuration: 87600h` / 10 年，可通过 `security.grpcMtls.certManager.existingIssuerName` 改接企业现有 Vault / Step-CA `ClusterIssuer`）；
   - 为内部 gRPC 签发同时携带 `server auth` 与 `client auth` Extended Key Usage 的 ECDSA P-256 双向证书（默认有效期 `2160h` / 90 天，提前 `360h` / 15 天自动轮换，`rotationPolicy: Always`），SAN 自动覆盖 `go-admin-kit-{allinone,monitor,audit,identity,notify,bpm,ai}` 及对应 `*-headless` 与集群 FQDN。
2. **Go 运行时免重启热重载**：
   - Pod 自动注入 `GRPC_TLS_REQUIRED=1`、`TLS_CERT_PATH=/etc/gak/grpc-tls/tls.crt`、`TLS_KEY_PATH=/etc/gak/grpc-tls/tls.key`、`TLS_CA_PATH=/etc/gak/grpc-tls/ca.crt`；
   - `shared/pkg/tlsutil` 与 `shared/pkg/grpcx` 通过监听证书文件 `mtime` 并在握手回调（服务端 `GetConfigForClient`、客户端 `GetClientCertificate`）动态重载最新证书与根 CA 池，kubelet 同步新 Secret 后无需重启任何 Pod 即可完成平滑轮换。

## 多副本 gRPC 均衡与 IM 百万级接入

- **gRPC 长连接均衡**：`grpcx.NewServer` 默认设置 `MaxConnectionAge=5m` 触发平滑重连再均衡；在 `templates/services.yaml` 中同时为高频内部 gRPC 服务（`identity`、`ai`）暴露 Headless Service（`clusterIP: None`），配合 `GRPC_DISCOVERY_MODE=dns` 与 `CONSUL_ADDR=disabled` 实现原生 DNS `round_robin`。
- **IM L 档百万级部署**：需要接入 Centrifugo 边缘节点与 `imsink` 异步持久化流水线时，可结合 [IM 实时消息指南](/modules/im) 在集群中并行部署 Centrifugo StatefulSet 与 `IM_TRANSPORT=hybrid|centrifugo`、`IM_WRITE_MODE=jetstream` 环境变量。

## Helm 契约校验与渲染自检

仓库内置 `scripts/tests/test_helm_chart.py`，每次发版前自动校验 12 服务全覆盖、`replicas >= 2`、`auth-sanitize`/`auth-verify` 完整 6 项鉴权头、`internal-api-deny`、`NetworkPolicy` gRPC 端口隔离、7/7 `strict` 角色与 `cert-manager` mTLS 挂载：

```bash
# 本地校验 Helm 契约单测
python3 -m unittest scripts/tests/test_helm_chart.py -v

# 使用 Helm 渲染完整生产 + mTLS 清单核查
helm template go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit \
  -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml \
  --set security.grpcMtls.enabled=true > /tmp/gak-rendered.yaml
```
