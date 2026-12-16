import type { ChunkUploadSession } from '@/api/system/file'
import { daysAgo, hoursAgo, nextID, now, paged, unsupported, type DemoRoute } from './types'

const demoFiles = [
  { id: 1, file_name: 'logo.png', file_path: '/uploads/logo.png', file_size: 34815, file_type: 'image', mime_type: 'image/png', storage_type: 'local', user_id: 1, created_at: daysAgo(12) },
  { id: 2, file_name: 'GopherForge-产品手册-v2.2.pdf', file_path: '/uploads/manual.pdf', file_size: 2048576, file_type: 'document', mime_type: 'application/pdf', storage_type: 'minio', user_id: 2, created_at: daysAgo(5) },
  { id: 3, file_name: '月度工单数据导出.xlsx', file_path: '/uploads/export.xlsx', file_size: 88123, file_type: 'document', mime_type: 'application/vnd.ms-excel', storage_type: 'local', user_id: 1, created_at: daysAgo(2) },
  { id: 4, file_name: '客服质检演示录音.wav', file_path: '/uploads/qc-sample.wav', file_size: 512000, file_type: 'audio', mime_type: 'audio/wav', storage_type: 'minio', user_id: 3, created_at: daysAgo(1) },
]

const uploadSessions: ChunkUploadSession[] = [
  {
    id: 101,
    tenant_id: 1,
    user_id: 2,
    file_name: '2026-Q4-运维培训录屏.mp4',
    file_size: 48 * 1024 * 1024,
    chunk_size: 5 * 1024 * 1024,
    total_chunks: 10,
    received_bitmap: '[1,2,3,4]',
    received_count: 4,
    hash: 'sha256:demo-chunk-session-101',
    status: 'uploading',
    expires_at: daysAgo(-1),
    created_at: hoursAgo(2),
    updated_at: hoursAgo(1),
  },
]

export const fileRoutes: DemoRoute[] = [
  ['get', /^\/api\/v1\/files\/stats$/, () => {
    const totalSize = demoFiles.reduce((s, f) => s + f.file_size, 0)
    const byType: Record<string, { count: number; size: number }> = {}
    for (const f of demoFiles) {
      const cur = byType[f.file_type] ?? { count: 0, size: 0 }
      cur.count += 1
      cur.size += f.file_size
      byType[f.file_type] = cur
    }
    return {
      total: demoFiles.length,
      total_count: demoFiles.length,
      total_size: totalSize,
      by_type: byType,
      storage_quota_mb: 10240,
      usage_percent: Number(((totalSize / (10240 * 1024 * 1024)) * 100).toFixed(2)),
      pending_upload_sessions: uploadSessions.length,
      stale_chunk_bytes: 20 * 1024 * 1024,
    }
  }],
  ['get', /^\/api\/v1\/files\/upload-sessions$/, () => [...uploadSessions]],
  ['post', /^\/api\/v1\/files\/cleanup-orphans$/, () => {
    const expired = uploadSessions.length
    uploadSessions.splice(0, uploadSessions.length)
    return { expired_sessions: expired, orphan_dirs: expired, freed_bytes: expired * 20 * 1024 * 1024 }
  }],
  ['post', /^\/api\/v1\/files\/presign-upload$/, () => ({
    supported: false,
    mode: 'local',
    storage_type: 'local',
    fallback_endpoint: '/api/v1/files/upload',
  })],
  ['post', /^\/api\/v1\/files\/presign-confirm$/, () => demoFiles[0]],
  ['post', /^\/api\/v1\/files\/upload\/init$/, (_m, body) => {
    const session: ChunkUploadSession = {
      id: nextID(),
      tenant_id: 1,
      user_id: 1,
      file_name: String(body.file_name || 'demo.bin'),
      file_size: Number(body.file_size || 1024),
      chunk_size: 5 * 1024 * 1024,
      total_chunks: 1,
      received_bitmap: '[]',
      received_count: 0,
      hash: String(body.hash || ''),
      status: 'uploading',
      expires_at: daysAgo(-1),
      created_at: now(),
      updated_at: now(),
    }
    uploadSessions.unshift(session)
    return { already_exists: false, session }
  }],
  ['put', /^\/api\/v1\/files\/upload\/(\d+)\/part\/(\d+)$/, (m) => {
    const s = uploadSessions.find((x) => x.id === Number(m[1])) ?? uploadSessions[0]
    if (s) {
      s.received_count += 1
      s.updated_at = now()
    }
    return { session: s }
  }],
  ['post', /^\/api\/v1\/files\/upload\/(\d+)\/complete$/, (m) => {
    const idx = uploadSessions.findIndex((x) => x.id === Number(m[1]))
    const s = idx >= 0 ? uploadSessions.splice(idx, 1)[0] : undefined
    const file = {
      id: nextID(),
      file_name: s?.file_name || 'uploaded.bin',
      file_path: `/uploads/${s?.file_name || 'uploaded.bin'}`,
      file_size: s?.file_size || 1024,
      file_type: 'document',
      mime_type: 'application/octet-stream',
      storage_type: 'local',
      user_id: 1,
      created_at: now(),
    }
    demoFiles.unshift(file)
    return file
  }],
  ['delete', /^\/api\/v1\/files\/upload\/(\d+)$/, (m) => {
    const idx = uploadSessions.findIndex((x) => x.id === Number(m[1]))
    if (idx >= 0) uploadSessions.splice(idx, 1)
    return {}
  }],
  ['post', /^\/api\/v1\/files\/upload(\/multiple)?$/, () => unsupported('文件上传')],
  ['post', /^\/api\/v1\/files\/avatar(\/cleanup)?$/, () => unsupported('头像上传')],
  ['get', /^\/api\/v1\/files\/my$/, (_m, _b, q) => paged(demoFiles, q)],
  ['get', /^\/api\/v1\/files$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const ft = q.get('file_type') || ''
    const filtered = demoFiles.filter((f) => (!kw || f.file_name.toLowerCase().includes(kw)) && (!ft || f.file_type === ft))
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/files\/(\d+)\/presign-download$/, (m) => ({
    supported: false,
    mode: 'proxy',
    storage_type: 'local',
    download_url: `/api/v1/files/${m[1]}/download`,
  })],
  ['get', /^\/api\/v1\/files\/(\d+)\/(preview|download)$/, () => new Blob(['Demo preview content'], { type: 'text/plain;charset=utf-8' })],
  ['delete', /^\/api\/v1\/files\/batch$/, () => unsupported('批量删除文件')],
  ['delete', /^\/api\/v1\/files\/(\d+)$/, () => unsupported('删除文件')],
  ['get', /^\/api\/v1\/files\/(\d+)$/, (m) => demoFiles.find((f) => f.id === Number(m[1])) ?? demoFiles[0]],
]
