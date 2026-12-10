import { useEffect, useRef } from 'react'
import { useThemeMode } from '@/theme/ThemeContext'
import { TWO_PI, clamp, dampFactor, getCappedDpr, lerp } from './motion-math'
import { usePrefersReducedMotion } from './usePrefersReducedMotion'

export interface HarmonicWaveFieldProps {
  className?: string
  /** Subtle backdrop over a colored/dark hero banner vs standalone dark stage. */
  variant?: 'hero' | 'stage'
  /** Overall opacity multiplier (default 0.72). */
  opacity?: number
}

const COLS = 26
const ROWS = 14
const TOTAL = COLS * ROWS

/**
 * Zero-Three.js 3D Harmonic Micro-Dot Wave Field (pure Canvas 2D + Float32Array).
 * Follows Dinggao motion-harmonic-wave craft: pre-allocated lattice buffers (zero per-frame GC),
 * back-to-front painter's order, concentric harmonic wave + Gaussian cursor magnetic lift,
 * perspective projection, and pow(depthNorm, 1.45) depth fog.
 */
export default function HarmonicWaveField({
  className,
  variant = 'hero',
  opacity = 0.72,
}: HarmonicWaveFieldProps) {
  const { mode } = useThemeMode()
  const reducedMotion = usePrefersReducedMotion()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const host = canvas.parentElement
    if (!host) return
    const ctx = canvas.getContext('2d')
    if (!ctx) return

    const isDark = mode === 'dark'
    let w = host.clientWidth
    let h = host.clientHeight
    let dpr = Math.min(getCappedDpr(), 1.5)
    let hostRect = host.getBoundingClientRect()
    let rafId = 0
    let disposed = false
    let lastTs = 0
    let lastDrawTs = 0
    let phase = 0
    let hoverTarget = 0
    let hoverAmt = 0
    let ptrNormX = 0.65
    let ptrNormY = 0.5
    let curPtrX = 0.65
    let curPtrY = 0.5

    // Pre-allocated zero-GC normalized lattice coordinates
    const baseU = new Float32Array(TOTAL)
    const baseV = new Float32Array(TOTAL)
    const baseDist = new Float32Array(TOTAL)
    for (let r = 0; r < ROWS; r++) {
      const v = ROWS > 1 ? (r / (ROWS - 1)) * 2 - 1 : 0
      for (let c = 0; c < COLS; c++) {
        const idx = r * COLS + c
        const u = COLS > 1 ? (c / (COLS - 1)) * 2 - 1 : 0
        baseU[idx] = u
        baseV[idx] = v
        baseDist[idx] = Math.hypot(u * 1.15, v * 0.95)
      }
    }

    const syncSize = () => {
      w = host.clientWidth
      h = host.clientHeight
      dpr = Math.min(getCappedDpr(), 1.5)
      hostRect = host.getBoundingClientRect()
      canvas.width = Math.max(1, Math.round(w * dpr))
      canvas.height = Math.max(1, Math.round(h * dpr))
    }

    const draw = (loopPhase: number, hover: number) => {
      if (w < 8 || h < 8) return
      ctx.save()
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      ctx.clearRect(0, 0, w, h)

      const aLoop = loopPhase * TWO_PI
      const fov = Math.min(w * 0.72, 540)
      const camZ = 4.1
      const pitch = 0.62
      const cosP = Math.cos(pitch)
      const sinP = Math.sin(pitch)
      const yaw = (curPtrX - 0.5) * 0.14 * hover
      const cosY = Math.cos(yaw)
      const sinY = Math.sin(yaw)

      const spreadX = 2.75
      const spreadZ = 1.95
      const originX = w * (variant === 'hero' ? 0.56 : 0.5)
      const originY = h * (variant === 'hero' ? 0.62 : 0.54)

      // Map normalized pointer into lattice space
      const ptrU = (curPtrX - 0.5) * 2.1
      const ptrV = (curPtrY - 0.5) * 2.0

      // Strictly back-to-front painter's order (r = 0 far -> ROWS-1 near)
      for (let r = 0; r < ROWS; r++) {
        const depthNorm = ROWS > 1 ? r / (ROWS - 1) : 1
        const fog = Math.pow(0.18 + 0.82 * depthNorm, 1.45)

        for (let c = 0; c < COLS; c++) {
          const idx = r * COLS + c
          const u = baseU[idx]
          const v = baseV[idx]
          const dist = baseDist[idx]

          // Concentric harmonic displacement + subtle secondary wave
          const wave =
            Math.sin(dist * 4.4 - aLoop * 2.0) * 0.12 +
            Math.cos(u * 2.8 + v * 2.1 + aLoop) * 0.055

          // Gaussian pointer magnetic lift
          const md = Math.hypot(u - ptrU, v - ptrV)
          const lift = hover > 0.01 ? Math.exp(-md * md * 2.1) * 0.28 * hover : 0

          const x0 = u * spreadX
          const y0 = wave + lift
          const z0 = v * spreadZ

          // Yaw then pitch rotation
          const x1 = x0 * cosY - z0 * sinY
          const z1 = x0 * sinY + z0 * cosY
          const y2 = y0 * cosP - z1 * sinP
          const z2 = y0 * sinP + z1 * cosP

          const zDepth = camZ - z2
          if (zDepth <= 0.4) continue

          const proj = fov / zDepth
          const sx = originX + x1 * proj
          const sy = originY - y2 * proj
          if (sx < -6 || sx > w + 6 || sy < -6 || sy > h + 6) continue

          const edgeFade = clamp(1 - Math.abs(u) * 0.45, 0.25, 1)
          const peak = clamp((y0 + 0.16) * 2.1, 0, 1)
          const radius = clamp((0.85 + peak * 0.85 + lift * 2.0) * (proj / 135), 0.7, 2.35)
          const alpha = clamp(fog * edgeFade * (0.24 + peak * 0.56 + lift * 0.9) * opacity, 0, 0.92)
          if (alpha < 0.02) continue

          if (variant === 'hero' && !isDark) {
            // Light mode dashboard hero is a rich sapphire banner: crisp white-ice dots
            const bMix = clamp(peak + lift * 1.4, 0, 1)
            const rCol = Math.round(lerp(186, 255, bMix))
            const gCol = Math.round(lerp(230, 255, bMix))
            ctx.fillStyle = `rgba(${rCol}, ${gCol}, 255, ${(alpha * 0.9).toFixed(3)})`
          } else {
            // Dark obsidian / aurora hero: cold-sky #38BDF8 -> #BAE6FD -> #FFFFFF peak
            const hot = clamp(peak * 0.75 + lift * 1.6, 0, 1)
            const rCol = Math.round(lerp(56, 224, hot))
            const gCol = Math.round(lerp(189, 242, hot))
            const bCol = Math.round(lerp(248, 255, hot))
            ctx.fillStyle = `rgba(${rCol}, ${gCol}, ${bCol}, ${alpha.toFixed(3)})`
          }

          ctx.beginPath()
          ctx.arc(sx, sy, radius, 0, TWO_PI)
          ctx.fill()
        }
      }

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
      // 未悬停时以 ~30fps 绘制环境柔波，悬停交互瞬间无缝拉满 60fps，大幅降低后台常驻 Canvas 开销
      const interactive = hoverTarget > 0 || hoverAmt > 0.015
      if (!interactive && lastDrawTs && ts - lastDrawTs < 32) {
        rafId = requestAnimationFrame(tick)
        return
      }
      const dt = lastTs ? Math.min((ts - lastTs) / 1000, 0.05) : 1 / 60
      lastTs = ts
      lastDrawTs = ts

      if (reducedMotion) {
        draw(0.18, 0)
        return
      }

      phase = (phase + dt / 9.0) % 1
      hoverAmt = lerp(hoverAmt, hoverTarget, dampFactor(5.5, dt))
      curPtrX = lerp(curPtrX, ptrNormX, dampFactor(7.5, dt))
      curPtrY = lerp(curPtrY, ptrNormY, dampFactor(7.5, dt))

      draw(phase, hoverAmt)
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

    const onPointerEnter = () => {
      hostRect = host.getBoundingClientRect()
    }
    const onPointerMove = (e: PointerEvent) => {
      if (hostRect.width <= 0 || hostRect.height <= 0) return
      ptrNormX = clamp((e.clientX - hostRect.left) / hostRect.width, 0, 1)
      ptrNormY = clamp((e.clientY - hostRect.top) / hostRect.height, 0, 1)
      hoverTarget = 1
    }
    const onPointerLeave = () => {
      hoverTarget = 0
    }

    const ro = new ResizeObserver(() => {
      syncSize()
      if (reducedMotion) draw(0.18, 0)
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
    host.addEventListener('pointerenter', onPointerEnter, { passive: true })
    host.addEventListener('pointermove', onPointerMove, { passive: true })
    host.addEventListener('pointerleave', onPointerLeave, { passive: true })

    syncSize()
    if (reducedMotion) {
      draw(0.18, 0)
    } else {
      schedule()
    }

    return () => {
      disposed = true
      if (rafId) cancelAnimationFrame(rafId)
      ro.disconnect()
      io?.disconnect()
      document.removeEventListener('visibilitychange', onVisibilityChange)
      host.removeEventListener('pointerenter', onPointerEnter)
      host.removeEventListener('pointermove', onPointerMove)
      host.removeEventListener('pointerleave', onPointerLeave)
    }
  }, [mode, opacity, reducedMotion, variant])

  return (
    <canvas
      ref={canvasRef}
      className={['dinggao-wave-canvas', className].filter(Boolean).join(' ')}
      aria-hidden="true"
      data-glass-skip=""
    />
  )
}
