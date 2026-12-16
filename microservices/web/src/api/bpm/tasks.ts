import request from '@/utils/request'
import type { PageRequest, PageResponse } from '@/types'
import type { BpmInstanceStatus, BpmTask, BpmTaskDetail } from './types'

// ---------------------------------------------------------------------
// API 封装 —— §4.3 任务端（审批人视角；M1 动作：同意/拒绝）
// ---------------------------------------------------------------------

export type BpmTaskListParams = PageRequest & { keyword?: string }
export type BpmReadConfig = { silent?: boolean; signal?: AbortSignal }

/** 我的待办（silent 供 CRM 页与命令面板探测复用） */
export const listTodoTasks = (
  params: BpmTaskListParams,
  configOrSilent: boolean | BpmReadConfig = false,
) => {
  const config = typeof configOrSilent === 'boolean' ? { silent: configOrSilent } : configOrSilent
  return request.get<unknown, PageResponse<BpmTask>>('/api/v1/bpm/tasks/todo', { params, ...config })
}

/** 我的已办 */
export const listDoneTasks = (params: BpmTaskListParams) =>
  request.get<unknown, PageResponse<BpmTask>>('/api/v1/bpm/tasks/done', { params })

/** 任务详情（含实例摘要 + form_snapshot + 我可用的动作列表）；silent 供列表批量预取动作用 */
export const getTask = (id: number, silent = false) =>
  request.get<unknown, BpmTaskDetail>(`/api/v1/bpm/tasks/${id}`, { silent })

/** 审批动作的返回体（后端确认形态） */
export interface BpmTaskActionResult {
  task_id: number
  instance_id: number
  /** 动作落库后的实例状态（据此可即时提示“流程已通过/已拒绝”） */
  instance_status: BpmInstanceStatus | string
}

/** 同意（意见可选；节点含 editable 字段权限时可回写 form_updates） */
export const approveTask = (id: number, comment?: string, formUpdates?: Record<string, unknown>) =>
  request.post<unknown, BpmTaskActionResult>(`/api/v1/bpm/tasks/${id}/approve`, {
    comment: comment || undefined,
    form_updates: formUpdates && Object.keys(formUpdates).length > 0 ? formUpdates : undefined,
  })

/** 拒绝（意见必填，前端强制 §3.3） */
export const rejectTask = (id: number, comment: string) =>
  request.post<unknown, BpmTaskActionResult>(`/api/v1/bpm/tasks/${id}/reject`, { comment })

/** 转办（M2）：任务换人保持 pending，不改变计数规则 */
export const transferTask = (id: number, targetUserId: number, comment?: string) =>
  request.post<unknown, BpmTaskActionResult>(`/api/v1/bpm/tasks/${id}/transfer`, {
    target_user_id: targetUserId,
    comment: comment || undefined,
  })

/** 加签（M3+）：往当前节点同轮次增加审批人，沿用节点多人模式参与收敛（SEQ 不支持） */
export const addSignTask = (id: number, userIds: number[], comment?: string) =>
  request.post<unknown, BpmTaskActionResult>(`/api/v1/bpm/tasks/${id}/add-sign`, {
    user_ids: userIds,
    comment: comment || undefined,
  })

/** 委派（M3+）：任务交受托人办理，办结后回到委派人再做决定；不改变计数规则 */
export const delegateTask = (id: number, targetUserId: number, comment?: string) =>
  request.post<unknown, BpmTaskActionResult>(`/api/v1/bpm/tasks/${id}/delegate`, {
    target_user_id: targetUserId,
    comment: comment || undefined,
  })

/** 委派办结（M3+）：受托人填写办理意见后任务回到委派人；意见必填 */
export const resolveDelegateTask = (id: number, comment: string) =>
  request.post<unknown, BpmTaskActionResult>(`/api/v1/bpm/tasks/${id}/delegate/resolve`, {
    comment,
  })

/** 退回：to=start 退回发起人 / to=prev 退回上一节点 / to=node 退回任意历史节点；意见必填 */
export const returnTask = (
  id: number,
  to: 'start' | 'prev' | 'node',
  comment: string,
  targetNodeId?: string,
) =>
  request.post<unknown, BpmTaskActionResult>(`/api/v1/bpm/tasks/${id}/return`, {
    to,
    target_node_id: targetNodeId || undefined,
    comment,
  })

/** 批量审批返回体 */
export interface BpmBatchTaskResult {
  total: number
  succeeded: number
  succeeded_ids: number[]
  failed: { task_id: number; reason: string }[]
}

/** 批量同意 / 批量拒绝（单次最多 50 条） */
export const batchHandleTasks = (
  taskIds: number[],
  action: 'approve' | 'reject',
  comment?: string,
) =>
  request.post<unknown, BpmBatchTaskResult>('/api/v1/bpm/tasks/batch', {
    task_ids: taskIds,
    action,
    comment: comment || undefined,
  })

/** 审批代理人规则（休假/出差自动代理） */
export interface BpmDelegationRule {
  id: number
  tenant_id?: number
  principal_user_id: number
  proxy_user_id: number
  definition_key: string
  start_at: string
  end_at: string
  reason: string
  enabled: boolean
  created_by?: number
  created_at: string
  updated_at?: string
}

export interface BpmDelegationPayload {
  principal_user_id?: number
  proxy_user_id?: number
  definition_key?: string
  start_at?: string
  end_at?: string
  reason?: string
  enabled?: boolean
}

export const listDelegations = (scope?: 'my' | 'all') =>
  request
    .get<unknown, { list?: BpmDelegationRule[]; total?: number }>('/api/v1/bpm/delegations', {
      params: scope === 'all' ? { scope: 'all' } : undefined,
    })
    .then((d) => d?.list ?? [])

export const createDelegation = (payload: BpmDelegationPayload) =>
  request.post<unknown, BpmDelegationRule>('/api/v1/bpm/delegations', payload)

export const updateDelegation = (id: number, payload: BpmDelegationPayload) =>
  request.put<unknown, BpmDelegationRule>(`/api/v1/bpm/delegations/${id}`, payload)

export const deleteDelegation = (id: number) =>
  request.delete<unknown, { deleted: number }>(`/api/v1/bpm/delegations/${id}`)
