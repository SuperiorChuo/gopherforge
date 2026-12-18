import request from '@/utils/request'

// ---- 呼叫报表（纯 cc_calls 聚合，一个端点全返回）----

export type CcReportHourBucket = {
  hour: number
  inbound: number
  answered: number
}

export type CcReportAgentRow = {
  agent_ext: string
  answered: number
  total_talk_sec: number
  avg_talk_sec: number
}

export type CcReportQueueRow = {
  queue: string
  entered: number
  answered: number
  abandoned: number
}

export type CcReportDispositionRow = {
  disposition: string
  count: number
  ratio: number
}

export type CcReportAgentPresenceRow = {
  agent_ext: string
  available_sec: number
  break_sec: number
  talk_sec: number
  occupancy_rate: number
  avg_qc_score: number
  qc_count: number
}

export type CcReportQcSummary = {
  total_reviewed: number
  avg_score: number
  pass_rate: number
  fail_count: number
  pending_appeals: number
}

export type CcReportOverview = {
  from: string
  to: string
  total_inbound: number
  total_outbound: number
  total: number
  answered: number
  answer_rate: number
  abandoned: number
  avg_talk_sec: number
  avg_wait_sec: number
  hour_buckets: CcReportHourBucket[]
  agent_leaderboard: CcReportAgentRow[]
  queue_leaderboard: CcReportQueueRow[]
  disposition_breakdown?: CcReportDispositionRow[]
  agent_presence?: CcReportAgentPresenceRow[]
  qc_summary?: CcReportQcSummary
}

// from/to 为 YYYY-MM-DD（含当天），不传默认今天
export function getCcReportOverview(params: { from?: string; to?: string }) {
  return request.get('/api/v1/cc/reports/overview', { params }) as Promise<CcReportOverview>
}

// ---- 通话质量与中继监控（按中继网关聚合 MOS / ASR / ACD / PDD / 抖动 / 丢包）----

export type CcQualitySummary = {
  total_calls: number
  answered_calls: number
  asr_pct: number
  avg_acd_sec: number
  avg_pdd_ms: number
  avg_mos: number
  poor_mos_calls: number
  avg_packet_loss_pct: number
  avg_jitter_ms: number
}

export type CcGatewayQualityRow = CcQualitySummary & {
  gateway_name: string
}

export type CcQualityReport = {
  from: string
  to: string
  summary: CcQualitySummary
  by_gateway: CcGatewayQualityRow[]
}

export function getCCQualityReport(params?: { from?: string; to?: string }) {
  return request.get('/api/v1/cc/reports/quality', { params }) as Promise<CcQualityReport>
}
