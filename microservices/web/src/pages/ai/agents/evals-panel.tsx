import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Button,
  Drawer,
  Form,
  Input,
  Modal,
  Popconfirm,
  Progress,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd'
import {
  CheckCircleOutlined,
  CloseCircleOutlined,
  DeleteOutlined,
  EyeOutlined,
  MinusCircleOutlined,
  PlayCircleOutlined,
  PlusOutlined,
  ReloadOutlined,
} from '@ant-design/icons'
import { message } from '@/utils/feedback'
import {
  createAgentEvalSuite,
  deleteAgentEvalSuite,
  getAgentEvalRun,
  listAgentEvalRuns,
  listAgentEvalSuites,
  runAgentEvalSuite,
  type AgentDefinition,
  type AgentEvalCaseResult,
  type AgentEvalRun,
  type AgentEvalSuite,
} from '@/api/ai/agent'
import GlassEmpty from '@/components/common/GlassEmpty'
import { formatDateTime } from '@/utils/format'

const { Text } = Typography

interface AgentEvalsPanelProps {
  agents: AgentDefinition[]
  canWrite: boolean
  canRun: boolean
  onSelectRun: (runId: number) => void
}

export default function AgentEvalsPanel({
  agents,
  canWrite,
  canRun,
  onSelectRun,
}: AgentEvalsPanelProps) {
  const { t } = useTranslation()
  const [suites, setSuites] = useState<AgentEvalSuite[]>([])
  const [runs, setRuns] = useState<AgentEvalRun[]>([])
  const [loading, setLoading] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [runningSuiteId, setRunningSuiteId] = useState<number | null>(null)
  const [reportRun, setReportRun] = useState<AgentEvalRun | null>(null)
  const [form] = Form.useForm()

  const agentMap = useMemo(() => {
    const m = new Map<number, AgentDefinition>()
    for (const a of agents) m.set(a.id, a)
    return m
  }, [agents])

  const suiteMap = useMemo(() => {
    const m = new Map<number, AgentEvalSuite>()
    for (const s of suites) m.set(s.id, s)
    return m
  }, [suites])

  const reqIdRef = useRef(0)

  const load = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const [sRes, rRes] = await Promise.all([listAgentEvalSuites(), listAgentEvalRuns()])
      if (reqId !== reqIdRef.current) return
      setSuites(sRes.list ?? [])
      setRuns(rRes.list ?? [])
    } catch {
      // handled
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void load()
    })
    return () => {
      alive = false
      reqIdRef.current += 1
    }
  }, [load])

  const handleCreateSuite = async () => {
    const v = await form.validateFields().catch(() => null)
    if (!v) return
    setSaving(true)
    try {
      const cases = (v.cases || []).map((c: Record<string, unknown>, idx: number) => ({
        id: `case-${idx + 1}`,
        name: String(c.name || ''),
        input: String(c.input || ''),
        expected_keywords: (c.expected_keywords as string[]) || [],
        forbidden_keywords: (c.forbidden_keywords as string[]) || [],
        expected_tools: (c.expected_tools as string[]) || [],
      }))
      await createAgentEvalSuite({
        agent_id: v.agent_id,
        name: v.name,
        description: v.description || '',
        cases,
      })
      message.success(t('评测集已创建'))
      setCreateOpen(false)
      form.resetFields()
      void load()
    } catch {
      // handled
    } finally {
      setSaving(false)
    }
  }

  const handleRunSuite = async (suite: AgentEvalSuite) => {
    setRunningSuiteId(suite.id)
    try {
      const evalRun = await runAgentEvalSuite(suite.id)
      message.success(t('已发起回归评测 #{{id}}（共 {{n}} 条用例）', { id: evalRun.id, n: evalRun.total_cases }))
      void load()
    } catch {
      // handled
    } finally {
      setRunningSuiteId(null)
    }
  }

  const handleDeleteSuite = async (id: number) => {
    try {
      await deleteAgentEvalSuite(id)
      message.success(t('评测集已删除'))
      void load()
    } catch {
      // handled
    }
  }

  const openReport = async (id: number) => {
    try {
      const det = await getAgentEvalRun(id)
      setReportRun(det)
    } catch {
      // handled
    }
  }

  return (
    <Space orientation="vertical" size={18} style={{ width: '100%' }}>
      <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
        <Text type="secondary">
          {t('为 Agent 构建回归评测集，一键批量执行并自动校验必含关键词、禁用词与工具调用断言。')}
        </Text>
        <Space>
          <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void load()}>
            {t('刷新')}
          </Button>
          {canWrite && (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                form.resetFields()
                form.setFieldsValue({
                  cases: [{ name: '', input: '', expected_keywords: [], forbidden_keywords: [], expected_tools: [] }],
                })
                setCreateOpen(true)
              }}
            >
              {t('新建评测集')}
            </Button>
          )}
        </Space>
      </Space>

      <Table<AgentEvalSuite>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={suites}
        pagination={false}
        locale={{ emptyText: <GlassEmpty text={t('暂无评测集，点击右上角新建测试用例集')} compact /> }}
        scroll={{ x: 760 }}
        columns={[
          { title: t('评测集名称'), dataIndex: 'name', width: 180 },
          {
            title: t('目标 Agent'),
            dataIndex: 'agent_id',
            width: 150,
            render: (id: number) => agentMap.get(id)?.name || `Agent #${id}`,
          },
          {
            title: t('用例数'),
            width: 90,
            render: (_, r) => <Tag color="blue" variant="filled">{r.cases?.length ?? 0}</Tag>,
          },
          { title: t('描述'), dataIndex: 'description', ellipsis: true },
          {
            title: t('操作'),
            width: 160,
            fixed: 'right' as const,
            render: (_, r) => (
              <Space size={4}>
                {canRun && (
                  <Button
                    size="small"
                    type="primary"
                    ghost
                    icon={<PlayCircleOutlined />}
                    loading={runningSuiteId === r.id}
                    onClick={() => void handleRunSuite(r)}
                  >
                    {t('运行回归')}
                  </Button>
                )}
                {canWrite && (
                  <Popconfirm title={t('确认删除该评测集？')} onConfirm={() => void handleDeleteSuite(r.id)}>
                    <Button size="small" danger type="text" icon={<DeleteOutlined />} />
                  </Popconfirm>
                )}
              </Space>
            ),
          },
        ]}
      />

      <div>
        <Text strong style={{ display: 'block', marginBottom: 8 }}>{t('回归评测记录')}</Text>
        <Table<AgentEvalRun>
          rowKey="id"
          size="small"
          loading={loading}
          dataSource={runs}
          pagination={false}
          locale={{ emptyText: <GlassEmpty text={t('暂无回归评测记录')} compact /> }}
          scroll={{ x: 860 }}
          columns={[
            { title: 'ID', dataIndex: 'id', width: 70, render: (id: number) => `#${id}` },
            {
              title: t('评测集'),
              dataIndex: 'suite_id',
              width: 160,
              render: (sid: number) => suiteMap.get(sid)?.name || `Suite #${sid}`,
            },
            {
              title: t('状态'),
              dataIndex: 'status',
              width: 95,
              render: (st: string) => (
                <Tag color={st === 'completed' ? 'green' : st === 'failed' ? 'red' : 'processing'} variant="filled">
                  {st === 'completed' ? t('已完成') : st === 'failed' ? t('失败') : t('评测中')}
                </Tag>
              ),
            },
            {
              title: t('通过率'),
              width: 170,
              render: (_, r) => (
                <Space size={8}>
                  <Progress
                    size="small"
                    percent={Math.round((r.pass_rate || 0) * 100)}
                    status={r.pass_rate >= 0.8 ? 'success' : r.pass_rate >= 0.5 ? 'normal' : 'exception'}
                    style={{ width: 90, marginBottom: 0 }}
                  />
                  <Text style={{ fontSize: 12 }}>
                    {r.passed_cases}/{r.total_cases}
                  </Text>
                </Space>
              ),
            },
            {
              title: t('平均耗时'),
              dataIndex: 'avg_latency_ms',
              width: 95,
              render: (ms: number) => (ms > 0 ? `${ms}ms` : '—'),
            },
            { title: t('总 Tokens'), dataIndex: 'total_tokens', width: 95 },
            { title: t('开始时间'), dataIndex: 'started_at', width: 155, render: formatDateTime },
            {
              title: t('报告'),
              width: 90,
              fixed: 'right' as const,
              render: (_, r) => (
                <Button size="small" type="link" icon={<EyeOutlined />} onClick={() => void openReport(r.id)}>
                  {t('详情')}
                </Button>
              ),
            },
          ]}
        />
      </div>

      <Modal
        title={t('新建 Agent 评测集')}
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => void handleCreateSuite()}
        confirmLoading={saving}
        destroyOnHidden
        width="min(760px, calc(100vw - 32px))"
      >
        <Form form={form} layout="vertical" style={{ marginTop: 12 }}>
          <Space wrap style={{ width: '100%' }}>
            <Form.Item name="agent_id" label={t('目标 Agent')} rules={[{ required: true, message: t('请选择 Agent') }]}>
              <Select
                style={{ width: 220 }}
                placeholder={t('选择 Agent')}
                options={agents.map((a) => ({ value: a.id, label: `${a.name} (${a.agent_key})` }))}
              />
            </Form.Item>
            <Form.Item name="name" label={t('评测集名称')} rules={[{ required: true, message: t('请填写名称') }]}>
              <Input placeholder={t('如：客服核心场景回归集')} style={{ width: 240 }} />
            </Form.Item>
          </Space>
          <Form.Item name="description" label={t('说明')}>
            <Input placeholder={t('适用版本或评测目标说明（可选）')} />
          </Form.Item>

          <Form.List name="cases">
            {(fields, { add, remove }) => (
              <Space orientation="vertical" size={10} style={{ width: '100%' }}>
                {fields.map(({ key, name, ...restField }, idx) => (
                  <div
                    key={key}
                    style={{
                      padding: 12,
                      borderRadius: 10,
                      border: '1px solid var(--border-subtle, rgba(148, 163, 184, 0.22))',
                    }}
                  >
                    <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 6 }}>
                      <Text strong>{t('用例 #{{n}}', { n: idx + 1 })}</Text>
                      {fields.length > 1 && (
                        <Button size="small" type="text" danger icon={<MinusCircleOutlined />} onClick={() => remove(name)} />
                      )}
                    </Space>
                    <Form.Item {...restField} name={[name, 'name']} label={t('用例标题')} style={{ marginBottom: 8 }}>
                      <Input placeholder={t('如：退款政策查询')} />
                    </Form.Item>
                    <Form.Item
                      {...restField}
                      name={[name, 'input']}
                      label={t('测试提问 Input')}
                      rules={[{ required: true, message: t('请填写测试输入') }]}
                      style={{ marginBottom: 8 }}
                    >
                      <Input.TextArea rows={2} placeholder={t('输入发给 Agent 的用户提示词')} />
                    </Form.Item>
                    <Space wrap style={{ width: '100%' }}>
                      <Form.Item {...restField} name={[name, 'expected_keywords']} label={t('期望包含关键词')} style={{ marginBottom: 0 }}>
                        <Select mode="tags" placeholder={t('回车添加')} style={{ width: 210 }} />
                      </Form.Item>
                      <Form.Item {...restField} name={[name, 'forbidden_keywords']} label={t('禁止出现词')} style={{ marginBottom: 0 }}>
                        <Select mode="tags" placeholder={t('回车添加')} style={{ width: 190 }} />
                      </Form.Item>
                      <Form.Item {...restField} name={[name, 'expected_tools']} label={t('期望调用工具')} style={{ marginBottom: 0 }}>
                        <Select mode="tags" placeholder="kb_search" style={{ width: 180 }} />
                      </Form.Item>
                    </Space>
                  </div>
                ))}
                <Button type="dashed" block icon={<PlusOutlined />} onClick={() => add({ name: '', input: '' })}>
                  {t('添加测试用例')}
                </Button>
              </Space>
            )}
          </Form.List>
        </Form>
      </Modal>

      <Drawer
        title={reportRun ? t('回归评测报告 #{{id}}', { id: reportRun.id }) : t('回归评测报告')}
        open={!!reportRun}
        onClose={() => setReportRun(null)}
        size="min(860px, 100vw)"
        destroyOnHidden
      >
        {reportRun && (
          <Space orientation="vertical" size={14} style={{ width: '100%' }}>
            <Space wrap>
              <Tag color="blue" variant="filled">
                {t('通过 {{a}} / {{b}} ({{p}}%)', {
                  a: reportRun.passed_cases,
                  b: reportRun.total_cases,
                  p: Math.round((reportRun.pass_rate || 0) * 100),
                })}
              </Tag>
              <Tag color="cyan" variant="filled">{t('平均耗时')} {reportRun.avg_latency_ms}ms</Tag>
              <Tag color="purple" variant="filled">{t('总 Tokens')} {reportRun.total_tokens}</Tag>
            </Space>
            <Table<AgentEvalCaseResult>
              rowKey="case_id"
              size="small"
              pagination={false}
              dataSource={reportRun.results ?? []}
              scroll={{ x: 760 }}
              columns={[
                {
                  title: t('结果'),
                  width: 80,
                  render: (_, r) =>
                    r.passed ? (
                      <Tag color="success" icon={<CheckCircleOutlined />}>{r.score}</Tag>
                    ) : (
                      <Tag color="error" icon={<CloseCircleOutlined />}>{r.score}</Tag>
                    ),
                },
                {
                  title: t('用例 / 输入'),
                  width: 210,
                  render: (_, r) => (
                    <Space orientation="vertical" size={2}>
                      {r.case_name && <Text strong>{r.case_name}</Text>}
                      <Text type="secondary" style={{ fontSize: 12 }}>{r.input}</Text>
                    </Space>
                  ),
                },
                {
                  title: t('实际输出与断言'),
                  render: (_, r) => (
                    <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                      <Text style={{ fontSize: 12.5 }}>{r.output || r.error || '—'}</Text>
                      <Space size={4} wrap>
                        {(r.matched_keywords || []).map((k) => <Tag key={`ok-${k}`} color="green">✓ {k}</Tag>)}
                        {(r.missing_keywords || []).map((k) => <Tag key={`miss-${k}`} color="red">✗ {k}</Tag>)}
                        {(r.hit_forbidden || []).map((k) => <Tag key={`forb-${k}`} color="volcano">! {k}</Tag>)}
                        {(r.used_tools || []).map((tl) => <Tag key={`tl-${tl}`} color="blue">{tl}</Tag>)}
                      </Space>
                    </Space>
                  ),
                },
                {
                  title: t('耗时 / Trace'),
                  width: 110,
                  render: (_, r) => (
                    <Space orientation="vertical" size={2}>
                      <Text type="secondary" style={{ fontSize: 12 }}>{r.latency_ms}ms</Text>
                      {r.run_id ? (
                        <Button size="small" type="link" style={{ padding: 0 }} onClick={() => onSelectRun(r.run_id!)}>
                          Run #{r.run_id}
                        </Button>
                      ) : null}
                    </Space>
                  ),
                },
              ]}
            />
          </Space>
        )}
      </Drawer>
    </Space>
  )
}
