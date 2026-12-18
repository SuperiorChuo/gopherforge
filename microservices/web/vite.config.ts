import fs from 'fs'
import path from 'path'
import zlib from 'zlib'
import babel from '@rolldown/plugin-babel'
import tailwindcss from '@tailwindcss/vite'
import react, { reactCompilerPreset } from '@vitejs/plugin-react'
import { defineConfig, type Plugin, type PluginOption } from 'vite'

/**
 * 仅在 `vite build` 生效的插件包装器：
 * `vite.agent.config.ts` 直接解构 `vite.config.ts` 默认导出的对象，不能将配置改为函数；
 * 通过在插件侧挂上 `apply: 'build'`（兼容 `Promise<Plugin>` 与插件数组），让 React Compiler
 * 仅在生产构建期运行，避免 dev / Agent 组件测试冷启动时 Babel worker 与依赖预构建争抢 CPU。
 */
async function buildOnly(option: PluginOption): Promise<Awaited<PluginOption>> {
  const resolved = await option
  if (!resolved) return resolved
  if (Array.isArray(resolved)) return Promise.all(resolved.map(buildOnly))
  return Object.assign(resolved, { apply: 'build' as const })
}

/**
 * 构建期离线预压缩静态资产（gzip level 9），配合 nginx `gzip_static on` 走内核 sendfile，
 * 将单文件响应从动态压缩 ~72ms 降至 <1.5ms 且零运行期压缩 CPU 消耗。
 */
function precompressStaticAssets(): Plugin {
  // 不预压缩 .html：容器启动脚本 40-runtime-config.sh 会在启动时内联 runtime-config 至 index.html
  const compressibleExts = new Set(['.js', '.css', '.svg', '.json', '.wasm', '.webmanifest'])
  let outDir = 'dist'
  return {
    name: 'gak-precompress-gzip',
    apply: 'build',
    configResolved(resolved) {
      outDir = path.resolve(resolved.root, resolved.build.outDir)
    },
    closeBundle() {
      if (!fs.existsSync(outDir)) return
      const walk = (dir: string) => {
        for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
          const full = path.join(dir, entry.name)
          if (entry.isDirectory()) {
            walk(full)
            continue
          }
          const ext = path.extname(entry.name)
          if (!compressibleExts.has(ext) || entry.name === 'version.json') continue
          const raw = fs.readFileSync(full)
          if (raw.length < 1024) continue
          const gz = zlib.gzipSync(raw, { level: 9 })
          if (gz.length < raw.length) {
            fs.writeFileSync(`${full}.gz`, gz)
          }
        }
      }
      walk(outDir)
    },
  }
}

export default defineConfig({
  base: process.env.VITE_BASE || '/',
  plugins: [
    tailwindcss(),
    react(),
    // React Compiler 自动记忆化：仅生产构建生效，并行 worker + 排除纯非 React 目录以控制构建耗时
    buildOnly(
      babel({
        parallel: true,
        exclude: [/[\\/]node_modules[\\/]/, /[\\/]src[\\/](?:api|demo|types|store)[\\/]/],
        presets: [reactCompilerPreset()],
      }),
    ),
    precompressStaticAssets(),
  ],
  css: {
    lightningcss: {
      // 确保 LightningCSS 压缩时保留标准 backdrop-filter 并为 Safari 16-17 生成前缀
      targets: { chrome: 111 << 16, firefox: 113 << 16, safari: 16 << 16 },
    },
  },
  resolve: {
    alias: {
      '@': path.resolve(import.meta.dirname, './src'),
      '@gopherforge/im-sdk-core': path.resolve(import.meta.dirname, './src/lib/im-sdk/core/index.ts'),
      '@gopherforge/im-sdk-react': path.resolve(import.meta.dirname, './src/lib/im-sdk/react/index.ts'),
    },
  },
  build: {
    rollupOptions: {
      output: {
        // rolldown 对自动拆分出的共享块会生成 name~name~… 形式的长名
        // （可超百字符），截回首段，靠 hash 区分文件
        chunkFileNames: (info) => `assets/${info.name.split('~')[0]}-[hash].js`,
        assetFileNames: (info) => {
          const base = (info.names[0] ?? 'asset').replace(/\.[^.]+$/, '').split('~')[0]
          return `assets/${base}-[hash][extname]`
        },
        // 将稳定 React 核心单独分组（避免图标/AntD 变更击穿 React 长缓存），
        // 其余只把「被单个懒加载路由独占的大依赖」单列成组；刻意不对 antd 做大块合包以免首屏过量拉取。
        codeSplitting: {
          groups: [
            { name: 'react-vendor', test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/, priority: 50 },
            { name: 'geo-data', test: /src[\\/]assets[\\/](china-provinces|world-countries)\.json/, priority: 40 },
            { name: 'sip', test: /node_modules[\\/]sip\.js[\\/]/, priority: 30 },
            // 图标不分组时被自动拆成 86 个 1-3KB 碎片，进管理台一次触发
            // ~46 个请求；并成单块后是一个长缓存文件（gzip 后 ~35KB）。
            // 取舍：登录页原本只拉自己用的两三个图标碎片，现在也拉整块——
            // 但该块与 MainLayout 空闲预取共享缓存，等于把预取提前。
            { name: 'icons', test: /node_modules[\\/]@ant-design[\\/]icons/, priority: 20 },
          ],
        },
      },
    },
  },
  server: {
    port: Number(process.env.VITE_DEV_PORT || 5174),
    host: true,
    proxy: process.env.VITE_DEMO === '1' ? undefined : {
      // 本地默认 8000；远程 dev:lan 可通过 VITE_DEV_API_TARGET 指到网关
      '/api': {
        target: process.env.VITE_DEV_API_TARGET || 'http://localhost:8000',
        changeOrigin: true,
        ws: true,
      },
      '/im': {
        target: process.env.VITE_DEV_API_TARGET || 'http://localhost:8000',
        changeOrigin: true,
        ws: true,
      },
    },
  },
})
