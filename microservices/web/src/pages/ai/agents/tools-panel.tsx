import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import {
  ApiOutlined,
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
  SyncOutlined,
  ToolOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import {
  createCustomTool,
  createMCPServer,
  deleteCustomTool,
  deleteMCPServer,
  listCustomTools,
  listMCPServers,
  syncMCPServer,
  updateCustomTool,
  updateMCPServer,
  type AICustomTool,
  type AIMCPServer,
} from '@/api/ai/agent'
import GlassEmpty from '@/components/common/GlassEmpty'
import { formatDateTime } from '@/utils/format'
import { message } from '@/utils/feedback'

interface AgentToolsPanelProps {
  canWrite: boolean
  onToolsChanged?: () => void
}

const DEFAULT_INPUT_SCHEMA = JSON.stringify(
  {
    type: 'object',
    properties: {
      query: { type: 'string', description: '查询参数' },
    },
    required: ['query'],
  },
  null,
  2,
)

export default function AgentToolsPanel({ canWrite, onToolsChanged }: AgentToolsPanelProps) {
  const { t } = useTranslation()

  const [mcpServers, setMcpServers] = useState<AIMCPServer[]>([])
  const [mcpLoading, setMcpLoading] = useState(false)
  const [syncingId, setSyncingId] = useState<number | null>(null)
  const [mcpModalOpen, setMcpModalOpen] = useState(false)
  const [editingMcp, setEditingMcp] = useState<AIMCPServer | null>(null)
  const [mcpSaving, setMcpSaving] = useState(false)
  const [mcpForm] = Form.useForm()

  const [customTools, setCustomTools] = useState<AICustomTool[]>([])
  const [customLoading, setCustomLoading] = useState(false)
  const [customModalOpen, setCustomModalOpen] = useState(false)
  const [editingCustom, setEditingCustom] = useState<AICustomTool | null>(null)
  const [customSaving, setCustomSaving] = useState(false)
  const [customForm] = Form.useForm()

  const mcpReqIdRef = useRef(0)
  const customReqIdRef = useRef(0)

  const loadMCP = useCallback(async () => {
    const reqId = ++mcpReqIdRef.current
    setMcpLoading(true)
    try {
      const res = await listMCPServers()
      if (reqId === mcpReqIdRef.current) setMcpServers(res.list ?? [])
    } catch {
      // handled by interceptor
    } finally {
      if (reqId === mcpReqIdRef.current) setMcpLoading(false)
    }
  }, [])

  const loadCustom = useCallback(async () => {
    const reqId = ++customReqIdRef.current
    setCustomLoading(true)
    try {
      const res = await listCustomTools()
      if (reqId === customReqIdRef.current) setCustomTools(res.list ?? [])
    } catch {
      // handled by interceptor
    } finally {
      if (reqId === customReqIdRef.current) setCustomLoading(false)
    }
  }, [])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (!alive) return
      void loadMCP()
      void loadCustom()
    })
    return () => {
      alive = false
      mcpReqIdRef.current += 1
      customReqIdRef.current += 1
    }
  }, [loadMCP, loadCustom])

  const openMCPModal = (record?: AIMCPServer) => {
    setEditingMcp(record ?? null)
    if (record) {
      mcpForm.setFieldsValue({
        name: record.name,
        transport: record.transport || 'streamable_http',
        endpoint: record.endpoint,
        headers_json: record.headers_json || '{}',
        auth_token: '',
        enabled: record.enabled,
      })
    } else {
      mcpForm.resetFields()
      mcpForm.setFieldsValue({
        transport: 'streamable_http',
        headers_json: '{}',
        enabled: true,
      })
    }
    setMcpModalOpen(true)
  }

  const handleSaveMCP = async () => {
    const values = await mcpForm.validateFields().catch(() => null)
    if (!values) return
    setMcpSaving(true)
    try {
      if (editingMcp) {
        await updateMCPServer(editingMcp.id, values)
        message.success(t('MCP Server 已更新'))
      } else {
        await createMCPServer(values)
        message.success(t('MCP Server 已创建，请点击同步发现远程工具'))
      }
      setMcpModalOpen(false)
      void loadMCP()
      onToolsChanged?.()
    } catch {
      // handled
    } finally {
      setMcpSaving(false)
    }
  }

  const handleSyncMCP = async (id: number) => {
    setSyncingId(id)
    try {
      const synced = await syncMCPServer(id)
      message.success(t('同步完成，共发现 {{n}} 个工具', { n: synced.cached_tools?.length ?? 0 }))
      void loadMCP()
      onToolsChanged?.()
    } catch {
      void loadMCP()
    } finally {
      setSyncingId(null)
    }
  }

  const handleDeleteMCP = async (id: number) => {
    try {
      await deleteMCPServer(id)
      message.success(t('MCP Server 已删除'))
      void loadMCP()
      onToolsChanged?.()
    } catch {
      // handled
    }
  }

  const openCustomModal = (record?: AICustomTool) => {
    setEditingCustom(record ?? null)
    if (record) {
      customForm.setFieldsValue({
        name: record.name,
        description: record.description,
        method: record.method || 'POST',
        endpoint: record.endpoint,
        headers_json: record.headers_json || '{}',
        input_schema_text: JSON.stringify(record.input_schema || { type: 'object', properties: {} }, null, 2),
        timeout_sec: record.timeout_sec || 15,
        requires_approval: record.requires_approval,
        enabled: record.enabled,
      })
    } else {
      customForm.resetFields()
      customForm.setFieldsValue({
        method: 'POST',
        headers_json: '{}',
        input_schema_text: DEFAULT_INPUT_SCHEMA,
        timeout_sec: 15,
        requires_approval: true,
        enabled: true,
      })
    }
    setCustomModalOpen(true)
  }

  const handleSaveCustom = async () => {
    const values = await customForm.validateFields().catch(() => null)
    if (!values) return
    let parsedSchema: Record<string, unknown> = { type: 'object', properties: {} }
    try {
      parsedSchema = JSON.parse(values.input_schema_text || '{}')
    } catch {
      message.error(t('Input Schema 必须是合法的 JSON 对象'))
      return
    }
    setCustomSaving(true)
    try {
      const payload = {
        name: values.name,
        description: values.description,
        method: values.method,
        endpoint: values.endpoint,
        headers_json: values.headers_json || '{}',
        input_schema: parsedSchema,
        timeout_sec: values.timeout_sec,
        requires_approval: values.requires_approval,
        enabled: values.enabled,
      }
      if (editingCustom) {
        await updateCustomTool(editingCustom.id, payload)
        message.success(t('自定义工具已更新'))
      } else {
        await createCustomTool(payload)
        message.success(t('自定义工具已创建，发布 Agent 版本时可直接授权'))
      }
      setCustomModalOpen(false)
      void loadCustom()
      onToolsChanged?.()
    } catch {
      // handled
    } finally {
      setCustomSaving(false)
    }
  }

  const handleDeleteCustom = async (id: number) => {
    try {
      await deleteCustomTool(id)
      message.success(t('自定义工具已删除'))
      void loadCustom()
      onToolsChanged?.()
    } catch {
      // handled
    }
  }

  const mcpColumns: ColumnsType<AIMCPServer> = [
    { title: t('名称'), dataIndex: 'name', width: 150 },
    {
      title: t('协议'),
      dataIndex: 'transport',
      width: 130,
      render: (v: string) => <Tag color="geekblue">{v}</Tag>,
    },
    {
      title: 'Endpoint',
      dataIndex: 'endpoint',
      ellipsis: true,
      render: (v: string) => <Typography.Text code>{v}</Typography.Text>,
    },
    {
      title: t('已同步工具'),
      dataIndex: 'cached_tools',
      width: 240,
      render: (items: AIMCPServer['cached_tools'], record) => (
        <Space size={[4, 4]} wrap>
          <Tag color={items?.length ? 'blue' : 'default'}>{t('{{n}} 个', { n: items?.length ?? 0 })}</Tag>
          {items?.slice(0, 3).map((item) => (
            <Tooltip key={item.tool_key} title={item.description || item.name}>
              <Tag>{item.name}</Tag>
            </Tooltip>
          ))}
          {record.last_error && (
            <Tooltip title={record.last_error}>
              <Tag color="error">{t('同步异常')}</Tag>
            </Tooltip>
          )}
        </Space>
      ),
    },
    {
      title: t('状态'),
      dataIndex: 'enabled',
      width: 80,
      render: (v: boolean) => (v ? <Tag color="success">{t('启用')}</Tag> : <Tag>{t('停用')}</Tag>),
    },
    {
      title: t('最近同步'),
      dataIndex: 'last_synced_at',
      width: 155,
      render: (v?: string) => (v ? formatDateTime(v) : '—'),
    },
    {
      title: t('操作'),
      width: 170,
      render: (_, record) => (
        <Space size={4}>
          {canWrite && (
            <>
              <Button
                type="link"
                size="small"
                icon={<SyncOutlined spin={syncingId === record.id} />}
                onClick={() => { void handleSyncMCP(record.id) }}
              >
                {t('同步')}
              </Button>
              <Button type="link" size="small" icon={<EditOutlined />} onClick={() => openMCPModal(record)}>
                {t('编辑')}
              </Button>
              <Popconfirm title={t('删除该 MCP Server？')} onConfirm={() => { void handleDeleteMCP(record.id) }}>
                <Button type="link" size="small" danger icon={<DeleteOutlined />} />
              </Popconfirm>
            </>
          )}
        </Space>
      ),
    },
  ]

  const customColumns: ColumnsType<AICustomTool> = [
    {
      title: t('工具标识'),
      dataIndex: 'name',
      width: 170,
      render: (v: string) => <Typography.Text code>{v}</Typography.Text>,
    },
    { title: t('描述'), dataIndex: 'description', ellipsis: true },
    {
      title: t('方法'),
      dataIndex: 'method',
      width: 80,
      render: (v: string) => <Tag color={v === 'GET' ? 'green' : 'orange'}>{v}</Tag>,
    },
    {
      title: 'Endpoint',
      dataIndex: 'endpoint',
      ellipsis: true,
      render: (v: string) => <Typography.Text type="secondary">{v}</Typography.Text>,
    },
    {
      title: t('审批策略'),
      dataIndex: 'requires_approval',
      width: 110,
      render: (v: boolean) => (v ? <Tag color="gold">{t('需人工审批')}</Tag> : <Tag color="blue">{t('只读直通')}</Tag>),
    },
    {
      title: t('状态'),
      dataIndex: 'enabled',
      width: 80,
      render: (v: boolean) => (v ? <Tag color="success">{t('启用')}</Tag> : <Tag>{t('停用')}</Tag>),
    },
    {
      title: t('操作'),
      width: 120,
      render: (_, record) => (
        <Space size={4}>
          {canWrite && (
            <>
              <Button type="link" size="small" icon={<EditOutlined />} onClick={() => openCustomModal(record)}>
                {t('编辑')}
              </Button>
              <Popconfirm title={t('删除该自定义工具？')} onConfirm={() => { void handleDeleteCustom(record.id) }}>
                <Button type="link" size="small" danger icon={<DeleteOutlined />} />
              </Popconfirm>
            </>
          )}
        </Space>
      ),
    },
  ]

  return (
    <Space direction="vertical" size={16} style={{ width: '100%' }}>
      <Alert
        type="info"
        showIcon
        title={t('安全沙箱：所有外部 MCP 与自定义 HTTP 工具均强制经过 SSRF 出网校验；非 GET 写操作默认必须经过人工审批（HITL）。')}
      />

      <Card
        title={<Space><ApiOutlined /><span>{t('MCP Servers (Model Context Protocol)')}</span></Space>}
        extra={
          canWrite && (
            <Button type="primary" size="small" icon={<PlusOutlined />} onClick={() => openMCPModal()}>
              {t('接入 MCP Server')}
            </Button>
          )
        }
      >
        <Table
          rowKey="id"
          size="small"
          loading={mcpLoading}
          columns={mcpColumns}
          dataSource={mcpServers}
          pagination={false}
          scroll={{ x: 960 }}
          locale={{ emptyText: <GlassEmpty text={t('尚未接入外部 MCP Server')} compact /> }}
        />
      </Card>

      <Card
        title={<Space><ToolOutlined /><span>{t('租户自定义 HTTP / Webhook 工具')}</span></Space>}
        extra={
          canWrite && (
            <Button type="primary" size="small" icon={<PlusOutlined />} onClick={() => openCustomModal()}>
              {t('新建自定义工具')}
            </Button>
          )
        }
      >
        <Table
          rowKey="id"
          size="small"
          loading={customLoading}
          columns={customColumns}
          dataSource={customTools}
          pagination={false}
          scroll={{ x: 960 }}
          locale={{ emptyText: <GlassEmpty text={t('尚未配置自定义 HTTP 工具')} compact /> }}
        />
      </Card>

      {/* MCP Server Modal */}
      <Modal
        title={editingMcp ? t('编辑 MCP Server') : t('接入 MCP Server')}
        open={mcpModalOpen}
        onCancel={() => setMcpModalOpen(false)}
        onOk={() => { void handleSaveMCP() }}
        confirmLoading={mcpSaving}
        destroyOnHidden
        width={600}
      >
        <Form form={mcpForm} layout="vertical" style={{ marginTop: 12 }}>
          <Form.Item name="name" label={t('服务名称')} rules={[{ required: true, message: t('请输入服务名称') }]}>
            <Input placeholder={t('如：github_mcp / linear_mcp')} />
          </Form.Item>
          <Form.Item name="transport" label={t('传输协议')}>
            <Select
              options={[
                { value: 'streamable_http', label: 'Streamable HTTP (JSON / SSE)' },
                { value: 'sse', label: 'HTTP SSE' },
              ]}
            />
          </Form.Item>
          <Form.Item name="endpoint" label="Endpoint URL" rules={[{ required: true, message: t('请输入 MCP Endpoint URL') }]}>
            <Input placeholder="https://mcp.example.com/v1" />
          </Form.Item>
          <Form.Item
            name="auth_token"
            label={t('Bearer Auth Token（加密落库）')}
            tooltip={editingMcp ? t('留空保持原密钥不变') : undefined}
          >
            <Input.Password placeholder={editingMcp ? t('留空不修改') : 'optional-bearer-token'} autoComplete="new-password" />
          </Form.Item>
          <Form.Item name="headers_json" label={t('附加请求头 JSON')}>
            <Input.TextArea rows={2} placeholder='{"X-Workspace": "prod"}' />
          </Form.Item>
          <Form.Item name="enabled" label={t('启用')} valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>

      {/* Custom Tool Modal */}
      <Modal
        title={editingCustom ? t('编辑自定义工具') : t('新建自定义 HTTP 工具')}
        open={customModalOpen}
        onCancel={() => setCustomModalOpen(false)}
        onOk={() => { void handleSaveCustom() }}
        confirmLoading={customSaving}
        destroyOnHidden
        width={640}
      >
        <Form form={customForm} layout="vertical" style={{ marginTop: 12 }}>
          <Space wrap size={12} style={{ width: '100%' }}>
            <Form.Item
              name="name"
              label={t('工具标识')}
              rules={[
                { required: true, message: t('请输入工具标识') },
                { pattern: /^[a-z][a-z0-9_]{1,63}$/, message: t('小写字母开头，仅支持小写字母/数字/下划线') },
              ]}
              style={{ minWidth: 240 }}
            >
              <Input placeholder="crm_customer_lookup" />
            </Form.Item>
            <Form.Item name="method" label={t('HTTP 方法')} style={{ width: 120 }}>
              <Select
                options={['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((m) => ({ value: m, label: m }))}
              />
            </Form.Item>
            <Form.Item name="timeout_sec" label={t('超时（秒）')}>
              <InputNumber min={1} max={60} style={{ width: 100 }} />
            </Form.Item>
          </Space>
          <Form.Item name="description" label={t('工具描述（给大模型阅读）')} rules={[{ required: true, message: t('请输入描述') }]}>
            <Input placeholder={t('说明该工具的用途和返回内容')} />
          </Form.Item>
          <Form.Item name="endpoint" label="Endpoint URL" rules={[{ required: true, message: t('请输入目标 URL') }]}>
            <Input placeholder="https://api.example.com/v1/customers" />
          </Form.Item>
          <Form.Item name="headers_json" label={t('请求头 JSON')}>
            <Input.TextArea rows={2} placeholder='{"Authorization": "Bearer ..."}' />
          </Form.Item>
          <Form.Item name="input_schema_text" label={t('入参 JSON Schema')}>
            <Input.TextArea rows={6} style={{ fontFamily: 'monospace' }} />
          </Form.Item>
          <Space size={24}>
            <Form.Item
              name="requires_approval"
              label={t('需要人工审批（非 GET 请求强制开启）')}
              valuePropName="checked"
            >
              <Switch />
            </Form.Item>
            <Form.Item name="enabled" label={t('启用')} valuePropName="checked">
              <Switch />
            </Form.Item>
          </Space>
        </Form>
      </Modal>
    </Space>
  )
}
