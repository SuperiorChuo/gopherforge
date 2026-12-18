import request from '@/utils/request'

// ---- Phase 1：实时 AI 语音流 / 双轨转写 / 实时知识库推荐 / 实时合规告警 / 流式 AMD ----

export type LiveTranscriptSegment = {
  id?: number
  call_id: string
  seq: number
  speaker: 'customer' | 'agent' | 'unknown'
  text: string
  is_final: boolean
  confidence?: number
  started_ms?: number
  ended_ms?: number
  created_at?: string
}

export type LiveAlert = {
  id: number
  call_id: string
  kind: 'compliance' | 'sentiment' | 'amd'
  severity: 'info' | 'warn' | 'critical'
  rule_name: string
  matched_text: string
  speaker?: string
  acknowledged: boolean
  acknowledged_by?: number
  created_at: string
}

export type LiveAssistSuggestion = {
  document_id: number
  title: string
  content: string
  score: number
}

export type VoiceStreamStartPayload = {
  mix_type?: string
  sample_rate?: number | string
}

export type VoiceStreamStateResult = {
  call_id: string
  streaming: boolean
}

export type CallLiveTranscriptResult = {
  call_id: string
  streaming: boolean
  amd_result?: string
  amd_latency_ms?: number
  segments: LiveTranscriptSegment[]
  alerts: LiveAlert[]
  suggestions?: LiveAssistSuggestion[]
}

export type LiveAlertListParams = {
  call_id?: string
  acknowledged?: boolean
  page?: number
  page_size?: number
}

export type LiveAlertListResult = {
  list: LiveAlert[]
  total: number
  page: number
  page_size: number
}

export type AckLiveAlertResult = {
  id: number
  acknowledged: boolean
  acknowledged_by?: number
}

export function startVoiceStream(uuid: string, payload?: VoiceStreamStartPayload) {
  return request.post(
    `/api/v1/cc/calls/${encodeURIComponent(uuid)}/voice-stream/start`,
    payload ?? {},
  ) as Promise<VoiceStreamStateResult>
}

export function stopVoiceStream(uuid: string) {
  return request.post(
    `/api/v1/cc/calls/${encodeURIComponent(uuid)}/voice-stream/stop`,
    {},
  ) as Promise<VoiceStreamStateResult>
}

export function getCallLiveTranscript(uuid: string, options?: { silent?: boolean }) {
  return request.get(
    `/api/v1/cc/calls/${encodeURIComponent(uuid)}/live-transcript`,
    options,
  ) as Promise<CallLiveTranscriptResult>
}

export function listLiveAlerts(params?: LiveAlertListParams, options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/live-alerts', {
    params,
    ...options,
  }) as Promise<LiveAlertListResult>
}

export function ackLiveAlert(id: number) {
  return request.post(`/api/v1/cc/live-alerts/${id}/ack`, {}) as Promise<AckLiveAlertResult>
}

// ---- Phase 1 WS 事件载荷标准化解析器（兼容 hub.Event.payload 嵌套与顶层扁平字段）----

type RawWsLike = {
  call_id?: string
  payload?: Record<string, unknown>
  segment?: LiveTranscriptSegment
  suggestions?: LiveAssistSuggestion[]
  alert?: LiveAlert
  alert_id?: number
  acknowledged_by?: number
  amd_result?: string
  amd_latency_ms?: number
  streaming?: boolean
  ts?: number
}

function asRecord(v: unknown): Record<string, unknown> | null {
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null
}

function asString(v: unknown): string {
  return typeof v === 'string' ? v : ''
}

function asNumber(v: unknown): number | undefined {
  if (typeof v === 'number' && Number.isFinite(v)) return v
  if (typeof v === 'string' && v.trim() !== '') {
    const n = Number(v)
    if (Number.isFinite(n)) return n
  }
  return undefined
}

export function resolveEventCallId(ev: RawWsLike): string {
  if (ev.call_id) return ev.call_id
  const p = asRecord(ev.payload)
  if (!p) return ''
  return asString(p.call_id)
    || asString(asRecord(p.segment)?.call_id)
    || asString(asRecord(p.alert)?.call_id)
}

export function parseLiveTranscriptEvent(ev: RawWsLike): LiveTranscriptSegment | null {
  const p = asRecord(ev.payload)
  const raw = asRecord(ev.segment) ?? asRecord(p?.segment) ?? p ?? asRecord(ev)
  if (!raw) return null
  const text = asString(raw.text).trim()
  if (!text) return null
  const speakerRaw = asString(raw.speaker).toLowerCase()
  const speaker: LiveTranscriptSegment['speaker'] =
    speakerRaw === 'customer' || speakerRaw === 'agent' ? speakerRaw : 'unknown'
  const callId = asString(raw.call_id) || ev.call_id || ''
  const seq = asNumber(raw.seq) ?? asNumber(raw.id) ?? (ev.ts ?? 0)
  return {
    id: asNumber(raw.id),
    call_id: callId,
    seq,
    speaker,
    text,
    is_final: typeof raw.is_final === 'boolean' ? raw.is_final : true,
    confidence: asNumber(raw.confidence),
    started_ms: asNumber(raw.started_ms),
    ended_ms: asNumber(raw.ended_ms),
    created_at: asString(raw.created_at) || undefined,
  }
}

export function parseLiveAssistEvent(ev: RawWsLike): LiveAssistSuggestion[] {
  const p = asRecord(ev.payload)
  const rawList = Array.isArray(ev.suggestions)
    ? ev.suggestions
    : Array.isArray(p?.suggestions)
      ? p.suggestions
      : Array.isArray(p?.items)
        ? p.items
        : p && asString(p.title)
          ? [p]
          : []
  const out: LiveAssistSuggestion[] = []
  for (const item of rawList) {
    const rec = asRecord(item)
    if (!rec) continue
    const title = asString(rec.title).trim()
    const content = asString(rec.content).trim()
    if (!title && !content) continue
    out.push({
      document_id: asNumber(rec.document_id) ?? asNumber(rec.id) ?? out.length + 1,
      title: title || content.slice(0, 32),
      content: content || title,
      score: asNumber(rec.score) ?? 0,
    })
  }
  return out
}

export function parseLiveAlertEvent(ev: RawWsLike): LiveAlert | null {
  const p = asRecord(ev.payload)
  const raw = asRecord(ev.alert) ?? asRecord(p?.alert) ?? p ?? asRecord(ev)
  if (!raw) return null
  const id = asNumber(raw.id) ?? asNumber(raw.alert_id)
  const ruleName = asString(raw.rule_name).trim()
  const matchedText = asString(raw.matched_text).trim()
  if (id == null && !ruleName && !matchedText) return null
  const kindRaw = asString(raw.kind).toLowerCase()
  const kind: LiveAlert['kind'] =
    kindRaw === 'sentiment' || kindRaw === 'amd' ? kindRaw : 'compliance'
  const sevRaw = asString(raw.severity).toLowerCase()
  const severity: LiveAlert['severity'] =
    sevRaw === 'critical' || sevRaw === 'warn' ? sevRaw : 'info'
  return {
    id: id ?? (ev.ts ?? Date.now()),
    call_id: asString(raw.call_id) || ev.call_id || '',
    kind,
    severity,
    rule_name: ruleName || kind,
    matched_text: matchedText,
    speaker: asString(raw.speaker) || undefined,
    acknowledged: Boolean(raw.acknowledged),
    acknowledged_by: asNumber(raw.acknowledged_by),
    created_at: asString(raw.created_at) || new Date(ev.ts || Date.now()).toISOString(),
  }
}

export function parseLiveAlertAckEvent(ev: RawWsLike): { id: number; acknowledged_by?: number } | null {
  const p = asRecord(ev.payload)
  const top = asRecord(ev)
  const id = asNumber(ev.alert_id) ?? asNumber(p?.id) ?? asNumber(p?.alert_id) ?? asNumber(top?.id)
  if (id == null) return null
  return {
    id,
    acknowledged_by: asNumber(ev.acknowledged_by) ?? asNumber(p?.acknowledged_by),
  }
}

export function parseLiveAmdEvent(ev: RawWsLike): { amd_result: string; amd_latency_ms?: number } | null {
  const p = asRecord(ev.payload)
  const amdResult = asString(ev.amd_result)
    || asString(p?.amd_result)
    || asString(p?.result)
    || asString(p?.label)
  if (!amdResult) return null
  return {
    amd_result: amdResult,
    amd_latency_ms: asNumber(ev.amd_latency_ms) ?? asNumber(p?.amd_latency_ms) ?? asNumber(p?.latency_ms),
  }
}

