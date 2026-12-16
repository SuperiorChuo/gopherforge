import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Button,
  Card,
  Col,
  List,
  Progress,
  Rate,
  Row,
  Space,
  Statistic,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd'
import {
  BarChartOutlined,
  CheckCircleOutlined,
  ClockCircleOutlined,
  DownloadOutlined,
  LikeOutlined,
  MessageOutlined,
  ReloadOutlined,
  RobotOutlined,
  SafetyCertificateOutlined,
  StarOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import type { ColumnsType } from 'antd/es/table'
import { message } from '@/utils/feedback'
import {
  downloadImStatsCsv,
  getImStats,
  getSupervisorOverview,
  type ImAgentStat,
  type ImStats,
  type ImSupervisorOverview,
} from '@/api/im'
import GlassSegmented from '@/components/common/GlassSegmented'
import TableToolbar from '@/components/common/TableToolbar'
import GlassEmpty from '@/components/common/GlassEmpty'
import { PrecisionDampedDial } from '@/components/dinggao'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { formatDurationSec } from '../desk/helpers'

const { Text } = Typography

const RANGE_OPTIONS = [
  { label: '近 7 天', value: 7 },
  { label: '近 30 天', value: 30 },
  { label: '近 90 天', value: 90 },
]

export default function ImStatsPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const userMap = useUserNameMap()
  const [days, setDays] = useState(7)
  const [stats, setStats] = useState<ImStats | null>(null)
  const [supervisor, setSupervisor] = useState<ImSupervisorOverview | null>(null)
  const [loading, setLoading] = useState(false)
  const [exporting, setExporting] = useState(false)

  const reqIdRef = useRef(0)

  const loadAll = useCallback(async (d: number) => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const [stRes, supRes] = await Promise.all([
        getImStats(d),
        getSupervisorOverview().catch(() => null),
      ])
      if (reqId !== reqIdRef.current) return
      setStats(stRes.stats)
      if (supRes) setSupervisor(supRes)
    } catch {
      if (reqId === reqIdRef.current) message.error(t('获取统计失败'))
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [t])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadAll(days)
    })
    return () => {
      alive = false
      reqIdRef.current += 1
    }
  }, [days, loadAll])

  async function onExportCsv() {
    setExporting(true)
    try {
      const blob = await downloadImStatsCsv(days)
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `im-stats-${days}d.csv`
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      URL.revokeObjectURL(url)
      message.success(t('报表已导出'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('导出失败'))
    } finally {
      setExporting(false)
    }
  }

  const ratedTotal = stats ? Object.values(stats.score_dist || {}).reduce((a, b) => a + b, 0) : 0
  const botDeflectPct = Math.round(((stats?.bot_deflection_rate ?? 0) * 1000)) / 10
  const botHelpfulPct = Math.round(((stats?.bot_helpful_rate ?? 0) * 1000)) / 10
  const trend = stats?.daily_trend || []
  const maxTrendVal = Math.max(1, ...trend.map((pt) => Math.max(pt.total, pt.bot_resolved + pt.human_handled)))

  const columns: ColumnsType<ImAgentStat> = [
    {
      title: t('坐席'),
      dataIndex: 'display_name',
      render: (v: string, row) => v || displayUserName(userMap, row.agent_user_id),
    },
    { title: t('关闭会话'), dataIndex: 'closed', width: 100, sorter: (a, b) => a.closed - b.closed },
    {
      title: t('平均首响 FRT'),
      dataIndex: 'avg_frt_seconds',
      width: 120,
      render: (v?: number) => <span className="cell-mono">{formatDurationSec(v)}</span>,
    },
    {
      title: t('AI 质检均分'),
      dataIndex: 'qa_avg_score',
      width: 120,
      render: (v?: number) =>
        v != null ? (
          <Tag variant="filled" color={v >= 85 ? 'green' : v >= 70 ? 'blue' : 'orange'}>
            {v.toFixed(1)}
          </Tag>
        ) : (
          <Text type="secondary">—</Text>
        ),
    },
    { title: t('获评数'), dataIndex: 'rated', width: 88 },
    {
      title: t('满意度'),
      dataIndex: 'avg_rating',
      width: 210,
      render: (v?: number) =>
        v ? (
          <Space size={8}>
            <Rate disabled allowHalf value={Math.round(v * 2) / 2} />
            <Text type="secondary">{v.toFixed(2)}</Text>
          </Space>
        ) : (
          <Text type="secondary">—</Text>
        ),
    },
  ]

  return (
    <div className="page-list im-stats-page">
      <TableToolbar
        title={t('客服统计与主管监控')}
        icon={<BarChartOutlined />}
        gradient="linear-gradient(135deg, #38bdf8, #2563eb)"
        glow="rgba(37, 99, 235, 0.35)"
        description={t('实时技能组负载、SLA 预警、FRT/AHT 效率、机器人独立解决率与 AI 质检大盘')}
        extra={
          <Space wrap>
            <Button onClick={() => navigate('/im/low-ratings')}>{t('质检中心')}</Button>
            <Button icon={<DownloadOutlined />} loading={exporting} onClick={() => void onExportCsv()}>
              {t('导出 CSV')}
            </Button>
            <Button icon={<ReloadOutlined />} onClick={() => void loadAll(days)}>
              {t('刷新')}
            </Button>
            <GlassSegmented
              size="sm"
              aria-label={t('趋势时间范围')}
              options={RANGE_OPTIONS.map((o) => ({ ...o, label: t(o.label) }))}
              value={days}
              onChange={(v) => setDays(Number(v))}
            />
          </Space>
        }
      />

      {supervisor && supervisor.sla_breaches.length > 0 ? (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          title={t('当前有 {{n}} 条会话触发 SLA 排队或响应超时预警', { n: supervisor.sla_breaches.length })}
          description={
            <Space wrap size={8} style={{ marginTop: 4 }}>
              {supervisor.sla_breaches.slice(0, 5).map((b) => (
                <Button
                  key={b.public_id}
                  size="small"
                  danger={b.wait_seconds >= b.threshold_seconds * 2}
                  onClick={() => navigate(`/im/desk?cid=${encodeURIComponent(b.public_id)}`)}
                >
                  {b.visitor_name || b.public_id.slice(0, 8)} ·{' '}
                  {b.breach_type === 'queue' ? t('排队') : t('待回复')} {formatDurationSec(b.wait_seconds)}
                </Button>
              ))}
            </Space>
          }
        />
      ) : null}

      <Row gutter={[16, 16]}>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic title={t('进行中会话')} value={stats?.total_open ?? 0} prefix={<MessageOutlined />} />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic
              title={t('排队中')}
              value={stats?.total_queued ?? 0}
              prefix={<ClockCircleOutlined />}
              styles={{ content: { color: (stats?.total_queued ?? 0) > 0 ? 'var(--c-orange)' : undefined } }}
            />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic
              title={t('平均首响 FRT')}
              value={formatDurationSec(stats?.avg_frt_seconds)}
              prefix={<ThunderboltOutlined />}
            />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic
              title={t('平均处理 AHT')}
              value={formatDurationSec(stats?.avg_aht_seconds)}
              prefix={<CheckCircleOutlined />}
            />
          </Card>
        </Col>

        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic
              title={t('机器人独立解决率')}
              value={botDeflectPct.toFixed(1)}
              suffix="%"
              prefix={<RobotOutlined />}
              styles={{ content: { color: 'var(--c-success)' } }}
            />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic
              title={t('机器人点赞率')}
              value={
                (stats?.bot_feedback_up ?? 0) + (stats?.bot_feedback_down ?? 0) > 0
                  ? `${botHelpfulPct.toFixed(1)}%`
                  : '—'
              }
              prefix={<LikeOutlined />}
            />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic
              title={t('平均满意度')}
              value={stats?.avg_rating ? stats.avg_rating.toFixed(2) : '—'}
              prefix={<StarOutlined />}
              suffix={stats?.avg_rating ? '/ 5' : undefined}
            />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic
              title={t('AI 质检均分')}
              value={stats?.qa_avg_score != null ? stats.qa_avg_score.toFixed(1) : '—'}
              prefix={<SafetyCertificateOutlined />}
              suffix={
                stats?.qa_high_risk_count ? (
                  <Tag color="red" variant="filled" style={{ marginInlineStart: 6 }}>
                    {t('高风险 {{n}}', { n: stats.qa_high_risk_count })}
                  </Tag>
                ) : undefined
              }
            />
          </Card>
        </Col>
      </Row>

      <Row gutter={[16, 16]} style={{ marginTop: 16 }}>
        <Col xs={24} lg={14}>
          <Card
            variant="borderless"
            title={
              <Space size={8}>
                <span>{t('按日会话趋势（近 {{n}} 天）', { n: days })}</span>
                <Tag color="cyan" variant="filled">{t('机器人解决')}</Tag>
                <Tag color="geekblue" variant="filled">{t('人工介入')}</Tag>
              </Space>
            }
            loading={loading}
          >
            {trend.length === 0 ? (
              <GlassEmpty text={t('暂无趋势数据')} compact />
            ) : (
              <div className="im-trend-bars">
                {trend.map((pt) => {
                  const botH = Math.round((pt.bot_resolved / maxTrendVal) * 110)
                  const humanH = Math.round((pt.human_handled / maxTrendVal) * 110)
                  const totalH = Math.max(4, Math.round((pt.total / maxTrendVal) * 110))
                  return (
                    <Tooltip
                      key={pt.day}
                      title={`${pt.day} · ${t('新建')} ${pt.total} · ${t('关闭')} ${pt.closed} · ${t('机器人解决')} ${pt.bot_resolved} · ${t('人工介入')} ${pt.human_handled}`}
                    >
                      <div className="im-trend-col">
                        <div className="im-trend-stack" style={{ height: Math.max(totalH, botH + humanH, 4) }}>
                          {botH > 0 ? <div className="im-trend-seg-bot" style={{ height: botH }} /> : null}
                          {humanH > 0 ? <div className="im-trend-seg-human" style={{ height: humanH }} /> : null}
                        </div>
                        <span className="im-trend-day">{pt.day.slice(5)}</span>
                      </div>
                    </Tooltip>
                  )
                })}
              </div>
            )}
          </Card>
        </Col>

        <Col xs={24} lg={10}>
          <Card
            variant="borderless"
            title={
              <Space size={8}>
                <span>{t('实时技能组负载（主管监控）')}</span>
                {supervisor ? (
                  <Tag color="green" variant="filled">
                    {t('在线 {{a}} / 示忙 {{b}}', { a: supervisor.total_online, b: supervisor.total_busy })}
                  </Tag>
                ) : null}
              </Space>
            }
            loading={loading}
          >
            {!supervisor || supervisor.skill_groups.length === 0 ? (
              <GlassEmpty text={t('暂无启用技能组')} compact />
            ) : (
              <List
                size="small"
                dataSource={supervisor.skill_groups}
                renderItem={(sg) => {
                  const pct =
                    sg.total_capacity > 0
                      ? Math.min(100, Math.round((sg.current_load / sg.total_capacity) * 100))
                      : 0
                  return (
                    <div className="im-sup-sg-row" style={{ marginBottom: 8 }}>
                      <Space style={{ width: '100%', justifyContent: 'space-between' }}>
                        <Space size={6}>
                          <Text strong>{sg.name}</Text>
                          <Tag variant="filled">{sg.strategy}</Tag>
                        </Space>
                        <Space size={6}>
                          <Tag color="green" variant="filled">{t('在线')} {sg.online_agents}</Tag>
                          <Tag color={sg.queue_size > 0 ? 'orange' : 'default'} variant="filled">
                            {t('排队')} {sg.queue_size}
                          </Tag>
                        </Space>
                      </Space>
                      <Progress
                        size="small"
                        percent={pct}
                        status={pct >= 90 ? 'exception' : 'active'}
                        format={() => `${sg.current_load}/${sg.total_capacity}`}
                        style={{ marginTop: 4, marginBottom: 0 }}
                      />
                    </div>
                  )
                }}
              />
            )}
          </Card>
        </Col>
      </Row>

      <Row gutter={[16, 16]} style={{ marginTop: 16 }}>
        <Col xs={24} md={10}>
          <Card variant="borderless" title={t('评分分布')} loading={loading}>
            {ratedTotal === 0 ? (
              <GlassEmpty text="区间内暂无评价" compact />
            ) : (
              <div className="crm-paid-panel">
                <PrecisionDampedDial
                  percent={Math.min(100, Math.max(0, Math.round(((stats?.avg_rating ?? 0) / 5) * 100)))}
                  size={132}
                  tone={(stats?.avg_rating ?? 0) >= 4 ? 'success' : (stats?.avg_rating ?? 0) >= 3 ? 'blue' : 'warning'}
                  sublabel="CSAT"
                  valueFormatter={() => (stats?.avg_rating ? stats.avg_rating.toFixed(1) : '0.0')}
                  ariaLabel={t('平均满意度')}
                />
                <div className="im-csat-dist">
                  {[5, 4, 3, 2, 1].map((score) => {
                    const n = stats?.score_dist?.[String(score)] ?? 0
                    const pct = ratedTotal ? Math.round((n / ratedTotal) * 100) : 0
                    return (
                      <div key={score} className="im-csat-row">
                        <Text type="secondary" className="im-csat-label">{t('{{n}} 星', { n: score })}</Text>
                        <div className="dinggao-mini-bar-track" aria-hidden="true">
                          <div
                            className="dinggao-mini-bar-fill"
                            style={{
                              width: `${pct}%`,
                              background: score >= 4
                                ? 'linear-gradient(90deg, #059669, #34d399)'
                                : score === 3
                                  ? 'linear-gradient(90deg, #2563eb, #38bdf8)'
                                  : 'linear-gradient(90deg, #d97706, #f59e0b)',
                            }}
                          />
                        </div>
                        <Text type="secondary" className="im-csat-count">
                          {n} ({pct}%)
                        </Text>
                      </div>
                    )
                  })}
                </div>
              </div>
            )}
          </Card>
        </Col>
        <Col xs={24} md={14}>
          <Card variant="borderless" title={t('坐席工作量与绩效（近 {{n}} 天）', { n: days })} loading={loading}>
            <Table
              rowKey="agent_user_id"
              size="small"
              pagination={false}
              columns={columns}
              dataSource={stats?.agents ?? []}
              locale={{ emptyText: <GlassEmpty text={t('区间内无关闭会话')} compact /> }}
              scroll={{ x: 640 }}
            />
          </Card>
        </Col>
      </Row>
    </div>
  )
}
