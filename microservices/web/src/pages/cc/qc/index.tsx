import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Table, Button, Space, Card, Input, Form, Modal, Tag, Radio, Select, Progress, Alert, Divider, Typography, Slider,
} from 'antd'
import { message } from '@/utils/feedback'
import {
  ReloadOutlined, PlusOutlined, DeleteOutlined, SafetyCertificateOutlined, FileTextOutlined,
  ProfileOutlined, RobotOutlined, SoundOutlined, SearchOutlined, AuditOutlined, FlagOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import {
  listQcResults, listQcKeywords, createQcKeyword, deleteQcKeyword, getTranscript,
  reEvaluateQc, reviewQcResult, appealQcResult, fetchFsRecordingBlob,
  type QcResult, type QcKeyword, type QcHit, type QcScorecard, type SpeakerAnalysis,
} from '@/api/cc'
import TableToolbar from '@/components/common/TableToolbar'
import TabbedPageShell from '@/components/common/TabbedPageShell'
import TableRowActions from '@/components/common/TableRowActions'
import GlassEmpty from '@/components/common/GlassEmpty'
import { formatDateTime } from '@/utils/format'

function parseHits(raw: string): QcHit[] {
  try {
    const arr = JSON.parse(raw || '[]')
    return Array.isArray(arr) ? arr : []
  } catch {
    return []
  }
}

function parseSpeakerAnalysis(raw?: string): SpeakerAnalysis | null {
  if (!raw) return null
  try {
    const o = JSON.parse(raw) as SpeakerAnalysis
    return o && typeof o === 'object' ? o : null
  } catch {
    return null
  }
}

function formatSec(sec: number): string {
  const s = Math.max(0, Math.floor(sec))
  const m = Math.floor(s / 60)
  const rem = s % 60
  return `${String(m).padStart(2, '0')}:${String(rem).padStart(2, '0')}`
}

function recordingBasename(path?: string): string {
  if (!path) return ''
  const parts = path.split('/')
  return parts[parts.length - 1] || ''
}

const REVIEW_STATUS_META: Record<string, { label: string; color: string }> = {
  unreviewed: { label: '未复核', color: 'default' },
  confirmed: { label: '已确认', color: 'green' },
  adjusted: { label: '已调分', color: 'blue' },
  appealed: { label: '申诉中', color: 'volcano' },
}

const DEFAULT_SCORECARD: QcScorecard = {
  greeting: 25,
  discovery: 25,
  solution: 25,
  compliance: 25,
}

function parseScorecard(raw?: string): QcScorecard {
  if (!raw) return { ...DEFAULT_SCORECARD }
  try {
    const o = JSON.parse(raw) as Partial<QcScorecard>
    if (o && typeof o === 'object' && typeof o.greeting === 'number') {
      return {
        greeting: o.greeting ?? 25,
        discovery: o.discovery ?? 25,
        solution: o.solution ?? 25,
        compliance: o.compliance ?? 25,
      }
    }
  } catch {
    /* ignore */
  }
  return { ...DEFAULT_SCORECARD }
}

// ---- Tab 1：质检结果 ----
function QcResultsTab() {
  const { t } = useTranslation()
  const [list, setList] = useState<QcResult[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)
  const [keyword, setKeyword] = useState('')
  const [scoreBand, setScoreBand] = useState<'all' | 'fail' | 'warn' | 'pass'>('all')
  const [qcModeFilter, setQcModeFilter] = useState<string>('')
  const [reviewStatusFilter, setReviewStatusFilter] = useState<string>('')
  const [reevalId, setReevalId] = useState<string | null>(null)
  // 人工复核打分卡弹窗
  const [reviewing, setReviewing] = useState<QcResult | null>(null)
  const [scorecard, setScorecard] = useState<QcScorecard>({ ...DEFAULT_SCORECARD })
  const [reviewComment, setReviewComment] = useState('')
  const [reviewSaving, setReviewSaving] = useState(false)
  // 坐席申诉弹窗
  const [appealing, setAppealing] = useState<QcResult | null>(null)
  const [appealReason, setAppealReason] = useState('')
  const [appealSaving, setAppealSaving] = useState(false)
  // 查看全文与语义质检详情弹窗
  const [viewing, setViewing] = useState<{
    row: QcResult
    text: string
    hits: QcHit[]
    analysis: SpeakerAnalysis | null
    audioUrl?: string
  } | null>(null)
  const [loadingText, setLoadingText] = useState(false)

  const fetchList = useCallback(async (
    p: number,
    ps: number,
    kw = keyword,
    band = scoreBand,
    mode = qcModeFilter,
    rev = reviewStatusFilter,
  ) => {
    setLoading(true)
    try {
      const params: Parameters<typeof listQcResults>[0] = {
        page: p,
        page_size: ps,
        keyword: kw.trim() || undefined,
        qc_mode: mode || undefined,
        review_status: rev || undefined,
      }
      if (band === 'fail') params.max_score = 59
      else if (band === 'warn') { params.min_score = 60; params.max_score = 79 }
      else if (band === 'pass') params.min_score = 80
      const res = await listQcResults(params)
      setList(res.list ?? [])
      setTotal(res.total ?? 0)
    } catch {
      message.error(t('获取质检结果失败'))
    } finally {
      setLoading(false)
    }
  }, [t, keyword, scoreBand, qcModeFilter, reviewStatusFilter])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void fetchList(page, pageSize)
    })
    return () => {
      active = false
    }
  }, [fetchList, page, pageSize])

  const closeViewing = () => {
    if (viewing?.audioUrl) URL.revokeObjectURL(viewing.audioUrl)
    setViewing(null)
  }

  const handleViewText = async (row: QcResult) => {
    setLoadingText(true)
    try {
      const tr = await getTranscript(row.call_id)
      let audioUrl: string | undefined
      const recFile = recordingBasename(row.recording)
      if (recFile) {
        try {
          const blob = await fetchFsRecordingBlob(recFile)
          audioUrl = URL.createObjectURL(blob)
        } catch {
          /* 录音已清理时仅展示文本 */
        }
      }
      setViewing({
        row,
        text: tr.text,
        hits: parseHits(row.hits),
        analysis: parseSpeakerAnalysis(row.speaker_analysis),
        audioUrl,
      })
    } catch {
      message.error(t('尚无转写全文（可在话单页转写）'))
    } finally {
      setLoadingText(false)
    }
  }

  const handleReEvaluate = async (row: QcResult) => {
    setReevalId(row.call_id)
    try {
      const res = await reEvaluateQc(row.call_id)
      message.success(t('已重新质检，最新评分 {{n}} 分', { n: res.score }))
      void fetchList(page, pageSize)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('重新质检失败'))
    } finally {
      setReevalId(null)
    }
  }

  const columns: ColumnsType<QcResult> = [
    { title: t('时间'), dataIndex: 'created_at', width: 168, className: 'cell-time', render: formatDateTime },
    {
      title: t('主叫 / 被叫'),
      key: 'phones',
      width: 170,
      render: (_, row) => (
        <span className="cell-mono">{row.caller || '—'} → {row.callee || '—'}</span>
      ),
    },
    {
      title: t('坐席'),
      dataIndex: 'agent_ext',
      width: 90,
      render: (v: string) => (v ? <span className="cell-mono">{v}</span> : <span className="cell-dim">—</span>),
    },
    {
      title: t('评分'),
      dataIndex: 'score',
      width: 120,
      render: (v: number, row) => (
        <Space size={4} wrap>
          <Tag color={v >= 80 ? 'green' : v >= 60 ? 'orange' : 'red'} variant="filled">{t('{{n}} 分', { n: v })}</Tag>
          {row.qc_mode === 'llm+keyword' && (
            <Tag color="purple" variant="filled">{t('LLM')}</Tag>
          )}
        </Space>
      ),
    },
    {
      title: t('AI 语义摘要'),
      dataIndex: 'llm_summary',
      width: 240,
      ellipsis: true,
      render: (v?: string) => (v ? <span>{v}</span> : <span className="cell-dim">{t('关键词质检')}</span>),
    },
    {
      title: t('命中词'),
      key: 'hits',
      render: (_, row) => {
        const hits = parseHits(row.hits)
        if (!hits.length) return <span className="cell-dim">{t('无')}</span>
        return (
          <Space size={4} wrap>
            {hits.map((h) => (
              <Tag key={h.word} color={h.type === 'forbidden' ? 'red' : h.count > 0 ? 'green' : 'default'}>
                {h.type === 'forbidden' ? t('禁') : t('必')} {h.word}
                {h.type === 'forbidden' ? ` ×${h.count}` : h.count > 0 ? ' ✓' : t('缺失')}
              </Tag>
            ))}
          </Space>
        )
      },
    },
    {
      title: t('复核状态'),
      dataIndex: 'review_status',
      width: 112,
      render: (v?: string, row?: QcResult) => {
        const key = v || 'unreviewed'
        const meta = REVIEW_STATUS_META[key] ?? { label: key, color: 'default' }
        return (
          <Space size={4} wrap>
            <Tag color={meta.color} variant="filled">{t(meta.label)}</Tag>
            {row?.manual_score !== undefined && row?.manual_score !== null && (
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                {t('人工 {{n}}', { n: row.manual_score })}
              </Typography.Text>
            )}
          </Space>
        )
      },
    },
    {
      title: t('操作'),
      key: 'action',
      width: 132,
      align: 'center' as const,
      render: (_, row) => (
        <TableRowActions
          maxInline={2}
          actions={[
            {
              key: 'view',
              label: t('查看详情'),
              icon: <FileTextOutlined />,
              loading: loadingText,
              onClick: () => void handleViewText(row),
            },
            {
              key: 'review',
              label: t('人工复核'),
              icon: <AuditOutlined />,
              onClick: () => {
                setScorecard(parseScorecard(row.scorecard))
                setReviewComment(row.review_comment || '')
                setReviewing(row)
              },
            },
            {
              key: 'appeal',
              label: t('发起申诉'),
              icon: <FlagOutlined />,
              onClick: () => {
                setAppealReason(row.appeal_reason || '')
                setAppealing(row)
              },
            },
            {
              key: 'reeval',
              label: t('重新质检'),
              icon: <RobotOutlined />,
              loading: reevalId === row.call_id,
              onClick: () => void handleReEvaluate(row),
            },
          ]}
        />
      ),
    },
  ]

  return (
    <Card className="list-main-card" variant="borderless">
      <TableToolbar
        title="质检结果"
        total={total}
        extra={
          <Space wrap>
            <Input
              allowClear
              style={{ width: 200 }}
              prefix={<SearchOutlined />}
              placeholder={t('号码/分机/摘要关键词')}
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
              onPressEnter={() => { setPage(1); void fetchList(1, pageSize) }}
            />
            <Select
              style={{ width: 130 }}
              value={scoreBand}
              onChange={(v) => { setScoreBand(v); setPage(1) }}
              options={[
                { value: 'all', label: t('全部评分') },
                { value: 'fail', label: t('不合格 (<60)') },
                { value: 'warn', label: t('待改善 (60-79)') },
                { value: 'pass', label: t('优秀 (≥80)') },
              ]}
            />
            <Select
              style={{ width: 130 }}
              value={qcModeFilter}
              onChange={(v) => { setQcModeFilter(v); setPage(1) }}
              options={[
                { value: '', label: t('全部模式') },
                { value: 'llm+keyword', label: t('LLM + 关键词') },
                { value: 'keyword', label: t('仅关键词') },
              ]}
            />
            <Select
              style={{ width: 120 }}
              value={reviewStatusFilter}
              onChange={(v) => { setReviewStatusFilter(v); setPage(1) }}
              options={[
                { value: '', label: t('全部复核') },
                { value: 'unreviewed', label: t('未复核') },
                { value: 'confirmed', label: t('已确认') },
                { value: 'adjusted', label: t('已调分') },
                { value: 'appealed', label: t('申诉中') },
              ]}
            />
            <Button icon={<ReloadOutlined />} onClick={() => void fetchList(page, pageSize)}>{t('刷新')}</Button>
          </Space>
        }
      />
      <Table
        rowKey="id"
        className="list-table"
        columns={columns}
        dataSource={list}
        loading={loading}
        scroll={{ x: 1120 }}
        locale={{ emptyText: <GlassEmpty text="暂无质检结果（在话单页对有录音的通话点转写质检）" compact /> }}
        pagination={{
          total,
          current: page,
          pageSize,
          showSizeChanger: true,
          showTotal: (n) => t('共 {{n}} 条', { n }),
          onChange: (p, ps) => { setPage(p); setPageSize(ps) },
        }}
      />

      <Modal
        title={
          <Space>
            <FileTextOutlined />
            <span>{t('质检详情与话者转写')}</span>
            {viewing ? (
              <Tag color={viewing.row.score >= 80 ? 'green' : viewing.row.score >= 60 ? 'orange' : 'red'} variant="filled">
                {t('综合 {{n}} 分', { n: viewing.row.score })}
              </Tag>
            ) : null}
          </Space>
        }
        open={!!viewing}
        onCancel={closeViewing}
        footer={null}
        destroyOnHidden
        width={780}
      >
        {viewing && (
          <Space direction="vertical" size={14} style={{ width: '100%' }}>
            {viewing.audioUrl && (
              <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                <SoundOutlined style={{ color: 'var(--c-primary)' }} />
                {/* eslint-disable-next-line jsx-a11y/media-has-caption */}
                <audio controls src={viewing.audioUrl} style={{ width: '100%', height: 36 }} />
              </div>
            )}

            {(viewing.row.llm_summary || viewing.analysis) && (
              <Card size="small" title={<Space><RobotOutlined /><span>{t('语义质检与话者分析')}</span></Space>}>
                <Space direction="vertical" size={8} style={{ width: '100%' }}>
                  {viewing.row.llm_summary && (
                    <Typography.Paragraph style={{ marginBottom: 4 }}>
                      {viewing.row.llm_summary}
                    </Typography.Paragraph>
                  )}
                  <Space wrap>
                    {viewing.row.llm_score !== undefined && (
                      <Tag color="purple" variant="filled">{t('LLM 评分：{{n}}', { n: viewing.row.llm_score })}</Tag>
                    )}
                    {viewing.analysis?.sentiment && (
                      <Tag
                        color={viewing.analysis.sentiment === 'positive' ? 'green' : viewing.analysis.sentiment === 'negative' ? 'red' : 'blue'}
                        variant="filled"
                      >
                        {t('客户情绪：{{s}}', { s: viewing.analysis.sentiment })}
                      </Tag>
                    )}
                    {viewing.analysis?.turn_count ? (
                      <Tag variant="filled">{t('对话轮次：{{n}}', { n: viewing.analysis.turn_count })}</Tag>
                    ) : null}
                  </Space>
                  {viewing.analysis && (viewing.analysis.agent_ratio !== undefined) && (
                    <div>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {t('话者占比：坐席 {{a}}% · 客户 {{c}}%', {
                          a: viewing.analysis.agent_ratio ?? 50,
                          c: viewing.analysis.customer_ratio ?? 50,
                        })}
                      </Typography.Text>
                      <Progress percent={viewing.analysis.agent_ratio ?? 50} showInfo={false} size="small" />
                    </div>
                  )}
                  {viewing.analysis?.compliance_issues && viewing.analysis.compliance_issues.length > 0 && (
                    <Alert
                      type="warning"
                      showIcon
                      message={t('合规风险点')}
                      description={viewing.analysis.compliance_issues.join('；')}
                    />
                  )}
                  {viewing.analysis?.highlights && viewing.analysis.highlights.length > 0 && (
                    <Space size={4} wrap>
                      {viewing.analysis.highlights.map((h) => (
                        <Tag key={h} color="green" variant="filled">✓ {h}</Tag>
                      ))}
                    </Space>
                  )}
                </Space>
              </Card>
            )}

            {viewing.analysis?.turns && viewing.analysis.turns.length > 0 ? (
              <div>
                <Divider titlePlacement="left" plain style={{ margin: '4px 0 8px' }}>{t('话者分离时间轴')}</Divider>
                <div style={{ maxHeight: 280, overflow: 'auto', display: 'flex', flexDirection: 'column', gap: 8 }}>
                  {viewing.analysis.turns.map((turn, idx) => (
                    <div
                      key={`${idx}-${turn.start}`}
                      style={{
                        padding: '8px 10px',
                        borderRadius: 8,
                        background: turn.speaker === 'agent' ? 'rgba(37,99,235,0.08)' : 'rgba(148,163,184,0.1)',
                      }}
                    >
                      <Space size={6} style={{ marginBottom: 2 }}>
                        <Tag color={turn.speaker === 'agent' ? 'blue' : 'default'} variant="filled" style={{ margin: 0 }}>
                          {turn.speaker === 'agent' ? t('坐席') : t('客户')}
                        </Tag>
                        {(turn.start > 0 || turn.end > 0) && (
                          <span className="cell-mono" style={{ fontSize: 11, opacity: 0.7 }}>
                            {formatSec(turn.start)} - {formatSec(turn.end)}
                          </span>
                        )}
                      </Space>
                      <div style={{ lineHeight: 1.7 }}>{turn.text}</div>
                    </div>
                  ))}
                </div>
              </div>
            ) : (
              <div
                style={{
                  maxHeight: 360,
                  overflow: 'auto',
                  padding: 12,
                  borderRadius: 8,
                  background: 'rgba(128,128,160,0.08)',
                  lineHeight: 1.9,
                  whiteSpace: 'pre-wrap',
                }}
              >
                {viewing.text || <span className="cell-dim">{t('（空）')}</span>}
              </div>
            )}
          </Space>
        )}
      </Modal>
      <Modal
        title={<Space><AuditOutlined /><span>{t('人工质检复核打分卡')}</span></Space>}
        open={!!reviewing}
        confirmLoading={reviewSaving}
        okText={t('提交复核评分')}
        onCancel={() => setReviewing(null)}
        onOk={async () => {
          if (!reviewing) return
          const totalScore = scorecard.greeting + scorecard.discovery + scorecard.solution + scorecard.compliance
          setReviewSaving(true)
          try {
            await reviewQcResult(reviewing.call_id, {
              manual_score: totalScore,
              scorecard,
              review_comment: reviewComment.trim(),
              review_status: totalScore === reviewing.score ? 'confirmed' : 'adjusted',
            })
            message.success(t('人工复核已提交，最终得分 {{n}} 分', { n: totalScore }))
            setReviewing(null)
            void fetchList(page, pageSize)
          } catch {
            message.error(t('提交人工复核失败'))
          } finally {
            setReviewSaving(false)
          }
        }}
        destroyOnHidden
      >
        {reviewing && (
          <Space orientation="vertical" size={14} style={{ width: '100%', marginTop: 8 }}>
            {reviewing.appeal_reason && (
              <Alert
                type="warning"
                showIcon
                title={t('坐席申诉理由')}
                description={reviewing.appeal_reason}
              />
            )}
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <Typography.Text type="secondary">{t('系统原评分：{{n}} 分', { n: reviewing.score })}</Typography.Text>
              <Tag color="blue" variant="filled" style={{ fontSize: 14, padding: '2px 10px' }}>
                {t('复核总分：{{n}} / 100', {
                  n: scorecard.greeting + scorecard.discovery + scorecard.solution + scorecard.compliance,
                })}
              </Tag>
            </div>
            {(
              [
                ['greeting', t('礼貌开场与服务态度（0-25）')],
                ['discovery', t('需求识别与倾听（0-25）')],
                ['solution', t('方案专业与准确性（0-25）')],
                ['compliance', t('合规与风控规范（0-25）')],
              ] as const
            ).map(([key, label]) => (
              <div key={key}>
                <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 13 }}>
                  <span>{label}</span>
                  <strong>{scorecard[key]}</strong>
                </div>
                <Slider
                  min={0}
                  max={25}
                  value={scorecard[key]}
                  onChange={(v) => setScorecard((prev) => ({ ...prev, [key]: v }))}
                />
              </div>
            ))}
            <Input.TextArea
              rows={3}
              maxLength={1000}
              placeholder={t('复核评语与坐席辅导建议（选填）')}
              value={reviewComment}
              onChange={(e) => setReviewComment(e.target.value)}
            />
          </Space>
        )}
      </Modal>

      <Modal
        title={<Space><FlagOutlined /><span>{t('发起质检申诉')}</span></Space>}
        open={!!appealing}
        confirmLoading={appealSaving}
        okText={t('提交申诉')}
        onCancel={() => setAppealing(null)}
        onOk={async () => {
          if (!appealing) return
          if (!appealReason.trim()) {
            message.warning(t('请填写申诉原因'))
            return
          }
          setAppealSaving(true)
          try {
            await appealQcResult(appealing.call_id, appealReason.trim())
            message.success(t('已提交质检申诉，等待主管复核校准'))
            setAppealing(null)
            void fetchList(page, pageSize)
          } catch {
            message.error(t('提交申诉失败'))
          } finally {
            setAppealSaving(false)
          }
        }}
        destroyOnHidden
      >
        <Space orientation="vertical" size={10} style={{ width: '100%', marginTop: 8 }}>
          <Typography.Text type="secondary">
            {t('对自动评分或扣分项有异议时，可说明通话背景提交质检主管复核调分。')}
          </Typography.Text>
          <Input.TextArea
            rows={4}
            maxLength={1000}
            placeholder={t('请详细说明申诉理由（必填）')}
            value={appealReason}
            onChange={(e) => setAppealReason(e.target.value)}
          />
        </Space>
      </Modal>
    </Card>
  )
}

// ---- Tab 2：关键词库 ----
function QcKeywordsTab() {
  const { t } = useTranslation()
  const [list, setList] = useState<QcKeyword[]>([])
  const [loading, setLoading] = useState(false)
  const [modalOpen, setModalOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [form] = Form.useForm<{ word: string; type: 'forbidden' | 'required'; remark?: string }>()

  const fetchList = useCallback(async () => {
    setLoading(true)
    try {
      const res = await listQcKeywords()
      setList(res.list ?? [])
    } catch {
      message.error(t('获取关键词库失败'))
    } finally {
      setLoading(false)
    }
  }, [t])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void fetchList()
    })
    return () => {
      active = false
    }
  }, [fetchList])

  const openCreate = () => {
    form.resetFields()
    form.setFieldsValue({ type: 'forbidden' })
    setModalOpen(true)
  }

  const handleSave = async (values: { word: string; type: 'forbidden' | 'required'; remark?: string }) => {
    setSaving(true)
    try {
      await createQcKeyword({ word: values.word.trim(), type: values.type, remark: values.remark?.trim() })
      message.success(t('关键词已添加'))
      setModalOpen(false)
      fetchList()
    } catch (e) {
      message.error((e as Error)?.message || t('添加失败（可能已存在）'))
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async (id: number) => {
    try {
      await deleteQcKeyword(id)
      message.success(t('已删除'))
      fetchList()
    } catch (e) {
      message.error((e as Error)?.message || t('删除失败'))
    }
  }

  const columns: ColumnsType<QcKeyword> = [
    {
      title: t('关键词'),
      dataIndex: 'word',
      width: 220,
      render: (v: string) => <span className="cell-mono">{v}</span>,
    },
    {
      title: t('类型'),
      dataIndex: 'type',
      width: 140,
      render: (v: string) =>
        v === 'forbidden'
          ? <Tag color="red" variant="filled">{t('违禁词')}</Tag>
          : <Tag color="green" variant="filled">{t('必说话术')}</Tag>,
    },
    {
      title: t('备注'),
      dataIndex: 'remark',
      render: (v: string) => v || <span className="cell-dim">—</span>,
    },
    { title: t('创建时间'), dataIndex: 'created_at', width: 180, className: 'cell-time', render: formatDateTime },
    {
      title: t('操作'),
      key: 'action',
      width: 48,
      align: 'center' as const,
      render: (_, r) => (
        <TableRowActions
          maxInline={1}
          actions={[
            {
              key: 'delete',
              label: t('删除'),
              icon: <DeleteOutlined />,
              danger: true,
              confirm: t('删除关键词「{{word}}」？', { word: r.word }),
              onClick: () => { void handleDelete(r.id) },
            },
          ]}
        />
      ),
    },
  ]

  return (
    <Card className="list-main-card" variant="borderless">
      <TableToolbar
        title="关键词库"
        total={list.length}
        extra={
          <Space size={16}>
            <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>{t('新建关键词')}</Button>
            <Button icon={<ReloadOutlined />} onClick={fetchList}>{t('刷新')}</Button>
          </Space>
        }
      />
      <div className="cell-dim" style={{ fontSize: 13, marginBottom: 12 }}>
        {t('评分规则：满分 100；转写文本命中违禁词每次 -20，必说话术缺失每条 -10，最低 0 分。')}
      </div>
      <Table
        rowKey="id"
        className="list-table"
        columns={columns}
        dataSource={list}
        loading={loading}
        pagination={{ pageSize: 20, hideOnSinglePage: true, showSizeChanger: false }}
        locale={{ emptyText: <GlassEmpty text="暂无关键词" compact /> }}
       scroll={{ x: 960 }} />

      <Modal
        title={t('新建关键词')}
        open={modalOpen}
        onCancel={() => setModalOpen(false)}
        onOk={() => form.submit()}
        confirmLoading={saving}
        okText={t('添加')}
        destroyOnHidden
      >
        <Form form={form} layout="vertical" onFinish={handleSave} style={{ marginTop: 8 }}>
          <Form.Item
            name="word"
            label={t('关键词')}
            rules={[{ required: true, message: t('请输入关键词') }, { max: 128, message: t('≤128 字') }]}
          >
            <Input placeholder={t('如：保证 / 一定 / 您好，很高兴为您服务')} />
          </Form.Item>
          <Form.Item name="type" label={t('类型')} rules={[{ required: true }]}>
            <Radio.Group>
              <Radio.Button value="forbidden">{t('违禁词')}</Radio.Button>
              <Radio.Button value="required">{t('必说话术')}</Radio.Button>
            </Radio.Group>
          </Form.Item>
          <Form.Item name="remark" label={t('备注（可选）')}>
            <Input placeholder={t('如：合规红线 / 开场白规范')} maxLength={256} />
          </Form.Item>
        </Form>
      </Modal>
    </Card>
  )
}

export default function CcQcPage() {
  const { t } = useTranslation()
  return (
    <TabbedPageShell
      className="cc-qc-page"
      defaultActiveKey="results"
      items={[
        {
          key: 'results',
          label: <Space size={6}><SafetyCertificateOutlined />{t('质检结果')}</Space>,
          children: <QcResultsTab />,
        },
        {
          key: 'keywords',
          label: <Space size={6}><ProfileOutlined />{t('关键词库')}</Space>,
          children: <QcKeywordsTab />,
        },
      ]}
    />
  )
}
