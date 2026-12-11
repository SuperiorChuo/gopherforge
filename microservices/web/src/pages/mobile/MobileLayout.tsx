import { useCallback, useEffect, useState } from 'react'
import { Outlet, useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Space, Spin } from 'antd'
import {
  AppstoreOutlined,
  CloudDownloadOutlined,
  HomeOutlined,
  LeftOutlined,
  LogoutOutlined,
  MailOutlined,
  MoonOutlined,
  SunOutlined,
  UserOutlined,
  WifiOutlined,
} from '@ant-design/icons'
import RequiredPasswordChange from '@/components/auth/RequiredPasswordChange'
import {
  GlassButton,
  GlassButtonGroup,
  GlassButtonGroupItem,
  GlassButtonGroupSeparator,
  GlassLens,
} from '@/components/liquid-glass'
import { useAppDispatch, useAppSelector } from '@/hooks/store'
import { useThemeMode } from '@/theme/ThemeContext'
import { fetchCurrentUser, logout } from '@/store/slices/authSlice'
import { getToken } from '@/utils/request'
import { MOBILE_BASE, mobileLoginPath } from '@/utils/mobile-path'
import { MOBILE_GLASS_SECONDARY, mobileBackPath, mobileTitleKey } from './nav'
import { attachNativeAppListeners, isNativeApp, syncNativeStatusBar } from './native'
import { resolveMobileDeepLink } from './deeplink'
import {
  canPromptInstall,
  isStandaloneDisplay,
  listenForInstallPrompt,
  promptInstall,
  registerMobileServiceWorker,
} from './pwa'
import './mobile.css'

export default function MobileLayout() {
  const dispatch = useAppDispatch()
  const navigate = useNavigate()
  const location = useLocation()
  const { t } = useTranslation()
  const { mode, toggle } = useThemeMode()
  const userInfo = useAppSelector((s) => s.auth.userInfo)
  const token = getToken()
  // 移动壳不拦无权限用户：首页卡片按权限自行降级，有 userInfo 即可渲染。
  const authReady = !!userInfo
  const [bootError, setBootError] = useState<string | null>(null)
  const [booting, setBooting] = useState(false)
  const [offline, setOffline] = useState(() => (typeof navigator !== 'undefined' ? !navigator.onLine : false))
  const [installReady, setInstallReady] = useState(() => canPromptInstall())
  const [installDismissed, setInstallDismissed] = useState(() => {
    try {
      return sessionStorage.getItem('gak_pwa_dismissed') === '1'
    } catch {
      return false
    }
  })

  useEffect(() => {
    const onOffline = () => setOffline(true)
    const onOnline = () => setOffline(false)
    const onPwaReady = () => setInstallReady(true)
    const onPwaInstalled = () => setInstallReady(false)
    window.addEventListener('offline', onOffline)
    window.addEventListener('online', onOnline)
    window.addEventListener('gak-pwa-ready', onPwaReady)
    window.addEventListener('gak-pwa-installed', onPwaInstalled)
    return () => {
      window.removeEventListener('offline', onOffline)
      window.removeEventListener('online', onOnline)
      window.removeEventListener('gak-pwa-ready', onPwaReady)
      window.removeEventListener('gak-pwa-installed', onPwaInstalled)
    }
  }, [])

  useEffect(() => {
    if (isNativeApp()) {
      document.documentElement.dataset.nativeApp = '1'
      return
    }
    listenForInstallPrompt()
    registerMobileServiceWorker()
  }, [])

  // 同步原生壳状态栏亮暗色
  useEffect(() => {
    void syncNativeStatusBar(mode)
  }, [mode])

  // 绑定 Capacitor Android 物理返回键与原生 Deep Link 跳转
  useEffect(() => {
    return attachNativeAppListeners({
      onBackButton: () => {
        const back = mobileBackPath(location.pathname)
        if (back) navigate(back)
        else if (window.history.length > 1) navigate(-1)
      },
      onDeepLink: (url) => {
        try {
          const parsed = new URL(url)
          navigate(resolveMobileDeepLink(parsed.pathname + parsed.search))
        } catch {
          navigate(resolveMobileDeepLink(url))
        }
      },
    })
  }, [location.pathname, navigate])

  const loadCurrentUser = useCallback(() => {
    setBooting(true)
    setBootError(null)
    void dispatch(fetchCurrentUser())
      .unwrap()
      .catch(() => setBootError(t('加载账号失败')))
      .finally(() => setBooting(false))
  }, [dispatch, t])

  useEffect(() => {
    if (!token) {
      navigate(mobileLoginPath(location.pathname + location.search), { replace: true })
      return
    }
    if (authReady) return
    let active = true
    void Promise.resolve().then(() => {
      if (active) loadCurrentUser()
    })
    return () => {
      active = false
    }
  }, [token, authReady, navigate, location.pathname, location.search, loadCurrentUser])

  const path = location.pathname

  if (!token) return null

  if (!userInfo) {
    return (
      <div className="m-app-loading">
        <div className="m-app-glow" aria-hidden="true" data-glass-skip="" />
        {bootError ? (
          <div className="m-force-card">
            <h2>{t('加载账号失败')}</h2>
            <p>{t('请检查网络后重试')}</p>
            <GlassButton
              size="md"
              material="tinted"
              className="w-full bg-blue-600 text-white dark:bg-indigo-600"
              disabled={booting}
              onClick={loadCurrentUser}
            >
              {booting ? t('加载中…') : t('重试')}
            </GlassButton>
          </div>
        ) : (
          <Spin size="large" />
        )}
      </div>
    )
  }

  const handleLogout = async () => {
    await dispatch(logout())
    navigate(mobileLoginPath(MOBILE_BASE), { replace: true })
  }

  if (userInfo.must_change_password) return <RequiredPasswordChange mobile />

  const title = t(mobileTitleKey(path))
  const backTo = mobileBackPath(path)
  const tabs = [
    { key: 'home', to: '/m', label: t('态势'), icon: <HomeOutlined />, active: path === '/m' },
    { key: 'workbench', to: '/m/workbench', label: t('工作台'), icon: <AppstoreOutlined />, active: path.startsWith('/m/workbench') || path.startsWith('/m/tasks') || path.startsWith('/m/tickets') || path.startsWith('/m/bpm') || path.startsWith('/m/ops') || path.startsWith('/m/security') || path.startsWith('/m/directory') || path.startsWith('/m/catalog') || path.startsWith('/m/notices') },
    { key: 'inbox', to: '/m/inbox', label: t('消息'), icon: <MailOutlined />, active: path.startsWith('/m/inbox') },
    { key: 'me', to: '/m/me', label: t('我的'), icon: <UserOutlined />, active: path.startsWith('/m/me') },
  ] as const
  const activeTab = tabs.find((tab) => tab.active)?.key ?? 'home'

  return (
    <div className="m-app">
      <div className="m-app-glow" aria-hidden="true" data-glass-skip="" />
      <header className="m-topbar">
        <div className="m-topbar-left">
          {backTo ? (
            <GlassButton
              size="sm"
              material="tinted"
              aria-label={t('返回')}
              className={`!h-10 !w-10 !px-0 shrink-0 ${MOBILE_GLASS_SECONDARY}`}
              onClick={() => navigate(backTo)}
            >
              <LeftOutlined />
            </GlassButton>
          ) : null}
          <div className="m-brand">
            <p className="m-brand-kicker">GopherForge</p>
            <h1 className="m-brand-title">{title}</h1>
          </div>
        </div>
        <div className="m-topbar-actions">
          <GlassButtonGroup
            size="sm"
            material="tinted"
            aria-label={t('显示与操作')}
            className={MOBILE_GLASS_SECONDARY}
          >
            <GlassButtonGroupItem
              aria-label={mode === 'dark' ? t('切换亮色') : t('切换深色')}
              onClick={(e) => toggle({ x: e.clientX, y: e.clientY })}
            >
              {mode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
            </GlassButtonGroupItem>
            <GlassButtonGroupSeparator />
            <GlassButtonGroupItem
              className="gap-1.5"
              onClick={() => void handleLogout()}
            >
              <LogoutOutlined />
              <span>{t('退出')}</span>
            </GlassButtonGroupItem>
          </GlassButtonGroup>
        </div>
      </header>
      <div className="m-main">
        {offline && (
          <Alert
            type="warning"
            showIcon
            icon={<WifiOutlined />}
            title={t('当前处于离线状态，仅可浏览已缓存页面，恢复网络后将自动同步')}
            style={{ margin: '0 16px 10px' }}
          />
        )}
        {installReady && !installDismissed && !isStandaloneDisplay() && (
          <Alert
            type="info"
            showIcon
            icon={<CloudDownloadOutlined />}
            title={t('添加到手机主屏幕，获得全屏应用体验')}
            style={{ margin: '0 16px 10px' }}
            action={(
              <Space size={6}>
                <Button
                  size="small"
                  type="primary"
                  onClick={() => {
                    void promptInstall().then((outcome) => {
                      if (outcome !== 'unavailable') setInstallReady(false)
                    })
                  }}
                >
                  {t('安装')}
                </Button>
                <Button
                  size="small"
                  type="text"
                  onClick={() => {
                    setInstallDismissed(true)
                    try { sessionStorage.setItem('gak_pwa_dismissed', '1') } catch { /* ignore */ }
                  }}
                >
                  {t('暂不')}
                </Button>
              </Space>
            )}
          />
        )}
        <Outlet />
      </div>
      <nav
        role="tablist"
        aria-label={t('功能切换')}
        data-glass-host=""
        data-glass-skip=""
        className="m-tabbar isolate"
      >
        <GlassLens key={mode} value={activeTab} />
        {tabs.map((tab) => (
          <button
            key={tab.key}
            type="button"
            role="tab"
            aria-selected={tab.active}
            aria-current={tab.active ? 'page' : undefined}
            className={`m-tab relative inline-flex cursor-pointer flex-col items-center justify-center gap-0.5 rounded-[20px] select-none outline-none focus-visible:ring-2 focus-visible:ring-[#3291FF] ${
              tab.active
                ? 'is-on text-blue-600 dark:text-white [[data-glass-traveling]_&]:text-slate-500 dark:[[data-glass-traveling]_&]:text-slate-400'
                : 'text-slate-500 hover:text-slate-900 dark:text-slate-400 dark:hover:text-white'
            }`}
            onClick={() => navigate(tab.to)}
          >
            {tab.active && (
              <span
                aria-hidden
                data-glass-highlight=""
                className="pointer-events-none absolute inset-0 rounded-[20px] bg-white shadow-sm dark:bg-indigo-600 [[data-glass-moving]_&]:opacity-0"
              />
            )}
            <span className="relative z-20 flex text-[17px]">{tab.icon}</span>
            <span className="relative z-20 text-[11px] font-medium leading-tight">{tab.label}</span>
          </button>
        ))}
      </nav>
    </div>
  )
}
