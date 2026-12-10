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
  source: TicketSource
  creator_user_id: number
  assignee_user_id: number
  customer_id?: number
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
  created_at: string
  updated_at: string
}

export type TicketEvent = {
  id: number
  ticket_id: number
  kind: 'created' | 'comment' | 'status_change' | 'assign' | 'update' | 'escalated' | string
  content?: string
  is_internal?: boolean
  attachments_json?: string
  from_status?: string
  to_status?: string
  by_user_id: number
  created_at: string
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

export type TicketStats = {
  open: number
  in_progress: number
  resolved: number
  closed: number
  overdue: number
  mine_open: number
  mine_overdue: number
}

export type TicketSLAPolicy = {
  urgent_hours: number
  high_hours: number
  normal_hours: number
  low_hours: number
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

type PageResult<T> = { list: T[]; total: number }

export function listTickets(params: Record<string, unknown>) {
  return request.get('/api/v1/ticket/tickets', { params }) as Promise<PageResult<Ticket>>
}

export function getTicket(id: number) {
  return request.get(`/api/v1/ticket/tickets/${id}`) as Promise<{ ticket: Ticket; events: TicketEvent[] }>
}

export function createTicket(body: {
  title: string
  description?: string
  priority?: string
  category?: string
  source?: string
  assignee_user_id?: number
  customer_id?: number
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
    customer_id?: number
    contact_name?: string
    contact_phone?: string
    due_at?: string | null
  },
) {
  return request.put(`/api/v1/ticket/tickets/${id}`, body) as Promise<Ticket>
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

export function listTicketEvents(id: number) {
  return request.get(`/api/v1/ticket/tickets/${id}/events`) as Promise<{ list: TicketEvent[] }>
}

export function getTicketStats() {
  return request.get('/api/v1/ticket/stats') as Promise<TicketStats>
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
