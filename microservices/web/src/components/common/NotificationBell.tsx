import { memo, useCallback, useEffect, useRef, useState } from 'react'
import { Button, Popover, Space, Tag, Tooltip } from 'antd'
import { BellOutlined } from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { createNotificationTicket } from '@/api/system/notice'
import {
  getNotifyUnreadCount,
  listNotifyMessages,
  markAllNotifyRead,
  markNotifyRead,
  type NotifyMessage,
} from '@/api/notify'
import { formatDateTime } from '@/utils/format'
import GlassEmpty from '@/components/common/GlassEmpty'

interface NotificationItem {
  id: string
  type: string
  title: string
  content: string
  link?: string
  created_at: string
  /** true when from notify-service inbox (can mark read) */
  inbox?: boolean
  read?: boolean
}

const MAX_ITEMS = 20
const MAX_RETRIES = 5
const MAX_SEEN_IDS = 500
// WS 建连成功后站内信/工单/审批全部由服务端实时推送，降频至 5 分钟兜底同步；断线时回退 45s 轮询。
const POLL_DISCONNECTED_MS = 45_000
const POLL_CONNECTED_MS = 300_000
// 重连退避：5s / 10s / 20s / 40s / 60s
const backoff = (attempt: number) => Math.min(5000 * 2 ** attempt, 60000)

const NOTIFY_INBOX_CHANGED_EVENT = 'notify-inbox-changed'

const typeLabels: Record<string, { text: string; color: string }> = {
  announcement: { text: '公告', color: 'orange' },
  notice: { text: '通知', color: 'blue' },
  ticket: { text: '工单', color: 'red' },
  im: { text: 'IM', color: 'green' },
  bpm: { text: '审批', color: 'purple' },
  ops_alert: { text: '告警', color: 'volcano' },
  cc: { text: '呼叫', color: 'cyan' },
  system: { text: '系统', color: 'default' },
}

function rememberSeen(seen: Set<string>, id: string) {
  if (seen.has(id)) return
  seen.add(id)
  while (seen.size > MAX_SEEN_IDS) {
    const oldest = seen.values().next().value
    if (oldest === undefined) break
    seen.delete(oldest)
  }
}

function fromInbox(m: NotifyMessage): NotificationItem {
  return {
    id: `inbox-${m.id}`,
    type: m.type || 'notice',
    title: m.title,
    content: m.content,
    link: m.link,
    created_at: m.created_at,
    inbox: true,
    read: !!m.read_at,
  }
}

function mergeItems(ws: NotificationItem[], inbox: NotificationItem[]): NotificationItem[] {
  const map = new Map<string, NotificationItem>()
  // inbox first so WS replay doesn't clobber real messages
  for (const n of inbox) map.set(n.id, n)
  for (const n of ws) {
    if (!map.has(n.id)) map.set(n.id, n)
  }
  return Array.from(map.values())
    .sort((a, b) => {
      const ta = Date.parse(a.created_at) || 0
      const tb = Date.parse(b.created_at) || 0
      return tb - ta
    })
    .slice(0, MAX_ITEMS)
}

function NotificationBell() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [items, setItems] = useState<NotificationItem[]>([])
  const [announcementUnread, setAnnouncementUnread] = useState(0)
  const [inboxUnread, setInboxUnread] = useState(0)
  const unread = announcementUnread + inboxUnread
  const [ringing, setRinging] = useState(false)
  const [open, setOpen] = useState(false)

  const seenRef = useRef<Set<string>>(new Set())
  const wsItemsRef = useRef<NotificationItem[]>([])
  const inboxItemsRef = useRef<NotificationItem[]>([])
  const wsRef = useRef<WebSocket | null>(null)
  const wsConnectedRef = useRef(false)
  const replayUntilRef = useRef(0)
  const unmountedRef = useRef(false)
  const prevInboxUnread = useRef(0)
  const openRef = useRef(false)
  useEffect(() => {
    openRef.current = open
  }, [open])

  const applyMerge = useCallback(() => {
    setItems(mergeItems(wsItemsRef.current, inboxItemsRef.current))
  }, [])

  const refreshUnreadCount = useCallback(async (opts?: { ring?: boolean }) => {
    if (unmountedRef.current) return
    try {
      const countRes = await getNotifyUnreadCount()
      if (unmountedRef.current) return
      const count = Number(countRes?.count ?? 0)
      setInboxUnread((prev) => (prev === count ? prev : count))
      if (opts?.ring && count > prevInboxUnread.current) {
        setRinging(true)
      }
      prevInboxUnread.current = count
    } catch {
      // notify-service 未就绪时静默（仍保留 WS 公告）
    }
  }, [])

  const loadInbox = useCallback(async (opts?: { ring?: boolean }) => {
    if (unmountedRef.current) return
    try {
      const [listRes, countRes] = await Promise.all([
        listNotifyMessages({ page: 1, page_size: 20 }),
        getNotifyUnreadCount(),
      ])
      if (unmountedRef.current) return
      const inbox = (listRes?.list ?? []).map(fromInbox)
      inboxItemsRef.current = inbox
      for (const n of inbox) rememberSeen(seenRef.current, n.id)
      applyMerge()
      const count = Number(countRes?.count ?? 0)
      setInboxUnread((prev) => (prev === count ? prev : count))
      if (opts?.ring && count > prevInboxUnread.current) {
        setRinging(true)
      }
      prevInboxUnread.current = count
    } catch {
      // notify-service 未就绪时静默（仍保留 WS 公告）
    }
  }, [applyMerge])

  useEffect(() => {
    unmountedRef.current = false
    let cancelled = false
    let connecting = false
    let retries = 0
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null
    let pollTimer: ReturnType<typeof setInterval> | null = null
    let lastFallbackAt = Date.now()

    const clearReconnectTimer = () => {
      if (reconnectTimer !== null) {
        clearTimeout(reconnectTimer)
        reconnectTimer = null
      }
    }

    const stopPoll = () => {
      if (pollTimer !== null) {
        clearInterval(pollTimer)
        pollTimer = null
      }
    }

    const pollOnce = (ring: boolean) => {
      lastFallbackAt = Date.now()
      if (openRef.current) void loadInbox({ ring })
      else void refreshUnreadCount({ ring })
    }

    const startPoll = () => {
      stopPoll()
      pollTimer = setInterval(() => {
        const minGap = wsConnectedRef.current ? POLL_CONNECTED_MS : POLL_DISCONNECTED_MS
        if (Date.now() - lastFallbackAt >= minGap) {
          pollOnce(true)
        }
      }, POLL_DISCONNECTED_MS)
    }

    function scheduleReconnect() {
      clearReconnectTimer()
      if (cancelled || retries >= MAX_RETRIES) return
      const delay = backoff(retries)
      retries += 1
      reconnectTimer = setTimeout(() => {
        reconnectTimer = null
        void connect()
      }, delay)
    }

    async function connect() {
      // The static Demo has no WebSocket backend; its inbox uses the mock adapter.
      if (import.meta.env.VITE_DEMO === '1' || cancelled || connecting) return
      const existing = wsRef.current
      if (
        existing &&
        (existing.readyState === WebSocket.OPEN || existing.readyState === WebSocket.CONNECTING)
      ) {
        return
      }
      connecting = true
      let ticket = ''
      try {
        const res = await createNotificationTicket()
        ticket = res?.ticket || ''
      } catch {
        connecting = false
        if (!cancelled) scheduleReconnect()
        return
      }
      connecting = false
      if (cancelled || !ticket) return
      const active = wsRef.current
      if (active && (active.readyState === WebSocket.OPEN || active.readyState === WebSocket.CONNECTING)) {
        return
      }
      const proto = window.location.protocol === 'https:' ? 'wss' : 'ws'
      const ws = new WebSocket(
        `${proto}://${window.location.host}/api/v1/ws/notifications?ticket=${encodeURIComponent(ticket)}`,
      )
      wsRef.current = ws

      ws.onopen = () => {
        if (cancelled || wsRef.current !== ws) {
          try {
            ws.close()
          } catch {
            /* ignore */
          }
          return
        }
        wsConnectedRef.current = true
        retries = 0
        // 建连后服务端会回放当前生效的公告，这段时间的消息不计未读
        replayUntilRef.current = Date.now() + 1500
      }

      ws.onmessage = (event) => {
        if (cancelled || wsRef.current !== ws) return
        let msg: NotificationItem | null = null
        try {
          msg = JSON.parse(event.data)
        } catch {
          return
        }
        if (!msg) return
        // 多标签页/多端站内信已读同步事件：仅刷新未读数/列表，不进公告列表也不响铃
        if (msg.type === 'inbox_sync') {
          if (openRef.current) void loadInbox()
          else void refreshUnreadCount()
          window.dispatchEvent(
            new CustomEvent(NOTIFY_INBOX_CHANGED_EVENT, {
              detail: { source: 'ws', action: msg.content || 'sync' },
            }),
          )
          return
        }
        if (!msg.id || seenRef.current.has(msg.id)) return
        rememberSeen(seenRef.current, msg.id)
        const isInboxPush = String(msg.id).startsWith('inbox-')
        if (isInboxPush) {
          const next = { ...msg, inbox: true, read: false }
          inboxItemsRef.current = [next, ...inboxItemsRef.current].slice(0, MAX_ITEMS)
          applyMerge()
          setInboxUnread((n) => {
            const updated = n + 1
            prevInboxUnread.current = updated
            return updated
          })
          setRinging(true)
          window.dispatchEvent(
            new CustomEvent(NOTIFY_INBOX_CHANGED_EVENT, {
              detail: { source: 'bell', action: 'push', type: msg.type },
            }),
          )
          if (msg.type === 'ticket') {
            window.dispatchEvent(new Event('ticket-stats-refresh'))
          } else if (msg.type === 'bpm') {
            window.dispatchEvent(new Event('bpm-tasks-refresh'))
          } else if (msg.type === 'ops_alert') {
            window.dispatchEvent(new Event('monitor-alerts-refresh'))
          }
          return
        }
        const next = { ...msg, inbox: false }
        wsItemsRef.current = [next, ...wsItemsRef.current].slice(0, MAX_ITEMS)
        applyMerge()
        if (Date.now() > replayUntilRef.current) {
          // 公告未读与站内信未读分开：公告只在铃铛角标上 +1，打开面板清零本地
          setAnnouncementUnread((n) => n + 1)
          setRinging(true)
        }
      }

      ws.onclose = () => {
        if (wsRef.current !== ws) return
        wsConnectedRef.current = false
        wsRef.current = null
        scheduleReconnect()
      }

      ws.onerror = () => {
        if (wsRef.current !== ws) return
        try {
          ws.close()
        } catch {
          /* ignore */
        }
      }
    }

    const ensureConnected = () => {
      const ws = wsRef.current
      if (!connecting && (!ws || ws.readyState === WebSocket.CLOSED || ws.readyState === WebSocket.CLOSING)) {
        retries = 0
        clearReconnectTimer()
        void connect()
      }
    }

    void connect()
    void Promise.resolve().then(() => {
      if (!cancelled) void refreshUnreadCount()
    })

    // 铃铛挂在 MainLayout 上、全站常驻：WS 在线时站内信实时推送，仅保留低频兜底同步；
    // 后台标签页直接停表，回前台补拉一次再续。
    if (document.visibilityState === 'visible') startPoll()

    // 长时间休眠/切后台或断网恢复后重试次数可能耗尽，回到前台或联网时若连接已死则复活
    const onVisible = () => {
      if (document.visibilityState !== 'visible') {
        stopPoll()
        return
      }
      startPoll()
      pollOnce(true)
      ensureConnected()
    }
    const onOnline = () => {
      if (document.visibilityState === 'visible') {
        pollOnce(true)
      }
      ensureConnected()
    }
    const onInboxChanged = (ev: Event) => {
      const detail = (ev as CustomEvent<{ source?: string }>).detail
      if (detail?.source === 'bell' || detail?.source === 'ws') return
      if (openRef.current) void loadInbox()
      else void refreshUnreadCount()
    }

    document.addEventListener('visibilitychange', onVisible)
    window.addEventListener('online', onOnline)
    window.addEventListener(NOTIFY_INBOX_CHANGED_EVENT, onInboxChanged)

    return () => {
      cancelled = true
      unmountedRef.current = true
      document.removeEventListener('visibilitychange', onVisible)
      window.removeEventListener('online', onOnline)
      window.removeEventListener(NOTIFY_INBOX_CHANGED_EVENT, onInboxChanged)
      clearReconnectTimer()
      stopPoll()
      const activeWs = wsRef.current
      wsRef.current = null
      wsConnectedRef.current = false
      if (activeWs) {
        try {
          activeWs.close()
        } catch {
          /* ignore */
        }
      }
    }
  }, [applyMerge, loadInbox, refreshUnreadCount])

  const handleOpenChange = (visible: boolean) => {
    setOpen(visible)
    if (visible) {
      // 本地角标先清；站内信真正已读走「全部已读」或点开条目
      setAnnouncementUnread(0)
      void loadInbox()
    }
  }

  const handleMarkAll = async () => {
    try {
      await markAllNotifyRead()
      await loadInbox()
      window.dispatchEvent(
        new CustomEvent(NOTIFY_INBOX_CHANGED_EVENT, {
          detail: { source: 'bell', action: 'read_all' },
        }),
      )
    } catch {
      /* silent */
    }
  }

  const handleClickItem = async (n: NotificationItem) => {
    if (n.inbox) {
      const rawId = Number(String(n.id).replace(/^inbox-/, ''))
      if (rawId > 0 && !n.read) {
        try {
          await markNotifyRead(rawId)
          await loadInbox()
          window.dispatchEvent(
            new CustomEvent(NOTIFY_INBOX_CHANGED_EVENT, {
              detail: { source: 'bell', action: 'read', id: rawId },
            }),
          )
        } catch {
          /* silent */
        }
      }
    }
    if (n.link) {
      setOpen(false)
      if (n.link.startsWith('http://') || n.link.startsWith('https://')) {
        window.open(n.link, '_blank', 'noopener,noreferrer')
      } else {
        navigate(n.link)
      }
    }
  }

  const content = (
    <div className="notice-bell-panel">
      <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 8, gap: 8 }}>
        <Button
          type="link"
          size="small"
          onClick={() => {
            setOpen(false)
            navigate('/system/inbox')
          }}
        >
          {t('查看全部')}
        </Button>
        <Space size={4}>
          <Button type="link" size="small" onClick={() => void loadInbox()}>
            {t('刷新')}
          </Button>
          <Button type="link" size="small" onClick={() => void handleMarkAll()}>
            {t('全部已读')}
          </Button>
        </Space>
      </div>
      {items.length === 0 ? (
        <GlassEmpty text="暂无通知" compact />
      ) : (
        items.map((n) => {
          const meta = typeLabels[n.type] ?? typeLabels.notice
          const actionable = Boolean(n.link || (n.inbox && !n.read))
          return (
            <div
              className="notice-bell-item"
              key={n.id}
              role={actionable ? 'button' : undefined}
              tabIndex={actionable ? 0 : undefined}
              style={{
                cursor: actionable ? 'pointer' : undefined,
                opacity: n.read ? 0.72 : 1,
              }}
              onClick={() => void handleClickItem(n)}
              onKeyDown={(e) => {
                if (!actionable) return
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault()
                  void handleClickItem(n)
                }
              }}
            >
              <div className="notice-bell-item-head">
                <Tag color={meta.color} variant="filled" style={{ marginInlineEnd: 0 }}>
                  {t(meta.text)}
                </Tag>
                <span className="notice-bell-item-title">{n.title}</span>
              </div>
              {n.content && <div className="notice-bell-item-content">{n.content}</div>}
              <div className="notice-bell-item-time">{formatDateTime(n.created_at)}</div>
            </div>
          )
        })
      )}
    </div>
  )

  return (
    <Popover
      content={content}
      title={t('通知')}
      rootClassName="notice-bell-popover"
      trigger="click"
      placement="bottomRight"
      open={open}
      onOpenChange={handleOpenChange}
    >
      <Tooltip title={open ? '' : t('通知')}>
        <button
          type="button"
          className={`app-trigger app-header-counter-btn${unread > 0 ? ' has-count' : ''}${open ? ' is-open' : ''}`}
          aria-label={t('通知')}
          aria-expanded={open}
        >
          <BellOutlined
            className={ringing ? 'bell-ringing' : undefined}
            style={{ fontSize: 15 }}
            onAnimationEnd={() => setRinging(false)}
          />
          {unread > 0 && (
            <span
              className="app-header-count-pill is-danger"
              title={String(unread)}
              data-testid="notification-bell-count"
            >
              {unread > 99 ? '99+' : unread}
            </span>
          )}
        </button>
      </Tooltip>
    </Popover>
  )
}

export default memo(NotificationBell)
