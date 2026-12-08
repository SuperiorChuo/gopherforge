import type { ReactNode } from 'react'
import { splitHighlightedSegments } from './highlight-utils'

export function HighlightedText({
  text,
  terms,
}: {
  text: string
  terms?: string[]
}): ReactNode {
  const segments = splitHighlightedSegments(text, terms)
  if (segments.length === 0) return null
  return (
    <>
      {segments.map((seg, idx) => (seg.matched ? (
        <mark key={idx} className="ai-kb-highlight">
          {seg.text}
        </mark>
      ) : (
        <span key={idx}>{seg.text}</span>
      )))}
    </>
  )
}
