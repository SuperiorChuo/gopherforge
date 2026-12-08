import type { AiKbMatchType, AiKbSearchMode } from '@/types'

export interface ToolCallLike {
  tool_name: string
  status: string
  result: unknown
}

export type CitationMatchKind = AiKbMatchType | 'document' | 'saved'

export interface ExtractedCitation {
  key: string
  document_id: number
  title: string
  chunk_index?: number
  score?: number
  match_type: CitationMatchKind
  citation: string
  snippet: string
  matched_terms?: string[]
  referenced_in_output: boolean
}

export interface ExtractedCitationSummary {
  citations: ExtractedCitation[]
  search_mode?: AiKbSearchMode
  effective_mode?: AiKbSearchMode
  degraded?: boolean
  degraded_reason?: string
}

const CITATION_TAG_RE = /\[Doc#(\d+)(?:\s*·\s*([^\]·]+))?(?:\s*·\s*#(\d+))?\]/g

function asRecord(val: unknown): Record<string, unknown> | null {
  if (!val || typeof val !== 'object' || Array.isArray(val)) return null
  return val as Record<string, unknown>
}

function asPositiveInt(val: unknown): number | undefined {
  if (typeof val === 'number' && Number.isFinite(val) && val > 0) return Math.floor(val)
  return undefined
}

function asNonNegInt(val: unknown): number | undefined {
  if (typeof val === 'number' && Number.isFinite(val) && val >= 0) return Math.floor(val)
  return undefined
}

function asStringArray(val: unknown): string[] | undefined {
  if (!Array.isArray(val)) return undefined
  const out = val.filter((v): v is string => typeof v === 'string' && v.trim().length > 0)
  return out.length > 0 ? out : undefined
}

function formatCitationTag(docID: number, title: string, chunkIndex?: number): string {
  const cleanTitle = title.trim() || `#${docID}`
  return chunkIndex === undefined
    ? `[Doc#${docID} · ${cleanTitle}]`
    : `[Doc#${docID} · ${cleanTitle} · #${chunkIndex}]`
}

function normalizeMatchKind(raw: unknown, fallback: CitationMatchKind): CitationMatchKind {
  if (raw === 'hybrid' || raw === 'vector' || raw === 'keyword') return raw
  return fallback
}

function normalizeMode(raw: unknown): AiKbSearchMode | undefined {
  if (raw === 'hybrid' || raw === 'vector' || raw === 'keyword') return raw
  return undefined
}

/**
 * Extracts structured KB provenance citations from succeeded Agent tool calls
 * (`knowledge_search`, `kb_get_document`, `kb_save_document`) and correlates
 * inline `[Doc#...]` references emitted in the final response.
 */
export function extractRunCitations(
  toolCalls: ToolCallLike[] | undefined,
  output: string | undefined,
): ExtractedCitationSummary {
  const byKey = new Map<string, ExtractedCitation>()
  let searchMode: AiKbSearchMode | undefined
  let effectiveMode: AiKbSearchMode | undefined
  let degraded = false
  let degradedReason: string | undefined

  const upsert = (item: Omit<ExtractedCitation, 'referenced_in_output'>) => {
    const existing = byKey.get(item.key)
    if (!existing) {
      byKey.set(item.key, { ...item, referenced_in_output: false })
      return
    }
    if ((item.score ?? 0) > (existing.score ?? 0) || (!existing.snippet && item.snippet)) {
      byKey.set(item.key, {
        ...existing,
        ...item,
        snippet: item.snippet || existing.snippet,
        matched_terms: item.matched_terms ?? existing.matched_terms,
        referenced_in_output: existing.referenced_in_output,
      })
    }
  }

  for (const call of toolCalls ?? []) {
    if (call.status !== 'succeeded') continue
    const rec = asRecord(call.result)
    if (!rec) continue

    if (call.tool_name === 'knowledge_search') {
      searchMode = normalizeMode(rec.mode) ?? searchMode
      effectiveMode = normalizeMode(rec.effective_mode) ?? effectiveMode
      if (rec.degraded === true) {
        degraded = true
        if (typeof rec.degraded_reason === 'string' && rec.degraded_reason) {
          degradedReason = rec.degraded_reason
        }
      }
      const queryTerms = asStringArray(rec.terms)
      const list = Array.isArray(rec.citations) && rec.citations.length > 0
        ? rec.citations
        : Array.isArray(rec.matches)
          ? rec.matches
          : []
      for (const rawItem of list) {
        const item = asRecord(rawItem)
        if (!item) continue
        const docID = asPositiveInt(item.document_id)
        if (!docID) continue
        const chunkIdx = asNonNegInt(item.chunk_index) ?? 0
        const title = typeof item.title === 'string' ? item.title : `#${docID}`
        const snippet = typeof item.snippet === 'string' && item.snippet
          ? item.snippet
          : typeof item.content === 'string'
            ? item.content.slice(0, 220)
            : ''
        const citation = typeof item.citation === 'string' && item.citation
          ? item.citation
          : formatCitationTag(docID, title, chunkIdx)
        upsert({
          key: `${docID}:${chunkIdx}`,
          document_id: docID,
          title,
          chunk_index: chunkIdx,
          score: typeof item.score === 'number' ? item.score : undefined,
          match_type: normalizeMatchKind(item.match_type, effectiveMode ?? 'hybrid'),
          citation,
          snippet,
          matched_terms: asStringArray(item.matched_terms) ?? queryTerms,
        })
      }
    } else if (call.tool_name === 'kb_get_document') {
      const docID = asPositiveInt(rec.id) ?? asPositiveInt(rec.document_id)
      if (!docID) continue
      const title = typeof rec.title === 'string' ? rec.title : `#${docID}`
      const content = typeof rec.content === 'string' ? rec.content.trim() : ''
      upsert({
        key: `${docID}:doc`,
        document_id: docID,
        title,
        match_type: 'document',
        citation: formatCitationTag(docID, title),
        snippet: content.length > 220 ? `${content.slice(0, 220)}…` : content,
      })
    } else if (call.tool_name === 'kb_save_document' && rec.saved === true) {
      const docID = asPositiveInt(rec.document_id)
      if (!docID) continue
      const title = typeof rec.title === 'string' ? rec.title : `#${docID}`
      upsert({
        key: `${docID}:saved`,
        document_id: docID,
        title,
        match_type: 'saved',
        citation: formatCitationTag(docID, title),
        snippet: '',
      })
    }
  }

  const text = output ?? ''
  if (text) {
    CITATION_TAG_RE.lastIndex = 0
    for (const match of text.matchAll(CITATION_TAG_RE)) {
      const docID = Number(match[1])
      if (!Number.isFinite(docID) || docID <= 0) continue
      const chunkIdx = match[3] !== undefined ? Number(match[3]) : undefined
      let matchedAny = false
      for (const item of byKey.values()) {
        if (item.document_id === docID && (chunkIdx === undefined || item.chunk_index === chunkIdx)) {
          item.referenced_in_output = true
          matchedAny = true
        }
      }
      if (!matchedAny) {
        const title = match[2]?.trim() || `#${docID}`
        const key = `${docID}:${chunkIdx ?? 'ref'}`
        byKey.set(key, {
          key,
          document_id: docID,
          title,
          chunk_index: chunkIdx,
          match_type: 'document',
          citation: match[0],
          snippet: '',
          referenced_in_output: true,
        })
      }
    }
  }

  return {
    citations: Array.from(byKey.values()),
    search_mode: searchMode,
    effective_mode: effectiveMode,
    degraded,
    degraded_reason: degradedReason,
  }
}
