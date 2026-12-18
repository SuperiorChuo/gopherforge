import { memo, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Input, Popconfirm, Space, Tag, Typography } from 'antd'
import { EditOutlined, LockOutlined, RollbackOutlined, TranslationOutlined } from '@ant-design/icons'
import GlassEmpty from '@/components/common/GlassEmpty'
import { translateImText, type ImConversation, type ImMessage } from '@/api/im'
import { message } from '@/utils/feedback'
import {
  collectContactsFromMessages,
  contactKey,
  extractContacts,
  messagePlainText,
  normalizeContactValue,
  type ContactHit,
} from '@/utils/imContact'
import { parseQAReport, renderContent, type SavedContacts } from './helpers'

const { Text } = Typography

const QUICK_EMOJIS = ['👍', '❤️', '😂', '🙏']

function parseReactionMap(raw: unknown): Record<string, string[]> {
  if (!raw) return {}
  if (typeof raw === 'object' && !Array.isArray(raw)) {
    return raw as Record<string, string[]>
  }
  if (typeof raw === 'string') {
    try {
      const parsed: unknown = JSON.parse(raw)
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        return parsed as Record<string, string[]>
      }
    } catch {
      /* ignore */
    }
  }
  return {}
}

type MessageStreamProps = {
  active: ImConversation | null
  messages: ImMessage[]
  myUserId?: number
  hasMore?: boolean
  loadingOlder?: boolean
  onLoadOlder?: () => void
  savedContacts: SavedContacts
  savingContactKey: string | null
  botTyping?: boolean
  botStreamText?: string
  visitorTyping?: boolean
  visitorTypingPreview?: string
  onQuickSaveContact: (hit: ContactHit) => void
  onRecall: (msg: ImMessage) => void
  onReply?: (msg: ImMessage) => void
  onEdit?: (msg: ImMessage, newText: string) => Promise<void>
  onToggleReaction?: (msg: ImMessage, emoji: string) => void
}

const MessageStream = memo(function MessageStream({
  active,
  messages,
  myUserId,
  hasMore,
  loadingOlder,
  onLoadOlder,
  savedContacts,
  savingContactKey,
  botTyping,
  botStreamText,
  visitorTyping,
  visitorTypingPreview,
  onQuickSaveContact,
  onRecall,
  onReply,
  onEdit,
  onToggleReaction,
}: MessageStreamProps) {
  const { t } = useTranslation()
  const [translations, setTranslations] = useState<Record<number, string>>({})
  const [translatingId, setTranslatingId] = useState<number | null>(null)
  const [editingId, setEditingId] = useState<number | null>(null)
  const [editDraft, setEditDraft] = useState('')
  const [editSaving, setEditSaving] = useState(false)
  const qaCard = useMemo(() => parseQAReport(active?.qa_report), [active?.qa_report])
  const msgBySeq = useMemo(() => {
    const map = new Map<number, ImMessage>()
    for (const m of messages) {
      if (m.seq > 0) map.set(m.seq, m)
    }
    return map
  }, [messages])

  async function saveInlineEdit(m: ImMessage) {
    if (!onEdit || !editDraft.trim()) return
    setEditSaving(true)
    try {
      await onEdit(m, editDraft.trim())
      setEditingId(null)
      setEditDraft('')
    } finally {
      setEditSaving(false)
    }
  }

  async function onTranslateMessage(m: ImMessage) {
    const plain = messagePlainText(m.content).trim()
    if (!plain) return
    setTranslatingId(m.id)
    try {
      const res = await translateImText(plain, 'zh')
      setTranslations((prev) => ({ ...prev, [m.id]: res.translated }))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('翻译失败'))
    } finally {
      setTranslatingId(null)
    }
  }

  const detectedContacts = useMemo(
    () => collectContactsFromMessages(messages, 'visitor'),
    [messages],
  )

  const unsavedContacts = useMemo(() => {
    return detectedContacts.filter((hit) => {
      const saved = savedContacts[hit.kind] || ''
      if (!saved) return true
      return normalizeContactValue(hit.kind, hit.value) !== normalizeContactValue(hit.kind, saved)
    })
  }, [detectedContacts, savedContacts])

  const isHitSaved = (hit: ContactHit): boolean => {
    const saved = savedContacts[hit.kind] || ''
    if (!saved) return false
    return normalizeContactValue(hit.kind, hit.value) === normalizeContactValue(hit.kind, saved)
  }

  return (
    <div className="im-desk-msgs">
      {!active && <GlassEmpty text="从左侧选择会话，或打开访客页发起咨询" />}
      {active?.summary ? (
        <div className="im-desk-summary">
          <Text strong type="secondary">
            {t('会话小结')} ·{' '}
          </Text>
          {active.summary}
        </div>
      ) : null}
      {active && qaCard ? (
        <div className={`im-desk-qa-bar is-risk-${qaCard.risk_level || 'low'}`}>
          <Space size={6} wrap>
            <Tag
              variant="filled"
              color={qaCard.risk_level === 'high' ? 'red' : qaCard.risk_level === 'medium' ? 'orange' : 'green'}
            >
              {t('AI 质检')} {qaCard.score} {t('分')}
            </Tag>
            <Text style={{ fontSize: 12.5 }}>
              {t('礼貌 {{a}} · 解决 {{b}} · 合规 {{c}}', {
                a: qaCard.politeness,
                b: qaCard.resolution,
                c: qaCard.compliance,
              })}
            </Text>
            {qaCard.summary ? (
              <Text type="secondary" style={{ fontSize: 12.5 }}>
                — {qaCard.summary}
              </Text>
            ) : null}
          </Space>
        </div>
      ) : null}
      {active && hasMore && onLoadOlder ? (
        <div style={{ textAlign: 'center', marginBottom: 4 }}>
          <Button size="small" loading={loadingOlder} onClick={onLoadOlder}>
            {t('加载更早消息')}
          </Button>
        </div>
      ) : null}
      {active && unsavedContacts.length > 0 ? (
        <div className="im-desk-contact-bar">
          <Text>{t('识别到联系方式')}</Text>
          {unsavedContacts.map((hit) => {
            const k = contactKey(hit)
            return (
              <Space key={k} size={4}>
                <Tag
                  variant="filled"
                  color={hit.kind === 'phone' ? 'green' : hit.kind === 'email' ? 'blue' : 'cyan'}
                >
                  {hit.label}
                </Tag>
                <span className="im-contact-phone">{hit.value}</span>
                <Button
                  type="primary"
                  size="small"
                  loading={savingContactKey === k}
                  disabled={!!savingContactKey && savingContactKey !== k}
                  onClick={() => onQuickSaveContact(hit)}
                >
                  {t('一键保存')}
                </Button>
              </Space>
            )
          })}
        </div>
      ) : null}
      {active && detectedContacts.length > 0 && unsavedContacts.length === 0 ? (
        <div className="im-desk-contact-bar" style={{ opacity: 0.85 }}>
          <Text type="secondary">{t('联系方式已入库')}</Text>
          {detectedContacts.map((hit) => (
            <Space key={contactKey(hit)} size={4}>
              <Tag variant="filled">{hit.label}</Tag>
              <span className="im-contact-phone">{savedContacts[hit.kind] || hit.value}</span>
            </Space>
          ))}
        </div>
      ) : null}
      {messages.map((m) => {
        const isInternal = m.visibility === 'internal'
        const msgHits =
          m.sender_type === 'visitor' ? extractContacts(messagePlainText(m.content)) : []
        const msgUnsaved = msgHits.filter((h) => !isHitSaved(h))
        const quoted = m.reply_to_seq ? msgBySeq.get(m.reply_to_seq) : undefined
        const reactions = parseReactionMap(m.reactions)
        const reactionEntries = Object.entries(reactions).filter(
          ([, actors]) => Array.isArray(actors) && actors.length > 0,
        )
        const myActorKey = myUserId ? `agent:${myUserId}` : ''
        const canEdit =
          !!onEdit &&
          m.sender_type === 'agent' &&
          m.msg_type === 'text' &&
          active?.status !== 'closed' &&
          (!myUserId || !m.sender_id || m.sender_id === myUserId)
        return (
          <div
            key={m.id}
            className={`im-msg im-msg-${m.sender_type}${isInternal ? ' im-msg-internal' : ''}`}
          >
            <div className="im-msg-meta">
              {isInternal ? (
                <Tag color="gold" variant="filled" icon={<LockOutlined />} style={{ fontSize: 11, marginInlineEnd: 6 }}>
                  {t('内部备注 · 仅坐席可见')}
                </Tag>
              ) : null}
              {m.sender_type} · #{m.seq}
              {m.edited_at ? (
                <Tag variant="filled" style={{ fontSize: 10.5, marginInlineStart: 6 }}>
                  {t('已编辑')}
                </Tag>
              ) : null}
              {m.feedback === 'up' ? (
                <Tag color="green" variant="filled" style={{ fontSize: 11, marginInlineStart: 6 }}>
                  👍 {t('访客点赞')}
                </Tag>
              ) : m.feedback === 'down' ? (
                <Tag color="red" variant="filled" style={{ fontSize: 11, marginInlineStart: 6 }}>
                  👎 {t('访客点踩')}
                </Tag>
              ) : null}
              {m.sender_type === 'visitor' && m.msg_type === 'text' ? (
                <Button
                  type="link"
                  size="small"
                  icon={<TranslationOutlined />}
                  loading={translatingId === m.id}
                  style={{ padding: '0 4px', fontSize: 11 }}
                  onClick={() => void onTranslateMessage(m)}
                >
                  {t('译文')}
                </Button>
              ) : null}
              {onReply && m.msg_type !== 'event' && active?.status !== 'closed' ? (
                <Button
                  type="link"
                  size="small"
                  icon={<RollbackOutlined />}
                  style={{ padding: '0 4px', fontSize: 11 }}
                  onClick={() => onReply(m)}
                >
                  {t('回复')}
                </Button>
              ) : null}
              {canEdit ? (
                <Button
                  type="link"
                  size="small"
                  icon={<EditOutlined />}
                  style={{ padding: '0 4px', fontSize: 11 }}
                  onClick={() => {
                    setEditingId(m.id)
                    setEditDraft(messagePlainText(m.content))
                  }}
                >
                  {t('编辑')}
                </Button>
              ) : null}
              {m.sender_type === 'agent' && !isInternal && m.msg_type !== 'event' && active?.status !== 'closed' ? (
                <Popconfirm title={t('撤回这条消息？（2 分钟内）')} onConfirm={() => onRecall(m)}>
                  <Button type="link" size="small" style={{ padding: '0 4px', fontSize: 11 }}>
                    {t('撤回')}
                  </Button>
                </Popconfirm>
              ) : null}
            </div>
            {m.reply_to_seq ? (
              <div
                style={{
                  fontSize: 11.5,
                  padding: '3px 8px',
                  marginBottom: 4,
                  borderLeft: '3px solid var(--ant-color-primary, #4f46e5)',
                  background: 'rgba(15, 23, 42, 0.05)',
                  borderRadius: 4,
                }}
              >
                {t('引用')} #{m.reply_to_seq}
                {quoted ? `：${messagePlainText(quoted.content).slice(0, 60)}` : ''}
              </div>
            ) : null}
            {editingId === m.id ? (
              <Space orientation="vertical" size={6} style={{ width: '100%', marginTop: 4 }}>
                <Input.TextArea
                  size="small"
                  autoSize={{ minRows: 1, maxRows: 4 }}
                  value={editDraft}
                  onChange={(e) => setEditDraft(e.target.value)}
                />
                <Space size={6}>
                  <Button
                    size="small"
                    type="primary"
                    loading={editSaving}
                    onClick={() => void saveInlineEdit(m)}
                  >
                    {t('保存修改')}
                  </Button>
                  <Button size="small" onClick={() => setEditingId(null)}>
                    {t('取消')}
                  </Button>
                </Space>
              </Space>
            ) : (
              <div>{renderContent(m.content, m.sender_type === 'visitor', t, m.msg_type)}</div>
            )}
            {reactionEntries.length > 0 || (onToggleReaction && m.msg_type !== 'event' && active?.status !== 'closed') ? (
              <Space size={4} wrap style={{ marginTop: 6 }}>
                {reactionEntries.map(([emoji, actors]) => {
                  const mine = !!myActorKey && actors.includes(myActorKey)
                  return (
                    <Tag
                      key={emoji}
                      color={mine ? 'processing' : 'default'}
                      style={{ cursor: onToggleReaction ? 'pointer' : 'default', margin: 0 }}
                      onClick={() => onToggleReaction?.(m, emoji)}
                    >
                      {emoji} {actors.length}
                    </Tag>
                  )
                })}
                {onToggleReaction && m.msg_type !== 'event' && active?.status !== 'closed'
                  ? QUICK_EMOJIS.filter((e) => !reactions[e]?.length).map((emoji) => (
                      <Button
                        key={emoji}
                        type="text"
                        size="small"
                        style={{ padding: '0 4px', fontSize: 12, opacity: 0.65 }}
                        onClick={() => onToggleReaction(m, emoji)}
                      >
                        {emoji}
                      </Button>
                    ))
                  : null}
              </Space>
            ) : null}
            {translations[m.id] ? (
              <div className="im-msg-translation">
                <span className="im-msg-translation-label">{t('AI 译文')}：</span>
                {translations[m.id]}
              </div>
            ) : null}
            {msgUnsaved.length > 0 ? (
              <div className="im-msg-contact-actions">
                {msgUnsaved.map((hit) => {
                  const k = contactKey(hit)
                  return (
                    <Button
                      key={k}
                      type="primary"
                      size="small"
                      ghost
                      loading={savingContactKey === k}
                      onClick={() => onQuickSaveContact(hit)}
                    >
                      {t('保存{{label}} {{value}}', { label: hit.label, value: hit.value })}
                    </Button>
                  )
                })}
              </div>
            ) : null}
            {m.sender_type === 'agent' && !isInternal ? (
              <div
                className={`im-msg-read${(active?.visitor_last_read_seq ?? 0) >= m.seq ? ' is-read' : ''}`}
              >
                {(active?.visitor_last_read_seq ?? 0) >= m.seq
                  ? `✓✓ ${t('已读')}`
                  : (active?.visitor_last_delivered_seq ?? 0) >= m.seq
                    ? `✓✓ ${t('已送达')}`
                    : `✓ ${t('已发送')}`}
              </div>
            ) : null}
          </div>
        )
      })}
      {active && (botTyping || botStreamText) ? (
        <div className="im-msg im-msg-bot im-msg-streaming">
          <div className="im-msg-meta">{t('AI 机器人正在生成…')}</div>
          {botStreamText ? (
            <div style={{ whiteSpace: 'pre-wrap' }}>{botStreamText}</div>
          ) : (
            <div className="im-typing-bubble">
              <span className="im-typing-dot" />
              <span className="im-typing-dot" />
              <span className="im-typing-dot" />
            </div>
          )}
        </div>
      ) : null}
      {active && visitorTyping ? (
        <div className="im-msg im-msg-visitor im-msg-typing-row">
          <div className="im-msg-meta">{t('访客正在输入…')}</div>
          {visitorTypingPreview ? (
            <div className="im-typing-preview">{visitorTypingPreview}</div>
          ) : (
            <div className="im-typing-bubble">
              <span className="im-typing-dot" />
              <span className="im-typing-dot" />
              <span className="im-typing-dot" />
            </div>
          )}
        </div>
      ) : null}
    </div>
  )
})

export default MessageStream
