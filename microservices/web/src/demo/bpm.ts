import type { BpmCcRecord, BpmDelegationRule } from '@/api/bpm'
import { daysAgo, hoursAgo, nextID, now, paged, type DemoRoute } from './types'

const demoNodeTree = {
  version: 1,
  start: {
    id: 'n1',
    name: '发起人',
    type: 'start',
    formFields: ['amount_cents', 'reason', 'applicant'],
    next: {
      id: 'n2',
      name: '部门经理审批',
      type: 'approval',
      assignee: { type: 'roles', roleIds: [2] },
      multiMode: 'OR',
      onReject: 'reject',
      next: {
        id: 'n3',
        name: '财务审批',
        type: 'approval',
        assignee: { type: 'users', userIds: [1] },
        multiMode: 'AND',
        onReject: 'reject',
        next: null,
      },
    },
  },
}

const demoFormSchema = {
  version: 1,
  fields: [
    { key: 'amount_cents', label: '金额', type: 'amount', required: true, min: 1 },
    { key: 'reason', label: '事由', type: 'textarea', required: true },
    { key: 'applicant', label: '申请人', type: 'input', required: true },
  ],
}

type DemoBpmDefinition = Record<string, unknown> & { id: number; key: string; name: string; status: string }
const bpmDefinitions: DemoBpmDefinition[] = [
  { id: 1, key: 'expense_approval', name: '报销审批', version: 1, status: 'active', biz_type: 'demo_expense', node_tree: demoNodeTree, form_schema: demoFormSchema, active_version: 1, active_id: 1, created_by: 1, created_at: daysAgo(30), updated_at: daysAgo(20) },
  { id: 2, key: 'leave_approval', name: '请假审批', version: 1, status: 'draft', biz_type: 'leave_request', node_tree: demoNodeTree, form_schema: { version: 1, fields: [{ key: 'days', label: '请假天数', type: 'number', required: true, min: 1 }, { key: 'reason', label: '请假事由', type: 'textarea', required: true }] }, created_by: 1, created_at: daysAgo(12), updated_at: daysAgo(2) },
]

type DemoBpmInstance = Record<string, unknown> & { id: number; status: string; title: string }
const bpmInstances: DemoBpmInstance[] = [
  { id: 1, definition_id: 1, definition_key: 'expense_approval', title: '报销审批：差旅费 1200 元', biz_type: 'demo_expense', biz_id: '1001', status: 'running', current_node_id: 'n2', current_node_name: '部门经理审批', form_snapshot: { amount_cents: 120000, reason: '出差差旅费', applicant: '张三' }, form_schema: demoFormSchema, initiator_id: 1, initiator_name: '演示管理员', created_at: daysAgo(2) },
  { id: 2, definition_id: 1, definition_key: 'expense_approval', title: '报销审批：办公用品 300 元', biz_type: 'demo_expense', biz_id: '1002', status: 'approved', current_node_id: 'n3', form_snapshot: { amount_cents: 30000, reason: '采购办公用品', applicant: '李四' }, form_schema: demoFormSchema, initiator_id: 1, initiator_name: '演示管理员', finished_at: daysAgo(1), created_at: daysAgo(5) },
]

type DemoBpmTask = Record<string, unknown> & { id: number; instance_id: number; status: string }
const bpmTasks: DemoBpmTask[] = [
  { id: 1, instance_id: 1, node_id: 'n2', node_name: '部门经理审批', assignee_id: 1, assignee_name: '演示管理员', multi_mode: 'OR', status: 'pending', instance_title: '报销审批：差旅费 1200 元', instance_status: 'running', initiator_id: 1, initiator_name: '演示管理员', biz_type: 'demo_expense', biz_id: '1001', created_at: daysAgo(2) },
  { id: 2, instance_id: 2, node_id: 'n2', node_name: '部门经理审批', assignee_id: 1, assignee_name: '演示管理员', multi_mode: 'OR', status: 'approved', comment: '同意报销', acted_at: daysAgo(1), instance_title: '报销审批：办公用品 300 元', instance_status: 'approved', initiator_id: 1, initiator_name: '演示管理员', biz_type: 'demo_expense', biz_id: '1002', created_at: daysAgo(5) },
]

const bpmCcRecords: BpmCcRecord[] = [
  { id: 1, instance_id: 1, instance_title: '报销审批：差旅费 1200 元', node_name: '抄送财务备案', initiator_id: 2, created_at: hoursAgo(5) },
  { id: 2, instance_id: 2, instance_title: '报销审批：办公用品 300 元', node_name: '抄送行政归档', initiator_id: 3, read_at: daysAgo(1), created_at: daysAgo(4) },
]

const bpmDelegations: BpmDelegationRule[] = [
  { id: 1, tenant_id: 1, principal_user_id: 1, proxy_user_id: 2, definition_key: 'expense_approval', start_at: daysAgo(1), end_at: daysAgo(-7), reason: '出差期间由张三代为审批报销单', enabled: true, created_by: 1, created_at: daysAgo(2), updated_at: daysAgo(2) },
]

const bpmTimeline = (instId: number) => [
  { id: 1, instance_id: instId, node_id: 'n1', node_name: '发起人', action: 'submit', operator_id: 1, operator_name: '演示管理员', created_at: daysAgo(2) },
  { id: 2, instance_id: instId, node_id: 'n2', node_name: '部门经理审批', action: 'approve', operator_id: 2, operator_name: '张三', detail: { comment: '同意' }, created_at: daysAgo(1) },
]

const bpmDiagram = (inst: DemoBpmInstance) => ({
  node_tree: demoNodeTree,
  nodes: inst.status === 'running'
    ? { n1: { state: 'done' }, n2: { state: 'doing', tasks: bpmTasks.filter((t) => t.instance_id === inst.id) }, n3: { state: 'todo' } }
    : { n1: { state: 'done' }, n2: { state: 'done' }, n3: { state: 'done' } },
})

export const bpmRoutes: DemoRoute[] = [
  // 流程定义
  ['get', /^\/api\/v1\/bpm\/definitions\/keys\/[^/]+\/active$/, () => bpmDefinitions.find((d) => d.status === 'active') ?? bpmDefinitions[0]],
  ['get', /^\/api\/v1\/bpm\/definitions$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = kw ? bpmDefinitions.filter((d) => `${d.name} ${d.key}`.toLowerCase().includes(kw)) : bpmDefinitions
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/bpm\/definitions\/(\d+)$/, (m) => bpmDefinitions.find((d) => d.id === Number(m[1])) ?? bpmDefinitions[0]],
  ['post', /^\/api\/v1\/bpm\/definitions$/, (_m, body) => {
    const d = { id: nextID(), key: '', name: '', version: 1, status: 'draft', created_by: 1, created_at: now(), updated_at: now(), ...body } as DemoBpmDefinition
    bpmDefinitions.unshift(d)
    return d
  }],
  ['put', /^\/api\/v1\/bpm\/definitions\/(\d+)$/, (m, body) => {
    const i = bpmDefinitions.findIndex((d) => d.id === Number(m[1]))
    if (i >= 0) bpmDefinitions[i] = { ...bpmDefinitions[i], ...body, updated_at: now() }
    return bpmDefinitions[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/bpm\/definitions\/(\d+)$/, (m) => {
    const id = Number(m[1])
    const i = bpmDefinitions.findIndex((d) => d.id === id)
    if (i >= 0) bpmDefinitions.splice(i, 1)
    return { deleted: true, id }
  }],
  ['post', /^\/api\/v1\/bpm\/definitions\/(\d+)\/publish$/, (m) => {
    const d = bpmDefinitions.find((x) => x.id === Number(m[1]))
    if (d) d.status = 'active'
    return d ?? {}
  }],
  ['post', /^\/api\/v1\/bpm\/definitions\/(\d+)\/suspend$/, (m) => {
    const d = bpmDefinitions.find((x) => x.id === Number(m[1]))
    if (d) d.status = 'suspended'
    return d ?? {}
  }],
  ['post', /^\/api\/v1\/bpm\/definitions\/(\d+)\/new-version$/, (m) => {
    const src = bpmDefinitions.find((x) => x.id === Number(m[1]))
    if (!src) return {}
    const d = { ...src, id: nextID(), version: Number(src.version ?? 1) + 1, status: 'draft', created_at: now(), updated_at: now() } as DemoBpmDefinition
    bpmDefinitions.unshift(d)
    return d
  }],

  // 统计与发起
  ['get', /^\/api\/v1\/bpm\/stats$/, (_m, _b, q) => {
    const days = Number(q.get('days') || 30)
    return {
      days,
      summary: {
        total: bpmInstances.length,
        approved: bpmInstances.filter((i) => i.status === 'approved').length,
        rejected: bpmInstances.filter((i) => i.status === 'rejected').length,
        pass_rate: 92.5,
        avg_completion_hours: 18.4,
        overdue_pending_count: 1,
        active_delegation_count: bpmDelegations.filter((d) => d.enabled).length,
      },
      status_counts: {
        running: bpmInstances.filter((i) => i.status === 'running').length,
        approved: bpmInstances.filter((i) => i.status === 'approved').length,
      },
      trend: Array.from({ length: Math.min(days, 30) }, (_, i) => ({
        date: daysAgo(Math.min(days, 30) - 1 - i).slice(0, 10),
        count: i % 7 === 3 ? 2 : i % 5 === 1 ? 1 : 0,
      })),
      definitions: [
        { definition_key: 'expense_approval', name: '报销审批', total: 2, approved: 1, rejected: 0, running: 1, avg_hours: 26.5 },
      ],
      node_bottlenecks: [
        { node_name: '部门经理审批', acted: 12, avg_hours: 14.5, max_hours: 36, timeout_count: 1, pending_count: 1 },
        { node_name: '财务审批', acted: 10, avg_hours: 8.2, max_hours: 22, timeout_count: 0, pending_count: 0 },
      ],
      approvers: [
        { user_id: 1, handled: 14, approved: 13, rejected: 1, avg_hours: 9.4, timeout_count: 0 },
        { user_id: 2, handled: 8, approved: 7, rejected: 1, avg_hours: 15.2, timeout_count: 1 },
      ],
    }
  }],
  ['get', /^\/api\/v1\/bpm\/startable$/, () => ({ list: bpmDefinitions.filter((d) => d.status === 'active' && d.form_schema) })],

  // 审批实例
  ['post', /^\/api\/v1\/bpm\/instances$/, (_m, body) => {
    const def = bpmDefinitions.find((d) => d.key === body.definition_key) ?? bpmDefinitions[0]
    const snap = (body.form_snapshot ?? {}) as Record<string, unknown>
    const inst: DemoBpmInstance = {
      id: nextID(),
      definition_id: def.id,
      definition_key: def.key,
      title: String(body.title || `${def.name}（演示管理员）`),
      biz_type: 'flow_form',
      biz_id: String(nextID()),
      status: 'running',
      current_node_id: 'n2',
      current_node_name: '部门经理审批',
      form_snapshot: snap,
      form_schema: def.form_schema,
      initiator_id: 1,
      initiator_name: '演示管理员',
      created_at: now(),
    }
    bpmInstances.unshift(inst)
    bpmTasks.unshift({
      id: nextID(),
      instance_id: inst.id,
      node_id: 'n2',
      node_name: '部门经理审批',
      assignee_id: 1,
      assignee_name: '演示管理员',
      multi_mode: 'OR',
      status: 'pending',
      instance_title: inst.title,
      instance_status: 'running',
      initiator_id: 1,
      initiator_name: '演示管理员',
      biz_type: 'flow_form',
      biz_id: String(inst.biz_id),
      created_at: now(),
    })
    return { instance_id: inst.id, status: 'running' }
  }],
  ['get', /^\/api\/v1\/bpm\/instances\/my$/, (_m, _b, q) => {
    const status = q.get('status') || ''
    const filtered = status ? bpmInstances.filter((i) => i.status === status) : bpmInstances
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/bpm\/instances$/, (_m, _b, q) => {
    const status = q.get('status') || ''
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = bpmInstances.filter((i) => {
      if (status && i.status !== status) return false
      if (kw && !i.title.toLowerCase().includes(kw)) return false
      return true
    })
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/bpm\/instances\/(\d+)\/terminate$/, (m) => {
    const inst = bpmInstances.find((x) => x.id === Number(m[1]))
    if (inst) {
      inst.status = 'canceled'
      inst.finished_at = now()
    }
    return { instance_id: Number(m[1]), status: 'canceled' }
  }],
  ['post', /^\/api\/v1\/bpm\/instances\/(\d+)\/remind$/, (m) => ({
    instance_id: Number(m[1]),
    pending_tasks: 1,
    notified: 1,
  })],
  ['post', /^\/api\/v1\/bpm\/instances\/(\d+)\/resume$/, (m) => {
    const inst = bpmInstances.find((x) => x.id === Number(m[1]))
    if (inst) inst.status = 'running'
    return { instance_id: Number(m[1]), status: 'running', new_tasks: 1 }
  }],
  ['post', /^\/api\/v1\/bpm\/instances\/(\d+)\/resubmit$/, (m, body) => {
    const inst = bpmInstances.find((x) => x.id === Number(m[1])) ?? bpmInstances[0]
    inst.status = 'running'
    if (body.form_snapshot && typeof body.form_snapshot === 'object') {
      inst.form_snapshot = body.form_snapshot
    }
    return inst
  }],
  ['get', /^\/api\/v1\/bpm\/instances\/(\d+)\/timeline$/, (m) => ({ list: bpmTimeline(Number(m[1])) })],
  ['get', /^\/api\/v1\/bpm\/instances\/(\d+)\/diagram$/, (m) => {
    const inst = bpmInstances.find((x) => x.id === Number(m[1])) ?? bpmInstances[0]
    return bpmDiagram(inst)
  }],
  ['get', /^\/api\/v1\/bpm\/instances\/(\d+)$/, (m) => bpmInstances.find((x) => x.id === Number(m[1])) ?? bpmInstances[0]],
  ['post', /^\/api\/v1\/bpm\/instances\/(\d+)\/cancel$/, (m) => {
    const inst = bpmInstances.find((x) => x.id === Number(m[1]))
    if (inst) inst.status = 'canceled'
    return {}
  }],

  // 待办 / 已办任务与高级动作
  ['get', /^\/api\/v1\/bpm\/tasks\/todo$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const list = bpmTasks.filter((t) => {
      if (t.status !== 'pending') return false
      if (kw && !`${t.instance_title ?? ''} ${t.node_name ?? ''}`.toLowerCase().includes(kw)) return false
      return true
    })
    return paged(list, q)
  }],
  ['get', /^\/api\/v1\/bpm\/tasks\/done$/, (_m, _b, q) => paged(bpmTasks.filter((t) => t.status !== 'pending'), q)],
  ['post', /^\/api\/v1\/bpm\/tasks\/batch$/, (_m, body) => {
    const ids = Array.isArray(body.task_ids) ? body.task_ids.map(Number) : []
    const approved = body.action === 'approve'
    for (const id of ids) {
      const task = bpmTasks.find((t) => t.id === id)
      if (task) task.status = approved ? 'approved' : 'rejected'
    }
    return { total: ids.length, succeeded: ids.length, succeeded_ids: ids, failed: [] }
  }],
  ['get', /^\/api\/v1\/bpm\/tasks\/(\d+)$/, (m) => {
    const task = bpmTasks.find((t) => t.id === Number(m[1])) ?? bpmTasks[0]
    const instance = bpmInstances.find((i) => i.id === task.instance_id) ?? bpmInstances[0]
    return {
      task,
      instance,
      actions: task.status === 'pending' ? ['approve', 'reject', 'transfer', 'add_sign', 'delegate', 'return_start'] : [],
      field_perms: {},
      form_schema: demoFormSchema,
      returnable_nodes: [{ node_id: 'n1', node_name: '发起人' }],
    }
  }],
  ['post', /^\/api\/v1\/bpm\/tasks\/(\d+)\/(approve|reject)$/, (m, body) => {
    const task = bpmTasks.find((t) => t.id === Number(m[1]))
    const approved = m[2] === 'approve'
    if (task) {
      task.status = approved ? 'approved' : 'rejected'
      task.comment = String(body.comment || '')
      task.acted_at = now()
    }
    const inst = task ? bpmInstances.find((i) => i.id === task.instance_id) : undefined
    if (inst) inst.status = approved ? 'approved' : 'rejected'
    return { task_id: Number(m[1]), instance_id: task?.instance_id ?? 0, instance_status: inst?.status ?? 'running' }
  }],
  ['post', /^\/api\/v1\/bpm\/tasks\/(\d+)\/(transfer|add-sign|delegate|delegate\/resolve|return)$/, (m) => {
    const task = bpmTasks.find((t) => t.id === Number(m[1]))
    if (task && m[2] === 'return') task.status = 'returned'
    return { task_id: Number(m[1]), instance_id: task?.instance_id ?? 1, instance_status: 'running' }
  }],

  // 抄送与代理规则
  ['get', /^\/api\/v1\/bpm\/cc\/my$/, (_m, _b, q) => {
    const unreadOnly = q.get('unread_only') === 'true'
    const filtered = unreadOnly ? bpmCcRecords.filter((c) => !c.read_at) : bpmCcRecords
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/bpm\/cc\/(\d+)\/read$/, (m) => {
    const row = bpmCcRecords.find((c) => c.id === Number(m[1]))
    if (row) row.read_at = now()
    return {}
  }],
  ['get', /^\/api\/v1\/bpm\/delegations$/, () => ({ list: [...bpmDelegations], total: bpmDelegations.length })],
  ['post', /^\/api\/v1\/bpm\/delegations$/, (_m, body) => {
    const item: BpmDelegationRule = {
      id: nextID(),
      tenant_id: 1,
      principal_user_id: Number(body.principal_user_id || 1),
      proxy_user_id: Number(body.proxy_user_id || 2),
      definition_key: String(body.definition_key || ''),
      start_at: String(body.start_at || now()),
      end_at: String(body.end_at || daysAgo(-7)),
      reason: String(body.reason || ''),
      enabled: body.enabled !== false,
      created_by: 1,
      created_at: now(),
      updated_at: now(),
    }
    bpmDelegations.unshift(item)
    return item
  }],
  ['put', /^\/api\/v1\/bpm\/delegations\/(\d+)$/, (m, body) => {
    const i = bpmDelegations.findIndex((d) => d.id === Number(m[1]))
    if (i >= 0) bpmDelegations[i] = { ...bpmDelegations[i], ...body, updated_at: now() } as BpmDelegationRule
    return bpmDelegations[i] ?? {}
  }],
  ['delete', /^\/api\/v1\/bpm\/delegations\/(\d+)$/, (m) => {
    const i = bpmDelegations.findIndex((d) => d.id === Number(m[1]))
    if (i >= 0) bpmDelegations.splice(i, 1)
    return { deleted: 1 }
  }],
]
