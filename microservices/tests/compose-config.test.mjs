import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

const microservicesRoot = new URL('../', import.meta.url)

function configuredServices() {
  const output = execFileSync(
    'docker',
    ['compose', '--env-file', '.env.example', 'config', '--services'],
    { cwd: microservicesRoot, encoding: 'utf8' },
  )
  return new Set(output.trim().split(/\s+/).filter(Boolean))
}

test('示例环境默认启用完整微服务应用栈', () => {
  const services = configuredServices()

  for (const service of [
    'migrate',
    'gateway',
    'frontend',
    'auth-service',
    'identity-service',
    'system-service',
    'audit-service',
    'file-service',
    'ai-service',
    'im-service',
    'cc-service',
    'ticket-service',
    'bpm-service',
    'notify-service',
  ]) {
    assert.ok(services.has(service), `Compose 未启用服务: ${service}`)
  }
})

test('静态前端入口把 API、上传与 IM WebSocket 请求代理到共享 gateway', () => {
  const nginx = readFileSync(new URL('../web/nginx.conf', import.meta.url), 'utf8')

  assert.match(nginx, /resolver\s+127\.0\.0\.11\s+valid=\d+s\s+ipv6=off\s*;/)
  assert.match(nginx, /set\s+\$gateway_upstream\s+http:\/\/go-admin-kit-gateway:80\s*;/)

  for (const path of ['/api/', '/uploads/']) {
    const escapedPath = path.replaceAll('/', '\\/')
    assert.match(
      nginx,
      new RegExp(`location\\s+${escapedPath}\\s*\\{[\\s\\S]*?proxy_pass\\s+\\$gateway_upstream\\s*;`),
      `Nginx 缺少 ${path} 到 gateway 的代理`,
    )
  }

  assert.match(
    nginx,
    /location\s*=\s*\/im\/ws\s*\{[\s\S]*?proxy_pass\s+\$gateway_upstream\s*;/,
  )
  assert.doesNotMatch(nginx, /location\s+\/im\/\s*\{/, '不能把 IM 管理页整体代理到后端')
  assert.match(nginx, /proxy_http_version\s+1\.1\s*;/)
  assert.match(nginx, /proxy_set_header\s+Host\s+\$http_host\s*;/)
  assert.match(nginx, /proxy_set_header\s+X-Real-IP\s+\$remote_addr\s*;/)
  assert.match(nginx, /proxy_set_header\s+X-Forwarded-For\s+\$proxy_add_x_forwarded_for\s*;/)
  assert.match(nginx, /proxy_set_header\s+X-Forwarded-Proto\s+\$scheme\s*;/)
  assert.match(nginx, /proxy_set_header\s+Upgrade\s+\$http_upgrade\s*;/)
  assert.match(nginx, /proxy_set_header\s+Connection\s+\$connection_upgrade\s*;/)
})

test('根目录快速开始包含共享网络和独立 infra 栈前置步骤', () => {
  const readme = readFileSync(new URL('../../README.md', import.meta.url), 'utf8')
  const start = readme.indexOf('## 快速开始')
  const end = readme.indexOf('| 入口', start)
  assert.ok(start !== -1 && end > start, 'README.md 缺少「## 快速开始」段落或入口表')
  const quickStart = readme.slice(start, end)

  assert.match(quickStart, /docker network inspect go-admin-kit-net/)
  assert.match(quickStart, /docker compose -p go-admin-kit-infra -f docker-compose\.infra\.yml up -d/)
  assert.match(quickStart, /docker compose --profile compose-fallback up -d --build/)
})

test('Makefile 的完整启动入口包含共享网络和独立 infra 栈前置步骤', () => {
  const makefile = readFileSync(new URL('../Makefile', import.meta.url), 'utf8')

  assert.match(makefile, /docker network inspect go-admin-kit-net/)
  assert.match(makefile, /docker compose -p go-admin-kit-infra -f docker-compose\.infra\.yml up -d/)
  assert.match(makefile, /docker compose --profile compose-fallback up -d --build/)
})

test('远端割接脚本显式启用 compose-fallback profile', () => {
  const deployScripts = [
    '../../scripts/ops/infra-split-cutover.sh',
    '../../scripts/ops/overlay-net-cutover.sh',
  ].map((path) => readFileSync(new URL(path, import.meta.url), 'utf8'))

  for (const script of deployScripts) {
    assert.match(script, /APP_PROFILES=\(\x27?--profile compose-fallback/)
  }
})

test('CI 使用隔离 Swarm 入口规划、启动、诊断和清理', () => {
  const ci = readFileSync(new URL('../../.github/workflows/ci.yml', import.meta.url), 'utf8')
  for (const command of ['plan', 'up', 'diagnostics', 'down']) {
    assert.match(ci, new RegExp(`node microservices/scripts/ci-swarm\\.mjs ${command}\\b`))
  }
})

test('独立 infra 栈入口先创建 external 共享网络', () => {
  const entrypoints = [
    '../../LOCAL_SETUP.md',
    '../../docs/deployment.md',
    '../../microservices/services/monitor/README.md',
  ]

  for (const path of entrypoints) {
    const content = readFileSync(new URL(path, import.meta.url), 'utf8')
    assert.match(
      content,
      /docker network inspect go-admin-kit-net[\s\S]*docker compose -p go-admin-kit-infra -f docker-compose\.infra\.yml up -d/,
      `${path} 缺少共享网络前置步骤`,
    )
  }
})

test('Swarm 主入口先保证 infra 与 gateway，再通过 stack 更新业务服务', () => {
  const script = readFileSync(new URL('../../scripts/swarm-redeploy.sh', import.meta.url), 'utf8')

  assert.match(script, /docker network create[\s\S]*--driver overlay[\s\S]*--attachable/)
  assert.match(
    script,
    /docker compose[\s\S]*docker-compose\.infra\.yml[\s\S]*--profile storage[\s\S]*up -d/,
  )
  assert.match(
    script,
    /docker compose[\s\S]*--profile compose-fallback[\s\S]*up -d[\s\S]*gateway/,
  )
  assert.match(script, /docker stack deploy/)
  assert.match(script, /docker service update(?:\s+--no-resolve-image)?(?:\s+--image\s+"[^"]+")?\s+--force/)
  assert.doesNotMatch(
    script,
    /docker compose --profile compose-fallback up -d --build "\$\{SVCS\[@\]\}"/,
  )
})

test('本机远端部署入口把业务服务交给 Swarm、把 gateway 留在 Compose', () => {
  const script = readFileSync(new URL('../../scripts/deploy.sh', import.meta.url), 'utf8')

  assert.match(script, /scripts\/swarm-redeploy\.sh/)
  assert.match(script, /COMPOSE_SVCS=" gateway prometheus grafana "/)
  assert.match(script, /docker compose --profile compose-fallback up -d --build/)
})

test('边缘证书由 system 唯一接管 HTTP-01 并通过 file provider 动态加载', () => {
  const compose = readFileSync(new URL('../docker-compose.yml', import.meta.url), 'utf8')
  const stack = readFileSync(new URL('../docker-stack.yml', import.meta.url), 'utf8')

  assert.match(compose, /--entrypoints\.web\.allowACMEByPass=true/)
  assert.match(compose, /--providers\.file\.directory=\/var\/lib\/go-admin-kit\/edgecert\/traefik-dynamic/)
  assert.match(compose, /--providers\.file\.watch=true/)
  assert.doesNotMatch(compose, /--certificatesresolvers\.letsencrypt\.acme\./)
  assert.match(compose, /EDGE_CERT_HOST_DIR[^\n]*:\/var\/lib\/go-admin-kit\/edgecert:ro/)
  assert.match(stack, /source:\s*edge_cert_encryption_key[\s\S]*target:\s*edge_cert_encryption_key/)
  assert.match(stack, /edge_cert_encryption_key:[\s\S]*external:\s*true/)
  assert.match(stack, /system-service:[\s\S]*?EDGE_CERT_CLEAR_LEGACY_SECRETS:[\s\S]*?replicas:\s*2[\s\S]*?update_config:[\s\S]*?order:\s*start-first[\s\S]*?rollback_config:[\s\S]*?order:\s*start-first/)
})

test('Swarm 重部署在滚动 system 前强制检查密钥和持久目录', () => {
  const script = readFileSync(new URL('../../scripts/swarm-redeploy.sh', import.meta.url), 'utf8')
  const rotation = readFileSync(new URL('../docker-stack.edge-cert-rotation.yml', import.meta.url), 'utf8')

  assert.match(script, /ensure_edge_cert_storage/)
  assert.match(script, /load_edge_cert_selectors/)
  assert.match(script, /EDGE_CERT_SELECTOR_KEYS=/)
  assert.match(script, /while IFS='=' read -r key value/)
  assert.doesNotMatch(script, /(?:^|\n)\s*(?:source|\.)\s+(?:"?\.env"?|<\()/)
  assert.match(script, /install -d -m 07[07]0 -o 10001 -g 10001/)
  assert.match(script, /docker secret inspect "\$EDGE_CERT_ENCRYPTION_SECRET_NAME"/)
  assert.match(script, /EDGE_CERT_PREVIOUS_ENCRYPTION_SECRET_NAME/)
  assert.match(script, /docker-stack\.edge-cert-rotation\.yml/)
  assert.match(rotation, /target:\s*edge_cert_previous_encryption_key/)
  assert.match(rotation, /replicas:\s*1[\s\S]*?update_config:[\s\S]*?order:\s*stop-first[\s\S]*?rollback_config:[\s\S]*?order:\s*stop-first/)
})

test('回滚入口按已存在的 Swarm 服务优先回滚，否则保留 Compose fallback', () => {
  const script = readFileSync(new URL('../../scripts/ops/rollback.sh', import.meta.url), 'utf8')

  assert.match(script, /docker service inspect/)
  assert.match(script, /docker service update --image/)
  assert.match(script, /docker compose --profile compose-fallback/)
})

test('网关入口统一在 web 与 websecure 首跳剥离伪造 X-Auth 头，且 Swarm 各服务追踪名独立', () => {
  const compose = readFileSync(new URL('../docker-compose.yml', import.meta.url), 'utf8')
  const stack = readFileSync(new URL('../docker-stack.yml', import.meta.url), 'utf8')

  assert.match(compose, /--entrypoints\.web\.http\.middlewares=auth-sanitize@docker,/)
  assert.match(compose, /--entrypoints\.websecure\.http\.middlewares=auth-sanitize@docker,/)
  assert.doesNotMatch(stack, /TRACING_SERVICE_NAME:.*go-admin-kit-api/)

  for (const svc of [
    'auth', 'identity', 'file', 'ai', 'notify', 'im', 'monitor',
    'system', 'audit', 'cc', 'ticket', 'bpm',
  ]) {
    assert.match(
      stack,
      new RegExp(`TRACING_SERVICE_NAME:\\s*go-admin-kit-${svc}\\b`),
      `docker-stack.yml 缺少独立追踪名 go-admin-kit-${svc}`,
    )
  }
})

test('Redis 禁止静默驱逐安全态键且业务服务默认数据库连接池不超卖 PG 上限', () => {
  const infra = readFileSync(new URL('../docker-compose.infra.yml', import.meta.url), 'utf8')
  const connpool = readFileSync(new URL('../services/shared/pkg/connpool/connpool.go', import.meta.url), 'utf8')
  const aiDefaults = readFileSync(new URL('../services/ai/internal/config/defaults.go', import.meta.url), 'utf8')

  assert.match(infra, /--maxmemory-policy noeviction/)
  assert.doesNotMatch(infra, /--maxmemory-policy (?:volatile|allkeys)-/)
  assert.match(connpool, /DefaultMaxOpenConns\s*=\s*10\b/)
  assert.match(aiDefaults, /MaxOpenConns:\s*10,/)
})

test('基础服务 identity/system/file/audit 在网关启用 ForwardAuth 且保留开放通道', () => {
  const stack = readFileSync(new URL('../docker-stack.yml', import.meta.url), 'utf8')
  const compose = readFileSync(new URL('../docker-compose.yml', import.meta.url), 'utf8')

  for (const svc of ['identity', 'system', 'file', 'audit']) {
    assert.match(
      stack,
      new RegExp(`traefik\\.http\\.routers\\.${svc}\\.middlewares:\\s*auth-chain@docker`),
      `docker-stack.yml 缺少 ${svc} ForwardAuth`,
    )
    assert.match(
      compose,
      new RegExp(`traefik\\.http\\.routers\\.${svc}\\.middlewares:\\s*auth-chain\\b`),
      `docker-compose.yml 缺少 ${svc} ForwardAuth`,
    )
  }

  for (const [openRouter, rulePattern] of [
    ['system-open', /Path\(`\/api\/v1\/ws\/notifications`\)/],
    ['file-open', /PathPrefix\(`\/api\/v1\/files\/avatars\/`\)[\s\S]*PathPrefix\(`\/uploads\/`\)/],
  ]) {
    assert.match(stack, new RegExp(`traefik\\.http\\.routers\\.${openRouter}\\.rule:\\s*${rulePattern.source}`))
    assert.doesNotMatch(stack, new RegExp(`traefik\\.http\\.routers\\.${openRouter}\\.middlewares:`))
    assert.match(compose, new RegExp(`traefik\\.http\\.routers\\.${openRouter}\\.rule:\\s*"?${rulePattern.source}"?`))
    assert.doesNotMatch(compose, new RegExp(`traefik\\.http\\.routers\\.${openRouter}\\.middlewares:`))
  }

  assert.match(compose, /traefik\.http\.routers\.cc-open\.middlewares:\s*auth-sanitize\b/)
  assert.match(stack, /traefik\.http\.routers\.cc-open\.middlewares:\s*auth-sanitize@docker\b/)
})

test('Consul 收口为可选 profile，Compose 与 Swarm 默认统一走原生 DNS 发现并共享公共 env 锚点', () => {
  const infra = readFileSync(new URL('../docker-compose.infra.yml', import.meta.url), 'utf8')
  const compose = readFileSync(new URL('../docker-compose.yml', import.meta.url), 'utf8')
  const stack = readFileSync(new URL('../docker-stack.yml', import.meta.url), 'utf8')
  const allinone = readFileSync(new URL('../docker-stack.allinone.yml', import.meta.url), 'utf8')

  const consulBlock = infra.split('  go-admin-kit-consul:')[1]?.split(/\n  [\w-]+:|\nnetworks:/)[0]
  assert.ok(consulBlock, 'docker-compose.infra.yml 缺少 go-admin-kit-consul')
  assert.match(consulBlock, /profiles:\s*\n\s*-\s*consul\b/, 'go-admin-kit-consul 必须挂 consul profile')

  for (const [name, content] of [
    ['docker-compose.yml', compose],
    ['docker-stack.yml', stack],
  ]) {
    assert.match(content, /^x-service-env:\s*&service-env\b/m, `${name} 缺少 x-service-env 锚点`)
    assert.match(content, /CONSUL_ADDR:\s*\$\{CONSUL_ADDR:-disabled\}/, `${name} 未默认关闭 Consul`)
    assert.match(content, /GRPC_DISCOVERY_MODE:\s*\$\{GRPC_DISCOVERY_MODE:-dns\}/, `${name} 未默认启用 DNS 发现`)
    for (const svc of ['auth', 'identity', 'file', 'ai', 'notify', 'im', 'monitor', 'system', 'audit', 'cc', 'ticket', 'bpm']) {
      const block = content.split(`  ${svc}-service:`)[1]?.split(/\n  [\w-]+:|\nnetworks:/)[0]
      assert.ok(block, `${name} 缺少 ${svc}-service`)
      assert.match(block, /<<:\s*(?:\*service-env|\[[^\]]*\*service-env[^\]]*\])/, `${name} ${svc}-service 未复用 *service-env`)
    }
  }

  assert.match(stack, /GRPC_DNS_PREFIX:\s*\$\{GRPC_DNS_PREFIX:-auto\}/, 'docker-stack.yml 应默认启用 GRPC_DNS_PREFIX=auto')
  assert.match(allinone, /GRPC_DNS_PREFIX:\s*\$\{GRPC_DNS_PREFIX:-auto\}/, 'docker-stack.allinone.yml 应默认启用 GRPC_DNS_PREFIX=auto')
})
