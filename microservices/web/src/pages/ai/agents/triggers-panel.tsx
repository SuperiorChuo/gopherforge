import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Form, Input, InputNumber, Modal, Popconfirm, Select, Space, Switch, Table, Tag, Typography } from 'antd'
import { CopyOutlined, DeleteOutlined, PlayCircleOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons'
import { message } from '@/utils/feedback'
import {
  createAgentTrigger,
  deleteAgentTrigger,
  fireAgentTrigger,
  listAgentTriggers,
  updateAgentTrigger,
  type AgentDefinition,
  type AgentTrigger,
} from '@/api/ai/agent'
import GlassEmpty from '@/components/common/GlassEmpty'
import { copyToClipboard } from '@/utils/clipboard'
import { formatDateTime } from '@/utils/format'

const { Text } = Typography

interface AgentTriggersPanelProps {
  agents: AgentDefinition[]
  canWrite: boolean
  canRun: boolean
  onSelectRun: (runId: number) => void
}

export default function AgentTriggersPanel({
  agents,
  canWrite,
  canRun,
  onSelectRun,
}: AgentTriggersPanelProps) {
  const { t } = useTranslation()
  const [list, setList] = useState<AgentTrigger[]>([])
  const [loading, setLoading] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [firingId, setFiringId] = useState<number | null>(null)
  const [form] = Form.useForm()
  const watchType = Form.useWatch('trigger_type', form) || 'schedule'

  const agentMap = useMemo(() => {
    const m = new Map<number, AgentDefinition>()
    for (const a of agents) m.set(a.id, a)
    return m
  }, [agents])

  const reqIdRef = useRef(0)

  const load = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await listAgentTriggers()
      if (reqId === reqIdRef.current) setList(res.list ?? [])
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

  const handleCreate = async () => {
    const v = await form.validateFields().catch(() => null)
    if (!v) return
    setSaving(true)
    try {
      await createAgentTrigger({
        agent_id: v.agent_id,
        name: v.name,
        description: v.description || '',
        trigger_type: v.trigger_type,
        interval_minutes: v.trigger_type === 'schedule' ? v.interval_minutes || 60 : 0,
        input_template: v.input_template || '',
        enabled: true,
      })
      message.success(t('触发器已创建'))
      setCreateOpen(false)
      form.resetFields()
      void load()
    } catch {
      // handled
    } finally {
      setSaving(false)
    }
  }

  const handleToggle = async (row: AgentTrigger, enabled: boolean) => {
    try {
      await updateAgentTrigger(row.id, { enabled })
      message.success(enabled ? t('触发器已启用') : t('触发器已停用'))
      void load()
    } catch {
      // handled
    }
  }

  const handleFire = async (row: AgentTrigger) => {
    setFiringId(row.id)
    try {
      const res = await fireAgentTrigger(row.id, '{"source":"manual_test"}')
      message.success(t('已触发运行 Run #{{id}}', { id: res.run.id }))
      void load()
      onSelectRun(res.run.id)
    } catch {
      // handled
    } finally {
      setFiringId(null)
    }
  }

  const handleDelete = async (id: number) => {
    try {
      await deleteAgentTrigger(id)
      message.success(t('触发器已删除'))
      void load()
    } catch {
      // handled
    }
  }

  const copyWebhookCurl = (row: AgentTrigger) => {
    if (!row.webhook_token) return
    const url = `${window.location.origin}/api/v1/ai/gateway/webhooks/triggers/${row.webhook_token}`
    const cmd = `curl -X POST "${url}" -H "Content-Type: application/json" -d '{"event":"alert","detail":"check"}'`
    void copyToClipboard(cmd).then((ok) =>
      ok ? message.success(t('已复制 Webhook 调用命令')) : message.error(t('复制失败')),
    )
  }

  return (
    <Space orientation="vertical" size={14} style={{ width: '100%' }}>
      <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
        <Text type="secondary">
          {t('支持按固定周期定时调度，或生成免 JWT 的独立 Webhook 入口由外部监控/业务系统触发 Agent 运行。')}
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
                form.setFieldsValue({ trigger_type: 'schedule', interval_minutes: 60 })
                setCreateOpen(true)
              }}
            >
              {t('新建触发器')}
            </Button>
          )}
        </Space>
      </Space>

      <Table<AgentTrigger>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={list}
        pagination={false}
        locale={{ emptyText: <GlassEmpty text={t('暂无触发器，点击右上角新建定时或 Webhook 触发器')} compact /> }}
        scroll={{ x: 920 }}
        columns={[
          { title: t('名称'), dataIndex: 'name', width: 160 },
          {
            title: t('目标 Agent'),
            dataIndex: 'agent_id',
            width: 140,
            render: (id: number) => agentMap.get(id)?.name || `Agent #${id}`,
          },
          {
            title: t('类型 / 策略'),
            width: 170,
            render: (_, r) =>
              r.trigger_type === 'webhook' ? (
                <Space size={4}>
                  <Tag color="purple" variant="filled">Webhook</Tag>
                  <Button size="small" type="link" icon={<CopyOutlined />} style={{ padding: 0 }} onClick={() => copyWebhookCurl(r)}>
                    {t('复制 curl')}
                  </Button>
                </Space>
              ) : (
                <Tag color="blue" variant="filled">
                  {t('每 {{n}} 分钟', { n: r.interval_minutes })}
                </Tag>
              ),
          },
          {
            title: t('触发次数 / 最近运行'),
            width: 185,
            render: (_, r) => (
              <Space size={6} wrap>
                <Tag variant="filled">{t('{{n}} 次', { n: r.trigger_count })}</Tag>
                {r.last_run_id ? (
                  <Button size="small" type="link" style={{ padding: 0 }} onClick={() => onSelectRun(r.last_run_id!)}>
                    Run #{r.last_run_id}
                  </Button>
                ) : (
                  <Text type="secondary">—</Text>
                )}
              </Space>
            ),
          },
          {
            title: t('下次/上次执行'),
            width: 165,
            render: (_, r) => (
              <Text type="secondary" style={{ fontSize: 12 }}>
                {r.trigger_type === 'schedule' && r.next_run_at
                  ? `${t('下次')} ${formatDateTime(r.next_run_at)}`
                  : r.last_triggered_at
                    ? `${t('上次')} ${formatDateTime(r.last_triggered_at)}`
                    : '—'}
              </Text>
            ),
          },
          {
            title: t('启用'),
            width: 70,
            render: (_, r) => (
              <Switch
                size="small"
                checked={r.enabled}
                disabled={!canWrite}
                onChange={(checked) => void handleToggle(r, checked)}
              />
            ),
          },
          {
            title: t('操作'),
            width: 130,
            fixed: 'right' as const,
            render: (_, r) => (
              <Space size={4}>
                {canRun && (
                  <Button
                    size="small"
                    type="link"
                    icon={<PlayCircleOutlined />}
                    loading={firingId === r.id}
                    onClick={() => void handleFire(r)}
                  >
                    {t('测试触发')}
                  </Button>
                )}
                {canWrite && (
                  <Popconfirm title={t('确认删除该触发器？')} onConfirm={() => void handleDelete(r.id)}>
                    <Button size="small" danger type="text" icon={<DeleteOutlined />} />
                  </Popconfirm>
                )}
              </Space>
            ),
          },
        ]}
      />

      <Modal
        title={t('新建 Agent 触发器')}
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => void handleCreate()}
        confirmLoading={saving}
        destroyOnHidden
        width={560}
      >
        <Form form={form} layout="vertical" style={{ marginTop: 12 }}>
          <Form.Item name="agent_id" label={t('目标 Agent')} rules={[{ required: true, message: t('请选择 Agent') }]}>
            <Select
              placeholder={t('选择已发布版本的 Agent')}
              options={agents.map((a) => ({ value: a.id, label: `${a.name} (${a.agent_key})` }))}
            />
          </Form.Item>
          <Form.Item name="name" label={t('触发器名称')} rules={[{ required: true, message: t('请填写名称') }]}>
            <Input placeholder={t('如：每日巡检汇总 / 告警 Webhook 触发')} />
          </Form.Item>
          <Space wrap size={14}>
            <Form.Item name="trigger_type" label={t('触发方式')}>
              <Select
                style={{ width: 160 }}
                options={[
                  { value: 'schedule', label: t('定时调度') },
                  { value: 'webhook', label: t('外部 Webhook') },
                ]}
              />
            </Form.Item>
            {watchType === 'schedule' && (
              <Form.Item name="interval_minutes" label={t('执行间隔（分钟）')}>
                <InputNumber min={5} max={10080} step={15} style={{ width: 140 }} />
              </Form.Item>
            )}
          </Space>
          <Form.Item
            name="input_template"
            label={t('输入指令模板')}
            extra={t('Webhook 场景支持使用 {{payload}} 占位符自动注入外部请求体。')}
          >
            <Input.TextArea rows={4} placeholder={t('请分析以下告警事件并给出排查建议：\n{{payload}}')} />
          </Form.Item>
        </Form>
      </Modal>
    </Space>
  )
}
