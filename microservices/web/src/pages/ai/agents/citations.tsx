import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Space, Tag, Typography } from 'antd'
import { BookOutlined, DownOutlined, UpOutlined } from '@ant-design/icons'
import { HighlightedText } from '@/components/common/HighlightedText'
import type { CitationMatchKind, ExtractedCitationSummary } from './citation-utils'

const matchKindColor: Record<CitationMatchKind, string> = {
  hybrid: 'purple',
  vector: 'blue',
  keyword: 'gold',
  document: 'cyan',
  saved: 'green',
}

export default function AgentCitationsPanel({ summary }: { summary: ExtractedCitationSummary }) {
  const { t } = useTranslation()
  const [expandedKeys, setExpandedKeys] = useState<Record<string, boolean>>({})

  if (summary.citations.length === 0) return null

  const toggleExpand = (key: string) => {
    setExpandedKeys((prev) => ({ ...prev, [key]: !prev[key] }))
  }

  const kindText = (kind: CitationMatchKind) => {
    switch (kind) {
      case 'hybrid': return t('混合 RRF')
      case 'vector': return t('向量')
      case 'keyword': return t('关键词')
      case 'saved': return t('知识库写入')
      default: return t('文档读取')
    }
  }

  const modeLabel = summary.degraded
    ? t('关键词降级检索')
    : summary.effective_mode === 'hybrid'
      ? t('混合召回 RRF')
      : summary.effective_mode === 'vector'
        ? t('向量检索')
        : summary.effective_mode === 'keyword'
          ? t('关键词检索')
          : null

  return (
    <div className="agent-citations-panel" data-testid="agent-citations-panel">
      <div className="agent-citations-head">
        <Space size={8} wrap>
          <BookOutlined />
          <Typography.Text strong>
            {t('知识库引用溯源 ({{n}})', { n: summary.citations.length })}
          </Typography.Text>
          {modeLabel && (
            <Tag color={summary.degraded ? 'warning' : 'processing'}>
              {modeLabel}
            </Tag>
          )}
        </Space>
      </div>
      <div className="agent-citations-list">
        {summary.citations.map((item, idx) => {
          const isExpanded = expandedKeys[item.key] ?? (idx === 0 && Boolean(item.snippet))
          return (
            <div key={item.key} className="agent-citation-card" data-testid="agent-citation-item">
              <div className="agent-citation-row">
                <Space size={[6, 6]} wrap>
                  <Tag color={matchKindColor[item.match_type] ?? 'cyan'}>{kindText(item.match_type)}</Tag>
                  <Typography.Text code>{item.citation}</Typography.Text>
                  {item.referenced_in_output && (
                    <Tag color="success">{t('回答已引用')}</Tag>
                  )}
                  {typeof item.score === 'number' && (
                    <Tag>{t('相关度 {{p}}%', { p: Math.round(Math.max(0, Math.min(1, item.score)) * 100) })}</Tag>
                  )}
                </Space>
                {item.snippet && (
                  <Button
                    type="link"
                    size="small"
                    icon={isExpanded ? <UpOutlined /> : <DownOutlined />}
                    onClick={() => toggleExpand(item.key)}
                  >
                    {isExpanded ? t('收起片段') : t('查看片段')}
                  </Button>
                )}
              </div>
              {isExpanded && item.snippet && (
                <div className="agent-citation-snippet">
                  <HighlightedText text={item.snippet} terms={item.matched_terms} />
                </div>
              )}
              {isExpanded && item.matched_terms && item.matched_terms.length > 0 && (
                <Space size={[4, 4]} wrap style={{ marginTop: 6 }}>
                  {item.matched_terms.map((term) => (
                    <Tag key={term} style={{ marginInlineEnd: 0 }}>{term}</Tag>
                  ))}
                </Space>
              )}
            </div>
          )
        })}
      </div>
    </div>
  )
}
