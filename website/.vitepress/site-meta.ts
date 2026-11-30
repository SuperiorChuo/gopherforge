export const SITE_META = {
  name: 'GopherForge',
  release: {
    version: '0.8.0',
    tag: 'v0.8.0',
    url: 'https://github.com/SuperiorChuo/gopherforge/releases/tag/v0.8.0',
  },
  candidate: {
    version: '0.9.0',
    tag: 'v0.9.0',
    status: 'unreleased',
  },
  urls: {
    repository: 'https://github.com/SuperiorChuo/gopherforge',
    demo: 'https://superiorchuo.github.io/gopherforge/',
    docs: 'https://superiorchuo.github.io/gopherforge/docs',
  },
  architecture: {
    goServices: 16,
    releaseImages: 17,
  },
  stack: {
    go: '1.27.4',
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
