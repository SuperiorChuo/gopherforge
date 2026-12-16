import i18n from 'i18next'
import { initReactI18next } from 'react-i18next'

// message-as-key 策略：t() 的 key 即中文原文，零 zh.json——中文是源码真源。
// en 词典按域拆分到 ./en/{core,system,cc,monitor,im,ai,bpm,ticket,mobile}.json：
// - zh 用户：永不下载任何英文分片（0 kB 开销）；
// - en 用户：首屏只拉 core（~49KB / ~20KB gz）+ 当前路由所属域分片，
//   切页时随路由懒加载工厂（lazyLoad）与悬停预取（prefetchRoute）并行拉取并合并进
//   同一 translation namespace，无需改动业务侧任何 t() 调用，且无中文闪烁；
// - 加载失败仍切到 en，缺失 key 经 parseMissingKeyHandler 回落中文，页面不瘫。
export type EnDictionary = Record<string, string>
export type EnShard =
  | 'core'
  | 'system'
  | 'cc'
  | 'monitor'
  | 'im'
  | 'ai'
  | 'bpm'
  | 'ticket'
  | 'mobile'

const SHARD_LOADERS: Record<EnShard, () => Promise<EnDictionary>> = {
  core: () => import('./en/core.json').then((m) => m.default as unknown as EnDictionary),
  system: () => import('./en/system.json').then((m) => m.default as unknown as EnDictionary),
  cc: () => import('./en/cc.json').then((m) => m.default as unknown as EnDictionary),
  monitor: () => import('./en/monitor.json').then((m) => m.default as unknown as EnDictionary),
  im: () => import('./en/im.json').then((m) => m.default as unknown as EnDictionary),
  ai: () => import('./en/ai.json').then((m) => m.default as unknown as EnDictionary),
  bpm: () => import('./en/bpm.json').then((m) => m.default as unknown as EnDictionary),
  ticket: () => import('./en/ticket.json').then((m) => m.default as unknown as EnDictionary),
  mobile: () => import('./en/mobile.json').then((m) => m.default as unknown as EnDictionary),
}

const stored = typeof window !== 'undefined' ? window.localStorage.getItem('app_locale') : null
let targetLocale: 'zh' | 'en' = stored === 'en' ? 'en' : 'zh'

const loadedShards = new Set<EnShard>()
const inflightShards = new Map<EnShard, Promise<EnDictionary>>()

function stripBaseUrl(pathname: string): string {
  const rawBase = import.meta.env?.BASE_URL || '/'
  const base = rawBase.replace(/\/$/, '')
  let p = pathname || '/'
  if (base && base !== '/' && (p === base || p.startsWith(`${base}/`))) {
    p = p.slice(base.length) || '/'
  }
  return p.startsWith('/') ? p : `/${p}`
}

/** 路由路径 -> 所需的非 core 领域英文分片（含跨页嵌入式组件依赖）。 */
export function domainsForPath(pathname: string): EnShard[] {
  const p = stripBaseUrl(pathname)
  if (p === '/m/login') return []
  if (p === '/m' || p.startsWith('/m/')) {
    if (p.startsWith('/m/tasks') || p.startsWith('/m/bpm')) return ['mobile', 'bpm']
    if (p.startsWith('/m/tickets')) return ['mobile', 'ticket']
    if (p.startsWith('/m/ops')) return ['mobile', 'monitor']
    if (
      p.startsWith('/m/security') ||
      p.startsWith('/m/directory') ||
      p.startsWith('/m/catalog') ||
      p.startsWith('/m/notices')
    ) {
      return ['mobile', 'system']
    }
    return ['mobile']
  }
  if (p.startsWith('/system/ai-')) return ['ai']
  if (p === '/system/login-log' || p.startsWith('/system/login-log/')) return ['system', 'ai']
  if (p.startsWith('/system/')) return ['system']
  if (p === '/cc/workbench' || p.startsWith('/cc/workbench/')) return ['cc', 'ticket']
  if (p.startsWith('/cc/')) return ['cc']
  if (p.startsWith('/monitor/')) return ['monitor']
  if (
    p === '/im/desk' ||
    p.startsWith('/im/desk/') ||
    p === '/im/low-ratings' ||
    p.startsWith('/im/low-ratings/')
  ) {
    return ['im', 'ticket']
  }
  if (p.startsWith('/im/')) return ['im']
  if (p.startsWith('/ai/')) return ['ai']
  if (p.startsWith('/bpm/')) return ['bpm']
  if (p === '/ticket' || p.startsWith('/ticket/')) return ['ticket']
  return []
}

export function setTargetLocale(locale: 'zh' | 'en'): void {
  targetLocale = locale
}

export function isEnLocaleActive(): boolean {
  return targetLocale === 'en' || i18n.resolvedLanguage === 'en' || i18n.language === 'en'
}

function loadShard(shard: EnShard): Promise<EnDictionary> {
  const existing = inflightShards.get(shard)
  if (existing) return existing
  const promise = SHARD_LOADERS[shard]()
    .then((dict) => {
      if (!loadedShards.has(shard)) {
        i18n.addResourceBundle('en', 'translation', dict, true, true)
        loadedShards.add(shard)
      }
      return dict
    })
    .catch(() => {
      inflightShards.delete(shard)
      return {} as EnDictionary
    })
  inflightShards.set(shard, promise)
  return promise
}

/** 仅在英文模式激活时加载指定分片（zh 用户恒 0 请求 / 0 kB）。 */
export function ensureEnShards(shards: readonly EnShard[]): Promise<void> {
  if (!isEnLocaleActive()) return Promise.resolve()
  const unique = new Set<EnShard>(['core', ...shards])
  const pending: Promise<EnDictionary>[] = []
  for (const s of unique) {
    if (!loadedShards.has(s)) pending.push(loadShard(s))
  }
  return pending.length ? Promise.all(pending).then(() => undefined) : Promise.resolve()
}

export function ensureEnShardsForPath(pathname: string): Promise<void> {
  return ensureEnShards(domainsForPath(pathname))
}

/**
 * 切到英文或英文冷启动时加载 core + 当前路由域分片并合并入 i18next。
 * App.tsx 需等待本 promise 完成后再 changeLanguage('en')，确保首帧无中文回落。
 */
export async function loadEnDictionary(pathname?: string): Promise<EnDictionary> {
  targetLocale = 'en'
  const activePath = pathname ?? (typeof window !== 'undefined' ? window.location.pathname : '/')
  const needed: EnShard[] = ['core', ...domainsForPath(activePath)]
  const dicts = await Promise.all(needed.map((s) => loadShard(s)))
  return Object.assign({}, ...dicts) as EnDictionary
}

i18n.use(initReactI18next).init({
  lng: 'zh',
  fallbackLng: 'zh',
  supportedLngs: ['zh', 'en'],
  // key 是中文，可能含 `.`/`:`/全角括号/空格——必须关掉 key/ns 分隔符解析
  nsSeparator: false,
  keySeparator: false,
  // 空串条目回落中文而不是渲染空白
  returnEmptyString: false,
  returnNull: false,
  interpolation: { escapeValue: false },
  react: {
    useSuspense: false,
    // 监听 store 'added'：若用户在 zh 模式下缓存过某懒加载路由后切换至 en 再回访，
    // 域分片合并进 i18next 后自动触发 useTranslation 重渲染，无需额外 state 桥接。
    bindI18n: 'languageChanged loaded',
    bindI18nStore: 'added',
  },
  // message-as-key：zh 模式无 zh.json，key 走这里返回。必须用传入 options 对 key 插值，
  // 否则 `t('近 {{n}} 天', { n: 7 })` 在 zh 模式返回字面 `{{n}}`（曾致全站插值泄漏）。
  // dev + en 下给未译串打 ⟦⟧ 标记（同样先插值）。注意：en 词典按需加载期间
  // resolvedLanguage 可能仍是 zh（中文直出、无标记），待 addResourceBundle +
  // changeLanguage 后恢复标记语义。
  parseMissingKeyHandler: (key, _defaultValue, options) => {
    const interpolated = i18n.services.interpolator.interpolate(
      key,
      options ?? {},
      i18n.resolvedLanguage ?? i18n.language,
      i18n.options.interpolation ?? {},
    )
    if (import.meta.env?.DEV && i18n.resolvedLanguage === 'en') return `⟦${interpolated}⟧`
    return interpolated
  },
  missingKeyHandler: (_lngs, _ns, key) => {
    if (typeof window !== 'undefined') {
      const w = window as unknown as { __GAK_MISSING?: Set<string> }
      w.__GAK_MISSING ||= new Set()
      w.__GAK_MISSING.add(key)
    }
  },
})

// 上次会话是 en 的用户：应用启动时即并行预热 core + 当前路由域分片，
// 让 App 首个 effect 里 loadEnDictionary 命中同一单飞 promise。
if (stored === 'en') void loadEnDictionary()

export default i18n
