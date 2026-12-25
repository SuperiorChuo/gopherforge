import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { chromium } from '../../microservices/web/node_modules/playwright/index.mjs'

const host = '127.0.0.1'
const port = 4177
const origin = `http://${host}:${port}`
const base = `${origin}/gopherforge/docs`
const server = spawn(process.execPath, ['node_modules/vitepress/bin/vitepress.js', 'preview', '--host', host, '--port', String(port)], {
  cwd: new URL('..', import.meta.url),
  detached: process.platform !== 'win32',
  stdio: 'ignore',
})

const stopServer = () => {
  if (!server.pid) return
  try {
    if (process.platform === 'win32') server.kill('SIGTERM')
    else process.kill(-server.pid, 'SIGTERM')
  } catch {
    // The preview process may already have exited.
  }
}

const waitForServer = async () => {
  for (let attempt = 0; attempt < 60; attempt += 1) {
    try {
      const response = await fetch(`${base}/`)
      if (response.ok) return
    } catch {
      // Preview is still starting.
    }
    await new Promise(resolve => setTimeout(resolve, 250))
  }
  throw new Error('VitePress preview did not become ready')
}

const cases = [
  { name: 'zh-home-dark-desktop', path: '/', width: 1280, height: 900, scheme: 'dark', home: true },
  { name: 'zh-home-light-mobile', path: '/', width: 390, height: 844, scheme: 'light', home: true },
  { name: 'zh-home-dark-320', path: '/', width: 320, height: 740, scheme: 'dark', home: true },
  { name: 'zh-home-light-655', path: '/', width: 655, height: 840, scheme: 'light', home: true },
  { name: 'en-home-dark-656', path: '/en/', width: 656, height: 840, scheme: 'dark', home: true },
  { name: 'en-home-light-768', path: '/en/', width: 768, height: 1024, scheme: 'light', home: true },
  { name: 'en-home-dark-1024', path: '/en/', width: 1024, height: 768, scheme: 'dark', home: true },
  { name: 'en-home-light-desktop', path: '/en/', width: 1280, height: 900, scheme: 'light', home: true },
  { name: 'en-home-dark-mobile', path: '/en/', width: 390, height: 844, scheme: 'dark', home: true },
  { name: 'zh-doc-light-desktop', path: '/guide/getting-started.html', width: 1280, height: 900, scheme: 'light', home: false },
  { name: 'zh-doc-dark-wide', path: '/guide/getting-started.html', width: 1440, height: 900, scheme: 'dark', home: false },
  { name: 'zh-doc-light-768', path: '/reference/database.html', width: 768, height: 1024, scheme: 'light', home: false, checkTable: true },
  { name: 'zh-doc-dark-1024', path: '/modules/', width: 1024, height: 768, scheme: 'dark', home: false, checkTable: true },
  { name: 'en-doc-dark-mobile', path: '/en/guide/getting-started.html', width: 390, height: 844, scheme: 'dark', home: false },
  { name: 'en-doc-light-320', path: '/en/modules/observability.html', width: 320, height: 740, scheme: 'light', home: false },
  { name: 'zh-doc-arch-dark', path: '/guide/architecture.html', width: 1280, height: 900, scheme: 'dark', home: false, checkArchFrame: true },
  { name: 'zh-doc-cc-dark', path: '/modules/cc.html', width: 1280, height: 900, scheme: 'dark', home: false, checkTable: true },
  { name: 'zh-doc-ai-dark', path: '/modules/ai.html', width: 1280, height: 900, scheme: 'dark', home: false, checkTable: true },
  { name: 'en-doc-im-light', path: '/en/modules/im.html', width: 1280, height: 900, scheme: 'light', home: false, checkTable: true },
  { name: 'en-doc-k8s-light', path: '/en/reference/kubernetes.html', width: 1280, height: 900, scheme: 'light', home: false, checkTable: true },
  { name: 'zh-doc-ticket-dark', path: '/modules/ticket.html', width: 1280, height: 900, scheme: 'dark', home: false, checkTable: true },
  { name: 'en-doc-notify-light', path: '/en/modules/notify.html', width: 1280, height: 900, scheme: 'light', home: false, checkTable: true },
  { name: 'zh-doc-rls-dark', path: '/guide/database-tenancy.html', width: 1280, height: 900, scheme: 'dark', home: false, checkTable: true },
  { name: 'en-doc-security-light', path: '/en/guide/security-dev.html', width: 1280, height: 900, scheme: 'light', home: false, checkTable: true },
  { name: 'zh-doc-bpm-dark', path: '/modules/bpm.html', width: 1280, height: 900, scheme: 'dark', home: false, checkTable: true },
  { name: 'en-doc-system-light', path: '/en/modules/system.html', width: 1280, height: 900, scheme: 'light', home: false, checkTable: true },
  { name: 'zh-doc-file-dark', path: '/modules/file.html', width: 1280, height: 900, scheme: 'dark', home: false, checkTable: true },
  { name: 'en-doc-excel-light', path: '/en/modules/excel.html', width: 1280, height: 900, scheme: 'light', home: false, checkTable: true },
  { name: 'zh-doc-auth-dark', path: '/modules/auth.html', width: 1280, height: 900, scheme: 'dark', home: false, checkTable: true },
  { name: 'en-doc-rbac-light', path: '/en/modules/rbac.html', width: 1280, height: 900, scheme: 'light', home: false, checkTable: true },
  { name: 'zh-doc-tenant-dark', path: '/modules/tenant.html', width: 1280, height: 900, scheme: 'dark', home: false, checkTable: true },
  { name: 'en-doc-audit-light', path: '/en/modules/audit.html', width: 1280, height: 900, scheme: 'light', home: false, checkTable: true },
  { name: 'zh-doc-observability-dark', path: '/modules/observability.html', width: 1280, height: 900, scheme: 'dark', home: false, checkTable: true },
  { name: 'en-doc-codegen-light', path: '/en/modules/codegen.html', width: 1280, height: 900, scheme: 'light', home: false, checkTable: true },
  { name: 'zh-404-dark', path: '/non-existent-page-404', width: 1280, height: 900, scheme: 'dark', home: false, expect404: true },
  { name: 'en-404-light', path: '/en/non-existent-page-404', width: 390, height: 844, scheme: 'light', home: false, expect404: true },
]

const launchBrowser = async () => {
  const channel = process.env.PLAYWRIGHT_CHANNEL
  if (channel) return chromium.launch({ headless: true, channel })
  try {
    return await chromium.launch({ headless: true })
  } catch (error) {
    if (String(error?.message).includes("Executable doesn't exist")) {
      return chromium.launch({ headless: true, channel: 'chrome' })
    }
    throw error
  }
}

const checkMobileMenu = async (page, entry) => {
  const menu = page.locator('button.VPNavBarHamburger')
  assert.ok(await menu.isVisible(), entry.name + ': mobile menu trigger')
  await menu.click()
  await page.locator('.VPNavScreen a').first().waitFor({ state: 'visible' })
  assert.equal(await menu.getAttribute('aria-expanded'), 'true', entry.name + ': menu expanded')
  await menu.click()
  await page.locator('.VPNavScreen').waitFor({ state: 'hidden' })
  assert.equal(await menu.getAttribute('aria-expanded'), 'false', entry.name + ': menu closed')
}

const checkHome = async (page, entry) => {
  const { name, scheme, path } = entry
  const release = page.locator('.gf-hero .release-version')
  const releaseText = await release.innerText()
  assert.ok(releaseText.includes(path === '/' ? '查看版本更新' : 'Release notes'), name + ': release label')
  const tag = releaseText.match(/v\d+\.\d+\.\d+/)?.[0]
  assert.ok(tag, name + ': release tag')
  assert.equal(await release.getAttribute('href'), 'https://github.com/SuperiorChuo/gopherforge/releases/tag/' + tag)
  assert.equal(await page.locator('.journey-cards a:visible').count(), 3, name + ': guide links')

  const buttons = page.locator('.service-switch button')
  const services = page.locator('.service-grid a:visible')
  const core = await services.allTextContents()
  assert.equal(await buttons.first().getAttribute('aria-pressed'), 'true', name + ': platform selected')
  assert.equal(core.length, 7, name + ': platform services')
  await buttons.nth(1).click()
  assert.equal(await buttons.nth(1).getAttribute('aria-pressed'), 'true', name + ': engines selected')
  const engines = await services.allTextContents()
  assert.equal(engines.length, 5, name + ': business engines')
  assert.equal(new Set([...core, ...engines]).size, 12, name + ': distinct services')
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth === document.documentElement.clientWidth),
    name + ': horizontal overflow after switching services')
  await buttons.first().click()
  assert.deepEqual(await services.allTextContents(), core, name + ': platform services restored')

  await page.locator('.command-list summary').click()
  assert.equal(await page.locator('.terminal-command code:visible').count(), 3, name + ': commands expanded')
  assert.equal(await page.locator('.terminal-command button.cmd-copy:visible').count(), 3, name + ': copy buttons visible')
  await page.locator('.terminal-command button.cmd-copy').first().click()
  const screenshot = page.locator('.showcase-frame img')
  await screenshot.scrollIntoViewIfNeeded()
  await screenshot.evaluate(image => image.decode())
  const file = scheme === 'dark' ? 'dashboard.png' : 'dashboard-light.png'
  assert.equal(await screenshot.getAttribute('src'), '/gopherforge/docs/screenshots/' + file, name + ': themed screenshot')
  const imgSize = await screenshot.evaluate(image => ({ w: image.naturalWidth, h: image.naturalHeight }))
  assert.ok(imgSize.w >= 1024 && Math.abs(imgSize.w / imgSize.h - 1.6) < 0.01,
    `${name}: screenshot loaded (${imgSize.w}x${imgSize.h})`)
}

let browser
try {
  await waitForServer()
  browser = await launchBrowser()
  const results = []
  for (const entry of cases) {
    const context = await browser.newContext({
      viewport: { width: entry.width, height: entry.height },
      colorScheme: entry.scheme,
      reducedMotion: 'reduce',
    })
    const page = await context.newPage()
    const issues = []
    page.on('console', message => {
      if (['error', 'warning'].includes(message.type())) issues.push(`${message.type()}: ${message.text()}`)
    })
    page.on('pageerror', error => issues.push(`pageerror: ${error.message}`))
    const response = await page.goto(`${base}${entry.path}`, { waitUntil: 'networkidle', timeout: 60_000 })
    if (entry.expect404) {
      assert.equal(response?.status(), 404, `${entry.name}: HTTP 404 status`)
      await page.locator('.gf-not-found').waitFor({ state: 'visible', timeout: 10_000 })
      const heading = await page.locator('.gf-not-found h1').innerText()
      assert.equal(heading.trim(), entry.path.startsWith('/en/') ? 'Page not found' : '页面未找到', `${entry.name}: localized 404 heading`)
      const primaryHref = await page.locator('.gf-not-found a.gf-nf-primary').getAttribute('href')
      assert.equal(primaryHref, entry.path.startsWith('/en/') ? '/gopherforge/docs/en/' : '/gopherforge/docs/', `${entry.name}: localized home recovery link`)
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
      assert.equal(overflow, 0, `${entry.name}: horizontal overflow`)
      const unexpectedIssues = issues.filter(msg => !msg.includes('status of 404'))
      assert.deepEqual(unexpectedIssues, [], `${entry.name}: unexpected console/page errors`)
      results.push({ name: entry.name, clientWidth: entry.width })
      await context.close()
      continue
    }
    assert.equal(response?.status(), 200, `${entry.name}: HTTP status`)
    if (entry.width <= 655) await checkMobileMenu(page, entry)
    if (entry.home) await checkHome(page, entry)
    if (entry.checkArchFrame) {
      const iframe = page.locator('iframe.architecture-demo__frame')
      await iframe.scrollIntoViewIfNeeded()
      const frame = page.frameLocator('iframe.architecture-demo__frame')
      await frame.locator('svg#arch-svg .node-group').first().waitFor({ state: 'visible', timeout: 15_000 })
      const classicCount = await frame.locator('svg#arch-svg .node-group').count()
      assert.ok(classicCount >= 20, entry.name + ': classic architecture nodes rendered')
      await frame.locator('#mode-allinone').click()
      assert.equal(await frame.locator('#mode-allinone').getAttribute('aria-pressed'), 'true', entry.name + ': allinone toggle')
      await frame.locator('.node-group[data-id="allinone-core"]').click()
      await frame.locator('#inspector.open').waitFor({ state: 'visible' })
      await frame.locator('#ins-close').click()
    }
    const metrics = await page.evaluate(({ home, checkTable }) => {
      const withinPage = (selector) => {
        const element = document.querySelector(selector)
        const rect = element?.getBoundingClientRect()
        return Boolean(rect && rect.width > 0 && rect.height > 0 && rect.left >= -1 &&
          rect.right <= document.documentElement.clientWidth + 1 && getComputedStyle(element).visibility !== 'hidden')
      }
      const article = document.querySelector('.VPDoc .content-container')
      const table = checkTable ? document.querySelector('.vp-doc table') : null
      return {
        clientWidth: document.documentElement.clientWidth,
        scrollWidth: document.documentElement.scrollWidth,
        dark: document.documentElement.classList.contains('dark'),
        h1: document.querySelectorAll('h1').length,
        missingAlt: [...document.images].filter(image => !image.hasAttribute('alt')).length,
        iframeWithoutTitle: [...document.querySelectorAll('iframe')].filter(frame => !frame.title).length,
        commands: home ? [...document.querySelectorAll('.terminal-command code')].map(node => node.textContent.trim()) : [],
        heroCopy: home && withinPage('.gf-hero .hero-copy'),
        heroArt: home && withinPage('.gf-hero .hero-art'),
        heroLoaded: home && document.querySelector('.gf-hero .hero-art img')?.naturalWidth > 0,
        articleWidth: article?.getBoundingClientRect().width,
        articleMaxWidth: article && getComputedStyle(article).maxWidth,
        tableOverflowX: table && getComputedStyle(table).overflowX,
      }
    }, { home: entry.home, checkTable: Boolean(entry.checkTable) })
    assert.equal(metrics.scrollWidth, metrics.clientWidth, entry.name + ': horizontal overflow')
    assert.equal(metrics.dark, entry.scheme === 'dark', entry.name + ': color scheme')
    assert.equal(metrics.h1, 1, entry.name + ': exactly one h1')
    assert.equal(metrics.missingAlt, 0, entry.name + ': image alt')
    assert.equal(metrics.iframeWithoutTitle, 0, entry.name + ': iframe title')
    assert.deepEqual(issues, [], entry.name + ': console/page errors')
    if (entry.home) {
      assert.deepEqual(metrics.commands, ['make compose-up', 'make smoke-api', 'make test'])
      assert.ok(metrics.heroCopy, entry.name + ': hero copy visible and unclipped')
      assert.ok(metrics.heroArt && metrics.heroLoaded, entry.name + ': hero artwork loaded and visible')
    } else {
      const prefix = entry.path.startsWith('/en/') ? '/gopherforge/docs/en/' : '/gopherforge/docs/'
      assert.equal(await page.locator('.doc-path a.doc-path-home').getAttribute('href'), prefix, entry.name + ': breadcrumb home')
      assert.ok(metrics.articleWidth > 0 && metrics.articleWidth <= metrics.clientWidth, entry.name + ': article width')
      if (entry.width === 1440) {
        assert.equal(metrics.articleMaxWidth, '840px', entry.name + ': article width cap')
        assert.ok(metrics.articleWidth <= 840, entry.name + ': article respects available space')
      }
      if (entry.checkTable) assert.equal(metrics.tableOverflowX, 'auto', entry.name + ': table horizontal scroll')
    }
    results.push({ name: entry.name, ...metrics })
    await context.close()
  }
  console.log(`browser smoke: ${results.length}/${cases.length} passed`)
  for (const result of results) console.log(`- ${result.name}: ${result.clientWidth}px, no overflow`)
} finally {
  await browser?.close()
  stopServer()
}
