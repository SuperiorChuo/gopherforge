import { memo, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Popconfirm, Space, Tag, Typography } from 'antd'
import { LockOutlined, TranslationOutlined } from '@ant-design/icons'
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

type MessageStreamProps = {
  active: ImConversation | null
  messages: ImMessage[]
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
}

const MessageStream = memo(function MessageStream({
  active,
  messages,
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
}: MessageStreamProps) {
  const { t } = useTranslation()
  const [translations, setTranslations] = useState<Record<number, string>>({})
  const [translatingId, setTranslatingId] = useState<number | null>(null)
  const qaCard = useMemo(() => parseQAReport(active?.qa_report), [active?.qa_report])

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
              {m.sender_type === 'agent' && !isInternal && m.msg_type !== 'event' && active?.status !== 'closed' ? (
                <Popconfirm title={t('撤回这条消息？（2 分钟内）')} onConfirm={() => onRecall(m)}>
                  <Button type="link" size="small" style={{ padding: '0 4px', fontSize: 11 }}>
                    {t('撤回')}
                  </Button>
                </Popconfirm>
              ) : null}
            </div>
            <div>{renderContent(m.content, m.sender_type === 'visitor', t, m.msg_type)}</div>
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
                {(active?.visitor_last_read_seq ?? 0) >= m.seq ? t('已读') : t('未读')}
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
