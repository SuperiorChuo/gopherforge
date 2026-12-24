---
title: "File Service"
description: "Architecture guide for GopherForge file-service: Local/MinIO/S3 backends, tenant storage quotas, 5MB resumable chunked uploads with WebCrypto SHA-256 dedup, per-chunk DoS caps, platform-gated orphan cleanup, and HMAC presigned links."
---

# File Service

**`file-service`** (default port `8086`) provides unified file uploads, 5 MB resumable chunked uploads with SHA-256 instant deduplication, presigned direct object uploads, HMAC expiring download/preview links, and tenant storage quota enforcement. It runs standalone or embedded inside `allinone-core`.

## Architecture & Transfer Pipeline

```text
  Console / Domain Services (File Manager · Avatars · Attachments)
        │  1) Standard upload / 2) Presigned direct / 3) 5MB chunked (WebCrypto SHA-256)
        ▼
  ┌─────────────────────────────────────────────────────────────────────┐
  │  file-service (:8086)                                               │
  │  · Tenant storage quota check (enforceStorageQuota) + MIME/path guard│
  │  · Instant dedup & resume: SHA-256 lookup → upload_sessions (24h TTL)│
  │  · Per-chunk DoS cap: io.LimitReader(body, 5MB + 1)                 │
  │  · HMAC-SHA256 signing: presign-upload tokens & urlsign short links │
  │  · Orphan sweep: PlatformAdmin + dbscope.Worker cross-tenant cleanup│
  └───────────────┬──────────────────────┬──────────────────────────────┘
                  │                      │
      PostgreSQL (files / upload_sessions)   Storage Adapter (UPLOAD_STORAGE_TYPE)
      dbscope.Tenant / dbscope.Worker        local  |  minio  |  s3 (OSS/COS/AWS)
```

| Dimension | Implementation | Details |
|-----------|----------------|---------|
| Storage Backends | `local` / `minio` / `s3` | Switched via `UPLOAD_STORAGE_TYPE` with zero application code changes |
| Tenant Scoping | `dbscope.Tenant` (requests) vs `dbscope.Worker` (orphan sweep) | Dedup, resume sessions, and file queries are tenant-isolated; only platform-admin orphan cleanup uses `dbscope.Worker` |
| Codebase Convention | English-only Go source | Comments, error strings, and logs in `microservices/services/file/` follow an English-only standard |

## Key Capabilities

### 1. Storage Backends & Tenant Quota Governance

| `UPLOAD_STORAGE_TYPE` | Use Case | Key Notes |
|-----------------------|----------|-----------|
| `local` | Local development / single-node (default, zero deps) | Persists under `UPLOAD_LOCAL_PATH` with strict object-key traversal sanitization |
| `minio` | Self-hosted object storage (optional Compose container) | Configured via `UPLOAD_MINIO_*` with presigned upload/download support |
| `s3` | Any S3-compatible cloud (AWS S3, Aliyun OSS, Tencent COS, Qiniu…) | `UPLOAD_S3_BUCKET_LOOKUP` selects `dns` (virtual-host) vs `path` (path-style) addressing |

Every standard upload, presign request (`presign-upload`), and chunked session init (`upload/init`) enforces **tenant storage quotas** (linked to [Multi-tenancy & Packages](/en/modules/tenant)), alongside file size limits, MIME/extension allowlists, image dimension checks, and thumbnails.

### 2. 5 MB Resumable Chunked Uploads, WebCrypto SHA-256 Dedup & DoS Cap

Large files are automatically sliced into **`5 MB`** parts (`chunkUploadChunkSize = 5 * 1024 * 1024`):

1. **Client-Side Fingerprinting**: In secure HTTPS contexts, the console computes SHA-256 via browser **`WebCrypto`** (`crypto.subtle.digest('SHA-256', buffer)`); insecure HTTP contexts fall back to server-side hashing upon assembly.
2. **Init, Instant Dedup & Resume** (`POST /api/v1/files/upload/init`):
   - **Instant Deduplication**: If a matching SHA-256 already exists for the current tenant, init returns `alreadyExists=true` and skips upload altogether;
   - **Resumable Sessions**: If an unfinished `upload_sessions` row matches tenant, user, hash, and file size (within the 24h TTL), init reuses it with its uploaded part bitmap so only missing chunks are transferred;
   - Each init lazily prunes expired sessions before creating a new one.
3. **Per-Chunk DoS Cap** (`PUT /api/v1/files/upload/:session_id/part/:part`): Streams each chunk through **`io.LimitReader(body, maxChunkBytes+1)`**, immediately rejecting oversized payloads (`ErrChunkTooLarge`) before they can exhaust disk or RAM.
4. **Assembly & Session Tracking**: `POST /:session_id/complete` verifies completeness and creates the `files` record; `DELETE /:session_id` aborts cleanly; `GET /api/v1/files/upload-sessions` lists active sessions.

### 3. Platform-Admin-Gated Cross-Tenant Orphan Cleanup

`POST /api/v1/files/cleanup-orphans` requires both **`PlatformAdminMiddleware()` and `system:file:delete`**. It accepts `max_age_hours` and executes via `dbscope.Worker` to remove expired `upload_sessions` and orphaned temp chunks across all tenants safely without exposing cross-tenant cleanup to regular tenants.

### 4. HMAC Presigned Links, Direct Uploads & Safe Inline Preview

- **HMAC Expiring URLs (`urlsign`)**: Signs `/uploads` URLs and `GET /api/v1/files/:id/presign-download` links with HMAC-SHA256 using `UPLOAD_URL_SIGN_SECRET` (falling back to `JWT_SECRET`) and `UPLOAD_URL_SIGN_TTL_SECONDS`.
- **Direct Object Storage Upload**: `POST /api/v1/files/presign-upload` issues a signed HMAC upload grant bound to user and tenant; `POST /api/v1/files/presign-confirm` verifies the token and ownership before recording metadata.
- **Safe Inline Preview & Avatar URLs**: `GET /api/v1/files/:id/preview` checks `isInlinePreviewableFile` and only streams safe image types inline, forcing downloads for all other files (`/:id/download`). Avatars are served via unguessable public capability tokens (`GET /api/v1/files/avatars/:token`).

## Data Model

| Table | Purpose | Key Columns & Behavior |
|-------|---------|------------------------|
| `files` | Persistent file catalog | `tenant_id`, `user_id`, `file_name`, `file_path`, `file_size`, `file_type`, `mime_type`, `storage_type`, `hash` (SHA-256 dedup lookup) |
| `upload_sessions` | Resumable chunked sessions | `id`, `tenant_id`, `user_id`, `file_name`, `file_size`, `chunk_size` (5 MB), `total_chunks`, uploaded bitmap, `hash`, `status`, `expires_at` (24h) |

## Core API Endpoints & RBAC Permissions

| Group | Method & Path | Permission | Purpose |
|-------|---------------|------------|---------|
| Standard Upload | `POST /api/v1/files/upload` · `/upload/multiple` | `system:file:upload` | Single and multi-file upload |
| Direct Presign | `POST /api/v1/files/presign-upload` · `/presign-confirm` | `system:file:upload` | Direct object upload grant and verified confirmation |
| 5 MB Chunked | `POST /upload/init` · `PUT /upload/:session_id/part/:part` · `POST /upload/:session_id/complete` · `DELETE /upload/:session_id` | `system:file:upload` | Init/dedup, part upload, completion, and abort |
| Sessions & Sweep | `GET /api/v1/files/upload-sessions` · `POST /api/v1/files/cleanup-orphans` | `system:file:list` / Platform Admin + `system:file:delete` | Inspect active sessions; cross-tenant orphan chunk sweep |
| Query & Download | `GET /api/v1/files` · `/my` · `/stats` · `/hash/check` · `/:id` · `/:id/{download,presign-download,preview}` | `system:file:list` (`/my` self-scoped) | Data-scoped list, stats, hash check, presigned download, and safe inline preview |
| Delete & Avatars | `DELETE /api/v1/files/:id` · `/files/batch` · `POST /files/avatar{,/cleanup}` · `GET /files/avatars/:token` | `system:file:delete` (avatars auth-only; token public) | Single/batch delete and avatar lifecycle |

## 5 MB Chunked Dedup & Resume Sequence

```text
1. Browser WebCrypto SHA-256 → POST /api/v1/files/upload/init { file_name, file_size, hash }
   ├─ Matches tenant files.hash → returns alreadyExists=true (instant dedup, zero chunks sent)
   ├─ Matches active user upload_sessions → reuses session_id + uploaded part bitmap (resume)
   └─ New file → enforces tenant storage quota and opens a 24h TTL session (chunk_size = 5 MB)
2. Upload parts: PUT /api/v1/files/upload/:session_id/part/:part
   → Server caps reads via io.LimitReader(body, 5MB+1) and checks session owner + tenant
3. Assemble: POST /api/v1/files/upload/:session_id/complete
   → Validates completeness → writes object to storage backend → records files row & cleans temp parts
```

## Cross-Module Integrations

- **Multi-Tenancy & Quotas**: Standard, presigned, and chunked uploads all enforce tenant storage quotas upfront (see [Multi-tenancy & Packages](/en/modules/tenant)).
- **RBAC Data Scope & Audit**: File listings obey GORM data scopes (self/department/all), and mutations record via `OperationLogger` (see [RBAC](/en/modules/rbac), [Audit Logs](/en/modules/audit)).
- **Tickets & User Profiles**: Ticket comment attachments and profile avatars (`/files/avatar`) share `file-service` storage and access controls.

## Configuration & Operations

```bash
UPLOAD_STORAGE_TYPE=s3                                     # local | minio | s3
UPLOAD_S3_ENDPOINT=https://oss-cn-hangzhou.aliyuncs.com    # Cloud S3-compatible endpoint
UPLOAD_S3_BUCKET=your-bucket
UPLOAD_S3_REGION=cn-hangzhou
UPLOAD_S3_ACCESS_KEY=...
UPLOAD_S3_SECRET_KEY=...
UPLOAD_S3_BUCKET_LOOKUP=dns                                # dns for Aliyun/Tencent; path for MinIO/IP; default auto
UPLOAD_PUBLIC_BASE_URL=https://cdn.example.com             # CDN or custom public base URL
UPLOAD_MAX_SIZE=20971520                                   # Max upload size (bytes)
UPLOAD_URL_SIGN_SECRET=...                                 # Dedicated HMAC secret (falls back to JWT_SECRET)
UPLOAD_URL_SIGN_TTL_SECONDS=300                            # Signed link TTL (seconds)
```

::: tip Operational Tips
- Configure a dedicated `UPLOAD_URL_SIGN_SECRET` separate from `JWT_SECRET` in production, and schedule `POST /api/v1/files/cleanup-orphans` to reclaim abandoned temp chunks.
- In `v2.5.0`, `file-service` scales horizontally (`2+` stateless replicas) under `CORE_DB_SCOPE=strict` (`gak_rt_core` PostgreSQL `FORCE RLS` DefaultDeny) so cross-tenant file metadata stays strictly isolated at the database layer.
- Include local upload volumes or MinIO buckets in encrypted offsite backup and restore drills alongside PostgreSQL (see [Production Deployment](/en/reference/deployment)).
:::
