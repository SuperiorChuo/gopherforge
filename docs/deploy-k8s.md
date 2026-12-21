# Kubernetes 部署指南（k3s 起步 → 多节点 → 托管集群）

面向把 **go-admin-kit 微服务版**部署到 Kubernetes 的运维/自部署用户。
单机 Docker Compose 生产部署见 [`deployment.md`](deployment.md)——**如果你只有 1~3 台机器且没有 K8s 经验，优先走那条路线（或 Docker Swarm）**，本文是给确定要上 K8s（自建 k3s 或云托管 EKS/ACK/TKE）的人准备的迁移地图。

> **官方企业级 Helm Chart 已内置**：仓库已提供双模（`allinone` 高密度 2+ 副本 HA / `microservices` 12 独立服务）企业级 Helm Chart，位于 `platform/deploy/helm/go-admin-kit/`（含 `values-prod.yaml` 生产加固清单、7 组 `gak_rt_*` PostgreSQL RLS 隔离角色、`GRPC_INTERNAL_TOKEN` 内部 gRPC 零信任鉴权、`auth-sanitize` 防请求头伪造与 `NetworkPolicy`）：
>
> ```bash
> # 1. 默认高密度双模安装（allinone-core + 业务引擎）
> helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
>   -n go-admin-kit --create-namespace
>
> # 2. 企业生产加固模式（强制 GAK_SCHEMA_MODE=verify、7/7 受限 RLS Strict 账号、HPA/PDB/NetworkPolicy）
> helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
>   -n go-admin-kit -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml
>
> # 3. 一键开启 cert-manager 内部 gRPC 双向 mTLS 与证书自动热轮转（无需重启 Pod）
> helm upgrade --install go-admin-kit ./platform/deploy/helm/go-admin-kit \
>   -n go-admin-kit -f ./platform/deploy/helm/go-admin-kit/values-prod.yaml \
>   --set security.grpcMtls.enabled=true
> ```

---

## 1. 为什么这个项目可以平移到 K8s

代码与部署形态已经满足 K8s 的全部前置，**不需要改任何业务代码**：

| 前置条件 | 本项目现状 |
|----------|-----------|
| 应用服务无状态 | 会话在 Redis、JWT 无本地状态；上传文件走 MinIO 对象存储（`/uploads` 由 file-service 动态回源） |
| 配置外置 | 全部走环境变量（`.env`），运行时参数在 DB `system_settings` 热生效 |
| 有状态服务独立 | PG / Redis / NATS / MinIO 已拆为独立 infra 栈，应用栈不含数据 |
| 健康检查 | 每个服务自带 `/health/ready` 端点（compose healthcheck 可直译 probes） |
| 迁移与启动解耦 | goose 迁移是独立一次性 job（独立 `migrate` 镜像 `./migrator`），自带有界重试 |
| 网关声明式路由 | Traefik 路由规则全部是声明式的，可直译 IngressRoute |

## 2. 架构映射表（Compose → K8s）

| Compose 里的东西 | K8s 对应物 |
|------------------|-----------|
| 应用服务（auth/identity/…/bpm 共 12 个） | `Deployment` + `Service`（每服务一对） |
| `healthcheck`（wget /health/ready） | `readinessProbe` + `livenessProbe`（httpGet） |
| `migrate` 一次性 job | `Job`（每次发版前 apply 一次） |
| `.env` 密钥（JWT_SECRET、DB 密码等） | `Secret` |
| `.env` 非密钥配置 | `ConfigMap`（或直接写 Deployment env） |
| infra 栈 PG / Redis / NATS / MinIO | 开发：`StatefulSet`+PVC；**生产强烈建议托管**（RDS / 云 Redis / 云对象存储），详见 §5 |
| Traefik 网关 + Docker labels | k3s 内置 Traefik → `IngressRoute` + `Middleware` CRD（§7） |
| ForwardAuth 中间件 | Traefik `Middleware` 的 `forwardAuth`，指向 auth-service（§7） |
| overlay 网络 / 容器名 DNS | CNI 自带跨节点网络；**K8s Service 命名沿用现有容器名**（§3，关键技巧） |
| `restart: unless-stopped` | Deployment 自带；另获得副本数、滚动更新、节点漂移 |
| volume（IM 旧附件、ip2region.xdb） | PVC / initContainer（§8） |

## 3. 关键约定：Service 命名沿用容器名，环境变量零改动

所有服务互相寻址用的是 compose 容器名（`DB_HOST=go-admin-kit-postgres`、`NATS_URL=nats://go-admin-kit-nats:4222`、`NOTIFY_API_BASE=http://go-admin-kit-notify:8095`…）。**把 K8s Service 的 `metadata.name` 取成同样的名字**，集群 DNS 就能原样解析，所有环境变量默认值直接复用：

```yaml
apiVersion: v1
kind: Service
metadata:
  name: go-admin-kit-auth        # ← 与 compose 容器名一致
  namespace: go-admin-kit
spec:
  selector: { app: auth-service }
  ports: [{ port: 8082, targetPort: 8082 }]
```

每个服务照此办理：`go-admin-kit-postgres`(5432)、`go-admin-kit-redis`(6379)、`go-admin-kit-nats`(4222)、`go-admin-kit-minio`(9000)、`go-admin-kit-auth`(8082)、`go-admin-kit-identity`(8083)、`go-admin-kit-system`(8084)、`go-admin-kit-audit`(8085)、`go-admin-kit-file`(8086)、`go-admin-kit-ai`(8087)、`go-admin-kit-im`(8088)、`go-admin-kit-cc`(8089)、`go-admin-kit-ticket`(8094)、`go-admin-kit-notify`(8095)、`go-admin-kit-bpm`(8096)、`go-admin-kit-monitor`(8081)、`go-admin-kit-frontend`(80)。

> **多副本内部 gRPC 负载均衡提示**：gRPC 复用 HTTP/2 长连接，走普通 ClusterIP Service 时单条连接会固定落在一个 Pod 上。本项目 gRPC 服务端（`grpcx.NewServer`）已默认启用 `MaxConnectionAge=5m` 优雅轮转（自动触发客户端重连再均衡，零丢请求）；若高频内部 gRPC 服务（如 `identity-service:9083`、`ai-service:9087`）开启多副本且需要严格按请求 `round_robin`，可额外创建一个 Headless Service（`clusterIP: None`），并通过 `GRPC_DNS_TARGET_IDENTITY_SERVICE=go-admin-kit-identity-headless:9083` 指向它，并确保 Pod 环境变量设置 `GRPC_DISCOVERY_MODE=dns`、`CONSUL_ADDR=disabled`。

## 4. k3s 快速开始（单机起步）

```bash
# 装 k3s（自带 containerd、Traefik Ingress、local-path 存储类）
curl -sfL https://get.k3s.io | sh -
kubectl get nodes                      # Ready 即可

# 加工作节点（未来扩容）
# 主节点拿 token：cat /var/lib/rancher/k3s/server/node-token
# 新机器：curl -sfL https://get.k3s.io | K3S_URL=https://<主节点IP>:6443 K3S_TOKEN=<token> sh -
```

k3s 内置 Traefik（CRD `apiVersion: traefik.io/v1alpha1`，旧版本用 `traefik.containo.us/v1alpha1`，以 `kubectl get crd | grep traefik` 为准），本项目网关规则可直译，不必另装 Ingress 控制器。

```bash
kubectl create namespace go-admin-kit
```

## 5. 有状态服务

**生产原则：数据库不进集群。** 优先用云 RDS PostgreSQL（注意要带 pgvector 扩展）、云 Redis、云对象存储（S3 兼容，file-service 原生支持 `UPLOAD_STORAGE_TYPE=s3`）；NATS 用官方 Helm chart 起 3 副本 JetStream 集群。此时应用侧只需改 4 个 env（DB_HOST/REDIS_HOST/NATS_URL/UPLOAD_S3_*）。

**开发/内网自建**（k3s 单机，等价于现在的 infra 栈）：

```yaml
apiVersion: apps/v1
kind: StatefulSet
metadata: { name: go-admin-kit-postgres, namespace: go-admin-kit }
spec:
  serviceName: go-admin-kit-postgres
  replicas: 1
  selector: { matchLabels: { app: postgres } }
  template:
    metadata: { labels: { app: postgres } }
    spec:
      containers:
      - name: postgres
        image: pgvector/pgvector:0.8.7-pg18
        ports: [{ containerPort: 5432 }]
        envFrom: [{ secretRef: { name: go-admin-kit-secrets } }]
        # 注意：PostgreSQL 18 官方镜像数据目录已变更为 /var/lib/postgresql/18/docker
        volumeMounts: [{ name: data, mountPath: /var/lib/postgresql/18/docker }]
        readinessProbe:
          exec: { command: ["sh", "-c", "pg_isready -U $POSTGRES_USER -d $POSTGRES_DB"] }
          periodSeconds: 10
  volumeClaimTemplates:
  - metadata: { name: data }
    spec: { accessModes: [ReadWriteOnce], resources: { requests: { storage: 20Gi } } }
```

Redis / NATS / MinIO 同理（Redis 记得 `--requirepass`，NATS 带 `--jetstream --store_dir` + PVC；MinIO 建议直接用 MinIO Operator 或云对象存储）。

**存量数据迁移**：`pg_dumpall` 灌入新库（`scripts/ops/pg-backup.sh` 产物即可用）；MinIO 用 `mc mirror` 双向同步后切流。

## 6. 密钥、配置与迁移 Job

```bash
kubectl -n go-admin-kit create secret generic go-admin-kit-secrets \
  --from-literal=POSTGRES_USER=go_admin_kit \
  --from-literal=POSTGRES_PASSWORD='<强密码>' \
  --from-literal=POSTGRES_DB=go_admin_kit \
  --from-literal=REDIS_PASSWORD='<强密码>' \
  --from-literal=JWT_SECRET='<≥32位>' \
  --from-literal=MINIO_ROOT_USER=... --from-literal=MINIO_ROOT_PASSWORD=...
```

迁移 Job（对应 compose 的 `migrate` 服务；镜像自带有界重试，PG 未就绪会等）：

```yaml
apiVersion: batch/v1
kind: Job
metadata: { name: go-admin-kit-migrate, namespace: go-admin-kit }
spec:
  backoffLimit: 3
  template:
    spec:
      restartPolicy: Never
      containers:
      - name: migrate
        # 必须使用独立的 migrate 镜像（monitor-service 镜像已剥离 ./migrate 与 ./migrations）
        image: <registry>/go-admin-kit-migrate:<tag>
        command: ["sh", "-c", "n=0; until ./migrate -config ./configs/config.yaml -dir ./migrations up; do n=$((n+1)); [ $n -ge 30 ] && exit 1; sleep 2; done"]
        env:
        - { name: DB_HOST, value: go-admin-kit-postgres }
        - { name: DB_PORT, value: "5432" }
        - { name: DB_USER, valueFrom: { secretKeyRef: { name: go-admin-kit-secrets, key: POSTGRES_USER } } }
        - { name: DB_PASSWORD, valueFrom: { secretKeyRef: { name: go-admin-kit-secrets, key: POSTGRES_PASSWORD } } }
        - { name: DB_NAME, valueFrom: { secretKeyRef: { name: go-admin-kit-secrets, key: POSTGRES_DB } } }
```

> K8s 没有 compose 的 `depends_on: service_completed_successfully`。做法：发版脚本先 `kubectl apply` Job 并 `kubectl wait --for=condition=complete job/go-admin-kit-migrate`，再滚动应用服务。服务本身连不上库会 CrashLoop 重试，最终一致，不会坏数据。

## 7. 应用服务模板（以 auth-service 为例，其余同构）

```yaml
apiVersion: apps/v1
kind: Deployment
metadata: { name: auth-service, namespace: go-admin-kit }
spec:
  replicas: 2                                  # K8s 下第一个红利：副本
  selector: { matchLabels: { app: auth-service } }
  template:
    metadata: { labels: { app: auth-service } }
    spec:
      containers:
      - name: auth
        image: <registry>/go-admin-kit-auth-service:<tag>
        ports: [{ containerPort: 8082 }]
        env:
        - { name: APP_ENV, value: production }
        - { name: APP_PORT, value: "8082" }
        - { name: CONSUL_ADDR, value: disabled }
        - { name: GRPC_DISCOVERY_MODE, value: dns }
        - { name: DB_HOST, value: go-admin-kit-postgres }
        - { name: REDIS_HOST, value: go-admin-kit-redis }
        - { name: NATS_URL, value: "nats://go-admin-kit-nats:4222" }
        - { name: TRUSTED_PROXIES, value: "10.42.0.0/16" }   # ← k3s Pod CIDR，替换 compose 的 172.28.0.0/16
        - { name: DB_USER, valueFrom: { secretKeyRef: { name: go-admin-kit-secrets, key: POSTGRES_USER } } }
        - { name: DB_PASSWORD, valueFrom: { secretKeyRef: { name: go-admin-kit-secrets, key: POSTGRES_PASSWORD } } }
        - { name: DB_NAME, valueFrom: { secretKeyRef: { name: go-admin-kit-secrets, key: POSTGRES_DB } } }
        - { name: REDIS_PASSWORD, valueFrom: { secretKeyRef: { name: go-admin-kit-secrets, key: REDIS_PASSWORD } } }
        - { name: JWT_SECRET, valueFrom: { secretKeyRef: { name: go-admin-kit-secrets, key: JWT_SECRET } } }
        readinessProbe:
          httpGet: { path: /api/v1/health/ready, port: 8082 }
          periodSeconds: 10
        livenessProbe:
          httpGet: { path: /api/v1/health/live, port: 8082 }
          periodSeconds: 10
          initialDelaySeconds: 20
        resources:
          requests: { cpu: 50m, memory: 64Mi }
          limits: { memory: 256Mi }
```

各服务差异只有三处：**端口**（§3 表）、**健康路径前缀**（im 是 `/api/v1/im/health/ready`，cc/ticket/bpm/notify 同理带自己的前缀——照抄 compose healthcheck 里的 URL）、**专属 env**（照抄 `docker-compose.yml` 对应服务的 environment 段）。`TRUSTED_PROXIES` 全部换成集群 Pod CIDR。

## 8. 网关：Traefik IngressRoute + auth-sanitize + ForwardAuth 平移

compose 的 Docker labels 直译成 CRD。**安全红线**：`auth-verify` 对无令牌匿名请求会返回 `200 OK`（交由下游鉴权中间件拦截），因此**所有路由必须前置 `auth-sanitize` 剥离客户端伪造的 6 个 `X-Auth-*` 请求头**，且 `auth-verify` 必须完整透传全部 6 个响应头（含 `X-Auth-Permissions` 与 `X-Auth-Token-Type`）：

```yaml
apiVersion: traefik.io/v1alpha1
kind: Middleware
metadata: { name: auth-sanitize, namespace: go-admin-kit }
spec:
  headers:
    customRequestHeaders:
      X-Auth-User-ID: ""
      X-Auth-Username: ""
      X-Auth-Tenant-ID: ""
      X-Auth-Platform-Admin: ""
      X-Auth-Permissions: ""
      X-Auth-Token-Type: ""
---
apiVersion: traefik.io/v1alpha1
kind: Middleware
metadata: { name: auth-verify, namespace: go-admin-kit }
spec:
  forwardAuth:
    address: http://go-admin-kit-auth:8082/internal/verify
    trustForwardHeader: true
    authResponseHeaders:
      - X-Auth-User-ID
      - X-Auth-Username
      - X-Auth-Tenant-ID
      - X-Auth-Platform-Admin
      - X-Auth-Permissions
      - X-Auth-Token-Type
---
apiVersion: traefik.io/v1alpha1
kind: Middleware
metadata: { name: auth-chain, namespace: go-admin-kit }
spec:
  chain:
    middlewares:
      - name: auth-sanitize
      - name: auth-verify
```

路由规则原样照抄 labels 里的 rule 字符串（`Path()`/`PathPrefix()` 语法相同，**PathPrefix 是裸前缀匹配的坑同样存在**，见 compose 注释）。公开路由挂 `auth-sanitize`，受保护路由挂 `auth-chain`（完整路由表直接复用 `platform/deploy/helm/go-admin-kit/templates/traefik-ingressroute.yaml`）：

```yaml
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata: { name: gak-routes, namespace: go-admin-kit }
spec:
  entryPoints: [web]
  routes:
  - match: "Path(`/api/v1/login`) || PathPrefix(`/api/v1/captcha/`) || Path(`/api/v1/captcha`) || PathPrefix(`/api/v1/oauth/`) || PathPrefix(`/api/v1/oauth2/`) || PathPrefix(`/api/v1/auth/`) || Path(`/api/v1/user/me`)"
    priority: 100
    middlewares: [{ name: auth-sanitize }]
    services: [{ name: go-admin-kit-auth, port: 8082 }]
  - match: "Path(`/api/v1/users`) || PathPrefix(`/api/v1/users/`) || Path(`/api/v1/roles`) || PathPrefix(`/api/v1/roles/`)"
    priority: 100
    middlewares: [{ name: auth-chain }]
    services: [{ name: go-admin-kit-identity, port: 8083 }]
  - match: "Path(`/api/v1/cc/webhook`) || Path(`/api/v1/cc/cdr`) || Path(`/api/v1/cc/ws`)"
    priority: 110                              # 开放端点优先级高于受保护端点，仍须清洗伪造头
    middlewares: [{ name: auth-sanitize }]
    services: [{ name: go-admin-kit-cc, port: 8089 }]
  - match: "PathPrefix(`/api/v1/cc`)"
    priority: 100
    middlewares: [{ name: auth-chain }]
    services: [{ name: go-admin-kit-cc, port: 8089 }]
  # …其余服务见 platform/deploy/helm/go-admin-kit/templates/traefik-ingressroute.yaml…
  - match: "PathPrefix(`/uploads/`)"
    priority: 100
    middlewares: [{ name: auth-sanitize }]
    services: [{ name: go-admin-kit-file, port: 8086 }]
  - match: "PathPrefix(`/`)"                   # 前端 SPA 兜底
    priority: 1
    services: [{ name: go-admin-kit-frontend, port: 80 }]
```

TLS：给 IngressRoute 挂 `websecure` entryPoint + cert-manager（Let's Encrypt），或沿用 deployment.md 的「前置 Nginx 终止 TLS」模式。

## 9. 镜像仓库与构建

K8s 拉镜像必须有 registry（compose 的本机 build 模式不再适用）：

- 内网：起个 registry（`registry:2` 或 Harbor），构建推送：
  ```bash
  cd microservices
  docker build -t <registry>/go-admin-kit-auth-service:v1 -f services/auth/Dockerfile services/
  docker push <registry>/go-admin-kit-auth-service:v1
  ```
  （各服务 build context/dockerfile 参数照抄 `docker-compose.yml` 的 build 段；k3s 用自签/HTTP registry 需配 `/etc/rancher/k3s/registries.yaml`）
- 云上：用云厂商镜像仓库 + CI 流水线（GitHub Actions / Jenkins）构建推送。

## 10. 特殊挂载两处

- **ip2region.xdb**（system/audit/im 只读挂 `/app/data`）：initContainer 跑 `scripts/download-ip2region.sh` 下到 `emptyDir`，或打进镜像。**权限必须 644**（进程是 uid 100）。
- **IM 旧附件本地卷**（`im_uploads`）：新附件已走 MinIO；若有存量旧文件，挂 PVC 保留回源，或用 `mc mirror` 迁完弃卷。

## 11. 观测

Prometheus + Grafana 用 `kube-prometheus-stack` Helm chart 替代 compose 的 monitoring profile；monitor-service 的 `/metrics` 加 `ServiceMonitor` 抓取。Jaeger/OTel 同理用各自 Helm chart，`TRACING_OTLP_ENDPOINT` 指向集群内 collector Service。

## 12. 迁移实操顺序（从当前 Compose 部署切换）

1. 起 registry，全部服务镜像构建推送
2. k3s 装好，`kubectl apply` 顺序：Namespace → Secret → 有状态（或托管连通性验证）→ migrate Job（wait complete）→ 各 Deployment/Service → Middleware/IngressRoute
3. 数据迁移：PG dump 灌入 + MinIO `mc mirror`
4. 流量切换：入口 Nginx 的 upstream 从 Traefik(:18100) 改指 k3s Ingress；验证 `smoke:api` 全绿后下线 compose 栈
5. 回滚预案：compose 栈保留不删，切回 upstream 即回退（注意切换窗口内的新数据要反向同步）

## 13. 与 Swarm 路线的关系

两条路线共享全部前置（本仓已完成：双栈拆分、服务无状态化、对象存储、overlay 网络）。Swarm 是「compose 平滑升级」，K8s 是「生态与托管」——**1~3 台内网机器用 Swarm/compose 够用；要上云托管、要 HPA/operator 生态、要给客户做私有化交付时再走本文**。两者不必都做。

---

## 附：IM 实时消息三档接入层与百万级 K8s 部署（Centrifugo）

IM 模块通过 `IM_TRANSPORT` 在同一套 SDK（`@gopherforge/im-sdk-core`）与业务代码下支持三档切换：

| 档位 | 目标规模 | `IM_TRANSPORT` | 编排入口 |
| :--- | :--- | :--- | :--- |
| **S 单机** | ≤ 1 万连接 | `embedded`（默认） | `microservices/docker-compose.yml` |
| **M 集群** | ≤ 10 万连接 | `embedded` | `microservices/docker-stack.yml`（`im-service` 多副本 + Redis + NATS 按兴趣订阅） |
| **L 企业** | **≥ 100 万连接** | `centrifugo`（迁移期可用 `hybrid`） | Swarm：`docker-stack.yml` + `docker-stack.im-edge.yml`<br>K8s：`platform/deploy/k8s/im-edge/{centrifugo,im-logic}.yaml` |

### 零停机从 M 档升级到 L 档

1. 部署 Centrifugo 集群（`platform/deploy/k8s/im-edge/centrifugo.yaml` 或 Swarm `docker-stack.im-edge.yml`），创建 `im-edge-secrets`。
2. 先以 `IM_TRANSPORT=hybrid` 滚动更新 `im-service`：业务事件同时扇出至内置 WS 与 Centrifugo，旧连接与新连接在同一会话内互通；新签发票据自动引导 SDK 切换 `CentrifugoTransport`。
3. 观察 `/metrics` 确认内置 WS 连接归零后，将 `IM_TRANSPORT` 切为 `centrifugo` 完成切流。

### 百万长连接节点内核调优（Centrifugo Worker 节点）

单台 8C16G 节点承载 10 万并发 WebSocket 需在宿主机配置以下 `sysctl` 参数（每条空闲连接约 15–25 KB 内核+应用内存）：

```ini
fs.file-max = 2097152
fs.nr_open = 2097152
net.core.somaxconn = 65535
net.core.netdev_max_backlog = 65535
net.ipv4.ip_local_port_range = 1024 65535
net.ipv4.tcp_max_syn_backlog = 65535
net.ipv4.tcp_tw_reuse = 1
net.ipv4.tcp_fin_timeout = 15
net.ipv4.tcp_keepalive_time = 600
net.ipv4.tcp_keepalive_intvl = 30
net.ipv4.tcp_keepalive_probes = 3
net.ipv4.tcp_rmem = 4096 16384 16777216
net.ipv4.tcp_wmem = 4096 16384 16777216
```

同时确保容器运行时的 `LimitNOFILE=1048576`，公网入口通过云 NLB / LVS 四层负载均衡直连 `im-edge-public`（避免 L7 Ingress 持有百万长连接内存），并通过 `imbench` 验证重连风暴与端到端 p99 延迟。

### 写入吞吐、热缓存与存储/检索扩展（M4）

- **异步写入解耦**：在 L 档设置 `IM_WRITE_MODE=jetstream`（默认 `sync` 保持单机 Compose 零依赖），`im-logic` 通过 Redis Lua 原子分配 `seq` 与 52 位 JS 安全 ID、同步等待 NATS JetStream R3 落盘后即刻 `ack` 并刷新 Redis 最近消息热缓存，后台批量消费者按 `(conversation_id, seq)` 幂等批量 upsert 入库；Redis 或 JetStream 瞬断自动回落同步 DB 写。
- **重连风暴防打穿 DB**：只要连上 Redis 即自动开启 `HotCache` + `singleflight` 合并，`sync(after_seq)` 在热窗内直接命中 Redis 零 DB 查询。
- **存储、OLAP 与检索蓝图**：见 `platform/deploy/im-storage/`：
  - `pg-partitioning.sql`：`pg_trgm` GIN 索引、按月 `RANGE(created_at)` 分区及 Citus 按 `conversation_id` 分布式建表脚本；
  - `clickhouse-schema.sql`：消费 JetStream `IM_EVENTS`（`im.evt.message.created`、`conversation.closed`、`conversation.rated`、`qa.scored`）的 ClickHouse `MergeTree` + 物化视图，将重型统计从 OLTP 剥离；
  - `opensearch-mapping.json`：IK 中文分词模板，配合 `IM_SEARCH_BACKEND=opensearch` + `IM_OPENSEARCH_URL`（不可用时自动降级 PG）。

### 企业级多租户加固、Cell 路由与 SLO 观测（M5）

- **多租户防噪声邻居配额**：通过 `IM_TENANT_MAX_MSG_PER_SEC`、`IM_TENANT_MAX_CONNS` 及按租户覆盖项 `IM_TENANT_QUOTAS_JSON` 限制单租户每秒消息吞吐与并发长连接数（Redis Lua 跨副本共享，无 Redis 时回落内存限流），防止单个异常租户打垮共享集群。
- **百万级大租户 Cell 路由目录**：配置 `IM_CELL_DIRECTORY_JSON` 将超大租户或海外区域站点映射至独立 Centrifugo + `im-logic` Cell；SDK / Widget / 小程序调用 `GET /api/v1/im/routing/cell?app_key=...` 或 `GET /api/v1/im/widget/config` / `POST /api/v1/im/ws/ticket` 自动获取目标 Cell 端点。
- **主管看板 1s 合帧**：高频消息、排队、@提及与配额拒流事件按租户聚合后，以 `IM_SUPERVISOR_METRICS_INTERVAL_MS`（默认 1000ms）单帧推送 `supervisor.metrics` 到主管频道，消除管理端扇出风暴。
- **Prometheus SLO 告警与 Grafana 面板**：
  - 告警组 `im_realtime_slo`（`platform/deploy/prometheus/rules/alerts.yml`）：监控 P99 延迟 `> 200ms`、慢消费者丢帧、`sync(after_seq)` 错误率、JetStream 降级、热缓存命中率与租户配额拒流；
  - Grafana 面板：`platform/deploy/grafana/provisioning/dashboards/im-realtime.json`（UID `gak-im-realtime`，自动加载）。
- **小程序端接入**：`@gopherforge/im-sdk-miniprogram` 将 `wx.connectSocket` / `wx.getStorageSync` / `wx.onAppShow` / `wx.onNetworkStatusChange` 桥接至 `@gopherforge/im-sdk-core`，同时兼容内置 WS 与 Centrifugo 边缘节点。
- **原生 iOS / Android SDK**：`microservices/sdk/im/native/{ios,android}` 提供 Swift SPM 与 Kotlin OkHttp Protocol v2 客户端，支持 APNs / FCM 离线设备令牌注册（`POST /api/v1/im/push/devices`）。
- **离线推送、全渠道与音视频升级**：
  - 离线移动推送：配置 `IM_PUSH_WEBHOOK_URL` / `IM_FCM_SERVER_KEY` / `IM_APNS_ENDPOINT`，坐席/访客离线时异步推送；
  - 全渠道 Webhook：`POST /api/v1/im/channels/:channel/webhook`（支持 `wecom` / `wechat_mp` / `dingtalk` / `feishu` / `generic_webhook`，按站点 `AppSecret` 做 HMAC-SHA256 验签）配合 `IM_OMNICHANNEL_CALLBACKS_JSON` 实现双向收发；
  - WebRTC 音视频通话升级：`POST /api/v1/im/conversations/:public_id/call/invite` 及 WS/RPC `call.{invite,accept,reject,hangup,signal}`；
  - JetStream 下游同步 Worker：独立部署 `platform/deploy/k8s/im-edge/im-sink.yaml`（运行 `imsink` 二进制消费 `IM_EVENTS` 批量写入 OpenSearch 与 ClickHouse），或在中小规模直接启用 `IM_SINK_IN_PROCESS=true`。
