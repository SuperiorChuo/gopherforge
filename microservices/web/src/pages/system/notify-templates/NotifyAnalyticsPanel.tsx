import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Card, Col, Row, Skeleton, Space, Statistic, Table, Tag, Tooltip, Typography } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import { getNotifyAnalytics, type NotifyDeliveryAnalytics } from '@/api/notify'
import GlassSegmented from '@/components/common/GlassSegmented'

const { Text } = Typography

export default function NotifyAnalyticsPanel() {
  const { t } = useTranslation()
  const [days, setDays] = useState<number>(7)
  const [data, setData] = useState<NotifyDeliveryAnalytics | null>(null)
  const [loading, setLoading] = useState(true)

  const reqIdRef = useRef(0)

  const load = useCallback(async (d: number) => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await getNotifyAnalytics(d)
      if (reqId === reqIdRef.current) setData(res)
    } catch {
      if (reqId === reqIdRef.current) setData(null)
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [])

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

  if (loading && !data) return <Skeleton active paragraph={{ rows: 6 }} />
  if (!data) return <Text type="secondary">{t('加载投递统计失败')}</Text>

  const maxDay = Math.max(1, ...data.daily_trend.map((item) => item.sent + item.failed))

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: 10 }}>
        <GlassSegmented<number>
          size="sm"
          aria-label={t('统计时间窗口')}
          value={days}
          onChange={setDays}
          options={[
            { value: 7, label: t('近 7 天') },
            { value: 30, label: t('近 30 天') },
          ]}
        />
        <Button icon={<ReloadOutlined />} onClick={() => void load(days)}>{t('刷新')}</Button>
      </div>

      <Row gutter={[12, 12]}>
        <Col flex="1 1 150px">
          <Card size="small">
            <Statistic
              title={t('投递成功率')}
              value={data.success_rate}
              suffix="%"
              styles={{ content: { color: data.success_rate >= 95 ? 'var(--c-success)' : 'var(--c-warning)' } }}
            />
          </Card>
        </Col>
        <Col flex="1 1 150px">
          <Card size="small">
            <Statistic title={t('成功送达')} value={data.total_sent} styles={{ content: { color: 'var(--c-primary)' } }} />
          </Card>
        </Col>
        <Col flex="1 1 150px">
          <Card size="small">
            <Statistic
              title={t('投递失败')}
              value={data.total_failed}
              styles={data.total_failed > 0 ? { content: { color: 'var(--c-error)' } } : undefined}
            />
          </Card>
        </Col>
        <Col flex="1 1 150px">
          <Card size="small">
            <Statistic title={t('偏好/免打扰跳过')} value={data.total_skipped} />
          </Card>
        </Col>
        <Col flex="1 1 150px">
          <Card size="small">
            <Statistic
              title={t('死信队列待重放')}
              value={data.dead_outbox}
              styles={data.dead_outbox > 0 ? { content: { color: 'var(--c-error)' } } : undefined}
            />
          </Card>
        </Col>
      </Row>

      <Card size="small" title={t('每日投递趋势（成功 / 失败）')}>
        <div style={{ display: 'flex', alignItems: 'flex-end', gap: 4, height: 84 }}>
          {data.daily_trend.map((item) => {
            const total = item.sent + item.failed
            return (
              <Tooltip
                key={item.date}
                title={t('{{date}}：成功 {{ok}} · 失败 {{fail}}', {
                  date: item.date,
                  ok: item.sent,
                  fail: item.failed,
                })}
              >
                <div
                  style={{
                    flex: 1,
                    minWidth: 6,
                    height: `${Math.max(5, (total / maxDay) * 100)}%`,
                    borderRadius: 3,
                    background:
                      item.failed > 0
                        ? 'linear-gradient(180deg, #f87171, #38bdf8)'
                        : total > 0
                          ? 'linear-gradient(180deg, #38bdf8, #2563eb)'
                          : 'rgba(128,128,128,0.16)',
                  }}
                />
              </Tooltip>
            )
          })}
        </div>
      </Card>

      <Row gutter={[16, 16]}>
        <Col xs={24} lg={12}>
          <Card size="small" title={t('按通道成功率')}>
            <Table
              size="small"
              rowKey="channel"
              loading={loading}
              dataSource={data.by_channel}
              pagination={false}
              columns={[
                { title: t('通道'), dataIndex: 'channel', render: (v: string) => <Tag>{v}</Tag> },
                { title: t('成功'), dataIndex: 'sent', width: 72 },
                {
                  title: t('失败'),
                  dataIndex: 'failed',
                  width: 72,
                  render: (v: number) => (v > 0 ? <Tag color="red">{v}</Tag> : <span className="cell-dim">0</span>),
                },
                { title: t('跳过'), dataIndex: 'skipped', width: 72 },
                {
                  title: t('成功率'),
                  dataIndex: 'success_rate',
                  width: 90,
                  render: (v: number) => <Tag color={v >= 95 ? 'green' : v >= 80 ? 'orange' : 'red'}>{v}%</Tag>,
                },
              ]}
            />
          </Card>
        </Col>
        <Col xs={24} lg={12}>
          <Card size="small" title={t('高频模板投递分布')}>
            <Table
              size="small"
              rowKey="template_code"
              loading={loading}
              dataSource={data.by_template}
              pagination={false}
              columns={[
                { title: t('模板码'), dataIndex: 'template_code', render: (v: string) => <span className="cell-mono">{v}</span> },
                { title: t('总计'), dataIndex: 'total', width: 72 },
                { title: t('成功'), dataIndex: 'sent', width: 72 },
                {
                  title: t('失败'),
                  dataIndex: 'failed',
                  width: 72,
                  render: (v: number) => (v > 0 ? <Tag color="red">{v}</Tag> : <span className="cell-dim">0</span>),
                },
              ]}
            />
          </Card>
        </Col>
      </Row>
    </Space>
  )
}
