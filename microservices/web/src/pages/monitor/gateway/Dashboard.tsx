import { useEffect, useMemo, useRef, useState } from 'react'
import { Alert, Button, Select, Table, Tooltip } from 'antd'
import { ArrowRightOutlined, CheckCircleOutlined, ClockCircleOutlined, CloudServerOutlined, ExclamationCircleOutlined, LineChartOutlined, TableOutlined, WarningOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { gatewayAlertClient, getGatewayTrends, type GatewayOverview, type GatewayTrendRange, type GatewayTrends } from '@/api/monitor/gateway'
import type { MonitorAlertEvent, MonitorAlertRule, MonitorAlertSummary, ServiceHealthRow } from '@/api/monitor'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import type { RenderEventAction } from '../alerts/EventsTab'
import MetricChart from './MetricChart'
import { dashboardServices, metricDefinitions, metricNumber, metricTime, replayMetric, type ServiceState, type TrendMetric } from './dashboard-data'
import './dashboard.css'

interface Props {
  overview: GatewayOverview | null
  overviewFailed: boolean
  health: ServiceHealthRow[]
  healthFailed: boolean
  refreshKey: number
  renderEventAction: RenderEventAction
}
const stateLabels: Record<ServiceState, string> = { healthy: '后端正常', degraded: '部分后端异常', down: '后端不可用', unknown: '状态未知' }
const metricKeys: TrendMetric[] = ['qps', 'error_percent', 'p99_ms']
const delivery = { sent: '已发送', failed: '失败', pending: '等待发送', skipped: '已跳过' }
const alertsURL = '/monitor/gateway?tab=alerts'

export default function GatewayDashboard({ overview, overviewFailed, health, healthFailed, refreshKey, renderEventAction }: Props) {
  const { t } = useTranslation()
  const [service, setService] = useState('')
  const [range, setRange] = useState<GatewayTrendRange>('1h')
  const [metric, setMetric] = useState<TrendMetric>('qps')
  const [table, setTable] = useState(false)
  const [trend, setTrend] = useState<GatewayTrends | null>(null)
  const [trendFailure, setTrendFailure] = useState<{ service: string; range: GatewayTrendRange } | null>(null)
  const trendError = trendFailure?.service === service && trendFailure.range === range
  const [loading, setLoading] = useState(true)
  const [refresh, setRefresh] = useState(0)
  const [summary, setSummary] = useState<MonitorAlertSummary | null>(null)
  const [events, setEvents] = useState<MonitorAlertEvent[] | null>(null)
  const [firing, setFiring] = useState<MonitorAlertRule[] | null>(null)
  const [notifyFailed, setNotifyFailed] = useState<number | null>(null)
  const [alertErrors, setAlertErrors] = useState<string[]>([])
  const [ranking, setRanking] = useState<'error_rate' | 'p99_ms'>('p99_ms')
  const trendRef = useRef<HTMLElement>(null)
  const overviewWarnings = Array.isArray(overview?.warnings) ? overview.warnings : []
  const services = useMemo(() => dashboardServices(Array.isArray(overview?.routes) ? overview.routes : []), [overview])
  const topologyUnknown = !overview || overviewFailed || overviewWarnings.includes('Traefik is unavailable')
  const metricsUnknown = !overview || overviewFailed || overviewWarnings.some(w => w.includes('Metrics unavailable') || w.includes('Prometheus'))
  const sampled = services.filter(s => overview?.metrics?.[s.name]?.qps != null)
  const qps = sampled.reduce((sum, s) => sum + (overview?.metrics?.[s.name]?.qps ?? 0), 0)
  const ranked = services.flatMap(s => {
    const raw = overview?.metrics?.[s.name]?.[ranking]
    return raw != null && Number.isFinite(raw) && raw > 0 ? [{ name: s.name, value: ranking === 'error_rate' ? raw * 100 : raw }] : []
  }).sort((a, b) => b.value - a.value).slice(0, 8)
  const activeTrend = trend?.service === service && trend?.range === range ? trend : null
  const points = activeTrend?.points ?? []
  const selected = metricDefinitions[metric]
  const currentSummary = alertErrors.includes('告警统计') ? null : summary
  const retry = () => setRefresh(v => v + 1)
  function showService(name: string, nextMetric?: TrendMetric) {
    setService(name)
    if (nextMetric) setMetric(nextMetric)
    setTable(false)
    trendRef.current?.focus({ preventScroll: true })
    trendRef.current?.scrollIntoView({ block: 'start' })
  }

  useEffect(() => {
    let active = true, busy = false
    const load = async () => {
      if (busy || document.hidden) return
      busy = true
      setLoading(true)
      try {
        const next = await getGatewayTrends(service, range)
        if (active) { setTrend(next); setTrendFailure(null) }
      } catch { if (active) setTrendFailure({ service, range }) }
      finally { busy = false; if (active) setLoading(false) }
    }
    void load()
    const timer = window.setInterval(load, 30000)
    return () => { active = false; window.clearInterval(timer) }
  }, [service, range, refresh, refreshKey])

  useEffect(() => {
    let active = true, busy = false
    const load = async () => {
      if (busy || document.hidden) return
      busy = true
      const results = await Promise.allSettled([
        gatewayAlertClient.getSummary(),
        gatewayAlertClient.getEvents({ page: 1, page_size: 8 }),
        gatewayAlertClient.getEvents({ page: 1, page_size: 1, notify_status: 'failed' }),
        gatewayAlertClient.getRules({ page: 1, page_size: 3, enabled: true, state: 'firing' }),
      ])
      if (active) {
        const [s, e, n, f] = results
        if (s.status === 'fulfilled') setSummary(s.value)
        if (e.status === 'fulfilled') setEvents(e.value.list ?? [])
        if (n.status === 'fulfilled') setNotifyFailed(n.value.total)
        if (f.status === 'fulfilled') setFiring(f.value.list ?? [])
        setAlertErrors(results.flatMap((result, i) => result.status === 'rejected' ? [['告警统计', '最近事件', '通知统计', '当前告警'][i]] : []))
      }
      busy = false
    }
    void load()
    const timer = window.setInterval(load, 30000)
    return () => { active = false; window.clearInterval(timer) }
  }, [refresh, refreshKey])

  const serviceOptions = services.map(s => ({ value: s.name, label: s.name }))
  if (service && !serviceOptions.some(s => s.value === service)) serviceOptions.unshift({ value: service, label: `${service} · ${t('当前路由中不存在')}` })
  const rankUnit = ranking === 'error_rate' ? '%' : 'ms'
  return <div className="gw-dashboard">
    <section className="gw-trace" ref={trendRef} tabIndex={-1} aria-label={t('流量与响应趋势')}>
      <header className="gw-trace-head">
        <h3>{t('流量与响应趋势')}</h3>
        <div className="gw-filters">
          <Select size="small" aria-label={t('选择趋势服务')} showSearch optionFilterProp="label" value={service} onChange={setService} options={[{ value: '', label: t('全部服务') }, ...serviceOptions]} />
          <GlassSegmented size="sm" aria-label={t('趋势时间范围')} value={range} onChange={setRange} options={['1h', '6h', '24h']} />
        </div>
      </header>
      {trendError && <Alert type="warning" showIcon title={t('历史趋势读取失败，当前筛选已有结果可能过期')} action={<Button onClick={retry}>{t('重试')}</Button>} />}
      {table ? <Table className="gw-sample-table" size="small" rowKey="timestamp" dataSource={points} loading={loading && !points.length} scroll={{ x: 550 }} pagination={{ pageSize: 10, showSizeChanger: false }} columns={[
        { title: t('采样时间'), dataIndex: 'timestamp', render: (at: number) => new Date(at).toLocaleString() },
        ...metricKeys.map(key => ({ title: `${t(metricDefinitions[key].title)} (${metricDefinitions[key].unit})`, dataIndex: key, render: metricNumber })),
      ]} /> : <div className="gw-instrument">
        <div className="gw-metrics" role="group" aria-label={t('曲线指标')}>
          {metricKeys.map(key => <button key={key} type="button" aria-pressed={metric === key} onClick={() => setMetric(key)}>
            <span>{t(metricDefinitions[key].title)}</span>
            <span className="gw-reading"><strong>{metricNumber(points.at(-1)?.[key])}</strong><small>{metricDefinitions[key].unit}</small></span>
          </button>)}
        </div>
        <div className="gw-scope">
          <div className="gw-plot-caption"><b>{t(selected.title)} <small>/ {selected.unit}</small></b><time>{points.length > 0 && `${metricTime(points[0].timestamp)} — ${metricTime(points.at(-1)!.timestamp)}`}</time></div>
          <MetricChart key={`${service}:${range}:${metric}`} title={t(selected.title)} unit={selected.unit} metric={metric} points={points} loading={loading} />
        </div>
      </div>}
      <footer className="gw-chart-foot">
        <span>{t('最近采集')} {points.length ? metricTime(points.at(-1)!.timestamp) : '—'}</span>
        <Tooltip title={t('真实历史采样 · 每个采样点使用近 5 分钟窗口，缺测保留断点')}><span className="gw-step">{activeTrend && `${activeTrend.step_seconds} s · ${t('采样间隔')}`}</span></Tooltip>
        <Button type="text" size="small" icon={table ? <LineChartOutlined /> : <TableOutlined />} onClick={() => setTable(!table)}>{table ? t('图表') : t('数据表')}</Button>
      </footer>
      {metric === 'p99_ms' && !service && !table && <p className="gw-quantile-note">{t('总览 P99 由请求耗时分布计算')}</p>}
    </section>
    <section className="gw-status" aria-label={t('服务状态')}>
      <header className="gw-section-heading"><h3>{t('服务状态')}</h3><span className="gw-meta">{t('全部服务')} · {overview ? metricTime(new Date(overview.checked_at).getTime()) : '—'}</span></header>
      <div className="gw-stat-grid">
        <div className="gw-stat"><span>{t('健康服务')}</span><b>{topologyUnknown ? '—' : services.filter(s => s.state === 'healthy').length}<small> / {topologyUnknown ? '—' : services.length}</small></b>
          {!topologyUnknown && services.length > 0 && <div className="gw-health-strip" aria-hidden="true">{services.map(s => <i key={s.name} className={`gw-${s.state}`} title={`${s.name} · ${t(stateLabels[s.state])}`} />)}</div>}
        </div>
        <div className="gw-stat"><span>{t('健康后端实例')}</span><b>{topologyUnknown ? '—' : services.reduce((n, s) => n + s.healthy, 0)}<small> / {topologyUnknown ? '—' : services.reduce((n, s) => n + s.instances, 0)}</small></b><p>{t('按网关后端状态统计')}</p></div>
        <div className="gw-stat"><span>{t('当前请求速率')}</span><b>{metricsUnknown || topologyUnknown || !sampled.length ? '—' : metricNumber(qps)}<small> req/s</small></b><p>{t('已采样服务')} {metricsUnknown || topologyUnknown ? '—' : `${sampled.length}/${services.length}`} · {t('近 5 分钟速率')}</p></div>
        <div className="gw-stat"><Link className="gw-alert-link" to={alertsURL}>{t('当前告警')} <ArrowRightOutlined /></Link><b>{currentSummary?.firing ?? '—'}</b><p>{t('等待确认')} {currentSummary?.pending ?? '—'} · {t('样本不足')} {currentSummary?.no_data ?? '—'}</p></div>
      </div>
      <div className="gw-incident">
        {alertErrors.includes('当前告警') ? <p>{t('当前告警暂不可用')}</p> : firing?.length ? <ul>{firing.map(rule => <li key={rule.id}>
          <WarningOutlined /><div><Link to={`${alertsURL}&rule_id=${rule.id}`}>{rule.name}</Link><p>{rule.target || t('网关策略')}{rule.firing_since && ` · ${metricTime(new Date(rule.firing_since).getTime())}`}</p>
          {rule.target && replayMetric(rule.metric) && <button type="button" onClick={() => showService(rule.target!, replayMetric(rule.metric))}>{t('查看服务曲线')} ↗</button>}</div>
        </li>)}</ul> : <p className="gw-incident-empty">{firing ? <><CheckCircleOutlined /> {t('暂无触发中的告警')}</> : t('等待采样')}</p>}
        <Tooltip title={t('全部历史事件中尚未成功的投递')}><span className="gw-delivery">{t('通知失败')} · {alertErrors.includes('通知统计') ? '—' : notifyFailed ?? '—'}</span></Tooltip>
      </div>
    </section>
    {!!alertErrors.length && <Alert type="warning" showIcon title={t('部分告警数据读取失败，已保留上次结果')} description={alertErrors.map(e => t(e)).join(' / ')} action={<Button onClick={retry}>{t('重试')}</Button>} />}
    <div className="gw-bottom-grid">
      <section className="gw-section">
        <div className="gw-section-heading"><div><h3>{t('服务指标排行')}</h3><p>{t('当前近 5 分钟指标 · 前 8 项')}</p></div><GlassSegmented size="sm" aria-label={t('服务指标排行')} value={ranking} onChange={setRanking} options={[{ value: 'p99_ms', label: 'P99' }, { value: 'error_rate', label: '5xx' }]} /></div>
        {metricsUnknown || topologyUnknown ? <GlassEmpty text="指标暂不可用" compact /> : !ranked.length ? <GlassEmpty text="暂无非零采样，请结合服务状态与缺测信息判断" compact /> : <div className="gw-ranking">{ranked.map(s => <Tooltip key={s.name} title={`${s.name} · ${metricNumber(s.value)} ${rankUnit}`}>
          <button onClick={() => showService(s.name, ranking === 'error_rate' ? 'error_percent' : 'p99_ms')}><span>{s.name}</span><span className="gw-bar-track"><i style={{ width: `${s.value / ranked[0].value * 100}%` }} /></span><strong>{metricNumber(s.value)} {rankUnit}</strong></button>
        </Tooltip>)}</div>}
      </section>
      <section className="gw-section">
        <div className="gw-section-heading"><div><h3>{t('告警时间线')}</h3><p>{t('全部服务 · 最近 8 条触发与恢复事件')}</p></div><Link to={`${alertsURL}&view=events`}>{t('全部事件')} <ArrowRightOutlined /></Link></div>
        {!events?.length ? <p className="gw-timeline-empty"><ClockCircleOutlined /> {events ? t('暂无告警事件') : t('等待事件数据')}</p> : <ol className="gw-timeline">{events.map(event => <li key={event.id} className={event.status === 'resolved' ? 'gw-healthy' : 'gw-down'}>
          <span className="gw-event-marker">{event.status === 'resolved' ? <CheckCircleOutlined /> : <WarningOutlined />}</span><div>
            <div className="gw-event-title">{event.rule_id ? <Link to={`${alertsURL}&rule_id=${event.rule_id}`}>{event.rule_name}</Link> : <strong>{event.rule_name}</strong>}<span>{event.status === 'resolved' ? t('已恢复') : t('已触发')}</span></div>
            <p>{event.target || t('网关策略')} · {new Date(event.created_at).toLocaleString()}</p><div className="gw-event-actions"><p>{t('通知')} · {t(delivery[event.notify_status])}</p>
              {renderEventAction(event)}
            </div>
          </div>
        </li>)}</ol>}
      </section>
    </div>
    <section className="gw-section">
      <div className="gw-section-heading"><div><h3>{t('服务健康矩阵')}</h3><p>{t('点击服务查看趋势；网关后端状态与应用探活分别展示。')}</p></div></div>
      {topologyUnknown || !services.length ? <GlassEmpty text={topologyUnknown ? '服务拓扑暂不可用' : '暂无网关服务'} compact /> : <div className="gw-service-grid">{services.map(s => {
        const probe = health.find(h => h.name === s.name.split('@')[0])
        return <button key={s.name} className={`gw-service gw-${s.state}`} aria-pressed={service === s.name} onClick={() => showService(s.name)}>
          <span className="gw-service-top"><CloudServerOutlined /><b>{s.name}</b><ArrowRightOutlined /></span>
          <span className="gw-service-status">{s.state === 'healthy' ? <CheckCircleOutlined /> : <ExclamationCircleOutlined />}{t(stateLabels[s.state])}<strong>{s.healthy}/{s.instances}</strong></span>
          <span className="gw-service-probe">{t('应用探活')} · {healthFailed || !probe ? t('暂无数据') : probe.ok ? t('正常') : t('异常')}</span>
        </button>
      })}</div>}
    </section>
  </div>
}
