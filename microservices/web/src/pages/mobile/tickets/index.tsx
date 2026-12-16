import { useCallback, useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons'
import { Button, Input, Modal, Select, Space, Switch, Tag } from 'antd'
import dayjs from 'dayjs'
import {
  addTicketComment,
  assignTicket,
  changeTicketStatus,
  createTicket,
  getTicket,
  listTickets,
  PRIORITY_META,
  STATUS_META,
  type Ticket,
  type TicketEvent,
} from '@/api/ticket'
import { useAppSelector } from '@/hooks/store'
import { message } from '@/utils/feedback'
import GlassSegmented from '@/components/common/GlassSegmented'
import { GlassButton } from '@/components/liquid-glass'
import { MOBILE_GLASS_SECONDARY } from '../nav'

export default function MobileTicketsPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { id } = useParams()
  const ticketId = id ? Number(id) : NaN
  const detailMode = Number.isFinite(ticketId) && ticketId > 0
  const currentUserId = useAppSelector((s) => s.auth.userInfo?.id)

  const [scope, setScope] = useState<'all' | 'mine' | 'unassigned'>('mine')
  const [keyword, setKeyword] = useState('')
  const [list, setList] = useState<Ticket[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)

  // 新建工单弹窗
  const [createOpen, setCreateOpen] = useState(false)
  const [newTitle, setNewTitle] = useState('')
  const [newDesc, setNewDesc] = useState('')
  const [newPriority, setNewPriority] = useState('normal')
  const [creating, setCreating] = useState(false)

  // 详情状态
  const [ticket, setTicket] = useState<Ticket | null>(null)
  const [events, setEvents] = useState<TicketEvent[]>([])
  const [replyText, setReplyText] = useState('')
  const [isInternal, setIsInternal] = useState(false)
  const [acting, setActing] = useState(false)

  const loadList = useCallback(async (targetPage = 1, append = false) => {
    if (append) setLoadingMore(true)
    else setLoading(true)
    try {
      const res = await listTickets({
        scope: scope === 'all' ? undefined : scope,
        keyword: keyword.trim() || undefined,
        page: targetPage,
        page_size: 20,
      })
      const rows = res?.list ?? []
      setList((prev) => (append ? [...prev, ...rows] : rows))
      setTotal(Number(res?.total ?? 0))
      setPage(targetPage)
    } catch {
      message.error(t('加载工单失败'))
    } finally {
      setLoading(false)
      setLoadingMore(false)
    }
  }, [keyword, scope, t])

  const loadDetail = useCallback(async () => {
    if (!detailMode) return
    setLoading(true)
    try {
      const res = await getTicket(ticketId)
      setTicket(res.ticket)
      setEvents(res.events ?? [])
    } catch {
      setTicket(null)
    } finally {
      setLoading(false)
    }
  }, [detailMode, ticketId])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (!active) return
      if (detailMode) void loadDetail()
      else void loadList(1, false)
    })
    return () => {
      active = false
    }
  }, [detailMode, loadDetail, loadList])

  const handleCreate = async () => {
    if (!newTitle.trim()) {
      message.warning(t('请输入工单标题'))
      return
    }
    setCreating(true)
    try {
      const created = await createTicket({
        title: newTitle.trim(),
        description: newDesc.trim() || undefined,
        priority: newPriority,
        source: 'manual',
      })
      message.success(t('工单已创建'))
      setCreateOpen(false)
      setNewTitle('')
      setNewDesc('')
      navigate(`/m/tickets/${created.id}`)
    } catch {
      message.error(t('创建工单失败'))
    } finally {
      setCreating(false)
    }
  }

  const handleClaim = async () => {
    if (!ticket || !currentUserId) return
    setActing(true)
    try {
      await assignTicket(ticket.id, currentUserId)
      message.success(t('已接单指派给自己'))
      void loadDetail()
    } finally {
      setActing(false)
    }
  }

  const handleStatus = async (status: string) => {
    if (!ticket) return
    setActing(true)
    try {
      await changeTicketStatus(ticket.id, status)
      message.success(t('状态已更新'))
      void loadDetail()
    } finally {
      setActing(false)
    }
  }

  const handleComment = async () => {
    if (!ticket || !replyText.trim()) return
    setActing(true)
    try {
      await addTicketComment(ticket.id, replyText.trim(), { is_internal: isInternal })
      setReplyText('')
      message.success(isInternal ? t('已添加内部备注') : t('回复已发送'))
      void loadDetail()
    } finally {
      setActing(false)
    }
  }

  if (detailMode) {
    const sm = ticket ? (STATUS_META[ticket.status] ?? { label: ticket.status, color: 'default' }) : null
    const pm = ticket ? (PRIORITY_META[ticket.priority] ?? { label: ticket.priority, color: 'default' }) : null
    return (
      <main className="m-page">
        <div className="m-page-head">
          <div className="m-page-titles">
            <p className="m-page-summary">{ticket?.ticket_no || t('工单详情')}</p>
          </div>
          <GlassButton
            size="sm"
            material="tinted"
            aria-label={t('刷新')}
            className={`!h-10 !w-10 !px-0 ${MOBILE_GLASS_SECONDARY}`}
            onClick={() => void loadDetail()}
          >
            <ReloadOutlined />
          </GlassButton>
        </div>

        {loading && !ticket ? (
          <div className="m-row is-static"><span className="m-skel" /></div>
        ) : !ticket ? (
          <div className="m-empty">{t('工单不存在或无权查看')}</div>
        ) : (
          <>
            <article className="m-sheet-card is-static">
              <Space size={6} wrap style={{ marginBottom: 6 }}>
                {sm && <Tag color={sm.color} variant="filled">{t(sm.label)}</Tag>}
                {pm && <Tag color={pm.color} variant="filled">{t(pm.label)}</Tag>}
                {ticket.escalated_at && <Tag color="red" variant="filled">{t('已升级')}</Tag>}
              </Space>
              <h3>{ticket.title}</h3>
              {ticket.description && <p className="m-sub" style={{ whiteSpace: 'pre-wrap' }}>{ticket.description}</p>}
              <p className="m-meta">
                {t('创建于')} {dayjs(ticket.created_at).format('YYYY-MM-DD HH:mm')}
                {ticket.due_at ? ` · ${t('截止')} ${dayjs(ticket.due_at).format('MM-DD HH:mm')}` : ''}
              </p>
              <Space wrap style={{ marginTop: 10 }}>
                {currentUserId && ticket.assignee_user_id !== currentUserId && (
                  <Button size="middle" className="m-touch-btn" loading={acting} onClick={() => void handleClaim()}>
                    {t('我来处理')}
                  </Button>
                )}
                {ticket.status === 'open' && (
                  <Button size="middle" className="m-touch-btn" type="primary" loading={acting} onClick={() => void handleStatus('in_progress')}>
                    {t('开始处理')}
                  </Button>
                )}
                {ticket.status !== 'resolved' && ticket.status !== 'closed' && (
                  <Button size="middle" className="m-touch-btn" type="primary" loading={acting} onClick={() => void handleStatus('resolved')}>
                    {t('标记解决')}
                  </Button>
                )}
                {ticket.status !== 'closed' && (
                  <Button size="middle" className="m-touch-btn" loading={acting} onClick={() => void handleStatus('closed')}>
                    {t('关闭工单')}
                  </Button>
                )}
              </Space>
            </article>

            <section className="m-sheet-card is-static">
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 8 }}>
                <span className="m-card-label">{isInternal ? t('内部备注（仅坐席可见）') : t('公开回复')}</span>
                <Switch
                  size="small"
                  checked={isInternal}
                  onChange={setIsInternal}
                  checkedChildren={t('内部')}
                  unCheckedChildren={t('公开')}
                />
              </div>
              <Input.TextArea
                rows={3}
                value={replyText}
                onChange={(e) => setReplyText(e.target.value)}
                placeholder={isInternal ? t('写一条内部协同备注…') : t('输入回复内容…')}
              />
              <Button
                type="primary"
                block
                style={{ marginTop: 8 }}
                loading={acting}
                disabled={!replyText.trim()}
                onClick={() => void handleComment()}
              >
                {isInternal ? t('保存内部备注') : t('发送回复')}
              </Button>
            </section>

            <section className="m-sheet-card is-static">
              <h4 style={{ marginBottom: 8 }}>{t('处理记录（{{n}}）', { n: events.length })}</h4>
              <div className="m-list">
                {events.map((ev) => (
                  <div key={ev.id} className="m-row is-static">
                    <div className="m-row-top">
                      <span className="m-pill">{ev.is_internal ? t('内部备注') : ev.kind}</span>
                      <time>{dayjs(ev.created_at).format('MM-DD HH:mm')}</time>
                    </div>
                    <p style={{ whiteSpace: 'pre-wrap' }}>
                      {ev.content || (ev.to_status ? `${ev.from_status || '—'} → ${ev.to_status}` : '—')}
                    </p>
                  </div>
                ))}
              </div>
            </section>
          </>
        )}
      </main>
    )
  }

  return (
    <main className="m-page">
      <div className="m-page-head">
        <div className="m-page-titles">
          <p className="m-page-summary">{t('工单中心')} · {t('共 {{n}} 条', { n: total })}</p>
        </div>
        <Space size={8}>
          <GlassButton
            size="sm"
            material="tinted"
            aria-label={t('新建工单')}
            className="bg-blue-600 text-white dark:bg-indigo-600"
            icon={<PlusOutlined />}
            onClick={() => setCreateOpen(true)}
          >
            {t('新建')}
          </GlassButton>
          <GlassButton
            size="sm"
            material="tinted"
            aria-label={t('刷新')}
            className={`!h-10 !w-10 !px-0 ${MOBILE_GLASS_SECONDARY}`}
            onClick={() => void loadList(1, false)}
          >
            <ReloadOutlined />
          </GlassButton>
        </Space>
      </div>

      <div className="m-chip-row items-center">
        <GlassSegmented
          size="md"
          value={scope}
          onChange={(v) => setScope(v as 'all' | 'mine' | 'unassigned')}
          options={[
            { value: 'mine', label: t('我的') },
            { value: 'unassigned', label: t('未指派') },
            { value: 'all', label: t('全部') },
          ]}
        />
      </div>

      <Input
        allowClear
        prefix={<SearchOutlined />}
        placeholder={t('搜索单号 / 标题 / 联系人…')}
        value={keyword}
        onChange={(e) => setKeyword(e.target.value)}
        onPressEnter={() => void loadList(1, false)}
        style={{ marginBottom: 10 }}
      />

      {loading ? (
        <div className="m-list">
          <div className="m-row is-static"><span className="m-skel" /></div>
          <div className="m-row is-static"><span className="m-skel" /></div>
        </div>
      ) : list.length === 0 ? (
        <div className="m-empty">{t('暂无工单')}</div>
      ) : (
        <div className="m-list">
          {list.map((tk) => {
            const sm = STATUS_META[tk.status] ?? { label: tk.status, color: 'default' }
            const pm = PRIORITY_META[tk.priority] ?? { label: tk.priority, color: 'default' }
            return (
              <button
                key={tk.id}
                type="button"
                className="m-row"
                onClick={() => navigate(`/m/tickets/${tk.id}`)}
              >
                <div className="m-row-top">
                  <Space size={4}>
                    <span className="m-pill">{t(sm.label)}</span>
                    <Tag color={pm.color} variant="filled" style={{ margin: 0 }}>{t(pm.label)}</Tag>
                  </Space>
                  <time>{dayjs(tk.created_at).format('MM-DD HH:mm')}</time>
                </div>
                <strong>{tk.title}</strong>
                <p>{tk.ticket_no}{tk.contact_name ? ` · ${tk.contact_name}` : ''}</p>
              </button>
            )
          })}
          {list.length < total && (
            <Button block loading={loadingMore} onClick={() => void loadList(page + 1, true)}>
              {t('加载更多')}
            </Button>
          )}
        </div>
      )}

      <Modal
        title={t('新建工单')}
        open={createOpen}
        onOk={() => void handleCreate()}
        onCancel={() => setCreateOpen(false)}
        confirmLoading={creating}
        destroyOnHidden
      >
        <Space orientation="vertical" size={10} style={{ width: '100%' }}>
          <Input placeholder={t('工单标题（必填）')} value={newTitle} onChange={(e) => setNewTitle(e.target.value)} />
          <Select
            style={{ width: '100%' }}
            value={newPriority}
            onChange={setNewPriority}
            options={Object.entries(PRIORITY_META).map(([k, v]) => ({ value: k, label: t(v.label) }))}
          />
          <Input.TextArea rows={3} placeholder={t('问题描述')} value={newDesc} onChange={(e) => setNewDesc(e.target.value)} />
        </Space>
      </Modal>
    </main>
  )
}
