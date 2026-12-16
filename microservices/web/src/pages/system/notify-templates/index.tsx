import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import {
  Button, Card, Checkbox, Drawer, Form, Input, Popconfirm, Select, Space, Switch, Table, Tag,
  Tooltip, Typography, Alert,
} from 'antd'
import {
  NotificationOutlined, ReloadOutlined, SendOutlined, EyeOutlined, EditOutlined,
  SearchOutlined, PlusOutlined, DeleteOutlined, RedoOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import {
  createNotifyTemplate,
  deleteNotifyOutboxJob,
  deleteNotifyTemplate,
  getNotifyChannels,
  getNotifyWebhookChannels,
  listAllNotifyDeliveries,
  listNotifyOutbox,
  listNotifyTemplates,
  previewNotifyTemplate,
  replayAllDeadNotifyOutbox,
  replayNotifyOutboxJob,
  saveNotifyWebhookChannels,
  testNotifyWebhookChannel,
  testSendNotifyTemplate,
  updateNotifyTemplate,
  type NotifyChannelStatus,
  type NotifyDeliveryAdmin,
  type NotifyOutboxJob,
  type NotifyTemplate,
  type NotifyWebhookChannels,
} from '@/api/notify'
import TabbedPageShell from '@/components/common/TabbedPageShell'
import TableToolbar from '@/components/common/TableToolbar'
import GlassEmpty from '@/components/common/GlassEmpty'
import { FluidToggle } from '@/components/dinggao'
import { message } from '@/utils/feedback'
import { useAppSelector } from '@/hooks/store'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { formatDateTime } from '@/utils/format'
import { useCrudModal } from '@/hooks/useCrudModal'
import { useTableQuery } from '@/hooks/useTableQuery'
import NotifyAnalyticsPanel from './NotifyAnalyticsPanel'
import './styles.css'

const CHANNEL_OPTS = [
  { label: '站内信', value: 'inbox' },
  { label: '邮件', value: 'email' },
  { label: '短信', value: 'sms' },
  { label: '语音', value: 'voice' },
  { label: '飞书', value: 'feishu' },
  { label: '企业微信', value: 'wecom' },
  { label: '钉钉', value: 'dingtalk' },
  { label: 'Slack', value: 'slack' },
  { label: 'Webhook', value: 'webhook' },
]

const CODE_LABEL: Record<string, string> = {
  'ticket.overdue': '工单超时',
  'ticket.assigned': '工单指派',
  'ticket.comment': '工单评论',
  'ticket.sla_warning': 'SLA 预警',
  'im.transfer_human': 'IM 转人工',
  'im.low_rating': 'IM 低分',
  'bpm.task_assigned': '审批待办',
  'bpm.instance_finished': '审批结束',
  'ops_alert': '运维告警',
}

export default function NotifyTemplatesPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const isPlatform = !!useAppSelector((s) => s.auth.userInfo)?.is_platform_admin
  const [channels, setChannels] = useState<NotifyChannelStatus | null>(null)
  const editModal = useCrudModal<NotifyTemplate>()
  const [saving, setSaving] = useState(false)
  const [preview, setPreview] = useState<{ title: string; content: string; link: string; channels: string[] } | null>(null)
  const [form] = Form.useForm()

  const fetcher = useCallback(async () => {
    const [tplRes, ch] = await Promise.all([listNotifyTemplates(), getNotifyChannels()])
    setChannels(tplRes?.channels ?? ch ?? null)
    const list = tplRes?.list ?? []
    return { list, total: list.length }
  }, [])
  const { list, loading, reload } = useTableQuery({
    params: {},
    fetcher,
    onError: useCallback(() => message.error(t('加载失败')), [t]),
  })

  const openCreate = () => {
    editModal.openCreate()
    setPreview(null)
    form.setFieldsValue({
      code: '',
      title_tpl: '',
      body_tpl: '',
      link_tpl: '',
      channels: ['inbox'],
      enabled: true,
    })
  }

  const openEdit = (row: NotifyTemplate) => {
    editModal.openEdit(row)
    setPreview(null)
    form.setFieldsValue({
      code: row.code,
      title_tpl: row.title_tpl,
      body_tpl: row.body_tpl,
      link_tpl: row.link_tpl,
      channels: (row.channels || row.channel || 'inbox').split(',').map((s) => s.trim()).filter(Boolean),
      enabled: row.enabled,
    })
  }

  const handleSave = async () => {
    const v = await form.validateFields().catch(() => null)
    if (!v) return
    setSaving(true)
    try {
      if (editModal.record) {
        await updateNotifyTemplate(editModal.record.id, {
          title_tpl: v.title_tpl,
          body_tpl: v.body_tpl,
          link_tpl: v.link_tpl ?? '',
          channels: (v.channels as string[]).join(','),
          enabled: v.enabled,
        })
      } else {
        await createNotifyTemplate({
          code: String(v.code || '').trim(),
          title_tpl: v.title_tpl,
          body_tpl: v.body_tpl,
          link_tpl: v.link_tpl ?? '',
          channels: (v.channels as string[]).join(','),
          enabled: v.enabled ?? true,
        })
      }
      message.success(t('已保存'))
      editModal.close()
      void reload()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('保存失败'))
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async (row: NotifyTemplate) => {
    try {
      await deleteNotifyTemplate(row.id)
      message.success(t('已删除'))
      void reload()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('删除失败'))
    }
  }

  // 服务端预览/试发只认已保存的模板，所以这两个操作会先把当前表单落库。
  // 有持久化副作用的事实必须让用户可见——按钮上有 Tooltip 说明。
  const handlePreview = async () => {
    if (!editModal.record) return
    const v = await form.validateFields().catch(() => null)
    if (!v) return
    try {
      await updateNotifyTemplate(editModal.record.id, {
        title_tpl: v.title_tpl,
        body_tpl: v.body_tpl,
        link_tpl: v.link_tpl ?? '',
        channels: (v.channels as string[]).join(','),
        enabled: v.enabled,
      })
      const res = await previewNotifyTemplate(editModal.record.id)
      setPreview({
        title: res.title,
        content: res.content,
        link: res.link,
        channels: res.channels || [],
      })
      void reload()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('预览失败'))
    }
  }

  const handleTestSend = async () => {
    if (!editModal.record) return
    const v = await form.validateFields().catch(() => null)
    if (!v) return
    try {
      await updateNotifyTemplate(editModal.record.id, {
        title_tpl: v.title_tpl,
        body_tpl: v.body_tpl,
        link_tpl: v.link_tpl ?? '',
        channels: (v.channels as string[]).join(','),
        enabled: v.enabled,
      })
      const res = await testSendNotifyTemplate(editModal.record.id)
      message.success(t('已试发到当前账号：{{title}}', { title: res.title }))
      void reload()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('试发失败'))
    }
  }

  const columns: ColumnsType<NotifyTemplate> = [
    {
      title: t('事件'),
      dataIndex: 'code',
      width: 220,
      responsive: ['sm'],
      render: (code: string) => (
        <div className="notify-template-event">
          <Typography.Text strong className="notify-template-name">{CODE_LABEL[code] ? t(CODE_LABEL[code] ?? '') : code}</Typography.Text>
          <Typography.Text type="secondary" code className="notify-template-code">
            {code}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: t('标题模板'),
      dataIndex: 'title_tpl',
      width: 320,
      ellipsis: true,
      render: (title: string) => (
        <Tooltip title={title}>
          <span className="notify-template-title">{title}</span>
        </Tooltip>
      ),
    },
    {
      title: t('渠道'),
      dataIndex: 'channels',
      width: 160,
      responsive: ['md'],
      render: (chs: string, row) => {
        const list = (chs || row.channel || 'inbox').split(',').filter(Boolean)
        return (
          <Space size={4} wrap className="notify-template-channels">
            {list.map((c) => (
              <Tag key={c} color={c === 'inbox' ? 'blue' : c === 'email' ? 'purple' : c === 'voice' ? 'green' : 'orange'}>
                {c}
              </Tag>
            ))}
          </Space>
        )
      },
    },
    {
      title: t('启用'),
      dataIndex: 'enabled',
      width: 72,
      align: 'center',
      fixed: 'right',
      render: (en: boolean, row) => (
        <Switch
          checked={en}
          size="small"
          aria-label={t(en ? '停用{{name}}通知模板' : '启用{{name}}通知模板', { name: CODE_LABEL[row.code] ? t(CODE_LABEL[row.code]) : row.code })}
          onChange={async (checked) => {
            try {
              await updateNotifyTemplate(row.id, { enabled: checked })
              message.success(checked ? t('已启用') : t('已停用'))
              void reload()
            } catch {
              message.error(t('更新失败'))
            }
          }}
        />
      ),
    },
    {
      title: t('操作'),
      width: 96,
      align: 'center',
      fixed: 'right',
      render: (_, row) => (
        <Space size={0}>
          <Tooltip title={t('编辑模板')}>
            <Button
              type="text"
              size="small"
              className="notify-template-edit-button"
              aria-label={t('编辑通知模板 {{name}}', { name: CODE_LABEL[row.code] ? t(CODE_LABEL[row.code]) : row.code })}
              icon={<EditOutlined />}
              onClick={() => openEdit(row)}
            />
          </Tooltip>
          <Popconfirm title={t('确认删除该模板？')} onConfirm={() => void handleDelete(row)}>
            <Tooltip title={t('删除模板')}>
              <Button
                type="text"
                size="small"
                danger
                aria-label={t('删除通知模板 {{name}}', { name: CODE_LABEL[row.code] ? t(CODE_LABEL[row.code]) : row.code })}
                icon={<DeleteOutlined />}
              />
            </Tooltip>
          </Popconfirm>
        </Space>
      ),
    },
  ]

  return (
    <>
      <TabbedPageShell
        className="notify-templates-page"
        header={(
          <TableToolbar
            title="通知模板"
            total={list.length}
            icon={<NotificationOutlined />}
            gradient="linear-gradient(135deg, #22d3ee, #0284c7)"
            glow="rgba(34, 211, 238, 0.3)"
            description={t('工单 / IM / 审批 / 运维告警多通道通知模板；支持站内信实时推送、邮件、短信与 IM 机器人')}
            extra={
              <Space wrap>
                <Tag color="green">{t('站内信 开')}</Tag>
                <Tag color={channels?.email?.enabled ? 'blue' : 'default'}>
                  {t('邮件')} {channels?.email?.enabled ? t('开') : t('关')}
                </Tag>
                <Tag color={channels?.sms?.enabled ? (channels.sms.provider === 'stub' ? 'default' : 'orange') : 'default'}>
                  {t('短信')} {channels?.sms?.enabled ? (channels.sms.provider === 'stub' ? t('演示 stub（不真发）') : t('开')) : t('关')}
                </Tag>
                {(['feishu', 'wecom', 'dingtalk', 'slack', 'webhook'] as const).map((k) =>
                  channels?.[k]?.enabled ? <Tag key={k} color="cyan">{k}</Tag> : null,
                )}
                <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
                  {t('新建模板')}
                </Button>
                <Button type="link" onClick={() => navigate('/system/inbox')}>
                  {t('站内信收件箱')}
                </Button>
                <Button icon={<ReloadOutlined />} onClick={() => { void reload() }}>
                  {t('刷新')}
                </Button>
              </Space>
            }
          />
        )}
        defaultActiveKey="templates"
        items={[
          {
            key: 'templates',
            label: t('模板'),
            children: (
              <Card className="list-main-card" variant="borderless">
                <Alert
                  type="info"
                  showIcon
                  style={{ marginBottom: 16 }}
                  title={t('变量用 {{name}} 占位，如 {{ticket_no}}、{{title}}、{{score}}。邮件/短信需在模板渠道勾选；SMTP 账号在 系统设置 → 通知设置 中配置（DB 热生效，env 兜底）。')}
                />
                <Table
                  rowKey="id"
                  className="list-table notify-template-table"
                  loading={loading}
                  columns={columns}
                  dataSource={list}
                  rowClassName={(row) => (row.enabled ? '' : 'notify-template-row-disabled')}
                  scroll={{ x: 'max-content' }}
                  locale={{ emptyText: <GlassEmpty text="暂无模板" /> }}
                  pagination={false}
                />
              </Card>
            ),
          },
          {
            key: 'analytics',
            label: t('投递效能统计'),
            children: <NotifyAnalyticsPanel />,
          },
          {
            key: 'outbox',
            label: t('死信队列 (DLQ)'),
            children: <OutboxDLQPanel />,
          },
          ...(isPlatform
            ? [
                {
                  key: 'webhooks',
                  label: t('机器人 / Webhook 通道'),
                  children: <WebhookChannelsPanel onSaved={() => void reload()} />,
                },
                {
                  key: 'deliveries',
                  label: t('发送日志'),
                  children: <DeliveryLogsPanel />,
                },
              ]
            : []),
        ]}
      />
      <Drawer
        title={editModal.record ? t('编辑 · {{name}}', { name: CODE_LABEL[editModal.record.code] ? t(CODE_LABEL[editModal.record.code]) : editModal.record.code }) : t('新建模板')}
        width={560}
        open={editModal.open}
        onClose={editModal.close}
        destroyOnHidden
        extra={
          <Space>
            {editModal.record && (
              <>
                <Tooltip title={t('会先保存当前表单内容再渲染预览')}>
                  <Button icon={<EyeOutlined />} onClick={() => void handlePreview()}>
                    {t('预览')}
                  </Button>
                </Tooltip>
                <Tooltip title={t('会先保存当前表单内容再发送')}>
                  <Button icon={<SendOutlined />} onClick={() => void handleTestSend()}>
                    {t('试发给我')}
                  </Button>
                </Tooltip>
              </>
            )}
            <Button type="primary" loading={saving} onClick={() => void handleSave()}>
              {t('保存')}
            </Button>
          </Space>
        }
      >
        <Form form={form} layout="vertical">
          {editModal.record ? (
            <Form.Item label={t('事件码')}>
              <Typography.Text code>{editModal.record.code}</Typography.Text>
            </Form.Item>
          ) : (
            <Form.Item
              name="code"
              label={t('事件码')}
              rules={[{ required: true, message: t('必填') }]}
            >
              <Input maxLength={64} placeholder="custom.alert" />
            </Form.Item>
          )}
          <Form.Item name="title_tpl" label={t('标题模板')} rules={[{ required: true, message: t('必填') }]}>
            <Input maxLength={256} showCount />
          </Form.Item>
          <Form.Item name="body_tpl" label={t('正文模板')} rules={[{ required: true, message: t('必填') }]}>
            <Input.TextArea rows={4} />
          </Form.Item>
          <Form.Item name="link_tpl" label={t('跳转链接模板')}>
            <Input placeholder="/ticket?id={{ticket_id}}" />
          </Form.Item>
          <Form.Item name="channels" label={t('投递渠道')} rules={[{ required: true, message: t('至少选一个') }]}>
            <Checkbox.Group options={CHANNEL_OPTS.map((o) => ({ ...o, label: t(o.label) }))} />
          </Form.Item>
          <Form.Item name="enabled" label={t('启用')} valuePropName="checked">
            <FluidToggle size="md" ariaLabel={t('启用')} />
          </Form.Item>
        </Form>

        {preview && (
          <Card size="small" title={t('预览效果')} style={{ marginTop: 16 }}>
            <Typography.Title level={5} style={{ marginTop: 0 }}>
              {preview.title}
            </Typography.Title>
            <Typography.Paragraph>{preview.content}</Typography.Paragraph>
            {preview.link ? (
              <Typography.Text type="secondary">{t('链接')}：{preview.link}</Typography.Text>
            ) : null}
            <div style={{ marginTop: 8 }}>
              <Space size={4}>
                {preview.channels.map((c) => (
                  <Tag key={c}>{c}</Tag>
                ))}
              </Space>
            </div>
          </Card>
        )}
      </Drawer>
    </>
  )
}

// ---------------------------------------------------------------------
// 发送日志（管理视图，仅平台管理员；邮件管理面，路线图第 12 项）
// ---------------------------------------------------------------------

const DELIVERY_STATUS_META: Record<string, { label: string; color: string }> = {
  sent: { label: '已发送', color: 'green' },
  failed: { label: '失败', color: 'red' },
  skipped: { label: '跳过', color: 'default' },
  stub: { label: '演示（未真发）', color: 'orange' },
}

function DeliveryLogsPanel() {
  const { t } = useTranslation()
  const userMap = useUserNameMap()
  const [list, setList] = useState<NotifyDeliveryAdmin[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [filter, setFilter] = useState<{
    channel?: string
    status?: string
    keyword?: string
    page: number
    page_size: number
  }>({ page: 1, page_size: 20 })
  const [keywordDraft, setKeywordDraft] = useState('')

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (!alive) return
      setLoading(true)
      listAllNotifyDeliveries(filter)
        .then((res) => {
          if (!alive) return
          setList(res?.list ?? [])
          setTotal(res?.total ?? 0)
        })
        .catch(() => {})
        .finally(() => {
          if (alive) setLoading(false)
        })
    })
    return () => {
      alive = false
    }
  }, [filter])

  const columns: ColumnsType<NotifyDeliveryAdmin> = [
    { title: t('时间'), dataIndex: 'created_at', width: 170, className: 'cell-time', render: formatDateTime, responsive: ['md'] },
    {
      title: t('渠道'),
      dataIndex: 'channel',
      width: 88,
      responsive: ['sm'],
      render: (c: string) => <Tag color={c === 'email' ? 'purple' : 'orange'}>{c}</Tag>,
    },
    {
      title: t('收件人'),
      dataIndex: 'target',
      width: 240,
      render: (t: string | undefined, row) => (
        <div className="notify-delivery-recipient">
          <span>{displayUserName(userMap, row.user_id)}</span>
          {t && (
            <Typography.Text type="secondary" title={t} className="cell-mono">
              {t}
            </Typography.Text>
          )}
        </div>
      ),
    },
    {
      title: t('模板'),
      dataIndex: 'template_code',
      width: 220,
      responsive: ['md'],
      render: (code?: string) =>
        code ? (
          <Space orientation="vertical" size={0}>
            <span>{CODE_LABEL[code] ? t(CODE_LABEL[code] ?? '') : code}</span>
            <Typography.Text type="secondary" code style={{ fontSize: 12 }}>
              {code}
            </Typography.Text>
          </Space>
        ) : (
          <Typography.Text type="secondary">—</Typography.Text>
        ),
    },
    { title: t('详情'), dataIndex: 'detail', width: 320, ellipsis: true, responsive: ['lg'] },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 112,
      fixed: 'right',
      render: (s: string) => {
        const meta = DELIVERY_STATUS_META[s] ?? { label: s, color: 'default' }
        return <Tag color={meta.color}>{t(meta.label)}</Tag>
      },
    },
  ]

  return (
    <Card className="list-main-card" variant="borderless">
      <Space wrap className="notify-delivery-filters" style={{ marginBottom: 12 }}>
        <Select
          placeholder={t('渠道')}
          allowClear
          style={{ width: 110 }}
          value={filter.channel}
          options={[
            { label: t('邮件'), value: 'email' },
            { label: t('短信'), value: 'sms' },
            { label: t('语音'), value: 'voice' },
            { label: t('飞书'), value: 'feishu' },
            { label: t('企业微信'), value: 'wecom' },
            { label: t('钉钉'), value: 'dingtalk' },
            { label: 'Slack', value: 'slack' },
            { label: 'Webhook', value: 'webhook' },
          ]}
          onChange={(v) => setFilter({ ...filter, page: 1, channel: v })}
        />
        <Select
          placeholder={t('状态')}
          allowClear
          style={{ width: 140 }}
          value={filter.status}
          options={Object.entries(DELIVERY_STATUS_META).map(([value, m]) => ({
            value,
            label: t(m.label),
          }))}
          onChange={(v) => setFilter({ ...filter, page: 1, status: v })}
        />
        <Input
          placeholder={t('收件地址 / 模板码')}
          allowClear
          style={{ width: 200 }}
          value={keywordDraft}
          onChange={(e) => setKeywordDraft(e.target.value)}
          onPressEnter={() => setFilter({ ...filter, page: 1, keyword: keywordDraft.trim() || undefined })}
        />
        <Button
          icon={<SearchOutlined />}
          onClick={() => setFilter({ ...filter, page: 1, keyword: keywordDraft.trim() || undefined })}
        >
          {t('查询')}
        </Button>
        <Button icon={<ReloadOutlined />} onClick={() => setFilter({ ...filter })}>
          {t('刷新')}
        </Button>
      </Space>
      <Table
        rowKey="id"
        size="small"
        className="list-table notify-delivery-table"
        loading={loading}
        columns={columns}
        dataSource={list}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: <GlassEmpty text="暂无发送记录" compact /> }}
        pagination={{
          total,
          current: filter.page,
          pageSize: filter.page_size,
          showSizeChanger: true,
          showTotal: (n) => t('共 {{n}} 条', { n }),
          onChange: (page, page_size) => setFilter({ ...filter, page, page_size }),
        }}
      />
    </Card>
  )
}

function OutboxDLQPanel() {
  const { t } = useTranslation()
  const [list, setList] = useState<NotifyOutboxJob[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [replayingAll, setReplayingAll] = useState(false)
  const [filter, setFilter] = useState<{ status: string; page: number; page_size: number }>({
    status: 'dead',
    page: 1,
    page_size: 20,
  })

  const reload = useCallback(() => {
    setLoading(true)
    listNotifyOutbox(filter)
      .then((res) => {
        setList(res?.list ?? [])
        setTotal(res?.total ?? 0)
      })
      .catch(() => {})
      .finally(() => setLoading(false))
  }, [filter])

  useEffect(() => {
    void Promise.resolve().then(() => reload())
  }, [reload])

  const handleReplayOne = async (id: number) => {
    try {
      await replayNotifyOutboxJob(id)
      message.success(t('已重新入队投递'))
      reload()
    } catch {
      message.error(t('重放失败'))
    }
  }

  const handleReplayAllDead = async () => {
    setReplayingAll(true)
    try {
      const res = await replayAllDeadNotifyOutbox()
      message.success(t('已批量重放 {{n}} 条死信任务', { n: res?.replayed ?? 0 }))
      reload()
    } catch {
      message.error(t('批量重放失败'))
    } finally {
      setReplayingAll(false)
    }
  }

  const handleDeleteOne = async (id: number) => {
    try {
      await deleteNotifyOutboxJob(id)
      message.success(t('已删除'))
      reload()
    } catch {
      message.error(t('删除失败'))
    }
  }

  const columns: ColumnsType<NotifyOutboxJob> = [
    { title: 'ID', dataIndex: 'id', width: 72 },
    { title: t('模板'), dataIndex: 'template_code', width: 160, render: (v: string) => <Typography.Text code>{v || '-'}</Typography.Text> },
    { title: t('失败渠道'), dataIndex: 'channels', width: 150, render: (v: string) => <Tag color="orange">{v}</Tag> },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 100,
      render: (s: string) => <Tag color={s === 'dead' ? 'red' : 'blue'}>{s}</Tag>,
    },
    {
      title: t('重试次数'),
      width: 100,
      render: (_, row) => `${row.attempts} / ${row.max_attempts}`,
    },
    { title: t('最后错误'), dataIndex: 'last_error', ellipsis: true },
    { title: t('创建时间'), dataIndex: 'created_at', width: 170, render: formatDateTime },
    {
      title: t('操作'),
      width: 140,
      fixed: 'right',
      render: (_, row) => (
        <Space size={4}>
          <Button type="link" size="small" icon={<RedoOutlined />} onClick={() => void handleReplayOne(row.id)}>
            {t('重放')}
          </Button>
          <Popconfirm title={t('确认删除该死信任务？')} onConfirm={() => void handleDeleteOne(row.id)}>
            <Button type="link" size="small" danger icon={<DeleteOutlined />}>
              {t('删除')}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ]

  return (
    <Card className="list-main-card" variant="borderless">
      <Space wrap style={{ marginBottom: 12 }}>
        <Select
          value={filter.status}
          style={{ width: 150 }}
          options={[
            { label: t('死信 (dead)'), value: 'dead' },
            { label: t('待投递 (pending)'), value: 'pending' },
            { label: t('全部状态'), value: 'all' },
          ]}
          onChange={(status) => setFilter({ ...filter, status, page: 1 })}
        />
        <Button icon={<ReloadOutlined />} onClick={reload}>
          {t('刷新')}
        </Button>
        <Popconfirm title={t('确认重放所有死信任务？')} onConfirm={() => void handleReplayAllDead()}>
          <Button type="primary" icon={<RedoOutlined />} loading={replayingAll}>
            {t('一键重放全部死信')}
          </Button>
        </Popconfirm>
      </Space>
      <Table
        rowKey="id"
        size="small"
        loading={loading}
        columns={columns}
        dataSource={list}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: <GlassEmpty text={t('暂无待处理或死信任务')} compact /> }}
        pagination={{
          total,
          current: filter.page,
          pageSize: filter.page_size,
          showSizeChanger: true,
          onChange: (page, page_size) => setFilter({ ...filter, page, page_size }),
        }}
      />
    </Card>
  )
}

const WEBHOOK_PROVIDERS: Array<{ key: keyof NotifyWebhookChannels; label: string; placeholder: string }> = [
  { key: 'feishu', label: '飞书机器人 (Feishu)', placeholder: 'https://open.feishu.cn/open-apis/bot/v2/hook/...' },
  { key: 'wecom', label: '企业微信机器人 (WeCom)', placeholder: 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...' },
  { key: 'dingtalk', label: '钉钉机器人 (DingTalk)', placeholder: 'https://oapi.dingtalk.com/robot/send?access_token=...' },
  { key: 'slack', label: 'Slack Incoming Webhook', placeholder: 'https://hooks.slack.com/services/...' },
  { key: 'webhook', label: '通用 Webhook (HMAC 签名)', placeholder: 'https://your-service.example.com/hooks/notify' },
]

function WebhookChannelsPanel({ onSaved }: { onSaved: () => void }) {
  const { t } = useTranslation()
  const [form] = Form.useForm<NotifyWebhookChannels>()
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [testingKey, setTestingKey] = useState<string | null>(null)

  const loadConfig = useCallback(() => {
    setLoading(true)
    getNotifyWebhookChannels()
      .then((res) => form.setFieldsValue(res))
      .catch(() => {})
      .finally(() => setLoading(false))
  }, [form])

  useEffect(() => {
    void Promise.resolve().then(() => loadConfig())
  }, [loadConfig])

  const handleSave = async () => {
    const vals = await form.validateFields()
    setSaving(true)
    try {
      await saveNotifyWebhookChannels(vals)
      message.success(t('机器人通道配置已保存（立即生效）'))
      onSaved()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('保存失败'))
    } finally {
      setSaving(false)
    }
  }

  const handleTest = async (key: keyof NotifyWebhookChannels) => {
    setTestingKey(key)
    try {
      await handleSave()
      await testNotifyWebhookChannel(key)
      message.success(t('测试消息已发送至 {{ch}}', { ch: key }))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('测试发送失败'))
    } finally {
      setTestingKey(null)
    }
  }

  return (
    <Card
      className="list-main-card"
      variant="borderless"
      loading={loading}
      extra={
        <Button type="primary" loading={saving} onClick={() => void handleSave()}>
          {t('保存全部配置')}
        </Button>
      }
    >
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        title={t('配置完成后，在「模板」页勾选对应通道（如 feishu / wecom / dingtalk / slack / webhook），告警、工单和审批即可自动推送到群聊。所有外发均经 SSRF 防护校验。')}
      />
      <Form form={form} layout="vertical">
        {WEBHOOK_PROVIDERS.map((p) => (
          <Card
            key={p.key}
            size="small"
            title={t(p.label)}
            style={{ marginBottom: 12 }}
            extra={
              <Space>
                <Form.Item name={[p.key, 'enabled']} valuePropName="checked" style={{ marginBottom: 0 }}>
                  <Switch size="small" />
                </Form.Item>
                <Button
                  size="small"
                  icon={<SendOutlined />}
                  loading={testingKey === p.key}
                  onClick={() => void handleTest(p.key)}
                >
                  {t('测试连通')}
                </Button>
              </Space>
            }
          >
            <Form.Item name={[p.key, 'url']} label="Webhook URL">
              <Input placeholder={p.placeholder} />
            </Form.Item>
            <Form.Item name={[p.key, 'secret']} label={t('签名密钥（可选，已配留 ******** 不变）')} style={{ marginBottom: 0 }}>
              <Input.Password placeholder="SEC..." autoComplete="off" />
            </Form.Item>
          </Card>
        ))}
      </Form>
    </Card>
  )
}
