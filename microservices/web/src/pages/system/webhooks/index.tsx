import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Descriptions, Form, Grid, Input, InputNumber, Modal, Select, Space, Table, Tag, Typography } from 'antd'
import { ApiOutlined, DeleteOutlined, EditOutlined, KeyOutlined, PlusOutlined, RedoOutlined, ReloadOutlined, SafetyCertificateOutlined } from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import * as WebhookAPI from '@/api/system/webhook'
import type { WebhookDelivery, WebhookMutation, WebhookSignatureCheckResult, WebhookSubscription } from '@/api/system/webhook'
import EntityDetailDrawer from '@/components/common/EntityDetailDrawer'
import EntityFormModal from '@/components/common/EntityFormModal'
import GlassEmpty from '@/components/common/GlassEmpty'
import ListPageShell from '@/components/common/ListPageShell'
import StatusPill from '@/components/common/StatusPill'
import TableRowActions from '@/components/common/TableRowActions'
import TableToolbar from '@/components/common/TableToolbar'
import { useCrudModal } from '@/hooks/useCrudModal'
import { usePermission } from '@/hooks/usePermission'
import { useTableQuery } from '@/hooks/useTableQuery'
import { message } from '@/utils/feedback'
import { formatDateTime } from '@/utils/format'
import './styles.css'

const ACTION_OPTIONS = [
  { label: '全部审计动作', value: '*' },
  { label: '创建', value: 'create' },
  { label: '更新', value: 'update' },
  { label: '删除', value: 'delete' },
  { label: '导出', value: 'export' },
]

const SAMPLE_WEBHOOK_PAYLOAD = JSON.stringify({
  event_id: 'audit_1_1001',
  type: 'audit.update',
  action: 'update',
  tenant_id: 1,
  actor_type: 'operator',
  actor_id: 'admin',
  target_type: 'user',
  target_id: '42',
  summary: 'updated user role',
}, null, 2)

const deliveryColors: Record<string, string> = { sent: 'green', failed: 'red', retrying: 'orange', pending: 'blue' }

export default function WebhooksPage() {
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const screens = Grid.useBreakpoint()
  const compactActions = !screens.md
  const [params, setParams] = useState({ page: 1, page_size: 10 })
  const modal = useCrudModal<WebhookSubscription>()
  const [form] = Form.useForm<WebhookMutation>()
  const [submitting, setSubmitting] = useState(false)
  const [secret, setSecret] = useState('')
  const [deliverySubscription, setDeliverySubscription] = useState<WebhookSubscription | null>(null)
  const [debuggerOpen, setDebuggerOpen] = useState(false)

  const fetchList = useCallback((p: typeof params) => WebhookAPI.listWebhooks(p), [])
  const onLoadError = useCallback(() => message.error(t('加载 Webhook 订阅失败')), [t])
  const { list, total, loading, reload } = useTableQuery({ params, fetcher: fetchList, onError: onLoadError })

  const openCreate = () => {
    form.resetFields()
    form.setFieldsValue({ status: 1, event_actions: ['*'] })
    modal.openCreate()
  }
  const openEdit = (record: WebhookSubscription) => {
    form.setFieldsValue({ name: record.name, endpoint_url: record.endpoint_url, event_actions: record.event_actions, status: record.status })
    modal.openEdit(record)
  }
  const submit = async () => {
    const values = await form.validateFields().catch(() => null)
    if (!values) return
    setSubmitting(true)
    try {
      if (modal.record) {
        await WebhookAPI.updateWebhook(modal.record.id, values)
        message.success(t('Webhook 订阅已更新'))
      } else {
        const result = await WebhookAPI.createWebhook(values)
        setSecret(result.secret)
        message.success(t('Webhook 订阅已创建'))
      }
      modal.close()
      void reload()
    } catch (error) {
      message.error(error instanceof Error ? error.message : t('保存失败'))
    } finally {
      setSubmitting(false)
    }
  }
  const remove = async (id: number) => {
    try { await WebhookAPI.deleteWebhook(id); message.success(t('Webhook 订阅已删除')); void reload() }
    catch { message.error(t('删除失败')) }
  }
  const resetSecret = async (record: WebhookSubscription) => {
    try { const result = await WebhookAPI.resetWebhookSecret(record.id); setSecret(result.secret); message.success(t('签名密钥已重置')) }
    catch { message.error(t('重置密钥失败')) }
  }

  const columns: ColumnsType<WebhookSubscription> = [
    { title: t('名称'), dataIndex: 'name', width: 136, ellipsis: true, render: (v) => <span className="list-primary-cell">{v}</span> },
    {
      title: t('端点'),
      dataIndex: 'endpoint_url',
      width: 240,
      ellipsis: { showTitle: false },
      render: (v: string) => (
        <Typography.Text copyable={{ text: v }} ellipsis={{ tooltip: v }} className="cell-mono webhook-endpoint" style={{ maxWidth: '100%' }}>
          {v}
        </Typography.Text>
      ),
    },
    { title: t('事件'), dataIndex: 'event_actions', width: 168, responsive: ['md'], render: (actions: string[]) => <Space size={4} wrap>{actions.map((action) => <Tag key={action}>{action === '*' ? t('全部') : action}</Tag>)}</Space> },
    { title: t('状态'), dataIndex: 'status', width: 82, render: (value) => value === 1 ? <StatusPill tone="success" label="启用" /> : <StatusPill tone="muted" label="停用" /> },
    { title: t('连续失败'), dataIndex: 'consecutive_failures', width: 88, responsive: ['lg'], render: (v) => v || 0 },
    { title: t('最近投递'), dataIndex: 'last_delivered_at', width: 164, className: 'cell-time', responsive: ['lg'], render: formatDateTime },
    {
      title: t('操作'),
      width: compactActions ? 48 : 120,
      fixed: 'right',
      align: 'center',
      render: (_, row) => (
        <TableRowActions
          menuOnly={compactActions}
          maxInline={2}
          ariaLabel={t('更多操作：{{name}}', { name: row.name })}
          className="webhook-row-actions"
          actions={[
            {
              key: 'deliveries',
              label: t('查看投递'),
              icon: <ApiOutlined />,
              onClick: () => setDeliverySubscription(row),
            },
            {
              key: 'edit',
              label: t('编辑'),
              icon: <EditOutlined />,
              show: hasPerm('system:webhook:update'),
              onClick: () => openEdit(row),
            },
            {
              key: 'reset-secret',
              label: t('重置密钥'),
              icon: <KeyOutlined />,
              show: hasPerm('system:webhook:reset-secret'),
              confirm: t('旧密钥将立即失效，确认重置？'),
              onClick: () => { void resetSecret(row) },
            },
            {
              key: 'delete',
              label: t('删除'),
              icon: <DeleteOutlined />,
              danger: true,
              show: hasPerm('system:webhook:delete'),
              confirm: t('确认删除该 Webhook 订阅？'),
              onClick: () => { void remove(row.id) },
            },
          ]}
        />
      ),
    },
  ]

  return <>
    <ListPageShell
      className="webhooks-page"
      toolbar={
        <TableToolbar
          title="Webhook 订阅"
          total={total}
          icon={<ApiOutlined />}
          description={t('将审计事件可靠推送到外部 HTTPS 端点，支持 HMAC 签名、重试与自动停投')}
          extra={
            <Space wrap>
              <Button icon={<SafetyCertificateOutlined />} onClick={() => setDebuggerOpen(true)}>
                {t('HMAC 验签调试')}
              </Button>
              <Button icon={<ReloadOutlined />} onClick={() => void reload()}>{t('刷新')}</Button>
              {hasPerm('system:webhook:create') && (
                <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>{t('新建订阅')}</Button>
              )}
            </Space>
          }
        />
      }
    >
      <Alert type="info" showIcon title={t('签名密钥仅在创建或重置后显示一次；请求携带 X-GAK-Event-ID、X-GAK-Timestamp 与 X-GAK-Signature。')} />
      <Table rowKey="id" className="list-table webhook-table" tableLayout="fixed" loading={loading} columns={columns} dataSource={list} scroll={{ x: 998 }} locale={{ emptyText: <GlassEmpty text="暂无 Webhook 订阅" compact /> }} pagination={{ total, current: params.page, pageSize: params.page_size, showSizeChanger: true, showTotal: (n) => t('共 {{n}} 条', { n }), onChange: (page, page_size) => setParams({ page, page_size }) }} />
    </ListPageShell>

    <EntityFormModal title={modal.record ? t('编辑 Webhook 订阅') : t('新建 Webhook 订阅')} open={modal.open} form={form} onClose={modal.close} onSubmit={submit} submitting={submitting} width={640}>
      <Form.Item name="name" label={t('名称')} rules={[{ required: true, message: t('必填') }]}><Input maxLength={128} /></Form.Item>
      <Form.Item name="endpoint_url" label={t('HTTPS 端点')} rules={[{ required: true, message: t('必填') }, { type: 'url', message: t('请输入有效 URL') }]} extra={t('生产环境仅允许公网 HTTPS；不跟随重定向。')}><Input placeholder="https://example.com/webhooks/audit" maxLength={2048} /></Form.Item>
      <Form.Item name="event_actions" label={t('审计动作')} rules={[{ required: true, message: t('至少选择一项') }]}><Select mode="tags" options={ACTION_OPTIONS.map((o) => ({ ...o, label: t(o.label) }))} tokenSeparators={[',']} maxCount={50} /></Form.Item>
      <Form.Item name="status" label={t('状态')}><Select options={[{ label: t('启用'), value: 1 }, { label: t('停用'), value: 0 }]} /></Form.Item>
    </EntityFormModal>

    <Modal title={t('请立即保存签名密钥')} open={Boolean(secret)} footer={<Button type="primary" onClick={() => setSecret('')}>{t('我已安全保存')}</Button>} closable={false} mask={{ closable: false }}>
      <Alert type="warning" showIcon title={t('关闭后无法再次查看，只能重置密钥。')} />
      <Typography.Paragraph copyable={{ text: secret }} className="webhook-secret"><code>{secret}</code></Typography.Paragraph>
    </Modal>

    <EntityDetailDrawer title={t('投递记录 · {{name}}', { name: deliverySubscription?.name || '' })} open={Boolean(deliverySubscription)} onClose={() => setDeliverySubscription(null)} width="min(960px, 100vw)">
      {deliverySubscription && <DeliveryPanel subscription={deliverySubscription} canRedeliver={hasPerm('system:webhook:update')} />}
    </EntityDetailDrawer>

    <WebhookSignatureDebuggerModal open={debuggerOpen} onClose={() => setDebuggerOpen(false)} />
  </>
}

function DeliveryPanel({ subscription, canRedeliver }: { subscription: WebhookSubscription; canRedeliver: boolean }) {
  const { t } = useTranslation()
  const [params, setParams] = useState({ subscription_id: subscription.id, page: 1, page_size: 10 })
  const [retryingId, setRetryingId] = useState<number | null>(null)
  const fetcher = useCallback((p: typeof params) => WebhookAPI.listWebhookDeliveries(p), [])
  const { list, total, loading, reload } = useTableQuery({ params, fetcher })

  const handleRedeliver = async (id: number) => {
    setRetryingId(id)
    try {
      await WebhookAPI.redeliverWebhookDelivery(id)
      message.success(t('已重新入队投递'))
      void reload()
    } catch {
      message.error(t('重试投递失败'))
    } finally {
      setRetryingId(null)
    }
  }

  const columns: ColumnsType<WebhookDelivery> = [
    { title: t('事件 ID'), dataIndex: 'event_id', width: 190, render: (v) => <Typography.Text copyable={{ text: v }} className="cell-mono">{v}</Typography.Text> },
    { title: t('动作'), dataIndex: 'event_action', width: 110 },
    { title: t('状态'), dataIndex: 'status', width: 96, render: (v) => <Tag color={deliveryColors[v] || 'default'}>{v}</Tag> },
    { title: t('尝试次数'), dataIndex: 'attempts', width: 88 },
    { title: 'HTTP', dataIndex: 'response_status', width: 76, render: (v) => v || '—' },
    { title: t('错误'), dataIndex: 'last_error', width: 240, ellipsis: true },
    { title: t('时间'), dataIndex: 'created_at', width: 164, className: 'cell-time', render: formatDateTime },
    ...(canRedeliver ? [{
      title: t('操作'),
      width: 96,
      fixed: 'right' as const,
      render: (_: unknown, row: WebhookDelivery) => (
        <Button
          type="link"
          size="small"
          icon={<RedoOutlined />}
          loading={retryingId === row.id}
          onClick={() => void handleRedeliver(row.id)}
        >
          {t('重试')}
        </Button>
      ),
    }] : []),
  ]
  return <>
    <Descriptions size="small" bordered column={1} items={[{ key: 'endpoint', label: t('端点'), children: subscription.endpoint_url }, { key: 'error', label: t('最近错误'), children: subscription.last_error || '—' }]} />
    <Table rowKey="id" size="small" className="list-table webhook-delivery-table" loading={loading} columns={columns} dataSource={list} scroll={{ x: 'max-content' }} title={() => <Button icon={<ReloadOutlined />} onClick={() => void reload()}>{t('刷新')}</Button>} pagination={{ total, current: params.page, pageSize: params.page_size, onChange: (page, page_size) => setParams({ ...params, page, page_size }) }} />
  </>
}

function WebhookSignatureDebuggerModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useTranslation()
  const [secretVal, setSecretVal] = useState('whsec_demo_secret_key')
  const [timestamp, setTimestamp] = useState<number>(() => Math.floor(Date.now() / 1000))
  const [payload, setPayload] = useState(SAMPLE_WEBHOOK_PAYLOAD)
  const [signature, setSignature] = useState('')
  const [loading, setLoading] = useState(false)
  const [result, setResult] = useState<WebhookSignatureCheckResult | null>(null)

  const handleCheck = async () => {
    if (!secretVal.trim() || !payload.trim()) {
      message.warning(t('请填写签名密钥和请求体'))
      return
    }
    setLoading(true)
    try {
      const res = await WebhookAPI.verifyWebhookSignature({
        secret: secretVal.trim(),
        timestamp: timestamp || undefined,
        payload,
        signature: signature.trim() || undefined,
      })
      setResult(res)
    } catch {
      message.error(t('签名校验请求失败'))
    } finally {
      setLoading(false)
    }
  }

  return (
    <Modal
      title={t('Webhook HMAC-SHA256 验签调试器')}
      open={open}
      onCancel={onClose}
      width={680}
      destroyOnHidden
      footer={(
        <Space>
          <Button onClick={onClose}>{t('关闭')}</Button>
          <Button type="primary" icon={<SafetyCertificateOutlined />} loading={loading} onClick={() => void handleCheck()}>
            {signature.trim() ? t('计算并验签') : t('生成标准签名')}
          </Button>
        </Space>
      )}
    >
      <Space orientation="vertical" size={12} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          title={t('签名算法：v1=hex(HMAC-SHA256(secret, timestamp + . + raw_body))')}
        />
        <Form layout="vertical">
          <Form.Item label={t('签名密钥 (Secret)')} required style={{ marginBottom: 10 }}>
            <Input
              className="cell-mono"
              value={secretVal}
              onChange={(e) => setSecretVal(e.target.value)}
              placeholder="whsec_..."
            />
          </Form.Item>
          <Form.Item label={t('时间戳 (X-GAK-Timestamp，Unix 秒)')} style={{ marginBottom: 10 }}>
            <Space.Compact style={{ width: '100%' }}>
              <InputNumber
                style={{ width: '100%' }}
                value={timestamp}
                onChange={(v) => setTimestamp(Number(v || 0))}
              />
              <Button onClick={() => setTimestamp(Math.floor(Date.now() / 1000))}>{t('当前时间')}</Button>
            </Space.Compact>
          </Form.Item>
          <Form.Item label={t('原始请求体 (Raw JSON Body)')} required style={{ marginBottom: 10 }}>
            <Input.TextArea
              rows={5}
              className="cell-mono"
              style={{ fontSize: 12 }}
              value={payload}
              onChange={(e) => setPayload(e.target.value)}
            />
          </Form.Item>
          <Form.Item label={t('待验证签名 (X-GAK-Signature，留空则仅生成)')} style={{ marginBottom: 0 }}>
            <Input
              className="cell-mono"
              value={signature}
              onChange={(e) => setSignature(e.target.value)}
              placeholder="v1=..."
              allowClear
            />
          </Form.Item>
        </Form>

        {result && (
          <Space orientation="vertical" size={10} style={{ width: '100%', marginTop: 4 }}>
            <Alert
              type={result.valid ? 'success' : 'error'}
              showIcon
              title={
                result.signature_provided
                  ? (result.valid ? t('签名验证通过（恒定时间比对一致）') : t('签名不匹配，请检查密钥、时间戳或原始字节'))
                  : t('已生成标准 HMAC-SHA256 签名')
              }
            />
            <Descriptions size="small" bordered column={1}>
              <Descriptions.Item label="X-GAK-Timestamp">
                <Typography.Text copyable className="cell-mono">{result.headers['X-GAK-Timestamp']}</Typography.Text>
              </Descriptions.Item>
              <Descriptions.Item label="X-GAK-Signature">
                <Space wrap>
                  <Typography.Text copyable className="cell-mono" style={{ fontSize: 12 }}>
                    {result.expected_signature}
                  </Typography.Text>
                  <Button size="small" onClick={() => setSignature(result.expected_signature)}>
                    {t('填入验签框')}
                  </Button>
                </Space>
              </Descriptions.Item>
            </Descriptions>
          </Space>
        )}
      </Space>
    </Modal>
  )
}
