import dayjs from 'dayjs'
import type { Ticket } from '@/api/ticket'

export type TicketMineCounts = {
  mineOpen: number
  mineOverdue: number
}

/** 供侧栏菜单装饰复用；与顶栏同一轮询源 */
let latestCounts: TicketMineCounts = { mineOpen: 0, mineOverdue: 0 }
const listeners = new Set<(c: TicketMineCounts) => void>()

export function publishTicketMineCounts(c: TicketMineCounts) {
  latestCounts = c
  listeners.forEach((fn) => fn(c))
}

export function getTicketMineCounts() {
  return latestCounts
}

export function subscribeTicketMineCounts(fn: (c: TicketMineCounts) => void) {
  listeners.add(fn)
  fn(latestCounts)
  return () => {
    listeners.delete(fn)
  }
}

/** 通知全局角标刷新（工单页 CRUD 后调用） */
export function notifyTicketStatsRefresh() {
  window.dispatchEvent(new Event('ticket-stats-refresh'))
}

export function isTicketOverdue(t: Pick<Ticket, 'due_at' | 'status'>) {
  if (!t.due_at) return false
  if (t.status !== 'open' && t.status !== 'in_progress') return false
  return dayjs(t.due_at).isBefore(dayjs())
}
