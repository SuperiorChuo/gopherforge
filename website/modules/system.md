# 系统配置与运营

system 服务承载"轻配置态"运营能力，核心理念：**需要配置的参数一律进数据库热生效，环境变量只兜底**。

## 系统设置（DB 热配置）

`system_settings` 表按 `分组.键` 存 JSON 配置，控制台「系统设置」页元数据驱动渲染表单，保存即 upsert：

- `security.policy`：密码策略、登录限流阈值
- `ai.provider` 等：各服务照同一范式接入（TTL 缓存 + env 兜底，改配置约 30 秒热生效，无需重启）

新配置项只需：后端加一个带 TTL 缓存的 reader + 前端 FIELD_SCHEMAS 加一段字段声明。支持平台级 `/api/v1/system-settings`（平台管理员）与受白名单约束的租户级覆盖 `/api/v1/tenant-settings`（租户可配置自己的 AI / 邮件 / 天气设置）。

## 字典管理

字典类型 + 字典项二级结构，业务下拉/标签的统一数据源。

## 通知公告

发布/下架管理，前端登录后拉取生效公告展示。

## 短信管理

渠道（provider 可插拔：debug/阿里云/腾讯云）+ 模板 + 发送日志三件套；debug 渠道本地开发零依赖联调。

同一容器网络内的业务服务可调用 `POST /internal/v1/sms/send`，提交
`tenant_id`、`mobile`、`template_code` 与 `params`，发送仍统一经过租户模板、
渠道校验和日志落库。端点使用 `X-Internal-Token` 校验；
`SYSTEM_INTERNAL_TOKEN` 留空时返回 503，生产环境拒绝弱值或占位值。

## 错误码管理

错误码表 + 管理页，**在线改文案 30 秒热生效**（30s TTL），不用为改一句提示语重新发版。

## 在线用户与实时通知

- **在线用户**：Redis 会话登记，可查看当前在线并强制下线。
- **WebSocket 实时通知**：`/api/v1/ws/notifications` 使用 `shared/pkg/wsticket` 签发的一次性短期握手票据（`/ticket` 受鉴权保护，WS 建连路径由网关 `system-open` 独立放行，避免把长期 JWT 暴露在 URL 查询串）。

## 边缘 TLS 证书（ACME HTTP-01）

`system-service` 是集群唯一的 ACME HTTP-01 边缘证书签发者（独立管理 `/.well-known/acme-challenge` 挑战路由，不与 Traefik 内置 resolver 竞争）：

- **加密存储与双权导出**：ACME 账户私钥与证书私钥使用 **AES-256-GCM** 封装加密落库；导出私钥要求平台管理员 + `system:edge-cert:export` 权限 + 密码与 TOTP 二次验证，并同步落业务审计。
- **异步任务与 Traefik 热加载**：控制台 `/api/v1/edge-certs` 支持申请、签发、续期、部署与指纹探测；签发后原子写入 Traefik file provider 动态配置目录，网关 `:443` 热重载生效，无需重启容器（`docker-stack.yml` 中 `system-service` 以 2 副本 `start-first` 高可用运行）。
