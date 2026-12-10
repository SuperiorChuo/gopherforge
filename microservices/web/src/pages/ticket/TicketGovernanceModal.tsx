import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
} from 'antd'
import { DeleteOutlined, PlusOutlined, SaveOutlined } from '@ant-design/icons'
import { message } from '@/utils/feedback'
import {
  createTicketRoutingRule,
  deleteTicketRoutingRule,
  listTicketRoutingRules,
  listTicketSLAPolicies,
  PRIORITY_META,
  SOURCE_META,
  upsertTicketSLAPolicy,
  type TicketRoutingRule,
  type TicketSLAPolicyItem,
} from '@/api/ticket'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'

interface TicketGovernanceModalProps {
  open: boolean
  onClose: () => void
}

export default function TicketGovernanceModal({ open, onClose }: TicketGovernanceModalProps) {
  const { t } = useTranslation()
  const userMap = useUserNameMap()
  const userOptions = Object.entries(userMap).map(([id, name]) => ({ value: Number(id), label: name }))

  const [policies, setPolicies] = useState<TicketSLAPolicyItem[]>([])
  const [savingPriority, setSavingPriority] = useState<string | null>(null)
  const [rules, setRules] = useState<TicketRoutingRule[]>([])
  const [loading, setLoading] = useState(false)
  const [ruleForm] = Form.useForm()
  const [addingRule, setAddingRule] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [slaRes, ruleRes] = await Promise.all([
        listTicketSLAPolicies(),
        listTicketRoutingRules(),
      ])
      setPolicies(slaRes.list ?? [])
      setRules(ruleRes.list ?? [])
    } catch {
      // handled
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    if (open) void load()
  }, [open, load])

  const updatePolicyLocal = (priority: string, patch: Partial<TicketSLAPolicyItem>) => {
    setPolicies((prev) => prev.map((p) => (p.priority === priority ? { ...p, ...patch } : p)))
  }

  const handleSavePolicy = async (row: TicketSLAPolicyItem) => {
    setSavingPriority(row.priority)
    try {
      await upsertTicketSLAPolicy(row.priority, {
        frt_minutes: row.frt_minutes,
        resolution_minutes: row.resolution_minutes,
        business_hours_only: row.business_hours_only,
        escalate_to_user_id: row.escalate_to_user_id || 0,
        enabled: row.enabled,
      })
      message.success(t('SLA 策略已保存'))
    } catch {
      // handled
    } finally {
      setSavingPriority(null)
    }
  }

  const handleCreateRule = async () => {
    const values = await ruleForm.validateFields().catch(() => null)
    if (!values) return
    setAddingRule(true)
    try {
      await createTicketRoutingRule({
        name: values.name,
        priority_filter: values.priority_filter || '',
        category_filter: values.category_filter || '',
        source_filter: values.source_filter || '',
        keyword_contains: values.keyword_contains || '',
        assign_user_id: values.assign_user_id,
        sort: values.sort || 100,
        enabled: true,
      })
      ruleForm.resetFields()
      message.success(t('自动分单规则已创建'))
      void load()
    } catch {
      // handled
    } finally {
      setAddingRule(false)
    }
  }

  const handleDeleteRule = async (id: number) => {
    try {
      await deleteTicketRoutingRule(id)
      message.success(t('规则已删除'))
      void load()
    } catch {
      // handled
    }
  }

  return (
    <Modal
      title={t('SLA 策略与自动分单规则')}
      open={open}
      onCancel={onClose}
      footer={null}
      width="min(880px, calc(100vw - 32px))"
      destroyOnHidden
    >
      <Tabs
        items={[
          {
            key: 'sla',
            label: t('多租户 SLA 策略'),
            children: (
              <Table
                rowKey="priority"
                size="small"
                loading={loading}
                pagination={false}
                dataSource={policies}
                scroll={{ x: 760 }}
                columns={[
                  {
                    title: t('优先级'),
                    dataIndex: 'priority',
                    width: 90,
                    render: (p: string) => {
                      const meta = PRIORITY_META[p]
                      return <Tag color={meta?.color}>{meta ? t(meta.label) : p}</Tag>
                    },
                  },
                  {
                    title: t('首次响应 (分)'),
                    width: 120,
                    render: (_, r) => (
                      <InputNumber
                        min={0}
                        max={10080}
                        size="small"
                        value={r.frt_minutes}
                        onChange={(v) => updatePolicyLocal(r.priority, { frt_minutes: v ?? 0 })}
                      />
                    ),
                  },
                  {
                    title: t('解决时限 (分)'),
                    width: 125,
                    render: (_, r) => (
                      <InputNumber
                        min={0}
                        max={43200}
                        size="small"
                        value={r.resolution_minutes}
                        onChange={(v) => updatePolicyLocal(r.priority, { resolution_minutes: v ?? 0 })}
                      />
                    ),
                  },
                  {
                    title: t('仅工作日历'),
                    width: 95,
                    render: (_, r) => (
                      <Switch
                        size="small"
                        checked={r.business_hours_only}
                        onChange={(v) => updatePolicyLocal(r.priority, { business_hours_only: v })}
                      />
                    ),
                  },
                  {
                    title: t('超时升级人'),
                    width: 165,
                    render: (_, r) => (
                      <Select
                        size="small"
                        allowClear
                        showSearch
                        optionFilterProp="label"
                        style={{ width: 145 }}
                        placeholder={t('不升级')}
                        value={r.escalate_to_user_id || undefined}
                        options={userOptions}
                        onChange={(v) => updatePolicyLocal(r.priority, { escalate_to_user_id: v ?? 0 })}
                      />
                    ),
                  },
                  {
                    title: t('启用'),
                    width: 65,
                    render: (_, r) => (
                      <Switch
                        size="small"
                        checked={r.enabled}
                        onChange={(v) => updatePolicyLocal(r.priority, { enabled: v })}
                      />
                    ),
                  },
                  {
                    title: t('操作'),
                    width: 85,
                    render: (_, r) => (
                      <Button
                        size="small"
                        type="primary"
                        icon={<SaveOutlined />}
                        loading={savingPriority === r.priority}
                        onClick={() => { void handleSavePolicy(r) }}
                      >
                        {t('保存')}
                      </Button>
                    ),
                  },
                ]}
              />
            ),
          },
          {
            key: 'routing',
            label: t('自动分单规则'),
            children: (
              <Space direction="vertical" size={14} style={{ width: '100%' }}>
                <Form form={ruleForm} layout="inline" style={{ rowGap: 8 }}>
                  <Form.Item name="name" rules={[{ required: true, message: t('名称') }]}>
                    <Input placeholder={t('规则名称')} style={{ width: 140 }} />
                  </Form.Item>
                  <Form.Item name="priority_filter">
                    <Select
                      allowClear
                      placeholder={t('优先级')}
                      style={{ width: 100 }}
                      options={Object.entries(PRIORITY_META).map(([k, v]) => ({ value: k, label: t(v.label) }))}
                    />
                  </Form.Item>
                  <Form.Item name="source_filter">
                    <Select
                      allowClear
                      placeholder={t('来源')}
                      style={{ width: 105 }}
                      options={Object.entries(SOURCE_META).map(([k, v]) => ({ value: k, label: t(v) }))}
                    />
                  </Form.Item>
                  <Form.Item name="keyword_contains">
                    <Input placeholder={t('标题/描述关键词')} style={{ width: 140 }} />
                  </Form.Item>
                  <Form.Item name="assign_user_id" rules={[{ required: true, message: t('指派人') }]}>
                    <Select
                      showSearch
                      optionFilterProp="label"
                      placeholder={t('自动指派人')}
                      style={{ width: 135 }}
                      options={userOptions}
                    />
                  </Form.Item>
                  <Form.Item>
                    <Button type="primary" icon={<PlusOutlined />} loading={addingRule} onClick={() => { void handleCreateRule() }}>
                      {t('添加')}
                    </Button>
                  </Form.Item>
                </Form>

                <Table
                  rowKey="id"
                  size="small"
                  loading={loading}
                  pagination={false}
                  dataSource={rules}
                  columns={[
                    { title: t('名称'), dataIndex: 'name' },
                    {
                      title: t('匹配条件'),
                      render: (_, r) => (
                        <Space size={4} wrap>
                          {r.priority_filter && <Tag color="orange">{r.priority_filter}</Tag>}
                          {r.source_filter && <Tag color="blue">{r.source_filter}</Tag>}
                          {r.category_filter && <Tag color="purple">{r.category_filter}</Tag>}
                          {r.keyword_contains && <Tag>{t('含「{{kw}}」', { kw: r.keyword_contains })}</Tag>}
                          {!r.priority_filter && !r.source_filter && !r.category_filter && !r.keyword_contains && (
                            <Tag>{t('全部兜底')}</Tag>
                          )}
                        </Space>
                      ),
                    },
                    {
                      title: t('指派负责人'),
                      dataIndex: 'assign_user_id',
                      render: (uid: number) => displayUserName(userMap, uid),
                    },
                    {
                      title: t('操作'),
                      width: 70,
                      render: (_, r) => (
                        <Popconfirm title={t('删除该规则？')} onConfirm={() => { void handleDeleteRule(r.id) }}>
                          <Button type="link" danger size="small" icon={<DeleteOutlined />} />
                        </Popconfirm>
                      ),
                    },
                  ]}
                />
              </Space>
            ),
          },
        ]}
      />
    </Modal>
  )
}
