import request from '@/utils/request'
import type { PageRequest, PageResponse, FileRecord } from '@/types'

type FileListParams = PageRequest & { keyword?: string; file_type?: string }

export const getFileList = (params: FileListParams) =>
  request.get<unknown, PageResponse<FileRecord>>('/api/v1/files', { params })

export const uploadFile = (file: File) => {
  const form = new FormData()
  form.append('file', file)
  return request.post<unknown, FileRecord>('/api/v1/files/upload', form, {
    headers: { 'Content-Type': 'multipart/form-data' },
  })
}

export const uploadAvatar = (file: File) => {
  const form = new FormData()
  form.append('file', file)
  return request.post<unknown, { url: string }>('/api/v1/files/avatar', form, {
    headers: { 'Content-Type': 'multipart/form-data' },
  })
}

export const cleanupOldAvatars = (keepTokens: string[]) =>
  request.post('/api/v1/files/avatar/cleanup', { keep_tokens: keepTokens })

// 批量上传，后端字段名为 files
export const uploadFiles = (files: File[]) => {
  const form = new FormData()
  files.forEach((f) => form.append('files', f))
  return request.post<unknown, FileRecord[]>('/api/v1/files/upload/multiple', form, {
    headers: { 'Content-Type': 'multipart/form-data' },
  })
}

export const deleteFile = (id: number) =>
  request.delete<unknown, void>(`/api/v1/files/${id}`)

export interface FileStats {
  total: number
  total_size: number
  by_type?: Record<string, { count: number; size: number }>
  storage_quota_mb?: number
  usage_percent?: number
  pending_upload_sessions?: number
  stale_chunk_bytes?: number
}

export const getFileStats = () =>
  request.get<unknown, FileStats>('/api/v1/files/stats', { silent: true })

export const batchDeleteFiles = (ids: number[]) =>
  request.delete<unknown, void>('/api/v1/files/batch', { data: { ids } })

// 支持图片 / PDF / 音视频在线预览；带 token 取回字节流，返回 object URL（调用方负责 revoke）
export const previewFile = async (id: number) => {
  const blob = await request.get<unknown, Blob>(`/api/v1/files/${id}/preview`, {
    responseType: 'blob',
  })
  return URL.createObjectURL(blob)
}

export interface ChunkUploadSession {
  id: number
  tenant_id: number
  user_id: number
  file_name: string
  file_size: number
  chunk_size: number
  total_chunks: number
  received_bitmap: string
  received_count: number
  hash: string
  status: string
  expires_at: string
  created_at: string
  updated_at: string
}

export interface InitChunkedUploadResult {
  already_exists: boolean
  session?: ChunkUploadSession
}

export interface OrphanCleanupResult {
  expired_sessions: number
  orphan_dirs: number
  freed_bytes: number
}

export const initChunkedUpload = (data: { file_name: string; file_size: number; hash?: string }) =>
  request.post<unknown, InitChunkedUploadResult>('/api/v1/files/upload/init', data)

export const uploadChunkPart = (sessionId: number, partNumber: number, chunk: Blob) => {
  const form = new FormData()
  form.append('chunk', chunk, `part-${partNumber}`)
  return request.put<unknown, { session: ChunkUploadSession }>(
    `/api/v1/files/upload/${sessionId}/part/${partNumber}`,
    form,
    { headers: { 'Content-Type': 'multipart/form-data' } },
  )
}

export const completeChunkedUpload = (sessionId: number) =>
  request.post<unknown, FileRecord>(`/api/v1/files/upload/${sessionId}/complete`)

export const abortChunkedUpload = (sessionId: number) =>
  request.delete<unknown, void>(`/api/v1/files/upload/${sessionId}`)

export const listUploadSessions = (limit = 50) =>
  request.get<unknown, ChunkUploadSession[]>('/api/v1/files/upload-sessions', { params: { limit } })

export const cleanupOrphanChunks = (maxAgeHours = 0) =>
  request.post<unknown, OrphanCleanupResult>('/api/v1/files/cleanup-orphans', { max_age_hours: maxAgeHours })

// 安全上下文下计算文件 SHA-256（用于秒传与断点续传复用），HTTP 非安全上下文自动降级由服务端组装时计算
export const computeFileSHA256 = async (file: File): Promise<string> => {
  if (typeof crypto === 'undefined' || !crypto.subtle) return ''
  try {
    const buffer = await file.arrayBuffer()
    const digest = await crypto.subtle.digest('SHA-256', buffer)
    return Array.from(new Uint8Array(digest))
      .map((b) => b.toString(16).padStart(2, '0'))
      .join('')
  } catch {
    return ''
  }
}

export interface PresignUploadRequest {
  file_name: string
  file_size: number
  content_type?: string
  expires_seconds?: number
}

export interface PresignUploadResponse {
  supported: boolean
  mode: 'direct' | 'local'
  storage_type: string
  method?: string
  upload_url?: string
  object_key?: string
  upload_token?: string
  headers?: Record<string, string>
  expires_in?: number
  expires_at?: string
  fallback_endpoint?: string
}

export interface PresignDownloadResponse {
  supported: boolean
  mode: 'presigned' | 'proxy'
  storage_type: string
  download_url: string
  expires_in?: number
  expires_at?: string
}

export const presignUpload = (data: PresignUploadRequest) =>
  request.post<unknown, PresignUploadResponse>('/api/v1/files/presign-upload', data, { silent: true })

export const confirmPresignUpload = (data: { upload_token: string; hash?: string }) =>
  request.post<unknown, FileRecord>('/api/v1/files/presign-confirm', data)

export const presignDownload = (id: number, expiresSeconds?: number) =>
  request.get<unknown, PresignDownloadResponse>(`/api/v1/files/${id}/presign-download`, {
    params: expiresSeconds ? { expires_seconds: expiresSeconds } : undefined,
    silent: true,
  })

// S3/MinIO 环境下优先走预签名直传（零后端带宽占用），本地存储或直传失败自动回退到表单上传
export const uploadFileSmart = async (file: File): Promise<FileRecord> => {
  try {
    const grant = await presignUpload({
      file_name: file.name,
      file_size: file.size,
      content_type: file.type || undefined,
    })
    if (grant.supported && grant.upload_url && grant.upload_token) {
      const putRes = await fetch(grant.upload_url, {
        method: grant.method || 'PUT',
        headers: grant.headers,
        body: file,
      })
      if (putRes.ok) {
        return confirmPresignUpload({ upload_token: grant.upload_token })
      }
    }
  } catch {
    // 预签名不可用（本地盘 / 对象存储 CORS 未放开）时静默回退到常规上传
  }
  return uploadFile(file)
}

// 下载：S3/MinIO 优先使用预签名直链，本地盘回退到带 Authorization 的 blob 下载
export const downloadFile = async (id: number, fileName: string) => {
  try {
    const presigned = await presignDownload(id)
    if (presigned.supported && presigned.download_url) {
      const a = document.createElement('a')
      a.href = presigned.download_url
      a.download = fileName
      a.rel = 'noopener'
      a.click()
      return
    }
  } catch {
    // 回退到代理下载
  }
  const blob = await request.get<unknown, Blob>(`/api/v1/files/${id}/download`, {
    responseType: 'blob',
  })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = fileName
  a.click()
  URL.revokeObjectURL(url)
}
