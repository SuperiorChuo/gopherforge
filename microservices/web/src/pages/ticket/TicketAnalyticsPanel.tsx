import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Card, Col, Row, Space, Statistic, Table, Tag, Tooltip, Typography } from 'antd'
import {
  CheckCircleOutlined,
  ClockCircleOutlined,
  DownloadOutlined,
  FireOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  StarOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons'
import { message } from '@/utils/feedback'
import {
  exportTicketsCsv,
  getTicketAnalytics,
  PRIORITY_META,
  SOURCE_META,
  type TicketAgentMetric,
  type TicketAnalytics,
} from '@/api/ticket'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import { displayUserName } from '@/hooks/useUserNameMap'

const { Text } = Typography

function formatMinutes(m?: number | null): string {
  if (m == null || Number.isNaN(m)) return '—'
  if (m < 60) return `${Math.round(m)}m`
  const h = m / 60
  if (h < 24) return `${h.toFixed(1)}h`
  return `${(h / 24).toFixed(1)}d`
}

interface TicketAnalyticsPanelProps {
  userMap: Record<number, string>
}

export default function TicketAnalyticsPanel({ userMap }: TicketAnalyticsPanelProps) {
  const { t } = useTranslation()
  const [days, setDays] = useState<number>(30)
  const [data, setData] = useState<TicketAnalytics | null>(null)
  const [loading, setLoading] = useState(false)
  const [exporting, setExporting] = useState(false)

  const reqIdRef = useRef(0)

  const load = useCallback(async (d: number) => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await getTicketAnalytics(d)
      if (reqId === reqIdRef.current) setData(res)
    } catch {
      if (reqId === reqIdRef.current) message.error(t('加载工单统计报表失败'))
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [t])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void load(days)
    })
    return () => {
      alive = false
      reqIdRef.current += 1
    }
  }, [days, load])

  const onExport = async () => {
    setExporting(true)
    try {
      const blob = await exportTicketsCsv({ days })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `tickets-analytics-${days}d.csv`
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      URL.revokeObjectURL(url)
      message.success(t('工单报表已导出'))
    } catch {
      message.error(t('导出失败'))
    } finally {
      setExporting(false)
    }
  }

  const trend = useMemo(() => (Array.isArray(data?.daily_trend) ? data.daily_trend : []), [data])
  const byCategory = Array.isArray(data?.by_category) ? data.by_category : []
  const topTags = Array.isArray(data?.top_tags) ? data.top_tags : []
  const byPriority = Array.isArray(data?.by_priority) ? data.by_priority : []
  const bySource = Array.isArray(data?.by_source) ? data.by_source : []
  const agentMetrics = Array.isArray(data?.agents) ? data.agents : []
  const maxDayVal = useMemo(
    () => Math.max(1, ...trend.map((p) => Math.max(p.created, p.resolved))),
    [trend],
  )

  const slaPct = typeof data?.sla_met_rate === 'number' ? `${(data.sla_met_rate * 100).toFixed(1)}%` : '—'
  const frtPct = typeof data?.frt_met_rate === 'number' ? `${(data.frt_met_rate * 100).toFixed(1)}%` : '—'

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <Space style={{ width: '100%', justifyContent: 'space-between' }} wrap>
        <Space wrap>
          <GlassSegmented
            size="sm"
            aria-label={t('统计时间范围')}
            value={days}
            onChange={(v) => setDays(Number(v))}
            options={[
              { value: 7, label: t('近 7 天') },
              { value: 30, label: t('近 30 天') },
              { value: 90, label: t('近 90 天') },
            ]}
          />
          {data?.escalation_count ? (
            <Tag color="volcano" variant="filled" icon={<FireOutlined />}>
              {t('SLA 超时升级 {{n}} 次', { n: data.escalation_count })}
            </Tag>
          ) : null}
        </Space>
        <Space>
          <Button icon={<DownloadOutlined />} loading={exporting} onClick={() => void onExport()}>
            {t('导出完整 CSV')}
          </Button>
          <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void load(days)}>
            {t('刷新')}
          </Button>
        </Space>
      </Space>

      <Row gutter={[14, 14]}>
        <Col xs={12} sm={8} md={4}>
          <Card size="small" variant="borderless" className="stat-card" loading={loading}>
            <Statistic title={t('区间新建')} value={data?.total_created ?? 0} />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card size="small" variant="borderless" className="stat-card" loading={loading}>
            <Statistic
              title={t('区间解决')}
              value={data?.total_resolved ?? 0}
              prefix={<CheckCircleOutlined />}
              styles={{ content: { color: 'var(--c-success)' } }}
            />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card size="small" variant="borderless" className="stat-card" loading={loading}>
            <Statistic
              title={t('平均首响 FRT')}
              value={formatMinutes(data?.avg_frt_minutes)}
              prefix={<ThunderboltOutlined />}
              suffix={frtPct !== '—' ? <Text type="secondary" style={{ fontSize: 11 }}>{frtPct}</Text> : undefined}
            />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card size="small" variant="borderless" className="stat-card" loading={loading}>
            <Statistic
              title={t('平均解决 MTTR')}
              value={formatMinutes(data?.avg_mttr_minutes)}
              prefix={<ClockCircleOutlined />}
            />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card size="small" variant="borderless" className="stat-card" loading={loading}>
            <Statistic
              title={t('SLA 达成率')}
              value={slaPct}
              prefix={<SafetyCertificateOutlined />}
              styles={{ content: { color: 'var(--c-primary)' } }}
            />
          </Card>
        </Col>
        <Col xs={12} sm={8} md={4}>
          <Card size="small" variant="borderless" className="stat-card" loading={loading}>
            <Statistic
              title={t('平均满意度 CSAT')}
              value={typeof data?.avg_rating === 'number' ? data.avg_rating.toFixed(2) : '—'}
              prefix={<StarOutlined />}
              suffix={data?.rated_count ? <Text type="secondary" style={{ fontSize: 11 }}>/ 5 ({data.rated_count})</Text> : undefined}
            />
          </Card>
        </Col>
      </Row>

      <Row gutter={[16, 16]}>
        <Col xs={24} lg={14}>
          <Card
            size="small"
            variant="borderless"
            loading={loading}
            title={
              <Space size={8}>
                <span>{t('按日新建与解决趋势（近 {{n}} 天）', { n: days })}</span>
                <Tag color="blue" variant="filled">{t('新建')}</Tag>
                <Tag color="green" variant="filled">{t('已解决')}</Tag>
              </Space>
            }
          >
            {trend.length === 0 ? (
              <GlassEmpty text={t('暂无趋势数据')} compact />
            ) : (
              <div className="ticket-trend-bars">
                {trend.map((pt) => {
                  const cH = Math.max(pt.created > 0 ? 6 : 2, Math.round((pt.created / maxDayVal) * 112))
                  const rH = Math.max(pt.resolved > 0 ? 6 : 2, Math.round((pt.resolved / maxDayVal) * 112))
                  return (
                    <Tooltip
                      key={pt.day}
                      title={`${pt.day} · ${t('新建')} ${pt.created} · ${t('已解决')} ${pt.resolved} · ${t('超时')} ${pt.overdue}`}
                    >
                      <div className="ticket-trend-col">
                        <div className="ticket-trend-pair">
                          <div className="ticket-trend-bar-created" style={{ height: cH }} />
                          <div className="ticket-trend-bar-resolved" style={{ height: rH }} />
                        </div>
                        <span className="ticket-trend-day">{pt.day.slice(5)}</span>
                      </div>
                    </Tooltip>
                  )
                })}
              </div>
            )}
          </Card>
        </Col>

        <Col xs={24} lg={10}>
          <Card size="small" variant="borderless" loading={loading} title={t('工单分类与高频标签')}>
            {!data || (byCategory.length === 0 && topTags.length === 0) ? (
              <GlassEmpty text={t('暂无分类数据')} compact />
            ) : (
              <Space orientation="vertical" size={12} style={{ width: '100%' }}>
                <div>
                  {byCategory.slice(0, 6).map((row) => {
                    const totalCreated = data.total_created ?? 0
                    const pct = totalCreated > 0 ? Math.round((row.count / totalCreated) * 100) : 0
                    return (
                      <div key={row.key} className="ticket-dist-row">
                        <span className="ticket-dist-label">{row.key}</span>
                        <div className="ticket-dist-track">
                          <div className="ticket-dist-fill" style={{ width: `${pct}%` }} />
                        </div>
                        <Text type="secondary" style={{ fontSize: 12, width: 58, textAlign: 'right' }}>
                          {row.count} ({pct}%)
                        </Text>
                      </div>
                    )
                  })}
                </div>
                {topTags.length > 0 && (
                  <div>
                    <Text type="secondary" style={{ fontSize: 12 }}>{t('热门标签')}</Text>
                    <div style={{ marginTop: 6 }}>
                      <Space size={[6, 6]} wrap>
                        {topTags.map((tg) => (
                          <Tag key={tg.key} color="geekblue" variant="filled">
                            #{tg.key} · {tg.count}
                          </Tag>
                        ))}
                      </Space>
                    </div>
                  </div>
                )}
              </Space>
            )}
          </Card>
        </Col>
      </Row>

      <Row gutter={[16, 16]}>
        <Col xs={24} md={8}>
          <Card size="small" variant="borderless" loading={loading} title={t('来源与优先级分布')}>
            <Space orientation="vertical" size={10} style={{ width: '100%' }}>
              <div>
                <Text type="secondary" style={{ fontSize: 12 }}>{t('按优先级')}</Text>
                <div style={{ marginTop: 6 }}>
                  <Space wrap size={6}>
                    {byPriority.map((p) => {
                      const pm = PRIORITY_META[p.key]
                      return (
                        <Tag key={p.key} color={pm?.color} variant="filled">
                          {pm ? t(pm.label) : p.key}: {p.count}
                        </Tag>
                      )
                    })}
                  </Space>
                </div>
              </div>
              <div>
                <Text type="secondary" style={{ fontSize: 12 }}>{t('按渠道来源')}</Text>
                <div style={{ marginTop: 6 }}>
                  <Space wrap size={6}>
                    {bySource.map((s) => (
                      <Tag key={s.key} color="blue" variant="filled">
                        {SOURCE_META[s.key] ? t(SOURCE_META[s.key]) : s.key}: {s.count}
                      </Tag>
                    ))}
                  </Space>
                </div>
              </div>
            </Space>
          </Card>
        </Col>

        <Col xs={24} md={16}>
          <Card size="small" variant="borderless" loading={loading} title={t('处理人绩效排行（近 {{n}} 天）', { n: days })}>
            <Table<TicketAgentMetric>
              rowKey="user_id"
              size="small"
              pagination={false}
              dataSource={agentMetrics}
              locale={{ emptyText: <GlassEmpty text={t('暂无处理人数据')} compact /> }}
              scroll={{ x: 600 }}
              columns={[
                {
                  title: t('处理人'),
                  dataIndex: 'user_id',
                  render: (uid: number) => displayUserName(userMap, uid),
                },
                { title: t('已指派'), dataIndex: 'assigned', width: 80 },
                { title: t('已解决'), dataIndex: 'resolved', width: 80 },
                {
                  title: t('当前超时'),
                  dataIndex: 'overdue',
                  width: 85,
                  render: (n: number) => (n > 0 ? <Tag color="red">{n}</Tag> : '0'),
                },
                {
                  title: t('平均首响 FRT'),
                  dataIndex: 'avg_frt_minutes',
                  width: 110,
                  render: (v?: number) => formatMinutes(v),
                },
                {
                  title: t('平均解决 MTTR'),
                  dataIndex: 'avg_mttr_minutes',
                  width: 115,
                  render: (v?: number) => formatMinutes(v),
                },
                {
                  title: t('满意度'),
                  dataIndex: 'avg_rating',
                  width: 100,
                  render: (v?: number, r?: TicketAgentMetric) =>
                    v != null ? (
                      <Tag color={v >= 4 ? 'green' : v >= 3 ? 'orange' : 'red'} variant="filled">
                        ★ {v.toFixed(1)} ({r?.rated_count ?? 0})
                      </Tag>
                    ) : (
                      '—'
                    ),
                },
              ]}
            />
          </Card>
        </Col>
      </Row>
    </Space>
  )
}
