import { Card } from 'antd'
import { PrecisionDampedDial, type DialTone } from '@/components/dinggao'

// 用量三档色。取主题变量，亮/暗各自的深浅由 index.css 里的 --c-* 决定，
// 这里不再按 mode 分两张表。
const USAGE_COLORS = {
  high: 'var(--c-error)',
  mid: 'var(--c-warning)',
  low: 'var(--c-primary)',
}

const USAGE_TONES: Record<'high' | 'mid' | 'low', DialTone> = {
  high: 'danger',
  mid: 'warning',
  low: 'blue',
}

// 玻璃透光色:同色但极低透明度,由 .stat-card 的 --tint 消费
const USAGE_TINTS = {
  high: 'rgba(248, 113, 113, 0.14)',
  mid: 'rgba(251, 191, 36, 0.12)',
  low: 'rgba(56, 189, 248, 0.11)',
}

function usageLevel(pct: number): 'high' | 'mid' | 'low' {
  return pct >= 90 ? 'high' : pct >= 70 ? 'mid' : 'low'
}

interface MonitorGaugeCardProps {
  title: string
  icon: React.ReactNode
  percent: number
  footer: React.ReactNode
  index: number
  /** 用量分档阈值,默认 90/70;连接数等敏感指标可传更低阈值 */
  level?: 'high' | 'mid' | 'low'
  /** 表盘底部追踪微标签（默认 UTIL） */
  sublabel?: string
}

export default function MonitorGaugeCard({
  title,
  icon,
  percent,
  footer,
  index,
  level,
  sublabel = 'UTIL',
}: MonitorGaugeCardProps) {
  const pct = Math.round(percent)
  const lv = level ?? usageLevel(pct)
  const color = USAGE_COLORS[lv]
  return (
    <Card
      className="monitor-gauge-card stat-card glass-rise"
      style={{ '--tint': USAGE_TINTS[lv], '--i': index } as React.CSSProperties}
    >
      <div className="monitor-gauge-head">
        <span className="monitor-gauge-icon" style={{ color }}>
          {icon}
        </span>
        <span className="monitor-gauge-title">{title}</span>
      </div>
      <div className="monitor-gauge-body">
        <div className="monitor-gauge-halo">
          <PrecisionDampedDial
            percent={percent}
            size={156}
            tone={USAGE_TONES[lv]}
            sublabel={sublabel}
            ariaLabel={title}
          />
        </div>
      </div>
      <div className="monitor-gauge-foot">{footer}</div>
    </Card>
  )
}
