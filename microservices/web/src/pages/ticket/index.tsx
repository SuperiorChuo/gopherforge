import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Button,
  Card,
  Checkbox,
  Col,
  DatePicker,
  Form,
  Input,
  Modal,
  Popconfirm,
  Row,
  Select,
  Space,
  Statistic,
  Tag,
  Typography,
} from 'antd'
import { DownloadOutlined, PlusOutlined, ReloadOutlined, SearchOutlined, SettingOutlined, UserSwitchOutlined, CheckCircleOutlined } from '@ant-design/icons'
import dayjs from 'dayjs'
import { message } from '@/utils/feedback'
import {
  assignTicket,
  changeTicketStatus,
  createTicket,
  getTicketSLAPolicy,
  getTicketStats,
  listTickets,
  PRIORITY_META,
  SOURCE_META,
  STATUS_META,
  type Ticket,
  type TicketSLAPolicy,
  type TicketStats,
} from '@/api/ticket'
import TicketDetailDrawer from '@/components/ticket/TicketDetailDrawer'
import TicketGovernanceModal from './TicketGovernanceModal'
import { isTicketOverdue, notifyTicketStatsRefresh } from '@/components/ticket/ticketMeta'
import GlassEmpty from '@/components/common/GlassEmpty'
import { useUrlParams } from '@/hooks/useUrlParams'
import { useUserNameMap } from '@/hooks/useUserNameMap'
import { formatDateTime } from '@/utils/format'
import { downloadCsv } from '@/utils/exportCsv'

const { Text } = Typography

interface SearchParams {
  status?: string
  priority?: string
  source?: string
  scope?: string
  keyword?: string
  overdue?: string
  id?: string
  page: number
  page_size: number
}

const STATUS_GRADIENT: Record<string, string> = {
  open: 'linear-gradient(90deg, #2563eb, #38bdf8)',
  in_progress: 'linear-gradient(90deg, #d97706, #fbbf24)',
  resolved: 'linear-gradient(90deg, #059669, #34d399)',
  closed: 'linear-gradient(90deg, #475569, #94a3b8)',
}

export default function TicketPage() {
  const { t } = useTranslation()
  const statusOptions = useMemo(
    () => Object.entries(STATUS_META).map(([value, m]) => ({ value, label: t(m.label) })),
    [t],
  )
  const priorityOptions = useMemo(
    () => Object.entries(PRIORITY_META).map(([value, m]) => ({ value, label: t(m.label) })),
    [t],
  )
  const sourceOptions = useMemo(
    () => Object.entries(SOURCE_META).map(([value, label]) => ({ value, label: t(label) })),
    [t],
  )
  const scopeOptions = useMemo(
    () => [
      { value: 'all', label: t('全部') },
      { value: 'mine', label: t('我的') },
      { value: 'unassigned', label: t('未指派') },
    ],
    [t],
  )
  const formatSLAHours = (h: number) => {
    if (h <= 0) return t('不自动设截止')
    if (h < 24) return t('{{n}} 小时', { n: h })
    if (h % 24 === 0) return t('{{n}} 天', { n: h / 24 })
    return t('{{n}} 小时', { n: h })
  }
  const [list, setList] = useState<Ticket[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [stats, setStats] = useState<TicketStats | null>(null)
  const [sla, setSla] = useState<TicketSLAPolicy | null>(null)
  const [params, setParams] = useUrlParams<SearchParams>({ page: 1, page_size: 12 })

  const detailId = params.id ? Number(params.id) : null
  const detailOpen = !!(detailId && detailId > 0)

  const [createOpen, setCreateOpen] = useState(false)
  const [governanceOpen, setGovernanceOpen] = useState(false)
  const [createForm] = Form.useForm()
  const [searchForm] = Form.useForm()
  const userMap = useUserNameMap()
  const [selectedIds, setSelectedIds] = useState<number[]>([])
  const [batchLoading, setBatchLoading] = useState(false)
  const [batchAssignOpen, setBatchAssignOpen] = useState(false)
  const [batchAssigneeId, setBatchAssigneeId] = useState<number | undefined>(undefined)

  const toggleSelect = (id: number) => {
    setSelectedIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]))
  }

  const handleBatchClose = async () => {
    if (selectedIds.length === 0) return
    setBatchLoading(true)
    try {
      const results = await Promise.allSettled(selectedIds.map((id) => changeTicketStatus(id, 'closed', '批量关闭')))
      const ok = results.filter((r) => r.status === 'fulfilled').length
      message.success(t('已批量关闭 {{n}} 条工单', { n: ok }))
      setSelectedIds([])
      notifyTicketStatsRefresh()
      void fetchList(params)
      void fetchStats()
    } finally {
      setBatchLoading(false)
    }
  }

  const handleBatchAssign = async () => {
    if (selectedIds.length === 0 || !batchAssigneeId) {
      message.warning(t('请选择指派目标处理人'))
      return
    }
    setBatchLoading(true)
    try {
      const results = await Promise.allSettled(selectedIds.map((id) => assignTicket(id, batchAssigneeId)))
      const ok = results.filter((r) => r.status === 'fulfilled').length
      message.success(t('已批量指派 {{n}} 条工单', { n: ok }))
      setSelectedIds([])
      setBatchAssignOpen(false)
      setBatchAssigneeId(undefined)
      notifyTicketStatsRefresh()
      void fetchList(params)
      void fetchStats()
    } finally {
      setBatchLoading(false)
    }
  }

  const handleExportCsv = () => {
    downloadCsv(
      'tickets.csv',
      [
        { header: t('工单号'), value: (r) => r.ticket_no },
        { header: t('标题'), value: (r) => r.title },
        { header: t('状态'), value: (r) => t(STATUS_META[r.status]?.label || r.status) },
        { header: t('优先级'), value: (r) => t(PRIORITY_META[r.priority]?.label || r.priority) },
        { header: t('来源'), value: (r) => t(SOURCE_META[r.source] || r.source) },
        { header: t('处理人'), value: (r) => (r.assignee_user_id ? (userMap[r.assignee_user_id] || `#${r.assignee_user_id}`) : t('未指派')) },
        { header: t('截止时间'), value: (r) => (r.due_at ? formatDateTime(r.due_at) : '') },
        { header: t('创建时间'), value: (r) => formatDateTime(r.created_at) },
      ],
      list,
    )
  }

  const fetchList = async (p: SearchParams) => {
    setLoading(true)
    try {
      const res = await listTickets({
        status: p.status,
        priority: p.priority,
        source: p.source,
        keyword: p.keyword,
        overdue: p.overdue === '1' ? '1' : undefined,
        scope: p.scope === 'all' ? undefined : p.scope,
        page: p.page,
        page_size: p.page_size,
      })
      setList(res.list ?? [])
      setTotal(res.total ?? 0)
    } catch {
      message.error(t('获取工单失败'))
    } finally {
      setLoading(false)
    }
  }

  const fetchStats = async () => {
    try {
      setStats(await getTicketStats())
      notifyTicketStatsRefresh()
    } catch {
      /* ignore */
    }
  }

  // 逐字段列举比整个 params 更精确（fetchList 身份不稳定）；刻意细粒度依赖。
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => {
    void fetchList(params)
  }, [params.page, params.page_size, params.status, params.priority, params.source, params.scope, params.keyword, params.overdue])

  // 挂载时初始化一次统计/SLA/表单回填；params 初始值即所求，刻意不进依赖。
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => {
    void fetchStats()
    getTicketSLAPolicy()
      .then(setSla)
      .catch(() => {})
    searchForm.setFieldsValue({
      status: params.status,
      priority: params.priority,
      source: params.source,
      scope: params.scope || 'all',
      keyword: params.keyword,
      overdue: params.overdue === '1' ? '1' : undefined,
    })
  }, [])

  function openDetail(row: Ticket) {
    setParams({ ...params, id: String(row.id) })
  }

  function closeDetail() {
    const next = { ...params }
    delete next.id
    setParams(next)
  }

  async function onCreate() {
    const values = await createForm.validateFields()
    try {
      const due =
        values.due_at && dayjs.isDayjs(values.due_at)
          ? values.due_at.endOf('day').toISOString()
          : undefined
      const tk = await createTicket({
        title: values.title,
        description: values.description,
        priority: values.priority || 'normal',
        source: values.source || 'manual',
        contact_name: values.contact_name,
        contact_phone: values.contact_phone,
        customer_id: values.customer_id,
        due_at: due,
      })
      message.success(
        tk.due_at && !due
          ? t('已创建 {{n}}（已按优先级套用 SLA 截止）', { n: tk.ticket_no })
          : t('已创建 {{n}}', { n: tk.ticket_no }),
      )
      setCreateOpen(false)
      createForm.resetFields()
      void fetchList(params)
      void fetchStats()
      openDetail(tk)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('创建失败'))
    }
  }

  const onSearch = async () => {
    const v = await searchForm.validateFields().catch(() => searchForm.getFieldsValue())
    setParams({
      ...params,
      page: 1,
      status: v.status || undefined,
      priority: v.priority || undefined,
      source: v.source || undefined,
      scope: v.scope && v.scope !== 'all' ? v.scope : undefined,
      keyword: v.keyword || undefined,
      overdue: v.overdue === '1' || v.overdue === true ? '1' : undefined,
    })
  }

  const cards = useMemo(() => list, [list])

  const slaHint = sla
    ? t('默认 SLA：紧急 {{a}} · 高 {{b}} · 普通 {{c}} · 低 {{d}}（未选手动截止时自动填入）', {
        a: formatSLAHours(sla.urgent_hours),
        b: formatSLAHours(sla.high_hours),
        c: formatSLAHours(sla.normal_hours),
        d: formatSLAHours(sla.low_hours),
      })
    : null

  return (
    <div className="page-list">
      <Row gutter={[16, 16]}>
        <Col xs={12} sm={8} md={4}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            className={`stat-card ticket-kpi-card${params.status === 'open' && !params.overdue && !params.scope ? ' is-selected' : ''}`}
            onClick={() => setParams({ ...params, page: 1, scope: undefined, status: params.status === 'open' && !params.overdue ? undefined : 'open', overdue: undefined })}
          >
            <Statistic title={t('待处理')} value={stats?.open ?? 0} styles={{ content: { color: 'var(--c-primary)' } }} />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            className={`stat-card ticket-kpi-card${params.status === 'in_progress' && !params.overdue && !params.scope ? ' is-selected' : ''}`}
            onClick={() => setParams({ ...params, page: 1, scope: undefined, status: params.status === 'in_progress' && !params.overdue ? undefined : 'in_progress', overdue: undefined })}
          >
            <Statistic title={t('处理中')} value={stats?.in_progress ?? 0} styles={{ content: { color: 'var(--c-orange)' } }} />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            className={`stat-card ticket-kpi-card${params.overdue === '1' && !params.scope ? ' is-selected' : ''}`}
            onClick={() => setParams({ ...params, page: 1, scope: undefined, status: undefined, overdue: params.overdue === '1' && !params.scope ? undefined : '1' })}
          >
            <Statistic title={t('已超时')} value={stats?.overdue ?? 0} styles={{ content: { color: 'var(--c-error)' } }} />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            className={`stat-card ticket-kpi-card${params.scope === 'mine' && !params.overdue ? ' is-selected' : ''}`}
            onClick={() => setParams({ ...params, page: 1, scope: params.scope === 'mine' && !params.overdue ? undefined : 'mine', status: undefined, overdue: undefined })}
          >
            <Statistic title={t('我的未结')} value={stats?.mine_open ?? 0} styles={{ content: { color: 'var(--c-purple)' } }} />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            className={`stat-card ticket-kpi-card${params.scope === 'mine' && params.overdue === '1' ? ' is-selected' : ''}`}
            onClick={() => setParams({ ...params, page: 1, scope: params.scope === 'mine' && params.overdue === '1' ? undefined : 'mine', overdue: params.scope === 'mine' && params.overdue === '1' ? undefined : '1', status: undefined })}
          >
            <Statistic title={t('我的超时')} value={stats?.mine_overdue ?? 0} styles={{ content: { color: 'var(--c-error-strong)' } }} />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            className={`stat-card ticket-kpi-card${params.status === 'resolved' && !params.overdue && !params.scope ? ' is-selected' : ''}`}
            onClick={() => setParams({ ...params, page: 1, scope: undefined, status: params.status === 'resolved' ? undefined : 'resolved', overdue: undefined })}
          >
            <Statistic title={t('已解决')} value={stats?.resolved ?? 0} styles={{ content: { color: 'var(--c-success)' } }} />
          </Card>
        </Col>
      </Row>

      <Card
        className="list-main-card"
        variant="borderless"
        title={t('工单中心')}
        extra={
          <Space wrap>
            {selectedIds.length > 0 && (
              <>
                <Button icon={<UserSwitchOutlined />} loading={batchLoading} onClick={() => setBatchAssignOpen(true)}>
                  {t('批量指派')} ({selectedIds.length})
                </Button>
                <Popconfirm
                  title={t('确认批量关闭选中的 {{n}} 条工单？', { n: selectedIds.length })}
                  onConfirm={() => void handleBatchClose()}
                >
                  <Button danger icon={<CheckCircleOutlined />} loading={batchLoading}>
                    {t('批量关闭')} ({selectedIds.length})
                  </Button>
                </Popconfirm>
              </>
            )}
            <Button icon={<SettingOutlined />} onClick={() => setGovernanceOpen(true)}>
              {t('SLA 与分单')}
            </Button>
            <Button icon={<DownloadOutlined />} disabled={list.length === 0} onClick={handleExportCsv}>
              {t('导出')}
            </Button>
            <Button
              icon={<ReloadOutlined />}
              onClick={() => {
                void fetchList(params)
                void fetchStats()
              }}
            >
              {t('刷新')}
            </Button>
            <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreateOpen(true)}>
              {t('新建工单')}
            </Button>
          </Space>
        }
      >
        {slaHint ? (
          <Text type="secondary" className="ticket-sla-banner">
            {slaHint}
          </Text>
        ) : null}

        <Form form={searchForm} layout="inline" className="list-filter-form" style={{ marginBottom: 16, rowGap: 8 }} onFinish={() => void onSearch()}>
          <Form.Item name="keyword">
            <Input allowClear placeholder={t('单号/标题/联系人')} prefix={<SearchOutlined />} style={{ width: 200 }} />
          </Form.Item>
          <Form.Item name="status">
            <Select allowClear placeholder={t('状态')} options={statusOptions} style={{ width: 120 }} />
          </Form.Item>
          <Form.Item name="priority">
            <Select allowClear placeholder={t('优先级')} options={priorityOptions} style={{ width: 110 }} />
          </Form.Item>
          <Form.Item name="source">
            <Select allowClear placeholder={t('来源')} options={sourceOptions} style={{ width: 120 }} />
          </Form.Item>
          <Form.Item name="scope" initialValue="all">
            <Select options={scopeOptions} style={{ width: 110 }} />
          </Form.Item>
          <Form.Item name="overdue">
            <Select
              allowClear
              placeholder={t('超时筛选')}
              style={{ width: 110 }}
              options={[{ value: '1', label: t('仅超时') }]}
            />
          </Form.Item>
          <Form.Item>
            <Button type="primary" htmlType="submit">
              {t('查询')}
            </Button>
          </Form.Item>
        </Form>

        {loading && cards.length === 0 ? (
          <GlassEmpty text="加载中…" />
        ) : cards.length === 0 ? (
          <GlassEmpty text="暂无工单，可从 IM 坐席台一键转入或点右上角新建" />
        ) : (
          <Row gutter={[16, 16]}>
            {cards.map((card) => {
              const sm = STATUS_META[card.status] || { label: card.status, color: 'default' }
              const pm = PRIORITY_META[card.priority] || { label: card.priority, color: 'default' }
              const overdue = isTicketOverdue(card)
              return (
                <Col key={card.id} xs={24} sm={12} lg={8} xl={6} style={{ display: 'flex' }}>
                  <div
                    role="button"
                    tabIndex={0}
                    className={`ticket-card${overdue ? ' ticket-card-overdue' : ''}`}
                    onClick={() => openDetail(card)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' || e.key === ' ') {
                        e.preventDefault()
                        openDetail(card)
                      }
                    }}
                  >
                    <div
                      className="ticket-card-bar"
                      style={{
                        background: overdue
                          ? 'linear-gradient(90deg, #ef4444, #f87171)'
                          : STATUS_GRADIENT[card.status] || STATUS_GRADIENT.open,
                      }}
                    />
                    <div className="ticket-card-body">
                      <Space orientation="vertical" size={6} style={{ width: '100%', flex: 1 }}>
                        <Space wrap>
                          <Checkbox
                            checked={selectedIds.includes(card.id)}
                            onClick={(e) => e.stopPropagation()}
                            onChange={() => toggleSelect(card.id)}
                          />
                          <Text code>{card.ticket_no}</Text>
                          <Tag color={sm.color}>{t(sm.label)}</Tag>
                          <Tag color={pm.color}>{t(pm.label)}</Tag>
                          {overdue ? <Tag color="red">{t('超时')}</Tag> : null}
                        </Space>
                        <Text strong ellipsis>
                          {card.title}
                        </Text>
                        <Text type="secondary" style={{ fontSize: 12 }}>
                          {t(SOURCE_META[card.source] ?? '') || card.source}
                          {card.contact_name ? ` · ${card.contact_name}` : ''}
                          {card.contact_phone ? ` · ${card.contact_phone}` : ''}
                        </Text>
                        <Text type="secondary" className="cell-time" style={{ fontSize: 12, color: overdue ? 'var(--c-error)' : undefined }}>
                          {formatDateTime(card.created_at)}
                          {card.due_at ? ` · ${t('截止')} ${formatDateTime(card.due_at)}` : ''}
                        </Text>
                      </Space>
                    </div>
                  </div>
                </Col>
              )
            })}
          </Row>
        )}

        <div className="ticket-pagination">
          <Space>
            <Text type="secondary">{t('共 {{n}} 条', { n: total })}</Text>
            <Button
              disabled={params.page <= 1}
              onClick={() => setParams({ ...params, page: params.page - 1 })}
            >
              {t('上一页')}
            </Button>
            <Text>
              {params.page} / {Math.max(1, Math.ceil(total / (params.page_size || 12)))}
            </Text>
            <Button
              disabled={params.page * (params.page_size || 12) >= total}
              onClick={() => setParams({ ...params, page: params.page + 1 })}
            >
              {t('下一页')}
            </Button>
          </Space>
        </div>
      </Card>

      <Modal
        title={t('新建工单')}
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => void onCreate()}
        destroyOnHidden
        width={560}
      >
        <Form form={createForm} layout="vertical" initialValues={{ priority: 'normal', source: 'manual' }}>
          <Form.Item name="title" label={t('标题')} rules={[{ required: true, message: t('请填写标题') }]}>
            <Input maxLength={200} placeholder={t('简要描述问题')} />
          </Form.Item>
          <Form.Item name="description" label={t('描述')}>
            <Input.TextArea rows={4} placeholder={t('现象、复现步骤、客户诉求…')} />
          </Form.Item>
          <Space wrap style={{ width: '100%' }} size="middle">
            <Form.Item name="priority" label={t('优先级')} style={{ marginBottom: 0 }}>
              <Select options={priorityOptions} style={{ width: 120 }} />
            </Form.Item>
            <Form.Item name="source" label={t('来源')} style={{ marginBottom: 0 }}>
              <Select options={sourceOptions} style={{ width: 120 }} />
            </Form.Item>
            <Form.Item
              name="due_at"
              label={t('截止日')}
              extra={t('可留空，将按优先级自动套 SLA')}
              style={{ marginBottom: 0 }}
            >
              <DatePicker />
            </Form.Item>
          </Space>
          <Space wrap style={{ width: '100%', marginTop: 12 }} size="middle">
            <Form.Item name="contact_name" label={t('联系人')} style={{ marginBottom: 0 }}>
              <Input style={{ width: 140 }} />
            </Form.Item>
            <Form.Item name="contact_phone" label={t('电话')} style={{ marginBottom: 0 }}>
              <Input style={{ width: 140 }} />
            </Form.Item>
          </Space>
        </Form>
      </Modal>

      <Modal
        title={t('批量指派工单 ({{n}} 条)', { n: selectedIds.length })}
        open={batchAssignOpen}
        onOk={() => void handleBatchAssign()}
        onCancel={() => setBatchAssignOpen(false)}
        confirmLoading={batchLoading}
        destroyOnHidden
      >
        <Select
          showSearch
          optionFilterProp="label"
          style={{ width: '100%', marginTop: 12 }}
          placeholder={t('请选择处理人')}
          value={batchAssigneeId}
          onChange={(v) => setBatchAssigneeId(v)}
          options={Object.entries(userMap).map(([id, name]) => ({ value: Number(id), label: name }))}
        />
      </Modal>

      <TicketDetailDrawer
        open={detailOpen}
        ticketId={detailId && detailId > 0 ? detailId : null}
        onClose={closeDetail}
        onChanged={() => {
          void fetchList(params)
          void fetchStats()
        }}
      />

      <TicketGovernanceModal
        open={governanceOpen}
        onClose={() => {
          setGovernanceOpen(false)
          getTicketSLAPolicy()
            .then(setSla)
            .catch(() => {})
        }}
      />
    </div>
  )
}
