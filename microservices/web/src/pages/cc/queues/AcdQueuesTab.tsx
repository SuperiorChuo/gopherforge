import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Badge,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import {
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
  ReloadOutlined,
  TeamOutlined,
} from '@ant-design/icons'
import {
  createAcdQueue,
  deleteAcdQueue,
  getAcdQueueStats,
  getAcdWallboard,
  listAcdQueues,
  parseAcdQueueUpdatedEvent,
  updateAcdQueue,
  type AcdOverflowAction,
  type AcdQueue,
  type AcdQueuePayload,
  type AcdQueueStats,
  type AcdQueueStrategy,
} from '@/api/cc'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill from '@/components/common/StatusPill'
import TableRowActions from '@/components/common/TableRowActions'
import { FluidToggle } from '@/components/dinggao'
import { subscribeCcEvents, type CcCallEvent } from '@/utils/ccSocket'
import { message } from '@/utils/feedback'

const { Text } = Typography

const ACD_STRATEGY_META: Record<AcdQueueStrategy, { label: string; color: string }> = {
  longest_idle: { label: '最长空闲', color: 'blue' },
  skill_weighted: { label: '技能加权', color: 'purple' },
  round_robin: { label: '轮询', color: 'cyan' },
  sticky_first: { label: '熟客优先', color: 'gold' },
}

const ACD_OVERFLOW_META: Record<AcdOverflowAction, { label: string; color: string }> = {
  voicemail: { label: '语音信箱', color: 'geekblue' },
  callback: { label: '回拨', color: 'green' },
  im: { label: '转 IM', color: 'cyan' },
  queue: { label: '溢出队列', color: 'orange' },
  hangup: { label: '挂断', color: 'default' },
}

interface SoundOption {
  path: string
  name: string
  group: string
}

interface AcdQueuesTabProps {
  compactActions: boolean
  soundOptions: SoundOption[]
  onQueuesChanged?: (queues: AcdQueue[]) => void
}

export default function AcdQueuesTab({
  compactActions,
  soundOptions,
  onQueuesChanged,
}: AcdQueuesTabProps) {
  const { t } = useTranslation()
  const [queues, setQueues] = useState<AcdQueue[]>([])
  const [statsMap, setStatsMap] = useState<Record<number, AcdQueueStats>>({})
  const [loading, setLoading] = useState(false)
  const [modalOpen, setModalOpen] = useState(false)
  const [editing, setEditing] = useState<AcdQueue | null>(null)
  const [saving, setSaving] = useState(false)
  const [form] = Form.useForm<AcdQueuePayload>()
  const reqIdRef = useRef(0)

  const loadData = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const [queueRes, wallboardRes] = await Promise.all([
        listAcdQueues(),
        getAcdWallboard({ silent: true }).catch(() => null),
      ])
      if (reqId !== reqIdRef.current) return
      const list = queueRes.list ?? []
      setQueues(list)
      onQueuesChanged?.(list)

      const nextStats: Record<number, AcdQueueStats> = {}
      for (const s of wallboardRes?.queues ?? []) {
        nextStats[s.queue_id] = s
      }
      const missingIds = list.map((q) => q.id).filter((id) => !nextStats[id])
      if (missingIds.length > 0) {
        const fetched = await Promise.all(
          missingIds.map((id) => getAcdQueueStats(id, { silent: true }).catch(() => null)),
        )
        if (reqId !== reqIdRef.current) return
        for (const st of fetched) {
          if (st) nextStats[st.queue_id] = st
        }
      }
      setStatsMap(nextStats)
    } catch {
      if (reqId === reqIdRef.current) message.error(t('获取分布式 ACD 队列失败'))
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [onQueuesChanged, t])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadData()
    })
    return () => {
      alive = false
      reqIdRef.current += 1
    }
  }, [loadData])

  useEffect(() => {
    const unsub = subscribeCcEvents((ev: CcCallEvent) => {
      if (ev.type !== 'acd.queue.updated') return
      const stats = parseAcdQueueUpdatedEvent(ev)
      if (!stats) return
      setStatsMap((prev) => ({ ...prev, [stats.queue_id]: stats }))
    })
    return unsub
  }, [])

  const openCreate = () => {
    setEditing(null)
    form.resetFields()
    form.setFieldsValue({
      strategy: 'longest_idle',
      service_level_sec: 20,
      max_wait_sec: 180,
      ring_timeout_sec: 25,
      wrap_up_sec: 15,
      sticky_agent_days: 7,
      overflow_action: 'voicemail',
      enabled: true,
    })
    setModalOpen(true)
  }

  const openEdit = (row: AcdQueue) => {
    setEditing(row)
    form.setFieldsValue({
      name: row.name,
      code: row.code,
      strategy: (row.strategy as AcdQueueStrategy) || 'longest_idle',
      service_level_sec: row.service_level_sec ?? 20,
      max_wait_sec: row.max_wait_sec ?? 180,
      ring_timeout_sec: row.ring_timeout_sec ?? 25,
      wrap_up_sec: row.wrap_up_sec ?? 15,
      sticky_agent_days: row.sticky_agent_days ?? 0,
      overflow_action: (row.overflow_action as AcdOverflowAction) || 'hangup',
      overflow_target: row.overflow_target || '',
      moh_prompt: row.moh_prompt || undefined,
      enabled: row.enabled !== false,
      description: row.description || '',
    })
    setModalOpen(true)
  }

  const handleSave = async (values: AcdQueuePayload) => {
    setSaving(true)
    try {
      const payload: AcdQueuePayload = {
        ...values,
        name: values.name.trim(),
        code: values.code?.trim() || undefined,
        overflow_target: values.overflow_target?.trim() || '',
        moh_prompt: values.moh_prompt?.trim() || '',
        description: values.description?.trim() || '',
      }
      if (editing) {
        await updateAcdQueue(editing.id, payload)
        message.success(t('队列 {{name}} 已更新', { name: payload.name }))
      } else {
        await createAcdQueue(payload)
        message.success(t('分布式 ACD 队列已创建'))
      }
      setModalOpen(false)
      void loadData()
    } catch (e) {
      message.error((e as Error)?.message || t('保存队列失败'))
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async (row: AcdQueue) => {
    try {
      await deleteAcdQueue(row.id)
      message.success(t('队列 {{name}} 已删除', { name: row.name }))
      void loadData()
    } catch (e) {
      message.error((e as Error)?.message || t('删除队列失败'))
    }
  }

  const columns: ColumnsType<AcdQueue> = [
    {
      title: t('队列名称'),
      dataIndex: 'name',
      width: 210,
      render: (v: string, row) => (
        <div>
          <Space size={6}>
            <TeamOutlined />
            <Text strong>{v}</Text>
          </Space>
          {row.code && (
            <div>
              <span className="cell-mono cell-dim" style={{ fontSize: 12 }}>
                {row.code}
              </span>
            </div>
          )}
        </div>
      ),
    },
    {
      title: t('派单策略'),
      dataIndex: 'strategy',
      width: 120,
      render: (v: string) => {
        const meta = ACD_STRATEGY_META[v as AcdQueueStrategy]
        return (
          <Tag color={meta?.color || 'default'} variant="filled">
            {meta ? t(meta.label) : v}
          </Tag>
        )
      },
    },
    {
      title: t('服务目标与等待'),
      key: 'sla',
      width: 200,
      render: (_, row) => (
        <Space size={4} wrap>
          <Tag variant="filled">{t('SLA {{s}}秒', { s: row.service_level_sec ?? 20 })}</Tag>
          <Tag variant="filled">{t('上限 {{s}}秒', { s: row.max_wait_sec ?? 180 })}</Tag>
          {(row.sticky_agent_days ?? 0) > 0 && (
            <Tag color="gold" variant="filled">
              {t('熟客 {{d}}天', { d: row.sticky_agent_days })}
            </Tag>
          )}
        </Space>
      ),
    },
    {
      title: t('溢出策略'),
      dataIndex: 'overflow_action',
      width: 160,
      render: (v: string, row) => {
        const meta = ACD_OVERFLOW_META[v as AcdOverflowAction]
        return (
          <Space size={4} wrap>
            <Tag color={meta?.color || 'default'} variant="filled">
              {meta ? t(meta.label) : v || t('挂断')}
            </Tag>
            {row.overflow_target && (
              <span className="cell-mono cell-dim" style={{ fontSize: 12 }}>
                → {row.overflow_target}
              </span>
            )}
          </Space>
        )
      },
    },
    {
      title: t('实时排队'),
      key: 'waiting',
      width: 140,
      render: (_, row) => {
        const st = statsMap[row.id]
        const waiting = st?.waiting_count ?? 0
        const ready = st?.ready_agents ?? 0
        const busy = st?.busy_agents ?? 0
        return (
          <Space orientation="vertical" size={2}>
            <Space size={6}>
              {waiting > 0 ? (
                <Badge count={waiting} color="volcano" />
              ) : (
                <span className="cell-dim">0</span>
              )}
              <span className="cell-dim" style={{ fontSize: 12 }}>
                {t('排队中')}
              </span>
            </Space>
            <span className="cell-dim" style={{ fontSize: 11, fontVariantNumeric: 'tabular-nums' }}>
              {t('就绪 {{r}} · 忙碌 {{b}}', { r: ready, b: busy })}
            </span>
          </Space>
        )
      },
    },
    {
      title: t('实时 SL% / 放弃率%'),
      key: 'kpi',
      width: 190,
      render: (_, row) => {
        const st = statsMap[row.id]
        if (!st) return <span className="cell-dim">—</span>
        const slColor = st.service_level_pct >= 85 ? 'success' : st.service_level_pct >= 70 ? 'warning' : 'error'
        const abColor = st.abandon_rate_pct >= 5 ? 'error' : st.abandon_rate_pct >= 3 ? 'warning' : 'success'
        return (
          <Space size={6} wrap>
            <Tag color={slColor} variant="filled">
              SL {st.service_level_pct.toFixed(1)}%
            </Tag>
            <Tag color={abColor} variant="filled">
              {t('放弃')} {st.abandon_rate_pct.toFixed(1)}%
            </Tag>
          </Space>
        )
      },
    },
    {
      title: t('状态'),
      dataIndex: 'enabled',
      width: 96,
      render: (v: boolean) =>
        v !== false ? (
          <StatusPill tone="success" label="启用" />
        ) : (
          <StatusPill tone="muted" label="禁用" />
        ),
    },
    {
      title: t('操作'),
      key: 'action',
      width: compactActions ? 48 : 110,
      align: 'center',
      fixed: 'right',
      render: (_, row) => (
        <TableRowActions
          menuOnly={compactActions}
          maxInline={2}
          ariaLabel={t('更多操作：{{name}}', { name: row.name })}
          actions={[
            {
              key: 'edit',
              label: t('编辑'),
              icon: <EditOutlined />,
              onClick: () => openEdit(row),
            },
            {
              key: 'delete',
              label: t('删除'),
              icon: <DeleteOutlined />,
              danger: true,
              confirm: t('确认删除队列 {{name}}？', { name: row.name }),
              onClick: () => {
                void handleDelete(row)
              },
            },
          ]}
        />
      ),
    },
  ]

  return (
    <div>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12, gap: 8, flexWrap: 'wrap' }}>
        <Text type="secondary" style={{ fontSize: 13 }}>
          {t('基于 Redis + Go 分布式路由引擎，支持技能加权、熟客粘性、多渠道并发门禁与实时 SLA 监控')}
        </Text>
        <Space size={8}>
          <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
            {t('新建 ACD 队列')}
          </Button>
          <Button icon={<ReloadOutlined />} onClick={() => void loadData()}>
            {t('刷新')}
          </Button>
        </Space>
      </div>

      <Table<AcdQueue>
        rowKey="id"
        className="list-table"
        columns={columns}
        dataSource={queues}
        loading={loading}
        pagination={false}
        scroll={{ x: 1120 }}
        locale={{ emptyText: <GlassEmpty text="暂无分布式 ACD 队列，点击右上角新建" compact /> }}
      />

      <Modal
        title={editing ? t('编辑队列：{{name}}', { name: editing.name }) : t('新建 ACD 队列')}
        open={modalOpen}
        onCancel={() => setModalOpen(false)}
        onOk={() => form.submit()}
        confirmLoading={saving}
        okText={editing ? t('保存') : t('新建')}
        destroyOnHidden
        width={600}
      >
        <Form form={form} layout="vertical" onFinish={handleSave} style={{ marginTop: 8 }}>
          <Space size={16} style={{ display: 'flex' }} align="start">
            <Form.Item
              name="name"
              label={t('队列名称')}
              style={{ flex: 1 }}
              rules={[{ required: true, message: t('请输入队列名') }]}
            >
              <Input maxLength={64} placeholder={t('例如：VIP 技术支持队列')} />
            </Form.Item>
            <Form.Item
              name="code"
              label={t('队列编码')}
              style={{ flex: 1 }}
              tooltip={t('租户内唯一，留空将按名称自动生成')}
              rules={[{ pattern: /^[a-z0-9_-]{0,48}$/, message: t('仅支持小写字母、数字、下划线和连字符') }]}
            >
              <Input maxLength={48} placeholder={t('如 vip_support')} disabled={!!editing} />
            </Form.Item>
          </Space>

          <Space size={16} style={{ display: 'flex' }} align="start">
            <Form.Item name="strategy" label={t('派单策略')} style={{ flex: 1 }}>
              <Select
                options={Object.entries(ACD_STRATEGY_META).map(([value, meta]) => ({
                  value,
                  label: t(meta.label),
                }))}
              />
            </Form.Item>
            <Form.Item name="enabled" label={t('状态')} valuePropName="checked" style={{ width: 120 }}>
              <FluidToggle size="md" ariaLabel={t('启用')} />
            </Form.Item>
          </Space>

          <Space size={12} style={{ display: 'flex' }} align="start">
            <Form.Item name="service_level_sec" label={t('SL 目标(秒)')} style={{ flex: 1 }}>
              <InputNumber min={5} max={300} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="max_wait_sec" label={t('最大等待(秒)')} style={{ flex: 1 }}>
              <InputNumber min={10} max={3600} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="ring_timeout_sec" label={t('振铃超时(秒)')} style={{ flex: 1 }}>
              <InputNumber min={5} max={120} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="wrap_up_sec" label={t('话后处理(秒)')} style={{ flex: 1 }}>
              <InputNumber min={0} max={600} style={{ width: '100%' }} />
            </Form.Item>
          </Space>

          <Space size={16} style={{ display: 'flex' }} align="start">
            <Form.Item
              name="sticky_agent_days"
              label={t('熟客粘性天数')}
              tooltip={t('近期服务过该客户的坐席优先接听（0 表示关闭）')}
              style={{ width: 160 }}
            >
              <InputNumber min={0} max={90} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item name="overflow_action" label={t('超时溢出动作')} style={{ width: 160 }}>
              <Select
                options={Object.entries(ACD_OVERFLOW_META).map(([value, meta]) => ({
                  value,
                  label: t(meta.label),
                }))}
              />
            </Form.Item>
            <Form.Item
              name="overflow_target"
              label={t('溢出目标（可选）')}
              tooltip={t('如溢出队列编码、IM 技能组或语音信箱分机')}
              style={{ flex: 1 }}
            >
              <Input maxLength={128} placeholder={t('如 fallback_queue 或 1001')} />
            </Form.Item>
          </Space>

          <Form.Item name="moh_prompt" label={t('排队等待音乐')}>
            <Select allowClear placeholder={t('默认（moh 流：全部上传曲目循环）')}>
              {soundOptions.map((f) => (
                <Select.Option key={f.path} value={f.path}>
                  {f.name}
                  <span className="cell-dim"> · {t(f.group)}</span>
                </Select.Option>
              ))}
            </Select>
          </Form.Item>

          <Form.Item name="description" label={t('描述')}>
            <Input.TextArea rows={2} maxLength={256} placeholder={t('可选：队列适用场景或路由说明')} />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  )
}
