import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import {
  Alert,
  Badge,
  Button,
  Card,
  Checkbox,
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
  CheckCircleOutlined,
  CloseCircleOutlined,
  CodeOutlined,
  DatabaseOutlined,
  DeleteOutlined,
  DownOutlined,
  LoadingOutlined,
  PictureOutlined,
  PlusOutlined,
  RightOutlined,
  RobotOutlined,
  SendOutlined,
  StopOutlined,
  ThunderboltOutlined,
  ToolOutlined,
  UserOutlined,
} from '@ant-design/icons'
import { message } from '@/utils/feedback'
import * as AiAPI from '@/api/ai'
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
import { formatDateTime } from '@/utils/format'

interface LocalMessage {
  key: string
  role: 'user' | 'assistant'
  content: string
  model?: string
  citations?: AiKbCitation[]
  toolCalls?: AiChatToolCall[]
  error?: boolean
}

let msgSeq = 0
const nextKey = () => `local-${Date.now()}-${msgSeq++}`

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
  const [status, setStatus] = useState<AiStatus | null>(null)
  const [conversations, setConversations] = useState<AiConversation[]>([])
  const [convLoading, setConvLoading] = useState(false)
  const [activeId, setActiveId] = useState<number | null>(null)
  const [messages, setMessages] = useState<LocalMessage[]>([])
  const [msgLoading, setMsgLoading] = useState(false)
  // 消息按 keyset 分页拉取（后端默认最新 50 条），更早的历史按需往前翻
  const [hasMoreMsgs, setHasMoreMsgs] = useState(false)
  const [nextBeforeId, setNextBeforeId] = useState(0)
  const [loadingEarlier, setLoadingEarlier] = useState(false)
  const prependingRef = useRef(false)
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
  const [previewArtifact, setPreviewArtifact] = useState<AiPreviewArtifact | null>(null)
  const abortRef = useRef<AbortController | null>(null)
  const scrollRef = useRef<HTMLDivElement>(null)
  const activeIdRef = useRef<number | null>(null)
  // A → B → A 也开启新的阅读过程，旧的首屏、历史分页和滚动回调都要失效。
  const historyRevision = useRef(0)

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
  }, [])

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
    // 往前翻历史是向顶部插入，别把视口拽回底部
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

  const switchConversation = async (id: number | null) => {
    const revision = ++historyRevision.current
    if (abortRef.current) stopStreaming()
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
        res.list.map((m) => ({ key: `srv-${m.id}`, role: m.role, content: m.content })),
      )
      setHasMoreMsgs(res.has_more)
      setNextBeforeId(res.next_before_id)
    } catch {
      // 请求层提示错误，当前会话保留切换时的空列表。
    } finally {
      if (revision === historyRevision.current) setMsgLoading(false)
    }
  }

  // 往前加载更早的一页（keyset：把上一页的 next_before_id 传回后端）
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
        ...res.list.map((m) => ({ key: `srv-${m.id}`, role: m.role, content: m.content })),
        ...prev,
      ])
      setHasMoreMsgs(res.has_more)
      setNextBeforeId(res.next_before_id)
      // 保持原先阅读位置：插入内容撑高了多少就往下补多少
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

  const sendMessageText = async (rawText: string, overrideMode?: AiChatMode) => {
    const text = rawText.trim()
    if (!text || abortRef.current || msgLoading) return
    const effectiveMode = overrideMode ?? mode
    const conversationBeforeSend = activeId

    setInput('')
    const assistantKey = nextKey()
    setMessages((prev) => [
      ...prev,
      { key: nextKey(), role: 'user', content: text },
      { key: assistantKey, role: 'assistant', content: '', toolCalls: [] },
    ])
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

    // Coalesce high-frequency SSE token deltas into one React state update per animation frame
    // to eliminate O(N^2) re-render & markdown re-parse jank on long conversations.
    let pendingDelta = ''
    let flushRafId = 0
    const flushPendingDelta = () => {
      if (flushRafId) {
        cancelAnimationFrame(flushRafId)
        flushRafId = 0
      }
      if (!pendingDelta) return
      const chunk = pendingDelta
      pendingDelta = ''
      appendToAssistant((m) => ({ ...m, content: m.content + chunk }))
    }

    try {
      const useTools = effectiveMode !== 'image' && enableTools
      await AiAPI.chatStream(
        {
          message: text,
          mode: effectiveMode,
          use_knowledge_base: effectiveMode !== 'image' && useKb,
          enable_tools: useTools,
          ...(useTools && selectedToolNames.length > 0 ? { tools: selectedToolNames } : {}),
          ...(effectiveMode !== 'image' && useKb && selectedCollectionId ? { collection_id: selectedCollectionId } : {}),
          ...(selectedModelId ? { model_id: selectedModelId } : {}),
          ...(selectedImageModelId ? { image_model_id: selectedImageModelId } : {}),
          ...(effectiveMode === 'image' ? { image_size: imageSize } : {}),
          ...(conversationBeforeSend ? { conversation_id: conversationBeforeSend } : {}),
        },
        (event) => {
          if (abortRef.current !== controller) return
          if (event.type === 'delta') {
            pendingDelta += event.content
            if (!flushRafId) {
              flushRafId = requestAnimationFrame(flushPendingDelta)
            }
          } else if (event.type === 'tool_call' || event.type === 'tool_result') {
            flushPendingDelta()
            upsertToolCall(event.tool_call)
          } else if (event.type === 'done') {
            flushPendingDelta()
            if (event.citations?.length || event.model || event.tool_calls?.length) {
              appendToAssistant((m) => ({
                ...m,
                model: event.model || m.model,
                citations: event.citations && event.citations.length > 0 ? event.citations : m.citations,
                toolCalls: event.tool_calls && event.tool_calls.length > 0 ? event.tool_calls : m.toolCalls,
              }))
            }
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
        },
        controller.signal,
      )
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

  const handleSend = () => {
    void sendMessageText(input)
  }

  const toolLabel = (name: string): string => {
    switch (name) {
      case 'generate_image':
        return t('生成图片')
      case 'kb_search':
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

  const toolsPopoverContent = (
    <div className="ai-tools-popover">
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <Typography.Text strong style={{ fontSize: 13 }}>{t('可用工具列表')}</Typography.Text>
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
      {availableTools.length === 0 ? (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {t('暂无可用工具')}
        </Typography.Text>
      ) : (
        availableTools.map((tool) => {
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
                  <span style={{ fontWeight: 500, fontSize: 12.5 }}>{toolLabel(tool.name)}</span>
                  <Tag color={tool.category === 'image' ? 'purple' : tool.category === 'mcp' ? 'blue' : 'cyan'} style={{ margin: 0, fontSize: 11 }}>
                    {categoryLabel(tool.category)}
                  </Tag>
                </Space>
                <div className="ai-tools-popover-desc">{tool.description}</div>
              </div>
            </label>
          )
        })
      )}
    </div>
  )

  const quickPrompts: Array<{ icon: React.ReactNode; label: string; prompt: string; targetMode: AiChatMode }> = [
    {
      icon: <PictureOutlined />,
      label: t('生成小橘猫图片'),
      prompt: t('帮我生成一只脸颊粉粉、在窗边晒太阳的可爱小橘猫图片'),
      targetMode: 'hybrid',
    },
    {
      icon: <CodeOutlined />,
      label: t('可预览交互网页'),
      prompt: t('用单文件 HTML 写一个高质感玻璃拟态番茄钟，带开始/暂停/重置和环形倒计时，直接可预览'),
      targetMode: 'code',
    },
    {
      icon: <ToolOutlined />,
      label: t('工具检查服务健康'),
      prompt: t('请调用工具帮我检查当前平台各微服务的运行健康状态，并给出简要汇总'),
      targetMode: 'hybrid',
    },
    {
      icon: <ThunderboltOutlined />,
      label: t('精确计算并绘图'),
      prompt: t('请先用计算器工具计算 10 万元按年化 6.5% 复利 10 年后的本息总额，再用 SVG 画一张简洁的增长折线图'),
      targetMode: 'hybrid',
    },
  ]

  const inputPlaceholder =
    status && !status.configured
      ? t('AI 服务未配置，暂不可用')
      : mode === 'image'
        ? t('描述你想生成的画面细节，Enter 立即生图，Shift+Enter 换行')
        : mode === 'code'
          ? t('描述想编写并实时预览的网页/组件/图表，Enter 发送，Shift+Enter 换行')
          : t('输入消息（支持生图预览、代码实时预览与工具调用），Enter 发送，Shift+Enter 换行')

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
            onClick={() => switchConversation(null)}
          >
            {t('新建会话')}
          </Button>
          <Spin spinning={convLoading}>
            <div className="ai-conv-list">
              {conversations.length === 0 && !convLoading ? (
                <GlassEmpty text="暂无历史会话" compact />
              ) : (
                conversations.map((c) => (
                  <div
                    key={c.id}
                    className={`ai-conv-item ${c.id === activeId ? 'ai-conv-item-active' : ''}`}
                    onClick={() => c.id !== activeId && switchConversation(c.id)}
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

        {/* 中央：消息流 + 输入区 */}
        <Card variant="borderless" className="ai-msg-panel" styles={{ body: { padding: 0, height: '100%', display: 'flex', flexDirection: 'column' } }}>
          <div className="ai-msg-scroll" ref={scrollRef}>
            {msgLoading ? (
              <div style={{ display: 'flex', justifyContent: 'center', paddingTop: 80 }}>
                <Spin />
              </div>
            ) : messages.length === 0 ? (
              <div className="ai-msg-welcome">
                <div className="ai-msg-welcome-orb">
                  <GyroOrb size={136} />
                </div>
                <div className="ai-msg-welcome-title">{t('AI 助手')}</div>
                <div className="ai-msg-welcome-sub">
                  {status?.configured
                    ? t('由 {{provider}} · {{model}} 驱动', {
                        provider: status.provider || 'AI',
                        model: status.chat_model || status.image_model || 'default',
                      }) +
                      (status.image_model ? t(' · 生图 {{img}}', { img: status.image_model }) : '') +
                      (availableTools.length > 0 ? t(' · 已就绪 {{n}} 项工具', { n: availableTools.length }) : '') +
                      (status.kb_documents > 0 ? t('，知识库已收录 {{n}} 篇文档', { n: status.kb_documents }) : '')
                    : t('输入问题开始对话，支持生图预览、代码实时预览、工具调用与知识库增强检索')}
                </div>
                {(!status || status.configured) && (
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
                )}
              </div>
            ) : (
              <>
                {hasMoreMsgs && (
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
                          m.content === '' && !hasToolCalls && isLastStreaming ? (
                            <AiThinkingPill label={t('思考中…')} />
                          ) : (
                            <>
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
                                            <Tag style={{ margin: 0, fontSize: 11, fontFamily: 'monospace' }}>{tc.name}</Tag>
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

                                        {/* 若生图工具刚返回图片且正文尚未包含对应链接，立即内联预览 */}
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
                            </>
                          )
                        ) : (
                          <div className="ai-msg-user-text">{m.content}</div>
                        )}
                      </div>
                    </div>
                  )
                })}
              </>
            )}
          </div>

          <div className="ai-input-bar">
            <div className="ai-input-inner">
              <div className="ai-input-tools">
                <Space wrap size={[10, 8]} align="center">
                  <Segmented
                    size="small"
                    value={mode}
                    onChange={(v) => setMode(v as AiChatMode)}
                    options={[
                      { value: 'hybrid', label: t('混合智能'), icon: <ThunderboltOutlined /> },
                      { value: 'image', label: t('直接生图'), icon: <PictureOutlined /> },
                      { value: 'code', label: t('代码预览'), icon: <CodeOutlined /> },
                    ]}
                  />

                  {mode !== 'image' && (
                    <>
                      <Tooltip title={t('开启后，AI 可自动调用生图、知识库、计算器、健康检查与 MCP 工具')}>
                        <span className="ai-kb-switch">
                          <ToolOutlined />
                          <span>{t('工具调用')}</span>
                          <FluidToggle
                            checked={enableTools}
                            onChange={setEnableTools}
                            size="sm"
                            ariaLabel={t('工具调用')}
                          />
                        </span>
                      </Tooltip>

                      {enableTools && availableTools.length > 0 && (
                        <Popover content={toolsPopoverContent} trigger="click" placement="topLeft">
                          <Button size="small" icon={<ToolOutlined />}>
                            <Space size={4}>
                              <span>{t('工具箱')}</span>
                              <Badge
                                count={selectedToolNames.length}
                                size="small"
                                style={{ backgroundColor: '#2563eb' }}
                              />
                            </Space>
                          </Button>
                        </Popover>
                      )}

                      <Tooltip title={t('开启后，回答会先检索知识库文档作为上下文')}>
                        <span className="ai-kb-switch">
                          <DatabaseOutlined />
                          <span>{t('知识库增强')}</span>
                          <FluidToggle
                            checked={useKb}
                            onChange={setUseKb}
                            size="sm"
                            ariaLabel={t('知识库增强')}
                          />
                        </span>
                      </Tooltip>

                      {useKb && collections.length > 0 && (
                        <Select
                          size="small"
                          allowClear
                          placeholder={t('全部知识集')}
                          style={{ minWidth: 136 }}
                          value={selectedCollectionId}
                          onChange={setSelectedCollectionId}
                          options={collections.map((c) => ({ value: c.id, label: c.name }))}
                        />
                      )}
                    </>
                  )}

                  {mode !== 'image' && chatModels.length > 0 && (
                    <Select
                      size="small"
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

                  {(mode === 'image' || imageModels.length > 0) && (
                    <Select
                      size="small"
                      allowClear
                      placeholder={t('自动选择生图模型')}
                      style={{ minWidth: 160 }}
                      value={selectedImageModelId}
                      onChange={setSelectedImageModelId}
                      options={imageModels.map((m) => ({
                        value: m.id,
                        label: `${m.display_name || m.name}`,
                      }))}
                    />
                  )}

                  {mode === 'image' && (
                    <Select
                      size="small"
                      value={imageSize}
                      onChange={setImageSize}
                      style={{ width: 116 }}
                      options={[
                        { value: '1024x1024', label: '1024×1024' },
                        { value: '1792x1024', label: '1792×1024' },
                        { value: '1024x1792', label: '1024×1792' },
                      ]}
                    />
                  )}
                </Space>
              </div>
              <div className="ai-input-row">
                <div className="dinggao-prompt-shell">
                  <SpecularBeamFrame radius={12} speed={0.75} />
                  <Input.TextArea
                    variant="borderless"
                    value={input}
                    onChange={(e) => setInput(e.target.value)}
                    placeholder={inputPlaceholder}
                    autoSize={{ minRows: 1, maxRows: 5 }}
                    disabled={!!status && !status.configured}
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
                    disabled={msgLoading || !input.trim() || (!!status && !status.configured)}
                    onClick={handleSend}
                  >
                    {mode === 'image' ? <PictureOutlined /> : <SendOutlined />}
                    <span>{mode === 'image' ? t('生图') : t('发送')}</span>
                  </GlassButton>
                )}
              </div>
            </div>
          </div>
        </Card>

        {/* 右侧：图片 / SVG / 代码实时预览工作台 */}
        {previewArtifact && (
          <AiPreviewWorkbench
            artifact={previewArtifact}
            onClose={() => setPreviewArtifact(null)}
          />
        )}
      </div>
    </div>
  )
}
