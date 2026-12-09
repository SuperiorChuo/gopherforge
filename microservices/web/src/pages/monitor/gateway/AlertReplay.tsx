import { useEffect, useState } from 'react'
import { Alert, Button, Modal, Spin, Table } from 'antd'
import { useTranslation } from 'react-i18next'
import type { MonitorAlertEvent } from '@/api/monitor'
import { getGatewayAlertReplay, type GatewayAlertReplay, type GatewayTrendPoint } from '@/api/monitor/gateway'
import GlassSegmented from '@/components/common/GlassSegmented'
import { eventFraction, metricDefinitions, metricNumber, replayMetric } from './dashboard-data'
import MetricChart from './MetricChart'

const snapshotNumber = new Intl.NumberFormat(undefined, { maximumSignificantDigits: 15 })

export default function AlertReplay({ event, onClose }: { event: MonitorAlertEvent; onClose: () => void }) {
  const { t } = useTranslation()
  const [attempt, setAttempt] = useState(0)
  const [result, setResult] = useState<{ attempt: number; data: GatewayAlertReplay | null; asOf: number } | null>(null)
  const [view, setView] = useState<'chart' | 'table'>('chart')

  useEffect(() => {
    const controller = new AbortController()
    const finish = (data: GatewayAlertReplay | null) => {
      if (!controller.signal.aborted) setResult({ attempt, data, asOf: Date.now() })
    }
    void getGatewayAlertReplay(event.id, controller.signal).then(finish, () => finish(null))
    return () => controller.abort()
  }, [event.id, attempt])

  const retry = () => setAttempt(value => value + 1)
  const loading = result?.attempt !== attempt
  const data = result?.data
  const metric = replayMetric(data?.metric ?? event.metric)
  if (!metric) return null
  const { title, unit } = metricDefinitions[metric]
  // The selected timeline record is already a saved observation. Keep it visible
  // while loading and when either the event lookup or Prometheus is unavailable.
  const firing = data ? data.firing : event.status === 'firing' ? event : null
  const resolved = data ? data.resolved : event.status === 'resolved' ? event : null
  const trends = data?.trends
  const asOf = result?.asOf ?? 0
  const future = trends && trends.end > asOf
  const hasSamples = trends?.points.some(p => p[metric] != null)
  const unitValue = (value: number) => `${snapshotNumber.format(value)} ${unit}`
  const retryButton = <Button size="small" loading={loading} onClick={retry}>{t('重试')}</Button>

  return <Modal open className="gw-replay-modal" title={t('告警现场回看')} onCancel={onClose} footer={null} width="min(850px, calc(100vw - 32px))">
    <div className="gw-dashboard gw-replay">
      <header className="gw-replay-heading"><h3>{event.rule_name}</h3><p><code>{data?.target ?? event.target}</code> · {t(title)}</p></header>
      <dl className="gw-replay-readings">
        {firing && <><div><dt><i className="gw-key-firing" />{t('已触发')}</dt><dd><strong>{unitValue(firing.value)}</strong><time dateTime={firing.created_at}>{new Date(firing.created_at).toLocaleString()}</time></dd></div>
          <div><dt><i className="gw-key-threshold" />{t('触发时阈值')}</dt><dd><strong>{unitValue(firing.threshold)}</strong></dd></div></>}
        <div><dt><i className="gw-key-resolved" />{t('恢复记录')}</dt><dd>{resolved ? <><strong>{unitValue(resolved.value)}</strong><time dateTime={resolved.created_at}>{new Date(resolved.created_at).toLocaleString()}</time>
          {trends && eventFraction(resolved, trends.start, trends.end) == null && <span>{t('恢复时间在回看窗口之外')}</span>}</> : data ? <span>{t('暂无可确认的恢复记录')}</span> : '—'}</dd></div>
      </dl>
      {loading && <div role="status" className="gw-replay-loading"><Spin size="small" /> {t('正在读取历史采样…')}</div>}
      {!loading && !data && <Alert showIcon type="warning" title={t('现场记录读取失败')} action={retryButton} />}
      {data && !firing && <Alert showIcon type="info" title={t('未找到可确认的触发记录，无法定位回看窗口')} />}
      {data && firing && !trends && <Alert showIcon type="warning" title={t('历史采样读取失败，事件记录已保留')} action={retryButton} />}
      {firing && trends && <section className="gw-replay-trend" aria-label={t('触发前后各 30 分钟')}>
        <header className="gw-section-heading"><div><h3>{t(title)} <small>{unit}</small></h3><p>{t('触发前后各 30 分钟')}</p></div>
          <GlassSegmented size="sm" aria-label={t('历史采样视图')} value={view} onChange={setView} options={[{ value: 'chart', label: t('图表') }, { value: 'table', label: t('数据表') }]} />
        </header>
        {view === 'chart' ? <MetricChart title={t(title)} unit={unit} metric={metric} points={trends.points} loading={loading} replay={{ firing, resolved, asOf }} /> :
          <Table<GatewayTrendPoint> size="small" rowKey="timestamp" dataSource={trends.points} scroll={{ x: 'max-content' }} pagination={{ pageSize: 10, showSizeChanger: false, simple: true }} columns={[
            { title: t('采样时间'), dataIndex: 'timestamp', className: 'cell-time', render: (at: number) => new Date(at).toLocaleString() },
            { title: `${t(title)} (${unit})`, key: metric, render: (_, point) => point.timestamp > asOf ? t('尚未采集') : point[metric] == null ? t('缺测') : metricNumber(point[metric]) },
          ]} />}
        <footer className="gw-chart-foot"><span>{trends.step_seconds} s · {t('采样间隔')}</span>
          {!hasSamples && <span>{t('此窗口暂无历史采样')}</span>}
          {future && <><span>{t('窗口尚未结束，后续时段尚未采集')}</span><Button size="small" type="text" loading={loading} onClick={retry}>{t('刷新')}</Button></>}
        </footer>
      </section>}
    </div>
  </Modal>
}
