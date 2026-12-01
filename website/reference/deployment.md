# 部署完整产品

本指南部署 16 个 API 服务、AI worker 和 React 前端。媒体栈和 Hermes 客户端单独启动。源码提交和镜像清单见 [v0.9.0 发行说明](https://github.com/SuperiorChuo/gopherforge/releases/tag/v0.9.0)。

## 准备

- Linux、Docker Engine **24+**、Compose v2；建议至少 8C16G，实际容量需压测。
- TLS 域名、强随机密钥、数据库和上传的备份/恢复方案。
- 按 `.env.example` 配置 `APP_ENV=production`、JWT、PG、Redis 和内部令牌；禁止示例密码。
- 服务端口保持 loopback 绑定，公网请求通过 HTTPS 反代到 Traefik。
- AI、公众号、短信和电话供应商需自行配置；源码存在不代表外部链路可用。
- Pay 当前仅有隔离测试/演示用 mock 渠道，微信/支付宝适配器尚未实现；商户凭据本身不能开通真实收款。生产保持 `PAY_DEMO_MODE` 关闭。

## 源码构建

```bash
git clone --branch v0.9.0 https://github.com/SuperiorChuo/gopherforge.git
cd gopherforge
cp microservices/.env.example microservices/.env
# 先编辑安全配置
make compose-up
```

`make compose-up` 创建共享网络、先起独立 infra，再以 `compose-fallback` profile 启动应用。网关默认 `http://localhost:8000`；正式入口需另配 TLS。初始账号 `admin` / `admin123`，立即改密。

## 正式版镜像

发布工作流按 Compose 动态构造镜像矩阵。完整主应用为 17 个唯一镜像：16 API + frontend；worker 和 migrate 复用 API 镜像。媒体与客户端另行交付。历史上自 **v0.3.0** 起提供双架构，但每次仍须核对实际镜像及公开 SHA。

从 GHCR 拉取 `v0.9.0` 镜像并启动应用。

```bash
cd microservices
export IMAGE_PREFIX=ghcr.io/superiorchuo/gopherforge/go-admin-kit
export IMAGE_TAG=v0.9.0
docker compose --profile compose-fallback pull
docker compose --profile compose-fallback up -d --no-build
```

## 可观测与独立组件

首次启用 `storage` 时，Compose 会为 Linux AMD64 或 ARM64 构建 MinIO。构建需要访问 Alpine 软件源和 MinIO 的 GitHub 发布文件，会校验服务端和 `mc` 的 SHA-256，并沿用现有 MinIO 数据卷。

```bash
# 应用栈
docker compose --profile compose-fallback --profile monitoring up -d
docker compose --profile compose-fallback --profile tracing up -d
# 数据栈的可选存储
docker compose -p go-admin-kit-infra -f docker-compose.infra.yml --profile storage up -d
```

[完整部署指南](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/deployment.md)包含 Nginx/HTTPS 示例、独立媒体和客户端入口。管理面板不得裸露公网。

## 升级与恢复

- 固定版本和完整公开 SHA，先备份，在隔离副本演练。
- 0.8.0 → 0.9.0 冻结 monitor 已发布的 **84 份 SQL，最高编号 `000113`**；原路径、原字节不变，仅追加网关治理、告警与回放迁移 `000114`–`000116`。升级只前进，新增迁移的 `Down` 明确拒绝执行，禁止 `goose down/reset`。
- 应用回退不等于 schema 回退。需要恢复时使用演练过的匹配数据库备份和应用版本，不能只切旧镜像。
- 健康检查不是完整验收：还需 API、worker、UI、实时监控与所需供应商链路。
- 同机隔离环境必须独立网络、卷、容器名、端口与凭据，不可复用生产数据。

参见[升级指南](/reference/upgrade)、[可观测](/modules/observability)和[发行验证](https://github.com/SuperiorChuo/gopherforge/blob/main/docs/release-validation.md)。
