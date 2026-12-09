import { useEffect, useRef } from 'react'
import { useThemeMode } from '@/theme/ThemeContext'
import { TWO_PI, getCappedDpr } from './motion-math'
import { usePrefersReducedMotion } from './usePrefersReducedMotion'

export interface AiThinkingPillProps {
  label: string
}

const EQ_BARS = 7
const EQ_W = 34
const EQ_H = 16

/**
 * Optical AI Thinking Pill inspired by Dinggao Dynamic Island + AI Thinking Shimmer Pill.
 * Pairs a breathing cold-sky core dot with a crisp Canvas 2D 7-band symmetrical harmonic EQ
 * (integer harmonics for seamless closed-loop motion) and hairline specular rim.
 */
export default function AiThinkingPill({ label }: AiThinkingPillProps) {
  const { mode } = useThemeMode()
  const reducedMotion = usePrefersReducedMotion()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const ctx = canvas.getContext('2d')
    if (!ctx) return

    const isDark = mode === 'dark'
    const dpr = getCappedDpr()
    canvas.width = Math.round(EQ_W * dpr)
    canvas.height = Math.round(EQ_H * dpr)

    let rafId = 0
    let disposed = false
    const startTs = performance.now()

    const draw = (phase: number) => {
      ctx.save()
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      ctx.clearRect(0, 0, EQ_W, EQ_H)

      const barW = 2.4
      const gap = 2.6
      const totalW = EQ_BARS * barW + (EQ_BARS - 1) * gap
      const startX = (EQ_W - totalW) * 0.5
      const cy = EQ_H * 0.5

      for (let i = 0; i < EQ_BARS; i++) {
        // Symmetrical envelope (center tallest) with integer harmonics 4 & 6 for seamless loop
        const env = 1 - Math.abs(i - 3) * 0.19
        const wave = reducedMotion
          ? 0.52
          : 0.5 +
            0.34 * Math.sin(phase * TWO_PI * 4.0 + i * 0.85) +
            0.16 * Math.cos(phase * TWO_PI * 6.0 - i * 1.15)
        const h = Math.max(3, (3 + 10.5 * wave) * env)
        const x = startX + i * (barW + gap)
        const y = cy - h * 0.5

        const grad = ctx.createLinearGradient(x, y, x, y + h)
        if (isDark) {
          grad.addColorStop(0, '#bae6fd')
          grad.addColorStop(0.55, '#38bdf8')
          grad.addColorStop(1, '#2563eb')
        } else {
          grad.addColorStop(0, '#0ea5e9')
          grad.addColorStop(1, '#2563eb')
        }
        ctx.fillStyle = grad
        ctx.beginPath()
        ctx.roundRect(x, y, barW, h, barW * 0.5)
        ctx.fill()
      }

      ctx.restore()
    }

    let visible = true
    const canRun = () => !disposed && !reducedMotion && visible && !document.hidden

    const stopLoop = () => {
      if (rafId) {
        cancelAnimationFrame(rafId)
        rafId = 0
      }
    }

    const schedule = () => {
      if (canRun() && !rafId) {
        rafId = requestAnimationFrame(tick)
      }
    }

    const tick = (ts: number) => {
      rafId = 0
      if (disposed) return
      const phase = ((ts - startTs) / 5000) % 1
      draw(phase)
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

    draw(0)
    schedule()

    return () => {
      disposed = true
      stopLoop()
      io?.disconnect()
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [mode, reducedMotion])

  return (
    <span className="dinggao-thinking-pill" role="status" aria-live="polite">
      <span className="dinggao-thinking-dot" aria-hidden="true" />
      <canvas
        ref={canvasRef}
        className="dinggao-thinking-eq"
        style={{ width: EQ_W, height: EQ_H }}
        aria-hidden="true"
      />
      <span className="dinggao-thinking-label">{label}</span>
    </span>
  )
}
