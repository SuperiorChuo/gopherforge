export const SITE_META = {
  name: 'GopherForge',
  release: {
    version: '2.1.0',
    tag: 'v2.1.0',
    url: 'https://github.com/SuperiorChuo/gopherforge/releases/tag/v2.1.0',
  },
  urls: {
    repository: 'https://github.com/SuperiorChuo/gopherforge',
    demo: 'https://superiorchuo.github.io/gopherforge/',
    docs: 'https://superiorchuo.github.io/gopherforge/docs',
  },
  architecture: {
    goServices: 12,
    releaseImages: 14,
  },
  stack: {
    go: '1.27.5',
    node: '24',
    react: '19',
    antd: '6',
    postgres: '18',
  },
  ports: {
    gateway: 8000,
    frontend: 3000,
    vite: 5174,
    viteLan: 13200,
  },
  composeProfiles: {
    monitoring: 'monitoring',
    tracing: 'tracing',
  },
  homepageCommands: ['make compose-up', 'make smoke-api', 'make test'],
} as const
