// cc-service 实时话务事件通道（坐席浏览器弹屏底座）。
//
// 单例连接 /api/v1/cc/ws：先经 POST /api/v1/cc/ws/ticket 换取 60 秒一次性握手票据
// 再建立 WebSocket（不把长期 Access JWT 拼入 URL Query，兼容 HttpOnly Cookie 会话），
// 把话务事件 call.ringing/answered/hangup 广播给订阅者。多处订阅共享同一条连接（引用计数）。
import { createCcWsTicket } from '@/api/cc'
import type {
  CcVoicebotSession,
  CcVoicebotToolCall,
  CcVoicebotTurn,
  LiveAlert,
  LiveAssistSuggestion,
  LiveTranscriptSegment,
} from '@/api/cc'

export type CcWsEventType =
  | 'call.ringing'
  | 'call.answered'
  | 'call.hangup'
  | 'call.bridged'
  | 'call.unbridged'
  | 'call.hold'
  | 'call.unhold'
  | 'call.dtmf'
  | 'recording.paused'
  | 'recording.resumed'
  | 'agent.registered'
  | 'agent.unregistered'
  | 'queue.event'
  | 'fs.restarted'
  | 'call.transcript'
  | 'call.assist'
  | 'call.alert'
  | 'call.alert.acked'
  | 'call.amd'
  | 'voice.stream.started'
  | 'voice.stream.stopped'
  | 'acd.queue.updated'
  | 'acd.call.assigned'
  | 'acd.agent.state'
  | 'dialer.pacing.updated'
  | 'voicebot.turn'
  | 'voicebot.tool_call'
  | 'voicebot.barge_in'
  | 'voicebot.handoff'

export const CC_WS_EVENT_TYPES = new Set<string>([
  'call.ringing',
  'call.answered',
  'call.hangup',
  'call.bridged',
  'call.unbridged',
  'call.hold',
  'call.unhold',
  'call.dtmf',
  'recording.paused',
  'recording.resumed',
  'agent.registered',
  'agent.unregistered',
  'queue.event',
  'fs.restarted',
  'call.transcript',
  'call.assist',
  'call.alert',
  'call.alert.acked',
  'call.amd',
  'voice.stream.started',
  'voice.stream.stopped',
  'acd.queue.updated',
  'acd.call.assigned',
  'acd.agent.state',
  'dialer.pacing.updated',
  'voicebot.turn',
  'voicebot.tool_call',
  'voicebot.barge_in',
  'voicebot.handoff',
])

export interface CcCallEvent {
  type: CcWsEventType
  call_id: string
  direction: string
  caller: string
  callee: string
  agent_ext?: string
  agent_user_id?: number
  queue?: string
  caller_name?: string
  bill_sec?: number
  recording_paused?: boolean
  digit?: string
  mos?: number
  gateway_name?: string
  payload?: Record<string, unknown>
  id?: number
  seq?: number
  speaker?: string
  text?: string
  is_final?: boolean
  confidence?: number
  started_ms?: number
  ended_ms?: number
  query?: string
  kind?: string
  severity?: string
  rule_name?: string
  matched_text?: string
  acknowledged?: boolean
  hangup_triggered?: boolean
  mode?: string
  created_at?: string
  segment?: LiveTranscriptSegment
  suggestions?: LiveAssistSuggestion[]
  alert?: LiveAlert
  alert_id?: number
  acknowledged_by?: number
  amd_result?: string
  amd_latency_ms?: number
  streaming?: boolean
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
  ts: number
}

type Handler = (ev: CcCallEvent) => void

const MAX_RETRIES = 8
// 重连退避：2s / 4s / 8s / 16s / 30s（封顶）
const backoff = (attempt: number) => Math.min(2000 * 2 ** attempt, 30000)
const PING_INTERVAL = 25000

let ws: WebSocket | null = null
let connecting = false
let retries = 0
let reconnectTimer: ReturnType<typeof setTimeout> | null = null
let pingTimer: ReturnType<typeof setInterval> | null = null
let recoveryAttached = false
const handlers = new Set<Handler>()

function clearReconnectTimer() {
  if (reconnectTimer) {
    clearTimeout(reconnectTimer)
    reconnectTimer = null
  }
}

function clearPingTimer() {
  if (pingTimer) {
    clearInterval(pingTimer)
    pingTimer = null
  }
}

function clearTimers() {
  clearReconnectTimer()
  clearPingTimer()
}

function recoverIfNeeded() {
  if (handlers.size === 0 || connecting) return
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) return
  retries = 0
  clearReconnectTimer()
  void connect()
}

function handleVisibilityChange() {
  if (typeof document !== 'undefined' && document.visibilityState === 'visible') {
    recoverIfNeeded()
  }
}

function handleOnline() {
  recoverIfNeeded()
}

function attachRecoveryListeners() {
  if (recoveryAttached || typeof window === 'undefined') return
  recoveryAttached = true
  if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
    document.addEventListener('visibilitychange', handleVisibilityChange)
  }
  window.addEventListener('online', handleOnline)
}

function detachRecoveryListeners() {
  if (!recoveryAttached || typeof window === 'undefined') return
  recoveryAttached = false
  if (typeof document !== 'undefined' && typeof document.removeEventListener === 'function') {
    document.removeEventListener('visibilitychange', handleVisibilityChange)
  }
  window.removeEventListener('online', handleOnline)
}

function scheduleReconnect() {
  if (handlers.size === 0 || retries >= MAX_RETRIES) return
  if (reconnectTimer) return
  const delay = backoff(retries)
  retries += 1
  reconnectTimer = setTimeout(() => {
    reconnectTimer = null
    void connect()
  }, delay)
}

async function connect() {
  const isDemo = (import.meta as { env?: { VITE_DEMO?: string } }).env?.VITE_DEMO === '1'
  if (isDemo || handlers.size === 0 || connecting) return
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) return
  connecting = true
  let ticket = ''
  try {
    const res = await createCcWsTicket()
    ticket = res?.ticket || ''
  } catch {
    connecting = false
    scheduleReconnect()
    return
  }
  connecting = false
  if (!ticket || handlers.size === 0) return
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) return
  const proto = window.location.protocol === 'https:' ? 'wss' : 'ws'
  const sock = new WebSocket(
    `${proto}://${window.location.host}/api/v1/cc/ws?ticket=${encodeURIComponent(ticket)}`,
  )
  ws = sock

  sock.onopen = () => {
    if (ws !== sock) {
      try {
        sock.close()
      } catch {
        /* ignore */
      }
      return
    }
    retries = 0
    clearPingTimer()
    // 应用层心跳：给一些反代（Traefik 默认放行 WS，但空闲连接仍可能被中间设备回收）兜底
    pingTimer = setInterval(() => {
      if (ws === sock && sock.readyState === WebSocket.OPEN) {
        try {
          sock.send(JSON.stringify({ type: 'ping' }))
        } catch {
          /* ignore */
        }
      }
    }, PING_INTERVAL)
  }

  sock.onmessage = (event) => {
    if (ws !== sock) return
    let msg: Partial<CcCallEvent> | null = null
    try {
      msg = JSON.parse(event.data)
    } catch {
      return
    }
    if (!msg || typeof msg.type !== 'string') return
    if (CC_WS_EVENT_TYPES.has(msg.type)) {
      const ev = msg as CcCallEvent
      handlers.forEach((h) => {
        try {
          h(ev)
        } catch {
          /* 订阅者异常不影响其他订阅者 */
        }
      })
    }
  }

  sock.onclose = () => {
    if (ws !== sock) return
    ws = null
    clearPingTimer()
    scheduleReconnect()
  }

  sock.onerror = () => {
    if (ws !== sock) return
    // onclose 会紧随其后触发重连，这里不重复安排
    try {
      sock.close()
    } catch {
      /* ignore */
    }
  }
}

// subscribeCcEvents 注册一个话务事件回调，返回取消订阅函数。第一个订阅者建立连接，
// 最后一个取消订阅时断开连接（引用计数）。
export function subscribeCcEvents(cb: Handler): () => void {
  handlers.add(cb)
  attachRecoveryListeners()
  void connect()
  return () => {
    handlers.delete(cb)
    if (handlers.size === 0) {
      detachRecoveryListeners()
      clearTimers()
      retries = 0
      if (ws) {
        const sock = ws
        ws = null
        try {
          sock.close()
        } catch {
          /* ignore */
        }
      }
    }
  }
}
