import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import {
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
  Grid,
} from 'antd'
import { ReloadOutlined, TeamOutlined, PlusOutlined, EditOutlined, UserSwitchOutlined, DeleteOutlined } from '@ant-design/icons'
import { message } from '@/utils/feedback'
import {
  createSkillGroup,
  deleteAgentSkill,
  listSkillAgents,
  listSkillGroups,
  updateSkillGroup,
  upsertAgentSkill,
  type ImAgentSkill,
  type ImSkillGroup,
} from '@/api/im'
import ListPageShell from '@/components/common/ListPageShell'
import TableToolbar from '@/components/common/TableToolbar'
import TableRowActions from '@/components/common/TableRowActions'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill from '@/components/common/StatusPill'
import { useTableQuery } from '@/hooks/useTableQuery'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'

const strategyOptions = [
  { label: '轮询 round_robin', value: 'round_robin' },
  { label: '最少负载 least_load', value: 'least_load' },
  { label: '仅手动 manual', value: 'manual' },
]

export default function ImSkillsPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const screens = Grid.useBreakpoint()
  const compactActions = !screens.md
  const userMap = useUserNameMap()
  const userOptions = useMemo(
    () =>
      Object.entries(userMap).map(([id, name]) => ({
        value: Number(id),
        label: `${name} (#${id})`,
      })),
    [userMap],
  )
  const [createOpen, setCreateOpen] = useState(false)
  const [editRow, setEditRow] = useState<ImSkillGroup | null>(null)
  const [agentsOf, setAgentsOf] = useState<ImSkillGroup | null>(null)
  const [agents, setAgents] = useState<ImAgentSkill[]>([])
  const [agentLoading, setAgentLoading] = useState(false)
  const [form] = Form.useForm()
  const [editForm] = Form.useForm()
  const [agentForm] = Form.useForm()

  const fetcher = useCallback(async () => {
    const data = await listSkillGroups()
    const list = data.list || []
    return { list, total: list.length }
  }, [])
  const { list, loading, reload } = useTableQuery({
    params: {},
    fetcher,
    onError: useCallback(() => message.error(t('加载失败')), [t]),
  })

  async function onCreate() {
    const values = await form.validateFields()
    try {
      await createSkillGroup({
        name: values.name,
        code: values.code,
        strategy: values.strategy || 'round_robin',
        status: 1,
      })
      message.success(t('已创建'))
      setCreateOpen(false)
      form.resetFields()
      await reload()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('创建失败'))
    }
  }

  function openEdit(row: ImSkillGroup) {
    setEditRow(row)
    editForm.setFieldsValue({
      name: row.name,
      code: row.code,
      strategy: row.strategy,
      status: row.status,
    })
  }

  async function onSaveEdit() {
    if (!editRow) return
    const values = await editForm.validateFields()
    try {
      await updateSkillGroup(editRow.id, {
        name: values.name,
        code: values.code,
        strategy: values.strategy,
        status: values.status,
      })
      message.success(t('已保存'))
      setEditRow(null)
      await reload()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('保存失败'))
    }
  }

  async function openAgents(row: ImSkillGroup) {
    setAgentsOf(row)
    setAgentLoading(true)
    try {
      const data = await listSkillAgents(row.id)
      setAgents(data.list || [])
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('加载坐席失败'))
    } finally {
      setAgentLoading(false)
    }
  }

  async function onAddAgent() {
    if (!agentsOf) return
    const values = await agentForm.validateFields()
    try {
      await upsertAgentSkill({
        agent_user_id: Number(values.agent_user_id),
        skill_group_id: agentsOf.id,
        max_concurrent: values.max_concurrent || 5,
        status: 1,
      })
      message.success(t('已绑定坐席'))
      agentForm.resetFields()
      await openAgents(agentsOf)
      await reload()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('绑定失败'))
    }
  }

  async function onRemoveAgent(id: number) {
    if (!agentsOf) return
    try {
      await deleteAgentSkill(id)
      message.success(t('已移除'))
      await openAgents(agentsOf)
      await reload()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('移除失败'))
    }
  }

  return (
    <ListPageShell
      className="im-skills-page"
      toolbar={
        <TableToolbar
          title="技能组"
          total={list.length}
          icon={<TeamOutlined />}
          gradient="linear-gradient(135deg, #34d399, #059669)"
          glow="rgba(52, 211, 153, 0.3)"
          description="客服排队路由的技能分组与坐席绑定"
          extra={
            <Space wrap>
              <Button onClick={() => navigate('/im/desk')}>{t('坐席工作台')}</Button>
              <Button icon={<ReloadOutlined />} onClick={() => { void reload() }}>{t('刷新')}</Button>
              <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreateOpen(true)}>
                {t('新建技能组')}
              </Button>
            </Space>
          }
        />}
    >
        <Typography.Paragraph type="secondary">
          {t('技能组用于排队路由。策略：')}<code>round_robin</code>{t('轮询、')}
          <code>least_load</code>{t('最少会话数、')}
          <code>manual</code>{t('仅手动接入。坐席需先「上线」才会被自动分配。绑定的')}<code>agent_user_id</code>{t('为后台用户 ID。')}
        </Typography.Paragraph>
        <Table
          rowKey="id"
          className="list-table"
          loading={loading}
          dataSource={list}
          pagination={false}
          scroll={{ x: 1700 }}
          locale={{ emptyText: <GlassEmpty text="暂无技能组" compact /> }}
          columns={[
            { title: 'ID', dataIndex: 'id', width: 70 },
            { title: t('名称'), dataIndex: 'name' },
            {
              title: 'Code',
              dataIndex: 'code',
              width: 140,
              render: (v: string) => <Tag variant="filled" className="cell-mono">{v}</Tag>,
            },
            {
              title: t('策略'),
              dataIndex: 'strategy',
              width: 140,
              render: (v: string) => <Tag variant="filled" color="geekblue" className="cell-mono">{v}</Tag>,
            },
            {
              title: t('状态'),
              dataIndex: 'status',
              width: 100,
              render: (v: number) =>
                v === 1 ? <StatusPill tone="success" label="启用" /> : <StatusPill tone="muted" label="停用" />,
            },
            {
              title: t('坐席数'),
              dataIndex: 'agent_count',
              width: 90,
            },
            {
              title: t('操作'),
              width: compactActions ? 48 : 88,
              align: 'center' as const,
              fixed: 'right' as const,
              render: (_, row) => (
                <TableRowActions
                  menuOnly={compactActions}
                  maxInline={2}
                  ariaLabel={t('更多操作：{{name}}', { name: row.name })}
                  actions={[
                    { key: 'edit', label: t('编辑'), icon: <EditOutlined />, onClick: () => openEdit(row) },
                    { key: 'agents', label: t('坐席'), icon: <UserSwitchOutlined />, onClick: () => { void openAgents(row) } },
                  ]}
                />
              ),
            },
          ]}
        />

      <Modal title={t('新建技能组')} open={createOpen} onCancel={() => setCreateOpen(false)} onOk={() => void onCreate()}>
        <Form form={form} layout="vertical" initialValues={{ strategy: 'round_robin' }}>
          <Form.Item name="name" label={t('名称')} rules={[{ required: true }]}>
            <Input placeholder={t('售前组')} />
          </Form.Item>
          <Form.Item name="code" label="Code" rules={[{ required: true }]} extra={t('唯一标识，如 sales')}>
            <Input placeholder="sales" />
          </Form.Item>
          <Form.Item name="strategy" label={t('分配策略')}>
            <Select options={strategyOptions.map((o) => ({ ...o, label: t(o.label) }))} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal title={editRow ? t('编辑 #{{id}}', { id: editRow.id }) : t('编辑')} open={!!editRow} onCancel={() => setEditRow(null)} onOk={() => void onSaveEdit()}>
        <Form form={editForm} layout="vertical">
          <Form.Item name="name" label={t('名称')} rules={[{ required: true }]}>
            <Input />
          </Form.Item>
          <Form.Item name="code" label="Code" rules={[{ required: true }]}>
            <Input />
          </Form.Item>
          <Form.Item name="strategy" label={t('分配策略')}>
            <Select options={strategyOptions.map((o) => ({ ...o, label: t(o.label) }))} />
          </Form.Item>
          <Form.Item name="status" label={t('状态')}>
            <Select
              options={[
                { label: t('启用'), value: 1 },
                { label: t('停用'), value: 0 },
              ]}
            />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={agentsOf ? t('技能组坐席 · {{name}}', { name: agentsOf.name }) : t('坐席')}
        open={!!agentsOf}
        onCancel={() => setAgentsOf(null)}
        footer={null}
        width={720}
      >
        <Form form={agentForm} layout="inline" className="list-filter-form" style={{ marginBottom: 16 }} onFinish={() => void onAddAgent()}>
          <Form.Item name="agent_user_id" label={t('坐席')} rules={[{ required: true, message: t('请选择用户') }]}>
            <Select
              showSearch
              allowClear
              optionFilterProp="label"
              placeholder={t('请选择用户')}
              style={{ width: 220 }}
              options={userOptions}
            />
          </Form.Item>
          <Form.Item name="max_concurrent" label={t('最大并发')} initialValue={5}>
            <InputNumber min={1} max={50} style={{ width: 100 }} />
          </Form.Item>
          <Form.Item>
            <Button type="primary" htmlType="submit">
              {t('绑定')}
            </Button>
          </Form.Item>
        </Form>
        <Table
          rowKey="id"
          loading={agentLoading}
          dataSource={agents}
          pagination={false}
          size="small"
          scroll={{ x: 800 }}
          locale={{ emptyText: <GlassEmpty text="尚未绑定坐席" compact /> }}
          columns={[
            { title: t('绑定 ID'), dataIndex: 'id', width: 80 },
            {
              title: t('坐席'),
              dataIndex: 'agent_user_id',
              width: 150,
              render: (uid: number, row: ImAgentSkill) =>
                row.presence?.display_name || displayUserName(userMap, uid),
            },
            { title: t('最大并发'), dataIndex: 'max_concurrent', width: 100 },
            {
              title: t('状态'),
              dataIndex: 'status',
              width: 90,
              render: (v: number) =>
                v === 1 ? <StatusPill tone="success" label="启用" pulse={false} /> : <StatusPill tone="muted" label="停用" />,
            },
            {
              title: t('在线'),
              width: 110,
              render: (_, row) => {
                const st = row.presence?.status || 'offline'
                if (st === 'online') return <StatusPill tone="success" label="online" />
                if (st === 'busy') return <StatusPill tone="warning" label="busy" pulse={false} />
                return <StatusPill tone="muted" label="offline" />
              },
            },
            {
              title: t('当前负载'),
              dataIndex: 'assigned_count',
              width: 100,
            },
            {
              title: t('操作'),
              width: 90,
              render: (_, row) => (
                <Popconfirm title={t('确认将该坐席移出技能组?')} onConfirm={() => void onRemoveAgent(row.id)}>
                  <Button size="small" danger icon={<DeleteOutlined />}>
                    {t('移除')}
                  </Button>
                </Popconfirm>
              ),
            },
          ]}
        />
      </Modal>
    </ListPageShell>
  )
}
