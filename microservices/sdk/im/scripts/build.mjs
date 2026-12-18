#!/usr/bin/env node
/**
 * Builds @gopherforge/im-widget into services/im/web-widget/widget-frame.js
 * and synchronizes @gopherforge/im-sdk-core & @gopherforge/im-sdk-react sources
 * into web/src/lib/im-sdk/ so microservices/web's Docker build context (./web)
 * stays 100% self-contained with zero drift.
 */
import { cpSync, mkdirSync, rmSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { createRequire } from 'node:module'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const sdkRoot = path.resolve(__dirname, '..')
const microservicesRoot = path.resolve(sdkRoot, '../..')
const webRoot = path.join(microservicesRoot, 'web')
const widgetOutDir = path.join(microservicesRoot, 'services/im/web-widget')
const webSdkDir = path.join(webRoot, 'src/lib/im-sdk')

// 1. Sync core & react sources into microservices/web/src/lib/im-sdk/
const coreSrc = path.join(sdkRoot, 'packages/core/src')
const reactSrc = path.join(sdkRoot, 'packages/react/src')
rmSync(webSdkDir, { recursive: true, force: true })
mkdirSync(path.join(webSdkDir, 'core'), { recursive: true })
mkdirSync(path.join(webSdkDir, 'react'), { recursive: true })
cpSync(coreSrc, path.join(webSdkDir, 'core'), {
  recursive: true,
  filter: (src) => !src.endsWith('.test.mjs') && !src.endsWith('.test.ts'),
})
cpSync(reactSrc, path.join(webSdkDir, 'react'), {
  recursive: true,
  filter: (src) => !src.endsWith('.test.mjs') && !src.endsWith('.test.ts'),
})
console.log('[im-sdk] synced core & react sources -> web/src/lib/im-sdk/')

// 2. Bundle @gopherforge/im-widget into services/im/web-widget/widget-frame.js using web's Vite
const requireFromWeb = createRequire(path.join(webRoot, 'package.json'))
const vite = requireFromWeb('vite')

await vite.build({
  configFile: false,
  logLevel: 'warn',
  resolve: {
    alias: {
      '@gopherforge/im-sdk-core': path.join(coreSrc, 'index.ts'),
    },
  },
  build: {
    outDir: widgetOutDir,
    emptyOutDir: false,
    sourcemap: false,
    minify: true,
    lib: {
      entry: path.join(sdkRoot, 'packages/widget/src/index.ts'),
      name: 'GopherForgeImWidget',
      formats: ['iife'],
      fileName: () => 'widget-frame.js',
    },
  },
})
console.log('[im-sdk] bundled widget -> services/im/web-widget/widget-frame.js')
