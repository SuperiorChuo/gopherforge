import { defineConfig } from '@playwright/test'

// Run account security tests against the local application with HTTP fixtures.
const baseURL = 'http://127.0.0.1:14283'

export default defineConfig({
  testDir: '.',
  testMatch: ['**/e2e/forced-password.spec.ts', '**/component-e2e/profile-totp-status.spec.ts'],
  use: { baseURL, serviceWorkers: 'block' },
  workers: 3,
  fullyParallel: true,
  webServer: {
    command: 'npm run dev -- --host 127.0.0.1 --port 14283 --strictPort',
    url: baseURL,
    reuseExistingServer: false,
  },
})
