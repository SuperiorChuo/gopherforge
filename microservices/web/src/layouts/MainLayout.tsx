import { memo, useCallback, useEffect, useMemo, useRef, useState, lazy, Suspense } from 'react'
import '@/styles/app-layout.css'
import '@/list-pages.css'
import '@/styles/navigation-badges.css'
import { Outlet, Navigate, useNavigate, useLocation } from 'react-router-dom'
import {
  Layout,
  Menu,
  Avatar,
  Dropdown,
  Breadcrumb,
  Spin,
  Modal,
  Input,
  type MenuProps,
} from 'antd'
import {
  UserOutlined,
  LogoutOutlined,
  LockOutlined,
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  FullscreenOutlined,
  FullscreenExitOutlined,
  MoreOutlined,
  SearchOutlined,
  SafetyOutlined,
  SunOutlined,
  MoonOutlined,
  HomeOutlined,
  VerticalAlignTopOutlined,
  ColumnHeightOutlined,
  GlobalOutlined,
  DownOutlined,
} from '@ant-design/icons'
import { useAppDispatch, useAppSelector } from '@/hooks/store'
import AccountBootstrap from '@/components/auth/AccountBootstrap'
import { logout } from '@/store/slices/authSlice'
import { getToken } from '@/utils/request'
import { usePermission } from '@/hooks/usePermission'
import { ROUTE_PERMISSIONS } from '@/router/route-permissions'
const RequiredPasswordChange = lazy(() => import('@/components/auth/RequiredPasswordChange'))
import NotificationBell from '@/components/common/NotificationBell'
import { ActingTenantBanner, TenantSwitcher } from '@/components/common/TenantSwitcher'
import TicketMineBadge from '@/components/ticket/TicketMineBadge'
import { subscribeTicketMineCounts, type TicketMineCounts } from '@/components/ticket/ticketMeta'
const CcCallNotifier = lazy(() => import('@/components/cc/CcCallNotifier'))
const GlobalWebPhoneBar = lazy(() => import('@/components/cc/GlobalWebPhoneBar'))
import ErrorBoundary from '@/components/common/ErrorBoundary'
const CommandPalette = lazy(() => import('@/components/common/CommandPalette'))
import type { PaletteAction } from '@/components/common/CommandPalette'
import RouteTabsBar from '@/components/common/RouteTabsBar'
import { useThemeMode } from '@/theme/ThemeContext'
import { useLocale } from '@/i18n/LocaleContext'
import { useTranslation } from 'react-i18next'
import { prefetchCommonRoutes, prefetchRoute } from '@/router'
import { MENU_DEFS, GROUP_META, pathBreadcrumbMap, type MenuDef } from './menu-defs'
import { apiMenusToDefs, buildMenuItems, buildPaletteItems } from './menu-build'

const { Header, Sider, Content } = Layout

// 提升到模块级避免每次 MainLayout 重渲染产生新元素引用触发 GlassSwap sameLook 失配闪白
const USER_AVATAR_ICON = <UserOutlined />

// 模块级路由标题解析，避免每次 MainLayout 渲染向 RouteTabsBar 传入新函数引用
const resolveRouteTitle = (p: string) => pathBreadcrumbMap[p] || p

// 全高工作区路由：占满顶栏以下视口高度，避免外层窗口与内部面板出现双滚动条
const WORKSPACE_PATHS = new Set([
  '/im/desk',
  '/ai/assistant',
  '/bpm/designer',
  '/monitor/grafana',
  '/monitor/jaeger',
])

function filterMenuDefs(defs: MenuDef[], query: string, translate: (key: string) => string): MenuDef[] {
  const q = query.trim().toLowerCase()
  if (!q) return defs
  const walk = (nodes: MenuDef[]): MenuDef[] => {
    const out: MenuDef[] = []
    for (const node of nodes) {
      const label = translate(node.label).toLowerCase()
      const raw = node.label.toLowerCase()
      const selfHit = label.includes(q) || raw.includes(q) || node.key.toLowerCase().includes(q)
      if (node.children?.length) {
        if (selfHit) {
          out.push(node)
        } else {
          const matchedKids = walk(node.children)
          if (matchedKids.length) out.push({ ...node, children: matchedKids })
        }
      } else if (selfHit) {
        out.push(node)
      }
    }
    return out
  }
  return walk(defs)
}

function collectGroupKeys(defs: MenuDef[]): string[] {
  const keys: string[] = []
  const walk = (nodes: MenuDef[]) => {
    for (const node of nodes) {
      if (node.children?.length) {
        keys.push(node.key)
        walk(node.children)
      }
    }
  }
  walk(defs)
  return keys
}

// 禁用侧栏子菜单折叠时 AntD 默认的 height 逐帧动画（每帧读 offsetHeight/scrollHeight 引发 20+ 次整页重排）
const MENU_INSTANT_MOTION: MenuProps['motion'] = {
  motionName: '',
  motionAppear: false,
  motionEnter: false,
  motionLeave: false,
}

function sameStringArray(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((v, i) => v === b[i])
}

function collectLeafKeys(nodes: MenuDef[]): string[] {
  const out: string[] = []
  const walk = (list: MenuDef[]) => {
    for (const node of list) {
      if (node.children?.length) walk(node.children)
      else out.push(node.key)
    }
  }
  walk(nodes)
  return out
}

function findMenuGroup(nodes: MenuDef[], key: string): MenuDef | null {
  for (const node of nodes) {
    if (node.key === key) return node
    if (node.children?.length) {
      const hit = findMenuGroup(node.children, key)
      if (hit) return hit
    }
  }
  return null
}

const BackTopButton = memo(function BackTopButton({ disabled, label }: { disabled: boolean; label: string }) {
  const [visible, setVisible] = useState(false)
  useEffect(() => {
    const onScroll = () => setVisible(window.scrollY > 480)
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => window.removeEventListener('scroll', onScroll)
  }, [])
  if (!visible || disabled) return null
  return (
    <button
      type="button"
      className="back-top-btn"
      aria-label={label}
      onClick={() => window.scrollTo({ top: 0, behavior: 'smooth' })}
    >
      <VerticalAlignTopOutlined />
    </button>
  )
})

interface AppSiderProps {
  collapsed: boolean
  isMobile: boolean
  mode: string
  currentPath: string
  menuDefs: MenuDef[]
  trailOf: (p: string) => MenuDef[]
  hasPerm: (code?: string) => boolean
  ticketCounts: TicketMineCounts
  onCollapse: (next: boolean) => void
  onBreakpoint: (broken: boolean) => void
  onNavigate: (key: string) => void
}

// 独立侧栏组件：openKeys / menuFilter 变更只重绘侧栏，不再触发 MainLayout / 顶栏 / 页面区级联重渲染
const AppSider = memo(function AppSider({
  collapsed,
  isMobile,
  mode,
  currentPath,
  menuDefs,
  trailOf,
  hasPerm,
  ticketCounts,
  onCollapse,
  onBreakpoint,
  onNavigate,
}: AppSiderProps) {
  const { t } = useTranslation()
  const [menuFilter, setMenuFilter] = useState('')
  const [openKeys, setOpenKeys] = useState<string[]>(() => trailOf(currentPath).map((d) => d.key))

  const isFilteringMenu = menuFilter.trim().length > 0
  const visibleMenuDefs = useMemo(
    () => filterMenuDefs(menuDefs, menuFilter, t),
    [menuDefs, menuFilter, t],
  )
  const rootSubmenuKeys = useMemo(
    () => menuDefs.filter((d) => d.children?.length).map((d) => d.key),
    [menuDefs],
  )
  const filteredOpenKeys = useMemo(
    () => (isFilteringMenu ? collectGroupKeys(visibleMenuDefs) : []),
    [isFilteringMenu, visibleMenuDefs],
  )
  const menuItems = useMemo(
    () => buildMenuItems(visibleMenuDefs, hasPerm, ticketCounts),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [visibleMenuDefs, hasPerm, ticketCounts, t],
  )

  // 手风琴单组展开 + 展开分组瞬间并发预取组内子路由分包，鼠标移至子菜单时已完成下载
  const handleOpenChange = useCallback(
    (nextOpenKeys: string[]) => {
      const latestOpenKey = nextOpenKeys.find((k) => !openKeys.includes(k))
      if (latestOpenKey) {
        const group = findMenuGroup(menuDefs, latestOpenKey)
        if (group?.children?.length) {
          for (const leafKey of collectLeafKeys(group.children).slice(0, 8)) {
            prefetchRoute(leafKey)
          }
        }
      }
      if (latestOpenKey && rootSubmenuKeys.includes(latestOpenKey)) {
        setOpenKeys((prev) => (prev.length === 1 && prev[0] === latestOpenKey ? prev : [latestOpenKey]))
      } else {
        setOpenKeys((prev) => (sameStringArray(prev, nextOpenKeys) ? prev : nextOpenKeys))
      }
    },
    [menuDefs, openKeys, rootSubmenuKeys],
  )

  // 直达子路由（面包屑/外部跳转）或菜单树就绪时展开当前所属分组链；渲染期对齐避免 effect 级联重绘
  const trailKeys = useMemo(() => trailOf(currentPath).map((d) => d.key), [currentPath, trailOf])
  const trailSig = trailKeys.join('\0')
  const [prevTrailSig, setPrevTrailSig] = useState(trailSig)
  if (trailSig !== prevTrailSig) {
    setPrevTrailSig(trailSig)
    if (trailKeys.length) {
      setOpenKeys((prev) => (sameStringArray(prev, trailKeys) ? prev : trailKeys))
    }
  }

  return (
    <Sider
      collapsible
      collapsed={collapsed}
      onCollapse={onCollapse}
      trigger={null}
      width={224}
      collapsedWidth={isMobile ? 0 : 80}
      breakpoint="lg"
      onBreakpoint={onBreakpoint}
      className="app-sider"
    >
      <div className="app-logo">
        <div className="app-logo-mark">
          <SafetyOutlined />
        </div>
        {!collapsed && <span className="app-logo-text">GopherForge</span>}
      </div>
      {!collapsed && (
        <div className="app-sider-search">
          <Input
            size="small"
            allowClear
            value={menuFilter}
            onChange={(e) => setMenuFilter(e.target.value)}
            prefix={<SearchOutlined />}
            placeholder={t('筛选菜单')}
            aria-label={t('筛选菜单')}
          />
        </div>
      )}
      <div className="app-menu-scroll">
        {isFilteringMenu && menuItems.length === 0 ? (
          <div className="app-sider-empty">{t('无匹配菜单')}</div>
        ) : (
          <Menu
            theme={mode === 'dark' ? 'dark' : 'light'}
            mode="inline"
            motion={MENU_INSTANT_MOTION}
            selectedKeys={[currentPath]}
            {...(collapsed
              ? {}
              : isFilteringMenu
                ? { openKeys: filteredOpenKeys }
                : { openKeys, onOpenChange: handleOpenChange })}
            items={menuItems}
            onClick={({ key }) => {
              onNavigate(key)
              if (menuFilter) setMenuFilter('')
              if (isMobile) onCollapse(true)
            }}
            style={{ borderRight: 0, background: 'transparent' }}
          />
        )}
      </div>
    </Sider>
  )
})

export default function MainLayout() {
  const dispatch = useAppDispatch()
  const navigate = useNavigate()
  const location = useLocation()
  // 分字段订阅：整片订阅下任一 auth action 都换 slice 引用，会让菜单树与
  // 命令面板（都依赖 hasPerm/menus）无谓全量重建
  const userInfo = useAppSelector((s) => s.auth.userInfo)
  const loading = useAppSelector((s) => s.auth.loading)
  const menus = useAppSelector((s) => s.auth.menus)
  const { hasPerm, isSuperAdmin } = usePermission()
  const { mode, toggle: toggleTheme } = useThemeMode()
  const { locale, setLocale } = useLocale()
  const { t } = useTranslation()
  const token = getToken()
  const authReady = !!userInfo
  const mustChangePassword = Boolean(userInfo?.must_change_password)
  const userSessionKey = userInfo
    ? `${token ?? ''}:${userInfo.tenant_id ?? ''}:${userInfo.id}:${userInfo.username}`
    : null
  const [unlockedSessionKey, setUnlockedSessionKey] = useState<string | null>(null)
  if (userSessionKey && !mustChangePassword && unlockedSessionKey !== userSessionKey) {
    setUnlockedSessionKey(userSessionKey)
  }
  // 首次登录强制改密期间暂缓挂载业务页面与后台通知/预取，避免重分包与请求竞争阻塞改密弹窗；
  // 已进入工作区后若中途触发强制改密，则保留当前页面挂载以防中断进行中的交互。
  const workspaceUnlocked = Boolean(
    userSessionKey && (!mustChangePassword || unlockedSessionKey === userSessionKey),
  )

  // 侧栏以后端 /user/menus 为准（菜单管理页的增删改即时生效）；为空时回落到静态定义
  const menuDefs = useMemo(() => {
    const dynamic = apiMenusToDefs(menus)
    const defs = dynamic.length > 0 ? dynamic : MENU_DEFS
    if (userInfo?.is_platform_admin) return defs
    const withoutGateway = (items: MenuDef[]): MenuDef[] => items
      .filter((item) => item.key !== '/monitor/gateway')
      .map((item) => item.children ? { ...item, children: withoutGateway(item.children) } : item)
    return withoutGateway(defs)
  }, [menus, userInfo?.is_platform_admin])
  // 叶子路径 → 祖先分组链（自顶向下）。系统管理拆组后子菜单路径前缀不再等于分组
  // key（如 /system/login-log 挂在 /logs 下），展开与面包屑分组一律以菜单树为准
  const menuTrails = useMemo(() => {
    const map = new Map<string, MenuDef[]>()
    const walk = (nodes: MenuDef[], trail: MenuDef[]) => {
      nodes.forEach((d) => {
        if (d.children) walk(d.children, [...trail, d])
        else if (trail.length) map.set(d.key, trail)
      })
    }
    walk(menuDefs, [])
    return map
  }, [menuDefs])
  const [ticketCounts, setTicketCounts] = useState<TicketMineCounts>({ mineOpen: 0, mineOverdue: 0 })
  useEffect(
    () =>
      subscribeTicketMineCounts((next) => {
        setTicketCounts((prev) =>
          prev.mineOpen === next.mineOpen && prev.mineOverdue === next.mineOverdue ? prev : next,
        )
      }),
    [],
  )
  const [cmdkOpen, setCmdkOpen] = useState(false)
  const [cmdkLoaded, setCmdkLoaded] = useState(false)

  // 仅在首次按 ⌘K / Ctrl+K 或点击搜索触发器时按需加载 CommandPalette 分包
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setCmdkLoaded(true)
        setCmdkOpen((v) => !v)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  const paletteItems = useMemo(
    () => (cmdkLoaded ? buildPaletteItems(menuDefs, hasPerm) : []),
    // buildPaletteItems 内部读全局 i18n.t（lint 静态看不到引用）；依赖 t 是刻意的：
    // 语言切换后命令面板标签需要重建。
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [cmdkLoaded, menuDefs, hasPerm, t],
  )
  const isMac = typeof navigator !== 'undefined' && /Mac/i.test(navigator.platform)

  const [collapsed, setCollapsed] = useState(false)
  const [isMobile, setIsMobile] = useState(false)
  const [fullscreen, setFullscreen] = useState(false)
  const [userMenuOpen, setUserMenuOpen] = useState(false)
  // 表格密度:comfortable(默认)/compact,写在 html[data-density] 上由 CSS 消费
  const [density, setDensity] = useState<'comfortable' | 'compact'>(
    () => (localStorage.getItem('app_density') === 'compact' ? 'compact' : 'comfortable'),
  )
  // 可选多标签页栏（持久化在 localStorage，可通过用户菜单或 Cmd+K 开关）
  const [showTabs, setShowTabs] = useState<boolean>(
    () => localStorage.getItem('app_show_tabs') === '1',
  )
  useEffect(() => {
    localStorage.setItem('app_show_tabs', showTabs ? '1' : '0')
  }, [showTabs])

  useEffect(() => {
    if (!isMobile || collapsed) return
    const previousOverflow = document.body.style.overflow
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setCollapsed(true)
    }
    document.body.style.overflow = 'hidden'
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.body.style.overflow = previousOverflow
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [collapsed, isMobile])

  useEffect(() => {
    document.documentElement.dataset.density = density
    localStorage.setItem('app_density', density)
  }, [density])

  // 管理台挂载后空闲预取高频业务页分包，首次点击几乎零延迟；强制改密期间暂缓预取以免挤占弹窗加载
  useEffect(() => {
    if (!authReady || mustChangePassword) return
    return prefetchCommonRoutes()
  }, [authReady, mustChangePassword])

  // 侧栏折叠/展开或视口断点切换会引发 .app-main 宽度 CSS 过渡；仅在存在液态玻璃宿主时按需通知重测
  const layoutMountedRef = useRef(false)
  useEffect(() => {
    if (!layoutMountedRef.current) {
      layoutMountedRef.current = true
      return
    }
    const mainEl = document.querySelector('.app-main')
    if (mainEl && mainEl.querySelector('[data-glass-host]')) {
      void import('@/components/liquid-glass').then(({ followGlass }) => followGlass(mainEl))
    }
  }, [collapsed, isMobile])
  const [shortcutsOpen, setShortcutsOpen] = useState(false)

  // 全局快捷键指南：按 ? 或 Shift + / 唤起
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement | null
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)) {
        return
      }
      if (e.key === '?' || (e.shiftKey && e.key === '/')) {
        e.preventDefault()
        setShortcutsOpen((v) => !v)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  useEffect(() => {
    const onFsChange = () => setFullscreen(!!document.fullscreenElement)
    document.addEventListener('fullscreenchange', onFsChange)
    return () => document.removeEventListener('fullscreenchange', onFsChange)
  }, [])

  const handleBreakpoint = useCallback((broken: boolean) => {
    setIsMobile(broken)
    setCollapsed(broken)
  }, [])

  const handleMenuNavigate = useCallback(
    (key: string) => {
      navigate(key)
    },
    [navigate],
  )

  const toggleFullscreen = useCallback(() => {
    if (document.fullscreenElement) {
      document.exitFullscreen()
    } else {
      document.documentElement.requestFullscreen().catch(() => {
        // 部分环境（iframe 等）不允许全屏，静默忽略
      })
    }
  }, [])
  // 当前路径的分组链：优先按菜单树取祖先；树里查不到（带参数的子路由、隐藏页）
  // 时回落到一级路径段匹配 GROUP_META
  const trailOf = useCallback(
    (p: string): MenuDef[] => {
      const trail = menuTrails.get(p)
      if (trail) return trail
      const seg = p.split('/')[1]
      const key = seg ? `/${seg}` : ''
      const meta = key ? GROUP_META[key] : undefined
      return meta ? [{ label: meta.label, key, icon: meta.icon }] : []
    },
    [menuTrails],
  )

  useEffect(() => {
    if (!token) {
      // 带上来源路径，登录后回跳（授权页等深链依赖此行为）；根路径不带以免冗余
      const from = window.location.pathname + window.location.search
      const target = from && from !== '/' ? `/login?redirect=${encodeURIComponent(from)}` : '/login'
      navigate(target, { replace: true })
      return
    }
  }, [token, navigate])

  const handleLogout = useCallback(async () => {
    await dispatch(logout())
    navigate('/login', { replace: true })
  }, [dispatch, navigate])

  const userRoles = userInfo?.roles
  const roleText = useMemo(
    () => (userRoles && userRoles.length > 0 ? userRoles.map((r) => r.name).join(' · ') : ''),
    [userRoles],
  )

  const openCommandPalette = useCallback(() => {
    setCmdkLoaded(true)
    setCmdkOpen(true)
  }, [])

  // 窄屏收起的显示项：密度 / 语言 / 全屏 / 命令面板（桌面仍用独立触发器）
  const displayMenuItems = useMemo<MenuProps['items']>(
    () => [
      {
        key: 'search',
        icon: <SearchOutlined />,
        label: t('搜索'),
        onClick: openCommandPalette,
      },
      {
        key: 'density',
        icon: <ColumnHeightOutlined />,
        label: density === 'compact' ? t('切换为舒适密度') : t('切换为紧凑密度'),
        onClick: () => setDensity((d) => (d === 'compact' ? 'comfortable' : 'compact')),
      },
      {
        key: 'locale',
        icon: <GlobalOutlined />,
        label: locale === 'zh' ? 'English' : '中文',
        onClick: () => setLocale(locale === 'en' ? 'zh' : 'en'),
      },
      {
        key: 'fullscreen',
        icon: fullscreen ? <FullscreenExitOutlined /> : <FullscreenOutlined />,
        label: fullscreen ? t('退出全屏') : t('全屏'),
        onClick: toggleFullscreen,
      },
    ],
    [density, fullscreen, locale, openCommandPalette, setLocale, t, toggleFullscreen],
  )

  const userDisplayName = isSuperAdmin
    ? t('管理员')
    : userInfo?.nickname || userInfo?.username || ''
  const userEmailOrName = userInfo?.email || userInfo?.username || ''

  const userMenuItems = useMemo<MenuProps['items']>(
    () => [
      {
        key: 'userinfo',
        disabled: true,
        className: 'user-drop-info-item',
        style: { cursor: 'default', height: 'auto', lineHeight: 'inherit' },
        label: (
          <div className="user-drop-head">
            <div className="user-drop-name">{userDisplayName}</div>
            <div className="user-drop-meta">
              {userEmailOrName}
              {roleText ? ` · ${roleText}` : ''}
            </div>
          </div>
        ),
      },
      { type: 'divider' },
      {
        key: 'profile',
        icon: <UserOutlined />,
        label: t('个人中心'),
        onClick: () => navigate('/profile'),
      },
      {
        key: 'password',
        icon: <LockOutlined />,
        label: t('修改密码'),
        onClick: () => navigate('/profile'),
      },
      { type: 'divider' },
      {
        key: 'density',
        icon: <ColumnHeightOutlined />,
        label: density === 'compact' ? t('切换为舒适密度') : t('切换为紧凑密度'),
        onClick: () => setDensity((d) => (d === 'compact' ? 'comfortable' : 'compact')),
      },
      {
        key: 'fullscreen',
        icon: fullscreen ? <FullscreenExitOutlined /> : <FullscreenOutlined />,
        label: fullscreen ? t('退出全屏') : t('全屏'),
        onClick: toggleFullscreen,
      },
      {
        key: 'tabs-toggle',
        icon: <ColumnHeightOutlined />,
        label: showTabs ? t('隐藏多标签页栏') : t('显示多标签页栏'),
        onClick: () => setShowTabs((v) => !v),
      },
      { type: 'divider' },
      {
        key: 'logout',
        icon: <LogoutOutlined />,
        label: t('退出登录'),
        onClick: handleLogout,
        danger: true,
      },
    ],
    [density, fullscreen, handleLogout, navigate, roleText, showTabs, t, toggleFullscreen, userDisplayName, userEmailOrName],
  )

  const paletteActions = useMemo<PaletteAction[]>(
    () => [
      {
        id: 'toggle-theme',
        label: mode === 'dark' ? t('切换为亮色主题') : t('切换为深色主题'),
        keywords: 'theme dark light zhuti anse liangse',
        icon: mode === 'dark' ? <SunOutlined /> : <MoonOutlined />,
        run: () => toggleTheme(),
      },
      {
        id: 'toggle-locale',
        label: locale === 'zh' ? t('切换语言为 English') : t('切换语言为中文'),
        keywords: 'lang language english chinese yuyan zhongwen',
        icon: <GlobalOutlined />,
        run: () => setLocale(locale === 'zh' ? 'en' : 'zh'),
      },
      {
        id: 'toggle-tabs',
        label: showTabs ? t('隐藏顶部多标签页栏') : t('开启顶部多标签页栏'),
        keywords: 'tabs duobiaoqian',
        icon: <ColumnHeightOutlined />,
        run: () => setShowTabs((v) => !v),
      },
      {
        id: 'toggle-density',
        label: density === 'compact' ? t('表格切换为舒适密度') : t('表格切换为紧凑密度'),
        keywords: 'density compact midu jincou',
        icon: <ColumnHeightOutlined />,
        run: () => setDensity((d) => (d === 'compact' ? 'comfortable' : 'compact')),
      },
      {
        id: 'open-mobile',
        label: t('打开移动端随身控制台 (/m)'),
        keywords: 'mobile phone pwa yidongduan',
        icon: <HomeOutlined />,
        run: () => navigate('/m'),
      },
      {
        id: 'open-shortcuts',
        label: t('查看全局快捷键指南'),
        keywords: 'shortcut key kuaijiejian',
        icon: <SafetyOutlined />,
        run: () => setShortcutsOpen(true),
      },
    ],
    [density, locale, mode, navigate, setLocale, showTabs, t, toggleTheme],
  )

  const currentPath = location.pathname
  const isWorkspace = WORKSPACE_PATHS.has(currentPath)
  const breadcrumbTitle = pathBreadcrumbMap[currentPath] || ''

  useEffect(() => {
    const pageTitle = breadcrumbTitle ? t(breadcrumbTitle) : ''
    document.title = pageTitle ? `${pageTitle} · GopherForge` : 'GopherForge'
  }, [breadcrumbTitle, t])
  // 面包屑分组取最近一层分组（嵌套时如 社媒中心>公众号运营 取后者），与旧行为一致
  const groupMeta = useMemo(() => {
    const groupTrail = trailOf(currentPath)
    return groupTrail.length ? groupTrail[groupTrail.length - 1] : null
  }, [currentPath, trailOf])

  const breadcrumbItems = useMemo(
    () => [
      {
        title: (
          <button
            type="button"
            className="app-bc-link"
            onClick={() => navigate('/dashboard')}
            title={t('回到仪表盘')}
          >
            <HomeOutlined />
            <span>{t('首页')}</span>
          </button>
        ),
      },
      ...(groupMeta
        ? [
            {
              title: (
                <span className="app-bc-mid">
                  {groupMeta.icon}
                  <span>{t(groupMeta.label)}</span>
                </span>
              ),
            },
          ]
        : []),
      ...(breadcrumbTitle
        ? [
            {
              title: <span className="app-bc-current">{t(breadcrumbTitle)}</span>,
            },
          ]
        : []),
    ],
    [breadcrumbTitle, groupMeta, navigate, t],
  )

  if (!token) return null

  if (!userInfo) return <AccountBootstrap key={token} />

  // 路由级守卫：无权限直接进 403（userInfo 已就绪，permissions 一定已加载）
  const requiredPerm = ROUTE_PERMISSIONS[currentPath]
  if (requiredPerm && !hasPerm(requiredPerm)) {
    return <Navigate to="/403" replace />
  }

  return (
    <Layout className={`app-shell${isMobile ? ' is-mobile' : ''}${!collapsed && isMobile ? ' is-sider-open' : ''}`} hasSider>
      {isMobile && !collapsed && (
        <div
          className="app-sider-mask"
          aria-hidden
          onClick={() => setCollapsed(true)}
        />
      )}
      <AppSider
        collapsed={collapsed}
        isMobile={isMobile}
        mode={mode}
        currentPath={currentPath}
        menuDefs={menuDefs}
        trailOf={trailOf}
        hasPerm={hasPerm}
        ticketCounts={ticketCounts}
        onCollapse={setCollapsed}
        onBreakpoint={handleBreakpoint}
        onNavigate={handleMenuNavigate}
      />

      <Layout className="app-main">
        <Header className="app-header">
          <div className="app-header-leading">
            <button
              type="button"
              className="app-trigger"
              onClick={() => setCollapsed(!collapsed)}
              aria-label={collapsed ? t('展开导航菜单') : t('收起导航菜单')}
              aria-expanded={!collapsed}
              title={collapsed ? t('展开导航菜单') : t('收起导航菜单')}
            >
              {collapsed ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />}
            </button>
            <span className="app-header-divider app-header-divider--desktop" aria-hidden />
            <Breadcrumb
              className="app-breadcrumb"
              separator={<span className="app-bc-sep">/</span>}
              items={breadcrumbItems}
            />
            <span className="app-mobile-title">
              <span className="app-mobile-title-icon">{groupMeta?.icon || <HomeOutlined />}</span>
              <span className="app-mobile-title-text">{breadcrumbTitle ? t(breadcrumbTitle) : groupMeta?.label ? t(groupMeta.label) : 'GopherForge'}</span>
            </span>
          </div>

          <div className="app-header-actions">
            <TenantSwitcher />
            <button
              type="button"
              onClick={openCommandPalette}
              className="app-search-hint"
              aria-label={t('搜索')}
            >
              <span className="app-search-hint-lead">
                <SearchOutlined />
                <span className="app-search-hint-label">{t('搜索')}</span>
              </span>
              <kbd>{isMac ? '⌘K' : 'Ctrl K'}</kbd>
            </button>
            <span className="app-header-divider app-header-divider--desktop" aria-hidden />
            <div className="app-header-tools" role="toolbar" aria-label={t('显示与语言')}>
              <button
                type="button"
                className="app-trigger"
                aria-label={mode === 'dark' ? t('切换为白蓝亮色') : t('切换为深空暗色')}
                title={mode === 'dark' ? t('切换为白蓝亮色') : t('切换为深空暗色')}
                onClick={(event) => {
                  if (event.clientX || event.clientY) {
                    toggleTheme({ x: event.clientX, y: event.clientY })
                    return
                  }
                  const rect = event.currentTarget.getBoundingClientRect()
                  toggleTheme({ x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 })
                }}
              >
                {mode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
              </button>
              <button
                type="button"
                className="app-trigger app-lang-trigger"
                aria-label={t('切换语言')}
                title={t('切换语言')}
                onClick={() => setLocale(locale === 'en' ? 'zh' : 'en')}
              >
                <GlobalOutlined />
                <span>{locale === 'zh' ? 'EN' : '中文'}</span>
              </button>
              <Dropdown placement="bottomRight" trigger={['click']} menu={{ items: displayMenuItems }}>
                <span className="app-display-more">
                  <button
                    type="button"
                    className="app-trigger"
                    title={t('显示与语言')}
                    aria-label={t('显示与语言')}
                  >
                    <MoreOutlined />
                  </button>
                </span>
              </Dropdown>
              {workspaceUnlocked && <TicketMineBadge />}
              {workspaceUnlocked && <NotificationBell />}
            </div>
            <span className="app-header-divider app-header-divider--desktop" aria-hidden />
            <Dropdown
              placement="bottomRight"
              trigger={['click']}
              open={userMenuOpen}
              onOpenChange={setUserMenuOpen}
              rootClassName="user-drop-popup"
              menu={{ items: userMenuItems, className: 'user-drop-menu' }}
            >
              <button
                type="button"
                className={`app-user${userMenuOpen ? ' is-open' : ''}`}
                aria-label={userDisplayName}
                aria-expanded={userMenuOpen}
              >
                <Avatar
                  size={26}
                  src={userInfo.avatar || undefined}
                  icon={USER_AVATAR_ICON}
                  style={{ background: 'linear-gradient(135deg, #38bdf8, #2563eb)', flexShrink: 0 }}
                />
                <span className="app-user-name">{userDisplayName}</span>
                <DownOutlined className="app-user-chevron" />
              </button>
            </Dropdown>
          </div>
        </Header>

        <div className="app-content-glow" data-glass-skip="" />
        <ActingTenantBanner />
        {workspaceUnlocked && <Suspense fallback={null}><CcCallNotifier /></Suspense>}
        {workspaceUnlocked && <Suspense fallback={null}><GlobalWebPhoneBar /></Suspense>}
        {showTabs && !isMobile && <RouteTabsBar titleOf={resolveRouteTitle} />}
        <Content
          className={isWorkspace ? 'app-content app-content--workspace' : 'app-content'}
          style={{ position: 'relative', zIndex: 1 }}
        >
          {loading ? (
            <div style={{ display: 'flex', justifyContent: 'center', paddingTop: 100 }}>
              <Spin size="large" />
            </div>
          ) : workspaceUnlocked ? (
            <div className="page-fade-in">
              <ErrorBoundary resetKey={currentPath}>
                <Outlet />
              </ErrorBoundary>
            </div>
          ) : null}
        </Content>
      </Layout>

      {userInfo.must_change_password && (
        <Suspense fallback={null}>
          <RequiredPasswordChange />
        </Suspense>
      )}

      {cmdkLoaded && (
        <Suspense fallback={null}>
          <CommandPalette
            open={cmdkOpen}
            onOpenChange={setCmdkOpen}
            items={paletteItems}
            actions={paletteActions}
          />
        </Suspense>
      )}

      {/* 全局快捷键指南弹窗 */}
      <Modal
        title={t('全局快捷键指南')}
        open={shortcutsOpen}
        onCancel={() => setShortcutsOpen(false)}
        footer={null}
        width={420}
        destroyOnHidden
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: 14, marginTop: 16 }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <span style={{ fontSize: 13.5 }}>{t('全局命令与快速搜索')}</span>
            <kbd className="app-kbd">{isMac ? '⌘ K' : 'Ctrl + K'}</kbd>
          </div>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <span style={{ fontSize: 13.5 }}>{t('打开快捷键指南')}</span>
            <kbd className="app-kbd">?</kbd>
          </div>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <span style={{ fontSize: 13.5 }}>{t('关闭弹窗 / 下拉浮层')}</span>
            <kbd className="app-kbd">Esc</kbd>
          </div>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
            <span style={{ fontSize: 13.5 }}>{t('切换全屏模式')}</span>
            <kbd className="app-kbd">F11</kbd>
          </div>
        </div>
      </Modal>

      <BackTopButton disabled={isWorkspace} label={t('回到顶部')} />
    </Layout>
  )
}
