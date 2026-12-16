import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test, type Page, type Response } from '@playwright/test'

type EnShard =
  | 'core'
  | 'system'
  | 'ticket'
  | 'im'
  | 'ai'
  | 'cc'
  | 'bpm'
  | 'monitor'
  | 'mobile'

const ALL_SHARDS: readonly EnShard[] = [
  'core',
  'system',
  'ticket',
  'im',
  'ai',
  'cc',
  'bpm',
  'monitor',
  'mobile',
]

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const EN_DIR = path.resolve(__dirname, '../src/i18n/en')

/**
 * Derive distinctive English values unique to each `src/i18n/en/<shard>.json` so we can
 * accurately identify compiled Vite shard chunks (`assets/<shard>-<hash>.js`) vs code
 * chunks that share the same route prefix (e.g., `api/ticket.ts` or `pages/Ticket`).
 */
function loadShardSentinels(): Record<EnShard, string[]> {
  const dicts = new Map<EnShard, Record<string, string>>()
  const valueCounts = new Map<string, number>()

  for (const shard of ALL_SHARDS) {
    const raw = JSON.parse(fs.readFileSync(path.join(EN_DIR, `${shard}.json`), 'utf8')) as Record<string, string>
    dicts.set(shard, raw)
    for (const val of new Set(Object.values(raw))) {
      valueCounts.set(val, (valueCounts.get(val) ?? 0) + 1)
    }
  }

  const out = {} as Record<EnShard, string[]>
  for (const shard of ALL_SHARDS) {
    const dict = dicts.get(shard)!
    const uniqueValues = Object.values(dict).filter(
      (v) =>
        valueCounts.get(v) === 1 &&
        v.length >= 16 &&
        v.length <= 80 &&
        /^[A-Za-z0-9 ,.&:/()'-]+$/.test(v),
    )
    out[shard] = uniqueValues.slice(0, 3)
    if (out[shard].length === 0) {
      throw new Error(`Failed to find unique English sentinel values for shard: ${shard}`)
    }
  }
  return out
}

const SHARD_SENTINELS = loadShardSentinels()
const SHARD_URL_RE =
  /(?:\/assets\/(core|system|cc|monitor|im|ai|bpm|ticket|mobile)-[A-Za-z0-9_-]+\.js|\/src\/i18n\/en\/(core|system|cc|monitor|im|ai|bpm|ticket|mobile)\.json)(?:$|\?)/

interface AssetTracker {
  loadedShards: Set<EnShard>
  failedAssets: string[]
  flushPending: () => Promise<void>
}

function attachAssetTracker(page: Page): AssetTracker {
  const loadedShards = new Set<EnShard>()
  const failedAssets: string[] = []
  const pending: Promise<void>[] = []

  const onResponse = (res: Response) => {
    const url = res.url()
    const status = res.status()

    if (status >= 400 && !/favicon\.ico(?:$|\?)/.test(url)) {
      failedAssets.push(`${status} ${url}`)
      return
    }

    const m = url.match(SHARD_URL_RE)
    if (!m || status >= 400) return

    const shard = (m[1] || m[2]) as EnShard
    const task = res
      .text()
      .then((body) => {
        if (SHARD_SENTINELS[shard].some((sentinel) => body.includes(sentinel))) {
          loadedShards.add(shard)
        }
      })
      .catch(() => {
        // Ignore transient body-read aborts if navigation occurred concurrently.
      })
    pending.push(task)
  }

  page.on('response', onResponse)
  page.on('requestfailed', (req) => {
    const url = req.url()
    if (/favicon\.ico(?:$|\?)/.test(url)) return
    const reason = req.failure()?.errorText ?? 'unknown'
    // Ignore browser-cancelled requests triggered by immediate page navigation/unload.
    if (reason === 'net::ERR_ABORTED') return
    failedAssets.push(`FAILED(${reason}) ${url}`)
  })

  return {
    loadedShards,
    failedAssets,
    flushPending: async () => {
      await Promise.allSettled(pending.splice(0))
    },
  }
}

async function installZeroBackendGuards(page: Page, backendRequests: string[]) {
  await page.route(/\/(?:api\/|im\/(?:ws|widget))/, (route) => {
    backendRequests.push(route.request().url())
    return route.abort()
  })
  await page.route(/\/im\//, (route) => {
    const type = route.request().resourceType()
    if (type === 'document' || type === 'script' || type === 'stylesheet' || type === 'font' || type === 'image') {
      return route.continue()
    }
    backendRequests.push(route.request().url())
    return route.abort()
  })
  await page.route(/^https?:\/\/[^/]+(?::3003\/|\/jaeger(?:\/|$))/, (route) => route.abort())
  await page.routeWebSocket('**/*', (socket) => {
    backendRequests.push(socket.url())
    socket.close()
  })
}

async function collectVisibleChromeCjkLeaks(page: Page, isMobile: boolean): Promise<string[]> {
  return page.evaluate((mobile) => {
    const CJK_RE = /[\u3400-\u4dbf\u4e00-\u9fff\uf900-\ufaff]/
    const leaks: string[] = []
    const seen = new Set<string>()

    const isVisible = (el: Element): boolean => {
      const style = window.getComputedStyle(el)
      if (style.display === 'none' || style.visibility === 'hidden' || Number(style.opacity) === 0) {
        return false
      }
      const rect = el.getBoundingClientRect()
      return rect.width > 0 && rect.height > 0
    }

    const isFixtureDataElement = (el: Element): boolean => {
      // Exclude language toggles (intentionally display "中文" when English is active),
      // user/tenant fixture pickers, and data row containers that display Chinese demo records.
      if (el.closest('.app-lang-trigger, [aria-label="Switch language"]')) return true
      if (el.closest('.tenant-switcher, .user-trigger, .user-drop-menu, .app-user-btn, .app-user-trigger')) return true
      if (el.closest('tbody, .ant-table-tbody, .ant-list-item, .ant-timeline-item-content')) return true
      if (el.closest('.ant-select-dropdown, .ant-tooltip, .ant-popover')) return true
      return false
    }

    const record = (label: string, text: string) => {
      const clean = text.replace(/\s+/g, ' ').trim()
      if (!clean || !CJK_RE.test(clean)) return
      const key = `${label} => ${clean}`
      if (!seen.has(key)) {
        seen.add(key)
        leaks.push(key)
      }
    }

    const chromeSelectors = mobile
      ? [
          '.m-topbar h1, .m-topbar button, .m-tabbar button, .m-tabbar [role="tab"]',
          '[role="tab"], .ant-tabs-tab-btn, .ant-segmented-item-label',
          'input[placeholder], textarea[placeholder]',
        ]
      : [
          '.ant-layout-sider .ant-menu-title-content, .ant-layout-sider .ant-menu-item-group-title',
          '.app-header .ant-breadcrumb, .app-header .app-search-hint, .app-header .app-mobile-title',
          'thead th, [role="columnheader"]',
          '[role="tab"], .ant-tabs-tab-btn, .ant-segmented-item-label',
          '.ant-form-item-label > label',
          'main h1, main h2, .login-shell h1, .login-shell h2',
          '.ant-page-header-heading-title, .ant-card-head-title',
          'input[placeholder], textarea[placeholder]',
          'button:not(.app-lang-trigger)',
        ]

    for (const selector of chromeSelectors) {
      for (const el of document.querySelectorAll(selector)) {
        if (!isVisible(el) || isFixtureDataElement(el)) continue
        if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
          if (el.placeholder) record(`${selector}[placeholder]`, el.placeholder)
          continue
        }
        // Skip buttons that belong to IM conversation list / fixture cards / demo items
        if (
          selector.startsWith('button') &&
          el.closest('.im-conv-list, .im-session-list, .im-desk-list, .ant-card-body')
        ) {
          continue
        }
        // Skip card head titles or headings that display a demo entity title rather than static UI chrome
        const text = ((el as HTMLElement).innerText || el.textContent || '').replace(/\s+/g, ' ').trim()
        // SSO provider buttons render translated "Sign in with <provider_name>" where provider_name is fixture data.
        if (selector.startsWith('button') && /^Sign in with\s+/i.test(text)) continue
        record(selector, text)
      }
    }

    return leaks
  }, isMobile)
}

interface EnRouteCase {
  route: string
  expectedShards: EnShard[]
  isMobile?: boolean
  assertEnglishContent: (page: Page) => Promise<void>
}

const EN_ROUTE_CASES: EnRouteCase[] = [
  {
    route: '/dashboard',
    expectedShards: ['core'],
    assertEnglishContent: async (page) => {
      const sider = page.locator('.ant-layout-sider')
      for (const group of ['System', 'Messages', 'Logs & Audits', 'System Tools', 'Operations Monitoring', 'AI', 'IM', 'CC', 'Approval Center']) {
        await expect(sider.locator('.ant-menu-submenu-title', { hasText: group }).first()).toBeVisible()
      }
      await expect(page.locator('.app-lang-trigger')).toContainText('中文')
    },
  },
  {
    route: '/system/user',
    expectedShards: ['core', 'system'],
    assertEnglishContent: async (page) => {
      await expect(page.getByRole('columnheader', { name: 'User', exact: true })).toBeVisible()
      await expect(page.getByPlaceholder(/Search username/i)).toBeVisible()
    },
  },
  {
    route: '/ticket',
    expectedShards: ['core', 'ticket'],
    assertEnglishContent: async (page) => {
      await expect(page.getByRole('tab', { name: /Analytics/i }).or(page.getByText('Analytics', { exact: true }))).toBeVisible()
    },
  },
  {
    route: '/im/desk',
    expectedShards: ['core', 'im', 'ticket'],
    assertEnglishContent: async (page) => {
      await expect(page.locator('main').first()).toContainText(/Smart Customer Service|Conversations|Online|Queue|Stats/i)
    },
  },
  {
    route: '/ai/agents',
    expectedShards: ['core', 'ai'],
    assertEnglishContent: async (page) => {
      await expect(page.locator('main').first()).toContainText(/Agent|Approvals|Triggers|Evaluations/i)
    },
  },
  {
    route: '/cc/calls',
    expectedShards: ['core', 'cc'],
    assertEnglishContent: async (page) => {
      await expect(page.locator('thead').first()).toContainText(/Caller|Callee|Duration|Status|Direction/i)
    },
  },
  {
    route: '/bpm/tasks',
    expectedShards: ['core', 'bpm'],
    assertEnglishContent: async (page) => {
      await expect(page.locator('main').first()).toContainText(/Tasks|Pending|Approval|Process/i)
    },
  },
  {
    route: '/monitor/gateway',
    expectedShards: ['core', 'monitor'],
    assertEnglishContent: async (page) => {
      await expect(page.locator('main').first()).toContainText(/Gateway|Routes|Traffic|Alerts/i)
    },
  },
  {
    route: '/m',
    expectedShards: ['core', 'mobile'],
    isMobile: true,
    assertEnglishContent: async (page) => {
      const tabbar = page.locator('.m-tabbar')
      await expect(tabbar).toBeVisible()
      for (const tab of ['Snapshot', 'Workbench', 'Messages', 'Mine']) {
        await expect(tabbar).toContainText(tab)
      }
      await expect(page.locator('.m-topbar')).toContainText('Sign out')
    },
  },
]

test('Demo mode English locale loads all 9 en/ shards on demand across 10 core routes with zero CJK chrome leaks', async ({ page }) => {
  test.setTimeout(150_000)
  await page.setViewportSize({ width: 1440, height: 900 })

  const pageErrors: string[] = []
  const backendRequests: string[] = []
  page.on('pageerror', (err) => pageErrors.push(`${page.url()}: ${err.message}`))
  await installZeroBackendGuards(page, backendRequests)
  const tracker = attachAssetTracker(page)

  // Cold-start in English locale before first load.
  await page.addInitScript(() => {
    window.localStorage.setItem('app_locale', 'en')
  })

  // 1. /login — core shard only, English login form & demo badge, zero domain shards fetched yet.
  const loginResp = await page.goto('login', { waitUntil: 'domcontentloaded' })
  expect(loginResp?.status()).toBe(200)
  await expect(page.locator('html')).toHaveAttribute('lang', 'en')
  await expect(page.getByText('Demo Mode · Frontend Mock Data · Sign in with any account')).toBeVisible({ timeout: 20_000 })
  await expect(page.getByRole('img', { name: 'Image Captcha', exact: true })).toBeVisible()
  await tracker.flushPending()

  expect(tracker.loadedShards.has('core'), 'core en shard must load on /login').toBe(true)
  for (const unvisited of ALL_SHARDS.filter((s) => s !== 'core')) {
    expect(tracker.loadedShards.has(unvisited), `${unvisited} shard must not load eagerly on /login`).toBe(false)
  }

  const allRouteLeaks: Record<string, string[]> = {}
  const loginLeaks = await collectVisibleChromeCjkLeaks(page, false)
  if (loginLeaks.length) allRouteLeaks['/login'] = loginLeaks

  // Sign in using English placeholders.
  await page.getByPlaceholder('Username').fill('demo-release')
  await page.getByPlaceholder('Password', { exact: true }).fill('demo-only')
  await page.getByPlaceholder('Verification Code').fill('1234')
  await page.locator('form button[type="submit"]').click()
  await expect(page).toHaveURL(/\/gopherforge\/dashboard$/, { timeout: 20_000 })

  // 2..10. Visit all remaining 9 routes covering all 9 en/ shards.
  for (const item of EN_ROUTE_CASES) {
    if (item.isMobile) {
      await page.setViewportSize({ width: 390, height: 844 })
    } else {
      await page.setViewportSize({ width: 1440, height: 900 })
    }

    if (item.route !== '/dashboard') {
      const resp = await page.goto(item.route.replace(/^\/+/, ''), { waitUntil: 'domcontentloaded' })
      if (resp) {
        expect(resp.status(), `HTTP status on ${item.route}`).toBeLessThan(400)
      }
    }

    await expect(page.locator('html')).toHaveAttribute('lang', 'en')
    await page.waitForFunction(() => {
      const root = document.getElementById('root')
      return Boolean(root && (root.innerText || '').trim().length > 12)
    }, { timeout: 15_000 })
    await page.waitForTimeout(250)
    await tracker.flushPending()

    await expect(page.getByText('页面渲染异常'), `ErrorBoundary on ${item.route}`).toHaveCount(0)
    await expect(page.getByText('Something went wrong'), `English ErrorBoundary on ${item.route}`).toHaveCount(0)

    await item.assertEnglishContent(page)

    for (const shard of item.expectedShards) {
      expect(
        tracker.loadedShards.has(shard),
        `Expected en/${shard}.json shard chunk to load on ${item.route}; loaded=[${[...tracker.loadedShards].join(', ')}]`,
      ).toBe(true)
    }

    const leaks = await collectVisibleChromeCjkLeaks(page, Boolean(item.isMobile))
    if (leaks.length) allRouteLeaks[item.route] = leaks
  }

  expect(allRouteLeaks, 'Unexpected CJK chrome leaks across EN routes').toEqual({})

  // Confirm every single one of the 9 en/ shards was exercised.
  expect([...tracker.loadedShards].sort()).toEqual([...ALL_SHARDS].sort())
  expect(pageErrors, 'Uncaught pageerror exceptions in EN mode').toEqual([])
  expect(tracker.failedAssets, 'Failed static asset or en/ shard requests').toEqual([])
  expect(backendRequests, 'Leaked backend requests in Demo EN mode').toEqual([])
})

test('Demo mode zh default loads zero en/ shards until runtime locale toggle switches cleanly to en and back', async ({ page }) => {
  test.setTimeout(60_000)
  await page.setViewportSize({ width: 1440, height: 900 })

  const pageErrors: string[] = []
  const backendRequests: string[] = []
  page.on('pageerror', (err) => pageErrors.push(`${page.url()}: ${err.message}`))
  await installZeroBackendGuards(page, backendRequests)
  const tracker = attachAssetTracker(page)

  // Clean zh start (only clear once per session so reloads would keep choice).
  await page.addInitScript(() => {
    if (!sessionStorage.getItem('__en_e2e_zh_init')) {
      sessionStorage.setItem('__en_e2e_zh_init', '1')
      window.localStorage.removeItem('app_locale')
    }
  })

  await page.goto('login', { waitUntil: 'domcontentloaded' })
  await expect(page.getByRole('img', { name: '图形验证码', exact: true })).toBeVisible({ timeout: 20_000 })
  await page.getByPlaceholder('用户名').fill('demo-release')
  await page.getByPlaceholder('密码', { exact: true }).fill('demo-only')
  await page.getByPlaceholder('验证码').fill('1234')
  await page.locator('form button[type="submit"]').click()
  await expect(page).toHaveURL(/\/gopherforge\/dashboard$/, { timeout: 20_000 })
  await expect(page.locator('.app-lang-trigger')).toBeVisible({ timeout: 15_000 })

  await page.goto('system/user', { waitUntil: 'domcontentloaded' })
  await expect(page.getByRole('columnheader', { name: '用户', exact: true })).toBeVisible()
  await tracker.flushPending()

  // Zero EN shards downloaded in Chinese mode!
  expect([...tracker.loadedShards], 'zh mode must download zero en/ shards').toEqual([])
  await expect(page.locator('.app-lang-trigger')).toContainText('EN')

  // Switch to English at runtime via UI toggle.
  await page.locator('.app-lang-trigger').click()
  await expect(page.locator('html')).toHaveAttribute('lang', 'en')
  await expect(page.locator('.app-lang-trigger')).toContainText('中文')
  await expect(page.getByRole('columnheader', { name: 'User', exact: true })).toBeVisible()
  await tracker.flushPending()

  expect(tracker.loadedShards.has('core')).toBe(true)
  expect(tracker.loadedShards.has('system')).toBe(true)

  // Toggle back to Chinese cleanly.
  await page.locator('.app-lang-trigger').click()
  await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN')
  await expect(page.locator('.app-lang-trigger')).toContainText('EN')
  await expect(page.getByRole('columnheader', { name: '用户', exact: true })).toBeVisible()

  expect(pageErrors).toEqual([])
  expect(tracker.failedAssets).toEqual([])
  expect(backendRequests).toEqual([])
})
