import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Card, Col, Row, Skeleton, Space, Statistic, Table, Tag, Tooltip, Typography } from 'antd'
import { getBpmStats, type BpmStats } from '@/api/bpm'
import GlassSegmented from '@/components/common/GlassSegmented'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'

const { Text } = Typography

const STATUS_CARDS: { key: string; label: string; color?: string }[] = [
  { key: 'running', label: '审批中', color: 'var(--c-primary)' },
  { key: 'approved', label: '已通过', color: 'var(--c-success)' },
  { key: 'rejected', label: '已拒绝', color: 'var(--c-error)' },
  { key: 'canceled', label: '已撤销' },
  { key: 'suspended', label: '已挂起', color: 'var(--c-warning)' },
]

/**
 * 审批统计与瓶颈分析面板（仅平台管理员）：
 * 核心效率 KPI / 状态分布 / N 天发起趋势 / 按定义通过率与均时长 /
 * 节点耗时与超时瓶颈 Top 10 / 审批人效率排行 Top 10。
 */
export default function BpmStatsPanel() {
  const { t } = useTranslation()
  const userMap = useUserNameMap()
  const [days, setDays] = useState<number>(30)
  const [stats, setStats] = useState<BpmStats | null>(null)
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let alive = true
    getBpmStats(days)
      .then((d) => {
        if (alive) setStats(d)
      })
      .catch(() => {})
      .finally(() => {
        if (alive) setLoading(false)
      })
    return () => {
      alive = false
    }
  }, [days])

  if (loading && !stats) return <Skeleton active paragraph={{ rows: 6 }} />
  if (!stats) return <Text type="secondary">{t('统计数据加载失败')}</Text>

  const maxTrend = Math.max(1, ...stats.trend.map((item) => item.count))
  const summary = stats.summary

  return (
    <div>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 14, flexWrap: 'wrap', gap: 8 }}>
        <Text type="secondary">{t('统计时间窗口')}</Text>
        <GlassSegmented<number>
          size="sm"
          aria-label={t('统计时间窗口')}
          value={days}
          options={[
            { label: t('近 7 天'), value: 7 },
            { label: t('近 30 天'), value: 30 },
            { label: t('近 90 天'), value: 90 },
          ]}
          onChange={(v) => {
            if (v !== days) {
              setDays(v)
              setLoading(true)
            }
          }}
        />
      </div>

      {summary && (
        <Row gutter={[12, 12]} style={{ marginBottom: 12 }}>
          <Col flex="1 1 160px">
            <Card size="small">
              <Statistic
                title={t('总体通过率')}
                value={summary.pass_rate}
                suffix="%"
                styles={{ content: { color: 'var(--c-success)' } }}
              />
            </Card>
          </Col>
          <Col flex="1 1 160px">
            <Card size="small">
              <Statistic
                title={t('平均完结耗时')}
                value={summary.avg_completion_hours}
                suffix={t('小时')}
                styles={{ content: { color: 'var(--c-primary)' } }}
              />
            </Card>
          </Col>
          <Col flex="1 1 160px">
            <Card size="small">
              <Statistic
                title={t('当前超时待办')}
                value={summary.overdue_pending_count}
                styles={
                  summary.overdue_pending_count > 0
                    ? { content: { color: 'var(--c-error)' } }
                    : undefined
                }
              />
            </Card>
          </Col>
          <Col flex="1 1 160px">
            <Card size="small">
              <Statistic
                title={t('生效代理规则')}
                value={summary.active_delegation_count}
              />
            </Card>
          </Col>
        </Row>
      )}

      <Row gutter={[12, 12]}>
        {STATUS_CARDS.map((c) => (
          <Col key={c.key} flex="1 1 130px">
            <Card size="small">
              <Statistic
                title={t(c.label)}
                value={stats.status_counts[c.key] ?? 0}
                styles={c.color ? { content: { color: c.color } } : undefined}
              />
            </Card>
          </Col>
        ))}
      </Row>

      <Card size="small" title={t('近 {{n}} 天发起趋势', { n: stats.days ?? days })} style={{ marginTop: 16 }}>
        <div style={{ display: 'flex', alignItems: 'flex-end', gap: 3, height: 80 }}>
          {stats.trend.map((item) => (
            <Tooltip key={item.date} title={t('{{date}}：{{count}} 件', { date: item.date, count: item.count })}>
              <div
                style={{
                  flex: 1,
                  minWidth: 3,
                  height: `${Math.max(4, (item.count / maxTrend) * 100)}%`,
                  borderRadius: 2,
                  background:
                    item.count > 0 ? 'linear-gradient(180deg, #a78bfa, #7c3aed)' : 'rgba(128,128,128,0.15)',
                }}
              />
            </Tooltip>
          ))}
        </div>
      </Card>

      <Card size="small" title={t('节点耗时瓶颈排行（Top 10）')} style={{ marginTop: 16 }}>
        <Table
          size="small"
          rowKey="node_name"
          loading={loading}
          dataSource={stats.node_bottlenecks}
          pagination={false}
          columns={[
            { title: t('节点'), dataIndex: 'node_name' },
            { title: t('已处理'), dataIndex: 'acted', width: 76 },
            {
              title: t('平均耗时'),
              dataIndex: 'avg_hours',
              width: 100,
              render: (v: number) => (
                <Tag color={v >= 24 ? 'error' : v >= 8 ? 'warning' : 'blue'}>
                  {t('{{n}} 小时', { n: v })}
                </Tag>
              ),
            },
            {
              title: t('最长耗时'),
              dataIndex: 'max_hours',
              width: 100,
              render: (v?: number) => (v !== undefined && v > 0 ? t('{{n}} 小时', { n: v }) : '—'),
            },
            {
              title: t('超时次数'),
              dataIndex: 'timeout_count',
              width: 84,
              render: (v?: number) =>
                v && v > 0 ? <Tag color="error">{v}</Tag> : <span className="cell-muted">0</span>,
            },
            {
              title: t('当前积压'),
              dataIndex: 'pending_count',
              width: 84,
              render: (v?: number) =>
                v && v > 0 ? <Tag color="processing">{v}</Tag> : <span className="cell-muted">0</span>,
            },
          ]}
        />
      </Card>

      <Card size="small" title={t('审批人效率排行（Top 10）')} style={{ marginTop: 16 }}>
        <Table
          size="small"
          rowKey="user_id"
          loading={loading}
          dataSource={stats.approvers ?? []}
          pagination={false}
          columns={[
            {
              title: t('审批人'),
              dataIndex: 'user_id',
              render: (uid: number) => displayUserName(userMap, uid),
            },
            { title: t('已办总数'), dataIndex: 'handled', width: 84 },
            {
              title: t('同意 / 拒绝'),
              width: 110,
              render: (_, row) => (
                <Space size={4}>
                  <Tag color="success">{row.approved}</Tag>
                  <Tag color="error">{row.rejected}</Tag>
                </Space>
              ),
            },
            {
              title: t('平均响应'),
              dataIndex: 'avg_hours',
              width: 105,
              render: (v: number) => t('{{n}} 小时', { n: v }),
            },
            {
              title: t('超时次数'),
              dataIndex: 'timeout_count',
              width: 84,
              render: (v: number) =>
                v > 0 ? <Tag color="warning">{v}</Tag> : <span className="cell-muted">0</span>,
            },
          ]}
        />
      </Card>

      <Card size="small" title={t('按流程定义')} style={{ marginTop: 16 }}>
        <Table
          size="small"
          rowKey="definition_key"
          loading={loading}
          dataSource={stats.definitions}
          pagination={false}
          columns={[
            {
              title: t('流程'),
              dataIndex: 'name',
              render: (v: string | undefined, row) => (
                <span>
                  {v || row.definition_key}{' '}
                  <Text type="secondary" className="cell-mono" style={{ fontSize: 12 }}>
                    {row.definition_key}
                  </Text>
                </span>
              ),
            },
            { title: t('发起'), dataIndex: 'total', width: 64 },
            { title: t('通过'), dataIndex: 'approved', width: 64 },
            { title: t('拒绝'), dataIndex: 'rejected', width: 64 },
            { title: t('在途'), dataIndex: 'running', width: 64 },
            {
              title: t('通过率'),
              width: 82,
              render: (_, row) => {
                const done = row.approved + row.rejected
                return done > 0 ? `${Math.round((row.approved / done) * 100)}%` : '—'
              },
            },
            {
              title: t('平均耗时'),
              dataIndex: 'avg_hours',
              width: 100,
              render: (v: number) => (v > 0 ? t('{{n}} 小时', { n: v }) : '—'),
            },
          ]}
        />
      </Card>
    </div>
  )
}
