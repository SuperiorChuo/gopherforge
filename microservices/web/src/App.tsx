import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Provider } from 'react-redux'
import { BrowserRouter, useLocation, useRoutes } from 'react-router-dom'
import { ConfigProvider, App as AntApp, theme as antdTheme, type ThemeConfig } from 'antd'
import { StyleProvider } from '@ant-design/cssinjs'
import zhCN from 'antd/locale/zh_CN'
import dayjs from 'dayjs'
import { store } from '@/store'
import routes from '@/router'
import ErrorBoundary from '@/components/common/ErrorBoundary'
import FeedbackBridge from '@/utils/feedback'
import GlassEmpty from '@/components/common/GlassEmpty'
import { ThemeContext, THEME_STORAGE_KEY, type ThemeMode } from '@/theme/ThemeContext'
import { createPersistentStyleCache } from '@/theme/persistentStyleCache'
import { LocaleContext, LOCALE_STORAGE_KEY, type Locale } from '@/i18n/LocaleContext'
import i18n, { ensureEnShardsForPath, loadEnDictionary, setTargetLocale } from '@/i18n/init'
import { isMobileAppPath, MOBILE_LOGIN } from '@/utils/mobile-path'
import 'dayjs/locale/zh-cn'

function AppRoutes({ locale }: { locale: Locale }) {
  const { pathname } = useLocation()
  useEffect(() => {
    if (locale === 'en') {
      void ensureEnShardsForPath(pathname)
    }
  }, [locale, pathname])
  return useRoutes(routes)
}

function OfflineBanner() {
  const { pathname } = useLocation()
  const [isOnline, setIsOnline] = useState(() => (typeof navigator !== 'undefined' ? navigator.onLine : true))

  useEffect(() => {
    const handleOnline = () => setIsOnline(true)
    const handleOffline = () => setIsOnline(false)

    window.addEventListener('online', handleOnline)
    window.addEventListener('offline', handleOffline)
    return () => {
      window.removeEventListener('online', handleOnline)
      window.removeEventListener('offline', handleOffline)
    }
  }, [])

  // 移动端 /m 壳内已自带内联离线提示，避免与桌面固定条双渲染重叠；/m/login 不在 MobileLayout 内仍保留提示。
  if (isOnline || (isMobileAppPath(pathname) && pathname !== MOBILE_LOGIN)) return null

  return (
    <div
      role="alert"
      style={{
        position: 'fixed',
        top: 0,
        left: 0,
        right: 0,
        zIndex: 99999,
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        padding: '6px 16px',
        fontSize: 13,
        fontWeight: 500,
        color: 'var(--c-error)',
        background: 'rgba(239, 68, 68, 0.18)',
        WebkitBackdropFilter: 'blur(16px)',
        backdropFilter: 'blur(16px)',
        borderBottom: '1px solid rgba(239, 68, 68, 0.3)',
        boxShadow: '0 4px 20px rgba(0, 0, 0, 0.25)',
        transition: 'all 0.3s ease',
      }}
    >
      <span style={{ display: 'inline-block', width: 8, height: 8, borderRadius: '50%', background: '#ef4444', marginRight: 8 }} />
      {i18n.t('当前网络连接已断开，部分功能可能受限')}
    </div>
  )
}

// 深空暗色（默认）
// cssVar + 同一 key：两个主题共享变量作用域，减少 Ant Design 样式重复生成。
const darkTheme: ThemeConfig = {
  cssVar: { key: 'gak' },
  hashed: false,
  algorithm: antdTheme.darkAlgorithm,
  token: {
    colorPrimary: '#6366f1',
    colorInfo: '#6366f1',
    colorLink: '#818cf8',
    colorLinkHover: '#a5b4fc',
    colorLinkActive: '#c7d2fe',
    colorSuccess: '#34d399',
    colorWarning: '#fbbf24',
    colorError: '#f87171',
    borderRadius: 8,
    fontSize: 14,
    // 深空底色体系：页面底 < 容器 < 悬浮层，层级靠亮度区分（卡片采用高不透明表面，免全页 backdrop-filter 读回）
    colorBgLayout: '#0a0b14',
    colorBgContainer: 'rgba(17, 19, 34, 0.92)',
    // 悬浮层保留适度半透明，仅在 Modal/Drawer/Popover 等小面积浮层启用 backdrop-filter
    colorBgElevated: 'rgba(24, 26, 46, 0.9)',
    colorBorder: 'rgba(148, 163, 184, 0.22)',
    colorBorderSecondary: 'rgba(148, 163, 184, 0.12)',
    colorText: 'rgba(226, 232, 240, 0.88)',
    colorTextSecondary: 'rgba(148, 163, 184, 0.85)',
    colorTextTertiary: 'rgba(148, 163, 184, 0.82)',
    colorTextQuaternary: 'rgba(148, 163, 184, 0.4)',
    boxShadowSecondary: '0 10px 34px rgba(0, 0, 0, 0.45)',
  },
  components: {
    Card: {
      borderRadiusLG: 14,
      paddingLG: 20,
      colorBgContainer: 'rgba(17, 19, 34, 0.92)',
      colorBorderSecondary: 'rgba(148, 163, 184, 0.14)',
    },
    Layout: {
      headerBg: 'transparent',
      bodyBg: '#0a0b14',
      siderBg: 'transparent',
    },
    Menu: {
      darkItemBg: 'transparent',
      darkSubMenuItemBg: 'transparent',
      darkItemSelectedBg: 'rgba(99, 102, 241, 0.85)',
      darkItemHoverBg: 'rgba(255, 255, 255, 0.07)',
      itemBorderRadius: 8,
      itemMarginInline: 8,
    },
    Table: {
      headerBg: 'rgba(255, 255, 255, 0.03)',
      headerColor: 'rgba(226, 232, 240, 0.95)',
      rowHoverBg: 'rgba(99, 102, 241, 0.07)',
      borderColor: 'rgba(148, 163, 184, 0.1)',
      colorBgContainer: 'transparent',
    },
    Modal: {
      contentBg: 'rgba(21, 23, 41, 0.82)',
      headerBg: 'transparent',
    },
    Button: {
      controlHeight: 34,
      primaryShadow: '0 4px 14px rgba(99, 102, 241, 0.35)',
    },
    Tooltip: {
      colorBgSpotlight: 'rgba(30, 33, 56, 0.9)',
    },
    Tabs: {
      itemSelectedColor: '#a5b4fc',
      itemHoverColor: '#c7d2fe',
      itemActiveColor: '#a5b4fc',
      inkBarColor: '#818cf8',
    },
  },
}

// 白蓝液态玻璃（亮色）
const lightTheme: ThemeConfig = {
  cssVar: { key: 'gak' },
  hashed: false,
  algorithm: antdTheme.defaultAlgorithm,
  token: {
    colorPrimary: '#2563eb',
    colorInfo: '#2563eb',
    colorSuccess: '#047857',
    colorWarning: '#b45309',
    colorError: '#dc2626',
    borderRadius: 8,
    fontSize: 14,
    colorBgLayout: '#edf3fb',
    // 亮色 Level-1 卡片高不透明表面：干净细描边，免除巨型卡片 backdrop-filter 引发的 GPU 显存驱逐
    colorBgContainer: 'rgba(255, 255, 255, 0.94)',
    colorBgElevated: '#ffffff',
    colorBorder: 'rgba(15, 23, 42, 0.15)',
    colorBorderSecondary: 'rgba(15, 23, 42, 0.06)',
    colorText: 'rgba(15, 23, 42, 0.88)',
    colorTextSecondary: '#334155',
    colorTextTertiary: '#475569',
    colorTextQuaternary: 'rgba(148, 163, 184, 0.6)',
    boxShadowSecondary: '0 10px 34px rgba(37, 99, 235, 0.1)',
  },
  components: {
    Card: {
      borderRadiusLG: 14,
      paddingLG: 20,
      colorBgContainer: 'rgba(255, 255, 255, 0.94)',
      colorBorderSecondary: 'rgba(15, 23, 42, 0.08)',
    },
    Layout: {
      headerBg: 'transparent',
      bodyBg: '#edf3fb',
      siderBg: 'transparent',
    },
    Menu: {
      itemBg: 'transparent',
      subMenuItemBg: 'transparent',
      itemSelectedBg: 'rgba(37, 99, 235, 0.1)',
      itemSelectedColor: '#2563eb',
      itemHoverBg: 'rgba(37, 99, 235, 0.06)',
      itemBorderRadius: 8,
      itemMarginInline: 8,
    },
    Table: {
      headerBg: 'rgba(37, 99, 235, 0.04)',
      headerColor: '#475569',
      rowHoverBg: 'rgba(37, 99, 235, 0.045)',
      borderColor: 'rgba(15, 23, 42, 0.06)',
      colorBgContainer: 'transparent',
    },
    Button: {
      controlHeight: 34,
      primaryShadow: '0 4px 14px rgba(37, 99, 235, 0.3)',
    },
  },
}

type ThemeViewTransition = {
  ready: Promise<void>
  finished: Promise<void>
  skipTransition: () => void
}

type ThemeViewTransitionDocument = Document & {
  startViewTransition?: (update: () => void) => ThemeViewTransition
}

const persistentStyle = createPersistentStyleCache()

export default function App() {
  const [mode, setMode] = useState<ThemeMode>(() =>
    localStorage.getItem(THEME_STORAGE_KEY) === 'light' ? 'light' : 'dark',
  )

  useEffect(() => {
    document.documentElement.dataset.theme = mode
    localStorage.setItem(THEME_STORAGE_KEY, mode)
  }, [mode])

  const [locale, setLocale] = useState<Locale>(() =>
    localStorage.getItem(LOCALE_STORAGE_KEY) === 'en' ? 'en' : 'zh',
  )
  const [enAntdLocale, setEnAntdLocale] = useState<typeof zhCN | null>(null)

  useEffect(() => {
    let cancelled = false
    localStorage.setItem(LOCALE_STORAGE_KEY, locale)
    document.documentElement.lang = locale === 'en' ? 'en' : 'zh-CN'
    setTargetLocale(locale)
    if (locale === 'en') {
      // en 核心 + 当前路由域分片与 AntD en_US 语言包按需并行加载：中文首屏零英文语言包体积开销。
      Promise.all([
        loadEnDictionary(window.location.pathname),
        import('antd/locale/en_US').then((m) => m.default).catch(() => null),
      ])
        .then(([, antdEn]) => {
          if (cancelled) return
          if (antdEn) setEnAntdLocale(antdEn)
          void i18n.changeLanguage('en')
          dayjs.locale('en')
        })
        .catch(() => {
          if (cancelled) return
          void i18n.changeLanguage('en')
          dayjs.locale('en')
        })
    } else {
      void i18n.changeLanguage(locale)
      dayjs.locale('zh-cn')
    }
    return () => {
      cancelled = true
    }
  }, [locale])

  const activeThemeTransition = useRef<ThemeViewTransition | null>(null)
  const targetThemeMode = useRef(mode)

  const toggle = useCallback((point?: { x: number; y: number }) => {
    const next: ThemeMode = targetThemeMode.current === 'light' ? 'dark' : 'light'
    targetThemeMode.current = next

    const root = document.documentElement
    const apply = () => {
      persistentStyle.flushCssVars()
      setMode(next)
      root.dataset.theme = next
      const themeMeta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')
      if (themeMeta) {
        themeMeta.setAttribute('content', next === 'light' ? '#edf3fb' : '#0a0b14')
      }
    }
    const cleanup = () => {
      root.style.removeProperty('--theme-reveal-x')
      root.style.removeProperty('--theme-reveal-y')
      root.style.removeProperty('--theme-reveal-max-radius')
      root.style.removeProperty('view-transition-name')
    }
    const doc = document as ThemeViewTransitionDocument
    const active = activeThemeTransition.current

    if (active) {
      activeThemeTransition.current = null
      active.skipTransition()
      cleanup()
      apply()
      return
    }

    if (!doc.startViewTransition || window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      apply()
      return
    }

    const x = point?.x ?? window.innerWidth / 2
    const y = point?.y ?? 60
    const radius = Math.hypot(
      Math.max(x, window.innerWidth - x),
      Math.max(y, window.innerHeight - y),
    )
    root.style.setProperty('--theme-reveal-x', `${x}px`)
    root.style.setProperty('--theme-reveal-y', `${y}px`)
    root.style.setProperty('--theme-reveal-max-radius', `${radius}px`)
    root.style.viewTransitionName = 'theme-old'

    let transition: ThemeViewTransition
    try {
      transition = doc.startViewTransition(() => {
        root.style.viewTransitionName = 'none'
        apply()
      })
    } catch {
      cleanup()
      apply()
      return
    }

    activeThemeTransition.current = transition
    void transition.finished.then(
      () => {
        if (activeThemeTransition.current === transition) activeThemeTransition.current = null
        cleanup()
      },
      () => {
        if (activeThemeTransition.current === transition) activeThemeTransition.current = null
        cleanup()
      },
    )
  }, [])

  const themeCtxValue = useMemo(() => ({ mode, toggle }), [mode, toggle])
  const localeCtxValue = useMemo(() => ({ locale, setLocale }), [locale, setLocale])
  const renderEmpty = useCallback(() => <GlassEmpty />, [])

  return (
    <Provider store={store}>
      <ThemeContext.Provider value={themeCtxValue}>
        <LocaleContext.Provider value={localeCtxValue}>
          <StyleProvider cache={persistentStyle.cache}>
            <ConfigProvider
              locale={locale === 'en' && enAntdLocale ? enAntdLocale : zhCN}
              theme={mode === 'dark' ? darkTheme : lightTheme}
              renderEmpty={renderEmpty}
            >
              <AntApp>
                <FeedbackBridge />
                <BrowserRouter basename={import.meta.env.BASE_URL.replace(/\/$/, '')}>
                  <OfflineBanner />
                  <ErrorBoundary>
                    <AppRoutes locale={locale} />
                  </ErrorBoundary>
                </BrowserRouter>
                {import.meta.env.VITE_DEMO === '1' && (
                  <div
                    style={{
                      position: 'fixed', bottom: 16, left: 16, zIndex: 9999, pointerEvents: 'none',
                      padding: '6px 14px', borderRadius: 999, fontSize: 12, color: '#fff',
                      background: 'rgba(37,99,235,.88)', boxShadow: '0 4px 16px rgba(37,99,235,.35)',
                    }}
                  >
                    {i18n.t('演示模式 · 纯前端假数据 · 任意账号可登录')}
                  </div>
                )}
              </AntApp>
            </ConfigProvider>
          </StyleProvider>
        </LocaleContext.Provider>
      </ThemeContext.Provider>
    </Provider>
  )
}
