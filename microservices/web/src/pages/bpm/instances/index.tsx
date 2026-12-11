import { useCallback, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import {
  Button,
  Drawer,
  Grid,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd'
import {
  BarChartOutlined,
  BellOutlined,
  DownloadOutlined,
  EditOutlined,
  EyeOutlined,
  PlayCircleOutlined,
  PrinterOutlined,
  ReloadOutlined,
  RollbackOutlined,
  SolutionOutlined,
  StopOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import { message } from '@/utils/feedback'
import {
  BPM_INSTANCE_STATUS_META,
  cancelInstance,
  getInstance,
  getTask,
  listAllInstances,
  listMyInstances,
  listTodoTasks,
  remindInstance,
  resumeInstance,
  terminateInstance,
  type BpmInstance,
} from '@/api/bpm'
import BpmInstanceTimeline from '@/components/bpm/BpmInstanceTimeline'
import BpmPrintModal from '@/components/bpm/BpmPrintModal'
import BpmResubmitModal from '@/components/bpm/BpmResubmitModal'
import BpmStatsPanel from '@/components/bpm/BpmStatsPanel'
import ListPageShell from '@/components/common/ListPageShell'
import TableToolbar from '@/components/common/TableToolbar'
import TableRowActions from '@/components/common/TableRowActions'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import { useTableQuery } from '@/hooks/useTableQuery'
import { useAppSelector } from '@/hooks/store'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { useUrlParams } from '@/hooks/useUrlParams'
import { formatDateTime } from '@/utils/format'
import { downloadCsv } from '@/utils/exportCsv'

interface SearchParams {
  status?: string
  page: number
  page_size: number
}

export default function BpmInstancesPage() {
  const { t } = useTranslation()
  const isPlatform = !!useAppSelector((s) => s.auth.userInfo)?.is_platform_admin
  const screens = Grid.useBreakpoint()
  const compactActions = !screens.md
  const userMap = useUserNameMap()
  // M3 管理视图：平台管理员可切「全部实例」，配合终止动作处置挂起/异常实例
  const [scope, setScope] = useState<'my' | 'all'>('my')
  const [params, setParams] = useUrlParams<SearchParams>(
    { page: 1, page_size: 10 },
    ['page', 'page_size'],
  )
  const [detail, setDetail] = useState<BpmInstance | null>(null)
  const [searchParams, setSearchParams] = useSearchParams()
  const [terminateFor, setTerminateFor] = useState<BpmInstance | null>(null)
  const [terminateReason, setTerminateReason] = useState('')
  const [terminating, setTerminating] = useState(false)
  const [resumeFor, setResumeFor] = useState<BpmInstance | null>(null)
  const [resumeAssignees, setResumeAssignees] = useState<number[]>([])
  const [resumeComment, setResumeComment] = useState('')
  const [resuming, setResuming] = useState(false)
  // 被退回的实例（有 pending 重提任务的）：instance_id → 可重提。
  // 识别手法：我的待办里落在这些实例上的任务，其详情动作列表含 resubmit（契约唯一权威信号）。
  const [resubmitable, setResubmitable] = useState<Record<number, boolean>>({})
  const [resubmitFor, setResubmitFor] = useState<number | null>(null)
  const [printFor, setPrintFor] = useState<number | null>(null)
  const [analyticsOpen, setAnalyticsOpen] = useState(false)

  const STATUS_OPTIONS = useMemo(
    () => Object.entries(BPM_INSTANCE_STATUS_META).map(([value, meta]) => ({
      value,
      label: t(meta.label),
    })),
    [t],
  )

  const detectResubmitable = async (rows: BpmInstance[]) => {
    const running = new Set(rows.filter((i) => i.status === 'running').map((i) => i.id))
    if (!running.size) {
      setResubmitable({})
      return
    }
    try {
      const todo = await listTodoTasks({ page: 1, page_size: 100 }, true)
      const candidates = (todo?.list ?? []).filter((task) => running.has(task.instance_id))
      const map: Record<number, boolean> = {}
      await Promise.all(
        candidates.map(async (task) => {
          const d = await getTask(task.id, true).catch(() => null)
          if (d?.actions?.includes('resubmit')) map[task.instance_id] = true
        }),
      )
      setResubmitable(map)
    } catch {
      setResubmitable({})
    }
  }

  const queryParams = useMemo(() => ({ ...params, scope }), [params, scope])
  const fetcher = useCallback(
    async (p: SearchParams & { scope: 'my' | 'all' }) => {
      const res = p.scope === 'all' ? await listAllInstances(p) : await listMyInstances(p)
      if (p.scope === 'my') void detectResubmitable(res.list ?? [])
      else setResubmitable({})
      return { list: res.list ?? [], total: res.total ?? 0 }
    },
    // detectResubmitable 引用稳定（仅 setState），可安全省略依赖
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  )
  const { list, total, loading, reload } = useTableQuery({
    params: queryParams,
    fetcher,
    onError: useCallback(() => {
      // 错误提示由 request 拦截器统一弹出
    }, []),
  })

  // 站内信深链：/bpm/instances?id=<instance_id> 自动打开实例详情抽屉
  useEffect(() => {
    const raw = searchParams.get('id')
    if (!raw) return
    const instId = Number(raw)
    if (!Number.isFinite(instId) || instId <= 0) return
    let alive = true
    void getInstance(instId, true)
      .then((inst) => {
        if (alive && inst) setDetail(inst)
      })
      .finally(() => {
        if (!alive) return
        const next = new URLSearchParams(searchParams)
        next.delete('id')
        setSearchParams(next, { replace: true })
      })
    return () => {
      alive = false
    }
  }, [searchParams, setSearchParams])

  const onTerminate = async () => {
    if (!terminateFor) return
    if (!terminateReason.trim()) {
      message.warning(t('请填写终止原因'))
      return
    }
    setTerminating(true)
    try {
      await terminateInstance(terminateFor.id, terminateReason.trim())
      message.success(t('已终止'))
      setTerminateFor(null)
      setTerminateReason('')
      setDetail(null)
      void reload()
    } catch {
      // 拦截器统一提示
    } finally {
      setTerminating(false)
    }
  }

  const onCancel = async (row: BpmInstance) => {
    try {
      await cancelInstance(row.id)
      message.success(t('已撤销'))
      setDetail(null)
      void reload()
    } catch {
      // 已有人审批时后端会拒绝撤销，拦截器统一提示原因
    }
  }

  const onRemind = async (row: BpmInstance) => {
    try {
      const res = await remindInstance(row.id)
      message.success(t('已发送催办提醒（覆盖 {{n}} 条待办）', { n: res.pending_tasks }))
    } catch {
      // 5 分钟冷却或权限错误由拦截器提示
    }
  }

  const onResume = async () => {
    if (!resumeFor) return
    setResuming(true)
    try {
      const override =
        resumeAssignees.length > 0 && resumeFor.current_node_id
          ? { [resumeFor.current_node_id]: resumeAssignees }
          : undefined
      await resumeInstance(resumeFor.id, {
        override_assignees: override,
        comment: resumeComment.trim() || undefined,
      })
      message.success(t('挂起实例已恢复推进'))
      setResumeFor(null)
      setResumeAssignees([])
      setResumeComment('')
      setDetail(null)
      void reload()
    } catch {
      // 拦截器提示
    } finally {
      setResuming(false)
    }
  }

  const columns: ColumnsType<BpmInstance> = [
    {
      title: t('审批事项'),
      dataIndex: 'title',
      render: (v: string, row) => (
        <div>
          <span style={{ fontWeight: 500 }}>{v}</span>
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }} className="cell-mono">
              {row.definition_key}
            </Typography.Text>
          </div>
        </div>
      ),
    },
    {
      title: t('业务类型'),
      dataIndex: 'biz_type',
      width: 130,
      responsive: ['md'],
      render: (v?: string) => (v ? <Tag variant="filled">{v}</Tag> : <span className="cell-muted">—</span>),
    },
    ...(scope === 'all'
      ? [
          {
            title: t('发起人'),
            dataIndex: 'initiator_id',
            width: 110,
            responsive: ['sm'],
            render: (v: number, row: BpmInstance) =>
              row.initiator_name || displayUserName(userMap, v),
          } as ColumnsType<BpmInstance>[number],
        ]
      : []),
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 110,
      responsive: ['sm'],
      render: (v: string) => {
        const meta = BPM_INSTANCE_STATUS_META[v] ?? { label: v, color: 'default' }
        return <Tag color={meta.color}>{t(meta.label)}</Tag>
      },
    },
    { title: t('发起时间'), dataIndex: 'created_at', width: 170, className: 'cell-time', render: formatDateTime, responsive: ['md'] },
    {
      title: t('完成时间'),
      dataIndex: 'finished_at',
      width: 170,
      className: 'cell-time',
      responsive: ['lg'],
      render: (v?: string) => (v ? formatDateTime(v) : <span className="cell-muted">—</span>),
    },
    {
      title: t('操作'),
      width: compactActions ? 48 : scope === 'all' ? 96 : 132,
      align: 'center' as const,
      fixed: 'right' as const,
      render: (_, row) => (
        <TableRowActions
          menuOnly={compactActions}
          maxInline={2}
          ariaLabel={t('更多操作：{{title}}', { title: row.title })}
          actions={[
            {
              key: 'detail',
              label: t('详情'),
              icon: <EyeOutlined />,
              onClick: () => setDetail(row),
            },
            {
              key: 'print',
              label: t('打印'),
              icon: <PrinterOutlined />,
              onClick: () => setPrintFor(row.id),
            },
            {
              key: 'resubmit',
              label: t('重新提交'),
              icon: <EditOutlined />,
              show: scope === 'my' && row.status === 'running' && Boolean(resubmitable[row.id]),
              onClick: () => setResubmitFor(row.id),
            },
            {
              key: 'remind',
              label: t('催办'),
              icon: <BellOutlined />,
              show: row.status === 'running',
              onClick: () => { void onRemind(row) },
            },
            {
              key: 'resume',
              label: t('恢复'),
              icon: <PlayCircleOutlined />,
              show: isPlatform && row.status === 'suspended',
              onClick: () => {
                setResumeAssignees([])
                setResumeComment('')
                setResumeFor(row)
              },
            },
            {
              key: 'cancel',
              label: t('撤销'),
              icon: <RollbackOutlined />,
              danger: true,
              show: scope === 'my' && row.status === 'running',
              confirm: {
                title: t('撤销该审批？'),
                description: t('仅在尚无人审批时可撤销'),
              },
              onClick: () => { void onCancel(row) },
            },
            {
              key: 'terminate',
              label: t('终止'),
              icon: <StopOutlined />,
              danger: true,
              show: isPlatform && (row.status === 'running' || row.status === 'suspended'),
              onClick: () => {
                setTerminateReason('')
                setTerminateFor(row)
              },
            },
          ]}
        />
      ),
    },
  ]

  return (
    <ListPageShell
      className="bpm-instances-page"
      toolbar={
        <TableToolbar
          title={scope === 'all' ? '全部审批实例' : '我发起的审批'}
          total={total}
          icon={<SolutionOutlined />}
          gradient="linear-gradient(135deg, #2dd4bf, #0d9488)"
          glow="rgba(13, 148, 136, 0.4)"
          description={
            scope === 'all'
              ? '租户内全部审批实例（管理视图）；审批中/已挂起的实例可强制终止'
              : '我发起的审批实例与流转进度；无人审批前可撤销'
          }
          extra={
            <Space wrap>
              {isPlatform && (
                <GlassSegmented
                  size="sm"
                  aria-label={t('我发起的')}
                  value={scope}
                  options={[
                    { label: t('我发起的'), value: 'my' },
                    { label: t('全部（管理）'), value: 'all' },
                  ]}
                  onChange={(v) => {
                    setScope(v as 'my' | 'all')
                    setParams({ ...params, page: 1 })
                  }}
                />
              )}
              <Select
                placeholder={t('状态')}
                allowClear
                style={{ width: 120 }}
                options={STATUS_OPTIONS}
                value={params.status}
                onChange={(v) => setParams({ ...params, page: 1, status: v })}
              />
              <Button
                icon={<DownloadOutlined />}
                disabled={list.length === 0}
                onClick={() => {
                  downloadCsv(
                    'bpm-instances.csv',
                    [
                      { header: 'ID', value: (r) => r.id },
                      { header: t('标题'), value: (r) => r.title },
                      { header: t('流程'), value: (r) => r.definition_key },
                      { header: t('发起人'), value: (r) => r.initiator_name || displayUserName(userMap, r.initiator_id) },
                      { header: t('状态'), value: (r) => t(BPM_INSTANCE_STATUS_META[r.status]?.label || r.status) },
                      { header: t('发起时间'), value: (r) => formatDateTime(r.created_at) },
                    ],
                    list,
                  )
                }}
              >
                {t('导出')}
              </Button>
              {isPlatform && (
                <Button icon={<BarChartOutlined />} onClick={() => setAnalyticsOpen(true)}>
                  {t('耗时瓶颈分析')}
                </Button>
              )}
              <Button icon={<ReloadOutlined />} onClick={() => void reload()}>
                {t('刷新')}
              </Button>
            </Space>
          }
        />}
      >
        <Table
          rowKey="id"
          className="list-table"
          columns={columns}
          dataSource={list}
          loading={loading}
          locale={{ emptyText: <GlassEmpty text="暂无发起的审批" compact /> }}
          pagination={{
            total,
            current: params.page,
            pageSize: params.page_size,
            showSizeChanger: true,
            showTotal: (n) => t('共 {{n}} 条', { n }),
            onChange: (page, page_size) => setParams({ ...params, page, page_size }),
          }}
         scroll={{ x: 960 }} />

      <Drawer
        title={detail ? detail.title : t('审批详情')}
        open={!!detail}
        onClose={() => setDetail(null)}
        width={520}
        destroyOnHidden
        extra={
          detail ? (
            <Space size={8}>
              <Button size="small" icon={<PrinterOutlined />} onClick={() => setPrintFor(detail.id)}>
                {t('打印归档')}
              </Button>
              {scope === 'my' && detail.status === 'running' && resubmitable[detail.id] && (
                <Button
                  type="primary"
                  size="small"
                  icon={<EditOutlined />}
                  onClick={() => setResubmitFor(detail.id)}
                >
                  {t('重新提交')}
                </Button>
              )}
              {scope === 'my' && detail.status === 'running' && (
                <Popconfirm
                  title={t('撤销该审批？')}
                  description={t('仅在尚无人审批时可撤销')}
                  onConfirm={() => detail && void onCancel(detail)}
                >
                  <Button danger size="small" icon={<RollbackOutlined />}>
                    {t('撤销')}
                  </Button>
                </Popconfirm>
              )}
              {detail.status === 'running' && (
                <Button size="small" icon={<BellOutlined />} onClick={() => void onRemind(detail)}>
                  {t('催办')}
                </Button>
              )}
              {isPlatform && detail.status === 'suspended' && (
                <Button
                  type="primary"
                  size="small"
                  icon={<PlayCircleOutlined />}
                  onClick={() => {
                    setResumeAssignees([])
                    setResumeComment('')
                    setResumeFor(detail)
                  }}
                >
                  {t('恢复')}
                </Button>
              )}
              {isPlatform && (detail.status === 'running' || detail.status === 'suspended') && (
                <Button
                  danger
                  size="small"
                  icon={<StopOutlined />}
                  onClick={() => {
                    setTerminateReason('')
                    setTerminateFor(detail)
                  }}
                >
                  {t('终止')}
                </Button>
              )}
            </Space>
          ) : null
        }
      >
        {detail && <BpmInstanceTimeline instanceId={detail.id} showHeader showForm />}
      </Drawer>

      <BpmResubmitModal
        instanceId={resubmitFor}
        open={resubmitFor !== null}
        onClose={() => setResubmitFor(null)}
        onDone={() => {
          setDetail(null)
          void reload()
        }}
      />

      <Modal
        title={t('恢复挂起实例：{{title}}', { title: resumeFor?.title ?? '' })}
        open={!!resumeFor}
        okText={t('确认恢复')}
        confirmLoading={resuming}
        onOk={() => void onResume()}
        onCancel={() => setResumeFor(null)}
        destroyOnHidden
      >
        <Space orientation="vertical" size={12} style={{ width: '100%' }}>
          <Typography.Text type="secondary">
            {t('当审批人解析为空、Webhook 失败或条件求值异常挂起时，可指定当前挂起节点的兜底审批人并恢复推进。')}
          </Typography.Text>
          <Select
            mode="multiple"
            showSearch
            optionFilterProp="label"
            style={{ width: '100%' }}
            placeholder={t('可选：为当前挂起节点显式指派审批人')}
            value={resumeAssignees}
            onChange={setResumeAssignees}
            options={Object.entries(userMap).map(([id, name]) => ({ value: Number(id), label: name }))}
          />
          <Input.TextArea
            rows={2}
            placeholder={t('恢复说明（选填，将记入流转时间线）')}
            value={resumeComment}
            onChange={(e) => setResumeComment(e.target.value)}
          />
        </Space>
      </Modal>

      <Modal
        title={t('终止审批：{{title}}', { title: terminateFor?.title ?? '' })}
        open={!!terminateFor}
        okText={t('确认终止')}
        okButtonProps={{ danger: true, loading: terminating }}
        onOk={() => void onTerminate()}
        onCancel={() => {
          setTerminateFor(null)
          setTerminateReason('')
        }}
        destroyOnHidden
      >
        <Space orientation="vertical" size={8} style={{ width: '100%' }}>
          <Typography.Text type="secondary">
            {t('管理员强制结束该流程：全部待办作废，业务侧按“已撤销”回滚；操作不可恢复。')}
          </Typography.Text>
          <Input.TextArea
            rows={3}
            maxLength={200}
            placeholder={t('终止原因（必填，将记入流转时间线）')}
            value={terminateReason}
            onChange={(e) => setTerminateReason(e.target.value)}
          />
        </Space>
      </Modal>
      <BpmPrintModal
        instanceId={printFor}
        open={printFor !== null}
        onClose={() => setPrintFor(null)}
      />

      <Drawer
        title={t('审批耗时瓶颈分析')}
        open={analyticsOpen}
        onClose={() => setAnalyticsOpen(false)}
        width={880}
        destroyOnHidden
      >
        {analyticsOpen && <BpmStatsPanel />}
      </Drawer>
    </ListPageShell>
  )
}
