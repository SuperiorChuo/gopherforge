import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import dayjs, { type Dayjs } from 'dayjs'
import {
  Alert,
  Button,
  Card,
  DatePicker,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd'
import { DeleteOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import {
  createAlertSilence,
  deleteAlertSilence,
  listAlertSilences,
  updateAlertSilence,
  type MonitorAlertSilence,
} from '@/api/monitor'
import GlassEmpty from '@/components/common/GlassEmpty'
import TableToolbar from '@/components/common/TableToolbar'
import { usePermission } from '@/hooks/usePermission'
import { message } from '@/utils/feedback'
import { formatDateTime } from '@/utils/format'
import { SEVERITY_META } from './helpers'

const { RangePicker } = DatePicker
const { Text } = Typography

function silenceState(row: MonitorAlertSilence): { label: string; color: string } {
  if (!row.enabled) return { label: '已停用', color: 'default' }
  const now = Date.now()
  const start = new Date(row.starts_at).getTime()
  const end = new Date(row.ends_at).getTime()
  if (now < start) return { label: '待生效', color: 'blue' }
  if (now > end) return { label: '已过期', color: 'default' }
  return { label: '静默中', color: 'warning' }
}

export default function SilencesTab() {
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const [list, setList] = useState<MonitorAlertSilence[]>([])
  const [loading, setLoading] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [form] = Form.useForm<{
    name: string
    metric_pattern?: string
    target_pattern?: string
    severity?: string
    range: [Dayjs, Dayjs]
    comment?: string
  }>()

  const reqIdRef = useRef(0)

  const load = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await listAlertSilences()
      if (reqId === reqIdRef.current) setList(res)
    } catch {
      if (reqId === reqIdRef.current) message.error(t('加载静默窗口失败'))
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
    const vals = await form.validateFields().catch(() => null)
    if (!vals) return
    setSaving(true)
    try {
      await createAlertSilence({
        name: vals.name.trim(),
        metric_pattern: vals.metric_pattern?.trim() || '',
        target_pattern: vals.target_pattern?.trim() || '',
        severity: vals.severity || '',
        starts_at: vals.range[0].toISOString(),
        ends_at: vals.range[1].toISOString(),
        comment: vals.comment?.trim() || '',
        enabled: true,
      })
      message.success(t('维护期静默窗口已创建'))
      setCreateOpen(false)
      form.resetFields()
      void load()
    } catch {
      message.error(t('创建静默窗口失败'))
    } finally {
      setSaving(false)
    }
  }

  const handleToggle = async (row: MonitorAlertSilence, checked: boolean) => {
    try {
      await updateAlertSilence(row.id, { enabled: checked })
      message.success(checked ? t('静默窗口已启用') : t('静默窗口已停用'))
      void load()
    } catch {
      message.error(t('更新静默窗口失败'))
    }
  }

  const handleDelete = async (id: number) => {
    try {
      await deleteAlertSilence(id)
      message.success(t('已删除静默窗口'))
      void load()
    } catch {
      message.error(t('删除静默窗口失败'))
    }
  }

  const columns: ColumnsType<MonitorAlertSilence> = [
    {
      title: t('维护窗口名称'),
      dataIndex: 'name',
      render: (v: string, row) => (
        <div>
          <Text strong>{v}</Text>
          {row.comment ? (
            <div><Text type="secondary" style={{ fontSize: 12 }}>{row.comment}</Text></div>
          ) : null}
        </div>
      ),
    },
    {
      title: t('匹配条件'),
      render: (_, row) => (
        <Space size={4} wrap>
          <Tag className="cell-mono">{row.metric_pattern || t('全部指标')}</Tag>
          {row.target_pattern ? <Tag className="cell-mono">{row.target_pattern}</Tag> : null}
          {row.severity ? (
            <Tag color={SEVERITY_META[row.severity as keyof typeof SEVERITY_META]?.color}>
              {t(SEVERITY_META[row.severity as keyof typeof SEVERITY_META]?.label || row.severity)}
            </Tag>
          ) : (
            <Tag>{t('全部级别')}</Tag>
          )}
        </Space>
      ),
    },
    {
      title: t('静默时段'),
      width: 220,
      render: (_, row) => (
        <div style={{ fontSize: 12 }}>
          <div>{formatDateTime(row.starts_at)}</div>
          <Text type="secondary">{t('至')} {formatDateTime(row.ends_at)}</Text>
        </div>
      ),
    },
    {
      title: t('状态'),
      width: 96,
      render: (_, row) => {
        const st = silenceState(row)
        return <Tag color={st.color} variant="filled">{t(st.label)}</Tag>
      },
    },
    {
      title: t('启停'),
      width: 76,
      render: (_, row) => (
        <Switch
          size="small"
          checked={row.enabled}
          disabled={!hasPerm('system:alert:update')}
          onChange={(checked) => void handleToggle(row, checked)}
        />
      ),
    },
    {
      title: t('操作'),
      width: 72,
      render: (_, row) =>
        hasPerm('system:alert:delete') ? (
          <Popconfirm title={t('确认删除该维护静默窗口？')} onConfirm={() => void handleDelete(row.id)}>
            <Button type="text" danger size="small" icon={<DeleteOutlined />} aria-label={t('删除')} />
          </Popconfirm>
        ) : (
          <span className="cell-dim">—</span>
        ),
    },
  ]

  return (
    <Card className="list-main-card" variant="borderless">
      <TableToolbar
        title="全局静默窗口"
        total={list.length}
        extra={
          <Space>
            {hasPerm('system:alert:create') && (
              <Button
                type="primary"
                icon={<PlusOutlined />}
                onClick={() => {
                  form.setFieldsValue({
                    range: [dayjs(), dayjs().add(2, 'hour')],
                  })
                  setCreateOpen(true)
                }}
              >
                {t('新建静默窗口')}
              </Button>
            )}
            <Button icon={<ReloadOutlined />} onClick={() => void load()}>
              {t('刷新')}
            </Button>
          </Space>
        }
      />
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 14 }}
        title={t('维护期告警抑制')}
        description={t('在生效的静默窗口内，匹配指标/目标/级别的告警规则将暂停触发与通知推送，适合发版变更、数据库维护等计划窗口。')}
      />
      <Table<MonitorAlertSilence>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={list}
        columns={columns}
        pagination={false}
        scroll={{ x: 760 }}
        locale={{ emptyText: <GlassEmpty text="暂无维护静默窗口" compact /> }}
      />

      <Modal
        title={t('新建维护静默窗口')}
        open={createOpen}
        confirmLoading={saving}
        okText={t('创建窗口')}
        onOk={() => void handleCreate()}
        onCancel={() => {
          setCreateOpen(false)
          form.resetFields()
        }}
        destroyOnHidden
      >
        <Form form={form} layout="vertical">
          <Form.Item name="name" label={t('窗口名称')} rules={[{ required: true, message: t('请输入窗口名称') }]}>
            <Input maxLength={120} placeholder={t('例如：周六凌晨数据库变更维护')} />
          </Form.Item>
          <Form.Item name="metric_pattern" label={t('指标匹配（留空匹配全部，支持前缀通配如 gateway.*）')}>
            <Input maxLength={120} placeholder="gateway.* / host.cpu.usage" />
          </Form.Item>
          <Form.Item name="target_pattern" label={t('目标匹配（可选，如服务名或实例标识）')}>
            <Input maxLength={160} placeholder="ai-service" />
          </Form.Item>
          <Form.Item name="severity" label={t('级别过滤（留空匹配全部级别）')}>
            <Select
              allowClear
              placeholder={t('全部级别')}
              options={Object.entries(SEVERITY_META).map(([value, meta]) => ({ value, label: t(meta.label) }))}
            />
          </Form.Item>
          <Form.Item name="range" label={t('静默生效时段')} rules={[{ required: true, message: t('请选择静默时段') }]}>
            <RangePicker showTime style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="comment" label={t('维护说明')}>
            <Input.TextArea rows={2} maxLength={500} placeholder={t('变更单号、值班人或抑制说明（选填）')} />
          </Form.Item>
        </Form>
      </Modal>
    </Card>
  )
}
