import assert from 'node:assert/strict'
import { access, readdir, readFile } from 'node:fs/promises'
import test from 'node:test'
import { parse } from 'node-html-parser'

const read = (path) => readFile(new URL(path, import.meta.url), 'utf8')

const [
  themeEntry,
  foundation,
  homeStyles,
  docsStyles,
  responsive,
  heroComponent,
  journeyComponent,
  showcaseComponent,
  zhHome,
  enHome,
  config,
  zhArchitecture,
  enArchitecture,
  zhDist,
  enDist,
  siteMeta,
  webPackage,
  webViteConfig,
  rootMakefile,
  microMakefile,
  releaseWorkflow,
  zhGettingStarted,
  enGettingStarted,
  zhFrontendOverview,
  enFrontendOverview,
  zhObservability,
  enObservability,
  zhDeployment,
  enDeployment,
  zhApi,
  enApi,
  zhAi,
  enAi,
  zhBpm,
  enBpm,
  zhSystem,
  enSystem,
  zhTenant,
  enTenant,
  changelog,
  compose,
] = await Promise.all([
  read('../.vitepress/theme/index.ts'),
  read('../.vitepress/theme/styles/foundation.css'),
  read('../.vitepress/theme/styles/home.css'),
  read('../.vitepress/theme/styles/docs.css'),
  read('../.vitepress/theme/styles/responsive.css'),
  read('../.vitepress/theme/components/HeroForge.vue'),
  read('../.vitepress/theme/components/HomeJourney.vue'),
  read('../.vitepress/theme/components/HomeShowcase.vue'),
  read('../index.md'),
  read('../en/index.md'),
  read('../.vitepress/config.mts'),
  read('../guide/architecture.md'),
  read('../en/guide/architecture.md'),
  read('../.vitepress/dist/index.html'),
  read('../.vitepress/dist/en/index.html'),
  read('../.vitepress/site-meta.ts'),
  read('../../microservices/web/package.json'),
  read('../../microservices/web/vite.config.ts'),
  read('../../Makefile'),
  read('../../microservices/Makefile'),
  read('../../.github/workflows/release.yml'),
  read('../guide/getting-started.md'),
  read('../en/guide/getting-started.md'),
  read('../frontend/overview.md'),
  read('../en/frontend/overview.md'),
  read('../modules/observability.md'),
  read('../en/modules/observability.md'),
  read('../reference/deployment.md'),
  read('../en/reference/deployment.md'),
  read('../reference/api.md'),
  read('../en/reference/api.md'),
  read('../modules/ai.md'),
  read('../en/modules/ai.md'),
  read('../modules/bpm.md'),
  read('../en/modules/bpm.md'),
  read('../modules/system.md'),
  read('../en/modules/system.md'),
  read('../modules/tenant.md'),
  read('../en/modules/tenant.md'),
  read('../../CHANGELOG.md'),
  read('../../microservices/docker-compose.yml'),
])

const base = '/gopherforge/docs/'
const homepages = [
  { lang: '中文', prefix: base, page: parse(zhDist), releaseLabel: '查看版本更新' },
  { lang: '英文', prefix: base + 'en/', page: parse(enDist), releaseLabel: 'Release notes' },
]
const commands = ['make compose-up', 'make smoke-api', 'make test']
const text = node => node.textContent.replace(/\s+/g, ' ').trim()
const href = node => node.getAttribute('href')

test('文档站使用统一品牌色、独立首页组件与明暗主题', () => {
  for (const sheet of ['foundation', 'home', 'docs', 'responsive']) {
    assert.ok(themeEntry.includes('./styles/' + sheet + '.css'))
  }
  const css = (foundation + homeStyles).toLowerCase()
  for (const color of ['#225bee', '#101c36', '#ff851c']) {
    assert.ok(css.includes(color), '文档主题缺少品牌色 ' + color)
  }
  assert.match(foundation, /\.dark\b/)
  assert.match(themeEntry, /home-hero-before/)
  assert.match(themeEntry, /home-features-after/)
  for (const component of ['HeroForge', 'HomeJourney', 'HomeShowcase']) {
    assert.ok(themeEntry.includes(component))
  }
  for (const markdown of [zhHome, enHome]) {
    assert.match(markdown, /^layout:\s*home\s*$/m)
    assert.match(markdown, /^pageClass:\s*gopherforge-home\s*$/m)
    assert.doesNotMatch(markdown, /^## /m)
  }
})

test('移动端、减少动效、宽屏正文与表格滚动规则可用', () => {
  assert.match(responsive, /@media\s*\(\s*max-width:\s*655px\s*\)/)
  assert.match(responsive, /@media\s*\(\s*prefers-reduced-motion:\s*reduce\s*\)/)
  assert.match(docsStyles, /\.VPDoc\.has-aside\s+\.content-container\b[^{}]*\{[^}]*max-width:\s*840px/)
  assert.match(docsStyles, /\.vp-doc\s+table\b[^{}]*\{[^}]*overflow-x:\s*auto/)
  assert.match(config, /property:\s*'og:title'/)
  assert.match(config, /property:\s*'og:image'/)
  assert.match(config, /activeMatch:\s*'\^\/modules\/'/)
})

test('静态首页按语言回链，品牌资源遵循 VitePress base', async () => {
  assert.match(themeEntry, /withBase\(['"]\/brand\/gopherforge-mark\.svg['"]\)/)
  for (const component of [heroComponent, journeyComponent]) {
    assert.match(component, /\bwithBase\(/)
    assert.doesNotMatch(component, /\/gopherforge\/docs\/brand/)
  }
  assert.doesNotMatch(config, /logoLink:/)
  for (const file of ['gopherforge-mark.svg', 'assembly.webp', 'kits.webp', 'plus-jakarta-sans.woff2']) {
    await access(new URL('../.vitepress/dist/brand/' + file, import.meta.url))
  }
  const sprite = parse(await read('../.vitepress/dist/brand/icons.svg'))
  const symbols = new Set(sprite.querySelectorAll('symbol').map(node => base + 'brand/icons.svg#' + node.id))
  for (const { page, prefix, lang } of homepages) {
    const title = page.querySelector('.VPNavBarTitle a.title')
    assert.equal(href(title), prefix, lang + '导航首页')
    assert.equal(text(title), 'GopherForge')
    assert.equal(title.querySelector('img').getAttribute('src'), base + 'brand/gopherforge-mark.svg')
    assert.equal(page.querySelectorAll('h1').length, 1)
    assert.match(text(page.querySelector('.gf-hero .hero-copy h1')), /Gopher\s*Forge/)
    const artwork = page.querySelector('.gf-hero .hero-art img')
    assert.equal(artwork.getAttribute('src'), base + 'brand/assembly.webp')
    assert.ok(artwork.getAttribute('alt')?.trim())
    const actions = page.querySelectorAll('.gf-hero a').map(href)
    assert.ok(actions.includes(prefix + 'guide/getting-started.html'), lang + '快速开始')
    assert.ok(actions.includes('https://superiorchuo.github.io/gopherforge/'), lang + '在线演示')
    assert.equal(page.querySelectorAll('.tech-strip span').length, 6)
    assert.equal(page.querySelectorAll('.tech-strip use').length, 6)
    for (const icon of page.querySelectorAll('.VPHome .gf-icon use')) {
      assert.ok(symbols.has(href(icon)), lang + '图标引用不存在 ' + href(icon))
    }
  }
})

test('中英文首页静态输出三篇指南、两组服务和示例命令', async () => {
  const serviceNames = [...compose.matchAll(/^  ([\w-]+-service):/gm)].map(match => match[1]).sort()
  assert.equal(serviceNames.length, 12)
  for (const { page, prefix, lang } of homepages) {
    const cards = page.querySelectorAll('.journey-cards a')
    assert.deepEqual(cards.map(href), ['getting-started', 'architecture', 'extend'].map(path => prefix + 'guide/' + path + '.html'))
    const wiki = 'https://github.com/SuperiorChuo/gopherforge/wiki' + (lang === '英文' ? '/GopherForge-Wiki' : '')
    assert.equal(href(page.querySelector('.journey .home-row a')), wiki)
    const buttons = page.querySelectorAll('.service-switch button')
    assert.deepEqual(buttons.map(node => node.getAttribute('aria-pressed')), ['true', 'false'])
    const services = page.querySelectorAll('.service-grid a')
    assert.deepEqual(services.map(node => text(node.querySelector('small'))).sort(), serviceNames)
    const hidden = services.filter(node => /display:\s*none/.test(node.getAttribute('style')))
    assert.equal(hidden.length, 5, lang + '首页默认展示七个平台服务')
    assert.equal(new Set(services.map(href)).size, 12, lang + '服务链接不应重复')
    for (const link of [...cards, ...services, ...page.querySelectorAll('.more-guides a')]) {
      const target = href(link)
      assert.ok(text(link), lang + '入口缺少标题')
      assert.ok(target.startsWith(prefix), lang + '入口链接缺少语言路径 ' + target)
      const relative = target.slice(base.length).split('#')[0]
      await access(new URL('../.vitepress/dist/' + relative, import.meta.url))
    }
    assert.deepEqual(page.querySelectorAll('.terminal-command code').map(text), commands)
    assert.equal(page.querySelectorAll('.terminal-command button.cmd-copy').length, commands.length, lang + '命令一键复制按钮')
  }
})

test('中英文指南构建后保留正文、目录与对应语言的首页链接', async () => {
  for (const { prefix } of homepages) {
    const output = '../.vitepress/dist/' + prefix.slice(base.length) + 'guide/getting-started.html'
    const page = parse(await read(output))
    assert.equal(href(page.querySelector('.doc-path a.doc-path-home')), prefix)
    assert.equal(page.querySelectorAll('.VPDoc .vp-doc h1').length, 1)
    assert.ok(page.querySelector('.VPDoc.has-aside .content-container'))
    assert.ok(page.querySelector('.VPSidebar a[href="' + prefix + 'guide/architecture.html"]'))
    const archPage = parse(await read('../.vitepress/dist/' + prefix.slice(base.length) + 'guide/architecture.html'))
    assert.equal(href(archPage.querySelector('.doc-path a.doc-path-section')), prefix + 'guide/getting-started.html')
  }
})

test('控制台预览明确标注演示数据，默认截图面板与激活标签对应', () => {
  assert.match(showcaseComponent, /isDark\.value/)
  for (const { page, lang } of homepages) {
    const panel = page.querySelector('.showcase-frame[role="tabpanel"]')
    const active = page.querySelectorAll('[role="tab"][aria-selected="true"]')
    assert.equal(active.length, 1)
    assert.equal(active[0].getAttribute('aria-controls'), panel.id)
    assert.equal(panel.getAttribute('aria-labelledby'), active[0].id)
    const image = panel.querySelector('img')
    assert.match(image.getAttribute('src'), /^\/gopherforge\/docs\/screenshots\/dashboard(?:-light)?\.png$/)
    assert.ok(image.getAttribute('alt')?.trim())
    assert.equal(image.getAttribute('width'), '1432')
    assert.equal(image.getAttribute('height'), '895')
    assert.match(text(page.querySelector('.VPHome')), lang === '中文' ? /演示数据|模拟数据/ : /mock data|sample data/i)
  }
})

test('公开事实与仓库真源一致，首页不展示虚构命令或状态', () => {
  const pkg = JSON.parse(webPackage)
  const routerMajor = Number(pkg.dependencies['react-router-dom'].match(/\d+/)?.[0])
  assert.equal(routerMajor, 7)
  for (const overview of [zhFrontendOverview, enFrontendOverview]) {
    assert.match(overview, new RegExp(`react-router-dom ${routerMajor}`))
    assert.match(overview, /5174/)
  }
  assert.match(webViteConfig, /VITE_DEV_PORT \|\| 5174/)

  for (const command of ['compose-up', 'smoke-api', 'test']) {
    assert.match(`${rootMakefile}\n${microMakefile}`, new RegExp(`(?:^|[\\s:])${command}(?:[\\s:]|$)`, 'm'))
  }
  assert.match(journeyComponent, /SITE_META\.homepageCommands/)
  assert.doesNotMatch(journeyComponent, /['"]make (?:smoke|verify)['"]/)

  const images = new Set([...compose.matchAll(/^\s+image: \$\{IMAGE_PREFIX[^\n]+/gm)].map(([line]) => line.trim()))
  const apiServices = [...images].filter((image) => image.includes('-service:')).length
  assert.equal(apiServices, 12)
  assert.equal(images.size, 14) // 12 API services + standalone migrator + frontend (plus optional allinone in Release = 15 GHCR images).
  assert.match(siteMeta, new RegExp(`goServices: ${apiServices}`))
  assert.match(siteMeta, new RegExp(`releaseImages: ${images.size}`))
  assert.match(heroComponent, /SITE_META\.architecture\.goServices/)
  assert.match(heroComponent, /SITE_META\.urls\.demo/)
  for (const { page } of homepages) {
    const hero = text(page.querySelector('.gf-hero'))
    assert.match(hero, new RegExp(String(apiServices)))
    assert.doesNotMatch(hero, /All systems operational|全系统运行正常|100%|\bLIVE\b(?!\s+DEMO)/)
  }

  for (const page of [zhObservability, enObservability]) {
    assert.match(page, /--profile monitoring/)
    assert.doesNotMatch(page, /--profile observability/)
  }
  assert.match(releaseWorkflow, /v0\.3\.0 起双架构/)
  for (const page of [zhDeployment, enDeployment]) {
    assert.match(page, /v0\.3\.0/)
    assert.doesNotMatch(page, /v0\.4\.0/)
  }
  for (const page of [zhGettingStarted, enGettingStarted]) {
    assert.match(page, /Docker Engine \*\*24\+\*\*/)
    assert.doesNotMatch(page, /唯一硬依赖|only hard requirement/)
  }

  const version = changelog.match(/^## \[(\d+\.\d+\.\d+)\]/m)?.[1]
  assert.ok(version, 'CHANGELOG 应包含已发布的版本')
  const tag = `v${version}`
  const url = `https://github.com/SuperiorChuo/gopherforge/releases/tag/${tag}`
  const released = siteMeta.match(/release:\s*\{([^}]+)\}/)?.[1] ?? ''
  assert.ok(released.includes(`version: '${version}'`))
  assert.ok(released.includes(`tag: '${tag}'`))
  assert.ok(released.includes(`url: '${url}'`))
  assert.match(heroComponent, /SITE_META\.release\.tag/)
  assert.match(heroComponent, /SITE_META\.release\.url/)
  for (const { page, releaseLabel } of homepages) {
    const links = page.querySelectorAll('.gf-hero a.release-version')
    assert.equal(links.length, 1)
    const [link] = links
    assert.equal(href(link), url)
    assert.ok(text(link).includes(tag), text(link))
    assert.ok(text(link).includes(releaseLabel), text(link))
    assert.doesNotMatch(text(link), /候选|candidate/i)
  }
})

test('同源交互架构页保留 sandbox 且不组合 allow-scripts 与 allow-same-origin', () => {
  for (const markdown of [zhArchitecture, enArchitecture]) {
    assert.match(markdown, /sandbox="allow-scripts allow-downloads allow-popups"/)
    assert.doesNotMatch(markdown, /allow-same-origin/)
    assert.match(markdown, /loading="lazy"/)
    assert.doesNotMatch(markdown, /loading="eager"/)
    assert.match(markdown, /allowfullscreen/)
  }
})

test('文档站与单仓最新架构、镜像、鉴权及界面资产保持同步', async () => {
  for (const view of ['dashboard', 'ai-agents', 'org-chart', 'gateway-topology', 'perm-trace', 'login', 'users', 'roles', 'mysql', 'redis']) {
    for (const suffix of ['', '-light']) {
      await access(new URL(`../public/screenshots/${view}${suffix}.png`, import.meta.url))
    }
    assert.match(showcaseComponent, new RegExp(`key:\\s*'${view}'`))
  }

  for (const page of [zhArchitecture, enArchitecture]) {
    assert.match(page, /migrator/)
    assert.match(page, /auth-chain/)
  }
  for (const page of [zhDeployment, enDeployment]) {
    assert.match(page, /14|15/)
    assert.doesNotMatch(page, /17 个唯一镜像|17 unique main-application images|18 个唯一镜像|18 unique main-application images/)
  }
  for (const page of [zhBpm, enBpm, zhApi, enApi]) {
    assert.match(page, /auth-chain/)
    assert.doesNotMatch(page, /不挂 ForwardAuth|no ForwardAuth|bpm 例外|bpm validates Bearer JWTs itself/)
  }
  for (const page of [zhAi, enAi]) {
    assert.match(page, /Agent Kernel/)
    assert.doesNotMatch(page, /\/hermes\/|clients\/hermes-manager/)
  }
  for (const page of [zhObservability, enObservability]) {
    assert.match(page, /\/monitor\/gateway/)
  }
  for (const page of [zhSystem, enSystem]) {
    assert.match(page, /\/api\/v1\/edge-certs/)
  }
  for (const page of [zhTenant, enTenant]) {
    assert.doesNotMatch(page, /单体产品线|monolith product line/)
  }
})

test('v2.5.0 Kubernetes/Helm 手册、7/7 RLS strict、Scalar API 页与交互架构图保持同步', async () => {
  const [zhK8sDist, enK8sDist, zhChangelogDist, enChangelogDist, archHtml, apiRefHtml] = await Promise.all([
    read('../.vitepress/dist/reference/kubernetes.html'),
    read('../.vitepress/dist/en/reference/kubernetes.html'),
    read('../.vitepress/dist/changelog.html'),
    read('../.vitepress/dist/en/changelog.html'),
    read('../public/architecture/gopherforge-system-architecture.html'),
    read('../public/api-reference.html'),
  ])

  for (const html of [zhK8sDist, enK8sDist]) {
    const doc = parse(html)
    assert.equal(doc.querySelectorAll('.VPDoc .vp-doc h1').length, 1)
    assert.ok(doc.querySelector('link[rel="alternate"][hreflang="zh-CN"]'))
    assert.ok(doc.querySelector('link[rel="alternate"][hreflang="en-US"]'))
    assert.match(html, /allinone-core/)
    assert.match(html, /grpc-mtls\.yaml/)
  }

  for (const html of [zhChangelogDist, enChangelogDist]) {
    assert.match(html, /<meta name="description" content="[^"]*v2\.5\.0/)
  }

  for (const page of [zhArchitecture, enArchitecture]) {
    assert.match(page, /internal-api-deny/)
    assert.match(page, /7\/7/)
    assert.doesNotMatch(page, /CORE_DB_SCOPE=mixed|AI_DB_SCOPE=mixed|IM_DB_SCOPE=mixed|CC_DB_SCOPE=mixed|NOTIFY_DB_SCOPE=mixed/)
  }

  for (const token of ['allinone-core', 'internal-api-deny', 'GRPC_INTERNAL_TOKEN', '7/7', 'auth-service', 'identity-service', 'system-service', 'audit-service', 'file-service', 'monitor-service', 'notify-service', 'ai-service', 'bpm-service', 'cc-service', 'im-service', 'ticket-service', 'HTTP :8081 · gRPC :9081', 'HTTP :8083 · gRPC :9083', 'HTTP :8085 · gRPC :9082', 'HTTP :8087 · gRPC :9087', 'HTTP :8095 · gRPC :9085', 'HTTP :8096 · gRPC :9086', 'HTTP :8089']) {
    assert.ok(archHtml.includes(token), `交互架构图缺少 ${token}`)
  }
  assert.doesNotMatch(archHtml, /fonts\.googleapis\.com|fonts\.gstatic\.com/)

  for (const token of ['v2.5.0', '697 Paths', '864 Ops', 'data-theme', '@scalar/api-reference@1.25.130']) {
    assert.ok(apiRefHtml.includes(token), `Scalar API 参考页缺少 ${token}`)
  }

  // 严禁文档站出现未渲染的裸 language-mermaid 代码块，确保架构与呼叫中心均输出原生矢量图
  const collectHtml = async (dirUrl) => {
    const out = []
    for (const entry of await readdir(dirUrl, { withFileTypes: true })) {
      const child = new URL(entry.name + (entry.isDirectory() ? '/' : ''), dirUrl)
      if (entry.isDirectory()) out.push(...(await collectHtml(child)))
      else if (entry.name.endsWith('.html')) out.push(child)
    }
    return out
  }
  const distRoot = new URL('../.vitepress/dist/', import.meta.url)
  const distHtmlFiles = await collectHtml(distRoot)
  const idsByPath = new Map()
  const htmlByPath = new Map()
  for (const fileUrl of distHtmlFiles) {
    const content = await readFile(fileUrl, 'utf8')
    assert.doesNotMatch(content, /class="language-mermaid\b/, `发现未渲染的裸 mermaid 代码块：${fileUrl.pathname}`)
    const rel = '/' + fileUrl.pathname.slice(distRoot.pathname.length)
    htmlByPath.set(rel, content)
    const ids = new Set([...content.matchAll(/\bid="([^"]+)"/g)].map(m => m[1]))
    idsByPath.set(rel, ids)
    if (rel.endsWith('/index.html')) idsByPath.set(rel.slice(0, -10), ids)
  }

  for (const rel of [
    'guide/architecture.html', 'en/guide/architecture.html',
    'guide/security-dev.html', 'en/guide/security-dev.html',
    'guide/database-tenancy.html', 'en/guide/database-tenancy.html',
    'modules/cc.html', 'en/modules/cc.html',
    'reference/kubernetes.html', 'en/reference/kubernetes.html',
    'modules/ai.html', 'en/modules/ai.html',
    'modules/im.html', 'en/modules/im.html',
    'modules/ticket.html', 'en/modules/ticket.html',
    'modules/notify.html', 'en/modules/notify.html',
    'modules/bpm.html', 'en/modules/bpm.html',
    'modules/system.html', 'en/modules/system.html',
    'modules/file.html', 'en/modules/file.html',
    'modules/excel.html', 'en/modules/excel.html',
    'modules/auth.html', 'en/modules/auth.html',
    'modules/rbac.html', 'en/modules/rbac.html',
    'modules/tenant.html', 'en/modules/tenant.html',
    'modules/audit.html', 'en/modules/audit.html',
    'modules/observability.html', 'en/modules/observability.html',
    'modules/codegen.html', 'en/modules/codegen.html',
  ]) {
    const html = await read(`../.vitepress/dist/${rel}`)
    assert.match(html, /class="gf-diagram-card"/, `${rel} 缺少矢量图容器`)
    assert.match(html, /class="gf-diagram-svg"/, `${rel} 缺少矢量图 SVG`)
    assert.match(html, /class="gf-diagram-caption"/, `${rel} 缺少矢量图图注`)
  }

  // 验证 robots.txt、llms.txt、根部架构图零漂移、定制 404 页与全站所有站内链接/锚点零失效
  const [robotsTxt, llmsTxt, notFoundHtml, rootArchHtml] = await Promise.all([
    read('../.vitepress/dist/robots.txt'),
    read('../.vitepress/dist/llms.txt'),
    read('../.vitepress/dist/404.html'),
    read('../../docs/go-admin-kit-system-architecture.html'),
  ])
  assert.match(robotsTxt, /Sitemap:\s*https:\/\/superiorchuo\.github\.io\/gopherforge\/docs\/sitemap\.xml/)
  for (const token of ['v2.5.0', 'topology.mode=allinone', 'security.grpcMtls.enabled=true', '697 paths', 'openapi.json']) {
    assert.ok(llmsTxt.includes(token), `llms.txt 缺少 ${token}`)
  }
  assert.equal(rootArchHtml, archHtml, 'docs/go-admin-kit-system-architecture.html 与文档站交互架构图漂移')
  assert.match(notFoundHtml, /<title>404 \| GopherForge<\/title>/)
  assert.match(themeEntry, /'not-found':\s*\(\)\s*=>\s*h\(NotFound\)/)
  const assetFiles = await readdir(new URL('../.vitepress/dist/assets/', import.meta.url))
  const styleFile = assetFiles.find((f) => f.startsWith('style.') && f.endsWith('.css'))
  assert.ok(styleFile, '缺少构建产出的 style.*.css')
  const builtCss = await read(`../.vitepress/dist/assets/${styleFile}`)
  assert.match(builtCss, /\.gf-not-found\b/, '定制 404 样式未打入构建产物')
  assert.match(builtCss, /@media print\b/, '打印样式未打入构建产物')

  const brokenLinks = []
  const brokenAnchors = []
  for (const [pageRel, content] of htmlByPath.entries()) {
    for (const match of content.matchAll(/href="(\/gopherforge\/docs\/[^"]+)"/g)) {
      const rawHref = match[1]
      const sub = rawHref.slice('/gopherforge/docs'.length)
      const [beforeHash, frag = ''] = sub.split('#')
      const cleanPath = beforeHash.split('?')[0]
      const targetRel = cleanPath.endsWith('/') ? cleanPath + 'index.html' : cleanPath
      try {
        await access(new URL(targetRel.slice(1), distRoot))
      } catch {
        brokenLinks.push(`${pageRel} -> ${rawHref}`)
        continue
      }
      if (frag && targetRel.endsWith('.html')) {
        const ids = idsByPath.get(targetRel)
        let decoded = frag
        try { decoded = decodeURIComponent(frag) } catch {}
        if (!ids?.has(frag) && !ids?.has(decoded)) {
          brokenAnchors.push(`${pageRel} -> ${rawHref}`)
        }
      }
    }
  }
  assert.deepEqual(brokenLinks, [], '存在失效的站内链接')
  assert.deepEqual(brokenAnchors, [], '存在失效的站内锚点')
})
