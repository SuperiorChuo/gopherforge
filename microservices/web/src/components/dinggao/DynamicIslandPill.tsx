import { useEffect, useRef } from 'react'
import { useThemeMode } from '@/theme/ThemeContext'
import {
  SANS_FONT,
  TWO_PI,
  clamp,
  dampFactor,
  drawTrackedText,
  getCappedDpr,
  lerp,
} from './motion-math'
import { usePrefersReducedMotion } from './usePrefersReducedMotion'

export type DynamicIslandTone = 'live' | 'warning' | 'error' | 'loading'

export interface DynamicIslandPillProps {
  tone?: DynamicIslandTone
  /** Detaches the satellite orb with liquid necking when true. */
  active?: boolean
  /** Click handler (e.g. trigger manual telemetry refresh). */
  onClick?: () => void
  ariaLabel?: string
  title?: string
  className?: string
}

const TONE_META: Record<
  DynamicIslandTone,
  { badge: string; dot: string; eqTop: string; eqBot: string; accentCss: string }
> = {
  live: {
    badge: 'LIVE',
    dot: '#34d399',
    eqTop: '#a7f3d0',
    eqBot: '#10b981',
    accentCss: 'rgba(52, 211, 153, 0.42)',
  },
  warning: {
    badge: 'WARN',
    dot: '#fbbf24',
    eqTop: '#fde68a',
    eqBot: '#d97706',
    accentCss: 'rgba(251, 191, 36, 0.45)',
  },
  error: {
    badge: 'ERR',
    dot: '#f87171',
    eqTop: '#fecaca',
    eqBot: '#dc2626',
    accentCss: 'rgba(248, 113, 113, 0.45)',
  },
  loading: {
    badge: 'SYNC',
    dot: '#38bdf8',
    eqTop: '#bae6fd',
    eqBot: '#2563eb',
    accentCss: 'rgba(56, 189, 248, 0.48)',
  },
}

const COMP_W = 166
const COMP_H = 38

/**
 * Single-Canvas Optical Dynamic Island Status Pill (pure Canvas 2D, 0 WebGL shader compile stall).
 * Renders obsidian/porcelain capsule with opposing Fresnel rim specular, liquid necking bridge
 * when satellite orb detaches, breathing status dot, tracked LIVE/SYNC badge, and 7-band EQ.
 * Runs at 60fps during split/hover transitions and relaxes to 24fps at idle; pauses offscreen/hidden.
 */
export default function DynamicIslandPill({
  tone = 'live',
  active = false,
  onClick,
  ariaLabel,
  title,
  className,
}: DynamicIslandPillProps) {
  const { mode } = useThemeMode()
  const reducedMotion = usePrefersReducedMotion()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)

  const toneRef = useRef<DynamicIslandTone>(tone)
  const activeRef = useRef(active)
  const hoverRef = useRef(false)

  useEffect(() => {
    toneRef.current = tone
    activeRef.current = active
  }, [active, tone])

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const ctx = canvas.getContext('2d')
    if (!ctx) return

    const isDark = mode === 'dark'
    const dpr = Math.min(getCappedDpr(), 1.5)
    const pxW = Math.round(COMP_W * dpr)
    const pxH = Math.round(COMP_H * dpr)
    canvas.width = pxW
    canvas.height = pxH

    let rafId = 0
    let disposed = false
    let visible = true
    let lastTs = 0
    let lastDrawTs = 0
    let phase = 0
    let split = activeRef.current ? 1 : 0

    const drawFrame = (loopPhase: number, curSplit: number) => {
      const meta = TONE_META[toneRef.current]
      const cy = COMP_H * 0.5
      const mainHalfW = 54
      const mainHalfH = 14
      const mainCx = lerp(COMP_W * 0.5, 62, curSplit)
      const satR = 12.2
      const satCx = lerp(mainCx + mainHalfW - satR * 1.15, COMP_W - 19, curSplit)

      ctx.save()
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      ctx.clearRect(0, 0, COMP_W, COMP_H)

      // 1. Capsule body + liquid metaball necking bridge + satellite orb
      const bodyGrad = ctx.createLinearGradient(0, cy - mainHalfH, 0, cy + mainHalfH)
      if (isDark) {
        bodyGrad.addColorStop(0, '#161b2a')
        bodyGrad.addColorStop(1, '#090c14')
      } else {
        bodyGrad.addColorStop(0, '#ffffff')
        bodyGrad.addColorStop(1, '#eef4ff')
      }

      ctx.save()
      ctx.shadowColor = isDark ? 'rgba(2, 6, 23, 0.42)' : 'rgba(37, 99, 235, 0.14)'
      ctx.shadowBlur = 8
      ctx.shadowOffsetY = 2
      ctx.fillStyle = bodyGrad

      // Main pill
      ctx.beginPath()
      ctx.roundRect(mainCx - mainHalfW, cy - mainHalfH, mainHalfW * 2, mainHalfH * 2, mainHalfH)
      ctx.fill()

      // Liquid necking bridge while detaching/merging
      const neckStrength = Math.sin(clamp(curSplit, 0, 1) * Math.PI)
      if (curSplit > 0.06 && neckStrength > 0.08) {
        const rightEdge = mainCx + mainHalfW - 6
        const leftSat = satCx - satR + 4
        const midX = (rightEdge + leftSat) * 0.5
        const neckHalfH = Math.max(2.5, (mainHalfH - 4) * neckStrength * 0.85)
        ctx.beginPath()
        ctx.moveTo(rightEdge, cy - mainHalfH + 2)
        ctx.quadraticCurveTo(midX, cy - neckHalfH, leftSat, cy - satR + 2)
        ctx.lineTo(leftSat, cy + satR - 2)
        ctx.quadraticCurveTo(midX, cy + neckHalfH, rightEdge, cy + mainHalfH - 2)
        ctx.closePath()
        ctx.fill()
      }

      // Satellite orb
      if (curSplit > 0.12) {
        ctx.beginPath()
        ctx.arc(satCx, cy, satR, 0, TWO_PI)
        ctx.fill()
      }
      ctx.restore()

      // Hairline Fresnel specular rim (top key + tone-matched lower bounce)
      const rimGrad = ctx.createLinearGradient(0, cy - mainHalfH, 0, cy + mainHalfH)
      rimGrad.addColorStop(0, isDark ? 'rgba(224, 242, 254, 0.36)' : 'rgba(37, 99, 235, 0.24)')
      rimGrad.addColorStop(0.55, isDark ? 'rgba(148, 163, 184, 0.14)' : 'rgba(15, 23, 42, 0.08)')
      rimGrad.addColorStop(1, meta.accentCss)
      ctx.strokeStyle = rimGrad
      ctx.lineWidth = 1
      ctx.beginPath()
      ctx.roundRect(mainCx - mainHalfW + 0.5, cy - mainHalfH + 0.5, mainHalfW * 2 - 1, mainHalfH * 2 - 1, mainHalfH - 0.5)
      ctx.stroke()
      if (curSplit > 0.12) {
        ctx.beginPath()
        ctx.arc(satCx, cy, satR - 0.5, 0, TWO_PI)
        ctx.stroke()
      }

      // 2. Breathing status dot
      const dotX = mainCx - mainHalfW + 15
      const pulse = reducedMotion ? 1 : 0.65 + 0.35 * Math.sin(loopPhase * TWO_PI * 3.0)
      ctx.fillStyle = meta.dot
      ctx.globalAlpha = pulse * 0.28
      ctx.beginPath()
      ctx.arc(dotX, cy, 5.5, 0, TWO_PI)
      ctx.fill()
      ctx.globalAlpha = 1
      ctx.beginPath()
      ctx.arc(dotX, cy, 2.7, 0, TWO_PI)
      ctx.fill()

      // 3. Tracked micro badge (LIVE / SYNC / WARN / ERR)
      ctx.font = `600 10px ${SANS_FONT}`
      ctx.textBaseline = 'middle'
      ctx.fillStyle = isDark ? 'rgba(241, 245, 249, 0.92)' : '#0f172a'
      drawTrackedText(ctx, meta.badge, mainCx - 12, cy + 0.4, 1.2)

      // 4. 7-band symmetrical harmonic EQ
      const bars = 7
      const barW = 2.0
      const gap = 2.2
      const eqStartX = mainCx + 15
      for (let i = 0; i < bars; i++) {
        const env = 1 - Math.abs(i - 3) * 0.19
        const amp =
          toneRef.current === 'error'
            ? 0.22
            : reducedMotion
              ? 0.5
              : 0.46 +
                0.34 * Math.sin(loopPhase * TWO_PI * 4.0 + i * 0.85) +
                0.18 * Math.cos(loopPhase * TWO_PI * 6.0 - i * 1.1)
        const bh = Math.max(2.6, (2.6 + 10.2 * amp) * env)
        const bx = eqStartX + i * (barW + gap)
        const by = cy - bh * 0.5
        const grad = ctx.createLinearGradient(bx, by, bx, by + bh)
        grad.addColorStop(0, meta.eqTop)
        grad.addColorStop(1, meta.eqBot)
        ctx.fillStyle = grad
        ctx.beginPath()
        ctx.roundRect(bx, by, barW, bh, barW * 0.5)
        ctx.fill()
      }

      // 5. Satellite orb rotating sync arc when detached
      if (curSplit > 0.35) {
        const satAlpha = clamp((curSplit - 0.35) / 0.5, 0, 1)
        ctx.save()
        ctx.globalAlpha = satAlpha
        ctx.translate(satCx, cy)
        const rot = activeRef.current && !reducedMotion ? loopPhase * TWO_PI * 5.0 : 0.4
        ctx.rotate(rot)
        ctx.strokeStyle = isDark ? '#bae6fd' : '#2563eb'
        ctx.lineWidth = 1.6
        ctx.lineCap = 'round'
        ctx.beginPath()
        ctx.arc(0, 0, 4.8, 0, Math.PI * 1.35)
        ctx.stroke()
        ctx.restore()
      }

      ctx.restore()
    }

    const canRun = () => !disposed && !reducedMotion && visible && !document.hidden

    const schedule = () => {
      if (canRun() && !rafId) {
        rafId = requestAnimationFrame(tick)
      }
    }

    const stopLoop = () => {
      if (rafId) {
        cancelAnimationFrame(rafId)
        rafId = 0
      }
      lastTs = 0
    }

    const tick = (ts: number) => {
      rafId = 0
      if (disposed) return

      const wantSplit = activeRef.current || hoverRef.current ? 1 : 0
      const transitioning = Math.abs(split - wantSplit) > 0.005 || activeRef.current || hoverRef.current
      const minInterval = transitioning ? 0 : 40 // 空载 24fps，悬停/同步态满 60fps
      if (lastDrawTs && ts - lastDrawTs < minInterval) {
        schedule()
        return
      }

      const dt = lastTs ? Math.min((ts - lastTs) / 1000, 0.05) : 1 / 60
      lastTs = ts
      lastDrawTs = ts

      if (reducedMotion) {
        split = wantSplit
        drawFrame(0, split)
        return
      }

      phase = (phase + dt / 5.5) % 1
      split = lerp(split, wantSplit, dampFactor(10.0, dt))
      drawFrame(phase, split)
      schedule()
    }

    const onVisibility = () => {
      if (document.hidden) stopLoop()
      else schedule()
    }
    const io =
      typeof IntersectionObserver !== 'undefined'
        ? new IntersectionObserver((entries) => {
            visible = entries[0]?.isIntersecting ?? true
            if (visible) schedule()
            else stopLoop()
          })
        : null
    io?.observe(canvas)
    document.addEventListener('visibilitychange', onVisibility)

    drawFrame(0, activeRef.current ? 1 : 0)
    if (!reducedMotion) schedule()

    return () => {
      disposed = true
      stopLoop()
      io?.disconnect()
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [mode, reducedMotion])

  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={ariaLabel}
      title={title}
      className={['dinggao-island-btn', className].filter(Boolean).join(' ')}
      style={{ width: COMP_W, height: COMP_H }}
      onPointerEnter={() => {
        hoverRef.current = true
      }}
      onPointerLeave={() => {
        hoverRef.current = false
      }}
    >
      <canvas ref={canvasRef} className="dinggao-island-layer" aria-hidden="true" data-glass-skip="" />
    </button>
  )
}
