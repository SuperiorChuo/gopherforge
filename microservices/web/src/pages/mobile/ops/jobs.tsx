import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ReloadOutlined } from '@ant-design/icons'
import dayjs from 'dayjs'
import { getTaskRuns, getTaskRunSummary, type OpsTaskRun, type TaskRunSummary } from '@/api/monitor'
import { GlassButton } from '@/components/liquid-glass'
import { MOBILE_GLASS_SECONDARY } from '../nav'

export default function MobileJobsPage() {
  const { t } = useTranslation()
  const [summary, setSummary] = useState<TaskRunSummary | null>(null)
  const [list, setList] = useState<OpsTaskRun[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    setError(false)
    try {
      const [sum, runs] = await Promise.all([
        getTaskRunSummary(24),
        getTaskRuns({ page: 1, page_size: 20, status: 'failed' }),
      ])
      setSummary(sum)
      setList(runs.list ?? [])
    } catch {
      setError(true)
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void load()
    })
    return () => {
      active = false
    }
  }, [load])

  return (
    <main className="m-page">
      <div className="m-page-head">
        <div className="m-page-titles">
          <p className="m-page-summary">
            {summary
              ? t('近 24 小时失败 {{n}} / 共 {{m}}', { n: summary.failed, m: summary.total })
              : t('加载中…')}
          </p>
        </div>
        <GlassButton
          size="sm"
          material="tinted"
          aria-label={t('刷新')}
          className={`!h-10 !w-10 !px-0 ${MOBILE_GLASS_SECONDARY}`}
          onClick={() => void load()}
        >
          <ReloadOutlined />
        </GlassButton>
      </div>
      {loading ? (
        <div className="m-row is-static"><span className="m-skel" /></div>
      ) : error ? (
        <div className="m-empty">
          <p>{t('暂时不可用')}</p>
          <GlassButton
            size="sm"
            material="tinted"
            className={`mt-2 ${MOBILE_GLASS_SECONDARY}`}
            onClick={() => void load()}
          >
            {t('重试')}
          </GlassButton>
        </div>
      ) : list.length === 0 ? (
        <div className="m-empty">{t('近 24 小时无失败')}</div>
      ) : (
        <div className="m-list">
          {list.map((row) => (
            <article key={row.id} className="m-row is-static">
              <div className="m-row-top">
                <span className="m-pill is-bad">{t('失败')}</span>
                <time>{row.started_at ? dayjs(row.started_at).format('MM-DD HH:mm') : '--'}</time>
              </div>
              <strong>{row.task_key || row.description || row.run_id}</strong>
              <p>{row.service}{row.error_message ? ` · ${row.error_message}` : ''}</p>
            </article>
          ))}
        </div>
      )}
    </main>
  )
}
