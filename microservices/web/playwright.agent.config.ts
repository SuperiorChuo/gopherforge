import { defineConfig } from '@playwright/test'

const port = Number(process.env.AGENT_COMPONENT_PORT || 14284)
if (!Number.isInteger(port) || port < 1024 || port > 65535) throw new Error('invalid AGENT_COMPONENT_PORT')
const baseURL = `http://127.0.0.1:${port}`
// Workers inherit the run identity so every reporter writes into the same fresh directory.
const runId = process.env._AGENT_COMPONENT_RUN_ID ||= `${Date.now()}-${process.pid}`
if (!/^\d+-\d+$/.test(runId)) throw new Error('invalid internal Agent component run ID')
const output = `.agent-components/runs/${runId}`

export default defineConfig({
  // Keep the public detail suite in its isolated directory; only this lane owns it.
  testDir: '.',
  testMatch: ['**/component-e2e/agent-detail-race.spec.ts', '**/e2e/agent-events.component.spec.ts'],
  forbidOnly: true,
  retries: 0,
  workers: 2,
  fullyParallel: true,
  timeout: 30_000,
  expect: { timeout: 8_000 },
  outputDir: `${output}/results`,
  reporter: [
    ['list'],
    ['json', { outputFile: `${output}/results.json` }],
    ['html', { outputFolder: `${output}/report`, open: 'never' }],
    ['./e2e/agent-components.reporter.ts'],
  ],
  use: {
    baseURL,
    browserName: 'chromium',
    storageState: { cookies: [], origins: [] },
    serviceWorkers: 'block',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    { name: 'chromium-desktop', use: { viewport: { width: 1280, height: 900 } } },
    { name: 'chromium-mobile', use: { viewport: { width: 390, height: 844 } } },
  ],
  webServer: {
    command: `npm run dev -- --config vite.agent.config.ts --port ${port} --strictPort`,
    env: { VITE_DEMO: '0', VITE_BASE: '/' },
    url: baseURL,
    reuseExistingServer: false,
    timeout: 120_000,
    gracefulShutdown: { signal: 'SIGTERM', timeout: 5_000 },
  },
})
