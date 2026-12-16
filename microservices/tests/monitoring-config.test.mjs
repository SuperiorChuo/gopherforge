import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const read = path => readFileSync(new URL(path, import.meta.url), 'utf8')
const compose = read('../docker-compose.yml')
const prometheus = read('../../platform/deploy/prometheus/prometheus.yml')
const swarm = read('../../platform/deploy/prometheus/prometheus.swarm.yml')
const dashboards = '../../platform/deploy/grafana/provisioning/dashboards/'
const services = {
  auth: 8082, identity: 8083, system: 8084, audit: 8085, file: 8086,
  ai: 8087, im: 8088, cc: 8089, ticket: 8094, notify: 8095, bpm: 8096,
}

test('default monitoring targets actual Compose names with stable service labels', () => {
  assert.doesNotMatch(prometheus, /tasks\./)
  for (const [service, port] of Object.entries(services)) {
    const name = `go-admin-kit-${service}`
    const config = compose.split(`  ${service}-service:`)[1]?.split(/\n  [\w-]+:/)[0]
    assert.ok(config?.includes(`container_name: ${name}`), `${service} container name`)
    assert.match(prometheus, new RegExp(`targets: \\["${name}:${port}"\\]\\s+labels: \\{ service: ${service} \\}`))
  }
  assert.match(compose, /\$\{PROMETHEUS_CONFIG_FILE:-\.\.\/platform\/deploy\/prometheus\/prometheus\.yml\}/)
})

test('Swarm keeps per-replica discovery in an explicitly selectable configuration', () => {
  assert.match(swarm, /dns_sd_configs:/)
  for (const [service, port] of Object.entries(services)) {
    assert.ok(swarm.includes(`{ names: ["tasks.gak_${service}-service"], type: A, port: ${port} }`), service)
  }
  assert.match(swarm, /target_label: service/)
  assert.ok(swarm.includes('regex: tasks\\.gak_(.+)-service'))
})

test('public dashboard UID and all application metric panels remain usable', () => {
  const dashboard = JSON.parse(read(`${dashboards}services-overview.json`))
  const metrics = read('../services/shared/pkg/metrics/metrics.go')
  assert.equal(dashboard.uid, 'gak-services')
  const expressions = dashboard.panels.flatMap(panel => panel.targets.map(target => target.expr))
  for (const metric of [
    'go_admin_kit_http_requests_total', 'go_admin_kit_http_request_errors_total',
    'go_admin_kit_http_request_duration_seconds_bucket', 'go_admin_kit_http_in_flight_requests',
    'go_admin_kit_go_goroutines', 'go_admin_kit_go_memory_alloc_bytes',
    'go_admin_kit_db_in_use_connections', 'go_admin_kit_db_open_connections',
  ]) {
    assert.ok(expressions.some(expr => expr.includes(metric)), `missing panel: ${metric}`)
    assert.ok(metrics.includes(metric), `not exported: ${metric}`)
  }
  assert.ok(expressions.includes('up{job="go-admin-kit-services"}'))
  const errors = dashboard.panels.find(panel => panel.id === 3)
  assert.equal(errors.fieldConfig.defaults.unit, 'percent')
  assert.match(errors.targets[0].expr, /^100 \* .* \/ .*http_requests_total/)
  assert.ok(expressions.some(expr => expr.includes('histogram_quantile(0.95')))
})

test('Swarm monitoring covers allinone-core, live alerts, Promtail stack prefixes, and active PG panels', () => {
  const alerts = read('../../platform/deploy/prometheus/rules/alerts.yml')
  const promtail = read('../../platform/deploy/loki/promtail-config.yml')
  const overview = JSON.parse(read(`${dashboards}platform-overview.json`))

  // allinone-core Swarm scrape target & service relabeling
  assert.ok(swarm.includes('{ names: ["tasks.gak-core_allinone-core"], type: A, port: 8080 }'))
  assert.ok(swarm.includes('regex: tasks\\.gak-core_(.+)'))

  // PostgresSlowQueries must not apply rate() to a gauge; use stat_statements counters
  assert.doesNotMatch(alerts, /rate\(pg_stat_statements_mean_exec_time_seconds/)
  assert.match(alerts, /rate\(pg_stat_statements_seconds_total\[5m\]\)/)
  assert.match(alerts, /rate\(pg_stat_statements_calls_total\[5m\]\)/)

  // CertificateExpiring must not reference undeployed blackbox_exporter metrics
  assert.doesNotMatch(alerts, /probe_ssl_earliest_cert_expiry/)
  assert.match(alerts, /traefik_tls_certs_not_after\{job="traefik", cn!="TRAEFIK DEFAULT CERT"\}/)

  // Promtail service label strips both gak_ and gak-core_ prefixes cleanly
  const regexMatch = promtail.match(/source_labels:\s*\[container\]\s*\n\s*regex:\s*(.+)\s*\n\s*target_label:\s*service/)
  assert.ok(regexMatch, 'promtail container->service relabel regex missing')
  const serviceRegex = new RegExp(`^${regexMatch[1].trim()}`)
  for (const [container, expected] of [
    ['gak_cc-service.1.abc123', 'cc'],
    ['gak_auth-service.2.xyz789', 'auth'],
    ['gak-core_allinone-core.1.abc123', 'allinone-core'],
    ['gak-core_allinone-core', 'allinone-core'],
    ['allinone-core', 'allinone-core'],
    ['cc-service', 'cc'],
  ]) {
    const match = container.match(serviceRegex)
    assert.equal(match?.[1], expected, `promtail label for ${container}`)
  }

  // platform-overview.json must not query disabled stat_user_tables metrics
  const overviewExprs = overview.panels.flatMap(panel => panel.targets.map(target => target.expr))
  assert.ok(
    overviewExprs.every(expr => !expr.includes('pg_stat_user_tables_n_dead_tup')),
    'dead pg_stat_user_tables_n_dead_tup query still present',
  )
  assert.ok(overviewExprs.some(expr => expr.includes('pg_stat_database_deadlocks')))
  assert.ok(overviewExprs.some(expr => expr.includes('pg_stat_database_temp_bytes')))
})

test('Swarm stacks and Compose infra enforce zero-downtime rolling updates, pool headroom, and limits', () => {
  const stack = read('../docker-stack.yml')
  const allinone = read('../docker-stack.allinone.yml')
  const infra = read('../docker-compose.infra.yml')

  // No Swarm service replaces multiple replicas simultaneously
  assert.doesNotMatch(stack, /parallelism:\s*2\b/)
  assert.doesNotMatch(allinone, /parallelism:\s*2\b/)

  const goServices = ['auth', 'identity', 'file', 'ai', 'notify', 'im', 'monitor', 'system', 'audit', 'cc', 'ticket', 'bpm']
  for (const svc of goServices) {
    const block = stack.split(`  ${svc}-service:`)[1]?.split(/\n  [\w-]+:|\nnetworks:/)[0]
    assert.ok(block, `missing ${svc}-service in docker-stack.yml`)
    assert.match(block, /stop_grace_period:\s*25s/, `${svc} stop_grace_period`)
    assert.match(block, /SHUTDOWN_DRAIN_SECONDS:\s*"5"/, `${svc} SHUTDOWN_DRAIN_SECONDS`)
    assert.match(block, /update_config:[\s\S]*?order:\s*start-first[\s\S]*?parallelism:\s*1[\s\S]*?delay:\s*3s/, `${svc} update_config`)
    assert.match(block, new RegExp(`traefik\\.http\\.services\\.${svc}\\.loadbalancer\\.healthcheck\\.path:\\s*/api/v1/`), `${svc} LB healthcheck`)
  }

  // allinone-core pool headroom & graceful drain
  assert.match(allinone, /DB_MAX_OPEN_CONNS:\s*"25"/)
  assert.match(allinone, /SHUTDOWN_DRAIN_SECONDS:\s*"5"/)
  assert.match(allinone, /stop_grace_period:\s*25s/)
  assert.match(allinone, /update_config:[\s\S]*?order:\s*start-first[\s\S]*?parallelism:\s*1[\s\S]*?delay:\s*3s/)

  // Gateway Swarm refresh and Compose router parity
  assert.match(compose, /--providers\.swarm\.refreshSeconds=3s/)
  assert.match(compose, /traefik\.http\.routers\.auth\.rule:[^\n]*PathPrefix\(`\/api\/v1\/login-security\/`\)/)
  assert.match(compose, /traefik\.http\.routers\.audit\.rule:[^\n]*Path\(`\/api\/v1\/security-events`\)[^\n]*PathPrefix\(`\/api\/v1\/login-risk-events\/`\)/)

  // Infra services have stat_statements enabled, log rotation, and CPU/RAM caps
  assert.match(infra, /--collector\.stat_statements/)
  for (const infraSvc of [
    'go-admin-kit-postgres',
    'go-admin-kit-postgres-exporter',
    'go-admin-kit-consul',
    'go-admin-kit-redis',
    'go-admin-kit-redis-exporter',
    'go-admin-kit-nats',
    'go-admin-kit-minio',
  ]) {
    const block = infra.split(`  ${infraSvc}:`)[1]?.split(/\n  [\w-]+:|\nnetworks:/)[0]
    assert.ok(block, `missing ${infraSvc} in docker-compose.infra.yml`)
    assert.match(block, /mem_limit:\s*\S+/, `${infraSvc} mem_limit`)
    assert.match(block, /cpus:\s*"?\d/, `${infraSvc} cpus`)
    assert.match(block, /logging:\s*\n\s+driver:\s*json-file[\s\S]*?max-size:\s*"20m"[\s\S]*?max-file:\s*"5"/, `${infraSvc} logging`)
  }
})

test('OTel Collector omits stdout debug exporter and Compose gates tracing stack behind monitoring profile', () => {
  const otelConfig = read('../../platform/deploy/otel-collector/config.yaml')

  // Active traces pipeline exports to otlp/jaeger only (no stdout debug span dump spam)
  assert.match(otelConfig, /exporters:\s*\n\s*-\s*otlp\/jaeger\b/)
  assert.doesNotMatch(otelConfig, /^\s*-\s*debug\s*$/m)
  assert.doesNotMatch(otelConfig, /^\s*debug:\s*$/m)

  // otel-collector and jaeger are gated behind the monitoring profile
  const serviceBlock = (name) => compose.split(`\n  ${name}:`)[1]?.split(/\n  [\w-]+:|\nnetworks:/)[0]
  for (const svc of ['otel-collector', 'jaeger']) {
    const block = serviceBlock(svc)
    assert.ok(block, `missing ${svc} in docker-compose.yml`)
    assert.match(block, /profiles:\s*\n\s*-\s*monitoring/, `${svc} must be gated by monitoring profile`)
  }

  // Jaeger keeps Wave 1 loopback-only hardening (no unauthenticated Traefik router)
  const jaegerBlock = serviceBlock('jaeger')
  assert.match(jaegerBlock, /"127\.0\.0\.1:\$\{JAEGER_PORT:-16686\}:16686"/)
  assert.doesNotMatch(jaegerBlock, /traefik\.enable:\s*"true"/)

  // Gateway must not unconditionally enable OTLP export while otel-collector is behind monitoring profile
  const gatewayBlock = serviceBlock('gateway')
  assert.ok(gatewayBlock, 'missing gateway in docker-compose.yml')
  assert.doesNotMatch(gatewayBlock, /^\s*-\s*--tracing\.otlp\b/m)
})
