export interface HighlightSegment {
  text: string
  matched: boolean
}

function escapeRegExp(str: string): string {
  return str.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

/** Splits text into plain and matched segments using longest-term-first matching. */
export function splitHighlightedSegments(text: string, terms?: string[]): HighlightSegment[] {
  if (!text) return []
  const normalized = Array.from(
    new Set(
      (terms ?? [])
        .map((item) => item.trim())
        .filter((item) => item.length >= 2),
    ),
  ).sort((a, b) => b.length - a.length)

  if (normalized.length === 0) {
    return [{ text, matched: false }]
  }

  const pattern = new RegExp(`(${normalized.map(escapeRegExp).join('|')})`, 'gi')
  const parts = text.split(pattern)
  const termSet = new Set(normalized.map((item) => item.toLowerCase()))
  const segments: HighlightSegment[] = []
  for (const part of parts) {
    if (!part) continue
    segments.push({
      text: part,
      matched: termSet.has(part.toLowerCase()),
    })
  }
  return segments
}
