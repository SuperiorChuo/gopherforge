# 生产部署（Linux + Docker Compose / Swarm 双模 + HTTPS）

完整产品包含 16 个 API 服务、独立迁移器 `migrator`、内嵌 AI worker 和前端，同时在 **v1.1.0** 起支持可选的**双模高密度部署（`allinone-core`）**：可将 6 个高频核心平台服务（`auth`/`identity`/`system`/`audit`/`file`/`monitor`）合并为双副本高可用进程，其余 10 个独立业务微服务无缝互通。媒体与客户端另行部署。建议至少 8C16G 起步（双模高密度模式可显著降低核心容器与内存开销），具体容量需按业务、模型和监控负载压测；本指南不是容量保证。需要 Docker Engine 24+、Compose v2、域名及 TLS 证书。Kubernetes 见[迁移指南](deploy-k8s.md)，本地开发见[联调说明](../LOCAL_SETUP.md)。

> 本指南使用 `v1.1.0` 标签部署。源码提交和镜像清单见 [v1.1.0 发行说明](https://github.com/SuperiorChuo/gopherforge/releases/tag/v1.1.0)。

## 配置与安全

```bash
git clone --branch v1.1.0 https://github.com/SuperiorChuo/gopherforge.git /opt/gopherforge
cd /opt/gopherforge/microservices
cp .env.example .env
chmod 600 .env
```

上线前至少设置：

- `APP_ENV=production`。
- `JWT_SECRET`：至少 32 位、非占位随机密钥，例如 `openssl rand -base64 48`。
- PostgreSQL、Redis、内部服务令牌、MinIO/Grafana（启用时）使用独立强密码，禁止示例值。
- 保持 `SERVICES_BIND_IP=127.0.0.1`，业务端口不得直接暴露给公网；或由 `system-service` 内置 ACME HTTP-01（`/.well-known/acme-challenge`）为 Traefik `:443` 热加载边缘证书。
- `CORS_ALLOW_ORIGINS=https://admin.example.com` 替换为实际来源；带凭据时禁止 `*`。
- 持久化上传和数据库；需要 S3/MinIO 时配置存储端点、桶和凭据。
- AI、公众号、短信、语音供应商按需配置；未配置链路不视为可用。
- Pay 当前仅有 mock 渠道，微信/支付宝适配器尚未实现，不能仅配置凭据用于真实收款。生产保持 `PAY_DEMO_MODE` 关闭；mock 只用于隔离测试/演示。

生产校验会拒绝部分弱配置，但不能替代密钥管理、网络隔离、备份和权限审计。

## 数据栈与应用栈

```bash
cd /opt/gopherforge/microservices
docker network inspect go-admin-kit-net >/dev/null 2>&1 || \
  docker network create --subnet 172.28.0.0/16 go-admin-kit-net
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml up -d
docker compose --profile compose-fallback up -d --build
docker compose --profile compose-fallback ps
```

一次性 `migrate` job 成功后启动应用。默认名称适用于单套环境；同机验收须另设全部容器名、网络、卷和端口，不能复用开发/生产数据。

使用 GHCR 镜像部署时，固定 `IMAGE_TAG`。

```bash
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v1.1.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
```

发布矩阵共构建 **19 个唯一多架构镜像**（16 个独立 API 服务 + 独立 `migrate`（`services/migrator`）+ `frontend` + 双模高密度核心镜像 `allinone`；AI worker 内嵌于 `ai-service`）。媒体与客户端不在此矩阵。历史版本自 v0.3.0 起支持双架构；每次发行仍须核对实际 `linux/amd64`、`linux/arm64` 镜像与发布 SHA，不能仅凭文档判断。

## 双模高密度生产模式（Swarm `allinone-core`）

如希望在单机或小规模 Swarm 集群上大幅降低核心容器数、内存与网关鉴权开销，可将 6 个核心平台服务（`auth`/`identity`/`system`/`audit`/`file`/`monitor`，原 10 容器）切换为双副本高可用 `allinone-core`（2 容器）：

- **零跳鉴权 + L1 缓存**：Traefik 将核心域请求直接路由至 `allinone-core:8080`，进程内 16 分片 L1 缓存（经 Redis Pub/Sub `gak:auth:invalidate` 跨副本失效）完成鉴权，免去外部 `ForwardAuth` HTTP 子请求。
- **100% 兼容剩余 10 个业务微服务**：`allinone-core` 同时持有 `go-admin-kit-{auth,identity,system,audit,file,monitor}` 网络别名、兼容 HTTP 端口（`8081`–`8086`，含 `:8082/internal/verify`）与内部 gRPC 端口（`9081`–`9083`，原生 `dns:///` 无 Consul 发现），并通过 Redis 分布式锁保证定时/异步后台任务仅在单 Leader 副本执行。
- **真·零停机滚动**：内置 `SHUTDOWN_DRAIN_SECONDS=5` 优雅排空与 `/internal/lb-health` + Traefik 1s 主动探活，配合 `start-first` 实现零 502 滚动发版。

```bash
cd /opt/gopherforge/microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v1.1.0
# 1) 部署 2×HA 双模核心栈（独立栈名 gak-core）
docker compose -f docker-stack.allinone.yml config \
  | sed -e '/^name:/d' -e 's/\(cpus: \)\([0-9][0-9.]*\)$/\1"\2"/' \
  | docker stack deploy --resolve-image never -c - gak-core
# 2) 日常热更新核心 6 域或回退拆分模式：
#    ./scripts/fast-deploy.sh allinone-core
#    如需无损切回 6 个独立核心服务：
#    ALLOW_LEGACY_CORE_COEXIST=1 bash scripts/swarm-redeploy.sh auth-service identity-service system-service audit-service file-service monitor-service && docker stack rm gak-core
```

## HTTPS 入口

Traefik 默认 HTTP 入口在 `8000`，应置于 TLS 反代之后；防火墙只开放实际使用的入口，不开放数据库、服务直连或管理面板。

```nginx
server {
    listen 80;
    server_name admin.example.com;
    return 301 https://$host$request_uri;
}
server {
    listen 443 ssl;
    server_name admin.example.com;
    ssl_certificate /etc/letsencrypt/live/admin.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/admin.example.com/privkey.pem;
    client_max_body_size 50m;
    location / {
        proxy_pass http://127.0.0.1:8000;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 3600s;
    }
}
```

证书路径和域名需替换为实际配置。访问 `https://admin.example.com`；首次账号 `admin` / `admin123`，立即改密。Traefik dashboard、Prometheus 和 Grafana 只允许可信网络访问；零停机滚动更新见 `microservices/docker-stack.yml`。

## 可选组件

首次启用 `storage` 时，Compose 会在本机为 Linux AMD64 或 ARM64 构建 MinIO 镜像。构建需要访问 Alpine 软件源和 MinIO 的 GitHub 发布文件，服务端和 `mc` 均按 SHA-256 校验。已有部署继续使用 `go-admin-kit_go_admin_kit_minio_data` 数据卷。

```bash
# MinIO 属于 infra 栈
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml --profile storage up -d
# 监控与追踪属于应用栈
docker compose --profile compose-fallback --profile monitoring up -d
docker compose --profile compose-fallback --profile tracing up -d
```

[媒体栈](../freeswitch-cc/README.md)和 [Hermes 客户端](../clients/hermes-manager/README.md)分别部署（`ai-service` 中的 Hermes 控制面已在 `1.0.0` 软下线）。网络可达、供应商配置和 SIP/RTP/WebRTC 验收不能由 HTTP 健康检查替代。

## 升级、恢复与验收

1. 固定目标版本及完整公开 commit SHA，核对镜像和构建来源。
2. 备份数据库、上传、配置和密钥；在隔离副本演练升级与恢复。
3. 1.0.0 → 1.1.0 保留全部既有公开 SQL 原路径、原字节不变，按 `release-map.json` 顺延追加性能优化热点索引与重复索引清理迁移（`perf_hot_path_indexes`、`perf_dedup_indexes`）；0.9.0 → 1.0.0 顺延追加 Hermes 软下线及 Agent Kernel v1/v2/v3 迁移。所有升级均为 forward-only，新增迁移的 `Down` 会明确拒绝执行，禁止 `goose down/reset`。
4. 应用回退不等于数据库回退。不得仅切旧镜像继续使用不兼容新 schema；按演练方案恢复匹配的数据库和应用。
5. 检查全部服务、API、worker、UI、监控抓取及所需外部集成；健康接口通过只是其中一项。

```bash
curl --fail http://127.0.0.1:8000/api/v1/health/ready
BASE_URL=http://127.0.0.1:8000 bash ../scripts/slo-probe.sh
```

详细验证与证据绑定见[发行验证](release-validation.md)和[迁移约定](development/MIGRATIONS.md)。停止应用不要删除 infra 数据卷。
