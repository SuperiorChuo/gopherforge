import request from '@/utils/request'

export interface AuditLog {
  id: number
  actor_type: string
  actor_id: string
  action: string
  target_type: string
  target_id: string
  before?: Record<string, unknown>
  after?: Record<string, unknown>
  summary?: string
  prev_hash?: string
  entry_hash?: string
  created_at: string
}

export interface AuditLogListParams {
  metadata?: 'all' | 'facets' | 'none'
  page?: number
  page_size?: number
  action?: string
  target_type?: string
  target_id?: string
  keyword?: string
  sort_by?: string
  sort_order?: string
}

// 后端返回 items + pagination + facets（facets 用来填筛选下拉）
export interface AuditLogListResult {
  items: AuditLog[]
  pagination: { page: number; page_size: number; total: number }
  facets?: { actions: string[]; target_types: string[]; actor_types: string[] }
}

export interface AuditChainVerifyResult {
  checked: number
  sealed_count: number
  legacy_unhashed: number
  valid: boolean
  broken_ids: number[]
  head_hash: string
  verified_at: string
}

export interface AuditChainSealResult {
  sealed_count: number
  head_hash: string
  sealed_at: string
}

export const getAuditLogList = (params: AuditLogListParams) =>
  request.get<unknown, AuditLogListResult>('/api/v1/logs/audit', { params })

export const verifyAuditChain = (limit = 500) =>
  request.get<unknown, AuditChainVerifyResult>('/api/v1/logs/audit/verify-chain', { params: { limit } })

export const sealAuditChain = (limit = 1000) =>
  request.post<unknown, AuditChainSealResult>('/api/v1/logs/audit/seal-chain', undefined, { params: { limit } })

export const exportAuditLogsFile = async (params: AuditLogListParams, format: 'csv' | 'json' = 'csv') => {
  const blob = await request.get<unknown, Blob>('/api/v1/logs/audit/export', {
    params: { ...params, format },
    responseType: 'blob',
  })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `audit-logs.${format}`
  a.click()
  URL.revokeObjectURL(url)
}
