import request from '@/utils/request'

// ---- Phase 4：AI 语音机器人配置、会话流转、工具调用与无缝转人工交接 ----

export type CcVoicebotAsrProvider = 'chunked_http' | 'funasr' | 'openai_realtime' | string

export interface CcVoicebot {
  id: number
  tenant_id: number
  code: string
  name: string
  agent_id: number
  model_id: number
  collection_id: number
  system_prompt: string
  greeting: string
  voice_name: string
  tts_model: string
  asr_provider: CcVoicebotAsrProvider
  enable_tools: boolean
  max_turns: number
  silence_timeout_ms: number
  barge_in_enabled: boolean
  handoff_queue_id: number
  handoff_keywords: string
  auto_create_ticket: boolean
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface CcVoicebotSavePayload {
  code?: string
  name: string
  agent_id?: number
  model_id?: number
  collection_id?: number
  system_prompt?: string
  greeting?: string
  voice_name?: string
  tts_model?: string
  asr_provider?: CcVoicebotAsrProvider
  enable_tools?: boolean
  max_turns?: number
  silence_timeout_ms?: number
  barge_in_enabled?: boolean
  handoff_queue_id?: number
  handoff_keywords?: string
  auto_create_ticket?: boolean
  enabled?: boolean
}

export interface CcVoicebotToolCall {
  name: string
  arguments?: string
  result?: string
  status?: string
  duration_ms?: number
}

export interface CcVoicebotTurn {
  role: 'user' | 'assistant' | string
  text: string
  timestamp?: string
  barge_in?: boolean
}

export type CcVoicebotSessionStatus = 'active' | 'completed' | 'handed_off' | 'failed' | string

export interface CcVoicebotSession {
  id: number
  tenant_id: number
  call_id: string
  bot_id: number
  bot_name: string
  agent_id: number
  caller_number: string
  status: CcVoicebotSessionStatus
  turn_count: number
  barge_in_count: number
  tool_calls: CcVoicebotToolCall[]
  turns: CcVoicebotTurn[]
  summary: string
  handoff_reason: string
  handoff_queue_id: number
  ticket_id: number
  started_at: string
  ended_at?: string | null
  created_at: string
  updated_at: string
}

export interface CcVoicebotHandoffPayload {
  reason?: string
  queue_id?: number
}

export interface CcVoicebotHandoffResult {
  session: CcVoicebotSession
  ticket_id?: number
  queue_id?: number
  enqueued?: boolean
}

export interface CcVoicebotTurnResult {
  session: CcVoicebotSession
  reply?: string
  tool_calls?: CcVoicebotToolCall[]
  handed_off?: boolean
}

export interface CcVoicebotSessionListParams {
  bot_id?: number
  status?: string
  call_id?: string
  page?: number
  page_size?: number
}

export interface CcVoicebotSessionListResult {
  items: CcVoicebotSession[]
  total: number
  page: number
  page_size: number
}

// ---- AI 语音机器人配置 CRUD ----

export function listVoicebots(options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/voicebots', options) as Promise<{ items: CcVoicebot[] }>
}

export function createVoicebot(data: CcVoicebotSavePayload) {
  return request.post('/api/v1/cc/voicebots', data) as Promise<{ voicebot: CcVoicebot }>
}

export function updateVoicebot(id: number, data: Partial<CcVoicebotSavePayload>) {
  return request.put(`/api/v1/cc/voicebots/${id}`, data) as Promise<{ voicebot: CcVoicebot }>
}

export function deleteVoicebot(id: number) {
  return request.delete(`/api/v1/cc/voicebots/${id}`) as Promise<{ deleted: boolean }>
}

// ---- 通话中机器人运行时控制与模拟对话 ----

export function startCallVoicebot(callUuid: string, botId: number, callerNumber?: string) {
  return request.post(`/api/v1/cc/calls/${encodeURIComponent(callUuid)}/voicebot/start`, {
    bot_id: botId,
    ...(callerNumber ? { caller_number: callerNumber } : {}),
  }) as Promise<{ session: CcVoicebotSession }>
}

export function stopCallVoicebot(callUuid: string, reason?: string) {
  return request.post(
    `/api/v1/cc/calls/${encodeURIComponent(callUuid)}/voicebot/stop`,
    reason ? { reason } : {},
  ) as Promise<{ session: CcVoicebotSession | null }>
}

export function handoffCallVoicebot(callUuid: string, data?: CcVoicebotHandoffPayload) {
  return request.post(
    `/api/v1/cc/calls/${encodeURIComponent(callUuid)}/voicebot/handoff`,
    data ?? {},
  ) as Promise<CcVoicebotHandoffResult>
}

export function sendCallVoicebotTurn(callUuid: string, text: string) {
  return request.post(
    `/api/v1/cc/calls/${encodeURIComponent(callUuid)}/voicebot/turn`,
    { text },
  ) as Promise<CcVoicebotTurnResult>
}

export function getCallVoicebotSession(callUuid: string, options?: { silent?: boolean }) {
  return request.get(
    `/api/v1/cc/calls/${encodeURIComponent(callUuid)}/voicebot/session`,
    options,
  ) as Promise<{ session: CcVoicebotSession | null }>
}

// ---- 机器人会话历史与工具调用审计 ----

export function listVoicebotSessions(
  params?: CcVoicebotSessionListParams,
  options?: { silent?: boolean },
) {
  return request.get('/api/v1/cc/voicebot/sessions', {
    params,
    ...options,
  }) as Promise<CcVoicebotSessionListResult>
}

export function getVoicebotSession(id: number, options?: { silent?: boolean }) {
  return request.get(`/api/v1/cc/voicebot/sessions/${id}`, options) as Promise<{
    session: CcVoicebotSession
  }>
}

// ---- Phase 4 WS 事件标准化解析器 ----

type RawVoicebotWsLike = {
  call_id?: string
  caller?: string
  payload?: Record<string, unknown>
  bot_id?: number
  bot_name?: string
  summary?: string
  handoff_reason?: string
  handoff_queue_id?: number
  queue_id?: number
  ticket_id?: number
  turn_count?: number
  barge_in_count?: number
  tool_calls?: CcVoicebotToolCall[]
  turns?: CcVoicebotTurn[]
  voicebot_session?: CcVoicebotSession
  voicebot_turn?: CcVoicebotTurn
  voicebot_tool_call?: CcVoicebotToolCall
  ts?: number
}

function asRecord(v: unknown): Record<string, unknown> | null {
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null
}

function asString(v: unknown, fallback = ''): string {
  return typeof v === 'string' ? v : fallback
}

function asNumber(v: unknown, fallback = 0): number {
  if (typeof v === 'number' && Number.isFinite(v)) return v
  if (typeof v === 'string' && v.trim() !== '') {
    const n = Number(v)
    if (Number.isFinite(n)) return n
  }
  return fallback
}

function parseToolCallsList(raw: unknown): CcVoicebotToolCall[] {
  if (!Array.isArray(raw)) return []
  const out: CcVoicebotToolCall[] = []
  for (const item of raw) {
    const rec = asRecord(item)
    if (!rec) continue
    const name = asString(rec.name).trim()
    if (!name) continue
    out.push({
      name,
      arguments: typeof rec.arguments === 'string' ? rec.arguments : undefined,
      result: typeof rec.result === 'string' ? rec.result : undefined,
      status: typeof rec.status === 'string' ? rec.status : undefined,
      duration_ms: typeof rec.duration_ms === 'number' ? rec.duration_ms : undefined,
    })
  }
  return out
}

function parseTurnsList(raw: unknown): CcVoicebotTurn[] {
  if (!Array.isArray(raw)) return []
  const out: CcVoicebotTurn[] = []
  for (const item of raw) {
    const rec = asRecord(item)
    if (!rec) continue
    const text = asString(rec.text).trim()
    if (!text) continue
    out.push({
      role: asString(rec.role, 'user'),
      text,
      timestamp: typeof rec.timestamp === 'string' ? rec.timestamp : undefined,
      barge_in: Boolean(rec.barge_in),
    })
  }
  return out
}

export function parseVoicebotHandoffEvent(ev: RawVoicebotWsLike): CcVoicebotSession | null {
  const p = asRecord(ev.payload)
  const raw = asRecord(ev.voicebot_session) ?? asRecord(p?.session) ?? p ?? asRecord(ev)
  if (!raw) return null
  const callId = asString(raw.call_id) || asString(ev.call_id)
  const botName = asString(raw.bot_name) || asString(ev.bot_name)
  const summary = asString(raw.summary) || asString(ev.summary)
  const handoffReason = asString(raw.handoff_reason) || asString(raw.reason) || asString(ev.handoff_reason)
  if (!callId && !botName && !summary && !handoffReason) return null

  const nowIso = new Date(ev.ts && ev.ts > 1e11 ? ev.ts : (ev.ts ? ev.ts * 1000 : Date.now())).toISOString()
  const toolCalls = parseToolCallsList(raw.tool_calls ?? ev.tool_calls)
  const turns = parseTurnsList(raw.turns ?? ev.turns)
  return {
    id: asNumber(raw.id),
    tenant_id: asNumber(raw.tenant_id),
    call_id: callId,
    bot_id: asNumber(raw.bot_id, ev.bot_id ?? 0),
    bot_name: botName,
    agent_id: asNumber(raw.agent_id),
    caller_number: asString(raw.caller_number) || asString(ev.caller),
    status: asString(raw.status, 'handed_off'),
    turn_count: asNumber(raw.turn_count, ev.turn_count ?? Math.ceil(turns.length / 2)),
    barge_in_count: asNumber(raw.barge_in_count, ev.barge_in_count ?? 0),
    tool_calls: toolCalls,
    turns,
    summary,
    handoff_reason: handoffReason,
    handoff_queue_id: asNumber(raw.handoff_queue_id, asNumber(raw.queue_id, ev.handoff_queue_id ?? ev.queue_id ?? 0)),
    ticket_id: asNumber(raw.ticket_id, ev.ticket_id ?? 0),
    started_at: asString(raw.started_at, nowIso),
    ended_at: typeof raw.ended_at === 'string' ? raw.ended_at : nowIso,
    created_at: asString(raw.created_at, nowIso),
    updated_at: asString(raw.updated_at, nowIso),
  }
}

export function parseVoicebotTurnEvent(ev: RawVoicebotWsLike): {
  call_id: string
  turn?: CcVoicebotTurn
  turn_count?: number
} | null {
  const p = asRecord(ev.payload)
  const callId = asString(p?.call_id) || asString(ev.call_id)
  if (!callId) return null
  const turnRaw = asRecord(ev.voicebot_turn) ?? asRecord(p?.turn) ?? p
  const text = asString(turnRaw?.text) || asString(turnRaw?.reply)
  const turn: CcVoicebotTurn | undefined = text
    ? {
        role: asString(turnRaw?.role, 'assistant'),
        text,
        timestamp: typeof turnRaw?.timestamp === 'string' ? turnRaw.timestamp : undefined,
        barge_in: Boolean(turnRaw?.barge_in),
      }
    : undefined
  const turnCount = p?.turn_count !== undefined
    ? asNumber(p.turn_count)
    : ev.turn_count !== undefined
      ? ev.turn_count
      : undefined
  return { call_id: callId, turn, turn_count: turnCount }
}

export function parseVoicebotToolCallEvent(ev: RawVoicebotWsLike): {
  call_id: string
  tool_call: CcVoicebotToolCall
} | null {
  const p = asRecord(ev.payload)
  const callId = asString(p?.call_id) || asString(ev.call_id)
  const raw = asRecord(ev.voicebot_tool_call) ?? asRecord(p?.tool_call) ?? p
  const name = asString(raw?.name)
  if (!callId || !name) return null
  return {
    call_id: callId,
    tool_call: {
      name,
      arguments: typeof raw?.arguments === 'string' ? raw.arguments : undefined,
      result: typeof raw?.result === 'string' ? raw.result : undefined,
      status: typeof raw?.status === 'string' ? raw.status : undefined,
      duration_ms: typeof raw?.duration_ms === 'number' ? raw.duration_ms : undefined,
    },
  }
}

export function parseVoicebotBargeInEvent(ev: RawVoicebotWsLike): {
  call_id: string
  barge_in_count?: number
} | null {
  const p = asRecord(ev.payload)
  const callId = asString(p?.call_id) || asString(ev.call_id)
  if (!callId) return null
  const count = p?.barge_in_count !== undefined
    ? asNumber(p.barge_in_count)
    : ev.barge_in_count
  return { call_id: callId, barge_in_count: count }
}
