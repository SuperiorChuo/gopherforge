import request from '@/utils/request'
import { ssePost } from '@/utils/sse'
import type {
  PageRequest,
  PageResponse,
  AiStatus,
  AiChatMode,
  AiChatToolCall,
  AiChatToolInfo,
  AiConversation,
  AiChatMessage,
  AiKbCollection,
  AiKbDocument,
  AiKbDocumentChunk,
  AiKbCitation,
  AiKbSearchMode,
  AiKbSearchResponse,
  AiKbDebugRetrievalResponse,
  AiKbSyncResult,
} from '@/types'

// ===== 状态 =====

export const getAiStatus = () =>
  request.get<unknown, AiStatus>('/api/v1/ai/status', { silent: true })

// ===== 对话（SSE 流走 fetch，见 @/utils/sse）=====

export interface ChatAttachment {
  name: string
  mime_type?: string
  content: string
}

export interface ChatRequest {
  conversation_id?: number
  message: string
  images?: string[]
  attachments?: ChatAttachment[]
  use_knowledge_base?: boolean
  collection_id?: number
  model_id?: number
  model?: string
  mode?: AiChatMode
  enable_tools?: boolean
  tools?: string[]
  image_model_id?: number
  image_size?: string
  reasoning_effort?: 'low' | 'medium' | 'high' | string
}

export type ChatStreamEvent =
  | { type: 'delta'; content: string }
  | { type: 'reasoning'; content: string }
  | { type: 'tool_call'; tool_call: AiChatToolCall }
  | { type: 'tool_result'; tool_call: AiChatToolCall }
  | {
      type: 'done'
      conversation_id: number
      message_id: number
      model?: string
      citations?: AiKbCitation[]
      tool_calls?: AiChatToolCall[]
    }
  | { type: 'error'; message: string }

export const chatStream = (
  data: ChatRequest,
  onEvent: (event: ChatStreamEvent) => void,
  signal?: AbortSignal,
) =>
  ssePost<ChatStreamEvent>({ url: '/api/v1/ai/chat', body: data, signal, onEvent })

export const submitMessageFeedback = (
  conversationId: number,
  messageId: number,
  data: { rating: 'up' | 'down'; comment?: string },
) =>
  request.post<unknown, { id: number; rating: 'up' | 'down'; comment?: string }>(
    `/api/v1/ai/conversations/${conversationId}/messages/${messageId}/feedback`,
    data,
  )

export const regenerateConversationStream = (
  conversationId: number,
  data: Omit<ChatRequest, 'message' | 'conversation_id'>,
  onEvent: (event: ChatStreamEvent) => void,
  signal?: AbortSignal,
) =>
  ssePost<ChatStreamEvent>({
    url: `/api/v1/ai/conversations/${conversationId}/regenerate`,
    body: data,
    signal,
    onEvent,
  })

export const editConversationMessageStream = (
  conversationId: number,
  messageId: number,
  data: Omit<ChatRequest, 'conversation_id'>,
  onEvent: (event: ChatStreamEvent) => void,
  signal?: AbortSignal,
) =>
  ssePost<ChatStreamEvent>({
    url: `/api/v1/ai/conversations/${conversationId}/messages/${messageId}/edit`,
    body: data,
    signal,
    onEvent,
  })

export const getChatTools = () =>
  request.get<unknown, { list: AiChatToolInfo[] }>('/api/v1/ai/chat/tools', { silent: true })

export const generateAiImage = (data: {
  prompt: string
  size?: string
  model_id?: number
  model?: string
}) =>
  request.post<unknown, { urls: string[]; b64?: string[]; model?: string }>('/api/v1/ai/image', data, {
    timeout: 120000,
  })

export const getConversations = (params: PageRequest) =>
  request.get<unknown, PageResponse<AiConversation>>('/api/v1/ai/conversations', { params })

// 消息按 keyset 分页返回（后端默认 50 条 / 上限 200）：不带 before_id 取最新一页，
// 再把上一页返回的 next_before_id 传回来即可继续往前翻。
export interface ConversationMessagesResult {
  list: AiChatMessage[]
  has_more: boolean
  next_before_id: number
}

export const getConversationMessages = (
  id: number,
  params?: { limit?: number; before_id?: number },
) =>
  request.get<unknown, ConversationMessagesResult>(
    `/api/v1/ai/conversations/${id}/messages`,
    { params },
  )

export const deleteConversation = (id: number) =>
  request.delete<unknown, void>(`/api/v1/ai/conversations/${id}`)

// ===== 知识库数据集 (Collections) =====

export const getKbCollections = () =>
  request.get<unknown, { list: AiKbCollection[] }>('/api/v1/ai/kb/collections')

export const createKbCollection = (data: {
  name: string
  description?: string
  chunk_size?: number
  chunk_overlap?: number
  rerank_enabled?: boolean
}) => request.post<unknown, AiKbCollection>('/api/v1/ai/kb/collections', data)

export const updateKbCollection = (
  id: number,
  data: {
    name: string
    description?: string
    chunk_size?: number
    chunk_overlap?: number
    rerank_enabled?: boolean
  },
) => request.put<unknown, AiKbCollection>(`/api/v1/ai/kb/collections/${id}`, data)

export const deleteKbCollection = (id: number) =>
  request.delete<unknown, void>(`/api/v1/ai/kb/collections/${id}`)

// ===== 知识库文档 =====

export interface CreateKbDocumentPayload {
  title: string
  content: string
  collection_id?: number
  tags?: string[]
  chunk_size?: number
  chunk_overlap?: number
}

export interface KbDocumentListParams extends PageRequest {
  collection_id?: number | string
  status?: string
  source_type?: string
  keyword?: string
}

export const createKbDocument = (data: CreateKbDocumentPayload) =>
  request.post<unknown, { id: number; chunk_count: number }>('/api/v1/ai/kb/documents', data, {
    timeout: 120000,
  })

export const uploadKbDocumentFile = (formData: FormData) =>
  request.post<unknown, { id: number; title?: string; chunk_count: number }>(
    '/api/v1/ai/kb/documents/upload',
    formData,
    {
      headers: { 'Content-Type': 'multipart/form-data' },
      timeout: 120000,
    },
  )

export const importKbDocumentUrl = (data: {
  url: string
  title?: string
  collection_id?: number
  tags?: string[]
  chunk_size?: number
  chunk_overlap?: number
  sync_interval_minutes?: number
}) =>
  request.post<unknown, { id: number; title?: string; chunk_count: number }>(
    '/api/v1/ai/kb/documents/import-url',
    data,
    { timeout: 120000 },
  )

export const syncKbDocumentUrl = (
  id: number,
  data?: { force?: boolean; sync_interval_minutes?: number },
) =>
  request.post<unknown, AiKbSyncResult>(
    `/api/v1/ai/kb/documents/${id}/sync`,
    data ?? {},
    { timeout: 120000 },
  )

export const reindexKbDocument = (
  id: number,
  data?: { chunk_size?: number; chunk_overlap?: number; collection_id?: number },
) =>
  request.post<unknown, { id: number; chunk_count: number }>(
    `/api/v1/ai/kb/documents/${id}/reindex`,
    data ?? {},
    { timeout: 120000 },
  )

export const getKbDocuments = (
  params: KbDocumentListParams,
  config?: { silent?: boolean; signal?: AbortSignal },
) =>
  request.get<unknown, PageResponse<AiKbDocument>>('/api/v1/ai/kb/documents', { params, ...config })

export const deleteKbDocument = (id: number) =>
  request.delete<unknown, void>(`/api/v1/ai/kb/documents/${id}`)

export const getKbDocument = (id: number) =>
  request.get<unknown, AiKbDocument>(`/api/v1/ai/kb/documents/${id}`)

export const updateKbDocument = (id: number, data: CreateKbDocumentPayload) =>
  request.put<unknown, { id: number; chunk_count: number }>(`/api/v1/ai/kb/documents/${id}`, data, {
    timeout: 120000,
  })

export const getKbDocumentChunks = (id: number) =>
  request.get<unknown, AiKbDocumentChunk[]>(`/api/v1/ai/kb/documents/${id}/chunks`)

export const searchKb = (data: {
  query: string
  top_k?: number
  mode?: AiKbSearchMode
  collection_id?: number
  use_reranker?: boolean
}) => request.post<unknown, AiKbSearchResponse>('/api/v1/ai/kb/search', data)

export const debugKbRetrieval = (data: {
  query: string
  top_k?: number
  collection_id?: number
  use_reranker?: boolean
}) => request.post<unknown, AiKbDebugRetrievalResponse>('/api/v1/ai/kb/debug-retrieval', data)

// ===== 日志洞察 / 文案生成 =====

// AI 生成耗时明显长于普通接口，单独放宽超时
const AI_GEN_TIMEOUT = 120000

export const getLogsInsight = (data: { days?: number }) =>
  request.post<unknown, { report: string }>('/api/v1/ai/logs/insight', data, {
    timeout: AI_GEN_TIMEOUT,
  })

export const compose = (data: {
  kind: 'notice' | 'kb_faq' | 'wechat_article' | 'social_post' | string
  prompt: string
  draft?: string
  model_id?: number
}) =>
  request.post<unknown, { content: string; model?: string }>('/api/v1/ai/compose', data, {
    timeout: AI_GEN_TIMEOUT,
  })
