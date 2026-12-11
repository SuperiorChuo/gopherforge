import request from '@/utils/request'
import type { PageResponse } from '@/types'
import type { AlertClient, AlertMetricCatalog, AlertTarget, MonitorAlertEvent, MonitorAlertRule, MonitorAlertSummary } from './index'

export interface GatewayPolicy {
  router: string
  enabled: boolean
  requests_per_second: number
  burst: number
  allow_cidrs: string[]
  deny_cidrs: string[]
  maintenance: boolean
}
export interface GatewayRoute {
  router: string
  rule: string
  service: string
  entrypoints: string[]
  middlewares: string[]
  priority: number
  status: string
  managed: boolean
  protected: boolean
  instances: number
  healthy_instances: number
}
export interface GatewayState {
  desired_version: number
  applied_version: number
  status: string
  error: string
  updated_at: string
}
export interface GatewayOverview {
  checked_at: string
  routes: GatewayRoute[]
  metrics: Record<string, { qps?: number; error_rate?: number; p99_ms?: number }>
  warnings: string[]
  state: GatewayState
  policies: GatewayPolicy[]
  writable: boolean
}
export interface GatewayRevision {
  id: number
  actor_id: number
  created_at: string
  reason: string
  status: string
  error: string
}
export interface GatewayPublication {
  expected_version: number
  policies?: GatewayPolicy[]
  rollback_version?: number
  reason: string
}
export interface GatewayDiagnostic {
  matches: GatewayRoute[]
  unsupported: string[]
  ambiguous: boolean
}
export type GatewayTrendRange = '1h' | '6h' | '24h'
export interface GatewayTrendPoint {
  timestamp: number
  qps: number | null
  error_percent: number | null
  p99_ms: number | null
}
export interface GatewayTrends {
  service: string
  range: GatewayTrendRange
  start: number
  end: number
  step_seconds: number
  points: GatewayTrendPoint[]
}
export const getGatewayTrends = (service: string, range: GatewayTrendRange) =>
  request.get<unknown, GatewayTrends>('/api/v1/monitor/gateway/trends', { params: { service, range } })
export const getGatewayOverview = () => request.get<unknown, GatewayOverview>('/api/v1/monitor/gateway')
export const getGatewayHistory = (before = 0) => request.get<unknown, { list: GatewayRevision[] }>('/api/v1/monitor/gateway/revisions', { params: { before } })
export const publishGateway = (data: GatewayPublication) => request.post<unknown, GatewayRevision>('/api/v1/monitor/gateway/revisions', data)
export const diagnoseGateway = (url: string, method: string) => request.post<unknown, GatewayDiagnostic>('/api/v1/monitor/gateway/diagnose', { url, method })

export type GatewayReplayEvent = Pick<MonitorAlertEvent, 'id' | 'created_at' | 'value' | 'threshold'>
export interface GatewayAlertReplay {
  target: string
  metric: string
  firing: GatewayReplayEvent | null
  resolved: GatewayReplayEvent | null
  trends: GatewayTrends | null
}

const alertBase = '/api/v1/monitor/gateway'
export const getGatewayAlertReplay = (id: number, signal: AbortSignal) =>
  request.get<unknown, GatewayAlertReplay>(`${alertBase}/alert-events/${id}/replay`, { signal, silent: true })
export const gatewayAlertClient: AlertClient = {
  getMetrics: () => request.get<unknown, AlertMetricCatalog>(`${alertBase}/alert-metrics`),
  getSummary: () => request.get<unknown, MonitorAlertSummary>(`${alertBase}/alert-summary`),
  getTargets: () => request.get<unknown, { list: AlertTarget[] }>(`${alertBase}/alert-targets`),
  getRules: (params) => request.get<unknown, PageResponse<MonitorAlertRule>>(`${alertBase}/alert-rules`, { params }),
  createRule: (data) => request.post<unknown, MonitorAlertRule>(`${alertBase}/alert-rules`, data),
  updateRule: (id, data) => request.put<unknown, MonitorAlertRule>(`${alertBase}/alert-rules/${id}`, data),
  deleteRule: (id) => request.delete<unknown, void>(`${alertBase}/alert-rules/${id}`),
  evaluateRule: (id) => request.post<unknown, { rule: MonitorAlertRule; event?: MonitorAlertEvent | null }>(`${alertBase}/alert-rules/${id}/evaluate`),
  getEvents: (params) => request.get<unknown, PageResponse<MonitorAlertEvent>>(`${alertBase}/alert-events`, { params }),
  retryEvent: (id) => request.post<unknown, MonitorAlertEvent>(`${alertBase}/alert-events/${id}/retry`),
  ackEvent: (id, body) => request.post<unknown, MonitorAlertEvent>(`${alertBase}/alert-events/${id}/ack`, body),
  silenceRule: (id, durationMinutes) =>
    request.post<unknown, MonitorAlertRule>(`${alertBase}/alert-rules/${id}/silence`, {
      duration_minutes: durationMinutes,
    }),
}
