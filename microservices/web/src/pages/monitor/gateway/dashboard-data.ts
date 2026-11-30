import type { GatewayReplayEvent, GatewayRoute } from '../../../api/monitor/gateway.ts'

export const metricNumber = (value: number | null | undefined) => value == null || !Number.isFinite(value) ? '—' : new Intl.NumberFormat(undefined, value !== 0 && Math.abs(value) < 0.01 ? { maximumSignificantDigits: 2 } : { maximumFractionDigits: 2 }).format(value)
export const metricAxis = (value: number) => new Intl.NumberFormat(undefined, { notation: 'compact', maximumSignificantDigits: 3 }).format(value)
export const metricTime = (at: number) => new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })

export type TrendMetric = 'qps' | 'error_percent' | 'p99_ms'

export const metricDefinitions = {
  qps: { title: '请求速率', unit: 'req/s' },
  error_percent: { title: '5xx 比例', unit: '%' },
  p99_ms: { title: 'P99 响应时间', unit: 'ms' },
}

export function replayMetric(metric: string) {
  if (metric === 'gateway.service.error_percent') return 'error_percent'
  if (metric === 'gateway.service.p99_ms') return 'p99_ms'
  return undefined
}

// An event can fall between samples or outside the plotted hour. Never snap
// its saved observation to the nearest sample or the edge of the window.
export function eventFraction(event: GatewayReplayEvent | null, start: number, end: number) {
  if (!event || end <= start) return null
  const fraction = (Date.parse(event.created_at) - start) / (end - start)
  return fraction >= 0 && fraction <= 1 ? fraction : null
}

export function replayMarkers(firing: GatewayReplayEvent, resolved: GatewayReplayEvent | null, start: number, end: number) {
  return (['firing', 'resolved'] as const).flatMap(kind => {
    const event = kind === 'firing' ? firing : resolved
    const fraction = eventFraction(event, start, end)
    return event && fraction !== null ? [{ kind, event, fraction }] : []
  })
}

// A missing observation ends both the stroke and its fill at the same index.
export function sampleRuns(values: (number | null)[]) {
  const runs: { index: number; value: number }[][] = []
  let run: { index: number; value: number }[] = []
  for (const [index, value] of values.entries()) {
    if (value == null || !Number.isFinite(value)) {
      run = []
      continue
    }
    if (!run.length) runs.push(run)
    run.push({ index, value })
  }
  return runs
}

export type ServiceState = 'healthy' | 'degraded' | 'down' | 'unknown'
export interface DashboardService {
  name: string
  instances: number
  healthy: number
  state: ServiceState
}

// Multiple routers and entrypoints can share one backend; never add their
// instance counts or QPS together. Unknown topology is not a healthy service.
export function dashboardServices(routes: GatewayRoute[]): DashboardService[] {
  const grouped = new Map<string, GatewayRoute[]>()
  for (const route of routes) {
    if (route.managed || !route.service || !/@(docker|swarm)$/.test(route.service)) continue
    grouped.set(route.service, [...(grouped.get(route.service) ?? []), route])
  }
  return Array.from(grouped, ([name, rows]) => {
    const instances = Math.max(...rows.map((r) => r.instances))
    const healthy = Math.min(...rows.map((r) => r.healthy_instances))
    const enabled = rows.some((r) => r.status === 'enabled')
    const state: ServiceState = !enabled ? 'down' : instances === 0 ? 'unknown' : healthy === 0 ? 'down' : healthy < instances ? 'degraded' : 'healthy'
    return { name, instances, healthy, state }
  }).sort((a, b) => {
    const order = { down: 0, degraded: 1, unknown: 2, healthy: 3 }
    return order[a.state] - order[b.state] || a.name.localeCompare(b.name)
  })
}
