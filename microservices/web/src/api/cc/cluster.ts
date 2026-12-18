import request from '@/utils/request'

// ---- Phase 3：媒体集群（Kamailio SBC + rtpengine + 无状态 FreeSWITCH 节点）与多租户 SIP 域配额 ----

export type CcFsNodeStatus = 'active' | 'draining' | 'offline' | string

export interface CcFsNode {
  id: number
  name: string
  esl_host: string
  esl_port: number
  sip_uri: string
  weight: number
  status: CcFsNodeStatus
  active_calls: number
  max_calls: number
  region: string
  last_heartbeat_at?: string | null
  created_at: string
  updated_at: string
}

export interface CcFsNodeSavePayload {
  name: string
  esl_host: string
  esl_port?: number
  sip_uri?: string
  weight?: number
  status?: string
  max_calls?: number
  region?: string
}

export interface CcClusterTopology {
  sbc_enabled: boolean
  sbc_host: string
  sbc_wss_url: string
  rtpengine_enabled: boolean
  rtpengine_host: string
  total_nodes: number
  active_nodes: number
  draining_nodes: number
  offline_nodes: number
  total_active_calls: number
  total_max_calls: number
  utilization_pct: number
  dispatcher_preview: string
  nodes: CcFsNode[]
}

export type CcSipRtpProfile = 'rtpengine' | 'direct' | 'coturn' | string

export interface CcSipDomain {
  id: number
  tenant_id: number
  domain: string
  display_name: string
  max_concurrent_calls: number
  max_registrations: number
  sbc_wss_url: string
  rtp_profile: CcSipRtpProfile
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface CcSipDomainSavePayload {
  domain: string
  display_name?: string
  max_concurrent_calls: number
  max_registrations: number
  sbc_wss_url?: string
  rtp_profile?: string
  enabled: boolean
}

// ---- 媒体集群拓扑与节点管理（平台管理员） ----

export function getClusterTopology(options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/cluster/topology', options) as Promise<{
    topology: CcClusterTopology
  }>
}

export function listClusterNodes(options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/cluster/nodes', options) as Promise<{
    items: CcFsNode[]
  }>
}

export function createClusterNode(data: CcFsNodeSavePayload) {
  return request.post('/api/v1/cc/cluster/nodes', data) as Promise<{
    node: CcFsNode
  }>
}

export function updateClusterNode(id: number, data: Partial<CcFsNodeSavePayload>) {
  return request.put(`/api/v1/cc/cluster/nodes/${id}`, data) as Promise<{
    node: CcFsNode
  }>
}

export function deleteClusterNode(id: number) {
  return request.delete(`/api/v1/cc/cluster/nodes/${id}`) as Promise<{
    deleted: boolean
  }>
}

export function drainClusterNode(id: number, drain = true) {
  return request.post(`/api/v1/cc/cluster/nodes/${id}/drain`, { drain }) as Promise<{
    node: CcFsNode
  }>
}

// ---- 多租户 SIP 域与并发配额 ----

export function getTenantSipDomain(options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/sip-domain', options) as Promise<{
    domain: CcSipDomain | null
    active_calls: number
  }>
}

export function upsertTenantSipDomain(data: CcSipDomainSavePayload) {
  return request.put('/api/v1/cc/sip-domain', data) as Promise<{
    domain: CcSipDomain
  }>
}

export function listAllSipDomains(options?: { silent?: boolean }) {
  return request.get('/api/v1/cc/cluster/sip-domains', options) as Promise<{
    items: CcSipDomain[]
  }>
}
