import { Fragment, memo, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal, Input, Empty, Tag, Spin } from 'antd'
import {
  AuditOutlined,
  BookOutlined,
  CheckSquareOutlined,
  EnterOutlined,
  FileTextOutlined,
  MessageOutlined,
  RobotOutlined,
  SearchOutlined,
  ThunderboltOutlined,
  UserOutlined,
} from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import type { InputRef } from 'antd'
import SpecularBeamFrame from '@/components/dinggao/SpecularBeamFrame'
import { listTickets } from '@/api/ticket'
import { getUserList } from '@/api/system/user'
import { listTodoTasks } from '@/api/bpm/tasks'
import { listAllInstances, listMyInstances } from '@/api/bpm/instances'
import { listAgentDefinitions } from '@/api/ai/agent'
import { getKbDocuments } from '@/api/ai'
import { listAgentConversations, searchImMessages } from '@/api/im'
import { usePermission } from '@/hooks/usePermission'
import { useAppSelector } from '@/hooks/store'
import {
  fuzzyMatch,
  hasAnyEntitySearchPermission,
  pinyinInitials,
  searchCommandEntities,
  type CommandEntityFetchers,
  type CommandEntityHit,
  type CommandEntityPermissions,
  type CommandEntityType,
} from './commandPaletteSearch'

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
  entityType?: CommandEntityType
  sectionKey?: string
  sectionLabel?: string
  tagColor?: string
  label: string
  sublabel?: string
  group: string
  icon?: React.ReactNode
  path?: string
  searchText: string
  run: () => void
}

const RECENT_STORAGE_KEY = 'command_palette_recent'
const ENTITY_PAGE_SIZE = 5
const ENTITY_SEARCH_DEBOUNCE_MS = 220

const ENTITY_FETCHERS: CommandEntityFetchers = {
  listTickets,
  getUserList,
  listTodoTasks,
  listAllInstances,
  listMyInstances,
  listAgentDefinitions,
  getKbDocuments,
  listAgentConversations,
  searchImMessages,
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

function entityPresentation(
  entityType: CommandEntityType,
  t: (key: string) => string,
): { group: string; icon: React.ReactNode; tagColor: string } {
  switch (entityType) {
    case 'ticket':
      return { group: t('工单'), icon: <FileTextOutlined />, tagColor: 'purple' }
    case 'user':
      return { group: t('用户'), icon: <UserOutlined />, tagColor: 'geekblue' }
    case 'bpm_task':
      return { group: t('待办审批'), icon: <CheckSquareOutlined />, tagColor: 'gold' }
    case 'bpm_instance':
      return { group: t('审批事项'), icon: <AuditOutlined />, tagColor: 'orange' }
    case 'ai_agent':
      return { group: 'AI Agent', icon: <RobotOutlined />, tagColor: 'cyan' }
    case 'ai_kb':
      return { group: t('知识库'), icon: <BookOutlined />, tagColor: 'green' }
    case 'im_conversation':
      return { group: t('会话'), icon: <MessageOutlined />, tagColor: 'magenta' }
  }
}

function CommandPalette({
  items,
  actions = [],
  open: controlledOpen,
  onOpenChange,
}: {
  items: PaletteItem[]
  actions?: PaletteAction[]
  open?: boolean
  onOpenChange?: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { hasPerm } = usePermission()
  const isPlatformAdmin = useAppSelector((s) => Boolean(s.auth.userInfo?.is_platform_admin))

  const routeSet = useMemo(() => new Set(items.map((it) => it.path)), [items])
  const canSearchTickets = hasPerm('ticket:read')
  const canSearchUsers = hasPerm('system:user:list')
  const canSearchBpmTasks = routeSet.has('/bpm/tasks') || hasPerm('bpm:definition:list')
  const canSearchBpmInstances = isPlatformAdmin || routeSet.has('/bpm/instances') || hasPerm('bpm:definition:list')
  const canSearchAgents = hasPerm('ai:agent:list')
  const canSearchKb = hasPerm('ai:kb:write') || routeSet.has('/ai/knowledge')
  const canSearchIm = hasPerm('im:agent:access') || hasPerm('im:admin:manage')

  const entityPermissions = useMemo<CommandEntityPermissions>(
    () => ({
      tickets: canSearchTickets,
      users: canSearchUsers,
      bpmTasks: canSearchBpmTasks,
      bpmInstances: canSearchBpmInstances,
      bpmAllInstances: isPlatformAdmin,
      aiAgents: canSearchAgents,
      aiKb: canSearchKb,
      imConversations: canSearchIm,
    }),
    [
      canSearchAgents,
      canSearchBpmInstances,
      canSearchBpmTasks,
      canSearchIm,
      canSearchKb,
      canSearchTickets,
      canSearchUsers,
      isPlatformAdmin,
    ],
  )

  const [uncontrolledOpen, setUncontrolledOpen] = useState(false)
  const isControlled = controlledOpen !== undefined
  const open = isControlled ? controlledOpen : uncontrolledOpen
  const setOpen = useCallback(
    (next: boolean | ((prev: boolean) => boolean)) => {
      if (isControlled) {
        const resolved = typeof next === 'function' ? next(controlledOpen) : next
        onOpenChange?.(resolved)
      } else {
        setUncontrolledOpen(next)
      }
    },
    [controlledOpen, isControlled, onOpenChange],
  )
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const [entityState, setEntityState] = useState<{ query: string; hits: CommandEntityHit[] }>({
    query: '',
    hits: [],
  })
  const inputRef = useRef<InputRef>(null)
  const itemRefs = useRef<Array<HTMLDivElement | null>>([])
  const searchReqIdRef = useRef(0)

  // 非受控模式下自行注册全局 ⌘K / Ctrl+K 唤起；受控模式由 MainLayout 轻量监听按需挂载
  useEffect(() => {
    if (isControlled) return
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setOpen((v) => !v)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [isControlled, setOpen])

  const [prevOpen, setPrevOpen] = useState(open)
  if (prevOpen !== open) {
    setPrevOpen(open)
    if (open) {
      setQuery('')
      setActive(0)
      setEntityState({ query: '', hits: [] })
    }
  }

  useEffect(() => {
    if (!open) return
    const timer = window.setTimeout(() => inputRef.current?.focus(), 50)
    return () => window.clearTimeout(timer)
  }, [open])

  const trimmedQuery = query.trim()
  const hasEntitySource = hasAnyEntitySearchPermission(entityPermissions)
  const canRunEntitySearch = open && trimmedQuery.length >= 2 && hasEntitySource
  const rawEntityHits = useMemo(
    () => (canRunEntitySearch && entityState.query === trimmedQuery ? entityState.hits : []),
    [canRunEntitySearch, entityState, trimmedQuery],
  )
  const searchingEntities = canRunEntitySearch && entityState.query !== trimmedQuery
  const visitorFallbackLabel = t('访客')

  // 实时多实体检索（工单 / 用户 / BPM 待办与实例 / AI Agent / 知识库 / IM 会话）：
  // 输入 >= 2 字符防抖并行检索，按权限门控 + silent + AbortController 与单调请求号双保险防竞态
  useEffect(() => {
    if (!canRunEntitySearch) return
    const controller = new AbortController()
    const reqId = ++searchReqIdRef.current
    const timer = window.setTimeout(() => {
      void searchCommandEntities({
        query: trimmedQuery,
        signal: controller.signal,
        permissions: entityPermissions,
        fetchers: ENTITY_FETCHERS,
        visitorFallbackLabel,
        pageSize: ENTITY_PAGE_SIZE,
      }).then((hits) => {
        if (controller.signal.aborted || searchReqIdRef.current !== reqId) return
        setEntityState({ query: trimmedQuery, hits })
      })
    }, ENTITY_SEARCH_DEBOUNCE_MS)

    return () => {
      window.clearTimeout(timer)
      controller.abort()
      searchReqIdRef.current += 1
    }
  }, [canRunEntitySearch, entityPermissions, trimmedQuery, visitorFallbackLabel])

  const entityEntries = useMemo<UnifiedEntry[]>(
    () =>
      rawEntityHits.map((hit) => {
        const meta = entityPresentation(hit.entityType, t)
        return {
          id: hit.id,
          kind: 'entity',
          entityType: hit.entityType,
          sectionKey: `entity-${hit.entityType}`,
          sectionLabel: meta.group,
          tagColor: meta.tagColor,
          label: hit.label,
          sublabel: hit.sublabel,
          group: meta.group,
          icon: meta.icon,
          path: hit.path,
          searchText: `${hit.label} ${hit.sublabel ?? ''}`.toLowerCase(),
          run: () => {
            setOpen(false)
            navigate(hit.path)
          },
        }
      }),
    [navigate, rawEntityHits, setOpen, t],
  )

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

    return [...matchedActions, ...matchedRoutes, ...entityEntries]
  }, [actions, entityEntries, indexedActions, indexedRoutes, items, navigate, open, query, recentPaths, setOpen, t])

  const safeActive = filtered.length > 0 ? Math.min(active, filtered.length - 1) : 0

  // 键盘上下移动时自动滚动高亮项到可视区
  useEffect(() => {
    const el = itemRefs.current[safeActive]
    el?.scrollIntoView({ block: 'nearest' })
  }, [safeActive, filtered.length])

  const executeEntry = useCallback((entry: UnifiedEntry) => {
    entry.run()
  }, [])

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setActive((a) => Math.min(Math.min(a, Math.max(0, filtered.length - 1)) + 1, Math.max(0, filtered.length - 1)))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActive((a) => Math.max(Math.min(a, Math.max(0, filtered.length - 1)) - 1, 0))
    } else if (e.key === 'Enter' && filtered[safeActive]) {
      e.preventDefault()
      executeEntry(filtered[safeActive])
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
            placeholder={t('搜索页面、拼音首字母（如 gd/sp）、工单、用户、审批、知识库、会话或快捷指令…')}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value)
              setActive(0)
            }}
            onKeyDown={onKeyDown}
          />
        </div>
        <div className="cmdk-list" role="listbox" aria-label={t('搜索')}>
          {filtered.length === 0 ? (
            <Empty description={t('没有匹配的页面或指令')} image={Empty.PRESENTED_IMAGE_SIMPLE} style={{ padding: '32px 0' }} />
          ) : (
            filtered.map((it, i) => {
              const showSectionHeader =
                Boolean(it.sectionKey && it.sectionLabel) &&
                (i === 0 || filtered[i - 1].sectionKey !== it.sectionKey)
              const isSelected = i === safeActive
              return (
                <Fragment key={it.id}>
                  {showSectionHeader && (
                    <div
                      role="presentation"
                      style={{
                        padding: i === 0 ? '4px 12px 4px' : '10px 12px 4px',
                        fontSize: 11,
                        fontWeight: 600,
                        letterSpacing: '0.04em',
                        color: 'var(--text-secondary)',
                      }}
                    >
                      {it.sectionLabel}
                    </div>
                  )}
                  <div
                    role="option"
                    aria-selected={isSelected}
                    ref={(el) => {
                      itemRefs.current[i] = el
                    }}
                    className={`cmdk-item${isSelected ? ' cmdk-item-active' : ''}`}
                    onMouseEnter={() => setActive(i)}
                    onClick={() => executeEntry(it)}
                  >
                    <span className="cmdk-item-icon">{it.icon}</span>
                    <span
                      className="cmdk-item-label"
                      style={{
                        minWidth: 0,
                        display: 'flex',
                        flexDirection: 'column',
                        gap: 2,
                      }}
                    >
                      <span
                        style={{
                          overflow: 'hidden',
                          textOverflow: 'ellipsis',
                          whiteSpace: 'nowrap',
                        }}
                      >
                        {it.label}
                      </span>
                      {it.sublabel && (
                        <span
                          style={{
                            fontSize: 12,
                            lineHeight: 1.3,
                            color: 'var(--text-secondary)',
                            overflow: 'hidden',
                            textOverflow: 'ellipsis',
                            whiteSpace: 'nowrap',
                          }}
                        >
                          {it.sublabel}
                        </span>
                      )}
                    </span>
                    <span className="cmdk-item-group">
                      {it.kind === 'action' ? (
                        <Tag color="blue" variant="filled" style={{ margin: 0 }}>{it.group}</Tag>
                      ) : it.kind === 'entity' ? (
                        <Tag color={it.tagColor ?? 'purple'} variant="filled" style={{ margin: 0 }}>{it.group}</Tag>
                      ) : (
                        it.group
                      )}
                    </span>
                    {isSelected && <EnterOutlined className="cmdk-item-enter" />}
                  </div>
                </Fragment>
              )
            })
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
