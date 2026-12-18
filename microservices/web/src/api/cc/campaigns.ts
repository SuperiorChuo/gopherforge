import request from '@/utils/request'
import type { CcDialMode } from './acd'

export type CcCampaignStatus = 'draft' | 'running' | 'paused' | 'completed'

export type CcCampaign = {
  id: number
  tenant_id: number
  name: string
  description: string
  script: string
  caller_ext: string
  status: CcCampaignStatus | string
  total_leads: number
  dialed_count: number
  connected_count: number
  dial_mode?: CcDialMode | string
  acd_queue_id?: number
  max_concurrency?: number
  pacing_ratio?: number
  target_abandon_rate?: number
  enable_amd?: boolean
  call_window_start?: string
  call_window_end?: string
  max_attempts_per_lead?: number
  retry_interval_min?: number
  dialer_running?: boolean
  created_by: number
  created_at: string
  updated_at: string
}

export type CcCampaignLeadStatus =
  | 'pending'
  | 'dialing'
  | 'connected'
  | 'no_answer'
  | 'busy'
  | 'failed'
  | 'skipped'

export type CcCampaignLead = {
  id: number
  tenant_id: number
  campaign_id: number
  phone: string
  customer_name: string
  extra_note: string
  status: CcCampaignLeadStatus | string
  disposition: string
  attempts: number
  assigned_ext: string
  assigned_user_id: number
  last_call_id: string
  last_dialed_at?: string
  remark: string
  created_at: string
  updated_at: string
}

export function listCcCampaigns(params?: { status?: string; page?: number; page_size?: number }) {
  return request.get('/api/v1/cc/campaigns', { params }) as Promise<{
    list: CcCampaign[]
    total: number
    page: number
    page_size: number
  }>
}

export type CcCampaignSavePayload = {
  name?: string
  description?: string
  script?: string
  caller_ext?: string
  status?: CcCampaignStatus
  dial_mode?: CcDialMode
  acd_queue_id?: number
  max_concurrency?: number
  pacing_ratio?: number
  target_abandon_rate?: number
  enable_amd?: boolean
  call_window_start?: string
  call_window_end?: string
  max_attempts_per_lead?: number
  retry_interval_min?: number
}

export function createCcCampaign(payload: CcCampaignSavePayload & { name: string }) {
  return request.post('/api/v1/cc/campaigns', payload) as Promise<CcCampaign>
}

export function updateCcCampaign(id: number, payload: CcCampaignSavePayload) {
  return request.put(`/api/v1/cc/campaigns/${id}`, payload) as Promise<CcCampaign>
}

export function deleteCcCampaign(id: number) {
  return request.delete(`/api/v1/cc/campaigns/${id}`) as Promise<{ deleted: number }>
}

export function listCcCampaignLeads(
  campaignId: number,
  params?: { status?: string; page?: number; page_size?: number },
) {
  return request.get(`/api/v1/cc/campaigns/${campaignId}/leads`, { params }) as Promise<{
    list: CcCampaignLead[]
    total: number
    page: number
    page_size: number
  }>
}

export function importCcCampaignLeads(
  campaignId: number,
  leads: { phone: string; customer_name?: string; extra_note?: string }[],
) {
  return request.post(`/api/v1/cc/campaigns/${campaignId}/leads/import`, { leads }) as Promise<{
    inserted: number
    skipped: number
  }>
}

export function claimNextCcLead(campaignId: number, agentExt?: string) {
  return request.post(`/api/v1/cc/campaigns/${campaignId}/next-lead`, {
    agent_ext: agentExt || undefined,
  }) as Promise<{
    lead: CcCampaignLead
    script: string
    campaign: { id: number; name: string; caller_ext: string; total_leads: number }
  }>
}

export function recordCcLeadOutcome(
  campaignId: number,
  leadId: number,
  payload: {
    status: 'connected' | 'no_answer' | 'busy' | 'failed' | 'skipped' | 'pending'
    disposition?: string
    remark?: string
    call_id?: string
  },
) {
  return request.post(`/api/v1/cc/campaigns/${campaignId}/leads/${leadId}/outcome`, payload) as Promise<{
    lead: CcCampaignLead
    campaign: CcCampaign
  }>
}

export function recordCcAgentStatusLog(ext: string, status: 'available' | 'on-break' | 'logged-out') {
  return request.post('/api/v1/cc/agents/status-log', { ext, status })
}
