import request from '@/utils/request'
import type { SystemSetting } from '@/types'

export const getSettingList = (group?: string) =>
  request.get<unknown, SystemSetting[]>('/api/v1/system-settings', { params: group ? { group } : undefined })

export const getSetting = (key: string) =>
  request.get<unknown, SystemSetting>(`/api/v1/system-settings/${key}`)

export const upsertSetting = (key: string, value: Record<string, unknown>) =>
  request.put<unknown, SystemSetting>(`/api/v1/system-settings/${key}`, { value_json: value })

export const deleteSetting = (key: string) =>
  request.delete<unknown, void>(`/api/v1/system-settings/${key}`)

export interface SystemSettingSnapshot {
  id: number
  scope: string
  name: string
  remark: string
  snapshot_json: Record<string, Record<string, unknown>>
  item_count: number
  created_by: number
  created_by_name: string
  created_at: string
}

export interface SettingSnapshotRollbackResult {
  snapshot_id: number
  snapshot_name: string
  restored_count: number
  restored_keys: string[]
}

export const listSettingSnapshots = (limit = 50) =>
  request.get<unknown, SystemSettingSnapshot[]>('/api/v1/system-settings/snapshots', { params: { limit } })

export const createSettingSnapshot = (data: { name: string; remark?: string }) =>
  request.post<unknown, SystemSettingSnapshot>('/api/v1/system-settings/snapshots', data)

export const rollbackSettingSnapshot = (id: number) =>
  request.post<unknown, SettingSnapshotRollbackResult>(`/api/v1/system-settings/snapshots/${id}/rollback`)

export const deleteSettingSnapshot = (id: number) =>
  request.delete<unknown, void>(`/api/v1/system-settings/snapshots/${id}`)

// 租户级配置覆盖（tenant_settings）：租户管理员配自己的 AI/邮件/天气，回落平台默认
export const getTenantSettingList = () =>
  request.get<unknown, SystemSetting[]>('/api/v1/tenant-settings')

export const upsertTenantSetting = (key: string, value: Record<string, unknown>) =>
  request.put<unknown, SystemSetting>(`/api/v1/tenant-settings/${key}`, { value_json: value })

export const deleteTenantSetting = (key: string) =>
  request.delete<unknown, void>(`/api/v1/tenant-settings/${key}`)
