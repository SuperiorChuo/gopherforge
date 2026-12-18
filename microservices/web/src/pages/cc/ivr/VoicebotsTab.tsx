import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import dayjs from 'dayjs'
import {
  Alert,
  Badge,
  Button,
  Card,
  Col,
  Descriptions,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Row,
  Select,
  Space,
  Spin,
  Statistic,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import {
  ApiOutlined,
  AudioOutlined,
  CustomerServiceOutlined,
  DeleteOutlined,
  EditOutlined,
  ExperimentOutlined,
  EyeOutlined,
  FileTextOutlined,
  MessageOutlined,
  PhoneOutlined,
  PlusOutlined,
  ReloadOutlined,
  RobotOutlined,
  SendOutlined,
  StopOutlined,
  SwapOutlined,
  ThunderboltOutlined,
  ToolOutlined,
  UserOutlined,
} from '@ant-design/icons'
import {
  createVoicebot,
  deleteVoicebot,
  getVoicebotSession,
  handoffCallVoicebot,
  listAcdQueues,
  listVoicebots,
  listVoicebotSessions,
  parseVoicebotBargeInEvent,
  parseVoicebotHandoffEvent,
  parseVoicebotToolCallEvent,
  parseVoicebotTurnEvent,
  sendCallVoicebotTurn,
  startCallVoicebot,
  stopCallVoicebot,
  updateVoicebot,
  type AcdQueue,
  type CcVoicebot,
  type CcVoicebotSavePayload,
  type CcVoicebotSession,
  type CcVoicebotToolCall,
} from '@/api/cc'
import { listAgentDefinitions, type AgentDefinition } from '@/api/ai/agent'
import type { AIModel } from '@/api/ai/model'
import type { AiKbCollection } from '@/types'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import StatusPill, { type StatusTone } from '@/components/common/StatusPill'
import TableRowActions from '@/components/common/TableRowActions'
import { FluidToggle } from '@/components/dinggao'
import { subscribeCcEvents, type CcCallEvent } from '@/utils/ccSocket'
import { message } from '@/utils/feedback'
import { formatDateTime } from '@/utils/format'
import request from '@/utils/request'

const { Text } = Typography

const ASR_PROVIDER_OPTIONS = [
  { value: 'funasr', label: 'FunASR' },
  { value: 'openai_realtime', label: 'OpenAI Realtime' },
  { value: 'chunked_http', label: 'Chunked HTTP' },
]

const ASR_PROVIDER_COLOR: Record<string, string> = {
  funasr: 'blue',
  openai_realtime: 'purple',
  chunked_http: 'cyan',
}

const SESSION_STATUS_META: Record<string, { label: string; tone: StatusTone; color: string }> = {
  active: { label: '会话进行中', tone: 'info', color: 'processing' },
  completed: { label: '已结束', tone: 'success', color: 'success' },
  handed_off: { label: '已转人工', tone: 'warning', color: 'gold' },
  failed: { label: '异常失败', tone: 'danger', color: 'error' },
}

const DEFAULT_HANDOFF_KEYWORDS = '转人工,人工客服,人工,agent,human'

function formatToolJson(raw?: string): string {
  if (!raw) return '—'
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

function asrDisplayLabel(provider?: string): string {
  switch (provider) {
    case 'funasr':
      return 'FunASR'
    case 'openai_realtime':
      return 'OpenAI Realtime'
    case 'chunked_http':
      return 'Chunked HTTP'
    default:
      return provider || 'Chunked HTTP'
  }
}

export interface VoicebotsTabProps {
  compactActions: boolean
  onCountChange?: (count: number) => void
}

export default function VoicebotsTab({ compactActions, onCountChange }: VoicebotsTabProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()

  const [subView, setSubView] = useState<'bots' | 'sessions'>('bots')

  // Bots state
  const [bots, setBots] = useState<CcVoicebot[]>([])
  const [botsLoading, setBotsLoading] = useState(false)
  const [togglingIds, setTogglingIds] = useState<Record<number, boolean>>({})

  // Reference metadata (ACD queues, Agent Kernel defs, AI models, KB collections)
  const [acdQueues, setAcdQueues] = useState<AcdQueue[]>([])
  const [agentDefs, setAgentDefs] = useState<AgentDefinition[]>([])
  const [aiModels, setAiModels] = useState<AIModel[]>([])
  const [kbCollections, setKbCollections] = useState<AiKbCollection[]>([])

  // Sessions state
  const [sessions, setSessions] = useState<CcVoicebotSession[]>([])
  const [sessionsTotal, setSessionsTotal] = useState(0)
  const [sessionsPage, setSessionsPage] = useState(1)
  const [sessionsPageSize, setSessionsPageSize] = useState(10)
  const [sessionsLoading, setSessionsLoading] = useState(false)
  const [sessionBotFilter, setSessionBotFilter] = useState<number | undefined>(undefined)
  const [sessionStatusFilter, setSessionStatusFilter] = useState<string | undefined>(undefined)
  const [sessionCallSearch, setSessionCallSearch] = useState('')

  // Create / Edit modal state
  const [botModalOpen, setBotModalOpen] = useState(false)
  const [editingBot, setEditingBot] = useState<CcVoicebot | null>(null)
  const [savingBot, setSavingBot] = useState(false)
  const [botForm] = Form.useForm<CcVoicebotSavePayload>()

  // Session detail drawer state
  const [detailOpen, setDetailOpen] = useState(false)
  const [detailSession, setDetailSession] = useState<CcVoicebotSession | null>(null)
  const [detailLoading, setDetailLoading] = useState(false)

  // Interactive turn simulator modal state
  const [simBot, setSimBot] = useState<CcVoicebot | null>(null)
  const [simCallUuid, setSimCallUuid] = useState('')
  const [simCaller, setSimCaller] = useState('13900001001')
  const [simSession, setSimSession] = useState<CcVoicebotSession | null>(null)
  const [simInput, setSimInput] = useState('')
  const [simBusy, setSimBusy] = useState(false)

  const botsReqRef = useRef(0)
  const sessionsReqRef = useRef(0)
  const detailSessionIdRef = useRef<number | null>(null)
  const detailCallIdRef = useRef<string>('')
  const simTranscriptRef = useRef<HTMLDivElement | null>(null)

  const queueMap = useMemo(() => new Map(acdQueues.map((q) => [q.id, q])), [acdQueues])
  const agentMap = useMemo(() => new Map(agentDefs.map((a) => [a.id, a])), [agentDefs])
  const modelMap = useMemo(() => new Map(aiModels.map((m) => [m.id, m])), [aiModels])
  const collectionMap = useMemo(() => new Map(kbCollections.map((c) => [c.id, c])), [kbCollections])

  const loadBots = useCallback(async () => {
    const reqId = ++botsReqRef.current
    setBotsLoading(true)
    try {
      const res = await listVoicebots()
      if (reqId !== botsReqRef.current) return
      const items = res.items ?? []
      setBots(items)
      onCountChange?.(items.length)
    } catch {
      if (reqId === botsReqRef.current) message.error(t('获取语音机器人列表失败'))
    } finally {
      if (reqId === botsReqRef.current) setBotsLoading(false)
    }
  }, [onCountChange, t])

  const loadSessions = useCallback(
    async (opts?: { page?: number; pageSize?: number; silent?: boolean }) => {
      const reqId = ++sessionsReqRef.current
      const page = opts?.page ?? sessionsPage
      const pageSize = opts?.pageSize ?? sessionsPageSize
      if (!opts?.silent) setSessionsLoading(true)
      try {
        const res = await listVoicebotSessions(
          {
            bot_id: sessionBotFilter,
            status: sessionStatusFilter,
            call_id: sessionCallSearch.trim() || undefined,
            page,
            page_size: pageSize,
          },
          { silent: opts?.silent },
        )
        if (reqId !== sessionsReqRef.current) return
        setSessions(res.items ?? [])
        setSessionsTotal(res.total ?? (res.items?.length ?? 0))
      } catch {
        if (reqId === sessionsReqRef.current && !opts?.silent) {
          message.error(t('获取机器人会话记录失败'))
        }
      } finally {
        if (reqId === sessionsReqRef.current && !opts?.silent) setSessionsLoading(false)
      }
    },
    [sessionBotFilter, sessionCallSearch, sessionStatusFilter, sessionsPage, sessionsPageSize, t],
  )

  const loadReferences = useCallback(async () => {
    const [queuesRes, agentsRes, modelsRes, kbRes] = await Promise.all([
      listAcdQueues({ silent: true }).catch(() => ({ list: [] as AcdQueue[] })),
      listAgentDefinitions({ page: 1, page_size: 100 }, { silent: true }).catch(() => ({
        list: [] as AgentDefinition[],
        total: 0,
      })),
      (request.get('/api/v1/ai/models/enabled', { silent: true }) as Promise<AIModel[]>).catch(
        () => [] as AIModel[],
      ),
      (
        request.get('/api/v1/ai/kb/collections', { silent: true }) as Promise<{
          list?: AiKbCollection[]
        }>
      ).catch(() => ({ list: [] as AiKbCollection[] })),
    ])
    setAcdQueues(queuesRes.list ?? [])
    setAgentDefs(agentsRes.list ?? [])
    setAiModels(Array.isArray(modelsRes) ? modelsRes : [])
    setKbCollections(kbRes.list ?? [])
  }, [])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (!alive) return
      void loadBots()
      void loadReferences()
    })
    return () => {
      alive = false
      botsReqRef.current += 1
    }
  }, [loadBots, loadReferences])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadSessions()
    })
    return () => {
      alive = false
      sessionsReqRef.current += 1
    }
  }, [loadSessions])

  useEffect(() => {
    detailSessionIdRef.current = detailSession?.id ?? null
    detailCallIdRef.current = detailSession?.call_id ?? ''
  }, [detailSession])

  // Real-time WS updates for voicebot turns, tool calls, barge-ins & handoffs
  useEffect(() => {
    const unsub = subscribeCcEvents((ev: CcCallEvent) => {
      if (ev.type === 'voicebot.handoff') {
        const handed = parseVoicebotHandoffEvent(ev)
        if (!handed) return
        setSessions((prev) => {
          const idx = prev.findIndex((s) => s.call_id === handed.call_id)
          if (idx >= 0) {
            const next = prev.slice()
            next[idx] = { ...next[idx], ...handed, status: 'handed_off' }
            return next
          }
          return [handed, ...prev]
        })
        if (detailCallIdRef.current && detailCallIdRef.current === handed.call_id) {
          setDetailSession((prev) => (prev ? { ...prev, ...handed, status: 'handed_off' } : handed))
        }
        return
      }
      if (ev.type === 'voicebot.turn') {
        const parsed = parseVoicebotTurnEvent(ev)
        if (!parsed) return
        setSessions((prev) =>
          prev.map((s) => {
            if (s.call_id !== parsed.call_id) return s
            const turns = parsed.turn ? [...(s.turns ?? []), parsed.turn] : s.turns
            return {
              ...s,
              turn_count: parsed.turn_count ?? s.turn_count + (parsed.turn?.role === 'assistant' ? 1 : 0),
              turns,
            }
          }),
        )
        if (detailCallIdRef.current && detailCallIdRef.current === parsed.call_id) {
          setDetailSession((prev) => {
            if (!prev) return prev
            const turns = parsed.turn ? [...(prev.turns ?? []), parsed.turn] : prev.turns
            return {
              ...prev,
              turn_count: parsed.turn_count ?? prev.turn_count + (parsed.turn?.role === 'assistant' ? 1 : 0),
              turns,
            }
          })
        }
        return
      }
      if (ev.type === 'voicebot.tool_call') {
        const parsed = parseVoicebotToolCallEvent(ev)
        if (!parsed) return
        setSessions((prev) =>
          prev.map((s) =>
            s.call_id === parsed.call_id
              ? { ...s, tool_calls: [...(s.tool_calls ?? []), parsed.tool_call] }
              : s,
          ),
        )
        if (detailCallIdRef.current && detailCallIdRef.current === parsed.call_id) {
          setDetailSession((prev) =>
            prev
              ? { ...prev, tool_calls: [...(prev.tool_calls ?? []), parsed.tool_call] }
              : prev,
          )
        }
        return
      }
      if (ev.type === 'voicebot.barge_in') {
        const parsed = parseVoicebotBargeInEvent(ev)
        if (!parsed) return
        setSessions((prev) =>
          prev.map((s) =>
            s.call_id === parsed.call_id
              ? { ...s, barge_in_count: parsed.barge_in_count ?? s.barge_in_count + 1 }
              : s,
          ),
        )
        if (detailCallIdRef.current && detailCallIdRef.current === parsed.call_id) {
          setDetailSession((prev) =>
            prev
              ? { ...prev, barge_in_count: parsed.barge_in_count ?? prev.barge_in_count + 1 }
              : prev,
          )
        }
      }
    })
    return unsub
  }, [])

  useEffect(() => {
    const el = simTranscriptRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [simSession?.turns?.length, simSession?.tool_calls?.length])

  // KPI metrics
  const kpi = useMemo(() => {
    const totalBots = bots.length
    const enabledBots = bots.filter((b) => b.enabled).length
    const today = dayjs()
    const todaySessions = sessions.filter((s) => s.started_at && dayjs(s.started_at).isSame(today, 'day')).length
    const handedOffCount = sessions.filter((s) => s.status === 'handed_off').length
    const handoffRate = sessions.length > 0 ? Math.round((handedOffCount / sessions.length) * 1000) / 10 : 0
    return { totalBots, enabledBots, todaySessions, handedOffCount, handoffRate }
  }, [bots, sessions])

  // CRUD handlers
  const openCreateModal = () => {
    setEditingBot(null)
    botForm.resetFields()
    botForm.setFieldsValue({
      asr_provider: 'funasr',
      tts_model: 'tts-1',
      voice_name: 'alloy',
      enable_tools: true,
      max_turns: 12,
      silence_timeout_ms: 1200,
      barge_in_enabled: true,
      handoff_keywords: DEFAULT_HANDOFF_KEYWORDS,
      auto_create_ticket: true,
      enabled: true,
    })
    setBotModalOpen(true)
  }

  const openEditModal = (bot: CcVoicebot) => {
    setEditingBot(bot)
    botForm.setFieldsValue({
      code: bot.code,
      name: bot.name,
      agent_id: bot.agent_id || undefined,
      model_id: bot.model_id || undefined,
      collection_id: bot.collection_id || undefined,
      system_prompt: bot.system_prompt || '',
      greeting: bot.greeting || '',
      voice_name: bot.voice_name || '',
      tts_model: bot.tts_model || '',
      asr_provider: bot.asr_provider || 'chunked_http',
      enable_tools: bot.enable_tools,
      max_turns: bot.max_turns || 12,
      silence_timeout_ms: bot.silence_timeout_ms || 1200,
      barge_in_enabled: bot.barge_in_enabled,
      handoff_queue_id: bot.handoff_queue_id || undefined,
      handoff_keywords: bot.handoff_keywords || DEFAULT_HANDOFF_KEYWORDS,
      auto_create_ticket: bot.auto_create_ticket,
      enabled: bot.enabled,
    })
    setBotModalOpen(true)
  }

  const handleSaveBot = async (values: CcVoicebotSavePayload) => {
    setSavingBot(true)
    try {
      const payload: CcVoicebotSavePayload = {
        code: values.code?.trim() || undefined,
        name: values.name.trim(),
        agent_id: Number(values.agent_id || 0),
        model_id: Number(values.model_id || 0),
        collection_id: Number(values.collection_id || 0),
        system_prompt: values.system_prompt?.trim() || '',
        greeting: values.greeting?.trim() || '',
        voice_name: values.voice_name?.trim() || '',
        tts_model: values.tts_model?.trim() || '',
        asr_provider: values.asr_provider || 'chunked_http',
        enable_tools: Boolean(values.enable_tools),
        max_turns: Number(values.max_turns || 12),
        silence_timeout_ms: Number(values.silence_timeout_ms || 1200),
        barge_in_enabled: Boolean(values.barge_in_enabled),
        handoff_queue_id: Number(values.handoff_queue_id || 0),
        handoff_keywords: values.handoff_keywords?.trim() || DEFAULT_HANDOFF_KEYWORDS,
        auto_create_ticket: Boolean(values.auto_create_ticket),
        enabled: values.enabled !== false,
      }
      if (editingBot) {
        await updateVoicebot(editingBot.id, payload)
        message.success(t('语音机器人 {{name}} 已更新', { name: payload.name }))
      } else {
        await createVoicebot(payload)
        message.success(t('语音机器人 {{name}} 已创建', { name: payload.name }))
      }
      setBotModalOpen(false)
      void loadBots()
    } catch (e) {
      message.error((e as Error)?.message || t('保存语音机器人失败'))
    } finally {
      setSavingBot(false)
    }
  }

  const handleToggleEnabled = async (bot: CcVoicebot, nextEnabled: boolean) => {
    if (togglingIds[bot.id]) return
    setTogglingIds((prev) => ({ ...prev, [bot.id]: true }))
    try {
      await updateVoicebot(bot.id, { enabled: nextEnabled })
      setBots((prev) => prev.map((b) => (b.id === bot.id ? { ...b, enabled: nextEnabled } : b)))
      message.success(
        nextEnabled
          ? t('语音机器人 {{name}} 已启用', { name: bot.name })
          : t('语音机器人 {{name}} 已停用', { name: bot.name }),
      )
    } catch (e) {
      message.error((e as Error)?.message || t('更新机器人状态失败'))
    } finally {
      setTogglingIds((prev) => ({ ...prev, [bot.id]: false }))
    }
  }

  const handleDeleteBot = async (bot: CcVoicebot) => {
    try {
      await deleteVoicebot(bot.id)
      message.success(t('语音机器人 {{name}} 已删除', { name: bot.name }))
      void loadBots()
    } catch (e) {
      message.error((e as Error)?.message || t('删除语音机器人失败'))
    }
  }

  // Session Detail Drawer
  const openSessionDetail = async (row: CcVoicebotSession) => {
    setDetailSession(row)
    setDetailOpen(true)
    if (!row.id) return
    setDetailLoading(true)
    try {
      const res = await getVoicebotSession(row.id, { silent: true })
      if (res?.session && detailSessionIdRef.current === row.id) {
        setDetailSession(res.session)
      }
    } catch {
      /* keep row snapshot */
    } finally {
      setDetailLoading(false)
    }
  }

  // Interactive Turn Simulator
  const startSimulatorSession = useCallback(
    async (bot: CcVoicebot, caller: string) => {
      const uuid = `sim-call-${Date.now().toString(36)}`
      setSimCallUuid(uuid)
      setSimSession(null)
      setSimBusy(true)
      try {
        const res = await startCallVoicebot(uuid, bot.id, caller.trim() || '13900001001')
        setSimSession(res.session)
        void loadSessions({ silent: true })
      } catch (e) {
        message.error((e as Error)?.message || t('启动模拟会话失败'))
      } finally {
        setSimBusy(false)
      }
    },
    [loadSessions, t],
  )

  const openSimulator = (bot: CcVoicebot) => {
    setSimBot(bot)
    setSimInput('')
    void startSimulatorSession(bot, simCaller)
  }

  const handleSimulatorSend = async (overrideText?: string) => {
    const text = (overrideText ?? simInput).trim()
    if (!text || !simCallUuid || simBusy) return
    if (simSession && simSession.status !== 'active') {
      message.warning(t('当前模拟会话已结束，请先重置会话'))
      return
    }
    setSimBusy(true)
    try {
      const res = await sendCallVoicebotTurn(simCallUuid, text)
      setSimSession(res.session)
      if (!overrideText) setSimInput('')
      if (res.handed_off || res.session?.status === 'handed_off') {
        message.info(t('已触发转人工交接并入队 ACD'))
      }
      void loadSessions({ silent: true })
    } catch (e) {
      message.error((e as Error)?.message || t('发送模拟对话失败'))
    } finally {
      setSimBusy(false)
    }
  }

  const handleSimulatorHandoff = async () => {
    if (!simCallUuid || simBusy) return
    setSimBusy(true)
    try {
      const res = await handoffCallVoicebot(simCallUuid, {
        reason: 'manual_simulator_handoff',
        queue_id: simBot?.handoff_queue_id || undefined,
      })
      setSimSession(res.session)
      message.success(
        res.ticket_id
          ? t('已转人工交接并自动创建工单 #{{id}}', { id: res.ticket_id })
          : t('已转人工交接并入队 ACD'),
      )
      void loadSessions({ silent: true })
    } catch (e) {
      message.error((e as Error)?.message || t('触发转人工失败'))
    } finally {
      setSimBusy(false)
    }
  }

  const handleSimulatorStop = async () => {
    if (!simCallUuid || simBusy) return
    setSimBusy(true)
    try {
      const res = await stopCallVoicebot(simCallUuid, 'simulator_ended')
      if (res?.session) setSimSession(res.session)
      message.success(t('模拟会话已结束'))
      void loadSessions({ silent: true })
    } catch (e) {
      message.error((e as Error)?.message || t('结束模拟会话失败'))
    } finally {
      setSimBusy(false)
    }
  }

  const botColumns: ColumnsType<CcVoicebot> = [
    {
      title: t('机器人名称'),
      dataIndex: 'name',
      width: 220,
      render: (v: string, row) => (
        <div>
          <Space size={6}>
            <RobotOutlined style={{ color: 'var(--c-primary)' }} />
            <Text strong>{v}</Text>
          </Space>
          <div style={{ marginTop: 2 }}>
            <Space size={6} wrap>
              <span className="cell-mono cell-dim" style={{ fontSize: 12 }}>
                {row.code}
              </span>
              <Tag variant="filled" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                {`ai_bot_${row.id}`}
              </Tag>
            </Space>
          </div>
        </div>
      ),
    },
    {
      title: t('语音引擎与打断'),
      key: 'speech',
      width: 240,
      render: (_, row) => (
        <Space orientation="vertical" size={4}>
          <Space size={4} wrap>
            <Tag
              color={ASR_PROVIDER_COLOR[row.asr_provider] || 'default'}
              icon={<AudioOutlined />}
              variant="filled"
              style={{ marginInlineEnd: 0 }}
            >
              {asrDisplayLabel(row.asr_provider)}
            </Tag>
            {(row.tts_model || row.voice_name) && (
              <Tag variant="filled" style={{ marginInlineEnd: 0 }}>
                {[row.tts_model, row.voice_name].filter(Boolean).join(' / ')}
              </Tag>
            )}
          </Space>
          <Space size={4} wrap>
            {row.barge_in_enabled ? (
              <Tag color="cyan" icon={<ThunderboltOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                {t('支持打断')}
              </Tag>
            ) : (
              <Tag variant="filled" style={{ marginInlineEnd: 0 }}>
                {t('关闭打断')}
              </Tag>
            )}
            <span className="cell-dim" style={{ fontSize: 11, fontVariantNumeric: 'tabular-nums' }}>
              {t('静音 {{ms}}ms · 上限 {{n}} 轮', {
                ms: row.silence_timeout_ms || 1200,
                n: row.max_turns || 12,
              })}
            </span>
          </Space>
        </Space>
      ),
    },
    {
      title: t('AI 能力绑定'),
      key: 'ai',
      width: 230,
      render: (_, row) => {
        const ag = row.agent_id ? agentMap.get(row.agent_id) : undefined
        const md = row.model_id ? modelMap.get(row.model_id) : undefined
        const kb = row.collection_id ? collectionMap.get(row.collection_id) : undefined
        return (
          <Space size={4} wrap>
            {row.agent_id > 0 && (
              <Tag color="geekblue" variant="filled" style={{ marginInlineEnd: 0 }}>
                {ag ? `Agent: ${ag.name}` : `Agent #${row.agent_id}`}
              </Tag>
            )}
            {row.model_id > 0 && (
              <Tag color="purple" variant="filled" style={{ marginInlineEnd: 0 }}>
                {md ? md.display_name || md.name : t('模型 #{{id}}', { id: row.model_id })}
              </Tag>
            )}
            {row.collection_id > 0 && (
              <Tag color="blue" variant="filled" style={{ marginInlineEnd: 0 }}>
                {kb ? kb.name : t('知识库 #{{id}}', { id: row.collection_id })}
              </Tag>
            )}
            {row.enable_tools && (
              <Tag color="success" icon={<ToolOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                {t('Agent 工具')}
              </Tag>
            )}
            {!row.agent_id && !row.model_id && !row.collection_id && !row.enable_tools && (
              <span className="cell-dim">{t('默认对话配置')}</span>
            )}
          </Space>
        )
      },
    },
    {
      title: t('转人工队列与工单'),
      key: 'handoff',
      width: 210,
      render: (_, row) => {
        const q = row.handoff_queue_id ? queueMap.get(row.handoff_queue_id) : undefined
        return (
          <Space orientation="vertical" size={4}>
            <Space size={4} wrap>
              <Tag color="orange" icon={<CustomerServiceOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                {q
                  ? q.name
                  : row.handoff_queue_id > 0
                    ? t('ACD 队列 #{{id}}', { id: row.handoff_queue_id })
                    : t('默认人工队列')}
              </Tag>
              {row.auto_create_ticket && (
                <Tag color="green" icon={<FileTextOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                  {t('自动建单')}
                </Tag>
              )}
            </Space>
            {row.handoff_keywords && (
              <Tooltip title={row.handoff_keywords}>
                <Text type="secondary" ellipsis style={{ maxWidth: 190, fontSize: 11 }}>
                  {t('触发词：{{kw}}', { kw: row.handoff_keywords })}
                </Text>
              </Tooltip>
            )}
          </Space>
        )
      },
    },
    {
      title: t('启用状态'),
      dataIndex: 'enabled',
      width: 110,
      render: (v: boolean, row) => (
        <Space size={8}>
          <FluidToggle
            size="sm"
            checked={Boolean(v)}
            disabled={Boolean(togglingIds[row.id])}
            ariaLabel={t('切换启用：{{name}}', { name: row.name })}
            onChange={(next) => {
              void handleToggleEnabled(row, next)
            }}
          />
          <StatusPill tone={v ? 'success' : 'muted'} label={v ? '启用' : '禁用'} />
        </Space>
      ),
    },
    {
      title: t('操作'),
      key: 'action',
      width: compactActions ? 48 : 132,
      align: 'center' as const,
      fixed: 'right' as const,
      render: (_, row) => (
        <TableRowActions
          menuOnly={compactActions}
          maxInline={3}
          ariaLabel={t('更多操作：{{name}}', { name: row.name })}
          actions={[
            {
              key: 'simulate',
              label: t('模拟对话'),
              icon: <ExperimentOutlined />,
              onClick: () => openSimulator(row),
            },
            {
              key: 'edit',
              label: t('编辑'),
              icon: <EditOutlined />,
              onClick: () => openEditModal(row),
            },
            {
              key: 'delete',
              label: t('删除'),
              icon: <DeleteOutlined />,
              danger: true,
              confirm: t('确认删除语音机器人 {{name}}？', { name: row.name }),
              onClick: () => {
                void handleDeleteBot(row)
              },
            },
          ]}
        />
      ),
    },
  ]

  const sessionColumns: ColumnsType<CcVoicebotSession> = [
    {
      title: t('通话与来电'),
      key: 'call',
      width: 220,
      render: (_, row) => (
        <div>
          <Space size={6}>
            <PhoneOutlined />
            <span className="cell-mono" style={{ fontWeight: 600 }}>
              {row.caller_number || t('未知号码')}
            </span>
          </Space>
          <div>
            <Text type="secondary" className="cell-mono" ellipsis style={{ maxWidth: 200, fontSize: 11 }}>
              {row.call_id}
            </Text>
          </div>
        </div>
      ),
    },
    {
      title: t('语音机器人'),
      dataIndex: 'bot_name',
      width: 180,
      render: (v: string, row) => (
        <Space size={6}>
          <RobotOutlined style={{ color: 'var(--c-primary)' }} />
          <span>{v || `#${row.bot_id}`}</span>
        </Space>
      ),
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 120,
      render: (v: string) => {
        const meta = SESSION_STATUS_META[v] ?? { label: v || '未知', tone: 'muted' as StatusTone, color: 'default' }
        return <StatusPill tone={meta.tone} label={meta.label} />
      },
    },
    {
      title: t('轮次 / 打断'),
      key: 'turns',
      width: 140,
      render: (_, row) => (
        <Space size={6} wrap>
          <Tag variant="filled" style={{ marginInlineEnd: 0 }}>
            {t('{{n}} 轮对话', { n: row.turn_count ?? 0 })}
          </Tag>
          {(row.barge_in_count ?? 0) > 0 && (
            <Tag color="orange" icon={<ThunderboltOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
              {t('打断 {{n}}', { n: row.barge_in_count })}
            </Tag>
          )}
        </Space>
      ),
    },
    {
      title: t('工具执行'),
      key: 'tools',
      width: 130,
      render: (_, row) => {
        const list = row.tool_calls ?? []
        if (!list.length) return <span className="cell-dim">0</span>
        const names = list.map((c) => c.name).join(', ')
        return (
          <Tooltip title={names}>
            <Tag color="purple" icon={<ToolOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
              {t('{{n}} 次工具', { n: list.length })}
            </Tag>
          </Tooltip>
        )
      },
    },
    {
      title: t('交接与关联工单'),
      key: 'handoff',
      width: 210,
      render: (_, row) => {
        const q = row.handoff_queue_id ? queueMap.get(row.handoff_queue_id) : undefined
        return (
          <Space size={4} wrap>
            {row.handoff_reason && (
              <Tag color="gold" icon={<SwapOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                {row.handoff_reason}
              </Tag>
            )}
            {q && (
              <Tag color="blue" variant="filled" style={{ marginInlineEnd: 0 }}>
                {q.name}
              </Tag>
            )}
            {row.ticket_id > 0 && (
              <Button
                type="link"
                size="small"
                icon={<FileTextOutlined />}
                style={{ padding: 0, height: 'auto' }}
                onClick={() => navigate(`/ticket?id=${row.ticket_id}`)}
              >
                {`#${row.ticket_id}`}
              </Button>
            )}
            {!row.handoff_reason && !q && !row.ticket_id && <span className="cell-dim">—</span>}
          </Space>
        )
      },
    },
    {
      title: t('开始时间'),
      dataIndex: 'started_at',
      width: 165,
      render: (v: string) => (
        <span className="cell-mono cell-dim" style={{ fontSize: 12 }}>
          {formatDateTime(v)}
        </span>
      ),
    },
    {
      title: t('操作'),
      key: 'action',
      width: 96,
      align: 'center' as const,
      fixed: 'right' as const,
      render: (_, row) => (
        <Button size="small" icon={<EyeOutlined />} onClick={() => void openSessionDetail(row)}>
          {t('详情')}
        </Button>
      ),
    },
  ]

  const renderToolCallCards = (calls: CcVoicebotToolCall[]) => {
    if (!calls.length) {
      return <Text type="secondary" style={{ fontSize: 12 }}>{t('本次会话未触发工具调用')}</Text>
    }
    return (
      <Space orientation="vertical" size={8} style={{ width: '100%' }}>
        {calls.map((tc, idx) => {
          const failed = tc.status === 'error' || tc.status === 'failed'
          return (
            <div
              key={`${tc.name}-${idx}`}
              style={{
                padding: '8px 10px',
                borderRadius: 10,
                border: '1px solid var(--border-hairline, rgba(148, 163, 184, 0.2))',
                background: 'rgba(148, 163, 184, 0.06)',
              }}
            >
              <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
                <Space size={6}>
                  <ApiOutlined style={{ color: failed ? 'var(--c-error-strong)' : 'var(--c-purple)' }} />
                  <span className="cell-mono" style={{ fontWeight: 600, fontSize: 12 }}>
                    {tc.name}
                  </span>
                  <Tag color={failed ? 'error' : 'success'} variant="filled" style={{ marginInlineEnd: 0 }}>
                    {tc.status || 'ok'}
                  </Tag>
                </Space>
                {typeof tc.duration_ms === 'number' && (
                  <span className="cell-mono cell-dim" style={{ fontSize: 11 }}>
                    {`${tc.duration_ms} ms`}
                  </span>
                )}
              </Space>
              {tc.arguments && (
                <div style={{ marginTop: 6 }}>
                  <Text type="secondary" style={{ fontSize: 11 }}>{t('工具入参')}</Text>
                  <pre
                    className="cell-mono"
                    style={{
                      margin: '2px 0 0',
                      padding: '6px 8px',
                      borderRadius: 6,
                      fontSize: 11,
                      whiteSpace: 'pre-wrap',
                      wordBreak: 'break-word',
                      background: 'rgba(15, 23, 42, 0.06)',
                    }}
                  >
                    {formatToolJson(tc.arguments)}
                  </pre>
                </div>
              )}
              {tc.result && (
                <div style={{ marginTop: 6 }}>
                  <Text type="secondary" style={{ fontSize: 11 }}>{t('工具输出')}</Text>
                  <pre
                    className="cell-mono"
                    style={{
                      margin: '2px 0 0',
                      padding: '6px 8px',
                      borderRadius: 6,
                      fontSize: 11,
                      whiteSpace: 'pre-wrap',
                      wordBreak: 'break-word',
                      background: 'rgba(15, 23, 42, 0.06)',
                    }}
                  >
                    {formatToolJson(tc.result)}
                  </pre>
                </div>
              )}
            </div>
          )
        })}
      </Space>
    )
  }

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      {/* KPI 总览条 */}
      <Row gutter={[12, 12]}>
        <Col xs={12} md={6}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            onClick={() => setSubView('bots')}
            styles={{ body: { padding: '12px 16px' } }}
          >
            <Statistic
              title={t('机器人总数')}
              value={kpi.totalBots}
              prefix={<RobotOutlined style={{ color: 'var(--c-primary)' }} />}
              styles={{ content: { fontSize: 22, fontVariantNumeric: 'tabular-nums' } }}
            />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            onClick={() => setSubView('bots')}
            styles={{ body: { padding: '12px 16px' } }}
          >
            <Statistic
              title={t('已启用机器人')}
              value={kpi.enabledBots}
              suffix={`/ ${kpi.totalBots}`}
              styles={{ content: { fontSize: 22, color: 'var(--c-success)', fontVariantNumeric: 'tabular-nums' } }}
            />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            onClick={() => setSubView('sessions')}
            styles={{ body: { padding: '12px 16px' } }}
          >
            <Statistic
              title={t('今日机器人会话')}
              value={kpi.todaySessions}
              suffix={
                <span className="cell-dim" style={{ fontSize: 12 }}>
                  {t('（累计 {{n}}）', { n: sessionsTotal })}
                </span>
              }
              prefix={<MessageOutlined style={{ color: 'var(--c-cyan)' }} />}
              styles={{ content: { fontSize: 22, fontVariantNumeric: 'tabular-nums' } }}
            />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            onClick={() => setSubView('sessions')}
            styles={{ body: { padding: '12px 16px' } }}
          >
            <Statistic
              title={t('转人工交接率')}
              value={kpi.handoffRate}
              suffix="%"
              prefix={<SwapOutlined style={{ color: 'var(--c-orange)' }} />}
              styles={{ content: { fontSize: 22, fontVariantNumeric: 'tabular-nums' } }}
            />
          </Card>
        </Col>
      </Row>

      {/* 子视图切换与主操作栏 */}
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          flexWrap: 'wrap',
          gap: 12,
        }}
      >
        <GlassSegmented<'bots' | 'sessions'>
          size="sm"
          aria-label={t('AI 语音机器人视图')}
          value={subView}
          onChange={setSubView}
          options={[
            {
              value: 'bots',
              label: (
                <Space size={6}>
                  <RobotOutlined />
                  <span>{t('语音机器人配置')}</span>
                  <Badge count={bots.length} color="blue" showZero />
                </Space>
              ),
            },
            {
              value: 'sessions',
              label: (
                <Space size={6}>
                  <MessageOutlined />
                  <span>{t('通话会话与工具日志')}</span>
                  <Badge count={sessionsTotal} color="purple" showZero />
                </Space>
              ),
            },
          ]}
        />
        <Space size={10} wrap>
          {subView === 'bots' && (
            <Button type="primary" icon={<PlusOutlined />} onClick={openCreateModal}>
              {t('新建语音机器人')}
            </Button>
          )}
          <Button
            icon={<ReloadOutlined />}
            onClick={() => {
              if (subView === 'bots') void loadBots()
              else void loadSessions()
            }}
          >
            {t('刷新')}
          </Button>
        </Space>
      </div>

      {subView === 'bots' ? (
        <Table
          rowKey="id"
          className="list-table"
          scroll={{ x: 1080 }}
          columns={botColumns}
          dataSource={bots}
          loading={botsLoading}
          pagination={false}
          locale={{
            emptyText: (
              <GlassEmpty
                text="暂无 AI 语音机器人（新建后可绑定 Agent Kernel、知识库与转人工队列）"
                compact
              />
            ),
          }}
        />
      ) : (
        <Space orientation="vertical" size={12} style={{ width: '100%' }}>
          <Space size={10} wrap>
            <Select
              allowClear
              style={{ width: 200 }}
              placeholder={t('按机器人筛选')}
              value={sessionBotFilter}
              onChange={(v) => {
                setSessionBotFilter(v)
                setSessionsPage(1)
              }}
              options={bots.map((b) => ({ value: b.id, label: b.name }))}
            />
            <Select
              allowClear
              style={{ width: 160 }}
              placeholder={t('按会话状态筛选')}
              value={sessionStatusFilter}
              onChange={(v) => {
                setSessionStatusFilter(v)
                setSessionsPage(1)
              }}
              options={[
                { value: 'active', label: t('会话进行中') },
                { value: 'completed', label: t('已结束') },
                { value: 'handed_off', label: t('已转人工') },
                { value: 'failed', label: t('异常失败') },
              ]}
            />
            <Input
              allowClear
              style={{ width: 240 }}
              placeholder={t('搜索通话 Call ID')}
              value={sessionCallSearch}
              onChange={(e) => {
                setSessionCallSearch(e.target.value)
                setSessionsPage(1)
              }}
              onPressEnter={() => void loadSessions({ page: 1 })}
            />
          </Space>

          <Table
            rowKey={(r) => (r.id ? String(r.id) : r.call_id)}
            className="list-table"
            scroll={{ x: 1120 }}
            columns={sessionColumns}
            dataSource={sessions}
            loading={sessionsLoading}
            pagination={{
              current: sessionsPage,
              pageSize: sessionsPageSize,
              total: sessionsTotal,
              showSizeChanger: true,
              onChange: (p, ps) => {
                setSessionsPage(p)
                setSessionsPageSize(ps)
              },
            }}
            locale={{ emptyText: <GlassEmpty text="暂无机器人通话会话记录" compact /> }}
          />
        </Space>
      )}

      {/* 新建 / 编辑 AI 语音机器人弹窗 */}
      <Modal
        title={
          editingBot
            ? t('编辑语音机器人：{{name}}', { name: editingBot.name })
            : t('新建 AI 语音机器人')
        }
        open={botModalOpen}
        onCancel={() => setBotModalOpen(false)}
        onOk={() => botForm.submit()}
        confirmLoading={savingBot}
        okText={editingBot ? t('保存') : t('创建')}
        destroyOnHidden
        width={740}
      >
        <Form
          form={botForm}
          layout="vertical"
          onFinish={handleSaveBot}
          style={{ marginTop: 8 }}
        >
          <Row gutter={16}>
            <Col xs={24} sm={12}>
              <Form.Item
                name="name"
                label={t('机器人名称')}
                rules={[{ required: true, message: t('请输入机器人名称') }]}
              >
                <Input placeholder={t('如：企业级技术支持语音机器人')} maxLength={128} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item
                name="code"
                label={t('机器人编码')}
                tooltip={t('租户内唯一，留空将按名称自动生成')}
                rules={[
                  {
                    pattern: /^[a-z0-9][a-z0-9_-]{1,63}$/,
                    message: t('仅支持小写字母、数字、下划线和连字符'),
                  },
                ]}
              >
                <Input placeholder={t('如 tech-support-bot')} disabled={Boolean(editingBot)} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={4}>
              <Form.Item name="enabled" label={t('启用')} valuePropName="checked">
                <FluidToggle size="md" ariaLabel={t('启用语音机器人')} />
              </Form.Item>
            </Col>
          </Row>

          <Row gutter={16}>
            <Col xs={24} sm={8}>
              <Form.Item
                name="agent_id"
                label={t('绑定 Agent Kernel')}
                tooltip={t('绑定后将使用 Agent Kernel 的人设与工具能力执行通话推理')}
              >
                <Select
                  allowClear
                  placeholder={t('默认直连大模型')}
                  options={agentDefs.map((a) => ({
                    value: a.id,
                    label: `${a.name} (${a.agent_key})`,
                  }))}
                />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item name="model_id" label={t('推理模型')}>
                <Select
                  allowClear
                  placeholder={t('租户默认模型')}
                  options={aiModels
                    .filter((m) => !m.capabilities?.length || m.capabilities.includes('chat'))
                    .map((m) => ({
                      value: m.id,
                      label: m.display_name || m.name,
                    }))}
                />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item name="collection_id" label={t('关联知识库')}>
                <Select
                  allowClear
                  placeholder={t('不绑定知识库')}
                  options={kbCollections.map((c) => ({
                    value: c.id,
                    label: c.name,
                  }))}
                />
              </Form.Item>
            </Col>
          </Row>

          <Form.Item
            name="greeting"
            label={t('接通欢迎语')}
            tooltip={t('来电接入机器人后首句播报的 TTS 欢迎语')}
          >
            <Input.TextArea
              rows={2}
              maxLength={500}
              placeholder={t('您好，欢迎致电智能语音助手，请问有什么可以帮您？')}
            />
          </Form.Item>

          <Form.Item
            name="system_prompt"
            label={t('系统提示词')}
            tooltip={t('约束机器人的身份定位、口语化回复长度、业务边界与转人工触发条件')}
          >
            <Input.TextArea
              rows={3}
              maxLength={4000}
              placeholder={t('你是专业客服语音助手，每次回答保持 2-3 句简明口语；遇复杂故障或客户要求转人工时主动转接。')}
            />
          </Form.Item>

          <Row gutter={16}>
            <Col xs={24} sm={8}>
              <Form.Item name="asr_provider" label={t('ASR 识别引擎')}>
                <Select options={ASR_PROVIDER_OPTIONS} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item name="tts_model" label={t('TTS 合成模型')}>
                <Input placeholder={t('如 tts-1 / cosyvoice-v1')} maxLength={64} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item name="voice_name" label={t('播报音色')}>
                <Input placeholder={t('如 alloy / nova / longxiaochun')} maxLength={64} />
              </Form.Item>
            </Col>
          </Row>

          <Row gutter={16}>
            <Col xs={12} sm={6}>
              <Form.Item
                name="barge_in_enabled"
                label={t('支持语音打断')}
                valuePropName="checked"
                tooltip={t('客户插话时 50ms 内停止播报并转入下一轮识别')}
              >
                <FluidToggle size="md" ariaLabel={t('支持语音打断')} />
              </Form.Item>
            </Col>
            <Col xs={12} sm={6}>
              <Form.Item
                name="enable_tools"
                label={t('允许工具调用')}
                valuePropName="checked"
                tooltip={t('允许机器人在通话中实时调用知识库检索、查工单等工具')}
              >
                <FluidToggle size="md" ariaLabel={t('允许工具调用')} />
              </Form.Item>
            </Col>
            <Col xs={12} sm={6}>
              <Form.Item
                name="silence_timeout_ms"
                label={t('端点静音超时(ms)')}
                tooltip={t('客户停顿达到该毫秒数后触发本轮回复')}
              >
                <InputNumber min={300} max={10000} step={100} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={12} sm={6}>
              <Form.Item
                name="max_turns"
                label={t('最大对话轮数')}
                tooltip={t('超过轮数上限后自动转接人工坐席队列')}
              >
                <InputNumber min={1} max={50} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
          </Row>

          <Row gutter={16}>
            <Col xs={24} sm={10}>
              <Form.Item
                name="handoff_queue_id"
                label={t('转人工目标 ACD 队列')}
                tooltip={t('触发转人工时将通话及摘要无缝入队至所选分布式 ACD 队列')}
              >
                <Select
                  allowClear
                  placeholder={t('默认人工队列')}
                  options={acdQueues.map((q) => ({
                    value: q.id,
                    label: `${q.name} (${q.code})`,
                  }))}
                />
              </Form.Item>
            </Col>
            <Col xs={24} sm={10}>
              <Form.Item
                name="handoff_keywords"
                label={t('转人工触发关键词')}
                tooltip={t('多个关键词用英文逗号分隔，客户说出任意词即刻转人工')}
              >
                <Input placeholder={DEFAULT_HANDOFF_KEYWORDS} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={4}>
              <Form.Item
                name="auto_create_ticket"
                label={t('自动建单')}
                valuePropName="checked"
                tooltip={t('转人工时自动创建工单并附带 AI 交接摘要')}
              >
                <FluidToggle size="md" ariaLabel={t('自动建单')} />
              </Form.Item>
            </Col>
          </Row>
        </Form>
      </Modal>

      {/* 会话详情与工具调用轨迹抽屉 */}
      <Drawer
        title={
          <Space size={8}>
            <RobotOutlined style={{ color: 'var(--c-primary)' }} />
            <span>{t('机器人会话详情')}</span>
            {detailSession?.bot_name && <Tag color="blue" variant="filled">{detailSession.bot_name}</Tag>}
          </Space>
        }
        open={detailOpen}
        onClose={() => setDetailOpen(false)}
        destroyOnHidden
        size="large"
      >
        {detailLoading && !detailSession ? (
          <div style={{ display: 'flex', justifyContent: 'center', padding: 48 }}>
            <Spin />
          </div>
        ) : detailSession ? (
          <Space orientation="vertical" size={16} style={{ width: '100%' }}>
            <Descriptions size="small" column={2} bordered>
              <Descriptions.Item label={t('通话 ID')}>
                <Text copyable className="cell-mono" style={{ fontSize: 12 }}>
                  {detailSession.call_id}
                </Text>
              </Descriptions.Item>
              <Descriptions.Item label={t('来电号码')}>
                <span className="cell-mono">{detailSession.caller_number || '—'}</span>
              </Descriptions.Item>
              <Descriptions.Item label={t('状态')}>
                <StatusPill
                  tone={SESSION_STATUS_META[detailSession.status]?.tone ?? 'muted'}
                  label={SESSION_STATUS_META[detailSession.status]?.label ?? detailSession.status}
                />
              </Descriptions.Item>
              <Descriptions.Item label={t('轮次 / 打断')}>
                {t('{{turns}} 轮 · 打断 {{barge}} 次', {
                  turns: detailSession.turn_count ?? 0,
                  barge: detailSession.barge_in_count ?? 0,
                })}
              </Descriptions.Item>
              <Descriptions.Item label={t('开始时间')}>
                <span className="cell-mono">{formatDateTime(detailSession.started_at)}</span>
              </Descriptions.Item>
              <Descriptions.Item label={t('结束时间')}>
                <span className="cell-mono">{formatDateTime(detailSession.ended_at)}</span>
              </Descriptions.Item>
            </Descriptions>

            {(detailSession.summary || detailSession.handoff_reason || detailSession.ticket_id > 0) && (
              <Card
                size="small"
                variant="borderless"
                style={{ background: 'rgba(59, 130, 246, 0.06)' }}
                title={
                  <Space size={6}>
                    <SwapOutlined style={{ color: 'var(--c-primary)' }} />
                    <span>{t('AI 摘要与交接信息')}</span>
                  </Space>
                }
                extra={
                  detailSession.ticket_id > 0 ? (
                    <Button
                      size="small"
                      type="primary"
                      icon={<FileTextOutlined />}
                      onClick={() => {
                        setDetailOpen(false)
                        navigate(`/ticket?id=${detailSession.ticket_id}`)
                      }}
                    >
                      {t('查看工单 #{{id}}', { id: detailSession.ticket_id })}
                    </Button>
                  ) : undefined
                }
              >
                <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                  {detailSession.summary && (
                    <Text style={{ fontSize: 13, lineHeight: 1.65 }}>{detailSession.summary}</Text>
                  )}
                  <Space size={6} wrap>
                    {detailSession.handoff_reason && (
                      <Tag color="gold" variant="filled">
                        {t('交接原因：{{reason}}', { reason: detailSession.handoff_reason })}
                      </Tag>
                    )}
                    {detailSession.handoff_queue_id > 0 && (
                      <Tag color="blue" variant="filled">
                        {t('目标队列：{{queue}}', {
                          queue:
                            queueMap.get(detailSession.handoff_queue_id)?.name
                            || `#${detailSession.handoff_queue_id}`,
                        })}
                      </Tag>
                    )}
                  </Space>
                </Space>
              </Card>
            )}

            <div>
              <div style={{ fontWeight: 600, marginBottom: 8, display: 'flex', alignItems: 'center', gap: 6 }}>
                <ToolOutlined />
                <span>{t('工具调用轨迹')}</span>
                <Badge count={detailSession.tool_calls?.length ?? 0} color="purple" showZero />
              </div>
              {renderToolCallCards(detailSession.tool_calls ?? [])}
            </div>

            <div>
              <div style={{ fontWeight: 600, marginBottom: 8, display: 'flex', alignItems: 'center', gap: 6 }}>
                <MessageOutlined />
                <span>{t('完整对话转写')}</span>
                <Badge count={detailSession.turns?.length ?? 0} color="blue" showZero />
              </div>
              {!detailSession.turns?.length ? (
                <GlassEmpty text="暂无对话内容" compact />
              ) : (
                <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                  {detailSession.turns.map((turn, idx) => {
                    const isUser = turn.role === 'user' || turn.role === 'customer'
                    return (
                      <div
                        key={idx}
                        style={{
                          padding: '8px 12px',
                          borderRadius: 10,
                          background: isUser
                            ? 'rgba(148, 163, 184, 0.10)'
                            : 'rgba(59, 130, 246, 0.08)',
                          borderLeft: `3px solid ${isUser ? 'var(--c-text-secondary, #64748b)' : 'var(--c-primary)'}`,
                        }}
                      >
                        <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 4 }} wrap>
                          <Space size={6}>
                            {isUser ? <UserOutlined /> : <RobotOutlined style={{ color: 'var(--c-primary)' }} />}
                            <Text strong style={{ fontSize: 12 }}>
                              {isUser ? t('客户') : detailSession.bot_name || t('AI 语音机器人')}
                            </Text>
                            {turn.barge_in && (
                              <Tag color="orange" icon={<ThunderboltOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                                {t('打断播报')}
                              </Tag>
                            )}
                          </Space>
                          {turn.timestamp && (
                            <span className="cell-mono cell-dim" style={{ fontSize: 11 }}>
                              {formatDateTime(turn.timestamp)}
                            </span>
                          )}
                        </Space>
                        <div style={{ fontSize: 13, lineHeight: 1.6 }}>{turn.text}</div>
                      </div>
                    )
                  })}
                </Space>
              )}
            </div>
          </Space>
        ) : (
          <GlassEmpty text="未找到会话数据" compact />
        )}
      </Drawer>

      {/* 模拟对话调试弹窗 */}
      <Modal
        title={
          <Space size={8}>
            <ExperimentOutlined style={{ color: 'var(--c-primary)' }} />
            <span>{t('模拟对话调试')}</span>
            {simBot && <Tag color="blue" variant="filled">{simBot.name}</Tag>}
          </Space>
        }
        open={Boolean(simBot)}
        onCancel={() => {
          setSimBot(null)
          setSimSession(null)
        }}
        footer={null}
        destroyOnHidden
        width={680}
      >
        {simBot && (
          <Space orientation="vertical" size={12} style={{ width: '100%', marginTop: 8 }}>
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                gap: 8,
                flexWrap: 'wrap',
              }}
            >
              <Space size={8} wrap>
                <Input
                  size="small"
                  style={{ width: 170 }}
                  prefix={<PhoneOutlined />}
                  value={simCaller}
                  onChange={(e) => setSimCaller(e.target.value)}
                  placeholder={t('模拟来电号码')}
                />
                {simCallUuid && (
                  <Tag variant="filled" className="cell-mono" style={{ marginInlineEnd: 0 }}>
                    {simCallUuid}
                  </Tag>
                )}
                {simSession && (
                  <StatusPill
                    tone={SESSION_STATUS_META[simSession.status]?.tone ?? 'muted'}
                    label={SESSION_STATUS_META[simSession.status]?.label ?? simSession.status}
                  />
                )}
              </Space>
              <Space size={6} wrap>
                <Button
                  size="small"
                  icon={<ReloadOutlined />}
                  loading={simBusy}
                  onClick={() => void startSimulatorSession(simBot, simCaller)}
                >
                  {t('重置会话')}
                </Button>
                <Button
                  size="small"
                  icon={<SwapOutlined />}
                  disabled={!simSession || simSession.status !== 'active' || simBusy}
                  onClick={() => void handleSimulatorHandoff()}
                >
                  {t('触发转人工')}
                </Button>
                <Button
                  size="small"
                  danger
                  icon={<StopOutlined />}
                  disabled={!simSession || simSession.status !== 'active' || simBusy}
                  onClick={() => void handleSimulatorStop()}
                >
                  {t('结束会话')}
                </Button>
              </Space>
            </div>

            {simSession?.status === 'handed_off' && (
              <Alert
                type="warning"
                showIcon
                title={t('会话已转交人工坐席队列')}
                description={
                  <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                    {simSession.summary && <div>{simSession.summary}</div>}
                    <Space size={8} wrap>
                      {simSession.handoff_reason && (
                        <Tag color="gold" variant="filled">
                          {t('交接原因：{{reason}}', { reason: simSession.handoff_reason })}
                        </Tag>
                      )}
                      {simSession.ticket_id > 0 && (
                        <Button
                          size="small"
                          type="link"
                          icon={<FileTextOutlined />}
                          style={{ padding: 0, height: 'auto' }}
                          onClick={() => {
                            setSimBot(null)
                            navigate(`/ticket?id=${simSession.ticket_id}`)
                          }}
                        >
                          {t('查看工单 #{{id}}', { id: simSession.ticket_id })}
                        </Button>
                      )}
                    </Space>
                  </Space>
                }
              />
            )}

            {/* 对话记录窗 */}
            <div
              ref={simTranscriptRef}
              style={{
                maxHeight: 320,
                minHeight: 180,
                overflowY: 'auto',
                padding: 12,
                borderRadius: 10,
                border: '1px solid var(--border-hairline, rgba(148, 163, 184, 0.2))',
                background: 'rgba(148, 163, 184, 0.04)',
              }}
            >
              {!simSession ? (
                <div style={{ display: 'flex', justifyContent: 'center', padding: 48 }}>
                  <Spin />
                </div>
              ) : (
                <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                  {(simSession.turns ?? []).map((turn, idx) => {
                    const isUser = turn.role === 'user' || turn.role === 'customer'
                    return (
                      <div
                        key={idx}
                        style={{
                          display: 'flex',
                          justifyContent: isUser ? 'flex-end' : 'flex-start',
                        }}
                      >
                        <div
                          style={{
                            maxWidth: '84%',
                            padding: '8px 12px',
                            borderRadius: 10,
                            background: isUser
                              ? 'var(--c-primary)'
                              : 'rgba(148, 163, 184, 0.14)',
                            color: isUser ? '#fff' : 'inherit',
                            fontSize: 13,
                            lineHeight: 1.55,
                          }}
                        >
                          {turn.text}
                        </div>
                      </div>
                    )
                  })}
                  {(simSession.tool_calls?.length ?? 0) > 0 && (
                    <div style={{ paddingTop: 4 }}>
                      <Text type="secondary" style={{ fontSize: 11, display: 'block', marginBottom: 4 }}>
                        {t('本会话已调用工具')}
                      </Text>
                      <Space size={4} wrap>
                        {simSession.tool_calls.map((tc, i) => (
                          <Tooltip key={`${tc.name}-${i}`} title={tc.result || tc.arguments || tc.name}>
                            <Tag color="purple" icon={<ToolOutlined />} variant="filled">
                              {tc.name}
                              {typeof tc.duration_ms === 'number' ? ` (${tc.duration_ms}ms)` : ''}
                            </Tag>
                          </Tooltip>
                        ))}
                      </Space>
                    </div>
                  )}
                </Space>
              )}
            </div>

            {/* 快捷测试话术 */}
            <Space size={6} wrap>
              <Text type="secondary" style={{ fontSize: 12 }}>{t('快捷试句：')}</Text>
              {[
                t('Okta OIDC 角色映射怎么配置？'),
                t('帮我查一下最近工单进度'),
                t('请帮我转人工客服'),
              ].map((sample) => (
                <Button
                  key={sample}
                  size="small"
                  disabled={!simSession || simSession.status !== 'active' || simBusy}
                  onClick={() => void handleSimulatorSend(sample)}
                >
                  {sample}
                </Button>
              ))}
            </Space>

            {/* 发送框 */}
            <Space.Compact style={{ width: '100%' }}>
              <Input
                value={simInput}
                onChange={(e) => setSimInput(e.target.value)}
                onPressEnter={() => void handleSimulatorSend()}
                disabled={!simSession || simSession.status !== 'active' || simBusy}
                placeholder={t('输入模拟客户语音转写内容，回车发送…')}
              />
              <Button
                type="primary"
                icon={<SendOutlined />}
                loading={simBusy}
                disabled={!simInput.trim() || !simSession || simSession.status !== 'active'}
                onClick={() => void handleSimulatorSend()}
              >
                {t('发送')}
              </Button>
            </Space.Compact>
          </Space>
        )}
      </Modal>
    </Space>
  )
}
