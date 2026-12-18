import { useCallback, useEffect, useRef, type Dispatch, type SetStateAction } from 'react'
import { isAxiosError } from 'axios'
import type {
  AgentMentionEvent,
  AuthUrlTarget,
  CallEvent,
  CallEventType,
  ConnectionState,
  ImWireMessage,
  SupervisorMetricsEvent,
} from '@gopherforge/im-sdk-core'
import { useImClient } from '@gopherforge/im-sdk-react'
import type { ImConversation, ImMessage } from '@/api/im'
import request, { getToken } from '@/utils/request'

type TicketResponse = {
  ticket?: string
  transport?: string
  endpoint?: string
  token?: string
}

function resolveEdgeWsUrl(endpoint: string): string {
  const trimmed = endpoint.trim()
  if (/^wss?:\/\//i.test(trimmed)) return trimmed
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
  const path = trimmed.startsWith('/') ? trimmed : `/${trimmed}`
  return `${proto}//${location.host}${path}`
}

/**
 * Request a single-use IM agent WebSocket ticket and negotiate either:
 * - Centrifugo edge cluster (`transport === 'centrifugo'`, L-tier >=1M connections)
 * - Built-in Protocol v2 WebSocket (`/im/ws?v=2&ticket=...`, S/M-tier)
 */
async function resolveImDeskWsUrl(): Promise<AuthUrlTarget> {
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  const base = `${proto}://${location.host}/im/ws`

  const requestTicket = async (
    url: string,
  ): Promise<{ data?: TicketResponse; notFound?: boolean }> => {
    try {
      const res = (await request.post(url, {}, { silent: true })) as TicketResponse | undefined
      return { data: res }
    } catch (err) {
      if (isAxiosError(err) && err.response?.status === 404) {
        return { notFound: true }
      }
      throw err
    }
  }

  const toTarget = (data?: TicketResponse): AuthUrlTarget => {
    if (!data) return null
    if (data.transport === 'centrifugo' && data.endpoint && data.token) {
      return {
        transport: 'centrifugo',
        url: resolveEdgeWsUrl(data.endpoint),
        token: data.token,
        role: 'agent',
      }
    }
    if (data.ticket) {
      return `${base}?v=2&ticket=${encodeURIComponent(data.ticket)}`
    }
    return null
  }

  const primary = await requestTicket('/api/v1/im/ws/ticket')
  const primaryTarget = toTarget(primary.data)
  if (primaryTarget) return primaryTarget
  if (!primary.notFound) return null

  const legacyTicket = await requestTicket('/api/v1/im/agent/ws/ticket')
  const legacyTarget = toTarget(legacyTicket.data)
  if (legacyTarget) return legacyTarget
  if (!legacyTicket.notFound) return null

  const fallbackToken = getToken()
  if (!fallbackToken) return null
  return `${base}?v=2&token=${encodeURIComponent(fallbackToken)}`
}

function mergeConversationList(
  prev: ImConversation[],
  updated: ImConversation,
): { next: ImConversation[]; found: boolean } {
  const idx = prev.findIndex((c) => c.public_id === updated.public_id)
  if (idx === -1) {
    return { next: prev, found: false }
  }
  const merged: ImConversation = { ...prev[idx], ...updated }
  const next = [...prev]
  next[idx] = merged
  next.sort((a, b) => {
    const ta = a.last_message_at || a.created_at || ''
    const tb = b.last_message_at || b.created_at || ''
    return tb.localeCompare(ta)
  })
  return { next, found: true }
}

type UseImDeskSocketParams = {
  active: ImConversation | null
  soundOn: boolean
  refreshList: () => Promise<void>
  markRead: (publicId: string) => Promise<void>
  playDing: () => void
  setList: Dispatch<SetStateAction<ImConversation[]>>
  setActive: Dispatch<SetStateAction<ImConversation | null>>
  setMessages: Dispatch<SetStateAction<ImMessage[]>>
  onBotStream?: (state: { typing: boolean; text: string }) => void
  onVisitorTyping?: (state: { typing: boolean; preview: string }) => void
  onAgentMention?: (ev: AgentMentionEvent) => void
  onSupervisorMetrics?: (ev: SupervisorMetricsEvent) => void
  onCallEvent?: (ev: CallEvent) => void
}

/**
 * 坐席工作台实时通道 Hook（基于 @gopherforge/im-sdk-core + @gopherforge/im-sdk-react）：
 * - 走 Protocol v2 + 一次性票据 + 全抖动退避重连 + 心跳防半开；
 * - 切会话按需 subscribe / unsubscribe，避免触及 64 订阅上限；
 * - 断线重连 / seq 缺口 / server.resync 自动触发 sync(after_seq) 零丢消息补拉；
 * - conversation.updated 与 conversation.read 本地增量合并到会话列表，取消"收事件刷全量列表"。
 */
export function useImDeskSocket({
  active,
  soundOn,
  refreshList,
  markRead,
  playDing,
  setList,
  setActive,
  setMessages,
  onBotStream,
  onVisitorTyping,
  onAgentMention,
  onSupervisorMetrics,
  onCallEvent,
}: UseImDeskSocketParams): {
  connectionState: ConnectionState
  sendTyping: (publicId: string, typing: boolean) => void
  seedActiveMessages: (publicId: string, msgs: ImMessage[], lastSeq?: number) => void
  sendCall: (
    publicId: string,
    event: CallEventType,
    payload: { callId?: string; media?: 'audio' | 'video'; reason?: string },
  ) => void
} {
  const isDemo = import.meta.env.VITE_DEMO === '1'
  const activeRef = useRef<ImConversation | null>(active)
  const soundOnRef = useRef(soundOn)
  const refreshListRef = useRef(refreshList)
  const markReadRef = useRef(markRead)
  const playDingRef = useRef(playDing)
  const onBotStreamRef = useRef(onBotStream)
  const onVisitorTypingRef = useRef(onVisitorTyping)
  const onAgentMentionRef = useRef(onAgentMention)
  const onSupervisorMetricsRef = useRef(onSupervisorMetrics)
  const onCallEventRef = useRef(onCallEvent)
  const queueRefreshTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const visitorTypingTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    activeRef.current = active
  }, [active])

  useEffect(() => {
    soundOnRef.current = soundOn
  }, [soundOn])

  useEffect(() => {
    refreshListRef.current = refreshList
  }, [refreshList])

  useEffect(() => {
    markReadRef.current = markRead
  }, [markRead])

  useEffect(() => {
    playDingRef.current = playDing
  }, [playDing])

  useEffect(() => {
    onBotStreamRef.current = onBotStream
  }, [onBotStream])

  useEffect(() => {
    onVisitorTypingRef.current = onVisitorTyping
  }, [onVisitorTyping])

  useEffect(() => {
    onAgentMentionRef.current = onAgentMention
  }, [onAgentMention])

  useEffect(() => {
    onSupervisorMetricsRef.current = onSupervisorMetrics
  }, [onSupervisorMetrics])

  useEffect(() => {
    onCallEventRef.current = onCallEvent
  }, [onCallEvent])

  const scheduleQueueRefresh = useCallback(() => {
    if (queueRefreshTimerRef.current !== null) return
    queueRefreshTimerRef.current = setTimeout(() => {
      queueRefreshTimerRef.current = null
      void refreshListRef.current()
    }, 1500)
  }, [])

  useEffect(
    () => () => {
      if (queueRefreshTimerRef.current !== null) clearTimeout(queueRefreshTimerRef.current)
      if (visitorTypingTimerRef.current !== null) clearTimeout(visitorTypingTimerRef.current)
    },
    [],
  )

  const { client, state: connectionState } = useImClient({
    enabled: !isDemo,
    resolveUrl: resolveImDeskWsUrl,
    heartbeatMs: 25_000,
    pongTimeoutMs: 15_000,
  })

  // Global desk events: patch conversation list in-place instead of refetching whole list on every event.
  useEffect(() => {
    if (!client) return

    const offUpdated = client.on('conversation.updated', (raw) => {
      const updated = raw as unknown as ImConversation
      if (!updated?.public_id) return
      let needListRefresh = false
      setList((prev) => {
        const { next, found } = mergeConversationList(prev, updated)
        if (!found) needListRefresh = true
        return next
      })
      if (needListRefresh) {
        scheduleQueueRefresh()
      }
      const cur = activeRef.current
      if (cur && cur.public_id === updated.public_id) {
        setActive((prev) => (prev ? { ...prev, ...updated } : updated))
      }
    })

    const offRead = client.on('conversation.read', ({ conv, reader, seq }) => {
      setList((prev) =>
        prev.map((item) => {
          if (item.public_id !== conv) return item
          if (reader === 'visitor') {
            return { ...item, visitor_last_read_seq: Math.max(item.visitor_last_read_seq || 0, seq) }
          }
          return {
            ...item,
            agent_last_read_seq: Math.max(item.agent_last_read_seq || 0, seq),
            unread_count: 0,
          }
        }),
      )
      const cur = activeRef.current
      if (cur && cur.public_id === conv) {
        setActive((prev) =>
          prev
            ? reader === 'visitor'
              ? { ...prev, visitor_last_read_seq: Math.max(prev.visitor_last_read_seq || 0, seq) }
              : { ...prev, agent_last_read_seq: Math.max(prev.agent_last_read_seq || 0, seq) }
            : prev,
        )
      }
    })

    const offQueue = client.on('queue.updated', () => {
      scheduleQueueRefresh()
    })

    const offFrame = client.on('frame', (frame) => {
      if (frame.type !== 'message.new') return
      const m = frame.data.message as ImMessage | undefined
      const convPid = frame.conv || (frame.data.conversation_public_id as string | undefined)
      const cur = activeRef.current
      if (m?.sender_type === 'visitor' && (!cur || cur.public_id !== convPid)) {
        if (soundOnRef.current) playDingRef.current()
        if (convPid) {
          setList((prev) =>
            prev.map((item) =>
              item.public_id === convPid
                ? { ...item, unread_count: (item.unread_count || 0) + 1 }
                : item,
            ),
          )
        }
      }
    })

    const offState = client.on('state', (st) => {
      if (st === 'connected') {
        scheduleQueueRefresh()
      }
    })

    const offMention = client.on('agent.mention', (ev) => {
      onAgentMentionRef.current?.(ev)
      if (soundOnRef.current) playDingRef.current()
    })

    const offSupMetrics = client.on('supervisor.metrics', (ev) => {
      onSupervisorMetricsRef.current?.(ev)
    })

    const offCall = client.on('call', (ev) => {
      onCallEventRef.current?.(ev)
    })

    return () => {
      offUpdated()
      offRead()
      offQueue()
      offFrame()
      offState()
      offMention()
      offSupMetrics()
      offCall()
    }
  }, [client, scheduleQueueRefresh, setActive, setList])

  // Active conversation subscription + gap-free seq sync + typing/bot stream
  const activePublicId = active?.public_id ?? null
  useEffect(() => {
    onBotStreamRef.current?.({ typing: false, text: '' })
    onVisitorTypingRef.current?.({ typing: false, preview: '' })
    if (!client || !activePublicId) return

    const handle = client.conversation(activePublicId)
    const offs = [
      handle.on('messages', (list) => {
        setMessages(list as unknown as ImMessage[])
      }),
      handle.on('message', (m) => {
        if (m.sender_type === 'bot') {
          onBotStreamRef.current?.({ typing: false, text: '' })
        }
        if (m.sender_type === 'visitor') {
          onVisitorTypingRef.current?.({ typing: false, preview: '' })
        }
        if (m.sender_type !== 'agent') {
          handle.ackDelivered(m.seq)
          void markReadRef.current(activePublicId)
          if (soundOnRef.current) playDingRef.current()
        }
      }),
      handle.on('delivered', (dc) => {
        setActive((prev) =>
          prev && prev.public_id === activePublicId
            ? {
                ...prev,
                agent_last_delivered_seq: Math.max(
                  prev.agent_last_delivered_seq || 0,
                  dc.agentLastDeliveredSeq,
                ),
                visitor_last_delivered_seq: Math.max(
                  prev.visitor_last_delivered_seq || 0,
                  dc.visitorLastDeliveredSeq,
                ),
              }
            : prev,
        )
      }),
      handle.on('botStream', (st) => {
        onBotStreamRef.current?.({ typing: st.typing, text: st.text })
      }),
      handle.on('typing', (st) => {
        if (st.sender !== 'visitor') return
        onVisitorTypingRef.current?.({ typing: st.typing, preview: st.preview })
        if (visitorTypingTimerRef.current !== null) {
          clearTimeout(visitorTypingTimerRef.current)
          visitorTypingTimerRef.current = null
        }
        if (st.typing) {
          visitorTypingTimerRef.current = setTimeout(() => {
            visitorTypingTimerRef.current = null
            onVisitorTypingRef.current?.({ typing: false, preview: '' })
          }, 5000)
        }
      }),
    ]

    handle.subscribe()
    return () => {
      for (const off of offs) off()
      handle.unsubscribe()
    }
  }, [client, activePublicId, setActive, setMessages])

  const sendTyping = useCallback(
    (publicId: string, typing: boolean) => {
      if (!client || !publicId) return
      client.conversation(publicId).typing(typing)
    },
    [client],
  )

  const seedActiveMessages = useCallback(
    (publicId: string, msgs: ImMessage[], lastSeq?: number) => {
      if (!client || !publicId) return
      client.conversation(publicId).seedMessages(msgs as unknown as ImWireMessage[], lastSeq)
    },
    [client],
  )

  const sendCall = useCallback(
    (
      publicId: string,
      event: CallEventType,
      payload: { callId?: string; media?: 'audio' | 'video'; reason?: string },
    ) => {
      if (!client || !publicId) return
      client.conversation(publicId).sendCall(event, payload)
    },
    [client],
  )

  return { connectionState, sendTyping, seedActiveMessages, sendCall }
}
