import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router-dom'
import { Button, Card, Layout, Select, Space, Tag, Tooltip, Typography } from 'antd'
import { FileAddOutlined, IdcardOutlined, SearchOutlined } from '@ant-design/icons'
import { message } from '@/utils/feedback'
import { createLead as createCrmLead, lookupPhone } from '@/api/crm'
import Customer360Panel from '@/components/customer360/Customer360Panel'
import GlassSegmented from '@/components/common/GlassSegmented'
import StatusPill from '@/components/common/StatusPill'
import {
  acceptConversation,
  closeConversation,
  getAgentMe,
  getConversationVisitor,
  getVisitorHistory,
  listAgentConversations,
  listMessages,
  listOnlineAgents,
  listSkillGroups,
  markAgentRead,
  recallMessage,
  sendAgentAttachment,
  sendAgentMessage,
  setAgentPresence,
  setVisitorContact,
  summarizeConversation,
  transferConversation,
  uploadImAttachment,
  type ImConversation,
  type ImMessage,
  type ImPresence,
  type ImSkillGroup,
  type ImVisitorCard,
} from '@/api/im'
import {
  contactKey,
  contactKindLabel,
  formatPhoneDisplay,
  messagePlainText,
  type ContactHit,
} from '@/utils/imContact'
import { useVisibilityInterval } from '@/hooks/useVisibilityInterval'
import ComposerBar from './ComposerBar'
import ConversationSider from './ConversationSider'
import {
  CreateTicketModal,
  SearchMessagesModal,
  TransferModal,
  VisitorDrawer,
} from './DeskModals'
import { playDingSound, PRESENCE_PILL, type SavedContacts, type Scope } from './helpers'
import MessageStream from './MessageStream'
import { useImDeskSocket } from './useImDeskSocket'

const { Sider, Content } = Layout
const { Text } = Typography

export default function ImDeskPage() {
  const { t } = useTranslation()
  const [searchParams, setSearchParams] = useSearchParams()
  const deepLinkDone = useRef(false)

  const [list, setList] = useState<ImConversation[]>([])
  const [active, setActive] = useState<ImConversation | null>(null)
  const [messages, setMessages] = useState<ImMessage[]>([])
  const [loading, setLoading] = useState(false)
  const [scope, setScope] = useState<Scope>('all')
  const [presence, setPresence] = useState<string>('offline')
  const [myUserId, setMyUserId] = useState<number>(0)
  const [queueSize, setQueueSize] = useState(0)
  const [skillGroups, setSkillGroups] = useState<ImSkillGroup[]>([])
  const [filterSg, setFilterSg] = useState<number | undefined>()
  const [closeReason, setCloseReason] = useState('agent')

  // 弹窗与侧栏开关（表单草稿已隔离在对应子组件内）
  const [transferState, setTransferState] = useState({ open: false, seq: 0 })
  const [agents, setAgents] = useState<ImPresence[]>([])
  const [visitorOpen, setVisitorOpen] = useState(false)
  const [visitorCard, setVisitorCard] = useState<ImVisitorCard | null>(null)
  const [visitorHistory, setVisitorHistory] = useState<ImConversation[]>([])
  const [savedContacts, setSavedContacts] = useState<SavedContacts>({
    phone: '',
    email: '',
    wechat: '',
  })
  const [savingContactKey, setSavingContactKey] = useState<string | null>(null)
  const [searchOpen, setSearchOpen] = useState(false)
  const [ticketModal, setTicketModal] = useState({
    open: false,
    seq: 0,
    title: '',
    desc: '',
  })
  const [panelRefresh, setPanelRefresh] = useState(0)
  const [panelCollapsed, setPanelCollapsed] = useState(
    () => typeof window !== 'undefined' && window.innerWidth < 1280,
  )
  const prevXlBroken = useRef<boolean | null>(null)
  const [convertingLead, setConvertingLead] = useState(false)
  const [soundOn, setSoundOn] = useState(() => localStorage.getItem('im_desk_sound') !== 'off')

  const playDing = useCallback(() => playDingSound(), [])

  const applySavedFromVisitor = useCallback(
    (v: { phone?: string; email?: string; wechat?: string }) => {
      setSavedContacts({
        phone: v.phone || '',
        email: v.email || '',
        wechat: v.wechat || '',
      })
    },
    [],
  )

  const refreshList = useCallback(async () => {
    try {
      const data = await listAgentConversations(scope, filterSg)
      setList(data.list || [])
      const queued = (data.list || []).filter((c) => c.status === 'queued').length
      if (scope === 'queue' || scope === 'all') setQueueSize(queued)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('加载会话失败'))
    }
  }, [scope, filterSg, t])

  const loadMessages = useCallback(
    async (conv: ImConversation) => {
      try {
        const data = await listMessages(conv.public_id)
        setMessages(data.messages || [])
        setActive(data.conversation || conv)
        try {
          const card = await getConversationVisitor(conv.public_id)
          applySavedFromVisitor(card.visitor)
        } catch {
          applySavedFromVisitor({})
        }
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('加载消息失败'))
      }
    },
    [applySavedFromVisitor, t],
  )

  const markRead = useCallback(async (publicId: string) => {
    try {
      await markAgentRead(publicId)
    } catch {
      /* 已读失败不打扰坐席 */
    }
  }, [])

  const jumpToConversation = useCallback(
    async (publicId: string) => {
      setSearchOpen(false)
      setVisitorOpen(false)
      const existing = list.find((c) => c.public_id === publicId)
      const target = existing ?? ({ public_id: publicId } as ImConversation)
      setActive(target)
      await loadMessages(target)
    },
    [list, loadMessages],
  )

  useEffect(() => {
    let mounted = true
    ;(async () => {
      try {
        const me = await getAgentMe()
        if (!mounted) return
        setMyUserId(me.user_id)
        setPresence(me.presence?.status || 'offline')
        setSkillGroups(me.skill_groups_all || [])
      } catch {
        try {
          const sg = await listSkillGroups()
          if (mounted) setSkillGroups(sg.list || [])
        } catch {
          /* ignore */
        }
      }
    })()
    return () => {
      mounted = false
    }
  }, [])

  // 兜底会话列表同步：WS 已实时推 conversation.updated/queue.updated，降频至 30s 避免每 5s 冗余轮询
  useVisibilityInterval(() => void refreshList(), 30_000)

  // 深链：/im/desk?cid=<public_id>
  useEffect(() => {
    const cid = searchParams.get('cid')?.trim()
    if (!cid || deepLinkDone.current) return
    deepLinkDone.current = true
    void (async () => {
      try {
        await jumpToConversation(cid)
      } catch {
        /* silent */
      } finally {
        const next = new URLSearchParams(searchParams)
        next.delete('cid')
        setSearchParams(next, { replace: true })
      }
    })()
  }, [jumpToConversation, searchParams, setSearchParams])

  // 独立 WebSocket 连接管理
  useImDeskSocket({
    active,
    soundOn,
    refreshList,
    markRead,
    playDing,
    setActive,
    setMessages,
  })

  const openVisitorCard = useCallback(async () => {
    if (!active) return
    setVisitorOpen(true)
    setVisitorCard(null)
    setVisitorHistory([])
    try {
      const card = await getConversationVisitor(active.public_id)
      setVisitorCard(card)
      applySavedFromVisitor(card.visitor)
      const hist = await getVisitorHistory(active.public_id)
      setVisitorHistory(hist.list || [])
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('加载访客信息失败'))
    }
  }, [active, applySavedFromVisitor, t])

  const openCreateTicket = useCallback(() => {
    if (!active) return
    const v = visitorCard?.visitor
    const name = v?.display_name || ''
    const phone = (v?.phone || '').trim()
    const defaultTitle = name
      ? t('IM 咨询：{{name}}{{phone}}', { name, phone: phone ? ` (${phone})` : '' })
      : t('IM 会话 {{pid}}', { pid: active.public_id.slice(0, 8) })
    let desc = active.summary || ''
    if (!desc) {
      const recent = messages
        .filter((m) => m.sender_type === 'visitor')
        .slice(-6)
        .map((m) => messagePlainText(m.content || ''))
        .filter(Boolean)
      if (recent.length) desc = recent.join('\n')
    }
    setTicketModal((prev) => ({ open: true, seq: prev.seq + 1, title: defaultTitle, desc }))
    if (!visitorCard) void openVisitorCard()
  }, [active, messages, openVisitorCard, t, visitorCard])

  const convertVisitorToLead = useCallback(
    async (card: ImVisitorCard) => {
      const v = card.visitor
      const phone = (v.phone || '').trim()
      setConvertingLead(true)
      try {
        if (phone) {
          const hit = await lookupPhone(phone)
          if (hit.matched === 'customer' && hit.customer) {
            message.info(t('该号码已是客户「{{name}}」，为您跳转', { name: hit.customer.name }))
            window.open(`/crm/customers?keyword=${encodeURIComponent(phone)}`, '_blank')
            return
          }
          if (hit.matched === 'lead' && hit.lead) {
            message.info(t('该号码已有线索「{{name}}」，为您跳转', { name: hit.lead.name }))
            window.open(`/crm/leads?keyword=${encodeURIComponent(phone)}`, '_blank')
            return
          }
        }
        const name = v.display_name || t('IM访客 #{{id}}', { id: v.id })
        const notePieces = [`IM 访客 guest_key=${v.guest_key}`]
        if (v.note) notePieces.push(`坐席备注：${v.note}`)
        await createCrmLead({
          name,
          phone,
          source: 'im',
          im_visitor_id: v.id,
          note: notePieces.join('；'),
        })
        message.success(t('已转入销售线索'))
        setPanelRefresh((n) => n + 1)
        window.open(`/crm/leads?keyword=${encodeURIComponent(phone || name)}`, '_blank')
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('转入失败'))
      } finally {
        setConvertingLead(false)
      }
    },
    [t],
  )

  const onConvertToLeadFromPanel = useCallback(async () => {
    if (!active) return
    let card = visitorCard
    if (!card) {
      try {
        card = await getConversationVisitor(active.public_id)
        setVisitorCard(card)
        applySavedFromVisitor(card.visitor)
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('加载访客失败'))
        return
      }
    }
    await convertVisitorToLead(card)
  }, [active, applySavedFromVisitor, convertVisitorToLead, t, visitorCard])

  const onQuickSaveContact = useCallback(
    async (hit: ContactHit) => {
      if (!active || !hit.value) return
      const key = contactKey(hit)
      setSavingContactKey(key)
      try {
        const body: { phone?: string; email?: string; wechat?: string } = {}
        if (hit.kind === 'phone') body.phone = formatPhoneDisplay(hit.value)
        else if (hit.kind === 'email') body.email = hit.value.trim()
        else body.wechat = hit.value.trim()

        const res = await setVisitorContact(active.public_id, body)
        applySavedFromVisitor(res.visitor)
        setVisitorCard((prev) =>
          prev ? { ...prev, visitor: { ...prev.visitor, ...res.visitor } } : prev,
        )
        setPanelRefresh((n) => n + 1)
        message.success(
          t('已保存{{label}} {{value}}', { label: contactKindLabel(hit.kind), value: hit.value }),
        )
      } catch (e: unknown) {
        message.error(
          e instanceof Error
            ? e.message
            : t('保存{{label}}失败', { label: contactKindLabel(hit.kind) }),
        )
      } finally {
        setSavingContactKey(null)
      }
    },
    [active, applySavedFromVisitor, t],
  )

  const onRecall = useCallback(
    async (m: ImMessage) => {
      if (!active) return
      try {
        await recallMessage(active.public_id, m.id)
        setMessages((prev) =>
          prev.map((x) =>
            x.id === m.id
              ? { ...x, msg_type: 'event', content: JSON.stringify({ event: 'recalled', by: 'agent' }) }
              : x,
          ),
        )
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('撤回失败'))
      }
    },
    [active, t],
  )

  const onSelect = useCallback(
    async (item: ImConversation) => {
      setActive(item)
      await loadMessages(item)
      await markRead(item.public_id)
      void refreshList()
    },
    [loadMessages, markRead, refreshList],
  )

  const onSendText = useCallback(
    async (body: string) => {
      if (!active) return
      try {
        const m = await sendAgentMessage(active.public_id, body, crypto.randomUUID())
        setMessages((prev) => [...prev, m])
        if (active.status === 'queued') {
          await refreshList()
          await loadMessages(active)
        }
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('发送失败'))
      }
    },
    [active, loadMessages, refreshList, t],
  )

  const onPickFile = useCallback(
    async (file: File) => {
      if (!active) return false
      try {
        const att = await uploadImAttachment(file)
        const m = await sendAgentAttachment(active.public_id, att, crypto.randomUUID())
        setMessages((prev) => [...prev, m])
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('上传失败'))
      }
      return false
    },
    [active, t],
  )

  async function onPresenceChange(status: string) {
    try {
      const p = await setAgentPresence(status)
      setPresence(p.status)
      message.success(t('状态：{{status}}', { status: p.status }))
      void refreshList()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('更新状态失败'))
    }
  }

  async function onAccept() {
    if (!active) return
    setLoading(true)
    try {
      const conv = await acceptConversation(active.public_id)
      setActive(conv)
      message.success(t('已接入'))
      await refreshList()
      await loadMessages(conv)
    } finally {
      setLoading(false)
    }
  }

  async function onClose() {
    if (!active) return
    setLoading(true)
    try {
      const conv = await closeConversation(active.public_id, closeReason)
      setActive(conv)
      message.success(t('已结束'))
      await refreshList()
      await loadMessages(conv)
    } finally {
      setLoading(false)
    }
  }

  async function openTransfer() {
    try {
      const data = await listOnlineAgents()
      setAgents(data.list || [])
    } catch {
      setAgents([])
    }
    setTransferState((prev) => ({ open: true, seq: prev.seq + 1 }))
  }

  async function onTransfer(payload: { target?: number; skillGroupId?: number; note: string }) {
    if (!active) return
    setLoading(true)
    try {
      const conv = await transferConversation(active.public_id, {
        target_agent_user_id: payload.target || 0,
        skill_group_id: payload.skillGroupId,
        note: payload.note,
      })
      setActive(conv)
      setTransferState((prev) => ({ ...prev, open: false }))
      message.success(payload.target ? t('已转接坐席') : t('已退回排队'))
      await refreshList()
      await loadMessages(conv)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('转接失败'))
    } finally {
      setLoading(false)
    }
  }

  async function onSummary() {
    if (!active) return
    setLoading(true)
    try {
      const data = await summarizeConversation(active.public_id)
      setActive(data.conversation)
      message.success(t('小结已生成'))
      await loadMessages(data.conversation)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('小结失败'))
    } finally {
      setLoading(false)
    }
  }

  const toggleSound = () => {
    setSoundOn((prev) => {
      localStorage.setItem('im_desk_sound', prev ? 'off' : 'on')
      return !prev
    })
  }

  const title = useMemo(() => {
    if (!active) return t('选择左侧会话')
    const sg = skillGroups.find((g) => g.id === active.skill_group_id)
    return `${t('会话 {{pid}}…', { pid: active.public_id.slice(0, 8) })}${sg ? ` · ${sg.name}` : ''}`
  }, [active, skillGroups, t])

  const handleRefresh = useCallback(() => {
    void refreshList()
  }, [refreshList])

  const handleSelect = useCallback(
    (conv: ImConversation) => {
      void onSelect(conv)
    },
    [onSelect],
  )

  const handleRecall = useCallback(
    (msg: ImMessage) => {
      void onRecall(msg)
    },
    [onRecall],
  )

  const handleQuickSave = useCallback(
    (hit: ContactHit) => {
      void onQuickSaveContact(hit)
    },
    [onQuickSaveContact],
  )

  return (
    <Card
      variant="borderless"
      className="im-desk-card"
      title={t('智能客服 · 坐席工作台')}
      extra={
        <Space wrap>
          <Text type="secondary">{t('我的状态')}</Text>
          <GlassSegmented
            size="sm"
            aria-label={t('我的状态')}
            value={presence}
            onChange={(v) => void onPresenceChange(String(v))}
            options={[
              { label: t('在线'), value: 'online' },
              { label: t('示忙'), value: 'busy' },
              { label: t('离线'), value: 'offline' },
            ]}
          />
          <StatusPill
            tone={(PRESENCE_PILL[presence] ?? PRESENCE_PILL.offline).tone}
            label={(PRESENCE_PILL[presence] ?? PRESENCE_PILL.offline).label}
          />
          <Tag variant="filled" color={queueSize > 0 ? 'orange' : 'default'}>
            {t('排队')} {queueSize}
          </Tag>
          <Tooltip title={soundOn ? t('关闭新消息提示音') : t('开启新消息提示音')}>
            <Button onClick={toggleSound}>{soundOn ? '🔔' : '🔕'}</Button>
          </Tooltip>
          <Button href="/im/stats">{t('统计')}</Button>
          <Button href="/im/skills">{t('技能组')}</Button>
          <Button href="/im/sites">{t('站点')}</Button>
        </Space>
      }
      style={{ flex: 1, minHeight: 0, height: '100%', display: 'flex', flexDirection: 'column' }}
      styles={{ body: { padding: 0, flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' } }}
    >
      <Layout style={{ flex: 1, minHeight: 480, background: 'transparent' }}>
        <ConversationSider
          scope={scope}
          onScopeChange={setScope}
          filterSg={filterSg}
          onFilterSgChange={setFilterSg}
          skillGroups={skillGroups}
          list={list}
          activePublicId={active?.public_id}
          myUserId={myUserId}
          onRefresh={handleRefresh}
          onSelect={handleSelect}
        />

        <Content style={{ display: 'flex', flexDirection: 'column', minWidth: 0 }}>
          <div className="im-desk-head">
            <Space size={8}>
              <Text strong>{title}</Text>
              {active?.rating_score ? (
                <Tooltip title={active.rating_comment || '访客评价'}>
                  <Tag variant="filled" color="gold">
                    ★ {active.rating_score}
                  </Tag>
                </Tooltip>
              ) : null}
            </Space>
            <Space wrap>
              <Tooltip title={t('搜索全部会话消息')}>
                <Button icon={<SearchOutlined />} onClick={() => setSearchOpen(true)}>
                  {t('搜索')}
                </Button>
              </Tooltip>
              <Tooltip title={t('访客信息与备注')}>
                <Button
                  icon={<IdcardOutlined />}
                  disabled={!active}
                  onClick={() => void openVisitorCard()}
                >
                  {t('访客')}
                </Button>
              </Tooltip>
              <Tooltip title={panelCollapsed ? t('展开客户 360') : t('收起客户 360')}>
                <Button onClick={() => setPanelCollapsed((c) => !c)}>
                  {panelCollapsed ? t('客户360') : t('收起360')}
                </Button>
              </Tooltip>
              <Tooltip title={t('从队列手动接入')}>
                <Button
                  disabled={!active || active.status === 'assigned' || active.status === 'closed'}
                  loading={loading}
                  onClick={() => void onAccept()}
                >
                  {t('接入')}
                </Button>
              </Tooltip>
              <Button
                disabled={!active || active.status === 'closed'}
                loading={loading}
                onClick={() => void openTransfer()}
              >
                {t('转接')}
              </Button>
              <Tooltip title={t('调用 AI/本地机器人生成会话小结')}>
                <Button disabled={!active} loading={loading} onClick={() => void onSummary()}>
                  {t('小结')}
                </Button>
              </Tooltip>
              <Tooltip title={t('将会话转为工单跟进（ticket）')}>
                <Button
                  icon={<FileAddOutlined />}
                  disabled={!active}
                  onClick={openCreateTicket}
                >
                  {t('转工单')}
                </Button>
              </Tooltip>
              <Select
                size="small"
                style={{ width: 120 }}
                value={closeReason}
                onChange={setCloseReason}
                options={[
                  { label: t('坐席结束'), value: 'agent' },
                  { label: t('访客结束'), value: 'visitor' },
                  { label: t('超时'), value: 'timeout' },
                  { label: t('系统'), value: 'system' },
                ]}
              />
              <Button
                disabled={!active || active.status === 'closed'}
                loading={loading}
                danger
                onClick={() => void onClose()}
              >
                {t('结束')}
              </Button>
            </Space>
          </div>

          <MessageStream
            active={active}
            messages={messages}
            savedContacts={savedContacts}
            savingContactKey={savingContactKey}
            onQuickSaveContact={handleQuickSave}
            onRecall={handleRecall}
          />

          <ComposerBar
            disabled={!active || active.status === 'closed'}
            onSendText={onSendText}
            onPickFile={onPickFile}
          />

          <div className="im-desk-hint">
            {t(
              '提示：机器人接待中可点「小结」；访客「转人工」后进入排队。右侧客户 360 聚合 CRM / 工单 / 历史 / 通话。',
            )}{' '}
            ·{' '}
            <a href="/im/visitor" target="_blank" rel="noreferrer">
              {t('访客 H5')}
            </a>
            {' · '}
            <a href="/im/widget/demo.html" target="_blank" rel="noreferrer">
              {t('埋码演示')}
            </a>
          </div>
        </Content>

        <Sider
          width={280}
          collapsible
          collapsed={panelCollapsed}
          onCollapse={setPanelCollapsed}
          onBreakpoint={(broken) => {
            if (prevXlBroken.current === null) {
              prevXlBroken.current = broken
              if (broken) setPanelCollapsed(true)
              return
            }
            prevXlBroken.current = broken
            setPanelCollapsed(broken || (typeof window !== 'undefined' && window.innerWidth < 1280))
          }}
          breakpoint="xl"
          collapsedWidth={0}
          trigger={null}
          className="im-desk-360-sider"
          style={panelCollapsed ? { borderInlineStart: 0 } : undefined}
        >
          <Customer360Panel
            conversation={active}
            refreshToken={panelRefresh}
            onJumpConversation={(pid) => void jumpToConversation(pid)}
            onCreateTicket={openCreateTicket}
            onConvertLead={() => void onConvertToLeadFromPanel()}
            onEditVisitor={() => void openVisitorCard()}
          />
        </Sider>
      </Layout>

      <TransferModal
        open={transferState.open}
        openSeq={transferState.seq}
        loading={loading}
        agents={agents}
        myUserId={myUserId}
        skillGroups={skillGroups}
        defaultSkillGroupId={active?.skill_group_id}
        onCancel={() => setTransferState((prev) => ({ ...prev, open: false }))}
        onSubmit={onTransfer}
      />

      <VisitorDrawer
        open={visitorOpen}
        active={active}
        visitorCard={visitorCard}
        visitorHistory={visitorHistory}
        convertingLead={convertingLead}
        onClose={() => setVisitorOpen(false)}
        onVisitorCardUpdated={(card) => setVisitorCard(card)}
        onSavedContactsUpdated={(v) => {
          applySavedFromVisitor(v)
          setPanelRefresh((n) => n + 1)
        }}
        onConvertToLead={async () => {
          if (visitorCard) await convertVisitorToLead(visitorCard)
        }}
        onOpenCreateTicket={openCreateTicket}
        onJumpConversation={(pid) => void jumpToConversation(pid)}
      />

      <SearchMessagesModal
        open={searchOpen}
        onCancel={() => setSearchOpen(false)}
        onJumpConversation={(pid) => void jumpToConversation(pid)}
      />

      <CreateTicketModal
        open={ticketModal.open}
        openSeq={ticketModal.seq}
        initialTitle={ticketModal.title}
        initialDesc={ticketModal.desc}
        active={active}
        visitorCard={visitorCard}
        onCancel={() => setTicketModal((prev) => ({ ...prev, open: false }))}
        onCreated={() => {
          setTicketModal((prev) => ({ ...prev, open: false }))
          setPanelRefresh((n) => n + 1)
        }}
      />
    </Card>
  )
}
