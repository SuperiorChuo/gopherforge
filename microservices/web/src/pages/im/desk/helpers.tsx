import type { TFunction } from 'i18next'
import { Tag, Typography } from 'antd'
import type { StatusTone } from '@/components/common/StatusPill'
import type { ImConversation, ImMessage, ImQAScorecard, ImVisitorContext } from '@/api/im'
import { contactKindLabel, highlightContactsInText, messagePlainText } from '@/utils/imContact'

const { Text } = Typography

export type Scope = 'all' | 'mine' | 'queue' | 'bot' | 'offline' | 'closed'

export function statusLabel(s: string, t: TFunction): string {
  switch (s) {
    case 'queued':
      return t('排队中')
    case 'assigned':
      return t('接待中')
    case 'bot_serving':
      return t('机器人')
    case 'closed':
      return t('已结束')
    default:
      return s
  }
}

export function formatDurationSec(seconds?: number): string {
  if (seconds === undefined || seconds === null || Number.isNaN(seconds) || seconds < 0) return '—'
  const s = Math.round(seconds)
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  const rem = s % 60
  if (m < 60) return rem > 0 ? `${m}m ${rem}s` : `${m}m`
  const h = Math.floor(m / 60)
  const remM = m % 60
  return `${h}h ${remM}m`
}

export function parseQAReport(raw?: string): ImQAScorecard | null {
  if (!raw) return null
  try {
    const o = JSON.parse(raw) as ImQAScorecard
    if (o && typeof o.score === 'number') return o
  } catch {
    /* ignore */
  }
  return null
}

export function exportConversationTranscript(
  conv: ImConversation,
  messages: ImMessage[],
  format: 'md' | 'txt' | 'json',
  t: TFunction,
) {
  const pid = conv.public_id.slice(0, 8)
  let content = ''
  let mime = 'text/plain;charset=utf-8'
  const ext = format
  const visitorDisplay = conv.visitor_name || `#${conv.visitor_id}`
  const statusDisplay = statusLabel(conv.status, t)
  if (format === 'json') {
    content = JSON.stringify({ conversation: conv, messages }, null, 2)
    mime = 'application/json;charset=utf-8'
  } else if (format === 'md') {
    const lines = [
      t('# IM 会话记录 ({{id}})', { id: conv.public_id }),
      '',
      t('- 访客: {{name}}', { name: visitorDisplay }),
      t('- 状态: {{status}}', { status: statusDisplay }),
      t('- 创建时间: {{time}}', { time: conv.created_at }),
      conv.summary ? t('- 会话小结: {{summary}}', { summary: conv.summary }) : '',
      conv.qa_score != null
        ? t('- AI 质检: {{score}} 分 ({{risk}})', { score: conv.qa_score, risk: conv.qa_risk_level || 'low' })
        : '',
      '',
      '---',
      '',
    ].filter(Boolean)
    for (const m of messages) {
      const tag = m.visibility === 'internal' ? t('[内部备注]') : `[${m.sender_type}]`
      const text = messagePlainText(m.content) || m.content
      lines.push(`**${tag} #${m.seq}** (${m.created_at})`)
      lines.push('')
      lines.push(text)
      lines.push('')
    }
    content = lines.join('\n')
    mime = 'text/markdown;charset=utf-8'
  } else {
    const lines = [
      t('IM 会话记录: {{id}}', { id: conv.public_id }),
      t('访客: {{name}} | 状态: {{status}}', { name: visitorDisplay, status: statusDisplay }),
      '----------------------------------------',
    ]
    for (const m of messages) {
      const tag = m.visibility === 'internal' ? t('[内部备注]') : `[${m.sender_type}]`
      const text = messagePlainText(m.content) || m.content
      lines.push(`[${m.created_at}] ${tag} #${m.seq}: ${text}`)
    }
    content = lines.join('\n')
  }
  const blob = new Blob([content], { type: mime })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `im-chat-${pid}.${ext}`
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(url)
}

export type SavedContacts = {
  phone: string
  email: string
  wechat: string
}

export const PRESENCE_PILL: Record<string, { tone: StatusTone; label: string }> = {
  online: { tone: 'success', label: '在线' },
  busy: { tone: 'warning', label: '示忙' },
  offline: { tone: 'muted', label: '离线' },
}

export function formatBytes(n?: number) {
  if (!n || n <= 0) return ''
  if (n < 1024) return `${n}B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`
  return `${(n / 1024 / 1024).toFixed(1)}MB`
}

export function ctxStr(ctx: ImVisitorContext | undefined, ...keys: string[]): string {
  if (!ctx) return ''
  for (const k of keys) {
    const v = ctx[k]
    if (typeof v === 'string' && v.trim()) return v.trim()
  }
  return ''
}

export function newClientMsgId(): string {
  if (typeof crypto !== 'undefined') {
    if (typeof crypto.randomUUID === 'function') {
      return crypto.randomUUID()
    }
    if (typeof crypto.getRandomValues === 'function') {
      const bytes = new Uint8Array(16)
      crypto.getRandomValues(bytes)
      bytes[6] = (bytes[6] & 0x0f) | 0x40
      bytes[8] = (bytes[8] & 0x3f) | 0x80
      const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
      return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
    }
  }
  return `msg-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
}

export function statusColor(s: string) {
  if (s === 'queued') return 'orange'
  if (s === 'assigned') return 'blue'
  if (s === 'bot_serving') return 'purple'
  if (s === 'closed') return 'default'
  return 'default'
}

/** 新消息提示音：WebAudio 短促两声，无音频资源依赖 */
export function playDingSound() {
  try {
    const Ctx =
      window.AudioContext ||
      (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext
    const ctx = new Ctx()
    const now = ctx.currentTime
    ;[880, 1174.66].forEach((freq, i) => {
      const osc = ctx.createOscillator()
      const gain = ctx.createGain()
      osc.type = 'sine'
      osc.frequency.value = freq
      gain.gain.setValueAtTime(0.0001, now + i * 0.12)
      gain.gain.exponentialRampToValueAtTime(0.12, now + i * 0.12 + 0.02)
      gain.gain.exponentialRampToValueAtTime(0.0001, now + i * 0.12 + 0.11)
      osc.connect(gain).connect(ctx.destination)
      osc.start(now + i * 0.12)
      osc.stop(now + i * 0.12 + 0.12)
    })
    setTimeout(() => void ctx.close(), 500)
  } catch {
    /* 无声环境忽略 */
  }
}

function renderHighlightedContacts(text: string, t: TFunction) {
  const parts = highlightContactsInText(text)
  return (
    <>
      {parts.map((p, i) =>
        typeof p === 'string' ? (
          <span key={i}>{p}</span>
        ) : (
          <span
            key={i}
            className={`im-phone-hl im-contact-hl-${p.kind}`}
            title={t('识别到的{{label}}', { label: contactKindLabel(p.kind) })}
          >
            {p.value}
          </span>
        ),
      )}
    </>
  )
}

type KbHit = { title?: string; snippet?: string; document_id?: number; score?: number }
type ToolCallMeta = { name?: string; status?: string }

function isSafeLinkURL(u: string): boolean {
  return /^(\/(?!\/)|https?:)/i.test(u.trim())
}

export function renderContent(
  content: string,
  highlightContact = false,
  t: TFunction,
  msgType?: string,
) {
  try {
    const o = JSON.parse(content)
    if (o.event === 'recalled') return t('（消息已撤回）')
    if (o.event === 'call_invite') {
      const mLabel = o.media === 'video' ? t('视频通话') : t('语音通话')
      const who = o.caller_role === 'visitor' ? t('访客') : t('坐席')
      return `📞 ${who}${t('发起了')}${mLabel}`
    }
    if (o.event === 'offline_notice') {
      return t('[系统] {{text}}', { text: o.text || t('坐席离线，欢迎留言') })
    }
    if (o.event === 'offline_message') {
      return t('[系统] 访客提交了离线留言')
    }
    if (o.event) return t('[系统] {{text}}', { text: `${o.event}${o.note ? ` · ${o.note}` : ''}` })
    if (msgType === 'card' || (o.title && !o.text && (o.description || o.url || o.badge))) {
      const cardUrl = typeof o.url === 'string' && isSafeLinkURL(o.url) ? o.url.trim() : ''
      return (
        <div className="im-rich-card">
          {o.badge ? (
            <Tag color="blue" variant="filled" style={{ marginBottom: 6 }}>
              {String(o.badge)}
            </Tag>
          ) : null}
          <div className="im-rich-card-title">{String(o.title || t('卡片消息'))}</div>
          {o.description ? (
            <div className="im-rich-card-desc">{String(o.description)}</div>
          ) : null}
          {cardUrl ? (
            <a
              className="im-rich-card-link"
              href={cardUrl}
              target="_blank"
              rel="noreferrer"
            >
              {String(o.action_text || t('查看详情'))} →
            </a>
          ) : null}
        </div>
      )
    }
    if (o.url) {
      // 安全测试 2026-08-12：附件/图片 URL 仅允许同源相对路径（如 /im/uploads/...）或 http(s)/blob/data:image——
      // 防止被污染的 url 注入 javascript: 或 //evil.com 等协议。
      const u = String(o.url)
      if (!/^(\/(?!\/)|https?:|blob:|data:image\/)/i.test(u)) {
        return <Text type="secondary">{t('（不支持的链接）')}</Text>
      }
      const isImage = /\.(jpe?g|png|gif|webp)$/i.test(u)
      if (isImage) {
        return (
          <a href={u} target="_blank" rel="noreferrer">
            <img
              src={u}
              alt={o.name || t('图片')}
              style={{ maxWidth: 220, maxHeight: 180, borderRadius: 8, display: 'block' }}
            />
          </a>
        )
      }
      return (
        <a href={u} target="_blank" rel="noreferrer" download={o.name}>
          📎 {o.name || t('附件')}
          {o.size ? ` (${formatBytes(o.size)})` : ''}
        </a>
      )
    }
    const text = o.text || content
    const body =
      highlightContact && typeof text === 'string' ? renderHighlightedContacts(text, t) : text
    const hits: KbHit[] = Array.isArray(o.kb_hits) ? o.kb_hits : []
    const toolCalls: ToolCallMeta[] = Array.isArray(o.tool_calls) ? o.tool_calls : []
    const modelName = typeof o.model === 'string' ? o.model : ''
    const kbMode = typeof o.kb_mode === 'string' ? o.kb_mode : ''
    if (hits.length === 0 && toolCalls.length === 0 && !modelName && kbMode !== 'miss' && kbMode !== 'rag') {
      return body
    }
    return (
      <div className="im-msg-kb">
        <div style={{ whiteSpace: 'pre-wrap' }}>{body}</div>
        {modelName || toolCalls.length > 0 ? (
          <div className="im-msg-bot-meta">
            {modelName ? (
              <Tag variant="filled" color="cyan" style={{ fontSize: 11 }}>
                {modelName}
              </Tag>
            ) : null}
            {toolCalls.map((tc, idx) => (
              <Tag key={idx} variant="filled" color={tc.status === 'error' ? 'red' : 'geekblue'} style={{ fontSize: 11 }}>
                {t('工具：{{name}}', { name: tc.name || 'tool' })}
              </Tag>
            ))}
          </div>
        ) : null}
        {hits.length > 0 ? (
          <div className="im-msg-kb-cites">
            <div className="im-msg-kb-cites-title">{t('知识库引用')}</div>
            {hits.map((h, i) => (
              <div key={i} className="im-msg-kb-cite">
                <Tag color="purple" style={{ marginInlineEnd: 6 }}>
                  {h.title || t('文档 #{{n}}', { n: h.document_id || i + 1 })}
                </Tag>
                {h.snippet ? (
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    {h.snippet}
                  </Text>
                ) : null}
              </div>
            ))}
          </div>
        ) : kbMode === 'miss' ? (
          <div className="im-msg-kb-miss">
            <Tag>{t('知识库未命中')}</Tag>
            <Text type="secondary" style={{ fontSize: 12 }}>
              {t('已记入「待补充知识」')}
            </Text>
          </div>
        ) : null}
      </div>
    )
  } catch {
    return highlightContact ? renderHighlightedContacts(content, t) : content
  }
}
