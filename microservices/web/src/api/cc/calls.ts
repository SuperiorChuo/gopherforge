import request from '@/utils/request'

export const HANGUP_CLASS_LABEL: Record<string, string> = {
  ok: '正常挂断',
  empty: '空号',
  busy: '忙线',
  noanswer: '无人接听',
  unavailable: '无法接通',
  rejected: '拒接',
  local: '本端挂断',
  other: '其他',
}

export const CC_DISPOSITION_META: Record<string, { label: string; color: string }> = {
  resolved: { label: '已解决', color: 'green' },
  callback: { label: '需回访', color: 'orange' },
  sales_lead: { label: '意向商机', color: 'blue' },
  complaint: { label: '投诉升级', color: 'red' },
  voicemail: { label: '留言/未接', color: 'default' },
  wrong_number: { label: '空错号', color: 'default' },
}

export type CcCall = {
  id: number
  tenant_id: number
  call_id: string
  direction: string
  caller: string
  callee: string
  agent_ext: string
  queue: string
  status: string
  hangup_cause: string
  hangup_class?: string
  duration_sec: number
  recording: string
  // IVR 收号（play_and_get_digits）随 CDR 带出的按键串，可空
  collected_digits?: string
  // 话后小结（Call Wrap-Up）
  disposition?: string
  wrap_up_note?: string
  tags_json?: string
  callback_at?: string
  wrap_up_by?: number
  wrap_up_at?: string
  // RTP 通话质量与合规录音归档元数据
  mos?: number
  jitter_ms?: number
  packet_loss_pct?: number
  pdd_ms?: number
  hangup_disposition?: string
  gateway_name?: string
  recording_storage_key?: string
  recording_sha256?: string
  recording_size_bytes?: number
  recording_paused?: boolean
  recording_expires_at?: string
  // Phase 1 流式 AMD 与实时 AI 语音辅助汇总字段
  amd_result?: string
  amd_latency_ms?: number
  ai_assist_count?: number
  live_alert_count?: number
  started_at?: string
  answered_at?: string
  ended_at?: string
  created_at: string
  updated_at: string
}

export type CCCall = CcCall

export type CcCallListParams = {
  page: number
  page_size: number
  status?: string
  caller?: string
  agent_ext?: string
  disposition?: string
  // 号码双向匹配（caller 或 callee）
  number?: string
}

export type CcCallListResult = {
  list: CcCall[]
  total: number
  page: number
  page_size: number
}

// FS 状态代理：configured=false 表示 CC_FS_API_BASE 未配置
export type CcFsStatus = {
  configured: boolean
  reachable?: boolean
  error?: string
  status?: Record<string, unknown>
}

export function listCcCalls(params: CcCallListParams) {
  return request.get('/api/v1/cc/calls', { params }) as Promise<CcCallListResult>
}

export function saveCallWrapUp(
  callId: string,
  payload: { disposition: string; wrap_up_note?: string; tags?: string[]; callback_at?: string },
) {
  return request.put(`/api/v1/cc/calls/${encodeURIComponent(callId)}/wrap-up`, payload) as Promise<CcCall>
}

export type CcRecordingPrivacyResult = {
  call_id: string
  recording_paused: boolean
}

// PCI/PII 合规隐私保护：暂停通话录音（mask）
export function pauseCallRecording(uuid: string) {
  return request.post(
    `/api/v1/cc/calls/${encodeURIComponent(uuid)}/recording/pause`,
    {},
  ) as Promise<CcRecordingPrivacyResult>
}

// PCI/PII 合规隐私保护：恢复通话录音（unmask）
export function resumeCallRecording(uuid: string) {
  return request.post(
    `/api/v1/cc/calls/${encodeURIComponent(uuid)}/recording/resume`,
    {},
  ) as Promise<CcRecordingPrivacyResult>
}

// ---- 号码识客聚合（坐席工作台来电弹屏）----

// 近 5 通历史精简行
export type CcLookupRecentCall = {
  call_id: string
  direction: string
  status: string
  duration_sec: number
  agent_ext: string
  started_at?: string
}

// GET /api/v1/cc/lookup?number= 聚合返回
export type CcLookup = {
  number: string
  contact: { name: string; remark: string } | null
  recent_calls: CcLookupRecentCall[]
}

// 号码识客：cc 本地联系人备注 + 近 5 通历史
export function lookupCcNumber(number: string) {
  return request.get('/api/v1/cc/lookup', { params: { number } }) as Promise<CcLookup>
}

// ---- 坐席分机绑定（cc_agents：用户 ↔ 分机）----

export type CcAgent = {
  id: number
  tenant_id: number
  user_id: number
  extension: string
  display_name: string
  created_at: string
  updated_at: string
}

// 列出本租户所有坐席绑定（工作台找当前用户的绑定分机）
export function listCcAgents() {
  return request.get('/api/v1/cc/agents') as Promise<{ list: CcAgent[]; total: number }>
}

// 绑定/更新某用户的分机（工作台「绑定我的分机」）
export function bindCcAgent(
  userId: number,
  extension: string,
  displayName?: string,
  options?: { silent?: boolean },
) {
  return request.put(
    `/api/v1/cc/agents/${userId}`,
    { extension, display_name: displayName || '' },
    options,
  ) as Promise<CcAgent>
}

export function unbindCcAgent(userId: number) {
  return request.delete(`/api/v1/cc/agents/${userId}`) as Promise<{ removed: boolean; user_id: number }>
}

export function getCcFsStatus() {
  return request.get('/api/v1/cc/fs/status') as Promise<CcFsStatus>
}

export function testCcWebhook() {
  return request.post('/api/v1/cc/fs/webhook-test', {}) as Promise<Record<string, unknown>>
}

export function createCcWsTicket() {
  return request.post('/api/v1/cc/ws/ticket', {}) as Promise<{ ticket: string }>
}
