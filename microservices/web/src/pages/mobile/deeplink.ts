/**
 * 将站内信 / 通知 / 原生 Deep Link 中的桌面端相对路径精准翻译为移动端 `/m` 路由，
 * 避免点工单、审批、公告、告警等通知后被一律踢回首页 `/m`。
 */
export function resolveMobileDeepLink(raw: string): string {
  const input = (raw || '').trim()
  if (!input) return '/m'
  if (input.startsWith('/m')) return input

  try {
    const parsed = new URL(input, 'http://local.invalid')
    const p = parsed.pathname.replace(/\/+$/, '') || '/'
    const q = parsed.searchParams

    // 工单深链：/ticket?id=7 或 /ticket?scope=mine&id=7
    if (p === '/ticket' || p.startsWith('/ticket/')) {
      const id = q.get('id') || p.split('/')[2]
      if (id && /^\d+$/.test(id)) return `/m/tickets/${id}`
      return '/m/tickets'
    }

    // BPM 待办任务深链：/bpm/tasks?taskId=12
    if (p === '/bpm/tasks') {
      const tid = q.get('taskId') || q.get('id')
      if (tid && /^\d+$/.test(tid)) return `/m/tasks/${tid}`
      return '/m/tasks'
    }

    // BPM 流程实例 / 发起深链
    if (p === '/bpm/instances') {
      const iid = q.get('id')
      return iid && /^\d+$/.test(iid) ? `/m/bpm/instances?id=${iid}` : '/m/bpm/instances'
    }
    if (p === '/bpm/start') return '/m/bpm/start'

    // 公告与站内信
    if (p === '/system/notice') return '/m/notices'
    if (p === '/system/inbox') return '/m/inbox'

    // 监控运维
    if (p === '/monitor/alerts') return '/m/ops/alerts'
    if (p === '/monitor/server') return '/m/ops/health'
    if (p === '/monitor/job') return '/m/ops/jobs'
    if (p === '/system/online-user') return '/m/ops/online'

    // 安全与组织目录
    if (p === '/system/login-log') return '/m/security/login'
    if (p === '/system/operation-log') return '/m/security/operation'
    if (p === '/system/audit-log') return '/m/security/audit'
    if (p === '/system/security-events') return '/m/security/events'
    if (p === '/system/user') return '/m/directory/users'
    if (p === '/system/role') return '/m/directory/roles'
    if (p === '/system/department') return '/m/directory/depts'
    if (p === '/system/tenant') return '/m/directory/tenants'
  } catch {
    /* ignore malformed URL */
  }
  return '/m'
}
