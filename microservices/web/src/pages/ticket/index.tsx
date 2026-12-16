import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Button,
  Card,
  Checkbox,
  Col,
  DatePicker,
  Dropdown,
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
import {
  AppstoreOutlined,
  BarChartOutlined,
  CheckCircleOutlined,
  DownloadOutlined,
  PlusOutlined,
  ProjectOutlined,
  ReloadOutlined,
  RobotOutlined,
  SearchOutlined,
  SettingOutlined,
  StarFilled,
  TagOutlined,
  UserSwitchOutlined,
} from '@ant-design/icons'
import dayjs from 'dayjs'
import { message } from '@/utils/feedback'
import {
  aiTriageTicket,
  batchTickets,
  changeTicketStatus,
  createTicket,
  exportTicketsCsv,
  getTicketSLAPolicy,
  getTicketStats,
  listTickets,
  listTicketTemplates,
  PRIORITY_META,
  SOURCE_META,
  STATUS_META,
  TICKET_CATEGORIES,
  type Ticket,
  type TicketSLAPolicy,
  type TicketStats,
  type TicketStatus,
  type TicketTemplate,
} from '@/api/ticket'
import TicketDetailDrawer from '@/components/ticket/TicketDetailDrawer'
import TicketGovernanceModal from './TicketGovernanceModal'
import TicketKanbanBoard from './TicketKanbanBoard'
import TicketAnalyticsPanel from './TicketAnalyticsPanel'
import { isTicketOverdue, notifyTicketStatsRefresh } from '@/components/ticket/ticketMeta'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import { useTableQuery } from '@/hooks/useTableQuery'
import { useUrlParams } from '@/hooks/useUrlParams'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { formatDateTime } from '@/utils/format'
import '@/styles/ticket.css'

const { Text } = Typography

interface SearchParams {
  view?: string
  status?: string
  priority?: string
  category?: string
  tag?: string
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
  const categoryOptions = useMemo(
    () => TICKET_CATEGORIES.map((c) => ({ value: c, label: t(c) })),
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

  const [stats, setStats] = useState<TicketStats | null>(null)
  const [sla, setSla] = useState<TicketSLAPolicy | null>(null)
  const [templates, setTemplates] = useState<TicketTemplate[]>([])
  const [params, setParams] = useUrlParams<SearchParams>({ page: 1, page_size: 12 })

  const activeView = params.view === 'kanban' ? 'kanban' : params.view === 'analytics' ? 'analytics' : 'cards'
  const detailId = params.id ? Number(params.id) : null
  const detailOpen = !!(detailId && detailId > 0)

  const queryParams = useMemo(
    () => ({
      view: activeView,
      page: activeView === 'kanban' ? 1 : params.page,
      page_size: activeView === 'kanban' ? 60 : params.page_size,
      status: activeView === 'kanban' ? undefined : params.status,
      priority: params.priority,
      category: params.category,
      tag: params.tag,
      source: params.source,
      scope: params.scope === 'all' ? undefined : params.scope,
      keyword: params.keyword,
      overdue: params.overdue === '1' ? '1' : undefined,
    }),
    [
      activeView,
      params.page,
      params.page_size,
      params.status,
      params.priority,
      params.category,
      params.tag,
      params.source,
      params.scope,
      params.keyword,
      params.overdue,
    ],
  )

  const fetchTicketList = useCallback(async (p: typeof queryParams) => {
    const res = await listTickets({
      status: p.status,
      priority: p.priority,
      category: p.category,
      tag: p.tag,
      source: p.source,
      keyword: p.keyword,
      overdue: p.overdue,
      scope: p.scope,
      page: p.page,
      page_size: p.page_size,
    })
    return { list: res.list ?? [], total: res.total ?? 0 }
  }, [])

  const onListError = useCallback(() => {
    message.error(t('获取工单失败'))
  }, [t])

  const {
    list,
    total,
    loading,
    reload: reloadList,
  } = useTableQuery({
    params: queryParams,
    fetcher: fetchTicketList,
    onError: onListError,
    enabled: activeView !== 'analytics',
  })

  const [createOpen, setCreateOpen] = useState(false)
  const [governanceOpen, setGovernanceOpen] = useState(false)
  const [createForm] = Form.useForm()
  const [searchForm] = Form.useForm()
  const userMap = useUserNameMap()
  const userOptions = useMemo(
    () => Object.entries(userMap).map(([id, name]) => ({ value: Number(id), label: name })),
    [userMap],
  )

  const [selectedIds, setSelectedIds] = useState<number[]>([])
  const [batchLoading, setBatchLoading] = useState(false)
  const [batchAssignOpen, setBatchAssignOpen] = useState(false)
  const [batchAssigneeId, setBatchAssigneeId] = useState<number | undefined>(undefined)
  const [batchTagsOpen, setBatchTagsOpen] = useState(false)
  const [batchTags, setBatchTags] = useState<string[]>([])
  const [exporting, setExporting] = useState(false)

  // AI triage state inside Create Modal
  const [triaging, setTriaging] = useState(false)
  const [triageHint, setTriageHint] = useState<string>('')

  const toggleSelect = (id: number) => {
    setSelectedIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]))
  }

  const toggleSelectAll = () => {
    if (selectedIds.length === list.length && list.length > 0) {
      setSelectedIds([])
    } else {
      setSelectedIds(list.map((x) => x.id))
    }
  }

  const runBatchAction = async (
    payload: Parameters<typeof batchTickets>[0],
    successText: (n: number) => string,
  ) => {
    if (payload.ids.length === 0) return
    setBatchLoading(true)
    try {
      const res = await batchTickets(payload)
      message.success(successText(res.updated))
      setSelectedIds([])
      notifyTicketStatsRefresh()
      void reloadList()
      void fetchStats()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('批量操作失败'))
    } finally {
      setBatchLoading(false)
    }
  }

  const handleBatchAssign = async () => {
    if (selectedIds.length === 0 || !batchAssigneeId) {
      message.warning(t('请选择指派目标处理人'))
      return
    }
    await runBatchAction(
      { ids: selectedIds, action: 'assign', assignee_user_id: batchAssigneeId },
      (n) => t('已批量指派 {{n}} 条工单', { n }),
    )
    setBatchAssignOpen(false)
    setBatchAssigneeId(undefined)
  }

  const handleBatchTags = async () => {
    if (selectedIds.length === 0 || batchTags.length === 0) {
      message.warning(t('请至少输入一个标签'))
      return
    }
    await runBatchAction(
      { ids: selectedIds, action: 'add_tags', tags: batchTags },
      (n) => t('已为 {{n}} 条工单追加标签', { n }),
    )
    setBatchTagsOpen(false)
    setBatchTags([])
  }

  const handleExportCsv = async () => {
    setExporting(true)
    try {
      const blob = await exportTicketsCsv({
        status: params.status,
        priority: params.priority,
        category: params.category,
        tag: params.tag,
        source: params.source,
        keyword: params.keyword,
        overdue: params.overdue === '1' ? '1' : undefined,
        scope: params.scope === 'all' ? undefined : params.scope,
      })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `tickets-${dayjs().format('YYYYMMDD-HHmm')}.csv`
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      URL.revokeObjectURL(url)
      message.success(t('工单 CSV 已导出'))
    } catch {
      message.error(t('导出失败'))
    } finally {
      setExporting(false)
    }
  }

  const fetchStats = useCallback(async () => {
    try {
      setStats(await getTicketStats())
      notifyTicketStatsRefresh()
    } catch {
      /* ignore */
    }
  }, [])

  const fetchTemplates = useCallback(async () => {
    try {
      const res = await listTicketTemplates(true)
      setTemplates(res.list ?? [])
    } catch {
      /* ignore */
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    void Promise.resolve().then(() => {
      if (cancelled) return
      void fetchStats()
      void fetchTemplates()
      getTicketSLAPolicy()
        .then((policy) => {
          if (!cancelled) setSla(policy)
        })
        .catch(() => {})
    })
    return () => {
      cancelled = true
    }
  }, [fetchStats, fetchTemplates])

  useEffect(() => {
    searchForm.setFieldsValue({
      status: params.status,
      priority: params.priority,
      category: params.category,
      tag: params.tag,
      source: params.source,
      scope: params.scope || 'all',
      keyword: params.keyword,
      overdue: params.overdue === '1' ? '1' : undefined,
    })
  }, [
    searchForm,
    params.status,
    params.priority,
    params.category,
    params.tag,
    params.source,
    params.scope,
    params.keyword,
    params.overdue,
  ])

  function openDetail(row: Ticket) {
    setParams({ ...params, id: String(row.id) })
  }

  function closeDetail() {
    const next = { ...params }
    delete next.id
    setParams(next)
  }

  function applyTemplateToCreateForm(tplId: number) {
    const tpl = templates.find((x) => x.id === tplId)
    if (!tpl) return
    createForm.setFieldsValue({
      title: tpl.default_title || createForm.getFieldValue('title'),
      description: tpl.default_body || createForm.getFieldValue('description'),
      priority: tpl.default_priority || 'normal',
      category: tpl.default_category || undefined,
      tags: tpl.default_tags ?? [],
      assignee_user_id: tpl.default_assignee_id || undefined,
    })
    message.success(t('已套用模板「{{name}}」', { name: tpl.name }))
  }

  async function onAITriage() {
    const title = String(createForm.getFieldValue('title') || '').trim()
    const description = String(createForm.getFieldValue('description') || '').trim()
    if (!title && !description) {
      message.warning(t('请先填写标题或描述再执行 AI 定级'))
      return
    }
    setTriaging(true)
    try {
      const res = await aiTriageTicket(title, description)
      createForm.setFieldsValue({
        priority: res.priority,
        category: res.category,
        tags: res.tags,
      })
      setTriageHint(res.reason)
      message.success(t('AI 已推荐优先级与分类标签'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('AI 智能定级失败'))
    } finally {
      setTriaging(false)
    }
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
        category: values.category,
        tags: values.tags || [],
        source: values.source || 'manual',
        assignee_user_id: values.assignee_user_id || 0,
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
      setTriageHint('')
      createForm.resetFields()
      void reloadList()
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
      category: v.category || undefined,
      tag: v.tag || undefined,
      source: v.source || undefined,
      scope: v.scope && v.scope !== 'all' ? v.scope : undefined,
      keyword: v.keyword || undefined,
      overdue: v.overdue === '1' || v.overdue === true ? '1' : undefined,
    })
  }

  const handleKanbanMove = async (ticketId: number, toStatus: TicketStatus) => {
    try {
      await changeTicketStatus(ticketId, toStatus, t('看板拖拽推进'))
      message.success(t('状态已更新'))
      void reloadList()
      void fetchStats()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('状态流转失败'))
    }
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
            onClick={() => setParams({ ...params, view: activeView === 'analytics' ? 'cards' : params.view, page: 1, scope: undefined, status: params.status === 'open' && !params.overdue ? undefined : 'open', overdue: undefined })}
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
            onClick={() => setParams({ ...params, view: activeView === 'analytics' ? 'cards' : params.view, page: 1, scope: undefined, status: params.status === 'in_progress' && !params.overdue ? undefined : 'in_progress', overdue: undefined })}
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
            onClick={() => setParams({ ...params, view: activeView === 'analytics' ? 'cards' : params.view, page: 1, scope: undefined, status: undefined, overdue: params.overdue === '1' && !params.scope ? undefined : '1' })}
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
            onClick={() => setParams({ ...params, view: activeView === 'analytics' ? 'cards' : params.view, page: 1, scope: params.scope === 'mine' && !params.overdue ? undefined : 'mine', status: undefined, overdue: undefined })}
          >
            <Statistic title={t('我的未结')} value={stats?.mine_open ?? 0} styles={{ content: { color: 'var(--c-purple)' } }} />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            className={`stat-card ticket-kpi-card${params.status === 'resolved' && !params.overdue && !params.scope ? ' is-selected' : ''}`}
            onClick={() => setParams({ ...params, view: activeView === 'analytics' ? 'cards' : params.view, page: 1, scope: undefined, status: params.status === 'resolved' ? undefined : 'resolved', overdue: undefined })}
          >
            <Statistic title={t('已解决')} value={stats?.resolved ?? 0} styles={{ content: { color: 'var(--c-success)' } }} />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card
            size="small"
            variant="borderless"
            hoverable
            className={`stat-card ticket-kpi-card${activeView === 'analytics' ? ' is-selected' : ''}`}
            onClick={() => setParams({ ...params, view: activeView === 'analytics' ? 'cards' : 'analytics' })}
          >
            <Statistic
              title={t('平均满意度')}
              value={stats?.avg_rating != null ? stats.avg_rating.toFixed(1) : '—'}
              suffix={stats?.rated_count ? `/ 5` : undefined}
              styles={{ content: { color: '#d97706' } }}
            />
          </Card>
        </Col>
      </Row>

      <Card
        className="list-main-card"
        variant="borderless"
        title={
          <Space size={12} wrap>
            <span>{t('工单中心')}</span>
            <GlassSegmented
              size="sm"
              aria-label={t('工单视图切换')}
              value={activeView}
              onChange={(v) => setParams({ ...params, view: String(v), page: 1 })}
              options={[
                { value: 'cards', label: <Space size={4}><AppstoreOutlined />{t('卡片')}</Space> },
                { value: 'kanban', label: <Space size={4}><ProjectOutlined />{t('看板')}</Space> },
                { value: 'analytics', label: <Space size={4}><BarChartOutlined />{t('统计分析')}</Space> },
              ]}
            />
          </Space>
        }
        extra={
          <Space wrap>
            <Button icon={<SettingOutlined />} onClick={() => setGovernanceOpen(true)}>
              {t('治理与模板')}
            </Button>
            {activeView !== 'analytics' && (
              <>
                <Button icon={<DownloadOutlined />} loading={exporting} onClick={() => void handleExportCsv()}>
                  {t('导出 CSV')}
                </Button>
                <Button
                  icon={<ReloadOutlined />}
                  onClick={() => {
                    void reloadList()
                    void fetchStats()
                  }}
                >
                  {t('刷新')}
                </Button>
              </>
            )}
            <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreateOpen(true)}>
              {t('新建工单')}
            </Button>
          </Space>
        }
      >
        {activeView === 'analytics' ? (
          <TicketAnalyticsPanel userMap={userMap} />
        ) : (
          <>
            {slaHint ? (
              <Text type="secondary" className="ticket-sla-banner">
                {slaHint}
              </Text>
            ) : null}

            <Form
              form={searchForm}
              layout="inline"
              className="list-filter-form"
              style={{ marginBottom: 14, rowGap: 8 }}
              onFinish={() => void onSearch()}
            >
              <Form.Item name="keyword">
                <Input allowClear placeholder={t('单号/标题/联系人/标签')} prefix={<SearchOutlined />} style={{ width: 200 }} />
              </Form.Item>
              {activeView === 'cards' && (
                <Form.Item name="status">
                  <Select allowClear placeholder={t('状态')} options={statusOptions} style={{ width: 110 }} />
                </Form.Item>
              )}
              <Form.Item name="priority">
                <Select allowClear placeholder={t('优先级')} options={priorityOptions} style={{ width: 100 }} />
              </Form.Item>
              <Form.Item name="category">
                <Select allowClear placeholder={t('分类')} options={categoryOptions} style={{ width: 115 }} />
              </Form.Item>
              <Form.Item name="tag">
                <Input allowClear placeholder={t('按标签筛选')} style={{ width: 115 }} />
              </Form.Item>
              <Form.Item name="source">
                <Select allowClear placeholder={t('来源')} options={sourceOptions} style={{ width: 105 }} />
              </Form.Item>
              <Form.Item name="scope" initialValue="all">
                <Select options={scopeOptions} style={{ width: 95 }} />
              </Form.Item>
              <Form.Item name="overdue">
                <Select
                  allowClear
                  placeholder={t('超时筛选')}
                  style={{ width: 100 }}
                  options={[{ value: '1', label: t('仅超时') }]}
                />
              </Form.Item>
              <Form.Item>
                <Button type="primary" htmlType="submit">
                  {t('查询')}
                </Button>
              </Form.Item>
            </Form>

            {activeView === 'cards' && selectedIds.length > 0 && (
              <div className="ticket-bulk-bar">
                <Space wrap>
                  <Checkbox
                    checked={selectedIds.length === list.length && list.length > 0}
                    indeterminate={selectedIds.length > 0 && selectedIds.length < list.length}
                    onChange={toggleSelectAll}
                  >
                    {t('已选 {{n}} 条工单', { n: selectedIds.length })}
                  </Checkbox>
                  <Button size="small" type="link" onClick={() => setSelectedIds([])}>
                    {t('清空选择')}
                  </Button>
                </Space>
                <Space wrap>
                  <Button size="small" icon={<UserSwitchOutlined />} loading={batchLoading} onClick={() => setBatchAssignOpen(true)}>
                    {t('批量指派')}
                  </Button>
                  <Dropdown
                    menu={{
                      items: priorityOptions.map((o) => ({
                        key: o.value,
                        label: o.label,
                        onClick: () =>
                          void runBatchAction(
                            { ids: selectedIds, action: 'priority', priority: o.value },
                            (n) => t('已批量调整 {{n}} 条工单优先级', { n }),
                          ),
                      })),
                    }}
                  >
                    <Button size="small" loading={batchLoading}>{t('批量改优先级')}</Button>
                  </Dropdown>
                  <Button size="small" icon={<TagOutlined />} loading={batchLoading} onClick={() => setBatchTagsOpen(true)}>
                    {t('批量加标签')}
                  </Button>
                  <Button
                    size="small"
                    loading={batchLoading}
                    onClick={() =>
                      void runBatchAction(
                        { ids: selectedIds, action: 'status', status: 'resolved', note: t('批量标记已解决') },
                        (n) => t('已批量解决 {{n}} 条工单', { n }),
                      )
                    }
                  >
                    {t('批量解决')}
                  </Button>
                  <Popconfirm
                    title={t('确认批量关闭选中的 {{n}} 条工单？', { n: selectedIds.length })}
                    onConfirm={() =>
                      void runBatchAction(
                        { ids: selectedIds, action: 'status', status: 'closed', note: t('批量关闭') },
                        (n) => t('已批量关闭 {{n}} 条工单', { n }),
                      )
                    }
                  >
                    <Button size="small" danger icon={<CheckCircleOutlined />} loading={batchLoading}>
                      {t('批量关闭')}
                    </Button>
                  </Popconfirm>
                </Space>
              </div>
            )}

            {activeView === 'kanban' ? (
              <TicketKanbanBoard
                tickets={cards}
                userMap={userMap}
                onOpenDetail={openDetail}
                onMoveStatus={handleKanbanMove}
              />
            ) : loading && cards.length === 0 ? (
              <GlassEmpty text={t('加载中…')} />
            ) : cards.length === 0 ? (
              <GlassEmpty text={t('暂无工单，可从 IM 坐席台一键转入或点右上角新建')} />
            ) : (
              <>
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
                                {card.rating_score ? (
                                  <Tag color="gold" variant="filled">
                                    <StarFilled /> {card.rating_score}
                                  </Tag>
                                ) : null}
                              </Space>
                              <Text strong ellipsis>
                                {card.title}
                              </Text>
                              {(card.category || (card.tags && card.tags.length > 0)) && (
                                <Space size={4} wrap>
                                  {card.category ? <Tag color="purple" variant="filled">{card.category}</Tag> : null}
                                  {(card.tags || []).slice(0, 3).map((tg) => (
                                    <Tag key={tg} variant="filled">{tg}</Tag>
                                  ))}
                                </Space>
                              )}
                              <Text type="secondary" style={{ fontSize: 12 }}>
                                {card.assignee_user_id ? displayUserName(userMap, card.assignee_user_id) : t('未指派')}
                                {' · '}
                                {t(SOURCE_META[card.source] ?? '') || card.source}
                                {card.contact_name ? ` · ${card.contact_name}` : ''}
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
              </>
            )}
          </>
        )}
      </Card>

      <Modal
        title={t('新建工单')}
        open={createOpen}
        onCancel={() => {
          setCreateOpen(false)
          setTriageHint('')
        }}
        onOk={() => void onCreate()}
        destroyOnHidden
        width={620}
      >
        <Form form={createForm} layout="vertical" initialValues={{ priority: 'normal', source: 'manual' }}>
          {templates.length > 0 && (
            <Form.Item label={t('快速套用模板')}>
              <Select
                allowClear
                placeholder={t('选择工单模板自动填充字段…')}
                options={templates.map((tpl) => ({ value: tpl.id, label: tpl.name }))}
                onChange={(v) => { if (v) applyTemplateToCreateForm(v) }}
              />
            </Form.Item>
          )}
          <Form.Item name="title" label={t('标题')} rules={[{ required: true, message: t('请填写标题') }]}>
            <Input maxLength={200} placeholder={t('简要描述问题')} />
          </Form.Item>
          <Form.Item
            name="description"
            label={
              <Space style={{ width: '100%', justifyContent: 'space-between' }}>
                <span>{t('描述')}</span>
                <Button
                  size="small"
                  type="link"
                  icon={<RobotOutlined />}
                  loading={triaging}
                  style={{ padding: 0 }}
                  onClick={() => void onAITriage()}
                >
                  {t('AI 智能定级与分类')}
                </Button>
              </Space>
            }
          >
            <Input.TextArea rows={4} placeholder={t('现象、复现步骤、客户诉求…')} />
          </Form.Item>
          {triageHint ? (
            <Text type="secondary" style={{ display: 'block', marginTop: -12, marginBottom: 12, fontSize: 12 }}>
              <RobotOutlined /> {t('AI 建议理由')}：{triageHint}
            </Text>
          ) : null}
          <Space wrap style={{ width: '100%' }} size="middle">
            <Form.Item name="priority" label={t('优先级')} style={{ marginBottom: 0 }}>
              <Select options={priorityOptions} style={{ width: 110 }} />
            </Form.Item>
            <Form.Item name="category" label={t('分类')} style={{ marginBottom: 0 }}>
              <Select allowClear options={categoryOptions} placeholder={t('选择分类')} style={{ width: 130 }} />
            </Form.Item>
            <Form.Item name="source" label={t('来源')} style={{ marginBottom: 0 }}>
              <Select options={sourceOptions} style={{ width: 110 }} />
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
          <Form.Item name="tags" label={t('标签')} style={{ marginTop: 12 }}>
            <Select mode="tags" placeholder={t('输入标签后回车')} />
          </Form.Item>
          <Space wrap style={{ width: '100%' }} size="middle">
            <Form.Item name="assignee_user_id" label={t('指派处理人')} style={{ marginBottom: 0 }}>
              <Select allowClear showSearch optionFilterProp="label" placeholder={t('留空走自动分单')} style={{ width: 150 }} options={userOptions} />
            </Form.Item>
            <Form.Item name="contact_name" label={t('联系人')} style={{ marginBottom: 0 }}>
              <Input style={{ width: 130 }} />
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
          options={userOptions}
        />
      </Modal>

      <Modal
        title={t('批量追加标签 ({{n}} 条)', { n: selectedIds.length })}
        open={batchTagsOpen}
        onOk={() => void handleBatchTags()}
        onCancel={() => setBatchTagsOpen(false)}
        confirmLoading={batchLoading}
        destroyOnHidden
      >
        <Select
          mode="tags"
          style={{ width: '100%', marginTop: 12 }}
          placeholder={t('输入标签后回车添加')}
          value={batchTags}
          onChange={(v) => setBatchTags(v)}
        />
      </Modal>

      <TicketDetailDrawer
        open={detailOpen}
        ticketId={detailId && detailId > 0 ? detailId : null}
        onClose={closeDetail}
        onOpenTicket={(id) => setParams({ ...params, id: String(id) })}
        onChanged={() => {
          void reloadList()
          void fetchStats()
        }}
      />

      <TicketGovernanceModal
        open={governanceOpen}
        onCatalogChanged={() => void fetchTemplates()}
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
