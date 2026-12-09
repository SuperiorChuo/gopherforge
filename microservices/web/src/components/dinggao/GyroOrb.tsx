import { useEffect, useRef } from 'react'
import { useThemeMode } from '@/theme/ThemeContext'
import { TWO_PI, clamp, dampFactor, getCappedDpr, lerp } from './motion-math'
import { usePrefersReducedMotion } from './usePrefersReducedMotion'

export interface GyroOrbProps {
  /** Rendered diameter in CSS pixels (default 132). */
  size?: number
  className?: string
}

/**
 * Pure Canvas 2D 3D Gyroscopic Optical Resonator (ported from Dinggao 10-gyro-resonator MIT).
 * Zero Three.js dependency: triple-axis 3D rotation + perspective projection splitting rings into
 * back-half -> luminous cold-sky core sphere -> front-half passes for true spatial occlusion.
 */
export default function GyroOrb({ size = 132, className }: GyroOrbProps) {
  const { mode } = useThemeMode()
  const reducedMotion = usePrefersReducedMotion()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const tiltTargetRef = useRef({ x: 0, y: 0 })

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const ctx = canvas.getContext('2d')
    if (!ctx) return

    const isDark = mode === 'dark'
    const dpr = getCappedDpr()
    canvas.width = Math.max(1, Math.round(size * dpr))
    canvas.height = Math.max(1, Math.round(size * dpr))

    let rafId = 0
    let disposed = false
    let lastTs = 0
    let phase = 0
    let tx = 0
    let ty = 0

    const drawRingPass = (
      isFront: boolean,
      r: number,
      rx: number,
      ry: number,
      rz: number,
      focal: number,
      camZ: number,
      cx: number,
      cy: number,
      sc: number,
      pulseAngle: number,
      primary: boolean,
    ) => {
      const steps = 64
      const cosX = Math.cos(rx)
      const sinX = Math.sin(rx)
      const cosY = Math.cos(ry)
      const sinY = Math.sin(ry)
      const cosZ = Math.cos(rz)
      const sinZ = Math.sin(rz)

      let prevX = 0
      let prevY = 0
      let prevValid = false

      ctx.lineCap = 'round'
      for (let i = 0; i <= steps; i++) {
        const theta = (i / steps) * TWO_PI
        const x0 = Math.cos(theta) * r
        const y0 = Math.sin(theta) * r

        // Rotate Z -> X -> Y
        const xz = x0 * cosZ - y0 * sinZ
        const yz = x0 * sinZ + y0 * cosZ
        const yx = yz * cosX
        const zx = yz * sinX
        const xy = xz * cosY + zx * sinY
        const zy = -xz * sinY + zx * cosY

        const front = zy >= 0
        const zDepth = camZ - zy
        const proj = focal / Math.max(20, zDepth)
        const sx = cx + xy * proj
        const sy = cy + yx * proj

        if (front === isFront && prevValid) {
          const depthT = clamp((zy + r) / (2 * r), 0, 1)
          const diff = Math.abs(Math.atan2(Math.sin(theta - pulseAngle), Math.cos(theta - pulseAngle)))
          const pulse = Math.pow(clamp(1 - diff / 0.85, 0, 1), 2.1)

          if (isDark) {
            const baseA = primary ? 0.14 + depthT * 0.28 : 0.08 + depthT * 0.18
            const alpha = clamp(baseA + pulse * 0.68, 0, 0.96)
            const rC = Math.round(lerp(56, 224, pulse))
            const gC = Math.round(lerp(189, 242, pulse))
            const bC = Math.round(lerp(248, 255, pulse))
            ctx.strokeStyle = `rgba(${rC}, ${gC}, ${bC}, ${alpha.toFixed(3)})`
          } else {
            const baseA = primary ? 0.18 + depthT * 0.3 : 0.1 + depthT * 0.2
            const alpha = clamp(baseA + pulse * 0.56, 0, 0.92)
            const rC = Math.round(lerp(37, 14, pulse))
            const gC = Math.round(lerp(99, 165, pulse))
            const bC = Math.round(lerp(235, 233, pulse))
            ctx.strokeStyle = `rgba(${rC}, ${gC}, ${bC}, ${alpha.toFixed(3)})`
          }
          ctx.lineWidth = (primary ? 1.45 : 1.05) * sc + pulse * 1.15 * sc
          ctx.beginPath()
          ctx.moveTo(prevX, prevY)
          ctx.lineTo(sx, sy)
          ctx.stroke()
        }

        prevX = sx
        prevY = sy
        prevValid = front === isFront
      }
    }

    const draw = (loopPhase: number) => {
      ctx.save()
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      ctx.clearRect(0, 0, size, size)

      const sc = size / 180
      const cx = size * 0.5
      const cy = size * 0.5
      const focal = 260 * sc
      const camZ = 270 * sc
      const a = loopPhase * TWO_PI

      const rings = [
        { r: 74 * sc, rx: 1.08 + tx, ry: 0.35 + a * 1.0 + ty, rz: 0.22, pulse: a * 2.0, primary: true },
        { r: 62 * sc, rx: -0.78 + a * 1.0 + tx * 0.8, ry: 0.64 + ty, rz: -0.58, pulse: -a * 2.0 + 1.2, primary: false },
        { r: 50 * sc, rx: 0.52 + tx * 0.6, ry: -0.65 + a * 1.0 + ty * 0.9, rz: 1.05, pulse: a * 3.0 + 2.4, primary: false },
      ]

      // 1. Back-half of all 3 rings
      for (const rg of rings) {
        drawRingPass(false, rg.r, rg.rx, rg.ry, rg.rz, focal, camZ, cx, cy, sc, rg.pulse, rg.primary)
      }

      // 2. Translucent cobalt-to-sky-blue optical core sphere
      const coreR = 24 * sc
      const halo = ctx.createRadialGradient(cx, cy, coreR * 0.25, cx, cy, coreR * 3.1)
      if (isDark) {
        halo.addColorStop(0, 'rgba(56, 189, 248, 0.34)')
        halo.addColorStop(0.45, 'rgba(37, 99, 235, 0.14)')
        halo.addColorStop(1, 'rgba(4, 5, 7, 0)')
      } else {
        halo.addColorStop(0, 'rgba(37, 99, 235, 0.2)')
        halo.addColorStop(0.5, 'rgba(14, 165, 233, 0.08)')
        halo.addColorStop(1, 'rgba(255, 255, 255, 0)')
      }
      ctx.fillStyle = halo
      ctx.beginPath()
      ctx.arc(cx, cy, coreR * 3.1, 0, TWO_PI)
      ctx.fill()

      const sphere = ctx.createRadialGradient(
        cx - coreR * 0.34,
        cy - coreR * 0.34,
        coreR * 0.08,
        cx,
        cy,
        coreR,
      )
      sphere.addColorStop(0, '#e0f2fe')
      sphere.addColorStop(0.32, '#38bdf8')
      sphere.addColorStop(0.75, '#2563eb')
      sphere.addColorStop(1, isDark ? '#0c1836' : '#1e3a8a')
      ctx.fillStyle = sphere
      ctx.beginPath()
      ctx.arc(cx, cy, coreR, 0, TWO_PI)
      ctx.fill()

      ctx.strokeStyle = isDark ? 'rgba(186, 230, 253, 0.48)' : 'rgba(255, 255, 255, 0.72)'
      ctx.lineWidth = Math.max(0.9, 1.0 * sc)
      ctx.stroke()

      // 3. Front-half of all 3 rings (true spatial occlusion over core)
      for (const rg of rings) {
        drawRingPass(true, rg.r, rg.rx, rg.ry, rg.rz, focal, camZ, cx, cy, sc, rg.pulse, rg.primary)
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
        lastTs = 0
        rafId = requestAnimationFrame(tick)
      }
    }

    const tick = (ts: number) => {
      rafId = 0
      if (disposed) return
      const dt = lastTs ? Math.min((ts - lastTs) / 1000, 0.05) : 1 / 60
      lastTs = ts

      if (reducedMotion) {
        draw(0.14)
        return
      }

      phase = (phase + dt / 7.5) % 1
      tx = lerp(tx, tiltTargetRef.current.x, dampFactor(6.5, dt))
      ty = lerp(ty, tiltTargetRef.current.y, dampFactor(6.5, dt))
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

    if (reducedMotion) {
      draw(0.14)
    } else {
      schedule()
    }

    return () => {
      disposed = true
      stopLoop()
      io?.disconnect()
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [mode, reducedMotion, size])

  return (
    <div
      className={['dinggao-gyro-wrap', className].filter(Boolean).join(' ')}
      style={{ width: size, height: size }}
      aria-hidden="true"
      onPointerMove={(e) => {
        const rect = e.currentTarget.getBoundingClientRect()
        const nx = ((e.clientX - rect.left) / Math.max(1, rect.width)) * 2 - 1
        const ny = ((e.clientY - rect.top) / Math.max(1, rect.height)) * 2 - 1
        tiltTargetRef.current = { x: ny * 0.45, y: nx * 0.45 }
      }}
      onPointerLeave={() => {
        tiltTargetRef.current = { x: 0, y: 0 }
      }}
    >
      <canvas ref={canvasRef} className="dinggao-gyro-canvas" data-glass-skip="" />
    </div>
  )
}
