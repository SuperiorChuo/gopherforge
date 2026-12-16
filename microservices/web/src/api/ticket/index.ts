import request from '@/utils/request'

export type TicketStatus = 'open' | 'in_progress' | 'resolved' | 'closed' | string
export type TicketPriority = 'low' | 'normal' | 'high' | 'urgent' | string
export type TicketSource = 'manual' | 'im' | 'call' | 'other' | string

export type TicketAttachment = {
  name: string
  url: string
  size?: number
  content_type?: string
}

export type Ticket = {
  id: number
  ticket_no: string
  title: string
  description?: string
  status: TicketStatus
  priority: TicketPriority
  category?: string
  tags?: string[]
  tags_json?: string
  source: TicketSource
  creator_user_id: number
  assignee_user_id: number
  customer_id?: number
  parent_ticket_id?: number
  merged_into_id?: number
  conversation_public_id?: string
  im_visitor_id?: number
  contact_name?: string
  contact_phone?: string
  due_at?: string
  first_response_due_at?: string
  first_response_at?: string
  escalated_at?: string
  escalated_to_user_id?: number
  resolved_at?: string
  closed_at?: string
  resolve_note?: string
  rating_score?: number
  rating_comment?: string
  rated_at?: string
  ai_summary?: string
  created_at: string
  updated_at: string
}

export type TicketEvent = {
  id: number
  ticket_id: number
  kind:
    | 'created'
    | 'comment'
    | 'status_change'
    | 'assign'
    | 'update'
    | 'escalated'
    | 'merged'
    | 'macro'
    | 'rated'
    | string
  content?: string
  is_internal?: boolean
  attachments_json?: string
  from_status?: string
  to_status?: string
  by_user_id: number
  created_at: string
}

export type TicketDetailPayload = {
  ticket: Ticket
  events: TicketEvent[]
  children?: Ticket[]
  parent?: Ticket | null
  merged_into?: Ticket | null
}

export type TicketSLAPolicyItem = {
  id?: number
  priority: TicketPriority
  frt_minutes: number
  resolution_minutes: number
  business_hours_only: boolean
  escalate_to_user_id: number
  enabled: boolean
  updated_at?: string
}

export type TicketRoutingRule = {
  id: number
  name: string
  priority_filter: string
  category_filter: string
  source_filter: string
  keyword_contains: string
  assign_user_id: number
  sort: number
  enabled: boolean
  created_at?: string
}

export type TicketTemplate = {
  id: number
  name: string
  description?: string
  default_title?: string
  default_body?: string
  default_priority: TicketPriority
  default_category?: string
  default_tags?: string[]
  default_assignee_id: number
  sort: number
  enabled: boolean
  created_by: number
  created_at?: string
}

export type TicketMacro = {
  id: number
  name: string
  description?: string
  reply_content?: string
  is_internal: boolean
  set_status?: string
  set_priority?: string
  set_category?: string
  add_tags?: string[]
  assign_user_id: number
  scope: 'team' | 'personal' | string
  sort: number
  created_by: number
  created_at?: string
}

export type TicketStats = {
  open: number
  in_progress: number
  resolved: number
  closed: number
  overdue: number
  unassigned?: number
  mine_open: number
  mine_overdue: number
  rated_count?: number
  avg_rating?: number
}

export type TicketSLAPolicy = {
  urgent_hours: number
  high_hours: number
  normal_hours: number
  low_hours: number
}

export type TicketKeyCount = {
  key: string
  count: number
}

export type TicketDailyPoint = {
  day: string
  created: number
  resolved: number
  overdue: number
}

export type TicketAgentMetric = {
  user_id: number
  assigned: number
  resolved: number
  overdue: number
  avg_frt_minutes?: number
  avg_mttr_minutes?: number
  rated_count: number
  avg_rating?: number
}

export type TicketAnalytics = {
  days: number
  total_created: number
  total_resolved: number
  total_closed: number
  overdue_open: number
  escalation_count: number
  avg_frt_minutes?: number
  avg_mttr_minutes?: number
  frt_met_rate?: number
  sla_met_rate?: number
  rated_count: number
  avg_rating?: number
  score_dist: Record<string, number>
  by_priority: TicketKeyCount[]
  by_source: TicketKeyCount[]
  by_category: TicketKeyCount[]
  top_tags: TicketKeyCount[]
  daily_trend: TicketDailyPoint[]
  agents: TicketAgentMetric[]
}

export type TicketAITriageResult = {
  priority: TicketPriority
  category: string
  tags: string[]
  reason: string
  source: 'ai' | 'rule' | string
}

export type TicketAIDraftResult = {
  draft: string
  kb_refs: { document_id: number; title: string; score: number }[]
  source: 'ai' | 'rule' | string
}

export const STATUS_META: Record<string, { label: string; color: string }> = {
  open: { label: '待处理', color: 'blue' },
  in_progress: { label: '处理中', color: 'orange' },
  resolved: { label: '已解决', color: 'green' },
  closed: { label: '已关闭', color: 'default' },
}

export const PRIORITY_META: Record<string, { label: string; color: string }> = {
  low: { label: '低', color: 'default' },
  normal: { label: '普通', color: 'blue' },
  high: { label: '高', color: 'orange' },
  urgent: { label: '紧急', color: 'red' },
}

export const SOURCE_META: Record<string, string> = {
  manual: '手工',
  im: '在线客服',
  call: '来电',
  other: '其他',
}

export const TICKET_CATEGORIES: string[] = [
  '技术支持',
  '财务开票',
  '账号权限',
  '产品咨询',
  '售后投诉',
  '其他',
]

export const EVENT_KIND_META: Record<string, { label: string; color?: string }> = {
  created: { label: '创建工单', color: 'blue' },
  comment: { label: '沟通记录' },
  status_change: { label: '状态变更', color: 'cyan' },
  assign: { label: '指派变更', color: 'purple' },
  update: { label: '信息更新' },
  escalated: { label: '超时升级', color: 'volcano' },
  merged: { label: '工单合并', color: 'magenta' },
  macro: { label: '快捷宏', color: 'geekblue' },
  rated: { label: '满意度评价', color: 'gold' },
}

type PageResult<T> = { list: T[]; total: number }

export function listTickets(params: Record<string, unknown>, config?: { silent?: boolean }) {
  return request.get('/api/v1/ticket/tickets', { params, ...config }) as Promise<PageResult<Ticket>>
}

export function getTicket(id: number) {
  return request.get(`/api/v1/ticket/tickets/${id}`) as Promise<TicketDetailPayload>
}

export function createTicket(body: {
  title: string
  description?: string
  priority?: string
  category?: string
  tags?: string[]
  source?: string
  assignee_user_id?: number
  customer_id?: number
  parent_ticket_id?: number
  conversation_public_id?: string
  im_visitor_id?: number
  contact_name?: string
  contact_phone?: string
  due_at?: string
}) {
  return request.post('/api/v1/ticket/tickets', body) as Promise<Ticket>
}

export function updateTicket(
  id: number,
  body: {
    title?: string
    description?: string
    priority?: string
    category?: string
    tags?: string[]
    customer_id?: number
    contact_name?: string
    contact_phone?: string
    due_at?: string | null
  },
) {
  return request.put(`/api/v1/ticket/tickets/${id}`, body) as Promise<Ticket>
}

export function batchTickets(body: {
  ids: number[]
  action: 'assign' | 'status' | 'priority' | 'category' | 'add_tags'
  assignee_user_id?: number
  status?: string
  priority?: string
  category?: string
  tags?: string[]
  note?: string
}) {
  return request.post('/api/v1/ticket/tickets/batch', body) as Promise<{ updated: number; skipped: number }>
}

export function changeTicketStatus(id: number, status: string, note?: string) {
  return request.post(`/api/v1/ticket/tickets/${id}/status`, { status, note }) as Promise<Ticket>
}

export function assignTicket(id: number, assignee_user_id: number) {
  return request.post(`/api/v1/ticket/tickets/${id}/assign`, { assignee_user_id }) as Promise<Ticket>
}

export function addTicketComment(
  id: number,
  content: string,
  options?: { is_internal?: boolean; attachments?: TicketAttachment[] },
) {
  return request.post(`/api/v1/ticket/tickets/${id}/comments`, {
    content,
    is_internal: options?.is_internal ?? false,
    attachments: options?.attachments ?? [],
  }) as Promise<TicketEvent>
}

export function applyTicketMacro(id: number, macro_id: number) {
  return request.post(`/api/v1/ticket/tickets/${id}/apply-macro`, { macro_id }) as Promise<Ticket>
}

export function mergeTicket(id: number, target_ticket_id: number, note?: string) {
  return request.post(`/api/v1/ticket/tickets/${id}/merge`, { target_ticket_id, note }) as Promise<{
    source: Ticket
    target: Ticket
  }>
}

export function rateTicket(id: number, score: number, comment?: string) {
  return request.post(`/api/v1/ticket/tickets/${id}/rate`, { score, comment }) as Promise<Ticket>
}

export function listTicketEvents(id: number) {
  return request.get(`/api/v1/ticket/tickets/${id}/events`) as Promise<{ list: TicketEvent[] }>
}

export function getTicketStats() {
  return request.get('/api/v1/ticket/stats') as Promise<TicketStats>
}

export function getTicketAnalytics(days = 30) {
  return request.get('/api/v1/ticket/analytics', { params: { days } }) as Promise<TicketAnalytics>
}

export async function exportTicketsCsv(params?: Record<string, unknown>): Promise<Blob> {
  const res = await request.get('/api/v1/ticket/export', { params, responseType: 'blob' })
  return res as unknown as Blob
}

export function getTicketSLAPolicy() {
  return request.get('/api/v1/ticket/sla') as Promise<TicketSLAPolicy>
}

export function listTicketSLAPolicies() {
  return request.get('/api/v1/ticket/sla/policies') as Promise<{ list: TicketSLAPolicyItem[] }>
}

export function upsertTicketSLAPolicy(priority: string, body: Omit<TicketSLAPolicyItem, 'id' | 'priority' | 'updated_at'>) {
  return request.put(`/api/v1/ticket/sla/policies/${priority}`, body) as Promise<TicketSLAPolicyItem>
}

export function listTicketRoutingRules() {
  return request.get('/api/v1/ticket/routing-rules') as Promise<{ list: TicketRoutingRule[] }>
}

export function createTicketRoutingRule(body: Omit<TicketRoutingRule, 'id' | 'created_at'>) {
  return request.post('/api/v1/ticket/routing-rules', body) as Promise<TicketRoutingRule>
}

export function updateTicketRoutingRule(id: number, body: Partial<Omit<TicketRoutingRule, 'id' | 'created_at'>>) {
  return request.put(`/api/v1/ticket/routing-rules/${id}`, body) as Promise<TicketRoutingRule>
}

export function deleteTicketRoutingRule(id: number) {
  return request.delete(`/api/v1/ticket/routing-rules/${id}`) as Promise<{ deleted: boolean }>
}

export function listTicketTemplates(enabledOnly = false) {
  return request.get('/api/v1/ticket/templates', { params: enabledOnly ? { enabled: '1' } : undefined }) as Promise<{
    list: TicketTemplate[]
  }>
}

export function createTicketTemplate(body: Partial<TicketTemplate> & { name: string }) {
  return request.post('/api/v1/ticket/templates', body) as Promise<TicketTemplate>
}

export function updateTicketTemplate(id: number, body: Partial<TicketTemplate>) {
  return request.put(`/api/v1/ticket/templates/${id}`, body) as Promise<TicketTemplate>
}

export function deleteTicketTemplate(id: number) {
  return request.delete(`/api/v1/ticket/templates/${id}`) as Promise<{ deleted: boolean }>
}

export function listTicketMacros() {
  return request.get('/api/v1/ticket/macros') as Promise<{ list: TicketMacro[] }>
}

export function createTicketMacro(body: Partial<TicketMacro> & { name: string }) {
  return request.post('/api/v1/ticket/macros', body) as Promise<TicketMacro>
}

export function updateTicketMacro(id: number, body: Partial<TicketMacro>) {
  return request.put(`/api/v1/ticket/macros/${id}`, body) as Promise<TicketMacro>
}

export function deleteTicketMacro(id: number) {
  return request.delete(`/api/v1/ticket/macros/${id}`) as Promise<{ deleted: boolean }>
}

export function aiTriageTicket(title: string, description: string) {
  return request.post('/api/v1/ticket/ai/triage', { title, description }) as Promise<TicketAITriageResult>
}

export function aiSummarizeTicket(id: number) {
  return request.post(`/api/v1/ticket/tickets/${id}/ai/summarize`) as Promise<{ summary: string; source: string }>
}

export function aiDraftTicketReply(id: number, options?: { tone?: 'professional' | 'warm' | 'concise'; use_kb?: boolean }) {
  return request.post(`/api/v1/ticket/tickets/${id}/ai/draft-reply`, options ?? {}) as Promise<TicketAIDraftResult>
}
