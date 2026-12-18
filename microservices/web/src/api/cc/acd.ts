import request from '@/utils/request'

// ---- Phase 2：分布式 ACD 队列 / 技能矩阵 / 全渠道统一坐席 / 实时看板 / 外显号码池 / 预测式外呼 ----

export type AcdQueueStrategy = 'longest_idle' | 'skill_weighted' | 'round_robin' | 'sticky_first'

export type AcdOverflowAction = 'voicemail' | 'callback' | 'im' | 'queue' | 'hangup'

export type AcdAgentState = 'ready' | 'busy' | 'wrap_up' | 'break' | 'offline'

export type CcDialMode = 'preview' | 'progressive' | 'predictive'

export type AcdQueue = {
  id: number
  tenant_id: number
  name: string
  code: string
  strategy: AcdQueueStrategy | string
  service_level_sec: number
  max_wait_sec: number
  ring_timeout_sec: number
  wrap_up_sec: number
  sticky_agent_days: number
  overflow_action: AcdOverflowAction | string
  overflow_target: string
  moh_prompt: string
  enabled: boolean
  description: string
  created_at?: string
  updated_at?: string
}

export type AcdQueuePayload = {
  name: string
  code?: string
  strategy?: AcdQueueStrategy
  service_level_sec?: number
  max_wait_sec?: number
  ring_timeout_sec?: number
  wrap_up_sec?: number
  sticky_agent_days?: number
  overflow_action?: AcdOverflowAction
  overflow_target?: string
  moh_prompt?: string
  enabled?: boolean
  description?: string
}

export type AcdQueueStats = {
  queue_id: number
  queue_name?: string
  queue_code?: string
  waiting_count: number
  max_wait_ms: number
  ready_agents: number
  busy_agents: number
  wrap_up_agents: number
  total_offered: number
  answered_count: number
  abandoned_count: number
  overflow_count: number
  service_level_pct: number
  abandon_rate_pct: number
  avg_speed_of_answer_ms: number
}

export type AcdSkill = {
  id: number
  tenant_id: number
  name: string
  code: string
  description: string
  created_at?: string
  updated_at?: string
}

export type AcdSkillPayload = {
  name: string
  code?: string
  description?: string
}

export type AcdAgentSkill = {
  id?: number
  tenant_id?: number
  user_id: number
  skill_id: number
  proficiency: number
  queue_id: number
  priority: number
  skill_name?: string
  skill_code?: string
  created_at?: string
  updated_at?: string
}

export type AcdAgentSkillItemPayload = {
  skill_id: number
  proficiency: number
  queue_id?: number
  priority?: number
}

export type AcdAgentCapacity = {
  id?: number
  tenant_id?: number
  user_id: number
  extension: string
  state: AcdAgentState | string
  max_voice_slots: number
  active_voice_slots: number
  max_im_slots: number
  active_im_slots: number
  voice_blocks_im: boolean
  state_changed_at?: string
  last_call_ended_at?: string
  updated_at?: string
}

export type AcdAgentStatePayload = {
  state: AcdAgentState
  max_voice_slots?: number
  max_im_slots?: number
  voice_blocks_im?: boolean
}

export type OmnichannelSlotPayload = {
  user_id: number
  channel: 'voice' | 'im'
  delta: 1 | -1
}

export type DialerPacingStats = {
  campaign_id: number
  name: string
  dial_mode: CcDialMode | string
  running: boolean
  acd_queue_id: number
  idle_agents: number
  active_dials: number
  current_pacing_ratio: number
  configured_pacing_ratio: number
  answer_rate_pct: number
  abandon_rate_pct: number
  target_abandon_rate: number
  throttled: boolean
  in_call_window: boolean
  leads_pending: number
  leads_completed: number
}

export type DialerControlResult = {
  campaign_id: number
  dial_mode: CcDialMode | string
  running: boolean
}

export type AcdWallboardSummary = {
  total_waiting: number
  ready_agents: number
  busy_agents: number
  overall_sl_pct: number
  overall_abandon_pct: number
}

export type AcdWallboard = {
  queues: AcdQueueStats[]
  agents: AcdAgentCapacity[]
  active_campaigns: DialerPacingStats[]
  summary: AcdWallboardSummary
}

export type AcdEnqueuePayload = {
  call_id: string
  queue_id: number
  caller_number: string
  priority?: number
  vip?: boolean
  required_skill_ids?: number[]
}

export type AcdEnqueueResult = {
  call_id: string
  queue_id: number
  position: number
  entered_at: string
}

export type CallerIDEntry = {
  id: number
  tenant_id?: number
  number: string
  label: string
  gateway_name: string
  daily_limit: number
  used_today: number
  used_date?: string
  cooldown_sec: number
  weight: number
  enabled: boolean
  last_used_at?: string
  created_at?: string
  updated_at?: string
}

export type CallerIDPayload = {
  number: string
  label?: string
  gateway_name?: string
  daily_limit?: number
  cooldown_sec?: number
  weight?: number
  enabled?: boolean
}

// ---- 分布式 ACD 队列 ----

export function listAcdQueues(options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/acd/queues', options) as Promise<{ list: AcdQueue[] }>
}

export function createAcdQueue(payload: AcdQueuePayload) {
  return request.post('/api/v1/cc/acd/queues', payload) as Promise<AcdQueue>
}

export function updateAcdQueue(id: number, payload: Partial<AcdQueuePayload>) {
  return request.put(`/api/v1/cc/acd/queues/${id}`, payload) as Promise<AcdQueue>
}

export function deleteAcdQueue(id: number) {
  return request.delete(`/api/v1/cc/acd/queues/${id}`) as Promise<{ deleted: boolean }>
}

export function getAcdQueueStats(id: number, options?: { silent?: boolean }) {
  return request.get(`/api/v1/cc/acd/queues/${id}/stats`, options) as Promise<AcdQueueStats>
}

// ---- 技能与坐席技能矩阵 ----

export function listAcdSkills(options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/acd/skills', options) as Promise<{ list: AcdSkill[] }>
}

export function createAcdSkill(payload: AcdSkillPayload) {
  return request.post('/api/v1/cc/acd/skills', payload) as Promise<AcdSkill>
}

export function deleteAcdSkill(id: number) {
  return request.delete(`/api/v1/cc/acd/skills/${id}`) as Promise<{ deleted: boolean }>
}

export function listAcdAgentSkills(
  params?: { user_id?: number; skill_id?: number; queue_id?: number },
  options?: { silent?: boolean },
) {
  return request.get('/api/v1/cc/acd/agents/skills', {
    params,
    ...options,
  }) as Promise<{ list: AcdAgentSkill[] }>
}

export function setAcdAgentSkills(userId: number, skills: AcdAgentSkillItemPayload[]) {
  return request.put(`/api/v1/cc/acd/agents/${userId}/skills`, { skills }) as Promise<{
    user_id: number
    skills: AcdAgentSkill[]
  }>
}

// ---- 全渠道统一坐席状态与容量 ----

export function listAcdAgentCapacity(options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/acd/agents/capacity', options) as Promise<{
    list: AcdAgentCapacity[]
  }>
}

export function updateMyAcdAgentState(payload: AcdAgentStatePayload) {
  return request.put('/api/v1/cc/acd/agents/me/state', payload) as Promise<AcdAgentCapacity>
}

export function adjustOmnichannelSlot(payload: OmnichannelSlotPayload) {
  return request.post('/api/v1/cc/acd/omnichannel/slot', payload) as Promise<AcdAgentCapacity>
}

// ---- 实时看板与入队 ----

export function getAcdWallboard(options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/acd/wallboard', options) as Promise<AcdWallboard>
}

export function enqueueAcdCall(payload: AcdEnqueuePayload) {
  return request.post('/api/v1/cc/acd/enqueue', payload) as Promise<AcdEnqueueResult>
}

// ---- 外显号码池 ----

export function listCallerIds(options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/caller-ids', options) as Promise<{ list: CallerIDEntry[] }>
}

export function createCallerId(payload: CallerIDPayload) {
  return request.post('/api/v1/cc/caller-ids', payload) as Promise<CallerIDEntry>
}

export function updateCallerId(id: number, payload: Partial<CallerIDPayload>) {
  return request.put(`/api/v1/cc/caller-ids/${id}`, payload) as Promise<CallerIDEntry>
}

export function deleteCallerId(id: number) {
  return request.delete(`/api/v1/cc/caller-ids/${id}`) as Promise<{ deleted: boolean }>
}

// ---- 预测式 / 渐进式外呼控制与实时 Pacing 遥测 ----

export function startCampaignDialer(campaignId: number) {
  return request.post(`/api/v1/cc/campaigns/${campaignId}/dialer/start`, {}) as Promise<DialerControlResult>
}

export function pauseCampaignDialer(campaignId: number) {
  return request.post(`/api/v1/cc/campaigns/${campaignId}/dialer/pause`, {}) as Promise<DialerControlResult>
}

export function getCampaignDialerStats(campaignId: number, options?: { silent?: boolean }) {
  return request.get(`/api/v1/cc/campaigns/${campaignId}/dialer/stats`, options) as Promise<DialerPacingStats>
}

// ---- Phase 2 WS 事件标准化解析器 ----

type RawWsLike = {
  call_id?: string
  agent_ext?: string
  agent_user_id?: number
  queue?: string
  payload?: Record<string, unknown>
}

function asRecord(v: unknown): Record<string, unknown> | null {
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null
}

function asNumber(v: unknown, fallback = 0): number {
  if (typeof v === 'number' && Number.isFinite(v)) return v
  if (typeof v === 'string' && v.trim() !== '') {
    const n = Number(v)
    if (Number.isFinite(n)) return n
  }
  return fallback
}

function asOptionalNumber(v: unknown): number | undefined {
  if (typeof v === 'number' && Number.isFinite(v)) return v
  if (typeof v === 'string' && v.trim() !== '') {
    const n = Number(v)
    if (Number.isFinite(n)) return n
  }
  return undefined
}

function asString(v: unknown, fallback = ''): string {
  return typeof v === 'string' ? v : fallback
}

export function parseAcdQueueUpdatedEvent(ev: RawWsLike): AcdQueueStats | null {
  const raw = asRecord(ev.payload) ?? asRecord(ev)
  if (!raw) return null
  const queueId = asOptionalNumber(raw.queue_id)
  if (queueId == null) return null
  return {
    queue_id: queueId,
    queue_name: asString(raw.queue_name) || undefined,
    queue_code: asString(raw.queue_code) || undefined,
    waiting_count: asNumber(raw.waiting_count),
    max_wait_ms: asNumber(raw.max_wait_ms),
    ready_agents: asNumber(raw.ready_agents),
    busy_agents: asNumber(raw.busy_agents),
    wrap_up_agents: asNumber(raw.wrap_up_agents),
    total_offered: asNumber(raw.total_offered),
    answered_count: asNumber(raw.answered_count),
    abandoned_count: asNumber(raw.abandoned_count),
    overflow_count: asNumber(raw.overflow_count),
    service_level_pct: asNumber(raw.service_level_pct),
    abandon_rate_pct: asNumber(raw.abandon_rate_pct),
    avg_speed_of_answer_ms: asNumber(raw.avg_speed_of_answer_ms),
  }
}

export function parseAcdAgentStateEvent(ev: RawWsLike): AcdAgentCapacity | null {
  const raw = asRecord(ev.payload) ?? asRecord(ev)
  if (!raw) return null
  const userId = asOptionalNumber(raw.user_id) ?? asOptionalNumber(ev.agent_user_id)
  if (userId == null) return null
  return {
    id: asOptionalNumber(raw.id),
    tenant_id: asOptionalNumber(raw.tenant_id),
    user_id: userId,
    extension: asString(raw.extension) || ev.agent_ext || '',
    state: asString(raw.state, 'offline'),
    max_voice_slots: asNumber(raw.max_voice_slots, 1),
    active_voice_slots: asNumber(raw.active_voice_slots),
    max_im_slots: asNumber(raw.max_im_slots, 3),
    active_im_slots: asNumber(raw.active_im_slots),
    voice_blocks_im: Boolean(raw.voice_blocks_im),
    state_changed_at: asString(raw.state_changed_at) || undefined,
    last_call_ended_at: asString(raw.last_call_ended_at) || undefined,
    updated_at: asString(raw.updated_at) || undefined,
  }
}

export function parseDialerPacingUpdatedEvent(ev: RawWsLike): DialerPacingStats | null {
  const raw = asRecord(ev.payload) ?? asRecord(ev)
  if (!raw) return null
  const campaignId = asOptionalNumber(raw.campaign_id)
  if (campaignId == null) return null
  return {
    campaign_id: campaignId,
    name: asString(raw.name),
    dial_mode: asString(raw.dial_mode, 'preview'),
    running: Boolean(raw.running),
    acd_queue_id: asNumber(raw.acd_queue_id),
    idle_agents: asNumber(raw.idle_agents),
    active_dials: asNumber(raw.active_dials),
    current_pacing_ratio: asNumber(raw.current_pacing_ratio, 1),
    configured_pacing_ratio: asNumber(raw.configured_pacing_ratio, 1),
    answer_rate_pct: asNumber(raw.answer_rate_pct),
    abandon_rate_pct: asNumber(raw.abandon_rate_pct),
    target_abandon_rate: asNumber(raw.target_abandon_rate, 3),
    throttled: Boolean(raw.throttled),
    in_call_window: raw.in_call_window !== false,
    leads_pending: asNumber(raw.leads_pending),
    leads_completed: asNumber(raw.leads_completed),
  }
}
