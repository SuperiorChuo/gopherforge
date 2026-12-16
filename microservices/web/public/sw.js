/* 管理员移动端最小 Service Worker：缓存静态资源与离线壳，绝不缓存 API/鉴权/上传/运行期配置流量。 */
const CACHE_VERSION = 'v3'
const PRECACHE_CACHE = `gak-m-precache-${CACHE_VERSION}`
const RUNTIME_CACHE = `gak-m-runtime-${CACHE_VERSION}`
const MAX_RUNTIME_ENTRIES = 60

function resolveBasePath() {
  try {
    const scopePath = new URL(self.registration.scope).pathname
    return scopePath.endsWith('/') ? scopePath : `${scopePath}/`
  } catch {
    return '/'
  }
}

const BASE_PATH = resolveBasePath()
const withBase = (rel) => `${BASE_PATH}${rel.replace(/^\/+/, '')}`
const SHELL_URL = withBase('index.html')
const ASSETS_PREFIX = withBase('assets/')
const ICONS_PREFIX = withBase('icons/')
const RUNTIME_CONFIG_URL = withBase('runtime-config.js')
const VERSION_URL = withBase('version.json')

const PRECACHE = [
  withBase('manifest.webmanifest'),
  withBase('icons/pwa-192.png'),
  withBase('icons/pwa-512.png'),
  withBase('icons/apple-touch-icon.png'),
]

async function trimCache(cache, maxEntries) {
  const keys = await cache.keys()
  if (keys.length <= maxEntries) return
  const excess = keys.length - maxEntries
  await Promise.all(keys.slice(0, excess).map((key) => cache.delete(key)))
}

function shouldBypass(pathname) {
  if (
    pathname.startsWith('/api/')
    || pathname.startsWith('/uploads/')
    || pathname === '/im/ws'
    || pathname === '/runtime-config.js'
    || pathname === '/version.json'
  ) {
    return true
  }
  if (
    pathname === RUNTIME_CONFIG_URL
    || pathname === VERSION_URL
    || pathname.startsWith(withBase('api/'))
    || pathname.startsWith(withBase('uploads/'))
    || pathname === withBase('im/ws')
  ) {
    return true
  }
  return false
}

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(PRECACHE_CACHE).then((cache) => cache.addAll(PRECACHE)).then(() => self.skipWaiting()),
  )
})

self.addEventListener('activate', (event) => {
  const keep = new Set([PRECACHE_CACHE, RUNTIME_CACHE])
  event.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((key) => !keep.has(key)).map((key) => caches.delete(key))))
      .then(() => self.clients.claim()),
  )
})

self.addEventListener('fetch', (event) => {
  const req = event.request
  if (req.method !== 'GET') return

  const url = new URL(req.url)
  if (url.origin !== self.location.origin) return
  if (shouldBypass(url.pathname)) return
  if (!url.pathname.startsWith(BASE_PATH)) return

  // Hashed static assets & PWA icons: cache-first with bounded FIFO runtime cache
  if (url.pathname.startsWith(ASSETS_PREFIX) || url.pathname.startsWith(ICONS_PREFIX)) {
    event.respondWith((async () => {
      const hit = await caches.match(req)
      if (hit) return hit
      const res = await fetch(req)
      const contentType = res.headers.get('content-type') || ''
      const isHtmlFallback = url.pathname.startsWith(ASSETS_PREFIX) && contentType.includes('text/html')
      if (res.ok && res.type === 'basic' && !isHtmlFallback) {
        const cache = await caches.open(RUNTIME_CACHE)
        await cache.put(req, res.clone())
        await trimCache(cache, MAX_RUNTIME_ENTRIES)
      }
      return res
    })())
    return
  }

  // SPA HTML navigations: network-first with cached app shell fallback when offline
  if (req.mode === 'navigate') {
    event.respondWith((async () => {
      const cache = await caches.open(PRECACHE_CACHE)
      try {
        const res = await fetch(req)
        const contentType = res.headers.get('content-type') || ''
        if (res.ok && !res.redirected && contentType.includes('text/html')) {
          await cache.put(SHELL_URL, res.clone())
        }
        return res
      } catch {
        const shell = await cache.match(SHELL_URL)
        if (shell) return shell
        return new Response(
          '<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Offline</title><body style="font-family:system-ui;padding:32px;text-align:center"><h2>当前处于离线状态</h2><p>请检查网络连接后下拉刷新重试。</p></body>',
          { status: 503, headers: { 'Content-Type': 'text/html; charset=utf-8' } },
        )
      }
    })())
    return
  }

  event.respondWith(fetch(req))
})
