import { defineConfig } from 'vite'
import app from './vite.config.ts'

// Component fixtures never proxy an unhandled request to a developer's gateway.
export default defineConfig({
  ...app,
  cacheDir: '.agent-components/vite-cache',
  server: { ...app.server, host: '127.0.0.1', proxy: {}, hmr: false },
})
