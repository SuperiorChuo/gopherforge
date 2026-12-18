import request from '@/utils/request'

export type WorkflowNodeType = 'start' | 'agent' | 'tool' | 'condition' | 'hitl' | 'subflow' | 'end'
export type WorkflowStatus = 'draft' | 'published' | 'archived'
export type WorkflowRunStatus = 'running' | 'waiting_hitl' | 'succeeded' | 'failed' | 'cancelled'

export interface AIWorkflowNode {
  id: string
  type: WorkflowNodeType
  label: string
  x: number
  y: number
  config?: Record<string, unknown>
}

export interface AIWorkflowEdge {
  id: string
  source: string
  target: string
  label?: string
}

export interface AIWorkflow {
  id: number
  tenant_id: number
  name: string
  description: string
  status: WorkflowStatus
  version: number
  nodes: AIWorkflowNode[]
  edges: AIWorkflowEdge[]
  created_by: number
  created_at: string
  updated_at: string
}

export interface AIWorkflowNodeTrace {
  node_id: string
  node_type: WorkflowNodeType | string
  label?: string
  status: 'running' | 'waiting_hitl' | 'succeeded' | 'failed' | string
  input?: string
  output?: string
  error?: string
  agent_run_id?: number
  duration_ms: number
  started_at: string
  finished_at?: string
}

export interface AIWorkflowRun {
  id: number
  tenant_id: number
  workflow_id: number
  workflow_version: number
  status: WorkflowRunStatus
  input_json: string
  context_json: string
  current_node_id?: string
  node_traces: AIWorkflowNodeTrace[]
  output: string
  error_msg?: string
  created_by: number
  started_at: string
  finished_at?: string
  created_at: string
  updated_at: string
}

export interface AIWorkflowSavePayload {
  name: string
  description?: string
  status?: WorkflowStatus
  nodes: AIWorkflowNode[]
  edges: AIWorkflowEdge[]
}

export const listWorkflows = () =>
  request.get<unknown, { list: AIWorkflow[] }>('/api/v1/ai/workflows')

export const getWorkflow = (id: number) =>
  request.get<unknown, AIWorkflow>(`/api/v1/ai/workflows/${id}`)

export const createWorkflow = (data: AIWorkflowSavePayload) =>
  request.post<unknown, AIWorkflow>('/api/v1/ai/workflows', data)

export const updateWorkflow = (id: number, data: Partial<AIWorkflowSavePayload>) =>
  request.put<unknown, AIWorkflow>(`/api/v1/ai/workflows/${id}`, data)

export const deleteWorkflow = (id: number) =>
  request.delete<unknown, { deleted: boolean }>(`/api/v1/ai/workflows/${id}`)

export const startWorkflowRun = (workflowId: number, input: Record<string, unknown>) =>
  request.post<unknown, AIWorkflowRun>(`/api/v1/ai/workflows/${workflowId}/runs`, { input }, { timeout: 120000 })

export const listWorkflowRuns = (workflowId?: number) =>
  request.get<unknown, { list: AIWorkflowRun[] }>('/api/v1/ai/workflow-runs', {
    params: workflowId ? { workflow_id: workflowId } : undefined,
  })

export const getWorkflowRun = (runId: number) =>
  request.get<unknown, AIWorkflowRun>(`/api/v1/ai/workflow-runs/${runId}`)

export const resumeWorkflowRun = (
  runId: number,
  data: { approved: boolean; comment?: string; input?: Record<string, unknown> },
) =>
  request.post<unknown, AIWorkflowRun>(`/api/v1/ai/workflow-runs/${runId}/resume`, data, { timeout: 120000 })

export const cancelWorkflowRun = (runId: number) =>
  request.post<unknown, AIWorkflowRun>(`/api/v1/ai/workflow-runs/${runId}/cancel`)
