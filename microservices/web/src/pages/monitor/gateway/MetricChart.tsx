import { useEffect, useId, useRef, useState, type PointerEvent } from 'react'
import { useTranslation } from 'react-i18next'
import type { GatewayReplayEvent, GatewayTrendPoint } from '@/api/monitor/gateway'
import { metricAxis, metricNumber, metricTime, replayMarkers, sampleRuns, type TrendMetric } from './dashboard-data'

interface Props {
  title: string
  unit: string
  metric: TrendMetric
  points: GatewayTrendPoint[]
  loading: boolean
  replay?: { firing: GatewayReplayEvent; resolved: GatewayReplayEvent | null; asOf: number }
}

export default function MetricChart({ title, unit, metric, points, loading, replay }: Props) {
  const { t } = useTranslation()
  const ref = useRef<HTMLDivElement>(null)
  const gradient = useId()
  const [width, setWidth] = useState(320)
  const [cursor, setCursor] = useState<number | null>(null)
  useEffect(() => {
    const node = ref.current
    if (!node) return
    const measure = () => setWidth(Math.max(100, node.clientWidth))
    const observer = new ResizeObserver(measure)
    observer.observe(node)
    measure()
    return () => observer.disconnect()
  }, [])

  const height = width < 440 ? 178 : 240
  const left = 48, right = width - 8, top = 17, bottom = height - 27
  const last = points.length - 1
  const values = points.map((p) => p[metric])
  const runs = sampleRuns(values)
  const start = points[0]?.timestamp ?? 0, end = points[last]?.timestamp ?? 0
  const markers = replay ? replayMarkers(replay.firing, replay.resolved, start, end) : []
  const futureFraction = replay && end > start && replay.asOf < end ? Math.max(0, (replay.asOf - start) / (end - start)) : null
  const peak = Math.max(replay?.firing.threshold ?? 0, ...markers.map(m => m.event.value), ...runs.flatMap(run => run.map(p => p.value)))
  const ceiling = peak > 0 ? peak * 1.1 : 1
  const x = (index: number) => left + index / Math.max(1, last) * (right - left)
  const y = (value: number) => bottom - value / ceiling * (bottom - top)
  const xTicks = [...new Set((width < 470 ? [0, .5, 1] : [0, .25, .5, .75, 1]).map(f => Math.round(f * last)))]
  const focused = cursor == null ? undefined : points[cursor]
  const move = (index: number) => setCursor(last < 0 ? null : Math.max(0, Math.min(last, index)))

  function inspect(event: PointerEvent<SVGSVGElement>) {
    const rect = event.currentTarget.getBoundingClientRect()
    move(Math.round(((event.clientX - rect.left) * width / rect.width - left) / (right - left) * last))
  }

  return <div ref={ref} className="gw-plot" aria-busy={loading}>
    <svg width="100%" height={height} viewBox={`0 0 ${width} ${height}`} role="group" tabIndex={0}
      aria-label={`${title} · ${t('左右方向键查看采样点，或切换数据表')}`}
      onFocus={() => setCursor(previous => previous ?? (last >= 0 ? last : null))} onBlur={() => setCursor(null)}
      onKeyDown={(event) => {
        if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
        event.preventDefault()
        move((cursor ?? last) + (event.key === 'ArrowLeft' ? -1 : 1))
      }}
      onPointerMove={inspect} onPointerUp={inspect}
      onPointerLeave={event => { if (event.pointerType !== 'touch') setCursor(null) }}>
      <defs><linearGradient id={gradient} x1="0" y1="0" x2="0" y2="1" gradientUnits="objectBoundingBox">
        <stop offset="0%" stopColor="var(--gw-series)" stopOpacity=".24" />
        <stop offset="100%" stopColor="var(--gw-series)" stopOpacity=".025" />
      </linearGradient></defs>
      {futureFraction != null && <rect className="gw-future-window" x={x(futureFraction * last)} y={top} width={(1 - futureFraction) * (right - left)} height={bottom - top} />}
      {[0, .5, 1].map(f => <g key={f}>
        <line x1={left} x2={right} y1={y(f * ceiling)} y2={y(f * ceiling)} className="gw-gridline" />
        {(runs.length > 0 || replay) && <text x={left - 8} y={y(f * ceiling) + 3} textAnchor="end" className="gw-axis">{metricAxis(f * ceiling)}</text>}
      </g>)}
      {last >= 0 && xTicks.map(i => <text key={i} x={x(i)} y={height - 5} textAnchor={i === 0 ? 'start' : i === last ? 'end' : 'middle'} className="gw-axis">{metricTime(points[i].timestamp)}</text>)}
      {runs.map(run => {
        const first = run[0], end = run[run.length - 1]
        const path = run.map((p, i) => `${i === 0 ? 'M' : 'L'}${x(p.index)},${y(p.value)}`).join(' ')
        return <g key={first.index}>
          {run.length > 1 && <><path className="gw-area" d={`${path} L${x(end.index)},${bottom} L${x(first.index)},${bottom} Z`} fill={`url(#${gradient})`} /><path className="gw-series-line" d={path} /></>}
          {(run.length === 1 || end.index === last) && <circle className="gw-series-dot" cx={x(end.index)} cy={y(end.value)} r={4} />}
        </g>
      })}
      {replay && <line className="gw-threshold-line" x1={left} x2={right} y1={y(replay.firing.threshold)} y2={y(replay.firing.threshold)} />}
      {markers.map(({ kind, event, fraction }) => <g key={kind} className={`gw-replay-marker gw-replay-${kind}`} transform={`translate(${x(fraction * last)},0)`}>
        <title>{kind === 'firing' ? t('已触发') : t('已恢复')} · {new Date(event.created_at).toLocaleString()} · {metricNumber(event.value)} {unit}</title>
        <line x1={0} x2={0} y1={top} y2={bottom} />
        {kind === 'firing' ? <path transform={`translate(0,${y(event.value)})`} d="M0,-6 L6,0 L0,6 L-6,0 Z" /> : <circle cy={y(event.value)} r={5} />}
      </g>)}
      {focused && cursor != null && <g>
        <line className="gw-crosshair" x1={x(cursor)} x2={x(cursor)} y1={top} y2={bottom} />
        {focused[metric] != null && <circle className="gw-series-dot" cx={x(cursor)} cy={y(focused[metric])} r={4} />}
      </g>}
    </svg>
    {!runs.length && !replay && <div className="gw-chart-empty">{loading ? t('正在读取历史采样…') : t('暂无采样数据')}</div>}
    {focused && cursor != null && <div className="gw-chart-tooltip" role="status" style={{ left: Math.max(0, Math.min(width - 164, x(cursor) - 80)) }}><span>{metricTime(focused.timestamp)}</span><strong>{replay && focused.timestamp > replay.asOf ? t('尚未采集') : focused[metric] == null && replay ? t('缺测') : `${metricNumber(focused[metric])} ${unit}`}</strong></div>}
  </div>
}
