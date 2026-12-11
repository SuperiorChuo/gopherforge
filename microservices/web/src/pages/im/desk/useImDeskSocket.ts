import { useCallback, useEffect, useRef, type Dispatch, type SetStateAction } from 'react'
import { createImWsTicket, type ImConversation, type ImMessage } from '@/api/im'

type UseImDeskSocketParams = {
  active: ImConversation | null
  soundOn: boolean
  refreshList: () => Promise<void>
  markRead: (publicId: string) => Promise<void>
  playDing: () => void
  setActive: Dispatch<SetStateAction<ImConversation | null>>
  setMessages: Dispatch<SetStateAction<ImMessage[]>>
  onBotStream?: (state: { typing: boolean; text: string }) => void
  onVisitorTyping?: (state: { typing: boolean; preview: string }) => void
}

/**
 * 坐席工作台单连接 WebSocket Hook：
 * - 切会话仅在同一连接上补发 conversation.subscribe，不重建连接；
 * - 事件密集时将列表刷新合并为 1.5s 节流尾部执行；
 * - 支持 bot.typing / message.delta 实时流式预览、typing 输入态与 message.feedback；
 * - active / soundOn / refreshList 经 ref 读取，避免连接因 UI 状态反复重连。
 */
export function useImDeskSocket({
  active,
  soundOn,
  refreshList,
  markRead,
  playDing,
  setActive,
  setMessages,
  onBotStream,
  onVisitorTyping,
}: UseImDeskSocketParams) {
  const activeRef = useRef<ImConversation | null>(active)
  const soundOnRef = useRef(soundOn)
  const refreshListRef = useRef(refreshList)
  const onBotStreamRef = useRef(onBotStream)
  const onVisitorTypingRef = useRef(onVisitorTyping)
  const wsRef = useRef<WebSocket | null>(null)
  const refreshTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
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
    onBotStreamRef.current = onBotStream
  }, [onBotStream])

  useEffect(() => {
    onVisitorTypingRef.current = onVisitorTyping
  }, [onVisitorTyping])

  const throttledRefreshList = useCallback(() => {
    if (refreshTimerRef.current !== null) return
    refreshTimerRef.current = setTimeout(() => {
      refreshTimerRef.current = null
      void refreshListRef.current()
    }, 1500)
  }, [])

  useEffect(
    () => () => {
      if (refreshTimerRef.current !== null) clearTimeout(refreshTimerRef.current)
      if (visitorTypingTimerRef.current !== null) clearTimeout(visitorTypingTimerRef.current)
    },
    [],
  )

  useEffect(() => {
    if (import.meta.env.VITE_DEMO === '1') return
    let cancelled = false
    let ws: WebSocket | null = null
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null
    let pingTimer: ReturnType<typeof setInterval> | null = null
    let attempt = 0

    const clearTimers = () => {
      if (reconnectTimer !== null) {
        clearTimeout(reconnectTimer)
        reconnectTimer = null
      }
      if (pingTimer !== null) {
        clearInterval(pingTimer)
        pingTimer = null
      }
    }

    const scheduleReconnect = () => {
      if (cancelled || reconnectTimer !== null) return
      const delay = Math.min(1500 * 2 ** attempt, 30000)
      attempt = Math.min(attempt + 1, 6)
      reconnectTimer = setTimeout(() => {
        reconnectTimer = null
        void openSocket()
      }, delay)
    }

    const openSocket = async () => {
      if (cancelled) return
      let ticket = ''
      try {
        const res = await createImWsTicket()
        ticket = res?.ticket || ''
      } catch {
        scheduleReconnect()
        return
      }
      if (cancelled || !ticket) return
      const proto = location.protocol === 'https:' ? 'wss' : 'ws'
      ws = new WebSocket(`${proto}://${location.host}/im/ws?ticket=${encodeURIComponent(ticket)}`)
      wsRef.current = ws
      ws.onopen = () => {
        attempt = 0
        clearTimers()
        pingTimer = setInterval(() => {
          if (ws && ws.readyState === WebSocket.OPEN) {
            ws.send(JSON.stringify({ type: 'ping' }))
          }
        }, 25000)
        const cur = activeRef.current
        if (cur && ws) {
          ws.send(
            JSON.stringify({
              type: 'conversation.subscribe',
              payload: { conversation_public_id: cur.public_id },
            }),
          )
        }
        throttledRefreshList()
      }
      ws.onmessage = (ev) => {
        try {
          const msg = JSON.parse(ev.data)
          const cur = activeRef.current
          if (
            msg.type === 'conversation.updated' ||
            msg.type === 'queue.updated' ||
            msg.type === 'presence.updated' ||
            msg.type === 'conversation.read'
          ) {
            throttledRefreshList()
          }
          if (msg.type === 'conversation.updated' && cur && msg.payload?.public_id === cur.public_id) {
            setActive(msg.payload as ImConversation)
          }
          if (
            msg.type === 'conversation.read' &&
            cur &&
            msg.payload?.conversation_public_id === cur.public_id
          ) {
            const { reader, seq } = msg.payload as { reader: string; seq: number }
            setActive((prev) =>
              prev
                ? reader === 'visitor'
                  ? { ...prev, visitor_last_read_seq: seq }
                  : { ...prev, agent_last_read_seq: seq }
                : prev,
            )
          }
          if (msg.type === 'message.new') {
            const m = msg.payload?.message as ImMessage
            const convPid = msg.payload?.conversation_public_id as string | undefined
            if (cur && convPid === cur.public_id) {
              setMessages((prev) => (prev.some((x) => x.id === m.id) ? prev : [...prev, m]))
              if (m.sender_type === 'bot') {
                onBotStreamRef.current?.({ typing: false, text: '' })
              }
              if (m.sender_type === 'visitor') {
                onVisitorTypingRef.current?.({ typing: false, preview: '' })
              }
              if (m.sender_type !== 'agent') {
                void markRead(cur.public_id)
                if (soundOnRef.current) playDing()
              }
            } else if (m?.sender_type === 'visitor') {
              if (soundOnRef.current) playDing()
            }
          }
          if (
            msg.type === 'bot.typing' &&
            cur &&
            msg.payload?.conversation_public_id === cur.public_id
          ) {
            const typing = !!msg.payload?.typing
            onBotStreamRef.current?.({ typing, text: typing ? '' : '' })
          }
          if (
            msg.type === 'message.delta' &&
            cur &&
            msg.payload?.conversation_public_id === cur.public_id
          ) {
            const fullText = typeof msg.payload?.text === 'string' ? msg.payload.text : ''
            onBotStreamRef.current?.({ typing: true, text: fullText })
          }
          if (
            msg.type === 'typing' &&
            cur &&
            msg.payload?.conversation_public_id === cur.public_id &&
            msg.payload?.sender === 'visitor'
          ) {
            const typing = !!msg.payload?.typing
            const preview = typeof msg.payload?.preview === 'string' ? msg.payload.preview : ''
            onVisitorTypingRef.current?.({ typing, preview })
            if (visitorTypingTimerRef.current !== null) {
              clearTimeout(visitorTypingTimerRef.current)
              visitorTypingTimerRef.current = null
            }
            if (typing) {
              visitorTypingTimerRef.current = setTimeout(() => {
                visitorTypingTimerRef.current = null
                onVisitorTypingRef.current?.({ typing: false, preview: '' })
              }, 5000)
            }
          }
          if (
            msg.type === 'message.feedback' &&
            cur &&
            msg.payload?.conversation_public_id === cur.public_id
          ) {
            const mid = Number(msg.payload?.message_id || 0)
            const fb = String(msg.payload?.feedback || '')
            if (mid > 0) {
              setMessages((prev) => prev.map((x) => (x.id === mid ? { ...x, feedback: fb } : x)))
            }
          }
          if (
            msg.type === 'message.recalled' &&
            cur &&
            msg.payload?.conversation_public_id === cur.public_id
          ) {
            const m = msg.payload.message as ImMessage
            setMessages((prev) => prev.map((x) => (x.id === m.id ? m : x)))
          }
        } catch {
          /* ignore malformed ws payload */
        }
      }
      ws.onclose = () => {
        clearTimers()
        if (wsRef.current === ws) wsRef.current = null
        scheduleReconnect()
      }
      ws.onerror = () => {
        ws?.close()
      }
    }

    void openSocket()
    return () => {
      cancelled = true
      clearTimers()
      wsRef.current = null
      if (ws) ws.close()
    }
  }, [markRead, playDing, setActive, setMessages, throttledRefreshList])

  useEffect(() => {
    const pid = active?.public_id
    onBotStreamRef.current?.({ typing: false, text: '' })
    onVisitorTypingRef.current?.({ typing: false, preview: '' })
    const ws = wsRef.current
    if (!pid || !ws || ws.readyState !== WebSocket.OPEN) return
    ws.send(
      JSON.stringify({
        type: 'conversation.subscribe',
        payload: { conversation_public_id: pid },
      }),
    )
  }, [active?.public_id])

  const sendTyping = useCallback((publicId: string, typing: boolean) => {
    const ws = wsRef.current
    if (!publicId || !ws || ws.readyState !== WebSocket.OPEN) return
    ws.send(
      JSON.stringify({
        type: 'typing',
        payload: { conversation_public_id: publicId, typing },
      }),
    )
  }, [])

  return { sendTyping }
}
