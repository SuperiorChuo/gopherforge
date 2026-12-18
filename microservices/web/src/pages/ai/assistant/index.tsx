import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useSearchParams } from 'react-router-dom'
import {
  Alert,
  Badge,
  Button,
  Card,
  Checkbox,
  Divider,
  Input,
  Popconfirm,
  Popover,
  Segmented,
  Select,
  Space,
  Spin,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import {
  BulbOutlined,
  CheckCircleOutlined,
  CheckOutlined,
  CloseCircleOutlined,
  CloseOutlined,
  CodeOutlined,
  CopyOutlined,
  DatabaseOutlined,
  DeleteOutlined,
  DislikeFilled,
  DislikeOutlined,
  DownOutlined,
  EditOutlined,
  EyeOutlined,
  LikeFilled,
  LikeOutlined,
  LoadingOutlined,
  PaperClipOutlined,
  PictureOutlined,
  PlusOutlined,
  ReloadOutlined,
  RightOutlined,
  RobotOutlined,
  SendOutlined,
  SlidersOutlined,
  StopOutlined,
  ThunderboltOutlined,
  ToolOutlined,
  UserOutlined,
} from '@ant-design/icons'
import { message } from '@/utils/feedback'
import { copyToClipboard } from '@/utils/clipboard'
import * as AiAPI from '@/api/ai'
import {
  approveAgentRun,
  createAgentRun,
  getAgentRun,
  listAgentDefinitions,
  rejectAgentRun,
  watchAgentRunEvents,
  type AgentDefinition,
  type AgentModelDelta,
  type AgentRunStatus,
  type AgentToolApproval,
} from '@/api/ai/agent'
import { getEnabledAIModels, type AIModel } from '@/api/ai/model'
import type {
  AiChatMode,
  AiChatToolCall,
  AiChatToolInfo,
  AiConversation,
  AiKbCitation,
  AiKbCollection,
  AiStatus,
} from '@/types'
import AiMarkdown from '@/components/common/AiMarkdown'
import AiImageCard from '@/components/common/AiImageCard'
import AiPreviewWorkbench from '@/components/common/AiPreviewWorkbench'
import type { AiPreviewArtifact } from '@/components/common/aiPreviewUtils'
import GlassEmpty from '@/components/common/GlassEmpty'
import { GlassButton } from '@/components/liquid-glass'
import { AiThinkingPill, FluidToggle, GyroOrb, SpecularBeamFrame } from '@/components/dinggao'
import { usePermission } from '@/hooks/usePermission'
import { formatDateTime } from '@/utils/format'
import RunDrawer from '@/pages/ai/agents/run-drawer'

interface LocalMessage {
  key: string
  id?: number
  role: 'user' | 'assistant'
  content: string
  reasoning?: string
  feedback?: 'up' | 'down'
  model?: string
  citations?: AiKbCitation[]
  toolCalls?: AiChatToolCall[]
  agentRunId?: number
  agentStatus?: AgentRunStatus
  pendingApproval?: AgentToolApproval
  error?: boolean
}

let msgSeq = 0
const nextKey = () => `local-${Date.now()}-${msgSeq++}`
const newAgentIdemKey = () => `chat-agent-${Date.now()}-${Math.random().toString(36).slice(2, 9)}`

function isHybridModel(m: AIModel): boolean {
  if (!m.capabilities || m.capabilities.length < 2) return false
  return new Set(m.capabilities.map((c) => c.trim().toLowerCase()).filter(Boolean)).size >= 2
}

function formatJsonPreview(raw?: string): string {
  if (!raw) return ''
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

export default function AiAssistantPage() {
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const canListAgents = hasPerm('ai:agent:list')
  const canRunAgents = hasPerm('ai:agent:run')
  const canApproveAgents = hasPerm('ai:agent:approve')
  const [searchParams, setSearchParams] = useSearchParams()

  const [status, setStatus] = useState<AiStatus | null>(null)
  const [conversations, setConversations] = useState<AiConversation[]>([])
  const [convLoading, setConvLoading] = useState(false)
  const [activeId, setActiveId] = useState<number | null>(null)
  const [messages, setMessages] = useState<LocalMessage[]>([])
  const [msgLoading, setMsgLoading] = useState(false)
  const [hasMoreMsgs, setHasMoreMsgs] = useState(false)
  const [nextBeforeId, setNextBeforeId] = useState(0)
  const [loadingEarlier, setLoadingEarlier] = useState(false)
  const prependingRef = useRef(false)

  // Published Agents for direct in-chat switching
  const [readyAgents, setReadyAgents] = useState<AgentDefinition[]>([])
  const [selectedAgentId, setSelectedAgentId] = useState<number | null>(() => {
    const q = Number(searchParams.get('agent_id'))
    return Number.isFinite(q) && q > 0 ? q : null
  })
  const [agentSessionId, setAgentSessionId] = useState<number | null>(null)
  const [traceDrawerRunId, setTraceDrawerRunId] = useState<number | null>(null)
  const [approvingRunId, setApprovingRunId] = useState<number | null>(null)

  const [input, setInput] = useState('')
  const [mode, setMode] = useState<AiChatMode>('hybrid')
  const [useKb, setUseKb] = useState(false)
  const [enableTools, setEnableTools] = useState(true)
  const [availableTools, setAvailableTools] = useState<AiChatToolInfo[]>([])
  const [selectedToolNames, setSelectedToolNames] = useState<string[]>([])
  const [allModels, setAllModels] = useState<AIModel[]>([])
  const [selectedModelId, setSelectedModelId] = useState<number | undefined>(undefined)
  const [selectedImageModelId, setSelectedImageModelId] = useState<number | undefined>(undefined)
  const [imageSize, setImageSize] = useState<string>('1024x1024')
  const [collections, setCollections] = useState<AiKbCollection[]>([])
  const [selectedCollectionId, setSelectedCollectionId] = useState<number | undefined>(undefined)
  const [streaming, setStreaming] = useState(false)
  const [expandedToolIds, setExpandedToolIds] = useState<Record<string, boolean>>({})
  const [expandedReasoningKeys, setExpandedReasoningKeys] = useState<Record<string, boolean>>({})
  const [editingMsgKey, setEditingMsgKey] = useState<string | null>(null)
  const [editingDraft, setEditingDraft] = useState('')
  const [pendingAttachments, setPendingAttachments] = useState<AiAPI.ChatAttachment[]>([])
  const [pendingImages, setPendingImages] = useState<Array<{ name: string; dataUrl: string }>>([])
  const fileInputRef = useRef<HTMLInputElement | null>(null)
  const [previewArtifact, setPreviewArtifact] = useState<AiPreviewArtifact | null>(null)
  const abortRef = useRef<AbortController | null>(null)
  const scrollRef = useRef<HTMLDivElement>(null)
  const activeIdRef = useRef<number | null>(null)
  const historyRevision = useRef(0)

  const selectedAgent = useMemo(
    () => (selectedAgentId ? readyAgents.find((a) => a.id === selectedAgentId) ?? null : null),
    [readyAgents, selectedAgentId],
  )

  const chatModels = useMemo(
    () => allModels.filter((m) => !m.capabilities?.length || m.capabilities.includes('chat')),
    [allModels],
  )
  const imageModels = useMemo(
    () => allModels.filter((m) => m.capabilities?.includes('image')),
    [allModels],
  )

  useEffect(() => {
    AiAPI.getAiStatus().then(setStatus).catch(() => setStatus(null))
    getEnabledAIModels()
      .then((list) => setAllModels(Array.isArray(list) ? list : []))
      .catch(() => setAllModels([]))
    AiAPI.getKbCollections()
      .then((res) => setCollections(Array.isArray(res?.list) ? res.list : []))
      .catch(() => setCollections([]))
    AiAPI.getChatTools()
      .then((res) => {
        const list = Array.isArray(res) ? res : (Array.isArray(res?.list) ? res.list : [])
        setAvailableTools(list)
        setSelectedToolNames(list.filter((item) => item.default_enabled).map((item) => item.name))
      })
      .catch(() => {
        setAvailableTools([])
        setSelectedToolNames([])
      })
    if (canListAgents && canRunAgents) {
      listAgentDefinitions({ page: 1, page_size: 50 }, { silent: true })
        .then((res) => {
          const list = Array.isArray(res?.list) ? res.list : []
          setReadyAgents(list.filter((a) => a.status === 'active' && Boolean(a.latest_version_id)))
        })
        .catch(() => setReadyAgents([]))
    }
  }, [canListAgents, canRunAgents])

  const fetchConversations = useCallback(async () => {
    setConvLoading(true)
    try {
      const res = await AiAPI.getConversations({ page: 1, page_size: 100 })
      setConversations(res.list)
    } catch {
      // 拦截器已提示
    } finally {
      setConvLoading(false)
    }
  }, [])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void fetchConversations()
    })
    return () => {
      active = false
    }
  }, [fetchConversations])

  useEffect(() => () => {
    historyRevision.current++
    abortRef.current?.abort()
    abortRef.current = null
  }, [])

  useEffect(() => {
    if (prependingRef.current) {
      prependingRef.current = false
      return
    }
    const el = scrollRef.current
    if (el) el.scrollTop = el.scrollHeight
  }, [messages])

  const stopStreaming = () => {
    abortRef.current?.abort()
    abortRef.current = null
    setStreaming(false)
  }

  const handleSelectPersona = (nextVal: string) => {
    if (abortRef.current) stopStreaming()
    if (nextVal === 'general') {
      setSelectedAgentId(null)
      setAgentSessionId(null)
      if (searchParams.has('agent_id')) {
        const next = new URLSearchParams(searchParams)
        next.delete('agent_id')
        setSearchParams(next, { replace: true })
      }
      setMessages([])
      activeIdRef.current = null
      setActiveId(null)
      return
    }
    const id = Number(nextVal.replace('agent:', ''))
    if (!Number.isFinite(id) || id <= 0) return
    setSelectedAgentId(id)
    setAgentSessionId(null)
    activeIdRef.current = null
    setActiveId(null)
    setMessages([])
    const next = new URLSearchParams(searchParams)
    next.set('agent_id', String(id))
    setSearchParams(next, { replace: true })
  }

  const switchConversation = async (id: number | null) => {
    const revision = ++historyRevision.current
    if (abortRef.current) stopStreaming()
    if (selectedAgentId !== null) {
      setSelectedAgentId(null)
      setAgentSessionId(null)
    }
    activeIdRef.current = id
    setActiveId(id)
    setHasMoreMsgs(false)
    setNextBeforeId(0)
    setLoadingEarlier(false)
    prependingRef.current = false
    setMessages([])
    setMsgLoading(id !== null)
    if (id === null) return
    try {
      const res = await AiAPI.getConversationMessages(id)
      if (revision !== historyRevision.current) return
      setMessages(
        res.list.map((m) => ({ key: `srv-${m.id}`, id: m.id, role: m.role, content: m.content })),
      )
      setHasMoreMsgs(res.has_more)
      setNextBeforeId(res.next_before_id)
    } catch {
      // 拦截器已提示
    } finally {
      if (revision === historyRevision.current) setMsgLoading(false)
    }
  }

  const loadEarlierMessages = async () => {
    if (activeId === null || !nextBeforeId || loadingEarlier) return
    const revision = historyRevision.current
    setLoadingEarlier(true)
    const el = scrollRef.current
    const heightBefore = el?.scrollHeight ?? 0
    const topBefore = el?.scrollTop ?? 0
    try {
      const res = await AiAPI.getConversationMessages(activeId, { before_id: nextBeforeId })
      if (revision !== historyRevision.current) return
      prependingRef.current = true
      setMessages((prev) => [
        ...res.list.map((m) => ({ key: `srv-${m.id}`, id: m.id, role: m.role, content: m.content })),
        ...prev,
      ])
      setHasMoreMsgs(res.has_more)
      setNextBeforeId(res.next_before_id)
      requestAnimationFrame(() => {
        const node = scrollRef.current
        if (node && revision === historyRevision.current) node.scrollTop = topBefore + (node.scrollHeight - heightBefore)
      })
    } catch {
      // 拦截器已提示
    } finally {
      if (revision === historyRevision.current) setLoadingEarlier(false)
    }
  }

  const handleDeleteConversation = async (id: number) => {
    try {
      await AiAPI.deleteConversation(id)
      message.success(t('会话已删除'))
      if (id === activeIdRef.current) void switchConversation(null)
      fetchConversations()
    } catch {
      // 拦截器已提示
    }
  }

  const handleAttachFiles = async (files: FileList | null) => {
    if (!files || files.length === 0) return
    for (const file of Array.from(files)) {
      if (file.type.startsWith('image/')) {
        if (file.size > 4 * 1024 * 1024) {
          message.warning(t('图片 {{name}} 超过 4MB 限制', { name: file.name }))
          continue
        }
        const dataUrl = await new Promise<string>((resolve, reject) => {
          const reader = new FileReader()
          reader.onload = () => resolve(String(reader.result || ''))
          reader.onerror = () => reject(new Error('read image failed'))
          reader.readAsDataURL(file)
        }).catch(() => '')
        if (dataUrl) {
          setPendingImages((prev) => [...prev.slice(0, 3), { name: file.name, dataUrl }])
        }
      } else {
        if (file.size > 512 * 1024) {
          message.warning(t('文本附件 {{name}} 超过 512KB 限制', { name: file.name }))
          continue
        }
        const content = await file.text().catch(() => '')
        if (content) {
          setPendingAttachments((prev) => [
            ...prev.slice(0, 4),
            { name: file.name, mime_type: file.type || 'text/plain', content: content.slice(0, 12000) },
          ])
        }
      }
    }
    if (fileInputRef.current) fileInputRef.current.value = ''
  }

  // ===== Direct Agent Run Streaming inside AI Assistant =====
  const syncAgentRunIntoMessage = async (assistantKey: string, runId: number) => {
    const details = await getAgentRun(runId)
    const run = details.run
    if (run.session_id) setAgentSessionId(run.session_id)
    const pendingApproval = details.approvals?.find((a) => a.status === 'pending')
    const mappedTools: AiChatToolCall[] = (details.tool_calls ?? []).map((tc) => ({
      id: String(tc.id),
      name: tc.tool_name,
      arguments: typeof tc.arguments === 'string' ? tc.arguments : JSON.stringify(tc.arguments ?? {}),
      status: tc.status === 'failed' ? 'error' : tc.status === 'succeeded' ? 'done' : 'running',
      result: tc.result ? (typeof tc.result === 'string' ? tc.result : JSON.stringify(tc.result)) : undefined,
      error: tc.error_message || undefined,
    }))
    setMessages((prev) =>
      prev.map((m) =>
        m.key === assistantKey
          ? {
              ...m,
              agentRunId: run.id,
              agentStatus: run.status,
              pendingApproval,
              toolCalls: mappedTools.length > 0 ? mappedTools : m.toolCalls,
              content:
                run.output ||
                (run.status === 'failed' ? run.error_message || t('智能体执行失败') : m.content),
              error: run.status === 'failed',
            }
          : m,
      ),
    )
    return run.status
  }

  const streamAgentRunToCompletion = async (assistantKey: string, runId: number) => {
    setStreaming(true)
    const controller = new AbortController()
    abortRef.current = controller
    const appendToAssistant = (updater: (m: LocalMessage) => LocalMessage) => {
      setMessages((prev) => prev.map((m) => (m.key === assistantKey ? updater(m) : m)))
    }
    try {
      await watchAgentRunEvents(runId, undefined, controller.signal, (frame) => {
        if (abortRef.current !== controller) return
        if (frame.event === 'model.delta') {
          const payload = frame.data as AgentModelDelta
          if (payload?.delta) {
            appendToAssistant((m) => ({ ...m, content: m.content + payload.delta }))
          }
        } else if (
          frame.event === 'run.waiting_approval' ||
          frame.event === 'run.succeeded' ||
          frame.event === 'run.failed' ||
          frame.event === 'run.cancelled'
        ) {
          void syncAgentRunIntoMessage(assistantKey, runId)
        }
      })
      if (abortRef.current === controller) {
        await syncAgentRunIntoMessage(assistantKey, runId)
      }
    } catch (err) {
      if (abortRef.current === controller && (err as Error)?.name !== 'AbortError') {
        await syncAgentRunIntoMessage(assistantKey, runId).catch(() => {
          appendToAssistant((m) => ({ ...m, error: true, content: m.content || t('获取智能体响应失败') }))
        })
      }
    } finally {
      if (abortRef.current === controller) {
        abortRef.current = null
        setStreaming(false)
      }
    }
  }

  const sendToSelectedAgent = async (rawText: string) => {
    const text = rawText.trim()
    if (!text || !selectedAgent || abortRef.current || msgLoading) return
    setInput('')
    const assistantKey = nextKey()
    setMessages((prev) => [
      ...prev,
      { key: nextKey(), role: 'user', content: text },
      { key: assistantKey, role: 'assistant', content: '', toolCalls: [], agentStatus: 'queued' },
    ])
    setStreaming(true)
    try {
      const res = await createAgentRun(
        selectedAgent.id,
        text,
        newAgentIdemKey(),
        agentSessionId ? { session_id: agentSessionId } : { create_session: true },
      )
      if (res.run.session_id) setAgentSessionId(res.run.session_id)
      setMessages((prev) =>
        prev.map((m) =>
          m.key === assistantKey ? { ...m, agentRunId: res.run.id, agentStatus: res.run.status } : m,
        ),
      )
      await streamAgentRunToCompletion(assistantKey, res.run.id)
    } catch (err) {
      const msg = (err as Error)?.message || t('发起智能体运行失败')
      setMessages((prev) =>
        prev.map((m) => (m.key === assistantKey ? { ...m, error: true, content: msg } : m)),
      )
      setStreaming(false)
    }
  }

  const handleInlineAgentApproval = async (msg: LocalMessage, approve: boolean) => {
    if (!msg.agentRunId || !msg.pendingApproval) return
    setApprovingRunId(msg.agentRunId)
    try {
      if (approve) {
        await approveAgentRun(msg.agentRunId, { approval_id: msg.pendingApproval.id })
        message.success(t('已批准，智能体继续执行'))
      } else {
        await rejectAgentRun(msg.agentRunId, { approval_id: msg.pendingApproval.id })
        message.info(t('已拒绝本次工具调用'))
      }
      setMessages((prev) =>
        prev.map((m) =>
          m.key === msg.key ? { ...m, pendingApproval: undefined, agentStatus: 'running' } : m,
        ),
      )
      await streamAgentRunToCompletion(msg.key, msg.agentRunId)
    } catch {
      // 拦截器已提示
    } finally {
      setApprovingRunId(null)
    }
  }

  // ===== General Chat Streaming =====
  const runStreamIntoAssistant = async (
    assistantKey: string,
    conversationBeforeSend: number | null,
    starter: (
      onEvent: (event: AiAPI.ChatStreamEvent) => void,
      signal: AbortSignal,
    ) => Promise<void>,
  ) => {
    setStreaming(true)
    const controller = new AbortController()
    abortRef.current = controller

    const appendToAssistant = (updater: (m: LocalMessage) => LocalMessage) => {
      setMessages((prev) => prev.map((m) => (m.key === assistantKey ? updater(m) : m)))
    }

    const upsertToolCall = (tc: AiChatToolCall) => {
      appendToAssistant((m) => {
        const list = m.toolCalls ? [...m.toolCalls] : []
        const idx = list.findIndex((item) => item.id === tc.id)
        if (idx >= 0) {
          list[idx] = { ...list[idx], ...tc }
        } else {
          list.push(tc)
        }
        return { ...m, toolCalls: list }
      })
    }

    let pendingDelta = ''
    let pendingReasoning = ''
    let flushRafId = 0
    const flushPendingDelta = () => {
      if (flushRafId) {
        cancelAnimationFrame(flushRafId)
        flushRafId = 0
      }
      if (!pendingDelta && !pendingReasoning) return
      const chunk = pendingDelta
      const rChunk = pendingReasoning
      pendingDelta = ''
      pendingReasoning = ''
      appendToAssistant((m) => ({
        ...m,
        content: m.content + chunk,
        reasoning: rChunk ? (m.reasoning || '') + rChunk : m.reasoning,
      }))
    }

    try {
      await starter((event) => {
        if (abortRef.current !== controller) return
        if (event.type === 'delta') {
          pendingDelta += event.content
          if (!flushRafId) flushRafId = requestAnimationFrame(flushPendingDelta)
        } else if (event.type === 'reasoning') {
          pendingReasoning += event.content
          if (!flushRafId) flushRafId = requestAnimationFrame(flushPendingDelta)
        } else if (event.type === 'tool_call' || event.type === 'tool_result') {
          flushPendingDelta()
          upsertToolCall(event.tool_call)
        } else if (event.type === 'done') {
          flushPendingDelta()
          appendToAssistant((m) => ({
            ...m,
            id: event.message_id || m.id,
            model: event.model || m.model,
            citations: event.citations && event.citations.length > 0 ? event.citations : m.citations,
            toolCalls: event.tool_calls && event.tool_calls.length > 0 ? event.tool_calls : m.toolCalls,
          }))
          if (!conversationBeforeSend) {
            activeIdRef.current = event.conversation_id
            setActiveId(event.conversation_id)
          }
          fetchConversations()
        } else if (event.type === 'error') {
          flushPendingDelta()
          appendToAssistant((m) => ({
            ...m,
            error: true,
            content: m.content || event.message || t('AI 服务返回错误'),
          }))
          message.error(event.message || t('AI 服务返回错误'))
        }
      }, controller.signal)
      flushPendingDelta()
    } catch (err) {
      flushPendingDelta()
      if (abortRef.current === controller && (err as Error)?.name !== 'AbortError') {
        const msg = (err as Error)?.message || t('发送失败')
        appendToAssistant((m) => ({ ...m, error: true, content: m.content || msg }))
        message.error(msg)
      }
    } finally {
      if (flushRafId) cancelAnimationFrame(flushRafId)
      if (abortRef.current === controller) {
        abortRef.current = null
        setStreaming(false)
      }
    }
  }

  const buildChatBasePayload = (effectiveMode: AiChatMode) => {
    const useTools = effectiveMode !== 'image' && enableTools
    return {
      mode: effectiveMode,
      use_knowledge_base: effectiveMode !== 'image' && useKb,
      enable_tools: useTools,
      ...(useTools && selectedToolNames.length > 0 ? { tools: selectedToolNames } : {}),
      ...(effectiveMode !== 'image' && useKb && selectedCollectionId ? { collection_id: selectedCollectionId } : {}),
      ...(selectedModelId ? { model_id: selectedModelId } : {}),
      ...(selectedImageModelId ? { image_model_id: selectedImageModelId } : {}),
      ...(effectiveMode === 'image' ? { image_size: imageSize } : {}),
    }
  }

  const sendMessageText = async (rawText: string, overrideMode?: AiChatMode) => {
    if (selectedAgent) {
      await sendToSelectedAgent(rawText)
      return
    }
    const text = rawText.trim()
    if (!text || abortRef.current || msgLoading) return
    const effectiveMode = overrideMode ?? mode
    const conversationBeforeSend = activeId
    const attachmentsToSend = [...pendingAttachments]
    const imagesToSend = pendingImages.map((img) => img.dataUrl)

    setInput('')
    setPendingAttachments([])
    setPendingImages([])
    const assistantKey = nextKey()
    setMessages((prev) => [
      ...prev,
      { key: nextKey(), role: 'user', content: text },
      { key: assistantKey, role: 'assistant', content: '', toolCalls: [] },
    ])

    await runStreamIntoAssistant(assistantKey, conversationBeforeSend, (onEvent, signal) =>
      AiAPI.chatStream(
        {
          message: text,
          ...buildChatBasePayload(effectiveMode),
          ...(attachmentsToSend.length > 0 ? { attachments: attachmentsToSend } : {}),
          ...(imagesToSend.length > 0 ? { images: imagesToSend } : {}),
          ...(conversationBeforeSend ? { conversation_id: conversationBeforeSend } : {}),
        },
        onEvent,
        signal,
      ),
    )
  }

  const handleCopyContent = async (content: string) => {
    const ok = await copyToClipboard(content)
    if (ok) message.success(t('已复制到剪贴板'))
    else message.error(t('复制失败，请手动复制'))
  }

  const handleFeedback = async (msg: LocalMessage, rating: 'up' | 'down') => {
    if (!activeId || !msg.id) return
    try {
      await AiAPI.submitMessageFeedback(activeId, msg.id, { rating })
      setMessages((prev) => prev.map((m) => (m.key === msg.key ? { ...m, feedback: rating } : m)))
      message.success(rating === 'up' ? t('感谢你的正向反馈') : t('已记录反馈，将用于持续改进'))
    } catch {
      // 拦截器已提示
    }
  }

  const handleRegenerate = async () => {
    if (!activeId || abortRef.current || streaming) return
    const convId = activeId
    const assistantKey = nextKey()
    setMessages((prev) => {
      const next = [...prev]
      while (next.length > 0 && next[next.length - 1].role === 'assistant') {
        next.pop()
      }
      return [...next, { key: assistantKey, role: 'assistant', content: '', toolCalls: [] }]
    })
    await runStreamIntoAssistant(assistantKey, convId, (onEvent, signal) =>
      AiAPI.regenerateConversationStream(convId, buildChatBasePayload(mode), onEvent, signal),
    )
  }

  const handleCommitEdit = async (msg: LocalMessage, msgIdx: number) => {
    const edited = editingDraft.trim()
    if (!edited || !activeId || !msg.id || abortRef.current || streaming) return
    const convId = activeId
    const targetMsgId = msg.id
    setEditingMsgKey(null)
    setEditingDraft('')
    const assistantKey = nextKey()
    setMessages((prev) => [
      ...prev.slice(0, msgIdx),
      { key: nextKey(), role: 'user', content: edited },
      { key: assistantKey, role: 'assistant', content: '', toolCalls: [] },
    ])
    await runStreamIntoAssistant(assistantKey, convId, (onEvent, signal) =>
      AiAPI.editConversationMessageStream(
        convId,
        targetMsgId,
        { message: edited, ...buildChatBasePayload(mode) },
        onEvent,
        signal,
      ),
    )
  }

  const handleSend = () => {
    void sendMessageText(input)
  }

  const toolLabel = (name: string): string => {
    switch (name) {
      case 'generate_image':
        return t('生成图片')
      case 'kb_search':
      case 'kb_agentic_search':
        return t('检索知识库')
      case 'kb_list_documents':
        return t('列出知识库文档')
      case 'kb_get_document':
        return t('读取知识库文档')
      case 'current_time':
        return t('获取当前时间')
      case 'calculate':
        return t('精确计算')
      case 'ai_usage_summary':
        return t('查询 AI 用量')
      case 'monitor_services_health':
        return t('检查微服务健康')
      default:
        return name
    }
  }

  const categoryLabel = (category: string): string => {
    switch (category) {
      case 'image':
        return t('生图')
      case 'knowledge':
        return t('知识库')
      case 'utility':
        return t('实用')
      case 'system':
        return t('平台')
      case 'mcp':
        return 'MCP'
      default:
        return t('自定义')
    }
  }

  // 收纳所有低频/高阶设置，保持底部输入区极简清爽
  const advancedSettingsPopover = (
    <div style={{ width: 320, maxHeight: 420, overflowY: 'auto' }}>
      <Space orientation="vertical" size={12} style={{ width: '100%' }}>
        <div>
          <Typography.Text strong style={{ fontSize: 12.5, display: 'block', marginBottom: 6 }}>
            {t('对话模式')}
          </Typography.Text>
          <Segmented
            block
            size="small"
            value={mode}
            onChange={(v) => setMode(v as AiChatMode)}
            options={[
              { value: 'hybrid', label: t('自动智能'), icon: <ThunderboltOutlined /> },
              { value: 'image', label: t('专注生图'), icon: <PictureOutlined /> },
              { value: 'code', label: t('专注代码'), icon: <CodeOutlined /> },
            ]}
          />
        </div>

        {(mode === 'image' || imageModels.length > 0) && (
          <div>
            <Typography.Text strong style={{ fontSize: 12.5, display: 'block', marginBottom: 6 }}>
              {t('生图模型与画幅')}
            </Typography.Text>
            <Space size={8} style={{ width: '100%' }}>
              <Select
                size="small"
                allowClear
                placeholder={t('自动选择生图模型')}
                style={{ flex: 1, minWidth: 150 }}
                value={selectedImageModelId}
                onChange={setSelectedImageModelId}
                options={imageModels.map((m) => ({
                  value: m.id,
                  label: m.display_name || m.name,
                }))}
              />
              <Select
                size="small"
                value={imageSize}
                onChange={setImageSize}
                style={{ width: 108 }}
                options={[
                  { value: '1024x1024', label: '1024×1024' },
                  { value: '1792x1024', label: '1792×1024' },
                  { value: '1024x1792', label: '1024×1792' },
                ]}
              />
            </Space>
          </div>
        )}

        {mode !== 'image' && (
          <>
            <Divider style={{ margin: '2px 0' }} />
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <Space size={6}>
                <ToolOutlined />
                <Typography.Text strong style={{ fontSize: 12.5 }}>{t('自动调用工具')}</Typography.Text>
              </Space>
              <FluidToggle
                checked={enableTools}
                onChange={setEnableTools}
                size="sm"
                ariaLabel={t('自动调用工具')}
              />
            </div>

            {enableTools && availableTools.length > 0 && (
              <div>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: 6 }}>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {t('已启用 {{n}} 项工具', { n: selectedToolNames.length })}
                  </Typography.Text>
                  <Space size={6}>
                    <Button
                      type="link"
                      size="small"
                      style={{ padding: 0, height: 'auto' }}
                      onClick={() => setSelectedToolNames(availableTools.map((item) => item.name))}
                    >
                      {t('全选')}
                    </Button>
                    <Button
                      type="link"
                      size="small"
                      style={{ padding: 0, height: 'auto' }}
                      onClick={() => setSelectedToolNames(availableTools.filter((item) => item.default_enabled).map((item) => item.name))}
                    >
                      {t('默认')}
                    </Button>
                  </Space>
                </div>
                <div className="ai-tools-popover" style={{ maxHeight: 190, overflowY: 'auto' }}>
                  {availableTools.map((tool) => {
                    const checked = selectedToolNames.includes(tool.name)
                    return (
                      <label key={tool.name} className="ai-tools-popover-item" style={{ cursor: 'pointer' }}>
                        <Checkbox
                          checked={checked}
                          onChange={(e) => {
                            const nextChecked = e.target.checked
                            setSelectedToolNames((prev) =>
                              nextChecked
                                ? Array.from(new Set([...prev, tool.name]))
                                : prev.filter((n) => n !== tool.name),
                            )
                          }}
                        />
                        <div style={{ flex: 1, minWidth: 0 }}>
                          <Space size={6} wrap>
                            <span style={{ fontWeight: 500, fontSize: 12 }}>{toolLabel(tool.name)}</span>
                            <Tag color={tool.category === 'image' ? 'purple' : tool.category === 'mcp' ? 'blue' : 'cyan'} style={{ margin: 0, fontSize: 10.5 }}>
                              {categoryLabel(tool.category)}
                            </Tag>
                          </Space>
                          <div className="ai-tools-popover-desc">{tool.description}</div>
                        </div>
                      </label>
                    )
                  })}
                </div>
              </div>
            )}
          </>
        )}
      </Space>
    </div>
  )

  const quickPrompts: Array<{ icon: React.ReactNode; label: string; prompt: string; targetMode: AiChatMode }> = [
    {
      icon: <PictureOutlined />,
      label: t('生成一张创意配图'),
      prompt: t('帮我生成一只脸颊粉粉、在窗边晒太阳的可爱小橘猫图片'),
      targetMode: 'hybrid',
    },
    {
      icon: <CodeOutlined />,
      label: t('写一个可预览网页'),
      prompt: t('用单文件 HTML 写一个高质感玻璃拟态番茄钟，带开始/暂停/重置和环形倒计时，直接可预览'),
      targetMode: 'code',
    },
    {
      icon: <ToolOutlined />,
      label: t('巡检平台服务健康'),
      prompt: t('请调用工具帮我检查当前平台各微服务的运行健康状态，并给出简要汇总'),
      targetMode: 'hybrid',
    },
    {
      icon: <ThunderboltOutlined />,
      label: t('数据计算并画图表'),
      prompt: t('请先用计算器工具计算 10 万元按年化 6.5% 复利 10 年后的本息总额，再用 SVG 画一张简洁的增长折线图'),
      targetMode: 'hybrid',
    },
  ]

  const inputPlaceholder =
    status && !status.configured && !selectedAgent
      ? t('AI 服务未配置，暂不可用')
      : selectedAgent
        ? t('给「{{name}}」下达任务或继续追问，Enter 发送…', { name: selectedAgent.name })
        : mode === 'image'
          ? t('描述你想生成的画面，Enter 立即生图…')
          : t('问我任何问题，支持附带图片/文档，Enter 发送，Shift+Enter 换行')

  const personaOptions = useMemo(() => {
    const opts: Array<{ label: string; options: Array<{ value: string; label: React.ReactNode }> }> = [
      {
        label: t('通用对话'),
        options: [
          {
            value: 'general',
            label: (
              <Space size={6}>
                <ThunderboltOutlined style={{ color: '#2563eb' }} />
                <span>{t('通用 AI 助手')}</span>
              </Space>
            ),
          },
        ],
      },
    ]
    if (readyAgents.length > 0) {
      opts.push({
        label: t('我的专属智能体'),
        options: readyAgents.map((a) => ({
          value: `agent:${a.id}`,
          label: (
            <Space size={6}>
              <RobotOutlined style={{ color: '#0ea5e9' }} />
              <span>{a.name}</span>
            </Space>
          ),
        })),
      })
    }
    return opts
  }, [readyAgents, t])

  return (
    <div className="ai-chat-page">
      {status && !status.configured && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          title={t('AI 服务未配置')}
          description={
            <span>
              {t('未检测到可用的模型凭证。管理员可在')}
              <Link to="/system/ai-models"> {t('AI 模型配置')} </Link>
              {t('或')}
              <Link to="/system/setting"> {t('系统设置 → AI 服务')} </Link>
              {t('中配置模型并填写 API Key，保存后即时生效（无需重启）。')}
            </span>
          }
        />
      )}

      <div className="ai-chat-layout">
        {/* 左侧：会话列表 */}
        <Card variant="borderless" className="ai-conv-panel" styles={{ body: { padding: 12, height: '100%', display: 'flex', flexDirection: 'column' } }}>
          <Button
            type="primary"
            icon={<PlusOutlined />}
            block
            style={{ marginBottom: 12 }}
            onClick={() => {
              if (selectedAgent) {
                setAgentSessionId(null)
                setMessages([])
              } else {
                void switchConversation(null)
              }
            }}
          >
            {selectedAgent ? t('开启智能体新会话') : t('新建会话')}
          </Button>
          <Spin spinning={convLoading}>
            <div className="ai-conv-list">
              {conversations.length === 0 && !convLoading ? (
                <GlassEmpty text="暂无历史会话" compact />
              ) : (
                conversations.map((c) => (
                  <div
                    key={c.id}
                    className={`ai-conv-item ${!selectedAgent && c.id === activeId ? 'ai-conv-item-active' : ''}`}
                    onClick={() => (selectedAgent || c.id !== activeId) && switchConversation(c.id)}
                  >
                    <div className="ai-conv-item-main">
                      <div className="ai-conv-item-title">{c.title || t('会话 #{{id}}', { id: c.id })}</div>
                      <div className="ai-conv-item-time">{formatDateTime(c.updated_at || c.created_at)}</div>
                    </div>
                    <Popconfirm
                      title={t('删除该会话?')}
                      onConfirm={() => handleDeleteConversation(c.id)}
                      onPopupClick={(e) => e.stopPropagation()}
                    >
                      <Button
                        type="text"
                        size="small"
                        danger
                        icon={<DeleteOutlined />}
                        className="ai-conv-item-del"
                        onClick={(e) => e.stopPropagation()}
                      />
                    </Popconfirm>
                  </div>
                ))
              )}
            </div>
          </Spin>
        </Card>

        {/* 中央：极简顶栏 + 消息流 + 清爽输入区 */}
        <Card variant="borderless" className="ai-msg-panel" styles={{ body: { padding: 0, height: '100%', display: 'flex', flexDirection: 'column' } }}>
          {/* 顶部轻导航条：切换「通用助手 / 已发布智能体」与模型 */}
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 12,
              padding: '10px 20px',
              borderBottom: '1px solid var(--border-hairline, rgba(148,163,184,0.14))',
              flexWrap: 'wrap',
            }}
          >
            <Space size={8} wrap>
              <Select
                size="small"
                variant="filled"
                style={{ minWidth: 196 }}
                value={selectedAgent ? `agent:${selectedAgent.id}` : 'general'}
                onChange={handleSelectPersona}
                options={personaOptions}
              />
              {selectedAgent && (
                <Tag color="cyan" style={{ margin: 0 }}>
                  {t('专属智能体模式')}
                </Tag>
              )}
            </Space>

            <Space size={8} wrap>
              {!selectedAgent && chatModels.length > 0 && (
                <Select
                  size="small"
                  variant="filled"
                  allowClear
                  placeholder={t('默认对话模型')}
                  style={{ minWidth: 168 }}
                  value={selectedModelId}
                  onChange={setSelectedModelId}
                  options={chatModels.map((m) => ({
                    value: m.id,
                    label: (
                      <Space size={4}>
                        <span>{m.display_name || m.name}</span>
                        {isHybridModel(m) && (
                          <Tag color="processing" style={{ margin: 0, fontSize: 10, lineHeight: '16px' }}>
                            {t('混合')}
                          </Tag>
                        )}
                      </Space>
                    ),
                  }))}
                />
              )}
              {selectedAgent && agentSessionId && (
                <Tag color="purple" style={{ margin: 0 }}>
                  {t('多轮上下文已关联')}
                </Tag>
              )}
              {canListAgents && (
                <Link to="/ai/agents" style={{ fontSize: 12.5 }}>
                  {t('管理智能体')}
                </Link>
              )}
            </Space>
          </div>

          <div className="ai-msg-scroll" ref={scrollRef}>
            {msgLoading ? (
              <div style={{ display: 'flex', justifyContent: 'center', paddingTop: 80 }}>
                <Spin />
              </div>
            ) : messages.length === 0 ? (
              <div className="ai-msg-welcome">
                <div className="ai-msg-welcome-orb">
                  <GyroOrb size={120} />
                </div>
                <div className="ai-msg-welcome-title">
                  {selectedAgent ? selectedAgent.name : t('有什么可以帮你？')}
                </div>
                <div className="ai-msg-welcome-sub">
                  {selectedAgent
                    ? selectedAgent.description || t('已就绪，可直接下达多步任务并保持多轮对话记忆。')
                    : t('支持日常问答、知识库检索、图文与代码实时预览，或点击左上角切换到你的专属智能体。')}
                </div>
                {selectedAgent ? (
                  <div className="ai-quick-prompts">
                    <button
                      type="button"
                      className="ai-quick-chip"
                      onClick={() => void sendMessageText(t('请简短介绍一下你的职责和可以帮我完成哪些任务？'))}
                    >
                      <RobotOutlined />
                      <span>{t('了解这个智能体能做什么')}</span>
                    </button>
                  </div>
                ) : (
                  (!status || status.configured) && (
                    <div className="ai-quick-prompts">
                      {quickPrompts.map((item) => (
                        <button
                          key={item.label}
                          type="button"
                          className="ai-quick-chip"
                          onClick={() => {
                            setMode(item.targetMode)
                            void sendMessageText(item.prompt, item.targetMode)
                          }}
                        >
                          {item.icon}
                          <span>{item.label}</span>
                        </button>
                      ))}
                    </div>
                  )
                )}
              </div>
            ) : (
              <>
                {hasMoreMsgs && !selectedAgent && (
                  <div style={{ display: 'flex', justifyContent: 'center', padding: '8px 0' }}>
                    <Button size="small" loading={loadingEarlier} onClick={loadEarlierMessages}>
                      {t('加载更早消息')}
                    </Button>
                  </div>
                )}
                {messages.map((m, idx) => {
                  const isLastStreaming = streaming && idx === messages.length - 1 && m.role === 'assistant'
                  const hasToolCalls = Boolean(m.toolCalls && m.toolCalls.length > 0)
                  return (
                    <div key={m.key} className={`ai-msg-row ai-msg-row-${m.role}`}>
                      <span className={`ai-msg-avatar ai-msg-avatar-${m.role}`}>
                        {m.role === 'user' ? <UserOutlined /> : <RobotOutlined />}
                      </span>
                      <div className={`ai-msg-bubble ai-msg-bubble-${m.role} ${m.error ? 'ai-msg-bubble-error' : ''}`}>
                        {m.role === 'assistant' ? (
                          m.content === '' && !m.reasoning && !hasToolCalls && !m.pendingApproval && isLastStreaming ? (
                            <AiThinkingPill label={selectedAgent ? t('智能体执行中…') : t('思考中…')} />
                          ) : (
                            <>
                              {m.reasoning && (
                                <div
                                  style={{
                                    marginBottom: 10,
                                    borderRadius: 10,
                                    border: '1px solid var(--border-subtle, rgba(148,163,184,0.22))',
                                    background: 'var(--surface-subtle, rgba(148,163,184,0.08))',
                                    overflow: 'hidden',
                                  }}
                                >
                                  <button
                                    type="button"
                                    style={{
                                      width: '100%',
                                      display: 'flex',
                                      alignItems: 'center',
                                      justifyContent: 'space-between',
                                      padding: '6px 10px',
                                      background: 'transparent',
                                      border: 'none',
                                      cursor: 'pointer',
                                      color: 'inherit',
                                      fontSize: 12,
                                    }}
                                    onClick={() =>
                                      setExpandedReasoningKeys((prev) => ({
                                        ...prev,
                                        [m.key]: !(prev[m.key] ?? isLastStreaming),
                                      }))
                                    }
                                  >
                                    <Space size={6}>
                                      <BulbOutlined style={{ color: '#a855f7' }} />
                                      <Typography.Text strong style={{ fontSize: 12 }}>
                                        {isLastStreaming && !m.content ? t('深度思考中…') : t('深度思考过程')}
                                      </Typography.Text>
                                    </Space>
                                    {(expandedReasoningKeys[m.key] ?? isLastStreaming) ? <DownOutlined /> : <RightOutlined />}
                                  </button>
                                  {(expandedReasoningKeys[m.key] ?? isLastStreaming) && (
                                    <div
                                      style={{
                                        padding: '4px 12px 10px',
                                        fontSize: 12.5,
                                        lineHeight: 1.6,
                                        whiteSpace: 'pre-wrap',
                                        opacity: 0.85,
                                        borderTop: '1px dashed var(--border-subtle, rgba(148,163,184,0.18))',
                                      }}
                                    >
                                      {m.reasoning}
                                    </div>
                                  )}
                                </div>
                              )}

                              {m.pendingApproval && (
                                <Alert
                                  type="warning"
                                  showIcon
                                  style={{ marginBottom: 10 }}
                                  title={t('需要人工确认：即将调用「{{tool}}」', { tool: m.pendingApproval.tool_name })}
                                  description={
                                    <Space orientation="vertical" size={8} style={{ width: '100%', marginTop: 4 }}>
                                      <pre className="ai-tool-trace-pre" style={{ margin: 0 }}>
                                        {formatJsonPreview(
                                          typeof m.pendingApproval.arguments === 'string'
                                            ? m.pendingApproval.arguments
                                            : JSON.stringify(m.pendingApproval.arguments ?? {}),
                                        )}
                                      </pre>
                                      {canApproveAgents && (
                                        <Space>
                                          <Button
                                            size="small"
                                            type="primary"
                                            icon={<CheckOutlined />}
                                            loading={approvingRunId === m.agentRunId}
                                            onClick={() => void handleInlineAgentApproval(m, true)}
                                          >
                                            {t('批准并继续')}
                                          </Button>
                                          <Button
                                            size="small"
                                            danger
                                            icon={<CloseOutlined />}
                                            loading={approvingRunId === m.agentRunId}
                                            onClick={() => void handleInlineAgentApproval(m, false)}
                                          >
                                            {t('拒绝')}
                                          </Button>
                                        </Space>
                                      )}
                                    </Space>
                                  }
                                />
                              )}

                              {hasToolCalls && (
                                <div className="ai-tool-trace-list">
                                  {m.toolCalls!.map((tc) => {
                                    const expanded = !!expandedToolIds[tc.id]
                                    return (
                                      <div key={tc.id} className="ai-tool-trace-card">
                                        <button
                                          type="button"
                                          className="ai-tool-trace-head"
                                          onClick={() =>
                                            setExpandedToolIds((prev) => ({ ...prev, [tc.id]: !prev[tc.id] }))
                                          }
                                        >
                                          <span className="ai-tool-trace-title">
                                            {expanded ? <DownOutlined style={{ fontSize: 11 }} /> : <RightOutlined style={{ fontSize: 11 }} />}
                                            {tc.status === 'running' ? (
                                              <LoadingOutlined style={{ color: '#38bdf8' }} />
                                            ) : tc.status === 'error' ? (
                                              <CloseCircleOutlined style={{ color: '#f87171' }} />
                                            ) : (
                                              <CheckCircleOutlined style={{ color: '#22c55e' }} />
                                            )}
                                            <span>{toolLabel(tc.name)}</span>
                                          </span>
                                          <Space size={6}>
                                            {tc.status === 'running' ? (
                                              <Tag color="processing" style={{ margin: 0 }}>{t('调用中…')}</Tag>
                                            ) : tc.status === 'error' ? (
                                              <Tag color="error" style={{ margin: 0 }}>{t('调用失败')}</Tag>
                                            ) : (
                                              <Tag color="success" style={{ margin: 0 }}>
                                                {tc.duration_ms ? `${tc.duration_ms}ms` : t('已完成')}
                                              </Tag>
                                            )}
                                          </Space>
                                        </button>

                                        {expanded && (
                                          <div className="ai-tool-trace-body">
                                            {tc.arguments && (
                                              <div>
                                                <Typography.Text type="secondary" style={{ fontSize: 11.5 }}>
                                                  {t('输入参数')}
                                                </Typography.Text>
                                                <pre className="ai-tool-trace-pre">{formatJsonPreview(tc.arguments)}</pre>
                                              </div>
                                            )}
                                            {tc.error && (
                                              <div>
                                                <Typography.Text type="danger" style={{ fontSize: 11.5 }}>
                                                  {tc.error}
                                                </Typography.Text>
                                              </div>
                                            )}
                                            {tc.result && (
                                              <div>
                                                <Typography.Text type="secondary" style={{ fontSize: 11.5 }}>
                                                  {t('返回结果')}
                                                </Typography.Text>
                                                <pre className="ai-tool-trace-pre">{formatJsonPreview(tc.result)}</pre>
                                              </div>
                                            )}
                                          </div>
                                        )}

                                        {tc.images && tc.images.length > 0 && tc.images.some((img) => !m.content.includes(img.url)) && (
                                          <div style={{ padding: '0 10px 10px' }}>
                                            {tc.images
                                              .filter((img) => !m.content.includes(img.url))
                                              .map((img, iIdx) => (
                                                <AiImageCard
                                                  key={`${tc.id}-img-${iIdx}`}
                                                  src={img.url}
                                                  alt={img.prompt || t('AI 生成图片')}
                                                  model={img.model}
                                                  onOpenWorkbench={() =>
                                                    setPreviewArtifact({
                                                      id: `${tc.id}-img-${iIdx}`,
                                                      kind: 'image',
                                                      title: img.prompt || t('AI 生成图片'),
                                                      lang: 'image',
                                                      code: img.url,
                                                      imageUrl: img.url,
                                                      alt: img.prompt,
                                                    })
                                                  }
                                                />
                                              ))}
                                          </div>
                                        )}
                                      </div>
                                    )
                                  })}
                                </div>
                              )}

                              {m.content ? (
                                <AiMarkdown
                                  content={m.content}
                                  streaming={isLastStreaming}
                                  onOpenPreview={setPreviewArtifact}
                                />
                              ) : isLastStreaming ? (
                                <AiThinkingPill label={t('整理结果中…')} />
                              ) : null}

                              {m.citations && m.citations.length > 0 && (
                                <div
                                  style={{
                                    marginTop: 10,
                                    paddingTop: 8,
                                    borderTop: '1px solid var(--border-subtle, rgba(148,163,184,0.2))',
                                  }}
                                >
                                  <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 6 }}>
                                    {t('引用知识库来源 ({{n}})', { n: m.citations.length })}
                                  </Typography.Text>
                                  <Space size={[6, 6]} wrap>
                                    {m.citations.map((c, cIdx) => (
                                      <Tooltip
                                        key={`${c.document_id}-${c.chunk_index}-${cIdx}`}
                                        title={c.snippet}
                                      >
                                        <Tag color="blue" style={{ cursor: 'help', marginInlineEnd: 0 }}>
                                          [{cIdx + 1}] {c.title} #{c.chunk_index} ({Math.round(c.score * 100)}%)
                                        </Tag>
                                      </Tooltip>
                                    ))}
                                  </Space>
                                </div>
                              )}

                              {!isLastStreaming && !m.error && (
                                <div style={{ marginTop: 8, display: 'flex', alignItems: 'center', gap: 4, opacity: 0.85 }}>
                                  {m.content && (
                                    <Tooltip title={t('复制回复')}>
                                      <Button
                                        type="text"
                                        size="small"
                                        icon={<CopyOutlined />}
                                        onClick={() => void handleCopyContent(m.content)}
                                      />
                                    </Tooltip>
                                  )}
                                  {!selectedAgent && activeId && m.id && (
                                    <>
                                      <Tooltip title={t('有帮助')}>
                                        <Button
                                          type="text"
                                          size="small"
                                          icon={m.feedback === 'up' ? <LikeFilled style={{ color: '#22c55e' }} /> : <LikeOutlined />}
                                          onClick={() => void handleFeedback(m, 'up')}
                                        />
                                      </Tooltip>
                                      <Tooltip title={t('需改进')}>
                                        <Button
                                          type="text"
                                          size="small"
                                          icon={m.feedback === 'down' ? <DislikeFilled style={{ color: '#f87171' }} /> : <DislikeOutlined />}
                                          onClick={() => void handleFeedback(m, 'down')}
                                        />
                                      </Tooltip>
                                    </>
                                  )}
                                  {!selectedAgent && activeId && idx === messages.length - 1 && (
                                    <Tooltip title={t('重新生成')}>
                                      <Button
                                        type="text"
                                        size="small"
                                        icon={<ReloadOutlined />}
                                        disabled={streaming}
                                        onClick={() => void handleRegenerate()}
                                      >
                                        {t('重新生成')}
                                      </Button>
                                    </Tooltip>
                                  )}
                                  {m.agentRunId && (
                                    <Button
                                      type="text"
                                      size="small"
                                      icon={<EyeOutlined />}
                                      onClick={() => setTraceDrawerRunId(m.agentRunId ?? null)}
                                    >
                                      {t('查看执行过程')}
                                    </Button>
                                  )}
                                </div>
                              )}
                            </>
                          )
                        ) : editingMsgKey === m.key ? (
                          <div style={{ minWidth: 260 }}>
                            <Input.TextArea
                              value={editingDraft}
                              onChange={(e) => setEditingDraft(e.target.value)}
                              autoSize={{ minRows: 2, maxRows: 6 }}
                              style={{ marginBottom: 6 }}
                            />
                            <Space size={6}>
                              <Button
                                type="primary"
                                size="small"
                                disabled={!editingDraft.trim() || streaming}
                                onClick={() => void handleCommitEdit(m, idx)}
                              >
                                {t('保存并重发')}
                              </Button>
                              <Button size="small" onClick={() => setEditingMsgKey(null)}>
                                {t('取消')}
                              </Button>
                            </Space>
                          </div>
                        ) : (
                          <div>
                            <div className="ai-msg-user-text">{m.content}</div>
                            {!selectedAgent && activeId && m.id && !streaming && (
                              <div style={{ marginTop: 4, display: 'flex', justifyContent: 'flex-end' }}>
                                <Tooltip title={t('编辑并重新生成后续回复')}>
                                  <Button
                                    type="text"
                                    size="small"
                                    icon={<EditOutlined />}
                                    style={{ opacity: 0.75, fontSize: 11.5 }}
                                    onClick={() => {
                                      setEditingMsgKey(m.key)
                                      setEditingDraft(m.content)
                                    }}
                                  >
                                    {t('编辑')}
                                  </Button>
                                </Tooltip>
                              </div>
                            )}
                          </div>
                        )}
                      </div>
                    </div>
                  )
                })}
              </>
            )}
          </div>

          {/* 极简底部输入区：仅保留 3 个高频入口，其余高阶项收纳在「更多设置」弹出层 */}
          <div className="ai-input-bar">
            <div className="ai-input-inner">
              {!selectedAgent ? (
                <div className="ai-input-tools">
                  <Space wrap size={[8, 6]} align="center">
                    {mode !== 'image' && (
                      <>
                        <input
                          ref={fileInputRef}
                          type="file"
                          multiple
                          accept="image/png,image/jpeg,image/webp,.txt,.md,.json,.yaml,.yml,.csv,.ts,.tsx,.go,.py,.sql,.log"
                          style={{ display: 'none' }}
                          onChange={(e) => void handleAttachFiles(e.target.files)}
                        />
                        <Tooltip title={t('附加图片或代码/文档片段作为本轮上下文')}>
                          <Button
                            size="small"
                            icon={<PaperClipOutlined />}
                            onClick={() => fileInputRef.current?.click()}
                          >
                            {t('附件')}
                          </Button>
                        </Tooltip>

                        <Tooltip title={t('开启后，回答会先检索知识库文档作为上下文')}>
                          <span className="ai-kb-switch">
                            <DatabaseOutlined />
                            <span>{t('知识库')}</span>
                            <FluidToggle
                              checked={useKb}
                              onChange={setUseKb}
                              size="sm"
                              ariaLabel={t('知识库')}
                            />
                          </span>
                        </Tooltip>

                        {useKb && collections.length > 0 && (
                          <Select
                            size="small"
                            allowClear
                            placeholder={t('全部知识集')}
                            style={{ minWidth: 132 }}
                            value={selectedCollectionId}
                            onChange={setSelectedCollectionId}
                            options={collections.map((c) => ({ value: c.id, label: c.name }))}
                          />
                        )}
                      </>
                    )}

                    <Popover content={advancedSettingsPopover} trigger="click" placement="topLeft">
                      <Button size="small" icon={<SlidersOutlined />}>
                        <Space size={4}>
                          <span>{t('更多设置')}</span>
                          {enableTools && mode !== 'image' && selectedToolNames.length > 0 && (
                            <Badge
                              count={selectedToolNames.length}
                              size="small"
                              style={{ backgroundColor: '#2563eb' }}
                            />
                          )}
                        </Space>
                      </Button>
                    </Popover>

                    {mode !== 'hybrid' && (
                      <Tag
                        color={mode === 'image' ? 'purple' : 'blue'}
                        closable
                        onClose={() => setMode('hybrid')}
                        style={{ margin: 0 }}
                      >
                        {mode === 'image' ? t('专注生图模式') : t('专注代码模式')}
                      </Tag>
                    )}
                  </Space>
                </div>
              ) : (
                <div className="ai-input-tools">
                  <Space size={8} wrap>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {t('当前由「{{name}}」接管回复，自动按配置调用工具与多轮记忆', { name: selectedAgent.name })}
                    </Typography.Text>
                  </Space>
                </div>
              )}

              {(pendingAttachments.length > 0 || pendingImages.length > 0) && (
                <Space size={[6, 6]} wrap style={{ marginBottom: 8 }}>
                  {pendingImages.map((img, iIdx) => (
                    <Tag
                      key={`img-${img.name}-${iIdx}`}
                      color="purple"
                      closable
                      onClose={() => setPendingImages((prev) => prev.filter((_, idx) => idx !== iIdx))}
                    >
                      <PictureOutlined style={{ marginRight: 4 }} />
                      {img.name}
                    </Tag>
                  ))}
                  {pendingAttachments.map((att, aIdx) => (
                    <Tag
                      key={`att-${att.name}-${aIdx}`}
                      color="cyan"
                      closable
                      onClose={() => setPendingAttachments((prev) => prev.filter((_, idx) => idx !== aIdx))}
                    >
                      <PaperClipOutlined style={{ marginRight: 4 }} />
                      {att.name}
                    </Tag>
                  ))}
                </Space>
              )}

              <div className="ai-input-row">
                <div className="dinggao-prompt-shell">
                  <SpecularBeamFrame radius={12} speed={0.75} />
                  <Input.TextArea
                    variant="borderless"
                    value={input}
                    onChange={(e) => setInput(e.target.value)}
                    placeholder={inputPlaceholder}
                    autoSize={{ minRows: 1, maxRows: 5 }}
                    disabled={!selectedAgent && !!status && !status.configured}
                    onPressEnter={(e) => {
                      if (!e.shiftKey) {
                        e.preventDefault()
                        handleSend()
                      }
                    }}
                  />
                </div>
                {streaming ? (
                  <GlassButton
                    size="md"
                    material="tinted"
                    className="shrink-0 bg-red-600 text-white dark:bg-rose-600"
                    onClick={stopStreaming}
                  >
                    <StopOutlined />
                    <span>{t('停止')}</span>
                  </GlassButton>
                ) : (
                  <GlassButton
                    size="md"
                    material="tinted"
                    className="shrink-0 bg-[#2563eb] text-white dark:bg-[#4f46e5]"
                    disabled={msgLoading || !input.trim() || (!selectedAgent && !!status && !status.configured)}
                    onClick={handleSend}
                  >
                    {!selectedAgent && mode === 'image' ? <PictureOutlined /> : <SendOutlined />}
                    <span>{!selectedAgent && mode === 'image' ? t('生图') : t('发送')}</span>
                  </GlassButton>
                )}
              </div>
            </div>
          </div>
        </Card>

        {previewArtifact && (
          <AiPreviewWorkbench
            artifact={previewArtifact}
            onClose={() => setPreviewArtifact(null)}
          />
        )}
      </div>

      <RunDrawer
        runId={traceDrawerRunId}
        open={traceDrawerRunId !== null}
        onClose={() => setTraceDrawerRunId(null)}
        onChanged={() => {
          if (traceDrawerRunId) {
            const target = messages.find((m) => m.agentRunId === traceDrawerRunId)
            if (target) void syncAgentRunIntoMessage(target.key, traceDrawerRunId)
          }
        }}
        onSelectRun={(nextId) => setTraceDrawerRunId(nextId)}
      />
    </div>
  )
}
