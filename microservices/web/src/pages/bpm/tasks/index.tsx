import { useCallback, useEffect, useState, type Key } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Card, Drawer, Input, Modal, Space, Table, Tag, Typography } from 'antd'
import {
  AuditOutlined,
  CheckOutlined,
  CloseOutlined,
  EyeOutlined,
  PrinterOutlined,
  ReloadOutlined,
  UserSwitchOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import { message } from '@/utils/feedback'
import {
  BPM_TASK_STATUS_META,
  batchHandleTasks,
  getTask,
  listDoneTasks,
  listMyCc,
  listTodoTasks,
  readCcRecord,
  type BpmCcRecord,
  type BpmTask,
} from '@/api/bpm'
import BpmDelegationDrawer from '@/components/bpm/BpmDelegationDrawer'
import BpmInstanceTimeline from '@/components/bpm/BpmInstanceTimeline'
import BpmPrintModal from '@/components/bpm/BpmPrintModal'
import BpmTaskActions from '@/components/bpm/BpmTaskActions'
import TabbedPageShell from '@/components/common/TabbedPageShell'
import TableToolbar from '@/components/common/TableToolbar'
import TableRowActions from '@/components/common/TableRowActions'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill from '@/components/common/StatusPill'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { useTableQuery } from '@/hooks/useTableQuery'
import { useUrlParams } from '@/hooks/useUrlParams'
import { formatDateTime } from '@/utils/format'

const { Text } = Typography

interface SearchParams {
  tab?: string
  page: number
  page_size: number
}

export default function BpmTasksPage() {
  const { t } = useTranslation()
  const [params, setParams] = useUrlParams<SearchParams>({ page: 1, page_size: 10 })
  // 待办行动作按任务详情返回的动作列表动态渲染：列表加载后批量静默预取（task_id → actions）
  const [actionsMap, setActionsMap] = useState<Record<number, string[] | undefined>>({})
  // 抄送我的：未读数（Tab 徽标）与查看抽屉；已读覆盖避免乐观更新后再打列表
  const [ccUnread, setCcUnread] = useState(0)
  const [ccDetail, setCcDetail] = useState<BpmCcRecord | null>(null)
  const [ccReadAt, setCcReadAt] = useState<Record<number, string>>({})
  // 站内信深链：/bpm/tasks?taskId=<id> 直接打开任务抽屉
  const [searchParams, setSearchParams] = useSearchParams()
  const [deepTask, setDeepTask] = useState<{ task: BpmTask; actions?: string[] } | null>(null)
  // 批量审批（待我审批 Tab）
  const [selectedTaskIds, setSelectedTaskIds] = useState<number[]>([])
  const [batchModal, setBatchModal] = useState<'approve' | 'reject' | null>(null)
  const [batchComment, setBatchComment] = useState('')
  const [batchSubmitting, setBatchSubmitting] = useState(false)
  // 审批代理人设置抽屉 + 审批单打印弹窗
  const [delegationOpen, setDelegationOpen] = useState(false)
  const [printInstanceId, setPrintInstanceId] = useState<number | null>(null)
  const userMap = useUserNameMap()

  const tab = params.tab === 'done' ? 'done' : params.tab === 'cc' ? 'cc' : 'todo'

  const loadActions = useCallback(async (rows: BpmTask[]) => {
    const entries = await Promise.all(
      rows.map(async (task) => {
        const d = await getTask(task.id, true).catch(() => null)
        return [task.id, d?.actions] as const
      }),
    )
    setActionsMap((prev) => {
      const next = { ...prev }
      entries.forEach(([id, acts]) => {
        next[id] = acts
      })
      return next
    })
  }, [])

  const fetchList = useCallback(async (p: SearchParams) => {
    const query = { page: p.page, page_size: p.page_size }
    if (p.tab === 'cc') {
      const res = await listMyCc(query)
      return { list: (res.list ?? []) as Array<BpmTask | BpmCcRecord>, total: res.total ?? 0 }
    }
    const res = p.tab === 'done' ? await listDoneTasks(query) : await listTodoTasks(query)
    const rows = res.list ?? []
    if (p.tab !== 'done') void loadActions(rows)
    return { list: rows as Array<BpmTask | BpmCcRecord>, total: res.total ?? 0 }
  }, [loadActions])
  const { list, total, loading, reload } = useTableQuery({ params, fetcher: fetchList })
  const taskList = tab === 'cc' ? [] : (list as BpmTask[])
  const ccList = tab === 'cc'
    ? (list as BpmCcRecord[]).map((row) => (
        ccReadAt[row.id] && !row.read_at ? { ...row, read_at: ccReadAt[row.id] } : row
      ))
    : []

  const refreshUnread = useCallback(() => {
    // 未读计数探针：unread_only + page_size=1，仅取 total；失败静默（后端未上线时不打扰）
    listMyCc({ page: 1, page_size: 1, unread_only: true }, true)
      .then((r) => setCcUnread(r?.total ?? 0))
      .catch(() => {})
  }, [])

  useEffect(() => {
    refreshUnread()
  }, [refreshUnread])

  useEffect(() => {
    const raw = searchParams.get('taskId')
    if (!raw) return
    const taskId = Number(raw)
    if (!Number.isFinite(taskId) || taskId <= 0) return
    let alive = true
    void getTask(taskId, true)
      .then((res) => {
        if (!alive || !res?.task) return
        setDeepTask({ task: res.task, actions: res.actions })
      })
      .finally(() => {
        if (!alive) return
        const next = new URLSearchParams(searchParams)
        next.delete('taskId')
        setSearchParams(next, { replace: true })
      })
    return () => {
      alive = false
    }
  }, [searchParams, setSearchParams])

  const refresh = () => {
    setSelectedTaskIds([])
    void reload()
    refreshUnread()
  }

  const onBatchSubmit = async () => {
    if (!batchModal || selectedTaskIds.length === 0) return
    if (batchModal === 'reject' && !batchComment.trim()) {
      message.warning(t('批量拒绝必须填写审批意见'))
      return
    }
    setBatchSubmitting(true)
    try {
      const res = await batchHandleTasks(selectedTaskIds, batchModal, batchComment.trim() || undefined)
      if (res.failed.length > 0) {
        message.warning(
          t('批量处理完成：成功 {{ok}} 条，跳过/失败 {{fail}} 条', {
            ok: res.succeeded,
            fail: res.failed.length,
          }),
        )
      } else {
        message.success(t('已批量处理 {{n}} 条待办任务', { n: res.succeeded }))
      }
      setBatchModal(null)
      setBatchComment('')
      refresh()
    } catch {
      // 拦截器提示
    } finally {
      setBatchSubmitting(false)
    }
  }

  // 查看抄送：打开实例详情抽屉并自动标已读
  const openCc = (row: BpmCcRecord) => {
    setCcDetail(row)
    if (!row.read_at) {
      readCcRecord(row.id, true)
        .then(() => {
          setCcReadAt((prev) => ({ ...prev, [row.id]: new Date().toISOString() }))
          setCcUnread((n) => Math.max(0, n - 1))
        })
        .catch(() => {})
    }
  }

  const titleColumn: ColumnsType<BpmTask>[number] = {
    title: t('审批事项'),
    render: (_, row) => (
      <div>
        <span style={{ fontWeight: 500 }}>{row.instance_title || t('实例 #{{n}}', { n: row.instance_id })}</span>
        <div>
          <Text type="secondary" style={{ fontSize: 12 }}>
            {t('{{name}} 发起', { name: displayUserName(userMap, row.initiator_id) })}
            {row.biz_type ? ` · ${row.biz_type}` : ''}
          </Text>
        </div>
      </div>
    ),
  }

  const nodeColumn: ColumnsType<BpmTask>[number] = {
    title: t('节点'),
    dataIndex: 'node_name',
    width: 200,
    responsive: ['sm'],
    render: (v: string, row) => (
      <Space size={4} wrap>
        <Tag>{v || '-'}</Tag>
        {row.delegated_by ? <Tag color="geekblue">{t('委派办理')}</Tag> : null}
        {row.add_sign_by ? <Tag color="purple">{t('加签')}</Tag> : null}
      </Space>
    ),
  }

  const todoColumns: ColumnsType<BpmTask> = [
    titleColumn,
    nodeColumn,
    { title: t('到达时间'), dataIndex: 'created_at', width: 170, className: 'cell-time', render: formatDateTime, responsive: ['md'] },
    {
      title: t('超时提醒'),
      dataIndex: 'timeout_at',
      width: 170,
      className: 'cell-time',
      responsive: ['lg'],
      render: (v?: string) => {
        if (!v) return <span className="cell-muted">—</span>
        const overdue = new Date(v).getTime() < Date.now()
        return (
          <Text type={overdue ? 'danger' : 'secondary'} style={{ fontSize: 13 }}>
            {overdue ? t('已超时 ·') : ''}
            {formatDateTime(v)}
          </Text>
        )
      },
    },
    {
      title: t('操作'),
      width: 320,
      responsive: ['md'],
      render: (_, row) => (
        <div style={{ whiteSpace: 'nowrap' }}>
          <BpmTaskActions task={row} actions={actionsMap[row.id]} onDone={refresh} />
        </div>
      ),
    },
  ]

  const doneColumns: ColumnsType<BpmTask> = [
    titleColumn,
    nodeColumn,
    {
      title: t('处理结果'),
      dataIndex: 'status',
      width: 110,
      render: (v: string) => {
        const meta = BPM_TASK_STATUS_META[v]
        return meta ? <StatusPill tone={meta.tone} label={meta.label} pulse={false} /> : <Tag>{v}</Tag>
      },
    },
    {
      title: t('审批意见'),
      dataIndex: 'comment',
      ellipsis: true,
      responsive: ['md'],
      render: (v?: string) => v || <span className="cell-muted">—</span>,
    },
    { title: t('处理时间'), dataIndex: 'acted_at', width: 170, className: 'cell-time', render: formatDateTime, responsive: ['lg'] },
  ]

  const ccColumns: ColumnsType<BpmCcRecord> = [
    {
      title: t('审批事项'),
      render: (_, row) => (
        <div>
          <Space size={6}>
            {!row.read_at && <Badge status="processing" />}
            <span style={{ fontWeight: row.read_at ? 400 : 600 }}>
              {row.instance_title || t('实例 #{{n}}', { n: row.instance_id })}
            </span>
          </Space>
          <div>
            <Text type="secondary" style={{ fontSize: 12 }}>
              {t('{{name}} 发起', { name: displayUserName(userMap, row.initiator_id) })}
            </Text>
          </div>
        </div>
      ),
    },
    {
      title: t('抄送节点'),
      dataIndex: 'node_name',
      width: 160,
      responsive: ['sm'],
      render: (v: string) => <Tag>{v || '-'}</Tag>,
    },
    {
      title: t('状态'),
      dataIndex: 'read_at',
      width: 100,
      responsive: ['md'],
      render: (v?: string) => (v ? <Tag>{t('已读')}</Tag> : <Tag color="processing">{t('未读')}</Tag>),
    },
    { title: t('抄送时间'), dataIndex: 'created_at', width: 170, className: 'cell-time', render: formatDateTime, responsive: ['lg'] },
    {
      title: t('操作'),
      width: 48,
      align: 'center' as const,
      render: (_, row) => (
        <TableRowActions
          maxInline={1}
          actions={[
            {
              key: 'view',
              label: t('查看'),
              icon: <EyeOutlined />,
              onClick: () => openCc(row),
            },
          ]}
        />
      ),
    },
  ]

  const pagination = {
    total,
    current: params.page,
    pageSize: params.page_size,
    showSizeChanger: true,
    showTotal: (n: number) => t('共 {{n}} 条', { n }),
    onChange: (page: number, page_size: number) => setParams({ ...params, page, page_size }),
  }

  const taskTable = (
    <Card className="list-main-card" variant="borderless">
      {tab === 'todo' && selectedTaskIds.length > 0 && (
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            flexWrap: 'wrap',
            gap: 8,
            padding: '10px 14px',
            marginBottom: 12,
            borderRadius: 10,
            background: 'var(--c-surface-2, rgba(37, 99, 235, 0.06))',
            border: '1px solid var(--c-border)',
          }}
        >
          <Text strong>{t('已选择 {{n}} 条待办任务', { n: selectedTaskIds.length })}</Text>
          <Space size={8}>
            <Button
              type="primary"
              size="small"
              icon={<CheckOutlined />}
              onClick={() => {
                setBatchComment('')
                setBatchModal('approve')
              }}
            >
              {t('批量同意')}
            </Button>
            <Button
              danger
              size="small"
              icon={<CloseOutlined />}
              onClick={() => {
                setBatchComment('')
                setBatchModal('reject')
              }}
            >
              {t('批量拒绝')}
            </Button>
            <Button size="small" onClick={() => setSelectedTaskIds([])}>
              {t('清空选择')}
            </Button>
          </Space>
        </div>
      )}
      <Table<BpmTask>
        rowKey="id"
        className="list-table"
        columns={tab === 'done' ? doneColumns : todoColumns}
        dataSource={taskList}
        loading={loading}
        scroll={{ x: 'max-content' }}
        rowSelection={
          tab === 'todo'
            ? {
                selectedRowKeys: selectedTaskIds,
                onChange: (keys: Key[]) => setSelectedTaskIds(keys.map(Number)),
                getCheckboxProps: (row) => {
                  const acts = actionsMap[row.id]
                  const disabled = Boolean(
                    row.delegated_by || (acts && !acts.includes('approve') && !acts.includes('reject')),
                  )
                  return { disabled }
                },
              }
            : undefined
        }
        locale={{
          emptyText: (
            <GlassEmpty text={tab === 'done' ? '暂无已处理的审批' : '暂无待审批任务'} compact />
          ),
        }}
        expandable={{
          expandedRowRender: (row) => (
            <div style={{ padding: '8px 12px', maxWidth: 720 }}>
              {tab === 'todo' && row.status === 'pending' && (
                <div style={{ marginBottom: 16 }}>
                  <BpmTaskActions
                    task={row}
                    actions={actionsMap[row.id]}
                    buttonType="default"
                    onDone={refresh}
                  />
                </div>
              )}
              <BpmInstanceTimeline instanceId={row.instance_id} showHeader showForm />
            </div>
          ),
        }}
        pagination={pagination}
      />
    </Card>
  )

  const ccTable = (
    <Card className="list-main-card" variant="borderless">
      <Table<BpmCcRecord>
        rowKey="id"
        className="list-table"
        columns={ccColumns}
        dataSource={ccList}
        loading={loading}
        scroll={{ x: 'max-content' }}
        locale={{ emptyText: <GlassEmpty text="暂无抄送我的审批" compact /> }}
        onRow={(row) => ({ onClick: () => openCc(row), style: { cursor: 'pointer' } })}
        pagination={pagination}
      />
    </Card>
  )

  return (
    <>
      <TabbedPageShell
        className="bpm-tasks-page"
        header={(
          <TableToolbar
            title="待办中心"
            total={total}
            icon={<AuditOutlined />}
            gradient="linear-gradient(135deg, #60a5fa, #2563eb)"
            glow="rgba(37, 99, 235, 0.4)"
            description="待我审批、我已处理与抄送我的审批；展开行可查看流转时间线"
            extra={
              <Space>
                <Button icon={<UserSwitchOutlined />} onClick={() => setDelegationOpen(true)}>
                  {t('审批代理设置')}
                </Button>
                <Button icon={<ReloadOutlined />} onClick={refresh}>
                  {t('刷新')}
                </Button>
              </Space>
            }
          />
        )}
        activeKey={tab}
        onChange={(key) => {
          setSelectedTaskIds([])
          setParams({ ...params, tab: key, page: 1 })
        }}
        items={[
          { key: 'todo', label: t('待我审批'), children: taskTable },
          { key: 'done', label: t('我已处理'), children: taskTable },
          {
            key: 'cc',
            label: (
              <Badge count={ccUnread} size="small" offset={[10, -2]}>
                {t('抄送我的')}
              </Badge>
            ),
            children: ccTable,
          },
        ]}
      />

      <Drawer
        title={ccDetail ? ccDetail.instance_title || t('实例 #{{n}}', { n: ccDetail.instance_id }) : t('审批详情')}
        open={!!ccDetail}
        onClose={() => setCcDetail(null)}
        width={520}
        destroyOnHidden
        extra={
          ccDetail ? (
            <Button
              size="small"
              icon={<PrinterOutlined />}
              onClick={() => setPrintInstanceId(ccDetail.instance_id)}
            >
              {t('打印归档')}
            </Button>
          ) : null
        }
      >
        {ccDetail && <BpmInstanceTimeline instanceId={ccDetail.instance_id} showHeader showForm />}
      </Drawer>

      <Drawer
        title={deepTask ? deepTask.task.instance_title || t('待办 #{{n}}', { n: deepTask.task.id }) : t('待办详情')}
        open={!!deepTask}
        onClose={() => setDeepTask(null)}
        width={560}
        destroyOnHidden
        extra={
          deepTask ? (
            <Space size={8}>
              <Button
                size="small"
                icon={<PrinterOutlined />}
                onClick={() => setPrintInstanceId(deepTask.task.instance_id)}
              >
                {t('打印归档')}
              </Button>
              {deepTask.task.status === 'pending' && (
                <BpmTaskActions
                  task={deepTask.task}
                  actions={deepTask.actions}
                  onDone={() => {
                    setDeepTask(null)
                    refresh()
                  }}
                />
              )}
            </Space>
          ) : null
        }
      >
        {deepTask && <BpmInstanceTimeline instanceId={deepTask.task.instance_id} showHeader showForm />}
      </Drawer>

      <Modal
        title={
          batchModal === 'reject'
            ? t('批量拒绝（已选 {{n}} 条）', { n: selectedTaskIds.length })
            : t('批量同意（已选 {{n}} 条）', { n: selectedTaskIds.length })
        }
        open={batchModal !== null}
        okText={batchModal === 'reject' ? t('确认批量拒绝') : t('确认批量同意')}
        okButtonProps={{ danger: batchModal === 'reject', loading: batchSubmitting }}
        onOk={() => void onBatchSubmit()}
        onCancel={() => {
          setBatchModal(null)
          setBatchComment('')
        }}
        destroyOnHidden
      >
        <Space orientation="vertical" size={10} style={{ width: '100%' }}>
          <Text type="secondary">
            {batchModal === 'reject'
              ? t('将对已选中的待办任务逐条执行拒绝动作并记录统一意见。')
              : t('将对已选中的待办任务逐条执行同意并推进各自流程。')}
          </Text>
          <Input.TextArea
            rows={3}
            maxLength={300}
            placeholder={batchModal === 'reject' ? t('请填写统一的拒绝意见（必填）') : t('统一审批意见（选填）')}
            value={batchComment}
            onChange={(e) => setBatchComment(e.target.value)}
          />
        </Space>
      </Modal>

      <BpmDelegationDrawer open={delegationOpen} onClose={() => setDelegationOpen(false)} />
      <BpmPrintModal
        instanceId={printInstanceId}
        open={printInstanceId !== null}
        onClose={() => setPrintInstanceId(null)}
      />
    </>
  )
}
