import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Card, Row, Col, Skeleton, Tag, Tooltip, Space, Button, Modal, Progress, Typography } from 'antd'
import {
  UserOutlined,
  TeamOutlined,
  SafetyOutlined,
  MenuOutlined,
  ArrowRightOutlined,
  WifiOutlined,
  SoundOutlined,
  LineChartOutlined,
  CalendarOutlined,
  HistoryOutlined,
  EnvironmentOutlined,
  RobotOutlined,
  CustomerServiceOutlined,
  SettingOutlined,
  IdcardOutlined,
  CheckCircleOutlined,
  RocketOutlined,
  CloseOutlined,
  AuditOutlined,
  AlertOutlined,
  FileDoneOutlined,
} from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import { useAppSelector } from '@/hooks/store'
import { useLocale } from '@/i18n/LocaleContext'
import { getIdentitySummary, getUserList } from '@/api/system/user'
import { getRoleList } from '@/api/system/role'
import { getPermissionList } from '@/api/system/permission'
import { getMenuList } from '@/api/system/menu'
import { getLoginTrend, getLastLogin, type LoginTrendItem } from '@/api/system/log'
import type { LoginLog } from '@/types'
import { getOnlineUserCount } from '@/api/system/online-user'
import { getActiveNotices, getSystemDashboardSummary } from '@/api/system/notice'
import { getLiveWeather, type LiveWeather } from '@/api/system/weather'
import { listTodoTasks } from '@/api/bpm'
import { getTicketStats } from '@/api/ticket'
import { getAlertSummary } from '@/api/monitor'
import { getEnabledAIModels } from '@/api/ai/model'
import { getAiStatus } from '@/api/ai'
import type { Notice } from '@/types'
import { usePermission } from '@/hooks/usePermission'
import { ACT_TENANT_CHANGE_EVENT, getActTenantId } from '@/utils/request'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import CountUpValue from '@/components/common/CountUpValue'
import { prefetchRoute } from '@/router'
import { HarmonicWaveField } from '@/components/dinggao'
import dayjs from 'dayjs'

interface StatCard {
  key: string
  title: string
  value: number
  icon: React.ReactNode
  gradient: string
  shadow: string
  // 强调色以极低透明度从卡片右上角"照进"玻璃(--tint)
  tint: string
  path: string
}

const noticeTypeLabels: Record<number, string> = { 1: '通知', 2: '公告' }

/** 天气语义色：驱动玻璃卡色晕 / 图标主题 / 氛围粒子 */
type WeatherKind = 'sunny' | 'night' | 'cloudy' | 'overcast' | 'rain' | 'thunder' | 'snow' | 'fog'

function weatherKind(text: string, hour: number): WeatherKind {
  const night = hour >= 19 || hour < 6
  if (/雷/.test(text)) return 'thunder'
  if (/雪|冰雹/.test(text)) return 'snow'
  if (/雨|阵雨|毛毛雨|小雨|中雨|大雨|暴雨/.test(text)) return 'rain'
  if (/雾|霾|浮尘|扬沙|沙尘/.test(text)) return 'fog'
  if (/阴/.test(text)) return 'overcast'
  if (/云|多云/.test(text)) return night ? 'night' : 'cloudy'
  if (/晴/.test(text)) return night ? 'night' : 'sunny'
  return night ? 'night' : 'cloudy'
}

/** 一句话出行提示：随天气形态切换 */
const WX_TIPS: Record<WeatherKind, string> = {
  sunny: '阳光在线，适合出门走走',
  night: '夜色正浓，早些休息',
  cloudy: '云层柔光，体感舒适',
  overcast: '天色偏沉，出门看心情',
  rain: '出门记得带伞',
  thunder: '雷雨天气，尽量减少外出',
  snow: '低温路滑，注意保暖',
  fog: '能见度较低，出行注意安全',
}

/** 高德风力等级文本 → 粗估风速 m/s（体感公式用） */
function windPowerToMs(power?: string): number {
  if (!power) return 1.5
  const m = power.match(/(\d+(?:\.\d+)?)/)
  const level = m ? Number(m[1]) : 2
  // 蒲福风级近似中值
  const table = [0.2, 1.5, 3.3, 5.4, 7.9, 10.7, 13.8, 17.1, 20.7, 24.4, 28.4, 32.6]
  if (level <= 0) return table[0]
  if (level >= table.length) return table[table.length - 1]
  return table[Math.round(level)] ?? 3
}

/** 澳大利亚表观温度（体感）近似，单位 °C；算不出则返回 null */
function feelsLikeC(tempStr?: string, humidityStr?: string, windPower?: string): number | null {
  const t = Number(tempStr)
  const rh = Number(humidityStr)
  if (!Number.isFinite(t) || !Number.isFinite(rh)) return null
  const ws = windPowerToMs(windPower)
  const e = (rh / 100) * 6.105 * Math.exp((17.27 * t) / (237.7 + t))
  const at = t + 0.33 * e - 0.7 * ws - 4.0
  return Math.round(at)
}

/** 写实天体图标：CSS 分层渐变合成（等离子太阳/陨石坑月球/体积云），比描边图形更真实 */
function WeatherGlyph({ kind }: { kind: WeatherKind }) {
  switch (kind) {
    case 'sunny':
      return (
        <div className="wx-real wx-real-sunny" aria-hidden>
          <i className="wx-sun-corona" />
          <i className="wx-sun-flare" />
          <i className="wx-sun-ball" />
        </div>
      )
    case 'night':
      return (
        <div className="wx-real wx-real-night" aria-hidden>
          <i className="wx-moon-glow" />
          <i className="wx-moon-ball" />
          <b className="wx-star-dot" />
          <b className="wx-star-dot" />
          <b className="wx-star-dot" />
        </div>
      )
    case 'rain':
      return (
        <div className="wx-real wx-real-rain" aria-hidden>
          <span className="wx-drips"><i /><i /><i /></span>
          <i className="wx-cloud wx-cloud-storm" />
        </div>
      )
    case 'thunder':
      return (
        <div className="wx-real wx-real-thunder" aria-hidden>
          <i className="wx-bolt-real" />
          <i className="wx-cloud wx-cloud-storm" />
        </div>
      )
    case 'snow':
      return (
        <div className="wx-real wx-real-snow" aria-hidden>
          <span className="wx-flakes-real"><i /><i /><i /></span>
          <i className="wx-cloud wx-cloud-storm" />
        </div>
      )
    case 'fog':
      return (
        <div className="wx-real wx-real-fog" aria-hidden>
          <i className="wx-fog-band" />
          <i className="wx-fog-band" />
          <i className="wx-fog-band" />
        </div>
      )
    case 'overcast':
      return (
        <div className="wx-real wx-real-overcast" aria-hidden>
          <i className="wx-cloud wx-cloud-back" />
          <i className="wx-cloud wx-cloud-front" />
        </div>
      )
    default: // cloudy：小太阳半藏云后
      return (
        <div className="wx-real wx-real-cloudy" aria-hidden>
          <i className="wx-sun-corona" />
          <i className="wx-sun-ball" />
          <i className="wx-cloud wx-cloud-front" />
        </div>
      )
  }
}

/** 卡内氛围层：雨丝/雪花/星点/雾带，纯装饰 */
function WeatherAtmosphere({ kind }: { kind: WeatherKind }) {
  if (kind === 'rain' || kind === 'thunder') {
    return (
      <div className="dash-weather-fx is-rain" aria-hidden>
        {Array.from({ length: 10 }, (_, i) => (
          <i key={i} style={{ '--d': i } as React.CSSProperties} />
        ))}
      </div>
    )
  }
  if (kind === 'snow') {
    return (
      <div className="dash-weather-fx is-snow" aria-hidden>
        {Array.from({ length: 8 }, (_, i) => (
          <i key={i} style={{ '--d': i } as React.CSSProperties} />
        ))}
      </div>
    )
  }
  if (kind === 'night') {
    return (
      <div className="dash-weather-fx is-night" aria-hidden>
        {Array.from({ length: 6 }, (_, i) => (
          <i key={i} style={{ '--d': i } as React.CSSProperties} />
        ))}
      </div>
    )
  }
  if (kind === 'fog') {
    return <div className="dash-weather-fx is-fog" aria-hidden><i /><i /></div>
  }
  if (kind === 'sunny') {
    return <div className="dash-weather-fx is-sunny" aria-hidden><i /></div>
  }
  return null
}

const WEATHER_CACHE_KEY = 'dash-weather-cache-v2'
const WEATHER_CACHE_TTL = 30 * 60 * 1000

// 仪表盘内存 SWR 缓存：按账号与租户隔离，切出再回仪表盘时 0ms 直出已渲染数据并在后台静默刷新，彻底消除重复骨架屏闪烁
interface DashboardSnapshot {
  key: string
  ts: number
  stats: { users: number; roles: number; permissions: number; menus: number }
  onlineCount: number | null
  notices: Notice[] | null
  lastLogin: LoginLog | null
  trendByDays: Record<number, LoginTrendItem[]>
  opsStrip?: { bpmTodo: number; ticketMine: number; ticketOverdue: number; ticketTotal: number; alertsFiring: number }
  aiModelCount?: number
  kbDocCount?: number
}
let dashboardSnapshot: DashboardSnapshot | null = null
const DASHBOARD_SWR_TTL = 120_000

function getCachedSnapshot(key: string): DashboardSnapshot | null {
  if (!dashboardSnapshot || dashboardSnapshot.key !== key) return null
  if (Date.now() - dashboardSnapshot.ts > DASHBOARD_SWR_TTL) return null
  return dashboardSnapshot
}

function patchSnapshot(key: string, updater: (prev: DashboardSnapshot) => DashboardSnapshot) {
  const base: DashboardSnapshot =
    dashboardSnapshot && dashboardSnapshot.key === key
      ? dashboardSnapshot
      : {
          key,
          ts: Date.now(),
          stats: { users: 0, roles: 0, permissions: 0, menus: 0 },
          onlineCount: null,
          notices: null,
          lastLogin: null,
          trendByDays: {},
        }
  dashboardSnapshot = { ...updater(base), key, ts: Date.now() }
}

// localStorage 缓存：页面往返 dashboard 不重复请求；失败静默（返回 null 则不渲染）
async function loadWeather(): Promise<LiveWeather | null> {
  try {
    const cached = localStorage.getItem(WEATHER_CACHE_KEY)
    if (cached) {
      const { data, ts } = JSON.parse(cached) as { data: LiveWeather; ts: number }
      if (Date.now() - ts < WEATHER_CACHE_TTL && data?.weather) return data
    }
  } catch { /* 缓存损坏视为无缓存 */ }
  try {
    const data = await getLiveWeather()
    if (!data?.weather) return null
    localStorage.setItem(WEATHER_CACHE_KEY, JSON.stringify({ data, ts: Date.now() }))
    return data
  } catch {
    return null
  }
}

export default function DashboardPage() {
  const { t } = useTranslation()
  const { locale } = useLocale()
  const navigate = useNavigate()
  const userInfo = useAppSelector((s) => s.auth.userInfo)
  const { hasPerm, isSuperAdmin } = usePermission()
  const [actTenantId, setActTenantId] = useState<string | null>(() => getActTenantId())
  const canUsers = hasPerm('system:user:list')
  const canRoles = hasPerm('system:role:list')
  const canPerms = hasPerm('system:permission:list')
  const canMenus = hasPerm('system:menu:list')
  const canTrend = hasPerm('system:log:login')
  const canOnline = hasPerm('system:online-user:list')
  const cacheKey = `${actTenantId ?? userInfo?.tenant_id ?? 0}:${userInfo?.id ?? 0}`
  const initialSnap = getCachedSnapshot(cacheKey)
  const [stats, setStats] = useState(
    () => initialSnap?.stats ?? { users: 0, roles: 0, permissions: 0, menus: 0 },
  )
  const [loading, setLoading] = useState(() => !initialSnap)
  const [trend, setTrend] = useState<LoginTrendItem[] | null>(() => (!canTrend ? [] : (initialSnap?.trendByDays[7] ?? null)))
  const [trendDays, setTrendDays] = useState(7)
  const [trendFetching, setTrendFetching] = useState(false)
  const [onlineCount, setOnlineCount] = useState<number | null>(() => initialSnap?.onlineCount ?? null)
  const [notices, setNotices] = useState<Notice[] | null>(() => initialSnap?.notices ?? null)
  const [lastLogin, setLastLogin] = useState<LoginLog | null>(() => initialSnap?.lastLogin ?? null)
  const [weather, setWeather] = useState<LiveWeather | null>(null)
  const [hour] = useState(() => new Date().getHours())
  const overviewReqIdRef = useRef(0)
  const trendReqIdRef = useRef(0)
  const opsReqIdRef = useRef(0)

  useEffect(() => {
    const syncActTenant = () => setActTenantId(getActTenantId())
    window.addEventListener(ACT_TENANT_CHANGE_EVENT, syncActTenant)
    return () => window.removeEventListener(ACT_TENANT_CHANGE_EVENT, syncActTenant)
  }, [])

  useEffect(() => {
    const reqId = ++overviewReqIdRef.current
    let cancelled = false
    const isCurrent = () => !cancelled && overviewReqIdRef.current === reqId

    // 只请求有权限的模块，无权限的卡片直接不展示；
    // 用户/角色/权限 3 张计数卡合并为单次 /api/v1/users/summary（1 条聚合 SQL，免 3 次分页+Preload），
    // 若后端版本较旧暂未提供该聚合端点则自动回落至原 3 路列表查询。
    const tasks: Promise<unknown>[] = []
    if (canUsers || canRoles || canPerms) {
      tasks.push(
        getIdentitySummary()
          .then((summary) => {
            if (!isCurrent()) return
            setStats((s) => {
              const next = {
                ...s,
                users: canUsers ? summary.users : s.users,
                roles: canRoles ? summary.roles : s.roles,
                permissions: canPerms ? summary.permissions : s.permissions,
              }
              patchSnapshot(cacheKey, (snap) => ({ ...snap, stats: next }))
              return next
            })
          })
          .catch(() => {
            if (!isCurrent()) return
            const fallbacks: Promise<unknown>[] = []
            if (canUsers) {
              fallbacks.push(
                getUserList({ page: 1, page_size: 1 }).then((r) => {
                  if (isCurrent()) setStats((s) => ({ ...s, users: r.total }))
                }),
              )
            }
            if (canRoles) {
              fallbacks.push(
                getRoleList({ page: 1, page_size: 1 }).then((r) => {
                  if (isCurrent()) setStats((s) => ({ ...s, roles: r.total }))
                }),
              )
            }
            if (canPerms) {
              fallbacks.push(
                getPermissionList({ page: 1, page_size: 1 }).then((r) => {
                  if (isCurrent()) setStats((s) => ({ ...s, permissions: r.total }))
                }),
              )
            }
            return Promise.allSettled(fallbacks)
          }),
      )
    }
    // system-service 聚合（菜单总数 + 在线人数 + 有效公告 3→1，旧后端自动回落至原 3 路请求）
    tasks.push(
      getSystemDashboardSummary()
        .then((summary) => {
          if (!isCurrent()) return
          if (canMenus && typeof summary.menu_count === 'number') {
            setStats((s) => {
              const next = { ...s, menus: summary.menu_count! }
              patchSnapshot(cacheKey, (snap) => ({ ...snap, stats: next }))
              return next
            })
          }
          if (canOnline && typeof summary.online_count === 'number') {
            setOnlineCount(summary.online_count)
            patchSnapshot(cacheKey, (snap) => ({ ...snap, onlineCount: summary.online_count! }))
          }
          const nextNotices = Array.isArray(summary.notices) ? summary.notices : []
          setNotices(nextNotices)
          patchSnapshot(cacheKey, (snap) => ({ ...snap, notices: nextNotices }))
        })
        .catch(() => {
          if (!isCurrent()) return
          const fallbacks: Promise<unknown>[] = []
          if (canMenus) {
            fallbacks.push(
              getMenuList({ page: 1, page_size: 1 }).then((r) => {
                if (isCurrent()) setStats((s) => ({ ...s, menus: r.total }))
              }),
            )
          }
          if (canOnline) {
            fallbacks.push(
              getOnlineUserCount()
                .then((n) => { if (isCurrent()) setOnlineCount(n) })
                .catch(() => { if (isCurrent()) setOnlineCount(null) }),
            )
          }
          fallbacks.push(
            getActiveNotices()
              .then((list) => { if (isCurrent()) setNotices(list) })
              .catch(() => { if (isCurrent()) setNotices([]) }),
          )
          return Promise.allSettled(fallbacks)
        }),
    )
    void Promise.allSettled(tasks).finally(() => {
      if (isCurrent()) setLoading(false)
    })

    getLastLogin()
      .then((res) => {
        if (!isCurrent()) return
        setLastLogin(res)
        patchSnapshot(cacheKey, (snap) => ({ ...snap, lastLogin: res }))
      })
      .catch(() => {
        if (isCurrent()) setLastLogin(null)
      })
    loadWeather().then((w) => {
      if (isCurrent()) setWeather(w)
    })

    return () => {
      cancelled = true
    }
  }, [cacheKey, canMenus, canOnline, canPerms, canRoles, canUsers])

  // 趋势图随天数切换单独拉取;切换期间保留旧图并雾化,数据到位后一次成型
  useEffect(() => {
    if (!canTrend) return
    const reqId = ++trendReqIdRef.current
    let cancelled = false
    const isCurrent = () => !cancelled && trendReqIdRef.current === reqId
    const cachedTrend = getCachedSnapshot(cacheKey)?.trendByDays[trendDays]
    void Promise.resolve().then(() => {
      if (!isCurrent()) return
      if (cachedTrend) {
        setTrend(cachedTrend)
      }
      setTrendFetching(!cachedTrend)
      getLoginTrend(trendDays)
        .then((items) => {
          if (!isCurrent()) return
          setTrend(items)
          patchSnapshot(cacheKey, (snap) => ({
            ...snap,
            trendByDays: { ...snap.trendByDays, [trendDays]: items },
          }))
        })
        .catch(() => {
          if (isCurrent()) setTrend([])
        })
        .finally(() => {
          if (isCurrent()) setTrendFetching(false)
        })
    })
    return () => {
      cancelled = true
    }
  }, [cacheKey, canTrend, trendDays])

  const greeting =
    hour < 6 ? '凌晨好' : hour < 12 ? '上午好' : hour < 14 ? '中午好' : hour < 18 ? '下午好' : '晚上好'
  const wKind = weather?.weather ? weatherKind(weather.weather, hour) : null
  const windLabel =
    weather?.wind_dir || weather?.wind_power
      ? [weather.wind_dir, weather.wind_power ? t('{{n}}级', { n: weather.wind_power }) : '']
          .filter(Boolean)
          .join(' ')
      : ''
  const feels = weather
    ? feelsLikeC(weather.temperature, weather.humidity, weather.wind_power)
    : null
  const tempRange =
    weather?.temp_high && weather?.temp_low
      ? `${weather.temp_low}° / ${weather.temp_high}°`
      : ''
  // 当前温度在今日低→高区间的位置（%），数据不全时退回文字区间
  const tLow = Number(weather?.temp_low)
  const tHigh = Number(weather?.temp_high)
  const tCur = Number(weather?.temperature)
  const rangePct =
    Number.isFinite(tLow) && Number.isFinite(tHigh) && Number.isFinite(tCur) && tHigh > tLow
      ? Math.min(100, Math.max(0, ((tCur - tLow) / (tHigh - tLow)) * 100))
      : null

  const allCards: Array<StatCard & { visible: boolean }> = [
    {
      key: 'users',
      visible: canUsers,
      title: '总用户数',
      value: stats.users,
      icon: <UserOutlined />,
      gradient: 'linear-gradient(135deg, #6366f1, #4f46e5)',
      shadow: 'rgba(79, 70, 229, 0.35)',
      tint: 'rgba(99, 102, 241, 0.14)',
      path: '/system/user',
    },
    {
      key: 'roles',
      visible: canRoles,
      title: '角色数量',
      value: stats.roles,
      icon: <TeamOutlined />,
      gradient: 'linear-gradient(135deg, #34d399, #059669)',
      shadow: 'rgba(5, 150, 105, 0.35)',
      tint: 'rgba(16, 185, 129, 0.12)',
      path: '/system/role',
    },
    {
      key: 'permissions',
      visible: canPerms,
      title: '权限数量',
      value: stats.permissions,
      icon: <SafetyOutlined />,
      gradient: 'linear-gradient(135deg, #fbbf24, #f59e0b)',
      shadow: 'rgba(245, 158, 11, 0.35)',
      tint: 'rgba(245, 158, 11, 0.11)',
      path: '/system/permission',
    },
    {
      key: 'menus',
      visible: canMenus,
      title: '菜单数量',
      value: stats.menus,
      icon: <MenuOutlined />,
      gradient: 'linear-gradient(135deg, #0ea5e9, #7c3aed)',
      shadow: 'rgba(124, 58, 237, 0.35)',
      tint: 'rgba(14, 165, 233, 0.12)',
      path: '/system/menu',
    },
  ]

  const trendData = trend ?? []
  const maxCount = Math.max(...trendData.map((d) => d.count), 1)
  const hasTrendData = trendData.some((d) => d.count > 0)

  // 快捷操作：避开下方统计卡已覆盖的入口，按权限过滤
  const heroActions = [
    { label: '发布公告', icon: <SoundOutlined />, path: '/system/notice', visible: hasPerm('system:notice:create') },
    { label: 'AI 助手', icon: <RobotOutlined />, path: '/ai/assistant', visible: true },
    { label: '客服工作台', icon: <CustomerServiceOutlined />, path: '/im/desk', visible: true },
    { label: '工单中心', icon: <CustomerServiceOutlined />, path: '/ticket', visible: true },
    { label: '站内信', icon: <SoundOutlined />, path: '/system/inbox', visible: true },
    { label: '系统设置', icon: <SettingOutlined />, path: '/system/setting', visible: hasPerm('system:setting:update') },
    { label: '个人中心', icon: <IdcardOutlined />, path: '/profile', visible: true },
  ].filter((a) => a.visible)

  const [activeNotice, setActiveNotice] = useState<Notice | null>(null)
  const [opsStrip, setOpsStrip] = useState<{
    bpmTodo: number
    ticketMine: number
    ticketOverdue: number
    ticketTotal: number
    alertsFiring: number
  }>(() => initialSnap?.opsStrip ?? {
    bpmTodo: 0,
    ticketMine: 0,
    ticketOverdue: 0,
    ticketTotal: 0,
    alertsFiring: 0,
  })
  const [aiModelCount, setAiModelCount] = useState<number | null>(() => initialSnap?.aiModelCount ?? null)
  const [kbDocCount, setKbDocCount] = useState<number>(() => initialSnap?.kbDocCount ?? 0)
  const onboardingKey = `gf_onboarding_dismissed_${actTenantId ?? userInfo?.tenant_id ?? 1}`
  const [dismissedKeys, setDismissedKeys] = useState<Record<string, boolean>>({})
  const onboardingDismissed = Boolean(dismissedKeys[onboardingKey]) || localStorage.getItem(onboardingKey) === '1'

  useEffect(() => {
    const reqId = ++opsReqIdRef.current
    let cancelled = false
    const isCurrent = () => !cancelled && opsReqIdRef.current === reqId
    void Promise.allSettled([
      listTodoTasks({ page: 1, page_size: 1 }, true),
      getTicketStats(),
      getAlertSummary(),
      getEnabledAIModels(),
      getAiStatus(),
    ]).then(([bpmRes, tkRes, alertRes, aiRes, statusRes]) => {
      if (!isCurrent()) return
      const tk = tkRes.status === 'fulfilled' ? tkRes.value : null
      const ticketTotal = tk
        ? Number(tk.open ?? 0) + Number(tk.in_progress ?? 0) + Number(tk.resolved ?? 0) + Number(tk.closed ?? 0)
        : 0
      const nextOps = {
        bpmTodo: bpmRes.status === 'fulfilled' ? Number(bpmRes.value?.total ?? 0) : 0,
        ticketMine: Number(tk?.mine_open ?? 0),
        ticketOverdue: Number(tk?.mine_overdue ?? 0),
        ticketTotal,
        alertsFiring: alertRes.status === 'fulfilled' ? Number(alertRes.value?.firing ?? 0) : 0,
      }
      setOpsStrip(nextOps)
      let nextAiCount: number | undefined
      if (aiRes.status === 'fulfilled') {
        const list = Array.isArray(aiRes.value) ? aiRes.value : []
        nextAiCount = list.length
        setAiModelCount(nextAiCount)
      }
      let nextKbCount: number | undefined
      if (statusRes.status === 'fulfilled') {
        nextKbCount = Number(statusRes.value?.kb_documents ?? 0)
        setKbDocCount(nextKbCount)
        if ((nextAiCount ?? 0) === 0 && statusRes.value?.configured) {
          nextAiCount = 1
          setAiModelCount(1)
        }
      }
      patchSnapshot(cacheKey, (snap) => ({
        ...snap,
        opsStrip: nextOps,
        aiModelCount: nextAiCount ?? snap.aiModelCount,
        kbDocCount: nextKbCount ?? snap.kbDocCount,
      }))
    })
    return () => {
      cancelled = true
    }
  }, [cacheKey])

  const onboardingSteps = [
    {
      key: 'users',
      label: t('创建团队成员账号与角色权限'),
      done: (stats.users ?? 0) > 1 && (stats.roles ?? 0) > 0,
      path: '/system/user',
    },
    {
      key: 'ai',
      label: t('配置至少一个 AI 大模型节点与 API Key'),
      done: (aiModelCount ?? 0) > 0,
      path: '/system/ai-models',
    },
    {
      key: 'kb',
      label: t('导入首份企业知识库文档开启 Hybrid RAG'),
      done: kbDocCount > 0,
      path: '/ai/knowledge',
    },
    {
      key: 'bpm',
      label: t('发布审批流程或开启工单 SLA 策略'),
      done: opsStrip.bpmTodo > 0 || opsStrip.ticketTotal > 0,
      path: '/bpm/definitions',
    },
  ]
  const onboardingDoneCount = onboardingSteps.filter((s) => s.done).length
  const onboardingPct = Math.round((onboardingDoneCount / onboardingSteps.length) * 100)

  return (
    <div className="dash-page">
      <div className={`dash-hero liquid-dash is-alive${wKind ? ` has-weather weather-${wKind}` : ''}`}>
        <HarmonicWaveField className="dinggao-dash-wave" variant="hero" opacity={0.62} />
        <div className="liquid-sheen" aria-hidden="true" data-glass-skip="">
          <i />
          <i />
        </div>
        <div className="dash-hero-main">
          <div className="dash-hero-content">
            <div className="dash-hero-greeting">
              {t(greeting)}, <em>{isSuperAdmin ? t('管理员') : userInfo?.nickname || userInfo?.username}</em>
            </div>
            <div className="dash-hero-sub">{t('欢迎回到 GopherForge · 以工程之美，驱动今日工作')}</div>
            <div className="dash-hero-chips">
              <span className="hero-chip">
                <CalendarOutlined />
                {locale === 'en' ? dayjs().format('MMMM D, YYYY') : dayjs().format('YYYY年M月D日')} · {t(['周日', '周一', '周二', '周三', '周四', '周五', '周六'][dayjs().day()])}
              </span>
              {lastLogin?.created_at && (
                <span className="hero-chip">
                  <HistoryOutlined />
                  {t('上次登录 {{time}}', { time: dayjs(lastLogin.created_at).format('MM-DD HH:mm') })}
                  {lastLogin.ip ? ` · ${lastLogin.ip}` : ''}
                </span>
              )}
            </div>
            <div className="dash-hero-actions">
              {heroActions.map((a) => (
                <button
                  key={a.path}
                  type="button"
                  className="hero-action"
                  onMouseEnter={() => prefetchRoute(a.path)}
                  onClick={() => navigate(a.path)}
                >
                  {a.icon}
                  <span>{t(a.label)}</span>
                </button>
              ))}
            </div>
          </div>

          {weather?.weather && wKind && (
            <div
              className={`dash-weather is-${wKind} rounded-[20px]`}
              title={
                weather.report_time
                  ? t('观测时间 {{time}}', { time: dayjs(weather.report_time).format('MM-DD HH:mm') })
                  : undefined
              }
            >
              <div className="dash-weather-backdrop" aria-hidden>
                <WeatherAtmosphere kind={wKind} />
                <div className="dash-weather-glow" />
                <div className="dash-weather-sheen" />
              </div>

              <div className="dash-weather-head">
                <div className="dash-weather-icon">
                  <WeatherGlyph kind={wKind} />
                </div>
                <div className="dash-weather-head-text">
                  <div className="dash-weather-city">
                    <EnvironmentOutlined />
                    {weather.city || t('本地')}
                  </div>
                  <div className="dash-weather-cond">{weather.weather}</div>
                </div>
              </div>

              <div className="dash-weather-temp-row">
                <span className="dash-weather-temp">
                  {weather.temperature != null && weather.temperature !== ''
                    ? weather.temperature
                    : '—'}
                  <sup>°</sup>
                </span>
                <div className="dash-weather-side">
                  {feels != null && (
                    <span className="dash-weather-feel">{t('体感 {{n}}°', { n: feels })}</span>
                  )}
                  {tempRange && rangePct == null && (
                    <span className="dash-weather-range">{tempRange}</span>
                  )}
                </div>
              </div>

              {rangePct != null && (
                <div className="dash-weather-bar" aria-hidden>
                  <span className="dash-weather-bar-label">{weather.temp_low}°</span>
                  <span className="dash-weather-bar-track">
                    <i className="dash-weather-bar-dot" style={{ left: `${rangePct}%` }} />
                  </span>
                  <span className="dash-weather-bar-label">{weather.temp_high}°</span>
                </div>
              )}

              <div className="dash-weather-stats">
                {weather.humidity != null && weather.humidity !== '' && (
                  <div className="wx-stat">
                    <em>{t('湿度')}</em>
                    <b>{weather.humidity}%</b>
                  </div>
                )}
                {windLabel && (
                  <div className="wx-stat">
                    <em>{t('风力')}</em>
                    <b>{windLabel}</b>
                  </div>
                )}
                {weather.report_time && (
                  <div className="wx-stat">
                    <em>{t('更新')}</em>
                    <b>{dayjs(weather.report_time).format('HH:mm')}</b>
                  </div>
                )}
              </div>

              <div className="dash-weather-tip">{t(WX_TIPS[wKind])}</div>
            </div>
          )}
        </div>

        {/* 干净曜石架构底，保留 3D HarmonicWaveField 为唯一动态视觉焦点（去多余 CSS 旋转轨道与光晕） */}
      </div>

      <Row gutter={[16, 16]}>
        {allCards.filter((c) => c.visible).map((c, i) => (
          <Col xs={24} sm={12} lg={6} key={c.key}>
            <Card
              className="stat-card glass-rise"
              hoverable
              styles={{ body: { padding: 20 } }}
              style={{ '--tint': c.tint, '--i': i } as React.CSSProperties}
              onMouseEnter={() => prefetchRoute(c.path)}
              onClick={() => navigate(c.path)}
            >
              <div className="stat-card-row">
                <div>
                  <div className="stat-card-title">{t(c.title)}</div>
                  {loading ? (
                    <Skeleton.Button active size="large" style={{ width: 72, height: 36, marginTop: 6 }} />
                  ) : (
                    <div className="stat-card-value"><CountUpValue value={c.value} /></div>
                  )}
                </div>
                <div
                  className="stat-card-icon"
                  style={{ background: c.gradient, '--icon-shadow': c.shadow } as React.CSSProperties}
                >
                  {c.icon}
                </div>
              </div>
              <div className="stat-card-foot">
                {t('查看详情')} <ArrowRightOutlined />
              </div>
            </Card>
          </Col>
        ))}
      </Row>

      {/* 个人运营工作台速览：我的审批待办 / 我的工单 / 触发中告警 */}
      <Row gutter={[16, 16]}>
        <Col xs={24} sm={8}>
          <Card size="small" hoverable className="dash-panel" onClick={() => navigate('/bpm/tasks')}>
            <Space style={{ width: '100%', justifyContent: 'space-between' }}>
              <Space>
                <AuditOutlined style={{ color: 'var(--c-primary)', fontSize: 18 }} />
                <span>{t('我的审批待办')}</span>
              </Space>
              <Tag color={opsStrip.bpmTodo > 0 ? 'processing' : 'default'} variant="filled" style={{ margin: 0 }}>
                {opsStrip.bpmTodo}
              </Tag>
            </Space>
          </Card>
        </Col>
        <Col xs={24} sm={8}>
          <Card size="small" hoverable className="dash-panel" onClick={() => navigate('/ticket?scope=mine')}>
            <Space style={{ width: '100%', justifyContent: 'space-between' }}>
              <Space>
                <FileDoneOutlined style={{ color: '#7c3aed', fontSize: 18 }} />
                <span>{t('我的未结工单')}</span>
              </Space>
              <Space size={4}>
                <Tag color={opsStrip.ticketMine > 0 ? 'purple' : 'default'} variant="filled" style={{ margin: 0 }}>
                  {opsStrip.ticketMine}
                </Tag>
                {opsStrip.ticketOverdue > 0 && (
                  <Tag color="red" variant="filled" style={{ margin: 0 }}>
                    {t('超时 {{n}}', { n: opsStrip.ticketOverdue })}
                  </Tag>
                )}
              </Space>
            </Space>
          </Card>
        </Col>
        <Col xs={24} sm={8}>
          <Card size="small" hoverable className="dash-panel" onClick={() => navigate('/monitor/alerts')}>
            <Space style={{ width: '100%', justifyContent: 'space-between' }}>
              <Space>
                <AlertOutlined style={{ color: opsStrip.alertsFiring > 0 ? 'var(--c-error)' : 'var(--c-success)', fontSize: 18 }} />
                <span>{t('告警规则触发')}</span>
              </Space>
              <Tag color={opsStrip.alertsFiring > 0 ? 'red' : 'green'} variant="filled" style={{ margin: 0 }}>
                {opsStrip.alertsFiring > 0 ? t('{{n}} 条告警中', { n: opsStrip.alertsFiring }) : t('一切正常')}
              </Tag>
            </Space>
          </Card>
        </Col>
      </Row>

      {/* 新租户初始化引导清单（可折叠/关闭） */}
      {!onboardingDismissed && onboardingDoneCount < onboardingSteps.length && (
        <Card
          size="small"
          className="dash-panel"
          title={
            <Space>
              <RocketOutlined style={{ color: 'var(--c-primary)' }} />
              <span>{t('新租户快速上手清单')}</span>
              <Tag color="blue" variant="filled">{onboardingDoneCount}/{onboardingSteps.length}</Tag>
            </Space>
          }
          extra={
            <Button
              type="text"
              size="small"
              icon={<CloseOutlined />}
              onClick={() => {
                localStorage.setItem(onboardingKey, '1')
                setDismissedKeys((prev) => ({ ...prev, [onboardingKey]: true }))
              }}
            >
              {t('不再提示')}
            </Button>
          }
        >
          <Progress percent={onboardingPct} size="small" style={{ marginBottom: 10 }} />
          <Row gutter={[12, 8]}>
            {onboardingSteps.map((step) => (
              <Col xs={24} sm={12} key={step.key}>
                <div
                  role="button"
                  tabIndex={0}
                  onClick={() => navigate(step.path)}
                  onKeyDown={(e) => { if (e.key === 'Enter') navigate(step.path) }}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    padding: '8px 12px',
                    borderRadius: 8,
                    cursor: 'pointer',
                    background: 'rgba(148,163,184,0.08)',
                  }}
                >
                  <Space size={8}>
                    <CheckCircleOutlined style={{ color: step.done ? 'var(--c-success)' : 'var(--text-muted)' }} />
                    <span style={{ fontSize: 13, textDecoration: step.done ? 'line-through' : undefined, opacity: step.done ? 0.65 : 1 }}>
                      {step.label}
                    </span>
                  </Space>
                  <ArrowRightOutlined style={{ fontSize: 11, opacity: 0.55 }} />
                </div>
              </Col>
            ))}
          </Row>
        </Card>
      )}

      <Row gutter={[16, 16]}>
        {canTrend && (
        <Col xs={24} lg={16}>
          <Card
            className="dash-panel"
            title={
              <span>
                <LineChartOutlined className="card-title-icon" />
                {t('近 {{n}} 天登录趋势', { n: trendDays })}
              </span>
            }
            extra={
              <Space size={12} wrap className="trend-card-extra">
                <GlassSegmented
                  aria-label={t('登录趋势天数')}
                  size="sm"
                  value={trendDays}
                  onChange={setTrendDays}
                  options={[
                    { value: 7, label: t('{{n}} 天', { n: 7 }) },
                    { value: 15, label: t('{{n}} 天', { n: 15 }) },
                    { value: 30, label: t('{{n}} 天', { n: 30 }) },
                  ]}
                />
                <div className="trend-legend">
                  <span>
                    <span className="trend-legend-dot trend-legend-dot-success" />
                    {t('成功')}
                  </span>
                  <span>
                    <span className="trend-legend-dot trend-legend-dot-failed" />
                    {t('失败')}
                  </span>
                </div>
              </Space>
            }
            style={{ height: '100%' }}
          >
            {trend === null ? (
              <Skeleton active paragraph={{ rows: 5 }} />
            ) : !hasTrendData ? (
              <GlassEmpty text="暂无登录数据" />
            ) : (
              // 布局参数由已到位的数据长度驱动(而非 trendDays),
              // 避免切换瞬间旧柱先按新间距挤一次、数据到了再跳一次
              <div
                className={`trend-chart ${trendFetching ? 'trend-chart-switching' : ''}`}
                style={{ gap: trendData.length > 15 ? 4 : trendData.length > 7 ? 8 : 12 }}
              >
                {trendData.map((d, i) => {
                  // 柱子多时日期隔行展示，避免标签互相压住
                  const labelEvery = trendData.length > 15 ? 4 : trendData.length > 7 ? 2 : 1
                  return (
                    <div className="trend-col" key={d.date}>
                      <div className="trend-count">
                        {trendData.length <= 7 && d.count > 0 ? d.count : ''}
                      </div>
                      <Tooltip
                        title={
                          <>
                            {d.date}
                            <br />
                            {t('成功 {{a}} 次 · 失败 {{b}} 次', { a: d.success, b: d.failed })}
                          </>
                        }
                      >
                        <div className="trend-bar-area" style={{ animationDelay: `${i * 16}ms` }}>
                          {d.failed > 0 && (
                            <div
                              className="trend-bar-failed"
                              style={{ height: `${(d.failed / maxCount) * 100}%` }}
                            />
                          )}
                          <div
                            className="trend-bar-success"
                            style={{ height: `${(d.success / maxCount) * 100}%` }}
                          />
                        </div>
                      </Tooltip>
                      <div className="trend-date">
                        {i % labelEvery === 0 ? dayjs(d.date).format('MM-DD') : ''}
                      </div>
                    </div>
                  )
                })}
              </div>
            )}
          </Card>
        </Col>
        )}

        <Col xs={24} lg={canTrend ? 8 : 24}>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 16, height: '100%' }}>
            {canOnline && (
            <Card
              className="stat-card"
              hoverable
              onMouseEnter={() => prefetchRoute('/system/online-user')}
              onClick={() => navigate('/system/online-user')}
              styles={{ body: { padding: 20 } }}
              style={{ '--tint': 'rgba(14, 165, 233, 0.13)' } as React.CSSProperties}
            >
              <div className="stat-card-row">
                <div>
                  <div className="stat-card-title">
                    <span className="live-dot" />
                    {t('当前在线用户')}
                  </div>
                  <div className="dash-online-num" style={{ marginTop: 8 }}>
                    {onlineCount === null ? '-' : <CountUpValue value={onlineCount} />}
                  </div>
                </div>
                <div
                  className="stat-card-icon"
                  style={{ background: 'linear-gradient(135deg, #38bdf8, #0284c7)', '--icon-shadow': 'rgba(2,132,199,0.35)' } as React.CSSProperties}
                >
                  <WifiOutlined />
                </div>
              </div>
            </Card>
            )}

            <Card
              className="dash-panel"
              title={
                <span>
                  <SoundOutlined className="card-title-icon-warn" />
                  {t('系统公告')}
                </span>
              }
              extra={
                <button
                  type="button"
                  className="dash-notice-more"
                  onMouseEnter={() => prefetchRoute('/system/notice')}
                  onClick={() => navigate('/system/notice')}
                >
                  {t('更多')}
                </button>
              }
              style={{ flex: 1 }}
              styles={{ body: { padding: '8px 16px' } }}
            >
              {notices === null ? (
                <Skeleton active paragraph={{ rows: 3 }} />
              ) : notices.length === 0 ? (
                <GlassEmpty text="暂无公告" compact />
              ) : (
                notices.slice(0, 5).map((n) => (
                  <div
                    className="dash-notice-item"
                    key={n.id}
                    style={{ cursor: 'pointer' }}
                    onClick={() => setActiveNotice(n)}
                  >
                    <Tag
                      color={n.type === 2 ? 'orange' : 'blue'}
                      variant="filled"
                      style={{ marginInlineEnd: 0, flexShrink: 0 }}
                    >
                      {t(noticeTypeLabels[n.type] ?? '通知')}
                    </Tag>
                    <Tooltip title={n.title}>
                      <span className="dash-notice-title">{n.title}</span>
                    </Tooltip>
                    <span className="dash-notice-time">
                      {n.created_at ? dayjs(n.created_at).format('MM-DD') : ''}
                    </span>
                  </div>
                ))
              )}
            </Card>
          </div>
        </Col>
      </Row>

      <Modal
        title={
          activeNotice ? (
            <Space>
              <Tag color={activeNotice.type === 2 ? 'orange' : 'blue'} variant="filled">
                {t(noticeTypeLabels[activeNotice.type] ?? '通知')}
              </Tag>
              <span>{activeNotice.title}</span>
            </Space>
          ) : null
        }
        open={!!activeNotice}
        onCancel={() => setActiveNotice(null)}
        footer={null}
        destroyOnHidden
      >
        {activeNotice && (
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 12 }}>
              {activeNotice.created_at ? dayjs(activeNotice.created_at).format('YYYY-MM-DD HH:mm') : ''}
            </Typography.Text>
            <div style={{ whiteSpace: 'pre-wrap', lineHeight: 1.8 }}>
              {activeNotice.content || t('（无正文）')}
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}
