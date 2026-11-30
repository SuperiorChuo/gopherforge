import { memo, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Popconfirm, Space, Tag, Typography } from 'antd'
import GlassEmpty from '@/components/common/GlassEmpty'
import type { ImConversation, ImMessage } from '@/api/im'
import {
  collectContactsFromMessages,
  contactKey,
  extractContacts,
  messagePlainText,
  normalizeContactValue,
  type ContactHit,
} from '@/utils/imContact'
import { renderContent, type SavedContacts } from './helpers'

const { Text } = Typography

type MessageStreamProps = {
  active: ImConversation | null
  messages: ImMessage[]
  savedContacts: SavedContacts
  savingContactKey: string | null
  onQuickSaveContact: (hit: ContactHit) => void
  onRecall: (msg: ImMessage) => void
}

const MessageStream = memo(function MessageStream({
  active,
  messages,
  savedContacts,
  savingContactKey,
  onQuickSaveContact,
  onRecall,
}: MessageStreamProps) {
  const { t } = useTranslation()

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
        const msgHits =
          m.sender_type === 'visitor' ? extractContacts(messagePlainText(m.content)) : []
        const msgUnsaved = msgHits.filter((h) => !isHitSaved(h))
        return (
          <div key={m.id} className={`im-msg im-msg-${m.sender_type}`}>
            <div className="im-msg-meta">
              {m.sender_type} · #{m.seq}
              {m.sender_type === 'agent' && m.msg_type !== 'event' && active?.status !== 'closed' ? (
                <Popconfirm title={t('撤回这条消息？（2 分钟内）')} onConfirm={() => onRecall(m)}>
                  <Button type="link" size="small" style={{ padding: '0 4px', fontSize: 11 }}>
                    {t('撤回')}
                  </Button>
                </Popconfirm>
              ) : null}
            </div>
            <div>{renderContent(m.content, m.sender_type === 'visitor', t)}</div>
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
            {m.sender_type === 'agent' ? (
              <div
                className={`im-msg-read${(active?.visitor_last_read_seq ?? 0) >= m.seq ? ' is-read' : ''}`}
              >
                {(active?.visitor_last_read_seq ?? 0) >= m.seq ? t('已读') : t('未读')}
              </div>
            ) : null}
          </div>
        )
      })}
    </div>
  )
})

export default MessageStream
