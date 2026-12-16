/**
 * Pure TypeScript search, pinyin matching, permission-gated entity aggregation,
 * and deduplication helpers for the global CommandPalette (⌘K).
 *
 * Kept free of React/DOM/Axios runtime imports so Node unit tests can import
 * and exercise it directly with `--experimental-strip-types`.
 */

export type CommandEntityType =
  | 'ticket'
  | 'user'
  | 'bpm_task'
  | 'bpm_instance'
  | 'ai_agent'
  | 'ai_kb'
  | 'im_conversation'

export interface CommandEntityHit {
  id: string
  entityType: CommandEntityType
  label: string
  sublabel?: string
  path: string
}

export interface CommandEntityPermissions {
  tickets: boolean
  users: boolean
  bpmTasks: boolean
  bpmInstances: boolean
  /** True only for platform admins; non-admins query listMyInstances instead of listAllInstances (avoids 403). */
  bpmAllInstances: boolean
  aiAgents: boolean
  aiKb: boolean
  imConversations: boolean
}

export interface SilentRequestConfig {
  silent?: boolean
  signal?: AbortSignal
}

export interface SearchableTicket {
  id: number
  ticket_no: string
  title: string
  status?: string
}

export interface SearchableUser {
  id: number
  username: string
  nickname?: string
}

export interface SearchableBpmTask {
  id: number
  instance_id: number
  node_name: string
  instance_title?: string
  initiator_name?: string
  biz_type?: string
  biz_id?: string
}

export interface SearchableBpmInstance {
  id: number
  title: string
  definition_key?: string
  biz_type?: string
  biz_id?: string
  status?: string
  current_node_name?: string
  initiator_name?: string
}

export interface SearchableAgentDefinition {
  id: number
  agent_key: string
  name: string
  description?: string
  status?: string
}

export interface SearchableKbDocument {
  id: number
  title: string
  source_type?: string
  status?: string
}

export interface SearchableImConversation {
  id: number
  public_id: string
  visitor_id: number
  visitor_name?: string
  visitor_phone?: string
  visitor_tags?: string
  status?: string
  summary?: string
  last_message_preview?: string
}

export interface SearchableImMessageHit {
  id: number
  conversation_public_id: string
  conversation_status?: string
  content: string
}

export interface CommandEntityFetchers {
  listTickets: (
    params: { keyword: string; page: number; page_size: number },
    config?: { silent?: boolean },
  ) => Promise<{ list?: SearchableTicket[] } | null | undefined>
  getUserList: (
    params: { keyword: string; page: number; page_size: number },
    config?: { silent?: boolean },
  ) => Promise<{ list?: SearchableUser[] } | null | undefined>
  listTodoTasks: (
    params: { keyword: string; page: number; page_size: number },
    config?: SilentRequestConfig,
  ) => Promise<{ list?: SearchableBpmTask[] } | null | undefined>
  listAllInstances: (
    params: { keyword: string; page: number; page_size: number },
    config?: SilentRequestConfig,
  ) => Promise<{ list?: SearchableBpmInstance[] } | null | undefined>
  listMyInstances: (
    params: { page: number; page_size: number },
    config?: SilentRequestConfig,
  ) => Promise<{ list?: SearchableBpmInstance[] } | null | undefined>
  listAgentDefinitions: (
    params: { page: number; page_size: number },
    config?: SilentRequestConfig,
  ) => Promise<{ list?: SearchableAgentDefinition[] } | null | undefined>
  getKbDocuments: (
    params: { keyword: string; page: number; page_size: number },
    config?: SilentRequestConfig,
  ) => Promise<{ list?: SearchableKbDocument[] } | null | undefined>
  listAgentConversations: (
    scope: 'all',
    skillGroupId: undefined,
    config?: SilentRequestConfig,
  ) => Promise<{ list?: SearchableImConversation[] } | null | undefined>
  searchImMessages: (
    keyword: string,
    limit: number,
    config?: SilentRequestConfig,
  ) => Promise<{ list?: SearchableImMessageHit[] } | null | undefined>
}

// 利用原生 Intl/localeCompare 中文拼音排序边界获取每个汉字的拼音首字母（零第三方依赖）
const PY_BOUNDS: Array<[string, string]> = [
  ['a', '阿'], ['b', '芭'], ['c', '擦'], ['d', '搭'], ['e', '蛾'], ['f', '发'],
  ['g', '噶'], ['h', '哈'], ['j', '击'], ['k', '喀'], ['l', '垃'], ['m', '妈'],
  ['n', '拿'], ['o', '哦'], ['p', '啪'], ['q', '期'], ['r', '然'], ['s', '撒'],
  ['t', '塌'], ['w', '挖'], ['x', '昔'], ['y', '压'], ['z', '匝'],
]

function charPinyinInitial(ch: string): string {
  if (/^[a-zA-Z0-9]$/.test(ch)) return ch.toLowerCase()
  if (ch < '\u4e00' || ch > '\u9fff') return ''
  for (let i = PY_BOUNDS.length - 1; i >= 0; i -= 1) {
    if (ch.localeCompare(PY_BOUNDS[i][1], 'zh-CN-u-co-pinyin') >= 0) {
      return PY_BOUNDS[i][0]
    }
  }
  return ''
}

export function pinyinInitials(text: string): string {
  let out = ''
  for (const ch of text) {
    out += charPinyinInitial(ch)
  }
  return out
}

export function fuzzyMatch(haystack: string, initials: string, q: string): boolean {
  if (haystack.includes(q) || initials.includes(q)) return true
  // 顺序子序列匹配（如 "gd" 命中 "工单中心"，"sp" 命中 "审批待办"）
  let qi = 0
  for (let i = 0; i < initials.length && qi < q.length; i += 1) {
    if (initials[i] === q[qi]) qi += 1
  }
  return qi === q.length && q.length >= 2
}

export function matchesQuery(
  fields: Array<string | number | undefined | null>,
  normalizedQuery: string,
): boolean {
  const joined = fields
    .filter((v): v is string | number => v !== undefined && v !== null && String(v).trim() !== '')
    .map((v) => String(v))
    .join(' ')
  if (!joined) return false
  const hay = joined.toLowerCase()
  if (hay.includes(normalizedQuery)) return true
  return fuzzyMatch(hay, pinyinInitials(joined), normalizedQuery)
}

export function extractImMessageText(raw: string): string {
  const trimmed = raw.trim()
  if (trimmed.startsWith('{')) {
    try {
      const parsed = JSON.parse(trimmed) as { text?: unknown }
      if (typeof parsed?.text === 'string') return parsed.text.trim()
    } catch {
      // fall back to raw string
    }
  }
  return trimmed
}

function truncateText(text: string | undefined, maxLen = 48): string | undefined {
  const trimmed = text?.trim()
  if (!trimmed) return undefined
  return trimmed.length > maxLen ? `${trimmed.slice(0, maxLen)}…` : trimmed
}

export function hasAnyEntitySearchPermission(perms: CommandEntityPermissions): boolean {
  return (
    perms.tickets ||
    perms.users ||
    perms.bpmTasks ||
    perms.bpmInstances ||
    perms.aiAgents ||
    perms.aiKb ||
    perms.imConversations
  )
}

const DEFAULT_PAGE_SIZE = 5
const CLIENT_FILTER_PAGE_SIZE = 20
const AGENT_LIST_PAGE_SIZE = 50

export async function searchCommandEntities(opts: {
  query: string
  signal?: AbortSignal
  permissions: CommandEntityPermissions
  fetchers: CommandEntityFetchers
  visitorFallbackLabel?: string
  pageSize?: number
}): Promise<CommandEntityHit[]> {
  const trimmedQuery = opts.query.trim()
  const pageSize = opts.pageSize ?? DEFAULT_PAGE_SIZE
  const { signal, permissions, fetchers } = opts
  if (trimmedQuery.length < 2 || signal?.aborted || !hasAnyEntitySearchPermission(permissions)) {
    return []
  }

  const normalizedQuery = trimmedQuery.toLowerCase()
  const silentCfg: SilentRequestConfig = signal ? { silent: true, signal } : { silent: true }

  const [
    tkRes,
    userRes,
    bpmTaskRes,
    bpmInstRes,
    agentRes,
    kbRes,
    imConvRes,
    imMsgRes,
  ] = await Promise.allSettled([
    permissions.tickets
      ? fetchers.listTickets({ keyword: trimmedQuery, page: 1, page_size: pageSize }, { silent: true })
      : Promise.resolve(null),
    permissions.users
      ? fetchers.getUserList({ keyword: trimmedQuery, page: 1, page_size: pageSize }, { silent: true })
      : Promise.resolve(null),
    permissions.bpmTasks
      ? fetchers.listTodoTasks({ keyword: trimmedQuery, page: 1, page_size: CLIENT_FILTER_PAGE_SIZE }, silentCfg)
      : Promise.resolve(null),
    permissions.bpmInstances
      ? permissions.bpmAllInstances
        ? fetchers.listAllInstances({ keyword: trimmedQuery, page: 1, page_size: pageSize }, silentCfg)
        : fetchers.listMyInstances({ page: 1, page_size: CLIENT_FILTER_PAGE_SIZE }, silentCfg)
      : Promise.resolve(null),
    permissions.aiAgents
      ? fetchers.listAgentDefinitions({ page: 1, page_size: AGENT_LIST_PAGE_SIZE }, silentCfg)
      : Promise.resolve(null),
    permissions.aiKb
      ? fetchers.getKbDocuments({ keyword: trimmedQuery, page: 1, page_size: pageSize }, silentCfg)
      : Promise.resolve(null),
    permissions.imConversations
      ? fetchers.listAgentConversations('all', undefined, silentCfg)
      : Promise.resolve(null),
    permissions.imConversations
      ? fetchers.searchImMessages(trimmedQuery, pageSize, silentCfg)
      : Promise.resolve(null),
  ])

  if (signal?.aborted) return []

  const hits: CommandEntityHit[] = []

  // 1. Tickets
  if (tkRes.status === 'fulfilled' && tkRes.value?.list) {
    for (const tk of tkRes.value.list.slice(0, pageSize)) {
      hits.push({
        id: `entity-ticket-${tk.id}`,
        entityType: 'ticket',
        label: `${tk.ticket_no} · ${tk.title}`,
        path: `/ticket?id=${tk.id}`,
      })
    }
  }

  // 2. Users
  if (userRes.status === 'fulfilled' && userRes.value?.list) {
    for (const u of userRes.value.list.slice(0, pageSize)) {
      const name = u.nickname || u.username
      hits.push({
        id: `entity-user-${u.id}`,
        entityType: 'user',
        label: `${name} (${u.username})`,
        path: `/system/user?keyword=${encodeURIComponent(u.username)}`,
      })
    }
  }

  // 3. BPM Pending Tasks (backend listTodoTasks returns current user's pending tasks without server-side keyword filter)
  if (bpmTaskRes.status === 'fulfilled' && bpmTaskRes.value?.list) {
    const matchedTasks = bpmTaskRes.value.list
      .filter((task) =>
        matchesQuery(
          [task.instance_title, task.node_name, task.initiator_name, task.biz_type, task.biz_id, `#${task.id}`],
          normalizedQuery,
        ),
      )
      .slice(0, pageSize)
    for (const task of matchedTasks) {
      const title = task.instance_title?.trim() || `#${task.instance_id}`
      hits.push({
        id: `entity-bpm-task-${task.id}`,
        entityType: 'bpm_task',
        label: title,
        sublabel: truncateText(task.node_name),
        path: `/bpm/tasks?taskId=${task.id}`,
      })
    }
  }

  // 4. BPM Instances (platform admin uses server-side keyword search; normal user filters own initiated instances)
  if (bpmInstRes.status === 'fulfilled' && bpmInstRes.value?.list) {
    const rawInstances = bpmInstRes.value.list
    const matchedInstances = permissions.bpmAllInstances
      ? rawInstances.slice(0, pageSize)
      : rawInstances
          .filter((inst) =>
            matchesQuery(
              [
                inst.title,
                inst.definition_key,
                inst.biz_type,
                inst.biz_id,
                inst.current_node_name,
                inst.initiator_name,
                `#${inst.id}`,
              ],
              normalizedQuery,
            ),
          )
          .slice(0, pageSize)
    for (const inst of matchedInstances) {
      hits.push({
        id: `entity-bpm-instance-${inst.id}`,
        entityType: 'bpm_instance',
        label: inst.title || `#${inst.id}`,
        sublabel: truncateText(inst.current_node_name || inst.definition_key),
        path: `/bpm/instances?id=${inst.id}`,
      })
    }
  }

  // 5. AI Agents (backend lists paginated definitions; filter client-side by name / key / description)
  if (agentRes.status === 'fulfilled' && agentRes.value?.list) {
    const matchedAgents = agentRes.value.list
      .filter((ag) => matchesQuery([ag.name, ag.agent_key, ag.description], normalizedQuery))
      .slice(0, pageSize)
    for (const ag of matchedAgents) {
      hits.push({
        id: `entity-ai-agent-${ag.id}`,
        entityType: 'ai_agent',
        label: ag.name,
        sublabel: truncateText(ag.description || ag.agent_key),
        path: '/ai/agents',
      })
    }
  }

  // 6. AI Knowledge Base Documents (server-side keyword filtered)
  if (kbRes.status === 'fulfilled' && kbRes.value?.list) {
    for (const doc of kbRes.value.list.slice(0, pageSize)) {
      hits.push({
        id: `entity-ai-kb-${doc.id}`,
        entityType: 'ai_kb',
        label: doc.title,
        sublabel: truncateText(doc.source_type),
        path: `/ai/knowledge?keyword=${encodeURIComponent(doc.title)}`,
      })
    }
  }

  // 7. IM Customer Service Conversations (merge conversation metadata match + message text search, deduped by public_id)
  if (permissions.imConversations) {
    const visitorFallback = opts.visitorFallbackLabel || 'Visitor'
    const allConvs = imConvRes.status === 'fulfilled' && imConvRes.value?.list ? imConvRes.value.list : []
    const convByPublicId = new Map<string, SearchableImConversation>()
    for (const cv of allConvs) {
      if (cv.public_id) convByPublicId.set(cv.public_id, cv)
    }

    const seenPublicIds = new Set<string>()
    let imCount = 0

    for (const cv of allConvs) {
      if (imCount >= pageSize) break
      if (!cv.public_id || seenPublicIds.has(cv.public_id)) continue
      if (
        matchesQuery(
          [
            cv.visitor_name,
            cv.visitor_phone,
            cv.visitor_tags,
            cv.public_id,
            cv.summary,
            cv.last_message_preview,
          ],
          normalizedQuery,
        )
      ) {
        seenPublicIds.add(cv.public_id)
        imCount += 1
        hits.push({
          id: `entity-im-conv-${cv.public_id}`,
          entityType: 'im_conversation',
          label: cv.visitor_name?.trim() || `${visitorFallback} #${cv.visitor_id}`,
          sublabel: truncateText(cv.last_message_preview || cv.summary || cv.public_id.slice(0, 8)),
          path: `/im/desk?cid=${encodeURIComponent(cv.public_id)}`,
        })
      }
    }

    if (imCount < pageSize && imMsgRes.status === 'fulfilled' && imMsgRes.value?.list) {
      for (const msg of imMsgRes.value.list) {
        if (imCount >= pageSize) break
        const cid = msg.conversation_public_id
        if (!cid || seenPublicIds.has(cid)) continue
        seenPublicIds.add(cid)
        imCount += 1
        const conv = convByPublicId.get(cid)
        const label =
          conv?.visitor_name?.trim() ||
          (conv ? `${visitorFallback} #${conv.visitor_id}` : `${visitorFallback} #${cid.slice(0, 8)}`)
        hits.push({
          id: `entity-im-conv-${cid}`,
          entityType: 'im_conversation',
          label,
          sublabel: truncateText(extractImMessageText(msg.content)),
          path: `/im/desk?cid=${encodeURIComponent(cid)}`,
        })
      }
    }
  }

  return hits
}
