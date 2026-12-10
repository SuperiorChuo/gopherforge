import { useCallback, useEffect, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { PlusOutlined, ReloadOutlined, SolutionOutlined } from '@ant-design/icons'
import { Button, Drawer, Input, Space, Tag } from 'antd'
import dayjs from 'dayjs'
import {
  approveTask,
  BPM_TASK_STATUS_META,
  getTask,
  listDoneTasks,
  listMyCc,
  listTodoTasks,
  readCcRecord,
  rejectTask,
  type BpmCcRecord,
  type BpmTask,
  type BpmTaskDetail,
} from '@/api/bpm'
import BpmInstanceTimeline from '@/components/bpm/BpmInstanceTimeline'
import BpmTaskActions from '@/components/bpm/BpmTaskActions'
import GlassSegmented from '@/components/common/GlassSegmented'
import { message } from '@/utils/feedback'
import { GlassActionButton, GlassButton } from '@/components/liquid-glass'
import { MOBILE_GLASS_SECONDARY } from '../nav'

export default function MobileTasksPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { id } = useParams()
  const taskId = id ? Number(id) : NaN
  const detailMode = Number.isFinite(taskId) && taskId > 0

  const [tab, setTab] = useState<'todo' | 'done' | 'cc'>('todo')
  const [list, setList] = useState<BpmTask[]>([])
  const [ccList, setCcList] = useState<BpmCcRecord[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState(false)
  const [ccDetail, setCcDetail] = useState<BpmCcRecord | null>(null)
  const [detail, setDetail] = useState<BpmTaskDetail | null>(null)
  const [detailError, setDetailError] = useState(false)
  const [comment, setComment] = useState('')
  const [acting, setActing] = useState<'approve' | 'reject' | null>(null)

  const loadList = useCallback(async (targetPage = 1, append = false) => {
    if (append) setLoadingMore(true)
    else setLoading(true)
    setError(false)
    try {
      if (tab === 'cc') {
        const res = await listMyCc({ page: targetPage, page_size: 20 })
        const rows = res?.list ?? []
        setCcList((prev) => (append ? [...prev, ...rows] : rows))
        setTotal(Number(res?.total ?? 0))
      } else {
        const res = tab === 'done'
          ? await listDoneTasks({ page: targetPage, page_size: 20 })
          : await listTodoTasks({ page: targetPage, page_size: 20 }, true)
        const rows = res?.list ?? []
        setList((prev) => (append ? [...prev, ...rows] : rows))
        setTotal(Number(res?.total ?? 0))
      }
      setPage(targetPage)
    } catch {
      setError(true)
    } finally {
      setLoading(false)
      setLoadingMore(false)
    }
  }, [tab])

  const loadDetail = useCallback(async () => {
    if (!detailMode) return
    setDetailError(false)
    setLoading(true)
    try {
      const res = await getTask(taskId, true)
      setDetail(res)
    } catch {
      setDetail(null)
      setDetailError(true)
    } finally {
      setLoading(false)
    }
  }, [detailMode, taskId])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (!active) return
      if (detailMode) void loadDetail()
      else void loadList(1, false)
    })
    return () => {
      active = false
    }
  }, [detailMode, loadDetail, loadList])

  const canApprove = !detail?.actions || detail.actions.includes('approve')
  const canReject = !detail?.actions || detail.actions.includes('reject')

  const handleApprove = async () => {
    if (!detail) return
    setActing('approve')
    try {
      const res = await approveTask(detail.task.id, comment.trim() || undefined)
      message.success(res?.instance_status === 'approved' ? t('已同意，流程审批通过') : t('已同意'))
      navigate('/m/tasks', { replace: true })
    } catch (err) {
      message.error(t('操作失败'))
      throw err
    } finally {
      setActing(null)
    }
  }

  const handleReject = async () => {
    if (!detail) return
    const reason = comment.trim()
    if (!reason) {
      message.error(t('拒绝须填写意见'))
      return
    }
    setActing('reject')
    try {
      const res = await rejectTask(detail.task.id, reason)
      message.success(res?.instance_status === 'rejected' ? t('已拒绝，流程结束') : t('已拒绝'))
      navigate('/m/tasks', { replace: true })
    } catch {
      message.error(t('操作失败'))
    } finally {
      setActing(null)
    }
  }

  const openCcItem = (row: BpmCcRecord) => {
    setCcDetail(row)
    if (!row.read_at) {
      void readCcRecord(row.id, true)
        .then(() => {
          setCcList((prev) => prev.map((x) => (x.id === row.id ? { ...x, read_at: new Date().toISOString() } : x)))
        })
        .catch(() => {})
    }
  }

  if (detailMode) {
    const task = detail?.task
    const instance = detail?.instance
    const extraActions = (detail?.actions ?? []).filter((a) => a !== 'approve' && a !== 'reject')
    return (
      <main className="m-page">
        <div className="m-page-head">
          <div className="m-page-titles">
            <p className="m-page-summary">{task?.node_name || t('待办审批')}</p>
          </div>
          <GlassButton
            size="sm"
            material="tinted"
            aria-label={t('刷新')}
            className={`!h-10 !w-10 !px-0 ${MOBILE_GLASS_SECONDARY}`}
            onClick={() => void loadDetail()}
          >
            <ReloadOutlined />
          </GlassButton>
        </div>

        {loading && !detail ? (
          <div className="m-row is-static"><span className="m-skel" /></div>
        ) : detailError || !task ? (
          <div className="m-empty">
            <p>{t('暂时不可用')}</p>
            <GlassButton
              size="sm"
              material="tinted"
              className={`mt-2 ${MOBILE_GLASS_SECONDARY}`}
              onClick={() => void loadDetail()}
            >
              {t('重试')}
            </GlassButton>
          </div>
        ) : (
          <>
            <article className="m-sheet-card is-static">
              <h3>{task.instance_title || instance?.title || t('未命名流程')}</h3>
              <p className="m-meta">
                {t('节点')} · {task.node_name}
                {task.initiator_name ? ` · ${t('发起人')} ${task.initiator_name}` : ''}
              </p>
              <p className="m-meta">
                {task.created_at ? dayjs(task.created_at).format('YYYY-MM-DD HH:mm') : '--'}
              </p>
              {instance?.form_snapshot && Object.keys(instance.form_snapshot).length > 0 ? (
                <dl className="m-kv">
                  {Object.entries(instance.form_snapshot).slice(0, 12).map(([key, value]) => (
                    <div key={key}>
                      <dt>{key}</dt>
                      <dd>{value == null || value === '' ? '--' : typeof value === 'object' ? JSON.stringify(value) : String(value)}</dd>
                    </div>
                  ))}
                </dl>
              ) : (
                <p className="m-sub">{t('暂无表单快照')}</p>
              )}
            </article>

            {(canApprove || canReject || extraActions.length > 0) && task.status === 'pending' && (
              <section className="m-sheet-card is-static">
                <label className="m-card-label" htmlFor="m-task-comment">
                  {t('审批意见')}
                </label>
                <Input.TextArea
                  id="m-task-comment"
                  rows={3}
                  maxLength={200}
                  value={comment}
                  onChange={(e) => setComment(e.target.value)}
                  placeholder={t('拒绝须填写意见')}
                />
                <div className="m-actions items-center">
                  {canApprove ? (
                    <GlassActionButton
                      size="md"
                      material="tinted"
                      className="bg-blue-600 text-white dark:bg-indigo-600"
                      disabled={acting !== null}
                      pendingLabel={t('审批中')}
                      successLabel={t('已同意')}
                      onAction={handleApprove}
                    >
                      {t('同意')}
                    </GlassActionButton>
                  ) : null}
                  {canReject ? (
                    <GlassButton
                      size="md"
                      material="tinted"
                      className="bg-red-600 text-white dark:bg-rose-600"
                      disabled={acting !== null}
                      onClick={() => void handleReject()}
                    >
                      {acting === 'reject' ? t('加载中…') : t('拒绝')}
                    </GlassButton>
                  ) : null}
                </div>
                {extraActions.length > 0 && (
                  <div style={{ marginTop: 10 }}>
                    <BpmTaskActions
                      task={task}
                      actions={extraActions}
                      buttonType="default"
                      onDone={() => navigate('/m/tasks', { replace: true })}
                    />
                  </div>
                )}
              </section>
            )}

            {instance?.id && (
              <section className="m-sheet-card is-static">
                <h4 style={{ marginBottom: 8 }}>{t('流转时间线')}</h4>
                <BpmInstanceTimeline instanceId={instance.id} />
              </section>
            )}
          </>
        )}
      </main>
    )
  }

  return (
    <main className="m-page">
      <div className="m-page-head">
        <div className="m-page-titles">
          <p className="m-page-summary">{t('审批中心')} · {t('共 {{n}} 条', { n: total })}</p>
        </div>
        <Space size={8}>
          <GlassButton
            size="sm"
            material="tinted"
            className="bg-blue-600 text-white dark:bg-indigo-600"
            icon={<PlusOutlined />}
            onClick={() => navigate('/m/bpm/start')}
          >
            {t('发起')}
          </GlassButton>
          <GlassButton
            size="sm"
            material="tinted"
            className={MOBILE_GLASS_SECONDARY}
            icon={<SolutionOutlined />}
            onClick={() => navigate('/m/bpm/instances')}
          >
            {t('我的申请')}
          </GlassButton>
          <GlassButton
            size="sm"
            material="tinted"
            aria-label={t('刷新')}
            className={`!h-10 !w-10 !px-0 ${MOBILE_GLASS_SECONDARY}`}
            onClick={() => void loadList(1, false)}
          >
            <ReloadOutlined />
          </GlassButton>
        </Space>
      </div>

      <div className="m-chip-row items-center">
        <GlassSegmented
          size="md"
          value={tab}
          onChange={(v) => setTab(v as 'todo' | 'done' | 'cc')}
          options={[
            { value: 'todo', label: t('待办') },
            { value: 'done', label: t('已办') },
            { value: 'cc', label: t('抄送') },
          ]}
        />
      </div>

      {loading ? (
        <div className="m-list">
          <div className="m-row is-static"><span className="m-skel" /></div>
          <div className="m-row is-static"><span className="m-skel" /></div>
        </div>
      ) : error ? (
        <div className="m-empty">
          <p>{t('暂时不可用')}</p>
          <GlassButton
            size="sm"
            material="tinted"
            className={`mt-2 ${MOBILE_GLASS_SECONDARY}`}
            onClick={() => void loadList(1, false)}
          >
            {t('重试')}
          </GlassButton>
        </div>
      ) : tab === 'cc' ? (
        ccList.length === 0 ? (
          <div className="m-empty">{t('暂无抄送记录')}</div>
        ) : (
          <div className="m-list">
            {ccList.map((row) => (
              <button
                key={row.id}
                type="button"
                className={`m-row${row.read_at ? '' : ' is-unread'}`}
                onClick={() => openCcItem(row)}
              >
                <div className="m-row-top">
                  <span className="m-pill">{row.node_name || t('抄送')}</span>
                  <time>{dayjs(row.created_at).format('MM-DD HH:mm')}</time>
                </div>
                <strong>{row.instance_title || t('实例 #{{n}}', { n: row.instance_id })}</strong>
                <p>{row.read_at ? t('已读') : t('未读')}</p>
              </button>
            ))}
            {ccList.length < total && (
              <Button block loading={loadingMore} onClick={() => void loadList(page + 1, true)}>
                {t('加载更多')}
              </Button>
            )}
          </div>
        )
      ) : list.length === 0 ? (
        <div className="m-empty">{tab === 'done' ? t('暂无已办记录') : t('暂无待办审批')}</div>
      ) : (
        <div className="m-list">
          {list.map((row) => {
            const stMeta = BPM_TASK_STATUS_META[row.status]
            return (
              <button
                key={row.id}
                type="button"
                className="m-row"
                onClick={() => navigate(`/m/tasks/${row.id}`)}
              >
                <div className="m-row-top">
                  <Space size={4}>
                    <span className="m-pill">{row.node_name || t('审批')}</span>
                    {tab === 'done' && stMeta && <Tag style={{ margin: 0 }}>{t(stMeta.label)}</Tag>}
                  </Space>
                  <time>{row.created_at ? dayjs(row.created_at).format('MM-DD HH:mm') : '--'}</time>
                </div>
                <strong>{row.instance_title || t('未命名流程')}</strong>
                <p>
                  {row.initiator_name ? `${t('发起人')} ${row.initiator_name}` : ''}
                  {row.comment ? ` · ${row.comment}` : ''}
                </p>
              </button>
            )
          })}
          {list.length < total && (
            <Button block loading={loadingMore} onClick={() => void loadList(page + 1, true)}>
              {t('加载更多')}
            </Button>
          )}
        </div>
      )}

      <Drawer
        title={ccDetail?.instance_title || t('抄送详情')}
        placement="bottom"
        height="80%"
        open={!!ccDetail}
        onClose={() => setCcDetail(null)}
        destroyOnHidden
      >
        {ccDetail && <BpmInstanceTimeline instanceId={ccDetail.instance_id} showHeader showForm />}
      </Drawer>
    </main>
  )
}
