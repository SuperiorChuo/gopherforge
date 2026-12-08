# File Service

Unified upload/download service with three storage backends selected by `UPLOAD_STORAGE_TYPE`.

## Storage Backends

| Value | Backend |
|------|------|
| `local` | Local disk (default, zero external dependency) |
| `minio` | Self-hosted MinIO (optional Compose service) |
| `s3` | **Any S3-compatible cloud**: AWS S3, Aliyun OSS, Tencent COS, Qiniu… |

S3-compatible `.env` example:

```bash
UPLOAD_STORAGE_TYPE=s3
UPLOAD_S3_ENDPOINT=https://oss-cn-hangzhou.aliyuncs.com
UPLOAD_S3_BUCKET=your-bucket
UPLOAD_S3_REGION=cn-hangzhou
UPLOAD_S3_ACCESS_KEY=...
UPLOAD_S3_SECRET_KEY=...
UPLOAD_S3_BUCKET_LOOKUP=dns   # dns for Aliyun/Tencent endpoints; path for MinIO/IP; default auto
UPLOAD_PUBLIC_BASE_URL=https://cdn.example.com
```

`BUCKET_LOOKUP` covers the one real behavioral difference among S3-compatible providers — virtual-host vs path-style bucket addressing.

## Upload Capabilities

Built-in file size and MIME/extension allow-lists, image dimension checks with thumbnails, object-key sanitization against path traversal, and persistent upload metadata queryable in the console.
