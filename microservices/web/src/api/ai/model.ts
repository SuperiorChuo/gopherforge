import request from '@/utils/request'

// AI 模型接口类型定义
export interface AIModel {
  id: number
  name: string
  display_name: string
  provider: string
  api_key?: string
  base_url?: string
  model_config?: Record<string, unknown>
  capabilities: string[]
  status: number
  cost_per_1k_input: number
  cost_per_1k_output: number
  cost_per_image?: number
  daily_limit?: number
  description?: string
  sort: number
  created_at: string
  updated_at: string
}

export interface AIModelListParams {
  page?: number
  page_size?: number
  provider?: string
  status?: number
}

export interface AIModelListResponse {
  list: AIModel[]
  total: number
}

// 查询模型列表
export const getAIModelList = (params: AIModelListParams) =>
  request.get<unknown, AIModelListResponse>('/api/v1/ai/models', { params })

// 查询启用的模型
export const getEnabledAIModels = () =>
  request.get<unknown, AIModel[]>('/api/v1/ai/models/enabled')

// 查询模型详情
export const getAIModel = (id: number) =>
  request.get<unknown, AIModel>(`/api/v1/ai/models/${id}`)

// 创建模型
export const createAIModel = (data: Partial<AIModel>) =>
  request.post<unknown, AIModel>('/api/v1/ai/models', data)

// 更新模型
export const updateAIModel = (id: number, data: Partial<AIModel>) =>
  request.put<unknown, AIModel>(`/api/v1/ai/models/${id}`, data)

// 删除模型
export const deleteAIModel = (id: number) =>
  request.delete<unknown, void>(`/api/v1/ai/models/${id}`)

export interface AIModelTestResult {
  ok: boolean
  model_id: number
  model: string
  provider: string
  capability: string
  latency_ms: number
  reply_preview?: string
  vector_dim?: number
  error?: string
}

// 实时连通性探针
export const testAIModel = (id: number, prompt?: string) =>
  request.post<unknown, AIModelTestResult>(`/api/v1/ai/models/${id}/test`, prompt ? { prompt } : {})

// 上游模型发现（GET /v1/models 等）
export interface DiscoverAIModelsRequest {
  provider?: string
  base_url?: string
  api_key?: string
  api_version?: string
  model_id?: number
}

export interface DiscoveredAIModel {
  id: string
  display_name: string
  owned_by?: string
  capabilities: string[]
  is_hybrid: boolean
  already_configured: boolean
  configured_id?: number
  configured_status?: number
  configured_capabilities?: string[]
}

export interface DiscoverAIModelsResponse {
  provider: string
  base_url: string
  total: number
  models: DiscoveredAIModel[]
}

export const discoverAIModels = (data: DiscoverAIModelsRequest) =>
  request.post<unknown, DiscoverAIModelsResponse>('/api/v1/ai/models/discover', data, {
    timeout: 25000,
  })

// 批量导入上游发现的模型（支持混合能力与混合启停状态）
export interface BatchImportAIModelItem {
  name: string
  display_name?: string
  capabilities?: string[]
  status?: number
  sort?: number
  cost_per_1k_input?: number
  cost_per_1k_output?: number
  cost_per_image?: number
  description?: string
  model_config?: Record<string, unknown>
}

export interface BatchImportAIModelsRequest {
  provider?: string
  base_url?: string
  api_key?: string
  source_model_id?: number
  update_existing?: boolean
  models: BatchImportAIModelItem[]
}

export interface BatchImportAIModelsResult {
  created: number
  updated: number
  skipped: number
  errors?: string[]
}

export const batchImportAIModels = (data: BatchImportAIModelsRequest) =>
  request.post<unknown, BatchImportAIModelsResult>('/api/v1/ai/models/batch', data)
