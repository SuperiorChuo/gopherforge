import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Button,
  Card,
  Col,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Progress,
  Row,
  Select,
  Space,
  Statistic,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import {
  DeleteOutlined,
  EditOutlined,
  NumberOutlined,
  PauseCircleOutlined,
  PhoneOutlined,
  PlayCircleOutlined,
  PlusOutlined,
  ReloadOutlined,
  SafetyOutlined,
  ThunderboltOutlined,
  UnorderedListOutlined,
  UploadOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import { message } from '@/utils/feedback'
import {
  CC_DISPOSITION_META,
  claimNextCcLead,
  createCallerId,
  createCcCampaign,
  deleteCallerId,
  deleteCcCampaign,
  getCampaignDialerStats,
  importCcCampaignLeads,
  listAcdQueues,
  listCallerIds,
  listCcCampaignLeads,
  listCcCampaigns,
  listFsGateways,
  parseDialerPacingUpdatedEvent,
  pauseCampaignDialer,
  recordCcLeadOutcome,
  startCampaignDialer,
  updateCallerId,
  updateCcCampaign,
  type AcdQueue,
  type CallerIDEntry,
  type CallerIDPayload,
  type CcCampaign,
  type CcCampaignLead,
  type CcDialMode,
  type DialerPacingStats,
  type FsGateway,
} from '@/api/cc'
import GlassEmpty from '@/components/common/GlassEmpty'
import { FluidToggle } from '@/components/dinggao'
import { subscribeCcEvents, type CcCallEvent } from '@/utils/ccSocket'
import { formatDateTime } from '@/utils/format'

const { Text, Paragraph } = Typography

const CAMPAIGN_STATUS_META: Record<string, { label: string; color: string }> = {
  draft: { label: '草稿', color: 'default' },
  running: { label: '进行中', color: 'processing' },
  paused: { label: '已暂停', color: 'warning' },
  completed: { label: '已完成', color: 'success' },
}

const DIAL_MODE_META: Record<CcDialMode, { label: string; color: string }> = {
  preview: { label: '预览式', color: 'default' },
  progressive: { label: '渐进式', color: 'blue' },
  predictive: { label: '预测式', color: 'purple' },
}

const LEAD_STATUS_META: Record<string, { label: string; color: string }> = {
  pending: { label: '待呼', color: 'default' },
  dialing: { label: '外呼中', color: 'processing' },
  connected: { label: '已接通', color: 'success' },
  no_answer: { label: '无人接听', color: 'orange' },
  busy: { label: '占线', color: 'warning' },
  failed: { label: '呼叫失败', color: 'error' },
  skipped: { label: '已跳过', color: 'default' },
}

interface CampaignFormValues {
  name: string
  description?: string
  caller_ext?: string
  script?: string
  dial_mode: CcDialMode
  acd_queue_id?: number
  max_concurrency?: number
  pacing_ratio?: number
  target_abandon_rate?: number
  enable_amd?: boolean
  call_window_start?: string
  call_window_end?: string
  max_attempts_per_lead?: number
  retry_interval_min?: number
}

interface CcCampaignPanelProps {
  agentExt?: string
  onDialNumber?: (phone: string) => void
}

/**
 * 外呼任务批次、预测/渐进式自动外呼遥测与外显号码池（内嵌坐席工作台）。
 */
export default function CcCampaignPanel({ agentExt, onDialNumber }: CcCampaignPanelProps) {
  const { t } = useTranslation()
  const [campaigns, setCampaigns] = useState<CcCampaign[]>([])
  const [acdQueues, setAcdQueues] = useState<AcdQueue[]>([])
  const [dialerStatsMap, setDialerStatsMap] = useState<Record<number, DialerPacingStats>>({})
  const [dialerBusyId, setDialerBusyId] = useState<number | null>(null)
  const [loading, setLoading] = useState(false)

  // 新建 / 编辑批次弹窗
  const [campaignModalOpen, setCampaignModalOpen] = useState(false)
  const [editingCampaign, setEditingCampaign] = useState<CcCampaign | null>(null)
  const [savingCampaign, setSavingCampaign] = useState(false)
  const [campaignForm] = Form.useForm<CampaignFormValues>()

  // 批量导入名单弹窗
  const [importFor, setImportFor] = useState<CcCampaign | null>(null)
  const [importText, setImportText] = useState('')
  const [importing, setImporting] = useState(false)

  // 查看名单池抽屉
  const [leadsFor, setLeadsFor] = useState<CcCampaign | null>(null)
  const [leads, setLeads] = useState<CcCampaignLead[]>([])
  const [leadsLoading, setLeadsLoading] = useState(false)

  // 外显号码池抽屉 + 弹窗
  const [callerPoolOpen, setCallerPoolOpen] = useState(false)
  const [callerIds, setCallerIds] = useState<CallerIDEntry[]>([])
  const [callerIdsLoading, setCallerIdsLoading] = useState(false)
  const [gateways, setGateways] = useState<FsGateway[]>([])
  const [callerModalOpen, setCallerModalOpen] = useState(false)
  const [editingCallerId, setEditingCallerId] = useState<CallerIDEntry | null>(null)
  const [savingCallerId, setSavingCallerId] = useState(false)
  const [callerForm] = Form.useForm<CallerIDPayload>()

  // 当前已领取的外呼线索 + 话术卡片
  const [activeLead, setActiveLead] = useState<{
    campaignId: number
    campaignName: string
    script: string
    lead: CcCampaignLead
  } | null>(null)
  const [claimingId, setClaimingId] = useState<number | null>(null)
  const [outcomeDisposition, setOutcomeDisposition] = useState<string>('resolved')
  const [outcomeRemark, setOutcomeRemark] = useState('')
  const [savingOutcome, setSavingOutcome] = useState(false)

  const campaignsReqIdRef = useRef(0)

  const loadDialerStats = useCallback(async (rows: CcCampaign[], reqId: number) => {
    const autoRows = rows.filter(
      (c) => (c.dial_mode && c.dial_mode !== 'preview') || c.dialer_running,
    )
    if (autoRows.length === 0) {
      if (reqId === campaignsReqIdRef.current) setDialerStatsMap({})
      return
    }
    const results = await Promise.all(
      autoRows.map((c) => getCampaignDialerStats(c.id, { silent: true }).catch(() => null)),
    )
    if (reqId !== campaignsReqIdRef.current) return
    const next: Record<number, DialerPacingStats> = {}
    for (const st of results) {
      if (st) next[st.campaign_id] = st
    }
    setDialerStatsMap(next)
  }, [])

  const loadCampaigns = useCallback(async () => {
    const reqId = ++campaignsReqIdRef.current
    setLoading(true)
    try {
      const [campRes, queueRes] = await Promise.all([
        listCcCampaigns({ page: 1, page_size: 50 }),
        listAcdQueues({ silent: true }).catch(() => ({ list: [] as AcdQueue[] })),
      ])
      if (reqId !== campaignsReqIdRef.current) return
      const rows = campRes.list ?? []
      setCampaigns(rows)
      setAcdQueues(queueRes.list ?? [])
      void loadDialerStats(rows, reqId)
    } catch {
      if (reqId === campaignsReqIdRef.current) message.error(t('获取外呼任务批次失败'))
    } finally {
      if (reqId === campaignsReqIdRef.current) setLoading(false)
    }
  }, [loadDialerStats, t])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadCampaigns()
    })
    return () => {
      alive = false
      campaignsReqIdRef.current += 1
    }
  }, [loadCampaigns])

  // 订阅实时预测式外呼 Pacing 遥测事件
  useEffect(() => {
    const unsub = subscribeCcEvents((ev: CcCallEvent) => {
      if (ev.type !== 'dialer.pacing.updated') return
      const st = parseDialerPacingUpdatedEvent(ev)
      if (!st) return
      setDialerStatsMap((prev) => ({ ...prev, [st.campaign_id]: st }))
      setCampaigns((prev) =>
        prev.map((c) => (c.id === st.campaign_id ? { ...c, dialer_running: st.running } : c)),
      )
    })
    return unsub
  }, [])

  const loadCallerPool = useCallback(async () => {
    setCallerIdsLoading(true)
    try {
      const [cidRes, gwRes] = await Promise.all([
        listCallerIds(),
        listFsGateways().catch(() => ({ list: [] as FsGateway[] })),
      ])
      setCallerIds(cidRes.list ?? [])
      setGateways(gwRes.list ?? [])
    } catch {
      message.error(t('获取外显号码池失败'))
    } finally {
      setCallerIdsLoading(false)
    }
  }, [t])

  const loadLeads = useCallback(
    async (campId: number) => {
      setLeadsLoading(true)
      try {
        const res = await listCcCampaignLeads(campId, { page: 1, page_size: 100 })
        setLeads(res.list ?? [])
      } catch {
        message.error(t('获取名单池失败'))
      } finally {
        setLeadsLoading(false)
      }
    },
    [t],
  )

  const acdQueueMap = useMemo(() => {
    const m: Record<number, AcdQueue> = {}
    for (const q of acdQueues) m[q.id] = q
    return m
  }, [acdQueues])

  const pacingTelemetryList = useMemo(() => {
    const list: DialerPacingStats[] = []
    for (const c of campaigns) {
      const st = dialerStatsMap[c.id]
      if (st) list.push(st)
    }
    return list
  }, [campaigns, dialerStatsMap])

  const openCreateModal = () => {
    setEditingCampaign(null)
    campaignForm.resetFields()
    campaignForm.setFieldsValue({
      caller_ext: agentExt || '',
      dial_mode: 'preview',
      acd_queue_id: 0,
      max_concurrency: 10,
      pacing_ratio: 1.5,
      target_abandon_rate: 3,
      enable_amd: true,
      call_window_start: '09:00',
      call_window_end: '20:00',
      max_attempts_per_lead: 3,
      retry_interval_min: 30,
    })
    setCampaignModalOpen(true)
  }

  const openEditModal = (row: CcCampaign) => {
    setEditingCampaign(row)
    campaignForm.resetFields()
    campaignForm.setFieldsValue({
      name: row.name,
      description: row.description || '',
      caller_ext: row.caller_ext || '',
      script: row.script || '',
      dial_mode: ((row.dial_mode as CcDialMode) || 'preview'),
      acd_queue_id: row.acd_queue_id ?? 0,
      max_concurrency: row.max_concurrency ?? 10,
      pacing_ratio: row.pacing_ratio ?? 1.5,
      target_abandon_rate: row.target_abandon_rate ?? 3,
      enable_amd: row.enable_amd ?? false,
      call_window_start: row.call_window_start ?? '09:00',
      call_window_end: row.call_window_end ?? '20:00',
      max_attempts_per_lead: row.max_attempts_per_lead ?? 3,
      retry_interval_min: row.retry_interval_min ?? 30,
    })
    setCampaignModalOpen(true)
  }

  const onSaveCampaign = async () => {
    const vals = await campaignForm.validateFields().catch(() => null)
    if (!vals) return
    setSavingCampaign(true)
    try {
      const payload = {
        name: vals.name.trim(),
        description: vals.description?.trim() || '',
        caller_ext: vals.caller_ext?.trim() || agentExt || '',
        script: vals.script?.trim() || '',
        dial_mode: vals.dial_mode || 'preview',
        acd_queue_id: vals.acd_queue_id ?? 0,
        max_concurrency: vals.max_concurrency ?? 10,
        pacing_ratio: vals.pacing_ratio ?? 1.5,
        target_abandon_rate: vals.target_abandon_rate ?? 3,
        enable_amd: Boolean(vals.enable_amd),
        call_window_start: vals.call_window_start?.trim() || '',
        call_window_end: vals.call_window_end?.trim() || '',
        max_attempts_per_lead: vals.max_attempts_per_lead ?? 3,
        retry_interval_min: vals.retry_interval_min ?? 30,
      }
      if (editingCampaign) {
        await updateCcCampaign(editingCampaign.id, payload)
        message.success(t('外呼批次已更新'))
      } else {
        await createCcCampaign({ ...payload, status: 'running' })
        message.success(t('外呼批次已创建'))
      }
      setCampaignModalOpen(false)
      campaignForm.resetFields()
      void loadCampaigns()
    } catch {
      // 拦截器提示
    } finally {
      setSavingCampaign(false)
    }
  }

  const onToggleDialer = async (row: CcCampaign) => {
    const isRunning = dialerStatsMap[row.id]?.running ?? Boolean(row.dialer_running)
    setDialerBusyId(row.id)
    try {
      if (isRunning) {
        await pauseCampaignDialer(row.id)
        message.success(t('自动外呼已暂停'))
      } else {
        await startCampaignDialer(row.id)
        message.success(t('自动外呼已启动'))
      }
      void loadCampaigns()
    } catch (e) {
      message.error((e as Error)?.message || t('切换自动外呼状态失败'))
    } finally {
      setDialerBusyId(null)
    }
  }

  const onToggleStatus = async (row: CcCampaign) => {
    const next = row.status === 'running' ? 'paused' : 'running'
    try {
      await updateCcCampaign(row.id, { status: next })
      message.success(next === 'running' ? t('外呼批次已启动') : t('外呼批次已暂停'))
      void loadCampaigns()
    } catch {
      // 拦截器提示
    }
  }

  const onDelete = async (id: number) => {
    try {
      await deleteCcCampaign(id)
      message.success(t('已删除外呼批次'))
      if (activeLead?.campaignId === id) setActiveLead(null)
      void loadCampaigns()
    } catch {
      // 拦截器提示
    }
  }

  const onImport = async () => {
    if (!importFor) return
    const lines = importText
      .split(/\r?\n/)
      .map((l) => l.trim())
      .filter(Boolean)
    const parsed = lines
      .map((line) => {
        const parts = line.split(/[,，\t]+/).map((p) => p.trim())
        return {
          phone: parts[0] || '',
          customer_name: parts[1] || '',
          extra_note: parts[2] || '',
        }
      })
      .filter((x) => x.phone)
    if (parsed.length === 0) {
      message.warning(t('请至少输入一条有效号码（每行格式：手机号,客户姓名,备注）'))
      return
    }
    setImporting(true)
    try {
      const res = await importCcCampaignLeads(importFor.id, parsed)
      message.success(t('导入完成：新增 {{ins}} 条，跳过重复 {{skip}} 条', { ins: res.inserted, skip: res.skipped }))
      setImportFor(null)
      setImportText('')
      void loadCampaigns()
    } catch {
      // 拦截器提示
    } finally {
      setImporting(false)
    }
  }

  const onClaimNext = async (row: CcCampaign) => {
    setClaimingId(row.id)
    try {
      const res = await claimNextCcLead(row.id, agentExt || row.caller_ext)
      setActiveLead({
        campaignId: row.id,
        campaignName: res.campaign.name || row.name,
        script: res.script || row.script,
        lead: res.lead,
      })
      setOutcomeDisposition('resolved')
      setOutcomeRemark('')
      message.success(t('已领取号码 {{phone}}', { phone: res.lead.phone }))
      void loadCampaigns()
    } catch {
      // 无待呼号码等错误由拦截器提示
    } finally {
      setClaimingId(null)
    }
  }

  const onSubmitOutcome = async (status: 'connected' | 'no_answer' | 'busy' | 'skipped') => {
    if (!activeLead) return
    setSavingOutcome(true)
    try {
      await recordCcLeadOutcome(activeLead.campaignId, activeLead.lead.id, {
        status,
        disposition: status === 'connected' ? outcomeDisposition : '',
        remark: outcomeRemark.trim(),
      })
      message.success(t('外呼结果已回写'))
      setActiveLead(null)
      setOutcomeRemark('')
      void loadCampaigns()
    } catch {
      // 拦截器提示
    } finally {
      setSavingOutcome(false)
    }
  }

  // ---- 外显号码池操作 ----

  const openCallerModal = (entry?: CallerIDEntry) => {
    setEditingCallerId(entry ?? null)
    callerForm.resetFields()
    if (entry) {
      callerForm.setFieldsValue({
        number: entry.number,
        label: entry.label,
        gateway_name: entry.gateway_name,
        daily_limit: entry.daily_limit,
        cooldown_sec: entry.cooldown_sec,
        weight: entry.weight,
        enabled: entry.enabled,
      })
    } else {
      callerForm.setFieldsValue({
        daily_limit: 200,
        cooldown_sec: 60,
        weight: 10,
        enabled: true,
      })
    }
    setCallerModalOpen(true)
  }

  const handleSaveCallerId = async (values: CallerIDPayload) => {
    setSavingCallerId(true)
    try {
      const payload: CallerIDPayload = {
        number: values.number.trim(),
        label: values.label?.trim() || '',
        gateway_name: values.gateway_name?.trim() || '',
        daily_limit: values.daily_limit ?? 200,
        cooldown_sec: values.cooldown_sec ?? 60,
        weight: values.weight ?? 10,
        enabled: values.enabled !== false,
      }
      if (editingCallerId) {
        await updateCallerId(editingCallerId.id, payload)
        message.success(t('外显号码已更新'))
      } else {
        await createCallerId(payload)
        message.success(t('外显号码已添加'))
      }
      setCallerModalOpen(false)
      void loadCallerPool()
    } catch (e) {
      message.error((e as Error)?.message || t('保存外显号码失败'))
    } finally {
      setSavingCallerId(false)
    }
  }

  const handleToggleCallerEnabled = async (row: CallerIDEntry, enabled: boolean) => {
    try {
      await updateCallerId(row.id, { enabled })
      setCallerIds((prev) => prev.map((c) => (c.id === row.id ? { ...c, enabled } : c)))
      message.success(enabled ? t('外显号码已启用') : t('外显号码已停用'))
    } catch (e) {
      message.error((e as Error)?.message || t('更新外显号码状态失败'))
    }
  }

  const handleDeleteCallerId = async (id: number) => {
    try {
      await deleteCallerId(id)
      message.success(t('外显号码已删除'))
      void loadCallerPool()
    } catch (e) {
      message.error((e as Error)?.message || t('删除外显号码失败'))
    }
  }

  const columns: ColumnsType<CcCampaign> = [
    {
      title: t('外呼批次'),
      dataIndex: 'name',
      width: 210,
      render: (v: string, row) => (
        <div>
          <Text strong>{v}</Text>
          {row.description ? (
            <div>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {row.description}
              </Text>
            </div>
          ) : null}
        </div>
      ),
    },
    {
      title: t('拨号模式'),
      dataIndex: 'dial_mode',
      width: 190,
      render: (v: string | undefined, row) => {
        const mode = ((v || 'preview') as CcDialMode)
        const meta = DIAL_MODE_META[mode] ?? DIAL_MODE_META.preview
        const qName = row.acd_queue_id ? acdQueueMap[row.acd_queue_id]?.name : ''
        const isDialerRunning = dialerStatsMap[row.id]?.running ?? Boolean(row.dialer_running)
        return (
          <Space orientation="vertical" size={4}>
            <Space size={4} wrap>
              <Tag color={meta.color} variant="filled" style={{ marginInlineEnd: 0 }}>
                {t(meta.label)}
              </Tag>
              {row.enable_amd && (
                <Tag color="cyan" variant="filled" style={{ marginInlineEnd: 0 }}>
                  AMD
                </Tag>
              )}
              {isDialerRunning && (
                <Tag color="processing" icon={<ThunderboltOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                  {t('外呼中')}
                </Tag>
              )}
            </Space>
            {qName && (
              <Text type="secondary" style={{ fontSize: 11 }}>
                {t('队列：{{name}}', { name: qName })}
              </Text>
            )}
          </Space>
        )
      },
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 88,
      render: (v: string) => {
        const meta = CAMPAIGN_STATUS_META[v] ?? { label: v, color: 'default' }
        return <Tag color={meta.color} variant="filled">{t(meta.label)}</Tag>
      },
    },
    {
      title: t('外呼进度'),
      width: 200,
      render: (_, row) => {
        const pct = row.total_leads > 0 ? Math.round((row.dialed_count / row.total_leads) * 100) : 0
        const connRate = row.dialed_count > 0 ? Math.round((row.connected_count / row.dialed_count) * 100) : 0
        return (
          <div>
            <Progress percent={pct} size="small" />
            <Text type="secondary" style={{ fontSize: 12 }}>
              {t('已呼 {{d}}/{{t}} · 接通 {{c}} ({{r}}%)', {
                d: row.dialed_count,
                t: row.total_leads,
                c: row.connected_count,
                r: connRate,
              })}
            </Text>
          </div>
        )
      },
    },
    {
      title: t('操作'),
      width: 390,
      render: (_, row) => {
        const mode = (row.dial_mode || 'preview') as CcDialMode
        const isAutoMode = mode !== 'preview'
        const isDialerRunning = dialerStatsMap[row.id]?.running ?? Boolean(row.dialer_running)
        return (
          <Space size={6} wrap>
            {isAutoMode ? (
              <Button
                type={isDialerRunning ? 'default' : 'primary'}
                danger={isDialerRunning}
                size="small"
                icon={isDialerRunning ? <PauseCircleOutlined /> : <ThunderboltOutlined />}
                loading={dialerBusyId === row.id}
                onClick={() => void onToggleDialer(row)}
              >
                {isDialerRunning ? t('暂停外呼') : t('启动自动外呼')}
              </Button>
            ) : (
              <Button
                type="primary"
                size="small"
                icon={<PhoneOutlined />}
                disabled={row.status !== 'running' || row.total_leads === 0}
                loading={claimingId === row.id}
                onClick={() => void onClaimNext(row)}
              >
                {t('领取下一号')}
              </Button>
            )}
            <Button
              size="small"
              icon={<EditOutlined />}
              onClick={() => openEditModal(row)}
            >
              {t('编辑')}
            </Button>
            <Button
              size="small"
              icon={<UploadOutlined />}
              onClick={() => {
                setImportText('')
                setImportFor(row)
              }}
            >
              {t('导入名单')}
            </Button>
            <Button
              size="small"
              icon={<UnorderedListOutlined />}
              onClick={() => {
                setLeadsFor(row)
                void loadLeads(row.id)
              }}
            >
              {t('名单池')}
            </Button>
            <Button
              size="small"
              icon={row.status === 'running' ? <PauseCircleOutlined /> : <PlayCircleOutlined />}
              onClick={() => void onToggleStatus(row)}
            >
              {row.status === 'running' ? t('暂停') : t('启动')}
            </Button>
            <Popconfirm title={t('删除该外呼批次及其全部名单？')} onConfirm={() => void onDelete(row.id)}>
              <Button size="small" danger type="text" icon={<DeleteOutlined />} aria-label={t('删除')} />
            </Popconfirm>
          </Space>
        )
      },
    },
  ]

  const callerColumns: ColumnsType<CallerIDEntry> = [
    {
      title: t('外显号码'),
      dataIndex: 'number',
      width: 155,
      render: (v: string, row) => (
        <div>
          <span className="cell-mono" style={{ fontWeight: 600 }}>
            {v}
          </span>
          {row.label && (
            <div>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {row.label}
              </Text>
            </div>
          )}
        </div>
      ),
    },
    {
      title: t('关联网关'),
      dataIndex: 'gateway_name',
      width: 130,
      render: (v: string) =>
        v ? <Tag color="geekblue" variant="filled">{v}</Tag> : <span className="cell-dim">{t('默认')}</span>,
    },
    {
      title: t('今日配额'),
      key: 'quota',
      width: 180,
      render: (_, row) => {
        const limit = Math.max(row.daily_limit || 0, 0)
        const used = Math.max(row.used_today || 0, 0)
        const pct = limit > 0 ? Math.min(100, Math.round((used / limit) * 100)) : 0
        return (
          <div>
            <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 12 }}>
              <span className="cell-mono">
                {used} / {limit || '∞'}
              </span>
              {limit > 0 && <span className="cell-dim">{pct}%</span>}
            </div>
            {limit > 0 && (
              <Progress
                percent={pct}
                size="small"
                showInfo={false}
                status={pct >= 100 ? 'exception' : pct >= 85 ? 'normal' : 'active'}
                strokeColor={pct >= 85 && pct < 100 ? '#f59e0b' : undefined}
              />
            )}
          </div>
        )
      },
    },
    {
      title: t('冷却(秒)'),
      dataIndex: 'cooldown_sec',
      width: 84,
      render: (v: number) => `${v ?? 0}s`,
    },
    {
      title: t('权重'),
      dataIndex: 'weight',
      width: 72,
    },
    {
      title: t('启用'),
      dataIndex: 'enabled',
      width: 82,
      render: (v: boolean, row) => (
        <FluidToggle
          size="sm"
          checked={v}
          ariaLabel={t('启用')}
          onChange={(checked) => void handleToggleCallerEnabled(row, checked)}
        />
      ),
    },
    {
      title: t('操作'),
      key: 'action',
      width: 96,
      align: 'center',
      render: (_, row) => (
        <Space size={4}>
          <Button
            size="small"
            type="text"
            icon={<EditOutlined />}
            aria-label={t('编辑')}
            onClick={() => openCallerModal(row)}
          />
          <Popconfirm
            title={t('确认删除外显号码 {{num}}？', { num: row.number })}
            onConfirm={() => void handleDeleteCallerId(row.id)}
          >
            <Button size="small" danger type="text" icon={<DeleteOutlined />} aria-label={t('删除')} />
          </Popconfirm>
        </Space>
      ),
    },
  ]

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      {activeLead && (
        <Card
          variant="borderless"
          title={
            <Space>
              <PhoneOutlined style={{ color: 'var(--c-primary)' }} />
              <span>{t('当前外呼线索：{{name}}', { name: activeLead.campaignName })}</span>
              <Tag color="processing">{t('第 {{n}} 次外呼', { n: activeLead.lead.attempts })}</Tag>
            </Space>
          }
          extra={
            <Space>
              {onDialNumber && (
                <Button
                  type="primary"
                  size="small"
                  icon={<PhoneOutlined />}
                  onClick={() => onDialNumber(activeLead.lead.phone)}
                >
                  {t('一键拨打')}
                </Button>
              )}
              <Button size="small" onClick={() => setActiveLead(null)}>{t('收起')}</Button>
            </Space>
          }
        >
          <Space orientation="vertical" size={12} style={{ width: '100%' }}>
            <Space size={16} wrap>
              <Text strong style={{ fontSize: 18, fontVariantNumeric: 'tabular-nums' }}>
                {activeLead.lead.phone}
              </Text>
              {activeLead.lead.customer_name && <Tag color="blue">{activeLead.lead.customer_name}</Tag>}
              {activeLead.lead.extra_note && <Text type="secondary">{activeLead.lead.extra_note}</Text>}
            </Space>

            {activeLead.script && (
              <Alert
                type="info"
                showIcon
                title={t('外呼话术脚本')}
                description={<Paragraph style={{ marginBottom: 0, whiteSpace: 'pre-wrap' }}>{activeLead.script}</Paragraph>}
              />
            )}

            <Space wrap style={{ width: '100%' }}>
              <Select
                style={{ width: 150 }}
                value={outcomeDisposition}
                onChange={setOutcomeDisposition}
                options={Object.entries(CC_DISPOSITION_META).map(([value, meta]) => ({
                  value,
                  label: t(meta.label),
                }))}
              />
              <Input
                style={{ width: 280 }}
                placeholder={t('外呼沟通备注（选填）')}
                value={outcomeRemark}
                onChange={(e) => setOutcomeRemark(e.target.value)}
              />
              <Button type="primary" loading={savingOutcome} onClick={() => void onSubmitOutcome('connected')}>
                {t('标记已接通')}
              </Button>
              <Button loading={savingOutcome} onClick={() => void onSubmitOutcome('no_answer')}>
                {t('无人接听')}
              </Button>
              <Button loading={savingOutcome} onClick={() => void onSubmitOutcome('busy')}>
                {t('占线')}
              </Button>
              <Button loading={savingOutcome} onClick={() => void onSubmitOutcome('skipped')}>
                {t('跳过')}
              </Button>
            </Space>
          </Space>
        </Card>
      )}

      {/* 预测式 / 渐进式自动外呼实时遥测条 */}
      {pacingTelemetryList.length > 0 && (
        <Card
          variant="borderless"
          size="small"
          title={
            <Space size={8}>
              <ThunderboltOutlined style={{ color: 'var(--c-primary)' }} />
              <span>{t('自动外呼实时遥测')}</span>
            </Space>
          }
        >
          <Space orientation="vertical" size={12} style={{ width: '100%' }}>
            {pacingTelemetryList.map((st) => {
              const target = Math.max(st.target_abandon_rate || 3, 0.1)
              const abandonHigh = st.abandon_rate_pct >= target
              const abandonWarn = !abandonHigh && st.abandon_rate_pct >= target * 0.75
              const abandonColor = abandonHigh
                ? 'var(--c-error, #dc2626)'
                : abandonWarn
                  ? 'var(--c-warning, #d97706)'
                  : 'var(--c-success, #16a34a)'
              const modeMeta = DIAL_MODE_META[(st.dial_mode as CcDialMode) || 'predictive'] ?? DIAL_MODE_META.predictive
              return (
                <div
                  key={st.campaign_id}
                  style={{
                    padding: '12px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: `1px solid ${st.throttled || abandonHigh ? 'var(--c-warning, #d97706)' : 'var(--border-hairline)'}`,
                    background: 'var(--surface-subtle)',
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10, gap: 8, flexWrap: 'wrap' }}>
                    <Space size={8} wrap>
                      <Text strong>{st.name || `#${st.campaign_id}`}</Text>
                      <Tag color={modeMeta.color} variant="filled" style={{ marginInlineEnd: 0 }}>
                        {t(modeMeta.label)}
                      </Tag>
                      <Tag color={st.running ? 'processing' : 'default'} variant="filled" style={{ marginInlineEnd: 0 }}>
                        {st.running ? t('运行中') : t('已暂停')}
                      </Tag>
                      {!st.in_call_window && (
                        <Tag color="warning" variant="filled" style={{ marginInlineEnd: 0 }}>
                          {t('非外呼时段')}
                        </Tag>
                      )}
                      {st.throttled && (
                        <Tooltip title={t('放弃率触及阈值，已自动降速至 1.0x 渐进式保护')}>
                          <Tag color="error" icon={<SafetyOutlined />} variant="filled" style={{ marginInlineEnd: 0 }}>
                            {t('自动降速保护')}
                          </Tag>
                        </Tooltip>
                      )}
                    </Space>
                    <Text type="secondary" style={{ fontSize: 12 }}>
                      {t('待呼 {{p}} · 完成 {{c}}', { p: st.leads_pending, c: st.leads_completed })}
                    </Text>
                  </div>
                  <Row gutter={[12, 12]}>
                    <Col xs={12} sm={8} md={4}>
                      <Statistic
                        title={t('当前倍率')}
                        value={st.current_pacing_ratio}
                        precision={2}
                        suffix="x"
                        styles={{ content: { fontSize: 18 } }}
                      />
                    </Col>
                    <Col xs={12} sm={8} md={5}>
                      <Statistic
                        title={t('接通率 ASR%')}
                        value={st.answer_rate_pct}
                        precision={1}
                        suffix="%"
                        styles={{ content: { fontSize: 18 } }}
                      />
                    </Col>
                    <Col xs={12} sm={8} md={5}>
                      <Statistic
                        title={t('放弃率%')}
                        value={st.abandon_rate_pct}
                        precision={1}
                        suffix={`% / ${target.toFixed(1)}%`}
                        styles={{ content: { fontSize: 18, color: abandonColor } }}
                      />
                    </Col>
                    <Col xs={12} sm={8} md={5}>
                      <Statistic
                        title={t('空闲坐席')}
                        value={st.idle_agents}
                        styles={{ content: { fontSize: 18 } }}
                      />
                    </Col>
                    <Col xs={12} sm={8} md={5}>
                      <Statistic
                        title={t('在途外呼')}
                        value={st.active_dials}
                        styles={{ content: { fontSize: 18 } }}
                      />
                    </Col>
                  </Row>
                </div>
              )
            })}
          </Space>
        </Card>
      )}

      <Card
        variant="borderless"
        title={t('外呼任务批次与拨号池')}
        extra={
          <Space wrap>
            <Button
              icon={<NumberOutlined />}
              onClick={() => {
                setCallerPoolOpen(true)
                void loadCallerPool()
              }}
            >
              {t('外显号码池')}
            </Button>
            <Button type="primary" icon={<PlusOutlined />} onClick={openCreateModal}>
              {t('新建外呼批次')}
            </Button>
            <Button icon={<ReloadOutlined />} onClick={() => void loadCampaigns()}>
              {t('刷新')}
            </Button>
          </Space>
        }
      >
        <Table<CcCampaign>
          rowKey="id"
          size="small"
          loading={loading}
          dataSource={campaigns}
          columns={columns}
          pagination={false}
          scroll={{ x: 1080 }}
          locale={{ emptyText: <GlassEmpty text="暂无外呼任务批次，点击右上角新建并导入客户名单" compact /> }}
        />
      </Card>

      <Modal
        title={editingCampaign ? t('编辑外呼批次：{{name}}', { name: editingCampaign.name }) : t('新建外呼任务批次')}
        open={campaignModalOpen}
        confirmLoading={savingCampaign}
        okText={editingCampaign ? t('保存') : t('创建批次')}
        onOk={() => void onSaveCampaign()}
        onCancel={() => setCampaignModalOpen(false)}
        destroyOnHidden
        width={640}
      >
        <Form form={campaignForm} layout="vertical">
          <Space size={16} style={{ display: 'flex' }} align="start">
            <Form.Item
              name="name"
              label={t('批次名称')}
              style={{ flex: 1 }}
              rules={[{ required: true, message: t('请输入批次名称') }]}
            >
              <Input maxLength={128} placeholder={t('例如：老客户续费回访 Q4')} />
            </Form.Item>
            <Form.Item name="caller_ext" label={t('默认主叫分机（可选）')} style={{ width: 190 }}>
              <Input maxLength={32} placeholder={agentExt || t('如 1001')} />
            </Form.Item>
          </Space>

          <Form.Item name="description" label={t('批次说明')}>
            <Input maxLength={255} placeholder={t('可选：目标客群与回访说明')} />
          </Form.Item>

          <Space size={16} style={{ display: 'flex' }} align="start">
            <Form.Item name="dial_mode" label={t('拨号模式')} style={{ width: 170 }}>
              <Select
                options={Object.entries(DIAL_MODE_META).map(([value, meta]) => ({
                  value,
                  label: t(meta.label),
                }))}
              />
            </Form.Item>
            <Form.Item name="acd_queue_id" label={t('绑定 ACD 队列')} style={{ flex: 1 }}>
              <Select
                options={[
                  { value: 0, label: t('不绑定队列') },
                  ...acdQueues.map((q) => ({ value: q.id, label: q.code ? `${q.name} (${q.code})` : q.name })),
                ]}
              />
            </Form.Item>
            <Form.Item name="enable_amd" label={t('启用 AMD 检测')} valuePropName="checked" style={{ width: 120 }}>
              <FluidToggle size="md" ariaLabel={t('启用 AMD 检测')} />
            </Form.Item>
          </Space>

          <Space size={12} style={{ display: 'flex' }} align="start">
            <Form.Item name="max_concurrency" label={t('最大并发数')} style={{ flex: 1 }}>
              <InputNumber min={1} max={200} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item
              name="pacing_ratio"
              label={t('预测倍率 (1.0-4.0)')}
              style={{ flex: 1 }}
            >
              <InputNumber min={1.0} max={4.0} step={0.1} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item
              name="target_abandon_rate"
              label={t('目标放弃率上限 (%)')}
              style={{ flex: 1 }}
            >
              <InputNumber min={0.1} max={50} step={0.5} style={{ width: '100%' }} />
            </Form.Item>
          </Space>

          <Space size={12} style={{ display: 'flex' }} align="start">
            <Form.Item
              name="call_window_start"
              label={t('外呼开始时段')}
              style={{ flex: 1 }}
              rules={[{ pattern: /^$|^([01]\d|2[0-3]):[0-5]\d$/, message: t('格式 HH:MM') }]}
            >
              <Input placeholder="09:00" maxLength={5} />
            </Form.Item>
            <Form.Item
              name="call_window_end"
              label={t('外呼结束时段')}
              style={{ flex: 1 }}
              rules={[{ pattern: /^$|^([01]\d|2[0-3]):[0-5]\d$/, message: t('格式 HH:MM') }]}
            >
              <Input placeholder="20:00" maxLength={5} />
            </Form.Item>
            <Form.Item name="max_attempts_per_lead" label={t('单号最大重呼')} style={{ flex: 1 }}>
              <InputNumber min={1} max={20} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="retry_interval_min" label={t('重试间隔(分)')} style={{ flex: 1 }}>
              <InputNumber min={1} max={1440} style={{ width: '100%' }} />
            </Form.Item>
          </Space>

          <Form.Item name="script" label={t('坐席外呼话术脚本')}>
            <Input.TextArea rows={3} maxLength={4000} placeholder={t('输入开场白、核心卖点与异议处理指引，领号时自动弹给坐席')} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={t('批量导入外呼名单：{{name}}', { name: importFor?.name ?? '' })}
        open={!!importFor}
        confirmLoading={importing}
        okText={t('确认导入')}
        onOk={() => void onImport()}
        onCancel={() => setImportFor(null)}
        destroyOnHidden
      >
        <Space orientation="vertical" size={10} style={{ width: '100%' }}>
          <Text type="secondary">
            {t('每行一条，支持逗号或 Tab 分隔：手机号,客户姓名,备注（同批次重复号码自动去重，单次最多 500 条）')}
          </Text>
          <Input.TextArea
            rows={8}
            placeholder={t('13800138001,张先生,VIP 客户\n13900139002,李女士,即将到期')}
            value={importText}
            onChange={(e) => setImportText(e.target.value)}
          />
        </Space>
      </Modal>

      <Drawer
        title={t('外呼名单池：{{name}}', { name: leadsFor?.name ?? '' })}
        open={!!leadsFor}
        onClose={() => setLeadsFor(null)}
        width={720}
        destroyOnHidden
      >
        <Table<CcCampaignLead>
          rowKey="id"
          size="small"
          loading={leadsLoading}
          dataSource={leads}
          pagination={{ pageSize: 20 }}
          columns={[
            { title: t('号码'), dataIndex: 'phone', width: 135, render: (v: string) => <span className="cell-mono">{v}</span> },
            { title: t('客户'), dataIndex: 'customer_name', width: 110, render: (v: string) => v || '—' },
            {
              title: t('状态'),
              dataIndex: 'status',
              width: 96,
              render: (v: string) => {
                const m = LEAD_STATUS_META[v] ?? { label: v, color: 'default' }
                return <Tag color={m.color} variant="filled">{t(m.label)}</Tag>
              },
            },
            {
              title: t('小结'),
              dataIndex: 'disposition',
              width: 100,
              render: (v: string) => {
                if (!v) return <span className="cell-dim">—</span>
                const m = CC_DISPOSITION_META[v]
                return <Tag color={m?.color || 'default'}>{m ? t(m.label) : v}</Tag>
              },
            },
            { title: t('次数'), dataIndex: 'attempts', width: 64 },
            { title: t('备注'), dataIndex: 'remark', ellipsis: true, render: (v: string, r) => v || r.extra_note || '—' },
            { title: t('最近外呼'), dataIndex: 'last_dialed_at', width: 150, render: (v?: string) => (v ? formatDateTime(v) : '—') },
          ]}
        />
      </Drawer>

      {/* 外显号码池管理抽屉 */}
      <Drawer
        title={t('外显号码池管理')}
        open={callerPoolOpen}
        onClose={() => setCallerPoolOpen(false)}
        width={840}
        destroyOnHidden
        extra={
          <Space size={8}>
            <Button type="primary" size="small" icon={<PlusOutlined />} onClick={() => openCallerModal()}>
              {t('新增外显号码')}
            </Button>
            <Button size="small" icon={<ReloadOutlined />} onClick={() => void loadCallerPool()}>
              {t('刷新')}
            </Button>
          </Space>
        }
      >
        <Table<CallerIDEntry>
          rowKey="id"
          size="small"
          loading={callerIdsLoading}
          dataSource={callerIds}
          columns={callerColumns}
          pagination={false}
          scroll={{ x: 740 }}
          locale={{ emptyText: <GlassEmpty text="暂无外显号码，点击右上角新增并配置日限与冷却" compact /> }}
        />
      </Drawer>

      {/* 新增 / 编辑外显号码弹窗 */}
      <Modal
        title={editingCallerId ? t('编辑外显号码') : t('新增外显号码')}
        open={callerModalOpen}
        onCancel={() => setCallerModalOpen(false)}
        onOk={() => callerForm.submit()}
        confirmLoading={savingCallerId}
        okText={editingCallerId ? t('保存') : t('添加')}
        destroyOnHidden
        width={520}
      >
        <Form form={callerForm} layout="vertical" onFinish={handleSaveCallerId} style={{ marginTop: 8 }}>
          <Space size={16} style={{ display: 'flex' }} align="start">
            <Form.Item
              name="number"
              label={t('外显号码')}
              style={{ flex: 1 }}
              rules={[{ required: true, message: t('请输入号码') }]}
            >
              <Input maxLength={32} placeholder={t('如 057188880000')} />
            </Form.Item>
            <Form.Item name="label" label={t('号码标签')} style={{ flex: 1 }}>
              <Input maxLength={64} placeholder={t('如：华东主显号')} />
            </Form.Item>
          </Space>
          <Form.Item name="gateway_name" label={t('关联网关')}>
            {gateways.length > 0 ? (
              <Select
                allowClear
                placeholder={t('留空则按 LCR 自动选路')}
                options={gateways.map((g) => ({ value: g.name, label: `${g.name} (${g.caller_number || g.realm})` }))}
              />
            ) : (
              <Input maxLength={64} placeholder={t('留空则按 LCR 自动选路')} />
            )}
          </Form.Item>
          <Space size={12} style={{ display: 'flex' }} align="start">
            <Form.Item name="daily_limit" label={t('日呼上限')} style={{ flex: 1 }}>
              <InputNumber min={0} max={100000} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="cooldown_sec" label={t('冷却(秒)')} style={{ flex: 1 }}>
              <InputNumber min={0} max={86400} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="weight" label={t('权重')} style={{ flex: 1 }}>
              <InputNumber min={1} max={1000} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="enabled" label={t('启用')} valuePropName="checked" style={{ width: 72 }}>
              <FluidToggle size="md" ariaLabel={t('启用')} />
            </Form.Item>
          </Space>
        </Form>
      </Modal>
    </Space>
  )
}
