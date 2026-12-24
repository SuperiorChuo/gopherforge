import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Button,
  Card,
  Col,
  Divider,
  Dropdown,
  Input,
  Popconfirm,
  Row,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd'
import {
  AppstoreOutlined,
  CheckOutlined,
  CloseOutlined,
  DeleteOutlined,
  PlayCircleOutlined,
  PlusOutlined,
  SaveOutlined,
} from '@ant-design/icons'
import { Handle, Position, type Edge, type Node, type NodeProps, type NodeTypes } from '@xyflow/react'
import GraphCanvas from '@/components/canvas/GraphCanvas'
import type { AgentDefinition, AgentToolDefinition } from '@/api/ai/agent'
import {
  createWorkflow,
  deleteWorkflow,
  listWorkflowRuns,
  listWorkflows,
  resumeWorkflowRun,
  startWorkflowRun,
  updateWorkflow,
  type AIWorkflow,
  type AIWorkflowEdge,
  type AIWorkflowNode,
  type AIWorkflowRun,
  type WorkflowNodeType,
} from '@/api/ai/workflow'
import { message } from '@/utils/feedback'

interface WorkflowNodeData extends Record<string, unknown> {
  label: string
  nodeType: WorkflowNodeType
  typeLabel: string
  traceStatus?: string
  traceStatusLabel?: string
  selected?: boolean
}

type WorkflowTemplateKey = 'approval_routing' | 'kb_summary' | 'ops_patrol'

const NODE_COLORS: Record<WorkflowNodeType, string> = {
  start: '#10b981',
  agent: '#2563eb',
  tool: '#0ea5e9',
  condition: '#f59e0b',
  hitl: '#ec4899',
  subflow: '#8b5cf6',
  end: '#64748b',
}

function WorkflowDagNode({ data }: NodeProps) {
  const d = data as WorkflowNodeData
  const accent = NODE_COLORS[d.nodeType] || '#2563eb'
  const statusBorder =
    d.traceStatus === 'succeeded'
      ? '#22c55e'
      : d.traceStatus === 'waiting_hitl'
        ? '#f59e0b'
        : d.traceStatus === 'failed'
          ? '#ef4444'
          : d.selected
            ? accent
            : 'rgba(148,163,184,0.35)'

  return (
    <div
      style={{
        minWidth: 168,
        padding: '10px 14px',
        borderRadius: 12,
        background: 'var(--bg-elevated, rgba(15, 23, 42, 0.88))',
        border: `2px solid ${statusBorder}`,
        boxShadow: d.selected ? `0 0 0 3px ${accent}33` : '0 4px 12px rgba(0,0,0,0.12)',
        color: 'var(--text-primary, #f8fafc)',
      }}
    >
      {d.nodeType !== 'start' && <Handle type="target" position={Position.Left} />}
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 6, marginBottom: 4 }}>
        <Tag color={accent} style={{ margin: 0, fontSize: 10.5 }}>
          {d.typeLabel}
        </Tag>
        {d.traceStatus && (
          <Tag
            color={
              d.traceStatus === 'succeeded'
                ? 'success'
                : d.traceStatus === 'waiting_hitl'
                  ? 'warning'
                  : 'error'
            }
            style={{ margin: 0, fontSize: 10 }}
          >
            {d.traceStatusLabel || d.traceStatus}
          </Tag>
        )}
      </div>
      <div style={{ fontWeight: 600, fontSize: 13 }}>{d.label}</div>
      {d.nodeType !== 'end' && <Handle type="source" position={Position.Right} />}
    </div>
  )
}

const WORKFLOW_NODE_TYPES: NodeTypes = {
  workflowDag: WorkflowDagNode,
}

function buildWorkflowTemplate(
  key: WorkflowTemplateKey,
  t: (k: string) => string,
): { name: string; description: string; nodes: AIWorkflowNode[]; edges: AIWorkflowEdge[]; selectId: string } {
  if (key === 'kb_summary') {
    return {
      name: t('知识库检索汇总工作流'),
      description: t('先检索企业知识库原文，再由 AI 提炼结构化答复并输出'),
      nodes: [
        { id: 'start_1', type: 'start', label: t('接收提问'), x: 40, y: 140 },
        { id: 'tool_1', type: 'tool', label: t('检索知识库'), x: 280, y: 140, config: { tool_name: 'kb_search', arguments: '{"query": "{{start_1.output}}"}' } },
        { id: 'agent_1', type: 'agent', label: t('AI 归纳答复'), x: 540, y: 140, config: { input_template: '请结合检索资料回答：{{tool_1.output}}' } },
        { id: 'end_1', type: 'end', label: t('汇总输出'), x: 800, y: 140, config: { output_template: '{{agent_1.output}}' } },
      ],
      edges: [
        { id: 'e1', source: 'start_1', target: 'tool_1' },
        { id: 'e2', source: 'tool_1', target: 'agent_1' },
        { id: 'e3', source: 'agent_1', target: 'end_1' },
      ],
      selectId: 'agent_1',
    }
  }
  if (key === 'ops_patrol') {
    return {
      name: t('运维巡检与异常审批工作流'),
      description: t('巡检微服务健康状态，发现异常自动转人工审批确认处理'),
      nodes: [
        { id: 'start_1', type: 'start', label: t('启动巡检'), x: 40, y: 140 },
        { id: 'tool_1', type: 'tool', label: t('检查服务健康'), x: 270, y: 140, config: { tool_name: 'monitor_services_health', arguments: '{}' } },
        { id: 'cond_1', type: 'condition', label: t('是否存在异常'), x: 510, y: 140, config: { left: '{{tool_1.output}}', operator: 'contains', right: 'error' } },
        { id: 'hitl_1', type: 'hitl', label: t('值班人工确认'), x: 750, y: 60, config: { prompt: '发现服务异常，请确认是否继续处置：{{tool_1.output}}' } },
        { id: 'end_1', type: 'end', label: t('输出巡检报告'), x: 990, y: 140, config: { output_template: '{{last_output}}' } },
      ],
      edges: [
        { id: 'e1', source: 'start_1', target: 'tool_1' },
        { id: 'e2', source: 'tool_1', target: 'cond_1' },
        { id: 'e3', source: 'cond_1', target: 'hitl_1', label: 'true' },
        { id: 'e4', source: 'cond_1', target: 'end_1', label: 'false' },
        { id: 'e5', source: 'hitl_1', target: 'end_1', label: 'approved' },
      ],
      selectId: 'tool_1',
    }
  }
  return {
    name: t('智能审批分流工作流'),
    description: t('AI 分析用户请求，涉及高风险或审批关键词时自动转人工确认'),
    nodes: [
      { id: 'start_1', type: 'start', label: t('开始触发'), x: 40, y: 140 },
      { id: 'agent_1', type: 'agent', label: t('AI 意图分析'), x: 280, y: 140, config: { input_template: '{{start_1.output}}' } },
      { id: 'cond_1', type: 'condition', label: t('高风险判断'), x: 520, y: 140, config: { left: '{{agent_1.output}}', operator: 'contains', right: 'approve' } },
      { id: 'hitl_1', type: 'hitl', label: t('人工审批门控'), x: 760, y: 60, config: { prompt: '请确认 AI 建议方案：{{agent_1.output}}' } },
      { id: 'end_1', type: 'end', label: t('汇总输出'), x: 1000, y: 140, config: { output_template: '{{last_output}}' } },
    ],
    edges: [
      { id: 'e1', source: 'start_1', target: 'agent_1' },
      { id: 'e2', source: 'agent_1', target: 'cond_1' },
      { id: 'e3', source: 'cond_1', target: 'hitl_1', label: 'true' },
      { id: 'e4', source: 'cond_1', target: 'end_1', label: 'false' },
      { id: 'e5', source: 'hitl_1', target: 'end_1', label: 'approved' },
    ],
    selectId: 'agent_1',
  }
}

interface WorkflowCanvasPanelProps {
  agents: AgentDefinition[]
  tools: AgentToolDefinition[]
  canWrite: boolean
  canRun: boolean
  canApprove: boolean
}

export default function AgentWorkflowCanvasPanel({
  agents,
  tools,
  canWrite,
  canRun,
  canApprove,
}: WorkflowCanvasPanelProps) {
  const { t } = useTranslation()
  const initialTpl = useMemo(() => buildWorkflowTemplate('approval_routing', t), [t])
  const [workflows, setWorkflows] = useState<AIWorkflow[]>([])
  const [activeId, setActiveId] = useState<number | null>(null)
  const [wfName, setWfName] = useState(() => initialTpl.name)
  const [wfDesc, setWfDesc] = useState(() => initialTpl.description)
  const [nodes, setNodes] = useState<AIWorkflowNode[]>(() => initialTpl.nodes)
  const [edges, setEdges] = useState<AIWorkflowEdge[]>(() => initialTpl.edges)
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(() => initialTpl.selectId)
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)

  // Execution & HITL state
  const [runInputText, setRunInputText] = useState('')
  const [running, setRunning] = useState(false)
  const [activeRun, setActiveRun] = useState<AIWorkflowRun | null>(null)
  const [recentRuns, setRecentRuns] = useState<AIWorkflowRun[]>([])
  const [hitlComment, setHitlComment] = useState('')
  const [resuming, setResuming] = useState(false)

  // Add edge helper state
  const [edgeSource, setEdgeSource] = useState<string | undefined>(undefined)
  const [edgeTarget, setEdgeTarget] = useState<string | undefined>(undefined)
  const [edgeLabel, setEdgeLabel] = useState('')

  const nodeTypeLabels = useMemo<Record<WorkflowNodeType, string>>(
    () => ({
      start: t('开始触发'),
      agent: t('AI 处理'),
      tool: t('调用工具'),
      condition: t('条件判断'),
      hitl: t('人工审批'),
      subflow: t('子工作流'),
      end: t('汇总结束'),
    }),
    [t],
  )

  const runStatusLabel = useCallback(
    (status?: string) => {
      switch (status) {
        case 'succeeded':
          return t('已完成')
        case 'waiting_hitl':
          return t('待审批')
        case 'failed':
          return t('已失败')
        case 'running':
          return t('运行中')
        case 'cancelled':
          return t('已取消')
        default:
          return status || ''
      }
    },
    [t],
  )

  const loadWorkflows = useCallback(async () => {
    setLoading(true)
    try {
      const res = await listWorkflows()
      const list = res.list ?? []
      setWorkflows(list)
      if (list.length > 0 && activeId === null) {
        const first = list[0]
        setActiveId(first.id)
        setWfName(first.name)
        setWfDesc(first.description)
        setNodes(first.nodes)
        setEdges(first.edges)
        setSelectedNodeId(first.nodes[0]?.id ?? null)
      }
    } catch {
      // 拦截器已提示
    } finally {
      setLoading(false)
    }
  }, [activeId])

  const loadRuns = useCallback(async (wfId: number) => {
    try {
      const res = await listWorkflowRuns(wfId)
      const list = res.list ?? []
      setRecentRuns(list)
      if (list.length > 0) setActiveRun(list[0])
    } catch {
      setRecentRuns([])
    }
  }, [])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadWorkflows()
    })
    return () => {
      alive = false
    }
  }, [loadWorkflows])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (!alive) return
      if (activeId) {
        void loadRuns(activeId)
      } else {
        setRecentRuns([])
        setActiveRun(null)
      }
    })
    return () => {
      alive = false
    }
  }, [activeId, loadRuns])

  const selectWorkflow = (id: number) => {
    const found = workflows.find((w) => w.id === id)
    if (!found) return
    setActiveId(found.id)
    setWfName(found.name)
    setWfDesc(found.description)
    setNodes(found.nodes)
    setEdges(found.edges)
    setSelectedNodeId(found.nodes[0]?.id ?? null)
    setActiveRun(null)
  }

  const applyTemplateDraft = (tplKey: WorkflowTemplateKey) => {
    const tpl = buildWorkflowTemplate(tplKey, t)
    setActiveId(null)
    setWfName(tpl.name)
    setWfDesc(tpl.description)
    setNodes(tpl.nodes)
    setEdges(tpl.edges)
    setSelectedNodeId(tpl.selectId)
    setActiveRun(null)
    message.success(t('已载入模板，点击「保存并发布」即可运行测试'))
  }

  const startNewDraft = () => {
    applyTemplateDraft('approval_routing')
  }

  const handleSave = async (status: 'draft' | 'published' = 'published') => {
    if (!wfName.trim()) {
      message.warning(t('请输入工作流名称'))
      return
    }
    setSaving(true)
    try {
      let saved: AIWorkflow
      if (activeId) {
        saved = await updateWorkflow(activeId, { name: wfName, description: wfDesc, status, nodes, edges })
      } else {
        saved = await createWorkflow({ name: wfName, description: wfDesc, status, nodes, edges })
        setActiveId(saved.id)
      }
      message.success(t('工作流已保存 (v{{v}})', { v: saved.version }))
      await loadWorkflows()
    } catch {
      // 拦截器已提示
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async () => {
    if (!activeId) return
    try {
      await deleteWorkflow(activeId)
      message.success(t('工作流已删除'))
      startNewDraft()
      await loadWorkflows()
    } catch {
      // 拦截器已提示
    }
  }

  const addNode = (nodeType: WorkflowNodeType) => {
    const id = `${nodeType}_${Date.now().toString(36).slice(-4)}`
    const x = 120 + (nodes.length % 4) * 240
    const y = 80 + Math.floor(nodes.length / 4) * 140
    const nextNode: AIWorkflowNode = { id, type: nodeType, label: nodeTypeLabels[nodeType], x, y, config: {} }
    setNodes((prev) => [...prev, nextNode])
    setSelectedNodeId(id)
  }

  const updateSelectedNode = (patch: Partial<AIWorkflowNode>) => {
    if (!selectedNodeId) return
    setNodes((prev) => prev.map((n) => (n.id === selectedNodeId ? { ...n, ...patch } : n)))
  }

  const updateSelectedConfig = (key: string, value: unknown) => {
    if (!selectedNodeId) return
    setNodes((prev) =>
      prev.map((n) => (n.id === selectedNodeId ? { ...n, config: { ...(n.config ?? {}), [key]: value } } : n)),
    )
  }

  const appendTemplateVar = (fieldKey: string, currentValue: string, token: string) => {
    const next = currentValue ? `${currentValue}${currentValue.endsWith(' ') ? '' : ' '}${token}` : token
    updateSelectedConfig(fieldKey, next)
  }

  const removeSelectedNode = () => {
    if (!selectedNodeId) return
    setNodes((prev) => prev.filter((n) => n.id !== selectedNodeId))
    setEdges((prev) => prev.filter((e) => e.source !== selectedNodeId && e.target !== selectedNodeId))
    setSelectedNodeId(null)
  }

  const addEdge = () => {
    if (!edgeSource || !edgeTarget || edgeSource === edgeTarget) return
    const id = `edge_${Date.now().toString(36).slice(-4)}`
    setEdges((prev) => [...prev, { id, source: edgeSource, target: edgeTarget, label: edgeLabel.trim() || undefined }])
    setEdgeLabel('')
  }

  const removeEdge = (edgeId: string) => {
    setEdges((prev) => prev.filter((e) => e.id !== edgeId))
  }

  const handleRunWorkflow = async () => {
    if (!activeId) {
      message.warning(t('请先保存工作流再执行'))
      return
    }
    setRunning(true)
    try {
      const run = await startWorkflowRun(activeId, { text: runInputText })
      setActiveRun(run)
      await loadRuns(activeId)
      if (run.status === 'waiting_hitl') {
        message.info(t('工作流已暂停在人工审批节点，请审批后继续'))
      } else if (run.status === 'succeeded') {
        message.success(t('工作流执行完成'))
      }
    } catch {
      // 拦截器已提示
    } finally {
      setRunning(false)
    }
  }

  const handleResumeHITL = async (approved: boolean) => {
    if (!activeRun) return
    setResuming(true)
    try {
      const updated = await resumeWorkflowRun(activeRun.id, { approved, comment: hitlComment })
      setActiveRun(updated)
      setHitlComment('')
      if (activeId) await loadRuns(activeId)
      message.success(approved ? t('已批准，工作流继续执行完成') : t('已拒绝审批节点'))
    } catch {
      // 拦截器已提示
    } finally {
      setResuming(false)
    }
  }

  const traceStatusByNode = useMemo(() => {
    const map: Record<string, string> = {}
    for (const tr of activeRun?.node_traces ?? []) {
      map[tr.node_id] = tr.status
    }
    return map
  }, [activeRun])

  const nodeLabelById = useMemo(() => {
    const map = new Map<string, string>()
    for (const n of nodes) map.set(n.id, n.label)
    return map
  }, [nodes])

  const upstreamVarOptions = useMemo(() => {
    const opts: Array<{ value: string; label: string }> = [
      { value: '{{last_output}}', label: t('上一步的输出 ({{last_output}})') },
    ]
    for (const n of nodes) {
      if (n.id === selectedNodeId) continue
      opts.push({
        value: `{{${n.id}.output}}`,
        label: t('「{{name}}」的输出', { name: n.label }),
      })
    }
    return opts
  }, [nodes, selectedNodeId, t])

  const rfNodes: Node[] = useMemo(
    () =>
      nodes.map((n) => ({
        id: n.id,
        type: 'workflowDag',
        position: { x: n.x, y: n.y },
        initialWidth: 180,
        initialHeight: 68,
        data: {
          label: n.label,
          nodeType: n.type,
          typeLabel: nodeTypeLabels[n.type] || n.type,
          traceStatus: traceStatusByNode[n.id],
          traceStatusLabel: runStatusLabel(traceStatusByNode[n.id]),
          selected: n.id === selectedNodeId,
        } satisfies WorkflowNodeData,
      })),
    [nodes, nodeTypeLabels, runStatusLabel, selectedNodeId, traceStatusByNode],
  )

  const rfEdges: Edge[] = useMemo(
    () =>
      edges.map((e) => ({
        id: e.id,
        source: e.source,
        target: e.target,
        label: e.label,
        animated: Boolean(activeRun && traceStatusByNode[e.source] === 'succeeded'),
      })),
    [edges, activeRun, traceStatusByNode],
  )

  const selectedNode = useMemo(
    () => nodes.find((n) => n.id === selectedNodeId) ?? null,
    [nodes, selectedNodeId],
  )

  const renderVarPicker = (fieldKey: string, currentValue: string) => (
    <Select
      size="small"
      style={{ width: '100%' }}
      value={null as unknown as string}
      placeholder={t('快捷插入上游输出变量（无需手写公式）')}
      options={upstreamVarOptions}
      onChange={(token) => {
        if (token) appendTemplateVar(fieldKey, currentValue, token)
      }}
    />
  )

  return (
    <Space orientation="vertical" size={14} style={{ width: '100%' }}>
      {/* 顶部控制条 */}
      <Card size="small">
        <Space wrap style={{ width: '100%', justifyContent: 'space-between' }}>
          <Space wrap>
            <Select
              size="small"
              style={{ width: 210 }}
              placeholder={t('选择已有工作流')}
              value={activeId ?? undefined}
              onChange={selectWorkflow}
              options={workflows.map((w) => ({ value: w.id, label: `${w.name} (v${w.version})` }))}
            />
            <Input
              size="small"
              style={{ width: 200 }}
              value={wfName}
              onChange={(e) => setWfName(e.target.value)}
              placeholder={t('工作流名称')}
            />
            {canWrite && (
              <>
                <Dropdown
                  menu={{
                    items: [
                      { key: 'approval_routing', label: t('智能审批分流模板') },
                      { key: 'kb_summary', label: t('知识库检索汇总模板') },
                      { key: 'ops_patrol', label: t('运维巡检与异常审批模板') },
                    ],
                    onClick: ({ key }) => applyTemplateDraft(key as WorkflowTemplateKey),
                  }}
                >
                  <Button size="small" icon={<AppstoreOutlined />}>
                    {t('套用场景模板')}
                  </Button>
                </Dropdown>
                <Button size="small" type="primary" icon={<SaveOutlined />} loading={saving} onClick={() => void handleSave('published')}>
                  {t('保存并发布')}
                </Button>
                {activeId && (
                  <Popconfirm title={t('删除该工作流？')} onConfirm={() => void handleDelete()}>
                    <Button size="small" danger icon={<DeleteOutlined />} />
                  </Popconfirm>
                )}
              </>
            )}
          </Space>

          {canWrite && (
            <Space size={6} wrap>
              {(['agent', 'tool', 'condition', 'hitl', 'subflow', 'end'] as WorkflowNodeType[]).map((nt) => (
                <Button key={nt} size="small" icon={<PlusOutlined />} onClick={() => addNode(nt)}>
                  {nodeTypeLabels[nt]}
                </Button>
              ))}
            </Space>
          )}
        </Space>
      </Card>

      <Row gutter={[14, 14]}>
        {/* 左侧可视化画布（复用 GraphCanvas） */}
        <Col xs={24} xl={16}>
          <GraphCanvas
            nodes={rfNodes}
            edges={rfEdges}
            nodeTypes={WORKFLOW_NODE_TYPES}
            loading={loading}
            height={520}
            fitViewKey={`${activeId ?? 'draft'}-${nodes.length}`}
            exportFileName={wfName || 'ai-workflow'}
            onNodeClick={(_, node) => setSelectedNodeId(node.id)}
            toolbarLeft={
              <Space size={6}>
                <Tag color="blue">{t('节点')} {nodes.length}</Tag>
                <Tag color="cyan">{t('连线')} {edges.length}</Tag>
                {activeRun && (
                  <Tag
                    color={
                      activeRun.status === 'succeeded'
                        ? 'success'
                        : activeRun.status === 'waiting_hitl'
                          ? 'warning'
                          : activeRun.status === 'failed'
                            ? 'error'
                            : 'processing'
                    }
                  >
                    #{activeRun.id} · {runStatusLabel(activeRun.status)}
                  </Tag>
                )}
              </Space>
            }
          />
        </Col>

        {/* 右侧属性检查器 & 运行控制台 */}
        <Col xs={24} xl={8}>
          <Space orientation="vertical" size={12} style={{ width: '100%' }}>
            <Card size="small" title={t('节点配置与连线')}>
              {selectedNode ? (
                <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                  <Space style={{ width: '100%', justifyContent: 'space-between' }}>
                    <Tag color={NODE_COLORS[selectedNode.type]}>{nodeTypeLabels[selectedNode.type]}</Tag>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {selectedNode.id}
                    </Typography.Text>
                    {canWrite && selectedNode.type !== 'start' && (
                      <Button size="small" danger type="text" icon={<DeleteOutlined />} onClick={removeSelectedNode} />
                    )}
                  </Space>
                  <Input
                    size="small"
                    value={selectedNode.label}
                    onChange={(e) => updateSelectedNode({ label: e.target.value })}
                    placeholder={t('节点标题')}
                  />
                  {selectedNode.type === 'agent' && (
                    <>
                      <Select
                        size="small"
                        allowClear
                        style={{ width: '100%' }}
                        placeholder={t('绑定智能体（留空则直接调用默认模型）')}
                        value={Number(selectedNode.config?.agent_id) || undefined}
                        onChange={(v) => updateSelectedConfig('agent_id', v)}
                        options={agents.map((a) => ({ value: a.id, label: a.name }))}
                      />
                      {renderVarPicker('input_template', String(selectedNode.config?.input_template ?? ''))}
                      <Input.TextArea
                        rows={2}
                        value={String(selectedNode.config?.input_template ?? '{{last_output}}')}
                        onChange={(e) => updateSelectedConfig('input_template', e.target.value)}
                        placeholder={t('传给 AI 的内容，可点上方插入上游输出')}
                      />
                    </>
                  )}
                  {selectedNode.type === 'tool' && (
                    <>
                      <Select
                        size="small"
                        style={{ width: '100%' }}
                        placeholder={t('选择工具')}
                        value={String(selectedNode.config?.tool_name ?? '') || undefined}
                        onChange={(v) => updateSelectedConfig('tool_name', v)}
                        options={tools.map((tl) => ({ value: tl.name, label: `${tl.name} · ${tl.description}` }))}
                      />
                      <Input.TextArea
                        rows={2}
                        value={
                          typeof selectedNode.config?.arguments === 'string'
                            ? selectedNode.config.arguments
                            : JSON.stringify(selectedNode.config?.arguments ?? {})
                        }
                        onChange={(e) => updateSelectedConfig('arguments', e.target.value)}
                        placeholder='{"query": "{{start_1.output}}"}'
                      />
                    </>
                  )}
                  {selectedNode.type === 'condition' && (
                    <Space orientation="vertical" size={6} style={{ width: '100%' }}>
                      {renderVarPicker('left', String(selectedNode.config?.left ?? ''))}
                      <Input
                        size="small"
                        value={String(selectedNode.config?.left ?? '{{last_output}}')}
                        onChange={(e) => updateSelectedConfig('left', e.target.value)}
                        placeholder={t('待判断内容，默认取上一步输出')}
                      />
                      <Select
                        size="small"
                        style={{ width: '100%' }}
                        value={String(selectedNode.config?.operator ?? 'contains')}
                        onChange={(v) => updateSelectedConfig('operator', v)}
                        options={[
                          { value: 'contains', label: t('包含关键词') },
                          { value: 'eq', label: t('完全等于 (==)') },
                          { value: 'neq', label: t('不等于 (!=)') },
                          { value: 'gt', label: t('数值大于 (>)') },
                          { value: 'lt', label: t('数值小于 (<)') },
                          { value: 'exists', label: t('内容非空') },
                        ]}
                      />
                      <Input
                        size="small"
                        value={String(selectedNode.config?.right ?? '')}
                        onChange={(e) => updateSelectedConfig('right', e.target.value)}
                        placeholder={t('匹配目标值（如：审批 / error）')}
                      />
                    </Space>
                  )}
                  {selectedNode.type === 'hitl' && (
                    <>
                      {renderVarPicker('prompt', String(selectedNode.config?.prompt ?? ''))}
                      <Input.TextArea
                        rows={2}
                        value={String(selectedNode.config?.prompt ?? '')}
                        onChange={(e) => updateSelectedConfig('prompt', e.target.value)}
                        placeholder={t('展示给审批人的提示内容')}
                      />
                    </>
                  )}
                  {selectedNode.type === 'subflow' && (
                    <Select
                      size="small"
                      style={{ width: '100%' }}
                      placeholder={t('选择子工作流')}
                      value={Number(selectedNode.config?.subflow_id) || undefined}
                      onChange={(v) => updateSelectedConfig('subflow_id', v)}
                      options={workflows.filter((w) => w.id !== activeId).map((w) => ({ value: w.id, label: w.name }))}
                    />
                  )}
                  {selectedNode.type === 'end' && (
                    <>
                      {renderVarPicker('output_template', String(selectedNode.config?.output_template ?? ''))}
                      <Input
                        size="small"
                        value={String(selectedNode.config?.output_template ?? '{{last_output}}')}
                        onChange={(e) => updateSelectedConfig('output_template', e.target.value)}
                        placeholder="{{last_output}}"
                      />
                    </>
                  )}
                </Space>
              ) : (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {t('点击左侧画布中的任意节点即可修改配置')}
                </Typography.Text>
              )}

              {canWrite && (
                <>
                  <Divider style={{ margin: '10px 0' }} />
                  <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                    <Space wrap size={6}>
                      <Select
                        size="small"
                        style={{ width: 105 }}
                        placeholder={t('起点')}
                        value={edgeSource}
                        onChange={setEdgeSource}
                        options={nodes.map((n) => ({ value: n.id, label: n.label }))}
                      />
                      <Select
                        size="small"
                        style={{ width: 105 }}
                        placeholder={t('终点')}
                        value={edgeTarget}
                        onChange={setEdgeTarget}
                        options={nodes.map((n) => ({ value: n.id, label: n.label }))}
                      />
                      <Input
                        size="small"
                        style={{ width: 88 }}
                        value={edgeLabel}
                        onChange={(e) => setEdgeLabel(e.target.value)}
                        placeholder="true/false"
                      />
                      <Button size="small" onClick={addEdge}>{t('连线')}</Button>
                    </Space>
                    {edges.length > 0 && (
                      <Space size={[4, 4]} wrap>
                        {edges.map((e) => (
                          <Tag
                            key={e.id}
                            closable
                            onClose={() => removeEdge(e.id)}
                            style={{ margin: 0, fontSize: 11.5 }}
                          >
                            {nodeLabelById.get(e.source) || e.source} → {nodeLabelById.get(e.target) || e.target}
                            {e.label ? ` (${e.label})` : ''}
                          </Tag>
                        ))}
                      </Space>
                    )}
                  </Space>
                </>
              )}
            </Card>

            <Card size="small" title={t('运行测试与人工审批')}>
              <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                {!activeId && (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {t('提示：先点击上方「保存并发布」后即可测试运行。')}
                  </Typography.Text>
                )}
                <Input.TextArea
                  rows={2}
                  value={runInputText}
                  onChange={(e) => setRunInputText(e.target.value)}
                  placeholder={t('输入一段测试文本，立即试跑整条流程…')}
                />
                <Button
                  type="primary"
                  block
                  icon={<PlayCircleOutlined />}
                  loading={running}
                  disabled={!canRun || !activeId}
                  onClick={() => void handleRunWorkflow()}
                >
                  {t('运行工作流')}
                </Button>

                {activeRun?.status === 'waiting_hitl' && canApprove && (
                  <Alert
                    type="warning"
                    showIcon
                    title={t('暂停在「{{node}}」等待人工确认', { node: nodeLabelById.get(activeRun.current_node_id || '') || activeRun.current_node_id })}
                    description={
                      <Space orientation="vertical" size={8} style={{ width: '100%', marginTop: 6 }}>
                        <Input
                          size="small"
                          value={hitlComment}
                          onChange={(e) => setHitlComment(e.target.value)}
                          placeholder={t('审批意见（可选）')}
                        />
                        <Space>
                          <Button
                            size="small"
                            type="primary"
                            icon={<CheckOutlined />}
                            loading={resuming}
                            onClick={() => void handleResumeHITL(true)}
                          >
                            {t('批准并继续')}
                          </Button>
                          <Button
                            size="small"
                            danger
                            icon={<CloseOutlined />}
                            loading={resuming}
                            onClick={() => void handleResumeHITL(false)}
                          >
                            {t('拒绝')}
                          </Button>
                        </Space>
                      </Space>
                    }
                  />
                )}

                {activeRun && activeRun.status !== 'waiting_hitl' && (
                  <Alert
                    type={activeRun.status === 'succeeded' ? 'success' : 'error'}
                    showIcon
                    title={`#${activeRun.id} · ${runStatusLabel(activeRun.status)}`}
                    description={
                      <div style={{ whiteSpace: 'pre-wrap', maxHeight: 140, overflow: 'auto', fontSize: 12 }}>
                        {activeRun.output || activeRun.error_msg || '—'}
                      </div>
                    }
                  />
                )}

                {recentRuns.length > 0 && (
                  <Space size={[4, 4]} wrap>
                    {recentRuns.slice(0, 6).map((r) => (
                      <Tag
                        key={r.id}
                        color={r.id === activeRun?.id ? 'blue' : 'default'}
                        style={{ cursor: 'pointer', margin: 0 }}
                        onClick={() => setActiveRun(r)}
                      >
                        #{r.id} {runStatusLabel(r.status)}
                      </Tag>
                    ))}
                  </Space>
                )}
              </Space>
            </Card>
          </Space>
        </Col>
      </Row>
    </Space>
  )
}
