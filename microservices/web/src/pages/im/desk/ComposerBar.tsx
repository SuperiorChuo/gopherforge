import { memo, useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Input, List, Popconfirm, Popover, Space, Upload } from 'antd'
import {
  DeleteOutlined,
  PaperClipOutlined,
  PlusOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons'
import GlassEmpty from '@/components/common/GlassEmpty'
import { SpecularBeamFrame } from '@/components/dinggao'
import { message } from '@/utils/feedback'
import {
  createQuickReply,
  deleteQuickReply,
  listQuickReplies,
  type ImQuickReply,
} from '@/api/im'

type ComposerBarProps = {
  disabled: boolean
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
  onSendText,
  onPickFile,
}: ComposerBarProps) {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const [quickReplies, setQuickReplies] = useState<ImQuickReply[]>([])
  const [qrOpen, setQrOpen] = useState(false)
  const [qrTitle, setQrTitle] = useState('')
  const [qrContent, setQrContent] = useState('')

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
              renderItem={(qr) => (
                <List.Item
                  style={{ cursor: 'pointer' }}
                  onClick={() => {
                    setText((prev) => (prev ? `${prev}${qr.content}` : qr.content))
                    setQrOpen(false)
                  }}
                  actions={[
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
              )}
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
      <div className={`dinggao-prompt-shell im-composer-shell${disabled ? ' is-disabled' : ''}`}>
        <SpecularBeamFrame radius={10} speed={0.72} active={!disabled} />
        <Input
          value={text}
          disabled={disabled}
          placeholder={t('输入回复…')}
          onChange={(e) => setText(e.target.value)}
          onPressEnter={() => void handleSend()}
        />
      </div>
      <Button type="primary" disabled={disabled} onClick={() => void handleSend()}>
        {t('发送')}
      </Button>
    </div>
  )
})

export default ComposerBar
