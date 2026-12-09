import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ReloadOutlined } from '@ant-design/icons'
import { getServicesHealth, type ServiceHealthRow } from '@/api/monitor'
import { GlassButton } from '@/components/liquid-glass'
import { MOBILE_GLASS_SECONDARY } from '../nav'

export default function MobileHealthPage() {
  const { t } = useTranslation()
  const [list, setList] = useState<ServiceHealthRow[]>([])
  const [healthy, setHealthy] = useState<number | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    setError(false)
    try {
      const res = await getServicesHealth()
      setList(res.list ?? [])
      setHealthy(res.healthy ?? res.list?.filter((row) => row.ok).length ?? 0)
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
            {healthy == null ? t('加载中…') : t('健康 {{n}} / {{m}}', { n: healthy, m: list.length })}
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
      ) : (
        <div className="m-list">
          {list.map((row) => (
            <article key={row.name} className="m-row is-static">
              <div className="m-row-top">
                <span className={`m-pill ${row.ok ? 'is-ok' : 'is-bad'}`}>{row.ok ? t('正常') : t('异常')}</span>
                <time>{row.latency_ms} ms</time>
              </div>
              <strong>{row.name}</strong>
              {row.error ? <p>{row.error}</p> : <p>HTTP {row.http_code}</p>}
            </article>
          ))}
        </div>
      )}
    </main>
  )
}
