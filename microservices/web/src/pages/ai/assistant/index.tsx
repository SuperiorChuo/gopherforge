import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Card, Input, Popconfirm, Spin, Switch, Tooltip } from 'antd'
import {
  DeleteOutlined,
  DatabaseOutlined,
  LoadingOutlined,
  PlusOutlined,
  RobotOutlined,
  SendOutlined,
  StopOutlined,
  UserOutlined,
} from '@ant-design/icons'
import { message } from '@/utils/feedback'
import * as AiAPI from '@/api/ai'
import type { AiConversation, AiStatus } from '@/types'
import AiMarkdown from '@/components/common/AiMarkdown'
import GlassEmpty from '@/components/common/GlassEmpty'
import { formatDateTime } from '@/utils/format'

interface LocalMessage {
  key: string
  role: 'user' | 'assistant'
  content: string
  error?: boolean
}

let msgSeq = 0
const nextKey = () => `local-${Date.now()}-${msgSeq++}`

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
  const [useKb, setUseKb] = useState(false)
  const [streaming, setStreaming] = useState(false)
  const abortRef = useRef<AbortController | null>(null)
  const scrollRef = useRef<HTMLDivElement>(null)
  const activeIdRef = useRef<number | null>(null)
  // A → B → A 也开启新的阅读过程，旧的首屏、历史分页和滚动回调都要失效。
  const historyRevision = useRef(0)

  useEffect(() => {
    AiAPI.getAiStatus().then(setStatus).catch(() => setStatus(null))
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

  const handleSend = async () => {
    const text = input.trim()
    if (!text || abortRef.current || msgLoading) return
    const conversationBeforeSend = activeId

    setInput('')
    const assistantKey = nextKey()
    setMessages((prev) => [
      ...prev,
      { key: nextKey(), role: 'user', content: text },
      { key: assistantKey, role: 'assistant', content: '' },
    ])
    setStreaming(true)

    const controller = new AbortController()
    abortRef.current = controller

    const appendToAssistant = (updater: (m: LocalMessage) => LocalMessage) => {
      setMessages((prev) => prev.map((m) => (m.key === assistantKey ? updater(m) : m)))
    }

    try {
      await AiAPI.chatStream(
        {
          message: text,
          use_knowledge_base: useKb,
          ...(conversationBeforeSend ? { conversation_id: conversationBeforeSend } : {}),
        },
        (event) => {
          if (abortRef.current !== controller) return
          if (event.type === 'delta') {
            appendToAssistant((m) => ({ ...m, content: m.content + event.content }))
          } else if (event.type === 'done') {
            if (!conversationBeforeSend) {
              activeIdRef.current = event.conversation_id
              setActiveId(event.conversation_id)
            }
            fetchConversations()
          } else if (event.type === 'error') {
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
    } catch (err) {
      if (abortRef.current === controller && (err as Error)?.name !== 'AbortError') {
        const msg = (err as Error)?.message || t('发送失败')
        appendToAssistant((m) => ({ ...m, error: true, content: m.content || msg }))
        message.error(msg)
      }
    } finally {
      if (abortRef.current === controller) {
        abortRef.current = null
        setStreaming(false)
      }
    }
  }

  return (
    <div className="ai-chat-page">
      {status && !status.configured && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          message={t('AI 服务未配置')}
          description={
            <span>
              {t('未检测到可用的模型凭证。管理员可在')}
              <a href="/system/setting"> {t('系统设置 → AI 服务')} </a>
              {t('中填写 API Key，保存后即时生效（无需重启）。')}
            </span>
          }
        />
      )}

      <div className="ai-chat-layout">
        {/* 左侧：会话列表 */}
        <Card className="ai-conv-panel" styles={{ body: { padding: 12, height: '100%', display: 'flex', flexDirection: 'column' } }}>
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

        {/* 右侧：消息流 + 输入区 */}
        <Card className="ai-msg-panel" styles={{ body: { padding: 0, height: '100%', display: 'flex', flexDirection: 'column' } }}>
          <div className="ai-msg-scroll" ref={scrollRef}>
            {msgLoading ? (
              <div style={{ display: 'flex', justifyContent: 'center', paddingTop: 80 }}>
                <Spin />
              </div>
            ) : messages.length === 0 ? (
              <div className="ai-msg-welcome">
                <div className="ai-msg-welcome-icon"><RobotOutlined /></div>
                <div className="ai-msg-welcome-title">{t('AI 助手')}</div>
                <div className="ai-msg-welcome-sub">
                  {status?.configured
                    ? t('由 {{provider}} · {{model}} 驱动', { provider: status.provider, model: status.chat_model }) + (status.kb_documents > 0 ? t('，知识库已收录 {{n}} 篇文档', { n: status.kb_documents }) : '')
                    : t('输入问题开始对话，支持知识库增强检索')}
                </div>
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
                {messages.map((m) => (
                  <div key={m.key} className={`ai-msg-row ai-msg-row-${m.role}`}>
                    <span className={`ai-msg-avatar ai-msg-avatar-${m.role}`}>
                      {m.role === 'user' ? <UserOutlined /> : <RobotOutlined />}
                    </span>
                    <div className={`ai-msg-bubble ai-msg-bubble-${m.role} ${m.error ? 'ai-msg-bubble-error' : ''}`}>
                      {m.role === 'assistant' ? (
                        m.content === '' && streaming ? (
                          <span className="ai-msg-typing"><LoadingOutlined /> {t('思考中…')}</span>
                        ) : (
                          <AiMarkdown content={m.content} />
                        )
                      ) : (
                        <div className="ai-msg-user-text">{m.content}</div>
                      )}
                    </div>
                  </div>
                ))}
              </>
            )}
          </div>

          <div className="ai-input-bar">
            <div className="ai-input-tools">
              <Tooltip title={t('开启后，回答会先检索知识库文档作为上下文')}>
                <span className="ai-kb-switch">
                  <DatabaseOutlined />
                  <span>{t('知识库增强')}</span>
                  <Switch size="small" checked={useKb} onChange={setUseKb} />
                </span>
              </Tooltip>
            </div>
            <div className="ai-input-row">
              <Input.TextArea
                value={input}
                onChange={(e) => setInput(e.target.value)}
                placeholder={status && !status.configured ? t('AI 服务未配置，暂不可用') : t('输入消息，Enter 发送，Shift+Enter 换行')}
                autoSize={{ minRows: 1, maxRows: 5 }}
                disabled={!!status && !status.configured}
                onPressEnter={(e) => {
                  if (!e.shiftKey) {
                    e.preventDefault()
                    handleSend()
                  }
                }}
              />
              {streaming ? (
                <Button danger icon={<StopOutlined />} onClick={stopStreaming}>
                  {t('停止')}
                </Button>
              ) : (
                <Button
                  type="primary"
                  icon={<SendOutlined />}
                  disabled={msgLoading || !input.trim() || (!!status && !status.configured)}
                  onClick={handleSend}
                >
                  {t('发送')}
                </Button>
              )}
            </div>
          </div>
        </Card>
      </div>
    </div>
  )
}
