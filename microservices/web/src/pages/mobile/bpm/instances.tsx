import { useCallback, useEffect, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { BellOutlined, PlusOutlined, ReloadOutlined, RollbackOutlined } from '@ant-design/icons'
import { Button, Drawer, Popconfirm, Space, Tag } from 'antd'
import dayjs from 'dayjs'
import {
  BPM_INSTANCE_STATUS_META,
  cancelInstance,
  getInstance,
  listMyInstances,
  remindInstance,
  type BpmInstance,
} from '@/api/bpm'
import BpmInstanceTimeline from '@/components/bpm/BpmInstanceTimeline'
import { message } from '@/utils/feedback'
import GlassSegmented from '@/components/common/GlassSegmented'
import { GlassButton } from '@/components/liquid-glass'
import { MOBILE_GLASS_SECONDARY } from '../nav'

export default function MobileBpmInstancesPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [searchParams, setSearchParams] = useSearchParams()
  const [status, setStatus] = useState<string>('all')
  const [list, setList] = useState<BpmInstance[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [detail, setDetail] = useState<BpmInstance | null>(null)

  const load = useCallback(async (targetPage = 1, append = false) => {
    if (append) setLoadingMore(true)
    else setLoading(true)
    try {
      const res = await listMyInstances({
        page: targetPage,
        page_size: 20,
        status: status === 'all' ? undefined : status,
      })
      const rows = res?.list ?? []
      setList((prev) => (append ? [...prev, ...rows] : rows))
      setTotal(Number(res?.total ?? 0))
      setPage(targetPage)
    } catch {
      message.error(t('加载申请记录失败'))
    } finally {
      setLoading(false)
      setLoadingMore(false)
    }
  }, [status, t])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void load(1, false)
    })
    return () => {
      active = false
    }
  }, [load])

  useEffect(() => {
    const raw = searchParams.get('id')
    if (!raw) return
    const id = Number(raw)
    if (!Number.isFinite(id) || id <= 0) return
    void getInstance(id, true)
      .then((inst) => setDetail(inst))
      .finally(() => {
        const next = new URLSearchParams(searchParams)
        next.delete('id')
        setSearchParams(next, { replace: true })
      })
  }, [searchParams, setSearchParams])

  const onRemind = async (inst: BpmInstance) => {
    try {
      const res = await remindInstance(inst.id)
      message.success(t('已发送催办提醒（覆盖 {{n}} 条待办）', { n: res.pending_tasks }))
    } catch {
      /* 冷却或错误由拦截器提示 */
    }
  }

  const onCancel = async (inst: BpmInstance) => {
    try {
      await cancelInstance(inst.id)
      message.success(t('已撤销'))
      setDetail(null)
      void load(1, false)
    } catch {
      /* 拦截器提示 */
    }
  }

  return (
    <main className="m-page">
      <div className="m-page-head">
        <div className="m-page-titles">
          <p className="m-page-summary">{t('我的申请')} · {t('共 {{n}} 条', { n: total })}</p>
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
            aria-label={t('刷新')}
            className={`!h-10 !w-10 !px-0 ${MOBILE_GLASS_SECONDARY}`}
            onClick={() => void load(1, false)}
          >
            <ReloadOutlined />
          </GlassButton>
        </Space>
      </div>

      <div className="m-chip-row items-center">
        <GlassSegmented
          size="md"
          value={status}
          onChange={(v) => setStatus(String(v))}
          options={[
            { value: 'all', label: t('全部') },
            { value: 'running', label: t('审批中') },
            { value: 'approved', label: t('已通过') },
            { value: 'rejected', label: t('已拒绝') },
          ]}
        />
      </div>

      {loading ? (
        <div className="m-row is-static"><span className="m-skel" /></div>
      ) : list.length === 0 ? (
        <div className="m-empty">{t('暂无发起的审批')}</div>
      ) : (
        <div className="m-list">
          {list.map((inst) => {
            const meta = BPM_INSTANCE_STATUS_META[inst.status] ?? { label: inst.status, color: 'default' }
            return (
              <button key={inst.id} type="button" className="m-row" onClick={() => setDetail(inst)}>
                <div className="m-row-top">
                  <Tag color={meta.color} variant="filled" style={{ margin: 0 }}>{t(meta.label)}</Tag>
                  <time>{dayjs(inst.created_at).format('MM-DD HH:mm')}</time>
                </div>
                <strong>{inst.title}</strong>
                <p>{inst.definition_key}</p>
              </button>
            )
          })}
          {list.length < total && (
            <Button block loading={loadingMore} onClick={() => void load(page + 1, true)}>
              {t('加载更多')}
            </Button>
          )}
        </div>
      )}

      <Drawer
        title={detail?.title || t('申请详情')}
        placement="bottom"
        height="82%"
        open={!!detail}
        onClose={() => setDetail(null)}
        destroyOnHidden
        extra={
          detail?.status === 'running' ? (
            <Space size={6}>
              <Button size="middle" className="m-touch-btn" icon={<BellOutlined />} onClick={() => void onRemind(detail)}>
                {t('催办')}
              </Button>
              <Popconfirm title={t('确认撤销该申请？')} onConfirm={() => void onCancel(detail)}>
                <Button size="middle" className="m-touch-btn" danger icon={<RollbackOutlined />}>
                  {t('撤销')}
                </Button>
              </Popconfirm>
            </Space>
          ) : null
        }
      >
        {detail && <BpmInstanceTimeline instanceId={detail.id} showHeader showForm />}
      </Drawer>
    </main>
  )
}
