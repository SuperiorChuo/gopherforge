import { useEffect, useRef } from 'react'
import { useThemeMode } from '@/theme/ThemeContext'
import {
  angleToPerimeterU,
  dampFactor,
  getCappedDpr,
  lerp,
  sampleRoundedRectPerimeter,
  shortestUnitDelta,
  wrapUnit,
} from './motion-math'
import { usePrefersReducedMotion } from './usePrefersReducedMotion'

export interface SpecularBeamFrameProps {
  /** Corner radius in CSS pixels matching the host container. */
  radius?: number
  /** Enable subtle 110px cursor-wake micro-dot matrix on the top band (e.g. ⌘K header). */
  dotMatrix?: boolean
  /** Height of the dot-matrix band in px (default 58). */
  dotBandHeight?: number
  /** Orbit speed multiplier (default 1.0 = ~6s per orbit). */
  speed?: number
  /** Pause animation when hidden (e.g. closed modal). */
  active?: boolean
}

const TRAIL_LEN = 0.22

function readInnerRadius(host: HTMLElement, fallback: number, inset: number): number {
  const cs = window.getComputedStyle(host)
  const rawRad = parseFloat(cs.borderTopLeftRadius)
  const rawBorder = parseFloat(cs.borderLeftWidth) || 0
  const base = Number.isFinite(rawRad) && rawRad > 0 ? rawRad : fallback
  return Math.max(0, base - rawBorder - inset)
}

/**
 * 1px Optical Specular-Beam Perimeter + localized 110px dot-matrix wake (pure Canvas 2D).
 * Implements Dinggao motion-specular-command: illuminates only ~15% of perimeter at a time,
 * avoiding heavy purple-pink full-border neon slop.
 */
export default function SpecularBeamFrame({
  radius = 16,
  dotMatrix = false,
  dotBandHeight = 58,
  speed = 1.0,
  active = true,
}: SpecularBeamFrameProps) {
  const { mode } = useThemeMode()
  const reducedMotion = usePrefersReducedMotion()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas || !active) return
    const host = canvas.parentElement
    if (!host) return
    const ctx = canvas.getContext('2d')
    if (!ctx) return

    const isDark = mode === 'dark'
    let w = host.clientWidth
    let h = host.clientHeight
    let innerRad = radius
    let dpr = getCappedDpr()
    let rafId = 0
    let disposed = false
    let lastTs = 0
    let phase = 0
    let beamU = 0.08
    let hoverTarget = 0
    let hoverAmt = 0
    let pointerX = w * 0.5
    let pointerY = h * 0.5

    const syncSize = () => {
      w = host.clientWidth
      h = host.clientHeight
      innerRad = readInnerRadius(host, radius, 1.0)
      dpr = getCappedDpr()
      canvas.width = Math.max(1, Math.round(w * dpr))
      canvas.height = Math.max(1, Math.round(h * dpr))
    }

    const drawFrame = (uHead: number, hover: number) => {
      if (w < 4 || h < 4) return
      ctx.save()
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      ctx.clearRect(0, 0, w, h)

      // 1. Optional localized 110px proximity dot-matrix wake in the top command header band
      if (dotMatrix) {
        const bandH = Math.min(h, dotBandHeight)
        const step = 20
        const wakeRadius = 110
        for (let y = 10; y < bandH - 4; y += step) {
          for (let x = 14; x < w - 10; x += step) {
            const nx = (x - w * 0.5) / Math.max(1, w * 0.5)
            const ny = (y - bandH * 0.5) / Math.max(1, bandH * 0.65)
            const dn = Math.hypot(nx, ny)
            const baseAlpha = Math.max(0, 1 - dn * dn) * (isDark ? 0.09 : 0.065)

            const dm = Math.hypot(x - pointerX, y - pointerY) / wakeRadius
            const lift = hover > 0.01 ? Math.exp(-dm * dm * 1.8) * (isDark ? 0.36 : 0.28) * hover : 0
            const alpha = baseAlpha + lift
            if (alpha <= 0.008) continue

            ctx.fillStyle =
              lift > 0.04
                ? isDark
                  ? `rgba(125, 211, 252, ${alpha.toFixed(3)})`
                  : `rgba(37, 99, 235, ${alpha.toFixed(3)})`
                : isDark
                  ? `rgba(148, 163, 184, ${alpha.toFixed(3)})`
                  : `rgba(15, 23, 42, ${alpha.toFixed(3)})`
            ctx.beginPath()
            ctx.arc(x, y, lift > 0.06 ? 1.2 : 0.95, 0, Math.PI * 2)
            ctx.fill()
          }
        }
      }

      // 2. 1px Hairline Specular Beam sweeping ~15% of the rounded-rect perimeter
      const inset = 1.0
      const rw = Math.max(2, w - inset * 2)
      const rh = Math.max(2, h - inset * 2)
      const rad = Math.min(innerRad, rw * 0.5, rh * 0.5)
      // Dense adaptive segmentation keeps every chord <= ~5px so large rounded corners never polygon-clip
      const steps = Math.max(48, Math.min(128, Math.round((w + h) * 0.085)))

      ctx.lineCap = 'round'
      ctx.lineJoin = 'round'
      for (let i = 0; i < steps; i++) {
        const f0 = i / steps
        const f1 = (i + 1) / steps
        const p0 = sampleRoundedRectPerimeter(inset, inset, rw, rh, rad, uHead - f0 * TRAIL_LEN)
        const p1 = sampleRoundedRectPerimeter(inset, inset, rw, rh, rad, uHead - f1 * TRAIL_LEN)

        const intensity = Math.pow(1 - f0, 1.85)
        const whiteMix = intensity * intensity
        const rCol = Math.round(lerp(isDark ? 56 : 37, 255, whiteMix))
        const gCol = Math.round(lerp(isDark ? 189 : 99, 255, whiteMix))
        const bCol = Math.round(lerp(isDark ? 248 : 235, 255, whiteMix))
        const alpha = intensity * (isDark ? 0.88 : 0.68) * (0.78 + hover * 0.22)

        ctx.strokeStyle = `rgba(${rCol}, ${gCol}, ${bCol}, ${alpha.toFixed(3)})`
        ctx.lineWidth = 1.0 + intensity * 0.7
        ctx.beginPath()
        ctx.moveTo(p0.x, p0.y)
        ctx.lineTo(p1.x, p1.y)
        ctx.stroke()
      }

      // Subtle pinpoint bloom at the beam's leading head
      const head = sampleRoundedRectPerimeter(inset, inset, rw, rh, rad, uHead)
      const bloomR = isDark ? 42 : 34
      const bloom = ctx.createRadialGradient(head.x, head.y, 0, head.x, head.y, bloomR)
      if (isDark) {
        bloom.addColorStop(0, 'rgba(186, 230, 253, 0.32)')
        bloom.addColorStop(0.45, 'rgba(56, 189, 248, 0.1)')
        bloom.addColorStop(1, 'rgba(56, 189, 248, 0)')
      } else {
        bloom.addColorStop(0, 'rgba(37, 99, 235, 0.2)')
        bloom.addColorStop(0.5, 'rgba(14, 165, 233, 0.06)')
        bloom.addColorStop(1, 'rgba(14, 165, 233, 0)')
      }
      ctx.fillStyle = bloom
      ctx.beginPath()
      ctx.arc(head.x, head.y, bloomR, 0, Math.PI * 2)
      ctx.fill()

      ctx.restore()
    }

    let inViewport = true
    const schedule = () => {
      if (disposed || reducedMotion || rafId || document.hidden || !inViewport) return
      lastTs = 0
      rafId = requestAnimationFrame(tick)
    }

    const tick = (ts: number) => {
      rafId = 0
      if (disposed || document.hidden || !inViewport) return
      const dt = lastTs ? Math.min((ts - lastTs) / 1000, 0.05) : 1 / 60
      lastTs = ts

      if (reducedMotion) {
        drawFrame(0.14, 0)
        return
      }

      phase = wrapUnit(phase + (dt * speed) / 6.5)
      hoverAmt = lerp(hoverAmt, hoverTarget, dampFactor(7.5, dt))

      if (hoverAmt > 0.02) {
        const angle = Math.atan2(pointerY - h * 0.5, pointerX - w * 0.5)
        const ptrU = angleToPerimeterU(angle, w, h, radius)
        const targetU = wrapUnit(phase + shortestUnitDelta(phase, ptrU) * hoverAmt)
        beamU = wrapUnit(beamU + shortestUnitDelta(beamU, targetU) * dampFactor(8.5, dt))
      } else {
        beamU = wrapUnit(beamU + shortestUnitDelta(beamU, phase) * dampFactor(9.5, dt))
      }

      drawFrame(beamU, hoverAmt)
      rafId = requestAnimationFrame(tick)
    }

    const onVisibilityChange = () => {
      if (document.hidden) {
        if (rafId) {
          cancelAnimationFrame(rafId)
          rafId = 0
        }
      } else {
        schedule()
      }
    }

    const onPointerMove = (e: PointerEvent) => {
      const rect = host.getBoundingClientRect()
      pointerX = e.clientX - rect.left
      pointerY = e.clientY - rect.top
      hoverTarget = 1
    }
    const onPointerLeave = () => {
      hoverTarget = 0
    }

    const ro = new ResizeObserver(() => {
      syncSize()
      if (reducedMotion) drawFrame(0.14, 0)
    })
    ro.observe(host)
    const io = typeof IntersectionObserver !== 'undefined'
      ? new IntersectionObserver((entries) => {
          inViewport = entries.some((entry) => entry.isIntersecting)
          if (!inViewport && rafId) {
            cancelAnimationFrame(rafId)
            rafId = 0
          } else if (inViewport) {
            schedule()
          }
        })
      : null
    io?.observe(host)
    document.addEventListener('visibilitychange', onVisibilityChange)
    host.addEventListener('pointermove', onPointerMove, { passive: true })
    host.addEventListener('pointerleave', onPointerLeave, { passive: true })

    syncSize()
    if (reducedMotion) {
      drawFrame(0.14, 0)
    } else {
      schedule()
    }

    return () => {
      disposed = true
      if (rafId) cancelAnimationFrame(rafId)
      ro.disconnect()
      io?.disconnect()
      document.removeEventListener('visibilitychange', onVisibilityChange)
      host.removeEventListener('pointermove', onPointerMove)
      host.removeEventListener('pointerleave', onPointerLeave)
    }
  }, [active, dotBandHeight, dotMatrix, mode, radius, reducedMotion, speed])

  return <canvas ref={canvasRef} className="dinggao-specular-canvas" aria-hidden="true" data-glass-skip="" />
}
