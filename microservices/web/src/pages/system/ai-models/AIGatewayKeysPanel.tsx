import React, { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert, Button, Form, Input, InputNumber, Modal, Popconfirm, Select, Space, Table, Tag, Typography,
} from 'antd'
import { CopyOutlined, DeleteOutlined, KeyOutlined, PlusOutlined, StopOutlined } from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import { message } from '@/utils/feedback'
import GlassEmpty from '@/components/common/GlassEmpty'
import TableToolbar from '@/components/common/TableToolbar'
import { formatDateTime } from '@/utils/format'
import type { AIModel } from '@/api/ai/model'
import {
  createAIGatewayKey,
  deleteAIGatewayKey,
  listAIGatewayKeys,
  revokeAIGatewayKey,
  type AIGatewayKey,
} from '@/api/ai/gateway'

interface Props {
  models: AIModel[]
}

const AIGatewayKeysPanel: React.FC<Props> = ({ models }) => {
  const { t } = useTranslation()
  const [loading, setLoading] = useState(false)
  const [keys, setKeys] = useState<AIGatewayKey[]>([])
  const [createOpen, setCreateOpen] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [createdSecret, setCreatedSecret] = useState<string | null>(null)
  const [form] = Form.useForm()

  const reqIdRef = useRef(0)

  const load = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await listAIGatewayKeys()
      if (reqId === reqIdRef.current) setKeys(res.list || [])
    } catch {
      if (reqId === reqIdRef.current) message.error(t('加载 Gateway 密钥失败'))
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [t])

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

  const handleCreate = async () => {
    const values = await form.validateFields().catch(() => null)
    if (!values) return
    setSubmitting(true)
    try {
      const scopes = Array.isArray(values.scopes) ? values.scopes.join(',') : values.scopes
      const res = await createAIGatewayKey({
        name: values.name,
        scopes,
        allowed_models: values.allowed_models || [],
        rpm_limit: values.rpm_limit ?? 60,
        tpm_limit: values.tpm_limit ?? 0,
        monthly_budget: values.monthly_budget ?? 0,
        webhook_url: values.webhook_url || undefined,
        webhook_secret: values.webhook_secret || undefined,
      })
      setCreateOpen(false)
      form.resetFields()
      setCreatedSecret(res.plaintext_key)
      message.success(t('创建成功'))
      void load()
    } catch (err) {
      message.error(err instanceof Error ? err.message : t('创建失败'))
    } finally {
      setSubmitting(false)
    }
  }

  const handleRevoke = async (id: number) => {
    try {
      await revokeAIGatewayKey(id)
      message.success(t('已吊销'))
      void load()
    } catch {
      message.error(t('吊销失败'))
    }
  }

  const handleDelete = async (id: number) => {
    try {
      await deleteAIGatewayKey(id)
      message.success(t('删除成功'))
      void load()
    } catch {
      message.error(t('删除失败'))
    }
  }

  const copyText = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text)
      message.success(t('已复制到剪贴板'))
    } catch {
      message.error(t('复制失败'))
    }
  }

  const baseUrl = `${window.location.origin}/v1`

  const columns: ColumnsType<AIGatewayKey> = [
    {
      title: t('名称'),
      dataIndex: 'name',
      width: 160,
      render: (v: string, r) => (
        <div>
          <div style={{ fontWeight: 500 }}>{v}</div>
          <div className="cell-mono" style={{ fontSize: 12, color: 'var(--text-tertiary)' }}>{r.key_prefix}</div>
        </div>
      ),
    },
    {
      title: t('作用域'),
      dataIndex: 'scopes',
      width: 200,
      render: (v: string) => (
        <Space size={4} wrap>
          {(v || '').split(',').filter(Boolean).map((s) => (
            <Tag key={s} color="blue" style={{ margin: 0 }}>{s}</Tag>
          ))}
        </Space>
      ),
    },
    {
      title: t('模型白名单'),
      dataIndex: 'allowed_models',
      width: 160,
      render: (list: string[]) => (
        list?.length ? (
          <Space size={4} wrap>{list.map((m) => <Tag key={m} style={{ margin: 0 }}>{m}</Tag>)}</Space>
        ) : <Tag color="default">{t('全部启用模型')}</Tag>
      ),
    },
    {
      title: t('限流 (RPM / TPM)'),
      width: 140,
      render: (_, r) => (
        <span className="cell-mono" style={{ fontSize: 12 }}>
          {r.rpm_limit || '∞'} / {r.tpm_limit || '∞'}
        </span>
      ),
    },
    {
      title: t('月度预算'),
      width: 140,
      render: (_, r) => (
        <span className="cell-mono" style={{ fontSize: 12 }}>
          ¥{(r.spent_this_month || 0).toFixed(4)} / {r.monthly_budget > 0 ? `¥${r.monthly_budget.toFixed(2)}` : t('不限')}
        </span>
      ),
    },
    {
      title: t('状态'),
      width: 90,
      render: (_, r) => {
        if (r.revoked_at) return <Tag color="error">{t('已吊销')}</Tag>
        if (r.expires_at && new Date(r.expires_at).getTime() < Date.now()) {
          return <Tag color="warning">{t('已过期')}</Tag>
        }
        return <Tag color="success">{t('有效')}</Tag>
      },
    },
    {
      title: t('最近使用'),
      dataIndex: 'last_used_at',
      width: 160,
      render: (v?: string | null) => (v ? formatDateTime(v) : <span className="cell-muted">—</span>),
    },
    {
      title: t('操作'),
      width: 120,
      fixed: 'right',
      render: (_, r) => (
        <Space size={4}>
          {!r.revoked_at && (
            <Popconfirm title={t('确认吊销该 API Key？吊销后立即失效')} onConfirm={() => void handleRevoke(r.id)}>
              <Button type="link" size="small" icon={<StopOutlined />}>{t('吊销')}</Button>
            </Popconfirm>
          )}
          <Popconfirm title={t('确认删除该 API Key？')} onConfirm={() => void handleDelete(r.id)}>
            <Button type="link" size="small" danger icon={<DeleteOutlined />}>{t('删除')}</Button>
          </Popconfirm>
        </Space>
      ),
    },
  ]

  return (
    <div>
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        title={t('OpenAI 兼容接入端点')}
        description={
          <Space orientation="vertical" size={4} style={{ width: '100%' }}>
            <div>
              <Typography.Text code>{baseUrl}</Typography.Text>
              <Button
                type="link"
                size="small"
                icon={<CopyOutlined />}
                onClick={() => void copyText(baseUrl)}
              >
                {t('复制 Base URL')}
              </Button>
            </div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {t('支持标准 OpenAI SDK / LangChain 调用 /v1/chat/completions、/v1/embeddings、/v1/models 以及 /v1/agents/:id/runs')}
            </Typography.Text>
          </Space>
        }
      />

      <TableToolbar
        title={t('AI Gateway 密钥')}
        total={keys.length}
        extra={
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => {
              form.resetFields()
              form.setFieldsValue({ scopes: ['chat', 'embeddings', 'models', 'agents'], rpm_limit: 60, tpm_limit: 0, monthly_budget: 0 })
              setCreateOpen(true)
            }}
          >
            {t('新建 API Key')}
          </Button>
        }
      />

      <Table
        rowKey="id"
        className="list-table"
        loading={loading}
        dataSource={keys}
        columns={columns}
        scroll={{ x: 'max-content' }}
        pagination={false}
        locale={{ emptyText: <GlassEmpty text={t('暂无外部访问密钥')} compact /> }}
      />

      <Modal
        title={t('新建 AI Gateway API Key')}
        open={createOpen}
        onOk={() => void handleCreate()}
        onCancel={() => setCreateOpen(false)}
        confirmLoading={submitting}
        destroyOnHidden
        width={560}
      >
        <Form form={form} layout="vertical" style={{ marginTop: 16 }}>
          <Form.Item label={t('密钥名称')} name="name" rules={[{ required: true, message: t('请输入密钥名称') }]}>
            <Input placeholder={t('如：ERP 业务线生产环境')} />
          </Form.Item>
          <Form.Item label={t('权限作用域')} name="scopes">
            <Select
              mode="multiple"
              options={[
                { value: 'chat', label: 'chat (/v1/chat/completions)' },
                { value: 'embeddings', label: 'embeddings (/v1/embeddings)' },
                { value: 'models', label: 'models (/v1/models)' },
                { value: 'agents', label: 'agents (/v1/agents/:id/runs)' },
              ]}
            />
          </Form.Item>
          <Form.Item label={t('允许模型白名单')} name="allowed_models" tooltip={t('留空表示允许全部启用模型')}>
            <Select
              mode="multiple"
              allowClear
              placeholder={t('留空不限制')}
              options={models.map((m) => ({ value: m.name, label: `${m.display_name} (${m.name})` }))}
            />
          </Form.Item>
          <Space style={{ width: '100%' }} size={12}>
            <Form.Item label={t('每分钟请求数 (RPM)')} name="rpm_limit" style={{ flex: 1 }}>
              <InputNumber min={0} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item label={t('每分钟 Token 数 (TPM)')} name="tpm_limit" tooltip={t('0 表示不限')} style={{ flex: 1 }}>
              <InputNumber min={0} step={1000} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item label={t('月度预算 (¥)')} name="monthly_budget" tooltip={t('0 表示不限')} style={{ flex: 1 }}>
              <InputNumber min={0} step={10} precision={2} style={{ width: '100%' }} />
            </Form.Item>
          </Space>
          <Form.Item label={t('Agent 完成回调 Webhook')} name="webhook_url" tooltip={t('可选，必须为 HTTPS 公网地址')}>
            <Input placeholder="https://your-app.example.com/webhooks/agent-done" />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={<Space><KeyOutlined />{t('请立即保存你的 API Key')}</Space>}
        open={Boolean(createdSecret)}
        onOk={() => setCreatedSecret(null)}
        onCancel={() => setCreatedSecret(null)}
        cancelButtonProps={{ style: { display: 'none' } }}
        okText={t('我已保存')}
      >
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          title={t('此密钥仅在创建时展示一次，关闭后无法再次查看明文')}
        />
        <Input.TextArea
          readOnly
          autoSize={{ minRows: 2, maxRows: 4 }}
          value={createdSecret || ''}
          className="cell-mono"
        />
        <div style={{ marginTop: 12 }}>
          <Button
            type="primary"
            icon={<CopyOutlined />}
            onClick={() => createdSecret && void copyText(createdSecret)}
          >
            {t('复制密钥')}
          </Button>
        </div>
      </Modal>
    </div>
  )
}

export default AIGatewayKeysPanel
