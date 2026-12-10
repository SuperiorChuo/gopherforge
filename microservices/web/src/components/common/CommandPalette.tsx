import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal, Input, Empty, Tag, Spin } from 'antd'
import { SearchOutlined, EnterOutlined, ThunderboltOutlined, FileTextOutlined, UserOutlined } from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import type { InputRef } from 'antd'
import { SpecularBeamFrame } from '@/components/dinggao'
import { listTickets } from '@/api/ticket'
import { getUserList } from '@/api/system/user'

export interface PaletteItem {
  label: string
  path: string
  group: string
  icon?: React.ReactNode
}

export interface PaletteAction {
  id: string
  label: string
  group?: string
  keywords?: string
  icon?: React.ReactNode
  run: () => void
}

type UnifiedEntry = {
  id: string
  kind: 'route' | 'action' | 'entity'
  label: string
  sublabel?: string
  group: string
  icon?: React.ReactNode
  path?: string
  searchText: string
  run: () => void
}

const RECENT_STORAGE_KEY = 'command_palette_recent'

// 利用原生 Intl/localeCompare 中文拼音排序边界获取每个汉字的拼音首字母（零第三方依赖）
const PY_BOUNDS: Array<[string, string]> = [
  ['a', '阿'], ['b', '芭'], ['c', '擦'], ['d', '搭'], ['e', '蛾'], ['f', '发'],
  ['g', '噶'], ['h', '哈'], ['j', '击'], ['k', '喀'], ['l', '垃'], ['m', '妈'],
  ['n', '拿'], ['o', '哦'], ['p', '啪'], ['q', '期'], ['r', '然'], ['s', '撒'],
  ['t', '塌'], ['w', '挖'], ['x', '昔'], ['y', '压'], ['z', '匝'],
]

function charPinyinInitial(ch: string): string {
  if (/^[a-zA-Z0-9]$/.test(ch)) return ch.toLowerCase()
  if (ch < '\u4e00' || ch > '\u9fff') return ''
  for (let i = PY_BOUNDS.length - 1; i >= 0; i -= 1) {
    if (ch.localeCompare(PY_BOUNDS[i][1], 'zh-CN-u-co-pinyin') >= 0) {
      return PY_BOUNDS[i][0]
    }
  }
  return ''
}

function pinyinInitials(text: string): string {
  let out = ''
  for (const ch of text) {
    out += charPinyinInitial(ch)
  }
  return out
}

function fuzzyMatch(haystack: string, initials: string, q: string): boolean {
  if (haystack.includes(q) || initials.includes(q)) return true
  // 顺序子序列匹配（如 "gd" 命中 "工单中心"，"sp" 命中 "审批待办"）
  let qi = 0
  for (let i = 0; i < initials.length && qi < q.length; i += 1) {
    if (initials[i] === q[qi]) qi += 1
  }
  return qi === q.length && q.length >= 2
}

function loadRecent(): string[] {
  try {
    return JSON.parse(localStorage.getItem(RECENT_STORAGE_KEY) ?? '[]')
  } catch {
    return []
  }
}

function saveRecent(path: string) {
  const list = [path, ...loadRecent().filter((p) => p !== path)].slice(0, 5)
  localStorage.setItem(RECENT_STORAGE_KEY, JSON.stringify(list))
}

function CommandPalette({
  items,
  actions = [],
}: {
  items: PaletteItem[]
  actions?: PaletteAction[]
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const [entityHits, setEntityHits] = useState<UnifiedEntry[]>([])
  const [searchingEntities, setSearchingEntities] = useState(false)
  const inputRef = useRef<InputRef>(null)
  const itemRefs = useRef<Array<HTMLDivElement | null>>([])

  // 全局 ⌘K / Ctrl+K 唤起
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setOpen((v) => !v)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  const [prevOpen, setPrevOpen] = useState(open)
  if (prevOpen !== open) {
    setPrevOpen(open)
    if (open) {
      setQuery('')
      setActive(0)
      setEntityHits([])
    }
  }

  useEffect(() => {
    if (!open) return
    const timer = window.setTimeout(() => inputRef.current?.focus(), 50)
    return () => window.clearTimeout(timer)
  }, [open])

  // 实时实体检索（工单 / 用户）：输入 >= 2 字符时防抖查询，失败静默不打扰
  useEffect(() => {
    const q = query.trim()
    if (!open || q.length < 2) {
      setEntityHits([])
      setSearchingEntities(false)
      return
    }
    let alive = true
    setSearchingEntities(true)
    const timer = window.setTimeout(() => {
      void Promise.allSettled([
        listTickets({ keyword: q, page: 1, page_size: 4 }),
        getUserList({ keyword: q, page: 1, page_size: 4 }),
      ])
        .then(([tkRes, userRes]) => {
          if (!alive) return
          const out: UnifiedEntry[] = []
          if (tkRes.status === 'fulfilled') {
            for (const tk of tkRes.value?.list ?? []) {
              out.push({
                id: `entity-ticket-${tk.id}`,
                kind: 'entity',
                label: `${tk.ticket_no} · ${tk.title}`,
                group: t('工单'),
                icon: <FileTextOutlined />,
                path: `/ticket?id=${tk.id}`,
                searchText: `${tk.ticket_no} ${tk.title}`.toLowerCase(),
                run: () => {
                  setOpen(false)
                  navigate(`/ticket?id=${tk.id}`)
                },
              })
            }
          }
          if (userRes.status === 'fulfilled') {
            for (const u of userRes.value?.list ?? []) {
              const name = u.nickname || u.username
              out.push({
                id: `entity-user-${u.id}`,
                kind: 'entity',
                label: `${name} (${u.username})`,
                group: t('用户'),
                icon: <UserOutlined />,
                path: `/system/user?keyword=${encodeURIComponent(u.username)}`,
                searchText: `${name} ${u.username}`.toLowerCase(),
                run: () => {
                  setOpen(false)
                  navigate(`/system/user?keyword=${encodeURIComponent(u.username)}`)
                },
              })
            }
          }
          setEntityHits(out)
        })
        .finally(() => {
          if (alive) setSearchingEntities(false)
        })
    }, 220)
    return () => {
      alive = false
      window.clearTimeout(timer)
    }
  }, [navigate, open, query, t])

  const recentPaths = useMemo(() => (open ? loadRecent() : []), [open])

  const indexedRoutes = useMemo(
    () =>
      items.map((it) => ({
        item: it,
        hay: `${it.label} ${it.path} ${it.group}`.toLowerCase(),
        py: pinyinInitials(`${it.label}${it.group}`),
      })),
    [items],
  )

  const indexedActions = useMemo(
    () =>
      actions.map((act) => ({
        action: act,
        hay: `${act.label} ${act.group ?? ''} ${act.keywords ?? ''}`.toLowerCase(),
        py: pinyinInitials(`${act.label}${act.keywords ?? ''}`),
      })),
    [actions],
  )

  const filtered = useMemo<UnifiedEntry[]>(() => {
    if (!open) return []
    const q = query.trim().toLowerCase()
    const toRouteEntry = (it: PaletteItem): UnifiedEntry => ({
      id: `route-${it.path}`,
      kind: 'route',
      label: it.label,
      group: !q && recentPaths.includes(it.path) ? t('最近访问') : it.group,
      icon: it.icon,
      path: it.path,
      searchText: it.path,
      run: () => {
        saveRecent(it.path)
        setOpen(false)
        navigate(it.path)
      },
    })
    const toActionEntry = (act: PaletteAction): UnifiedEntry => ({
      id: `action-${act.id}`,
      kind: 'action',
      label: act.label,
      group: act.group ?? t('快捷指令'),
      icon: act.icon ?? <ThunderboltOutlined />,
      searchText: act.label,
      run: () => {
        setOpen(false)
        act.run()
      },
    })

    if (!q) {
      const sortedRoutes = [...items].sort((a, b) => {
        const ia = recentPaths.indexOf(a.path)
        const ib = recentPaths.indexOf(b.path)
        return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib)
      })
      return [...actions.slice(0, 5).map(toActionEntry), ...sortedRoutes.map(toRouteEntry)]
    }

    const matchedActions = indexedActions
      .filter((x) => fuzzyMatch(x.hay, x.py, q))
      .map((x) => toActionEntry(x.action))
    const matchedRoutes = indexedRoutes
      .filter((x) => fuzzyMatch(x.hay, x.py, q))
      .map((x) => toRouteEntry(x.item))

    return [...matchedActions, ...matchedRoutes, ...entityHits]
  }, [actions, entityHits, indexedActions, indexedRoutes, items, navigate, open, query, recentPaths, t])

  // 键盘上下移动时自动滚动高亮项到可视区
  useEffect(() => {
    const el = itemRefs.current[active]
    el?.scrollIntoView({ block: 'nearest' })
  }, [active, filtered.length])

  const executeEntry = useCallback((entry: UnifiedEntry) => {
    entry.run()
  }, [])

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setActive((a) => Math.min(a + 1, Math.max(0, filtered.length - 1)))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActive((a) => Math.max(a - 1, 0))
    } else if (e.key === 'Enter' && filtered[active]) {
      e.preventDefault()
      executeEntry(filtered[active])
    }
  }

  return (
    <Modal
      open={open}
      onCancel={() => setOpen(false)}
      footer={null}
      closable={false}
      width={580}
      style={{ top: 100 }}
      styles={{ body: { padding: 0 } }}
      className="cmdk-modal"
      destroyOnHidden
    >
      <div className="dinggao-cmdk-shell">
        <SpecularBeamFrame radius={18} dotMatrix dotBandHeight={60} active={open} />
        <div className="cmdk-input-wrap">
          <Input
            ref={inputRef}
            size="large"
            variant="borderless"
            prefix={<SearchOutlined className="cmdk-search-icon" />}
            suffix={searchingEntities ? <Spin size="small" /> : null}
            placeholder={t('搜索页面、拼音首字母（如 gd/sp）、工单、用户或快捷指令…')}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value)
              setActive(0)
            }}
            onKeyDown={onKeyDown}
          />
        </div>
        <div className="cmdk-list">
          {filtered.length === 0 ? (
            <Empty description={t('没有匹配的页面或指令')} image={Empty.PRESENTED_IMAGE_SIMPLE} style={{ padding: '32px 0' }} />
          ) : (
            filtered.map((it, i) => (
              <div
                key={it.id}
                ref={(el) => {
                  itemRefs.current[i] = el
                }}
                className={`cmdk-item${i === active ? ' cmdk-item-active' : ''}`}
                onMouseEnter={() => setActive(i)}
                onClick={() => executeEntry(it)}
              >
                <span className="cmdk-item-icon">{it.icon}</span>
                <span className="cmdk-item-label">{it.label}</span>
                <span className="cmdk-item-group">
                  {it.kind === 'action' ? (
                    <Tag color="blue" variant="filled" style={{ margin: 0 }}>{it.group}</Tag>
                  ) : it.kind === 'entity' ? (
                    <Tag color="purple" variant="filled" style={{ margin: 0 }}>{it.group}</Tag>
                  ) : (
                    it.group
                  )}
                </span>
                {i === active && <EnterOutlined className="cmdk-item-enter" />}
              </div>
            ))
          )}
        </div>
        <div className="cmdk-foot">
          <span><kbd>↑</kbd><kbd>↓</kbd> {t('选择')}</span>
          <span><kbd>↵</kbd> {t('执行 / 跳转')}</span>
          <span><kbd>Esc</kbd> {t('关闭')}</span>
        </div>
      </div>
    </Modal>
  )
}

export default memo(CommandPalette)
