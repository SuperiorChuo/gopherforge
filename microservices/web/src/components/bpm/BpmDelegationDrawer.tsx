import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import dayjs, { type Dayjs } from 'dayjs'
import {
  Alert,
  Button,
  DatePicker,
  Drawer,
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
import { DeleteOutlined, PlusOutlined, SwapOutlined } from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import { message } from '@/utils/feedback'
import {
  createDelegation,
  deleteDelegation,
  listDelegations,
  listStartableDefinitions,
  updateDelegation,
  type BpmDefinition,
  type BpmDelegationRule,
} from '@/api/bpm'
import { useAppSelector } from '@/hooks/store'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { formatDateTime } from '@/utils/format'

const { RangePicker } = DatePicker
const { Text } = Typography

interface BpmDelegationDrawerProps {
  open: boolean
  onClose: () => void
}

function ruleStatus(rule: BpmDelegationRule): { key: 'active' | 'upcoming' | 'expired' | 'disabled'; label: string; color: string } {
  if (!rule.enabled) {
    return { key: 'disabled', label: '已停用', color: 'default' }
  }
  const now = Date.now()
  const start = new Date(rule.start_at).getTime()
  const end = new Date(rule.end_at).getTime()
  if (now < start) return { key: 'upcoming', label: '待生效', color: 'blue' }
  if (now > end) return { key: 'expired', label: '已过期', color: 'default' }
  return { key: 'active', label: '生效中', color: 'success' }
}

/**
 * 审批代理人规则抽屉（休假/出差自动代理）：
 * 生效时段内，发往委托人的新审批待办将自动转交给代理人，并在时间线完整审计。
 */
export default function BpmDelegationDrawer({ open, onClose }: BpmDelegationDrawerProps) {
  const { t } = useTranslation()
  const userInfo = useAppSelector((s) => s.auth.userInfo)
  const isPlatform = !!userInfo?.is_platform_admin
  const myUserId = userInfo?.id ?? 0
  const userMap = useUserNameMap()

  const [loading, setLoading] = useState(false)
  const [rules, setRules] = useState<BpmDelegationRule[]>([])
  const [defs, setDefs] = useState<BpmDefinition[]>([])
  const [createOpen, setCreateOpen] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [form] = Form.useForm<{
    principal_user_id?: number
    proxy_user_id: number
    definition_key?: string
    range: [Dayjs, Dayjs]
    reason?: string
  }>()

  const reqIdRef = useRef(0)

  const load = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const [list, startable] = await Promise.all([
        listDelegations(isPlatform ? 'all' : 'my'),
        listStartableDefinitions().catch(() => [] as BpmDefinition[]),
      ])
      if (reqId !== reqIdRef.current) return
      setRules(list)
      setDefs(startable)
    } catch {
      // 拦截器提示
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [isPlatform])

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

  const userOptions = useMemo(
    () =>
      Object.entries(userMap).map(([id, name]) => ({
        value: Number(id),
        label: name,
      })),
    [userMap],
  )

  const defOptions = useMemo(
    () =>
      defs.map((d) => ({
        value: d.key,
        label: `${d.name} (${d.key})`,
      })),
    [defs],
  )

  const onCreate = async () => {
    const vals = await form.validateFields().catch(() => null)
    if (!vals) return
    setSubmitting(true)
    try {
      await createDelegation({
        principal_user_id: isPlatform && vals.principal_user_id ? vals.principal_user_id : undefined,
        proxy_user_id: vals.proxy_user_id,
        definition_key: vals.definition_key || '',
        start_at: vals.range[0].toISOString(),
        end_at: vals.range[1].toISOString(),
        reason: vals.reason?.trim() || '',
        enabled: true,
      })
      message.success(t('审批代理规则已保存'))
      setCreateOpen(false)
      form.resetFields()
      void load()
    } catch {
      // 拦截器提示
    } finally {
      setSubmitting(false)
    }
  }

  const onToggle = async (row: BpmDelegationRule, checked: boolean) => {
    try {
      await updateDelegation(row.id, { enabled: checked })
      message.success(checked ? t('代理规则已启用') : t('代理规则已停用'))
      void load()
    } catch {
      // 拦截器提示
    }
  }

  const onDelete = async (id: number) => {
    try {
      await deleteDelegation(id)
      message.success(t('已删除代理规则'))
      void load()
    } catch {
      // 拦截器提示
    }
  }

  const columns: ColumnsType<BpmDelegationRule> = [
    {
      title: t('委托人 → 代理人'),
      render: (_, row) => (
        <Space size={6} wrap>
          <Text strong>{displayUserName(userMap, row.principal_user_id)}</Text>
          <SwapOutlined style={{ color: 'var(--c-text-muted)' }} />
          <Tag color="geekblue">{displayUserName(userMap, row.proxy_user_id)}</Tag>
        </Space>
      ),
    },
    {
      title: t('生效流程'),
      dataIndex: 'definition_key',
      width: 150,
      render: (v: string) =>
        v ? <Tag className="cell-mono">{v}</Tag> : <Tag color="cyan">{t('全部流程')}</Tag>,
    },
    {
      title: t('生效时间'),
      width: 210,
      render: (_, row) => (
        <div style={{ fontSize: 12 }}>
          <div>{formatDateTime(row.start_at)}</div>
          <Text type="secondary">{t('至')} {formatDateTime(row.end_at)}</Text>
        </div>
      ),
    },
    {
      title: t('状态'),
      width: 90,
      render: (_, row) => {
        const st = ruleStatus(row)
        return <Tag color={st.color}>{t(st.label)}</Tag>
      },
    },
    {
      title: t('启停'),
      width: 72,
      render: (_, row) => {
        const canEdit = isPlatform || row.principal_user_id === myUserId
        return (
          <Switch
            size="small"
            checked={row.enabled}
            disabled={!canEdit}
            onChange={(checked) => void onToggle(row, checked)}
          />
        )
      },
    },
    {
      title: t('操作'),
      width: 72,
      render: (_, row) => {
        const canEdit = isPlatform || row.principal_user_id === myUserId
        if (!canEdit) return <span className="cell-muted">—</span>
        return (
          <Popconfirm
            title={t('删除该审批代理规则？')}
            onConfirm={() => void onDelete(row.id)}
          >
            <Button type="text" danger size="small" icon={<DeleteOutlined />} aria-label={t('删除')} />
          </Popconfirm>
        )
      },
    },
  ]

  return (
    <>
      <Drawer
        title={t('审批代理人设置')}
        open={open}
        onClose={onClose}
        width={760}
        destroyOnHidden
        extra={
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => {
              form.setFieldsValue({
                principal_user_id: myUserId || undefined,
                range: [dayjs(), dayjs().add(7, 'day')],
              })
              setCreateOpen(true)
            }}
          >
            {t('新增代理规则')}
          </Button>
        }
      >
        <Space orientation="vertical" size={14} style={{ width: '100%' }}>
          <Alert
            type="info"
            showIcon
            title={t('外出 / 休假自动代理')}
            description={t('在规则生效时段内，新到达委托人的审批待办会自动转交给指定代理人处理，流转时间线自动记录代理溯源。')}
          />
          <Table<BpmDelegationRule>
            rowKey="id"
            size="small"
            loading={loading}
            dataSource={rules}
            columns={columns}
            pagination={false}
            expandable={{
              rowExpandable: (r) => Boolean(r.reason),
              expandedRowRender: (r) => (
                <Text type="secondary" style={{ fontSize: 12 }}>
                  {t('外出事由：')}{r.reason}
                </Text>
              ),
            }}
          />
        </Space>
      </Drawer>

      <Modal
        title={t('新增审批代理规则')}
        open={createOpen}
        confirmLoading={submitting}
        okText={t('保存规则')}
        onOk={() => void onCreate()}
        onCancel={() => {
          setCreateOpen(false)
          form.resetFields()
        }}
        destroyOnHidden
      >
        <Form form={form} layout="vertical">
          {isPlatform && (
            <Form.Item name="principal_user_id" label={t('委托人（留空默认本人）')}>
              <Select
                allowClear
                showSearch
                optionFilterProp="label"
                placeholder={t('选择委托人')}
                options={userOptions}
              />
            </Form.Item>
          )}
          <Form.Item
            name="proxy_user_id"
            label={t('代理人')}
            rules={[{ required: true, message: t('请选择代理人') }]}
          >
            <Select
              showSearch
              optionFilterProp="label"
              placeholder={t('选择外出期间代为审批的人员')}
              options={userOptions}
            />
          </Form.Item>
          <Form.Item
            name="definition_key"
            label={t('适用流程（留空表示全部流程生效）')}
          >
            <Select
              allowClear
              showSearch
              optionFilterProp="label"
              placeholder={t('全部流程')}
              options={defOptions}
            />
          </Form.Item>
          <Form.Item
            name="range"
            label={t('代理生效时段')}
            rules={[{ required: true, message: t('请选择代理生效时段') }]}
          >
            <RangePicker showTime style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item name="reason" label={t('外出 / 休假事由')}>
            <Input.TextArea rows={2} maxLength={200} placeholder={t('例如：年假外出、出差参会（选填）')} />
          </Form.Item>
        </Form>
      </Modal>
    </>
  )
}
