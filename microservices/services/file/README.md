# `file-service`（统一文件、分片续传与对象存储网关 · `v2.5.0`）

> 完整文件存储文档见文档站：[文件与对象存储](https://superiorchuo.github.io/gopherforge/docs/modules/file.html) · [API 参考](https://superiorchuo.github.io/gopherforge/docs/reference/api.html)。

**`file-service`**（HTTP `:8086`，Schema `public`）是 GopherForge 核心平台底座的统一文件元数据、分片断点续传与对象存储网关服务，支持独立 `replicas: 2+` 多副本部署或合入双模 `allinone-core`（6 核合一）运行，生产启用 **`CORE_DB_SCOPE=strict`**（映射为 `GAK_DB_SCOPE=strict`，配合 `gak_rt_core` PostgreSQL `FORCE RLS` DefaultDeny）。

## 核心职责

- **多后端存储抽象**：通过 `UPLOAD_STORAGE_TYPE` 统一适配本地存储（`local`）、`minio` 与通用 `s3` 对象存储；多副本 HA 生产环境推荐使用 MinIO / S3 共享对象存储以保持无状态扩缩容。
- **直传、秒传与分片断点续传**：提供单/多文件直传（`/api/v1/files/upload`、`/upload/multiple`）、基于内容哈希的秒传校验（`/api/v1/files/hash/check`）、S3/MinIO 预签名客户端直传与确认（`presign-upload` / `presign-confirm`），以及大文件分片会话（`upload/init`、`upload/:session_id/part/:part`、`complete`、`abort`）和平台管理员孤儿分片清理（`cleanup-orphans`）。
- **受控下载、预览与签名头像**：提供权限校验下载、临时预签名下载（`presign-download`）、在线预览（`preview`）与带签名令牌的公开头像服务（`GET /api/v1/files/avatars/:token`），并结合 GORM `tenant` 与 `authz` `ScopeByOwner` 插件保障多租户与属主隔离。
- **文件资产统计与治理**：支持我的文件视图（`/api/v1/files/my`）、存储容量统计（`/api/v1/files/stats`）与单条/批量删除，所有写操作自动进入操作日志审计流水线。

## 关键环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `APP_PORT` | `8086` | HTTP 监听端口，健康探针 `/api/v1/health/{live,ready}`，指标 `/metrics` |
| `CORE_DB_SCOPE` / `GAK_DB_SCOPE` | `strict`（生产） | 强制启用 PostgreSQL `FORCE RLS` DefaultDeny（配合 `gak_rt_core` 角色） |
| `UPLOAD_STORAGE_TYPE` | `local` / `minio` | 存储驱动类型：`local`、`minio` 或 `s3`（Helm 默认 `minio`） |
| `UPLOAD_S3_ENDPOINT` / `UPLOAD_S3_BUCKET` / `UPLOAD_S3_REGION` | — | S3/MinIO 对象存储端点、桶名与区域（另支持 `UPLOAD_S3_ACCESS_KEY` / `UPLOAD_S3_SECRET_KEY`） |
| `UPLOAD_MAX_SIZE` | 配置项默认 | 单文件上传大小上限 |
| `UPLOAD_URL_SIGN_SECRET` / `UPLOAD_URL_SIGN_TTL_SECONDS` | — | 头像与临时访问 URL 签名密钥及有效期 |

## 本地运行

先在 `microservices/` 目录启动独立数据栈并完成迁移，再启动本服务：

```bash
export DB_HOST=127.0.0.1 DB_PASSWORD=123456 JWT_SECRET=local-dev-secret-change-me-32-chars
cd microservices/services/file && go run ./cmd/main.go
```

Traefik 路由前缀：`/api/v1/files`、`/api/v1/files/avatars/`、`/uploads/`。
