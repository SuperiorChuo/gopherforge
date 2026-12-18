import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Badge,
  Button,
  Card,
  Col,
  Drawer,
  Form,
  Grid,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Progress,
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
  ApartmentOutlined,
  ArrowRightOutlined,
  CloudServerOutlined,
  CodeOutlined,
  CopyOutlined,
  DashboardOutlined,
  DeleteOutlined,
  EditOutlined,
  GlobalOutlined,
  PauseCircleOutlined,
  PlayCircleOutlined,
  PlusOutlined,
  ReloadOutlined,
  SafetyOutlined,
  SaveOutlined,
  SwapOutlined,
} from '@ant-design/icons'
import {
  createClusterNode,
  deleteClusterNode,
  drainClusterNode,
  getClusterTopology,
  getTenantSipDomain,
  listAllSipDomains,
  updateClusterNode,
  upsertTenantSipDomain,
  type CcClusterTopology,
  type CcFsNode,
  type CcFsNodeSavePayload,
  type CcSipDomain,
  type CcSipDomainSavePayload,
} from '@/api/cc'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import StatusPill, { type StatusTone } from '@/components/common/StatusPill'
import TableRowActions from '@/components/common/TableRowActions'
import TableToolbar from '@/components/common/TableToolbar'
import { FluidToggle } from '@/components/dinggao'
import { useVisibilityInterval } from '@/hooks/useVisibilityInterval'
import { message } from '@/utils/feedback'
import { formatDateTime } from '@/utils/format'

const { Text } = Typography

const NODE_STATUS_OPTIONS = [
  { value: 'active', label: '在线 Active' },
  { value: 'draining', label: '排空维护 Draining' },
  { value: 'offline', label: '离线 Offline' },
]

const RTP_PROFILE_META: Record<string, { color: string; label: string }> = {
  rtpengine: { color: 'geekblue', label: 'rtpengine 媒体中继' },
  coturn: { color: 'purple', label: 'coturn TURN 穿透' },
  direct: { color: 'cyan', label: '直连 RTP 媒体' },
}

function utilizationColor(pct: number): string {
  if (pct > 85) return 'var(--c-error, #dc2626)'
  if (pct >= 70) return 'var(--c-warning, #d97706)'
  return 'var(--c-success, #16a34a)'
}

function utilizationHex(pct: number): string {
  if (pct > 85) return '#dc2626'
  if (pct >= 70) return '#d97706'
  return '#16a34a'
}

function clampPct(value: number): number {
  if (!Number.isFinite(value) || value < 0) return 0
  return Math.min(100, Math.round(value * 10) / 10)
}

function nodeStatusMeta(status: string): { tone: StatusTone; label: string; pulse: boolean } {
  switch (status) {
    case 'active':
      return { tone: 'success', label: '在线 Active', pulse: true }
    case 'draining':
      return { tone: 'warning', label: '排空维护 Draining', pulse: false }
    case 'offline':
      return { tone: 'danger', label: '离线 Offline', pulse: false }
    default:
      return { tone: 'muted', label: status || '未知', pulse: false }
  }
}

function isForbiddenError(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false
  const e = err as {
    response?: { status?: number; data?: { code?: number; message?: string } }
    code?: number
    message?: string
  }
  if (e.response?.status === 403 || e.response?.data?.code === 403 || e.code === 403) {
    return true
  }
  const msg = `${e.response?.data?.message ?? ''} ${e.message ?? ''}`.toLowerCase()
  return (
    msg.includes('403')
    || msg.includes('forbidden')
    || msg.includes('platform admin')
    || msg.includes('平台管理员')
    || msg.includes('无权')
  )
}

function extractErrorMessage(err: unknown, fallback: string): string {
  if (!err || typeof err !== 'object') return fallback
  const e = err as { response?: { data?: { message?: string } }; message?: string }
  return e.response?.data?.message || e.message || fallback
}

async function copyText(text: string): Promise<boolean> {
  if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      /* fallback below */
    }
  }
  if (typeof document === 'undefined') return false
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  } catch {
    return false
  }
}

export interface ClusterTopologyTabProps {
  compactActions?: boolean
  autoRefresh?: boolean
}

export default function ClusterTopologyTab({
  compactActions: compactProp,
  autoRefresh = true,
}: ClusterTopologyTabProps) {
  const { t } = useTranslation()
  const screens = Grid.useBreakpoint()
  const compactActions = compactProp ?? !screens.md

  // Cluster topology state (platform admin)
  const [topology, setTopology] = useState<CcClusterTopology | null>(null)
  const [topologyLoading, setTopologyLoading] = useState(true)
  const [clusterForbidden, setClusterForbidden] = useState(false)
  const [clusterError, setClusterError] = useState<string | null>(null)
  const [nodeView, setNodeView] = useState<'table' | 'cards'>('table')
  const [drainingIds, setDrainingIds] = useState<Record<number, boolean>>({})

  // Node CRUD modal state
  const [nodeModalOpen, setNodeModalOpen] = useState(false)
  const [editingNode, setEditingNode] = useState<CcFsNode | null>(null)
  const [savingNode, setSavingNode] = useState(false)
  const [nodeForm] = Form.useForm<CcFsNodeSavePayload>()

  // Kamailio dispatcher.list preview drawer
  const [dispatcherOpen, setDispatcherOpen] = useState(false)

  // Current tenant SIP domain & concurrency quota state
  const [tenantDomain, setTenantDomain] = useState<CcSipDomain | null>(null)
  const [tenantActiveCalls, setTenantActiveCalls] = useState(0)
  const [sipLoading, setSipLoading] = useState(true)
  const [sipInitialized, setSipInitialized] = useState(false)
  const [savingSip, setSavingSip] = useState(false)
  const [sipFormDirty, setSipFormDirty] = useState(false)
  const [sipForm] = Form.useForm<CcSipDomainSavePayload>()
  const watchedMaxCalls = Form.useWatch('max_concurrent_calls', sipForm)
  const watchedMaxRegs = Form.useWatch('max_registrations', sipForm)
  const watchedRtpProfile = Form.useWatch('rtp_profile', sipForm)
  const watchedEnabled = Form.useWatch('enabled', sipForm)

  // Platform all-tenant SIP domains overview table
  const [allSipDomains, setAllSipDomains] = useState<CcSipDomain[] | null>(null)
  const [allSipLoading, setAllSipLoading] = useState(false)

  const sipFormDirtyRef = useRef(false)
  const sipInitializedRef = useRef(false)
  const silentBusyRef = useRef(false)
  const autoRefreshRef = useRef(autoRefresh)
  const nodeModalOpenRef = useRef(nodeModalOpen)

  useEffect(() => {
    sipFormDirtyRef.current = sipFormDirty
  }, [sipFormDirty])

  useEffect(() => {
    autoRefreshRef.current = autoRefresh
  }, [autoRefresh])

  useEffect(() => {
    nodeModalOpenRef.current = nodeModalOpen
  }, [nodeModalOpen])

  const applySipDomainToForm = useCallback(
    (dom: CcSipDomain | null, fallbackSbcWss?: string) => {
      sipForm.setFieldsValue({
        domain: dom?.domain ?? '',
        display_name: dom?.display_name ?? '',
        max_concurrent_calls: dom?.max_concurrent_calls ?? 50,
        max_registrations: dom?.max_registrations ?? 200,
        sbc_wss_url: dom?.sbc_wss_url ?? fallbackSbcWss ?? '',
        rtp_profile: dom?.rtp_profile || 'rtpengine',
        enabled: dom ? Boolean(dom.enabled) : true,
      })
      setSipFormDirty(false)
    },
    [sipForm],
  )

  const loadTopology = useCallback(async (silent = false) => {
    if (!silent) setTopologyLoading(true)
    try {
      const res = await getClusterTopology({ silent: true })
      setTopology(res.topology ?? null)
      setClusterForbidden(false)
      setClusterError(null)
      return res.topology ?? null
    } catch (err) {
      if (isForbiddenError(err)) {
        setClusterForbidden(true)
        setClusterError(null)
        setTopology(null)
      } else {
        setClusterForbidden(false)
        setClusterError(extractErrorMessage(err, t('获取媒体集群拓扑失败')))
      }
      return null
    } finally {
      if (!silent) setTopologyLoading(false)
    }
  }, [t])

  const loadTenantSip = useCallback(
    async (opts?: { silent?: boolean; forceFormSync?: boolean; fallbackSbcWss?: string }) => {
      if (!opts?.silent) setSipLoading(true)
      try {
        const res = await getTenantSipDomain({ silent: true })
        const dom = res.domain ?? null
        setTenantDomain(dom)
        setTenantActiveCalls(Number(res.active_calls ?? 0))
        if (opts?.forceFormSync || !sipInitializedRef.current || !sipFormDirtyRef.current) {
          applySipDomainToForm(dom, opts?.fallbackSbcWss)
          sipInitializedRef.current = true
          setSipInitialized(true)
        }
      } catch (err) {
        if (!opts?.silent) {
          message.error(extractErrorMessage(err, t('获取租户 SIP 域配置失败')))
        }
      } finally {
        if (!opts?.silent) setSipLoading(false)
      }
    },
    [applySipDomainToForm, t],
  )

  const loadAllSipDomains = useCallback(async (silent = false) => {
    if (!silent) setAllSipLoading(true)
    try {
      const res = await listAllSipDomains({ silent: true })
      setAllSipDomains(res.items ?? [])
    } catch {
      // Non-platform admins (403) or unavailable endpoint: keep overview table hidden
      setAllSipDomains(null)
    } finally {
      if (!silent) setAllSipLoading(false)
    }
  }, [])

  const refreshAll = useCallback(
    async (silent = false) => {
      const topo = await loadTopology(silent)
      await Promise.all([
        loadTenantSip({ silent, fallbackSbcWss: topo?.sbc_wss_url }),
        loadAllSipDomains(silent),
      ])
    },
    [loadAllSipDomains, loadTenantSip, loadTopology],
  )

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void refreshAll(false)
    })
    return () => {
      alive = false
    }
  }, [refreshAll])

  // Silent polling when auto-refresh is enabled (respects hidden tabs and active edits)
  useVisibilityInterval(
    () => {
      if (!autoRefreshRef.current || silentBusyRef.current || nodeModalOpenRef.current) return
      silentBusyRef.current = true
      void refreshAll(true).finally(() => {
        silentBusyRef.current = false
      })
    },
    15000,
    false,
  )

  // ---- Node CRUD & Drain / Resume ----

  const openCreateNodeModal = () => {
    setEditingNode(null)
    nodeForm.resetFields()
    nodeForm.setFieldsValue({
      esl_port: 8021,
      weight: 100,
      max_calls: 200,
      status: 'active',
      region: 'cn-east-1',
    })
    setNodeModalOpen(true)
  }

  const openEditNodeModal = (node: CcFsNode) => {
    setEditingNode(node)
    nodeForm.setFieldsValue({
      name: node.name,
      esl_host: node.esl_host,
      esl_port: node.esl_port || 8021,
      sip_uri: node.sip_uri || '',
      weight: node.weight || 100,
      status: node.status || 'active',
      max_calls: node.max_calls || 200,
      region: node.region || '',
    })
    setNodeModalOpen(true)
  }

  const handleSaveNode = async () => {
    let values: CcFsNodeSavePayload
    try {
      values = await nodeForm.validateFields()
    } catch {
      return
    }
    const payload: CcFsNodeSavePayload = {
      name: values.name.trim(),
      esl_host: values.esl_host.trim(),
      esl_port: Number(values.esl_port || 8021),
      sip_uri: values.sip_uri?.trim() || undefined,
      weight: Number(values.weight || 100),
      status: values.status || 'active',
      max_calls: Number(values.max_calls || 200),
      region: values.region?.trim() || '',
    }
    setSavingNode(true)
    try {
      if (editingNode) {
        await updateClusterNode(editingNode.id, payload)
        message.success(t('媒体节点 {{name}} 已更新', { name: payload.name }))
      } else {
        await createClusterNode(payload)
        message.success(t('媒体节点 {{name}} 已加入集群', { name: payload.name }))
      }
      setNodeModalOpen(false)
      void loadTopology(true)
    } catch (err) {
      message.error(extractErrorMessage(err, t('保存媒体节点失败')))
    } finally {
      setSavingNode(false)
    }
  }

  const handleDrainToggle = async (node: CcFsNode, drain: boolean) => {
    if (drainingIds[node.id]) return
    setDrainingIds((prev) => ({ ...prev, [node.id]: true }))
    try {
      await drainClusterNode(node.id, drain)
      message.success(
        drain
          ? t('节点 {{name}} 已切入排空维护，新呼叫将自动避让', { name: node.name })
          : t('节点 {{name}} 已恢复上线并重新参与调度', { name: node.name }),
      )
      void loadTopology(true)
    } catch (err) {
      message.error(
        extractErrorMessage(
          err,
          drain ? t('切入排空维护失败') : t('恢复节点上线失败'),
        ),
      )
    } finally {
      setDrainingIds((prev) => ({ ...prev, [node.id]: false }))
    }
  }

  const handleDeleteNode = async (node: CcFsNode) => {
    try {
      await deleteClusterNode(node.id)
      message.success(t('媒体节点 {{name}} 已移除', { name: node.name }))
      void loadTopology(true)
    } catch (err) {
      message.error(extractErrorMessage(err, t('删除媒体节点失败')))
    }
  }

  const handleCopyDispatcher = async () => {
    const text = topology?.dispatcher_preview ?? ''
    if (!text.trim()) {
      message.warning(t('暂无可复制的 Dispatcher 配置'))
      return
    }
    const ok = await copyText(text)
    if (ok) {
      message.success(t('已复制 Kamailio dispatcher.list 到剪贴板'))
    } else {
      message.error(t('复制失败，请手动选中复制'))
    }
  }

  // ---- Current Tenant SIP Domain Save ----

  const handleSaveSipDomain = async (values: CcSipDomainSavePayload) => {
    const payload: CcSipDomainSavePayload = {
      domain: values.domain.trim(),
      display_name: values.display_name?.trim() || '',
      max_concurrent_calls: Number(values.max_concurrent_calls || 50),
      max_registrations: Number(values.max_registrations || 200),
      sbc_wss_url: values.sbc_wss_url?.trim() || '',
      rtp_profile: values.rtp_profile || 'rtpengine',
      enabled: Boolean(values.enabled),
    }
    setSavingSip(true)
    try {
      const res = await upsertTenantSipDomain(payload)
      const saved = res.domain
      setTenantDomain(saved)
      applySipDomainToForm(saved, topology?.sbc_wss_url)
      message.success(t('租户 SIP 域与并发配额已保存'))
      void loadAllSipDomains(true)
    } catch (err) {
      message.error(extractErrorMessage(err, t('保存租户 SIP 域配置失败')))
    } finally {
      setSavingSip(false)
    }
  }

  // ---- Computed metrics ----

  const nodes = topology?.nodes ?? []
  const clusterUtilPct = clampPct(
    topology
      ? topology.utilization_pct
        ?? (topology.total_max_calls > 0
          ? (topology.total_active_calls / topology.total_max_calls) * 100
          : 0)
      : 0,
  )

  const effectiveMaxCalls = Number(
    watchedMaxCalls ?? tenantDomain?.max_concurrent_calls ?? 0,
  )
  const effectiveMaxRegs = Number(
    watchedMaxRegs ?? tenantDomain?.max_registrations ?? 0,
  )
  const effectiveRtpProfile = watchedRtpProfile ?? tenantDomain?.rtp_profile ?? 'rtpengine'
  const effectiveEnabled = watchedEnabled ?? tenantDomain?.enabled ?? true
  const tenantQuotaPct = useMemo(
    () => (effectiveMaxCalls > 0 ? clampPct((tenantActiveCalls / effectiveMaxCalls) * 100) : 0),
    [effectiveMaxCalls, tenantActiveCalls],
  )

  // ---- Node table columns ----

  const nodeColumns: ColumnsType<CcFsNode> = [
    {
      title: t('节点与区域'),
      dataIndex: 'name',
      width: 210,
      render: (v: string, row) => (
        <div>
          <Space size={6}>
            <CloudServerOutlined style={{ color: 'var(--c-primary)' }} />
            <Text strong className="cell-mono">
              {v}
            </Text>
          </Space>
          <div style={{ marginTop: 4 }}>
            <Tag variant="filled" style={{ marginInlineEnd: 0, fontSize: 11 }}>
              {row.region || t('默认区域')}
            </Tag>
          </div>
        </div>
      ),
    },
    {
      title: t('ESL / SIP 端点'),
      key: 'endpoints',
      width: 240,
      render: (_, row) => (
        <Space orientation="vertical" size={2}>
          <span className="cell-mono" style={{ fontSize: 12 }}>
            {`ESL ${row.esl_host}:${row.esl_port || 8021}`}
          </span>
          <span className="cell-mono cell-dim" style={{ fontSize: 11 }}>
            {row.sip_uri || `sip:${row.esl_host}:5080`}
          </span>
        </Space>
      ),
    },
    {
      title: t('调度权重'),
      dataIndex: 'weight',
      width: 96,
      align: 'right',
      render: (v: number) => (
        <span className="cell-mono" style={{ fontVariantNumeric: 'tabular-nums', fontWeight: 600 }}>
          {v}
        </span>
      ),
    },
    {
      title: t('实时并发负载'),
      key: 'load',
      width: 200,
      render: (_, row) => {
        const pct = row.max_calls > 0 ? clampPct((row.active_calls / row.max_calls) * 100) : 0
        return (
          <div style={{ minWidth: 140 }}>
            <div
              style={{
                display: 'flex',
                justifyContent: 'space-between',
                fontSize: 12,
                fontVariantNumeric: 'tabular-nums',
                marginBottom: 2,
              }}
            >
              <span className="cell-mono">
                {`${row.active_calls} / ${row.max_calls}`}
              </span>
              <span style={{ color: utilizationColor(pct), fontWeight: 600 }}>
                {`${pct.toFixed(1)}%`}
              </span>
            </div>
            <Progress
              percent={pct}
              strokeColor={utilizationHex(pct)}
              showInfo={false}
              size="small"
            />
          </div>
        )
      },
    },
    {
      title: t('节点状态'),
      dataIndex: 'status',
      width: 150,
      render: (v: string) => {
        const meta = nodeStatusMeta(v)
        return <StatusPill tone={meta.tone} label={meta.label} pulse={meta.pulse} />
      },
    },
    {
      title: t('最近心跳'),
      dataIndex: 'last_heartbeat_at',
      width: 165,
      render: (v?: string | null) => (
        <span className="cell-mono cell-dim" style={{ fontSize: 12 }}>
          {formatDateTime(v)}
        </span>
      ),
    },
    {
      title: t('操作'),
      key: 'action',
      width: compactActions ? 48 : 210,
      align: 'center' as const,
      fixed: 'right' as const,
      render: (_, row) => {
        const isActive = row.status === 'active'
        const busy = Boolean(drainingIds[row.id])
        if (compactActions) {
          return (
            <TableRowActions
              menuOnly
              ariaLabel={t('更多操作：{{name}}', { name: row.name })}
              actions={[
                isActive
                  ? {
                      key: 'drain',
                      label: t('排空维护'),
                      icon: <PauseCircleOutlined />,
                      disabled: busy,
                      confirm: {
                        title: t('确认将节点 {{name}} 切入排空维护？', { name: row.name }),
                        description: t('Kamailio SBC 将停止向该节点分配新呼叫，存量通话保持直至自然结束。'),
                      },
                      onClick: () => {
                        void handleDrainToggle(row, true)
                      },
                    }
                  : {
                      key: 'resume',
                      label: t('恢复上线'),
                      icon: <PlayCircleOutlined />,
                      disabled: busy,
                      onClick: () => {
                        void handleDrainToggle(row, false)
                      },
                    },
                {
                  key: 'edit',
                  label: t('编辑'),
                  icon: <EditOutlined />,
                  onClick: () => openEditNodeModal(row),
                },
                {
                  key: 'delete',
                  label: t('删除'),
                  icon: <DeleteOutlined />,
                  danger: true,
                  confirm: t('确认移除媒体节点 {{name}}？', { name: row.name }),
                  onClick: () => {
                    void handleDeleteNode(row)
                  },
                },
              ]}
            />
          )
        }
        return (
          <Space size={4}>
            {isActive ? (
              <Popconfirm
                title={t('确认将节点 {{name}} 切入排空维护？', { name: row.name })}
                description={t('Kamailio SBC 将停止向该节点分配新呼叫，存量通话保持直至自然结束。')}
                onConfirm={() => {
                  void handleDrainToggle(row, true)
                }}
              >
                <Button
                  size="small"
                  icon={<PauseCircleOutlined />}
                  loading={busy}
                >
                  {t('排空维护')}
                </Button>
              </Popconfirm>
            ) : (
              <Button
                size="small"
                type="primary"
                ghost
                icon={<PlayCircleOutlined />}
                loading={busy}
                onClick={() => {
                  void handleDrainToggle(row, false)
                }}
              >
                {t('恢复上线')}
              </Button>
            )}
            <TableRowActions
              maxInline={2}
              ariaLabel={t('更多操作：{{name}}', { name: row.name })}
              actions={[
                {
                  key: 'edit',
                  label: t('编辑'),
                  icon: <EditOutlined />,
                  onClick: () => openEditNodeModal(row),
                },
                {
                  key: 'delete',
                  label: t('删除'),
                  icon: <DeleteOutlined />,
                  danger: true,
                  confirm: t('确认移除媒体节点 {{name}}？', { name: row.name }),
                  onClick: () => {
                    void handleDeleteNode(row)
                  },
                },
              ]}
            />
          </Space>
        )
      },
    },
  ]

  // ---- Platform All-Tenants SIP Domains columns ----

  const allSipColumns: ColumnsType<CcSipDomain> = [
    {
      title: t('租户 ID'),
      dataIndex: 'tenant_id',
      width: 90,
      render: (v: number) => (
        <span className="cell-mono" style={{ fontVariantNumeric: 'tabular-nums' }}>
          {`#${v}`}
        </span>
      ),
    },
    {
      title: t('SIP 域与展示名称'),
      dataIndex: 'domain',
      width: 240,
      render: (v: string, row) => (
        <div>
          <Text strong className="cell-mono">
            {v}
          </Text>
          {row.display_name && (
            <div className="cell-dim" style={{ fontSize: 12 }}>
              {row.display_name}
            </div>
          )}
        </div>
      ),
    },
    {
      title: t('并发通话配额'),
      dataIndex: 'max_concurrent_calls',
      width: 120,
      align: 'right',
      render: (v: number) => (
        <span className="cell-mono" style={{ fontVariantNumeric: 'tabular-nums', fontWeight: 600 }}>
          {v}
        </span>
      ),
    },
    {
      title: t('最大分机注册数'),
      dataIndex: 'max_registrations',
      width: 130,
      align: 'right',
      render: (v: number) => (
        <span className="cell-mono" style={{ fontVariantNumeric: 'tabular-nums' }}>
          {v}
        </span>
      ),
    },
    {
      title: t('媒体中继模式'),
      dataIndex: 'rtp_profile',
      width: 155,
      render: (v: string) => {
        const meta = RTP_PROFILE_META[v]
        return (
          <Tag color={meta?.color || 'default'} variant="filled" style={{ marginInlineEnd: 0 }}>
            {meta ? t(meta.label) : v || '—'}
          </Tag>
        )
      },
    },
    {
      title: t('SBC WSS 地址'),
      dataIndex: 'sbc_wss_url',
      width: 230,
      ellipsis: true,
      render: (v: string) => (
        <Tooltip title={v || '—'}>
          <span className="cell-mono cell-dim" style={{ fontSize: 12 }}>
            {v || '—'}
          </span>
        </Tooltip>
      ),
    },
    {
      title: t('启用状态'),
      dataIndex: 'enabled',
      width: 100,
      render: (v: boolean) => (
        <StatusPill tone={v ? 'success' : 'muted'} label={v ? '启用' : '禁用'} />
      ),
    },
    {
      title: t('更新时间'),
      dataIndex: 'updated_at',
      width: 165,
      render: (v: string) => (
        <span className="cell-mono cell-dim" style={{ fontSize: 12 }}>
          {formatDateTime(v)}
        </span>
      ),
    },
  ]

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      {/* 1. SBC & rtpengine 边缘拓扑状态栏（平台管理员可见；普通租户静默降级） */}
      {clusterForbidden ? (
        <Alert
          type="info"
          showIcon
          title={t('媒体集群拓扑与节点调度仅限平台管理员查看')}
          description={t('您当前以租户管理员身份登录，下方可继续维护本租户的 SIP 域配置与并发通话配额。')}
        />
      ) : (
        <>
          {clusterError && (
            <Alert
              type="warning"
              showIcon
              title={t('媒体集群拓扑服务暂不可用')}
              description={clusterError}
              action={
                <Button size="small" onClick={() => void loadTopology(false)}>
                  {t('重试')}
                </Button>
              }
            />
          )}

          <Card className="list-main-card" variant="borderless">
            <TableToolbar
              title="SBC 与媒体集群拓扑"
              total={topology?.total_nodes ?? 0}
              icon={<ApartmentOutlined />}
              gradient="linear-gradient(135deg, #0ea5e9, #6366f1)"
              extra={
                <Space size={8} wrap>
                  <Button
                    icon={<CodeOutlined />}
                    disabled={!topology}
                    onClick={() => setDispatcherOpen(true)}
                  >
                    {t('Kamailio Dispatcher 预览')}
                  </Button>
                  <Button
                    type="primary"
                    icon={<PlusOutlined />}
                    onClick={openCreateNodeModal}
                  >
                    {t('新增媒体节点')}
                  </Button>
                  <Button
                    icon={<ReloadOutlined />}
                    loading={topologyLoading}
                    onClick={() => void refreshAll(false)}
                  >
                    {t('刷新')}
                  </Button>
                </Space>
              }
            />

            {topologyLoading && !topology ? (
              <div style={{ padding: 48, textAlign: 'center' }}>
                <Spin />
              </div>
            ) : !topology ? (
              <GlassEmpty text="暂无媒体集群拓扑数据" compact />
            ) : (
              <Space orientation="vertical" size={14} style={{ width: '100%' }}>
                {/* 边缘接入 / 媒体中继 / 节点状态 / 容量利用率 4 栏摘要卡 */}
                <Row gutter={[12, 12]}>
                  <Col xs={24} sm={12} xl={6}>
                    <div
                      style={{
                        height: '100%',
                        padding: '12px 14px',
                        borderRadius: 'var(--radius-card, 12px)',
                        border: '1px solid var(--border-hairline)',
                        background: 'var(--surface-subtle)',
                      }}
                    >
                      <Space style={{ width: '100%', justifyContent: 'space-between' }}>
                        <Space size={6}>
                          <ApartmentOutlined style={{ color: 'var(--c-primary)' }} />
                          <Text strong>{t('Kamailio SBC 边缘信令')}</Text>
                        </Space>
                        <StatusPill
                          tone={topology.sbc_enabled ? 'success' : 'muted'}
                          label={topology.sbc_enabled ? '已启用' : '未启用'}
                        />
                      </Space>
                      <div style={{ marginTop: 10 }}>
                        <div className="cell-dim" style={{ fontSize: 11 }}>
                          {t('边缘主机')}
                        </div>
                        <div className="cell-mono" style={{ fontSize: 13, fontWeight: 600 }}>
                          {topology.sbc_host || '—'}
                        </div>
                      </div>
                      <div style={{ marginTop: 6 }}>
                        <div className="cell-dim" style={{ fontSize: 11 }}>
                          {t('WebRTC WSS 入口')}
                        </div>
                        <Tooltip title={topology.sbc_wss_url || '—'}>
                          <Text
                            ellipsis
                            className="cell-mono"
                            style={{ fontSize: 12, display: 'block' }}
                          >
                            {topology.sbc_wss_url || '—'}
                          </Text>
                        </Tooltip>
                      </div>
                    </div>
                  </Col>

                  <Col xs={24} sm={12} xl={6}>
                    <div
                      style={{
                        height: '100%',
                        padding: '12px 14px',
                        borderRadius: 'var(--radius-card, 12px)',
                        border: '1px solid var(--border-hairline)',
                        background: 'var(--surface-subtle)',
                      }}
                    >
                      <Space style={{ width: '100%', justifyContent: 'space-between' }}>
                        <Space size={6}>
                          <SwapOutlined style={{ color: 'var(--c-purple, #7c3aed)' }} />
                          <Text strong>{t('rtpengine 媒体中继')}</Text>
                        </Space>
                        <StatusPill
                          tone={topology.rtpengine_enabled ? 'success' : 'muted'}
                          label={topology.rtpengine_enabled ? '已启用' : '未启用'}
                        />
                      </Space>
                      <div style={{ marginTop: 10 }}>
                        <div className="cell-dim" style={{ fontSize: 11 }}>
                          {t('中继节点地址')}
                        </div>
                        <div className="cell-mono" style={{ fontSize: 13, fontWeight: 600 }}>
                          {topology.rtpengine_host || '—'}
                        </div>
                      </div>
                      <div className="cell-dim" style={{ marginTop: 8, fontSize: 12 }}>
                        {t('负责 WebRTC DTLS-SRTP 与 SIP RTP 媒体锚定及 NAT 穿透')}
                      </div>
                    </div>
                  </Col>

                  <Col xs={24} sm={12} xl={6}>
                    <div
                      style={{
                        height: '100%',
                        padding: '12px 14px',
                        borderRadius: 'var(--radius-card, 12px)',
                        border: '1px solid var(--border-hairline)',
                        background: 'var(--surface-subtle)',
                      }}
                    >
                      <Statistic
                        title={t('FreeSWITCH 节点池')}
                        value={topology.active_nodes}
                        suffix={`/ ${topology.total_nodes}`}
                        prefix={<CloudServerOutlined style={{ color: 'var(--c-primary)' }} />}
                        styles={{
                          content: {
                            fontSize: 24,
                            fontVariantNumeric: 'tabular-nums',
                          },
                        }}
                      />
                      <Space size={6} wrap style={{ marginTop: 8 }}>
                        <Tag color="success" variant="filled" style={{ marginInlineEnd: 0 }}>
                          {t('在线 {{n}}', { n: topology.active_nodes })}
                        </Tag>
                        <Tag color="warning" variant="filled" style={{ marginInlineEnd: 0 }}>
                          {t('排空 {{n}}', { n: topology.draining_nodes })}
                        </Tag>
                        <Tag color="error" variant="filled" style={{ marginInlineEnd: 0 }}>
                          {t('离线 {{n}}', { n: topology.offline_nodes })}
                        </Tag>
                      </Space>
                    </div>
                  </Col>

                  <Col xs={24} sm={12} xl={6}>
                    <div
                      style={{
                        height: '100%',
                        padding: '12px 14px',
                        borderRadius: 'var(--radius-card, 12px)',
                        border: '1px solid var(--border-hairline)',
                        background: 'var(--surface-subtle)',
                      }}
                    >
                      <Statistic
                        title={t('集群并发容量利用率')}
                        value={clusterUtilPct}
                        precision={1}
                        suffix="%"
                        prefix={<DashboardOutlined style={{ color: utilizationColor(clusterUtilPct) }} />}
                        styles={{
                          content: {
                            fontSize: 24,
                            color: utilizationColor(clusterUtilPct),
                            fontVariantNumeric: 'tabular-nums',
                          },
                        }}
                      />
                      <Progress
                        percent={clusterUtilPct}
                        strokeColor={utilizationHex(clusterUtilPct)}
                        showInfo={false}
                        size="small"
                        style={{ marginTop: 4, marginBottom: 4 }}
                      />
                      <div
                        className="cell-mono cell-dim"
                        style={{ fontSize: 12, fontVariantNumeric: 'tabular-nums' }}
                      >
                        {t('当前活跃 {{active}} / 总容量 {{max}} 路并发', {
                          active: topology.total_active_calls,
                          max: topology.total_max_calls,
                        })}
                      </div>
                    </div>
                  </Col>
                </Row>

                {/* 可视化信令与媒体链路拓扑流 */}
                <div
                  style={{
                    padding: '10px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: '1px solid var(--border-hairline)',
                    background: 'var(--surface-subtle)',
                    display: 'flex',
                    alignItems: 'center',
                    gap: 10,
                    flexWrap: 'wrap',
                  }}
                >
                  <Space size={6}>
                    <Badge status="processing" />
                    <Text strong style={{ fontSize: 12 }}>
                      {t('WebRTC / SIP 终端')}
                    </Text>
                  </Space>
                  <ArrowRightOutlined className="cell-dim" style={{ fontSize: 12 }} />
                  <Tag
                    color={topology.sbc_enabled ? 'blue' : 'default'}
                    icon={<ApartmentOutlined />}
                    variant="filled"
                    style={{ marginInlineEnd: 0 }}
                  >
                    {`Kamailio SBC · ${topology.sbc_host || 'standalone'}`}
                  </Tag>
                  <ArrowRightOutlined className="cell-dim" style={{ fontSize: 12 }} />
                  <Tag
                    color={topology.rtpengine_enabled ? 'purple' : 'default'}
                    icon={<SwapOutlined />}
                    variant="filled"
                    style={{ marginInlineEnd: 0 }}
                  >
                    {`rtpengine · ${topology.rtpengine_host || 'direct'}`}
                  </Tag>
                  <ArrowRightOutlined className="cell-dim" style={{ fontSize: 12 }} />
                  <Space size={6} wrap>
                    {nodes.length === 0 ? (
                      <Tag variant="filled" style={{ marginInlineEnd: 0 }}>
                        {t('无可用 FreeSWITCH 节点')}
                      </Tag>
                    ) : (
                      nodes.map((node) => {
                        const dot =
                          node.status === 'active'
                            ? '#16a34a'
                            : node.status === 'draining'
                              ? '#d97706'
                              : '#dc2626'
                        return (
                          <Tag
                            key={node.id}
                            variant="filled"
                            style={{ marginInlineEnd: 0, fontVariantNumeric: 'tabular-nums' }}
                          >
                            <Badge color={dot} style={{ marginInlineEnd: 6 }} />
                            <span className="cell-mono">{node.name}</span>
                            <span className="cell-dim" style={{ marginLeft: 6 }}>
                              {`${node.active_calls}/${node.max_calls}`}
                            </span>
                          </Tag>
                        )
                      })
                    )}
                  </Space>
                </div>
              </Space>
            )}
          </Card>

          {/* 2. FreeSWITCH 无状态媒体节点列表 / 卡片 */}
          <Card className="list-main-card" variant="borderless">
            <TableToolbar
              title="FreeSWITCH 无状态媒体节点"
              total={nodes.length}
              icon={<CloudServerOutlined />}
              gradient="linear-gradient(135deg, #2563eb, #06b6d4)"
              extra={
                <GlassSegmented<'table' | 'cards'>
                  size="sm"
                  aria-label={t('媒体节点视图')}
                  value={nodeView}
                  onChange={setNodeView}
                  options={[
                    { value: 'table', label: t('列表视图') },
                    { value: 'cards', label: t('卡片视图') },
                  ]}
                />
              }
            />

            {nodeView === 'table' ? (
              <Table
                rowKey="id"
                className="list-table"
                scroll={{ x: 'max-content' }}
                columns={nodeColumns}
                dataSource={nodes}
                loading={topologyLoading && !topology}
                pagination={false}
                locale={{ emptyText: <GlassEmpty text="暂无 FreeSWITCH 媒体节点" compact /> }}
              />
            ) : nodes.length === 0 ? (
              <GlassEmpty text="暂无 FreeSWITCH 媒体节点" compact />
            ) : (
              <Row gutter={[14, 14]}>
                {nodes.map((node) => {
                  const pct = node.max_calls > 0 ? clampPct((node.active_calls / node.max_calls) * 100) : 0
                  const statusMeta = nodeStatusMeta(node.status)
                  const isActive = node.status === 'active'
                  const busy = Boolean(drainingIds[node.id])
                  return (
                    <Col key={node.id} xs={24} md={12} xl={8}>
                      <div
                        style={{
                          height: '100%',
                          padding: '14px 16px',
                          borderRadius: 'var(--radius-card, 12px)',
                          border: '1px solid var(--border-hairline)',
                          background: 'var(--surface-subtle)',
                          display: 'flex',
                          flexDirection: 'column',
                          justifyContent: 'space-between',
                          gap: 12,
                        }}
                      >
                        <div>
                          <Space style={{ width: '100%', justifyContent: 'space-between' }} align="start">
                            <div>
                              <Space size={6}>
                                <CloudServerOutlined style={{ color: 'var(--c-primary)' }} />
                                <Text strong className="cell-mono">
                                  {node.name}
                                </Text>
                              </Space>
                              <div style={{ marginTop: 4 }}>
                                <Space size={6} wrap>
                                  <Tag variant="filled" style={{ marginInlineEnd: 0, fontSize: 11 }}>
                                    {node.region || t('默认区域')}
                                  </Tag>
                                  <span className="cell-dim" style={{ fontSize: 11, fontVariantNumeric: 'tabular-nums' }}>
                                    {t('权重 {{w}}', { w: node.weight })}
                                  </span>
                                </Space>
                              </div>
                            </div>
                            <StatusPill
                              tone={statusMeta.tone}
                              label={statusMeta.label}
                              pulse={statusMeta.pulse}
                            />
                          </Space>

                          <div style={{ marginTop: 10, fontSize: 12 }}>
                            <div className="cell-mono">{`ESL ${node.esl_host}:${node.esl_port || 8021}`}</div>
                            <div className="cell-mono cell-dim">
                              {node.sip_uri || `sip:${node.esl_host}:5080`}
                            </div>
                          </div>

                          <div style={{ marginTop: 10 }}>
                            <div
                              style={{
                                display: 'flex',
                                justifyContent: 'space-between',
                                fontSize: 12,
                                fontVariantNumeric: 'tabular-nums',
                              }}
                            >
                              <span className="cell-dim">{t('实时并发负载')}</span>
                              <span className="cell-mono" style={{ color: utilizationColor(pct), fontWeight: 600 }}>
                                {`${node.active_calls} / ${node.max_calls} (${pct.toFixed(1)}%)`}
                              </span>
                            </div>
                            <Progress
                              percent={pct}
                              strokeColor={utilizationHex(pct)}
                              showInfo={false}
                              size="small"
                            />
                          </div>
                        </div>

                        <Space
                          style={{
                            width: '100%',
                            justifyContent: 'space-between',
                            paddingTop: 8,
                            borderTop: '1px solid var(--border-hairline)',
                          }}
                          wrap
                        >
                          <span className="cell-mono cell-dim" style={{ fontSize: 11 }}>
                            {t('心跳 {{time}}', { time: formatDateTime(node.last_heartbeat_at) })}
                          </span>
                          <Space size={6}>
                            {isActive ? (
                              <Popconfirm
                                title={t('确认将节点 {{name}} 切入排空维护？', { name: node.name })}
                                description={t('Kamailio SBC 将停止向该节点分配新呼叫，存量通话保持直至自然结束。')}
                                onConfirm={() => {
                                  void handleDrainToggle(node, true)
                                }}
                              >
                                <Button size="small" icon={<PauseCircleOutlined />} loading={busy}>
                                  {t('排空维护')}
                                </Button>
                              </Popconfirm>
                            ) : (
                              <Button
                                size="small"
                                type="primary"
                                ghost
                                icon={<PlayCircleOutlined />}
                                loading={busy}
                                onClick={() => {
                                  void handleDrainToggle(node, false)
                                }}
                              >
                                {t('恢复上线')}
                              </Button>
                            )}
                            <Button
                              size="small"
                              icon={<EditOutlined />}
                              aria-label={t('编辑')}
                              onClick={() => openEditNodeModal(node)}
                            />
                            <Popconfirm
                              title={t('确认移除媒体节点 {{name}}？', { name: node.name })}
                              onConfirm={() => {
                                void handleDeleteNode(node)
                              }}
                            >
                              <Button
                                size="small"
                                danger
                                icon={<DeleteOutlined />}
                                aria-label={t('删除')}
                              />
                            </Popconfirm>
                          </Space>
                        </Space>
                      </div>
                    </Col>
                  )
                })}
              </Row>
            )}
          </Card>
        </>
      )}

      {/* 3. 多租户 SIP 域与并发配额管理 */}
      <Card className="list-main-card" variant="borderless">
        <TableToolbar
          title="租户 SIP 域与并发配额"
          icon={<GlobalOutlined />}
          gradient="linear-gradient(135deg, #7c3aed, #2563eb)"
          extra={
            <Button
              size="small"
              icon={<ReloadOutlined />}
              loading={sipLoading}
              onClick={() => {
                void loadTenantSip({ forceFormSync: true, fallbackSbcWss: topology?.sbc_wss_url })
              }}
            >
              {t('刷新')}
            </Button>
          }
        />

        {sipLoading && !tenantDomain && !sipInitialized ? (
          <div style={{ padding: 40, textAlign: 'center' }}>
            <Spin />
          </div>
        ) : (
          <Space orientation="vertical" size={16} style={{ width: '100%' }}>
            {/* 租户当前并发配额实时水位条 */}
            <Row gutter={[12, 12]}>
              <Col xs={24} lg={10}>
                <div
                  style={{
                    height: '100%',
                    padding: '12px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: '1px solid var(--border-hairline)',
                    background: 'var(--surface-subtle)',
                  }}
                >
                  <div
                    style={{
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'baseline',
                      marginBottom: 6,
                    }}
                  >
                    <span className="cell-dim" style={{ fontSize: 12 }}>
                      {t('当前租户活跃通话 / 并发配额')}
                    </span>
                    <span
                      className="cell-mono"
                      style={{
                        fontSize: 16,
                        fontWeight: 600,
                        color: utilizationColor(tenantQuotaPct),
                        fontVariantNumeric: 'tabular-nums',
                      }}
                    >
                      {`${tenantActiveCalls} / ${effectiveMaxCalls || '—'} (${tenantQuotaPct.toFixed(1)}%)`}
                    </span>
                  </div>
                  <Progress
                    percent={tenantQuotaPct}
                    strokeColor={utilizationHex(tenantQuotaPct)}
                    showInfo={false}
                    size="small"
                  />
                  <div className="cell-dim" style={{ fontSize: 11, marginTop: 4 }}>
                    {t('超出并发上限后，Kamailio SBC 与呼叫中心将在边缘侧触发 486/503 限流保护')}
                  </div>
                </div>
              </Col>

              <Col xs={12} sm={8} lg={5}>
                <div
                  style={{
                    height: '100%',
                    padding: '12px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: '1px solid var(--border-hairline)',
                    background: 'var(--surface-subtle)',
                  }}
                >
                  <Statistic
                    title={t('最大分机注册数')}
                    value={effectiveMaxRegs}
                    styles={{ content: { fontSize: 22, fontVariantNumeric: 'tabular-nums' } }}
                  />
                </div>
              </Col>

              <Col xs={12} sm={8} lg={5}>
                <div
                  style={{
                    height: '100%',
                    padding: '12px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: '1px solid var(--border-hairline)',
                    background: 'var(--surface-subtle)',
                  }}
                >
                  <div className="cell-dim" style={{ fontSize: 12, marginBottom: 8 }}>
                    {t('媒体中继模式')}
                  </div>
                  <Tag
                    color={RTP_PROFILE_META[effectiveRtpProfile]?.color || 'default'}
                    variant="filled"
                    style={{ marginInlineEnd: 0 }}
                  >
                    {RTP_PROFILE_META[effectiveRtpProfile]
                      ? t(RTP_PROFILE_META[effectiveRtpProfile].label)
                      : effectiveRtpProfile}
                  </Tag>
                </div>
              </Col>

              <Col xs={24} sm={8} lg={4}>
                <div
                  style={{
                    height: '100%',
                    padding: '12px 14px',
                    borderRadius: 'var(--radius-card, 12px)',
                    border: '1px solid var(--border-hairline)',
                    background: 'var(--surface-subtle)',
                  }}
                >
                  <div className="cell-dim" style={{ fontSize: 12, marginBottom: 8 }}>
                    {t('SIP 域状态')}
                  </div>
                  {tenantDomain ? (
                    <StatusPill
                      tone={effectiveEnabled ? 'success' : 'muted'}
                      label={effectiveEnabled ? '启用' : '禁用'}
                    />
                  ) : (
                    <StatusPill tone="warning" label="未配置" pulse={false} />
                  )}
                </div>
              </Col>
            </Row>

            {/* 租户 SIP 域编辑表单 */}
            <Form
              form={sipForm}
              layout="vertical"
              onFinish={(vals) => {
                void handleSaveSipDomain(vals)
              }}
              onValuesChange={() => setSipFormDirty(true)}
            >
              <Row gutter={16}>
                <Col xs={24} md={12}>
                  <Form.Item
                    name="domain"
                    label={t('租户 SIP 域')}
                    rules={[
                      { required: true, message: t('请输入租户 SIP 域') },
                      {
                        pattern: /^[a-zA-Z0-9.-]+$/,
                        message: t('SIP 域仅支持字母、数字、点号与连字符'),
                      },
                    ]}
                    tooltip={t('分配给当前租户的独立 SIP Realm，用于 WebRTC / SIP 话机注册隔离')}
                  >
                    <Input placeholder={t('如 tenant-a.sip.example.com')} />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12}>
                  <Form.Item
                    name="display_name"
                    label={t('展示名称')}
                  >
                    <Input placeholder={t('如 华东政企客服中心')} />
                  </Form.Item>
                </Col>
              </Row>

              <Row gutter={16}>
                <Col xs={24} sm={12} md={6}>
                  <Form.Item
                    name="max_concurrent_calls"
                    label={t('最大并发通话配额')}
                    rules={[{ required: true, message: t('请输入最大并发通话配额') }]}
                  >
                    <InputNumber min={1} max={10000} style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
                <Col xs={24} sm={12} md={6}>
                  <Form.Item
                    name="max_registrations"
                    label={t('最大分机注册数')}
                    rules={[{ required: true, message: t('请输入最大分机注册数') }]}
                  >
                    <InputNumber min={1} max={50000} style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
                <Col xs={24} sm={16} md={8}>
                  <Form.Item
                    name="rtp_profile"
                    label={t('媒体中继模式')}
                  >
                    <Select
                      options={[
                        { value: 'rtpengine', label: t('rtpengine 媒体中继') },
                        { value: 'coturn', label: t('coturn TURN 穿透') },
                        { value: 'direct', label: t('直连 RTP 媒体') },
                      ]}
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} sm={8} md={4}>
                  <Form.Item
                    name="enabled"
                    label={t('启用状态')}
                    valuePropName="checked"
                  >
                    <FluidToggle size="md" ariaLabel={t('启用状态')} />
                  </Form.Item>
                </Col>
              </Row>

              <Row gutter={16}>
                <Col xs={24}>
                  <Form.Item
                    name="sbc_wss_url"
                    label={t('SBC WSS 入口地址')}
                    tooltip={t('覆盖全局 Kamailio SBC WebSocket 地址；留空则继承集群默认 WSS 入口')}
                  >
                    <Input placeholder={t('如 wss://sbc.sip.example.com:7443')} />
                  </Form.Item>
                </Col>
              </Row>

              <Space size={10} wrap>
                <Button
                  type="primary"
                  htmlType="submit"
                  icon={<SaveOutlined />}
                  loading={savingSip}
                >
                  {t('保存 SIP 域配置')}
                </Button>
                <Button
                  disabled={!sipFormDirty}
                  onClick={() => applySipDomainToForm(tenantDomain, topology?.sbc_wss_url)}
                >
                  {t('重置')}
                </Button>
                {tenantDomain?.updated_at && (
                  <span className="cell-mono cell-dim" style={{ fontSize: 12 }}>
                    {t('最近保存：{{time}}', { time: formatDateTime(tenantDomain.updated_at) })}
                  </span>
                )}
              </Space>
            </Form>
          </Space>
        )}
      </Card>

      {/* 4. 平台全租户 SIP 域总览表（平台管理员可见） */}
      {allSipDomains !== null && (
        <Card className="list-main-card" variant="borderless">
          <TableToolbar
            title="全平台租户 SIP 域总览"
            total={allSipDomains.length}
            icon={<SafetyOutlined />}
            gradient="linear-gradient(135deg, #059669, #0ea5e9)"
            extra={
              <Button
                size="small"
                icon={<ReloadOutlined />}
                loading={allSipLoading}
                onClick={() => void loadAllSipDomains(false)}
              >
                {t('刷新')}
              </Button>
            }
          />
          <Table
            rowKey="id"
            className="list-table"
            scroll={{ x: 'max-content' }}
            columns={allSipColumns}
            dataSource={allSipDomains}
            loading={allSipLoading && allSipDomains.length === 0}
            pagination={false}
            locale={{ emptyText: <GlassEmpty text="暂无已配置的租户 SIP 域" compact /> }}
          />
        </Card>
      )}

      {/* FreeSWITCH 节点新增 / 编辑弹窗 */}
      <Modal
        title={
          editingNode
            ? t('编辑媒体节点：{{name}}', { name: editingNode.name })
            : t('新增 FreeSWITCH 媒体节点')
        }
        open={nodeModalOpen}
        onCancel={() => setNodeModalOpen(false)}
        onOk={() => {
          void handleSaveNode()
        }}
        confirmLoading={savingNode}
        okText={editingNode ? t('保存') : t('创建')}
        destroyOnHidden
        width={620}
      >
        <Form form={nodeForm} layout="vertical" style={{ marginTop: 8 }}>
          <Row gutter={16}>
            <Col xs={24} sm={12}>
              <Form.Item
                name="name"
                label={t('媒体节点名称')}
                rules={[{ required: true, message: t('请输入媒体节点名称') }]}
              >
                <Input placeholder={t('如 fs-media-01')} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={12}>
              <Form.Item
                name="region"
                label={t('可用区 / 地域')}
              >
                <Input placeholder={t('如 cn-east-1')} />
              </Form.Item>
            </Col>
          </Row>

          <Row gutter={16}>
            <Col xs={24} sm={16}>
              <Form.Item
                name="esl_host"
                label={t('ESL 主机地址')}
                rules={[{ required: true, message: t('请输入 ESL 主机地址') }]}
              >
                <Input placeholder={t('如 10.10.1.11 或 fs-media-01.internal')} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item
                name="esl_port"
                label={t('ESL 端口')}
              >
                <InputNumber min={1} max={65535} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
          </Row>

          <Form.Item
            name="sip_uri"
            label={t('SIP 调度 URI')}
            tooltip={t('供 Kamailio dispatcher 路由的节点 SIP 地址；留空将按 ESL 主机默认生成')}
          >
            <Input placeholder={t('如 sip:10.10.1.11:5080')} />
          </Form.Item>

          <Row gutter={16}>
            <Col xs={24} sm={8}>
              <Form.Item
                name="weight"
                label={t('调度权重')}
              >
                <InputNumber min={1} max={10000} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item
                name="max_calls"
                label={t('最大并发通话数')}
              >
                <InputNumber min={1} max={100000} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col xs={24} sm={8}>
              <Form.Item
                name="status"
                label={t('节点状态')}
              >
                <Select
                  options={NODE_STATUS_OPTIONS.map((opt) => ({
                    value: opt.value,
                    label: t(opt.label),
                  }))}
                />
              </Form.Item>
            </Col>
          </Row>
        </Form>
      </Modal>

      {/* Kamailio dispatcher.list 实时配置预览抽屉 */}
      <Drawer
        title={
          <Space size={8} wrap>
            <CodeOutlined style={{ color: 'var(--c-primary)' }} />
            <span>{t('Kamailio dispatcher.list 实时预览')}</span>
          </Space>
        }
        open={dispatcherOpen}
        onClose={() => setDispatcherOpen(false)}
        width={compactActions ? '100%' : 620}
        destroyOnHidden
        extra={
          <Space size={8}>
            <Button
              size="small"
              icon={<ReloadOutlined />}
              onClick={() => void loadTopology(true)}
            >
              {t('刷新')}
            </Button>
            <Button
              size="small"
              type="primary"
              icon={<CopyOutlined />}
              onClick={() => {
                void handleCopyDispatcher()
              }}
            >
              {t('复制配置')}
            </Button>
          </Space>
        }
      >
        <Space orientation="vertical" size={14} style={{ width: '100%' }}>
          <Space size={8} wrap>
            <Tag color="blue" variant="filled" style={{ marginInlineEnd: 0 }}>
              {`SBC: ${topology?.sbc_host || '—'}`}
            </Tag>
            <Tag color="success" variant="filled" style={{ marginInlineEnd: 0 }}>
              {t('参与调度节点 {{n}} 个', { n: topology?.active_nodes ?? 0 })}
            </Tag>
            <Tag color="warning" variant="filled" style={{ marginInlineEnd: 0 }}>
              {t('已排空隔离 {{n}} 个', { n: topology?.draining_nodes ?? 0 })}
            </Tag>
          </Space>

          <Alert
            type="info"
            showIcon
            title={t('Kamailio dispatcher 权重分发说明')}
            description={t('切入「排空维护」或「离线」的 FreeSWITCH 节点会自动从活跃调度集合中剔除，Kamailio 执行 kamcmd dispatcher.reload 后即刻生效。')}
          />

          {topology?.dispatcher_preview?.trim() ? (
            <pre
              className="cell-mono"
              style={{
                margin: 0,
                padding: '14px 16px',
                borderRadius: 'var(--radius-card, 12px)',
                border: '1px solid var(--border-hairline)',
                background: 'var(--surface-subtle)',
                fontSize: 12,
                lineHeight: 1.65,
                overflowX: 'auto',
                whiteSpace: 'pre',
              }}
            >
              {topology.dispatcher_preview}
            </pre>
          ) : (
            <GlassEmpty text="暂无 Dispatcher 调度表内容" compact />
          )}
        </Space>
      </Drawer>
    </Space>
  )
}
