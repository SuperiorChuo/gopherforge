import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import {
  Card, Col, Row, Statistic, Table, Typography, Space, Button, DatePicker, Tag, Tooltip,
} from 'antd'
import {
  BarChartOutlined, ReloadOutlined, PhoneOutlined,
  ClockCircleOutlined, DisconnectOutlined, TrophyOutlined, SafetyCertificateOutlined,
  SignalFilled, ThunderboltOutlined, WarningOutlined, ApiOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import dayjs, { type Dayjs } from 'dayjs'
import { message } from '@/utils/feedback'
import {
  CC_DISPOSITION_META,
  getCcReportOverview,
  getCCQualityReport,
  type CcReportOverview, type CcReportAgentRow, type CcReportQueueRow, type CcReportAgentPresenceRow,
  type CcQualityReport, type CcGatewayQualityRow,
} from '@/api/cc'
import TableToolbar from '@/components/common/TableToolbar'
import GlassEmpty from '@/components/common/GlassEmpty'
import { PrecisionDampedDial } from '@/components/dinggao'

const { Text } = Typography
const { RangePicker } = DatePicker

// 秒 → 「M分S秒 / S秒」（比 utils.formatDuration 的分钟粒度更细，通话时长要看秒）
function fmtSec(sec: number, t: TFunction): string {
  if (!sec || sec <= 0) return t('0秒')
  const rounded = Math.round(sec)
  const m = Math.floor(rounded / 60)
  const s = rounded % 60
  return m > 0 ? t('{{m}}分{{s}}秒', { m, s }) : t('{{s}}秒', { s })
}

// MOS 质量分配色（WCAG-AA 可读：≥4.0 #047857 绿 / 3.5–3.99 #b45309 琥珀 / <3.5 #b91c1c 红）
function mosColorHex(mos: number): string {
  if (mos >= 4.0) return '#047857'
  if (mos >= 3.5) return '#b45309'
  return '#b91c1c'
}

function mosTagStyle(mos: number): React.CSSProperties {
  if (mos >= 4.0) {
    return {
      color: '#047857',
      background: '#ecfdf5',
      border: '1px solid rgba(4, 120, 87, 0.30)',
      fontWeight: 600,
      fontVariantNumeric: 'tabular-nums',
      marginInlineEnd: 0,
    }
  }
  if (mos >= 3.5) {
    return {
      color: '#b45309',
      background: '#fffbeb',
      border: '1px solid rgba(180, 83, 9, 0.32)',
      fontWeight: 600,
      fontVariantNumeric: 'tabular-nums',
      marginInlineEnd: 0,
    }
  }
  return {
    color: '#b91c1c',
    background: '#fef2f2',
    border: '1px solid rgba(185, 28, 28, 0.32)',
    fontWeight: 600,
    fontVariantNumeric: 'tabular-nums',
    marginInlineEnd: 0,
  }
}

export default function CcReportsPage() {
  const { t } = useTranslation()
  const [range, setRange] = useState<[Dayjs, Dayjs]>([dayjs().startOf('day'), dayjs().startOf('day')])
  const [data, setData] = useState<CcReportOverview | null>(null)
  const [quality, setQuality] = useState<CcQualityReport | null>(null)
  const [loading, setLoading] = useState(false)

  const fetchReport = useCallback(async (r: [Dayjs, Dayjs]) => {
    setLoading(true)
    const query = {
      from: r[0].format('YYYY-MM-DD'),
      to: r[1].format('YYYY-MM-DD'),
    }
    try {
      const [overviewRes, qualityRes] = await Promise.allSettled([
        getCcReportOverview(query),
        getCCQualityReport(query),
      ])
      if (overviewRes.status === 'fulfilled') {
        setData(overviewRes.value)
      } else {
        message.error(t('获取呼叫报表失败'))
      }
      if (qualityRes.status === 'fulfilled') {
        setQuality(qualityRes.value)
      } else {
        setQuality(null)
      }
    } finally {
      setLoading(false)
    }
  }, [t])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void fetchReport(range)
    })
    return () => {
      active = false
    }
  }, [fetchReport, range])

  // 24 小时柱条的最高值（呼入量），用于算相对宽度百分比
  const hourMax = Math.max(1, ...(data?.hour_buckets ?? []).map((b) => b.inbound))

  const agentColumns: ColumnsType<CcReportAgentRow> = [
    {
      title: t('排名'),
      key: 'rank',
      width: 70,
      render: (_, __, idx) => {
        const medal = ['#ffd700', '#c0c0c0', '#cd7f32'][idx]
        return medal
          ? <TrophyOutlined style={{ color: medal, fontSize: 16 }} />
          : <span className="cell-dim">{idx + 1}</span>
      },
    },
    { title: t('分机'), dataIndex: 'agent_ext', width: 120, render: (v: string) => <span className="cell-mono">{v}</span> },
    { title: t('接听数'), dataIndex: 'answered', width: 100, render: (v: number) => <Tag color="geekblue" variant="filled">{v}</Tag> },
    { title: t('总时长'), dataIndex: 'total_talk_sec', width: 120, render: (v: number) => fmtSec(v, t) },
    { title: t('均长'), dataIndex: 'avg_talk_sec', render: (v: number) => fmtSec(v, t) },
  ]

  const queueColumns: ColumnsType<CcReportQueueRow> = [
    { title: t('队列'), dataIndex: 'queue', render: (v: string) => <Tag variant="filled">{v}</Tag> },
    { title: t('进队数'), dataIndex: 'entered', width: 110 },
    { title: t('接通'), dataIndex: 'answered', width: 100, render: (v: number) => <Tag color="green" variant="filled">{v}</Tag> },
    {
      title: t('放弃'),
      dataIndex: 'abandoned',
      width: 100,
      render: (v: number) => (v > 0 ? <Tag color="volcano" variant="filled">{v}</Tag> : <span className="cell-dim">0</span>),
    },
  ]

  const presenceColumns: ColumnsType<CcReportAgentPresenceRow> = [
    { title: t('分机'), dataIndex: 'agent_ext', width: 100, render: (v: string) => <span className="cell-mono">{v}</span> },
    { title: t('在线空闲'), dataIndex: 'available_sec', width: 110, render: (v: number) => fmtSec(v, t) },
    { title: t('示忙小休'), dataIndex: 'break_sec', width: 110, render: (v: number) => fmtSec(v, t) },
    { title: t('通话时长'), dataIndex: 'talk_sec', width: 110, render: (v: number) => fmtSec(v, t) },
    {
      title: t('通话占用率'),
      dataIndex: 'occupancy_rate',
      width: 110,
      render: (v: number) => <Tag color={v >= 70 ? 'green' : v >= 40 ? 'blue' : 'default'}>{v.toFixed(1)}%</Tag>,
    },
    {
      title: t('质检均分'),
      dataIndex: 'avg_qc_score',
      width: 120,
      render: (v: number, row) =>
        row.qc_count > 0 ? (
          <Tag color={v >= 80 ? 'green' : v >= 60 ? 'orange' : 'red'}>
            {t('{{n}} 分', { n: v })} ({row.qc_count})
          </Tag>
        ) : (
          <span className="cell-dim">—</span>
        ),
    },
  ]

  const gatewayColumns: ColumnsType<CcGatewayQualityRow> = [
    {
      title: t('中继网关'),
      dataIndex: 'gateway_name',
      width: 160,
      render: (v: string) => (
        <span className="cell-mono" style={{ fontWeight: 600 }}>
          {v || t('内线 / 直连')}
        </span>
      ),
    },
    {
      title: t('接通 / 总量'),
      key: 'volume',
      width: 116,
      render: (_, row) => (
        <span style={{ fontVariantNumeric: 'tabular-nums' }}>
          {row.answered_calls} / {row.total_calls}
        </span>
      ),
    },
    {
      title: t('平均 MOS'),
      dataIndex: 'avg_mos',
      width: 108,
      render: (v: number) =>
        v > 0 ? (
          <Tag style={mosTagStyle(v)}>{v.toFixed(2)}</Tag>
        ) : (
          <span className="cell-dim">—</span>
        ),
    },
    {
      title: t('接通率 ASR'),
      dataIndex: 'asr_pct',
      width: 112,
      render: (v: number) => (
        <Tag
          color={v >= 80 ? 'green' : v >= 50 ? 'blue' : 'orange'}
          variant="filled"
          style={{ marginInlineEnd: 0, fontVariantNumeric: 'tabular-nums' }}
        >
          {v.toFixed(1)}%
        </Tag>
      ),
    },
    {
      title: t('平均通话时长 ACD'),
      dataIndex: 'avg_acd_sec',
      width: 132,
      render: (v: number) => (
        <span style={{ fontVariantNumeric: 'tabular-nums' }}>{fmtSec(v, t)}</span>
      ),
    },
    {
      title: t('平均 PDD'),
      dataIndex: 'avg_pdd_ms',
      width: 108,
      render: (v: number) => (
        <span style={{ fontVariantNumeric: 'tabular-nums' }}>
          {v > 0 ? `${Math.round(v)} ms` : '—'}
        </span>
      ),
    },
    {
      title: t('网络抖动'),
      dataIndex: 'avg_jitter_ms',
      width: 108,
      render: (v: number) => (
        <span style={{ fontVariantNumeric: 'tabular-nums' }}>
          {v > 0 ? `${v.toFixed(1)} ms` : '—'}
        </span>
      ),
    },
    {
      title: t('丢包率'),
      dataIndex: 'avg_packet_loss_pct',
      width: 98,
      render: (v: number) => (
        <span
          style={{
            fontVariantNumeric: 'tabular-nums',
            color: v >= 3 ? '#b91c1c' : v >= 1 ? '#b45309' : undefined,
            fontWeight: v >= 1 ? 600 : undefined,
          }}
        >
          {v.toFixed(2)}%
        </span>
      ),
    },
    {
      title: t('低质通话'),
      dataIndex: 'poor_mos_calls',
      width: 98,
      render: (v: number) =>
        v > 0 ? (
          <Tag color="red" variant="filled" style={{ marginInlineEnd: 0, fontVariantNumeric: 'tabular-nums' }}>
            {v}
          </Tag>
        ) : (
          <span className="cell-dim">0</span>
        ),
    },
  ]

  const qualitySummary = quality?.summary
  const gatewayRows = quality?.by_gateway ?? []

  return (
    <div className="page-list cc-reports-page">
      <TableToolbar
        title="呼叫报表"
        icon={<BarChartOutlined />}
        gradient="linear-gradient(135deg, #38bdf8, #2563eb)"
        glow="rgba(56, 189, 248, 0.34)"
        description="话务量、接通率、时段分布与坐席/队列绩效"
        extra={
          <Space size={12} wrap>
            <RangePicker
              allowClear={false}
              value={range}
              onChange={(v) => { if (v && v[0] && v[1]) setRange([v[0], v[1]]) }}
              presets={[
                { label: t('今天'), value: [dayjs().startOf('day'), dayjs().startOf('day')] },
                { label: t('近 7 天'), value: [dayjs().startOf('day').subtract(6, 'day'), dayjs().startOf('day')] },
                { label: t('近 30 天'), value: [dayjs().startOf('day').subtract(29, 'day'), dayjs().startOf('day')] },
              ]}
            />
            <Button icon={<ReloadOutlined />} onClick={() => fetchReport(range)}>{t('刷新')}</Button>
          </Space>
        }
      />

      {/* 四张核心指标卡 */}
      <Row gutter={[16, 16]}>
        <Col xs={24} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading} style={{ height: '100%' }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
              <div>
                <div style={{ fontSize: 13, color: 'var(--text-secondary)', marginBottom: 4 }}>{t('接通率')}</div>
                <Text type="secondary" style={{ fontSize: 12.5, fontVariantNumeric: 'tabular-nums' }}>
                  {t('接通 {{answered}} / 总 {{total}}', { answered: data?.answered ?? 0, total: data?.total ?? 0 })}
                </Text>
              </div>
              <PrecisionDampedDial
                percent={data?.answer_rate ?? 0}
                size={104}
                tone={(data?.answer_rate ?? 0) >= 80 ? 'success' : (data?.answer_rate ?? 0) >= 50 ? 'warning' : 'danger'}
                sublabel="ANSWERED"
                valueFormatter={(v) => `${v.toFixed(1)}%`}
                ariaLabel={t('接通率')}
              />
            </div>
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading} style={{ height: '100%' }}>
            <Statistic
              title={t('总话务')}
              value={data?.total ?? 0}
              prefix={<PhoneOutlined />}
              styles={{ content: { fontVariantNumeric: 'tabular-nums' } }}
            />
            <Text type="secondary" style={{ fontSize: 13, fontVariantNumeric: 'tabular-nums' }}>{t('呼入 {{n}} · 呼出 {{m}}', { n: data?.total_inbound ?? 0, m: data?.total_outbound ?? 0 })}</Text>
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading} style={{ height: '100%' }}>
            <Statistic
              title={t('平均通话')}
              value={fmtSec(data?.avg_talk_sec ?? 0, t)}
              prefix={<ClockCircleOutlined />}
              styles={{ content: { fontVariantNumeric: 'tabular-nums' } }}
            />
            <Text type="secondary" style={{ fontSize: 13, fontVariantNumeric: 'tabular-nums' }}>{t('平均等待 {{time}}', { time: fmtSec(data?.avg_wait_sec ?? 0, t) })}</Text>
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card className="stat-card" variant="borderless" loading={loading} style={{ height: '100%' }}>
            <Statistic
              title={t('放弃数')}
              value={data?.abandoned ?? 0}
              prefix={<DisconnectOutlined />}
              styles={{ content: { fontVariantNumeric: 'tabular-nums', ...((data?.abandoned ?? 0) > 0 ? { color: 'var(--c-error-strong)' } : {}) } }}
            />
            <Text type="secondary" style={{ fontSize: 13 }}>{t('呼入未接通')}</Text>
          </Card>
        </Col>
      </Row>

      {/* 通话质量与中继监控（MOS / ASR / ACD / PDD / 抖动 / 丢包率 / 按网关聚合） */}
      <Card
        variant="borderless"
        title={
          <Space size={8}>
            <SignalFilled style={{ color: 'var(--c-primary)' }} />
            <span>{t('通话质量与中继监控')}</span>
          </Space>
        }
        extra={
          qualitySummary && qualitySummary.total_calls > 0 ? (
            <Space size={8} wrap>
              {qualitySummary.avg_mos > 0 && (
                <Tag style={mosTagStyle(qualitySummary.avg_mos)}>
                  MOS {qualitySummary.avg_mos.toFixed(2)}
                </Tag>
              )}
              <Text type="secondary" style={{ fontSize: 12, fontVariantNumeric: 'tabular-nums' }}>
                {t('中继数 {{n}}', { n: gatewayRows.length })}
              </Text>
            </Space>
          ) : null
        }
        loading={loading}
      >
        <Row gutter={[12, 12]} style={{ marginBottom: 16 }}>
          <Col xs={12} sm={8} lg={4}>
            <div style={{ padding: '12px 14px', borderRadius: 10, background: 'rgba(148, 163, 184, 0.08)' }}>
              <Statistic
                title={t('平均 MOS')}
                value={qualitySummary && qualitySummary.avg_mos > 0 ? Number(qualitySummary.avg_mos.toFixed(2)) : '—'}
                prefix={<SignalFilled />}
                styles={{
                  content: {
                    fontSize: 22,
                    fontVariantNumeric: 'tabular-nums',
                    color: qualitySummary && qualitySummary.avg_mos > 0 ? mosColorHex(qualitySummary.avg_mos) : undefined,
                  },
                }}
              />
              <Text type="secondary" style={{ fontSize: 12, fontVariantNumeric: 'tabular-nums' }}>
                {t('平均抖动 {{ms}} ms', { ms: (qualitySummary?.avg_jitter_ms ?? 0).toFixed(1) })}
              </Text>
            </div>
          </Col>
          <Col xs={12} sm={8} lg={4}>
            <div style={{ padding: '12px 14px', borderRadius: 10, background: 'rgba(148, 163, 184, 0.08)' }}>
              <Statistic
                title={t('接通率 ASR%')}
                value={Number((qualitySummary?.asr_pct ?? 0).toFixed(1))}
                suffix="%"
                prefix={<ApiOutlined />}
                styles={{ content: { fontSize: 22, fontVariantNumeric: 'tabular-nums' } }}
              />
              <Text type="secondary" style={{ fontSize: 12, fontVariantNumeric: 'tabular-nums' }}>
                {t('接通 {{answered}} / 总 {{total}}', {
                  answered: qualitySummary?.answered_calls ?? 0,
                  total: qualitySummary?.total_calls ?? 0,
                })}
              </Text>
            </div>
          </Col>
          <Col xs={12} sm={8} lg={4}>
            <div style={{ padding: '12px 14px', borderRadius: 10, background: 'rgba(148, 163, 184, 0.08)' }}>
              <Statistic
                title={t('平均通话时长 ACD')}
                value={fmtSec(qualitySummary?.avg_acd_sec ?? 0, t)}
                prefix={<ClockCircleOutlined />}
                styles={{ content: { fontSize: 20, fontVariantNumeric: 'tabular-nums' } }}
              />
              <Text type="secondary" style={{ fontSize: 12 }}>{t('已接通均值')}</Text>
            </div>
          </Col>
          <Col xs={12} sm={8} lg={4}>
            <div style={{ padding: '12px 14px', borderRadius: 10, background: 'rgba(148, 163, 184, 0.08)' }}>
              <Statistic
                title={t('平均 PDD (ms)')}
                value={Math.round(qualitySummary?.avg_pdd_ms ?? 0)}
                suffix="ms"
                prefix={<ThunderboltOutlined />}
                styles={{ content: { fontSize: 22, fontVariantNumeric: 'tabular-nums' } }}
              />
              <Text type="secondary" style={{ fontSize: 12 }}>{t('接续延迟')}</Text>
            </div>
          </Col>
          <Col xs={12} sm={8} lg={4}>
            <div style={{ padding: '12px 14px', borderRadius: 10, background: 'rgba(148, 163, 184, 0.08)' }}>
              <Statistic
                title={t('平均丢包率%')}
                value={Number((qualitySummary?.avg_packet_loss_pct ?? 0).toFixed(2))}
                suffix="%"
                styles={{
                  content: {
                    fontSize: 22,
                    fontVariantNumeric: 'tabular-nums',
                    color:
                      (qualitySummary?.avg_packet_loss_pct ?? 0) >= 3
                        ? '#b91c1c'
                        : (qualitySummary?.avg_packet_loss_pct ?? 0) >= 1
                          ? '#b45309'
                          : undefined,
                  },
                }}
              />
              <Text type="secondary" style={{ fontSize: 12 }}>{t('RTP 音频丢包')}</Text>
            </div>
          </Col>
          <Col xs={12} sm={8} lg={4}>
            <div style={{ padding: '12px 14px', borderRadius: 10, background: 'rgba(148, 163, 184, 0.08)' }}>
              <Statistic
                title={t('低质通话数')}
                value={qualitySummary?.poor_mos_calls ?? 0}
                prefix={<WarningOutlined />}
                styles={{
                  content: {
                    fontSize: 22,
                    fontVariantNumeric: 'tabular-nums',
                    color: (qualitySummary?.poor_mos_calls ?? 0) > 0 ? '#b91c1c' : undefined,
                  },
                }}
              />
              <Text type="secondary" style={{ fontSize: 12 }}>MOS &lt; 3.5</Text>
            </div>
          </Col>
        </Row>

        <Table
          rowKey={(r) => r.gateway_name || '__direct__'}
          scroll={{ x: 'max-content' }}
          size="small"
          columns={gatewayColumns}
          dataSource={gatewayRows}
          pagination={false}
          locale={{ emptyText: <GlassEmpty text="该时段暂无中继通话质量数据" compact /> }}
        />
      </Card>

      {/* 时段分布：24 小时横向柱条（纯 div + width%，深空玻璃风） */}
      <Card variant="borderless" title={t('时段分布（呼入量 / 接通量）')} loading={loading}>
        {(data?.hour_buckets ?? []).every((b) => b.inbound === 0) ? (
          <GlassEmpty text="该时段无呼入" compact />
        ) : (
          <div className="cc-hour-chart">
            {(data?.hour_buckets ?? []).map((b) => {
              const inPct = Math.round((b.inbound / hourMax) * 100)
              const ansPct = b.inbound > 0 ? Math.round((b.answered / b.inbound) * 100) : 0
              return (
                <div key={b.hour} className="cc-hour-row">
                  <span className="cc-hour-label">{String(b.hour).padStart(2, '0')}:00</span>
                  <Tooltip title={t('呼入 {{in}} · 接通 {{ans}}（接通率 {{pct}}%）', { in: b.inbound, ans: b.answered, pct: ansPct })}>
                    <div className="cc-hour-track">
                      <div
                        className="cc-hour-bar cc-hour-bar-in"
                        style={{ width: `${inPct}%` }}
                      >
                        {/* 接通量叠加在呼入柱条内（相对呼入的比例） */}
                        <div className="cc-hour-bar-ans" style={{ width: `${ansPct}%` }} />
                      </div>
                    </div>
                  </Tooltip>
                  <span className="cc-hour-num">{b.inbound}</span>
                </div>
              )
            })}
          </div>
        )}
      </Card>

      <Row gutter={[16, 16]}>
        <Col xs={24} lg={13}>
          <Card variant="borderless" title={t('坐席榜（按接听数）')} loading={loading}>
            <Table
              rowKey="agent_ext"
              scroll={{ x: 'max-content' }}
              size="small"
              columns={agentColumns}
              dataSource={data?.agent_leaderboard ?? []}
              pagination={false}
              locale={{ emptyText: <GlassEmpty text="该时段无坐席接听记录" compact /> }}
            />
          </Card>
        </Col>
        <Col xs={24} lg={11}>
          <Card variant="borderless" title={t('队列榜（按进队数）')} loading={loading}>
            <Table
              rowKey="queue"
              scroll={{ x: 'max-content' }}
              size="small"
              columns={queueColumns}
              dataSource={data?.queue_leaderboard ?? []}
              pagination={false}
              locale={{ emptyText: <GlassEmpty text="该时段无队列话务" compact /> }}
            />
          </Card>
        </Col>
      </Row>

      {/* 坐席状态时长与质检效能 + 话后小结分布 */}
      <Row gutter={[16, 16]}>
        <Col xs={24} lg={15}>
          <Card
            variant="borderless"
            title={t('坐席状态时长与质检效能榜')}
            loading={loading}
            extra={
              data?.qc_summary && data.qc_summary.total_reviewed > 0 ? (
                <Space size={8} wrap>
                  <Tag color="green" icon={<SafetyCertificateOutlined />}>
                    {t('质检均分 {{n}} · 达标率 {{r}}%', {
                      n: data.qc_summary.avg_score,
                      r: data.qc_summary.pass_rate,
                    })}
                  </Tag>
                  {data.qc_summary.pending_appeals > 0 && (
                    <Tag color="volcano">{t('待复核申诉 {{n}} 条', { n: data.qc_summary.pending_appeals })}</Tag>
                  )}
                </Space>
              ) : null
            }
          >
            <Table
              rowKey="agent_ext"
              scroll={{ x: 'max-content' }}
              size="small"
              columns={presenceColumns}
              dataSource={data?.agent_presence ?? []}
              pagination={false}
              locale={{ emptyText: <GlassEmpty text="该时段暂无坐席在线或质检数据" compact /> }}
            />
          </Card>
        </Col>
        <Col xs={24} lg={9}>
          <Card variant="borderless" title={t('话后小结分类分布')} loading={loading}>
            {(data?.disposition_breakdown ?? []).length === 0 ? (
              <GlassEmpty text="该时段暂无话后小结记录" compact />
            ) : (
              <Space orientation="vertical" size={10} style={{ width: '100%' }}>
                {(data?.disposition_breakdown ?? []).map((item) => {
                  const meta = CC_DISPOSITION_META[item.disposition]
                  return (
                    <div key={item.disposition} style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 10 }}>
                      <Tag color={meta?.color || 'default'} variant="filled" style={{ minWidth: 82, textAlign: 'center' }}>
                        {meta ? t(meta.label) : item.disposition}
                      </Tag>
                      <div style={{ flex: 1, height: 8, borderRadius: 4, background: 'rgba(148,163,184,0.18)', overflow: 'hidden' }}>
                        <div style={{ width: `${Math.min(100, item.ratio)}%`, height: '100%', background: 'var(--c-primary)', borderRadius: 4 }} />
                      </div>
                      <Text style={{ fontSize: 12, fontVariantNumeric: 'tabular-nums', minWidth: 74, textAlign: 'right' }}>
                        {item.count} ({item.ratio}%)
                      </Text>
                    </div>
                  )
                })}
              </Space>
            )}
          </Card>
        </Col>
      </Row>
    </div>
  )
}
