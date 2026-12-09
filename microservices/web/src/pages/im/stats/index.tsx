import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Card, Col, Rate, Row, Space, Statistic, Table, Typography } from 'antd'
import {
  BarChartOutlined, CheckCircleOutlined, ClockCircleOutlined, MessageOutlined, StarOutlined,
} from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import type { ColumnsType } from 'antd/es/table'
import { message } from '@/utils/feedback'
import { getImStats, type ImAgentStat, type ImStats } from '@/api/im'
import GlassSegmented from '@/components/common/GlassSegmented'
import TableToolbar from '@/components/common/TableToolbar'
import GlassEmpty from '@/components/common/GlassEmpty'
import { PrecisionDampedDial } from '@/components/dinggao'

const { Text } = Typography

const RANGE_OPTIONS = [
  { label: '近 7 天', value: 7 },
  { label: '近 30 天', value: 30 },
  { label: '近 90 天', value: 90 },
]

export default function ImStatsPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const [days, setDays] = useState(7)
  const [stats, setStats] = useState<ImStats | null>(null)
  const [loading, setLoading] = useState(false)

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (!active) return
      setLoading(true)
      getImStats(days)
        .then((res) => {
          if (active) setStats(res.stats)
        })
        .catch(() => {
          if (active) message.error(t('获取统计失败'))
        })
        .finally(() => {
          if (active) setLoading(false)
        })
    })
    return () => {
      active = false
    }
  }, [days, t])

  const ratedTotal = stats ? Object.values(stats.score_dist || {}).reduce((a, b) => a + b, 0) : 0

  const columns: ColumnsType<ImAgentStat> = [
    {
      title: t('坐席'),
      dataIndex: 'display_name',
      render: (v: string, row) => v || t('坐席 #{{id}}', { id: row.agent_user_id }),
    },
    { title: t('关闭会话'), dataIndex: 'closed', width: 110, sorter: (a, b) => a.closed - b.closed },
    { title: t('获评数'), dataIndex: 'rated', width: 100 },
    {
      title: t('满意度'),
      dataIndex: 'avg_rating',
      width: 220,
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
        title="客服统计"
        icon={<BarChartOutlined />}
        gradient="linear-gradient(135deg, #38bdf8, #2563eb)"
        glow="rgba(37, 99, 235, 0.35)"
        description="会话量与访客满意度（CSAT），口径为区间内关闭的会话"
        extra={
          <Space wrap>
            <Button onClick={() => navigate('/im/low-ratings')}>{t('低分会话')}</Button>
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
      <Row gutter={[16, 16]}>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic title={t('进行中会话')} value={stats?.total_open ?? 0} prefix={<MessageOutlined />} />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic title={t('排队中')} value={stats?.total_queued ?? 0} prefix={<ClockCircleOutlined />} />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading}>
            <Statistic title={t('已关闭（{{n}}天）', { n: days })} value={stats?.closed_in_range ?? 0} prefix={<CheckCircleOutlined />} />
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
      </Row>

      <Row gutter={[16, 16]}>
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
                        <span className="im-csat-count">{n}</span>
                      </div>
                    )
                  })}
                </div>
              </div>
            )}
          </Card>
        </Col>
        <Col xs={24} md={14}>
          <Card variant="borderless" title={t('坐席明细')} loading={loading}>
            <Table
              rowKey="agent_user_id"
              size="small"
              columns={columns}
              dataSource={stats?.agents ?? []}
              pagination={false}
              locale={{ emptyText: <GlassEmpty text="区间内暂无坐席关闭会话" compact /> }}
              scroll={{ x: 'max-content' }}
            />
          </Card>
        </Col>
      </Row>
    </div>
  )
}
