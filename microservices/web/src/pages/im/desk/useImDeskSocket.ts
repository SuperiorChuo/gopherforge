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
}

/**
 * 坐席工作台单连接 WebSocket Hook：
 * - 切会话仅在同一连接上补发 conversation.subscribe，不重建连接；
 * - 事件密集时将列表刷新合并为 1.5s 节流尾部执行；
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
}: UseImDeskSocketParams) {
  const activeRef = useRef<ImConversation | null>(active)
  const soundOnRef = useRef(soundOn)
  const refreshListRef = useRef(refreshList)
  const wsRef = useRef<WebSocket | null>(null)
  const refreshTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    activeRef.current = active
  }, [active])

  useEffect(() => {
    soundOnRef.current = soundOn
  }, [soundOn])

  useEffect(() => {
    refreshListRef.current = refreshList
  }, [refreshList])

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
    },
    [],
  )

  useEffect(() => {
    if (import.meta.env.VITE_DEMO === '1') return
    let cancelled = false
    let ws: WebSocket | null = null

    const openSocket = async () => {
      let ticket = ''
      try {
        const res = await createImWsTicket()
        ticket = res?.ticket || ''
      } catch {
        return
      }
      if (cancelled || !ticket) return
      const proto = location.protocol === 'https:' ? 'wss' : 'ws'
      ws = new WebSocket(`${proto}://${location.host}/im/ws?ticket=${encodeURIComponent(ticket)}`)
      wsRef.current = ws
      ws.onopen = () => {
        const cur = activeRef.current
        if (cur && ws) {
          ws.send(
            JSON.stringify({
              type: 'conversation.subscribe',
              payload: { conversation_public_id: cur.public_id },
            }),
          )
        }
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
              if (m.sender_type !== 'agent') {
                void markRead(cur.public_id)
                if (soundOnRef.current) playDing()
              }
            } else if (m?.sender_type === 'visitor') {
              if (soundOnRef.current) playDing()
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
    }

    void openSocket()
    return () => {
      cancelled = true
      wsRef.current = null
      if (ws) ws.close()
    }
  }, [markRead, playDing, setActive, setMessages, throttledRefreshList])

  useEffect(() => {
    const pid = active?.public_id
    const ws = wsRef.current
    if (!pid || !ws || ws.readyState !== WebSocket.OPEN) return
    ws.send(
      JSON.stringify({
        type: 'conversation.subscribe',
        payload: { conversation_public_id: pid },
      }),
    )
  }, [active?.public_id])
}
