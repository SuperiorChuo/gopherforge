import request from '@/utils/request'

export interface NotifyMessage {
  id: number
  tenant_id: number
  user_id: number
  template_code?: string
  title: string
  content: string
  link?: string
  type: string
  ref_type?: string
  ref_id?: string
  read_at?: string | null
  created_at: string
}

export function listNotifyMessages(
  params?: { page?: number; page_size?: number; unread?: string; type?: string },
  opts?: { silent?: boolean },
) {
  return request.get('/api/v1/notify/messages', {
    params,
    silent: opts?.silent ?? true,
  }) as Promise<{ list: NotifyMessage[]; total: number }>
}

export function getNotifyUnreadCount() {
  return request.get('/api/v1/notify/messages/unread-count', { silent: true }) as Promise<{ count: number }>
}

export function markNotifyRead(id: number) {
  return request.post(`/api/v1/notify/messages/${id}/read`, undefined, { silent: true }) as Promise<{ ok: boolean }>
}

export function markAllNotifyRead() {
  return request.post('/api/v1/notify/messages/read-all', undefined, { silent: true }) as Promise<{ updated: number }>
}

export function batchMarkNotifyRead(ids: number[]) {
  return request.post('/api/v1/notify/messages/batch-read', { ids }) as Promise<{ updated: number }>
}

export function batchDeleteNotifyMessages(ids: number[]) {
  return request.post('/api/v1/notify/messages/batch-delete', { ids }) as Promise<{ deleted: number }>
}

export interface NotifyChannelStatus {
  inbox?: boolean
  email?: { enabled: boolean; provider?: string }
  sms?: { enabled: boolean; provider?: string }
  voice?: { enabled: boolean; provider?: string }
  feishu?: { enabled: boolean; provider?: string }
  wecom?: { enabled: boolean; provider?: string }
  dingtalk?: { enabled: boolean; provider?: string }
  slack?: { enabled: boolean; provider?: string }
  webhook?: { enabled: boolean; provider?: string }
}

export function getNotifyChannels() {
  return request.get('/api/v1/notify/channels', { silent: true }) as Promise<NotifyChannelStatus>
}

export interface NotifyTemplate {
  id: number
  code: string
  title_tpl: string
  body_tpl: string
  link_tpl?: string
  channel: string
  channels: string
  enabled: boolean
}

export function listNotifyTemplates() {
  return request.get('/api/v1/notify/templates') as Promise<{
    list: NotifyTemplate[]
    channels?: NotifyChannelStatus
  }>
}

export function getNotifyTemplate(id: number) {
  return request.get(`/api/v1/notify/templates/${id}`) as Promise<NotifyTemplate>
}

export function updateNotifyTemplate(
  id: number,
  body: {
    title_tpl?: string
    body_tpl?: string
    link_tpl?: string
    channels?: string
    enabled?: boolean
  },
) {
  return request.put(`/api/v1/notify/templates/${id}`, body) as Promise<NotifyTemplate>
}

export function createNotifyTemplate(body: {
  code: string
  title_tpl: string
  body_tpl: string
  link_tpl?: string
  channels: string
  enabled?: boolean
}) {
  return request.post('/api/v1/notify/templates', body) as Promise<NotifyTemplate>
}

export function deleteNotifyTemplate(id: number) {
  return request.delete(`/api/v1/notify/templates/${id}`) as Promise<{ deleted: boolean }>
}

export function previewNotifyTemplate(id: number, vars?: Record<string, string>) {
  return request.post(`/api/v1/notify/templates/${id}/preview`, { vars }) as Promise<{
    code: string
    title: string
    content: string
    link: string
    channels: string[]
  }>
}

export function testSendNotifyTemplate(id: number, vars?: Record<string, string>) {
  return request.post(`/api/v1/notify/templates/${id}/test-send`, { vars }) as Promise<{
    title: string
    content: string
    link?: string
    channels: string[]
    delivered?: { channel: string; status: string; detail?: string; target?: string }[]
  }>
}

export interface NotifyDelivery {
  id: number
  channel: string
  target?: string
  status: string
  detail?: string
  template_code?: string
  created_at: string
}

export function listNotifyDeliveries(limit = 20) {
  return request.get('/api/v1/notify/deliveries', {
    params: { limit },
    silent: true,
  }) as Promise<{ list: NotifyDelivery[] }>
}

export interface NotifyDeliveryAdmin extends NotifyDelivery {
  user_id: number
  ref_type?: string
  ref_id?: string
}

/** 全部发送日志（管理视图，仅平台管理员；邮件管理面，路线图第 12 项） */
export function listAllNotifyDeliveries(params: {
  channel?: string
  status?: string
  keyword?: string
  page?: number
  page_size?: number
}) {
  return request.get('/api/v1/notify/deliveries/all', { params }) as Promise<{
    list: NotifyDeliveryAdmin[]
    total: number
  }>
}

export interface NotifyOutboxJob {
  id: number
  tenant_id: number
  user_id: number
  template_code: string
  channels: string
  contact_email?: string
  contact_phone?: string
  status: string
  attempts: number
  max_attempts: number
  last_error?: string
  next_at: string
  created_at: string
}

export function listNotifyOutbox(params: { status?: string; page?: number; page_size?: number }) {
  return request.get('/api/v1/notify/outbox', { params }) as Promise<{
    list: NotifyOutboxJob[]
    total: number
  }>
}

export function replayNotifyOutboxJob(id: number) {
  return request.post(`/api/v1/notify/outbox/${id}/replay`) as Promise<{ replayed: boolean }>
}

export function replayAllDeadNotifyOutbox() {
  return request.post('/api/v1/notify/outbox/replay-dead') as Promise<{ replayed: number }>
}

export function deleteNotifyOutboxJob(id: number) {
  return request.delete(`/api/v1/notify/outbox/${id}`) as Promise<{ deleted: boolean }>
}

export interface WebhookChannelItem {
  enabled: boolean
  url: string
  secret?: string
}

export interface NotifyWebhookChannels {
  feishu: WebhookChannelItem
  wecom: WebhookChannelItem
  dingtalk: WebhookChannelItem
  slack: WebhookChannelItem
  webhook: WebhookChannelItem
}

export function getNotifyWebhookChannels() {
  return request.get('/api/v1/notify/webhook-channels') as Promise<NotifyWebhookChannels>
}

export function saveNotifyWebhookChannels(body: NotifyWebhookChannels) {
  return request.put('/api/v1/notify/webhook-channels', body) as Promise<{ saved: boolean; channels?: NotifyChannelStatus }>
}

export function testNotifyWebhookChannel(channel: string) {
  return request.post(`/api/v1/notify/webhook-channels/${channel}/test`) as Promise<{ channel: string; target: string; status: string }>
}

export interface NotifyUserPreference {
  user_id?: number
  muted_types: string[]
  disabled_channels: string[]
  dnd_enabled: boolean
  dnd_start: string
  dnd_end: string
  dnd_timezone: string
}

export function getMyNotifyPreference() {
  return request.get('/api/v1/notify/preferences') as Promise<NotifyUserPreference>
}

export function saveMyNotifyPreference(body: Omit<NotifyUserPreference, 'user_id'>) {
  return request.put('/api/v1/notify/preferences', body) as Promise<NotifyUserPreference>
}

export interface NotifyChannelAnalytics {
  channel: string
  sent: number
  failed: number
  skipped: number
  success_rate: number
}

export interface NotifyTemplateAnalytics {
  template_code: string
  total: number
  sent: number
  failed: number
}

export interface NotifyDailyTrend {
  date: string
  sent: number
  failed: number
}

export interface NotifyDeliveryAnalytics {
  days: number
  total_sent: number
  total_failed: number
  total_skipped: number
  success_rate: number
  pending_outbox: number
  dead_outbox: number
  by_channel: NotifyChannelAnalytics[]
  by_template: NotifyTemplateAnalytics[]
  daily_trend: NotifyDailyTrend[]
}

export function getNotifyAnalytics(days = 7) {
  return request.get('/api/v1/notify/analytics', { params: { days } }) as Promise<NotifyDeliveryAnalytics>
}
