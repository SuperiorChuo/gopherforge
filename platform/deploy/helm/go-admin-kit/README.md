# GopherForge (`go-admin-kit`) Enterprise Helm Chart

> 官方双模 Kubernetes Helm 部署包（Chart `2.5.0` / `appVersion: v2.5.0`），完整文档见双语文档站：[Kubernetes 与 Helm 部署指南](https://superiorchuo.github.io/gopherforge/docs/reference/kubernetes.html) · [English Guide](https://superiorchuo.github.io/gopherforge/docs/en/reference/kubernetes.html)。

## 架构与核心特性

- **双模部署一键切换（`topology.mode`）**：
  - `allinone`（默认）：`allinone-core` 双/三副本零跳合并 6 个高频核心域（`auth`/`identity`/`system`/`audit`/`file`/`monitor`，兼容 HTTP `:8081`–`:8086`、gRPC `:9081`–`:9083`、16 分片 L1 鉴权缓存）+ 6 独立业务引擎（`ai`/`im`/`cc`/`ticket`/`notify`/`bpm`）+ `frontend` + `migrator` 预升级 Hook。
  - `microservices`：全部 12 个 Go 微服务拆分为独立 Deployment 按服务粒度水平扩缩，全栈默认 `replicas: 2` + `PodDisruptionBudget`。
- **零信任边界与内部 gRPC 双向 mTLS**：
  - `security.blockExternalInternalAPIs=true`：边缘 Traefik 路由高优先级阻断外部访问 `/api/v1/internal/*` 与 `/api/v1/{ai,bpm,notify,cc}/internal/*`（返回 `403`）。
  - `security.grpcAuthRequired=true`：强制 `GRPC_INTERNAL_TOKEN` 恒定时间元数据鉴权，生产默认关闭 gRPC Reflection。
  - `security.grpcMtls.enabled=true`：内置 `templates/grpc-mtls.yaml` 通过 `cert-manager` 自举内部 CA 并为工作负载自动签发/续期双向 mTLS 证书（挂载 `/etc/gak/grpc-tls`，Go 服务经 `tlsutil` 按文件 `mtime` 零停机热重载，无需重启 Pod）。
  - `networkPolicy.enabled=true`：严禁 Ingress 控制器或跨命名空间直连内部 gRPC 端口（`:9081`–`:9087`）。
- **7/7 全域 PostgreSQL RLS `strict`**：`security.runtimeRoles.enabled=true` 时全部 7 大业务域（`core`/`ai`/`notify`/`im`/`cc`/`bpm`/`ticket`）绑定最小权限非超管角色 `gak_rt_*` 并强制 `FORCE ROW LEVEL SECURITY` DefaultDeny。
- **开箱可观测与弹性伸缩**：支持 HPA、PDB、Pod 反亲和、OpenTelemetry OTLP 采样与 Prometheus `ServiceMonitor`。

## 快速安装

### 1. 开发 / 评估安装（默认 `allinone`）

```bash
helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace
```

### 2. 生产加固安装（`values-prod.yaml`）

生产环境请先通过 ExternalSecrets / Vault / `kubectl create secret` 预置 `security.existingSecret`（默认 `go-admin-kit-prod-secrets`），严禁将真实凭据写入 `values.yaml`：

```bash
helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace \
  -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml
```

### 3. 开启 `cert-manager` 内部 gRPC 双向 mTLS 或切换 12 独立微服务

```bash
# 启用 cert-manager 自动签发与热轮转 gRPC mTLS
helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace \
  -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml \
  --set security.grpcMtls.enabled=true

# 切换为经典 12 独立微服务拓扑
helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -n go-admin-kit --create-namespace \
  -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml \
  --set topology.mode=microservices
```

## 关键配置项速查（`values.yaml`）

| 配置键 | 默认值 | 说明 |
|---|---|---|
| `global.imagePrefix` / `global.imageTag` | `ghcr.io/superiorchuo/gopherforge/go-admin-kit` / `v2.5.0` | GHCR 多架构镜像前缀与固定版本标签 |
| `global.schemaMode` | `verify` | 生产强校验迁移版本，避免服务自行 `AutoMigrate` |
| `topology.mode` | `allinone` | 部署形态：`allinone`（6 核合一 + 6 引擎）或 `microservices`（12 独立服务） |
| `migrator.enabled` / `migrator.hook` | `true` / `true` | 作为 `pre-install`/`pre-upgrade` Helm Hook 在 Pod 滚动前串行执行 `000001`–`000104` |
| `security.existingSecret` | `""`（生产覆盖为 `go-admin-kit-prod-secrets`） | 外部托管 Secret 名称，非空时不渲染内联占位 Secret |
| `security.grpcAuthRequired` | `true` | 强制内部 gRPC 校验 `GRPC_INTERNAL_TOKEN` |
| `security.grpcTlsRequired` / `security.grpcMtls.enabled` | `false` / `false` | 开启后由 `templates/grpc-mtls.yaml` 签发并强制双向 mTLS |
| `security.blockExternalInternalAPIs` | `true` | 边缘 Traefik 阻断外部访问 `/api/v1/*/internal/*`（`403`） |
| `security.runtimeRoles.enabled` | `false`（`values-prod.yaml` 为 `true`） | 启用 7 组 `gak_rt_*` 最小权限角色与 7/7 `FORCE RLS strict` |
| `networkPolicy.enabled` | `false`（`values-prod.yaml` 为 `true`） | 隔离内部 gRPC 端口仅允许同命名空间工作负载互通 |
| `observability.serviceMonitor.enabled` | `false`（`values-prod.yaml` 为 `true`） | 渲染 Prometheus Operator `ServiceMonitor` |

## 模板验证与升级回滚

```bash
# 本地渲染静态校验（CI 由 scripts/tests/test_helm_chart.py 自动执行）
helm lint ./platform/deploy/helm/go-admin-kit
helm template go-admin-kit ./platform/deploy/helm/go-admin-kit \
  -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml \
  --set security.grpcMtls.enabled=true > /dev/null

# 查看历史与回滚应用版本（注意：数据库迁移为 forward-only，跨 Schema 变更需先备份演练）
helm history go-admin-kit -n go-admin-kit
helm rollback go-admin-kit <REVISION> -n go-admin-kit
```

底层 Compose → Kubernetes 资源映射详见 [`docs/deploy-k8s.md`](../../../../docs/deploy-k8s.md)。
