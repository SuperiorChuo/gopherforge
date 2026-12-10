import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ReloadOutlined, SearchOutlined } from '@ant-design/icons'
import { Button, Input } from 'antd'
import { GlassButton } from '@/components/liquid-glass'
import { MOBILE_GLASS_SECONDARY } from '../nav'

type LogListPageProps<T> = {
  title: string
  emptyText: string
  load: (page?: number) => Promise<{ list: T[]; total: number }>
  render: (row: T) => ReactNode
  rowKey: (row: T) => string | number
  /** 可选自定义搜索文本提取；缺省用 JSON 串匹配 */
  searchText?: (row: T) => string
}

export default function LogListPage<T>({
  title,
  emptyText,
  load,
  render,
  rowKey,
  searchText,
}: LogListPageProps<T>) {
  void title
  const { t } = useTranslation()
  const [list, setList] = useState<T[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [keyword, setKeyword] = useState('')
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState(false)

  const refresh = useCallback(async (targetPage = 1, append = false) => {
    if (append) setLoadingMore(true)
    else setLoading(true)
    setError(false)
    try {
      const res = await load(targetPage)
      setList((prev) => (append ? [...prev, ...res.list] : res.list))
      setTotal(res.total)
      setPage(targetPage)
    } catch {
      setError(true)
    } finally {
      setLoading(false)
      setLoadingMore(false)
    }
  }, [load])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void refresh(1, false)
    })
    return () => {
      active = false
    }
  }, [refresh])

  const filtered = useMemo(() => {
    const q = keyword.trim().toLowerCase()
    if (!q) return list
    return list.filter((row) => {
      const hay = searchText ? searchText(row) : JSON.stringify(row)
      return hay.toLowerCase().includes(q)
    })
  }, [keyword, list, searchText])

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
          onClick={() => void refresh(1, false)}
        >
          <ReloadOutlined />
        </GlassButton>
      </div>
      <Input
        allowClear
        prefix={<SearchOutlined />}
        placeholder={t('输入关键词筛选当前列表…')}
        value={keyword}
        onChange={(e) => setKeyword(e.target.value)}
        style={{ marginBottom: 10 }}
      />
      {loading ? (
        <div className="m-row is-static"><span className="m-skel" /></div>
      ) : error ? (
        <div className="m-empty">
          <p>{t('暂时不可用')}</p>
          <GlassButton
            size="sm"
            material="tinted"
            className={`mt-2 ${MOBILE_GLASS_SECONDARY}`}
            onClick={() => void refresh(1, false)}
          >
            {t('重试')}
          </GlassButton>
        </div>
      ) : filtered.length === 0 ? (
        <div className="m-empty">{t(emptyText)}</div>
      ) : (
        <div className="m-list">
          {filtered.map((row) => <div key={rowKey(row)}>{render(row)}</div>)}
          {!keyword.trim() && list.length < total && (
            <Button block loading={loadingMore} onClick={() => void refresh(page + 1, true)}>
              {t('加载更多')}
            </Button>
          )}
        </div>
      )}
    </main>
  )
}
