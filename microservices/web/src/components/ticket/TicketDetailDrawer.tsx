/**
 * 可复用工单详情抽屉（工单中心 / IM 客户 360 共用）。
 * 二期升级：AI 副驾驶（总结/知识库起草）、一键快捷宏、分类与标签、父子/合并工单、CSAT 满意度评价。
 */
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import dayjs from 'dayjs'
import {
  Alert,
  Button,
  DatePicker,
  Descriptions,
  Drawer,
  Input,
  InputNumber,
  List,
  Modal,
  Rate,
  Select,
  Space,
  Switch,
  Tag,
  Timeline,
  Typography,
  Upload,
} from 'antd'
import {
  BranchesOutlined,
  CheckOutlined,
  CloseOutlined,
  CommentOutlined,
  LinkOutlined,
  LockOutlined,
  MergeCellsOutlined,
  PaperClipOutlined,
  PlayCircleOutlined,
  RobotOutlined,
  StarOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons'
import { message } from '@/utils/feedback'
import { withBaseUrl } from '@/utils/baseUrl'
import request from '@/utils/request'
import {
  addTicketComment,
  aiDraftTicketReply,
  aiSummarizeTicket,
  applyTicketMacro,
  assignTicket,
  changeTicketStatus,
  createTicket,
  EVENT_KIND_META,
  getTicket,
  listTicketMacros,
  mergeTicket,
  PRIORITY_META,
  rateTicket,
  SOURCE_META,
  STATUS_META,
  TICKET_CATEGORIES,
  updateTicket,
  type Ticket,
  type TicketAttachment,
  type TicketEvent,
  type TicketMacro,
} from '@/api/ticket'
import { formatDateTime } from '@/utils/format'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { isTicketOverdue } from './ticketMeta'

const { Text, Paragraph } = Typography

const PRIORITY_OPTIONS = Object.entries(PRIORITY_META).map(([value, m]) => ({ value, label: m.label }))

function nextActions(status: string): { status: string; label: string; danger?: boolean; icon: React.ReactNode }[] {
  switch (status) {
    case 'open':
      return [
        { status: 'in_progress', label: '开始处理', icon: <PlayCircleOutlined /> },
        { status: 'resolved', label: '标记已解决', icon: <CheckOutlined /> },
        { status: 'closed', label: '直接关闭', danger: true, icon: <CloseOutlined /> },
      ]
    case 'in_progress':
      return [
        { status: 'resolved', label: '标记已解决', icon: <CheckOutlined /> },
        { status: 'closed', label: '关闭', danger: true, icon: <CloseOutlined /> },
      ]
    case 'resolved':
      return [
        { status: 'closed', label: '关闭', icon: <CloseOutlined /> },
        { status: 'in_progress', label: '重新打开', icon: <PlayCircleOutlined /> },
      ]
    case 'closed':
      return [{ status: 'open', label: '重新打开', icon: <PlayCircleOutlined /> }]
    default:
      return []
  }
}

export type TicketDetailDrawerProps = {
  ticketId: number | null
  open: boolean
  onClose: () => void
  /** 状态/评论/保存后回调（刷新列表/360） */
  onChanged?: () => void
  /** 跳转到其他关联工单（父/子/合并主单） */
  onOpenTicket?: (id: number) => void
  width?: number
}

export default function TicketDetailDrawer({
  ticketId,
  open,
  onClose,
  onChanged,
  onOpenTicket,
  width = 620,
}: TicketDetailDrawerProps) {
  const { t } = useTranslation()
  const userMap = useUserNameMap()
  const assigneeOptions = useMemo(
    () => [
      { value: 0, label: t('未指派') },
      ...Object.entries(userMap).map(([id, name]) => ({ value: Number(id), label: name })),
    ],
    [t, userMap],
  )
  const categoryOptions = useMemo(
    () => TICKET_CATEGORIES.map((c) => ({ value: c, label: t(c) })),
    [t],
  )

  const [detail, setDetail] = useState<Ticket | null>(null)
  const [events, setEvents] = useState<TicketEvent[]>([])
  const [children, setChildren] = useState<Ticket[]>([])
  const [parentTk, setParentTk] = useState<Ticket | null>(null)
  const [mergedIntoTk, setMergedIntoTk] = useState<Ticket | null>(null)
  const [macros, setMacros] = useState<TicketMacro[]>([])

  const activeTicketId = open ? ticketId : null
  const [prevActiveTicketId, setPrevActiveTicketId] = useState<number | null>(activeTicketId)
  const [loading, setLoading] = useState(Boolean(activeTicketId))
  const [actionLoading, setActionLoading] = useState(false)
  const [comment, setComment] = useState('')
  const [isInternalNote, setIsInternalNote] = useState(false)
  const [pendingAttachments, setPendingAttachments] = useState<TicketAttachment[]>([])
  const [uploadingAtt, setUploadingAtt] = useState(false)
  const [hideInternal, setHideInternal] = useState(false)
  const [statusNote, setStatusNote] = useState('')

  // AI Copilot state
  const [aiSummarizing, setAiSummarizing] = useState(false)
  const [aiDrafting, setAiDrafting] = useState(false)
  const [draftTone, setDraftTone] = useState<'professional' | 'warm' | 'concise'>('professional')
  const [kbRefs, setKbRefs] = useState<{ document_id: number; title: string; score: number }[]>([])

  // Sub-ticket & Merge state
  const [subTitle, setSubTitle] = useState('')
  const [subCreating, setSubCreating] = useState(false)
  const [mergeOpen, setMergeOpen] = useState(false)
  const [mergeTargetId, setMergeTargetId] = useState<number | null>(null)
  const [mergeNote, setMergeNote] = useState('')

  // CSAT Rating state
  const [ratingScore, setRatingScore] = useState<number>(5)
  const [ratingComment, setRatingComment] = useState('')
  const [ratingSaving, setRatingSaving] = useState(false)

  const onCloseRef = useRef(onClose)
  useLayoutEffect(() => {
    onCloseRef.current = onClose
  }, [onClose])

  if (activeTicketId !== prevActiveTicketId) {
    setPrevActiveTicketId(activeTicketId)
    setComment('')
    setStatusNote('')
    setKbRefs([])
    if (activeTicketId) {
      setLoading(true)
    } else {
      setLoading(false)
      setDetail(null)
      setEvents([])
      setChildren([])
      setParentTk(null)
      setMergedIntoTk(null)
    }
  }

  function parseEventAttachments(raw?: string): TicketAttachment[] {
    if (!raw) return []
    try {
      const arr = JSON.parse(raw)
      return Array.isArray(arr) ? arr : []
    } catch {
      return []
    }
  }

  async function onUploadAttachment(file: File) {
    setUploadingAtt(true)
    try {
      const fd = new FormData()
      fd.append('file', file)
      const res = (await request.post('/api/v1/files/upload', fd, {
        headers: { 'Content-Type': 'multipart/form-data' },
      })) as { id?: number; original_name?: string; name?: string; url?: string; size?: number; mime_type?: string }
      const url = res.url || (res.id ? `/api/v1/files/${res.id}/download` : '')
      if (!url) {
        message.error(t('上传返回缺少文件链接'))
        return false
      }
      setPendingAttachments((prev) => [
        ...prev,
        {
          name: res.original_name || res.name || file.name,
          url,
          size: res.size ?? file.size,
          content_type: res.mime_type || file.type,
        },
      ])
      message.success(t('附件已上传'))
    } catch {
      // handled
    } finally {
      setUploadingAtt(false)
    }
    return false
  }

  useEffect(() => {
    if (!activeTicketId) return
    let alive = true
    Promise.all([
      getTicket(activeTicketId),
      listTicketMacros().catch(() => ({ list: [] })),
    ])
      .then(([res, mRes]) => {
        if (!alive) return
        setDetail(res.ticket)
        setEvents(res.events ?? [])
        setChildren(res.children ?? [])
        setParentTk(res.parent ?? null)
        setMergedIntoTk(res.merged_into ?? null)
        setMacros(mRes.list ?? [])
        setRatingScore(res.ticket.rating_score ?? 5)
        setRatingComment(res.ticket.rating_comment ?? '')
      })
      .catch(() => {
        if (!alive) return
        message.error(t('加载工单详情失败'))
        onCloseRef.current()
      })
      .finally(() => {
        if (alive) setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [activeTicketId, t])

  async function refresh(id: number) {
    const res = await getTicket(id)
    setDetail(res.ticket)
    setEvents(res.events ?? [])
    setChildren(res.children ?? [])
    setParentTk(res.parent ?? null)
    setMergedIntoTk(res.merged_into ?? null)
    setRatingScore(res.ticket.rating_score ?? 5)
    setRatingComment(res.ticket.rating_comment ?? '')
    onChanged?.()
  }

  async function onStatus(to: string) {
    if (!detail) return
    setActionLoading(true)
    try {
      await changeTicketStatus(detail.id, to, statusNote)
      message.success(t('状态已更新'))
      setStatusNote('')
      await refresh(detail.id)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('状态更新失败'))
    } finally {
      setActionLoading(false)
    }
  }

  async function onAssignSelf() {
    if (!detail) return
    setActionLoading(true)
    try {
      const { store } = await import('@/store')
      const me = store.getState().auth.userInfo?.id
      if (!me) {
        message.error(t('未登录'))
        return
      }
      await assignTicket(detail.id, me)
      message.success(t('已认领'))
      await refresh(detail.id)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('认领失败'))
    } finally {
      setActionLoading(false)
    }
  }

  async function onAssignTo(assigneeId: number) {
    if (!detail) return
    setActionLoading(true)
    try {
      await assignTicket(detail.id, assigneeId)
      message.success(assigneeId ? t('已指派处理人') : t('已取消指派'))
      await refresh(detail.id)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('指派失败'))
    } finally {
      setActionLoading(false)
    }
  }

  async function onComment() {
    if (!detail || (!comment.trim() && pendingAttachments.length === 0)) return
    setActionLoading(true)
    try {
      await addTicketComment(detail.id, comment.trim(), {
        is_internal: isInternalNote,
        attachments: pendingAttachments,
      })
      setComment('')
      setPendingAttachments([])
      setKbRefs([])
      message.success(isInternalNote ? t('内部备注已保存') : t('已评论'))
      await refresh(detail.id)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('评论失败'))
    } finally {
      setActionLoading(false)
    }
  }

  async function onSaveMeta() {
    if (!detail) return
    setActionLoading(true)
    try {
      await updateTicket(detail.id, {
        title: detail.title,
        description: detail.description,
        priority: detail.priority,
        category: detail.category,
        tags: detail.tags ?? [],
        contact_name: detail.contact_name,
        contact_phone: detail.contact_phone,
        due_at: detail.due_at ? detail.due_at : '',
      })
      message.success(t('已保存'))
      await refresh(detail.id)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('保存失败'))
    } finally {
      setActionLoading(false)
    }
  }

  async function onRunMacro(macroId: number) {
    if (!detail) return
    setActionLoading(true)
    try {
      await applyTicketMacro(detail.id, macroId)
      message.success(t('快捷宏已执行'))
      await refresh(detail.id)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('执行宏失败'))
    } finally {
      setActionLoading(false)
    }
  }

  async function onAISummarize() {
    if (!detail) return
    setAiSummarizing(true)
    try {
      const res = await aiSummarizeTicket(detail.id)
      setDetail({ ...detail, ai_summary: res.summary })
      message.success(t('AI 工单总结已生成'))
      onChanged?.()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('AI 总结失败'))
    } finally {
      setAiSummarizing(false)
    }
  }

  async function onAIDraftReply() {
    if (!detail) return
    setAiDrafting(true)
    try {
      const res = await aiDraftTicketReply(detail.id, { tone: draftTone, use_kb: true })
      setIsInternalNote(false)
      setComment(res.draft)
      setKbRefs(res.kb_refs ?? [])
      message.success(t('AI 回复草稿已填入输入框'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('AI 起草回复失败'))
    } finally {
      setAiDrafting(false)
    }
  }

  async function onCreateSubTicket() {
    if (!detail || !subTitle.trim()) return
    setSubCreating(true)
    try {
      await createTicket({
        title: subTitle.trim(),
        priority: detail.priority,
        category: detail.category,
        source: detail.source,
        parent_ticket_id: detail.id,
        contact_name: detail.contact_name,
        contact_phone: detail.contact_phone,
      })
      setSubTitle('')
      message.success(t('子工单已创建'))
      await refresh(detail.id)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('创建子工单失败'))
    } finally {
      setSubCreating(false)
    }
  }

  async function onMergeConfirm() {
    if (!detail || !mergeTargetId) {
      message.warning(t('请输入目标主工单 ID'))
      return
    }
    setActionLoading(true)
    try {
      await mergeTicket(detail.id, mergeTargetId, mergeNote)
      message.success(t('已合并至目标工单'))
      setMergeOpen(false)
      setMergeTargetId(null)
      setMergeNote('')
      await refresh(detail.id)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('合并工单失败'))
    } finally {
      setActionLoading(false)
    }
  }

  async function onSaveRating() {
    if (!detail || !ratingScore) return
    setRatingSaving(true)
    try {
      await rateTicket(detail.id, ratingScore, ratingComment)
      message.success(t('满意度评价已保存'))
      await refresh(detail.id)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('保存评价失败'))
    } finally {
      setRatingSaving(false)
    }
  }

  return (
    <>
      <Drawer
        title={detail ? `${detail.ticket_no} · ${detail.title}` : t('工单详情')}
        open={open}
        onClose={onClose}
        width={width}
        loading={loading}
        destroyOnHidden
        extra={
          detail ? (
            <Space>
              {!detail.merged_into_id && (
                <Button size="small" icon={<MergeCellsOutlined />} onClick={() => setMergeOpen(true)}>
                  {t('合并')}
                </Button>
              )}
              <Button size="small" onClick={() => void onAssignSelf()} loading={actionLoading}>
                {t('认领给我')}
              </Button>
              <Button size="small" type="primary" onClick={() => void onSaveMeta()} loading={actionLoading}>
                {t('保存')}
              </Button>
            </Space>
          ) : null
        }
      >
        {detail ? (
          <Space orientation="vertical" size={16} style={{ width: '100%' }}>
            <Space wrap>
              <Tag color={STATUS_META[detail.status]?.color}>
                {STATUS_META[detail.status]?.label ? t(STATUS_META[detail.status].label) : detail.status}
              </Tag>
              <Tag color={PRIORITY_META[detail.priority]?.color}>
                {PRIORITY_META[detail.priority]?.label ? t(PRIORITY_META[detail.priority].label) : detail.priority}
              </Tag>
              {detail.category ? <Tag color="purple">{detail.category}</Tag> : null}
              <Tag>{SOURCE_META[detail.source] ? t(SOURCE_META[detail.source]) : detail.source}</Tag>
              {isTicketOverdue(detail) ? <Tag color="red">{t('已超时')}</Tag> : null}
              {detail.rating_score ? <Tag color="gold">★ {detail.rating_score}/5</Tag> : null}
            </Space>

            {mergedIntoTk ? (
              <Alert
                type="info"
                showIcon
                title={t('该工单已合并至主工单 {{no}}', { no: mergedIntoTk.ticket_no })}
                action={
                  onOpenTicket ? (
                    <Button size="small" type="link" onClick={() => onOpenTicket(mergedIntoTk.id)}>
                      {t('查看主工单')}
                    </Button>
                  ) : undefined
                }
              />
            ) : null}

            {parentTk ? (
              <Alert
                type="info"
                showIcon
                icon={<LinkOutlined />}
                title={t('关联父工单：{{no}} · {{title}}', { no: parentTk.ticket_no, title: parentTk.title })}
                action={
                  onOpenTicket ? (
                    <Button size="small" type="link" onClick={() => onOpenTicket(parentTk.id)}>
                      {t('查看父工单')}
                    </Button>
                  ) : undefined
                }
              />
            ) : null}

            {/* AI Copilot 副驾驶条 */}
            <div className="ticket-ai-box">
              <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
                <Space size={6}>
                  <RobotOutlined style={{ color: 'var(--c-primary)' }} />
                  <Text strong style={{ fontSize: 13 }}>{t('AI 工单副驾驶')}</Text>
                </Space>
                <Space size={6} wrap>
                  <Select
                    size="small"
                    value={draftTone}
                    onChange={setDraftTone}
                    style={{ width: 96 }}
                    options={[
                      { value: 'professional', label: t('专业礼貌') },
                      { value: 'warm', label: t('亲切安抚') },
                      { value: 'concise', label: t('简明扼要') },
                    ]}
                  />
                  <Button size="small" loading={aiSummarizing} onClick={() => void onAISummarize()}>
                    {t('AI 总结')}
                  </Button>
                  <Button size="small" type="primary" ghost loading={aiDrafting} onClick={() => void onAIDraftReply()}>
                    {t('AI 起草答复')}
                  </Button>
                </Space>
              </Space>
              {detail.ai_summary ? (
                <div className="ticket-ai-summary">{detail.ai_summary}</div>
              ) : null}
            </div>

            {/* 一键快捷宏 */}
            {macros.length > 0 ? (
              <div>
                <Space size={6} wrap>
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    <ThunderboltOutlined /> {t('快捷宏')}：
                  </Text>
                  {macros.map((m) => (
                    <Button
                      key={m.id}
                      size="small"
                      loading={actionLoading}
                      onClick={() => void onRunMacro(m.id)}
                    >
                      {m.name}
                    </Button>
                  ))}
                </Space>
              </div>
            ) : null}

            <Descriptions column={1} size="small">
              <Descriptions.Item label={t('创建')}>
                {`${displayUserName(userMap, detail.creator_user_id)} · ${formatDateTime(detail.created_at)}`}
              </Descriptions.Item>
              <Descriptions.Item label={t('处理人')}>
                <Select
                  size="small"
                  showSearch
                  optionFilterProp="label"
                  value={detail.assignee_user_id || 0}
                  options={assigneeOptions}
                  loading={actionLoading}
                  style={{ minWidth: 160 }}
                  onChange={(v) => void onAssignTo(v)}
                />
              </Descriptions.Item>
              {detail.conversation_public_id ? (
                <Descriptions.Item label={t('IM 会话')}>
                  <a
                    href={withBaseUrl(`/im/desk?cid=${encodeURIComponent(detail.conversation_public_id)}`)}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    {detail.conversation_public_id}
                  </a>
                </Descriptions.Item>
              ) : null}
              {detail.customer_id ? (
                <Descriptions.Item label={t('关联客户 ID')}>
                  <span className="cell-mono">#{detail.customer_id}</span>
                </Descriptions.Item>
              ) : null}
              {detail.due_at ? (
                <Descriptions.Item label={t('解决截止')}>
                  <span style={{ color: isTicketOverdue(detail) ? 'var(--c-error)' : undefined }}>
                    {formatDateTime(detail.due_at)}
                    {isTicketOverdue(detail) ? t('· 已超时') : ''}
                  </span>
                </Descriptions.Item>
              ) : null}
              {detail.first_response_due_at ? (
                <Descriptions.Item label={t('首次响应 (FRT)')}>
                  {detail.first_response_at ? (
                    <Tag color="success">{t('已响应 · {{time}}', { time: formatDateTime(detail.first_response_at) })}</Tag>
                  ) : (
                    <Tag color={dayjs().isAfter(dayjs(detail.first_response_due_at)) ? 'error' : 'processing'}>
                      {t('截止 {{time}}', { time: formatDateTime(detail.first_response_due_at) })}
                    </Tag>
                  )}
                </Descriptions.Item>
              ) : null}
              {detail.escalated_at ? (
                <Descriptions.Item label={t('超时升级')}>
                  <Tag color="volcano">
                    {t('已升级至 {{name}} · {{time}}', {
                      name: displayUserName(userMap, detail.escalated_to_user_id || 0),
                      time: formatDateTime(detail.escalated_at),
                    })}
                  </Tag>
                </Descriptions.Item>
              ) : null}
              {detail.resolve_note ? (
                <Descriptions.Item label={t('解决备注')}>{detail.resolve_note}</Descriptions.Item>
              ) : null}
            </Descriptions>

            <div>
              <Text type="secondary">{t('标题')}</Text>
              <Input
                value={detail.title}
                onChange={(e) => setDetail({ ...detail, title: e.target.value })}
                style={{ marginTop: 4 }}
              />
            </div>
            <div>
              <Text type="secondary">{t('描述')}</Text>
              <Input.TextArea
                rows={4}
                value={detail.description || ''}
                onChange={(e) => setDetail({ ...detail, description: e.target.value })}
                style={{ marginTop: 4 }}
              />
            </div>
            <Space wrap>
              <div>
                <Text type="secondary">{t('优先级')}</Text>
                <br />
                <Select
                  value={detail.priority}
                  options={PRIORITY_OPTIONS.map((o) => ({ ...o, label: t(o.label) }))}
                  style={{ width: 110, marginTop: 4 }}
                  onChange={(v) => setDetail({ ...detail, priority: v })}
                />
              </div>
              <div>
                <Text type="secondary">{t('分类')}</Text>
                <br />
                <Select
                  allowClear
                  value={detail.category || undefined}
                  options={categoryOptions}
                  placeholder={t('选择分类')}
                  style={{ width: 130, marginTop: 4 }}
                  onChange={(v) => setDetail({ ...detail, category: v || '' })}
                />
              </div>
              <div>
                <Text type="secondary">{t('联系人')}</Text>
                <Input
                  value={detail.contact_name || ''}
                  onChange={(e) => setDetail({ ...detail, contact_name: e.target.value })}
                  style={{ width: 115, marginTop: 4, display: 'block' }}
                />
              </div>
              <div>
                <Text type="secondary">{t('电话')}</Text>
                <Input
                  value={detail.contact_phone || ''}
                  onChange={(e) => setDetail({ ...detail, contact_phone: e.target.value })}
                  style={{ width: 135, marginTop: 4, display: 'block' }}
                />
              </div>
              <div>
                <Text type="secondary">{t('截止时间')}</Text>
                <br />
                <DatePicker
                  showTime
                  allowClear
                  value={detail.due_at ? dayjs(detail.due_at) : null}
                  onChange={(v) => setDetail({ ...detail, due_at: v ? v.toISOString() : undefined })}
                  style={{ width: 196, marginTop: 4 }}
                />
              </div>
            </Space>

            <div>
              <Text type="secondary">{t('工单标签')}</Text>
              <Select
                mode="tags"
                style={{ width: '100%', marginTop: 4 }}
                placeholder={t('输入标签后回车（如 VIP、退款、紧急故障）')}
                value={detail.tags ?? []}
                onChange={(v) => setDetail({ ...detail, tags: v })}
              />
            </div>

            {/* 子工单拆分 */}
            <div>
              <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 6 }}>
                <Text strong>
                  <BranchesOutlined /> {t('关联子工单')} ({children.length})
                </Text>
              </Space>
              {children.length > 0 && (
                <Space orientation="vertical" size={4} style={{ width: '100%', marginBottom: 8 }}>
                  {children.map((ch) => (
                    <Space key={ch.id} style={{ width: '100%', justifyContent: 'space-between' }}>
                      <Button
                        type="link"
                        size="small"
                        style={{ padding: 0 }}
                        onClick={() => onOpenTicket?.(ch.id)}
                      >
                        {ch.ticket_no} · {ch.title}
                      </Button>
                      <Tag color={STATUS_META[ch.status]?.color}>
                        {STATUS_META[ch.status] ? t(STATUS_META[ch.status].label) : ch.status}
                      </Tag>
                    </Space>
                  ))}
                </Space>
              )}
              <Space.Compact style={{ width: '100%' }}>
                <Input
                  size="small"
                  placeholder={t('输入子任务标题快速拆分子工单…')}
                  value={subTitle}
                  onChange={(e) => setSubTitle(e.target.value)}
                  onPressEnter={() => void onCreateSubTicket()}
                />
                <Button size="small" loading={subCreating} onClick={() => void onCreateSubTicket()}>
                  {t('建子工单')}
                </Button>
              </Space.Compact>
            </div>

            <div>
              <Text strong>{t('状态流转')}</Text>
              <Input.TextArea
                rows={2}
                placeholder={t('可选备注（解决/关闭时写入解决说明）')}
                value={statusNote}
                onChange={(e) => setStatusNote(e.target.value)}
                style={{ margin: '8px 0' }}
              />
              <Space wrap>
                {nextActions(detail.status).map((a) => (
                  <Button
                    key={a.status}
                    danger={a.danger}
                    icon={a.icon}
                    loading={actionLoading}
                    onClick={() => void onStatus(a.status)}
                  >
                    {t(a.label)}
                  </Button>
                ))}
              </Space>
            </div>

            {/* CSAT 客户满意度评价 */}
            <div className="ticket-csat-box">
              <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
                  <Text strong>
                    <StarOutlined /> {t('客户满意度评价 (CSAT)')}
                  </Text>
                  <Rate value={ratingScore} onChange={setRatingScore} />
                </Space>
                <Space.Compact style={{ width: '100%' }}>
                  <Input
                    size="small"
                    placeholder={t('客户回访评语或改进建议…')}
                    value={ratingComment}
                    onChange={(e) => setRatingComment(e.target.value)}
                  />
                  <Button size="small" type="primary" ghost loading={ratingSaving} onClick={() => void onSaveRating()}>
                    {detail.rating_score ? t('更新评价') : t('记录评价')}
                  </Button>
                </Space.Compact>
              </Space>
            </div>

            <div>
              <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
                <Text strong>
                  <CommentOutlined /> {isInternalNote ? t('内部备注（仅团队可见）') : t('公开回复')}
                </Text>
                <Space size={8}>
                  <LockOutlined />
                  <Text type="secondary" style={{ fontSize: 12 }}>{t('内部备注')}</Text>
                  <Switch size="small" checked={isInternalNote} onChange={setIsInternalNote} />
                </Space>
              </Space>
              {kbRefs.length > 0 && (
                <Space size={[4, 4]} wrap style={{ marginTop: 6 }}>
                  <Text type="secondary" style={{ fontSize: 12 }}>{t('参考知识库')}：</Text>
                  {kbRefs.map((ref) => (
                    <Tag key={ref.document_id} color="cyan" variant="filled">
                      {ref.title}
                    </Tag>
                  ))}
                </Space>
              )}
              <Input.TextArea
                rows={3}
                value={comment}
                onChange={(e) => setComment(e.target.value)}
                placeholder={isInternalNote ? t('记录内部排查结论（不计入首次公开响应）…') : t('补充处理进展或回复客户…')}
                style={{ margin: '8px 0' }}
              />
              {pendingAttachments.length > 0 && (
                <Space wrap size={[6, 6]} style={{ marginBottom: 8 }}>
                  {pendingAttachments.map((att, idx) => (
                    <Tag
                      key={`${att.url}-${idx}`}
                      closable
                      onClose={() => setPendingAttachments((prev) => prev.filter((_, i) => i !== idx))}
                    >
                      <PaperClipOutlined /> {att.name}
                    </Tag>
                  ))}
                </Space>
              )}
              <Space wrap>
                <Upload showUploadList={false} beforeUpload={(f) => onUploadAttachment(f as unknown as File)}>
                  <Button icon={<PaperClipOutlined />} loading={uploadingAtt}>
                    {t('添加附件')}
                  </Button>
                </Upload>
                <Button
                  type="primary"
                  ghost={!isInternalNote}
                  loading={actionLoading}
                  onClick={() => void onComment()}
                >
                  {isInternalNote ? t('保存内部备注') : t('发表回复')}
                </Button>
              </Space>
            </div>

            <div>
              <Space style={{ width: '100%', justifyContent: 'space-between' }}>
                <Text strong>{t('时间线')}</Text>
                <Space size={6}>
                  <Text type="secondary" style={{ fontSize: 12 }}>{t('隐藏内部备注')}</Text>
                  <Switch size="small" checked={hideInternal} onChange={setHideInternal} />
                </Space>
              </Space>
              {events.length === 0 ? (
                <Paragraph type="secondary">{t('暂无事件')}</Paragraph>
              ) : (
                <Timeline
                  style={{ marginTop: 12 }}
                  items={events
                    .filter((ev) => !hideInternal || !ev.is_internal)
                    .map((ev) => {
                      const atts = parseEventAttachments(ev.attachments_json)
                      const meta = EVENT_KIND_META[ev.kind]
                      return {
                        color: ev.is_internal ? 'orange' : ev.kind === 'escalated' ? 'red' : undefined,
                        children: (
                          <div
                            style={
                              ev.is_internal
                                ? {
                                    padding: '6px 10px',
                                    borderRadius: 6,
                                    background: 'rgba(245, 158, 11, 0.08)',
                                    border: '1px solid rgba(245, 158, 11, 0.25)',
                                  }
                                : undefined
                            }
                          >
                            <Space size={4} wrap>
                              <Tag color={meta?.color}>{meta ? t(meta.label) : ev.kind}</Tag>
                              {ev.is_internal && <Tag color="gold" icon={<LockOutlined />}>{t('内部备注')}</Tag>}
                              <Text type="secondary" style={{ fontSize: 12 }}>
                                {`${displayUserName(userMap, ev.by_user_id)} · ${formatDateTime(ev.created_at)}`}
                              </Text>
                            </Space>
                            {ev.content && <div style={{ marginTop: 4, whiteSpace: 'pre-wrap' }}>{ev.content}</div>}
                            {atts.length > 0 && (
                              <Space wrap size={[6, 6]} style={{ marginTop: 6 }}>
                                {atts.map((att, i) => (
                                  <a key={`${att.url}-${i}`} href={att.url} target="_blank" rel="noreferrer">
                                    <Tag icon={<PaperClipOutlined />} color="blue">{att.name}</Tag>
                                  </a>
                                ))}
                              </Space>
                            )}
                          </div>
                        ),
                      }
                    })}
                />
              )}
            </div>
          </Space>
        ) : (
          <List loading={loading} />
        )}
      </Drawer>

      <Modal
        title={t('合并重复工单')}
        open={mergeOpen}
        onCancel={() => setMergeOpen(false)}
        onOk={() => void onMergeConfirm()}
        confirmLoading={actionLoading}
        destroyOnHidden
      >
        <Space orientation="vertical" size={12} style={{ width: '100%', marginTop: 8 }}>
          <Text type="secondary">
            {t('将当前工单合并到目标主工单：当前工单将被关闭并标记已合并，描述与标签会自动汇总至目标主工单。')}
          </Text>
          <div>
            <Text>{t('目标主工单数字 ID（如 TK-12 填 12）')}</Text>
            <InputNumber
              min={1}
              style={{ width: '100%', marginTop: 4 }}
              value={mergeTargetId}
              onChange={(v) => setMergeTargetId(v)}
              placeholder={t('输入目标主工单 ID')}
            />
          </div>
          <div>
            <Text>{t('合并说明（可选）')}</Text>
            <Input.TextArea
              rows={2}
              style={{ marginTop: 4 }}
              value={mergeNote}
              onChange={(e) => setMergeNote(e.target.value)}
              placeholder={t('如：同一客户重复提交的开票申请')}
            />
          </div>
        </Space>
      </Modal>
    </>
  )
}
