import assert from 'node:assert/strict'
import { test } from 'node:test'
import { extractRunCitations } from '../src/pages/ai/agents/citation-utils.ts'
import { splitHighlightedSegments } from '../src/components/common/highlight-utils.ts'

test('extractRunCitations deduplicates, prefers richer hybrid citations, and detects output links', () => {
  const summary = extractRunCitations(
    [
      {
        tool_name: 'knowledge_search',
        status: 'succeeded',
        result: {
          mode: 'hybrid',
          effective_mode: 'keyword',
          degraded: true,
          degraded_reason: 'embed_unsupported',
          terms: ['退款流程', '退款'],
          citations: [
            {
              document_id: 12,
              title: '退款与售后规范',
              chunk_index: 1,
              score: 0.94,
              match_type: 'keyword',
              citation: '[Doc#12 · 退款与售后规范 · #1]',
              snippet: '客户提交退款流程需在 3 个工作日内审核。',
              matched_terms: ['退款流程', '退款'],
            },
          ],
        },
      },
      {
        tool_name: 'kb_get_document',
        status: 'succeeded',
        result: {
          id: 15,
          title: 'SLA 服务等级协议',
          content: '核心工单 15 分钟响应。',
        },
      },
      {
        tool_name: 'kb_save_document',
        status: 'succeeded',
        result: {
          saved: true,
          document_id: 18,
          title: '复盘纪要',
        },
      },
      {
        tool_name: 'knowledge_search',
        status: 'failed',
        result: {
          citations: [{ document_id: 99, title: '不应展示', chunk_index: 0, score: 1 }],
        },
      },
    ],
    '根据 [Doc#12 · 退款与售后规范 · #1] 与 [Doc#21 · 临时口头规则]，退款可在 3 个工作日内完成。',
  )

  assert.equal(summary.search_mode, 'hybrid')
  assert.equal(summary.effective_mode, 'keyword')
  assert.equal(summary.degraded, true)
  assert.equal(summary.citations.length, 4)

  const c12 = summary.citations.find((c) => c.document_id === 12)
  assert.ok(c12)
  assert.equal(c12.referenced_in_output, true)
  assert.equal(c12.match_type, 'keyword')

  const c15 = summary.citations.find((c) => c.document_id === 15)
  assert.ok(c15)
  assert.equal(c15.match_type, 'document')
  assert.equal(c15.referenced_in_output, false)

  const c18 = summary.citations.find((c) => c.document_id === 18)
  assert.ok(c18)
  assert.equal(c18.match_type, 'saved')

  // Unseen inline reference is still surfaced cleanly; failed tool call is ignored.
  assert.ok(summary.citations.some((c) => c.document_id === 21 && c.referenced_in_output))
  assert.equal(summary.citations.some((c) => c.document_id === 99), false)
})

test('splitHighlightedSegments highlights longest matched terms first case-insensitively', () => {
  const segs = splitHighlightedSegments('配置 ERR_TIMEOUT 与退款流程规范说明', ['退款', '退款流程', 'err_timeout'])
  const matched = segs.filter((s) => s.matched).map((s) => s.text)
  assert.deepEqual(matched, ['ERR_TIMEOUT', '退款流程'])
})
