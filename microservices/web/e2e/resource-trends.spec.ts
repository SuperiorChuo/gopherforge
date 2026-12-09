import { fileURLToPath } from 'node:url'
import { expect, test } from '@playwright/test'
import { build } from 'vite'

const webRoot = fileURLToPath(new URL('../', import.meta.url))
const origin = 'http://resource-trends.test'
const assets = new Map<string, { body: string | Buffer; contentType: string }>()
const pages = {
  server: ['CPU 使用率趋势', '内存使用率趋势', '磁盘使用率趋势'],
  mysql: ['连接使用率趋势'],
  redis: ['内存使用趋势', '客户端连接趋势'],
}
const samples = [{ t: 60000, value: 20 }, { t: 120000, value: 85 }]
const history = new Map([['1h', samples], ['24h', []], ['7d', samples.slice(0, 1)]])

test.use({ channel: process.env.PLAYWRIGHT_CHANNEL, storageState: { cookies: [], origins: [] }, serviceWorkers: 'block' })

test.beforeAll(async () => {
  // Serve the actual built routes from memory, without a dev server or a login.
  const bundle = await build({
    root: webRoot, configFile: false, envFile: false, publicDir: false, logLevel: 'silent',
    resolve: { alias: { '@': `${webRoot}src` } }, build: { write: false },
  })
  if (!('output' in bundle)) throw new Error('Expected one in-memory Vite build')
  for (const file of bundle.output) {
    if (file.type === 'chunk') {
      assets.set(file.fileName, { body: file.code, contentType: 'application/javascript' })
    } else if (/\.(html|css)$/.test(file.fileName)) {
      const contentType = file.fileName.endsWith('.css') ? 'text/css' : 'text/html'
      assets.set(file.fileName, { body: Buffer.from(file.source), contentType })
    }
  }
})

for (const [path, titles] of Object.entries(pages)) {
  test(`${path} resource trends load, resize and handle empty history`, async ({ page, context }) => {
    let release!: () => void
    const firstQuery = new Promise<void>(resolve => { release = resolve })
    const runtimeErrors: string[] = []
    page.on('pageerror', error => runtimeErrors.push(error.message))
    await context.setOffline(true)
    await page.addInitScript(() => {
      localStorage.setItem('access_token', 'resource-trend-fixture')
      localStorage.setItem('refresh_token', 'resource-trend-refresh-fixture')
    })
    await page.route('**/*', async route => {
      const url = new URL(route.request().url())
      if (url.origin !== origin) return route.abort()
      if (url.pathname.startsWith('/api/')) {
        let data: unknown = []
        if (url.pathname.endsWith('/user/me')) {
          data = { id: 1, username: 'fixture', permissions: [`system:monitor:${path}`], roles: [] }
        } else if (url.pathname.endsWith('/metrics/trends')) {
          const range = url.searchParams.get('range') ?? ''
          if (range === '1h') await firstQuery
          data = { metric: url.searchParams.get('metric'), range, points: history.get(range) }
        } else if (url.pathname.startsWith('/api/v1/monitor/')) {
          data = { list: [], total: 0 }
        }
        return route.fulfill({ json: { code: 200, data } })
      }
      const asset = assets.get(url.pathname === `/monitor/${path}` ? 'index.html' : url.pathname.slice(1))
      return asset ? route.fulfill(asset) : route.abort()
    })

    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto(`${origin}/monitor/${path}`)
    const cards = titles.map(title => page.locator('.ant-card').filter({ has: page.getByText(title, { exact: true }) }))
    const plots = cards.map(card => card.locator('.ant-card-body svg'))
    try {
      for (const card of cards) await expect(card.getByText('加载中…', { exact: true })).toBeVisible()
    } finally {
      release()
    }
    const desktopWidths: number[] = []
    for (const plot of plots) {
      await expect(plot).toBeVisible()
      await expect(plot.locator('path[fill="none"]')).toHaveAttribute('d', /^M[\d.,]+ L[\d.,]+$/)
      desktopWidths.push(Number(await plot.getAttribute('width')))
    }

    await page.setViewportSize({ width: 390, height: 844 })
    for (const [i, card] of cards.entries()) {
      const plot = plots[i]
      await expect.poll(() => plot.evaluate((svg, desktopWidth) => {
        const width = svg.parentElement!.clientWidth
        return width > 0 && width < desktopWidth && Number(svg.getAttribute('width')) === width
      }, desktopWidths[i])).toBe(true)
      await card.getByText('24 小时', { exact: true }).click()
      await expect(card.getByText('暂无采样数据', { exact: true })).toBeVisible()
      await expect(plot).toHaveCount(0)
      await card.getByText('7 天', { exact: true }).click()
      const point = plot.locator('circle')
      await expect(point).toBeVisible()
      await expect(point).toHaveAttribute('cx', /^\d+(\.\d+)?$/)
    }
    expect(runtimeErrors).toEqual([])
  })
}
