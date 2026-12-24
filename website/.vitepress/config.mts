import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitepress'
import { SITE_META } from './site-meta'

// GopherForge 文档站：与在线 Demo 同一 GitHub Pages 站点，
// Demo 在 /gopherforge/，文档在 /gopherforge/docs/（deploy-demo 工作流合并产物）。
// 双语：根路径中文，/en/ 英文。

const zhDescription = 'GopherForge v2.5.0 开源 Go 微服务与横向引擎脚手架：12 个全栈多副本微服务、双模 Kubernetes Helm、7/7 RLS strict、gRPC 双向 mTLS、AI Agent、BPM、FreeSWITCH 呼叫中心与 IM 实时消息'
const enDescription = 'GopherForge v2.5.0 Go microservices and horizontal engines scaffold: 12 HA multi-replica microservices, dual-mode Kubernetes Helm, 7/7 PostgreSQL RLS strict, internal gRPC mTLS, AI Agent Infra, BPM, FreeSWITCH CC and IM'
// Algolia DocSearch 公开只读搜索公钥（打包进静态前端，支持环境变量覆盖）
const algoliaPublicSearchId = process.env.ALGOLIA_SEARCH_KEY || '299b2c1413f745126387be19bd58553f'

const publicPagePath = (relativePath: string) => {
  const htmlPath = relativePath.replace(/\.md$/, '.html')
  if (htmlPath === 'index.html') return ''
  return htmlPath.replace(/\/index\.html$/, '/')
}

const pageUrl = (relativePath: string) => `${SITE_META.urls.docs}/${publicPagePath(relativePath)}`
const counterpartPath = (relativePath: string, isEnglish: boolean) => isEnglish ? relativePath.slice(3) : `en/${relativePath}`
const sourcePageExists = (relativePath: string) => existsSync(fileURLToPath(new URL(`../${relativePath}`, import.meta.url)))

const zhSidebar = {
  '/guide/': [
    {
      text: '入门',
      items: [
        { text: '快速开始', link: '/guide/getting-started' },
        { text: '架构总览', link: '/guide/architecture' },
        { text: '本地开发与调试', link: '/guide/local-dev' },
        { text: '二次开发实战', link: '/guide/extend' },
      ],
    },
    {
      text: '后端与全栈开发',
      items: [
        { text: '后端工程与公共库', link: '/guide/backend-dev' },
        { text: '数据库、迁移与租户隔离', link: '/guide/database-tenancy' },
        { text: '安全、鉴权与审计规范', link: '/guide/security-dev' },
        { text: '测试、Lint 与 OpenAPI 契约', link: '/guide/testing-contracts' },
      ],
    },
  ],
  '/frontend/': [
    {
      text: '前端开发',
      items: [
        { text: '前端架构总览', link: '/frontend/overview' },
        { text: '请求层与 API 封装', link: '/frontend/request' },
        { text: '路由与权限', link: '/frontend/routing' },
        { text: '页面开发规范', link: '/frontend/page-dev' },
        { text: '状态管理', link: '/frontend/state' },
        { text: '主题与样式', link: '/frontend/theme' },
        { text: '国际化与路由分包', link: '/frontend/i18n' },
        { text: '移动端 /m 与 PWA', link: '/frontend/mobile-pwa' },
        { text: '测试、Lint 与 React Compiler', link: '/frontend/testing' },
        { text: '演示模式', link: '/frontend/demo' },
      ],
    },
  ],
  '/modules/': [
    {
      text: '功能模块',
      items: [
        { text: '模块总览与边界', link: '/modules/' },
        { text: '认证与安全', link: '/modules/auth' },
        { text: 'RBAC 权限体系', link: '/modules/rbac' },
        { text: '多租户与套餐', link: '/modules/tenant' },
        { text: '系统配置与运营', link: '/modules/system' },
        { text: '代码生成器', link: '/modules/codegen' },
        { text: '审批流（BPM）', link: '/modules/bpm' },
        { text: 'Excel 导入导出', link: '/modules/excel' },
        { text: '文件服务', link: '/modules/file' },
        { text: '审计日志', link: '/modules/audit' },
        { text: '监控与可观测', link: '/modules/observability' },
      ],
    },
    {
      text: '横向基础引擎',
      collapsed: false,
      items: [
        { text: 'AI Agent 基座', link: '/modules/ai' },
        { text: 'IM 实时消息', link: '/modules/im' },
        { text: 'FreeSWITCH 呼叫中心', link: '/modules/cc' },
        { text: '工单与 SLA 引擎', link: '/modules/ticket' },
        { text: '通知中心', link: '/modules/notify' },
      ],
    },
  ],
  '/reference/': [
    {
      text: '参考',
      items: [
        { text: 'API 参考', link: '/reference/api' },
        { text: '生产部署', link: '/reference/deployment' },
        { text: 'Kubernetes 与 Helm', link: '/reference/kubernetes' },
        { text: '版本升级', link: '/reference/upgrade' },
        { text: '常见问题 FAQ', link: '/reference/faq' },
        { text: '数据库表结构', link: '/reference/database' },
        { text: '同类项目对比', link: '/reference/comparison' },
        { text: '性能基线与 SLO', link: '/reference/benchmarks' },
      ],
    },
  ],
}

const enSidebar = {
  '/en/guide/': [
    {
      text: 'Getting Started',
      items: [
        { text: 'Getting Started', link: '/en/guide/getting-started' },
        { text: 'Architecture', link: '/en/guide/architecture' },
        { text: 'Local Development & Debugging', link: '/en/guide/local-dev' },
        { text: 'Extending the Stack', link: '/en/guide/extend' },
      ],
    },
    {
      text: 'Backend & Full-Stack',
      items: [
        { text: 'Backend Engineering & Shared Packages', link: '/en/guide/backend-dev' },
        { text: 'Database, Migrations & Multi-Tenancy', link: '/en/guide/database-tenancy' },
        { text: 'Security, Auth & Audit Conventions', link: '/en/guide/security-dev' },
        { text: 'Testing, Linting & OpenAPI Contracts', link: '/en/guide/testing-contracts' },
      ],
    },
  ],
  '/en/frontend/': [
    {
      text: 'Frontend',
      items: [
        { text: 'Frontend Overview', link: '/en/frontend/overview' },
        { text: 'Request Layer & API', link: '/en/frontend/request' },
        { text: 'Routing & Permissions', link: '/en/frontend/routing' },
        { text: 'Page Development', link: '/en/frontend/page-dev' },
        { text: 'State Management', link: '/en/frontend/state' },
        { text: 'Theme & Styling', link: '/en/frontend/theme' },
        { text: 'i18n & Route Shards', link: '/en/frontend/i18n' },
        { text: 'Mobile /m & PWA', link: '/en/frontend/mobile-pwa' },
        { text: 'Testing, Linting & React Compiler', link: '/en/frontend/testing' },
        { text: 'Demo Mode', link: '/en/frontend/demo' },
      ],
    },
  ],
  '/en/modules/': [
    {
      text: 'Modules',
      items: [
        { text: 'Module Overview & Matrix', link: '/en/modules/' },
        { text: 'Auth & Security', link: '/en/modules/auth' },
        { text: 'RBAC', link: '/en/modules/rbac' },
        { text: 'Multi-tenancy & Packages', link: '/en/modules/tenant' },
        { text: 'System Config & Ops', link: '/en/modules/system' },
        { text: 'Code Generator', link: '/en/modules/codegen' },
        { text: 'Workflow (BPM)', link: '/en/modules/bpm' },
        { text: 'Excel Import/Export', link: '/en/modules/excel' },
        { text: 'File Service', link: '/en/modules/file' },
        { text: 'Audit Logs', link: '/en/modules/audit' },
        { text: 'Monitoring & Observability', link: '/en/modules/observability' },
      ],
    },
    {
      text: 'Horizontal Engines',
      collapsed: false,
      items: [
        { text: 'AI Agent Infra', link: '/en/modules/ai' },
        { text: 'IM Real-Time Messaging', link: '/en/modules/im' },
        { text: 'FreeSWITCH Call Center', link: '/en/modules/cc' },
        { text: 'Ticket & SLA Engine', link: '/en/modules/ticket' },
        { text: 'Notifications', link: '/en/modules/notify' },
      ],
    },
  ],
  '/en/reference/': [
    {
      text: 'Reference',
      items: [
        { text: 'API Reference', link: '/en/reference/api' },
        { text: 'Production Deployment', link: '/en/reference/deployment' },
        { text: 'Kubernetes & Helm', link: '/en/reference/kubernetes' },
        { text: 'Upgrading', link: '/en/reference/upgrade' },
        { text: 'FAQ', link: '/en/reference/faq' },
        { text: 'Database Schema', link: '/en/reference/database' },
        { text: 'Comparison (Summary)', link: '/en/reference/comparison' },
        { text: 'Benchmarks & SLO', link: '/en/reference/benchmarks' },
      ],
    },
  ],
}

// Keep deployment, module and frontend guides accessible while reading the introduction.
zhSidebar['/guide/'].push(
  { text: '开发手册', items: [
    { text: '功能模块', link: '/modules/' },
    { text: '前端开发', link: '/frontend/overview' },
    { text: 'API 参考', link: '/reference/api' },
  ] },
  { text: '运维指南', items: zhSidebar['/reference/'][0].items.slice(1, 5) },
)
enSidebar['/en/guide/'].push(
  { text: 'Development', items: [
    { text: 'Modules', link: '/en/modules/' },
    { text: 'Frontend', link: '/en/frontend/overview' },
    { text: 'API reference', link: '/en/reference/api' },
  ] },
  { text: 'Operations', items: enSidebar['/en/reference/'][0].items.slice(1, 5) },
)

export default defineConfig({
  title: 'GopherForge',
  description: zhDescription,
  base: '/gopherforge/docs/',
  // Algolia DocSearch 域名所有权验证 + 品牌图标/主题色
  head: [
    ['meta', { name: 'algolia-site-verification', content: 'F83830458D62489E' }],
    ['link', { rel: 'icon', href: '/gopherforge/docs/brand/gopherforge-mark.svg', type: 'image/svg+xml' }],
    ['meta', { name: 'theme-color', content: '#ffffff', media: '(prefers-color-scheme: light)' }],
    ['meta', { name: 'theme-color', content: '#0b1425', media: '(prefers-color-scheme: dark)' }],
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
  ],
  // 教程里的 localhost 入口地址不是死链
  ignoreDeadLinks: [/^https?:\/\/localhost/],
  lastUpdated: true,
  sitemap: { hostname: `${SITE_META.urls.docs}/` },
  transformHead({ pageData }) {
    const relativePath = pageData.relativePath
    const isEnglish = relativePath.startsWith('en/')
    const language = isEnglish ? 'en-US' : 'zh-CN'
    const locale = isEnglish ? 'en_US' : 'zh_CN'
    const siteTitle = isEnglish ? 'GopherForge Docs' : 'GopherForge 文档'
    const fallbackDescription = isEnglish ? enDescription : zhDescription
    const description = pageData.description || fallbackDescription
    const title = pageData.title ? `${pageData.title} | ${siteTitle}` : siteTitle
    const canonical = pageUrl(relativePath)
    const alternate = counterpartPath(relativePath, isEnglish)
    const socialImage = `${SITE_META.urls.docs}/brand/gopherforge-social.png`
    const isHomepage = relativePath === 'index.md' || relativePath === 'en/index.md'
    const structuredData = isHomepage ? {
      '@context': 'https://schema.org',
      '@type': 'SoftwareSourceCode',
      name: SITE_META.name,
      description,
      codeRepository: SITE_META.urls.repository,
      url: canonical,
      license: 'https://opensource.org/license/mit',
      programmingLanguage: 'Go',
      runtimePlatform: 'Docker Compose, Docker Swarm, Kubernetes',
      version: SITE_META.release.version,
      inLanguage: language,
    } : {
      '@context': 'https://schema.org',
      '@type': 'TechArticle',
      headline: pageData.title || siteTitle,
      description,
      url: canonical,
      inLanguage: language,
      isPartOf: { '@type': 'WebSite', name: siteTitle, url: `${SITE_META.urls.docs}/${isEnglish ? 'en/' : ''}` },
      ...(pageData.lastUpdated ? { dateModified: new Date(pageData.lastUpdated).toISOString() } : {}),
    }
    const result = [
      ['link', { rel: 'canonical', href: canonical }],
      ['link', { rel: 'alternate', hreflang: language, href: canonical }],
      ['link', { rel: 'alternate', hreflang: 'x-default', href: pageUrl(isEnglish ? relativePath.slice(3) : relativePath) }],
      ['meta', { property: 'og:type', content: isHomepage ? 'website' : 'article' }],
      ['meta', { property: 'og:site_name', content: siteTitle }],
      ['meta', { property: 'og:locale', content: locale }],
      ['meta', { property: 'og:title', content: title }],
      ['meta', { property: 'og:description', content: description }],
      ['meta', { property: 'og:url', content: canonical }],
      ['meta', { property: 'og:image', content: socialImage }],
      ['meta', { property: 'og:image:width', content: '1200' }],
      ['meta', { property: 'og:image:height', content: '630' }],
      ['meta', { name: 'twitter:title', content: title }],
      ['meta', { name: 'twitter:description', content: description }],
      ['meta', { name: 'twitter:image', content: socialImage }],
      ['script', { type: 'application/ld+json' }, JSON.stringify(structuredData)],
    ]
    if (sourcePageExists(alternate)) {
      result.splice(2, 0, ['link', {
        rel: 'alternate',
        hreflang: isEnglish ? 'zh-CN' : 'en-US',
        href: pageUrl(alternate),
      }])
    }
    return result
  },
  locales: {
    root: {
      label: '简体中文',
      lang: 'zh-CN',
      themeConfig: {
        siteTitle: 'GopherForge',
        nav: [
          { text: '指南', link: '/guide/getting-started', activeMatch: '^/guide/' },
          { text: '前端开发', link: '/frontend/overview', activeMatch: '^/frontend/' },
          { text: '功能模块', link: '/modules/', activeMatch: '^/modules/' },
          { text: 'API 参考', link: '/reference/api', activeMatch: '^/reference/' },
          { text: '更新日志', link: '/changelog', activeMatch: '^/changelog' },
        ],
        sidebar: zhSidebar,
        sidebarMenuLabel: '菜单',
        returnToTopLabel: '回到顶部',
        darkModeSwitchLabel: '外观',
        lightModeSwitchTitle: '切换到亮色主题',
        darkModeSwitchTitle: '切换到暗色主题',
        langMenuLabel: '切换语言',
        outline: { label: '本页目录', level: [2, 3] },
        docFooter: { prev: '上一篇', next: '下一篇' },
        lastUpdatedText: '最后更新',
        editLink: {
          pattern: 'https://github.com/SuperiorChuo/gopherforge/edit/main/website/:path',
          text: '在 GitHub 上编辑此页',
        },
        footer: {
          message: 'MIT Licensed · 开源 Go 微服务与横向引擎脚手架',
          copyright: 'Copyright © 2026 GopherForge',
        },
      },
    },
    en: {
      label: 'English',
      lang: 'en-US',
      description: enDescription,
      themeConfig: {
        siteTitle: 'GopherForge',
        nav: [
          { text: 'Guide', link: '/en/guide/getting-started', activeMatch: '^/en/guide/' },
          { text: 'Frontend', link: '/en/frontend/overview', activeMatch: '^/en/frontend/' },
          { text: 'Modules', link: '/en/modules/', activeMatch: '^/en/modules/' },
          { text: 'API', link: '/en/reference/api', activeMatch: '^/en/reference/' },
          { text: 'Changelog', link: '/en/changelog', activeMatch: '^/en/changelog' },
        ],
        sidebar: enSidebar,
        outline: { label: 'On this page', level: [2, 3] },
        docFooter: { prev: 'Previous', next: 'Next' },
        lastUpdatedText: 'Last updated',
        editLink: {
          pattern: 'https://github.com/SuperiorChuo/gopherforge/edit/main/website/:path',
          text: 'Edit this page on GitHub',
        },
        footer: {
          message: 'MIT Licensed · Go microservices & horizontal engines scaffold',
          copyright: 'Copyright © 2026 GopherForge',
        },
      },
    },
  },
  themeConfig: {
    socialLinks: [{ icon: 'github', link: 'https://github.com/SuperiorChuo/gopherforge' }],
    search: {
      provider: 'algolia',
      options: {
        // 索引由 website/scripts/algolia-index.mjs 在 deploy-demo 工作流中推送（自建管道，非官方 crawler）
        appId: '23Y7MRK7R7',
        apiKey: algoliaPublicSearchId,
        indexName: 'gopherforge',
        locales: {
          root: {
            placeholder: '搜索文档',
            searchParameters: { facetFilters: ['lang:zh-CN'] },
            translations: {
              button: { buttonText: '搜索文档', buttonAriaLabel: '搜索文档' },
              modal: {
                searchBox: {
                  resetButtonTitle: '清除查询条件',
                  resetButtonAriaLabel: '清除查询条件',
                  cancelButtonText: '取消',
                  cancelButtonAriaLabel: '取消',
                },
                startScreen: {
                  recentSearchesTitle: '搜索历史',
                  noRecentSearchesText: '没有搜索历史',
                  saveRecentSearchButtonTitle: '保存至搜索历史',
                  removeRecentSearchButtonTitle: '从搜索历史中移除',
                  favoriteSearchesTitle: '收藏',
                  removeFavoriteSearchButtonTitle: '从收藏中移除',
                },
                errorScreen: { titleText: '无法获取结果', helpText: '你可能需要检查网络连接' },
                footer: { selectText: '选择', navigateText: '切换', closeText: '关闭', searchByText: '搜索提供者' },
                noResultsScreen: {
                  noResultsText: '无法找到相关结果',
                  suggestedQueryText: '你可以尝试查询',
                  reportMissingResultsText: '你认为该查询应该有结果？',
                  reportMissingResultsLinkText: '点击反馈',
                },
              },
            },
          },
          en: {
            placeholder: 'Search docs',
            searchParameters: { facetFilters: ['lang:en-US'] },
          },
        },
      },
    },
  },
})
