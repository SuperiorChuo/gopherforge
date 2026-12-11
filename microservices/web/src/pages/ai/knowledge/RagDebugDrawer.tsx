import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Drawer, Form, Input, InputNumber, Select, Space, Switch, Tag, Typography } from 'antd'
import { ExperimentOutlined, ThunderboltOutlined } from '@ant-design/icons'
import { message } from '@/utils/feedback'
import * as AiAPI from '@/api/ai'
import type { AiKbCollection, AiKbDebugRetrievalResponse } from '@/types'
import { HighlightedText } from '@/components/common/HighlightedText'
import GlassEmpty from '@/components/common/GlassEmpty'

const { Text } = Typography

interface RagDebugDrawerProps {
  open: boolean
  onClose: () => void
  collections: AiKbCollection[]
}

function pctBar(score: number, max = 1): number {
  if (!Number.isFinite(score) || score <= 0) return 0
  return Math.min(100, Math.round((score / max) * 100))
}

export default function RagDebugDrawer({ open, onClose, collections }: RagDebugDrawerProps) {
  const { t } = useTranslation()
  const [form] = Form.useForm()
  const [running, setRunning] = useState(false)
  const [result, setResult] = useState<AiKbDebugRetrievalResponse | null>(null)
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})

  const handleRun = async () => {
    const v = await form.validateFields().catch(() => null)
    if (!v) return
    setRunning(true)
    try {
      const res = await AiAPI.debugKbRetrieval({
        query: String(v.query || '').trim(),
        top_k: v.top_k || 6,
        collection_id: v.collection_id || undefined,
        use_reranker: v.use_reranker,
      })
      setResult(res)
      setExpanded({})
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('召回调试执行失败'))
    } finally {
      setRunning(false)
    }
  }

  return (
    <Drawer
      title={
        <Space size={8}>
          <ExperimentOutlined style={{ color: 'var(--c-primary)' }} />
          <span>{t('RAG 三路召回调试台')}</span>
        </Space>
      }
      open={open}
      onClose={onClose}
      size="min(820px, 100vw)"
      destroyOnHidden
    >
      <Form
        form={form}
        layout="vertical"
        initialValues={{ top_k: 6, use_reranker: true }}
        onFinish={() => void handleRun()}
      >
        <Form.Item
          name="query"
          label={t('调试查询语句')}
          rules={[{ required: true, message: t('请输入调试问题') }]}
        >
          <Input.TextArea rows={2} placeholder={t('输入真实用户提问，对比向量 / 关键词 / RRF 融合 / Rerank 重排得分…')} />
        </Form.Item>
        <Space wrap size={12} align="end" style={{ marginBottom: 14 }}>
          <Form.Item name="collection_id" label={t('限定知识集')} style={{ marginBottom: 0 }}>
            <Select
              allowClear
              placeholder={t('全部知识集')}
              style={{ width: 170 }}
              options={collections.map((c) => ({ value: c.id, label: c.name }))}
            />
          </Form.Item>
          <Form.Item name="top_k" label="Top K" style={{ marginBottom: 0 }}>
            <InputNumber min={1} max={20} style={{ width: 80 }} />
          </Form.Item>
          <Form.Item name="use_reranker" label={t('启用 Rerank')} valuePropName="checked" style={{ marginBottom: 0 }}>
            <Switch />
          </Form.Item>
          <Button type="primary" htmlType="submit" icon={<ThunderboltOutlined />} loading={running}>
            {t('运行召回对比')}
          </Button>
        </Space>
      </Form>

      {result ? (
        <div>
          {result.degraded ? (
            <Alert
              type="warning"
              showIcon
              style={{ marginBottom: 12 }}
              title={t('向量召回已降级为关键词模式（原因：{{r}}）', { r: result.degraded_reason || 'unknown' })}
            />
          ) : null}

          <div className="rag-debug-stage-bar" data-testid="rag-debug-timings">
            <Tag color="blue" variant="filled">{t('总耗时')} {result.timings.total_ms}ms</Tag>
            <Tag color="cyan" variant="filled">{t('关键词召回')} {result.timings.keyword_ms}ms ({result.keyword_count})</Tag>
            <Tag color="purple" variant="filled">Embedding {result.timings.embed_ms}ms</Tag>
            <Tag color="geekblue" variant="filled">{t('向量检索')} {result.timings.vector_ms}ms ({result.vector_count})</Tag>
            {result.reranked ? (
              <Tag color="green" variant="filled">
                Rerank {result.timings.rerank_ms}ms ({result.rerank_model || 'active'})
              </Tag>
            ) : (
              <Tag variant="filled">{t('未重排')}</Tag>
            )}
          </div>

          {result.terms && result.terms.length > 0 && (
            <Space wrap size={4} style={{ marginBottom: 12 }}>
              <Text type="secondary" style={{ fontSize: 12 }}>{t('提取分词')}：</Text>
              {result.terms.map((term) => (
                <Tag key={term} variant="filled">{term}</Tag>
              ))}
            </Space>
          )}

          {result.items.length === 0 ? (
            <GlassEmpty text={t('未召回任何匹配分片，可调整关键词或分块参数')} compact />
          ) : (
            result.items.map((item) => {
              const key = `${item.document_id}:${item.chunk_index}`
              const isOpen = !!expanded[key]
              const rankDelta = item.rrf_rank > 0 && item.rerank_rank > 0 ? item.rrf_rank - item.rerank_rank : 0
              return (
                <div key={key} className="rag-debug-card">
                  <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
                    <Space size={6} wrap>
                      <Tag color="blue" variant="filled">#{item.final_rank}</Tag>
                      <Text strong>{item.title}</Text>
                      <Tag variant="filled">{t('分片 #{{n}}', { n: item.chunk_index })}</Tag>
                      <Tag color={item.match_type === 'hybrid' ? 'purple' : item.match_type === 'vector' ? 'cyan' : 'gold'} variant="filled">
                        {item.match_type}
                      </Tag>
                      {rankDelta !== 0 && (
                        <Tag color={rankDelta > 0 ? 'green' : 'volcano'} variant="filled">
                          Rerank {rankDelta > 0 ? `↑${rankDelta}` : `↓${Math.abs(rankDelta)}`}
                        </Tag>
                      )}
                    </Space>
                    <Text type="secondary" style={{ fontSize: 12 }}>
                      {t('最终分')} {item.final_score.toFixed(4)}
                    </Text>
                  </Space>

                  <div className="rag-score-grid">
                    <div className="rag-score-pill">
                      <div>
                        <Text type="secondary">{t('向量')}</Text>{' '}
                        <strong>{item.vector_rank > 0 ? `#${item.vector_rank}` : '—'}</strong>{' '}
                        <span>{item.vector_score > 0 ? item.vector_score.toFixed(3) : '0'}</span>
                      </div>
                      <div className="rag-score-bar-track">
                        <div className="rag-score-bar-fill" style={{ width: `${pctBar(item.vector_score, 1)}%`, background: '#2563eb' }} />
                      </div>
                    </div>
                    <div className="rag-score-pill">
                      <div>
                        <Text type="secondary">{t('关键词')}</Text>{' '}
                        <strong>{item.keyword_rank > 0 ? `#${item.keyword_rank}` : '—'}</strong>{' '}
                        <span>{item.keyword_score > 0 ? item.keyword_score.toFixed(3) : '0'}</span>
                      </div>
                      <div className="rag-score-bar-track">
                        <div className="rag-score-bar-fill" style={{ width: `${pctBar(item.keyword_score, 1)}%`, background: '#d97706' }} />
                      </div>
                    </div>
                    <div className="rag-score-pill">
                      <div>
                        <Text type="secondary">RRF</Text>{' '}
                        <strong>{item.rrf_rank > 0 ? `#${item.rrf_rank}` : '—'}</strong>{' '}
                        <span>{item.rrf_score > 0 ? item.rrf_score.toFixed(4) : '0'}</span>
                      </div>
                      <div className="rag-score-bar-track">
                        <div className="rag-score-bar-fill" style={{ width: `${pctBar(item.rrf_score, 0.05)}%`, background: '#7c3aed' }} />
                      </div>
                    </div>
                    <div className="rag-score-pill">
                      <div>
                        <Text type="secondary">Rerank</Text>{' '}
                        <strong>{item.rerank_rank > 0 ? `#${item.rerank_rank}` : '—'}</strong>{' '}
                        <span>{item.rerank_score > 0 ? item.rerank_score.toFixed(3) : '—'}</span>
                      </div>
                      <div className="rag-score-bar-track">
                        <div className="rag-score-bar-fill" style={{ width: `${pctBar(item.rerank_score, 1)}%`, background: '#059669' }} />
                      </div>
                    </div>
                  </div>

                  <div style={{ fontSize: 12.5, lineHeight: 1.6 }}>
                    <HighlightedText
                      text={isOpen ? item.content : item.snippet}
                      terms={item.matched_terms?.length ? item.matched_terms : result.terms}
                    />
                  </div>
                  {item.content.length > item.snippet.length && (
                    <Button
                      size="small"
                      type="link"
                      style={{ padding: 0, marginTop: 4 }}
                      onClick={() => setExpanded((prev) => ({ ...prev, [key]: !prev[key] }))}
                    >
                      {isOpen ? t('收起原文') : t('展开完整分片')}
                    </Button>
                  )}
                </div>
              )
            })
          )}
        </div>
      ) : null}
    </Drawer>
  )
}
