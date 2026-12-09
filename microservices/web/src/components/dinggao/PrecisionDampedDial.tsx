import { useEffect, useRef } from 'react'
import { useThemeMode } from '@/theme/ThemeContext'
import {
  MONO_FONT,
  SANS_FONT,
  clamp,
  dampFactor,
  drawTrackedText,
  getCappedDpr,
  lerp,
} from './motion-math'
import { usePrefersReducedMotion } from './usePrefersReducedMotion'

export type DialTone = 'blue' | 'success' | 'warning' | 'danger'

export interface PrecisionDampedDialProps {
  /** Target metric value in [0, 100]. */
  percent: number
  /** Rendered diameter in CSS pixels (default 154). */
  size?: number
  /** Optical semantic palette aligned with DESIGN.md. */
  tone?: DialTone
  /** Short tracked uppercase micro-label below the readout (e.g. UTIL, LOAD, HIT RATE). */
  sublabel?: string
  /** Optional custom numeric formatter (default `${Math.round(v)}%`). */
  valueFormatter?: (value: number) => string
  /** Accessible label for screen readers. */
  ariaLabel?: string
}

interface TonePalette {
  arcStart: string
  arcMid: string
  arcEnd: string
  tipCore: string
  tipHalo: [number, number, number]
  tickHot: [number, number, number]
  tickLit: [number, number, number]
}

const DARK_TONES: Record<DialTone, TonePalette> = {
  blue: {
    arcStart: '#2563eb',
    arcMid: '#38bdf8',
    arcEnd: '#bae6fd',
    tipCore: '#f0f9ff',
    tipHalo: [56, 189, 248],
    tickHot: [186, 230, 253],
    tickLit: [56, 189, 248],
  },
  success: {
    arcStart: '#059669',
    arcMid: '#34d399',
    arcEnd: '#a7f3d0',
    tipCore: '#ecfdf5',
    tipHalo: [52, 211, 153],
    tickHot: [167, 243, 208],
    tickLit: [52, 211, 153],
  },
  warning: {
    arcStart: '#d97706',
    arcMid: '#fbbf24',
    arcEnd: '#fde68a',
    tipCore: '#fffbeb',
    tipHalo: [251, 191, 36],
    tickHot: [253, 230, 138],
    tickLit: [251, 191, 36],
  },
  danger: {
    arcStart: '#dc2626',
    arcMid: '#f87171',
    arcEnd: '#fecaca',
    tipCore: '#fef2f2',
    tipHalo: [248, 113, 113],
    tickHot: [254, 202, 202],
    tickLit: [248, 113, 113],
  },
}

const LIGHT_TONES: Record<DialTone, TonePalette> = {
  blue: {
    arcStart: '#1d4ed8',
    arcMid: '#2563eb',
    arcEnd: '#0ea5e9',
    tipCore: '#ffffff',
    tipHalo: [37, 99, 235],
    tickHot: [14, 165, 233],
    tickLit: [37, 99, 235],
  },
  success: {
    arcStart: '#047857',
    arcMid: '#059669',
    arcEnd: '#10b981',
    tipCore: '#ffffff',
    tipHalo: [5, 150, 105],
    tickHot: [16, 185, 129],
    tickLit: [4, 120, 87],
  },
  warning: {
    arcStart: '#b45309',
    arcMid: '#d97706',
    arcEnd: '#f59e0b',
    tipCore: '#ffffff',
    tipHalo: [217, 119, 6],
    tickHot: [245, 158, 11],
    tickLit: [180, 83, 9],
  },
  danger: {
    arcStart: '#b91c1c',
    arcMid: '#dc2626',
    arcEnd: '#ef4444',
    tipCore: '#ffffff',
    tipHalo: [220, 38, 38],
    tickHot: [239, 68, 68],
    tickLit: [185, 28, 28],
  },
}

const START_RAD = (135 * Math.PI) / 180
const SWEEP_RAD = (270 * Math.PI) / 180
const TICK_COUNT = 60

/**
 * 60-tick Swiss-chronograph precision damped optical dial (pure Canvas 2D, 0 deps).
 * Follows Dinggao motion-damped-dial craft: 270° track, major ticks every 5th step,
 * exponential rotational damping, and restrained leading-tip pinpoint specular bloom.
 */
export default function PrecisionDampedDial({
  percent,
  size = 154,
  tone = 'blue',
  sublabel = 'UTIL',
  valueFormatter,
  ariaLabel,
}: PrecisionDampedDialProps) {
  const { mode } = useThemeMode()
  const reducedMotion = usePrefersReducedMotion()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const clampedPct = clamp(Number.isFinite(percent) ? percent : 0, 0, 100)
  const initialUnit = clampedPct / 100
  const targetRef = useRef(initialUnit)
  const curValRef = useRef(reducedMotion ? initialUnit : 0)
  const hoverTargetRef = useRef(0)
  const hoverCurRef = useRef(0)
  const wakeRef = useRef<(() => void) | null>(null)
  const formatterRef = useRef(valueFormatter)

  useEffect(() => {
    formatterRef.current = valueFormatter
  }, [valueFormatter])

  useEffect(() => {
    targetRef.current = clampedPct / 100
    if (reducedMotion) {
      curValRef.current = targetRef.current
    }
    wakeRef.current?.()
  }, [clampedPct, reducedMotion])

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const ctx = canvas.getContext('2d')
    if (!ctx) return

    const isDark = mode === 'dark'
    const palette = isDark ? DARK_TONES[tone] : LIGHT_TONES[tone]
    let dpr = getCappedDpr()
    let rafId = 0
    let lastTs = 0
    let disposed = false

    const resize = () => {
      dpr = getCappedDpr()
      canvas.width = Math.max(1, Math.round(size * dpr))
      canvas.height = Math.max(1, Math.round(size * dpr))
    }

    const draw = (val: number, hoverAmt: number) => {
      ctx.save()
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      ctx.clearRect(0, 0, size, size)

      const sc = size / 260
      const cx = size * 0.5
      const cy = size * 0.5
      const dialR = 82 * sc
      const arcR = 90 * sc
      const rInner = 98 * sc
      const rOuterBase = 113 * sc
      const rOuterMajor = 122 * sc

      // 1. 60 hierarchical radial ticks across 270°
      ctx.lineCap = 'round'
      for (let i = 0; i <= TICK_COUNT; i++) {
        const frac = i / TICK_COUNT
        const angle = START_RAD + frac * SWEEP_RAD
        const isMajor = i % 5 === 0
        const cos = Math.cos(angle)
        const sin = Math.sin(angle)
        const rOut = isMajor ? rOuterMajor : rOuterBase

        const lit = clamp((val - frac) * 28 + 1, 0, 1) * (val > 0.002 ? 1 : 0)
        const hot = val > 0.002 ? clamp(1 - Math.abs(frac - val) * 7.5, 0, 1) : 0

        if (lit > 0.02) {
          const rCol = Math.round(lerp(palette.tickLit[0], palette.tickHot[0], hot))
          const gCol = Math.round(lerp(palette.tickLit[1], palette.tickHot[1], hot))
          const bCol = Math.round(lerp(palette.tickLit[2], palette.tickHot[2], hot))
          const alpha = (isMajor ? 0.92 : 0.62) * lit + hot * 0.28 + hoverAmt * 0.08 * lit
          ctx.strokeStyle = `rgba(${rCol}, ${gCol}, ${bCol}, ${clamp(alpha, 0, 1).toFixed(3)})`
          ctx.lineWidth = (isMajor ? 2.1 : 1.35) * sc
        } else {
          const baseAlpha = isDark ? (isMajor ? 0.28 : 0.14) : isMajor ? 0.24 : 0.12
          ctx.strokeStyle = isDark
            ? `rgba(148, 163, 184, ${baseAlpha})`
            : `rgba(15, 23, 42, ${baseAlpha})`
          ctx.lineWidth = (isMajor ? 1.7 : 1.1) * sc
        }

        ctx.beginPath()
        ctx.moveTo(cx + cos * rInner, cy + sin * rInner)
        ctx.lineTo(cx + cos * rOut, cy + sin * rOut)
        ctx.stroke()
      }

      // 2. Subtle recessed inactive arc track
      ctx.beginPath()
      ctx.arc(cx, cy, arcR, START_RAD, START_RAD + SWEEP_RAD)
      ctx.strokeStyle = isDark ? 'rgba(148, 163, 184, 0.11)' : 'rgba(15, 23, 42, 0.08)'
      ctx.lineWidth = 2.6 * sc
      ctx.stroke()

      // 3. Active specular progress arc
      const activeEnd = START_RAD + clamp(val, 0, 1) * SWEEP_RAD
      if (val > 0.003) {
        const arcGrad = ctx.createLinearGradient(
          cx - arcR,
          cy + arcR,
          cx + arcR,
          cy - arcR,
        )
        arcGrad.addColorStop(0, palette.arcStart)
        arcGrad.addColorStop(0.62, palette.arcMid)
        arcGrad.addColorStop(1, palette.arcEnd)

        ctx.save()
        ctx.beginPath()
        ctx.arc(cx, cy, arcR, START_RAD, activeEnd)
        ctx.strokeStyle = arcGrad
        ctx.lineWidth = 3.0 * sc
        ctx.shadowColor = `rgba(${palette.tipHalo[0]}, ${palette.tipHalo[1]}, ${palette.tipHalo[2]}, ${isDark ? 0.5 : 0.28})`
        ctx.shadowBlur = (9 + hoverAmt * 4) * sc
        ctx.stroke()
        ctx.restore()
      }

      // 4. Anodized metallic / porcelain center dial body
      const bodyGrad = ctx.createRadialGradient(
        cx - dialR * 0.28,
        cy - dialR * 0.34,
        dialR * 0.08,
        cx,
        cy,
        dialR,
      )
      if (isDark) {
        bodyGrad.addColorStop(0, '#181c2b')
        bodyGrad.addColorStop(0.62, '#0e111d')
        bodyGrad.addColorStop(1, '#080a12')
      } else {
        bodyGrad.addColorStop(0, '#ffffff')
        bodyGrad.addColorStop(0.7, '#f5f7ff')
        bodyGrad.addColorStop(1, '#e8eef9')
      }
      ctx.beginPath()
      ctx.arc(cx, cy, dialR, 0, Math.PI * 2)
      ctx.fillStyle = bodyGrad
      ctx.fill()

      // 1px directional bevel rim
      const bevelGrad = ctx.createLinearGradient(
        cx - dialR,
        cy - dialR,
        cx + dialR,
        cy + dialR,
      )
      if (isDark) {
        bevelGrad.addColorStop(0, `rgba(255, 255, 255, ${(0.18 + hoverAmt * 0.08).toFixed(3)})`)
        bevelGrad.addColorStop(0.5, 'rgba(148, 163, 184, 0.07)')
        bevelGrad.addColorStop(1, 'rgba(56, 189, 248, 0.14)')
      } else {
        bevelGrad.addColorStop(0, 'rgba(255, 255, 255, 0.95)')
        bevelGrad.addColorStop(0.55, 'rgba(15, 23, 42, 0.08)')
        bevelGrad.addColorStop(1, 'rgba(37, 99, 235, 0.16)')
      }
      ctx.lineWidth = Math.max(1, 1.2 * sc)
      ctx.strokeStyle = bevelGrad
      ctx.stroke()

      // 5. Restrained pinpoint specular bloom at the active tip (and inner dial dot)
      if (val > 0.003) {
        const tipCos = Math.cos(activeEnd)
        const tipSin = Math.sin(activeEnd)
        const dotR = dialR - 11.5 * sc
        const dotX = cx + tipCos * dotR
        const dotY = cy + tipSin * dotR

        const bloomR = (16 + hoverAmt * 5) * sc
        const bloom = ctx.createRadialGradient(dotX, dotY, 0, dotX, dotY, bloomR)
        bloom.addColorStop(
          0,
          `rgba(${palette.tipHalo[0]}, ${palette.tipHalo[1]}, ${palette.tipHalo[2]}, ${isDark ? 0.65 : 0.38})`,
        )
        bloom.addColorStop(
          0.45,
          `rgba(${palette.tipHalo[0]}, ${palette.tipHalo[1]}, ${palette.tipHalo[2]}, ${isDark ? 0.18 : 0.1})`,
        )
        bloom.addColorStop(1, 'rgba(0, 0, 0, 0)')
        ctx.beginPath()
        ctx.arc(dotX, dotY, bloomR, 0, Math.PI * 2)
        ctx.fillStyle = bloom
        ctx.fill()

        ctx.beginPath()
        ctx.arc(dotX, dotY, 3.2 * sc, 0, Math.PI * 2)
        ctx.fillStyle = palette.tipCore
        ctx.fill()
      }

      // 6. Centered tabular numeric readout + tracked uppercase micro-label
      const displayPct = val * 100
      const formatted = formatterRef.current
        ? formatterRef.current(displayPct)
        : `${Math.round(displayPct)}%`
      const fontSize = Math.round(clamp(30 * sc, 15, 32))
      ctx.font = `600 ${fontSize}px ${MONO_FONT}`
      ctx.textAlign = 'center'
      ctx.textBaseline = 'middle'
      ctx.fillStyle = isDark ? 'rgba(241, 245, 249, 0.96)' : '#0f172a'
      ctx.fillText(formatted, cx, cy - (sublabel ? 5.5 * sc : 0))

      if (sublabel) {
        const labelSize = Math.max(8, Math.round(10.5 * sc))
        ctx.font = `600 ${labelSize}px ${SANS_FONT}`
        ctx.fillStyle = isDark ? 'rgba(148, 163, 184, 0.64)' : 'rgba(71, 85, 105, 0.72)'
        drawTrackedText(ctx, sublabel.toUpperCase(), cx, cy + 20 * sc, 2.2 * sc)
      }

      ctx.restore()
    }

    const tick = (ts: number) => {
      if (disposed) return
      rafId = 0
      const dt = lastTs ? (ts - lastTs) / 1000 : 1 / 60
      lastTs = ts

      if (reducedMotion) {
        curValRef.current = targetRef.current
        hoverCurRef.current = hoverTargetRef.current
        draw(curValRef.current, hoverCurRef.current)
        return
      }

      curValRef.current = lerp(curValRef.current, targetRef.current, dampFactor(9.5, dt))
      hoverCurRef.current = lerp(hoverCurRef.current, hoverTargetRef.current, dampFactor(8.0, dt))

      const valSettled = Math.abs(curValRef.current - targetRef.current) < 0.0004
      const hoverSettled = Math.abs(hoverCurRef.current - hoverTargetRef.current) < 0.002
      if (valSettled) curValRef.current = targetRef.current
      if (hoverSettled) hoverCurRef.current = hoverTargetRef.current

      draw(curValRef.current, hoverCurRef.current)

      if (!valSettled || !hoverSettled) {
        rafId = requestAnimationFrame(tick)
      } else {
        lastTs = 0
      }
    }

    const wake = () => {
      if (disposed) return
      if (reducedMotion) {
        draw(targetRef.current, hoverTargetRef.current)
        return
      }
      if (!rafId) {
        lastTs = 0
        rafId = requestAnimationFrame(tick)
      }
    }

    wakeRef.current = wake
    resize()
    wake()

    let fontsActive = true
    document.fonts?.ready.then(() => {
      if (fontsActive && !disposed) wake()
    })

    return () => {
      disposed = true
      fontsActive = false
      wakeRef.current = null
      if (rafId) cancelAnimationFrame(rafId)
    }
  }, [mode, reducedMotion, size, sublabel, tone])

  return (
    <div
      className="dinggao-dial-wrap"
      style={{ width: size, height: size }}
      role="meter"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(clampedPct * 10) / 10}
      aria-label={ariaLabel}
      onPointerEnter={() => {
        hoverTargetRef.current = 1
        wakeRef.current?.()
      }}
      onPointerLeave={() => {
        hoverTargetRef.current = 0
        wakeRef.current?.()
      }}
    >
      <canvas ref={canvasRef} className="dinggao-dial-canvas" aria-hidden="true" />
    </div>
  )
}
