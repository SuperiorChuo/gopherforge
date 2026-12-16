import type { MonitorAlertSilence, OpsTaskRun } from '@/api/monitor'
import { daysAgo, hoursAgo, nextID, now, paged, type DemoRoute } from './types'

const serverInfo = {
  cpu: { model_name: 'Demo vCPU (4) @ 2.50GHz', cores: 4, used_percent: 23.6 },
  memory: { total: 8 * 1024 ** 3, used: 3.1 * 1024 ** 3, free: 4.9 * 1024 ** 3, used_percent: 38.7 },
  disk: { total: 120 * 1024 ** 3, used: 42 * 1024 ** 3, free: 78 * 1024 ** 3, used_percent: 35.0 },
  os: { go_os: 'linux', arch: 'amd64', compiler: 'gc', go_version: 'go1.27.0', num_goroutine: 86, hostname: 'demo-node-1', platform: 'debian', boot_time: '2026-07-01 08:00:00' },
}

const mysqlInfo = {
  version: 'PostgreSQL 18.3',
  uptime_seconds: 1728000,
  database: { host: 'postgres', port: 5432, name: 'go_admin_kit', charset: 'UTF8', collation: '', table_count: 73, size_bytes: 268435456, size: '256.0 MB' },
  connections: { max_open_conns: 50, open_conns: 8, in_use: 2, idle: 6, wait_count: 0, wait_duration: '0s', threads_connected: 8, threads_running: 2, max_connections: 100, max_used_connections: 12, total_connections: 8 },
  queries: { questions: 182340, qps: 10.5, slow_queries: 0, selects: 1203400, inserts: 5230, updates: 3120, deletes: 89 },
  traffic: { bytes_received: 734003200, bytes_sent: 5368709120, bytes_received_human: '700.0 MB', bytes_sent_human: '5.0 GB' },
}

const redisInfo = {
  server: { version: '8.0.2', os: 'Linux 6.8', mode: 'standalone', uptime: '1728000', uptime_seconds: 1728000, arch_bits: '64', process_id: 1, tcp_port: 6379 },
  memory: { used: '18.5M', peak: '24.1M', lua: '0B', fragmentation: '1.08', used_bytes: 19398656, peak_bytes: 25270272, rss: '20.0M', maxmemory: '512.0 MB', mem_allocator: 'jemalloc-5.3.0', dataset: '12.2M', overhead: '6291456' },
  stats: { connections: '6', ops: '42', keys: 1286, hit_rate: '98.6%', total_connections_received: 1830, total_commands_processed: 4203911, keyspace_hits: 402011, keyspace_misses: 5721, expired_keys: 1203, evicted_keys: 0 },
  clients: { connected: 6, blocked: 0, tracking: 0 },
  pool: { hits: 5021, misses: 12, timeouts: 0, total_conns: 10, idle_conns: 8, stale_conns: 0 },
  keyspace: { dbsize: 1286, dbs: [{ name: 'db0', keys: 1286, expires: 320 }] },
}

const jobs = [
  { id: 1, name: 'PG 每日备份', group_name: 'ops', cron_expression: '0 3 * * *', invoke_target: 'HealthCheck', description: '全量备份到对象存储', status: 1, concurrent: 0, last_run_time: daysAgo(0, 3), next_run_time: daysAgo(-1, 3), created_at: daysAgo(60) },
  { id: 2, name: '日志轮转清理', group_name: 'ops', cron_expression: '30 4 * * 0', invoke_target: 'CleanExpiredLogs', description: '清理 30 天前日志', status: 1, concurrent: 0, last_run_time: daysAgo(2, 4), next_run_time: daysAgo(-5, 4), created_at: daysAgo(60) },
  { id: 3, name: '在线用户对账', group_name: 'system', cron_expression: '*/10 * * * *', invoke_target: 'HealthCheck', description: 'Redis 与 DB 对账', status: 0, concurrent: 1, last_run_time: daysAgo(1, 8), next_run_time: undefined, created_at: daysAgo(30) },
]

const jobLogs = [
  { id: 1, job_id: 1, job_name: 'PG 每日备份', status: 1, message: '备份完成（256 MB）', duration: 8420, created_at: daysAgo(0, 3) },
  { id: 2, job_id: 2, job_name: '日志轮转清理', status: 1, message: '清理过期日志 128 条', duration: 640, created_at: daysAgo(2, 4) },
  { id: 3, job_id: 3, job_name: '在线用户对账', status: 0, message: '演示超时模拟', duration: 15020, created_at: daysAgo(1, 8) },
]

const taskRuns: OpsTaskRun[] = [
  { id: 1, run_id: 'tr-20261216-01', task_key: 'ops.pg_backup', service: 'monitor', description: 'PG 每日逻辑备份与校验', source: 'ops-cron', trigger_type: 'schedule', status: 'succeeded', attempt: 1, correlation_id: 'corr-demo-01', started_at: hoursAgo(4), finished_at: hoursAgo(4), duration_ms: 8500, message: 'backup verified sha256 ok', error_message: '', created_at: hoursAgo(4) },
  { id: 2, run_id: 'tr-20261216-02', task_key: 'ticket.sla_scan', service: 'ticket', description: '工单 SLA 超时升级巡检', source: 'worker', trigger_type: 'ticker', status: 'succeeded', attempt: 1, correlation_id: 'corr-demo-02', started_at: hoursAgo(1), finished_at: hoursAgo(1), duration_ms: 145, message: 'scanned 8 open tickets, 1 escalated', error_message: '', created_at: hoursAgo(1) },
  { id: 3, run_id: 'tr-20261216-03', task_key: 'notify.outbox_dispatch', service: 'notify', description: '通知 Outbox 异步投递', source: 'worker', trigger_type: 'ticker', status: 'succeeded', attempt: 1, correlation_id: 'corr-demo-03', started_at: hoursAgo(0.5), finished_at: hoursAgo(0.5), duration_ms: 92, message: 'delivered 14 messages', error_message: '', created_at: hoursAgo(0.5) },
  { id: 4, run_id: 'tr-20261215-09', task_key: 'ai.kb_url_sync', service: 'ai', description: '知识库外部 URL 定时同步', source: 'scheduler', trigger_type: 'schedule', status: 'failed', attempt: 2, correlation_id: 'corr-demo-04', started_at: daysAgo(1, 2), finished_at: daysAgo(1, 2), duration_ms: 3012, message: '', error_message: 'upstream timeout after 3000ms', created_at: daysAgo(1, 2) },
]

const alertMetrics = [
  { key: 'system.cpu.used_percent', title: 'CPU used', unit: 'percent', description: 'Host CPU utilization', operators: ['gt', 'gte', 'lt', 'lte'] },
  { key: 'system.memory.used_percent', title: 'Memory used', unit: 'percent', description: 'Host memory utilization', operators: ['gt', 'gte', 'lt', 'lte'] },
  { key: 'system.disk.used_percent', title: 'Disk used', unit: 'percent', description: 'Root filesystem utilization', operators: ['gt', 'gte', 'lt', 'lte'] },
  { key: 'postgres.connections.percent', title: 'PostgreSQL connections', unit: 'percent', description: 'Used PostgreSQL connections as a percentage of max_connections', operators: ['gt', 'gte', 'lt', 'lte'] },
  { key: 'redis.memory.used_bytes', title: 'Redis memory used', unit: 'bytes', description: 'Redis used_memory in bytes', operators: ['gt', 'gte', 'lt', 'lte'] },
  { key: 'redis.clients.connected', title: 'Redis connected clients', unit: 'count', description: 'Connected Redis client count', operators: ['gt', 'gte', 'lt', 'lte'] },
]

type DemoAlertRule = {
  id: number
  name: string
  metric: string
  target?: string
  min_requests?: number
  operator: string
  threshold: number
  duration_seconds: number
  severity: string
  enabled: boolean
  notify_on_resolve: boolean
  notify_channels: string[]
  silence_until?: string | null
  state: string
  pending_since: string | null
  firing_since: string | null
  last_value: number | null
  last_evaluated_at: string | null
  last_error: string
  created_at: string
  updated_at: string
}

const alertRules: DemoAlertRule[] = [
  { id: 1, name: 'CPU 使用率过高', metric: 'system.cpu.used_percent', operator: 'gte', threshold: 85, duration_seconds: 300, severity: 'critical', enabled: true, notify_on_resolve: true, notify_channels: ['station', 'email'], silence_until: null, state: 'firing', pending_since: null, firing_since: daysAgo(0, 2), last_value: 92.4, last_evaluated_at: now(), last_error: '', created_at: daysAgo(30), updated_at: now() },
  { id: 2, name: '内存使用率告警', metric: 'system.memory.used_percent', operator: 'gte', threshold: 90, duration_seconds: 600, severity: 'warning', enabled: true, notify_on_resolve: true, notify_channels: ['station'], silence_until: null, state: 'pending', pending_since: daysAgo(0, 1), firing_since: null, last_value: 88.1, last_evaluated_at: now(), last_error: '', created_at: daysAgo(30), updated_at: now() },
  { id: 3, name: '磁盘空间不足', metric: 'system.disk.used_percent', operator: 'gte', threshold: 80, duration_seconds: 0, severity: 'warning', enabled: true, notify_on_resolve: true, notify_channels: ['station'], silence_until: null, state: 'ok', pending_since: null, firing_since: null, last_value: 67.3, last_evaluated_at: now(), last_error: '', created_at: daysAgo(20), updated_at: now() },
  { id: 4, name: 'PG 连接数峰值', metric: 'postgres.connections.percent', operator: 'gte', threshold: 75, duration_seconds: 300, severity: 'critical', enabled: true, notify_on_resolve: false, notify_channels: ['station', 'webhook'], silence_until: null, state: 'ok', pending_since: null, firing_since: null, last_value: 41.0, last_evaluated_at: now(), last_error: '', created_at: daysAgo(20), updated_at: now() },
  { id: 5, name: 'Redis 客户端连接数', metric: 'redis.clients.connected', operator: 'gt', threshold: 200, duration_seconds: 60, severity: 'info', enabled: false, notify_on_resolve: true, notify_channels: ['station'], silence_until: null, state: 'error', pending_since: null, firing_since: null, last_value: null, last_evaluated_at: now(), last_error: 'metric unavailable: redis not reachable', created_at: daysAgo(10), updated_at: now() },
]

const alertEvents = [
  { id: 1, rule_id: 1, rule_name: 'CPU 使用率过高', metric: 'system.cpu.used_percent', severity: 'critical', status: 'firing', value: 92.4, threshold: 85, message: 'CPU 使用率 92.4% >= 阈值 85%，持续 5 分钟', notify_status: 'sent', notify_error: '', delivered_channels: ['station', 'email'], ack_status: 'unacked', ack_by: 0, ack_by_name: '', ack_at: null as string | null, ack_note: '', notified_at: daysAgo(0, 2), created_at: daysAgo(0, 2) },
  { id: 2, rule_id: 1, rule_name: 'CPU 使用率过高', metric: 'system.cpu.used_percent', severity: 'critical', status: 'resolved', value: 58.2, threshold: 85, message: 'CPU 使用率回落至 58.2%，告警恢复', notify_status: 'sent', notify_error: '', delivered_channels: ['station'], ack_status: 'resolved', ack_by: 1, ack_by_name: '演示管理员', ack_at: daysAgo(1, 6) as string | null, ack_note: '已扩容处理', notified_at: daysAgo(1, 6), created_at: daysAgo(1, 6) },
  { id: 3, rule_id: 2, rule_name: '内存使用率告警', metric: 'system.memory.used_percent', severity: 'warning', status: 'firing', value: 88.1, threshold: 90, message: '内存使用率 88.1% 接近阈值，等待确认中', notify_status: 'pending', notify_error: '', delivered_channels: [], ack_status: 'acked', ack_by: 2, ack_by_name: '张三', ack_at: hoursAgo(1) as string | null, ack_note: '正在观察 GC 释放', notified_at: null, created_at: daysAgo(0, 1) },
  { id: 4, rule_id: 5, rule_name: 'Redis 客户端连接数', metric: 'redis.clients.connected', severity: 'info', status: 'resolved', value: 168, threshold: 200, message: '连接数回落至 168，告警恢复', notify_status: 'failed', notify_error: 'smtp auth failed', delivered_channels: [], ack_status: 'resolved', ack_by: 1, ack_by_name: '演示管理员', ack_at: daysAgo(3, 9) as string | null, ack_note: '', notified_at: daysAgo(3, 9), created_at: daysAgo(3, 9) },
]

const alertSilences: MonitorAlertSilence[] = [
  {
    id: 1,
    name: '周日凌晨例行维护窗口',
    metric_pattern: 'system.*',
    target_pattern: '*',
    severity: 'warning',
    starts_at: daysAgo(-2, 2),
    ends_at: daysAgo(-2, 5),
    comment: '数据库冷备与内核补丁升级期间抑制告警',
    enabled: true,
    created_by: 1,
    created_by_name: '演示管理员',
    created_at: daysAgo(5),
    updated_at: daysAgo(5),
  },
]

const metricTrendBase: Record<string, number> = {
  'system.cpu.used_percent': 35,
  'system.memory.used_percent': 62,
  'system.disk.used_percent': 45,
  'postgres.connections.percent': 40,
  'redis.memory.used_bytes': 20 * 1024 * 1024,
  'redis.clients.connected': 6,
}

const metricTrendStepMs: Record<string, number> = { '1h': 60_000, '24h': 300_000, '7d': 3_600_000 }
const metricTrendCount: Record<string, number> = { '1h': 60, '24h': 288, '7d': 168 }
const metricTrendUnit: Record<string, string> = {
  'redis.memory.used_bytes': 'bytes',
  'redis.clients.connected': 'count',
}

function metricTrendPoints(metric: string, range: string) {
  const base = metricTrendBase[metric] ?? 50
  const count = metricTrendCount[range] ?? 60
  const step = metricTrendStepMs[range] ?? 60_000
  const nowMs = Date.now()
  const points: { t: number; value: number }[] = []
  for (let i = 0; i < count; i++) {
    const wave = Math.sin(i / 6) * (base * 0.15)
    const jitter = (Math.sin(i * 1.7) * 0.5 + 0.5) * (base * 0.06)
    const drift = (i / count) * (base * 0.2)
    points.push({ t: nowMs - (count - i) * step, value: Math.max(0, base + wave + jitter + drift) })
  }
  return points
}

const demoGatewayRoutes = [
  { router: 'auth-api@docker', rule: 'PathPrefix(`/api/v1/login`, `/api/v1/auth`, `/api/v1/oauth2`)', service: 'auth@docker', entrypoints: ['web', 'websecure'], middlewares: ['auth-headers@docker', 'rate-limit@file'], priority: 120, status: 'enabled', managed: false, protected: true, instances: 2, healthy_instances: 2 },
  { router: 'system-api@docker', rule: 'PathPrefix(`/api/v1/users`, `/api/v1/roles`, `/api/v1/system-settings`)', service: 'system@docker', entrypoints: ['web', 'websecure'], middlewares: ['auth-chain@docker'], priority: 100, status: 'enabled', managed: false, protected: true, instances: 2, healthy_instances: 2 },
  { router: 'ticket-api@docker', rule: 'PathPrefix(`/api/v1/ticket`)', service: 'ticket@docker', entrypoints: ['web', 'websecure'], middlewares: ['auth-chain@docker'], priority: 90, status: 'enabled', managed: false, protected: false, instances: 2, healthy_instances: 2 },
  { router: 'ai-api@docker', rule: 'PathPrefix(`/api/v1/ai`)', service: 'ai@docker', entrypoints: ['web', 'websecure'], middlewares: ['auth-chain@docker'], priority: 90, status: 'enabled', managed: false, protected: false, instances: 2, healthy_instances: 2 },
  { router: 'im-api@docker', rule: 'PathPrefix(`/api/v1/im`, `/im/ws`)', service: 'im@docker', entrypoints: ['web', 'websecure'], middlewares: ['auth-chain@docker'], priority: 90, status: 'enabled', managed: false, protected: false, instances: 2, healthy_instances: 2 },
]

const demoGatewayPolicies = [
  { router: 'ai-api@docker', enabled: true, requests_per_second: 40, burst: 80, allow_cidrs: [] as string[], deny_cidrs: [] as string[], maintenance: false },
]

const demoGatewayState = {
  desired_version: 3,
  applied_version: 3,
  status: 'applied',
  error: '',
  updated_at: daysAgo(0, 2),
}

const demoGatewayMetrics: Record<string, { qps?: number; error_rate?: number; p99_ms?: number }> = {
  'auth@docker': { qps: 24.6, error_rate: 0.0012, p99_ms: 42.5 },
  'system@docker': { qps: 38.2, error_rate: 0.0008, p99_ms: 28.4 },
  'ticket@docker': { qps: 15.4, error_rate: 0.0021, p99_ms: 63.8 },
  'ai@docker': { qps: 9.8, error_rate: 0.0045, p99_ms: 185.2 },
  'im@docker': { qps: 19.1, error_rate: 0.0015, p99_ms: 35.6 },
}

const demoGatewayRevisions = [
  { id: 3, actor_id: 1, created_at: daysAgo(0, 2), reason: '为 AI 网关路由启用 40 req/s 限流保护', status: 'applied', error: '' },
  { id: 2, actor_id: 2, created_at: daysAgo(2, 11), reason: '发布 v2.2.0 认证与 OAuth2 路由规则', status: 'applied', error: '' },
  { id: 1, actor_id: 1, created_at: daysAgo(7, 9), reason: '初始化生产网关策略基线', status: 'applied', error: '' },
]

function demoGatewayTrends(service: string, range: string) {
  const stepSeconds = range === '24h' ? 600 : range === '6h' ? 180 : 60
  const count = range === '24h' ? 72 : range === '6h' ? 60 : 45
  const end = Date.now()
  const start = end - count * stepSeconds * 1000
  const base = service && demoGatewayMetrics[service]
    ? demoGatewayMetrics[service]
    : { qps: 107.1, error_rate: 0.0018, p99_ms: 78.4 }
  const points = Array.from({ length: count }, (_, i) => {
    const wave = Math.sin(i / 5) * 0.14
    const qps = Number(Math.max(1, (base.qps ?? 20) * (1 + wave)).toFixed(2))
    const errPct = Number(Math.max(0, (base.error_rate ?? 0.002) * 100 * (1 + Math.cos(i / 7) * 0.25)).toFixed(3))
    const p99 = Number(Math.max(5, (base.p99_ms ?? 50) * (1 + Math.sin(i / 6) * 0.18)).toFixed(1))
    return { timestamp: start + i * stepSeconds * 1000, qps, error_percent: errPct, p99_ms: p99 }
  })
  return { service, range, start, end, step_seconds: stepSeconds, points }
}

const demoGatewayAlertMetrics = [
  { key: 'gateway.service.error_percent', title: '网关 5xx 错误率 (%)', label: '网关 5xx 错误率 (%)', unit: 'percent', scope: 'gateway', description: '按服务统计的 5 分钟 5xx 错误占比', operators: ['gt', 'gte', 'lt', 'lte'], requires_target: true },
  { key: 'gateway.service.p99_ms', title: '网关 P99 耗时 (ms)', label: '网关 P99 耗时 (ms)', unit: 'ms', scope: 'gateway', description: '按服务统计的 5 分钟 P99 响应延迟', operators: ['gt', 'gte', 'lt', 'lte'], requires_target: true },
]

const demoGatewayAlertRules: DemoAlertRule[] = [
  { id: 201, name: 'AI 服务 P99 响应超阈值', metric: 'gateway.service.p99_ms', target: 'ai@docker', operator: 'gt', threshold: 500, duration_seconds: 180, severity: 'warning', enabled: true, notify_on_resolve: true, notify_channels: ['station'], silence_until: null, state: 'ok', pending_since: null, firing_since: null, last_value: 185.2, last_evaluated_at: now(), last_error: '', created_at: daysAgo(10), updated_at: daysAgo(1) },
]

const demoGatewayAlertEvents = [
  { id: 301, rule_id: 201, rule_name: 'AI 服务 P99 响应超阈值', metric: 'gateway.service.p99_ms', target: 'ai@docker', severity: 'warning', status: 'resolved', value: 185.2, threshold: 500, message: 'ai@docker P99 延迟恢复至 185.2ms', notify_status: 'sent', notify_error: '', delivered_channels: ['station'], ack_status: 'resolved', ack_by: 1, ack_by_name: '演示管理员', ack_at: daysAgo(1, 14) as string | null, ack_note: '', notified_at: daysAgo(1, 14), created_at: daysAgo(1, 14) },
]

export const monitorRoutes: DemoRoute[] = [
  // 基础资源与健康探测
  ['get', /^\/api\/v1\/monitor\/server$/, () => serverInfo],
  ['get', /^\/api\/v1\/monitor\/mysql$/, () => mysqlInfo],
  ['get', /^\/api\/v1\/monitor\/redis$/, () => redisInfo],
  ['get', /^\/api\/v1\/monitor\/services$/, () => ({
    list: [
      { name: 'auth', ok: true, http_code: 200, latency_ms: 12 },
      { name: 'identity', ok: true, http_code: 200, latency_ms: 18 },
      { name: 'system', ok: true, http_code: 200, latency_ms: 9 },
      { name: 'audit', ok: true, http_code: 200, latency_ms: 15 },
      { name: 'file', ok: true, http_code: 200, latency_ms: 22 },
      { name: 'bpm', ok: true, http_code: 200, latency_ms: 25 },
      { name: 'ticket', ok: true, http_code: 200, latency_ms: 14 },
      { name: 'ai', ok: true, http_code: 200, latency_ms: 28 },
      { name: 'im', ok: true, http_code: 200, latency_ms: 16 },
      { name: 'cc', ok: true, http_code: 200, latency_ms: 19 },
      { name: 'notify', ok: true, http_code: 200, latency_ms: 11 },
      { name: 'monitor', ok: true, http_code: 200, latency_ms: 6 },
    ],
    total: 12,
    healthy: 12,
    checked_at: now(),
  })],

  // 任务调度 / 心跳 / 统一执行账本
  ['get', /^\/api\/v1\/monitor\/jobs\/health$/, () => ({
    total: jobs.length,
    enabled: jobs.filter((j) => j.status === 1).length,
    paused: jobs.filter((j) => j.status !== 1).length,
    recent_failed: 0,
    last_run_time: jobs[0]?.last_run_time,
    window_hours: 24,
  })],
  ['get', /^\/api\/v1\/monitor\/jobs\/heartbeats$/, () => ({
    list: [
      { id: 1, job_key: 'demo.daily_report', service: 'demo-service', description: '每日报表汇总', interval_sec: 86400, last_run_at: now(), last_status: 'ok', last_error: '', last_duration_ms: 1200, runs: 30, fails: 0, stale: false },
      { id: 2, job_key: 'ops.pg_backup', service: 'ops-cron', description: 'PG 每日全量备份', interval_sec: 86400, last_run_at: now(), last_status: 'ok', last_error: '', last_duration_ms: 8500, runs: 30, fails: 1, stale: false },
      { id: 3, job_key: 'demo.stale_job', service: 'demo-service', description: '演示：超期未上报的任务', interval_sec: 3600, last_run_at: '2026-07-01T00:00:00+08:00', last_status: 'ok', last_error: '', last_duration_ms: 300, runs: 5, fails: 0, stale: true },
    ],
    total: 3,
  })],
  ['get', /^\/api\/v1\/monitor\/jobs\/targets$/, () => ({
    list: [
      { target: 'CleanExpiredLogs', title: 'Clean expired logs', description: 'Purge scheduler and task run logs older than retention window' },
      { target: 'HealthCheck', title: 'Scheduler health check', description: 'Aggregate last 24h job execution health metrics' },
    ],
  })],
  ['get', /^\/api\/v1\/monitor\/jobs$/, (_m, _b, q) => paged(jobs, q)],
  ['post', /^\/api\/v1\/monitor\/jobs\/(\d+)\/(start|stop)$/, (m) => {
    const j = jobs.find((x) => x.id === Number(m[1]))
    if (j) j.status = m[2] === 'start' ? 1 : 0
    return {}
  }],
  ['post', /^\/api\/v1\/monitor\/jobs\/(\d+)\/run$/, (m) => {
    const j = jobs.find((x) => x.id === Number(m[1]))
    if (j) j.last_run_time = now()
    return {}
  }],
  ['post', /^\/api\/v1\/monitor\/jobs$/, (_m, body) => {
    const j = { id: nextID(), status: 1, created_at: now(), ...body } as (typeof jobs)[0]
    jobs.push(j)
    return j
  }],
  ['put', /^\/api\/v1\/monitor\/jobs\/(\d+)$/, (m, body) => {
    const i = jobs.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) jobs[i] = { ...jobs[i], ...body }
    return jobs[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/monitor\/jobs\/(\d+)$/, (m) => {
    const i = jobs.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) jobs.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/monitor\/job-logs$/, (_m, _b, q) => {
    const jobId = Number(q.get('job_id') || 0)
    const filtered = jobId ? jobLogs.filter((l) => l.job_id === jobId) : jobLogs
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/monitor\/job-logs\/cleanup$/, () => ({ deleted_rows: 128, deleted_job_logs: 96, deleted_task_runs: 32 })],
  ['get', /^\/api\/v1\/monitor\/task-runs\/summary$/, (_m, _b, q) => {
    const succeeded = taskRuns.filter((r) => r.status === 'succeeded').length
    const failed = taskRuns.filter((r) => r.status === 'failed').length
    const running = taskRuns.filter((r) => r.status === 'running').length
    const cancelled = taskRuns.filter((r) => r.status === 'cancelled').length
    return {
      total: taskRuns.length,
      running,
      succeeded,
      failed,
      cancelled,
      services: new Set(taskRuns.map((r) => r.service)).size,
      success_rate: taskRuns.length ? Number(((succeeded / taskRuns.length) * 100).toFixed(1)) : 100,
      average_duration_ms: Math.round(taskRuns.reduce((s, r) => s + r.duration_ms, 0) / Math.max(1, taskRuns.length)),
      latest_run_time: taskRuns[0]?.started_at ?? null,
      window_hours: Number(q.get('window_hours') || 24),
      checked_at: now(),
    }
  }],
  ['get', /^\/api\/v1\/monitor\/task-runs\/(\d+)$/, (m) => taskRuns.find((r) => r.id === Number(m[1])) ?? taskRuns[0]],
  ['get', /^\/api\/v1\/monitor\/task-runs$/, (_m, _b, q) => {
    const service = q.get('service') || ''
    const status = q.get('status') || ''
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = taskRuns.filter((r) => {
      if (service && r.service !== service) return false
      if (status && r.status !== status) return false
      if (kw && !`${r.task_key} ${r.service} ${r.description} ${r.run_id}`.toLowerCase().includes(kw)) return false
      return true
    })
    return paged(filtered, q)
  }],

  // 指标趋势 & 告警引擎 & 静默窗口
  ['get', /^\/api\/v1\/monitor\/metrics\/trends$/, (_m, _b, q) => {
    const metric = q.get('metric') || ''
    const range = q.get('range') || '1h'
    return { metric, range, unit: metricTrendUnit[metric] ?? 'percent', points: metricTrendPoints(metric, range) }
  }],
  ['get', /^\/api\/v1\/monitor\/alert-metrics$/, () => ({ list: alertMetrics })],
  ['get', /^\/api\/v1\/monitor\/alert-summary$/, () => ({
    total: alertRules.length,
    enabled: alertRules.filter((r) => r.enabled).length,
    firing: alertRules.filter((r) => r.state === 'firing').length,
    pending: alertRules.filter((r) => r.state === 'pending').length,
    no_data: 0,
    error: alertRules.filter((r) => r.state === 'error').length,
    unacked_firing: alertEvents.filter((e) => e.status === 'firing' && e.ack_status === 'unacked').length,
    checked_at: now(),
  })],
  ['get', /^\/api\/v1\/monitor\/alert-rules$/, (_m, _b, q) => paged(alertRules, q)],
  ['post', /^\/api\/v1\/monitor\/alert-rules$/, (_m, body) => {
    const r: DemoAlertRule = {
      id: nextID(),
      name: String(body.name || '新告警规则'),
      metric: String(body.metric || 'system.cpu.used_percent'),
      operator: String(body.operator || 'gte'),
      threshold: Number(body.threshold ?? 80),
      duration_seconds: Number(body.duration_seconds ?? 60),
      severity: String(body.severity || 'warning'),
      enabled: body.enabled !== false,
      notify_on_resolve: body.notify_on_resolve !== false,
      notify_channels: Array.isArray(body.notify_channels) ? body.notify_channels.map(String) : ['station'],
      silence_until: null,
      state: 'ok',
      pending_since: null,
      firing_since: null,
      last_value: null,
      last_evaluated_at: null,
      last_error: '',
      created_at: now(),
      updated_at: now(),
    }
    alertRules.unshift(r)
    return r
  }],
  ['put', /^\/api\/v1\/monitor\/alert-rules\/(\d+)$/, (m, body) => {
    const i = alertRules.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) alertRules[i] = { ...alertRules[i], ...body, updated_at: now() } as DemoAlertRule
    return alertRules[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/monitor\/alert-rules\/(\d+)$/, (m) => {
    const i = alertRules.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) alertRules.splice(i, 1)
    return {}
  }],
  ['post', /^\/api\/v1\/monitor\/alert-rules\/(\d+)\/evaluate$/, (m) => {
    const r = alertRules.find((x) => x.id === Number(m[1]))
    if (r) {
      r.last_evaluated_at = now()
      r.last_value = r.metric.includes('cpu') ? 90.5 : 60
    }
    return r ? { rule: r, event: null } : {}
  }],
  ['post', /^\/api\/v1\/monitor\/alert-rules\/(\d+)\/silence$/, (m, body) => {
    const r = alertRules.find((x) => x.id === Number(m[1]))
    const mins = Number(body.duration_minutes || 60)
    if (r) {
      r.silence_until = mins > 0 ? new Date(Date.now() + mins * 60_000).toISOString() : null
      r.updated_at = now()
    }
    return r ?? {}
  }],
  ['get', /^\/api\/v1\/monitor\/alert-events$/, (_m, _b, q) => paged(alertEvents, q)],
  ['post', /^\/api\/v1\/monitor\/alert-events\/(\d+)\/retry$/, (m) => {
    const ev = alertEvents.find((e) => e.id === Number(m[1])) ?? alertEvents[0]
    ev.notify_status = 'sent'
    ev.notify_error = ''
    ev.notified_at = now()
    return ev
  }],
  ['post', /^\/api\/v1\/monitor\/alert-events\/(\d+)\/ack$/, (m, body) => {
    const ev = alertEvents.find((e) => e.id === Number(m[1])) ?? alertEvents[0]
    ev.ack_status = String(body.ack_status || 'acked')
    ev.ack_by = 1
    ev.ack_by_name = '演示管理员'
    ev.ack_at = now()
    ev.ack_note = String(body.ack_note || '')
    return ev
  }],
  ['get', /^\/api\/v1\/monitor\/alert-silences$/, () => ({ list: [...alertSilences], total: alertSilences.length })],
  ['post', /^\/api\/v1\/monitor\/alert-silences$/, (_m, body) => {
    const item: MonitorAlertSilence = {
      id: nextID(),
      name: String(body.name || '新维护静默'),
      metric_pattern: String(body.metric_pattern || '*'),
      target_pattern: String(body.target_pattern || '*'),
      severity: String(body.severity || ''),
      starts_at: String(body.starts_at || now()),
      ends_at: String(body.ends_at || daysAgo(-1)),
      comment: String(body.comment || ''),
      enabled: body.enabled !== false,
      created_by: 1,
      created_by_name: '演示管理员',
      created_at: now(),
      updated_at: now(),
    }
    alertSilences.unshift(item)
    return item
  }],
  ['put', /^\/api\/v1\/monitor\/alert-silences\/(\d+)$/, (m, body) => {
    const i = alertSilences.findIndex((s) => s.id === Number(m[1]))
    if (i >= 0) alertSilences[i] = { ...alertSilences[i], ...body, updated_at: now() } as MonitorAlertSilence
    return alertSilences[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/monitor\/alert-silences\/(\d+)$/, (m) => {
    const i = alertSilences.findIndex((s) => s.id === Number(m[1]))
    if (i >= 0) alertSilences.splice(i, 1)
    return { deleted: 1 }
  }],

  // 网关监控、策略发布、诊断与告警
  ['get', /^\/api\/v1\/monitor\/gateway$/, () => ({
    checked_at: now(),
    routes: demoGatewayRoutes,
    metrics: demoGatewayMetrics,
    warnings: [],
    state: demoGatewayState,
    policies: demoGatewayPolicies,
    writable: true,
  })],
  ['get', /^\/api\/v1\/monitor\/gateway\/revisions$/, () => ({ list: demoGatewayRevisions })],
  ['post', /^\/api\/v1\/monitor\/gateway\/revisions$/, (_m, body) => {
    const nextVer = (demoGatewayRevisions[0]?.id ?? 0) + 1
    const rev = { id: nextVer, actor_id: 1, created_at: now(), reason: String(body.reason || '演示发布网关策略'), status: 'applied', error: '' }
    demoGatewayRevisions.unshift(rev)
    demoGatewayState.desired_version = nextVer
    demoGatewayState.applied_version = nextVer
    demoGatewayState.updated_at = now()
    return rev
  }],
  ['post', /^\/api\/v1\/monitor\/gateway\/diagnose$/, (_m, body) => {
    const rawUrl = String(body.url || '')
    const matches = demoGatewayRoutes.filter((r) => {
      if (rawUrl.includes('/api/v1/ai')) return r.router === 'ai-api@docker'
      if (rawUrl.includes('/api/v1/ticket')) return r.router === 'ticket-api@docker'
      if (rawUrl.includes('/api/v1/im')) return r.router === 'im-api@docker'
      if (rawUrl.includes('/api/v1/login') || rawUrl.includes('/api/v1/auth') || rawUrl.includes('/api/v1/oauth2')) return r.router === 'auth-api@docker'
      return r.router === 'system-api@docker'
    })
    return { matches, unsupported: [], ambiguous: false }
  }],
  ['get', /^\/api\/v1\/monitor\/gateway\/trends$/, (_m, _b, q) => demoGatewayTrends(q.get('service') || '', q.get('range') || '1h')],
  ['get', /^\/api\/v1\/monitor\/gateway\/alert-metrics$/, () => ({ list: demoGatewayAlertMetrics })],
  ['get', /^\/api\/v1\/monitor\/gateway\/alert-summary$/, () => ({
    total: demoGatewayAlertRules.length,
    enabled: demoGatewayAlertRules.filter((r) => r.enabled).length,
    firing: demoGatewayAlertRules.filter((r) => r.state === 'firing').length,
    pending: demoGatewayAlertRules.filter((r) => r.state === 'pending').length,
    ok: demoGatewayAlertRules.filter((r) => r.state === 'ok').length,
    no_data: demoGatewayAlertRules.filter((r) => r.state === 'no_data').length,
    error: demoGatewayAlertRules.filter((r) => r.state === 'error').length,
    recent_events_24h: demoGatewayAlertEvents.length,
    silenced: 0,
    unacked_firing: 0,
    checked_at: now(),
  })],
  ['get', /^\/api\/v1\/monitor\/gateway\/alert-targets$/, () => ({
    list: demoGatewayRoutes.map((r) => ({ value: r.service, label: r.service })),
  })],
  ['get', /^\/api\/v1\/monitor\/gateway\/alert-rules$/, (_m, _b, q) => {
    const state = q.get('state') || ''
    const filtered = state ? demoGatewayAlertRules.filter((r) => r.state === state) : demoGatewayAlertRules
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/monitor\/gateway\/alert-rules$/, (_m, body) => {
    const r: DemoAlertRule = {
      id: nextID(),
      name: String(body.name || '新网关告警'),
      metric: String(body.metric || 'gateway.service.p99_ms'),
      target: String(body.target || 'ai@docker'),
      operator: String(body.operator || 'gt'),
      threshold: Number(body.threshold ?? 500),
      duration_seconds: Number(body.duration_seconds ?? 180),
      severity: String(body.severity || 'warning'),
      enabled: body.enabled !== false,
      notify_on_resolve: body.notify_on_resolve !== false,
      notify_channels: Array.isArray(body.notify_channels) ? body.notify_channels.map(String) : ['station'],
      silence_until: null,
      state: 'ok',
      pending_since: null,
      firing_since: null,
      last_value: 120,
      last_evaluated_at: now(),
      last_error: '',
      created_at: now(),
      updated_at: now(),
    }
    demoGatewayAlertRules.unshift(r)
    return r
  }],
  ['put', /^\/api\/v1\/monitor\/gateway\/alert-rules\/(\d+)$/, (m, body) => {
    const i = demoGatewayAlertRules.findIndex((r) => r.id === Number(m[1]))
    if (i >= 0) demoGatewayAlertRules[i] = { ...demoGatewayAlertRules[i], ...body, updated_at: now() } as DemoAlertRule
    return demoGatewayAlertRules[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/monitor\/gateway\/alert-rules\/(\d+)$/, (m) => {
    const i = demoGatewayAlertRules.findIndex((r) => r.id === Number(m[1]))
    if (i >= 0) demoGatewayAlertRules.splice(i, 1)
    return {}
  }],
  ['post', /^\/api\/v1\/monitor\/gateway\/alert-rules\/(\d+)\/evaluate$/, (m) => {
    const r = demoGatewayAlertRules.find((x) => x.id === Number(m[1])) ?? demoGatewayAlertRules[0]
    r.last_evaluated_at = now()
    return { rule: r, event: null }
  }],
  ['post', /^\/api\/v1\/monitor\/gateway\/alert-rules\/(\d+)\/silence$/, (m, body) => {
    const r = demoGatewayAlertRules.find((x) => x.id === Number(m[1])) ?? demoGatewayAlertRules[0]
    const mins = Number(body.duration_minutes || 60)
    r.silence_until = mins > 0 ? new Date(Date.now() + mins * 60_000).toISOString() : null
    return r
  }],
  ['get', /^\/api\/v1\/monitor\/gateway\/alert-events$/, (_m, _b, q) => {
    const notifyStatus = q.get('notify_status') || ''
    const filtered = notifyStatus ? demoGatewayAlertEvents.filter((e) => e.notify_status === notifyStatus) : demoGatewayAlertEvents
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/monitor\/gateway\/alert-events\/(\d+)\/replay$/, (m) => {
    const ev = demoGatewayAlertEvents.find((e) => e.id === Number(m[1])) ?? demoGatewayAlertEvents[0]
    return {
      target: ev.target,
      metric: ev.metric,
      firing: { id: ev.id, created_at: ev.created_at, value: ev.value, threshold: ev.threshold },
      resolved: { id: ev.id, created_at: ev.created_at, value: ev.value, threshold: ev.threshold },
      trends: demoGatewayTrends(ev.target, '1h'),
    }
  }],
  ['post', /^\/api\/v1\/monitor\/gateway\/alert-events\/(\d+)\/retry$/, (m) => {
    const ev = demoGatewayAlertEvents.find((e) => e.id === Number(m[1])) ?? demoGatewayAlertEvents[0]
    ev.notify_status = 'sent'
    ev.notified_at = now()
    return ev
  }],
  ['post', /^\/api\/v1\/monitor\/gateway\/alert-events\/(\d+)\/ack$/, (m, body) => {
    const ev = demoGatewayAlertEvents.find((e) => e.id === Number(m[1])) ?? demoGatewayAlertEvents[0]
    ev.ack_status = String(body.ack_status || 'acked')
    ev.ack_note = String(body.ack_note || '')
    ev.ack_at = now()
    return ev
  }],
]
