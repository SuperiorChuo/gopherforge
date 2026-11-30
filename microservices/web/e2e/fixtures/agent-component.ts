import { test as base, expect, type BrowserContext, type Page } from '@playwright/test'

export async function isolateRequests(context: BrowserContext, baseURL: string) {
  const origin = new URL(baseURL).origin
  if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(origin)) throw new Error('Agent fixtures require an owned loopback server')
  const rejected: string[] = []
  await context.route('**/*', async route => {
    const request = route.request()
    const url = new URL(request.url())
    const api = /^\/(api|im)(\/|$)/.test(url.pathname)
    if (request.method() === 'GET' && url.origin === origin && !api) return route.continue()
    rejected.push(`${request.method()} ${url.origin}${url.pathname}`)
    await route.abort('blockedbyclient')
  })
  await context.routeWebSocket(/.*/, socket => {
    const url = new URL(socket.url())
    // Only Vite's own transport may connect; the dedicated server has no API proxy.
    if (url.origin === origin.replace(/^http/, 'ws') && url.pathname === '/') {
      socket.connectToServer()
      return
    }
    rejected.push(`WS ${url.origin}${url.pathname}`)
    socket.close()
  })
  return rejected
}

export const test = base.extend<{ componentIsolation: void }>({
  componentIsolation: [async ({ context, baseURL }, use) => {
    if (!baseURL) throw new Error('missing component baseURL')
    const rejected = await isolateRequests(context, baseURL)
    const errors: string[] = []
    context.on('request', request => {
      if (request.method() !== 'GET') {
        const url = new URL(request.url())
        rejected.push(`${request.method()} ${url.origin}${url.pathname}`)
      }
    })
    context.on('page', page => page.on('pageerror', error => errors.push(error.name)))
    await use()
    expect(rejected, 'unhandled API, external request or WebSocket').toEqual([])
    expect(errors, 'component runtime errors').toEqual([])
  }, { auto: true }],
})
export { expect }

export async function mountAgent(page: Page, config: object) {
  await page.route('**/agent-component-fixture', route => route.fulfill({
    contentType: 'text/html',
    body: `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="root"></div><script type="module">
      const runtime = (await import('/@react-refresh')).default;
      runtime.injectIntoGlobalHook(window); window.$RefreshReg$ = () => {}; window.$RefreshSig$ = () => type => type; window.__vite_plugin_react_preamble_installed__ = true;
      window.__agentFixture = ${JSON.stringify(config).replace(/</g, '\\u003c')};
      await import('/e2e/fixtures/agent-mount.tsx');
    </script></body></html>`,
  }))
  await page.goto('/agent-component-fixture')
}
