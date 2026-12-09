import fs from 'fs'
import path from 'path'
import zlib from 'zlib'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig, type Plugin } from 'vite'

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
  plugins: [tailwindcss(), react(), precompressStaticAssets()],
  css: {
    lightningcss: {
      // 确保 LightningCSS 压缩时保留标准 backdrop-filter 并为 Safari 16-17 生成前缀
      targets: { chrome: 111 << 16, firefox: 113 << 16, safari: 16 << 16 },
    },
  },
  resolve: {
    alias: {
      '@': path.resolve(import.meta.dirname, './src'),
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
        // 只把「被单个懒加载路由独占的大依赖」单列成组：它们本就不进首屏，
        // 拆出来只是让路由包更小、缓存更稳。刻意不对 antd/vendor 做分组——
        // 实测把跨路由共享模块并成大块会放大过量拉取，首屏 JS 从 993KB 涨到
        // 1218KB（Vite 的自动拆分在本项目已接近最优）。
        codeSplitting: {
          groups: [
            { name: 'geo-data', test: /src[\\/]assets[\\/](china-provinces|world-countries)\.json/, priority: 40 },
            { name: 'sip', test: /node_modules[\\/]sip\.js[\\/]/, priority: 30 },
            // 刻意不给 three/@react-three 分组：实测加 { name:'three' } 组后
            // rolldown 会把该组的共享依赖（react、react-dom）一并并入，导致所有
            // chunk 都静态引用这个 1.1MB 的块，它进而被 modulepreload 进首屏，
            // 懒加载完全失效。交给自动拆分即可——three 只会落在 office 路由块里。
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
