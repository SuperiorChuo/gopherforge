import { useCallback, useEffect, useRef, useState } from 'react'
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
  createTicketMacro,
  createTicketRoutingRule,
  createTicketTemplate,
  deleteTicketMacro,
  deleteTicketRoutingRule,
  deleteTicketTemplate,
  listTicketMacros,
  listTicketRoutingRules,
  listTicketSLAPolicies,
  listTicketTemplates,
  PRIORITY_META,
  SOURCE_META,
  STATUS_META,
  TICKET_CATEGORIES,
  upsertTicketSLAPolicy,
  type TicketMacro,
  type TicketRoutingRule,
  type TicketSLAPolicyItem,
  type TicketTemplate,
} from '@/api/ticket'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'

interface TicketGovernanceModalProps {
  open: boolean
  onClose: () => void
  onCatalogChanged?: () => void
}

export default function TicketGovernanceModal({ open, onClose, onCatalogChanged }: TicketGovernanceModalProps) {
  const { t } = useTranslation()
  const userMap = useUserNameMap()
  const userOptions = Object.entries(userMap).map(([id, name]) => ({ value: Number(id), label: name }))
  const categoryOptions = TICKET_CATEGORIES.map((c) => ({ value: c, label: t(c) }))

  const [policies, setPolicies] = useState<TicketSLAPolicyItem[]>([])
  const [savingPriority, setSavingPriority] = useState<string | null>(null)
  const [rules, setRules] = useState<TicketRoutingRule[]>([])
  const [templates, setTemplates] = useState<TicketTemplate[]>([])
  const [macros, setMacros] = useState<TicketMacro[]>([])
  const [loading, setLoading] = useState(false)

  const [ruleForm] = Form.useForm()
  const [tplForm] = Form.useForm()
  const [macroForm] = Form.useForm()
  const [addingRule, setAddingRule] = useState(false)
  const [addingTpl, setAddingTpl] = useState(false)
  const [addingMacro, setAddingMacro] = useState(false)

  const reqIdRef = useRef(0)

  const load = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const [slaRes, ruleRes, tplRes, macroRes] = await Promise.all([
        listTicketSLAPolicies(),
        listTicketRoutingRules(),
        listTicketTemplates(false),
        listTicketMacros(),
      ])
      if (reqId !== reqIdRef.current) return
      setPolicies(slaRes.list ?? [])
      setRules(ruleRes.list ?? [])
      setTemplates(tplRes.list ?? [])
      setMacros(macroRes.list ?? [])
    } catch {
      // handled
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [])

  useEffect(() => {
    if (!open) return
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void load()
    })
    return () => {
      alive = false
      reqIdRef.current += 1
    }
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

  const handleCreateTemplate = async () => {
    const v = await tplForm.validateFields().catch(() => null)
    if (!v) return
    setAddingTpl(true)
    try {
      await createTicketTemplate({
        name: v.name,
        default_title: v.default_title || '',
        default_body: v.default_body || '',
        default_priority: v.default_priority || 'normal',
        default_category: v.default_category || '',
        default_tags: v.default_tags || [],
        default_assignee_id: v.default_assignee_id || 0,
        enabled: true,
      })
      tplForm.resetFields()
      message.success(t('工单模板已创建'))
      onCatalogChanged?.()
      void load()
    } catch {
      // handled
    } finally {
      setAddingTpl(false)
    }
  }

  const handleDeleteTemplate = async (id: number) => {
    try {
      await deleteTicketTemplate(id)
      message.success(t('模板已删除'))
      onCatalogChanged?.()
      void load()
    } catch {
      // handled
    }
  }

  const handleCreateMacro = async () => {
    const v = await macroForm.validateFields().catch(() => null)
    if (!v) return
    setAddingMacro(true)
    try {
      await createTicketMacro({
        name: v.name,
        reply_content: v.reply_content || '',
        is_internal: !!v.is_internal,
        set_status: v.set_status || '',
        set_priority: v.set_priority || '',
        set_category: v.set_category || '',
        add_tags: v.add_tags || [],
        assign_user_id: v.assign_user_id || 0,
        scope: v.scope || 'team',
      })
      macroForm.resetFields()
      message.success(t('快捷宏已创建'))
      onCatalogChanged?.()
      void load()
    } catch {
      // handled
    } finally {
      setAddingMacro(false)
    }
  }

  const handleDeleteMacro = async (id: number) => {
    try {
      await deleteTicketMacro(id)
      message.success(t('快捷宏已删除'))
      onCatalogChanged?.()
      void load()
    } catch {
      // handled
    }
  }

  return (
    <Modal
      title={t('工单治理中心（SLA / 分单 / 模板 / 快捷宏）')}
      open={open}
      onCancel={onClose}
      footer={null}
      width="min(960px, calc(100vw - 32px))"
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
              <Space orientation="vertical" size={14} style={{ width: '100%' }}>
                <Form form={ruleForm} layout="inline" style={{ rowGap: 8 }}>
                  <Form.Item name="name" rules={[{ required: true, message: t('名称') }]}>
                    <Input placeholder={t('规则名称')} style={{ width: 135 }} />
                  </Form.Item>
                  <Form.Item name="priority_filter">
                    <Select
                      allowClear
                      placeholder={t('优先级')}
                      style={{ width: 95 }}
                      options={Object.entries(PRIORITY_META).map(([k, v]) => ({ value: k, label: t(v.label) }))}
                    />
                  </Form.Item>
                  <Form.Item name="category_filter">
                    <Select allowClear placeholder={t('分类')} style={{ width: 110 }} options={categoryOptions} />
                  </Form.Item>
                  <Form.Item name="source_filter">
                    <Select
                      allowClear
                      placeholder={t('来源')}
                      style={{ width: 100 }}
                      options={Object.entries(SOURCE_META).map(([k, v]) => ({ value: k, label: t(v) }))}
                    />
                  </Form.Item>
                  <Form.Item name="keyword_contains">
                    <Input placeholder={t('标题/描述关键词')} style={{ width: 135 }} />
                  </Form.Item>
                  <Form.Item name="assign_user_id" rules={[{ required: true, message: t('指派人') }]}>
                    <Select
                      showSearch
                      optionFilterProp="label"
                      placeholder={t('自动指派人')}
                      style={{ width: 130 }}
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
                          {r.keyword_contains && <Tag color="cyan">{t('含')}: {r.keyword_contains}</Tag>}
                        </Space>
                      ),
                    },
                    {
                      title: t('自动指派'),
                      dataIndex: 'assign_user_id',
                      render: (uid: number) => displayUserName(userMap, uid),
                    },
                    {
                      title: t('操作'),
                      width: 80,
                      render: (_, r) => (
                        <Popconfirm title={t('确认删除该规则？')} onConfirm={() => void handleDeleteRule(r.id)}>
                          <Button size="small" danger type="text" icon={<DeleteOutlined />} />
                        </Popconfirm>
                      ),
                    },
                  ]}
                />
              </Space>
            ),
          },
          {
            key: 'templates',
            label: t('工单模板'),
            children: (
              <Space orientation="vertical" size={14} style={{ width: '100%' }}>
                <Form form={tplForm} layout="vertical" initialValues={{ default_priority: 'normal' }}>
                  <Space wrap style={{ width: '100%' }}>
                    <Form.Item name="name" label={t('模板名称')} rules={[{ required: true, message: t('请填写模板名称') }]} style={{ marginBottom: 8 }}>
                      <Input placeholder={t('如：增值税专票申请')} style={{ width: 170 }} />
                    </Form.Item>
                    <Form.Item name="default_title" label={t('默认标题')} style={{ marginBottom: 8 }}>
                      <Input placeholder={t('新建时自动填充标题')} style={{ width: 200 }} />
                    </Form.Item>
                    <Form.Item name="default_priority" label={t('默认优先级')} style={{ marginBottom: 8 }}>
                      <Select
                        style={{ width: 100 }}
                        options={Object.entries(PRIORITY_META).map(([k, v]) => ({ value: k, label: t(v.label) }))}
                      />
                    </Form.Item>
                    <Form.Item name="default_category" label={t('默认分类')} style={{ marginBottom: 8 }}>
                      <Select allowClear style={{ width: 120 }} options={categoryOptions} />
                    </Form.Item>
                    <Form.Item name="default_tags" label={t('默认标签')} style={{ marginBottom: 8 }}>
                      <Select mode="tags" placeholder={t('回车添加')} style={{ width: 180 }} />
                    </Form.Item>
                  </Space>
                  <Space align="end" wrap style={{ width: '100%' }}>
                    <Form.Item name="default_body" label={t('默认正文模板')} style={{ marginBottom: 0, flex: 1, minWidth: 360 }}>
                      <Input.TextArea rows={2} placeholder={t('如：公司抬头：\n税号：\n开票金额：\n收票邮箱：')} />
                    </Form.Item>
                    <Form.Item name="default_assignee_id" label={t('默认指派')} style={{ marginBottom: 0 }}>
                      <Select allowClear showSearch optionFilterProp="label" placeholder={t('不指定')} style={{ width: 130 }} options={userOptions} />
                    </Form.Item>
                    <Button type="primary" icon={<PlusOutlined />} loading={addingTpl} onClick={() => void handleCreateTemplate()}>
                      {t('新增模板')}
                    </Button>
                  </Space>
                </Form>

                <Table<TicketTemplate>
                  rowKey="id"
                  size="small"
                  loading={loading}
                  pagination={false}
                  dataSource={templates}
                  columns={[
                    { title: t('模板名称'), dataIndex: 'name', width: 150 },
                    { title: t('默认标题'), dataIndex: 'default_title', ellipsis: true },
                    {
                      title: t('默认属性'),
                      render: (_, r) => (
                        <Space size={4} wrap>
                          <Tag color={PRIORITY_META[r.default_priority]?.color}>
                            {PRIORITY_META[r.default_priority] ? t(PRIORITY_META[r.default_priority].label) : r.default_priority}
                          </Tag>
                          {r.default_category && <Tag color="purple">{r.default_category}</Tag>}
                          {(r.default_tags || []).map((tg) => <Tag key={tg}>{tg}</Tag>)}
                        </Space>
                      ),
                    },
                    {
                      title: t('操作'),
                      width: 70,
                      render: (_, r) => (
                        <Popconfirm title={t('确认删除该模板？')} onConfirm={() => void handleDeleteTemplate(r.id)}>
                          <Button size="small" danger type="text" icon={<DeleteOutlined />} />
                        </Popconfirm>
                      ),
                    },
                  ]}
                />
              </Space>
            ),
          },
          {
            key: 'macros',
            label: t('快捷处理宏'),
            children: (
              <Space orientation="vertical" size={14} style={{ width: '100%' }}>
                <Form form={macroForm} layout="vertical" initialValues={{ scope: 'team', is_internal: false }}>
                  <Space wrap style={{ width: '100%' }}>
                    <Form.Item name="name" label={t('宏名称')} rules={[{ required: true, message: t('请填写宏名称') }]} style={{ marginBottom: 8 }}>
                      <Input placeholder={t('如：已补开发票并解决')} style={{ width: 170 }} />
                    </Form.Item>
                    <Form.Item name="set_status" label={t('联动状态')} style={{ marginBottom: 8 }}>
                      <Select
                        allowClear
                        placeholder={t('不变')}
                        style={{ width: 110 }}
                        options={Object.entries(STATUS_META).map(([k, v]) => ({ value: k, label: t(v.label) }))}
                      />
                    </Form.Item>
                    <Form.Item name="set_priority" label={t('联动优先级')} style={{ marginBottom: 8 }}>
                      <Select
                        allowClear
                        placeholder={t('不变')}
                        style={{ width: 95 }}
                        options={Object.entries(PRIORITY_META).map(([k, v]) => ({ value: k, label: t(v.label) }))}
                      />
                    </Form.Item>
                    <Form.Item name="add_tags" label={t('追加标签')} style={{ marginBottom: 8 }}>
                      <Select mode="tags" placeholder={t('回车添加')} style={{ width: 165 }} />
                    </Form.Item>
                    <Form.Item name="scope" label={t('可见范围')} style={{ marginBottom: 8 }}>
                      <Select
                        style={{ width: 95 }}
                        options={[
                          { value: 'team', label: t('团队') },
                          { value: 'personal', label: t('个人') },
                        ]}
                      />
                    </Form.Item>
                    <Form.Item name="is_internal" label={t('内部备注')} valuePropName="checked" style={{ marginBottom: 8 }}>
                      <Switch size="small" />
                    </Form.Item>
                  </Space>
                  <Space align="end" wrap style={{ width: '100%' }}>
                    <Form.Item name="reply_content" label={t('自动回复/备注内容')} style={{ marginBottom: 0, flex: 1, minWidth: 380 }}>
                      <Input.TextArea rows={2} placeholder={t('执行宏时自动发送给客户或记为内部备注的话术')} />
                    </Form.Item>
                    <Button type="primary" icon={<PlusOutlined />} loading={addingMacro} onClick={() => void handleCreateMacro()}>
                      {t('新增快捷宏')}
                    </Button>
                  </Space>
                </Form>

                <Table<TicketMacro>
                  rowKey="id"
                  size="small"
                  loading={loading}
                  pagination={false}
                  dataSource={macros}
                  columns={[
                    { title: t('宏名称'), dataIndex: 'name', width: 150 },
                    { title: t('自动话术'), dataIndex: 'reply_content', ellipsis: true },
                    {
                      title: t('联动动作'),
                      render: (_, r) => (
                        <Space size={4} wrap>
                          <Tag color={r.scope === 'personal' ? 'purple' : 'blue'}>
                            {r.scope === 'personal' ? t('个人') : t('团队')}
                          </Tag>
                          {r.is_internal && <Tag color="gold">{t('内部备注')}</Tag>}
                          {r.set_status && <Tag color="green">{t(STATUS_META[r.set_status]?.label || r.set_status)}</Tag>}
                          {r.set_priority && <Tag color="orange">{t(PRIORITY_META[r.set_priority]?.label || r.set_priority)}</Tag>}
                          {(r.add_tags || []).map((tg) => <Tag key={tg}>+{tg}</Tag>)}
                        </Space>
                      ),
                    },
                    {
                      title: t('操作'),
                      width: 70,
                      render: (_, r) => (
                        <Popconfirm title={t('确认删除该快捷宏？')} onConfirm={() => void handleDeleteMacro(r.id)}>
                          <Button size="small" danger type="text" icon={<DeleteOutlined />} />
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
