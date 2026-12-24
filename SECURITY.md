# 安全策略

GopherForge（曾用名 Go Admin Kit）是企业级后台管理脚手架，默认配置用于本地开发。生产或公网环境部署前，必须替换默认密钥、默认密码和 CORS 配置，并启用零信任与 7/7 PostgreSQL RLS `strict` 护栏。

## 支持范围

当前仅维护 `main` 分支。请优先基于最新 `main` 复现和提交安全问题。

## 报告安全问题

请不要在公开 issue 中披露完整攻击步骤、可利用 payload、真实密钥或生产数据。

推荐方式：

1. 优先使用 GitHub Security Advisory 私密上报。
2. 如果当前仓库未开启私密上报，请创建一个不包含利用细节的 issue，说明问题类型和影响范围，并等待维护者沟通后再提供复现细节。
3. 如问题已经被公开利用，请在报告中标注“疑似已被利用”，方便优先处理。

## 生产部署最低要求

上线前至少完成这些配置：

```bash
APP_ENV=production
JWT_SECRET=至少32位随机字符串
DB_PASSWORD=强密码
REDIS_PASSWORD=强密码
CORS_ALLOW_ORIGINS=https://你的前端域名
CORS_ALLOW_CREDENTIALS=true
SECURITY_HSTS_ENABLED=true
DEFAULT_ADMIN_FORCE_CHANGE_PASSWORD=true
GRPC_INTERNAL_TOKEN=至少32位随机字符串
GRPC_AUTH_REQUIRED=1
GRPC_TLS_REQUIRED=1
CORE_DB_SCOPE=strict
TICKET_DB_SCOPE=strict
BPM_DB_SCOPE=strict
NOTIFY_DB_SCOPE=strict
CC_DB_SCOPE=strict
IM_DB_SCOPE=strict
AI_DB_SCOPE=strict
```

`APP_ENV=production` 下服务启动时会自校验并**拒绝启动**（这些项没有可安全降级的行为）：

- 全部服务：`JWT_SECRET` 少于 32 位、或仍是默认/占位符值；`DB_PASSWORD` 为空、默认（`123456`）、弱值或占位符。
- 全部连接 Redis 的服务：`REDIS_PASSWORD` 为空、默认、弱值或占位符。
- 内部 gRPC 服务（`monitor:9081` / `audit:9082` / `identity:9083` / `notify:9085` / `bpm:9086` / `ai:9087`）：开启 `GRPC_AUTH_REQUIRED=1` 时 `GRPC_INTERNAL_TOKEN` 缺失即拒启；开启 `GRPC_TLS_REQUIRED=1` 时 `TLS_CA_PATH` / `TLS_CERT_PATH` / `TLS_KEY_PATH` 缺失即拒启；生产环境默认关闭 gRPC Server Reflection。
- 读取对象存储凭据的服务（`file` / `monitor`）：校验按 `UPLOAD_STORAGE_TYPE` 条件生效——取 `s3` 或 `minio` 时校验 endpoint 形态、bucket、access key、secret key（`s3` 另需 region），取 `local`（缺省值）时不校验任何对象存储凭据。
- 发起第三方登录的 `auth`：`GITHUB_CLIENT_SECRET` / `WECHAT_CLIENT_SECRET` 为默认值、弱值或占位符。校验**按 provider 条件生效**——只在该 provider 真正就绪时才校验，也就是 `*_OAUTH_ENABLED=true` 且 client id / client secret / redirect uri 三件套齐备；开关关闭、或三件套缺一时一律不校验。
- 读取邮件通道配置的 `system` / `monitor`：`EMAIL_SMTP_PASSWORD`（`monitor` 的 yaml 路径是 `notification.email.password`）为空、默认、弱值或占位符。校验**按通道条件生效**——只在 `EMAIL_NOTIFICATION_ENABLED=true`、`EMAIL_SMTP_HOST` 非空且用户名或密码至少一项非空时才校验。
- `monitor` 另外还校验 CORS 危险组合。

弱凭据的判定是**已知默认值/占位符的精确匹配**，刻意不设长度下限（真实部署里存在 9 字符的对象存储 access key）。也就是说它拦得住 `123456`、`minioadmin`、`change-me` 这类值，拦不住“短但独特”的自造弱口令——强度仍需自己把关。

**尚未覆盖**（如实记录，不要默认已被拦住）：

- **运行期热改的邮件配置不经启动校验**：`system_settings` 的 `notification.email` 行可以在控制台打开通道或改 `smtp_host`（密码不在可热改字段里，仍取自环境变量）。在控制台开启邮件通道前请自行确认 `EMAIL_SMTP_PASSWORD` 的强度。
- **基础设施容器自身的口令不经任何服务校验**：`MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD`、`GRAFANA_ADMIN_USER` / `GRAFANA_ADMIN_PASSWORD` 是容器自己的环境变量（缺省值都是 `minioadmin` / `admin`），没有任何 Go 服务会读它们，因此弱值不会阻止启动。
- 可选的内部鉴权 token（`BPM_INTERNAL_TOKEN` / `BPM_CALLBACK_TOKEN` / `NOTIFY_INTERNAL_TOKEN`）不做强度校验，按下一段的 fail-closed 约定处理。

（事件总线不在这份清单里：这些服务只读 `NATS_URL` 这个连接地址，没有独立的 NATS 凭据配置项。）

其余可选的内部鉴权 token **不阻断启动**，而是打 `WARNING` 并在使用点 fail closed——例如 `BPM_INTERNAL_TOKEN` 缺失或仍是占位符时，bpm 的 `/internal` 端点一律返回 503，绝不拿公开的开发占位符当真凭据校验。上线后请检查启动日志里有没有 `WARNING`。

同时请确认：

- 默认管理员密码已修改（须满足 8–128 字符含大小写字母与数字的强口令策略）。
- PostgreSQL、Redis、MinIO、Grafana 等服务不暴露弱密码，且业务连接使用 `provision-db-roles.py` 分配的 7 个最小权限 `gak_rt_*` 角色（7/7 全域强制 `FORCE ROW LEVEL SECURITY` DefaultDeny）。
- Traefik 边缘网关已生效 `auth-sanitize` 与 `internal-api-deny`（外部探测 `/api/v1/*/internal/*` 直接返回 `403`）。
- 内部 gRPC 启用 `GRPC_INTERNAL_TOKEN` 与双向 mTLS 零重启热轮转（Kubernetes Helm 内置 `cert-manager` 模板 `templates/grpc-mtls.yaml`）。
- 上传目录或对象存储 bucket 已隔离。
- 反向代理已配置 HTTPS、HSTS 和可信代理地址。
- 生产日志不输出密码、token、secret 或用户隐私字段。

## 已知边界

这些是脚手架**当前没有实现**的部分，二次开发时请自行评估补齐，不要默认已被覆盖：

- **尚无通用 CSRF token / 请求 Origin 校验层**。SPA 请求携带 `Authorization: Bearer`，console 认证同时支持浏览器自动携带的会话 cookie；该 cookie 设置 `HttpOnly`、`SameSite=Lax`，生产环境或启用 HSTS 时设置 `Secure`。这些属性可降低部分风险，但不等于完备 CSRF 防御；当前 console 审计会记录 `Origin` / `Referer`，这不是请求来源校验。使用 cookie 认证的写操作仍需按部署场景补齐 CSRF token / Origin 校验，尤其不要把 CORS 或改为 `SameSite=None` 当作安全替代。
- 权限的最终边界在 API 侧；前端按钮级权限只做体验层隐藏。
- 更多默认已启用能力与建议补强项见 `docs/SECURITY.md`。

更多安全能力说明见：

- [`docs/SECURITY.md`](docs/SECURITY.md)
- [生产部署指南](https://superiorchuo.github.io/gopherforge/docs/reference/deployment.html) · [Kubernetes 与 Helm 指南](https://superiorchuo.github.io/gopherforge/docs/reference/kubernetes.html)
- 上线前请替换默认密钥与管理员密码（见 [README](README.md) 「安全提示」）
