import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useInRouterContext, useNavigate } from 'react-router-dom'
import {
  Alert,
  Badge,
  Button,
  Card,
  Collapse,
  Drawer,
  Form,
  Input,
  Modal,
  Segmented,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import {
  PlusOutlined,
  ReloadOutlined,
  RobotOutlined,
  EyeOutlined,
  StopOutlined,
  ThunderboltOutlined,
  EditOutlined,
  MessageOutlined,
  BookOutlined,
  SafetyCertificateOutlined,
  BarChartOutlined,
  SettingOutlined,
  BranchesOutlined,
  CheckCircleOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import {
  cancelAgentRun,
  createAgentDefinition,
  createAgentRun,
  getAgentDefinition,
  listAgentApprovals,
  listAgentDefinitions,
  listAgentRuns,
  listAgentTools,
  publishAgentVersion,
  type AgentDefinition,
  type AgentRun,
  type AgentRunStatus,
  type AgentToolDefinition,
  type AgentVersion,
} from '@/api/ai/agent'
import { getEnabledAIModels, type AIModel } from '@/api/ai/model'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill from '@/components/common/StatusPill'
import ListPageShell from '@/components/common/ListPageShell'
import TableToolbar from '@/components/common/TableToolbar'
import TableRowActions from '@/components/common/TableRowActions'
import { VernierScrubber } from '@/components/dinggao'
import { usePermission } from '@/hooks/usePermission'
import { usePagination } from '@/hooks/usePagination'
import { useTableQuery } from '@/hooks/useTableQuery'
import { formatDateTime } from '@/utils/format'
import { message } from '@/utils/feedback'
import RunDrawer from './run-drawer'
import DefinitionEditor from './definition-editor'
import AgentApprovalsPanel from './approvals-panel'
import AgentSessionsPanel from './sessions-panel'
import AgentToolsPanel from './tools-panel'
import AgentTriggersPanel from './triggers-panel'
import AgentEvalsPanel from './evals-panel'
import AgentStudioV2Panel from './studio-v2-panel'
import AgentWorkflowCanvasPanel from './workflow-canvas-panel'
import { canRunDefinition } from './definition-form'
import { canCancelRun, defStatusMeta, runStatusMeta } from './_shared'

/** 仅状态筛选变化时传 status；默认不传参数，保持初始查询形状。 */
type RunsFilterStatus = '' | AgentRunStatus
type MainTabKey = 'agents' | 'workflows' | 'approvals' | 'ops'
type OpsSubTabKey = 'tools' | 'triggers' | 'evals' | 'playground'
type ActivitySubTabKey = 'runs' | 'sessions'
type AgentTemplateKey = 'blank' | 'kb_qa' | 'ops_inspector' | 'report_assistant'

interface AgentTemplateSpec {
  key: AgentTemplateKey
  title: string
  subtitle: string
  keyPrefix: string
  defaultName: string
  defaultDescription: string
  defaultInstructions: string
  recommendedTools: string[]
}

/** 幂等键客户端生成：失败重试同键复用，避免重复扣模型账。 */
const newIdempotencyKey = () => `web-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`

/** 自动生成合法的 agent_key（满足 ^[a-z][a-z0-9_-]{1,63}$），降低创建理解门槛。 */
function generateAgentKey(prefix = 'agent'): string {
  const slug = prefix
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^[^a-z]+/, '')
    .replace(/_+$/g, '')
    .slice(0, 24)
  const base = slug.length >= 2 ? slug : 'agent'
  const suffix = Math.random().toString(36).slice(2, 6)
  return `${base}_${suffix}`
}

/** 仅在 Router 上下文中挂载导航桥，保证独立组件单测（无 Router 包装）也能安全渲染。 */
function RouterNavigateBridge({ onReady }: { onReady: (fn: (to: string) => void) => void }) {
  const navigate = useNavigate()
  useEffect(() => {
    onReady((to) => {
      navigate(to)
    })
  }, [navigate, onReady])
  return null
}

/** Agent 管理页：4 大核心视图（我的智能体 / AI 工作流 / 待办审批 / 高阶运维）与一站式模板创建。 */
export default function AgentKernelPage() {
  const { t } = useTranslation()
  const inRouter = useInRouterContext()
  const navigateRef = useRef<((to: string) => void) | null>(null)
  const registerNavigate = useCallback((fn: (to: string) => void) => {
    navigateRef.current = fn
  }, [])
  const navigateToAssistant = useCallback((agentId?: number) => {
    const target = agentId ? `/ai/assistant?agent_id=${agentId}` : '/ai/assistant'
    navigateRef.current?.(target)
  }, [])

  const { hasPerm } = usePermission()
  const canWrite = hasPerm('ai:agent:write')
  const canRun = hasPerm('ai:agent:run')
  const canApprove = hasPerm('ai:agent:approve')

  const [activeTab, setActiveTab] = useState<MainTabKey>('agents')
  const [opsSubTab, setOpsSubTab] = useState<OpsSubTabKey>('tools')
  const [activitySubTab, setActivitySubTab] = useState<ActivitySubTabKey>('runs')
  const [pendingApprovals, setPendingApprovals] = useState(0)

  const pendingReqRef = useRef(0)

  const refreshPendingCount = useCallback(async () => {
    const reqId = ++pendingReqRef.current
    try {
      const res = await listAgentApprovals({ status: 'pending', page: 1, page_size: 1 })
      if (reqId === pendingReqRef.current) setPendingApprovals(res.total ?? 0)
    } catch {
      // silent
    }
  }, [])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void refreshPendingCount()
    })
    return () => {
      alive = false
      pendingReqRef.current += 1
    }
  }, [refreshPendingCount])

  const [createOpen, setCreateOpen] = useState(false)
  const [selectedTemplate, setSelectedTemplate] = useState<AgentTemplateKey>('blank')
  const [keyManuallyEdited, setKeyManuallyEdited] = useState(false)
  const [editTarget, setEditTarget] = useState<AgentDefinition | null>(null)
  const [versionTarget, setVersionTarget] = useState<AgentDefinition | null>(null)
  const [runTarget, setRunTarget] = useState<AgentDefinition | null>(null)
  const [runIdempotencyKey, setRunIdempotencyKey] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [detail, setDetail] = useState<{ definition: AgentDefinition; versions: AgentVersion[] } | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)
  const [detailLoading, setDetailLoading] = useState(false)
  const [detailError, setDetailError] = useState(false)
  const [detailTargetId, setDetailTargetId] = useState<number | null>(null)
  // 详情请求的单调序号：迟到的响应不能覆盖后发起的那次（同 DefinitionEditor 的 requestID 先例）。
  const detailRequestRef = useRef(0)

  const [form] = Form.useForm()
  const [versionForm] = Form.useForm()
  const [runForm] = Form.useForm()
  const publishNowWatch = Form.useWatch('publish_now', form) ?? true

  const agentTemplates = useMemo<AgentTemplateSpec[]>(
    () => [
      {
        key: 'blank',
        title: t('空白自定义'),
        subtitle: t('从零配置专属角色、知识库与工具能力'),
        keyPrefix: 'agent',
        defaultName: '',
        defaultDescription: '',
        defaultInstructions: '',
        recommendedTools: [],
      },
      {
        key: 'kb_qa',
        title: t('知识库问答助手'),
        subtitle: t('优先检索企业知识库回答问题，并附上原文出处'),
        keyPrefix: 'kb_assistant',
        defaultName: t('知识库问答助手'),
        defaultDescription: t('基于企业文档与制度库提供准确问答，附带出处引用'),
        defaultInstructions: t(
          '你是企业知识库问答助手。回答用户问题前，优先调用知识库检索工具查找权威资料；回答需简洁有条理，并注明引用的文档标题。如知识库未覆盖，请坦诚说明并给出可行建议。',
        ),
        recommendedTools: ['kb_search', 'kb_get_document'],
      },
      {
        key: 'ops_inspector',
        title: t('运维巡检助理'),
        subtitle: t('自动检查微服务健康状态与资源用量，输出排障摘要'),
        keyPrefix: 'ops_inspector',
        defaultName: t('运维巡检助理'),
        defaultDescription: t('定期或按需巡检平台微服务健康状态与 AI 调用用量'),
        defaultInstructions: t(
          '你是平台运维巡检助理。收到巡检或排障任务时，先调用健康检查与用量查询工具收集真实状态，再按「整体结论 → 异常项清单 → 建议排查步骤」的清晰结构汇总报告。',
        ),
        recommendedTools: ['monitor_services_health', 'ai_usage_summary'],
      },
      {
        key: 'report_assistant',
        title: t('分析与汇报助理'),
        subtitle: t('结合精确计算与资料检索，快速产出结构化汇报'),
        keyPrefix: 'report_helper',
        defaultName: t('分析与汇报助理'),
        defaultDescription: t('辅助完成指标核算、周报提炼与管理层汇报整理'),
        defaultInstructions: t(
          '你是数据分析与汇报助理。遇到数值核算务必调用计算工具确保精确无误；需要背景信息时检索知识库。最终输出需包含核心结论、关键数据表与下一步行动项。',
        ),
        recommendedTools: ['calculate', 'kb_search'],
      },
    ],
    [t],
  )

  const pagination = usePagination({ page: 1, page_size: 20 })
  const params = useMemo(() => ({ page: pagination.page, page_size: pagination.page_size }), [pagination.page, pagination.page_size])
  const fetcher = useCallback(async (p: typeof params) => {
    const result = await listAgentDefinitions(p)
    return { list: result.list ?? [], total: result.total ?? 0 }
  }, [])
  const { list: agents, total, loading, error: agentsError, reload } = useTableQuery({ params, fetcher })

  // 新建向导 / 发布版本 / 工作流 / 调试台按需加载：已启用模型 + 服务端登记工具。
  const [models, setModels] = useState<AIModel[]>([])
  const [tools, setTools] = useState<AgentToolDefinition[]>([])
  const [optionsLoading, setOptionsLoading] = useState(false)
  const [optionsError, setOptionsError] = useState(false)
  const loadRuntimeOptions = useCallback(async () => {
    setOptionsLoading(true)
    setOptionsError(false)
    try {
      const [modelList, toolList] = await Promise.all([getEnabledAIModels(), listAgentTools()])
      const safeModels = Array.isArray(modelList) ? modelList : []
      const safeTools = Array.isArray(toolList) ? toolList : []
      setModels(safeModels)
      setTools(safeTools)
      return { models: safeModels, tools: safeTools }
    } catch {
      // Request layer already reports the server message.
      // 关键：失败必须显式记错——把服务故障渲染成"暂无已启用模型"是假零值，
      // 用户会照着去「AI 模型配置」里找不存在的毛病。
      setOptionsError(true)
      return null
    } finally {
      setOptionsLoading(false)
    }
  }, [])

  const applyTemplateToCreateForm = useCallback(
    (tplKey: AgentTemplateKey, availableTools: AgentToolDefinition[]) => {
      const tpl = agentTemplates.find((item) => item.key === tplKey) ?? agentTemplates[0]
      setSelectedTemplate(tpl.key)
      const registeredSet = new Set(availableTools.map((tool) => tool.name))
      const matchedTools = tpl.recommendedTools.filter((name) => registeredSet.has(name))
      form.setFieldsValue({
        name: tpl.defaultName,
        description: tpl.defaultDescription,
        instructions: tpl.defaultInstructions,
        tools: matchedTools,
        ...(!keyManuallyEdited ? { agent_key: generateAgentKey(tpl.keyPrefix) } : {}),
      })
    },
    [agentTemplates, form, keyManuallyEdited],
  )

  const openCreate = () => {
    form.resetFields()
    setSelectedTemplate('blank')
    setKeyManuallyEdited(false)
    form.setFieldsValue({
      agent_key: generateAgentKey('agent'),
      publish_now: true,
      tools: [],
      max_steps: 8,
      timeout_seconds: 120,
      ...(models.length > 0 ? { model_id: models[0].id } : {}),
    })
    setCreateOpen(true)
    void loadRuntimeOptions().then((loaded) => {
      if (loaded && loaded.models.length > 0 && !form.getFieldValue('model_id')) {
        form.setFieldValue('model_id', loaded.models[0].id)
      }
    })
  }

  const openDetail = async (id: number) => {
    const ticket = ++detailRequestRef.current
    setDetailOpen(true)
    setDetailTargetId(id)
    setDetailError(false)
    setDetailLoading(true)
    // 只在**切换到另一个定义**时清空：加载中/失败都不得显示上一个定义的版本列表（那是错数据）。
    // 同一个定义重新加载时保留当前内容（这是合法的"旧数据保留"，也让手动重试不闪空）。
    setDetail((prev) => (prev?.definition.id === id ? prev : null))
    try {
      const next = await getAgentDefinition(id)
      if (ticket !== detailRequestRef.current) return
      // 即便响应正常，也必须确认回来的是请求的那一个定义。
      if (next?.definition?.id !== id) throw new Error('invalid definition details')
      setDetail(next)
    } catch {
      // Request layer already reports the server message.
      if (ticket === detailRequestRef.current) setDetailError(true)
    } finally {
      if (ticket === detailRequestRef.current) setDetailLoading(false)
    }
  }

  // 关闭只是收起抽屉，**不作废**在途请求：既有契约要求"重开同一定义时可用刚取回的缓存"
  // （见 e2e agent-management「迟到B详情与A保存交错」）。跨定义的覆盖由票据守卫负责。
  const closeDetail = () => setDetailOpen(false)

  const openVersion = (definition: AgentDefinition) => {
    versionForm.resetFields()
    versionForm.setFieldsValue({ tools: [], max_steps: 8, timeout_seconds: 120 })
    void loadRuntimeOptions()
    setVersionTarget(definition)
  }

  const openRun = (definition: AgentDefinition) => {
    // 与服务端一致：禁用只阻止新 Run，不影响已有 Run 的详情与取消。
    if (!canRun || definition.status !== 'active') return
    if (!definition.latest_version_id) {
      message.warning(t('请先发布一个版本再发起运行'))
      return
    }
    runForm.resetFields()
    setRunIdempotencyKey(newIdempotencyKey())
    setRunTarget(definition)
  }

  const submitCreate = async () => {
    const values = await form.validateFields().catch(() => null)
    if (!values) return
    setSubmitting(true)
    const agentKey = String(values.agent_key || '').trim() || generateAgentKey('agent')
    const shouldPublish = values.publish_now !== false
    try {
      const created = await createAgentDefinition({
        agent_key: agentKey,
        name: String(values.name || '').trim(),
        description: String(values.description || '').trim(),
      })
      if (shouldPublish && values.model_id && String(values.instructions || '').trim()) {
        try {
          await publishAgentVersion(created.id, {
            instructions: String(values.instructions).trim(),
            model_id: Number(values.model_id),
            tools: Array.isArray(values.tools) ? values.tools : [],
            max_steps: Number(values.max_steps || 8),
            timeout_seconds: Number(values.timeout_seconds || 120),
          })
          message.success(t('智能体已创建并发布首个版本，现在即可使用'))
        } catch {
          message.warning(t('智能体已创建，但首版发布失败，可稍后在列表点击「立即发布」'))
        }
      } else {
        message.success(t('Agent 已创建，请发布版本后运行'))
      }
      setCreateOpen(false)
      void reload()
    } catch {
      // Request layer already reports the server message.
    } finally {
      setSubmitting(false)
    }
  }

  const submitVersion = async () => {
    if (!versionTarget) return
    const values = await versionForm.validateFields().catch(() => null)
    if (!values) return
    setSubmitting(true)
    try {
      await publishAgentVersion(versionTarget.id, {
        instructions: values.instructions,
        model_id: values.model_id,
        tools: values.tools ?? [],
        max_steps: values.max_steps,
        timeout_seconds: values.timeout_seconds,
      })
      message.success(t('版本已发布，历史版本不可变'))
      setVersionTarget(null)
      void reload()
      if (detail?.definition.id === versionTarget.id) void openDetail(versionTarget.id)
    } catch {
      // Request layer already reports the server message.
    } finally {
      setSubmitting(false)
    }
  }

  const submitRun = async () => {
    if (!runTarget || !canRunDefinition(runTarget, canRun)) return
    const values = await runForm.validateFields().catch(() => null)
    if (!values) return
    setSubmitting(true)
    try {
      // 一个运行弹窗复用同一幂等键：即使首次请求成功但响应丢失，
      // 用户再次提交也只会复用原 Run，不重复扣模型账。
      const idempotencyKey = runIdempotencyKey ?? newIdempotencyKey()
      if (!runIdempotencyKey) setRunIdempotencyKey(idempotencyKey)
      const result = await createAgentRun(runTarget.id, values.input, idempotencyKey, { create_session: true })
      message.success(result.reused ? t('复用同幂等键的运行') : t('运行已提交'))
      setRunTarget(null)
      setRunIdempotencyKey(null)
      setDrawerRunId(result.run.id)
      setDrawerOpen(true)
      void reload()
      void reloadRuns()
    } catch {
      // Request layer already reports the server message.
    } finally {
      setSubmitting(false)
    }
  }

  const cancelRun = async (record: AgentRun) => {
    try {
      await cancelAgentRun(record.id)
      message.success(t('已请求取消'))
      void reloadRuns()
    } catch {
      // Request layer already reports the server message.
    }
  }

  const [runStatusFilter, setRunStatusFilter] = useState<RunsFilterStatus>('')
  const runsParams = useMemo(
    () => (runStatusFilter ? { page: 1, page_size: 20, status: runStatusFilter } : { page: 1, page_size: 20 }),
    [runStatusFilter],
  )
  const runsFetcher = useCallback(async (p: typeof runsParams) => {
    const result = await listAgentRuns(p)
    return { list: result.list ?? [], total: result.total ?? 0 }
  }, [])
  const { list: runs, loading: runsLoading, error: runsError, reload: reloadRuns } = useTableQuery({
    params: runsParams,
    fetcher: runsFetcher,
  })

  const [drawerOpen, setDrawerOpen] = useState(false)
  const [drawerRunId, setDrawerRunId] = useState<number | null>(null)
  const openRunDrawer = (id: number) => {
    setDrawerRunId(id)
    setDrawerOpen(true)
  }

  const modelNameById = useMemo(() => {
    const map = new Map<number, string>()
    for (const m of models) map.set(m.id, m.display_name || m.name)
    return map
  }, [models])

  const columns: ColumnsType<AgentDefinition> = [
    {
      title: t('Agent'),
      dataIndex: 'name',
      render: (value: string, record) => (
        <a onClick={() => void openDetail(record.id)}>
          <div style={{ fontWeight: 500 }}>{value}</div>
          <span className="cell-mono cell-muted" style={{ fontSize: 12 }}>{record.agent_key}</span>
        </a>
      ),
    },
    { title: t('描述'), dataIndex: 'description', ellipsis: true, render: (v: string) => <span className="cell-muted">{v || '—'}</span> },
    {
      title: t('可用版本'),
      dataIndex: 'latest_version_id',
      width: 176,
      render: (v: number | undefined, record) => {
        if (v) {
          return (
            <Space size={4} wrap={false}>
              <Tooltip title={t('当前线上版本编号 #{{id}}', { id: v })}>
                <Tag color="success" icon={<CheckCircleOutlined />} style={{ margin: 0 }}>
                  {t('已就绪')}
                </Tag>
              </Tooltip>
              {canRunDefinition(record, canRun) && inRouter && (
                <Button
                  type="link"
                  size="small"
                  icon={<MessageOutlined />}
                  style={{ paddingInline: 4 }}
                  onClick={() => navigateToAssistant(record.id)}
                >
                  {t('去对话')}
                </Button>
              )}
            </Space>
          )
        }
        return (
          <Space size={4} wrap={false}>
            <Tag color="warning" style={{ margin: 0 }}>{t('待发布')}</Tag>
            {canWrite && (
              <Button type="link" size="small" style={{ paddingInline: 4 }} onClick={() => openVersion(record)}>
                {t('立即发布')}
              </Button>
            )}
          </Space>
        )
      },
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 90,
      render: (v: AgentDefinition['status']) => {
        const meta = defStatusMeta[v]
        return meta ? <StatusPill tone={meta.tone} label={meta.label} /> : v
      },
    },
    { title: t('创建时间'), dataIndex: 'created_at', width: 160, render: (v: string) => formatDateTime(v) },
    {
      title: t('操作'),
      width: 150,
      fixed: 'right' as const,
      align: 'center' as const,
      render: (_, record) => (
        <TableRowActions
          maxInline={2}
          actions={[
            { key: 'detail', label: t('详情'), icon: <EyeOutlined />, onClick: () => { void openDetail(record.id) } },
            { key: 'edit', label: t('编辑'), icon: <EditOutlined />, show: canWrite, onClick: () => setEditTarget(record) },
            { key: 'version', label: t('发布版本'), icon: <ThunderboltOutlined />, show: canWrite, onClick: () => openVersion(record) },
            { key: 'run', label: t('运行'), icon: <RobotOutlined />, show: canRunDefinition(record, canRun), onClick: () => openRun(record) },
          ]}
        />
      ),
    },
  ]

  const runColumns: ColumnsType<AgentRun> = [
    { title: 'ID', dataIndex: 'id', width: 70, render: (v: number) => <a onClick={() => openRunDrawer(v)}>{v}</a> },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 100,
      render: (v: AgentRunStatus) => {
        const meta = runStatusMeta[v]
        return meta ? <StatusPill tone={meta.tone} label={meta.label} pulse={canCancelRun(v) && v !== 'cancelling'} /> : v
      },
    },
    {
      title: t('输入'),
      dataIndex: 'input',
      ellipsis: true,
      render: (v: string, record) => (
        <Space size={6}>
          {record.session_id ? <Tag color="purple">S#{record.session_id}</Tag> : null}
          <span className="cell-muted">{v}</span>
        </Space>
      ),
    },
    {
      title: t('输出'),
      dataIndex: 'output',
      ellipsis: true,
      render: (v: string) => (v ? <span className="cell-muted">{v}</span> : '—'),
    },
    { title: t('创建时间'), dataIndex: 'created_at', width: 160, render: (v: string) => formatDateTime(v) },
    {
      title: t('操作'),
      width: 100,
      fixed: 'right' as const,
      align: 'center' as const,
      render: (_, record) => (
        <TableRowActions
          maxInline={2}
          actions={[
            {
              key: 'detail',
              label: record.status === 'waiting_approval' ? t('审批') : t('详情'),
              icon: <EyeOutlined />,
              onClick: () => openRunDrawer(record.id),
            },
            { key: 'cancel', label: t('取消'), icon: <StopOutlined />, danger: true, show: canRun && canCancelRun(record.status), onClick: () => { void cancelRun(record) } },
          ]}
        />
      ),
    },
  ]

  const opsDescriptionMap: Record<OpsSubTabKey, string> = {
    tools: t('接入外部 MCP 工具服务或自定义 HTTP Webhook 工具，扩展智能体可执行能力。'),
    triggers: t('配置定时计划（Cron）或外部 Webhook，让智能体按周期或事件自动启动执行。'),
    evals: t('为智能体建立标准测试题库，每次修改指令或更换模型前先跑回归评测。'),
    playground: t('管理线上稳定版与灰度版流量分配、对比版本差异，并在安全沙箱中在线试跑草稿。'),
  }

  const templateIcons: Record<AgentTemplateKey, React.ReactNode> = {
    blank: <RobotOutlined />,
    kb_qa: <BookOutlined />,
    ops_inspector: <SafetyCertificateOutlined />,
    report_assistant: <BarChartOutlined />,
  }

  const ensureRuntimeOptionsLoaded = () => {
    if (!models.length && !tools.length && !optionsLoading) {
      void loadRuntimeOptions()
    }
  }

  return (
    <ListPageShell
      toolbar={
        <TableToolbar
          title={t('Agent 管理')}
          total={total}
          icon={<RobotOutlined />}
          gradient="linear-gradient(135deg, #38bdf8, #2563eb)"
          glow="rgba(56, 189, 248, 0.32)"
          description={t('创建并管理专属 AI 智能体，支持知识库检索、工具调用、人工审批与多步任务执行。')}
          extra={
            <Space wrap>
              {inRouter && (
                <Button icon={<MessageOutlined />} onClick={() => navigateToAssistant()}>
                  {t('打开 AI 助手')}
                </Button>
              )}
              <Button icon={<ReloadOutlined />} onClick={() => { void reload(); void reloadRuns() }} loading={loading || runsLoading} />
              {canWrite && (
                <Button
                  type="primary"
                  icon={<PlusOutlined />}
                  onClick={openCreate}
                >
                  {t('新建 Agent')}
                </Button>
              )}
            </Space>
          }
        />
      }
    >
      {inRouter && <RouterNavigateBridge onReady={registerNavigate} />}

      <Tabs
        activeKey={activeTab}
        onChange={(k) => {
          const nextTab = k as MainTabKey
          setActiveTab(nextTab)
          if (nextTab === 'workflows' || (nextTab === 'ops' && opsSubTab === 'playground')) {
            ensureRuntimeOptionsLoaded()
          }
        }}
        style={{ marginBottom: 16 }}
        items={[
          { key: 'agents', label: <Space size={6}><RobotOutlined /><span>{t('我的智能体')}</span></Space> },
          { key: 'workflows', label: <Space size={6}><BranchesOutlined /><span>{t('AI 工作流')}</span></Space> },
          {
            key: 'approvals',
            label: (
              <Space size={6}>
                <span>{t('待办审批')}</span>
                {pendingApprovals > 0 && <Badge count={pendingApprovals} size="small" />}
              </Space>
            ),
          },
          { key: 'ops', label: <Space size={6}><SettingOutlined /><span>{t('高阶运维')}</span></Space> },
        ]}
      />

      {activeTab === 'approvals' && (
        <AgentApprovalsPanel
          canApprove={canApprove}
          onSelectRun={openRunDrawer}
          onChanged={() => { void reloadRuns(); void refreshPendingCount() }}
          onPendingCountChange={setPendingApprovals}
        />
      )}

      {activeTab === 'workflows' && (
        <AgentWorkflowCanvasPanel
          agents={agents}
          tools={tools}
          canWrite={canWrite}
          canRun={canRun}
          canApprove={canApprove}
        />
      )}

      {activeTab === 'ops' && (
        <div>
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              flexWrap: 'wrap',
              gap: 12,
              marginBottom: 16,
            }}
          >
            <Segmented
              value={opsSubTab}
              onChange={(val) => {
                const next = val as OpsSubTabKey
                setOpsSubTab(next)
                if (next === 'playground') ensureRuntimeOptionsLoaded()
              }}
              options={[
                { value: 'tools', label: t('工具与 MCP') },
                { value: 'triggers', label: t('定时与自动触发') },
                { value: 'evals', label: t('评测回归') },
                { value: 'playground', label: t('灰度发布与调试') },
              ]}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12.5 }}>
              {opsDescriptionMap[opsSubTab]}
            </Typography.Text>
          </div>

          {opsSubTab === 'tools' && (
            <AgentToolsPanel
              canWrite={canWrite}
              onToolsChanged={() => { void loadRuntimeOptions() }}
            />
          )}
          {opsSubTab === 'triggers' && (
            <AgentTriggersPanel
              agents={agents}
              canWrite={canWrite}
              canRun={canRun}
              onSelectRun={openRunDrawer}
            />
          )}
          {opsSubTab === 'evals' && (
            <AgentEvalsPanel
              agents={agents}
              canWrite={canWrite}
              canRun={canRun}
              onSelectRun={openRunDrawer}
            />
          )}
          {opsSubTab === 'playground' && (
            <AgentStudioV2Panel
              agents={agents}
              models={models}
              tools={tools}
              canWrite={canWrite}
              canRun={canRun}
            />
          )}
        </div>
      )}

      {activeTab === 'agents' && (
        <>
          {(agentsError || runsError) && (
            <Alert
              type="error"
              showIcon
              title={t('列表加载失败')}
              action={<Button size="small" onClick={() => { void reload(); void reloadRuns() }}>{t('重试')}</Button>}
              style={{ marginBottom: 16 }}
            />
          )}

          {!loading && !agentsError && agents.length === 0 && canWrite && (
            <Alert
              type="info"
              showIcon
              style={{ marginBottom: 16 }}
              title={t('3 步快速上手专属智能体')}
              description={t('① 选择场景模板一步创建并发布首版 → ② 在列表点击「去对话」直接试用 → ③ 按需接入外部工具、定时触发或 AI 工作流。')}
              action={
                <Button type="primary" size="small" icon={<PlusOutlined />} onClick={openCreate}>
                  {t('立即创建')}
                </Button>
              }
            />
          )}

          <Table
            rowKey="id"
            size="middle"
            loading={loading}
            columns={columns}
            dataSource={agents}
            scroll={{ x: 920 }}
            locale={{ emptyText: <GlassEmpty text={t('还没有创建智能体，点击右上角「新建 Agent」从模板快速起步')} compact /> }}
            pagination={{
              total,
              current: pagination.page,
              pageSize: pagination.page_size,
              showSizeChanger: true,
              showQuickJumper: true,
              showTotal: (n) => t('共 {{n}} 条', { n }),
              onChange: (page, page_size) => pagination.setPage(page, page_size),
            }}
            style={{ marginBottom: 24 }}
          />

          <TableToolbar
            title={activitySubTab === 'runs' ? t('最近运行') : t('多轮会话')}
            total={activitySubTab === 'runs' ? runs.length : undefined}
            icon={<ThunderboltOutlined />}
            extra={
              <Space wrap size={8}>
                <Segmented
                  size="small"
                  value={activitySubTab}
                  onChange={(val) => setActivitySubTab(val as ActivitySubTabKey)}
                  options={[
                    { value: 'runs', label: t('最近运行') },
                    { value: 'sessions', label: t('多轮会话') },
                  ]}
                />
                {activitySubTab === 'runs' && (
                  <Select<RunsFilterStatus>
                    size="small"
                    style={{ width: 132 }}
                    aria-label={t('运行状态筛选')}
                    value={runStatusFilter}
                    onChange={(value) => setRunStatusFilter(value)}
                    options={[
                      { value: '', label: t('全部状态') },
                      { value: 'waiting_approval', label: t('待审批') },
                      { value: 'running', label: t('运行中') },
                      { value: 'succeeded', label: t('已成功') },
                      { value: 'failed', label: t('已失败') },
                    ]}
                  />
                )}
              </Space>
            }
          />
          {activitySubTab === 'runs' ? (
            <Table
              rowKey="id"
              size="middle"
              loading={runsLoading}
              columns={runColumns}
              dataSource={runs}
              scroll={{ x: 900 }}
              locale={{ emptyText: <GlassEmpty text={t('暂无运行记录')} compact /> }}
              pagination={false}
            />
          ) : (
            <AgentSessionsPanel onSelectRun={openRunDrawer} />
          )}
        </>
      )}

      {/* 编辑按定义挂载独立弹窗，关闭/切换时卸载，隔离迟到响应和表单草稿。 */}
      {editTarget && (
        <DefinitionEditor
          key={editTarget.id}
          id={editTarget.id}
          canWrite={canWrite}
          onClose={() => setEditTarget(null)}
          onSaved={(definition) => {
            void reload()
            // PATCH期间可能到达另一个定义的详情，必须在更新时按当前ID判断，
            // 不能把提交时闭包中的A定义拼接到当前B版本列表上。
            setDetail((current) => current?.definition.id === definition.id ? { ...current, definition } : current)
          }}
        />
      )}

      {/* 一站式新建 Agent 向导：选模板 → 填名称与指令 → 一步发布即可用 */}
      <Modal
        title={t('新建 Agent')}
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => void submitCreate()}
        okText={publishNowWatch ? t('创建并立即发布') : t('仅创建草稿')}
        confirmLoading={submitting}
        destroyOnHidden
        width={680}
      >
        <div style={{ marginBottom: 14 }}>
          <Typography.Text strong style={{ display: 'block', marginBottom: 8 }}>
            {t('选择起步模板')}
          </Typography.Text>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(2, minmax(0, 1fr))', gap: 8 }}>
            {agentTemplates.map((tpl) => {
              const active = selectedTemplate === tpl.key
              return (
                <Card
                  key={tpl.key}
                  size="small"
                  hoverable
                  onClick={() => applyTemplateToCreateForm(tpl.key, tools)}
                  style={{
                    cursor: 'pointer',
                    borderColor: active ? 'var(--ant-color-primary, #2563eb)' : undefined,
                    background: active ? 'rgba(37, 99, 235, 0.05)' : undefined,
                  }}
                  styles={{ body: { padding: '10px 12px' } }}
                >
                  <Space align="start" size={8}>
                    <span style={{ color: active ? '#2563eb' : undefined, fontSize: 16, marginTop: 1 }}>
                      {templateIcons[tpl.key]}
                    </span>
                    <div>
                      <div style={{ fontWeight: 600, fontSize: 13 }}>{tpl.title}</div>
                      <div style={{ fontSize: 12, opacity: 0.72, lineHeight: 1.4 }}>{tpl.subtitle}</div>
                    </div>
                  </Space>
                </Card>
              )
            })}
          </div>
        </div>

        <Form form={form} layout="vertical" preserve={false}>
          <Form.Item
            name="name"
            label={t('名称')}
            rules={[{ required: true, message: t('请输入名称') }, { max: 100 }]}
          >
            <Input placeholder={t('如：售后知识库问答助手')} maxLength={100} />
          </Form.Item>
          <Form.Item name="description" label={t('用途简介')} extra={t('一句话说明它擅长什么，方便团队识别（可选）')}>
            <Input.TextArea rows={2} maxLength={500} placeholder={t('例如：帮同事快速查找报销制度与售后政策')} />
          </Form.Item>

          <div style={{ marginBottom: 14 }}>
            <Space>
              <Form.Item name="publish_now" valuePropName="checked" noStyle>
                <Switch />
              </Form.Item>
              <Typography.Text strong>{t('创建后立即发布首个版本（立即可用）')}</Typography.Text>
            </Space>
          </div>

          {publishNowWatch && (
            <>
              <Form.Item
                name="model_id"
                label={t('使用模型')}
                rules={[{ required: true, message: t('请选择模型') }]}
              >
                <Select
                  placeholder={t('选择已启用的 AI 模型')}
                  options={(Array.isArray(models) ? models : []).map((m) => ({ value: m.id, label: m.display_name || m.name }))}
                  notFoundContent={
                    optionsError
                      ? <span>{t('模型加载失败')} <Button type="link" size="small" onClick={() => void loadRuntimeOptions()}>{t('重试')}</Button></span>
                      : optionsLoading ? <Spin size="small" /> : t('暂无已启用模型，请先到「AI 模型配置」添加')
                  }
                />
              </Form.Item>
              <Form.Item
                name="instructions"
                label={t('角色与行为要求')}
                rules={[{ required: true, message: t('请输入系统指令') }]}
              >
                <Input.TextArea
                  rows={4}
                  maxLength={20000}
                  showCount
                  placeholder={t('用自然语言描述它的职责、语气和回答规范，例如：先查知识库再回答，不确定时不要编造…')}
                />
              </Form.Item>
              <Form.Item
                name="tools"
                label={t('可用工具（可选）')}
                extra={t('按需勾选允许调用的工具；标注【需审批】的高风险操作会在执行前暂停等待人工确认。')}
              >
                <Select
                  mode="multiple"
                  allowClear
                  placeholder={t('留空表示纯对话助手')}
                  options={(Array.isArray(tools) ? tools : []).map((tool) => ({
                    value: tool.name,
                    label: tool.requires_approval
                      ? `【${t('需审批')}】${tool.name} · ${tool.description}`
                      : `${tool.name} · ${tool.description}`,
                  }))}
                  notFoundContent={
                    optionsError
                      ? <span>{t('工具加载失败')} <Button type="link" size="small" onClick={() => void loadRuntimeOptions()}>{t('重试')}</Button></span>
                      : optionsLoading ? <Spin size="small" /> : t('暂无登记工具')
                  }
                />
              </Form.Item>
            </>
          )}

          <Collapse
            ghost
            size="small"
            items={[
              {
                key: 'advanced',
                label: t('高级选项（程序标识、步数与超时限制）'),
                forceRender: true,
                children: (
                  <>
                    <Form.Item
                      name="agent_key"
                      label={t('Agent 标识')}
                      rules={[
                        { required: true, message: t('请输入 Agent 标识') },
                        { pattern: /^[a-z][a-z0-9_-]{1,63}$/, message: t('小写字母开头，仅小写字母/数字/-/_，2-64 位') },
                      ]}
                      extra={t('系统已自动生成，通常无需修改；用于 API 或外部程序引用')}
                    >
                      <Input
                        placeholder="kb_assistant"
                        maxLength={64}
                        onChange={() => setKeyManuallyEdited(true)}
                      />
                    </Form.Item>
                    <div className="dinggao-vernier-grid">
                      <Form.Item name="max_steps" label={t('最大步数')} rules={[{ required: true }]}>
                        <VernierScrubber min={1} max={32} step={1} ariaLabel={t('最大步数')} />
                      </Form.Item>
                      <Form.Item name="timeout_seconds" label={t('超时（秒）')} rules={[{ required: true }]}>
                        <VernierScrubber min={10} max={600} step={10} unit="s" ariaLabel={t('超时（秒）')} />
                      </Form.Item>
                    </div>
                  </>
                ),
              },
            ]}
          />
        </Form>
      </Modal>

      {/* 发布版本 */}
      <Modal
        title={t('发布版本 · {{name}}', { name: versionTarget?.name ?? '' })}
        open={versionTarget !== null}
        onCancel={() => setVersionTarget(null)}
        onOk={() => void submitVersion()}
        confirmLoading={submitting}
        destroyOnHidden
        width={640}
      >
        <Form form={versionForm} layout="vertical" preserve={false}>
          <Form.Item
            name="model_id"
            label={t('模型')}
            rules={[{ required: true, message: t('请选择模型') }]}
          >
            <Select
              placeholder={t('选择已启用的 AI 模型')}
              options={(Array.isArray(models) ? models : []).map((m) => ({ value: m.id, label: m.display_name || m.name }))}
              notFoundContent={
                optionsError
                  ? <span>{t('模型加载失败')} <Button type="link" size="small" onClick={() => void loadRuntimeOptions()}>{t('重试')}</Button></span>
                  : optionsLoading ? <Spin size="small" /> : t('暂无已启用模型，请先到「AI 模型配置」添加')
              }
            />
          </Form.Item>
          <Form.Item
            name="instructions"
            label={t('角色与行为指令')}
            rules={[{ required: true, message: t('请输入系统指令') }]}
          >
            <Input.TextArea rows={5} maxLength={20000} showCount placeholder={t('定义 Agent 的角色、目标与行为边界…')} />
          </Form.Item>
          <Form.Item
            name="tools"
            label={t('授权工具（内置 / MCP / 自定义）')}
            extra={t('仅服务端登记或已同步的租户 MCP/自定义工具可选；标注【需审批】的工具在运行前会暂停并等待人工批准。')}
          >
            <Select
              mode="multiple"
              allowClear
              placeholder={t('可多选')}
              options={(Array.isArray(tools) ? tools : []).map((tool) => ({
                value: tool.name,
                label: tool.requires_approval
                  ? `【${t('需审批')}】${tool.name} · ${tool.description}`
                  : `${tool.name} · ${tool.description}`,
              }))}
              notFoundContent={
                optionsError
                  ? <span>{t('工具加载失败')} <Button type="link" size="small" onClick={() => void loadRuntimeOptions()}>{t('重试')}</Button></span>
                  : optionsLoading ? <Spin size="small" /> : t('暂无登记工具')
              }
            />
          </Form.Item>
          <div className="dinggao-vernier-grid">
            <Form.Item name="max_steps" label={t('最大步数')} rules={[{ required: true }]}>
              <VernierScrubber min={1} max={32} step={1} ariaLabel={t('最大步数')} />
            </Form.Item>
            <Form.Item name="timeout_seconds" label={t('超时（秒）')} rules={[{ required: true }]}>
              <VernierScrubber min={10} max={600} step={10} unit="s" ariaLabel={t('超时（秒）')} />
            </Form.Item>
          </div>
        </Form>
      </Modal>

      {/* 发起运行 */}
      <Modal
        title={t('运行 · {{name}}', { name: runTarget?.name ?? '' })}
        open={runTarget !== null}
        onCancel={() => { setRunTarget(null); setRunIdempotencyKey(null) }}
        onOk={() => void submitRun()}
        confirmLoading={submitting}
        destroyOnHidden
        width={560}
      >
        <Form form={runForm} layout="vertical" preserve={false}>
          <Form.Item name="input" label={t('任务输入')} rules={[{ required: true, message: t('请输入任务输入') }, { max: 20000 }]}>
            <Input.TextArea rows={6} maxLength={20000} showCount placeholder={t('告诉这个 Agent 要做什么…')} />
          </Form.Item>
        </Form>
      </Modal>

      {/* 版本历史与快捷入口 */}
      <Drawer
        title={detail ? t('Agent 详情 · {{name}}', { name: detail.definition.name }) : t('Agent 详情')}
        open={detailOpen}
        onClose={closeDetail}
        width={740}
        extra={
          detail && (
            <Space size={8}>
              {canRunDefinition(detail.definition, canRun) && inRouter && (
                <Button
                  type="primary"
                  size="small"
                  icon={<MessageOutlined />}
                  onClick={() => navigateToAssistant(detail.definition.id)}
                >
                  {t('去对话')}
                </Button>
              )}
              {canRunDefinition(detail.definition, canRun) && (
                <Button
                  size="small"
                  icon={<RobotOutlined />}
                  onClick={() => openRun(detail.definition)}
                >
                  {t('快速运行')}
                </Button>
              )}
              {canWrite && (
                <Button
                  size="small"
                  icon={<ThunderboltOutlined />}
                  onClick={() => openVersion(detail.definition)}
                >
                  {t('发布新版本')}
                </Button>
              )}
            </Space>
          )
        }
      >
        {detailLoading && <Spin style={{ display: 'block', margin: '48px auto' }} />}
        {detailError && (
          <Alert
            type="error"
            showIcon
            title={t('详情加载失败')}
            action={<Button size="small" onClick={() => detailTargetId !== null && void openDetail(detailTargetId)}>{t('重试')}</Button>}
          />
        )}
        {detail && (
          <>
            <Space size={12} wrap style={{ marginBottom: 16 }}>
              {defStatusMeta[detail.definition.status] && (
                <StatusPill tone={defStatusMeta[detail.definition.status].tone} label={defStatusMeta[detail.definition.status].label} />
              )}
              <span className="cell-mono cell-muted">{detail.definition.agent_key}</span>
              <span className="cell-muted">{detail.definition.description || '—'}</span>
            </Space>
            <Table
              rowKey="id"
              size="small"
              scroll={{ x: 'max-content' }}
              columns={[
                { title: t('版本'), dataIndex: 'version', width: 80, render: (v: number) => <Tag color="geekblue">v{v}</Tag> },
                { title: t('模型'), dataIndex: 'model_id', width: 130, render: (v: number) => modelNameById.get(v) || `#${v}` },
                { title: t('工具'), dataIndex: 'tools', render: (verTools: string[]) => (verTools?.length ? verTools.map((tool) => <Tag key={tool}>{tool}</Tag>) : '—') },
                { title: t('步数/超时'), width: 110, render: (_, record: AgentVersion) => `${record.max_steps} / ${record.timeout_seconds}s` },
                { title: t('发布时间'), dataIndex: 'created_at', width: 160, className: 'cell-time', render: (v: string) => formatDateTime(v) },
                {
                  title: t('状态'),
                  width: 80,
                  render: (_, record: AgentVersion) =>
                    record.id === detail.definition.latest_version_id ? <Tag color="success">{t('当前')}</Tag> : null,
                },
              ]}
              dataSource={Array.isArray(detail.versions) ? detail.versions : []}
              pagination={false}
              locale={{ emptyText: <GlassEmpty text={t('尚未发布版本')} compact /> }}
            />
          </>
        )}
      </Drawer>

      <RunDrawer
        runId={drawerRunId}
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        onChanged={() => { void reloadRuns(); void refreshPendingCount() }}
        onSelectRun={(nextId) => setDrawerRunId(nextId)}
      />
    </ListPageShell>
  )
}
