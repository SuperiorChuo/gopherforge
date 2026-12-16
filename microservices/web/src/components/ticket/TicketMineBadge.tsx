/**
 * 顶栏「我的未结工单」下拉：点击弹出我的待处理工单清单，与通知一样在
 * header 内展示而非跳转到页面。统计数据轮询 60s 不变。
 */
import { memo, useCallback, useEffect, useRef, useState } from 'react'
import { Button, Popover, Tag, Tooltip } from 'antd'
import { FileTextOutlined } from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { getTicketStats, listTickets, type Ticket, type TicketStats } from '@/api/ticket'
import { getToken } from '@/utils/request'
import { formatDateTime } from '@/utils/format'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill from '@/components/common/StatusPill'
import { publishTicketMineCounts } from './ticketMeta'

// 正常工单变更由 NotificationBell WebSocket 实时派发 ticket-stats-refresh；此处保留 3 分钟低频兜底。
const POLL_MS = 180_000
const FOCUS_THROTTLE_MS = 10_000
const PAGE_SIZE = 10

const PRIORITY_META: Record<string, { label: string; color: string }> = {
  urgent: { label: '紧急', color: 'red' },
  high: { label: '高', color: 'orange' },
  normal: { label: '普通', color: 'blue' },
  low: { label: '低', color: 'default' },
}

const STATUS_LABELS: Record<string, string> = {
  open: '待处理',
  in_progress: '处理中',
  resolved: '已解决',
  closed: '已关闭',
}

function TicketMineBadge() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [stats, setStats] = useState<TicketStats | null>(null)
  const [tickets, setTickets] = useState<Ticket[]>([])
  const [open, setOpen] = useState(false)
  const lastRefreshAtRef = useRef(0)

  const refresh = useCallback(async () => {
    if (!getToken()) return
    lastRefreshAtRef.current = Date.now()
    try {
      const st = await getTicketStats()
      const nextOpen = st.mine_open ?? 0
      const nextOverdue = st.mine_overdue ?? 0
      setStats((prev) =>
        prev && (prev.mine_open ?? 0) === nextOpen && (prev.mine_overdue ?? 0) === nextOverdue
          ? prev
          : st,
      )
      publishTicketMineCounts({ mineOpen: nextOpen, mineOverdue: nextOverdue })
    } catch {
      /* 服务未起时静默 */
    }
  }, [])

  const loadMineTickets = useCallback(async () => {
    if (!getToken()) return
    try {
      const res = await listTickets({ scope: 'mine', status: 'open', page: 1, page_size: PAGE_SIZE })
      // listTickets 返回 { list, total }，内联 any 拆
      const data = res as unknown as { list?: Ticket[] }
      setTickets(data.list ?? [])
    } catch {
      /* silent */
    }
  }, [])

  useEffect(() => {
    let active = true
    let pollId: number | null = null
    const startPoll = () => {
      if (pollId !== null) window.clearInterval(pollId)
      pollId = window.setInterval(() => {
        if (!document.hidden) void refresh()
      }, POLL_MS)
    }
    const stopPoll = () => {
      if (pollId !== null) {
        window.clearInterval(pollId)
        pollId = null
      }
    }
    void Promise.resolve().then(() => {
      if (active && !document.hidden) void refresh()
    })
    if (!document.hidden) startPoll()

    const refreshThrottled = () => {
      if (document.hidden) return
      if (Date.now() - lastRefreshAtRef.current < FOCUS_THROTTLE_MS) return
      void refresh()
    }
    const onVisibility = () => {
      if (document.hidden) {
        stopPoll()
        return
      }
      startPoll()
      refreshThrottled()
    }
    const onCustom = () => void refresh()
    window.addEventListener('focus', refreshThrottled)
    document.addEventListener('visibilitychange', onVisibility)
    window.addEventListener('ticket-stats-refresh', onCustom)
    return () => {
      active = false
      stopPoll()
      window.removeEventListener('focus', refreshThrottled)
      document.removeEventListener('visibilitychange', onVisibility)
      window.removeEventListener('ticket-stats-refresh', onCustom)
    }
  }, [refresh])

  const mineOpen = stats?.mine_open ?? 0
  const mineOverdue = stats?.mine_overdue ?? 0
  const badgeTitle =
    mineOpen > 0
      ? mineOverdue > 0
        ? t('我的未结 {{open}}（超时 {{overdue}}）', { open: mineOpen, overdue: mineOverdue })
        : t('我的未结 {{open}}', { open: mineOpen })
      : t('我的未结工单')

  const hasOverdue = mineOverdue > 0

  const handleOpenChange = (visible: boolean) => {
    setOpen(visible)
    if (visible) {
      void refresh()
      void loadMineTickets()
    }
  }

  const handleClickItem = (ticketId: number) => {
    setOpen(false)
    navigate(`/ticket?scope=mine&id=${ticketId}`)
  }

  const content = (
    <div className="notice-bell-panel" style={{ minWidth: 340, maxWidth: 420 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 8, gap: 8 }}>
        <Button
          type="link"
          size="small"
          onClick={() => {
            setOpen(false)
            navigate('/ticket?scope=mine')
          }}
        >
          {t('查看全部')}
        </Button>
        <Button type="link" size="small" onClick={() => void loadMineTickets()}>
          {t('刷新')}
        </Button>
      </div>
      {tickets.length === 0 ? (
        <GlassEmpty text="暂无待处理工单" compact />
      ) : (
        tickets.map((tk) => {
          const priority = PRIORITY_META[tk.priority] ?? PRIORITY_META.normal
          return (
            <button
              type="button"
              className="notice-bell-item"
              key={tk.id}
              style={{
                display: 'block',
                width: '100%',
                textAlign: 'left',
                background: 'transparent',
                borderTop: 0,
                borderLeft: 0,
                borderRight: 0,
                font: 'inherit',
                color: 'inherit',
                cursor: 'pointer',
              }}
              onClick={() => handleClickItem(tk.id)}
            >
              <span className="notice-bell-item-head">
                <Tag color={priority.color} variant="filled" style={{ marginInlineEnd: 0 }}>
                  {t(priority.label)}
                </Tag>
                <StatusPill
                  tone={
                    tk.status === 'open' ? 'info'
                    : tk.status === 'in_progress' ? 'warning'
                    : 'muted'
                  }
                  label={STATUS_LABELS[tk.status] || tk.status}
                />
              </span>
              <span className="notice-bell-item-title" style={{ display: 'block' }}>
                {tk.ticket_no && <span className="cell-mono" style={{ marginRight: 6 }}>#{tk.ticket_no}</span>}
                {tk.title}
              </span>
              {tk.due_at && (
                <span className="notice-bell-item-time" style={{ display: 'block' }}>
                  {t('截止')}: {formatDateTime(tk.due_at)}
                </span>
              )}
            </button>
          )
        })
      )}
    </div>
  )

  return (
    <Popover
      content={content}
      title={t('我的未结工单')}
      rootClassName="notice-bell-popover"
      trigger="click"
      placement="bottomRight"
      open={open}
      onOpenChange={handleOpenChange}
    >
      <Tooltip title={open ? '' : badgeTitle}>
        <button
          type="button"
          className={`app-trigger app-header-counter-btn${mineOpen > 0 ? ' has-count' : ''}${open ? ' is-open' : ''}`}
          aria-label={t('我的未结工单')}
          aria-expanded={open}
        >
          <FileTextOutlined style={{ fontSize: 15 }} />
          {mineOpen > 0 && (
            <span className={`app-header-count-pill${hasOverdue ? ' is-danger' : ' is-info'}`}>
              {mineOpen > 99 ? '99+' : mineOpen}
            </span>
          )}
        </button>
      </Tooltip>
    </Popover>
  )
}

export default memo(TicketMineBadge)
