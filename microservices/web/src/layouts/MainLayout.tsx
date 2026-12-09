import { useCallback, useEffect, useMemo, useState, lazy, Suspense } from 'react'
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
import { fetchCurrentUser, logout } from '@/store/slices/authSlice'
import { getToken } from '@/utils/request'
import { usePermission } from '@/hooks/usePermission'
import { ROUTE_PERMISSIONS } from '@/router/route-permissions'
import RequiredPasswordChange from '@/components/auth/RequiredPasswordChange'
import NotificationBell from '@/components/common/NotificationBell'
import TicketMineBadge from '@/components/ticket/TicketMineBadge'
import { subscribeTicketMineCounts, type TicketMineCounts } from '@/components/ticket/ticketMeta'
const CcCallNotifier = lazy(() => import('@/components/cc/CcCallNotifier'))
import ErrorBoundary from '@/components/common/ErrorBoundary'
import CommandPalette from '@/components/common/CommandPalette'
import { useThemeMode } from '@/theme/ThemeContext'
import { useLocale } from '@/i18n/LocaleContext'
import { useTranslation } from 'react-i18next'
import {
  GlassButton,
  followGlass,
} from '@/components/liquid-glass'
import { MENU_DEFS, GROUP_META, pathBreadcrumbMap, type MenuDef } from './menu-defs'
import { apiMenusToDefs, buildMenuItems, buildPaletteItems } from './menu-build'

const { Header, Sider, Content } = Layout

// 顶栏液态玻璃胶囊统一配色（tinted 材质：零 drawDom 滚动开销，同时保留 WebGL2 倒角与弹簧反馈；
// 显式实色底 + 1px 实线描边满足 glass-layer 采样契约，且不带 background-image 渐变）
const HEADER_GLASS_PILL =
  'bg-white/85 text-slate-800 border border-slate-900/10 dark:bg-[#1a1f36]/88 dark:text-slate-100 dark:border-slate-400/20'

// 提升到模块级避免每次 MainLayout 重渲染产生新元素引用触发 GlassSwap sameLook 失配闪白
const USER_AVATAR_ICON = <UserOutlined />

// 全高工作区路由：占满顶栏以下视口高度，避免外层窗口与内部面板出现双滚动条
const WORKSPACE_PATHS = new Set([
  '/im/desk',
  '/ai/assistant',
  '/crm/pipeline',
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

export default function MainLayout() {
  const dispatch = useAppDispatch()
  const navigate = useNavigate()
  const location = useLocation()
  // 分字段订阅：整片订阅下任一 auth action 都换 slice 引用，会让菜单树与
  // 命令面板（都依赖 hasPerm/menus）无谓全量重建
  const userInfo = useAppSelector((s) => s.auth.userInfo)
  const loading = useAppSelector((s) => s.auth.loading)
  const permissions = useAppSelector((s) => s.auth.permissions)
  const menus = useAppSelector((s) => s.auth.menus)
  const { hasPerm, isSuperAdmin } = usePermission()
  const { mode, toggle: toggleTheme } = useThemeMode()
  const { locale, setLocale } = useLocale()
  const { t } = useTranslation()
  const token = getToken()
  // super_admin 可不依赖 permissions 列表；普通用户需要 permissions 才渲染侧栏
  const authReady = !!userInfo && (isSuperAdmin || permissions.length > 0 || !Object.keys(ROUTE_PERMISSIONS).length)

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
  const [menuFilter, setMenuFilter] = useState('')
  useEffect(
    () =>
      subscribeTicketMineCounts((next) => {
        setTicketCounts((prev) =>
          prev.mineOpen === next.mineOpen && prev.mineOverdue === next.mineOverdue ? prev : next,
        )
      }),
    [],
  )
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
  // 依赖里同时有 locale（state）与 i18n.language（异步切换后的实际语言）：locale 触发即改，
  // i18n.language 保证 changeLanguage 异步完成后重跑——否则切换瞬间菜单用旧语言构建后不再刷新
  const menuItems = useMemo(
    () => buildMenuItems(visibleMenuDefs, hasPerm, ticketCounts),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [visibleMenuDefs, hasPerm, ticketCounts, t],
  )
  const paletteItems = useMemo(
    () => buildPaletteItems(menuDefs, hasPerm),
    // buildPaletteItems 内部读全局 i18n.t（lint 静态看不到引用）；依赖 t 是刻意的：
    // 语言切换后命令面板标签需要重建。与上方 menuItems 同一模式。
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [menuDefs, hasPerm, t],
  )
  const isMac = typeof navigator !== 'undefined' && /Mac/i.test(navigator.platform)

  const [collapsed, setCollapsed] = useState(false)
  const [isMobile, setIsMobile] = useState(false)
  const [fullscreen, setFullscreen] = useState(false)
  const [showBackTop, setShowBackTop] = useState(false)
  const [userMenuOpen, setUserMenuOpen] = useState(false)
  // 表格密度:comfortable(默认)/compact,写在 html[data-density] 上由 CSS 消费
  const [density, setDensity] = useState<'comfortable' | 'compact'>(
    () => (localStorage.getItem('app_density') === 'compact' ? 'compact' : 'comfortable'),
  )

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

  // 侧栏折叠/展开或视口断点切换会引发 .app-main 宽度 CSS 过渡，通知内部液态玻璃逐帧重测
  useEffect(() => {
    const mainEl = document.querySelector('.app-main')
    if (mainEl) followGlass(mainEl)
  }, [collapsed, isMobile])
  const [shortcutsOpen, setShortcutsOpen] = useState(false)
  const pathname = location.pathname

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

  // 长页滚动后浮出"回到顶部"玻璃钮
  useEffect(() => {
    const onScroll = () => setShowBackTop(window.scrollY > 480)
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => window.removeEventListener('scroll', onScroll)
  }, [])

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
  const [openKeys, setOpenKeys] = useState<string[]>(() => trailOf(pathname).map((d) => d.key))

  // 手风琴单组展开：展开新的顶级分组时收起其它顶级分组，避免 15 组菜单越滚越长
  const handleOpenChange = (nextOpenKeys: string[]) => {
    const latestOpenKey = nextOpenKeys.find((k) => !openKeys.includes(k))
    if (latestOpenKey && rootSubmenuKeys.includes(latestOpenKey)) {
      setOpenKeys([latestOpenKey])
    } else {
      setOpenKeys(nextOpenKeys)
    }
  }

  // 直达子路由（面包屑/外部跳转）或菜单树就绪时展开当前所属分组链并收起旧分组
  useEffect(() => {
    const keys = trailOf(pathname).map((d) => d.key)
    if (keys.length) {
      setOpenKeys(keys)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pathname, menuTrails])

  useEffect(() => {
    if (!token) {
      // 带上来源路径，登录后回跳（授权页等深链依赖此行为）；根路径不带以免冗余
      const from = window.location.pathname + window.location.search
      const target = from && from !== '/' ? `/login?redirect=${encodeURIComponent(from)}` : '/login'
      navigate(target, { replace: true })
      return
    }
    // 有 token 但用户/权限未就绪时拉取；避免 login 只写了 userInfo、permissions 仍为空
    if (!authReady) {
      dispatch(fetchCurrentUser())
    }
  }, [token, authReady, dispatch, navigate])

  const handleLogout = useCallback(async () => {
    await dispatch(logout())
    navigate('/login', { replace: true })
  }, [dispatch, navigate])

  const roleText = useMemo(
    () =>
      userInfo?.roles && userInfo.roles.length > 0
        ? userInfo.roles.map((r) => r.name).join(' · ')
        : '',
    [userInfo?.roles],
  )

  const openCommandPalette = useCallback(() => {
    window.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'k', metaKey: isMac, ctrlKey: !isMac }),
    )
  }, [isMac])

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
      { type: 'divider' },
      {
        key: 'logout',
        icon: <LogoutOutlined />,
        label: t('退出登录'),
        onClick: handleLogout,
        danger: true,
      },
    ],
    [density, fullscreen, handleLogout, navigate, roleText, t, toggleFullscreen, userDisplayName, userEmailOrName],
  )

  const currentPath = location.pathname
  const isWorkspace = WORKSPACE_PATHS.has(currentPath)
  const breadcrumbTitle = pathBreadcrumbMap[currentPath] || ''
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

  if (!userInfo) {
    return (
      <div style={{ display: 'flex', justifyContent: 'center', alignItems: 'center', height: '100vh' }}>
        <Spin size="large" />
      </div>
    )
  }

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
      <Sider
        collapsible
        collapsed={collapsed}
        onCollapse={setCollapsed}
        trigger={null}
        width={224}
        collapsedWidth={isMobile ? 0 : 80}
        breakpoint="lg"
        onBreakpoint={(broken) => {
          setIsMobile(broken)
          setCollapsed(broken)
        }}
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
              selectedKeys={[currentPath]}
              {...(collapsed
                ? {}
                : isFilteringMenu
                  ? { openKeys: filteredOpenKeys }
                  : { openKeys, onOpenChange: handleOpenChange })}
              items={menuItems}
              onClick={({ key }) => {
                navigate(key)
                if (menuFilter) setMenuFilter('')
                if (isMobile) setCollapsed(true)
              }}
              style={{ borderRight: 0, background: 'transparent' }}
            />
          )}
        </div>
      </Sider>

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
              <TicketMineBadge />
              <NotificationBell />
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
        <Suspense fallback={null}><CcCallNotifier /></Suspense>
        <Content
          className={isWorkspace ? 'app-content app-content--workspace' : 'app-content'}
          style={{ position: 'relative', zIndex: 1 }}
        >
          {loading ? (
            <div style={{ display: 'flex', justifyContent: 'center', paddingTop: 100 }}>
              <Spin size="large" />
            </div>
          ) : (
            <div className="page-fade-in" key={currentPath}>
              <ErrorBoundary>
                <Outlet />
              </ErrorBoundary>
            </div>
          )}
        </Content>
      </Layout>

      {userInfo.must_change_password && <RequiredPasswordChange />}

      <CommandPalette items={paletteItems} />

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

      {showBackTop && !isWorkspace && (
        <GlassButton
          size="md"
          material="tinted"
          className={`back-top-btn !fixed right-7 bottom-8 z-[80] w-10 !px-0 ${HEADER_GLASS_PILL}`}
          aria-label={t('回到顶部')}
          onClick={() => window.scrollTo({ top: 0, behavior: 'smooth' })}
        >
          <VerticalAlignTopOutlined />
        </GlassButton>
      )}
    </Layout>
  )
}
