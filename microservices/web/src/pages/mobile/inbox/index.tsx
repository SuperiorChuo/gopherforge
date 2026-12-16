import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { CheckOutlined, ReloadOutlined } from '@ant-design/icons'
import dayjs from 'dayjs'
import {
  getNotifyUnreadCount,
  listNotifyMessages,
  markAllNotifyRead,
  markNotifyRead,
  type NotifyMessage,
} from '@/api/notify'
import { message } from '@/utils/feedback'
import GlassSegmented from '@/components/common/GlassSegmented'
import { GlassButton } from '@/components/liquid-glass'
import { MOBILE_GLASS_SECONDARY } from '../nav'
import { resolveMobileDeepLink } from '../deeplink'

const NOTIFY_INBOX_CHANGED_EVENT = 'notify-inbox-changed'

const TYPE_LABEL: Record<string, string> = {
  notice: '通知',
  ticket: '工单',
  im: 'IM',
  bpm: '审批',
  ops_alert: '告警',
  cc: '呼叫',
  system: '系统',
}

function isHttpLink(link: string) {
  return link.startsWith('http://') || link.startsWith('https://')
}

export default function MobileInboxPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [unreadOnly, setUnreadOnly] = useState(false)
  const [list, setList] = useState<NotifyMessage[]>([])
  const [unread, setUnread] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)
  const [open, setOpen] = useState<NotifyMessage | null>(null)
  const [acting, setActing] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    setError(false)
    try {
      const [res, countRes] = await Promise.all([
        listNotifyMessages({
          page: 1,
          page_size: 30,
          unread: unreadOnly ? '1' : undefined,
        }),
        getNotifyUnreadCount(),
      ])
      setList(res?.list ?? [])
      setUnread(Number(countRes?.count ?? 0))
    } catch {
      setError(true)
    } finally {
      setLoading(false)
    }
  }, [unreadOnly])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void load()
    })
    return () => {
      active = false
    }
  }, [load])

  useEffect(() => {
    const onInboxChanged = (ev: Event) => {
      const detail = (ev as CustomEvent<{ source?: string }>).detail
      if (detail?.source === 'mobile-inbox') return
      void load()
    }
    window.addEventListener(NOTIFY_INBOX_CHANGED_EVENT, onInboxChanged)
    return () => window.removeEventListener(NOTIFY_INBOX_CHANGED_EVENT, onInboxChanged)
  }, [load])

  const emitInboxChanged = () => {
    window.dispatchEvent(new CustomEvent(NOTIFY_INBOX_CHANGED_EVENT, { detail: { source: 'mobile-inbox' } }))
  }

  const markReadLocal = (id: number) => {
    setList((prev) =>
      prev.map((row) => (row.id === id && !row.read_at ? { ...row, read_at: new Date().toISOString() } : row)),
    )
    setUnread((n) => Math.max(0, n - 1))
    setOpen((cur) => (cur?.id === id && !cur.read_at ? { ...cur, read_at: new Date().toISOString() } : cur))
  }

  const openItem = async (row: NotifyMessage) => {
    setOpen(row)
    if (row.read_at) return
    try {
      await markNotifyRead(row.id)
      markReadLocal(row.id)
      emitInboxChanged()
    } catch {
      /* 打开仍展示正文，标已读失败不挡阅读 */
    }
  }

  const handleMarkAll = async () => {
    setActing(true)
    try {
      const res = await markAllNotifyRead()
      message.success(t('已读 {{n}} 条', { n: res?.updated ?? 0 }))
      emitInboxChanged()
      void load()
    } catch {
      message.error(t('操作失败'))
    } finally {
      setActing(false)
    }
  }

  const openLink = (link: string) => {
    if (isHttpLink(link)) {
      window.open(link, '_blank', 'noopener,noreferrer')
      return
    }
    navigate(resolveMobileDeepLink(link))
  }

  return (
    <main className="m-page">
      <div className="m-page-head">
        <div className="m-page-titles">
          <p className="m-page-summary">
            {t('站内信')} · {t('未读 {{n}} 条', { n: unread })}
          </p>
        </div>
        <GlassButton
          size="sm"
          material="tinted"
          aria-label={t('刷新')}
          className={`!h-10 !w-10 !px-0 ${MOBILE_GLASS_SECONDARY}`}
          onClick={() => void load()}
        >
          <ReloadOutlined />
        </GlassButton>
      </div>

      <div className="m-chip-row items-center">
        <GlassSegmented
          aria-label={t('站内信')}
          size="md"
          value={unreadOnly ? 'unread' : 'all'}
          onChange={(v) => setUnreadOnly(v === 'unread')}
          options={[
            { value: 'all', label: t('全部') },
            { value: 'unread', label: t('仅未读') },
          ]}
        />
        <GlassButton
          size="md"
          material="tinted"
          className={MOBILE_GLASS_SECONDARY}
          disabled={acting || unread === 0}
          icon={<CheckOutlined />}
          iconPosition="start"
          onClick={() => void handleMarkAll()}
        >
          {t('全部已读')}
        </GlassButton>
      </div>

      {loading ? (
        <div className="m-list">
          <div className="m-row is-static"><span className="m-skel" /></div>
          <div className="m-row is-static"><span className="m-skel" /></div>
        </div>
      ) : error ? (
        <div className="m-empty">
          <p>{t('暂时不可用')}</p>
          <GlassButton
            size="sm"
            material="tinted"
            className={`mt-2 ${MOBILE_GLASS_SECONDARY}`}
            onClick={() => void load()}
          >
            {t('重试')}
          </GlassButton>
        </div>
      ) : list.length === 0 ? (
        <div className="m-empty">{t('暂无站内信')}</div>
      ) : (
        <div className="m-list">
          {list.map((row) => (
            <button key={row.id} type="button" className={`m-row${row.read_at ? '' : ' is-unread'}`} onClick={() => void openItem(row)}>
              <div className="m-row-top">
                <span className="m-pill">{t(TYPE_LABEL[row.type] ?? '通知')}</span>
                <time>{row.created_at ? dayjs(row.created_at).format('MM-DD HH:mm') : '--'}</time>
              </div>
              <strong>{row.title || t('无标题')}</strong>
              {row.content ? <p>{row.content}</p> : null}
            </button>
          ))}
        </div>
      )}

      {open && (
        <div className="m-sheet" role="dialog" aria-modal="true" aria-labelledby="m-inbox-title">
          <div className="m-sheet-card">
            <div className="m-row-top">
              <span className="m-pill">{t(TYPE_LABEL[open.type] ?? '通知')}</span>
              <time>{open.created_at ? dayjs(open.created_at).format('MM-DD HH:mm') : '--'}</time>
            </div>
            <h3 id="m-inbox-title">{open.title || t('无标题')}</h3>
            <p className="m-sheet-body">{open.content || t('暂无内容')}</p>
            <div className="m-actions">
              {open.link ? (
                <GlassButton
                  size="md"
                  material="tinted"
                  className="bg-blue-600 text-white dark:bg-indigo-600"
                  onClick={() => openLink(open.link!)}
                >
                  {t('打开')}
                </GlassButton>
              ) : null}
              <GlassButton
                size="md"
                material="tinted"
                className={MOBILE_GLASS_SECONDARY}
                onClick={() => setOpen(null)}
              >
                {t('关闭')}
              </GlassButton>
            </div>
          </div>
        </div>
      )}
    </main>
  )
}
