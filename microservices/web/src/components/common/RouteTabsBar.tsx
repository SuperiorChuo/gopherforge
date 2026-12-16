import { useEffect, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button, Dropdown, Tooltip } from 'antd'
import { CloseOutlined, DownOutlined, HomeOutlined } from '@ant-design/icons'

interface TabItem {
  path: string
  label: string
}

const STORAGE_KEY = 'gf_route_tabs_v1'
const HOME_TAB: TabItem = { path: '/dashboard', label: '仪表盘' }

function loadTabs(): TabItem[] {
  try {
    const raw = JSON.parse(sessionStorage.getItem(STORAGE_KEY) || '[]')
    if (Array.isArray(raw) && raw.length > 0) return raw
  } catch {
    /* ignore */
  }
  return [HOME_TAB]
}

export default function RouteTabsBar({
  titleOf,
}: {
  titleOf: (path: string) => string
}) {
  const { t } = useTranslation()
  const location = useLocation()
  const navigate = useNavigate()
  const [tabs, setTabs] = useState<TabItem[]>(loadTabs)

  const currentPath = location.pathname
  const isTrackedPath =
    !!currentPath &&
    currentPath !== '/403' &&
    currentPath !== '/404' &&
    currentPath !== '/500'
  const resolvedLabel = isTrackedPath ? titleOf(currentPath) || currentPath : ''
  const syncKey = isTrackedPath ? `${currentPath}\0${resolvedLabel}` : ''
  const [lastSyncKey, setLastSyncKey] = useState('')
  if (syncKey && syncKey !== lastSyncKey) {
    setLastSyncKey(syncKey)
    setTabs((prev) => {
      const exists = prev.find((tab) => tab.path === currentPath)
      if (exists && exists.label === resolvedLabel) return prev
      return exists
        ? prev.map((tab) => (tab.path === currentPath ? { ...tab, label: resolvedLabel } : tab))
        : [...prev, { path: currentPath, label: resolvedLabel }].slice(-12)
    })
  }

  useEffect(() => {
    try {
      sessionStorage.setItem(STORAGE_KEY, JSON.stringify(tabs))
    } catch {
      /* ignore */
    }
  }, [tabs])

  const closeTab = (path: string) => {
    if (path === HOME_TAB.path) return
    const idx = tabs.findIndex((x) => x.path === path)
    if (idx === -1) return
    const next = tabs.filter((x) => x.path !== path)
    const safe = next.length ? next : [HOME_TAB]
    setTabs(safe)
    if (path === currentPath) {
      const fallback = safe[Math.max(0, idx - 1)] || HOME_TAB
      navigate(fallback.path)
    }
  }

  const closeOthers = () => {
    setTabs((prev) => {
      const cur = prev.find((x) => x.path === currentPath)
      const next = cur && cur.path !== HOME_TAB.path ? [HOME_TAB, cur] : [HOME_TAB]
      if (prev.length === next.length && prev.every((item, idx) => item.path === next[idx].path)) {
        return prev
      }
      return next
    })
  }

  const closeAll = () => {
    setTabs((prev) => (prev.length === 1 && prev[0].path === HOME_TAB.path ? prev : [HOME_TAB]))
    if (currentPath !== HOME_TAB.path) navigate(HOME_TAB.path)
  }

  return (
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        gap: 6,
        padding: '6px 16px',
        borderBottom: '1px solid var(--border-hairline, rgba(148, 163, 184, 0.16))',
        overflowX: 'auto',
        scrollbarWidth: 'none',
        position: 'relative',
        zIndex: 2,
      }}
    >
      <div
        role="tablist"
        aria-label={t('页面标签')}
        style={{ display: 'flex', alignItems: 'center', gap: 6, flex: 1, minWidth: 0 }}
      >
        {tabs.map((tab) => {
          const active = tab.path === currentPath
          return (
            <div
              key={tab.path}
              role="tab"
              tabIndex={0}
              aria-selected={active}
              onClick={() => navigate(tab.path)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') navigate(tab.path)
              }}
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 6,
                padding: '4px 10px',
                borderRadius: 8,
                fontSize: 12.5,
                cursor: 'pointer',
                whiteSpace: 'nowrap',
                userSelect: 'none',
                transition: 'all 0.16s ease',
                background: active ? 'var(--c-primary-soft, rgba(37, 99, 235, 0.14))' : 'transparent',
                color: active ? 'var(--c-primary, #2563eb)' : 'var(--text-secondary)',
                fontWeight: active ? 600 : 400,
                border: active
                  ? '1px solid rgba(37, 99, 235, 0.28)'
                  : '1px solid transparent',
              }}
            >
              {tab.path === HOME_TAB.path && <HomeOutlined style={{ fontSize: 12 }} />}
              <span>{t(tab.label)}</span>
              {tab.path !== HOME_TAB.path && (
                <CloseOutlined
                  style={{ fontSize: 10, opacity: 0.65 }}
                  onClick={(e) => {
                    e.stopPropagation()
                    closeTab(tab.path)
                  }}
                />
              )}
            </div>
          )
        })}
      </div>
      <Dropdown
        trigger={['click']}
        menu={{
          items: [
            { key: 'others', label: t('关闭其他标签'), onClick: closeOthers },
            { key: 'all', label: t('关闭全部标签'), onClick: closeAll },
          ],
        }}
      >
        <Tooltip title={t('标签操作')}>
          <Button size="small" type="text" icon={<DownOutlined />} />
        </Tooltip>
      </Dropdown>
    </div>
  )
}
