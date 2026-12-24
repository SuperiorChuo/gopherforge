---
title: "文件服务"
description: "GopherForge file-service 架构指南：本地/MinIO/S3 三存储抽象、租户存储配额、5MB 断点续传与 WebCrypto SHA-256 秒传、单分片 DoS 限流、跨租户孤儿分片清理及 HMAC 短链签名预览。"
---

# 文件服务

**`file-service`**（默认端口 `8086`）提供统一的文件上传、5 MB 分片断点续传、SHA-256 秒传去重、对象存储直传预签名、HMAC 短链下载/安全预览与租户存储配额治理，并可随 `allinone-core` 双模运行。

## 架构与上传下载链路

```text
  控制台 / 业务模块 (文件管理 · 头像 · 工单附件)
        │  1) 普通上传 / 2) 对象直传 (presign) / 3) 5MB 分片续传 (WebCrypto SHA-256)
        ▼
  ┌─────────────────────────────────────────────────────────────────────┐
  │  file-service (:8086)                                               │
  │  · 租户存储配额校验 (enforceStorageQuota) + 类型/大小/路径穿越防护    │
  │  · 秒传与续传：SHA-256 查重 → 复用 upload_sessions 分片位图 (24h TTL)│
  │  · 单分片 DoS 防护：io.LimitReader(body, 5MB + 1)                    │
  │  · HMAC-SHA256 签名：presign-upload 凭据 & urlsign /uploads 短链     │
  │  · 孤儿清理：PlatformAdmin + dbscope.Worker 跨租户安全清扫           │
  └───────────────┬──────────────────────┬──────────────────────────────┘
                  │                      │
      PostgreSQL (files / upload_sessions)   Storage Adapter (UPLOAD_STORAGE_TYPE)
      dbscope.Tenant / dbscope.Worker        local  |  minio  |  s3 (OSS/COS/AWS)
```

| 维度 | 实现机制 | 说明 |
|------|----------|------|
| 存储抽象 | `local` / `minio` / `s3` | 按 `UPLOAD_STORAGE_TYPE` 环境变量无缝切换，业务代码零耦合 |
| 租户隔离 | `dbscope.Tenant`（常规读写）vs `dbscope.Worker`（孤儿清扫） | 查重、秒传、续传会话与列表均严格绑定请求租户；仅平台管理员触发的跨租户孤儿清理走 `dbscope.Worker` |
| 安全编码 | 代码库全英文规范（English-only Go） | `microservices/services/file/` 注释、错误消息与日志保持统一英文约定，便于开源协作与静态审查 |

## 核心能力

### 1. 三种存储后端与租户配额治理

| `UPLOAD_STORAGE_TYPE` | 适用场景 | 关键差异与要点 |
|-----------------------|----------|----------------|
| `local` | 本地开发 / 单机（默认，零依赖） | 落盘 `UPLOAD_LOCAL_PATH`，对象 Key 严格规范化防目录穿越 |
| `minio` | 自建对象存储（Compose 可选容器） | 配置 `UPLOAD_MINIO_*`，支持直传与预签名短链 |
| `s3` | 任意 S3 兼容云（AWS S3 / 阿里云 OSS / 腾讯云 COS / 七牛等） | 通过 `UPLOAD_S3_BUCKET_LOOKUP` 适配 `dns`（virtual-host）与 `path`（path-style）寻址差异 |

每次普通上传、对象直传预签名（`presign-upload`）与分片初始化（`upload/init`）前均强制执行**租户存储配额校验**（对接[多租户与套餐](/modules/tenant)配额配置），并附带文件大小限制、MIME/扩展名白名单、图片尺寸校验与缩略图生成。

### 2. 5 MB 断点续传、WebCrypto SHA-256 秒传与单分片 DoS 防护

大文件上传在前端自动按 **`5 MB`**（`chunkUploadChunkSize = 5 * 1024 * 1024`）切片传输，完整闭环如下：

1. **客户端指纹计算**：在 HTTPS 安全上下文中，前端调用浏览器原生 **`WebCrypto`**（`crypto.subtle.digest('SHA-256', buffer)`）计算文件 SHA-256（非安全 HTTP 上下文自动降级由服务端合片时计算）。
2. **初始化与秒传 / 断点复用**（`POST /api/v1/files/upload/init`）：
   - **秒传去重**：若当前租户 `files` 表已存在相同 SHA-256，直接返回 `alreadyExists=true`，跳过全部上传；
   - **断点续传**：若存在同一租户、同一用户、相同哈希与体积的未完成 `upload_sessions`（TTL 24 小时），直接复用原会话并返回已上传分片位图，客户端仅补传缺失分片；
   - 每次初始化顺带触发过期会话的惰性清理。
3. **单分片 DoS 上限保护**（`PUT /api/v1/files/upload/:session_id/part/:part`）：服务端写入临时分片时强制使用 **`io.LimitReader(body, maxChunkBytes+1)`** 截断读取，超过 `5 MB` 立即返回 `ErrChunkTooLarge`，阻断超大畸形请求体耗尽磁盘或内存。
4. **合并落库与中止**（`POST /:session_id/complete` / `DELETE /:session_id`）：校验分片完整性、组装目标对象并写入 `files` 记录；可通过 `GET /api/v1/files/upload-sessions` 监控活跃上传会话。

### 3. 平台级跨租户安全孤儿分片清理

`POST /api/v1/files/cleanup-orphans` 严格施加双重门禁——**`PlatformAdminMiddleware()` + `system:file:delete`**——支持指定 `max_age_hours`，在 DAO 层通过 `dbscope.Worker` 跨租户扫描已过期或异常中断的 `upload_sessions` 及对应临时分片文件，避免普通租户越权干预他人上传，也防止孤儿分片长期占满磁盘。

### 4. HMAC 短链签名、对象直传与安全内联预览

- **HMAC 签名短链（`urlsign`）**：使用 `UPLOAD_URL_SIGN_SECRET`（空则回退 `JWT_SECRET`）签发带过期时间（`UPLOAD_URL_SIGN_TTL_SECONDS`）的 HMAC-SHA256 签名链接，用于 `/uploads` 静态访问与 `GET /api/v1/files/:id/presign-download` 短期下载授权。
- **对象存储直传闭环**：`POST /api/v1/files/presign-upload` 签发包含用户与租户声明的 HMAC 上传令牌及直传地址，上传完成后由 `POST /api/v1/files/presign-confirm` 核验 HMAC 签名与归属权后正式入库。
- **安全内联预览与头像能力链接**：`GET /api/v1/files/:id/preview` 经 `isInlinePreviewableFile` 白名单校验，仅允许安全图片类型内联流式输出，其余文件需走受鉴权下载（`/:id/download`）；用户头像采用不可预测令牌的公开能力 URL（`GET /api/v1/files/avatars/:token`）配合 `/files/avatar` 与 `/files/avatar/cleanup` 管理。

## 数据模型

| 数据表 | 用途 | 关键字段与说明 |
|--------|------|----------------|
| `files` | 文件元数据主表 | `tenant_id`、`user_id`、`file_name`、`file_path`、`file_size`、`file_type`、`mime_type`、`storage_type`、`hash`（SHA-256 秒传索引） |
| `upload_sessions` | 分片断点续传会话表 | `id`、`tenant_id`、`user_id`、`file_name`、`file_size`、`chunk_size`（5 MB）、`total_chunks`、已传分片位图、`hash`、`status`、`expires_at`（24h） |

## 核心接口与 RBAC 权限

| 分组 | 方法与路径 | 权限码 | 说明 |
|------|------------|--------|------|
| 常规上传 | `POST /api/v1/files/upload` · `/upload/multiple` | `system:file:upload` | 单文件与批量上传 |
| 对象直传 | `POST /api/v1/files/presign-upload` · `/presign-confirm` | `system:file:upload` | 获取直传签名并在上传后验签入库 |
| 5 MB 分片续传 | `POST /upload/init` · `PUT /upload/:session_id/part/:part` · `POST /upload/:session_id/complete` · `DELETE /upload/:session_id` | `system:file:upload` | 初始化/秒传、分片上传、合并与中止 |
| 会话与孤儿清理 | `GET /api/v1/files/upload-sessions` · `POST /api/v1/files/cleanup-orphans` | `system:file:list` / 平台管理员 + `system:file:delete` | 查看上传会话；跨租户清理过期孤儿分片 |
| 检索、预览与下载 | `GET /api/v1/files` · `/my` · `/stats` · `/hash/check` · `/:id` · `/:id/{download,presign-download,preview}` | `system:file:list`（`/my` 登录即可） | 列表（含数据范围）、统计、秒传校验、签名下载与安全预览 |
| 删除与头像 | `DELETE /api/v1/files/:id` · `/files/batch` · `POST /files/avatar{,/cleanup}` · `GET /files/avatars/:token` | `system:file:delete`（头像仅需登录，公开访问靠 token） | 单删/批删与头像生命周期 |

## 5 MB 分片秒传与续传交互时序

```text
1. 浏览器 WebCrypto 计算 SHA-256 → POST /api/v1/files/upload/init { file_name, file_size, hash }
   ├─ 命中同租户 files.hash → 返回 alreadyExists=true（秒传完成，跳过分片）
   ├─ 命中同用户未过期 upload_sessions → 返回原 session_id 与已传分片位图（断点续传）
   └─ 全新文件 → 校验租户配额并创建 24h TTL 会话（chunk_size = 5 MB）
2. 逐片上传：PUT /api/v1/files/upload/:session_id/part/:part
   → 服务端以 io.LimitReader(body, 5MB+1) 拦截超大分片，校验会话归属与租户
3. 合并入库：POST /api/v1/files/upload/:session_id/complete
   → 校验分片齐全 → 组装并写入存储后端 → 写 files 表并清理临时分片
```

## 跨模块集成

- **多租户与套餐配额**：所有单文件、预签名与分片上传均实时受租户存储容量配额限制（见[多租户与套餐](/modules/tenant)）。
- **RBAC 数据范围与审计**：文件列表接入 GORM 数据范围（个人/部门/全部），上传与删除经 `OperationLogger` 写入操作审计（见[RBAC 权限体系](/modules/rbac)、[审计日志](/modules/audit)）。
- **工单与个人中心**：工单评论附件、个人头像（`/files/avatar`）均复用 `file-service` 统一落库与安全访问控制。

## 配置与运维要点

```bash
UPLOAD_STORAGE_TYPE=s3                                     # local | minio | s3
UPLOAD_S3_ENDPOINT=https://oss-cn-hangzhou.aliyuncs.com    # 云商 S3 兼容端点
UPLOAD_S3_BUCKET=your-bucket
UPLOAD_S3_REGION=cn-hangzhou
UPLOAD_S3_ACCESS_KEY=...
UPLOAD_S3_SECRET_KEY=...
UPLOAD_S3_BUCKET_LOOKUP=dns                                # 阿里/腾讯官方端点用 dns；MinIO/IP 用 path；缺省 auto
UPLOAD_PUBLIC_BASE_URL=https://cdn.example.com             # CDN 或自定义公网域
UPLOAD_MAX_SIZE=20971520                                   # 单文件上限（字节）
UPLOAD_URL_SIGN_SECRET=...                                 # HMAC 短链签名密钥（空回退 JWT_SECRET）
UPLOAD_URL_SIGN_TTL_SECONDS=300                            # 签名链接有效期（秒）
```

::: tip 运维建议
- 生产环境建议独立配置 `UPLOAD_URL_SIGN_SECRET` 与 `JWT_SECRET` 解耦，并配合定时任务调用 `POST /api/v1/files/cleanup-orphans` 定期回收中断的大文件临时分片。
- `v2.5.0` 下 `file-service` 完全无状态支持 `2+` 副本水平扩展，并随核心域强制启用 `CORE_DB_SCOPE=strict`（`gak_rt_core` PostgreSQL `FORCE RLS` DefaultDeny），确保跨租户文件元数据不可见。
- 备份恢复策略需与 PostgreSQL 同步纳入本地上传目录或 MinIO 对象存储（详见[生产部署](/reference/deployment)）。
:::
