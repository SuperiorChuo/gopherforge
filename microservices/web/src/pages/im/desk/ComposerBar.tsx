import { memo, useCallback, useEffect, useMemo, useRef, useState, type ClipboardEvent, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Button,
  Input,
  List,
  Popconfirm,
  Popover,
  Radio,
  Select,
  Space,
  Spin,
  Tag,
  Tooltip,
  Typography,
  Upload,
} from 'antd'
import {
  CheckOutlined,
  CloseOutlined,
  CreditCardOutlined,
  DeleteOutlined,
  EditOutlined,
  EyeInvisibleOutlined,
  PaperClipOutlined,
  PlusOutlined,
  RobotOutlined,
  SendOutlined,
  ThunderboltOutlined,
  TranslationOutlined,
} from '@ant-design/icons'
import GlassEmpty from '@/components/common/GlassEmpty'
import { SpecularBeamFrame } from '@/components/dinggao'
import { message } from '@/utils/feedback'
import { getKbDocuments } from '@/api/ai'
import type { AiKbDocument } from '@/types'
import {
  createQuickReply,
  deleteQuickReply,
  listQuickReplies,
  suggestAgentReply,
  translateImText,
  updateQuickReply,
  type ImPresence,
  type ImQuickReply,
  type ImRichCardPayload,
} from '@/api/im'

type ComposerBarProps = {
  disabled: boolean
  conversationPublicId?: string
  visitorName?: string
  agentName?: string
  siteName?: string
  toggleInternalSeq?: number
  replyTo?: { seq: number; preview: string } | null
  onClearReply?: () => void
  onlineAgents?: ImPresence[]
  myUserId?: number
  onSendText: (
    text: string,
    opts?: { visibility?: 'public' | 'internal'; replyToSeq?: number; mentionAgentIds?: number[] },
  ) => Promise<void>
  onSendCard?: (card: ImRichCardPayload) => Promise<void>
  onPickFile: (file: File) => Promise<boolean>
  onTypingChange?: (typing: boolean) => void
}

function interpolateQuickReply(
  raw: string,
  vars: { visitorName?: string; agentName?: string; siteName?: string },
  t: (key: string) => string,
): string {
  return raw
    .replace(/\{\{\s*visitor_name\s*\}\}/gi, vars.visitorName || t('您好'))
    .replace(/\{\{\s*agent_name\s*\}\}/gi, vars.agentName || t('客服专员'))
    .replace(/\{\{\s*site_name\s*\}\}/gi, vars.siteName || t('在线客服'))
}

/**
 * 独立输入与话术条：
 * - 多行 TextArea（Enter 发送，Shift+Enter 换行，兼容中文输入法组词）
 * - Ctrl+V 直接粘贴截图上传发送
 * - 内部备注（Whisper，仅坐席可见）模式切换
 * - 富文本卡片（知识库文章卡片 / 链接卡片）一键发送
 * - 快捷话术支持分类筛选、团队/个人作用域及 {{visitor_name}}/{{agent_name}} 变量替换
 */
const ComposerBar = memo(function ComposerBar({
  disabled,
  conversationPublicId,
  visitorName,
  agentName,
  siteName,
  toggleInternalSeq,
  replyTo,
  onClearReply,
  onlineAgents,
  myUserId,
  onSendText,
  onSendCard,
  onPickFile,
  onTypingChange,
}: ComposerBarProps) {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const [internalMode, setInternalMode] = useState(false)
  const [mentionIds, setMentionIds] = useState<number[]>([])
  const [translateOpen, setTranslateOpen] = useState(false)
  const [translating, setTranslating] = useState(false)
  const [targetLang, setTargetLang] = useState('en')
  const prevToggleSeqRef = useRef(toggleInternalSeq || 0)

  useEffect(() => {
    if (toggleInternalSeq && toggleInternalSeq !== prevToggleSeqRef.current) {
      prevToggleSeqRef.current = toggleInternalSeq
      setInternalMode((v) => !v)
    }
  }, [toggleInternalSeq])
  const [composing, setComposing] = useState(false)
  const [quickReplies, setQuickReplies] = useState<ImQuickReply[]>([])
  const [qrOpen, setQrOpen] = useState(false)
  const [qrScopeFilter, setQrScopeFilter] = useState<'all' | 'team' | 'personal'>('all')
  const [qrCategoryFilter, setQrCategoryFilter] = useState<string>('all')
  const [qrTitle, setQrTitle] = useState('')
  const [qrContent, setQrContent] = useState('')
  const [qrCategory, setQrCategory] = useState('')
  const [qrScope, setQrScope] = useState<'team' | 'personal'>('team')
  const [editingQrId, setEditingQrId] = useState<number | null>(null)
  const [editTitle, setEditTitle] = useState('')
  const [editContent, setEditContent] = useState('')
  const [editCategory, setEditCategory] = useState('')
  const [editScope, setEditScope] = useState<'team' | 'personal'>('team')
  const [aiOpen, setAiOpen] = useState(false)
  const [aiLoading, setAiLoading] = useState(false)
  const [aiSuggestions, setAiSuggestions] = useState<string[]>([])
  const [aiSource, setAiSource] = useState('')
  const [cardOpen, setCardOpen] = useState(false)
  const [cardTitle, setCardTitle] = useState('')
  const [cardDesc, setCardDesc] = useState('')
  const [cardUrl, setCardUrl] = useState('')
  const [cardBadge, setCardBadge] = useState('')
  const [kbDocs, setKbDocs] = useState<AiKbDocument[]>([])
  const [kbLoading, setKbLoading] = useState(false)
  const typingTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const typingActiveRef = useRef(false)

  const refreshQuickReplies = useCallback(async () => {
    try {
      const data = await listQuickReplies()
      setQuickReplies(data.list || [])
    } catch {
      /* 面板打开时再提示 */
    }
  }, [])

  useEffect(() => {
    let active = true
    listQuickReplies()
      .then((data) => {
        if (active) setQuickReplies(data.list || [])
      })
      .catch(() => {
        /* ignore */
      })
    return () => {
      active = false
    }
  }, [])

  useEffect(() => {
    return () => {
      if (typingTimerRef.current !== null) clearTimeout(typingTimerRef.current)
    }
  }, [])

  const notifyTyping = useCallback(
    (isTyping: boolean) => {
      if (!onTypingChange || internalMode) return
      if (isTyping) {
        if (!typingActiveRef.current) {
          typingActiveRef.current = true
          onTypingChange(true)
        }
        if (typingTimerRef.current !== null) clearTimeout(typingTimerRef.current)
        typingTimerRef.current = setTimeout(() => {
          typingTimerRef.current = null
          if (typingActiveRef.current) {
            typingActiveRef.current = false
            onTypingChange(false)
          }
        }, 2500)
      } else {
        if (typingTimerRef.current !== null) {
          clearTimeout(typingTimerRef.current)
          typingTimerRef.current = null
        }
        if (typingActiveRef.current) {
          typingActiveRef.current = false
          onTypingChange(false)
        }
      }
    },
    [internalMode, onTypingChange],
  )

  const categories = useMemo(() => {
    const set = new Set<string>()
    for (const qr of quickReplies) {
      if (qr.category?.trim()) set.add(qr.category.trim())
    }
    return Array.from(set)
  }, [quickReplies])

  const filteredQuickReplies = useMemo(() => {
    return quickReplies.filter((qr) => {
      const sc = qr.scope === 'personal' ? 'personal' : 'team'
      if (qrScopeFilter !== 'all' && sc !== qrScopeFilter) return false
      if (qrCategoryFilter !== 'all' && (qr.category?.trim() || '') !== qrCategoryFilter) return false
      return true
    })
  }, [quickReplies, qrScopeFilter, qrCategoryFilter])

  async function onAddQuickReply() {
    if (!qrTitle.trim() || !qrContent.trim()) {
      message.warning(t('标题和内容都要填'))
      return
    }
    try {
      await createQuickReply({
        title: qrTitle.trim(),
        content: qrContent.trim(),
        category: qrCategory.trim() || undefined,
        scope: qrScope,
      })
      setQrTitle('')
      setQrContent('')
      setQrCategory('')
      await refreshQuickReplies()
      message.success(t('话术已保存'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('保存失败'))
    }
  }

  async function onDeleteQuickReply(id: number) {
    try {
      await deleteQuickReply(id)
      await refreshQuickReplies()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('删除失败'))
    }
  }

  async function onSaveEditQuickReply() {
    if (!editingQrId) return
    if (!editTitle.trim() || !editContent.trim()) {
      message.warning(t('标题和内容都要填'))
      return
    }
    try {
      await updateQuickReply(editingQrId, {
        title: editTitle.trim(),
        content: editContent.trim(),
        category: editCategory.trim(),
        scope: editScope,
      })
      setEditingQrId(null)
      await refreshQuickReplies()
      message.success(t('话术已更新'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('更新失败'))
    }
  }

  async function onTranslateDraft() {
    const src = text.trim()
    if (!src) {
      message.warning(t('请先输入待翻译的草稿'))
      return
    }
    setTranslating(true)
    try {
      const res = await translateImText(src, targetLang)
      setText(res.translated)
      setTranslateOpen(false)
      message.success(t('已翻译并填入输入框'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('翻译失败'))
    } finally {
      setTranslating(false)
    }
  }

  async function onFetchAiSuggest() {
    if (!conversationPublicId) return
    setAiOpen(true)
    setAiLoading(true)
    try {
      const res = await suggestAgentReply(conversationPublicId)
      setAiSuggestions(res.suggestions || [])
      setAiSource(res.source || '')
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('获取 AI 建议失败'))
    } finally {
      setAiLoading(false)
    }
  }

  async function onOpenCardPopover(next: boolean) {
    setCardOpen(next)
    if (next && kbDocs.length === 0) {
      setKbLoading(true)
      try {
        const res = await getKbDocuments({ page: 1, page_size: 12 })
        setKbDocs(res?.list || [])
      } catch {
        /* ignore */
      } finally {
        setKbLoading(false)
      }
    }
  }

  async function onSubmitCard() {
    if (!onSendCard) return
    const title = cardTitle.trim()
    if (!title) {
      message.warning(t('请填写卡片标题'))
      return
    }
    const url = cardUrl.trim()
    if (url && !/^(\/(?!\/)|https?:)/i.test(url)) {
      message.warning(t('链接仅支持 http(s):// 或站内 / 路径'))
      return
    }
    await onSendCard({
      title,
      description: cardDesc.trim() || undefined,
      url: url || undefined,
      badge: cardBadge.trim() || undefined,
    })
    setCardTitle('')
    setCardDesc('')
    setCardUrl('')
    setCardBadge('')
    setCardOpen(false)
  }

  const slashQuery = text.startsWith('/') ? text.slice(1).trim().toLowerCase() : null
  const slashMatches = useMemo(() => {
    if (slashQuery === null) return []
    if (!slashQuery) return quickReplies.slice(0, 8)
    return quickReplies
      .filter(
        (qr) =>
          qr.title.toLowerCase().includes(slashQuery) ||
          qr.content.toLowerCase().includes(slashQuery) ||
          (qr.category || '').toLowerCase().includes(slashQuery),
      )
      .slice(0, 8)
  }, [quickReplies, slashQuery])

  const applyQuickReplyText = (content: string, replaceAll = false) => {
    const resolved = interpolateQuickReply(content, { visitorName, agentName, siteName }, t)
    setText((prev) => (replaceAll || !prev ? resolved : `${prev}${resolved}`))
  }

  async function handleSend() {
    const body = text.trim()
    if (disabled || !body) return
    const curReplySeq = replyTo?.seq
    const curMentions = mentionIds.length > 0 ? [...mentionIds] : undefined
    setText('')
    setMentionIds([])
    onClearReply?.()
    notifyTyping(false)
    await onSendText(body, {
      visibility: internalMode ? 'internal' : 'public',
      replyToSeq: curReplySeq,
      mentionAgentIds: curMentions,
    })
  }

  function handleKeyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key === 'Enter' && !e.shiftKey && !composing) {
      e.preventDefault()
      void handleSend()
    }
  }

  function handlePaste(e: ClipboardEvent<HTMLTextAreaElement>) {
    if (disabled) return
    const items = e.clipboardData?.items
    if (!items) return
    for (let i = 0; i < items.length; i++) {
      const item = items[i]
      if (item && item.type.startsWith('image/')) {
        const file = item.getAsFile()
        if (file) {
          e.preventDefault()
          const ext = file.type.split('/')[1]?.replace('jpeg', 'jpg') || 'png'
          const namedFile =
            file.name && file.name !== 'image.png'
              ? file
              : new File([file], `screenshot-${Date.now()}.${ext}`, { type: file.type })
          message.info(t('正在上传粘贴的截图…'))
          void onPickFile(namedFile)
          return
        }
      }
    }
  }

  return (
    <div className={`im-desk-composer-wrap${internalMode ? ' is-internal' : ''}`}>
      <div className="im-desk-composer-toolbar">
        <Space size={6} wrap>
          <Popover
            open={qrOpen}
            onOpenChange={setQrOpen}
            trigger="click"
            placement="topLeft"
            content={
              <div style={{ width: 390, maxWidth: 'calc(100vw - 48px)' }}>
                <Space size={6} wrap style={{ marginBottom: 8 }}>
                  <Radio.Group
                    size="small"
                    optionType="button"
                    value={qrScopeFilter}
                    onChange={(e) => setQrScopeFilter(e.target.value)}
                    options={[
                      { value: 'all', label: t('全部') },
                      { value: 'team', label: t('团队') },
                      { value: 'personal', label: t('个人') },
                    ]}
                  />
                  {categories.length > 0 ? (
                    <Select
                      size="small"
                      style={{ minWidth: 110 }}
                      value={qrCategoryFilter}
                      onChange={setQrCategoryFilter}
                      options={[
                        { value: 'all', label: t('全部分类') },
                        ...categories.map((c) => ({ value: c, label: c })),
                      ]}
                    />
                  ) : null}
                </Space>
                <List
                  size="small"
                  dataSource={filteredQuickReplies}
                  locale={{ emptyText: <GlassEmpty text="还没有话术，先在下方添加" compact /> }}
                  style={{ maxHeight: 240, overflow: 'auto' }}
                  renderItem={(qr) =>
                    editingQrId === qr.id ? (
                      <List.Item style={{ display: 'block', padding: '8px 4px' }}>
                        <Space orientation="vertical" size={6} style={{ width: '100%' }}>
                          <Space size={6} style={{ width: '100%' }}>
                            <Input
                              size="small"
                              value={editTitle}
                              onChange={(e) => setEditTitle(e.target.value)}
                              placeholder={t('标题')}
                            />
                            <Input
                              size="small"
                              style={{ width: 96 }}
                              value={editCategory}
                              onChange={(e) => setEditCategory(e.target.value)}
                              placeholder={t('分类')}
                            />
                            <Select
                              size="small"
                              style={{ width: 78 }}
                              value={editScope}
                              onChange={(v) => setEditScope(v)}
                              options={[
                                { value: 'team', label: t('团队') },
                                { value: 'personal', label: t('个人') },
                              ]}
                            />
                          </Space>
                          <Input.TextArea
                            rows={2}
                            size="small"
                            value={editContent}
                            onChange={(e) => setEditContent(e.target.value)}
                            placeholder={t('话术内容，支持 {{visitor_name}} / {{agent_name}}')}
                          />
                          <Space size={6}>
                            <Button size="small" type="primary" icon={<CheckOutlined />} onClick={() => void onSaveEditQuickReply()}>
                              {t('保存')}
                            </Button>
                            <Button size="small" icon={<CloseOutlined />} onClick={() => setEditingQrId(null)}>
                              {t('取消')}
                            </Button>
                          </Space>
                        </Space>
                      </List.Item>
                    ) : (
                      <List.Item
                        style={{ cursor: 'pointer' }}
                        onClick={() => {
                          applyQuickReplyText(qr.content)
                          setQrOpen(false)
                        }}
                        actions={[
                          <Button
                            key="edit"
                            type="text"
                            size="small"
                            icon={<EditOutlined />}
                            onClick={(e) => {
                              e.stopPropagation()
                              setEditingQrId(qr.id)
                              setEditTitle(qr.title)
                              setEditContent(qr.content)
                              setEditCategory(qr.category || '')
                              setEditScope(qr.scope === 'personal' ? 'personal' : 'team')
                            }}
                          />,
                          <Popconfirm
                            key="del"
                            title={t('删除这条话术？')}
                            onConfirm={(e) => {
                              e?.stopPropagation()
                              void onDeleteQuickReply(qr.id)
                            }}
                            onCancel={(e) => e?.stopPropagation()}
                          >
                            <Button
                              type="text"
                              size="small"
                              danger
                              icon={<DeleteOutlined />}
                              onClick={(e) => e.stopPropagation()}
                            />
                          </Popconfirm>,
                        ]}
                      >
                        <List.Item.Meta
                          title={
                            <Space size={4} wrap>
                              <span>{qr.title}</span>
                              {qr.category ? <Tag variant="filled" style={{ fontSize: 11 }}>{qr.category}</Tag> : null}
                              <Tag variant="filled" color={qr.scope === 'personal' ? 'purple' : 'blue'} style={{ fontSize: 11 }}>
                                {qr.scope === 'personal' ? t('个人') : t('团队')}
                              </Tag>
                            </Space>
                          }
                          description={<span style={{ fontSize: 12 }}>{qr.content.slice(0, 60)}</span>}
                        />
                      </List.Item>
                    )
                  }
                />
                <Space orientation="vertical" size={6} style={{ width: '100%', marginTop: 8 }}>
                  <Space size={6} style={{ width: '100%' }}>
                    <Input
                      size="small"
                      placeholder={t('标题')}
                      style={{ width: 110 }}
                      value={qrTitle}
                      onChange={(e) => setQrTitle(e.target.value)}
                    />
                    <Input
                      size="small"
                      placeholder={t('分类（可选）')}
                      style={{ width: 110 }}
                      value={qrCategory}
                      onChange={(e) => setQrCategory(e.target.value)}
                    />
                    <Select
                      size="small"
                      style={{ width: 82 }}
                      value={qrScope}
                      onChange={(v) => setQrScope(v)}
                      options={[
                        { value: 'team', label: t('团队') },
                        { value: 'personal', label: t('个人') },
                      ]}
                    />
                  </Space>
                  <Space.Compact block>
                    <Input
                      size="small"
                      placeholder={t('话术内容（支持 {{visitor_name}} / {{agent_name}}）')}
                      value={qrContent}
                      onChange={(e) => setQrContent(e.target.value)}
                      onPressEnter={() => void onAddQuickReply()}
                    />
                    <Button size="small" icon={<PlusOutlined />} onClick={() => void onAddQuickReply()} />
                  </Space.Compact>
                </Space>
              </div>
            }
          >
            <Button
              size="small"
              icon={<ThunderboltOutlined />}
              disabled={disabled}
              title={t('快捷回复（团队/个人话术库）')}
            >
              {t('话术')}
            </Button>
          </Popover>

          <Popover
            open={aiOpen}
            onOpenChange={setAiOpen}
            trigger="click"
            placement="topLeft"
            title={
              <Space size={6}>
                <span>{t('AI 辅助回复建议')}</span>
                {aiSource ? <Tag variant="filled">{aiSource}</Tag> : null}
              </Space>
            }
            content={
              <div style={{ width: 360, maxWidth: 'calc(100vw - 48px)' }}>
                {aiLoading ? (
                  <div style={{ textAlign: 'center', padding: 16 }}>
                    <Spin size="small" />
                  </div>
                ) : aiSuggestions.length === 0 ? (
                  <GlassEmpty text="暂无建议，请点击按钮重新生成" compact />
                ) : (
                  <List
                    size="small"
                    dataSource={aiSuggestions}
                    renderItem={(item) => (
                      <List.Item
                        style={{ cursor: 'pointer', padding: '8px 6px' }}
                        onClick={() => {
                          setText(item)
                          setAiOpen(false)
                        }}
                      >
                        <Typography.Text style={{ fontSize: 13 }}>{item}</Typography.Text>
                      </List.Item>
                    )}
                  />
                )}
              </div>
            }
          >
            <Button
              size="small"
              icon={<RobotOutlined />}
              disabled={disabled || !conversationPublicId}
              loading={aiLoading}
              onClick={() => void onFetchAiSuggest()}
              title={t('AI 根据对话上下文生成回复建议')}
            >
              {t('AI 建议')}
            </Button>
          </Popover>

          <Upload
            showUploadList={false}
            beforeUpload={(f) => onPickFile(f as unknown as File)}
            accept=".jpg,.jpeg,.png,.gif,.webp,.pdf,.txt,.zip,.doc,.docx,.xls,.xlsx,.ppt,.pptx,.csv,.mp4,.mp3"
            disabled={disabled || internalMode}
          >
            <Button
              size="small"
              icon={<PaperClipOutlined />}
              disabled={disabled || internalMode}
              title={t('发送图片/文件（≤10MB，也可 Ctrl+V 粘贴截图）')}
            >
              {t('附件')}
            </Button>
          </Upload>

          {onSendCard ? (
            <Popover
              open={cardOpen}
              onOpenChange={(open) => void onOpenCardPopover(open)}
              trigger="click"
              placement="topLeft"
              title={t('发送富文本卡片')}
              content={
                <div style={{ width: 360, maxWidth: 'calc(100vw - 48px)' }}>
                  <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                    <div>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {t('快速选择知识库文档填入')}
                      </Typography.Text>
                      <Select
                        size="small"
                        allowClear
                        loading={kbLoading}
                        style={{ width: '100%', marginTop: 4 }}
                        placeholder={t('从 AI 知识库挑选一篇文档作为卡片…')}
                        onChange={(docId) => {
                          const doc = kbDocs.find((d) => d.id === docId)
                          if (!doc) return
                          setCardTitle(doc.title)
                          setCardDesc((doc.content || '').slice(0, 140))
                          setCardBadge(t('帮助文档'))
                        }}
                        options={kbDocs.map((d) => ({ value: d.id, label: d.title }))}
                      />
                    </div>
                    <Input
                      size="small"
                      value={cardBadge}
                      onChange={(e) => setCardBadge(e.target.value)}
                      placeholder={t('角标（可选，如：操作指引 / 公告）')}
                      maxLength={24}
                    />
                    <Input
                      size="small"
                      value={cardTitle}
                      onChange={(e) => setCardTitle(e.target.value)}
                      placeholder={t('卡片标题（必填）')}
                      maxLength={100}
                    />
                    <Input.TextArea
                      rows={2}
                      size="small"
                      value={cardDesc}
                      onChange={(e) => setCardDesc(e.target.value)}
                      placeholder={t('卡片简介（可选）')}
                      maxLength={240}
                    />
                    <Input
                      size="small"
                      value={cardUrl}
                      onChange={(e) => setCardUrl(e.target.value)}
                      placeholder={t('跳转链接（可选，如 https://...）')}
                    />
                    <Button type="primary" size="small" block onClick={() => void onSubmitCard()}>
                      {t('发送卡片')}
                    </Button>
                  </Space>
                </div>
              }
            >
              <Button
                size="small"
                icon={<CreditCardOutlined />}
                disabled={disabled || internalMode}
                title={t('发送知识库文章或链接卡片')}
              >
                {t('卡片')}
              </Button>
            </Popover>
          ) : null}

          <Popover
            open={translateOpen}
            onOpenChange={setTranslateOpen}
            trigger="click"
            placement="topLeft"
            title={t('AI 翻译当前草稿')}
            content={
              <Space orientation="vertical" size={8} style={{ width: 220 }}>
                <Select
                  size="small"
                  style={{ width: '100%' }}
                  value={targetLang}
                  onChange={setTargetLang}
                  options={[
                    { value: 'en', label: 'English (EN)' },
                    { value: 'ja', label: '日本語 (JA)' },
                    { value: 'ko', label: '한국어 (KO)' },
                    { value: 'es', label: 'Español (ES)' },
                    { value: 'fr', label: 'Français (FR)' },
                    { value: 'de', label: 'Deutsch (DE)' },
                    { value: 'zh', label: t('简体中文 (ZH)') },
                  ]}
                />
                <Button
                  size="small"
                  type="primary"
                  block
                  loading={translating}
                  disabled={!text.trim()}
                  onClick={() => void onTranslateDraft()}
                >
                  {t('翻译并替换草稿')}
                </Button>
              </Space>
            }
          >
            <Button
              size="small"
              icon={<TranslationOutlined />}
              disabled={disabled || internalMode}
              loading={translating}
              title={t('将输入框内容翻译为外语/中文')}
            >
              {t('翻译')}
            </Button>
          </Popover>

          <Tooltip title={t('开启后发送的内容仅团队坐席可见，访客不可见（快捷键 Alt+N）')}>
            <Button
              size="small"
              type={internalMode ? 'primary' : 'default'}
              icon={<EyeInvisibleOutlined />}
              disabled={disabled}
              className={internalMode ? 'im-whisper-btn-active' : undefined}
              onClick={() => setInternalMode((v) => !v)}
            >
              {t('内部备注')}
            </Button>
          </Tooltip>
          {onlineAgents && onlineAgents.length > 0 ? (
            <Select
              mode="multiple"
              size="small"
              maxTagCount="responsive"
              disabled={disabled}
              style={{ minWidth: 130, maxWidth: 220 }}
              placeholder={t('@提及坐席')}
              value={mentionIds}
              onChange={setMentionIds}
              options={onlineAgents
                .filter((a) => !myUserId || a.agent_user_id !== myUserId)
                .map((a) => ({
                  value: a.agent_user_id,
                  label: `@${a.display_name || `#${a.agent_user_id}`}`,
                }))}
            />
          ) : null}
        </Space>
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
          {internalMode
            ? t('内部备注模式 · 仅坐席可见')
            : t('Enter 发送 · Shift+Enter 换行 · Ctrl+V 粘贴截图')}
        </Typography.Text>
      </div>

      {replyTo ? (
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            gap: 8,
            padding: '4px 10px',
            marginBottom: 6,
            borderRadius: 6,
            background: 'rgba(79, 70, 229, 0.08)',
            fontSize: 12,
          }}
        >
          <span>
            {t('回复')} #{replyTo.seq}：{replyTo.preview.slice(0, 64)}
          </span>
          <Button
            type="text"
            size="small"
            icon={<CloseOutlined />}
            onClick={() => onClearReply?.()}
          />
        </div>
      ) : null}

      <div className="im-desk-input">
        <Popover
          open={!disabled && slashQuery !== null && slashMatches.length > 0}
          placement="topLeft"
          content={
            <div style={{ width: 340 }}>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {t('快捷话术匹配（点击填入）')}
              </Typography.Text>
              <List
                size="small"
                dataSource={slashMatches}
                style={{ maxHeight: 220, overflow: 'auto', marginTop: 4 }}
                renderItem={(qr) => (
                  <List.Item
                    style={{ cursor: 'pointer', padding: '6px 4px' }}
                    onClick={() => applyQuickReplyText(qr.content, true)}
                  >
                    <List.Item.Meta
                      title={
                        <Space size={4}>
                          <span style={{ fontSize: 13 }}>{qr.title}</span>
                          {qr.category ? <Tag style={{ fontSize: 11 }}>{qr.category}</Tag> : null}
                        </Space>
                      }
                      description={<span style={{ fontSize: 12 }}>{qr.content.slice(0, 60)}</span>}
                    />
                  </List.Item>
                )}
              />
            </div>
          }
        >
          <div className={`dinggao-prompt-shell im-composer-shell${disabled ? ' is-disabled' : ''}${internalMode ? ' is-internal' : ''}`}>
            <SpecularBeamFrame radius={10} speed={0.72} active={!disabled} />
            <Input.TextArea
              value={text}
              disabled={disabled}
              autoSize={{ minRows: 2, maxRows: 5 }}
              placeholder={
                internalMode
                  ? t('输入仅坐席可见的内部协作备注（不会发给访客）…')
                  : t('输入回复…（输入 / 检索话术，Ctrl+V 可粘贴截图）')
              }
              onChange={(e) => {
                const v = e.target.value
                setText(v)
                notifyTyping(v.trim().length > 0)
              }}
              onKeyDown={handleKeyDown}
              onPaste={handlePaste}
              onCompositionStart={() => setComposing(true)}
              onCompositionEnd={() => setComposing(false)}
            />
          </div>
        </Popover>
        <Button
          type="primary"
          icon={<SendOutlined />}
          disabled={disabled || !text.trim()}
          className={internalMode ? 'im-whisper-btn-active' : undefined}
          onClick={() => void handleSend()}
        >
          {internalMode ? t('记备注') : t('发送')}
        </Button>
      </div>
    </div>
  )
})

export default ComposerBar
