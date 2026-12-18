import {
  createClient,
  type AuthUrlTarget,
  type CallEvent,
  type ConnectionState,
  type ConversationHandle,
  type ImClient,
  type ImWireMessage,
  type PendingMessage,
} from '@gopherforge/im-sdk-core'

export type WidgetMountOptions = {
  appKey: string
  apiBase?: string
  parentOrigin?: string
  initialContext?: Record<string, unknown>
}

type ApiResponse<T> = {
  code: number
  message?: string
  data?: T
}

type WidgetSiteConfig = {
  name?: string
  widget_config?: string | Record<string, unknown>
  in_business_hours?: boolean
  off_notice?: string
}

type VisitorSessionData = {
  guest_token: string
  guest_key: string
  welcome_text?: string
  display_name?: string
  phone?: string
  email?: string
}

type ConversationData = {
  public_id: string
  status?: string
  queue_position?: number
  agent_last_read_seq?: number
  visitor_last_read_seq?: number
  agent_last_delivered_seq?: number
  visitor_last_delivered_seq?: number
  rating_score?: number
}

function parseReactionsMap(raw: unknown): Record<string, string[]> {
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

function plainPreview(content: unknown): string {
  const o = parseContent(content)
  if (o && typeof o.text === 'string') return o.text
  if (o && typeof o.title === 'string') return `[卡片] ${o.title}`
  if (o && typeof o.name === 'string') return `[附件] ${o.name}`
  return String(content ?? '').slice(0, 60)
}

function isSafeUrl(u: string): boolean {
  return /^(\/(?!\/)|https?:)/i.test((u || '').trim())
}

function isImageUrl(u: string): boolean {
  return /\.(jpe?g|png|gif|webp)$/i.test(u || '')
}

function parseContent(raw: unknown): Record<string, unknown> | null {
  if (raw && typeof raw === 'object' && !Array.isArray(raw)) {
    return raw as Record<string, unknown>
  }
  if (typeof raw !== 'string') return null
  try {
    const parsed: unknown = JSON.parse(raw)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>
    }
  } catch {
    /* plain text */
  }
  return null
}

function bubbleClass(sender: string): string {
  if (sender === 'visitor') return 'me'
  if (sender === 'bot') return 'bot'
  if (sender === 'system') return 'sys'
  return 'them'
}

function elById<T extends HTMLElement>(root: Document | ShadowRoot, id: string): T | null {
  return root.getElementById(id) as T | null
}

/**
 * Mounts the IM visitor widget runtime onto a DOM document or ShadowRoot containing
 * the widget shell markup, backed by @gopherforge/im-sdk-core (Protocol v2, one-time
 * visitor WS ticket, reliable outbox with retry UI, and automatic seq gap sync).
 */
export function mountWidget(root: Document, opts: WidgetMountOptions): { destroy: () => void } {
  const APP_KEY = opts.appKey || 'demo'
  const PARENT_ORIGIN = opts.parentOrigin || ''
  const API = (opts.apiBase || '').replace(/\/+$/, '')

  const logEl = elById<HTMLDivElement>(root, 'log')
  const metaEl = elById<HTMLSpanElement>(root, 'meta-text')
  const typingBar = elById<HTMLDivElement>(root, 'typing-bar')
  const prechatOverlay = elById<HTMLDivElement>(root, 'prechat-overlay')
  const formEl = elById<HTMLFormElement>(root, 'f')
  const textInput = elById<HTMLInputElement>(root, 'text')
  const fileInput = elById<HTMLInputElement>(root, 'file')
  const attachBtn = elById<HTMLButtonElement>(root, 'attach')
  const contactBar = elById<HTMLDivElement>(root, 'contact')
  const contactToggle = elById<HTMLButtonElement>(root, 'contact-toggle')
  const offlineBox = elById<HTMLDivElement>(root, 'offline-box')
  const offlineToggle = elById<HTMLButtonElement>(root, 'offline-toggle')
  const replyBar = elById<HTMLDivElement>(root, 'reply-bar')
  const replyTextEl = elById<HTMLSpanElement>(root, 'reply-text')
  const replyCancelBtn = elById<HTMLButtonElement>(root, 'reply-cancel')
  const callBtn = elById<HTMLButtonElement>(root, 'call-btn')
  const callBanner = elById<HTMLDivElement>(root, 'call-banner')
  const callStatusEl = elById<HTMLSpanElement>(root, 'call-status')
  const callAcceptBtn = elById<HTMLButtonElement>(root, 'call-accept')
  const callHangupBtn = elById<HTMLButtonElement>(root, 'call-hangup')

  if (!logEl || !metaEl || !typingBar || !formEl || !textInput) {
    throw new Error('im-widget: required DOM elements missing')
  }

  let extraContext: Record<string, unknown> = { ...(opts.initialContext || {}) }
  let extraIdentity: Record<string, unknown> | null = null
  let parentOpen = true
  let unreadCount = 0
  let guestToken = localStorage.getItem(`im_guest_token_${APP_KEY}`) || ''
  let guestKey = localStorage.getItem(`im_guest_key_${APP_KEY}`) || ''
  let convId = ''
  let convStatus = ''
  let rated = false
  let ratingShown = false
  let agentReadSeq = 0
  let agentDeliveredSeq = 0
  let visitorId = 0
  let replyToTarget: { seq: number; preview: string } | null = null
  let activeCall: { callId: string; media: string; incoming: boolean; connected: boolean } | null = null
  let client: ImClient | null = null
  let convHandle: ConversationHandle | null = null
  let streamEl: HTMLDivElement | null = null
  let ratingEl: HTMLDivElement | null = null
  let agentTypingTimer: ReturnType<typeof setTimeout> | null = null
  let lastTypingSent = 0
  let typingOffTimer: ReturnType<typeof setTimeout> | null = null
  const notices: string[] = []

  const setMeta = (text: string) => {
    metaEl.textContent = text
  }

  const setPrechatVisible = (show: boolean) => {
    prechatOverlay?.classList.toggle('is-active', show)
    logEl.style.display = show ? 'none' : 'flex'
    formEl.style.display = show ? 'none' : 'flex'
  }

  const appendNotice = (text: string) => {
    notices.push(text)
    const d = root.createElement('div')
    d.className = 'msg sys'
    d.textContent = text
    logEl.appendChild(d)
    logEl.scrollTop = logEl.scrollHeight
  }

  async function api<T>(path: string, init: RequestInit = {}): Promise<ApiResponse<T>> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      ...((init.headers as Record<string, string>) || {}),
    }
    if (PARENT_ORIGIN) headers['X-Parent-Origin'] = PARENT_ORIGIN
    const res = await fetch(`${API}${path}`, { ...init, headers })
    return (await res.json()) as ApiResponse<T>
  }

  function buildPageContext(): Record<string, unknown> {
    return {
      channel: 'web_widget',
      page_url: extraContext.page_url || extraContext.page || PARENT_ORIGIN || '',
      page: extraContext.page_url || extraContext.page || PARENT_ORIGIN || '',
      page_title: extraContext.page_title || '',
      referrer: extraContext.referrer || '',
      parent_origin: extraContext.parent_origin || PARENT_ORIGIN || '',
      ...extraContext,
    }
  }

  function markReadUpTo(seq: number): void {
    if (!convId || !guestToken) return
    void api(`/api/v1/im/conversations/${convId}/read`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${guestToken}` },
      body: JSON.stringify({ seq: seq || 0 }),
    }).catch(() => {
      /* silent */
    })
  }

  function triggerHumanTransfer(reason: string): void {
    if (!convId || !guestToken) return
    void api(`/api/v1/im/conversations/${convId}/transfer_human`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${guestToken}` },
      body: JSON.stringify({ reason: reason || 'visitor' }),
    }).then((r) => {
      if (r.code === 200) {
        appendNotice('已请求转人工')
        setMeta('排队中…')
      } else {
        appendNotice(r.message || '转人工失败')
      }
    })
  }

  function attachBotFeedback(el: HTMLDivElement, msgObj: ImWireMessage): void {
    if (!msgObj.id || msgObj.sender_type !== 'bot' || msgObj.msg_type === 'event') return
    const fbBar = root.createElement('div')
    fbBar.className = 'msg-fb'

    const upBtn = root.createElement('button')
    upBtn.type = 'button'
    upBtn.textContent = '👍 有帮助'

    const downBtn = root.createElement('button')
    downBtn.type = 'button'
    downBtn.textContent = '👎 没解决'

    const handoffBtn = root.createElement('button')
    handoffBtn.type = 'button'
    handoffBtn.className = 'handoff-link'
    handoffBtn.textContent = '转人工处理'
    handoffBtn.onclick = () => triggerHumanTransfer('bot_feedback_down')

    const paint = (fb: string) => {
      upBtn.classList.toggle('is-active', fb === 'up')
      downBtn.classList.toggle('is-active', fb === 'down')
      handoffBtn.style.display = fb === 'down' ? 'inline-block' : 'none'
    }
    paint(msgObj.feedback || '')

    const submit = (fb: 'up' | 'down') => {
      if (!convId || !guestToken) return
      void api(`/api/v1/im/conversations/${convId}/messages/${msgObj.id}/feedback`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${guestToken}` },
        body: JSON.stringify({ feedback: fb }),
      })
        .then((r) => {
          if (r.code === 200) {
            paint(fb)
            if (fb === 'down') logEl.scrollTop = logEl.scrollHeight
          }
        })
        .catch(() => {
          /* ignore */
        })
    }
    upBtn.onclick = () => submit('up')
    downBtn.onclick = () => submit('down')
    fbBar.append(upBtn, downBtn, handoffBtn)
    el.appendChild(fbBar)
  }

  function setReplyTarget(target: { seq: number; preview: string } | null): void {
    replyToTarget = target
    if (!replyBar || !replyTextEl) return
    if (target) {
      replyTextEl.textContent = `引用 #${target.seq}：${target.preview.slice(0, 48)}`
      replyBar.classList.add('is-active')
      textInput.focus()
    } else {
      replyTextEl.textContent = ''
      replyBar.classList.remove('is-active')
    }
  }

  function paintCallBanner(): void {
    if (!callBanner || !callStatusEl) return
    if (!activeCall) {
      callBanner.classList.remove('is-active')
      return
    }
    const label = activeCall.media === 'video' ? '视频通话' : '语音通话'
    if (activeCall.connected) {
      callStatusEl.textContent = `🟢 正在${label}中…`
      if (callAcceptBtn) callAcceptBtn.style.display = 'none'
    } else if (activeCall.incoming) {
      callStatusEl.textContent = `📞 客服邀请您加入${label}`
      if (callAcceptBtn) callAcceptBtn.style.display = 'inline-block'
    } else {
      callStatusEl.textContent = `📞 正在等待客服接听${label}…`
      if (callAcceptBtn) callAcceptBtn.style.display = 'none'
    }
    callBanner.classList.add('is-active')
  }

  function toggleReaction(msgId: number, emoji: string): void {
    if (!convId || !guestToken || !msgId) return
    void api(`/api/v1/im/conversations/${convId}/messages/${msgId}/reactions`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${guestToken}` },
      body: JSON.stringify({ emoji }),
    }).catch(() => {
      /* silent */
    })
  }

  function promptEditMessage(msgObj: ImWireMessage): void {
    if (!convId || !guestToken || !msgObj.id) return
    const cur = plainPreview(msgObj.content)
    const next = window.prompt('编辑消息（发送 5 分钟内可修改）', cur)
    if (!next || next.trim() === '' || next.trim() === cur) return
    void api(`/api/v1/im/conversations/${convId}/messages/${msgObj.id}`, {
      method: 'PUT',
      headers: { Authorization: `Bearer ${guestToken}` },
      body: JSON.stringify({ text: next.trim() }),
    })
      .then((r) => {
        if (r.code !== 200) appendNotice(r.message || '编辑失败')
      })
      .catch(() => appendNotice('编辑失败'))
  }

  function attachMessageRichFooter(
    el: HTMLDivElement,
    msgObj: ImWireMessage,
    bySeq: Map<number, ImWireMessage>,
  ): void {
    if (msgObj.reply_to_seq && msgObj.reply_to_seq > 0) {
      const target = bySeq.get(msgObj.reply_to_seq)
      const q = root.createElement('div')
      q.className = 'msg-quote'
      q.textContent = target
        ? `引用 #${target.seq}：${plainPreview(target.content).slice(0, 60)}`
        : `引用消息 #${msgObj.reply_to_seq}`
      el.insertBefore(q, el.firstChild)
    }

    if (msgObj.edited_at) {
      const ed = root.createElement('span')
      ed.className = 'msg-edited'
      ed.textContent = '(已编辑)'
      el.appendChild(ed)
    }

    const reactions = parseReactionsMap(msgObj.reactions)
    const entries = Object.entries(reactions).filter(([, list]) => Array.isArray(list) && list.length > 0)
    if (entries.length > 0) {
      const rBar = root.createElement('div')
      rBar.className = 'msg-reactions'
      const myKey = visitorId > 0 ? `visitor:${visitorId}` : ''
      for (const [emoji, actors] of entries) {
        const pill = root.createElement('button')
        pill.type = 'button'
        pill.className = `msg-react-pill${myKey && actors.includes(myKey) ? ' is-mine' : ''}`
        pill.textContent = `${emoji} ${actors.length}`
        pill.onclick = () => toggleReaction(msgObj.id, emoji)
        rBar.appendChild(pill)
      }
      el.appendChild(rBar)
    }

    if (msgObj.id > 0 && msgObj.msg_type !== 'event' && convStatus !== 'closed') {
      const tools = root.createElement('div')
      tools.className = 'msg-tools'

      const replyBtn = root.createElement('button')
      replyBtn.type = 'button'
      replyBtn.textContent = '回复'
      replyBtn.onclick = () =>
        setReplyTarget({ seq: msgObj.seq, preview: plainPreview(msgObj.content) })
      tools.appendChild(replyBtn)

      if (msgObj.sender_type === 'visitor' && msgObj.msg_type === 'text') {
        const ageMs = Date.now() - new Date(msgObj.created_at).getTime()
        if (Number.isNaN(ageMs) || ageMs <= 5 * 60 * 1000) {
          const editBtn = root.createElement('button')
          editBtn.type = 'button'
          editBtn.textContent = '编辑'
          editBtn.onclick = () => promptEditMessage(msgObj)
          tools.appendChild(editBtn)
        }
      }

      for (const emoji of ['👍', '❤️', '😂']) {
        const eb = root.createElement('button')
        eb.type = 'button'
        eb.textContent = emoji
        eb.onclick = () => toggleReaction(msgObj.id, emoji)
        tools.appendChild(eb)
      }
      el.appendChild(tools)
    }
  }

  function renderRichBubble(
    cls: string,
    content: unknown,
    msgObj?: ImWireMessage,
    bySeq?: Map<number, ImWireMessage>,
  ): HTMLDivElement {
    const o = parseContent(content)
    const d = root.createElement('div')
    if (o && typeof o.event === 'string') {
      d.className = 'msg sys'
      if (o.event === 'recalled') d.textContent = '（对方撤回了一条消息）'
      else if (o.event === 'call_invite') {
        const mLabel = o.media === 'video' ? '视频通话' : '语音通话'
        d.textContent = `📞 ${o.caller_role === 'visitor' ? '您' : '客服'}发起了${mLabel}`
      } else if (o.event === 'offline_notice') d.textContent = String(o.text || '坐席暂时不在线，欢迎留言')
      else if (o.event === 'offline_message') d.textContent = '离线留言已提交，我们将尽快回复'
      else d.textContent = `[${o.event}]`
      return d
    }

    d.className = `msg ${cls}`
    const isCard =
      msgObj?.msg_type === 'card' ||
      Boolean(o && o.title && !o.text && (o.description || o.url || o.badge))
    if (isCard && o) {
      const box = root.createElement('div')
      box.className = 'im-card'
      if (o.badge) {
        const badge = root.createElement('span')
        badge.className = 'im-card-badge'
        badge.textContent = String(o.badge)
        box.appendChild(badge)
      }
      const title = root.createElement('div')
      title.className = 'im-card-title'
      title.textContent = String(o.title || '卡片消息')
      box.appendChild(title)
      if (o.description) {
        const desc = root.createElement('div')
        desc.className = 'im-card-desc'
        desc.textContent = String(o.description)
        box.appendChild(desc)
      }
      if (typeof o.url === 'string' && isSafeUrl(o.url)) {
        const lnk = root.createElement('a')
        lnk.className = 'im-card-link'
        lnk.href = o.url
        lnk.target = '_blank'
        lnk.rel = 'noreferrer'
        lnk.textContent = `${String(o.action_text || '查看详情')} →`
        box.appendChild(lnk)
      }
      d.appendChild(box)
      if (msgObj && bySeq) attachMessageRichFooter(d, msgObj, bySeq)
      return d
    }

    if (o && typeof o.url === 'string' && isSafeUrl(o.url)) {
      if (isImageUrl(o.url)) {
        const a = root.createElement('a')
        a.href = o.url
        a.target = '_blank'
        a.rel = 'noreferrer'
        const img = root.createElement('img')
        img.src = o.url
        img.alt = String(o.name || '图片')
        img.style.cssText = 'max-width:200px;max-height:160px;border-radius:8px;display:block'
        a.appendChild(img)
        d.appendChild(a)
      } else {
        const link = root.createElement('a')
        link.href = o.url
        link.target = '_blank'
        link.rel = 'noreferrer'
        link.textContent = `📎 ${String(o.name || '附件')}`
        d.appendChild(link)
      }
      if (msgObj && bySeq) attachMessageRichFooter(d, msgObj, bySeq)
      return d
    }

    d.textContent = (o && typeof o.text === 'string' ? o.text : '') || String(content ?? '')
    if (msgObj) {
      if (bySeq) attachMessageRichFooter(d, msgObj, bySeq)
      attachBotFeedback(d, msgObj)
    }
    return d
  }

  function renderPendingBubble(item: PendingMessage): HTMLDivElement {
    const wrap = root.createElement('div')
    wrap.className = `msg-pending-wrap status-${item.status}`
    wrap.style.cssText = 'align-self:flex-end;display:flex;flex-direction:column;align-items:flex-end;gap:2px;max-width:84%'

    const bubble = renderRichBubble('me', item.content)
    bubble.style.maxWidth = '100%'
    if (item.status === 'sending') bubble.style.opacity = '0.78'
    wrap.appendChild(bubble)

    const foot = root.createElement('div')
    foot.style.cssText = 'font-size:11px;display:flex;align-items:center;gap:6px;color:#94a3b8'
    if (item.status === 'sending') {
      foot.textContent = item.attempts > 1 ? `重发中(${item.attempts})…` : '发送中…'
    } else if (item.status === 'failed') {
      foot.style.color = '#ef4444'
      const errText = root.createElement('span')
      errText.textContent = item.error || '发送失败'
      const retryBtn = root.createElement('button')
      retryBtn.type = 'button'
      retryBtn.textContent = '重发'
      retryBtn.style.cssText =
        'border:1px solid #ef4444;background:#fff;color:#ef4444;border-radius:6px;padding:1px 6px;font-size:11px;cursor:pointer'
      retryBtn.onclick = () => convHandle?.retry(item.clientMsgId)
      foot.append(errText, retryBtn)
    }
    wrap.appendChild(foot)
    return wrap
  }

  function showRating(): void {
    if (rated || ratingShown || !convId || !guestToken) return
    ratingShown = true
    ratingEl = root.createElement('div')
    ratingEl.className = 'msg sys'
    ratingEl.style.cssText =
      'background:#fff;border:1px solid #e2e8f0;border-radius:12px;padding:10px 14px;align-self:center;text-align:center;max-width:90%'
    const tip = root.createElement('div')
    tip.textContent = '本次服务还满意吗？点亮星星告诉我们'
    tip.style.cssText = 'margin-bottom:6px;color:#334155'
    const stars = root.createElement('div')
    stars.style.cssText = 'font-size:22px;cursor:pointer;letter-spacing:4px;user-select:none'
    let score = 0
    const comment = root.createElement('input')
    comment.placeholder = '说点什么…（可选）'
    comment.maxLength = 200
    comment.style.cssText =
      'display:none;margin-top:8px;width:100%;border:1px solid #cbd5e1;border-radius:8px;padding:6px 8px;font-size:13px'
    const submit = root.createElement('button')
    submit.type = 'button'
    submit.textContent = '提交评价'
    submit.style.cssText =
      'display:none;margin-top:8px;border:0;background:var(--primary);color:#fff;border-radius:8px;padding:6px 14px;cursor:pointer'

    const paintStars = () => {
      stars.textContent = ''
      for (let i = 1; i <= 5; i += 1) {
        const s = root.createElement('span')
        s.textContent = i <= score ? '★' : '☆'
        s.style.color = i <= score ? '#f59e0b' : '#cbd5e1'
        s.onclick = () => {
          score = i
          paintStars()
          comment.style.display = 'block'
          submit.style.display = 'inline-block'
        }
        stars.appendChild(s)
      }
    }
    submit.onclick = () => {
      if (!score) return
      void api(`/api/v1/im/conversations/${convId}/rating`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${guestToken}` },
        body: JSON.stringify({ score, comment: comment.value.trim() }),
      })
        .then((r) => {
          if (r.code === 200 && ratingEl) {
            rated = true
            ratingEl.textContent = `感谢您的评价 ${'★★★★★'.slice(0, score)}`
            ratingEl.style.color = '#f59e0b'
          } else {
            appendNotice(r.message || '评价失败')
          }
        })
        .catch(() => appendNotice('评价失败'))
    }
    paintStars()
    ratingEl.append(tip, stars, comment, submit)
    logEl.appendChild(ratingEl)
    logEl.scrollTop = logEl.scrollHeight
  }

  let currentStream = { typing: false, text: '' }

  function renderTimeline(): void {
    const msgs = (convHandle?.messages ?? []).filter((m) => m.visibility !== 'internal')
    const pendings = convHandle?.pending ?? []

    logEl.textContent = ''
    for (const notice of notices) {
      const d = root.createElement('div')
      d.className = 'msg sys'
      d.textContent = notice
      logEl.appendChild(d)
    }

    const bySeq = new Map<number, ImWireMessage>()
    for (const m of msgs) {
      if (m.seq > 0) bySeq.set(m.seq, m)
    }

    let lastMineEl: HTMLDivElement | null = null
    let lastMineSeq = 0
    for (const m of msgs) {
      const bubble = renderRichBubble(bubbleClass(m.sender_type), m.content, m, bySeq)
      logEl.appendChild(bubble)
      if (m.sender_type === 'visitor' && m.seq >= lastMineSeq) {
        lastMineSeq = m.seq
        lastMineEl = bubble
      }
    }

    if (lastMineEl && lastMineSeq > 0) {
      const readMark = root.createElement('div')
      readMark.style.cssText = 'align-self:flex-end;font-size:11px;color:#94a3b8'
      if (agentReadSeq >= lastMineSeq) {
        readMark.style.color = '#4f46e5'
        readMark.textContent = '✓✓ 已读'
      } else if (agentDeliveredSeq >= lastMineSeq) {
        readMark.textContent = '✓✓ 已送达'
      } else {
        readMark.textContent = '✓ 已发送'
      }
      logEl.insertBefore(readMark, lastMineEl.nextSibling)
    }

    for (const item of pendings) {
      logEl.appendChild(renderPendingBubble(item))
    }

    if (currentStream.typing) {
      streamEl = root.createElement('div')
      streamEl.className = 'msg bot streaming'
      streamEl.textContent = currentStream.text || '智能客服正在思考…'
      logEl.appendChild(streamEl)
    } else {
      streamEl = null
    }

    if (ratingEl) {
      logEl.appendChild(ratingEl)
    }
    logEl.scrollTop = logEl.scrollHeight
  }

  function emitTyping(isTyping: boolean, preview: string): void {
    if (!convHandle) return
    const now = Date.now()
    if (isTyping && now - lastTypingSent < 400) return
    lastTypingSent = now
    convHandle.typing(isTyping, preview)
  }

  function sendTextMessage(text: string): void {
    const trimmed = text.trim()
    if (!trimmed || !convHandle) return
    emitTyping(false, '')
    const replySeq = replyToTarget?.seq
    setReplyTarget(null)
    convHandle.send({
      msgType: 'text',
      ...(replySeq ? { replyToSeq: replySeq } : {}),
      content: { text: trimmed },
    })
  }

  function uploadAndSendFile(f: File | undefined): void {
    if (!f || !convId || !guestToken || !convHandle) return
    if (f.size > 10 * 1024 * 1024) {
      appendNotice('文件不能超过 10MB')
      return
    }
    const fd = new FormData()
    fd.append('file', f)
    const headers: Record<string, string> = { Authorization: `Bearer ${guestToken}` }
    if (PARENT_ORIGIN) headers['X-Parent-Origin'] = PARENT_ORIGIN
    void fetch(`${API}/api/v1/im/attachments`, {
      method: 'POST',
      headers,
      body: fd,
    })
      .then((r) => r.json())
      .then((r: ApiResponse<{ url: string; name: string; size: number; mime: string; msg_type: string }>) => {
        if (r.code !== 200 || !r.data) {
          appendNotice(r.message || '上传失败')
          return
        }
        const att = r.data
        convHandle?.send({
          msgType: att.msg_type || 'file',
          content: { url: att.url, name: att.name, size: att.size, mime: att.mime },
        })
      })
      .catch(() => appendNotice('上传失败'))
  }

  function setContactSummary(name?: string, phone?: string): void {
    if (!contactToggle) return
    if (phone) {
      contactToggle.textContent = `📞 已留电话 ${phone}`
      contactBar?.classList.remove('is-open')
    } else if (name && name !== '网站访客') {
      contactToggle.textContent = `📞 ${name} · 补充电话`
    } else {
      contactToggle.textContent = '📞 留下联系方式'
    }
  }

  const paintMetaForState = (state: ConnectionState) => {
    const shortId = convId ? `${convId.slice(0, 8)}…` : ''
    if (state === 'connected') {
      setMeta(convStatus ? `会话 ${shortId} · ${convStatus}` : `已连接 · ${shortId}`)
    } else if (state === 'reconnecting' || state === 'offline') {
      setMeta('连接已断开，正在重连并同步消息…')
    } else if (state === 'connecting') {
      setMeta('连接中…')
    }
  }

  function resolveWsEndpoint(endpoint: string): string {
    const trimmed = endpoint.trim()
    if (/^wss?:\/\//i.test(trimmed)) return trimmed
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const path = trimmed.startsWith('/') ? trimmed : `/${trimmed}`
    return `${proto}//${location.host}${path}`
  }

  async function resolveVisitorWsUrl(): Promise<AuthUrlTarget> {
    if (!guestToken) return null
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const base = `${proto}//${location.host}/im/ws`
    try {
      const res = await api<{
        ticket?: string
        transport?: string
        endpoint?: string
        token?: string
      }>('/api/v1/im/visitor/ws/ticket', {
        method: 'POST',
        headers: { Authorization: `Bearer ${guestToken}` },
        body: '{}',
      })
      if (res.code === 200 && res.data) {
        if (res.data.transport === 'centrifugo' && res.data.endpoint && res.data.token) {
          return {
            transport: 'centrifugo',
            url: resolveWsEndpoint(res.data.endpoint),
            token: res.data.token,
            role: 'visitor',
          }
        }
        if (res.data.ticket) {
          return `${base}?v=2&ticket=${encodeURIComponent(res.data.ticket)}`
        }
      }
    } catch {
      /* fall back to guest token for older servers */
    }
    return `${base}?v=2&token=${encodeURIComponent(guestToken)}`
  }

  // Wire static controls
  const closeBtn = elById<HTMLButtonElement>(root, 'close')
  if (closeBtn) {
    closeBtn.onclick = () => {
      window.parent?.postMessage({ type: 'goadmin-im-close' }, PARENT_ORIGIN || '*')
    }
  }
  const humanBtn = elById<HTMLButtonElement>(root, 'human')
  if (humanBtn) {
    humanBtn.onclick = () => triggerHumanTransfer('visitor')
  }
  if (replyCancelBtn) {
    replyCancelBtn.onclick = () => setReplyTarget(null)
  }
  if (callBtn) {
    callBtn.onclick = () => {
      if (!convId || !guestToken) return
      void api<{ call_id: string; media: string }>(`/api/v1/im/conversations/${convId}/call/invite`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${guestToken}` },
        body: JSON.stringify({ media: 'audio' }),
      })
        .then((r) => {
          if (r.code === 200 && r.data?.call_id) {
            activeCall = { callId: r.data.call_id, media: r.data.media || 'audio', incoming: false, connected: false }
            paintCallBanner()
          } else {
            appendNotice(r.message || '发起通话失败')
          }
        })
        .catch(() => appendNotice('发起通话失败'))
    }
  }
  if (callAcceptBtn) {
    callAcceptBtn.onclick = () => {
      if (!activeCall || !convHandle) return
      convHandle.sendCall('accept', { callId: activeCall.callId })
      activeCall = { ...activeCall, connected: true }
      paintCallBanner()
    }
  }
  if (callHangupBtn) {
    callHangupBtn.onclick = () => {
      if (!activeCall || !convHandle) return
      convHandle.sendCall(activeCall.incoming && !activeCall.connected ? 'reject' : 'hangup', {
        callId: activeCall.callId,
        reason: 'visitor_hangup',
      })
      activeCall = null
      paintCallBanner()
    }
  }

  if (contactToggle && contactBar) {
    contactToggle.onclick = () => {
      const open = contactBar.classList.toggle('is-open')
      contactToggle.textContent = open ? '收起联系方式' : '📞 留下联系方式'
    }
  }
  if (offlineToggle && offlineBox) {
    offlineToggle.onclick = () => {
      const open = offlineBox.classList.toggle('is-open')
      offlineToggle.textContent = open ? '收起离线留言' : '📝 离线留言'
    }
  }

  const csaveBtn = elById<HTMLButtonElement>(root, 'csave')
  if (csaveBtn) {
    csaveBtn.onclick = () => {
      if (!guestToken) return
      const name = (elById<HTMLInputElement>(root, 'cname')?.value || '').trim()
      const phone = (elById<HTMLInputElement>(root, 'cphone')?.value || '').trim()
      if (!name && !phone) {
        appendNotice('请填写称呼或电话')
        return
      }
      const body: Record<string, string> = {}
      if (name) body.display_name = name
      if (phone) body.phone = phone
      void api<{ visitor?: { display_name?: string; phone?: string } }>('/api/v1/im/visitor/profile', {
        method: 'PUT',
        headers: { Authorization: `Bearer ${guestToken}` },
        body: JSON.stringify(body),
      })
        .then((r) => {
          if (r.code !== 200) {
            appendNotice(r.message || '保存失败')
            return
          }
          const v = r.data?.visitor || {}
          setContactSummary(v.display_name || name, v.phone || phone)
          appendNotice(`联系方式已保存${v.phone ? `：${v.phone}` : ''}`)
        })
        .catch(() => appendNotice('保存失败'))
    }
  }

  const offSubmitBtn = elById<HTMLButtonElement>(root, 'off-submit')
  if (offSubmitBtn) {
    offSubmitBtn.onclick = () => {
      if (!guestToken) return
      const contentEl = elById<HTMLTextAreaElement>(root, 'off-content')
      const content = (contentEl?.value || '').trim()
      const name = (elById<HTMLInputElement>(root, 'off-name')?.value || '').trim()
      const contact = (elById<HTMLInputElement>(root, 'off-phone')?.value || '').trim()
      if (!content) {
        appendNotice('请填写您的留言内容')
        return
      }
      const payload: Record<string, string> = {
        conversation_public_id: convId || '',
        contact_name: name,
        content,
      }
      if (contact.includes('@')) payload.contact_email = contact
      else if (contact) payload.contact_phone = contact
      void api('/api/v1/im/offline-message', {
        method: 'POST',
        headers: { Authorization: `Bearer ${guestToken}` },
        body: JSON.stringify(payload),
      })
        .then((r) => {
          if (r.code === 200) {
            if (contentEl) contentEl.value = ''
            offlineBox?.classList.remove('is-open')
            if (offlineToggle) offlineToggle.textContent = '📝 离线留言'
            appendNotice('离线留言已提交，客服上线后将尽快与您联系')
          } else {
            appendNotice(r.message || '提交失败')
          }
        })
        .catch(() => appendNotice('提交失败'))
    }
  }

  if (attachBtn && fileInput) {
    attachBtn.onclick = () => {
      if (!convId || !guestToken) return
      fileInput.click()
    }
    fileInput.onchange = () => {
      const f = fileInput.files?.[0]
      fileInput.value = ''
      uploadAndSendFile(f)
    }
  }

  textInput.addEventListener('input', () => {
    const v = textInput.value || ''
    if (!v.trim()) {
      emitTyping(false, '')
      return
    }
    emitTyping(true, v)
    if (typingOffTimer) clearTimeout(typingOffTimer)
    typingOffTimer = setTimeout(() => emitTyping(false, ''), 2500)
  })

  textInput.addEventListener('paste', (e) => {
    const items = e.clipboardData?.items
    if (!items) return
    for (let i = 0; i < items.length; i += 1) {
      if (items[i].type?.startsWith('image/')) {
        const f = items[i].getAsFile()
        if (f) {
          e.preventDefault()
          uploadAndSendFile(f)
          break
        }
      }
    }
  })

  formEl.onsubmit = (e) => {
    e.preventDefault()
    const v = textInput.value.trim()
    if (!v || !convId) return
    textInput.value = ''
    sendTextMessage(v)
  }

  const onWindowMessage = (ev: MessageEvent) => {
    if (PARENT_ORIGIN && ev.origin !== PARENT_ORIGIN) return
    const data = (ev.data || {}) as Record<string, unknown>
    if (data.type === 'goadmin-im-context' && data.context && typeof data.context === 'object') {
      extraContext = { ...extraContext, ...(data.context as Record<string, unknown>) }
    }
    if (data.type === 'goadmin-im-identify' && data.identity && typeof data.identity === 'object') {
      extraIdentity = data.identity as Record<string, unknown>
    }
    if (data.type === 'goadmin-im-open') {
      parentOpen = true
      unreadCount = 0
      window.parent?.postMessage({ type: 'goadmin-im-unread', count: 0 }, PARENT_ORIGIN || '*')
      markReadUpTo(0)
      void convHandle?.sync().catch(() => {
        /* ignore */
      })
    }
    if (data.type === 'goadmin-im-closed') {
      parentOpen = false
    }
  }
  window.addEventListener('message', onWindowMessage)
  window.parent?.postMessage({ type: 'goadmin-im-need-context' }, PARENT_ORIGIN || '*')

  async function boot(): Promise<void> {
    const cfgRes = await api<WidgetSiteConfig>(
      `/api/v1/im/widget/config?app_key=${encodeURIComponent(APP_KEY)}${
        PARENT_ORIGIN ? `&parent_origin=${encodeURIComponent(PARENT_ORIGIN)}` : ''
      }`,
    )
    if (cfgRes.code !== 200) throw new Error(cfgRes.message || 'config failed')
    const titleEl = elById<HTMLSpanElement>(root, 'title')
    if (titleEl) titleEl.textContent = cfgRes.data?.name || '在线客服'

    let preChatEnabled = false
    if (cfgRes.data?.widget_config) {
      const wcfg = parseContent(cfgRes.data.widget_config)
      if (wcfg && typeof wcfg.primary_color === 'string' && /^#[0-9a-fA-F]{3,8}$/.test(wcfg.primary_color)) {
        root.documentElement.style.setProperty('--primary', wcfg.primary_color)
        root.documentElement.style.setProperty('--primary-grad', wcfg.primary_color)
      }
      if (wcfg?.pre_chat_enabled) preChatEnabled = true
      if (wcfg && Array.isArray(wcfg.quick_questions) && wcfg.quick_questions.length > 0) {
        const qqBox = elById<HTMLDivElement>(root, 'quick-qs')
        if (qqBox) {
          qqBox.classList.add('has-items')
          for (const q of wcfg.quick_questions.slice(0, 6)) {
            const chip = root.createElement('button')
            chip.type = 'button'
            chip.className = 'qq-chip'
            chip.textContent = String(q)
            chip.onclick = () => sendTextMessage(String(q))
            qqBox.appendChild(chip)
          }
        }
      }
    }
    if (cfgRes.data?.in_business_hours === false) {
      const offTip = elById<HTMLParagraphElement>(root, 'offline-tip')
      if (offTip && cfgRes.data.off_notice) offTip.textContent = cfgRes.data.off_notice
      offlineBox?.classList.add('is-open')
      if (offlineToggle) offlineToggle.textContent = '收起离线留言'
    }

    const savedName = localStorage.getItem(`im_display_name_${APP_KEY}`) || ''
    const sessBody: Record<string, unknown> = {
      app_key: APP_KEY,
      guest_key: guestKey || undefined,
      display_name: (extraIdentity?.name as string) || savedName || '网站访客',
      parent_origin: PARENT_ORIGIN || undefined,
    }
    if (extraIdentity?.user_id) {
      sessBody.external_user_id = String(extraIdentity.user_id)
      if (extraIdentity.signature) sessBody.user_signature = String(extraIdentity.signature)
      if (extraIdentity.phone) sessBody.phone = String(extraIdentity.phone)
      if (extraIdentity.email) sessBody.email = String(extraIdentity.email)
    }
    const sessRes = await api<VisitorSessionData>('/api/v1/im/visitor/session', {
      method: 'POST',
      body: JSON.stringify(sessBody),
    })
    if (sessRes.code !== 200 || !sessRes.data) throw new Error(sessRes.message || 'session failed')
    guestToken = sessRes.data.guest_token
    guestKey = sessRes.data.guest_key
    visitorId = Number((sessRes.data as Record<string, unknown>).visitor_id || 0)
    localStorage.setItem(`im_guest_token_${APP_KEY}`, guestToken)
    localStorage.setItem(`im_guest_key_${APP_KEY}`, guestKey)
    if (sessRes.data.welcome_text) notices.push(sessRes.data.welcome_text)

    if (sessRes.data.display_name) {
      const cleanName = sessRes.data.display_name === '网站访客' ? '' : sessRes.data.display_name
      const cname = elById<HTMLInputElement>(root, 'cname')
      const offName = elById<HTMLInputElement>(root, 'off-name')
      const pcName = elById<HTMLInputElement>(root, 'pc-name')
      if (cname) cname.value = cleanName
      if (offName) offName.value = cleanName
      if (pcName) pcName.value = cleanName
      localStorage.setItem(`im_display_name_${APP_KEY}`, sessRes.data.display_name)
    }
    if (sessRes.data.phone) {
      const cphone = elById<HTMLInputElement>(root, 'cphone')
      const offPhone = elById<HTMLInputElement>(root, 'off-phone')
      const pcContact = elById<HTMLInputElement>(root, 'pc-contact')
      if (cphone) cphone.value = sessRes.data.phone
      if (offPhone) offPhone.value = sessRes.data.phone
      if (pcContact) pcContact.value = sessRes.data.phone
    }
    setContactSummary(sessRes.data.display_name, sessRes.data.phone)

    if (
      preChatEnabled &&
      !sessRes.data.phone &&
      !sessRes.data.email &&
      localStorage.getItem(`im_prechat_done_${APP_KEY}`) !== '1'
    ) {
      setPrechatVisible(true)
    }
    const pcSkip = elById<HTMLButtonElement>(root, 'pc-skip')
    if (pcSkip) {
      pcSkip.onclick = () => {
        localStorage.setItem(`im_prechat_done_${APP_KEY}`, '1')
        setPrechatVisible(false)
      }
    }
    const pcSubmit = elById<HTMLButtonElement>(root, 'pc-submit')
    if (pcSubmit) {
      pcSubmit.onclick = () => {
        const pName = (elById<HTMLInputElement>(root, 'pc-name')?.value || '').trim()
        const pContact = (elById<HTMLInputElement>(root, 'pc-contact')?.value || '').trim()
        const pQ = (elById<HTMLTextAreaElement>(root, 'pc-question')?.value || '').trim()
        if (!pName && !pContact) {
          elById<HTMLInputElement>(root, 'pc-name')?.focus()
          return
        }
        const pBody: Record<string, string> = {}
        if (pName) pBody.display_name = pName
        if (pContact.includes('@')) pBody.email = pContact
        else if (pContact) pBody.phone = pContact
        void api<{ visitor?: { display_name?: string; phone?: string } }>('/api/v1/im/visitor/profile', {
          method: 'PUT',
          headers: { Authorization: `Bearer ${guestToken}` },
          body: JSON.stringify(pBody),
        })
          .then((r) => {
            if (r.code === 200 && r.data?.visitor) {
              setContactSummary(r.data.visitor.display_name || pName, r.data.visitor.phone || '')
              if (pName) localStorage.setItem(`im_display_name_${APP_KEY}`, pName)
            }
          })
          .catch(() => {
            /* ignore */
          })
          .finally(() => {
            localStorage.setItem(`im_prechat_done_${APP_KEY}`, '1')
            setPrechatVisible(false)
            if (pQ) sendTextMessage(pQ)
          })
      }
    }

    const convRes = await api<ConversationData>('/api/v1/im/conversations', {
      method: 'POST',
      headers: { Authorization: `Bearer ${guestToken}` },
      body: JSON.stringify({ channel: 'web_widget', context: buildPageContext() }),
    })
    if (convRes.code !== 200 || !convRes.data) throw new Error(convRes.message || 'conv failed')
    convId = convRes.data.public_id
    convStatus = convRes.data.status || ''
    setMeta(`会话 ${convId.slice(0, 8)}…`)
    if (convRes.data.status === 'queued' && (convRes.data.queue_position ?? 0) > 0) {
      notices.push(`正在排队，您前面还有 ${(convRes.data.queue_position ?? 1) - 1} 位`)
    }

    client = createClient({
      resolveUrl: resolveVisitorWsUrl,
      storage: localStorage,
      storagePrefix: `gf_im_widget_${APP_KEY}_`,
      ackTimeoutMs: 5000,
      maxSendRetries: 3,
    })
    convHandle = client.conversation(convId)

    // Hydrate initial history from REST, then subscribe & let SDK sync any newer seq
    const histRes = await api<{ messages?: ImWireMessage[]; conversation?: ConversationData }>(
      `/api/v1/im/conversations/${convId}/messages`,
      { headers: { Authorization: `Bearer ${guestToken}` } },
    )
    if (histRes.code === 200 && histRes.data) {
      agentReadSeq = histRes.data.conversation?.agent_last_read_seq || 0
      agentDeliveredSeq = histRes.data.conversation?.agent_last_delivered_seq || 0
      convHandle.setReadCursors(agentReadSeq, histRes.data.conversation?.visitor_last_read_seq || 0)
      convHandle.setDeliveryCursors(agentDeliveredSeq, histRes.data.conversation?.visitor_last_delivered_seq || 0)
      convHandle.seedMessages(histRes.data.messages || [])
      markReadUpTo(0)
      if (histRes.data.conversation?.status === 'closed' && !histRes.data.conversation.rating_score) {
        showRating()
      }
    }
    renderTimeline()

    client.on('state', (st) => {
      paintMetaForState(st)
      if (st === 'connected') {
        window.parent?.postMessage({ type: 'goadmin-im-ready' }, PARENT_ORIGIN || '*')
      }
    })

    convHandle.on('messages', () => renderTimeline())
    convHandle.on('pending', () => renderTimeline())
    convHandle.on('read', (rc) => {
      if (rc.agentLastReadSeq > agentReadSeq) {
        agentReadSeq = rc.agentLastReadSeq
        renderTimeline()
      }
    })
    convHandle.on('delivered', (dc) => {
      if (dc.agentLastDeliveredSeq > agentDeliveredSeq) {
        agentDeliveredSeq = dc.agentLastDeliveredSeq
        renderTimeline()
      }
    })
    convHandle.on('call', (ev: CallEvent) => {
      if (ev.event === 'invite' && ev.caller_role !== 'visitor') {
        activeCall = { callId: ev.call_id, media: ev.media || 'audio', incoming: true, connected: false }
        paintCallBanner()
      } else if (ev.event === 'accept' && activeCall && activeCall.callId === ev.call_id) {
        activeCall = { ...activeCall, connected: true }
        paintCallBanner()
      } else if ((ev.event === 'reject' || ev.event === 'hangup') && activeCall && activeCall.callId === ev.call_id) {
        activeCall = null
        paintCallBanner()
        appendNotice(ev.event === 'reject' ? '对方已拒接通话' : '通话已结束')
      }
    })
    convHandle.on('botStream', (st) => {
      currentStream = { typing: st.typing, text: st.text }
      renderTimeline()
    })
    convHandle.on('typing', (st) => {
      if (st.sender !== 'agent') return
      typingBar.style.display = st.typing ? 'block' : 'none'
      if (agentTypingTimer) clearTimeout(agentTypingTimer)
      if (st.typing) {
        agentTypingTimer = setTimeout(() => {
          typingBar.style.display = 'none'
        }, 4000)
      }
    })
    convHandle.on('message', (m) => {
      if (m.visibility === 'internal' || m.sender_type === 'visitor') return
      if (m.sender_type === 'agent') typingBar.style.display = 'none'
      convHandle?.ackDelivered(m.seq)
      if (parentOpen) {
        markReadUpTo(m.seq)
      } else {
        unreadCount += 1
        const parsed = parseContent(m.content)
        const preview = String(parsed?.text || parsed?.title || '收到一条新回复')
        window.parent?.postMessage(
          { type: 'goadmin-im-unread', count: unreadCount, preview },
          PARENT_ORIGIN || '*',
        )
      }
    })
    convHandle.on('updated', (data) => {
      if (typeof data.status === 'string') {
        convStatus = data.status
        setMeta(`会话 ${convId.slice(0, 8)}… · ${convStatus}`)
        if (convStatus === 'closed' && !data.rating_score) {
          showRating()
        }
      }
    })

    convHandle.subscribe()
    await client.connect()
  }

  void boot().catch((err: unknown) => {
    setMeta(`启动失败：${err instanceof Error ? err.message : String(err)}`)
  })

  return {
    destroy: () => {
      window.removeEventListener('message', onWindowMessage)
      if (agentTypingTimer) clearTimeout(agentTypingTimer)
      if (typingOffTimer) clearTimeout(typingOffTimer)
      client?.close()
    },
  }
}

/** Auto-boot when loaded inside `/im/widget/frame.html`. */
export function bootFrameWidget(): void {
  const params = new URLSearchParams(location.search)
  const initialContext: Record<string, unknown> = {}
  const pageUrl = params.get('page_url')
  const pageTitle = params.get('page_title')
  const referrer = params.get('referrer')
  const parentOrigin = params.get('parent_origin') || ''
  if (pageUrl) initialContext.page_url = pageUrl
  if (pageTitle) initialContext.page_title = pageTitle
  if (referrer) initialContext.referrer = referrer
  if (parentOrigin) initialContext.parent_origin = parentOrigin

  mountWidget(document, {
    appKey: params.get('app_key') || 'demo',
    parentOrigin,
    initialContext,
  })
}

if (typeof document !== 'undefined' && document.getElementById('goadmin-im-widget-root')) {
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', () => bootFrameWidget(), { once: true })
  } else {
    bootFrameWidget()
  }
}
