import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { useSearchParams } from 'react-router-dom'
import {
  Card, Row, Col, Statistic, Input, Space, Tag, Table, Button, Dropdown, Badge, Alert, Spin,
  Grid, Tooltip, Drawer, Typography, Tabs,
} from 'antd'
import { message } from '@/utils/feedback'
import {
  RadarChartOutlined, PhoneOutlined, TeamOutlined, ClockCircleOutlined,
  EyeOutlined, AudioOutlined, ApiOutlined, DisconnectOutlined, VideoCameraOutlined,
  DownOutlined, UserOutlined, LockOutlined, UnlockOutlined, RobotOutlined,
  WarningOutlined, CheckCircleOutlined, ThunderboltOutlined, SafetyOutlined,
  ClusterOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import type { MenuProps } from 'antd'
import dayjs from 'dayjs'
import {
  getCcMonitor, superviseCall, uuidRecord, fsHangup, setCcAgentStatus,
  pauseCallRecording, resumeCallRecording,
  listLiveAlerts, ackLiveAlert, parseLiveAlertEvent, parseLiveAlertAckEvent,
  getAcdWallboard, parseAcdQueueUpdatedEvent, parseAcdAgentStateEvent, parseDialerPacingUpdatedEvent,
  type CcMonitor, type CcMonitorMember, type CcMonitorAgent, type CcMonitorChannel,
  type LiveAlert, type AcdWallboard,
} from '@/api/cc'
import TableToolbar from '@/components/common/TableToolbar'
import TableRowActions from '@/components/common/TableRowActions'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill, { type StatusTone } from '@/components/common/StatusPill'
import { FluidToggle } from '@/components/dinggao'
import { useVisibilityInterval } from '@/hooks/useVisibilityInterval'
import { subscribeCcEvents, type CcCallEvent } from '@/utils/ccSocket'
import { webPhoneStore } from '@/components/cc/webPhoneStore'
import LiveAiCopilotPanel from '@/components/cc/LiveAiCopilotPanel'
import { formatDateTime } from '@/utils/format'
import ClusterTopologyTab from './ClusterTopologyTab'

const SUP_EXT_KEY = 'cc_supervisor_ext'

// mm:ss，用于等待时长与通话时长
function fmtDuration(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) sec = 0
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}

// FS `created` 与当前时刻的差（秒）；解析失败按 0 容错
function channelDurationSec(created: string): number {
  if (!created) return 0
  const t = dayjs(created)
  if (!t.isValid()) return 0
  const d = dayjs().diff(t, 'second')
  return d > 0 ? d : 0
}

// 坐席状态 → 语义色 + 圆点色 + 文案（文案为词典 key，渲染处 t() 翻译）
function agentStatusMeta(a: CcMonitorAgent): { tone: StatusTone; dotColor: string; text: string } {
  // 通话中优先于签入态展示
  if (a.state === 'In a queue call' || a.state === 'Receiving') {
    return { tone: 'info', dotColor: '#3b82f6', text: '通话中' }
  }
  switch (a.status) {
    case 'Available':
      return { tone: 'success', dotColor: '#10b981', text: '已签入' }
    case 'On Break':
      return { tone: 'warning', dotColor: '#f59e0b', text: '示忙' }
    case 'Logged Out':
      return { tone: 'muted', dotColor: '#94a3b8', text: '已签出' }
    default:
      return { tone: 'muted', dotColor: '#94a3b8', text: a.status || '未知' }
  }
}

const CALLSTATE_META: Record<string, { label: string; color: string }> = {
  RINGING: { label: '振铃中', color: 'processing' },
  EARLY: { label: '早期媒体', color: 'processing' },
  ACTIVE: { label: '通话中', color: 'success' },
  HELD: { label: '保持中', color: 'warning' },
  DOWN: { label: '结束中', color: 'default' },
}

function callstateTag(v: string, t: TFunction) {
  const meta = CALLSTATE_META[v]
  if (meta) return <Tag color={meta.color} variant="filled">{t(meta.label)}</Tag>
  return <Tag variant="filled">{v || '—'}</Tag>
}

function alertKindLabel(kind: LiveAlert['kind'], t: TFunction): string {
  switch (kind) {
    case 'compliance':
      return t('合规规则')
    case 'sentiment':
      return t('情绪')
    case 'amd':
      return t('AMD')
    default:
      return kind
  }
}

function alertSpeakerLabel(speaker: string | undefined, t: TFunction): string {
  switch ((speaker || '').toLowerCase()) {
    case 'customer':
      return t('客户')
    case 'agent':
      return t('坐席')
    default:
      return ''
  }
}

function recomputeWallboardSummary(wb: AcdWallboard): AcdWallboard {
  const totalWaiting = wb.queues.reduce((sum, q) => sum + (q.waiting_count || 0), 0)
  const readyAgents = wb.agents.length > 0
    ? wb.agents.filter((a) => a.state === 'ready').length
    : wb.queues.reduce((sum, q) => sum + (q.ready_agents || 0), 0)
  const busyAgents = wb.agents.length > 0
    ? wb.agents.filter((a) => a.state === 'busy' || a.state === 'wrap_up').length
    : wb.queues.reduce((sum, q) => sum + (q.busy_agents || 0) + (q.wrap_up_agents || 0), 0)
  const totalOffered = wb.queues.reduce((sum, q) => sum + (q.total_offered || 0), 0)
  const totalAbandoned = wb.queues.reduce((sum, q) => sum + (q.abandoned_count || 0), 0)
  const weightedSl = wb.queues.reduce(
    (sum, q) => sum + (q.service_level_pct || 0) * (q.total_offered || 0),
    0,
  )
  const overallSl = totalOffered > 0
    ? weightedSl / totalOffered
    : wb.queues.length > 0
      ? wb.queues.reduce((sum, q) => sum + (q.service_level_pct || 0), 0) / wb.queues.length
      : wb.summary.overall_sl_pct
  const overallAbandon = totalOffered > 0
    ? (totalAbandoned / totalOffered) * 100
    : wb.summary.overall_abandon_pct
  return {
    ...wb,
    summary: {
      total_waiting: totalWaiting,
      ready_agents: readyAgents,
      busy_agents: busyAgents,
      overall_sl_pct: Number(overallSl.toFixed(1)),
      overall_abandon_pct: Number(overallAbandon.toFixed(1)),
    },
  }
}

export default function CcMonitorPage() {
  const { t } = useTranslation()
  const [searchParams, setSearchParams] = useSearchParams()
  const screens = Grid.useBreakpoint()
  const compactActions = !screens.md
  const activeTab: 'realtime' | 'cluster' =
    searchParams.get('tab') === 'cluster' ? 'cluster' : 'realtime'
  const handleTabChange = (key: string) => {
    const next = new URLSearchParams(searchParams)
    if (key === 'cluster') next.set('tab', 'cluster')
    else next.delete('tab')
    setSearchParams(next, { replace: true })
  }
  const [data, setData] = useState<CcMonitor | null>(null)
  const [supExt, setSupExt] = useState<string>(() => localStorage.getItem(SUP_EXT_KEY) ?? '')
  const [autoRefresh, setAutoRefresh] = useState(true)
  const [monitorUnavailable, setMonitorUnavailable] = useState(false)
  // 首次加载 / 手动重试显示 loading；轮询与事件刷新走 silent 不闪烁
  const [loading, setLoading] = useState(true)
  // 手动录音中的通道
  const [recording, setRecording] = useState<Record<string, boolean>>({})
  // 隐私暂停录音状态覆盖（与 WS recording.paused/resumed 实时同步）
  const [pausedOverrides, setPausedOverrides] = useState<Record<string, boolean>>({})
  const [privacyBusy, setPrivacyBusy] = useState<Record<string, boolean>>({})
  // 实时合规 / 情绪告警流（未确认）与 AI 副驾驶侧滑抽屉
  const [liveAlerts, setLiveAlerts] = useState<LiveAlert[]>([])
  const [ackingAlerts, setAckingAlerts] = useState<Record<number, boolean>>({})
  const [copilotTarget, setCopilotTarget] = useState<{ uuid: string; cidNum?: string; dest?: string } | null>(null)
  // 分布式 ACD 实时看板（队列 SLA / 全渠道坐席 / 预测式外呼）
  const [wallboard, setWallboard] = useState<AcdWallboard | null>(null)
  // 轮询期间静默拉取，避免闪烁
  const silentRef = useRef(false)

  const fetchMonitor = useCallback(async (silent = false) => {
    if (!silent) setLoading(true)
    try {
      const res = await getCcMonitor()
      setData(res)
      setMonitorUnavailable(false)
    } catch {
      setMonitorUnavailable(true)
    } finally {
      if (!silent) setLoading(false)
    }
  }, [])

  const fetchLiveAlerts = useCallback(async () => {
    try {
      const res = await listLiveAlerts({ acknowledged: false, page: 1, page_size: 20 }, { silent: true })
      setLiveAlerts(res.list ?? [])
    } catch {
      /* silent */
    }
  }, [])

  const fetchWallboard = useCallback(async () => {
    try {
      const res = await getAcdWallboard({ silent: true })
      setWallboard(res)
    } catch {
      /* silent */
    }
  }, [])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (!active) return
      void fetchMonitor()
      void fetchLiveAlerts()
      void fetchWallboard()
    })
    return () => {
      active = false
    }
  }, [fetchMonitor, fetchLiveAlerts, fetchWallboard])

  // 10s 轮询兜底（事件驱动为主）；后台标签页暂停，回前台立即补一次。
  // autoRefresh 走 ref，开关不重建计时器；latest-ref 写入放 effect，
  // 读取点全在轮询/订阅回调里，提交后即生效。
  const autoRefreshRef = useRef(autoRefresh)
  useEffect(() => {
    autoRefreshRef.current = autoRefresh
  })
  useVisibilityInterval(() => {
    if (!autoRefreshRef.current || silentRef.current) return
    silentRef.current = true
    void Promise.all([fetchMonitor(true), fetchLiveAlerts(), fetchWallboard()]).finally(() => {
      silentRef.current = false
    })
  }, 10000, false)

  // 事件驱动为主：收到实时话务事件立即同步隐私录音状态或实时合规告警（轮询 10s 兜底）。
  useEffect(() => {
    if (!autoRefresh) return
    const unsub = subscribeCcEvents((ev: CcCallEvent) => {
      if (ev.type === 'call.alert') {
        const al = parseLiveAlertEvent(ev)
        if (al && !al.acknowledged) {
          setLiveAlerts((prev) => {
            const idx = prev.findIndex((x) => x.id === al.id)
            if (idx >= 0) {
              const next = prev.slice()
              next[idx] = { ...next[idx], ...al }
              return next
            }
            return [al, ...prev].slice(0, 50)
          })
        }
        return
      }
      if (ev.type === 'call.alert.acked') {
        const ack = parseLiveAlertAckEvent(ev)
        if (ack) {
          setLiveAlerts((prev) => prev.filter((x) => x.id !== ack.id))
        }
        return
      }
      if (ev.type === 'acd.queue.updated') {
        const stats = parseAcdQueueUpdatedEvent(ev)
        if (stats) {
          setWallboard((prev) => {
            if (!prev) return prev
            const idx = prev.queues.findIndex((q) => q.queue_id === stats.queue_id)
            const nextQueues = prev.queues.slice()
            if (idx >= 0) nextQueues[idx] = { ...nextQueues[idx], ...stats }
            else nextQueues.push(stats)
            return recomputeWallboardSummary({ ...prev, queues: nextQueues })
          })
        }
        return
      }
      if (ev.type === 'acd.agent.state') {
        const cap = parseAcdAgentStateEvent(ev)
        if (cap) {
          setWallboard((prev) => {
            if (!prev) return prev
            const idx = prev.agents.findIndex((a) => a.user_id === cap.user_id)
            const nextAgents = prev.agents.slice()
            if (idx >= 0) nextAgents[idx] = { ...nextAgents[idx], ...cap }
            else nextAgents.push(cap)
            return recomputeWallboardSummary({ ...prev, agents: nextAgents })
          })
        }
        return
      }
      if (ev.type === 'dialer.pacing.updated') {
        const pacing = parseDialerPacingUpdatedEvent(ev)
        if (pacing) {
          setWallboard((prev) => {
            if (!prev) return prev
            const idx = prev.active_campaigns.findIndex((c) => c.campaign_id === pacing.campaign_id)
            const nextCamps = prev.active_campaigns.slice()
            if (idx >= 0) nextCamps[idx] = { ...nextCamps[idx], ...pacing }
            else if (pacing.running) nextCamps.push(pacing)
            return { ...prev, active_campaigns: nextCamps }
          })
        }
        return
      }
      if (ev.type === 'acd.call.assigned') {
        void fetchWallboard()
        return
      }
      if (
        ev.type === 'call.transcript'
        || ev.type === 'call.assist'
        || ev.type === 'call.amd'
        || ev.type === 'voice.stream.started'
        || ev.type === 'voice.stream.stopped'
      ) {
        return
      }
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
      }
      if (silentRef.current) return
      silentRef.current = true
      fetchMonitor(true).finally(() => { silentRef.current = false })
    })
    return unsub
  }, [autoRefresh, fetchMonitor, fetchWallboard])

  const onSupExtChange = (v: string) => {
    setSupExt(v)
    localStorage.setItem(SUP_EXT_KEY, v)
  }

  const queues = data?.queues ?? []
  const agents = data?.agents ?? []
  const channels = data?.channels ?? []
  const queuedTotal = queues.reduce((n, q) => n + q.members.length, 0)
  const onlineAgents = agents.filter((a) => a.status === 'Available' || a.state === 'In a queue call' || a.state === 'Receiving').length

  // ---- 一键监听/耳语/强插 ----
  const requireSupExt = (): boolean => {
    if (!/^[0-9*#+]{2,32}$/.test(supExt.trim())) {
      message.warning(t('请先在顶部填写班长分机号'))
      return false
    }
    return true
  }

  const handleSupervise = async (uuid: string, mode: 'listen' | 'whisper' | 'barge') => {
    if (!requireSupExt()) return
    const label = { listen: t('监听'), whisper: t('耳语'), barge: t('强插') }[mode]
    try {
      await superviseCall(supExt.trim(), uuid, mode)
      message.success(t('已发起{{label}}：分机 {{ext}} 将振铃，接起后进入（话机 0静默/1耳语/2对客/3强插 切换）', { label, ext: supExt }))
    } catch (e) {
      message.error((e as Error)?.message || t('发起{{label}}失败', { label }))
    }
  }

  const handleRecordToggle = async (uuid: string) => {
    const active = !!recording[uuid]
    try {
      await uuidRecord(uuid, active ? 'stop' : 'start')
      setRecording((prev) => ({ ...prev, [uuid]: !active }))
      message.success(active ? t('已停止录音') : t('已开始录音（文件带 manual- 前缀）'))
    } catch (e) {
      message.error((e as Error)?.message || t('录音操作失败'))
    }
  }

  const isRecordingPaused = (ch: CcMonitorChannel) => pausedOverrides[ch.uuid] ?? Boolean(ch.recording_paused)

  const handleRecordingPrivacyToggle = async (uuid: string, currentlyPaused: boolean) => {
    if (privacyBusy[uuid]) return
    setPrivacyBusy((prev) => ({ ...prev, [uuid]: true }))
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
      setPrivacyBusy((prev) => ({ ...prev, [uuid]: false }))
    }
  }

  const handleHangup = async (uuid: string) => {
    try {
      await fsHangup(uuid)
      message.success(t('已强拆通道'))
      fetchMonitor(true)
    } catch (e) {
      message.error((e as Error)?.message || t('强拆失败'))
    }
  }

  const handleAckAlert = async (alertId: number) => {
    if (ackingAlerts[alertId]) return
    setAckingAlerts((prev) => ({ ...prev, [alertId]: true }))
    try {
      await ackLiveAlert(alertId)
      setLiveAlerts((prev) => prev.filter((a) => a.id !== alertId))
      message.success(t('已确认实时告警'))
    } catch (e) {
      message.error((e as Error)?.message || t('确认告警失败'))
    } finally {
      setAckingAlerts((prev) => ({ ...prev, [alertId]: false }))
    }
  }

  const handleAgentStatus = async (ext: string, status: 'available' | 'on-break' | 'logged-out') => {
    const label = { available: t('签入'), 'on-break': t('示忙'), 'logged-out': t('签出') }[status]
    try {
      await setCcAgentStatus(ext, status)
      message.success(t('坐席 {{ext}} 已{{label}}', { ext, label }))
      fetchMonitor(true)
    } catch (e) {
      message.error((e as Error)?.message || t('{{label}}失败', { label }))
    }
  }

  const agentMenu = (ext: string): MenuProps => ({
    items: [
      { key: 'available', label: t('签入（Available）') },
      { key: 'on-break', label: t('示忙（On Break）') },
      { key: 'logged-out', label: t('签出（Logged Out）') },
    ],
    onClick: ({ key }) => handleAgentStatus(ext, key as 'available' | 'on-break' | 'logged-out'),
  })

  // 排队明细小表列
  const memberColumns: ColumnsType<CcMonitorMember> = [
    {
      title: t('号码'),
      dataIndex: 'cid_number',
      render: (v: string) => <span className="cell-mono">{v || t('匿名')}</span>,
    },
    {
      title: t('等待'),
      dataIndex: 'wait_sec',
      width: 80,
      render: (v: number) => (
        <span style={{ color: v > 60 ? 'var(--c-error)' : undefined, fontVariantNumeric: 'tabular-nums' }}>
          {fmtDuration(v)}
        </span>
      ),
    },
    { title: t('位置'), dataIndex: 'position', width: 60, align: 'center' },
  ]

  // 通话区列
  const channelColumns: ColumnsType<CcMonitorChannel> = [
    {
      title: t('主叫'),
      dataIndex: 'cid_num',
      width: 130,
      render: (v: string) => <span className="cell-mono">{v || '—'}</span>,
    },
    {
      title: t('被叫'),
      dataIndex: 'dest',
      width: 130,
      render: (v: string) => <span className="cell-mono">{v || '—'}</span>,
    },
    {
      title: t('状态'),
      dataIndex: 'callstate',
      width: 196,
      render: (v: string, row: CcMonitorChannel) => {
        const paused = isRecordingPaused(row)
        return (
          <Space size={6} wrap>
            {callstateTag(v, t)}
            {paused && (
              <Tooltip title={t('PCI/PII 隐私保护：当前通话录音已静音遮蔽')}>
                <Tag color="warning" icon={<LockOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                  {t('隐私暂停录音')}
                </Tag>
              </Tooltip>
            )}
          </Space>
        )
      },
    },
    {
      title: t('时长'),
      dataIndex: 'created',
      width: 90,
      render: (v: string) => (
        <span style={{ fontVariantNumeric: 'tabular-nums' }}>{fmtDuration(channelDurationSec(v))}</span>
      ),
    },
    {
      title: t('操作'),
      key: 'action',
      width: compactActions ? 48 : 268,
      align: 'center' as const,
      fixed: 'right' as const,
      render: (_, row) => {
        const paused = isRecordingPaused(row)
        return (
          <TableRowActions
            menuOnly={compactActions}
            maxInline={4}
            ariaLabel={t('更多操作：{{name}}', { name: row.uuid.slice(0, 8) })}
            actions={[
              {
                key: 'copilot',
                label: t('AI 副驾驶'),
                icon: <RobotOutlined />,
                onClick: () => setCopilotTarget({ uuid: row.uuid, cidNum: row.cid_num, dest: row.dest }),
              },
              {
                key: 'privacy-record',
                label: paused ? t('恢复录音') : t('暂停录音'),
                icon: paused ? <UnlockOutlined /> : <LockOutlined />,
                danger: paused,
                disabled: !!privacyBusy[row.uuid],
                onClick: () => { void handleRecordingPrivacyToggle(row.uuid, paused) },
              },
              {
                key: 'listen',
                label: t('监听'),
                icon: <EyeOutlined />,
                onClick: () => handleSupervise(row.uuid, 'listen'),
              },
              {
                key: 'whisper',
                label: t('耳语'),
                icon: <AudioOutlined />,
                onClick: () => handleSupervise(row.uuid, 'whisper'),
              },
              {
                key: 'barge',
                label: t('强插'),
                icon: <ApiOutlined />,
                onClick: () => handleSupervise(row.uuid, 'barge'),
              },
              {
                key: 'record',
                label: recording[row.uuid] ? t('停录') : t('随录'),
                icon: <VideoCameraOutlined />,
                danger: !!recording[row.uuid],
                onClick: () => handleRecordToggle(row.uuid),
              },
              {
                key: 'hangup',
                label: t('强拆'),
                icon: <DisconnectOutlined />,
                danger: true,
                confirm: {
                  title: t('确认强拆该通道？'),
                  description: t('通话将被立即挂断（MANAGER_REQUEST）'),
                },
                onClick: () => { void handleHangup(row.uuid) },
              },
            ]}
          />
        )
      },
    },
  ]

  const realtimeMonitorContent = (
    <>
      {monitorUnavailable && (
        <Alert
          type="warning"
          showIcon
          title={t('话务监控服务暂不可用')}
          description={t('请检查 FreeSWITCH 控制接口配置或稍后重试。已有监控数据将继续保留。')}
          action={<Button size="small" onClick={() => void fetchMonitor()}>{t('重试')}</Button>}
          style={{ marginBottom: 16 }}
        />
      )}
      {loading && !data ? (
        <div style={{ padding: 64, textAlign: 'center' }}><Spin size="large" /></div>
      ) : (
        <>
      {/* 顶部班长条 + 概览 */}
      <Card className="list-filter-card" variant="borderless">
        <Row gutter={[16, 16]} align="middle">
          <Col xs={24} md={8}>
            <Space orientation="vertical" size={4} style={{ width: '100%' }}>
              <span className="cell-dim" style={{ fontSize: 13 }}>{t('班长分机（监听/耳语/强插用）')}</span>
              <Input
                placeholder={t('班长分机号（话机或网页坐席，如 1000）')}
                prefix={<UserOutlined />}
                value={supExt}
                onChange={(e) => onSupExtChange(e.target.value)}
                allowClear
              />
            </Space>
          </Col>
          <Col xs={8} md={5}>
            <Statistic title={t('进行中通话')} value={channels.length} prefix={<PhoneOutlined />} />
          </Col>
          <Col xs={8} md={5}>
            <Statistic title={t('排队总数')} value={queuedTotal} prefix={<ClockCircleOutlined />}
              styles={{ content: queuedTotal > 0 ? { color: 'var(--c-orange)' } : undefined }} />
          </Col>
          <Col xs={8} md={4}>
            <Statistic title={t('在线坐席')} value={onlineAgents} prefix={<TeamOutlined />} />
          </Col>
          <Col xs={24} md={2} style={{ textAlign: 'right' }}>
            <Space size={6}>
              <span className="cell-dim" style={{ fontSize: 12 }}>{t('自动')}</span>
              <FluidToggle size="sm" checked={autoRefresh} onChange={setAutoRefresh} ariaLabel={t('自动')} />
            </Space>
          </Col>
        </Row>
      </Card>

      {/* 分布式 ACD 实时看板 */}
      <Card className="list-main-card" variant="borderless" style={{ marginTop: 16 }}>
        <TableToolbar
          title="分布式 ACD 实时看板"
          total={wallboard?.queues.length ?? 0}
          icon={<ThunderboltOutlined />}
          gradient="linear-gradient(135deg, #2563eb, #06b6d4)"
          extra={
            <Button size="small" onClick={() => void fetchWallboard()}>
              {t('刷新')}
            </Button>
          }
        />
        {!wallboard ? (
          <GlassEmpty text="暂无分布式 ACD 实时看板数据" compact />
        ) : (
          <Space orientation="vertical" size={14} style={{ width: '100%' }}>
            <Row gutter={[12, 12]}>
              <Col xs={12} sm={8} md={5}>
                <div
                  style={{
                    padding: '10px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: '1px solid var(--border-hairline)',
                    background: 'var(--surface-subtle)',
                  }}
                >
                  <Statistic
                    title={t('总排队数')}
                    value={wallboard.summary.total_waiting}
                    styles={{
                      content: {
                        fontSize: 22,
                        color: wallboard.summary.total_waiting > 0 ? 'var(--c-orange, #ea580c)' : undefined,
                      },
                    }}
                  />
                </div>
              </Col>
              <Col xs={12} sm={8} md={5}>
                <div
                  style={{
                    padding: '10px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: '1px solid var(--border-hairline)',
                    background: 'var(--surface-subtle)',
                  }}
                >
                  <Statistic
                    title={t('就绪坐席')}
                    value={wallboard.summary.ready_agents}
                    styles={{ content: { fontSize: 22, color: 'var(--c-success, #16a34a)' } }}
                  />
                </div>
              </Col>
              <Col xs={12} sm={8} md={4}>
                <div
                  style={{
                    padding: '10px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: '1px solid var(--border-hairline)',
                    background: 'var(--surface-subtle)',
                  }}
                >
                  <Statistic
                    title={t('忙碌坐席')}
                    value={wallboard.summary.busy_agents}
                    styles={{ content: { fontSize: 22, color: 'var(--c-primary, #2563eb)' } }}
                  />
                </div>
              </Col>
              <Col xs={12} sm={12} md={5}>
                <div
                  style={{
                    padding: '10px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: '1px solid var(--border-hairline)',
                    background: 'var(--surface-subtle)',
                  }}
                >
                  <Statistic
                    title={t('综合服务水平 SL%')}
                    value={wallboard.summary.overall_sl_pct}
                    precision={1}
                    suffix="%"
                    styles={{
                      content: {
                        fontSize: 22,
                        color:
                          wallboard.summary.overall_sl_pct >= 85
                            ? 'var(--c-success, #16a34a)'
                            : wallboard.summary.overall_sl_pct >= 70
                              ? 'var(--c-warning, #d97706)'
                              : 'var(--c-error, #dc2626)',
                      },
                    }}
                  />
                </div>
              </Col>
              <Col xs={12} sm={12} md={5}>
                <div
                  style={{
                    padding: '10px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: '1px solid var(--border-hairline)',
                    background: 'var(--surface-subtle)',
                  }}
                >
                  <Statistic
                    title={t('综合放弃率%')}
                    value={wallboard.summary.overall_abandon_pct}
                    precision={1}
                    suffix="%"
                    styles={{
                      content: {
                        fontSize: 22,
                        color:
                          wallboard.summary.overall_abandon_pct >= 5
                            ? 'var(--c-error, #dc2626)'
                            : wallboard.summary.overall_abandon_pct >= 3
                              ? 'var(--c-warning, #d97706)'
                              : 'var(--c-success, #16a34a)',
                      },
                    }}
                  />
                </div>
              </Col>
            </Row>

            {wallboard.queues.length > 0 && (
              <Row gutter={[12, 12]}>
                {wallboard.queues.map((q) => {
                  const maxWaitSec = Math.round((q.max_wait_ms || 0) / 1000)
                  const asaSec = ((q.avg_speed_of_answer_ms || 0) / 1000).toFixed(1)
                  const slColor = q.service_level_pct >= 85 ? 'success' : q.service_level_pct >= 70 ? 'warning' : 'error'
                  const abColor = q.abandon_rate_pct >= 5 ? 'error' : q.abandon_rate_pct >= 3 ? 'warning' : 'success'
                  return (
                    <Col key={q.queue_id} xs={24} sm={12} lg={8}>
                      <div
                        style={{
                          padding: '12px 14px',
                          borderRadius: 'var(--radius-card, 12px)',
                          border: '1px solid var(--border-hairline)',
                          background: 'var(--surface-subtle)',
                        }}
                      >
                        <Space style={{ justifyContent: 'space-between', width: '100%' }} align="start">
                          <div>
                            <Typography.Text strong>{q.queue_name || `#${q.queue_id}`}</Typography.Text>
                            {q.queue_code && (
                              <div>
                                <span className="cell-mono cell-dim" style={{ fontSize: 11 }}>
                                  {q.queue_code}
                                </span>
                              </div>
                            )}
                          </div>
                          <Space size={4}>
                            <Tag color={slColor} variant="filled" style={{ marginInlineEnd: 0 }}>
                              SL {q.service_level_pct.toFixed(1)}%
                            </Tag>
                            <Tag color={abColor} variant="filled" style={{ marginInlineEnd: 0 }}>
                              {t('放弃')} {q.abandon_rate_pct.toFixed(1)}%
                            </Tag>
                          </Space>
                        </Space>
                        <Space size={12} wrap style={{ marginTop: 8, fontSize: 12 }}>
                          <span>
                            {t('排队中')}{' '}
                            <strong style={{ color: q.waiting_count > 0 ? 'var(--c-orange, #ea580c)' : undefined }}>
                              {q.waiting_count}
                            </strong>
                          </span>
                          <span className="cell-dim">
                            {t('最长等待')} <span className="cell-mono">{fmtDuration(maxWaitSec)}</span>
                          </span>
                          <span className="cell-dim">
                            ASA <span className="cell-mono">{asaSec}s</span>
                          </span>
                          <span className="cell-dim">
                            {t('就绪 {{r}} · 忙碌 {{b}}', { r: q.ready_agents, b: q.busy_agents })}
                          </span>
                        </Space>
                      </div>
                    </Col>
                  )
                })}
              </Row>
            )}

            {wallboard.active_campaigns.length > 0 && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                <span className="cell-dim" style={{ fontSize: 12 }}>
                  {t('活跃预测式 / 渐进式外呼批次')}
                </span>
                <Row gutter={[12, 12]}>
                  {wallboard.active_campaigns.map((camp) => {
                    const target = Math.max(camp.target_abandon_rate || 3, 0.1)
                    const abHigh = camp.abandon_rate_pct >= target
                    const abWarn = !abHigh && camp.abandon_rate_pct >= target * 0.75
                    return (
                      <Col key={camp.campaign_id} xs={24} lg={12}>
                        <div
                          style={{
                            padding: '10px 14px',
                            borderRadius: 'var(--radius-card, 12px)',
                            border: `1px solid ${camp.throttled || abHigh ? 'var(--c-warning, #d97706)' : 'var(--border-hairline)'}`,
                            background: 'var(--surface-subtle)',
                            display: 'flex',
                            justifyContent: 'space-between',
                            alignItems: 'center',
                            gap: 10,
                            flexWrap: 'wrap',
                          }}
                        >
                          <Space size={6} wrap>
                            <Typography.Text strong>{camp.name || `#${camp.campaign_id}`}</Typography.Text>
                            <Tag color={camp.dial_mode === 'predictive' ? 'purple' : 'blue'} variant="filled" style={{ marginInlineEnd: 0 }}>
                              {camp.dial_mode === 'predictive' ? t('预测式') : t('渐进式')}
                            </Tag>
                            {camp.throttled && (
                              <Tag color="error" icon={<SafetyOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                                {t('自动降速保护')}
                              </Tag>
                            )}
                          </Space>
                          <Space size={10} wrap style={{ fontSize: 12 }}>
                            <span>
                              {t('当前倍率')} <strong className="cell-mono">{camp.current_pacing_ratio.toFixed(2)}x</strong>
                            </span>
                            <span>
                              ASR <strong className="cell-mono">{camp.answer_rate_pct.toFixed(1)}%</strong>
                            </span>
                            <span>
                              {t('放弃率%')}{' '}
                              <strong
                                className="cell-mono"
                                style={{
                                  color: abHigh
                                    ? 'var(--c-error, #dc2626)'
                                    : abWarn
                                      ? 'var(--c-warning, #d97706)'
                                      : 'var(--c-success, #16a34a)',
                                }}
                              >
                                {camp.abandon_rate_pct.toFixed(1)}%
                              </strong>
                            </span>
                            <span className="cell-dim">
                              {t('空闲坐席')} {camp.idle_agents} · {t('在途外呼')} {camp.active_dials}
                            </span>
                          </Space>
                        </div>
                      </Col>
                    )
                  })}
                </Row>
              </div>
            )}
          </Space>
        )}
      </Card>

      {/* 队列区 */}
      <Card className="list-main-card" variant="borderless" style={{ marginTop: 16 }}>
        <TableToolbar title="队列盯盘" total={queues.length} />
        {queues.length === 0 ? (
          <GlassEmpty text="暂无队列" compact />
        ) : (
          <Row gutter={[16, 16]}>
            {queues.map((q) => {
              const longest = q.longest_wait_sec
              return (
                <Col key={q.name} xs={24} sm={12} lg={8} xxl={6}>
                  <div
                    className="cc-monitor-queue-card"
                    style={{
                      height: '100%',
                      display: 'flex',
                      flexDirection: 'column',
                      padding: '12px 14px',
                      borderRadius: 'var(--radius-card, 12px)',
                      border: '1px solid var(--border-hairline)',
                      background: 'var(--surface-subtle)',
                    }}
                  >
                    <Space style={{ justifyContent: 'space-between', width: '100%' }} align="start">
                      <Space orientation="vertical" size={0}>
                        <strong>{q.name}</strong>
                        <span className="cell-dim" style={{ fontSize: 12 }}>{q.strategy || t('默认')}</span>
                      </Space>
                      <Statistic
                        value={q.members.length}
                        styles={{
                          content: {
                            fontSize: 32,
                            color: q.members.length > 0 ? 'var(--c-orange)' : undefined,
                            lineHeight: 1,
                          },
                        }}
                      />
                    </Space>
                    <Space size={16} style={{ marginTop: 8 }} wrap>
                      <span className="cell-dim" style={{ fontSize: 12 }}>
                        {t('最长等待')}{' '}
                        <span style={{ color: longest > 60 ? 'var(--c-error)' : undefined, fontVariantNumeric: 'tabular-nums' }}>
                          {fmtDuration(longest)}
                        </span>
                      </span>
                      <span className="cell-dim" style={{ fontSize: 12 }}>
                        {t('接通')} <Tag color="green">{q.calls_answered}</Tag>
                        {t('放弃')} <Tag color="volcano">{q.calls_abandoned}</Tag>
                      </span>
                    </Space>
                    <Table
                      style={{ marginTop: 8 }}
                      size="small"
                      rowKey={(m) => `${q.name}-${m.cid_number}-${m.position}`}
                      columns={memberColumns}
                      dataSource={q.members}
                      pagination={false}
                      scroll={{ x: 'max-content' }}
                      locale={{ emptyText: <GlassEmpty text="无人排队" compact /> }}
                    />
                  </div>
                </Col>
              )
            })}
          </Row>
        )}
      </Card>

      {/* 坐席区 */}
      <Card className="list-main-card" variant="borderless" style={{ marginTop: 16 }}>
        <TableToolbar title="坐席网格" total={agents.length} />
        {agents.length === 0 ? (
          <GlassEmpty text="暂无坐席" compact />
        ) : (
          <Row gutter={[12, 12]}>
            {agents.map((a) => {
              const meta = agentStatusMeta(a)
              return (
                <Col key={a.ext} xs={12} sm={8} md={6} lg={4}>
                  <Dropdown menu={agentMenu(a.ext)} trigger={['click']}>
                    <div
                      role="button"
                      tabIndex={0}
                      className="cc-monitor-agent-card"
                      style={{
                        height: '100%',
                        padding: '10px 12px',
                        borderRadius: 'var(--radius-card, 12px)',
                        border: '1px solid var(--border-hairline)',
                        background: 'var(--surface-subtle)',
                        cursor: 'pointer',
                      }}
                    >
                      <Space style={{ justifyContent: 'space-between', width: '100%' }}>
                        <Space size={6}>
                          <Badge color={meta.dotColor} />
                          <strong className="cell-mono">{a.ext}</strong>
                        </Space>
                        <DownOutlined style={{ fontSize: 10, opacity: 0.45 }} />
                      </Space>
                      <div style={{ marginTop: 6 }}>
                        <StatusPill
                          tone={meta.tone}
                          label={meta.text}
                          pulse={meta.tone === 'success' || meta.tone === 'info'}
                        />
                      </div>
                    </div>
                  </Dropdown>
                </Col>
              )
            })}
          </Row>
        )}
      </Card>

      {/* 实时合规告警流 */}
      <Card className="list-main-card" variant="borderless" style={{ marginTop: 16 }}>
        <TableToolbar
          title="实时合规告警"
          total={liveAlerts.length}
          icon={<WarningOutlined />}
          gradient="linear-gradient(135deg, #dc2626, #f59e0b)"
          extra={
            <Space size={8}>
              <Button size="small" onClick={() => void fetchLiveAlerts()}>
                {t('刷新')}
              </Button>
            </Space>
          }
        />
        {liveAlerts.length === 0 ? (
          <GlassEmpty text="暂无待处理实时合规告警" compact />
        ) : (
          <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
            {liveAlerts.map((al) => {
              const isCritical = al.severity === 'critical'
              const isWarn = al.severity === 'warn'
              const borderAccent = isCritical
                ? 'var(--c-error-strong, #b91c1c)'
                : isWarn
                  ? 'var(--c-warning, #d97706)'
                  : 'var(--c-primary, #2563eb)'
              const bgTint = isCritical
                ? 'rgba(220, 38, 38, 0.08)'
                : isWarn
                  ? 'rgba(217, 119, 6, 0.09)'
                  : 'rgba(37, 99, 235, 0.07)'
              const speakerText = alertSpeakerLabel(al.speaker, t)
              const matchedChannel = channels.find((c) => c.uuid === al.call_id)
              return (
                <div
                  key={al.id}
                  role="alert"
                  style={{
                    padding: '10px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: `1px solid ${borderAccent}`,
                    borderLeftWidth: 3,
                    background: bgTint,
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 12,
                    flexWrap: 'wrap',
                  }}
                >
                  <div style={{ minWidth: 0, flex: '1 1 320px' }}>
                    <Space size={6} wrap>
                      <Tag
                        color={isCritical ? 'error' : isWarn ? 'warning' : 'processing'}
                        variant="filled"
                        style={{ marginInlineEnd: 0 }}
                      >
                        {isCritical ? t('高危') : isWarn ? t('预警') : t('提示')}
                      </Tag>
                      <Tag variant="filled" style={{ marginInlineEnd: 0 }}>
                        {alertKindLabel(al.kind, t)}
                      </Tag>
                      <Typography.Text strong>{al.rule_name}</Typography.Text>
                      <span className="cell-mono cell-dim" style={{ fontSize: 12 }}>
                        {matchedChannel
                          ? `${matchedChannel.cid_num || '—'} → ${matchedChannel.dest || '—'}`
                          : al.call_id}
                      </span>
                      {speakerText && (
                        <Tag variant="filled" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                          {speakerText}
                        </Tag>
                      )}
                      {al.created_at && (
                        <span className="cell-dim cell-time" style={{ fontSize: 12 }}>
                          {formatDateTime(al.created_at)}
                        </span>
                      )}
                    </Space>
                    {al.matched_text && (
                      <div style={{ marginTop: 4, fontSize: 13, lineHeight: 1.5, wordBreak: 'break-word' }}>
                        「{al.matched_text}」
                      </div>
                    )}
                  </div>
                  <Space size={6} wrap>
                    <Button
                      size="small"
                      icon={<RobotOutlined />}
                      onClick={() =>
                        setCopilotTarget({
                          uuid: al.call_id,
                          cidNum: matchedChannel?.cid_num,
                          dest: matchedChannel?.dest,
                        })
                      }
                    >
                      {t('AI 副驾驶')}
                    </Button>
                    <Button
                      size="small"
                      icon={<EyeOutlined />}
                      onClick={() => void handleSupervise(al.call_id, 'listen')}
                    >
                      {t('监听')}
                    </Button>
                    <Button
                      size="small"
                      icon={<AudioOutlined />}
                      onClick={() => void handleSupervise(al.call_id, 'whisper')}
                    >
                      {t('耳语')}
                    </Button>
                    <Button
                      size="small"
                      danger
                      icon={<ApiOutlined />}
                      onClick={() => void handleSupervise(al.call_id, 'barge')}
                    >
                      {t('强插')}
                    </Button>
                    <Button
                      size="small"
                      type="primary"
                      icon={<CheckCircleOutlined />}
                      loading={!!ackingAlerts[al.id]}
                      onClick={() => void handleAckAlert(al.id)}
                    >
                      {t('确认告警')}
                    </Button>
                  </Space>
                </div>
              )
            })}
          </div>
        )}
      </Card>

      {/* 通话区 */}
      <Card className="list-main-card" variant="borderless" style={{ marginTop: 16 }}>
        <TableToolbar
          title="进行中通话"
          total={channels.length}
          extra={
            <span className="cell-dim" style={{ fontSize: 12 }}>
              <RadarChartOutlined /> {t('监听需班长分机在线（话机或网页坐席）')}
            </span>
          }
        />
        <Table
          rowKey="uuid"
          scroll={{ x: 'max-content' }}
          className="list-table"
          columns={channelColumns}
          dataSource={channels}
          pagination={false}
          locale={{ emptyText: <GlassEmpty text="当前没有进行中的通话" compact /> }}
        />
      </Card>

      <Drawer
        title={
          <Space size={8} wrap>
            <RobotOutlined />
            <span>{t('AI 实时副驾驶')}</span>
            {copilotTarget?.cidNum && (
              <Tag variant="filled" className="cell-mono" style={{ marginInlineEnd: 0 }}>
                {copilotTarget.cidNum} → {copilotTarget.dest || '—'}
              </Tag>
            )}
          </Space>
        }
        open={!!copilotTarget}
        onClose={() => setCopilotTarget(null)}
        width={compactActions ? '100%' : 560}
        destroyOnHidden
      >
        {copilotTarget && (
          <LiveAiCopilotPanel
            callId={copilotTarget.uuid}
            onSupervisorAction={(mode, cid) => {
              void handleSupervise(cid, mode)
            }}
          />
        )}
      </Drawer>
        </>
      )}
    </>
  )

  return (
    <div className="page-list cc-monitor-page">
      <Tabs
        className="page-tabs"
        activeKey={activeTab}
        onChange={handleTabChange}
        items={[
          {
            key: 'realtime',
            label: (
              <Space size={6}>
                <RadarChartOutlined />
                <span>{t('实时监控大屏')}</span>
              </Space>
            ),
            children: realtimeMonitorContent,
          },
          {
            key: 'cluster',
            label: (
              <Space size={6}>
                <ClusterOutlined />
                <span>{t('媒体集群与 SIP 域')}</span>
              </Space>
            ),
            children: (
              <ClusterTopologyTab
                compactActions={compactActions}
                autoRefresh={autoRefresh}
              />
            ),
          },
        ]}
      />
    </div>
  )
}
