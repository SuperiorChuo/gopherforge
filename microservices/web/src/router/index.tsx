import { Navigate, type RouteObject } from 'react-router-dom'
import { type ComponentType } from 'react'
import { domainsForPath, ensureEnShards } from '@/i18n/init'
import { lazyLoad, type RouteStyleLoader } from './lazyLoad'

// 管理台骨架与页面一样懒加载：静态引它会让登录页背上整个 MainLayout 依赖树
// （Layout/Menu/Dropdown 等 antd 组件），而登录页一个都用不到。
// 工厂只此一处，预取与路由渲染共用同一模块缓存。
const importMainLayout = () => import('@/layouts/MainLayout')

const routeStyles = {
  auth: () => import('@/styles/routes/auth'),
  dashboard: () => import('@/styles/routes/dashboard'),
  sharedCards: () => import('@/styles/routes/shared-cards'),
  profile: () => import('@/styles/routes/profile'),
  monitor: () => import('@/styles/routes/monitor'),
  monitorCore: () => import('@/styles/routes/monitor-core'),
  logs: () => import('@/styles/routes/logs'),
  file: () => import('@/styles/routes/file'),
  systemAI: () => import('@/styles/routes/system-ai'),
  im: () => import('@/styles/routes/im'),
  ai: () => import('@/styles/routes/ai'),
  aiContent: () => import('@/styles/routes/ai-content'),
  cc: () => import('@/styles/routes/cc'),
  ticket: () => import('@/styles/routes/ticket'),
} satisfies Record<string, RouteStyleLoader>

// 登录页挂载后空闲预取骨架：用户填账号密码的几秒足够下完，登录跳转时模块已在
// 缓存里，抵消懒加载带来的首跳等待。返回取消函数供 effect 清理。
export function prefetchMainLayout(): () => void {
  const run = () => {
    void importMainLayout()
  }
  if (typeof window !== 'undefined' && typeof window.requestIdleCallback === 'function') {
    const handle = window.requestIdleCallback(run, { timeout: 2000 })
    return () => window.cancelIdleCallback?.(handle)
  }
  const timer = setTimeout(run, 300)
  return () => clearTimeout(timer)
}

const routePrefetchers = new Map<string, () => void>()
const prefetchedPaths = new Set<string>()

function registerRoute(
  path: string,
  factory: () => Promise<{ default: ComponentType }>,
  styles: RouteStyleLoader[] = [],
) {
  const normalized = path.startsWith('/') ? path : `/${path}`
  const i18nShards = domainsForPath(normalized)
  routePrefetchers.set(normalized, () => {
    void factory()
    for (const loadStyle of styles) void loadStyle()
    if (i18nShards.length) void ensureEnShards(i18nShards)
  })
  return lazyLoad(factory, styles, i18nShards)
}

/** 鼠标悬停侧栏 / 卡片或浏览器空闲时静默预取目标页 JS 与 CSS 分包，点击切换实现零白屏零等待 */
export function prefetchRoute(path: string): void {
  const normalized = path.startsWith('/') ? path : `/${path}`
  const shards = domainsForPath(normalized)
  if (shards.length) void ensureEnShards(shards)
  if (prefetchedPaths.has(normalized)) return
  const load = routePrefetchers.get(normalized)
  if (!load) return
  prefetchedPaths.add(normalized)
  load()
}

const COMMON_PREFETCH_ROUTES = [
  '/system/user',
  '/system/role',
  '/monitor/mysql',
  '/monitor/redis',
  '/im/desk',
  '/ticket',
  '/bpm/tasks',
]

export function prefetchCommonRoutes(): () => void {
  const run = () => {
    for (const p of COMMON_PREFETCH_ROUTES) prefetchRoute(p)
  }
  if (typeof window !== 'undefined' && typeof window.requestIdleCallback === 'function') {
    const handle = window.requestIdleCallback(run, { timeout: 3000 })
    return () => window.cancelIdleCallback?.(handle)
  }
  const timer = setTimeout(run, 1200)
  return () => clearTimeout(timer)
}

const routes: RouteObject[] = [
  {
    path: '/login',
    element: lazyLoad(() => import('@/pages/login'), [routeStyles.auth]),
  },
  {
    // 邀请注册页：独立于 MainLayout（未登录），邀请链接 /register?invite=<token>
    path: '/register',
    element: lazyLoad(() => import('@/pages/register'), [routeStyles.auth]),
  },
  {
    // 忘记密码 / 重置密码：独立于 MainLayout（未登录）
    path: '/forgot-password',
    element: lazyLoad(() => import('@/pages/forgot-password'), [routeStyles.auth]),
  },
  {
    path: '/reset-password',
    element: lazyLoad(() => import('@/pages/reset-password'), [routeStyles.auth]),
  },
  {
    // OAuth2 授权确认页：面向第三方授权流程，刻意放在 MainLayout 之外
    // （第三方用户不应看到管理台骨架），与 /login 平级
    path: '/oauth/authorize',
    element: lazyLoad(() => import('@/pages/oauth/authorize'), [routeStyles.auth]),
  },
  {
    // RFC 8628 设备授权确认页
    path: '/oauth/device',
    element: lazyLoad(() => import('@/pages/oauth/device'), [routeStyles.auth]),
  },
  {
    path: '/oauth2/device',
    element: lazyLoad(() => import('@/pages/oauth/device'), [routeStyles.auth]),
  },
  {
    // 企业 SSO 外部身份源回调页
    path: '/oauth/sso/callback',
    element: lazyLoad(() => import('@/pages/oauth/sso-callback'), [routeStyles.auth]),
  },
  {
    path: '/oauth/sso/callback/:slug',
    element: lazyLoad(() => import('@/pages/oauth/sso-callback'), [routeStyles.auth]),
  },
  {
    // 管理员移动端登录：复用桌面登录页（账密 / 验证码 / TOTP），
    // 默认回跳 /m，不预取桌面 MainLayout。
    path: '/m/login',
    element: lazyLoad(() => import('@/pages/login'), [routeStyles.auth]),
  },
  {
    path: '/m',
    element: lazyLoad(() => import('@/pages/mobile/MobileLayout'), [], ['mobile']),
    children: [
      { index: true, element: lazyLoad(() => import('@/pages/mobile/home'), [], ['mobile']) },
      { path: 'workbench', element: lazyLoad(() => import('@/pages/mobile/workbench'), [], ['mobile']) },
      { path: 'inbox', element: lazyLoad(() => import('@/pages/mobile/inbox'), [], ['mobile']) },
      { path: 'me', element: lazyLoad(() => import('@/pages/mobile/me'), [], ['mobile']) },
      { path: 'tasks', element: lazyLoad(() => import('@/pages/mobile/tasks'), [], ['mobile', 'bpm']) },
      { path: 'tasks/:id', element: lazyLoad(() => import('@/pages/mobile/tasks'), [], ['mobile', 'bpm']) },
      { path: 'bpm/start', element: lazyLoad(() => import('@/pages/mobile/bpm/start'), [], ['mobile', 'bpm']) },
      { path: 'bpm/instances', element: lazyLoad(() => import('@/pages/mobile/bpm/instances'), [], ['mobile', 'bpm']) },
      { path: 'tickets', element: lazyLoad(() => import('@/pages/mobile/tickets'), [], ['mobile', 'ticket']) },
      { path: 'tickets/:id', element: lazyLoad(() => import('@/pages/mobile/tickets'), [], ['mobile', 'ticket']) },
      { path: 'ops/health', element: lazyLoad(() => import('@/pages/mobile/ops/health'), [], ['mobile', 'monitor']) },
      { path: 'ops/alerts', element: lazyLoad(() => import('@/pages/mobile/ops/alerts'), [], ['mobile', 'monitor']) },
      { path: 'ops/jobs', element: lazyLoad(() => import('@/pages/mobile/ops/jobs'), [], ['mobile', 'monitor']) },
      { path: 'ops/online', element: lazyLoad(() => import('@/pages/mobile/ops/online'), [], ['mobile', 'monitor']) },
      { path: 'security/login', element: lazyLoad(() => import('@/pages/mobile/security/login-log'), [], ['mobile', 'system']) },
      { path: 'security/events', element: lazyLoad(() => import('@/pages/mobile/security/security-events'), [], ['mobile', 'system']) },
      { path: 'security/operation', element: lazyLoad(() => import('@/pages/mobile/security/operation-log'), [], ['mobile', 'system']) },
      { path: 'security/audit', element: lazyLoad(() => import('@/pages/mobile/security/audit-log'), [], ['mobile', 'system']) },
      { path: 'directory/users', element: lazyLoad(() => import('@/pages/mobile/directory/users'), [], ['mobile', 'system']) },
      { path: 'directory/roles', element: lazyLoad(() => import('@/pages/mobile/directory/roles'), [], ['mobile', 'system']) },
      { path: 'directory/depts', element: lazyLoad(() => import('@/pages/mobile/directory/depts'), [], ['mobile', 'system']) },
      { path: 'directory/tenants', element: lazyLoad(() => import('@/pages/mobile/directory/tenants'), [], ['mobile', 'system']) },
      { path: 'catalog/files', element: lazyLoad(() => import('@/pages/mobile/catalog/files'), [], ['mobile', 'system']) },
      { path: 'catalog/dicts', element: lazyLoad(() => import('@/pages/mobile/catalog/dicts'), [], ['mobile', 'system']) },
      { path: 'catalog/templates', element: lazyLoad(() => import('@/pages/mobile/catalog/templates'), [], ['mobile', 'system']) },
      { path: 'notices', element: lazyLoad(() => import('@/pages/mobile/notices'), [], ['mobile', 'system']) },
      { path: 'me/password', element: lazyLoad(() => import('@/pages/mobile/me/password'), [], ['mobile']) },
      { path: 'me/totp', element: lazyLoad(() => import('@/pages/mobile/me/totp'), [], ['mobile']) },
      { path: 'me/logins', element: lazyLoad(() => import('@/pages/mobile/me/logins'), [], ['mobile']) },
      { path: '*', element: <Navigate to="/m" replace /> },
    ],
  },
  {
    path: '/',
    element: lazyLoad(importMainLayout),
    children: [
      { index: true, element: <Navigate to="/dashboard" replace /> },
      { path: 'dashboard', element: registerRoute('dashboard', () => import('@/pages/dashboard'), [routeStyles.dashboard, routeStyles.cc]) },
      // 种子里子项是 /dashboard/index，只因 MainLayout 把「单子项容器」折叠成
      // 容器路径才一直没暴露。管理员给该容器加第二个子菜单就不再折叠，菜单会
      // 按子项真实路径跳转——没有这条路由就当场 404。
      { path: 'dashboard/index', element: registerRoute('dashboard/index', () => import('@/pages/dashboard'), [routeStyles.dashboard, routeStyles.cc]) },
      { path: 'profile', element: registerRoute('profile', () => import('@/pages/profile'), [routeStyles.profile]) },

      // System
      { path: 'system/user', element: registerRoute('system/user', () => import('@/pages/system/user')) },
      { path: 'system/role', element: registerRoute('system/role', () => import('@/pages/system/role')) },
      { path: 'system/permission', element: registerRoute('system/permission', () => import('@/pages/system/permission')) },
      { path: 'system/permission-diagnostics', element: registerRoute('system/permission-diagnostics', () => import('@/pages/system/permission-diagnostics')) },
      { path: 'system/menu', element: registerRoute('system/menu', () => import('@/pages/system/menu')) },
      { path: 'system/department', element: registerRoute('system/department', () => import('@/pages/system/department')) },
      { path: 'system/dict', element: registerRoute('system/dict', () => import('@/pages/system/dict')) },
      { path: 'system/file', element: registerRoute('system/file', () => import('@/pages/system/file'), [routeStyles.file]) },
      { path: 'system/login-log', element: registerRoute('system/login-log', () => import('@/pages/system/login-log'), [routeStyles.logs, routeStyles.aiContent]) },
      { path: 'system/operation-log', element: registerRoute('system/operation-log', () => import('@/pages/system/operation-log'), [routeStyles.logs]) },
      { path: 'system/audit-log', element: registerRoute('system/audit-log', () => import('@/pages/system/audit-log'), [routeStyles.logs]) },
      { path: 'system/security-events', element: registerRoute('system/security-events', () => import('@/pages/system/security-events')) },
      { path: 'system/login-security', element: registerRoute('system/login-security', () => import('@/pages/system/login-security'), [routeStyles.sharedCards]) },
      { path: 'system/notice', element: registerRoute('system/notice', () => import('@/pages/system/notice')) },
      { path: 'system/inbox', element: registerRoute('system/inbox', () => import('@/pages/system/inbox')) },
      { path: 'system/notify-templates', element: registerRoute('system/notify-templates', () => import('@/pages/system/notify-templates')) },
      { path: 'system/online-user', element: registerRoute('system/online-user', () => import('@/pages/system/online-user'), [routeStyles.sharedCards, routeStyles.monitorCore]) },
      { path: 'system/setting', element: registerRoute('system/setting', () => import('@/pages/system/setting')) },
      { path: 'system/edge-certs', element: registerRoute('system/edge-certs', () => import('@/pages/system/edge-certs')) },
      { path: 'system/tenant', element: registerRoute('system/tenant', () => import('@/pages/system/tenant')) },
      { path: 'system/codegen', element: registerRoute('system/codegen', () => import('@/pages/system/codegen')) },
      { path: 'system/sms', element: registerRoute('system/sms', () => import('@/pages/system/sms')) },
      { path: 'system/oauth2', element: registerRoute('system/oauth2', () => import('@/pages/system/oauth2')) },
      { path: 'system/sso', element: registerRoute('system/sso', () => import('@/pages/system/sso')) },
      { path: 'system/webhooks', element: registerRoute('system/webhooks', () => import('@/pages/system/webhooks')) },
      { path: 'system/errcodes', element: registerRoute('system/errcodes', () => import('@/pages/system/errcodes')) },
      { path: 'system/api-docs', element: registerRoute('system/api-docs', () => import('@/pages/system/api-docs')) },
      { path: 'system/post', element: registerRoute('system/post', () => import('@/pages/system/posts')) },
      { path: 'system/tenant-packages', element: registerRoute('system/tenant-packages', () => import('@/pages/system/tenant-packages')) },
      { path: 'system/ai-models', element: registerRoute('system/ai-models', () => import('@/pages/system/ai-models'), [routeStyles.systemAI]) },
      { path: 'system/ai-usage', element: registerRoute('system/ai-usage', () => import('@/pages/system/ai-usage'), [routeStyles.systemAI]) },
      { path: 'system/ai-quotas', element: registerRoute('system/ai-quotas', () => import('@/pages/system/ai-quotas'), [routeStyles.systemAI]) },

      // Monitor
      { path: 'monitor/gateway', element: registerRoute('monitor/gateway', () => import('@/pages/monitor/gateway')) },
      { path: 'monitor/server', element: registerRoute('monitor/server', () => import('@/pages/monitor/server'), [routeStyles.monitor]) },
      { path: 'monitor/mysql', element: registerRoute('monitor/mysql', () => import('@/pages/monitor/mysql'), [routeStyles.monitor]) },
      { path: 'monitor/redis', element: registerRoute('monitor/redis', () => import('@/pages/monitor/redis'), [routeStyles.monitor]) },
      { path: 'monitor/jaeger', element: registerRoute('monitor/jaeger', () => import('@/pages/monitor/jaeger')) },
      { path: 'monitor/grafana', element: registerRoute('monitor/grafana', () => import('@/pages/monitor/grafana')) },
      { path: 'monitor/job', element: registerRoute('monitor/job', () => import('@/pages/monitor/job'), [routeStyles.sharedCards, routeStyles.logs]) },
      { path: 'monitor/alerts', element: registerRoute('monitor/alerts', () => import('@/pages/monitor/alerts')) },

      // AI (ai-service)
      { path: 'ai/assistant', element: registerRoute('ai/assistant', () => import('@/pages/ai/assistant'), [routeStyles.ai]) },
      { path: 'ai/knowledge', element: registerRoute('ai/knowledge', () => import('@/pages/ai/knowledge'), [routeStyles.ai]) },
      { path: 'ai/agents', element: registerRoute('ai/agents', () => import('@/pages/ai/agents'), [routeStyles.ai]) },

      // IM (im-service)
      { path: 'im/desk', element: registerRoute('im/desk', () => import('@/pages/im/desk'), [routeStyles.im]) },
      { path: 'im/sites', element: registerRoute('im/sites', () => import('@/pages/im/sites')) },
      { path: 'im/skills', element: registerRoute('im/skills', () => import('@/pages/im/skills')) },
      { path: 'im/stats', element: registerRoute('im/stats', () => import('@/pages/im/stats')) },
      { path: 'im/kb-misses', element: registerRoute('im/kb-misses', () => import('@/pages/im/kb-misses')) },
      { path: 'im/low-ratings', element: registerRoute('im/low-ratings', () => import('@/pages/im/low-ratings')) },
      { path: 'im/sensitive', element: registerRoute('im/sensitive', () => import('@/pages/im/sensitive')) },

      // Ticket (ticket-service) 工单 · 挂智能客服闭环
      { path: 'ticket', element: registerRoute('ticket', () => import('@/pages/ticket'), [routeStyles.ticket]) },

      // CC (cc-service)
      { path: 'cc/workbench', element: registerRoute('cc/workbench', () => import('@/pages/cc/workbench'), [routeStyles.cc, routeStyles.im]) },
      { path: 'cc/calls', element: registerRoute('cc/calls', () => import('@/pages/cc/calls'), [routeStyles.cc]) },
      { path: 'cc/console', element: registerRoute('cc/console', () => import('@/pages/cc/console'), [routeStyles.cc]) },
      { path: 'cc/monitor', element: registerRoute('cc/monitor', () => import('@/pages/cc/monitor'), [routeStyles.cc]) },
      { path: 'cc/extensions', element: registerRoute('cc/extensions', () => import('@/pages/cc/extensions'), [routeStyles.cc]) },
      { path: 'cc/recordings', element: registerRoute('cc/recordings', () => import('@/pages/cc/recordings'), [routeStyles.cc]) },
      { path: 'cc/voicemail', element: registerRoute('cc/voicemail', () => import('@/pages/cc/voicemail'), [routeStyles.cc]) },
      { path: 'cc/trunks', element: registerRoute('cc/trunks', () => import('@/pages/cc/trunks'), [routeStyles.cc]) },
      { path: 'cc/ivr', element: registerRoute('cc/ivr', () => import('@/pages/cc/ivr'), [routeStyles.cc]) },
      { path: 'cc/queues', element: registerRoute('cc/queues', () => import('@/pages/cc/queues'), [routeStyles.cc]) },
      { path: 'cc/moh', element: registerRoute('cc/moh', () => import('@/pages/cc/moh'), [routeStyles.cc]) },
      { path: 'cc/prompts', element: registerRoute('cc/prompts', () => import('@/pages/cc/prompts'), [routeStyles.cc]) },
      { path: 'cc/blacklist', element: registerRoute('cc/blacklist', () => import('@/pages/cc/blacklist'), [routeStyles.cc]) },
      { path: 'cc/conference', element: registerRoute('cc/conference', () => import('@/pages/cc/conference'), [routeStyles.cc]) },
      { path: 'cc/timeroutes', element: registerRoute('cc/timeroutes', () => import('@/pages/cc/timeroutes'), [routeStyles.cc]) },
      { path: 'cc/ringgroups', element: registerRoute('cc/ringgroups', () => import('@/pages/cc/ringgroups'), [routeStyles.cc]) },
      { path: 'cc/reports', element: registerRoute('cc/reports', () => import('@/pages/cc/reports'), [routeStyles.cc]) },
      { path: 'cc/billing', element: registerRoute('cc/billing', () => import('@/pages/cc/billing'), [routeStyles.cc]) },
      { path: 'cc/qc', element: registerRoute('cc/qc', () => import('@/pages/cc/qc'), [routeStyles.cc]) },
      { path: 'cc/voice', element: registerRoute('cc/voice', () => import('@/pages/cc/voice'), [routeStyles.cc]) },

      // BPM (bpm-service) 审批中心
      { path: 'bpm/start', element: registerRoute('bpm/start', () => import('@/pages/bpm/start')) },
      { path: 'bpm/definitions', element: registerRoute('bpm/definitions', () => import('@/pages/bpm/definitions')) },
      { path: 'bpm/tasks', element: registerRoute('bpm/tasks', () => import('@/pages/bpm/tasks')) },
      { path: 'bpm/instances', element: registerRoute('bpm/instances', () => import('@/pages/bpm/instances')) },

      // Error pages
      { path: '403', element: lazyLoad(() => import('@/pages/result/403')) },
      { path: '404', element: lazyLoad(() => import('@/pages/result/404')) },
      { path: '500', element: lazyLoad(() => import('@/pages/result/500')) },
      { path: '*', element: <Navigate to="/404" replace /> },
    ],
  },
]

export default routes
