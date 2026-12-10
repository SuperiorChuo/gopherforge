import request from '@/utils/request'

export interface AIGatewayKey {
  id: number
  tenant_id: number
  user_id: number
  name: string
  key_prefix: string
  scopes: string
  allowed_models: string[]
  allowed_agents: number[]
  rpm_limit: number
  tpm_limit: number
  monthly_budget: number
  spent_this_month: number
  spent_month: string
  webhook_url?: string
  expires_at?: string | null
  last_used_at?: string | null
  revoked_at?: string | null
  created_at: string
}

export interface CreateAIGatewayKeyPayload {
  name: string
  scopes?: string
  allowed_models?: string[]
  allowed_agents?: number[]
  rpm_limit?: number
  tpm_limit?: number
  monthly_budget?: number
  webhook_url?: string
  webhook_secret?: string
  expires_at?: string | null
}

export const listAIGatewayKeys = () =>
  request.get<unknown, { list: AIGatewayKey[] }>('/api/v1/ai/api-keys')

export const createAIGatewayKey = (data: CreateAIGatewayKeyPayload) =>
  request.post<unknown, { key: AIGatewayKey; plaintext_key: string }>('/api/v1/ai/api-keys', data)

export const revokeAIGatewayKey = (id: number) =>
  request.post<unknown, void>(`/api/v1/ai/api-keys/${id}/revoke`)

export const deleteAIGatewayKey = (id: number) =>
  request.delete<unknown, void>(`/api/v1/ai/api-keys/${id}`)
