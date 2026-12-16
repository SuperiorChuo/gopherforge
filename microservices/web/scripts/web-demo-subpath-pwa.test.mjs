import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import vm from 'node:vm'
import { withBaseUrl } from '../src/utils/baseUrl.ts'

const webRoot = dirname(dirname(fileURLToPath(import.meta.url)))

test('withBaseUrl prefixes root and subpath bases cleanly without touching external URLs', () => {
  assert.equal(withBaseUrl('/im/desk?cid=abc', '/'), '/im/desk?cid=abc')
  assert.equal(withBaseUrl('/im/desk?cid=abc', '/gopherforge/'), '/gopherforge/im/desk?cid=abc')
  assert.equal(withBaseUrl('/ticket?keyword=TK-1', '/gopherforge'), '/gopherforge/ticket?keyword=TK-1')
  assert.equal(withBaseUrl('sw.js', '/gopherforge/'), '/gopherforge/sw.js')
  assert.equal(withBaseUrl('/', '/gopherforge/'), '/gopherforge/')
  assert.equal(withBaseUrl('https://example.com/callback', '/gopherforge/'), 'https://example.com/callback')
})

test('manifest.webmanifest uses relative URLs compatible with root and subpath deployments', () => {
  const raw = readFileSync(join(webRoot, 'public/manifest.webmanifest'), 'utf8')
  const manifest = JSON.parse(raw)

  assert.equal(manifest.start_url.startsWith('/'), false)
  assert.equal(manifest.scope.startsWith('/'), false)
  assert.equal(manifest.id, undefined)

  for (const sc of manifest.shortcuts ?? []) {
    assert.equal(sc.url.startsWith('/'), false, `shortcut url should be relative: ${sc.url}`)
  }
  for (const icon of manifest.icons ?? []) {
    assert.equal(icon.src.startsWith('/'), false, `icon src should be relative: ${icon.src}`)
  }

  // Resolving against subpath manifest URL preserves /gopherforge/ prefix
  const subpathBase = 'https://demo.example/gopherforge/manifest.webmanifest'
  assert.equal(new URL(manifest.start_url, subpathBase).pathname, '/gopherforge/m')
  assert.equal(new URL(manifest.scope, subpathBase).pathname, '/gopherforge/')
  assert.equal(new URL(manifest.icons[0].src, subpathBase).pathname, '/gopherforge/icons/pwa-192.png')
})

function createSwHarness(scope) {
  const listeners = new Map()
  const stores = new Map()
  const fetchCalls = []
  let fetchImpl = async () => new Response('ok', { status: 200, headers: { 'content-type': 'text/plain' } })

  const openCache = (name) => {
    if (!stores.has(name)) stores.set(name, new Map())
    const map = stores.get(name)
    return {
      async addAll(urls) {
        for (const u of urls) {
          const full = new URL(u, scope).href
          map.set(full, new Response(`precached:${u}`, { status: 200 }))
        }
      },
      async match(req) {
        const key = typeof req === 'string' ? new URL(req, scope).href : new URL(req.url, scope).href
        return map.get(key)
      },
      async put(req, res) {
        const key = typeof req === 'string' ? new URL(req, scope).href : new URL(req.url, scope).href
        map.delete(key)
        map.set(key, res)
      },
      async keys() {
        return Array.from(map.keys()).map((u) => ({ url: u }))
      },
      async delete(req) {
        const key = typeof req === 'string' ? new URL(req, scope).href : new URL(req.url, scope).href
        return map.delete(key)
      },
    }
  }

  const caches = {
    async open(name) {
      return openCache(name)
    },
    async keys() {
      return Array.from(stores.keys())
    },
    async delete(name) {
      return stores.delete(name)
    },
    async match(req) {
      const key = typeof req === 'string' ? new URL(req, scope).href : new URL(req.url, scope).href
      for (const map of stores.values()) {
        if (map.has(key)) return map.get(key)
      }
      return undefined
    },
  }

  const selfObj = {
    location: new URL(scope),
    registration: { scope },
    skipWaiting: async () => {},
    clients: { claim: async () => {} },
    addEventListener(type, fn) {
      listeners.set(type, fn)
    },
  }

  const sandbox = {
    self: selfObj,
    caches,
    URL,
    Response,
    fetch: async (req) => {
      const url = typeof req === 'string' ? req : req.url
      fetchCalls.push(url)
      return fetchImpl(req)
    },
  }

  const swCode = readFileSync(join(webRoot, 'public/sw.js'), 'utf8')
  vm.runInNewContext(swCode, sandbox)

  const dispatchLifecycle = async (type) => {
    const waited = []
    listeners.get(type)({ waitUntil: (p) => waited.push(p) })
    await Promise.all(waited)
  }

  const dispatchFetch = async (url, { method = 'GET', mode = 'cors' } = {}) => {
    let responsePromise = null
    listeners.get('fetch')({
      request: { url, method, mode },
      respondWith: (p) => {
        responsePromise = p
      },
    })
    return {
      intercepted: responsePromise !== null,
      response: responsePromise ? await responsePromise : null,
    }
  }

  return {
    stores,
    fetchCalls,
    setFetch(fn) {
      fetchImpl = fn
    },
    dispatchLifecycle,
    dispatchFetch,
  }
}

test('sw.js derives subpath scope, bypasses runtime-config/version, bounds runtime cache to 60 FIFO, and guards shell caching', async () => {
  const scope = 'https://demo.example/gopherforge/'
  const h = createSwHarness(scope)

  // Seed legacy cache to verify activate cleanup
  h.stores.set('gak-m-v2', new Map([['https://demo.example/old.js', new Response('old')]]))

  await h.dispatchLifecycle('install')
  const precache = h.stores.get('gak-m-precache-v3')
  assert.ok(precache, 'precache cache should be created')
  assert.ok(precache.has('https://demo.example/gopherforge/manifest.webmanifest'))
  assert.ok(precache.has('https://demo.example/gopherforge/icons/pwa-192.png'))
  assert.equal(precache.has('https://demo.example/manifest.webmanifest'), false)

  await h.dispatchLifecycle('activate')
  assert.equal(h.stores.has('gak-m-v2'), false, 'old cache should be pruned on activate')

  // Bypass checks: runtime-config.js, version.json, API, uploads, im/ws
  for (const path of [
    '/runtime-config.js',
    '/gopherforge/runtime-config.js',
    '/version.json',
    '/gopherforge/version.json',
    '/api/v1/users',
    '/gopherforge/api/v1/users',
    '/uploads/a.png',
    '/im/ws',
  ]) {
    const res = await h.dispatchFetch(`https://demo.example${path}`)
    assert.equal(res.intercepted, false, `SW must bypass ${path}`)
  }

  // Runtime cache caps at 60 entries (FIFO) and refuses HTML fallbacks for hashed assets
  h.setFetch(async (req) => {
    if (req.url.includes('missing-chunk')) {
      return {
        ok: true,
        type: 'basic',
        redirected: false,
        headers: new Headers({ 'content-type': 'text/html; charset=utf-8' }),
        clone() { return this },
      }
    }
    return {
      ok: true,
      type: 'basic',
      redirected: false,
      headers: new Headers({ 'content-type': 'application/javascript' }),
      body: req.url,
      clone() { return this },
    }
  })

  await h.dispatchFetch('https://demo.example/gopherforge/assets/missing-chunk.js')
  assert.equal(h.stores.get('gak-m-runtime-v3')?.size ?? 0, 0, 'HTML fallback for asset must not be cached')

  for (let i = 1; i <= 75; i++) {
    await h.dispatchFetch(`https://demo.example/gopherforge/assets/chunk-${i}.js`)
  }
  const runtime = h.stores.get('gak-m-runtime-v3')
  assert.equal(runtime.size, 60, 'runtime cache must be bounded to 60 entries')
  assert.equal(runtime.has('https://demo.example/gopherforge/assets/chunk-1.js'), false, 'oldest entry evicted FIFO')
  assert.equal(runtime.has('https://demo.example/gopherforge/assets/chunk-15.js'), false)
  assert.equal(runtime.has('https://demo.example/gopherforge/assets/chunk-16.js'), true)
  assert.equal(runtime.has('https://demo.example/gopherforge/assets/chunk-75.js'), true)

  // Navigation caches HTML shell at scoped index.html only when !redirected && text/html
  h.setFetch(async () => ({
    ok: true,
    type: 'basic',
    redirected: true,
    headers: new Headers({ 'content-type': 'text/html' }),
    clone() { return this },
  }))
  await h.dispatchFetch('https://demo.example/gopherforge/m', { mode: 'navigate' })
  assert.equal(precache.has('https://demo.example/gopherforge/index.html'), false, 'redirected nav must not overwrite shell')

  h.setFetch(async () => ({
    ok: true,
    type: 'basic',
    redirected: false,
    headers: new Headers({ 'content-type': 'text/html; charset=utf-8' }),
    tag: 'fresh-shell',
    clone() { return this },
  }))
  await h.dispatchFetch('https://demo.example/gopherforge/m', { mode: 'navigate' })
  assert.equal(precache.get('https://demo.example/gopherforge/index.html')?.tag, 'fresh-shell')

  // Offline navigation returns cached scoped shell
  h.setFetch(async () => {
    throw new Error('offline')
  })
  const offlineRes = await h.dispatchFetch('https://demo.example/gopherforge/m/tasks', { mode: 'navigate' })
  assert.equal(offlineRes.intercepted, true)
  assert.equal(offlineRes.response?.tag, 'fresh-shell')
})

test('internal cross-module links avoid hardcoded root-relative href or window.open', () => {
  const checkedFiles = [
    'src/components/ticket/TicketDetailDrawer.tsx',
    'src/pages/im/desk/DeskModals.tsx',
    'src/pages/im/desk/index.tsx',
    'src/pages/im/kb-misses/index.tsx',
    'src/pages/im/sites/index.tsx',
    'src/pages/im/skills/index.tsx',
    'src/pages/im/low-ratings/index.tsx',
    'src/pages/ai/assistant/index.tsx',
    'src/pages/system/notify-templates/index.tsx',
  ]
  // Internal SPA prefixes that must use React Router navigate/Link or withBaseUrl
  const forbidden = /(?:href\s*=\s*(?:["'`]|\{\s*["'`])|window\.open\(\s*["'`])\/(?:im\/(?:desk|stats|skills|sites|kb-misses|low-ratings)|ai\/|ticket|system\/)/
  for (const rel of checkedFiles) {
    const content = readFileSync(join(webRoot, rel), 'utf8')
    assert.equal(forbidden.test(content), false, `hardcoded root-relative SPA link found in ${rel}`)
  }
})
