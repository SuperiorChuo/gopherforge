import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { expect, test, type Page, type Response } from '@playwright/test'
import { STORAGE_STATE } from './global-setup'

// Full-stack CI English-locale smoke E2E: switches locale to English via the UI toggle
// against the live gateway, traverses 9 core routes spanning all 9 en/*.json shards,
// verifies zero pageerror, zero failed asset/shard fetches, proper English chrome, and
// restores Chinese locale cleanly at the end.
test.use({ storageState: STORAGE_STATE })

type EnShard =
  | 'core'
  | 'system'
  | 'ticket'
  | 'bpm'
  | 'im'
  | 'ai'
  | 'cc'
  | 'monitor'
  | 'mobile'

const ALL_SHARDS: readonly EnShard[] = [
  'core',
  'system',
  'ticket',
  'bpm',
  'im',
  'ai',
  'cc',
  'monitor',
  'mobile',
]

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const EN_DIR = path.resolve(__dirname, '../src/i18n/en')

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
const STATIC_ASSET_RE =
  /(?:\/assets\/|\/src\/i18n\/en\/|\.(?:js|mjs|css|json|woff2?)(?:$|\?))/

interface AssetTracker {
  loadedShards: Set<EnShard>
  failedAssets: string[]
  flushPending: () => Promise<void>
}

function attachAssetTracker(page: Page): AssetTracker {
  const loadedShards = new Set<EnShard>()
  const failedAssets: string[] = []
  const pending: Promise<void>[] = []

  const isTrackedAsset = (url: string): boolean => {
    if (/\/api\//.test(url) || /favicon\.ico(?:$|\?)/.test(url)) return false
    return STATIC_ASSET_RE.test(url)
  }

  const onResponse = (res: Response) => {
    const url = res.url()
    const status = res.status()

    if (status >= 400 && isTrackedAsset(url)) {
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
        // Ignore transient aborts when navigation occurs concurrently.
      })
    pending.push(task)
  }

  page.on('response', onResponse)
  page.on('requestfailed', (req) => {
    const url = req.url()
    if (!isTrackedAsset(url)) return
    const reason = req.failure()?.errorText ?? 'unknown'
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

    const isExcluded = (el: Element): boolean => {
      if (el.closest('.app-lang-trigger, [aria-label="Switch language"]')) return true
      if (el.closest('.tenant-switcher, .user-trigger, .user-drop-menu, .app-user-btn, .app-user-trigger')) return true
      if (el.closest('tbody, .ant-table-tbody, .ant-list-item, .ant-timeline-item-content')) return true
      if (el.closest('.ant-select-dropdown, .ant-tooltip, .ant-popover')) return true
      return false
    }

    const chromeSelectors = mobile
      ? [
          '.m-topbar h1, .m-topbar button, .m-tabbar button, .m-tabbar [role="tab"]',
          '[role="tab"], .ant-tabs-tab-btn, .ant-segmented-item-label',
        ]
      : [
          '.ant-layout-sider .ant-menu-title-content, .ant-layout-sider .ant-menu-item-group-title',
          '.app-header .ant-breadcrumb, .app-header .app-search-hint',
          'thead th, [role="columnheader"]',
          '[role="tab"], .ant-tabs-tab-btn, .ant-segmented-item-label',
        ]

    for (const selector of chromeSelectors) {
      for (const el of document.querySelectorAll(selector)) {
        if (!isVisible(el) || isExcluded(el)) continue
        const text = ((el as HTMLElement).innerText || el.textContent || '').replace(/\s+/g, ' ').trim()
        if (!text || !CJK_RE.test(text)) continue
        const key = `${selector} => ${text}`
        if (!seen.has(key)) {
          seen.add(key)
          leaks.push(key)
        }
      }
    }

    return leaks
  }, isMobile)
}

interface RouteCheck {
  path: string
  expectedShards: EnShard[]
  isMobile?: boolean
  verify: (page: Page) => Promise<void>
}

const CORE_ROUTES: RouteCheck[] = [
  {
    path: '/dashboard',
    expectedShards: ['core'],
    verify: async (page) => {
      const sider = page.locator('.ant-layout-sider')
      for (const group of ['System', /^(?:Operations|System) Monitoring$/, 'AI', 'IM', 'CC', 'Approval Center']) {
        await expect(sider.locator('.ant-menu-submenu-title', { hasText: group }).first()).toBeVisible()
      }
      await expect(page.locator('.app-lang-trigger')).toContainText('中文')
    },
  },
  {
    path: '/system/user',
    expectedShards: ['core', 'system'],
    verify: async (page) => {
      await expect(page.getByRole('columnheader', { name: 'User', exact: true })).toBeVisible()
      await expect(page.getByPlaceholder(/Search username/i)).toBeVisible()
    },
  },
  {
    path: '/ticket',
    expectedShards: ['core', 'ticket'],
    verify: async (page) => {
      await expect(page.locator('main').first()).toContainText(/Tickets|Analytics|Create|Priority/i)
    },
  },
  {
    path: '/bpm/tasks',
    expectedShards: ['core', 'bpm'],
    verify: async (page) => {
      await expect(page.locator('main').first()).toContainText(/Tasks|Pending|Approval|Process/i)
    },
  },
  {
    path: '/im/desk',
    expectedShards: ['core', 'im', 'ticket'],
    verify: async (page) => {
      await expect(page.locator('main').first()).toContainText(/Smart Customer Service|Conversations|Online|Queue|Stats/i)
    },
  },
  {
    path: '/ai/agents',
    expectedShards: ['core', 'ai'],
    verify: async (page) => {
      await expect(page.locator('main').first()).toContainText(/Agent|Approvals|Triggers|Evaluations/i)
    },
  },
  {
    path: '/cc/calls',
    expectedShards: ['core', 'cc'],
    verify: async (page) => {
      await expect(page.locator('main').first()).toContainText(/Caller|Callee|Duration|Status|Direction|Call/i)
    },
  },
  {
    path: '/monitor/gateway',
    expectedShards: ['core', 'monitor'],
    verify: async (page) => {
      await expect(page.locator('main').first()).toContainText(/Gateway|Routes|Traffic|Alerts/i)
    },
  },
  {
    path: '/m',
    expectedShards: ['core', 'mobile'],
    isMobile: true,
    verify: async (page) => {
      const tabbar = page.locator('.m-tabbar')
      await expect(tabbar).toBeVisible()
      for (const tab of ['Snapshot', 'Workbench', 'Messages', 'Mine']) {
        await expect(tabbar).toContainText(tab)
      }
      await expect(page.locator('.m-topbar')).toContainText('Sign out')
    },
  },
]

test.describe('English locale full-stack smoke', () => {
  test('switches to English via UI toggle, traverses all 9 en/ shards cleanly, and restores Chinese locale', async ({ page }) => {
    test.setTimeout(150_000)
    await page.setViewportSize({ width: 1440, height: 900 })

    const pageErrors: string[] = []
    page.on('pageerror', (err) => pageErrors.push(`${page.url()}: ${err.message}`))
    const tracker = attachAssetTracker(page)

    // Start from default zh once per browser session so subsequent navigations retain the toggled locale.
    await page.addInitScript(() => {
      if (!sessionStorage.getItem('__en_smoke_clean')) {
        sessionStorage.setItem('__en_smoke_clean', '1')
        window.localStorage.removeItem('app_locale')
      }
    })

    try {
      // 1. Load /dashboard in default zh and switch to English via UI locale toggle.
      const dashResp = await page.goto('/dashboard', { waitUntil: 'domcontentloaded' })
      if (dashResp) expect(dashResp.status()).toBeLessThan(400)
      await expect(page).not.toHaveURL(/\/login/)

      const langTrigger = page.locator('.app-lang-trigger')
      await expect(langTrigger).toBeVisible({ timeout: 15_000 })
      await expect(langTrigger).toContainText('EN')
      await langTrigger.click()

      await expect(page.locator('html')).toHaveAttribute('lang', 'en')
      await expect(langTrigger).toContainText('中文')
      expect(await page.evaluate(() => window.localStorage.getItem('app_locale'))).toBe('en')

      // 2. Traverse all 9 core routes spanning every en/*.json shard.
      for (const item of CORE_ROUTES) {
        if (item.isMobile) {
          await page.setViewportSize({ width: 390, height: 844 })
        } else {
          await page.setViewportSize({ width: 1440, height: 900 })
        }

        if (item.path !== '/dashboard') {
          const resp = await page.goto(item.path, { waitUntil: 'domcontentloaded' })
          if (resp) {
            expect(resp.status(), `HTTP status on ${item.path}`).toBeLessThan(400)
          }
        }

        await expect(page, `Unexpected redirect on ${item.path}`).not.toHaveURL(/\/(?:login|403|404|500)(?:$|\?)/)
        await expect(page.locator('html')).toHaveAttribute('lang', 'en')
        await page.waitForFunction(() => {
          const root = document.getElementById('root')
          return Boolean(root && (root.innerText || '').trim().length > 12)
        }, { timeout: 15_000 })
        await page.waitForTimeout(250)
        await tracker.flushPending()

        await expect(page.getByText('页面渲染异常'), `ErrorBoundary on ${item.path}`).toHaveCount(0)
        await expect(page.getByText('Something went wrong'), `English ErrorBoundary on ${item.path}`).toHaveCount(0)

        await item.verify(page)

        for (const shard of item.expectedShards) {
          expect(
            tracker.loadedShards.has(shard),
            `Expected en/${shard}.json shard chunk to load on ${item.path}; loaded=[${[...tracker.loadedShards].join(', ')}]`,
          ).toBe(true)
        }

        const leaks = await collectVisibleChromeCjkLeaks(page, Boolean(item.isMobile))
        expect(leaks, `Unexpected CJK chrome leaks on ${item.path}`).toEqual([])
      }

      expect([...tracker.loadedShards].sort()).toEqual([...ALL_SHARDS].sort())

      // 3. Restore Chinese locale cleanly via UI toggle.
      await page.setViewportSize({ width: 1440, height: 900 })
      await page.goto('/dashboard', { waitUntil: 'domcontentloaded' })
      await expect(page.locator('.app-lang-trigger')).toContainText('中文')
      await page.locator('.app-lang-trigger').click()
      await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN')
      await expect(page.locator('.app-lang-trigger')).toContainText('EN')
      expect(await page.evaluate(() => window.localStorage.getItem('app_locale'))).toBe('zh')
      await expect(page.getByRole('menuitem', { name: /系统管理/ }).first()).toBeVisible()

      expect(pageErrors, 'Uncaught pageerror exceptions across EN routes').toEqual([])
      expect(tracker.failedAssets, 'Failed asset or en/ shard requests').toEqual([])
    } finally {
      await page
        .evaluate(() => {
          window.localStorage.removeItem('app_locale')
        })
        .catch(() => {})
    }
  })
})
