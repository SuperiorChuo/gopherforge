import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

export interface TrendPoint {
  t: number
  value: number
}

interface TrendChartProps {
  points: TrendPoint[]
  height?: number
  unit?: string
  loading?: boolean
}

const PAD = { top: 22, right: 16, bottom: 26, left: 60 }

/**
 * Lightweight self-drawn SVG line chart for metric trends. No chart
 * dependency — theme-aware via the semantic CSS variables (--c-cyan line,
 * --text-tertiary labels, --card-bg tooltip).
 */
export default function TrendChart({ points, height = 168, unit = '', loading }: TrendChartProps) {
  const { t } = useTranslation()
  const wrapRef = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)

  useEffect(() => {
    const el = wrapRef.current
    if (!el) return
    const update = () => setWidth(el.clientWidth)
    update()
    const ro = new ResizeObserver(update)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  const chart = useMemo(() => {
    if (!points.length || width <= 0) return null
    const values = points.map((p) => p.value)
    let min = Math.min(...values)
    let max = Math.max(...values)
    if (max === min) {
      // 平线也渲染在中间
      max += 1
      min -= 1
    }
    const span = max - min || 1
    const plotW = width - PAD.left - PAD.right
    const plotH = height - PAD.top - PAD.bottom
    const x = (i: number) => PAD.left + (points.length === 1 ? 0.5 : i / (points.length - 1)) * plotW
    const y = (v: number) => PAD.top + (1 - (v - min) / span) * plotH
    const line = points.map((p, i) => `${i === 0 ? 'M' : 'L'}${x(i).toFixed(1)},${y(p.value).toFixed(1)}`).join(' ')
    const area = `${line} L${x(points.length - 1).toFixed(1)},${(height - PAD.bottom).toFixed(1)} L${PAD.left},${(height - PAD.bottom).toFixed(1)} Z`
    return { min, max, span, plotW, plotH, x, y, line, area, last: points[points.length - 1] }
  }, [points, width, height])

  const [hover, setHover] = useState<number | null>(null)

  const handleMove = (e: React.MouseEvent<SVGSVGElement>) => {
    if (!points.length) return
    const rect = e.currentTarget.getBoundingClientRect()
    const px = e.clientX - rect.left
    const i = Math.round(((px - PAD.left) / (rect.width - PAD.left - PAD.right)) * (points.length - 1))
    setHover(Math.max(0, Math.min(points.length - 1, i)))
  }

  if (loading || !chart) {
    // Keep measuring the same root div while the first samples are loading.
    return (
      <div ref={wrapRef} style={{ height, display: 'grid', placeItems: 'center' }} className="cell-muted">
        {loading ? t('加载中…') : t('暂无采样数据')}
      </div>
    )
  }

  const gridY = [0, 0.5, 1]
  const hoverPoint = hover !== null ? points[hover] : null

  return (
    <div ref={wrapRef} style={{ width: '100%' }}>
      <svg
        width={width}
        height={height}
        onMouseMove={handleMove}
        onMouseLeave={() => setHover(null)}
        style={{ display: 'block' }}
      >
        {gridY.map((f) => {
          const gy = chart.y(chart.min + f * chart.span)
          const val = chart.min + f * chart.span
          return (
            <g key={f}>
              <line x1={PAD.left} x2={width - PAD.right} y1={gy} y2={gy} stroke="var(--c-border, rgba(148,163,184,.16))" strokeDasharray="3 3" />
              <text
                x={PAD.left - 8}
                y={gy + 4}
                textAnchor="end"
                fontSize={11}
                fill="var(--text-tertiary)"
                style={{ fontVariantNumeric: 'tabular-nums' }}
              >
                {fmtValue(val, unit)}
              </text>
            </g>
          )
        })}
        {points.length === 1 ? (
          <circle cx={chart.x(0)} cy={chart.y(chart.last.value)} r={3} fill="var(--c-cyan)" />
        ) : (
          <>
            <path d={chart.area} fill="var(--c-cyan)" opacity={0.1} />
            <path d={chart.line} fill="none" stroke="var(--c-cyan)" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" />
          </>
        )}
        {hover !== null && hoverPoint && (() => {
          const hx = chart.x(hover)
          const labelX = Math.max(PAD.left + 44, Math.min(width - PAD.right - 44, hx))
          return (
            <g>
              <line x1={hx} x2={hx} y1={PAD.top} y2={height - PAD.bottom} stroke="var(--text-tertiary)" strokeDasharray="2 3" />
              <circle cx={hx} cy={chart.y(hoverPoint.value)} r={4} fill="var(--c-cyan)" stroke="var(--app-bg)" strokeWidth={2} />
              <text
                x={labelX}
                y={PAD.top - 7}
                textAnchor="middle"
                fontSize={11}
                fill="var(--text-secondary)"
                style={{ fontVariantNumeric: 'tabular-nums' }}
              >
                {fmtValue(hoverPoint.value, unit)} · {fmtTime(hoverPoint.t)}
              </text>
            </g>
          )
        })()}
      </svg>
    </div>
  )
}

function fmtValue(v: number, unit: string): string {
  const norm = unit.trim().toLowerCase()
  if (norm === 'percent' || norm === '%') {
    const rounded = Math.abs(v) >= 100 ? v.toFixed(0) : v.toFixed(1)
    return `${rounded}%`
  }
  if (norm === 'bytes' || norm === 'byte' || norm === 'b') {
    const abs = Math.abs(v)
    if (abs >= 1024 ** 3) return `${(v / 1024 ** 3).toFixed(1)} GB`
    if (abs >= 1024 ** 2) return `${(v / 1024 ** 2).toFixed(1)} MB`
    if (abs >= 1024) return `${(v / 1024).toFixed(1)} KB`
    return `${Math.round(v)} B`
  }
  if (norm === 'ms') {
    const rounded = Math.abs(v) >= 100 ? v.toFixed(0) : v.toFixed(1)
    return `${rounded}ms`
  }
  if (norm === 'count' || !norm) {
    if (Math.abs(v) >= 1000) return v.toFixed(0)
    return Number.isInteger(v) ? String(v) : v.toFixed(1)
  }
  const rounded = Math.abs(v) >= 1000 ? v.toFixed(0) : v.toFixed(1)
  return `${rounded} ${unit}`
}

function fmtTime(t: number): string {
  const d = new Date(t)
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  return `${hh}:${mm}`
}
