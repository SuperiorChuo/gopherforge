import request from '@/utils/request'
import { sseGet, type SseFrame } from '@/utils/sse'

export type AgentDefinitionStatus = 'active' | 'disabled'
export type AgentRunStatus = 'queued' | 'running' | 'cancelling' | 'waiting_approval' | 'waiting_subagent' | 'succeeded' | 'failed' | 'cancelled'
export type AgentStepStatus = 'running' | 'waiting_approval' | 'waiting_subagent' | 'succeeded' | 'failed' | 'cancelled'
export type AgentApprovalStatus = 'pending' | 'approved' | 'rejected' | 'cancelled'

export interface AgentDefinition {
  id: number
  tenant_id: number
  agent_key: string
  name: string
  description: string
  status: AgentDefinitionStatus
  latest_version_id?: number
  created_by: number
  created_at: string
  updated_at: string
}

export interface AgentVersion {
  id: number
  tenant_id: number
  agent_definition_id: number
  version: number
  schema_version: 'agent-spec/v1'
  model_id: number
  instructions: string
  tools: string[]
  max_steps: number
  timeout_seconds: number
  spec_sha256: string
  created_by: number
  created_at: string
}

export interface AgentSession {
  id: number
  tenant_id: number
  agent_definition_id: number
  created_by: number
  title: string
  status: 'active' | 'archived'
  last_run_id?: number
  turn_count: number
  created_at: string
  updated_at: string
}

export interface AgentSessionRunItem {
  id: number
  status: AgentRunStatus
  input: string
  output: string
  error_message?: string
  created_at: string
  finished_at?: string
}

export interface AgentSessionDetails {
  session: AgentSession
  runs: AgentSessionRunItem[]
}

export interface AgentModelDelta {
  run_id: number
  step_ordinal: number
  delta: string
}

export interface AgentRun {
  id: number
  tenant_id: number
  agent_definition_id: number
  agent_version_id: number
  session_id?: number
  parent_run_id?: number
  requested_by: number
  idempotency_key: string
  input: string
  status: AgentRunStatus
  attempt: number
  max_steps: number
  timeout_seconds: number
  paused_ms?: number
  output: string
  error_code: string
  error_message: string
  lease_expires_at?: string
  heartbeat_at?: string
  cancel_requested_at?: string
  started_at?: string
  finished_at?: string
  created_at: string
  updated_at: string
}

export interface AgentStep {
  id: number
  tenant_id: number
  run_id: number
  ordinal: number
  kind: 'model' | 'tool' | 'compact' | 'subagent' | string
  status: AgentStepStatus
  name: string
  request: unknown
  response: unknown
  input_tokens: number
  output_tokens: number
  stop_reason: string
  error_code: string
  error_message: string
  started_at: string
  finished_at?: string
}

export interface AgentToolCall {
  id: number
  run_id: number
  step_id: number
  provider_call_id: string
  tool_name: string
  arguments: unknown
  status: AgentStepStatus
  result: unknown
  error_code?: string
  error_message?: string
  attempt: number
  started_at: string
  finished_at?: string
}

export interface AgentToolApproval {
  id: number
  tenant_id: number
  run_id: number
  step_id: number
  tool_call_id: number
  tool_name: string
  arguments: unknown
  status: AgentApprovalStatus
  requested_by: number
  decided_by?: number
  decision_reason: string
  decided_at?: string
  created_at: string
  updated_at: string
}

export interface AgentApprovalListItem extends AgentToolApproval {
  agent_definition_id: number
  agent_name: string
  run_status: AgentRunStatus
  run_input: string
}

export interface AgentRunEvent {
  id: number
  tenant_id: number
  run_id: number
  step_id?: number
  schema: 'run-event/v1'
  type: string
  data: Record<string, unknown>
  occurred_at: string
}

export interface AgentChildRunSummary {
  id: number
  agent_definition_id: number
  status: AgentRunStatus
  input: string
  output?: string
  error_message?: string
  created_at: string
  finished_at?: string
}

export interface AgentRunDetails {
  run: AgentRun
  definition: AgentDefinition
  version: AgentVersion
  steps: AgentStep[]
  tool_calls: AgentToolCall[]
  events: AgentRunEvent[]
  events_has_more: boolean
  events_next_cursor: number
  session?: AgentSession
  session_runs?: AgentSessionRunItem[]
  approvals?: AgentToolApproval[]
  child_runs?: AgentChildRunSummary[]
  total_input_tokens?: number
  total_output_tokens?: number
  total_cost?: number
}

export interface AgentToolDefinition {
  schema: 'tool-spec/v1'
  name: string
  description: string
  read_only: boolean
  requires_approval?: boolean
  timeout_ms: number
  input_schema: Record<string, unknown>
}

export interface PageResult<T> {
  list: T[]
  total: number
}

export const listAgentDefinitions = (
  params: { page: number; page_size: number },
  config?: { silent?: boolean; signal?: AbortSignal },
) =>
  request.get<unknown, PageResult<AgentDefinition>>('/api/v1/ai/agent-kernel/agents', { params, ...config })

export const createAgentDefinition = (data: { agent_key: string; name: string; description?: string }) =>
  request.post<unknown, AgentDefinition>('/api/v1/ai/agent-kernel/agents', data)

export const getAgentDefinition = (id: number) =>
  request.get<unknown, { definition: AgentDefinition; versions: AgentVersion[] }>(`/api/v1/ai/agent-kernel/agents/${id}`)

export const updateAgentDefinition = (id: number, data: { name: string; description: string; status: AgentDefinitionStatus }) =>
  request.patch<unknown, AgentDefinition>(`/api/v1/ai/agent-kernel/agents/${id}`, data)

export const publishAgentVersion = (id: number, data: {
  instructions: string
  model_id: number
  tools: string[]
  max_steps: number
  timeout_seconds: number
}) => request.post<unknown, AgentVersion>(`/api/v1/ai/agent-kernel/agents/${id}/versions`, data)

export const listAgentTools = () =>
  request.get<unknown, AgentToolDefinition[]>('/api/v1/ai/agent-kernel/tools')

export interface CreateAgentRunOptions {
  session_id?: number
  parent_run_id?: number
  create_session?: boolean
}

export const createAgentRun = (
  agentID: number,
  input: string,
  idempotencyKey: string,
  options?: CreateAgentRunOptions,
) =>
  request.post<unknown, { run: AgentRun; reused: boolean }>(
    `/api/v1/ai/agent-kernel/agents/${agentID}/runs`,
    {
      input,
      ...(options?.session_id ? { session_id: options.session_id } : {}),
      ...(options?.parent_run_id ? { parent_run_id: options.parent_run_id } : {}),
      ...(options?.create_session ? { create_session: true } : {}),
    },
    { headers: { 'Idempotency-Key': idempotencyKey } },
  )

export const listAgentRuns = (params: {
  agent_id?: number
  session_id?: number
  status?: AgentRunStatus
  page: number
  page_size: number
}) =>
  request.get<unknown, PageResult<AgentRun>>('/api/v1/ai/agent-kernel/runs', { params })

export const listAgentSessions = (params: { agent_id?: number; page: number; page_size: number }) =>
  request.get<unknown, PageResult<AgentSession>>('/api/v1/ai/agent-kernel/sessions', { params })

export const getAgentSession = (id: number) =>
  request.get<unknown, AgentSessionDetails>(`/api/v1/ai/agent-kernel/sessions/${id}`)

// after_id是已展示的末条事件ID，不以数组长度或页码替代全局账本游标。
export const getAgentRun = (id: number, afterID = 0) =>
  request.get<unknown, AgentRunDetails>(`/api/v1/ai/agent-kernel/runs/${id}`, { params: { after_id: afterID } })

export const cancelAgentRun = (id: number) =>
  request.post<unknown, AgentRun>(`/api/v1/ai/agent-kernel/runs/${id}/cancel`)

export const listAgentApprovals = (params: { status?: AgentApprovalStatus; page: number; page_size: number }) =>
  request.get<unknown, PageResult<AgentApprovalListItem>>('/api/v1/ai/agent-kernel/approvals', { params })

export const approveAgentRun = (id: number, data?: { approval_id?: number; reason?: string }) =>
  request.post<unknown, { run: AgentRun; approval: AgentToolApproval }>(`/api/v1/ai/agent-kernel/runs/${id}/approve`, data ?? {})

export const rejectAgentRun = (id: number, data?: { approval_id?: number; reason?: string }) =>
  request.post<unknown, { run: AgentRun; approval: AgentToolApproval }>(`/api/v1/ai/agent-kernel/runs/${id}/reject`, data ?? {})

export type AgentEventStreamPayload = AgentRunEvent | AgentModelDelta | { run_id: number } | { message: string }

export const watchAgentRunEvents = (
  id: number,
  lastEventID: number | undefined,
  signal: AbortSignal,
  onEvent: (frame: SseFrame<AgentEventStreamPayload>) => void,
) => sseGet({
  url: `/api/v1/ai/agent-kernel/runs/${id}/events`,
  lastEventId: lastEventID,
  signal,
  onEvent,
})

// ===== MCP Servers & Custom HTTP/Webhook Tools =====

export interface MCPToolCacheItem {
  name: string
  tool_key: string
  description: string
  input_schema?: Record<string, unknown>
}

export interface AIMCPServer {
  id: number
  tenant_id: number
  name: string
  transport: 'streamable_http' | 'sse' | string
  endpoint: string
  headers_json: string
  auth_token?: string
  enabled: boolean
  cached_tools: MCPToolCacheItem[]
  last_synced_at?: string
  last_error?: string
  created_at: string
  updated_at: string
}

export interface MCPServerPayload {
  name: string
  transport?: string
  endpoint: string
  headers_json?: string
  auth_token?: string
  enabled?: boolean
}

export interface AICustomTool {
  id: number
  tenant_id: number
  name: string
  description: string
  method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE' | string
  endpoint: string
  headers_json: string
  input_schema: Record<string, unknown>
  timeout_sec: number
  requires_approval: boolean
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface CustomToolPayload {
  name: string
  description: string
  method?: string
  endpoint: string
  headers_json?: string
  input_schema?: Record<string, unknown>
  timeout_sec?: number
  requires_approval?: boolean
  enabled?: boolean
}

export const listMCPServers = () =>
  request.get<unknown, { list: AIMCPServer[] }>('/api/v1/ai/mcp-servers')

export const createMCPServer = (data: MCPServerPayload) =>
  request.post<unknown, AIMCPServer>('/api/v1/ai/mcp-servers', data)

export const updateMCPServer = (id: number, data: MCPServerPayload) =>
  request.put<unknown, AIMCPServer>(`/api/v1/ai/mcp-servers/${id}`, data)

export const deleteMCPServer = (id: number) =>
  request.delete<unknown, void>(`/api/v1/ai/mcp-servers/${id}`)

export const syncMCPServer = (id: number) =>
  request.post<unknown, AIMCPServer>(`/api/v1/ai/mcp-servers/${id}/sync`)

export const listCustomTools = () =>
  request.get<unknown, { list: AICustomTool[] }>('/api/v1/ai/custom-tools')

export const createCustomTool = (data: CustomToolPayload) =>
  request.post<unknown, AICustomTool>('/api/v1/ai/custom-tools', data)

export const updateCustomTool = (id: number, data: CustomToolPayload) =>
  request.put<unknown, AICustomTool>(`/api/v1/ai/custom-tools/${id}`, data)

export const deleteCustomTool = (id: number) =>
  request.delete<unknown, void>(`/api/v1/ai/custom-tools/${id}`)

// ===== Agent 触发器（定时 & Webhook）与评测集批量回归 =====

export interface AgentTrigger {
  id: number
  tenant_id: number
  agent_id: number
  name: string
  description: string
  trigger_type: 'schedule' | 'webhook' | string
  interval_minutes: number
  webhook_token?: string
  input_template: string
  enabled: boolean
  last_triggered_at?: string
  next_run_at?: string
  last_run_id?: number
  trigger_count: number
  created_by: number
  created_at: string
  updated_at: string
}

export interface AgentTriggerPayload {
  agent_id: number
  name: string
  description?: string
  trigger_type: 'schedule' | 'webhook'
  interval_minutes?: number
  input_template?: string
  enabled?: boolean
}

export interface AgentEvalCase {
  id: string
  name?: string
  input: string
  expected_keywords?: string[]
  forbidden_keywords?: string[]
  expected_tools?: string[]
  reference_answer?: string
}

export interface AgentEvalSuite {
  id: number
  tenant_id: number
  agent_id: number
  name: string
  description: string
  cases: AgentEvalCase[]
  created_by: number
  created_at: string
  updated_at: string
}

export interface AgentEvalCaseResult {
  case_id: string
  case_name?: string
  run_id?: number
  input: string
  output: string
  passed: boolean
  score: number
  latency_ms: number
  total_tokens: number
  matched_keywords?: string[]
  missing_keywords?: string[]
  hit_forbidden?: string[]
  used_tools?: string[]
  missing_tools?: string[]
  error?: string
}

export interface AgentEvalRun {
  id: number
  tenant_id: number
  suite_id: number
  agent_id: number
  version_id: number
  status: 'running' | 'completed' | 'failed' | string
  total_cases: number
  passed_cases: number
  pass_rate: number
  avg_latency_ms: number
  total_tokens: number
  results: AgentEvalCaseResult[]
  error_msg?: string
  created_by: number
  started_at: string
  finished_at?: string
  created_at: string
}

export const listAgentTriggers = (agentId?: number) =>
  request.get<unknown, { list: AgentTrigger[] }>('/api/v1/ai/agent-kernel/triggers', {
    params: agentId ? { agent_id: agentId } : undefined,
  })

export const createAgentTrigger = (data: AgentTriggerPayload) =>
  request.post<unknown, AgentTrigger>('/api/v1/ai/agent-kernel/triggers', data)

export const updateAgentTrigger = (id: number, data: Partial<AgentTriggerPayload>) =>
  request.put<unknown, AgentTrigger>(`/api/v1/ai/agent-kernel/triggers/${id}`, data)

export const deleteAgentTrigger = (id: number) =>
  request.delete<unknown, { deleted: boolean }>(`/api/v1/ai/agent-kernel/triggers/${id}`)

export const fireAgentTrigger = (id: number, payload?: string) =>
  request.post<unknown, { run: AgentRun }>(`/api/v1/ai/agent-kernel/triggers/${id}/fire`, { payload: payload ?? '' })

export const listAgentEvalSuites = (agentId?: number) =>
  request.get<unknown, { list: AgentEvalSuite[] }>('/api/v1/ai/agent-kernel/eval-suites', {
    params: agentId ? { agent_id: agentId } : undefined,
  })

export const createAgentEvalSuite = (data: {
  agent_id: number
  name: string
  description?: string
  cases: AgentEvalCase[]
}) => request.post<unknown, AgentEvalSuite>('/api/v1/ai/agent-kernel/eval-suites', data)

export const updateAgentEvalSuite = (
  id: number,
  data: { name?: string; description?: string; cases?: AgentEvalCase[] },
) => request.put<unknown, AgentEvalSuite>(`/api/v1/ai/agent-kernel/eval-suites/${id}`, data)

export const deleteAgentEvalSuite = (id: number) =>
  request.delete<unknown, { deleted: boolean }>(`/api/v1/ai/agent-kernel/eval-suites/${id}`)

export const runAgentEvalSuite = (id: number) =>
  request.post<unknown, AgentEvalRun>(`/api/v1/ai/agent-kernel/eval-suites/${id}/run`)

export const listAgentEvalRuns = (params?: { suite_id?: number; agent_id?: number }) =>
  request.get<unknown, { list: AgentEvalRun[] }>('/api/v1/ai/agent-kernel/eval-runs', { params })

export const getAgentEvalRun = (id: number) =>
  request.get<unknown, AgentEvalRun>(`/api/v1/ai/agent-kernel/eval-runs/${id}`)

// ===== Wave 4: Release Channels, Version Diff, Playground, Eval Compare & A2A =====

export interface AgentReleaseChannel {
  id?: number
  tenant_id?: number
  agent_definition_id: number
  stable_version_id?: number
  canary_version_id?: number
  canary_weight: number
  draft_version_id?: number
  updated_by?: number
  updated_at?: string
}

export interface AgentDiffLine {
  kind: 'context' | 'add' | 'remove'
  line_no: number
  text: string
}

export interface AgentVersionDiff {
  from_version: { id: number; version: number; model_id: number; created_at: string }
  to_version: { id: number; version: number; model_id: number; created_at: string }
  model_changed: boolean
  tools_added: string[]
  tools_removed: string[]
  instructions_diff: AgentDiffLine[]
  config_changes: Array<{ field: string; from: unknown; to: unknown }>
}

export interface AgentPlaygroundPayload {
  instructions: string
  model_id: number
  tools: string[]
  input: string
  max_steps?: number
  dry_run_tools?: boolean
  reasoning_effort?: string
  enable_prompt_cache?: boolean
}

export interface AgentPlaygroundStep {
  kind: 'model' | 'tool'
  name: string
  content?: string
  reasoning?: string
  arguments?: unknown
  result?: unknown
  dry_run?: boolean
  input_tokens?: number
  output_tokens?: number
  duration_ms: number
}

export interface AgentPlaygroundResult {
  output: string
  reasoning?: string
  steps: AgentPlaygroundStep[]
  total_input_tokens: number
  total_output_tokens: number
  total_cost: number
  duration_ms: number
}

export interface AgentEvalRunComparison {
  base_run_id: number
  target_run_id: number
  base_version_id: number
  target_version_id: number
  base_pass_rate: number
  target_pass_rate: number
  pass_rate_delta: number
  avg_judge_score_delta: number
  avg_latency_delta_ms: number
  token_delta: number
  regressed_count: number
  improved_count: number
  unchanged_count: number
  cases: Array<{
    case_id: string
    case_name?: string
    base_passed: boolean
    target_passed: boolean
    base_score: number
    target_score: number
    score_delta: number
    base_latency_ms: number
    target_latency_ms: number
    status: 'regressed' | 'improved' | 'unchanged'
  }>
}

export interface A2AAgentCard {
  name: string
  description: string
  url: string
  version: string
  protocolVersion: string
  capabilities: Record<string, unknown>
  defaultInputModes: string[]
  defaultOutputModes: string[]
  skills: Array<{ id: string; name: string; description: string; tags?: string[] }>
}

export const getAgentReleaseChannel = (agentId: number) =>
  request.get<unknown, AgentReleaseChannel>(`/api/v1/ai/agent-kernel/agents/${agentId}/channels`)

export const setAgentReleaseChannel = (
  agentId: number,
  data: {
    stable_version_id?: number
    canary_version_id?: number
    canary_weight: number
    draft_version_id?: number
  },
) =>
  request.put<unknown, AgentReleaseChannel>(`/api/v1/ai/agent-kernel/agents/${agentId}/channels`, data)

export const compareAgentVersions = (agentId: number, from: number, to: number) =>
  request.get<unknown, AgentVersionDiff>(`/api/v1/ai/agent-kernel/agents/${agentId}/versions/diff`, {
    params: { from, to },
  })

export const runAgentPlayground = (data: AgentPlaygroundPayload) =>
  request.post<unknown, AgentPlaygroundResult>('/api/v1/ai/agent-kernel/playground', data, {
    timeout: 120000,
  })

export const compareAgentEvalRuns = (baseId: number, targetId: number) =>
  request.get<unknown, AgentEvalRunComparison>('/api/v1/ai/agent-kernel/eval-runs/compare', {
    params: { base_id: baseId, target_id: targetId },
  })

export const getAgentA2ACard = (agentId: number) =>
  request.get<unknown, A2AAgentCard>(`/api/v1/ai/a2a/agents/${agentId}/agent-card.json`)
