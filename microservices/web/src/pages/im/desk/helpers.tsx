import type { TFunction } from 'i18next'
import { Tag, Typography } from 'antd'
import type { StatusTone } from '@/components/common/StatusPill'
import type { ImVisitorContext } from '@/api/im'
import { contactKindLabel, highlightContactsInText } from '@/utils/imContact'

const { Text } = Typography

export type Scope = 'all' | 'mine' | 'queue' | 'bot' | 'closed'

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

export function renderContent(content: string, highlightContact = false, t: TFunction) {
  try {
    const o = JSON.parse(content)
    if (o.event === 'recalled') return t('（消息已撤回）')
    if (o.event === 'offline_notice') {
      return t('[系统] {{text}}', { text: o.text || t('坐席离线，欢迎留言') })
    }
    if (o.event) return t('[系统] {{text}}', { text: `${o.event}${o.note ? ` · ${o.note}` : ''}` })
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
    const kbMode = typeof o.kb_mode === 'string' ? o.kb_mode : ''
    if (hits.length === 0 && kbMode !== 'miss' && kbMode !== 'rag') {
      return body
    }
    return (
      <div className="im-msg-kb">
        <div>{body}</div>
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
