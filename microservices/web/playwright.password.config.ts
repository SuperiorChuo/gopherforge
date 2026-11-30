import { defineConfig } from '@playwright/test'

// Serve the local application and run HTTP-fixtured password tests without a backend account.
const baseURL = 'http://127.0.0.1:14283'

export default defineConfig({
  testDir: './e2e',
  testMatch: 'forced-password.spec.ts',
  use: { baseURL, serviceWorkers: 'block' },
  workers: 3,
  fullyParallel: true,
  webServer: {
    command: 'npm run dev -- --host 127.0.0.1 --port 14283 --strictPort',
    url: baseURL,
    reuseExistingServer: false,
  },
})
