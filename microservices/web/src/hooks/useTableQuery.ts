import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { getActTenantId, getToken } from '@/utils/request'
import {
  applyTableQueryError,
  applyTableQueryResult,
  beginTableQueryReload,
  createInitialTableQueryState,
  nextTableQueryRequestID,
  patchTableQueryList,
  stabilizeTableQueryParams,
  type TableQueryResult,
  type TableQueryState,
} from './table-query'

export type { TableQueryState }

export type UseTableQueryOptions<T, P> = {
  params: P
  fetcher: (params: P) => Promise<{ list: T[]; total: number }>
  onError?: () => void
  enabled?: boolean
}

const SWR_TTL_MS = 60_000
const SWR_MAX_ENTRIES = 48

type SwrEntry = {
  ts: number
  total: number
  list: unknown[]
  signature: string
}

const tableSwrCache = new Map<string, SwrEntry>()

function getAuthScope(): string {
  const token = getToken()
  const tail = token ? token.slice(-16) : 'anon'
  const tenant = getActTenantId() || '0'
  return `${tail}:${tenant}`
}

function stableSerialize(value: unknown): string {
  if (value === null || value === undefined) return String(value)
  if (typeof value !== 'object') return JSON.stringify(value)
  if (Array.isArray(value)) return `[${value.map(stableSerialize).join(',')}]`
  const rec = value as Record<string, unknown>
  const keys = Object.keys(rec).sort()
  return `{${keys.map((k) => `${JSON.stringify(k)}:${stableSerialize(rec[k])}`).join(',')}}`
}

function buildCacheKey(fetcher: unknown, params: unknown): string {
  const path = typeof window !== 'undefined' ? window.location.pathname : ''
  const fnTag = typeof fetcher === 'function' ? fetcher.toString().slice(0, 120) : ''
  try {
    return `${getAuthScope()}|${path}|${fnTag}|${stableSerialize(params)}`
  } catch {
    return ''
  }
}

function readSwrCache<T>(key: string): { result: TableQueryResult<T>; signature: string } | null {
  if (!key) return null
  const hit = tableSwrCache.get(key)
  if (!hit) return null
  if (Date.now() - hit.ts > SWR_TTL_MS) {
    tableSwrCache.delete(key)
    return null
  }
  return {
    result: { list: hit.list as T[], total: hit.total },
    signature: hit.signature,
  }
}

function writeSwrCache<T>(key: string, result: TableQueryResult<T>): string {
  let signature = ''
  try {
    signature = `${result.total}:${JSON.stringify(result.list)}`
  } catch {
    signature = `${result.total}:${Date.now()}`
  }
  if (!key) return signature
  tableSwrCache.delete(key)
  tableSwrCache.set(key, {
    ts: Date.now(),
    total: result.total,
    list: result.list as unknown[],
    signature,
  })
  if (tableSwrCache.size > SWR_MAX_ENTRIES) {
    const oldest = tableSwrCache.keys().next().value
    if (oldest !== undefined) tableSwrCache.delete(oldest)
  }
  return signature
}

/** 统一列表加载、刷新、按租户/账号隔离的 SWR 秒开缓存、过期响应丢弃和错误态；筛选/分页状态仍由页面持有。 */
export function useTableQuery<T, P>({ params, fetcher, onError, enabled = true }: UseTableQueryOptions<T, P>) {
  const [stableParams, setStableParams] = useState(params)
  const nextStableParams = stabilizeTableQueryParams(stableParams, params)
  if (!Object.is(nextStableParams, stableParams)) {
    setStableParams(nextStableParams)
  }

  const cacheKey = enabled ? buildCacheKey(fetcher, stableParams) : ''
  const [initialCached] = useState(() => readSwrCache<T>(cacheKey))
  const [state, setState] = useState<TableQueryState<T>>(() =>
    initialCached
      ? { list: initialCached.result.list, total: initialCached.result.total, loading: false, error: false }
      : createInitialTableQueryState<T>(),
  )
  const requestIDRef = useRef(0)
  const onErrorRef = useRef(onError)
  const lastSignatureRef = useRef<string>(initialCached?.signature ?? '')

  useLayoutEffect(() => {
    onErrorRef.current = onError
  }, [onError])

  const reload = useCallback(async (options?: { silent?: boolean }) => {
    if (!enabled) return
    const currentRequestID = nextTableQueryRequestID(requestIDRef.current)
    requestIDRef.current = currentRequestID
    if (!options?.silent) {
      setState((current) => beginTableQueryReload(current, options))
    }
    try {
      const result = await fetcher(stableParams)
      const sig = writeSwrCache(cacheKey, result)
      // 静默回源若数据与当前展示完全一致，跳过 setState 避免无谓表格二次重绘
      if (options?.silent && sig && sig === lastSignatureRef.current && currentRequestID === requestIDRef.current) {
        return
      }
      if (currentRequestID === requestIDRef.current) {
        lastSignatureRef.current = sig
      }
      setState((current) => applyTableQueryResult(current, currentRequestID, requestIDRef.current, result))
    } catch {
      const latestID = requestIDRef.current
      setState((current) => applyTableQueryError(current, currentRequestID, latestID, options))
      if (currentRequestID === latestID && !options?.silent) onErrorRef.current?.()
    }
  }, [cacheKey, enabled, fetcher, stableParams])

  const patchList = useCallback((updater: (list: T[]) => T[]) => {
    setState((current) => {
      const next = patchTableQueryList(current, updater)
      lastSignatureRef.current = writeSwrCache(cacheKey, { list: next.list, total: next.total })
      return next
    })
  }, [cacheKey])

  useEffect(() => {
    if (!enabled) return
    let active = true
    const cached = readSwrCache<T>(cacheKey)
    void Promise.resolve().then(() => {
      if (!active) return
      if (cached) {
        if (cached.signature !== lastSignatureRef.current) {
          lastSignatureRef.current = cached.signature
          setState({ list: cached.result.list, total: cached.result.total, loading: false, error: false })
        }
        void reload({ silent: true })
      } else {
        void reload()
      }
    })
    return () => {
      active = false
    }
  }, [cacheKey, enabled, reload])

  return { ...state, reload, patchList }
}
