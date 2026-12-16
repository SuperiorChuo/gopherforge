import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Button,
  Card,
  Descriptions,
  Drawer,
  Input,
  List,
  Modal,
  Popconfirm,
  Rate,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd'
import { FileAddOutlined, SearchOutlined } from '@ant-design/icons'
import GlassEmpty from '@/components/common/GlassEmpty'
import TicketDetailDrawer from '@/components/ticket/TicketDetailDrawer'
import { message } from '@/utils/feedback'
import { withBaseUrl } from '@/utils/baseUrl'
import { formatDateTime } from '@/utils/format'
import { createTicket, listTickets, STATUS_META, type Ticket } from '@/api/ticket'
import {
  searchImMessages,
  setVisitorBan,
  setVisitorContact,
  setVisitorNote,
  setVisitorTags,
  type ImConversation,
  type ImMessageHit,
  type ImPresence,
  type ImSkillGroup,
  type ImVisitorCard,
} from '@/api/im'
import { ctxStr, parseQAReport, renderContent, statusColor } from './helpers'

const { Text } = Typography

// ---- 1. 转接会话弹窗 ----

type TransferModalProps = {
  open: boolean
  openSeq: number
  loading: boolean
  agents: ImPresence[]
  myUserId: number
  skillGroups: ImSkillGroup[]
  defaultSkillGroupId?: number
  onCancel: () => void
  onSubmit: (payload: { target?: number; skillGroupId?: number; note: string }) => Promise<void>
}

function TransferModalBody({
  loading,
  agents,
  myUserId,
  skillGroups,
  defaultSkillGroupId,
  onCancel,
  onSubmit,
}: Omit<TransferModalProps, 'open' | 'openSeq'>) {
  const { t } = useTranslation()
  const [target, setTarget] = useState<number | undefined>()
  const [sgId, setSgId] = useState<number | undefined>(defaultSkillGroupId)
  const [note, setNote] = useState('')

  return (
    <Modal
      title={t('转接会话')}
      open
      onCancel={onCancel}
      onOk={() => void onSubmit({ target, skillGroupId: sgId, note })}
      confirmLoading={loading}
      okText={target ? t('转给坐席') : t('退回排队')}
    >
      <Space orientation="vertical" style={{ width: '100%' }} size={12}>
        <div>
          <Text type="secondary">{t('目标坐席（不选则退回排队）')}</Text>
          <Select
            allowClear
            style={{ width: '100%', marginTop: 4 }}
            placeholder={t('选择在线/示忙坐席')}
            value={target}
            onChange={setTarget}
            options={agents
              .filter((a) => a.agent_user_id !== myUserId)
              .map((a) => ({
                label: t('{{a}} · {{b}} · 负载 {{n}}', {
                  a: a.display_name || a.agent_user_id,
                  b: a.status,
                  n: a.assigned_count ?? 0,
                }),
                value: a.agent_user_id,
              }))}
          />
        </div>
        <div>
          <Text type="secondary">{t('技能组（可选，退回排队时生效）')}</Text>
          <Select
            allowClear
            style={{ width: '100%', marginTop: 4 }}
            placeholder={t('保持原技能组')}
            value={sgId}
            onChange={setSgId}
            options={skillGroups.map((g) => ({ label: `${g.name} (${g.strategy})`, value: g.id }))}
          />
        </div>
        <div>
          <Text type="secondary">{t('备注')}</Text>
          <Input.TextArea
            style={{ marginTop: 4 }}
            rows={2}
            value={note}
            onChange={(e) => setNote(e.target.value)}
            placeholder={t('转接说明，将记入系统事件')}
          />
        </div>
      </Space>
    </Modal>
  )
}

export function TransferModal(props: TransferModalProps) {
  if (!props.open) return null
  return <TransferModalBody key={props.openSeq} {...props} />
}

// ---- 2. 访客信息抽屉 ----

type VisitorDrawerProps = {
  open: boolean
  active: ImConversation | null
  visitorCard: ImVisitorCard | null
  visitorHistory: ImConversation[]
  onClose: () => void
  onVisitorCardUpdated: (card: ImVisitorCard) => void
  onSavedContactsUpdated: (v: { phone?: string; email?: string; wechat?: string }) => void
  onOpenCreateTicket: () => void
  onJumpConversation: (publicId: string) => void
}

function parseVisitorTags(raw?: string): string[] {
  if (!raw) return []
  try {
    const arr = JSON.parse(raw)
    if (Array.isArray(arr)) {
      return arr.filter((x): x is string => typeof x === 'string' && x.trim().length > 0)
    }
  } catch {
    /* ignore */
  }
  return []
}

const PRESET_VISITOR_TAGS = ['VIP', '高意向', '老客户', '待回访', '投诉预警']

function VisitorDrawerContent({
  active,
  visitorCard,
  visitorHistory,
  onVisitorCardUpdated,
  onSavedContactsUpdated,
  onOpenCreateTicket,
  onJumpConversation,
}: Omit<VisitorDrawerProps, 'open' | 'onClose'> & { visitorCard: ImVisitorCard }) {
  const { t } = useTranslation()
  const [nameDraft, setNameDraft] = useState(visitorCard.visitor.display_name || '')
  const [phoneDraft, setPhoneDraft] = useState(visitorCard.visitor.phone || '')
  const [emailDraft, setEmailDraft] = useState(visitorCard.visitor.email || '')
  const [wechatDraft, setWechatDraft] = useState(visitorCard.visitor.wechat || '')
  const [noteDraft, setNoteDraft] = useState(visitorCard.visitor.note || '')
  const [tagsDraft, setTagsDraft] = useState<string[]>(() => parseVisitorTags(visitorCard.visitor.tags))
  const [tagsSaving, setTagsSaving] = useState(false)
  const [contactSaving, setContactSaving] = useState(false)
  const [noteSaving, setNoteSaving] = useState(false)
  const activePublicId = active?.public_id
  const [linkedTicketsState, setLinkedTicketsState] = useState<{ pid: string; list: Ticket[] }>({
    pid: '',
    list: [],
  })
  const [ticketDetailId, setTicketDetailId] = useState<number | null>(null)
  const linkedTickets =
    activePublicId && linkedTicketsState.pid === activePublicId ? linkedTicketsState.list : []

  useEffect(() => {
    if (!activePublicId) return
    let alive = true
    listTickets({ conversation_public_id: activePublicId, page: 1, page_size: 10 })
      .then((res) => {
        if (alive) setLinkedTicketsState({ pid: activePublicId, list: res.list || [] })
      })
      .catch(() => {
        if (alive) setLinkedTicketsState({ pid: activePublicId, list: [] })
      })
    return () => {
      alive = false
    }
  }, [activePublicId])

  async function onSaveTags(nextTags: string[]) {
    if (!active) return
    setTagsDraft(nextTags)
    setTagsSaving(true)
    try {
      const res = await setVisitorTags(active.public_id, nextTags)
      const saved = res.tags || nextTags
      setTagsDraft(saved)
      onVisitorCardUpdated({
        ...visitorCard,
        visitor: { ...visitorCard.visitor, tags: JSON.stringify(saved) },
      })
      message.success(t('标签已更新'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('保存标签失败'))
    } finally {
      setTagsSaving(false)
    }
  }

  async function onSaveNote() {
    if (!active) return
    setNoteSaving(true)
    try {
      await setVisitorNote(active.public_id, noteDraft)
      message.success(t('备注已保存'))
      onVisitorCardUpdated({
        ...visitorCard,
        visitor: { ...visitorCard.visitor, note: noteDraft },
      })
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('保存备注失败'))
    } finally {
      setNoteSaving(false)
    }
  }

  async function onSaveContact() {
    if (!active) return
    setContactSaving(true)
    try {
      const phone = phoneDraft.trim()
      const email = emailDraft.trim()
      const wechat = wechatDraft.trim()
      const res = await setVisitorContact(active.public_id, {
        display_name: nameDraft.trim() || undefined,
        phone: phone || undefined,
        email: email || undefined,
        wechat: wechat || undefined,
        clear_phone: !phone && !!visitorCard.visitor.phone,
        clear_email: !email && !!visitorCard.visitor.email,
        clear_wechat: !wechat && !!visitorCard.visitor.wechat,
      })
      message.success(t('联系方式已保存'))
      onSavedContactsUpdated(res.visitor)
      onVisitorCardUpdated({
        ...visitorCard,
        visitor: {
          ...visitorCard.visitor,
          ...res.visitor,
          display_name: res.visitor.display_name || visitorCard.visitor.display_name,
        },
      })
      setNameDraft(res.visitor.display_name || '')
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('保存联系方式失败'))
    } finally {
      setContactSaving(false)
    }
  }

  async function onToggleBan() {
    if (!active) return
    const next = !visitorCard.visitor.banned
    try {
      await setVisitorBan(active.public_id, next)
      onVisitorCardUpdated({
        ...visitorCard,
        visitor: { ...visitorCard.visitor, banned: next },
      })
      message.success(next ? t('已拉黑该访客') : t('已解除拉黑'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('操作失败'))
    }
  }

  const ctx = visitorCard.context || {}
  const pageUrl = ctxStr(ctx, 'page_url', 'page')
  const pageTitle = ctxStr(ctx, 'page_title')
  const referrer = ctxStr(ctx, 'referrer')
  const origin = ctxStr(ctx, 'parent_origin')
  const ip = ctxStr(ctx, 'client_ip')
  const ipLoc = ctxStr(ctx, 'ip_location')
  const hasSource = !!(pageUrl || pageTitle || referrer || origin || ip)
  const qaCard = parseQAReport(active?.qa_report)

  return (
    <Space orientation="vertical" size={14} style={{ width: '100%' }}>
      {qaCard ? (
        <Card
          size="small"
          title={
            <Space size={6}>
              <span>{t('AI 质检评分卡')}</span>
              <Tag
                variant="filled"
                color={qaCard.risk_level === 'high' ? 'red' : qaCard.risk_level === 'medium' ? 'orange' : 'green'}
              >
                {qaCard.score} {t('分')} ·{' '}
                {qaCard.risk_level === 'high'
                  ? t('高风险')
                  : qaCard.risk_level === 'medium'
                    ? t('中风险')
                    : t('低风险')}
              </Tag>
            </Space>
          }
        >
          <Space orientation="vertical" size={6} style={{ width: '100%' }}>
            <Space size={6} wrap>
              <Tag variant="filled">{t('礼貌')} {qaCard.politeness}</Tag>
              <Tag variant="filled">{t('解决')} {qaCard.resolution}</Tag>
              <Tag variant="filled">{t('合规')} {qaCard.compliance}</Tag>
            </Space>
            {qaCard.summary ? <Text style={{ fontSize: 12.5 }}>{qaCard.summary}</Text> : null}
            {qaCard.issues?.length ? (
              <Space size={4} wrap>
                {qaCard.issues.map((iss, idx) => (
                  <Tag key={idx} color="orange" variant="filled" style={{ whiteSpace: 'normal' }}>
                    {iss}
                  </Tag>
                ))}
              </Space>
            ) : null}
          </Space>
        </Card>
      ) : null}
      <Descriptions column={1} size="small" bordered>
        <Descriptions.Item label={t('访客')}>
          {visitorCard.visitor.display_name || t('访客 #{{id}}', { id: visitorCard.visitor.id })}
        </Descriptions.Item>
        <Descriptions.Item label={t('联系电话')}>
          {visitorCard.visitor.phone ? (
            <a href={`tel:${visitorCard.visitor.phone}`}>{visitorCard.visitor.phone}</a>
          ) : (
            <Text type="secondary">{t('未留下')}</Text>
          )}
        </Descriptions.Item>
        <Descriptions.Item label={t('邮箱')}>
          {visitorCard.visitor.email ? (
            <a href={`mailto:${visitorCard.visitor.email}`}>{visitorCard.visitor.email}</a>
          ) : (
            <Text type="secondary">{t('未留下')}</Text>
          )}
        </Descriptions.Item>
        <Descriptions.Item label={t('微信')}>
          {visitorCard.visitor.wechat || <Text type="secondary">{t('未留下')}</Text>}
        </Descriptions.Item>
        <Descriptions.Item label="Guest Key">
          <span className="cell-mono" style={{ fontSize: 12 }}>
            {visitorCard.visitor.guest_key}
          </span>
        </Descriptions.Item>
        {visitorCard.site_name ? (
          <Descriptions.Item label={t('埋码站点')}>{visitorCard.site_name}</Descriptions.Item>
        ) : null}
        <Descriptions.Item label={t('渠道')}>
          {visitorCard.channel || active?.channel || '—'}
        </Descriptions.Item>
        <Descriptions.Item label={t('历史会话')}>
          {t('{{n}} 次', { n: visitorCard.conversation_count })}
        </Descriptions.Item>
        <Descriptions.Item label={t('首次访问')}>
          {formatDateTime(visitorCard.visitor.created_at)}
        </Descriptions.Item>
        <Descriptions.Item label={t('最近活跃')}>
          {formatDateTime(visitorCard.visitor.last_seen_at)}
        </Descriptions.Item>
        {active?.rating_score ? (
          <Descriptions.Item label={t('本次评价')}>
            <Space orientation="vertical" size={4}>
              <Rate disabled value={active.rating_score} />
              {active.rating_comment ? (
                <Text type="secondary">{active.rating_comment}</Text>
              ) : null}
            </Space>
          </Descriptions.Item>
        ) : null}
      </Descriptions>

      {!hasSource ? (
        <Card size="small" title={t('来源 / 地址')}>
          <Text type="secondary">{t('暂无页面来源或 IP 信息（旧会话或未走埋码）')}</Text>
        </Card>
      ) : (
        <Card size="small" title={t('来源 / 地址')}>
          <Descriptions column={1} size="small">
            {pageTitle ? <Descriptions.Item label={t('页面标题')}>{pageTitle}</Descriptions.Item> : null}
            {pageUrl ? (
              <Descriptions.Item label={t('来源页面')}>
                <a href={pageUrl} target="_blank" rel="noreferrer" style={{ wordBreak: 'break-all' }}>
                  {pageUrl}
                </a>
              </Descriptions.Item>
            ) : null}
            {referrer ? (
              <Descriptions.Item label={t('上游来源')}>
                <span style={{ wordBreak: 'break-all' }}>{referrer}</span>
              </Descriptions.Item>
            ) : null}
            {origin ? <Descriptions.Item label={t('站点 Origin')}>{origin}</Descriptions.Item> : null}
            {ip ? (
              <Descriptions.Item label={t('访客 IP')}>
                <span className="cell-mono">{ip}</span>
                {ipLoc ? (
                  <Tag style={{ marginLeft: 8 }} variant="filled">
                    {ipLoc}
                  </Tag>
                ) : null}
              </Descriptions.Item>
            ) : null}
          </Descriptions>
        </Card>
      )}

      <div>
        <Text type="secondary">{t('联系方式（对话可智能识别一键保存，也可手动补录）')}</Text>
        <Input
          style={{ marginTop: 6 }}
          value={nameDraft}
          onChange={(e) => setNameDraft(e.target.value)}
          placeholder={t('称呼')}
          maxLength={64}
        />
        <Input
          style={{ marginTop: 8 }}
          value={phoneDraft}
          onChange={(e) => setPhoneDraft(e.target.value)}
          placeholder={t('手机 / 座机')}
          maxLength={20}
        />
        <Input
          style={{ marginTop: 8 }}
          value={emailDraft}
          onChange={(e) => setEmailDraft(e.target.value)}
          placeholder={t('邮箱')}
          maxLength={128}
        />
        <Input
          style={{ marginTop: 8 }}
          value={wechatDraft}
          onChange={(e) => setWechatDraft(e.target.value)}
          placeholder={t('微信号')}
          maxLength={64}
        />
        <Button
          type="primary"
          style={{ marginTop: 8 }}
          loading={contactSaving}
          onClick={() => void onSaveContact()}
        >
          {t('保存联系方式')}
        </Button>
      </div>

      <Space wrap>
        <Button icon={<FileAddOutlined />} onClick={onOpenCreateTicket}>
          {t('转工单')}
        </Button>
        <Popconfirm
          title={
            visitorCard.visitor.banned
              ? t('解除拉黑该访客？')
              : t('拉黑后该访客无法发起会话和发言，确认？')
          }
          onConfirm={() => void onToggleBan()}
        >
          <Button danger={!visitorCard.visitor.banned}>
            {visitorCard.visitor.banned ? t('解除拉黑') : t('拉黑访客')}
          </Button>
        </Popconfirm>
        {visitorCard.visitor.banned ? (
          <Tag color="red" variant="filled">
            {t('已拉黑')}
          </Tag>
        ) : null}
      </Space>

      <div>
        <Text type="secondary">{t('访客标签（团队可见，输入回车可自定义）')}</Text>
        <Select
          mode="tags"
          style={{ width: '100%', marginTop: 6 }}
          loading={tagsSaving}
          value={tagsDraft}
          onChange={(vals) => void onSaveTags(vals)}
          placeholder={t('添加标签，如 VIP、高意向、投诉预警')}
          options={PRESET_VISITOR_TAGS.map((tag) => ({ value: tag, label: t(tag) }))}
        />
      </div>

      <div>
        <Text type="secondary">{t('坐席备注（团队可见）')}</Text>
        <Input.TextArea
          rows={4}
          style={{ marginTop: 6 }}
          value={noteDraft}
          onChange={(e) => setNoteDraft(e.target.value)}
          placeholder={t('如：VIP 客户 / 已答应回电 / 投诉倾向…')}
          maxLength={2000}
        />
        <Button
          type="primary"
          style={{ marginTop: 8 }}
          loading={noteSaving}
          onClick={() => void onSaveNote()}
        >
          {t('保存备注')}
        </Button>
      </div>

      <Card size="small" title={t('关联工单（{{n}}）', { n: linkedTickets.length })}>
        <List
          size="small"
          dataSource={linkedTickets}
          locale={{ emptyText: <GlassEmpty text="本会话暂无转出工单" compact /> }}
          renderItem={(tk) => {
            const sm = STATUS_META[tk.status] || { label: tk.status, color: 'default' }
            return (
              <List.Item
                style={{ cursor: 'pointer', padding: '6px 2px' }}
                onClick={() => setTicketDetailId(tk.id)}
              >
                <Space size={6} wrap>
                  <span className="cell-mono" style={{ fontSize: 12 }}>
                    {tk.ticket_no}
                  </span>
                  <Tag color={sm.color} variant="filled">
                    {t(sm.label)}
                  </Tag>
                  <Text ellipsis style={{ maxWidth: 180 }}>
                    {tk.title}
                  </Text>
                </Space>
              </List.Item>
            )
          }}
        />
      </Card>

      <div>
        <Text type="secondary">{t('历史会话（近 {{n}} 次）', { n: visitorHistory.length })}</Text>
        <List
          size="small"
          style={{ marginTop: 6, maxHeight: 220, overflow: 'auto' }}
          dataSource={visitorHistory}
          locale={{ emptyText: <GlassEmpty text="暂无历史会话" compact /> }}
          renderItem={(h) => (
            <List.Item
              style={{ cursor: 'pointer', padding: '6px 4px' }}
              onClick={() => onJumpConversation(h.public_id)}
            >
              <Space size={6} wrap>
                <span className="cell-mono" style={{ fontSize: 12 }}>
                  {h.public_id.slice(0, 8)}
                </span>
                <Tag variant="filled" color={statusColor(h.status)}>
                  {h.status}
                </Tag>
                {h.rating_score ? (
                  <Tag variant="filled" color="gold">
                    ★ {h.rating_score}
                  </Tag>
                ) : null}
                <Text type="secondary" style={{ fontSize: 12 }}>
                  {formatDateTime(h.created_at)}
                </Text>
              </Space>
            </List.Item>
          )}
        />
      </div>
      <TicketDetailDrawer
        open={ticketDetailId !== null}
        ticketId={ticketDetailId}
        onClose={() => setTicketDetailId(null)}
        onChanged={() => {
          if (activePublicId) {
            listTickets({ conversation_public_id: activePublicId, page: 1, page_size: 10 })
              .then((res) => setLinkedTicketsState({ pid: activePublicId, list: res.list || [] }))
              .catch(() => {})
          }
        }}
      />
    </Space>
  )
}

export function VisitorDrawer(props: VisitorDrawerProps) {
  const { t } = useTranslation()
  const card = props.visitorCard
  const draftKey = card
    ? `${card.visitor.id}:${card.visitor.phone || ''}:${card.visitor.email || ''}:${card.visitor.wechat || ''}:${card.visitor.tags || ''}`
    : 'loading'

  return (
    <Drawer
      title={t('访客信息')}
      open={props.open}
      onClose={props.onClose}
      width={380}
      destroyOnHidden
    >
      {card ? (
        <VisitorDrawerContent
          key={draftKey}
          active={props.active}
          visitorCard={card}
          visitorHistory={props.visitorHistory}
          onVisitorCardUpdated={props.onVisitorCardUpdated}
          onSavedContactsUpdated={props.onSavedContactsUpdated}
          onOpenCreateTicket={props.onOpenCreateTicket}
          onJumpConversation={props.onJumpConversation}
        />
      ) : (
        <GlassEmpty text="加载中…" compact />
      )}
    </Drawer>
  )
}

export function Visitor360InlinePanel(props: Omit<VisitorDrawerProps, 'open' | 'onClose'> & { onRefresh?: () => void }) {
  const { t } = useTranslation()
  const card = props.visitorCard
  const draftKey = card
    ? `${card.visitor.id}:${card.visitor.phone || ''}:${card.visitor.email || ''}:${card.visitor.wechat || ''}:${card.visitor.tags || ''}`
    : 'empty'

  return (
    <div className="im-desk-360">
      <div className="im-desk-360-head">
        <Text strong>{t('客户 360 信息')}</Text>
        {props.onRefresh && props.active ? (
          <Button type="link" size="small" onClick={props.onRefresh}>
            {t('刷新')}
          </Button>
        ) : null}
      </div>
      <div className="im-desk-360-body">
        {!props.active ? (
          <GlassEmpty text="选择左侧会话查看客户画像与工单" compact />
        ) : card ? (
          <VisitorDrawerContent
            key={draftKey}
            active={props.active}
            visitorCard={card}
            visitorHistory={props.visitorHistory}
            onVisitorCardUpdated={props.onVisitorCardUpdated}
            onSavedContactsUpdated={props.onSavedContactsUpdated}
            onOpenCreateTicket={props.onOpenCreateTicket}
            onJumpConversation={props.onJumpConversation}
          />
        ) : (
          <GlassEmpty text="加载中…" compact />
        )}
      </div>
    </div>
  )
}

// ---- 3. 跨会话消息搜索弹窗 ----

type SearchMessagesModalProps = {
  open: boolean
  onCancel: () => void
  onJumpConversation: (publicId: string) => void
}

export function SearchMessagesModal({
  open,
  onCancel,
  onJumpConversation,
}: SearchMessagesModalProps) {
  const { t } = useTranslation()
  const [searchKw, setSearchKw] = useState('')
  const [searchHits, setSearchHits] = useState<ImMessageHit[]>([])
  const [searching, setSearching] = useState(false)

  async function onSearchMessages() {
    const kw = searchKw.trim()
    if (!kw) return
    setSearching(true)
    try {
      const res = await searchImMessages(kw)
      setSearchHits(res.list || [])
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('搜索失败'))
    } finally {
      setSearching(false)
    }
  }

  return (
    <Modal title={t('搜索会话消息')} open={open} onCancel={onCancel} footer={null} width={640}>
      <Space.Compact block style={{ marginBottom: 12 }}>
        <Input
          placeholder={t('输入关键词，回车搜索（全部会话的文本消息）')}
          value={searchKw}
          onChange={(e) => setSearchKw(e.target.value)}
          onPressEnter={() => void onSearchMessages()}
          autoFocus
        />
        <Button
          type="primary"
          icon={<SearchOutlined />}
          loading={searching}
          onClick={() => void onSearchMessages()}
        >
          {t('搜索')}
        </Button>
      </Space.Compact>
      <List
        size="small"
        style={{ maxHeight: 380, overflow: 'auto' }}
        dataSource={searchHits}
        locale={{
          emptyText: <GlassEmpty text={searchKw ? '无匹配消息' : '输入关键词开始搜索'} compact />,
        }}
        renderItem={(hit) => (
          <List.Item
            style={{ cursor: 'pointer' }}
            onClick={() => onJumpConversation(hit.conversation_public_id)}
          >
            <List.Item.Meta
              title={
                <Space size={6}>
                  <span className="cell-mono" style={{ fontSize: 12 }}>
                    {hit.conversation_public_id.slice(0, 8)}
                  </span>
                  <Tag variant="filled" color={statusColor(hit.conversation_status)}>
                    {hit.conversation_status}
                  </Tag>
                  <Tag variant="filled">{hit.sender_type}</Tag>
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    {formatDateTime(hit.created_at)}
                  </Text>
                </Space>
              }
              description={
                <span style={{ fontSize: 13 }}>{renderContent(hit.content, false, t)}</span>
              }
            />
          </List.Item>
        )}
      />
    </Modal>
  )
}

// ---- 4. 会话转工单弹窗 ----

type CreateTicketModalProps = {
  open: boolean
  openSeq: number
  initialTitle: string
  initialDesc: string
  active: ImConversation | null
  visitorCard: ImVisitorCard | null
  onCancel: () => void
  onCreated: () => void
}

function CreateTicketModalBody({
  initialTitle,
  initialDesc,
  active,
  visitorCard,
  onCancel,
  onCreated,
}: Omit<CreateTicketModalProps, 'open' | 'openSeq'>) {
  const { t } = useTranslation()
  const [title, setTitle] = useState(initialTitle)
  const [desc, setDesc] = useState(initialDesc)
  const [priority, setPriority] = useState('normal')
  const [creating, setCreating] = useState(false)

  async function onCreateTicket() {
    if (!active) return
    const trimmed = title.trim()
    if (!trimmed) {
      message.warning(t('请填写工单标题'))
      return
    }
    setCreating(true)
    try {
      const v = visitorCard?.visitor
      const tk = await createTicket({
        title: trimmed,
        description: desc.trim(),
        priority,
        source: 'im',
        conversation_public_id: active.public_id,
        im_visitor_id: v?.id,
        contact_name: v?.display_name || undefined,
        contact_phone: (v?.phone || '').trim() || undefined,
      })
      message.success(t('已创建工单 {{n}}', { n: tk.ticket_no }))
      onCreated()
      window.open(withBaseUrl(`/ticket?keyword=${encodeURIComponent(tk.ticket_no)}`), '_blank', 'noopener,noreferrer')
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('创建工单失败'))
    } finally {
      setCreating(false)
    }
  }

  return (
    <Modal
      title={t('将会话转为工单')}
      open
      onCancel={onCancel}
      onOk={() => void onCreateTicket()}
      confirmLoading={creating}
      okText={t('创建工单')}
      destroyOnHidden
      width={520}
    >
      <Space orientation="vertical" size={12} style={{ width: '100%' }}>
        <div>
          <Text type="secondary">{t('标题')}</Text>
          <Input
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            maxLength={200}
            style={{ marginTop: 4 }}
          />
        </div>
        <div>
          <Text type="secondary">{t('描述（默认带会话小结 / 最近访客消息）')}</Text>
          <Input.TextArea
            rows={5}
            value={desc}
            onChange={(e) => setDesc(e.target.value)}
            style={{ marginTop: 4 }}
          />
        </div>
        <div>
          <Text type="secondary">{t('优先级')}</Text>
          <Select
            style={{ width: 160, marginTop: 4, display: 'block' }}
            value={priority}
            onChange={setPriority}
            options={[
              { value: 'low', label: t('低') },
              { value: 'normal', label: t('普通') },
              { value: 'high', label: t('高') },
              { value: 'urgent', label: t('紧急') },
            ]}
          />
        </div>
        {active ? (
          <Text type="secondary" style={{ fontSize: 12 }}>
            {t('将关联会话 {{pid}}', { pid: active.public_id })}
            {visitorCard?.visitor?.id ? t(' · 访客 #{{id}}', { id: visitorCard.visitor.id }) : ''}
          </Text>
        ) : null}
      </Space>
    </Modal>
  )
}

export function CreateTicketModal(props: CreateTicketModalProps) {
  if (!props.open) return null
  return <CreateTicketModalBody key={props.openSeq} {...props} />
}
