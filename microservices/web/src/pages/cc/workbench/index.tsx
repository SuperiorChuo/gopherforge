import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import {
  Button, Card, Col, Form, Input, List, Modal, Row, Select, Space, Statistic, Tag, Tooltip, Typography,
} from 'antd'
import {
  PhoneOutlined, LoginOutlined, PauseCircleOutlined, LogoutOutlined, ReloadOutlined,
  UserOutlined, ContactsOutlined, DashboardOutlined, FileTextOutlined, MessageOutlined, PlusOutlined,
  LockOutlined, UnlockOutlined, RobotOutlined, ToolOutlined, SwapOutlined, ThunderboltOutlined,
  CloseOutlined, DownOutlined, UpOutlined,
} from '@ant-design/icons'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { message } from '@/utils/feedback'
import { useAppSelector } from '@/hooks/store'
import { usePermission } from '@/hooks/usePermission'
import { useVisibilityInterval } from '@/hooks/useVisibilityInterval'
import request from '@/utils/request'
import { subscribeCcEvents, type CcCallEvent } from '@/utils/ccSocket'
import { useWebPhone, webPhoneStore } from '@/components/cc/webPhoneStore'
import LiveAiCopilotPanel from '@/components/cc/LiveAiCopilotPanel'
import WebPhone from '../console/WebPhone'
import CcCampaignPanel from './CcCampaignPanel'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import { DynamicIslandPill, type DynamicIslandTone } from '@/components/dinggao'
import { notifyTicketStatsRefresh } from '@/components/ticket/ticketMeta'
import {
  listCcAgents, bindCcAgent, setCcAgentStatus, listCcQueues, fsOriginate, listFsChannels,
  lookupCcNumber, listCcCalls, getCcReportOverview, pauseCallRecording, resumeCallRecording,
  listAcdQueues, getCallVoicebotSession, parseVoicebotHandoffEvent, parseVoicebotTurnEvent,
  parseVoicebotToolCallEvent, parseVoicebotBargeInEvent,
  type AcdQueue, type CcAgent, type CcQueue, type CcLookup, type CcCall, type FsChannel,
  type CcVoicebotSession,
} from '@/api/cc'
import {
  createTicket, listTickets, PRIORITY_META, STATUS_META, TICKET_CATEGORIES, type Ticket,
} from '@/api/ticket'
import type { ImConversation } from '@/api/im'

const { Text } = Typography

const AGENT_EXT_KEY = 'cc_agent_ext'

function statusTag(status: string | undefined, t: TFunction) {
  switch (status) {
    case 'Available': return <Tag color="success" variant="filled">{t('签入')}</Tag>
    case 'On Break': return <Tag color="warning" variant="filled">{t('示忙')}</Tag>
    case 'Logged Out': return <Tag variant="filled">{t('签出')}</Tag>
    default: return <Tag variant="filled">{status || t('未知')}</Tag>
  }
}

function dirTag(direction: string, t: TFunction) {
  const out = direction === 'outbound'
  return <Tag color={out ? 'blue' : 'green'} variant="filled">{out ? t('呼出') : t('呼入')}</Tag>
}

function normalizePhone(v?: string) {
  return (v || '').replace(/[\s\-()]/g, '').trim()
}

export default function CcWorkbenchPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [searchParams, setSearchParams] = useSearchParams()
  const { hasPerm } = usePermission()
  const canReadTickets = hasPerm('ticket:read')
  const canAccessIm = hasPerm('im:agent:access')
  const userInfo = useAppSelector((s) => s.auth.userInfo)
  const userId = userInfo?.id ?? 0

  const [agent, setAgent] = useState<CcAgent | null>(null)
  const [extInput, setExtInput] = useState(localStorage.getItem(AGENT_EXT_KEY) || '')
  const [binding, setBinding] = useState(false)
  const [queues, setQueues] = useState<CcQueue[]>([])
  const [statusBusy, setStatusBusy] = useState(false)
  const [optimisticPresence, setOptimisticPresence] = useState<'available' | 'on-break' | 'logged-out' | null>(null)

  const [dialNumber, setDialNumber] = useState('')
  const [lookupNumber, setLookupNumber] = useState('')
  const [lookup, setLookup] = useState<CcLookup | null>(null)
  const [lookupLoading, setLookupLoading] = useState(false)
  const [callerTickets, setCallerTickets] = useState<Ticket[]>([])
  const [callerTicketsTotal, setCallerTicketsTotal] = useState(0)
  const [callerConvs, setCallerConvs] = useState<ImConversation[]>([])
  const [createTicketOpen, setCreateTicketOpen] = useState(false)
  const [creatingTicket, setCreatingTicket] = useState(false)
  const [createTicketForm] = Form.useForm()
  const [calling, setCalling] = useState(false)

  const [myAnswered, setMyAnswered] = useState<number | null>(null)
  const [myAvgSec, setMyAvgSec] = useState<number | null>(null)
  const [myCalls, setMyCalls] = useState<CcCall[]>([])
  const [activeChannels, setActiveChannels] = useState<FsChannel[]>([])
  const [pausedOverrides, setPausedOverrides] = useState<Record<string, boolean>>({})
  const [privacyBusyId, setPrivacyBusyId] = useState<string | null>(null)
  const [viewMode, setViewMode] = useState<'desk' | 'campaigns'>('desk')
  const [acdQueues, setAcdQueues] = useState<AcdQueue[]>([])
  const [botHandoffSession, setBotHandoffSession] = useState<CcVoicebotSession | null>(null)
  const [botBannerCollapsed, setBotBannerCollapsed] = useState(false)
  const [dismissedBotKey, setDismissedBotKey] = useState('')
  const phone = useWebPhone()

  const myExt = agent?.extension || ''
  const lastRingRef = useRef<string>('')
  const lookupReqIdRef = useRef(0)
  const lastHandledPopRef = useRef<string>('')
  const botSessionReqIdRef = useRef(0)
  const unmountedRef = useRef(false)

  useEffect(() => {
    unmountedRef.current = false
    return () => {
      unmountedRef.current = true
    }
  }, [])

  const loadAgent = useCallback(async () => {
    try {
      const res = await listCcAgents()
      const mine = (res.list ?? []).find((a) => a.user_id === userId) || null
      setAgent(mine)
      if (mine) {
        setExtInput(mine.extension)
        localStorage.setItem(AGENT_EXT_KEY, mine.extension)
      }
    } catch {
      /* silent */
    }
  }, [userId])

  const loadQueues = useCallback(async () => {
    try {
      const res = await listCcQueues()
      setQueues(res.list ?? [])
      setOptimisticPresence(null)
    } catch {
      setQueues([])
    }
  }, [])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (!active) return
      void loadAgent()
      void loadQueues()
      void listAcdQueues({ silent: true })
        .then((res) => {
          if (active) setAcdQueues(res.list ?? [])
        })
        .catch(() => {
          if (active) setAcdQueues([])
        })
    })
    return () => {
      active = false
    }
  }, [loadAgent, loadQueues])

  const loadMyStats = useCallback(async (ext: string) => {
    if (!ext) { setMyAnswered(null); setMyAvgSec(null); setMyCalls([]); return }
    try {
      const [ov, calls] = await Promise.all([
        getCcReportOverview({}),
        listCcCalls({ page: 1, page_size: 10, agent_ext: ext }),
      ])
      const mine = (ov.agent_leaderboard ?? []).find((a) => a.agent_ext === ext)
      setMyAnswered(mine?.answered ?? 0)
      setMyAvgSec(mine?.avg_talk_sec ?? 0)
      setMyCalls(calls.list ?? [])
    } catch {
      /* silent */
    }
  }, [])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void loadMyStats(myExt)
    })
    return () => {
      active = false
    }
  }, [myExt, loadMyStats])

  const runLookup = useCallback(async (number: string, options?: { syncUrl?: boolean }) => {
    const n = number.trim()
    if (!n) return
    const reqId = ++lookupReqIdRef.current
    const isCurrent = () => !unmountedRef.current && lookupReqIdRef.current === reqId

    setLookupNumber(n)
    setDialNumber(n)
    setLookupLoading(true)

    if (options?.syncUrl !== false) {
      lastHandledPopRef.current = `${n}::::`
      setSearchParams((prev) => {
        const next = new URLSearchParams(prev)
        next.set('phone', n)
        next.delete('call_id')
        next.delete('callId')
        next.delete('ts')
        next.delete('t')
        return next
      }, { replace: true })
    }

    const ticketsPromise = canReadTickets
      ? listTickets({ keyword: n, page: 1, page_size: 5 }, { silent: true })
          .then((res) => ({ list: res.list ?? [], total: res.total ?? 0 }))
          .catch(() => ({ list: [] as Ticket[], total: 0 }))
      : Promise.resolve({ list: [] as Ticket[], total: 0 })

    const convsPromise = canAccessIm
      ? (request.get('/api/v1/im/agent/conversations', {
          params: { scope: 'all' },
          silent: true,
        }) as Promise<{ list?: ImConversation[] }>)
          .then((res) => res.list ?? [])
          .catch(() => [] as ImConversation[])
      : Promise.resolve([] as ImConversation[])

    try {
      const [lookupRes, ticketRes, convList] = await Promise.all([
        lookupCcNumber(n),
        ticketsPromise,
        convsPromise,
      ])
      if (!isCurrent()) return
      setLookup(lookupRes)
      setCallerTickets(ticketRes.list)
      setCallerTicketsTotal(ticketRes.total)

      const normTarget = normalizePhone(n)
      const ticketConvIds = new Set(
        ticketRes.list
          .map((tk) => tk.conversation_public_id)
          .filter((cid): cid is string => Boolean(cid)),
      )
      const matchedConvs = convList.filter((c) => {
        if (ticketConvIds.has(c.public_id)) return true
        const vp = normalizePhone(c.visitor_phone)
        if (!vp || !normTarget) return false
        return (
          vp === normTarget
          || (normTarget.length >= 7 && (vp.endsWith(normTarget) || normTarget.endsWith(vp)))
        )
      })
      setCallerConvs(matchedConvs.slice(0, 5))
    } catch {
      if (!isCurrent()) return
      message.error(t('识客失败'))
      setLookup(null)
      setCallerTickets([])
      setCallerTicketsTotal(0)
      setCallerConvs([])
    } finally {
      if (isCurrent()) setLookupLoading(false)
    }
  }, [canAccessIm, canReadTickets, setSearchParams, t])

  const urlPhone = (searchParams.get('phone') || '').trim()
  const urlCallId = (searchParams.get('call_id') || searchParams.get('callId') || '').trim()
  const urlPopTs = (searchParams.get('ts') || searchParams.get('t') || '').trim()
  const screenPopKey = urlPhone ? `${urlPhone}::${urlCallId}::${urlPopTs}` : ''

  // 来自弹屏 / 深链 ?phone=（支持重复弹屏及 call_id / ts 触发刷新）
  useEffect(() => {
    if (!urlPhone || screenPopKey === lastHandledPopRef.current) return
    lastHandledPopRef.current = screenPopKey
    void Promise.resolve().then(() => {
      if (unmountedRef.current) return
      setViewMode('desk')
      void runLookup(urlPhone, { syncUrl: false })
    })
  }, [runLookup, screenPopKey, urlPhone])

  const loadActiveChannels = useCallback(async () => {
    try {
      const res = await listFsChannels()
      if (unmountedRef.current) return
      const rows = res.list ?? []
      setActiveChannels(rows)
      const inbound = rows.find(
        (ch: FsChannel) => ch.direction === 'inbound'
          && (ch.callstate === 'RINGING' || ch.callstate === 'EARLY')
          && ch.cid_num,
      )
      const ringKey = inbound ? `${inbound.uuid || ''}:${inbound.cid_num}` : ''
      if (inbound && ringKey !== lastRingRef.current) {
        lastRingRef.current = ringKey
        setViewMode('desk')
        void runLookup(inbound.cid_num)
      }
    } catch {
      /* silent */
    }
  }, [runLookup])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void loadActiveChannels()
    })
    return () => {
      active = false
    }
  }, [loadActiveChannels])

  // 来电振铃与活动通道探测轮询；后台标签页暂停，回前台立即补拉
  useVisibilityInterval(() => {
    void loadActiveChannels()
  }, 5000)

  // 实时 WS 同步：录音隐私暂停/恢复、通话建立/挂断即时刷新活动通道控制条
  useEffect(() => {
    const unsub = subscribeCcEvents((ev: CcCallEvent) => {
      if (ev.type === 'recording.paused' && ev.call_id) {
        setPausedOverrides((prev) => ({ ...prev, [ev.call_id]: true }))
        return
      }
      if (ev.type === 'recording.resumed' && ev.call_id) {
        setPausedOverrides((prev) => ({ ...prev, [ev.call_id]: false }))
        return
      }
      if (ev.type === 'call.hangup' && ev.call_id) {
        setPausedOverrides((prev) => {
          if (!(ev.call_id in prev)) return prev
          const next = { ...prev }
          delete next[ev.call_id]
          return next
        })
        void loadActiveChannels()
        return
      }
      if (ev.type === 'voicebot.handoff') {
        const handed = parseVoicebotHandoffEvent(ev)
        if (handed) {
          setBotHandoffSession(handed)
          setDismissedBotKey('')
          setBotBannerCollapsed(false)
        }
        return
      }
      if (ev.type === 'voicebot.turn') {
        const parsed = parseVoicebotTurnEvent(ev)
        if (parsed) {
          setBotHandoffSession((prev) => {
            if (!prev || prev.call_id !== parsed.call_id) return prev
            return {
              ...prev,
              turn_count: parsed.turn_count ?? prev.turn_count + (parsed.turn?.role === 'assistant' ? 1 : 0),
              turns: parsed.turn ? [...(prev.turns ?? []), parsed.turn] : prev.turns,
            }
          })
        }
        return
      }
      if (ev.type === 'voicebot.tool_call') {
        const parsed = parseVoicebotToolCallEvent(ev)
        if (parsed) {
          setBotHandoffSession((prev) => {
            if (!prev || prev.call_id !== parsed.call_id) return prev
            return {
              ...prev,
              tool_calls: [...(prev.tool_calls ?? []), parsed.tool_call],
            }
          })
        }
        return
      }
      if (ev.type === 'voicebot.barge_in') {
        const parsed = parseVoicebotBargeInEvent(ev)
        if (parsed) {
          setBotHandoffSession((prev) => {
            if (!prev || prev.call_id !== parsed.call_id) return prev
            return {
              ...prev,
              barge_in_count: parsed.barge_in_count ?? prev.barge_in_count + 1,
            }
          })
        }
        return
      }
      if (
        ev.type === 'call.ringing'
        || ev.type === 'call.answered'
        || ev.type === 'call.bridged'
        || ev.type === 'call.hold'
        || ev.type === 'call.unhold'
      ) {
        void loadActiveChannels()
      }
    })
    return unsub
  }, [loadActiveChannels])

  const handleRecordingPrivacyToggle = async (uuid: string, currentlyPaused: boolean) => {
    if (privacyBusyId) return
    setPrivacyBusyId(uuid)
    try {
      const res = currentlyPaused
        ? await resumeCallRecording(uuid)
        : await pauseCallRecording(uuid)
      const nextPaused = Boolean(res?.recording_paused ?? !currentlyPaused)
      setPausedOverrides((prev) => ({ ...prev, [uuid]: nextPaused }))
      webPhoneStore.syncRecordingPaused(uuid, nextPaused)
      message.success(nextPaused ? t('已暂停录音（隐私保护）') : t('已恢复录音'))
    } catch (e) {
      message.error((e as Error)?.message || t('录音隐私控制失败'))
    } finally {
      setPrivacyBusyId(null)
    }
  }

  const openQuickTicketModal = () => {
    createTicketForm.resetFields()
    createTicketForm.setFieldsValue({
      title: lookup?.contact?.name
        ? `${t('来电')} · ${lookup.contact.name} (${lookupNumber})`
        : `${t('来电')} · ${lookupNumber}`,
      priority: 'normal',
      contact_name: lookup?.contact?.name || '',
      contact_phone: lookupNumber,
    })
    setCreateTicketOpen(true)
  }

  const handleQuickCreateTicket = async () => {
    const values = await createTicketForm.validateFields()
    setCreatingTicket(true)
    try {
      const tk = await createTicket({
        title: values.title,
        description: values.description,
        priority: values.priority || 'normal',
        category: values.category,
        source: 'call',
        contact_name: values.contact_name || undefined,
        contact_phone: values.contact_phone || lookupNumber || undefined,
        conversation_public_id: callerConvs[0]?.public_id || undefined,
      })
      message.success(t('已创建 {{n}}', { n: tk.ticket_no }))
      setCreateTicketOpen(false)
      createTicketForm.resetFields()
      notifyTicketStatsRefresh()
      setCallerTickets((prev) => [tk, ...prev.filter((item) => item.id !== tk.id)].slice(0, 5))
      setCallerTicketsTotal((prev) => prev + 1)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('创建工单失败'))
    } finally {
      setCreatingTicket(false)
    }
  }

  async function onBind() {
    const ext = extInput.trim()
    if (!/^[0-9A-Za-z._-]{2,32}$/.test(ext)) {
      message.error(t('分机号 2-32 位，字母数字与 ._-'))
      return
    }
    if (!userId) { message.error(t('未取到当前用户')); return }
    setBinding(true)
    try {
      const a = await bindCcAgent(userId, ext, userInfo?.nickname || userInfo?.username, { silent: true })
      setAgent(a)
      setOptimisticPresence(null)
      localStorage.setItem(AGENT_EXT_KEY, ext)
      message.success(t('已绑定分机 {{ext}}', { ext }))
      void loadQueues()
    } catch (e) {
      const err = e as { response?: { status?: number; data?: { message?: string } }; message?: string }
      const serverMsg = err?.response?.data?.message || err?.message || ''
      if (err?.response?.status === 409 || serverMsg.includes('already bound')) {
        message.error(t('该分机已被其他坐席或租户绑定，请更换分机号'))
      } else {
        message.error(serverMsg || t('绑定失败'))
      }
    } finally {
      setBinding(false)
    }
  }

  async function onStatus(status: 'available' | 'on-break' | 'logged-out') {
    if (!myExt) { message.error(t('请先绑定分机')); return }
    const prevPresence = optimisticPresence
    setOptimisticPresence(status)
    setStatusBusy(true)
    try {
      await setCcAgentStatus(myExt, status)
      message.success(t('状态已更新'))
      setTimeout(() => void loadQueues(), 600)
    } catch (e) {
      setOptimisticPresence(prevPresence)
      message.error((e as Error)?.message || t('设置状态失败'))
    } finally {
      setStatusBusy(false)
    }
  }

  async function onDial() {
    const to = dialNumber.replace(/[^0-9*#+]/g, '')
    if (!to) { message.error(t('请输入被叫号码')); return }
    if (!myExt) { message.error(t('请先绑定分机')); return }
    setCalling(true)
    try {
      await fsOriginate(myExt, to)
      message.success(t('分机 {{ext}} 将振铃，接起后呼出 {{to}}', { ext: myExt, to }))
      void runLookup(to)
    } catch (e) {
      message.error((e as Error)?.message || t('外呼失败'))
    } finally {
      setCalling(false)
    }
  }

  const myQueueRows = useMemo(() => {
    if (!myExt) return []
    const rows: { queue: string; status: string; state: string }[] = []
    for (const q of queues) {
      const a = (q.agents ?? []).find((x) => x.ext === myExt)
      if (a) rows.push({ queue: q.name, status: a.status, state: a.state })
    }
    return rows
  }, [queues, myExt])

  const queuePresence = useMemo<'available' | 'on-break' | 'logged-out' | undefined>(() => {
    const raw = myQueueRows[0]?.status
    if (raw === 'Available') return 'available'
    if (raw === 'On Break') return 'on-break'
    if (raw === 'Logged Out') return 'logged-out'
    return undefined
  }, [myQueueRows])

  const presenceValue = optimisticPresence ?? queuePresence

  const myActiveChannels = useMemo(() => {
    if (!activeChannels.length) return []
    if (!myExt && !phone.activeCallId) return []
    return activeChannels.filter(
      (ch) =>
        (myExt && (ch.cid_num === myExt || ch.dest === myExt))
        || (phone.activeCallId && ch.uuid === phone.activeCallId),
    )
  }, [activeChannels, myExt, phone.activeCallId])

  const activeCallId = phone.activeCallId || myActiveChannels[0]?.uuid || urlCallId || null

  // 通话接通 / 切换时查询关联的 AI 语音机器人交接上下文
  useEffect(() => {
    if (!activeCallId) return
    const reqId = ++botSessionReqIdRef.current
    let alive = true
    void Promise.resolve()
      .then(() => getCallVoicebotSession(activeCallId, { silent: true }))
      .then((res) => {
        if (!alive || botSessionReqIdRef.current !== reqId) return
        if (res?.session) {
          setBotHandoffSession(res.session)
        } else {
          setBotHandoffSession((prev) => (prev && prev.call_id !== activeCallId ? null : prev))
        }
      })
      .catch(() => {
        /* silent */
      })
    return () => {
      alive = false
    }
  }, [activeCallId])

  const acdQueueNameMap = useMemo(
    () => new Map(acdQueues.map((q) => [q.id, q.name])),
    [acdQueues],
  )
  const botSessionKey = botHandoffSession
    ? `${botHandoffSession.call_id}:${botHandoffSession.updated_at || botHandoffSession.id}`
    : ''
  const showBotHandoffBanner = Boolean(botHandoffSession && botSessionKey !== dismissedBotKey)

  const fmtSec = (s?: number | null) => {
    if (s == null) return '—'
    const m = Math.floor(s / 60), sec = s % 60
    return m > 0 ? t('{{m}}分{{s}}秒', { m, s: sec }) : t('{{s}}秒', { s: sec })
  }

  const workbenchTone: DynamicIslandTone = !myExt
    ? 'loading'
    : presenceValue === 'available'
      ? 'live'
      : presenceValue === 'on-break'
        ? 'warning'
        : 'loading'

  return (
    <div className="page-list cc-workbench-page">
      <div style={{ marginBottom: 14, display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 10 }}>
        <GlassSegmented<'desk' | 'campaigns'>
          size="sm"
          aria-label={t('坐席工作台视图')}
          value={viewMode}
          onChange={setViewMode}
          options={[
            { value: 'desk', label: t('话务坐席台') },
            { value: 'campaigns', label: t('外呼任务批次') },
          ]}
        />
      </div>

      {viewMode === 'campaigns' ? (
        <CcCampaignPanel
          agentExt={myExt}
          onDialNumber={(phone) => {
            setDialNumber(phone)
            setViewMode('desk')
            void runLookup(phone)
          }}
        />
      ) : (
      <>
      {showBotHandoffBanner && botHandoffSession && (
        <Card
          size="small"
          variant="borderless"
          style={{
            marginBottom: 16,
            borderLeft: '3px solid var(--c-primary)',
            background: 'linear-gradient(135deg, rgba(59, 130, 246, 0.08), rgba(139, 92, 246, 0.05))',
          }}
          styles={{ body: { padding: botBannerCollapsed ? 0 : '12px 16px' } }}
          title={
            <Space size={8} wrap>
              <RobotOutlined style={{ color: 'var(--c-primary)' }} />
              <span>{t('AI 语音机器人交接摘要')}</span>
              <Tag
                color={
                  botHandoffSession.status === 'handed_off'
                    ? 'gold'
                    : botHandoffSession.status === 'active'
                      ? 'processing'
                      : 'success'
                }
                icon={<SwapOutlined />}
                variant="filled"
                style={{ marginInlineEnd: 0 }}
              >
                {botHandoffSession.status === 'handed_off'
                  ? t('已转人工')
                  : botHandoffSession.status === 'active'
                    ? t('机器人服务中')
                    : t('已结束')}
              </Tag>
            </Space>
          }
          extra={
            <Space size={6} wrap>
              {canReadTickets && botHandoffSession.ticket_id > 0 && (
                <Button
                  size="small"
                  type="primary"
                  icon={<FileTextOutlined />}
                  onClick={() => navigate(`/ticket?id=${botHandoffSession.ticket_id}`)}
                >
                  {t('查看工单 #{{id}}', { id: botHandoffSession.ticket_id })}
                </Button>
              )}
              <Button
                size="small"
                type="text"
                icon={botBannerCollapsed ? <DownOutlined /> : <UpOutlined />}
                onClick={() => setBotBannerCollapsed((prev) => !prev)}
              >
                {botBannerCollapsed ? t('展开') : t('收起')}
              </Button>
              <Button
                size="small"
                type="text"
                icon={<CloseOutlined />}
                aria-label={t('关闭')}
                onClick={() => setDismissedBotKey(botSessionKey)}
              />
            </Space>
          }
        >
          {!botBannerCollapsed && (
            <Row gutter={[16, 12]}>
              <Col xs={24} lg={13}>
                <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                  <Space size={6} wrap>
                    {botHandoffSession.bot_name && (
                      <Tag color="blue" icon={<RobotOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                        {botHandoffSession.bot_name}
                      </Tag>
                    )}
                    {botHandoffSession.handoff_reason && (
                      <Tag color="orange" variant="filled" style={{ marginInlineEnd: 0 }}>
                        {t('交接原因：{{reason}}', { reason: botHandoffSession.handoff_reason })}
                      </Tag>
                    )}
                    {botHandoffSession.handoff_queue_id > 0 && (
                      <Tag variant="filled" style={{ marginInlineEnd: 0 }}>
                        {acdQueueNameMap.get(botHandoffSession.handoff_queue_id)
                          || t('ACD 队列 #{{id}}', { id: botHandoffSession.handoff_queue_id })}
                      </Tag>
                    )}
                  </Space>
                  {botHandoffSession.summary && (
                    <div
                      style={{
                        padding: '8px 10px',
                        borderRadius: 8,
                        background: 'rgba(148, 163, 184, 0.08)',
                        fontSize: 13,
                        lineHeight: 1.6,
                      }}
                    >
                      {botHandoffSession.summary}
                    </div>
                  )}
                  <Space size={6} wrap>
                    {botHandoffSession.caller_number && (
                      <Tag
                        color="geekblue"
                        icon={<PhoneOutlined />}
                        variant="filled"
                        style={{ marginInlineEnd: 0, cursor: 'pointer' }}
                        onClick={() => void runLookup(botHandoffSession.caller_number)}
                      >
                        {botHandoffSession.caller_number}
                      </Tag>
                    )}
                    <Tag variant="filled" style={{ marginInlineEnd: 0 }}>
                      {t('{{n}} 轮对话', { n: botHandoffSession.turn_count ?? 0 })}
                    </Tag>
                    {(botHandoffSession.barge_in_count ?? 0) > 0 && (
                      <Tag color="orange" icon={<ThunderboltOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                        {t('打断 {{n}}', { n: botHandoffSession.barge_in_count })}
                      </Tag>
                    )}
                    {(botHandoffSession.tool_calls ?? []).map((tc, idx) => (
                      <Tooltip
                        key={`${tc.name}-${idx}`}
                        title={
                          tc.result
                            ? `${tc.name}: ${tc.result}`
                            : tc.arguments
                              ? `${tc.name}(${tc.arguments})`
                              : tc.name
                        }
                      >
                        <Tag
                          color={tc.status === 'error' || tc.status === 'failed' ? 'error' : 'purple'}
                          icon={<ToolOutlined />}
                          variant="filled"
                          style={{ marginInlineEnd: 0 }}
                        >
                          {tc.name}
                          {typeof tc.duration_ms === 'number' ? ` · ${tc.duration_ms}ms` : ''}
                        </Tag>
                      </Tooltip>
                    ))}
                  </Space>
                </Space>
              </Col>
              <Col xs={24} lg={11}>
                <div className="cc-workbench-inset" style={{ padding: '8px 10px' }}>
                  <Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 6 }}>
                    {t('机器人近期对话摘录')}
                  </Text>
                  {!(botHandoffSession.turns?.length) ? (
                    <Text type="secondary" style={{ fontSize: 12 }}>{t('暂无对话内容')}</Text>
                  ) : (
                    <Space orientation="vertical" size={4} style={{ width: '100%', maxHeight: 132, overflowY: 'auto' }}>
                      {botHandoffSession.turns.slice(-4).map((turn, idx) => {
                        const isUser = turn.role === 'user' || turn.role === 'customer'
                        return (
                          <div key={idx} style={{ fontSize: 12, lineHeight: 1.5 }}>
                            <Tag
                              color={isUser ? 'default' : 'blue'}
                              variant="filled"
                              style={{ marginInlineEnd: 6, fontSize: 11 }}
                            >
                              {isUser ? t('客户') : t('AI 机器人')}
                            </Tag>
                            {turn.barge_in && (
                              <Tag color="orange" variant="filled" style={{ marginInlineEnd: 6, fontSize: 10 }}>
                                {t('打断')}
                              </Tag>
                            )}
                            <span>{turn.text}</span>
                          </div>
                        )
                      })}
                    </Space>
                  )}
                </div>
              </Col>
            </Row>
          )}
        </Card>
      )}
      <Row gutter={[16, 16]}>
        {/* 左栏：操作台（分机状态 + WebPhone） */}
        <Col xs={24} lg={12}>
          <Card
            title={<Space><UserOutlined />{t('我的状态')}</Space>}
            extra={
              <DynamicIslandPill
                tone={workbenchTone}
                active={statusBusy || calling}
                onClick={() => { void loadQueues(); void loadMyStats(myExt) }}
                ariaLabel={t('刷新')}
                title={t('刷新')}
              />
            }
            variant="borderless"
            styles={{ body: { paddingTop: 12 } }}
          >
            <Space orientation="vertical" size={12} style={{ width: '100%' }}>
              <div>
                <Text type="secondary" style={{ fontSize: 12 }}>{t('坐席分机')}</Text>
                <Space.Compact style={{ width: '100%', marginTop: 4 }}>
                  <Input
                    value={extInput}
                    onChange={(e) => setExtInput(e.target.value)}
                    placeholder={t('如 1001')}
                    prefix={<PhoneOutlined />}
                  />
                  <Button type="primary" loading={binding} onClick={() => void onBind()}>
                    {agent ? t('换绑') : t('绑定')}
                  </Button>
                </Space.Compact>
                {agent
                  ? <Text type="success" style={{ fontSize: 12 }}>{t('已绑定：{{ext}}', { ext: agent.extension })}</Text>
                  : <Text type="warning" style={{ fontSize: 12 }}>{t('未绑定分机，签入前先绑定')}</Text>}
              </div>

              <div>
                <Space style={{ justifyContent: 'space-between', width: '100%' }}>
                  <Text type="secondary" style={{ fontSize: 12 }}>{t('队列签入')}</Text>
                  <Button type="text" size="small" icon={<ReloadOutlined />} onClick={() => void loadQueues()} />
                </Space>
                {myQueueRows.length === 0
                  ? <div style={{ marginTop: 4 }}><Text type="secondary" style={{ fontSize: 12 }}>{t('未加入队列或未绑定')}</Text></div>
                  : (
                    <List size="small" style={{ marginTop: 4 }} dataSource={myQueueRows}
                      renderItem={(row) => (
                        <List.Item style={{ padding: '4px 0' }}>
                          <Space size={6}><Tag>{row.queue}</Tag>{statusTag(row.status, t)}</Space>
                          <Text type="secondary" style={{ fontSize: 12 }}>{row.state}</Text>
                        </List.Item>
                      )} />
                  )}
              </div>

              <GlassSegmented<'available' | 'on-break' | 'logged-out'>
                size="sm"
                aria-label={t('我的状态')}
                disabled={!myExt || statusBusy}
                value={presenceValue}
                onChange={(next) => { void onStatus(next) }}
                options={[
                  { value: 'available', label: t('签入'), icon: <LoginOutlined /> },
                  { value: 'on-break', label: t('示忙'), icon: <PauseCircleOutlined /> },
                  { value: 'logged-out', label: t('签出'), icon: <LogoutOutlined /> },
                ]}
              />

              <div style={{ marginTop: 4 }}>
                <WebPhone embedded />
              </div>

              {myActiveChannels.length > 0 && (
                <div className="cc-workbench-inset">
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 8 }}>
                    <Space size={6}>
                      <PhoneOutlined style={{ color: 'var(--c-success)' }} />
                      <span style={{ fontWeight: 600, fontSize: 13 }}>{t('进行中通话控制')}</span>
                    </Space>
                    <Tooltip title={t('刷新')}>
                      <Button type="text" size="small" icon={<ReloadOutlined />} onClick={() => void loadActiveChannels()} />
                    </Tooltip>
                  </div>
                  <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                    {myActiveChannels.map((ch) => {
                      const peerNum = ch.cid_num === myExt ? ch.dest : ch.cid_num
                      const paused = pausedOverrides[ch.uuid]
                        ?? (phone.activeCallId === ch.uuid ? phone.recordingPaused : undefined)
                        ?? Boolean(ch.recording_paused)
                      return (
                        <div
                          key={ch.uuid}
                          style={{
                            display: 'flex',
                            alignItems: 'center',
                            justifyContent: 'space-between',
                            gap: 8,
                            flexWrap: 'wrap',
                            padding: '6px 8px',
                            borderRadius: 8,
                            background: paused ? 'rgba(245, 158, 11, 0.10)' : 'rgba(148, 163, 184, 0.08)',
                            border: paused ? '1px solid rgba(245, 158, 11, 0.36)' : '1px solid transparent',
                          }}
                        >
                          <Space size={6} wrap>
                            {dirTag(ch.direction, t)}
                            <span className="cell-mono" style={{ fontWeight: 600, fontSize: 13 }}>
                              {peerNum || ch.uuid.slice(0, 8)}
                            </span>
                            {paused && (
                              <Tooltip title={t('PCI/PII 隐私保护：当前通话录音已静音遮蔽')}>
                                <Tag color="warning" icon={<LockOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                                  {t('隐私暂停录音')}
                                </Tag>
                              </Tooltip>
                            )}
                          </Space>
                          <Tooltip title={paused ? t('恢复录音') : t('采集敏感信息时暂停录音（PCI/PII 合规）')}>
                            <Button
                              size="small"
                              type={paused ? 'primary' : 'default'}
                              danger={paused}
                              icon={paused ? <UnlockOutlined /> : <LockOutlined />}
                              loading={privacyBusyId === ch.uuid}
                              onClick={() => void handleRecordingPrivacyToggle(ch.uuid, paused)}
                            >
                              {paused ? t('恢复录音') : t('暂停录音')}
                            </Button>
                          </Tooltip>
                        </div>
                      )
                    })}
                  </Space>
                </div>
              )}

              <div className="cc-workbench-inset">
                <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginBottom: 8, fontWeight: 600, fontSize: 13 }}>
                  <DashboardOutlined />
                  <span>{t('今日')}</span>
                </div>
                {!myExt
                  ? <Text type="secondary" style={{ fontSize: 12 }}>{t('绑定分机后展示')}</Text>
                  : (
                    <Row gutter={8}>
                      <Col xs={12}>
                        <Statistic title={t('接通')} value={myAnswered ?? 0} styles={{ content: { fontSize: 18, color: 'var(--c-primary)', fontVariantNumeric: 'tabular-nums' } }} />
                      </Col>
                      <Col xs={12}>
                        <Statistic title={t('均通')} value={fmtSec(myAvgSec)} styles={{ content: { fontSize: 16, fontVariantNumeric: 'tabular-nums' } }} />
                      </Col>
                    </Row>
                  )}
              </div>
            </Space>
          </Card>
        </Col>

        {/* 右栏：拨号识客与最近话单 */}
        <Col xs={24} lg={12}>
          <Card title={<Space><ContactsOutlined />{t('当前通话 · 识客')}</Space>} variant="borderless" styles={{ body: { paddingTop: 12 } }}>
            <Space.Compact style={{ width: '100%' }}>
              <Input
                value={dialNumber}
                onChange={(e) => setDialNumber(e.target.value)}
                onPressEnter={() => void runLookup(dialNumber)}
                placeholder={t('输入号码：回车识客 / 点呼叫外呼')}
                prefix={<PhoneOutlined />}
                allowClear
              />
              <Button onClick={() => void runLookup(dialNumber)} loading={lookupLoading}>{t('识客')}</Button>
              <Button type="primary" icon={<PhoneOutlined />} loading={calling} onClick={() => void onDial()}>{t('呼叫')}</Button>
            </Space.Compact>

            <div style={{ marginTop: 16 }}>
              {!lookup && !lookupLoading && (
                <GlassEmpty text="输入号码或等待来电查询通讯录与近期通话" compact />
              )}
              {lookup && (
                <Space orientation="vertical" size={12} style={{ width: '100%' }}>
                  <Space wrap style={{ width: '100%', justifyContent: 'space-between' }}>
                    <Space wrap>
                      <Text strong style={{ fontSize: 16, fontVariantNumeric: 'tabular-nums' }}>{lookupNumber}</Text>
                      {lookup.contact && <Tag color="blue" variant="filled">{t('备注：{{name}}', { name: lookup.contact.name })}</Tag>}
                      {lookup.contact?.remark && <Tag variant="filled">{lookup.contact.remark}</Tag>}
                      {!lookup.contact && <Tag variant="filled">{t('陌生号码')}</Tag>}
                    </Space>
                    <Space wrap size={6}>
                      {canReadTickets && (
                        <>
                          <Button
                            size="small"
                            type="primary"
                            icon={<PlusOutlined />}
                            onClick={openQuickTicketModal}
                          >
                            {t('创建工单')}
                          </Button>
                          <Button
                            size="small"
                            icon={<FileTextOutlined />}
                            onClick={() => navigate(`/ticket?keyword=${encodeURIComponent(lookupNumber)}`)}
                          >
                            {t('工单中心')}
                          </Button>
                        </>
                      )}
                      {canAccessIm && (
                        <Button
                          size="small"
                          icon={<MessageOutlined />}
                          onClick={() =>
                            navigate(
                              callerConvs[0]
                                ? `/im/desk?cid=${encodeURIComponent(callerConvs[0].public_id)}`
                                : '/im/desk',
                            )
                          }
                        >
                          {callerConvs[0] ? t('IM 会话') : t('客服工作台')}
                        </Button>
                      )}
                    </Space>
                  </Space>

                  {canReadTickets && (
                    <div className="cc-workbench-inset">
                      <Space style={{ justifyContent: 'space-between', width: '100%' }}>
                        <Text type="secondary" style={{ fontSize: 12 }}>
                          {t('关联工单（{{n}}）', { n: callerTicketsTotal })}
                        </Text>
                        <Button
                          type="link"
                          size="small"
                          style={{ padding: 0, height: 'auto' }}
                          onClick={() => navigate(`/ticket?keyword=${encodeURIComponent(lookupNumber)}`)}
                        >
                          {t('查看全部')}
                        </Button>
                      </Space>
                      {callerTickets.length === 0 ? (
                        <div style={{ marginTop: 4 }}>
                          <Text type="secondary" style={{ fontSize: 12 }}>{t('暂无工单')}</Text>
                        </div>
                      ) : (
                        <List
                          size="small"
                          style={{ marginTop: 4, maxHeight: 180, overflow: 'auto' }}
                          dataSource={callerTickets}
                          renderItem={(tk) => {
                            const sm = STATUS_META[tk.status] ?? { label: tk.status, color: 'default' }
                            const pm = PRIORITY_META[tk.priority] ?? { label: tk.priority, color: 'default' }
                            return (
                              <List.Item
                                className="cc-workbench-call-row"
                                style={{ padding: '4px 0', cursor: 'pointer' }}
                                onClick={() => navigate(`/ticket?id=${tk.id}`)}
                              >
                                <Space size={6} style={{ minWidth: 0, flex: 1 }}>
                                  <Tag color={sm.color} variant="filled" style={{ marginInlineEnd: 0 }}>
                                    {t(sm.label)}
                                  </Tag>
                                  <Tag color={pm.color} variant="filled" style={{ marginInlineEnd: 0 }}>
                                    {t(pm.label)}
                                  </Tag>
                                  <Text ellipsis style={{ maxWidth: 220, fontSize: 12 }}>
                                    {tk.ticket_no ? `#${tk.ticket_no} ` : ''}
                                    {tk.title}
                                  </Text>
                                </Space>
                                {canAccessIm && tk.conversation_public_id && (
                                  <Button
                                    type="link"
                                    size="small"
                                    icon={<MessageOutlined />}
                                    style={{ padding: 0, height: 'auto' }}
                                    onClick={(e) => {
                                      e.stopPropagation()
                                      navigate(`/im/desk?cid=${encodeURIComponent(tk.conversation_public_id!)}`)
                                    }}
                                  >
                                    {t('IM 会话')}
                                  </Button>
                                )}
                              </List.Item>
                            )
                          }}
                        />
                      )}
                    </div>
                  )}

                  {canAccessIm && callerConvs.length > 0 && (
                    <div className="cc-workbench-inset">
                      <Space style={{ justifyContent: 'space-between', width: '100%' }}>
                        <Text type="secondary" style={{ fontSize: 12 }}>{t('IM 会话')}</Text>
                        <Button
                          type="link"
                          size="small"
                          style={{ padding: 0, height: 'auto' }}
                          onClick={() => navigate('/im/desk')}
                        >
                          {t('客服工作台')}
                        </Button>
                      </Space>
                      <List
                        size="small"
                        style={{ marginTop: 4, maxHeight: 160, overflow: 'auto' }}
                        dataSource={callerConvs}
                        renderItem={(conv) => (
                          <List.Item
                            className="cc-workbench-call-row"
                            style={{ padding: '4px 0', cursor: 'pointer' }}
                            onClick={() => navigate(`/im/desk?cid=${encodeURIComponent(conv.public_id)}`)}
                          >
                            <Space size={6} style={{ minWidth: 0, flex: 1 }}>
                              <Tag color="blue" variant="filled" style={{ marginInlineEnd: 0 }}>
                                {conv.visitor_name || conv.visitor_phone || conv.public_id}
                              </Tag>
                              <Text type="secondary" ellipsis style={{ maxWidth: 220, fontSize: 12 }}>
                                {conv.last_message_preview || conv.public_id}
                              </Text>
                            </Space>
                          </List.Item>
                        )}
                      />
                    </div>
                  )}

                  {lookup.recent_calls && lookup.recent_calls.length > 0 && (
                    <div className="cc-workbench-inset">
                      <Text type="secondary" style={{ fontSize: 12 }}>{t('该号码最近通话')}</Text>
                      <List size="small" style={{ marginTop: 4, maxHeight: 200, overflow: 'auto' }} dataSource={lookup.recent_calls}
                        renderItem={(call) => (
                          <List.Item style={{ padding: '4px 0' }}>
                            <Space size={6}>
                              {dirTag(call.direction, t)}
                              <span className="cell-mono" style={{ fontSize: 12 }}>{call.agent_ext || '—'}</span>
                            </Space>
                            <Text type="secondary" style={{ fontSize: 12 }}>{fmtSec(call.duration_sec)}</Text>
                          </List.Item>
                        )} />
                    </div>
                  )}

                  <div>
                    <Space style={{ justifyContent: 'space-between', width: '100%' }}>
                      <Text type="secondary" style={{ fontSize: 12 }}>{t('我的最近话单')}</Text>
                      <Tooltip title={t('刷新')}><Button type="text" size="small" icon={<ReloadOutlined />} onClick={() => void loadMyStats(myExt)} /></Tooltip>
                    </Space>
                    <List size="small" style={{ marginTop: 4, maxHeight: 280, overflow: 'auto' }} dataSource={myCalls}
                      locale={{ emptyText: <GlassEmpty text="暂无话单" compact /> }}
                      renderItem={(call) => (
                        <List.Item
                          className="cc-workbench-call-row"
                          onClick={() => {
                            const n = call.direction === 'outbound' ? call.callee : call.caller
                            void runLookup(n)
                          }}
                        >
                          <Space size={6}>
                            {dirTag(call.direction, t)}
                            <span className="cell-mono" style={{ fontSize: 12 }}>
                              {call.direction === 'outbound' ? call.callee : call.caller}
                            </span>
                          </Space>
                          <Text type="secondary" style={{ fontSize: 12 }}>{fmtSec(call.duration_sec)}</Text>
                        </List.Item>
                      )} />
                  </div>
                </Space>
              )}
            </div>
          </Card>

          <Card variant="borderless" style={{ marginTop: 16 }} styles={{ body: { padding: 16 } }}>
            <LiveAiCopilotPanel callId={activeCallId} />
          </Card>
        </Col>
      </Row>
      </>
      )}

      <Modal
        title={t('创建工单')}
        open={createTicketOpen}
        onCancel={() => setCreateTicketOpen(false)}
        onOk={() => void handleQuickCreateTicket()}
        confirmLoading={creatingTicket}
        destroyOnHidden
      >
        <Form form={createTicketForm} layout="vertical" style={{ marginTop: 12 }}>
          <Form.Item name="title" label={t('标题')} rules={[{ required: true, message: t('请填写标题') }]}>
            <Input maxLength={200} placeholder={t('简要描述问题')} />
          </Form.Item>
          <Form.Item name="description" label={t('描述')}>
            <Input.TextArea rows={3} placeholder={t('简要描述问题')} />
          </Form.Item>
          <Space wrap style={{ width: '100%' }} size="middle">
            <Form.Item name="priority" label={t('优先级')} style={{ marginBottom: 0 }}>
              <Select
                style={{ width: 120 }}
                options={Object.entries(PRIORITY_META).map(([value, m]) => ({ value, label: t(m.label) }))}
              />
            </Form.Item>
            <Form.Item name="category" label={t('分类')} style={{ marginBottom: 0 }}>
              <Select
                allowClear
                style={{ width: 150 }}
                placeholder={t('选择分类')}
                options={TICKET_CATEGORIES.map((c) => ({ value: c, label: t(c) }))}
              />
            </Form.Item>
          </Space>
          <Space wrap style={{ width: '100%', marginTop: 12 }} size="middle">
            <Form.Item name="contact_name" label={t('联系人')} style={{ marginBottom: 0 }}>
              <Input style={{ width: 180 }} />
            </Form.Item>
            <Form.Item name="contact_phone" label={t('电话')} style={{ marginBottom: 0 }}>
              <Input style={{ width: 180 }} />
            </Form.Item>
          </Space>
        </Form>
      </Modal>
    </div>
  )
}
