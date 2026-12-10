import { memo, useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Input, List, Popconfirm, Popover, Space, Spin, Tag, Typography, Upload } from 'antd'
import {
  CheckOutlined,
  CloseOutlined,
  DeleteOutlined,
  EditOutlined,
  PaperClipOutlined,
  PlusOutlined,
  RobotOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons'
import GlassEmpty from '@/components/common/GlassEmpty'
import { SpecularBeamFrame } from '@/components/dinggao'
import { message } from '@/utils/feedback'
import {
  createQuickReply,
  deleteQuickReply,
  listQuickReplies,
  suggestAgentReply,
  updateQuickReply,
  type ImQuickReply,
} from '@/api/im'

type ComposerBarProps = {
  disabled: boolean
  conversationPublicId?: string
  onSendText: (text: string) => Promise<void>
  onPickFile: (file: File) => Promise<boolean>
}

/**
 * 独立输入与话术条：
 * 输入草稿 text 与快捷话术表单状态隔离在本组件内，打字不再触发左侧会话列表、
 * 中央消息流或右侧客户 360 面板重渲染。
 */
const ComposerBar = memo(function ComposerBar({
  disabled,
  conversationPublicId,
  onSendText,
  onPickFile,
}: ComposerBarProps) {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const [quickReplies, setQuickReplies] = useState<ImQuickReply[]>([])
  const [qrOpen, setQrOpen] = useState(false)
  const [qrTitle, setQrTitle] = useState('')
  const [qrContent, setQrContent] = useState('')
  const [editingQrId, setEditingQrId] = useState<number | null>(null)
  const [editTitle, setEditTitle] = useState('')
  const [editContent, setEditContent] = useState('')
  const [aiOpen, setAiOpen] = useState(false)
  const [aiLoading, setAiLoading] = useState(false)
  const [aiSuggestions, setAiSuggestions] = useState<string[]>([])
  const [aiSource, setAiSource] = useState('')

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

  async function onAddQuickReply() {
    if (!qrTitle.trim() || !qrContent.trim()) {
      message.warning(t('标题和内容都要填'))
      return
    }
    try {
      await createQuickReply({ title: qrTitle.trim(), content: qrContent.trim() })
      setQrTitle('')
      setQrContent('')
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
      await updateQuickReply(editingQrId, { title: editTitle.trim(), content: editContent.trim() })
      setEditingQrId(null)
      await refreshQuickReplies()
      message.success(t('话术已更新'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('更新失败'))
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

  const slashQuery = text.startsWith('/') ? text.slice(1).trim().toLowerCase() : null
  const slashMatches = useMemo(() => {
    if (slashQuery === null) return []
    if (!slashQuery) return quickReplies.slice(0, 8)
    return quickReplies
      .filter(
        (qr) =>
          qr.title.toLowerCase().includes(slashQuery) ||
          qr.content.toLowerCase().includes(slashQuery),
      )
      .slice(0, 8)
  }, [quickReplies, slashQuery])

  async function handleSend() {
    const body = text.trim()
    if (disabled || !body) return
    setText('')
    await onSendText(body)
  }

  return (
    <div className="im-desk-input">
      <Popover
        open={qrOpen}
        onOpenChange={setQrOpen}
        trigger="click"
        placement="topLeft"
        content={
          <div style={{ width: 340, maxWidth: 'calc(100vw - 48px)' }}>
            <List
              size="small"
              dataSource={quickReplies}
              locale={{ emptyText: <GlassEmpty text="还没有话术，先在下方添加" compact /> }}
              style={{ maxHeight: 260, overflow: 'auto' }}
              renderItem={(qr) =>
                editingQrId === qr.id ? (
                  <List.Item style={{ display: 'block', padding: '8px 4px' }}>
                    <Space direction="vertical" size={6} style={{ width: '100%' }}>
                      <Input
                        size="small"
                        value={editTitle}
                        onChange={(e) => setEditTitle(e.target.value)}
                        placeholder={t('标题')}
                      />
                      <Input.TextArea
                        rows={2}
                        size="small"
                        value={editContent}
                        onChange={(e) => setEditContent(e.target.value)}
                        placeholder={t('话术内容')}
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
                      setText((prev) => (prev ? `${prev}${qr.content}` : qr.content))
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
                      title={qr.title}
                      description={<span style={{ fontSize: 12 }}>{qr.content.slice(0, 60)}</span>}
                    />
                  </List.Item>
                )
              }
            />
            <Space.Compact block style={{ marginTop: 8 }}>
              <Input
                placeholder={t('标题')}
                style={{ width: 96 }}
                value={qrTitle}
                onChange={(e) => setQrTitle(e.target.value)}
              />
              <Input
                placeholder={t('话术内容')}
                value={qrContent}
                onChange={(e) => setQrContent(e.target.value)}
                onPressEnter={() => void onAddQuickReply()}
              />
              <Button icon={<PlusOutlined />} onClick={() => void onAddQuickReply()} />
            </Space.Compact>
          </div>
        }
      >
        <Button
          icon={<ThunderboltOutlined />}
          disabled={disabled}
          title={t('快捷回复（团队话术库）')}
        />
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
          icon={<RobotOutlined />}
          disabled={disabled || !conversationPublicId}
          loading={aiLoading}
          onClick={() => void onFetchAiSuggest()}
          title={t('AI 根据对话上下文生成回复建议')}
        />
      </Popover>
      <Upload
        showUploadList={false}
        beforeUpload={(f) => onPickFile(f as unknown as File)}
        accept=".jpg,.jpeg,.png,.gif,.webp,.pdf,.txt,.zip,.doc,.docx,.xls,.xlsx,.ppt,.pptx,.csv,.mp4,.mp3"
        disabled={disabled}
      >
        <Button
          icon={<PaperClipOutlined />}
          disabled={disabled}
          title={t('发送图片/文件（≤10MB）')}
        />
      </Upload>
      <Popover
        open={!disabled && slashQuery !== null && slashMatches.length > 0}
        placement="topLeft"
        content={
          <div style={{ width: 320 }}>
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
                  onClick={() => setText(qr.content)}
                >
                  <List.Item.Meta
                    title={<span style={{ fontSize: 13 }}>{qr.title}</span>}
                    description={<span style={{ fontSize: 12 }}>{qr.content.slice(0, 60)}</span>}
                  />
                </List.Item>
              )}
            />
          </div>
        }
      >
        <div className={`dinggao-prompt-shell im-composer-shell${disabled ? ' is-disabled' : ''}`}>
          <SpecularBeamFrame radius={10} speed={0.72} active={!disabled} />
          <Input
            value={text}
            disabled={disabled}
            placeholder={t('输入回复…（输入 / 快捷检索话术）')}
            onChange={(e) => setText(e.target.value)}
            onPressEnter={() => void handleSend()}
          />
        </div>
      </Popover>
      <Button type="primary" disabled={disabled} onClick={() => void handleSend()}>
        {t('发送')}
      </Button>
    </div>
  )
})

export default ComposerBar
