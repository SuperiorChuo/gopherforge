import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { Button, Card, Dropdown, Grid, Layout, Popconfirm, Select, Space, Tag, Tooltip, Typography } from 'antd'
import {
  DownloadOutlined,
  FileAddOutlined,
  IdcardOutlined,
  PhoneOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
  SwapOutlined,
  VideoCameraOutlined,
} from '@ant-design/icons'
import type { AgentMentionEvent, CallEvent, SupervisorMetricsEvent } from '@gopherforge/im-sdk-core'
import { message } from '@/utils/feedback'
import GlassSegmented from '@/components/common/GlassSegmented'
import StatusPill from '@/components/common/StatusPill'
import {
  acceptConversation,
  closeConversation,
  editImMessage,
  getAgentMe,
  getConversationVisitor,
  getVisitorHistory,
  inviteImCall,
  listAgentConversations,
  listMessages,
  listOnlineAgents,
  listSkillGroups,
  markAgentRead,
  recallMessage,
  runConversationQA,
  sendAgentAttachment,
  sendAgentCard,
  sendAgentMessage,
  setAgentPresence,
  setVisitorContact,
  summarizeConversation,
  takeoverConversation,
  toggleImReaction,
  transferConversation,
  uploadImAttachment,
  type ImConversation,
  type ImMessage,
  type ImPresence,
  type ImRichCardPayload,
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
  Visitor360InlinePanel,
  VisitorDrawer,
} from './DeskModals'
import {
  exportConversationTranscript,
  newClientMsgId,
  playDingSound,
  PRESENCE_PILL,
  type SavedContacts,
  type Scope,
} from './helpers'
import MessageStream from './MessageStream'
import { useImDeskSocket } from './useImDeskSocket'

const { Content, Sider } = Layout
const { Text } = Typography

export default function ImDeskPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const screens = Grid.useBreakpoint()
  const isWide360 = !!screens.xl
  const [searchParams, setSearchParams] = useSearchParams()
  const deepLinkDone = useRef(false)

  const [list, setList] = useState<ImConversation[]>([])
  const [active, setActive] = useState<ImConversation | null>(null)
  const [messages, setMessages] = useState<ImMessage[]>([])
  const [hasMoreMessages, setHasMoreMessages] = useState(false)
  const [loadingOlder, setLoadingOlder] = useState(false)
  const [loading, setLoading] = useState(false)
  const [qaLoading, setQaLoading] = useState(false)
  const [show360Panel, setShow360Panel] = useState(true)
  const [toggleInternalSeq, setToggleInternalSeq] = useState(0)
  const [scope, setScope] = useState<Scope>('all')
  const [presence, setPresence] = useState<string>('offline')
  const [myUserId, setMyUserId] = useState<number>(0)
  const [replyTo, setReplyTo] = useState<{ seq: number; preview: string } | null>(null)
  const [supMetrics, setSupMetrics] = useState<SupervisorMetricsEvent | null>(null)
  const [activeCall, setActiveCall] = useState<{
    convPid: string
    callId: string
    media: string
    incoming: boolean
    connected: boolean
  } | null>(null)
  const [myUsername, setMyUsername] = useState<string>('')
  const [queueSize, setQueueSize] = useState(0)
  const [botStream, setBotStream] = useState({ typing: false, text: '' })
  const [visitorTypingState, setVisitorTypingState] = useState({ typing: false, preview: '' })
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

  const seedMessagesRef = useRef<(publicId: string, msgs: ImMessage[], lastSeq?: number) => void>(
    () => {},
  )

  const loadMessages = useCallback(
    async (conv: ImConversation) => {
      try {
        const data = await listMessages(conv.public_id, { limit: 100 })
        const loaded = data.messages || []
        setMessages(loaded)
        seedMessagesRef.current(conv.public_id, loaded, data.conversation?.last_seq)
        setHasMoreMessages(!!data.has_more)
        setActive((prev) => ({
          ...(prev && prev.public_id === conv.public_id ? prev : conv),
          ...(data.conversation || conv),
        }))
        try {
          const [card, hist] = await Promise.all([
            getConversationVisitor(conv.public_id),
            getVisitorHistory(conv.public_id).catch(() => ({ list: [] as ImConversation[] })),
          ])
          setVisitorCard(card)
          setVisitorHistory(hist.list || [])
          applySavedFromVisitor(card.visitor)
        } catch {
          setVisitorCard(null)
          setVisitorHistory([])
          applySavedFromVisitor({})
        }
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('加载消息失败'))
      }
    },
    [applySavedFromVisitor, t],
  )

  const loadOlderMessages = useCallback(async () => {
    if (!active || !hasMoreMessages || loadingOlder || messages.length === 0) return
    const firstSeq = messages[0]?.seq
    if (!firstSeq || firstSeq <= 1) {
      setHasMoreMessages(false)
      return
    }
    setLoadingOlder(true)
    try {
      const data = await listMessages(active.public_id, { beforeSeq: firstSeq, limit: 50 })
      const older = data.messages || []
      setHasMoreMessages(!!data.has_more)
      if (older.length > 0) {
        seedMessagesRef.current(active.public_id, older)
        setMessages((prev) => {
          const seen = new Set(prev.map((m) => m.id))
          const fresh = older.filter((m) => !seen.has(m.id))
          return [...fresh, ...prev]
        })
      }
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('加载更早消息失败'))
    } finally {
      setLoadingOlder(false)
    }
  }, [active, hasMoreMessages, loadingOlder, messages, t])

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
        setMyUsername(me.presence?.display_name || me.username || '')
        setPresence(me.presence?.status || 'offline')
        setSkillGroups(me.skill_groups_all || [])
        try {
          const online = await listOnlineAgents()
          if (mounted) setAgents(online.list || [])
        } catch {
          /* ignore */
        }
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

  const handleAgentMention = useCallback(
    (ev: AgentMentionEvent) => {
      message.info(
        t('坐席 #{{from}} 在会话 {{pid}}… 中 @了你：{{preview}}', {
          from: ev.from_agent_id,
          pid: ev.conversation_public_id.slice(0, 8),
          preview: ev.preview.slice(0, 40),
        }),
      )
    },
    [t],
  )

  const handleCallEvent = useCallback(
    (ev: CallEvent) => {
      if (ev.event === 'invite' && ev.caller_role !== 'agent') {
        setActiveCall({
          convPid: ev.conversation_public_id,
          callId: ev.call_id,
          media: ev.media || 'audio',
          incoming: true,
          connected: false,
        })
        message.info(t('收到访客{{m}}通话邀请', { m: ev.media === 'video' ? t('视频') : t('语音') }))
      } else if (ev.event === 'accept') {
        setActiveCall((prev) =>
          prev && prev.callId === ev.call_id ? { ...prev, connected: true } : prev,
        )
      } else if (ev.event === 'reject' || ev.event === 'hangup') {
        setActiveCall((prev) => (prev && prev.callId === ev.call_id ? null : prev))
        message.info(ev.event === 'reject' ? t('对方已拒接通话') : t('通话已结束'))
      }
    },
    [t],
  )

  // 独立 WebSocket 连接管理（基于 @gopherforge/im-sdk-core + @gopherforge/im-sdk-react）
  const { sendTyping, seedActiveMessages, sendCall } = useImDeskSocket({
    active,
    soundOn,
    refreshList,
    markRead,
    playDing,
    setList,
    setActive,
    setMessages,
    onBotStream: setBotStream,
    onVisitorTyping: setVisitorTypingState,
    onAgentMention: handleAgentMention,
    onSupervisorMetrics: setSupMetrics,
    onCallEvent: handleCallEvent,
  })
  useEffect(() => {
    seedMessagesRef.current = seedActiveMessages
  }, [seedActiveMessages])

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
        const recalled: ImMessage = {
          ...m,
          msg_type: 'event',
          content: JSON.stringify({ event: 'recalled', by: 'agent' }),
        }
        seedMessagesRef.current(active.public_id, [recalled])
        setMessages((prev) => prev.map((x) => (x.id === m.id ? recalled : x)))
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('撤回失败'))
      }
    },
    [active, t],
  )

  const onSelect = useCallback(
    async (item: ImConversation) => {
      setReplyTo(null)
      setActive(item)
      await loadMessages(item)
      await markRead(item.public_id)
      void refreshList()
    },
    [loadMessages, markRead, refreshList],
  )

  const onSendText = useCallback(
    async (
      body: string,
      opts?: { visibility?: 'public' | 'internal'; replyToSeq?: number; mentionAgentIds?: number[] },
    ) => {
      if (!active) return
      try {
        const m = await sendAgentMessage(active.public_id, body, newClientMsgId(), opts)
        seedMessagesRef.current(active.public_id, [m])
        setMessages((prev) => (prev.some((x) => x.id === m.id) ? prev : [...prev, m]))
        if (opts?.visibility !== 'internal' && active.status === 'queued') {
          await refreshList()
          await loadMessages(active)
        }
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('发送失败'))
      }
    },
    [active, loadMessages, refreshList, t],
  )

  const handleReplyMessage = useCallback((msg: ImMessage) => {
    setReplyTo({ seq: msg.seq, preview: messagePlainText(msg.content) })
  }, [])

  const handleEditMessage = useCallback(
    async (msg: ImMessage, newText: string) => {
      if (!active) return
      try {
        const updated = await editImMessage(active.public_id, msg.id, newText)
        setMessages((prev) => prev.map((x) => (x.id === updated.id ? updated : x)))
        message.success(t('消息已编辑'))
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('编辑失败'))
      }
    },
    [active, t],
  )

  const handleToggleReaction = useCallback(
    (msg: ImMessage, emoji: string) => {
      if (!active) return
      void toggleImReaction(active.public_id, msg.id, emoji)
        .then((res) => {
          if (res?.message) {
            setMessages((prev) => prev.map((x) => (x.id === res.message.id ? res.message : x)))
          }
        })
        .catch((e: unknown) => {
          message.error(e instanceof Error ? e.message : t('表情回应失败'))
        })
    },
    [active, t],
  )

  const handleStartCall = useCallback(
    async (media: 'audio' | 'video') => {
      if (!active) return
      try {
        const res = await inviteImCall(active.public_id, media)
        setActiveCall({
          convPid: active.public_id,
          callId: res.call_id,
          media: res.media || media,
          incoming: false,
          connected: false,
        })
        message.success(t('已向访客发送{{m}}通话邀请', { m: media === 'video' ? t('视频') : t('语音') }))
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('发起通话失败'))
      }
    },
    [active, t],
  )

  const onSendCard = useCallback(
    async (card: ImRichCardPayload) => {
      if (!active) return
      try {
        const m = await sendAgentCard(active.public_id, card, newClientMsgId())
        seedMessagesRef.current(active.public_id, [m])
        setMessages((prev) => (prev.some((x) => x.id === m.id) ? prev : [...prev, m]))
      } catch (e: unknown) {
        message.error(e instanceof Error ? e.message : t('发送卡片失败'))
      }
    },
    [active, t],
  )

  const handleTypingChange = useCallback(
    (typing: boolean) => {
      if (!active) return
      sendTyping(active.public_id, typing)
    },
    [active, sendTyping],
  )

  const onPickFile = useCallback(
    async (file: File) => {
      if (!active) return false
      try {
        const att = await uploadImAttachment(file)
        const m = await sendAgentAttachment(active.public_id, att, newClientMsgId())
        seedMessagesRef.current(active.public_id, [m])
        setMessages((prev) => (prev.some((x) => x.id === m.id) ? prev : [...prev, m]))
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

  async function onRunQA() {
    if (!active) return
    setQaLoading(true)
    try {
      const data = await runConversationQA(active.public_id)
      setActive((prev) => (prev ? { ...prev, ...data.conversation } : data.conversation))
      message.success(t('AI 质检完成：{{score}} 分', { score: data.qa.score }))
      void refreshList()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('AI 质检失败'))
    } finally {
      setQaLoading(false)
    }
  }

  async function onTakeover() {
    if (!active) return
    setLoading(true)
    try {
      const conv = await takeoverConversation(active.public_id, t('主管接管'))
      setActive(conv)
      message.success(t('已强接该会话'))
      await refreshList()
      await loadMessages(conv)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('强接失败'))
    } finally {
      setLoading(false)
    }
  }

  // 坐席高频快捷键：Alt+↑/↓ 切换会话，Alt+N 切换内部备注，Alt+E 结束当前会话
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!e.altKey || e.ctrlKey || e.metaKey) return
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        if (list.length === 0) return
        e.preventDefault()
        const idx = list.findIndex((c) => c.public_id === active?.public_id)
        const nextIdx =
          e.key === 'ArrowDown'
            ? idx < 0
              ? 0
              : (idx + 1) % list.length
            : idx <= 0
              ? list.length - 1
              : idx - 1
        const nextConv = list[nextIdx]
        if (nextConv) void onSelect(nextConv)
      } else if (e.key.toLowerCase() === 'n') {
        e.preventDefault()
        setToggleInternalSeq((s) => s + 1)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [active?.public_id, list, onSelect])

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
          {supMetrics ? (
            <Tooltip
              title={t('主管 1s 合帧：入站 {{in}} / 出站 {{out}} · 排队事件 {{q}} · 配额拒流 {{r}}', {
                in: supMetrics.messages_in,
                out: supMetrics.messages_out,
                q: supMetrics.queue_events,
                r: supMetrics.quota_rejects,
              })}
            >
              <Tag variant="filled" color={supMetrics.quota_rejects > 0 ? 'red' : 'blue'}>
                ⚡ {supMetrics.messages_in + supMetrics.messages_out}/s
              </Tag>
            </Tooltip>
          ) : null}
          <Tooltip title={soundOn ? t('关闭新消息提示音') : t('开启新消息提示音')}>
            <Button onClick={toggleSound}>{soundOn ? '🔔' : '🔕'}</Button>
          </Tooltip>
          <Button onClick={() => navigate('/im/stats')}>{t('统计')}</Button>
          <Button onClick={() => navigate('/im/skills')}>{t('技能组')}</Button>
          <Button onClick={() => navigate('/im/sites')}>{t('站点')}</Button>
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
              <Tooltip title={isWide360 ? t('展开/收起右侧客户 360 面板') : t('访客信息与备注')}>
                <Button
                  icon={<IdcardOutlined />}
                  type={isWide360 && show360Panel ? 'primary' : 'default'}
                  ghost={isWide360 && show360Panel}
                  disabled={!active && !isWide360}
                  onClick={() => {
                    if (isWide360) {
                      setShow360Panel((v) => !v)
                    } else {
                      void openVisitorCard()
                    }
                  }}
                >
                  {isWide360 ? t('客户360') : t('访客')}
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
              {active && active.status === 'assigned' && active.agent_user_id && active.agent_user_id !== myUserId ? (
                <Popconfirm
                  title={t('确认从当前坐席强接该会话？将记录主管接管事件')}
                  onConfirm={() => void onTakeover()}
                >
                  <Button icon={<SwapOutlined />} loading={loading}>
                    {t('强接')}
                  </Button>
                </Popconfirm>
              ) : null}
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
              <Tooltip title={t('对当前会话执行 AI 自动质检打分与风险识别')}>
                <Button
                  icon={<SafetyCertificateOutlined />}
                  disabled={!active}
                  loading={qaLoading}
                  onClick={() => void onRunQA()}
                >
                  {t('质检')}
                </Button>
              </Tooltip>
              <Dropdown
                disabled={!active || messages.length === 0}
                menu={{
                  items: [
                    { key: 'md', label: t('导出 Markdown (.md)') },
                    { key: 'txt', label: t('导出纯文本 (.txt)') },
                    { key: 'json', label: t('导出 JSON (.json)') },
                  ],
                  onClick: ({ key }) => {
                    if (active) {
                      exportConversationTranscript(active, messages, key as 'md' | 'txt' | 'json', t)
                    }
                  },
                }}
              >
                <Button icon={<DownloadOutlined />} disabled={!active || messages.length === 0}>
                  {t('导出')}
                </Button>
              </Dropdown>
              <Tooltip title={t('向访客发起语音通话升级')}>
                <Button
                  icon={<PhoneOutlined />}
                  disabled={!active || active.status === 'closed'}
                  onClick={() => void handleStartCall('audio')}
                >
                  {t('语音')}
                </Button>
              </Tooltip>
              <Tooltip title={t('向访客发起视频通话升级')}>
                <Button
                  icon={<VideoCameraOutlined />}
                  disabled={!active || active.status === 'closed'}
                  onClick={() => void handleStartCall('video')}
                >
                  {t('视频')}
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

          {activeCall ? (
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                padding: '8px 16px',
                background: '#ecfdf5',
                borderBottom: '1px solid #a7f3d0',
                fontSize: 13,
              }}
            >
              <span>
                📞{' '}
                {activeCall.connected
                  ? t('正在与访客进行{{m}}通话中…', {
                      m: activeCall.media === 'video' ? t('视频') : t('语音'),
                    })
                  : activeCall.incoming
                    ? t('访客发起{{m}}通话邀请', {
                        m: activeCall.media === 'video' ? t('视频') : t('语音'),
                      })
                    : t('正在等待访客接听{{m}}通话…', {
                        m: activeCall.media === 'video' ? t('视频') : t('语音'),
                      })}
              </span>
              <Space size={8}>
                {activeCall.incoming && !activeCall.connected ? (
                  <Button
                    size="small"
                    type="primary"
                    onClick={() => {
                      sendCall(activeCall.convPid, 'accept', { callId: activeCall.callId })
                      setActiveCall((prev) => (prev ? { ...prev, connected: true } : null))
                    }}
                  >
                    {t('接听')}
                  </Button>
                ) : null}
                <Button
                  size="small"
                  danger
                  onClick={() => {
                    sendCall(
                      activeCall.convPid,
                      activeCall.incoming && !activeCall.connected ? 'reject' : 'hangup',
                      { callId: activeCall.callId, reason: 'agent_hangup' },
                    )
                    setActiveCall(null)
                  }}
                >
                  {activeCall.incoming && !activeCall.connected ? t('拒绝') : t('挂断')}
                </Button>
              </Space>
            </div>
          ) : null}

          <MessageStream
            active={active}
            messages={messages}
            myUserId={myUserId}
            hasMore={hasMoreMessages}
            loadingOlder={loadingOlder}
            onLoadOlder={() => void loadOlderMessages()}
            savedContacts={savedContacts}
            savingContactKey={savingContactKey}
            botTyping={botStream.typing}
            botStreamText={botStream.text}
            visitorTyping={visitorTypingState.typing}
            visitorTypingPreview={visitorTypingState.preview}
            onQuickSaveContact={handleQuickSave}
            onRecall={handleRecall}
            onReply={handleReplyMessage}
            onEdit={handleEditMessage}
            onToggleReaction={handleToggleReaction}
          />

          <ComposerBar
            disabled={!active || active.status === 'closed'}
            conversationPublicId={active?.public_id}
            visitorName={visitorCard?.visitor?.display_name}
            agentName={myUsername}
            siteName={visitorCard?.site_name}
            toggleInternalSeq={toggleInternalSeq}
            replyTo={replyTo}
            onClearReply={() => setReplyTo(null)}
            onlineAgents={agents}
            myUserId={myUserId}
            onSendText={onSendText}
            onSendCard={onSendCard}
            onPickFile={onPickFile}
            onTypingChange={handleTypingChange}
          />

          <div className="im-desk-hint">
            {t('快捷键：Alt+↑/↓ 切换会话 · Alt+N 切换内部备注 · Enter 发送 · Ctrl+V 粘贴截图')} ·{' '}
            <a href="/im/visitor" target="_blank" rel="noreferrer">
              {t('访客 H5')}
            </a>
            {' · '}
            <a href="/im/widget/demo.html" target="_blank" rel="noreferrer">
              {t('埋码演示')}
            </a>
          </div>
        </Content>

        {isWide360 && show360Panel ? (
          <Sider width={320} className="im-desk-360-sider" theme="light">
            <Visitor360InlinePanel
              active={active}
              visitorCard={visitorCard}
              visitorHistory={visitorHistory}
              onRefresh={() => {
                if (active) void loadMessages(active)
              }}
              onVisitorCardUpdated={(card) => setVisitorCard(card)}
              onSavedContactsUpdated={(v) => applySavedFromVisitor(v)}
              onOpenCreateTicket={openCreateTicket}
              onJumpConversation={(pid) => void jumpToConversation(pid)}
            />
          </Sider>
        ) : null}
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
        onClose={() => setVisitorOpen(false)}
        onVisitorCardUpdated={(card) => setVisitorCard(card)}
        onSavedContactsUpdated={(v) => {
          applySavedFromVisitor(v)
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
        }}
      />
    </Card>
  )
}
