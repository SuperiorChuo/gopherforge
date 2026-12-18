import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Button,
  Card,
  Col,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Row,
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
  MinusCircleOutlined,
  PlusOutlined,
  ReloadOutlined,
  UserAddOutlined,
} from '@ant-design/icons'
import {
  createAcdSkill,
  deleteAcdSkill,
  listAcdAgentCapacity,
  listAcdAgentSkills,
  listAcdQueues,
  listAcdSkills,
  listCcAgents,
  setAcdAgentSkills,
  type AcdAgentSkill,
  type AcdAgentSkillItemPayload,
  type AcdQueue,
  type AcdSkill,
  type AcdSkillPayload,
} from '@/api/cc'
import GlassEmpty from '@/components/common/GlassEmpty'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { message } from '@/utils/feedback'

const { Text } = Typography

interface AgentSkillRow {
  user_id: number
  extension: string
  skills: AcdAgentSkill[]
}

interface AssignFormValues {
  user_id: number
  skills: Array<{
    skill_id: number
    proficiency: number
    queue_id: number
    priority: number
  }>
}

export default function AcdSkillsMatrixTab() {
  const { t } = useTranslation()
  const userMap = useUserNameMap()

  const [skills, setSkills] = useState<AcdSkill[]>([])
  const [agentSkills, setAgentSkills] = useState<AcdAgentSkill[]>([])
  const [queues, setQueues] = useState<AcdQueue[]>([])
  const [extByUser, setExtByUser] = useState<Record<number, string>>({})
  const [loading, setLoading] = useState(false)

  // 新建技能弹窗
  const [skillModalOpen, setSkillModalOpen] = useState(false)
  const [creatingSkill, setCreatingSkill] = useState(false)
  const [skillForm] = Form.useForm<AcdSkillPayload>()

  // 坐席技能分配弹窗
  const [assignModalOpen, setAssignModalOpen] = useState(false)
  const [assignEditingUser, setAssignEditingUser] = useState<number | null>(null)
  const [savingAssign, setSavingAssign] = useState(false)
  const [assignForm] = Form.useForm<AssignFormValues>()

  const reqIdRef = useRef(0)

  const loadAll = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const [skillRes, matrixRes, queueRes, ccAgentRes, capRes] = await Promise.all([
        listAcdSkills(),
        listAcdAgentSkills(),
        listAcdQueues({ silent: true }).catch(() => ({ list: [] as AcdQueue[] })),
        listCcAgents().catch(() => ({ list: [] })),
        listAcdAgentCapacity({ silent: true }).catch(() => ({ list: [] })),
      ])
      if (reqId !== reqIdRef.current) return
      setSkills(skillRes.list ?? [])
      setAgentSkills(matrixRes.list ?? [])
      setQueues(queueRes.list ?? [])
      const extMap: Record<number, string> = {}
      for (const a of ccAgentRes.list ?? []) {
        if (a.user_id && a.extension) extMap[a.user_id] = a.extension
      }
      for (const c of capRes.list ?? []) {
        if (c.user_id && c.extension && !extMap[c.user_id]) extMap[c.user_id] = c.extension
      }
      setExtByUser(extMap)
    } catch {
      if (reqId === reqIdRef.current) message.error(t('获取技能矩阵失败'))
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [t])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadAll()
    })
    return () => {
      alive = false
      reqIdRef.current += 1
    }
  }, [loadAll])

  const skillById = useMemo(() => {
    const m: Record<number, AcdSkill> = {}
    for (const s of skills) m[s.id] = s
    return m
  }, [skills])

  const queueById = useMemo(() => {
    const m: Record<number, AcdQueue> = {}
    for (const q of queues) m[q.id] = q
    return m
  }, [queues])

  const userOptions = useMemo(() => {
    const ids = new Set<number>()
    for (const k of Object.keys(userMap)) {
      const id = Number(k)
      if (Number.isFinite(id) && id > 0) ids.add(id)
    }
    for (const k of Object.keys(extByUser)) {
      const id = Number(k)
      if (Number.isFinite(id) && id > 0) ids.add(id)
    }
    for (const row of agentSkills) {
      if (row.user_id > 0) ids.add(row.user_id)
    }
    return [...ids]
      .sort((a, b) => a - b)
      .map((id) => {
        const name = displayUserName(userMap, id)
        const ext = extByUser[id]
        return {
          value: id,
          label: ext ? `${name} (${ext})` : name,
        }
      })
  }, [userMap, extByUser, agentSkills])

  const matrixRows = useMemo<AgentSkillRow[]>(() => {
    const grouped = new Map<number, AcdAgentSkill[]>()
    for (const item of agentSkills) {
      const arr = grouped.get(item.user_id) ?? []
      arr.push(item)
      grouped.set(item.user_id, arr)
    }
    return [...grouped.entries()]
      .sort(([a], [b]) => a - b)
      .map(([user_id, items]) => ({
        user_id,
        extension: extByUser[user_id] || '',
        skills: items,
      }))
  }, [agentSkills, extByUser])

  const handleCreateSkill = async (values: AcdSkillPayload) => {
    setCreatingSkill(true)
    try {
      await createAcdSkill({
        name: values.name.trim(),
        code: values.code?.trim() || undefined,
        description: values.description?.trim() || '',
      })
      message.success(t('技能已创建'))
      setSkillModalOpen(false)
      skillForm.resetFields()
      void loadAll()
    } catch (e) {
      message.error((e as Error)?.message || t('创建技能失败'))
    } finally {
      setCreatingSkill(false)
    }
  }

  const handleDeleteSkill = async (row: AcdSkill) => {
    try {
      await deleteAcdSkill(row.id)
      message.success(t('技能 {{name}} 已删除', { name: row.name }))
      void loadAll()
    } catch (e) {
      message.error((e as Error)?.message || t('删除技能失败'))
    }
  }

  const openAssignModal = (userId?: number) => {
    setAssignEditingUser(userId ?? null)
    assignForm.resetFields()
    const existing = userId
      ? agentSkills.filter((s) => s.user_id === userId)
      : []
    const defaultSkillId = skills[0]?.id
    assignForm.setFieldsValue({
      user_id: userId,
      skills:
        existing.length > 0
          ? existing.map((s) => ({
              skill_id: s.skill_id,
              proficiency: s.proficiency || 5,
              queue_id: s.queue_id ?? 0,
              priority: s.priority ?? 10,
            }))
          : defaultSkillId
            ? [{ skill_id: defaultSkillId, proficiency: 5, queue_id: 0, priority: 10 }]
            : [],
    })
    setAssignModalOpen(true)
  }

  const handleSaveAssign = async (values: AssignFormValues) => {
    setSavingAssign(true)
    try {
      const payload: AcdAgentSkillItemPayload[] = (values.skills ?? [])
        .filter((s) => s && s.skill_id > 0)
        .map((s) => ({
          skill_id: s.skill_id,
          proficiency: s.proficiency ?? 5,
          queue_id: s.queue_id ?? 0,
          priority: s.priority ?? 10,
        }))
      await setAcdAgentSkills(values.user_id, payload)
      message.success(t('坐席技能已更新'))
      setAssignModalOpen(false)
      void loadAll()
    } catch (e) {
      message.error((e as Error)?.message || t('更新坐席技能失败'))
    } finally {
      setSavingAssign(false)
    }
  }

  const skillColumns: ColumnsType<AcdSkill> = [
    {
      title: t('技能名称'),
      dataIndex: 'name',
      render: (v: string, row) => (
        <div>
          <Text strong>{v}</Text>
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
      title: t('描述'),
      dataIndex: 'description',
      ellipsis: true,
      render: (v: string) => v || <span className="cell-dim">—</span>,
    },
    {
      title: t('操作'),
      key: 'action',
      width: 68,
      align: 'center',
      render: (_, row) => (
        <Popconfirm
          title={t('确认删除技能 {{name}}？', { name: row.name })}
          onConfirm={() => void handleDeleteSkill(row)}
        >
          <Button size="small" danger type="text" icon={<DeleteOutlined />} aria-label={t('删除')} />
        </Popconfirm>
      ),
    },
  ]

  const matrixColumns: ColumnsType<AgentSkillRow> = [
    {
      title: t('坐席'),
      dataIndex: 'user_id',
      width: 190,
      render: (uid: number, row) => (
        <Space size={6} wrap>
          <Text strong>{displayUserName(userMap, uid)}</Text>
          {row.extension && (
            <Tag variant="filled" className="cell-mono" style={{ marginInlineEnd: 0 }}>
              {row.extension}
            </Tag>
          )}
        </Space>
      ),
    },
    {
      title: t('技能熟练度与适用队列'),
      key: 'skills',
      render: (_, row) => (
        <Space size={6} wrap>
          {row.skills.map((item) => {
            const sk = skillById[item.skill_id]
            const skillName = item.skill_name || sk?.name || `#${item.skill_id}`
            const qName = item.queue_id ? queueById[item.queue_id]?.name : ''
            const levelColor = item.proficiency >= 8 ? 'success' : item.proficiency >= 5 ? 'blue' : 'default'
            return (
              <Tag key={`${item.user_id}-${item.skill_id}-${item.queue_id}`} color={levelColor} variant="filled">
                {skillName} · Lv.{item.proficiency}
                {qName ? ` (${qName})` : ''}
              </Tag>
            )
          })}
        </Space>
      ),
    },
    {
      title: t('操作'),
      key: 'action',
      width: 110,
      align: 'center',
      render: (_, row) => (
        <Button
          size="small"
          icon={<EditOutlined />}
          onClick={() => openAssignModal(row.user_id)}
        >
          {t('配置技能')}
        </Button>
      ),
    },
  ]

  return (
    <Row gutter={[16, 16]}>
      <Col xs={24} lg={9}>
        <Card
          size="small"
          variant="borderless"
          title={t('技能标签库')}
          extra={
            <Button
              type="primary"
              size="small"
              icon={<PlusOutlined />}
              onClick={() => {
                skillForm.resetFields()
                setSkillModalOpen(true)
              }}
            >
              {t('新建技能')}
            </Button>
          }
          style={{ background: 'var(--surface-subtle)', border: '1px solid var(--border-hairline)' }}
        >
          <Table<AcdSkill>
            rowKey="id"
            size="small"
            loading={loading}
            dataSource={skills}
            columns={skillColumns}
            pagination={false}
            locale={{ emptyText: <GlassEmpty text="暂无技能标签" compact /> }}
          />
        </Card>
      </Col>

      <Col xs={24} lg={15}>
        <Card
          size="small"
          variant="borderless"
          title={t('坐席技能矩阵')}
          extra={
            <Space size={8}>
              <Button
                type="primary"
                size="small"
                icon={<UserAddOutlined />}
                disabled={skills.length === 0}
                onClick={() => openAssignModal()}
              >
                {t('配置坐席技能')}
              </Button>
              <Button size="small" icon={<ReloadOutlined />} onClick={() => void loadAll()}>
                {t('刷新')}
              </Button>
            </Space>
          }
          style={{ background: 'var(--surface-subtle)', border: '1px solid var(--border-hairline)' }}
        >
          <Table<AgentSkillRow>
            rowKey="user_id"
            size="small"
            loading={loading}
            dataSource={matrixRows}
            columns={matrixColumns}
            pagination={false}
            scroll={{ x: 560 }}
            locale={{ emptyText: <GlassEmpty text="暂未配置坐席技能，点击右上角为坐席分配熟练度" compact /> }}
          />
        </Card>
      </Col>

      <Modal
        title={t('新建技能')}
        open={skillModalOpen}
        onCancel={() => setSkillModalOpen(false)}
        onOk={() => skillForm.submit()}
        confirmLoading={creatingSkill}
        okText={t('新建')}
        destroyOnHidden
        width={460}
      >
        <Form form={skillForm} layout="vertical" onFinish={handleCreateSkill} style={{ marginTop: 8 }}>
          <Form.Item
            name="name"
            label={t('技能名称')}
            rules={[{ required: true, message: t('请输入技能名称') }]}
          >
            <Input maxLength={64} placeholder={t('如：企业 SSO 排障 / 粤语服务')} />
          </Form.Item>
          <Form.Item
            name="code"
            label={t('技能编码')}
            tooltip={t('租户内唯一，留空将按名称自动生成')}
            rules={[{ pattern: /^[a-z0-9_-]{0,48}$/, message: t('仅支持小写字母、数字、下划线和连字符') }]}
          >
            <Input maxLength={48} placeholder={t('如 sso_expert')} />
          </Form.Item>
          <Form.Item name="description" label={t('描述')}>
            <Input.TextArea rows={2} maxLength={256} placeholder={t('可选：技能评估标准或服务范围')} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={
          assignEditingUser
            ? t('配置坐席技能：{{name}}', { name: displayUserName(userMap, assignEditingUser) })
            : t('配置坐席技能')
        }
        open={assignModalOpen}
        onCancel={() => setAssignModalOpen(false)}
        onOk={() => assignForm.submit()}
        confirmLoading={savingAssign}
        okText={t('保存')}
        destroyOnHidden
        width={680}
      >
        <Form form={assignForm} layout="vertical" onFinish={handleSaveAssign} style={{ marginTop: 8 }}>
          <Form.Item
            name="user_id"
            label={t('选择坐席')}
            rules={[{ required: true, message: t('请选择坐席') }]}
          >
            <Select
              showSearch
              optionFilterProp="label"
              disabled={assignEditingUser !== null}
              placeholder={t('按姓名或分机号搜索坐席')}
              options={userOptions}
            />
          </Form.Item>

          <Form.List name="skills">
            {(fields, { add, remove }) => (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                {fields.map((field) => (
                  <Space key={field.key} size={8} align="baseline" style={{ display: 'flex' }} wrap>
                    <Form.Item
                      name={[field.name, 'skill_id']}
                      label={t('技能')}
                      style={{ minWidth: 160, flex: 1, marginBottom: 8 }}
                      rules={[{ required: true, message: t('请选择技能') }]}
                    >
                      <Select
                        placeholder={t('选择技能')}
                        options={skills.map((s) => ({ value: s.id, label: s.name }))}
                      />
                    </Form.Item>
                    <Form.Item
                      name={[field.name, 'proficiency']}
                      label={t('熟练度 (1-10)')}
                      style={{ width: 112, marginBottom: 8 }}
                      rules={[{ required: true, message: t('必填') }]}
                    >
                      <InputNumber min={1} max={10} style={{ width: '100%' }} />
                    </Form.Item>
                    <Form.Item
                      name={[field.name, 'queue_id']}
                      label={t('适用队列')}
                      style={{ minWidth: 150, flex: 1, marginBottom: 8 }}
                    >
                      <Select
                        options={[
                          { value: 0, label: t('全部队列') },
                          ...queues.map((q) => ({ value: q.id, label: q.name })),
                        ]}
                      />
                    </Form.Item>
                    <Form.Item
                      name={[field.name, 'priority']}
                      label={t('优先级')}
                      style={{ width: 92, marginBottom: 8 }}
                    >
                      <InputNumber min={0} max={100} style={{ width: '100%' }} />
                    </Form.Item>
                    <Button
                      type="text"
                      danger
                      icon={<MinusCircleOutlined />}
                      aria-label={t('删除')}
                      onClick={() => remove(field.name)}
                    />
                  </Space>
                ))}
                <Button
                  type="dashed"
                  block
                  icon={<PlusOutlined />}
                  onClick={() =>
                    add({
                      skill_id: skills[0]?.id,
                      proficiency: 5,
                      queue_id: 0,
                      priority: 10,
                    })
                  }
                >
                  {t('添加技能项')}
                </Button>
              </div>
            )}
          </Form.List>
        </Form>
      </Modal>
    </Row>
  )
}
