import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ReloadOutlined } from '@ant-design/icons'
import { GlassButton } from '@/components/liquid-glass'
import { MOBILE_GLASS_SECONDARY } from '../nav'

type LogListPageProps<T> = {
  title: string
  emptyText: string
  load: () => Promise<{ list: T[]; total: number }>
  render: (row: T) => ReactNode
  rowKey: (row: T) => string | number
}

export default function LogListPage<T>({ title, emptyText, load, render, rowKey }: LogListPageProps<T>) {
  void title
  const { t } = useTranslation()
  const [list, setList] = useState<T[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)

  const refresh = useCallback(async () => {
    setLoading(true)
    setError(false)
    try {
      const res = await load()
      setList(res.list)
      setTotal(res.total)
    } catch {
      setError(true)
    } finally {
      setLoading(false)
    }
  }, [load])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void refresh()
    })
    return () => {
      active = false
    }
  }, [refresh])

  return (
    <main className="m-page">
      <div className="m-page-head">
        <div className="m-page-titles">
          <p className="m-page-summary">{t('共 {{n}} 条', { n: total })}</p>
        </div>
        <GlassButton
          size="sm"
          material="tinted"
          aria-label={t('刷新')}
          className={`!h-10 !w-10 !px-0 ${MOBILE_GLASS_SECONDARY}`}
          onClick={() => void refresh()}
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
            onClick={() => void refresh()}
          >
            {t('重试')}
          </GlassButton>
        </div>
      ) : list.length === 0 ? (
        <div className="m-empty">{t(emptyText)}</div>
      ) : (
        <div className="m-list">{list.map((row) => <div key={rowKey(row)}>{render(row)}</div>)}</div>
      )}
    </main>
  )
}
