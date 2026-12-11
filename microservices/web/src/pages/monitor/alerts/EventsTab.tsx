import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Button,
  Card,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  type FormInstance,
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import dayjs from 'dayjs'
import { CheckCircleOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons'
import type {
  AlertAckStatus,
  AlertEventListParams,
  AlertMetricDefinition,
  AlertSeverity,
  MonitorAlertEvent,
} from '@/api/monitor'
import GlassEmpty from '@/components/common/GlassEmpty'
import { usePermission } from '@/hooks/usePermission'
import StatusPill from '@/components/common/StatusPill'
import TableToolbar from '@/components/common/TableToolbar'
import { formatDateTime } from '@/utils/format'
import {
  ACK_STATUS_META,
  defaultEventParams,
  formatMetricValue,
  NOTIFY_META,
  SEVERITY_META,
  type AlertEventFilterValues,
} from './helpers'

export type RenderEventAction = (event: MonitorAlertEvent) => ReactNode

interface EventsTabProps {
  renderEventAction?: RenderEventAction
  filterForm: FormInstance<AlertEventFilterValues>
  events: MonitorAlertEvent[]
  total: number
  params: AlertEventListParams
  loading: boolean
  loaded: boolean
  failed: boolean
  metricMap: Map<string, AlertMetricDefinition>
  compactTable: boolean
  onParamsChange: (next: AlertEventListParams) => void
  onRefresh: () => void
  onRetry?: (event: MonitorAlertEvent) => Promise<void>
  onAck?: (event: MonitorAlertEvent, ackStatus: AlertAckStatus, ackNote: string) => Promise<void>
  retryingID?: number | null
}

export default function EventsTab({
  filterForm,
  events,
  total,
  params,
  loading,
  loaded,
  failed,
  metricMap,
  compactTable,
  onParamsChange,
  onRefresh,
  onRetry,
  onAck,
  renderEventAction,
  retryingID,
}: EventsTabProps) {
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const [ackTarget, setAckTarget] = useState<MonitorAlertEvent | null>(null)
  const [ackStatus, setAckStatus] = useState<AlertAckStatus>('acked')
  const [ackNote, setAckNote] = useState('')
  const [ackSaving, setAckSaving] = useState(false)

  const desktopEventColumns: ColumnsType<MonitorAlertEvent> = [
    {
      title: t('时间'),
      dataIndex: 'created_at',
      width: 170,
      className: 'cell-time',
      render: formatDateTime,
    },
    {
      title: t('规则'),
      dataIndex: 'rule_name',
      width: 180,
      ellipsis: { showTitle: false },
      render: (name: string, event) => <>
        <Tooltip title={name} placement="topLeft"><span>{name}</span></Tooltip>
        {renderEventAction && <div>{renderEventAction(event)}</div>}
      </>,
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 100,
      render: (status: MonitorAlertEvent['status']) => status === 'firing'
        ? <StatusPill tone="danger" label="触发" pulse />
        : <StatusPill tone="success" label="恢复" pulse={false} />,
    },
    {
      title: t('级别'),
      dataIndex: 'severity',
      width: 80,
      responsive: ['sm'],
      render: (severity: AlertSeverity) => (
        <Tag color={SEVERITY_META[severity].color}>{t(SEVERITY_META[severity].label)}</Tag>
      ),
    },
    {
      title: t('指标值'),
      width: 210,
      render: (_, event) => (
        <span className="cell-mono">
          {metricMap.get(event.metric)?.title ?? event.metric}: {formatMetricValue(event.value, metricMap.get(event.metric)?.unit)}
        </span>
      ),
    },
    {
      title: t('通知'),
      dataIndex: 'notify_status',
      width: 100,
      responsive: ['md'],
      render: (status: string, event) => (
        <Tooltip title={event.notify_error || undefined}>
          <Tag color={NOTIFY_META[status]?.color}>{NOTIFY_META[status] ? t(NOTIFY_META[status].label) : status}</Tag>
        </Tooltip>
      ),
    },
    {
      title: t('处置认领'),
      dataIndex: 'ack_status',
      width: 140,
      responsive: ['md'],
      render: (status: string | undefined, event) => {
        const key = status || 'unacked'
        const meta = ACK_STATUS_META[key] ?? ACK_STATUS_META.unacked
        return (
          <Space size={4} wrap>
            <Tooltip title={event.ack_note || (event.ack_by_name ? t('值班人：{{n}}', { n: event.ack_by_name }) : undefined)}>
              <Tag color={meta.color}>{t(meta.label)}</Tag>
            </Tooltip>
            {onAck && hasPerm('system:alert:update') && (
              <Button
                type="link"
                size="small"
                icon={<CheckCircleOutlined />}
                style={{ padding: 0 }}
                onClick={() => {
                  setAckTarget(event)
                  setAckStatus((key === 'unacked' ? 'acked' : key) as AlertAckStatus)
                  setAckNote(event.ack_note || '')
                }}
              >
                {key === 'unacked' ? t('认领') : t('更新')}
              </Button>
            )}
          </Space>
        )
      },
    },
    {
      title: t('事件内容'),
      dataIndex: 'message',
      width: 260,
      ellipsis: { showTitle: false },
      responsive: ['lg'],
      render: (value: string) => <Tooltip title={value} placement="topLeft"><span>{value}</span></Tooltip>,
    },
  ]

  const compactEventColumns: ColumnsType<MonitorAlertEvent> = [
    {
      title: t('事件'),
      width: 202,
      render: (_, event) => {
        const metric = metricMap.get(event.metric)
        return (
          <div className="alert-event-compact-main">
            <Tooltip title={event.rule_name} placement="topLeft">
              <strong>{event.rule_name}</strong>
            </Tooltip>
            <span>{dayjs(event.created_at).format('MM-DD HH:mm:ss')}</span>
            <span className="cell-mono">
              {metric?.title ?? event.metric}: {formatMetricValue(event.value, metric?.unit)}
            </span>
            <Tooltip title={event.message} placement="topLeft">
              <span className="alert-event-compact-message">{event.message}</span>
            </Tooltip>
            {renderEventAction?.(event)}
          </div>
        )
      },
    },
    {
      title: t('状态'),
      width: 108,
      render: (_, event) => (
        <div className="alert-event-compact-state">
          {event.status === 'firing'
            ? <StatusPill tone="danger" label="触发" pulse />
            : <StatusPill tone="success" label="恢复" pulse={false} />}
          <Tag color={SEVERITY_META[event.severity].color}>{t(SEVERITY_META[event.severity].label)}</Tag>
          <Tooltip title={event.notify_error || undefined}>
            <Tag color={NOTIFY_META[event.notify_status]?.color}>
              {NOTIFY_META[event.notify_status] ? t(NOTIFY_META[event.notify_status].label) : event.notify_status}
            </Tag>
          </Tooltip>
        </div>
      ),
    },
  ]

  const eventColumns = compactTable ? compactEventColumns : desktopEventColumns

  return (
    <>
      {params.rule_id && <Alert type="info" showIcon title={t('当前筛选规则 ID：{{id}}', { id: params.rule_id })} action={<Button size="small" onClick={() => onParamsChange(defaultEventParams)}>{t('重置')}</Button>} />}
      <Card className="list-filter-card" variant="borderless">
        <Form
          form={filterForm}
          layout="inline"
          className="list-filter-form"
          onFinish={(values) => onParamsChange({ ...defaultEventParams, rule_id: params.rule_id, ...values })}
        >
          <Form.Item name="rule_name">
            <Input placeholder={t('规则名称')} prefix={<SearchOutlined />} allowClear />
          </Form.Item>
          <Form.Item name="status">
            <Select placeholder={t('事件状态')} allowClear options={[{ value: 'firing', label: t('触发') }, { value: 'resolved', label: t('恢复') }]} />
          </Form.Item>
          <Form.Item name="severity">
            <Select
              placeholder={t('级别')}
              allowClear
              options={Object.entries(SEVERITY_META).map(([value, meta]) => ({ value, label: t(meta.label) }))}
            />
          </Form.Item>
          <Form.Item name="notify_status">
            <Select
              placeholder={t('通知结果')}
              allowClear
              options={Object.entries(NOTIFY_META).map(([value, meta]) => ({ value, label: t(meta.label) }))}
            />
          </Form.Item>
          <Form.Item name="ack_status">
            <Select
              placeholder={t('认领状态')}
              allowClear
              options={Object.entries(ACK_STATUS_META).map(([value, meta]) => ({ value, label: t(meta.label) }))}
            />
          </Form.Item>
          <Form.Item className="list-filter-actions">
            <Space>
              <Button type="primary" htmlType="submit" icon={<SearchOutlined />}>{t('查询')}</Button>
              <Button
                icon={<ReloadOutlined />}
                onClick={() => {
                  filterForm.resetFields()
                  onParamsChange(defaultEventParams)
                }}
              >
                {t('重置')}
              </Button>
            </Space>
          </Form.Item>
        </Form>
      </Card>

      <Card className="list-main-card" variant="borderless">
        <TableToolbar
          title="告警事件"
          total={total}
          extra={<Button icon={<ReloadOutlined />} onClick={onRefresh}>{t('刷新')}</Button>}
        />
        {failed && (
          <Alert
            className="alert-list-state"
            type={loaded ? 'warning' : 'error'}
            showIcon
            title={loaded ? t('事件列表刷新失败，当前显示上次成功数据') : t('告警事件列表暂不可用')}
            action={(
              <Button size="small" icon={<ReloadOutlined />} onClick={onRefresh}>
                {t('重试')}
              </Button>
            )}
          />
        )}
        <Table
          rowKey="id"
          className="list-table"
          columns={eventColumns}
          dataSource={events}
          expandable={{ expandedRowRender: (event) => <Space orientation="vertical" style={{ overflowWrap: 'anywhere' }}>
            <span>{event.message}</span>
            {event.target && <span>{t('服务目标')}: {event.target}</span>}
            <span>{t('投递次数')}: {event.notify_attempts ?? 0}</span>
            <span>{t('成功渠道')}: {event.delivered_channels?.join(', ') || '—'}</span>
            <span>{t('下次重试')}: {event.next_notify_at ? formatDateTime(event.next_notify_at) : '—'}</span>
            {event.notify_error && <Alert type="warning" showIcon title={event.notify_error} />}
            {onRetry && event.notify_status === 'failed' && hasPerm('system:alert:evaluate') && <Button loading={retryingID === event.id} onClick={() => { void onRetry(event) }}>{t('重试通知')}</Button>}
            <span>{t('站内信成功表示通知服务已受理，语音受理不代表电话接通')}</span>
          </Space> }}
          loading={loading}
          tableLayout={compactTable ? 'fixed' : 'auto'}
          scroll={{ x: compactTable ? 310 : 'max-content' }}
          locale={{
            emptyText: <GlassEmpty text={failed && !loaded ? '告警事件暂不可用' : '暂无告警事件'} compact />,
          }}
          pagination={{
            total,
            current: params.page,
            pageSize: params.page_size,
            showSizeChanger: true,
            showTotal: (n) => t('共 {{n}} 条', { n }),
            onChange: (page, page_size) => onParamsChange({ ...params, page, page_size }),
          }}
        />
      </Card>
      <Modal
        title={t('告警事件认领与处置：{{name}}', { name: ackTarget?.rule_name ?? '' })}
        open={!!ackTarget}
        confirmLoading={ackSaving}
        okText={t('保存处置')}
        onCancel={() => setAckTarget(null)}
        onOk={async () => {
          if (!ackTarget || !onAck) return
          setAckSaving(true)
          try {
            await onAck(ackTarget, ackStatus, ackNote.trim())
            setAckTarget(null)
          } finally {
            setAckSaving(false)
          }
        }}
        destroyOnHidden
      >
        <Space orientation="vertical" size={12} style={{ width: '100%', marginTop: 8 }}>
          <div>
            <div style={{ marginBottom: 4, fontSize: 13 }}>{t('处置状态')}</div>
            <Select
              style={{ width: '100%' }}
              value={ackStatus}
              onChange={(v) => setAckStatus(v as AlertAckStatus)}
              options={Object.entries(ACK_STATUS_META).map(([value, meta]) => ({
                value,
                label: t(meta.label),
              }))}
            />
          </div>
          <div>
            <div style={{ marginBottom: 4, fontSize: 13 }}>{t('值班处置备注')}</div>
            <Input.TextArea
              rows={3}
              maxLength={1000}
              placeholder={t('记录根因定位、临时止损动作或关联变更单号（选填）')}
              value={ackNote}
              onChange={(e) => setAckNote(e.target.value)}
            />
          </div>
        </Space>
      </Modal>
    </>
  )
}
