import { useEffect, useRef } from 'react'
import type { KeyboardEvent as ReactKeyboardEvent, PointerEvent as ReactPointerEvent } from 'react'
import { useThemeMode } from '@/theme/ThemeContext'
import { MONO_FONT, TWO_PI, clamp, dampFactor, getCappedDpr, lerp } from './motion-math'
import { usePrefersReducedMotion } from './usePrefersReducedMotion'

export interface VernierScrubberProps {
  /** Controlled numeric value (AntD Form.Item compatible). */
  value?: number
  onChange?: (next: number) => void
  min: number
  max: number
  step?: number
  /** Unit suffix shown next to the tabular readout (e.g. "s", "steps"). */
  unit?: string
  id?: string
  ariaLabel?: string
  disabled?: boolean
  className?: string
}

/**
 * Precision Magnetic Vernier Scrubber (ported from Dinggao 08-vernier-scrubber MIT).
 * Leica aperture-ring caliper ruler with edge alpha falloff, Gaussian sky-blue center glow,
 * magnetic tick damping, pointer-capture horizontal scrubbing, and full keyboard slider a11y.
 */
export default function VernierScrubber({
  value,
  onChange,
  min,
  max,
  step = 1,
  unit = '',
  id,
  ariaLabel,
  disabled = false,
  className,
}: VernierScrubberProps) {
  const { mode } = useThemeMode()
  const reducedMotion = usePrefersReducedMotion()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const hostRef = useRef<HTMLDivElement | null>(null)

  const safeVal = clamp(typeof value === 'number' && Number.isFinite(value) ? value : min, min, max)
  const targetRef = useRef(safeVal)
  const curRef = useRef(safeVal)
  const draggingRef = useRef(false)
  const dragStartXRef = useRef(0)
  const dragStartValRef = useRef(safeVal)
  const onChangeRef = useRef(onChange)
  const wakeRef = useRef<(() => void) | null>(null)

  useEffect(() => {
    onChangeRef.current = onChange
  }, [onChange])

  useEffect(() => {
    targetRef.current = safeVal
    if (reducedMotion) curRef.current = safeVal
    wakeRef.current?.()
  }, [reducedMotion, safeVal])

  useEffect(() => {
    const canvas = canvasRef.current
    const host = hostRef.current
    if (!canvas || !host) return
    const ctx = canvas.getContext('2d')
    if (!ctx) return

    const isDark = mode === 'dark'
    let w = host.clientWidth || 220
    let h = host.clientHeight || 66
    let dpr = getCappedDpr()
    let rafId = 0
    let lastTs = 0
    let disposed = false

    const syncSize = () => {
      w = Math.max(120, host.clientWidth || 220)
      h = Math.max(54, host.clientHeight || 66)
      dpr = getCappedDpr()
      canvas.width = Math.round(w * dpr)
      canvas.height = Math.round(h * dpr)
    }

    const draw = (displayVal: number) => {
      ctx.save()
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      ctx.clearRect(0, 0, w, h)

      const cx = w * 0.5
      const rulerY = h * 0.66
      const tickSpacing = 9.5
      const curStepIndex = (displayVal - min) / step
      const totalSteps = Math.round((max - min) / step)
      const halfVisible = Math.ceil((w * 0.5) / tickSpacing) + 2
      const startIdx = Math.max(0, Math.floor(curStepIndex) - halfVisible)
      const endIdx = Math.min(totalSteps, Math.ceil(curStepIndex) + halfVisible)

      // 1. Centered tabular numeric readout above ruler
      const snappedDisplay = Math.round(displayVal / step) * step
      const readout = unit ? `${snappedDisplay}${unit}` : `${snappedDisplay}`
      ctx.font = `600 14px ${MONO_FONT}`
      ctx.textAlign = 'center'
      ctx.textBaseline = 'middle'
      ctx.fillStyle = isDark ? 'rgba(241, 245, 249, 0.96)' : '#0f172a'
      ctx.fillText(readout, cx, h * 0.24)

      // Subtle min/max micro bounds
      ctx.font = `500 10px ${MONO_FONT}`
      ctx.fillStyle = isDark ? 'rgba(148, 163, 184, 0.48)' : 'rgba(71, 85, 105, 0.55)'
      ctx.textAlign = 'left'
      ctx.fillText(`${min}${unit}`, 10, h * 0.24)
      ctx.textAlign = 'right'
      ctx.fillText(`${max}${unit}`, w - 10, h * 0.24)

      // 2. Vernier caliper ruler ticks with Gaussian sky-blue center glow & edge alpha falloff
      ctx.lineCap = 'round'
      for (let i = startIdx; i <= endIdx; i++) {
        const dx = (i - curStepIndex) * tickSpacing
        const x = cx + dx
        if (x < 4 || x > w - 4) continue

        const normEdge = Math.abs(dx) / (w * 0.46)
        const edgeFade = clamp(1 - normEdge * normEdge, 0, 1)
        if (edgeFade <= 0.02) continue

        const gauss = Math.exp(-(dx * dx) / (2 * 26 * 26))
        const isMajor = i % 5 === 0
        const halfH = (isMajor ? 10.5 : 6.2) + gauss * 3.5

        ctx.lineWidth = (isMajor ? 1.55 : 1.05) + gauss * 0.55
        if (gauss > 0.32) {
          const tBlue = clamp((gauss - 0.32) / 0.68, 0, 1)
          const rC = isDark ? Math.round(lerp(226, 56, tBlue * 0.7)) : Math.round(lerp(51, 37, tBlue))
          const gC = isDark ? Math.round(lerp(232, 189, tBlue * 0.7)) : Math.round(lerp(65, 99, tBlue))
          const bC = isDark ? Math.round(lerp(240, 248, tBlue * 0.7)) : Math.round(lerp(85, 235, tBlue))
          ctx.strokeStyle = `rgba(${rC}, ${gC}, ${bC}, ${((0.35 + 0.65 * gauss) * edgeFade).toFixed(3)})`
        } else {
          const baseA = (isMajor ? 0.36 : 0.18) * edgeFade
          ctx.strokeStyle = isDark
            ? `rgba(255, 255, 255, ${baseA.toFixed(3)})`
            : `rgba(15, 23, 42, ${baseA.toFixed(3)})`
        }
        ctx.beginPath()
        ctx.moveTo(x, rulerY - halfH)
        ctx.lineTo(x, rulerY + halfH)
        ctx.stroke()

        // Major tick crown dot
        if (isMajor && edgeFade > 0.18) {
          ctx.fillStyle =
            gauss > 0.45
              ? isDark
                ? `rgba(56, 189, 248, ${(gauss * edgeFade).toFixed(3)})`
                : `rgba(37, 99, 235, ${(gauss * edgeFade).toFixed(3)})`
              : isDark
                ? `rgba(255, 255, 255, ${(0.26 * edgeFade).toFixed(3)})`
                : `rgba(15, 23, 42, ${(0.22 * edgeFade).toFixed(3)})`
          ctx.beginPath()
          ctx.arc(x, rulerY - halfH - 3.2, 1.15 + gauss * 0.45, 0, TWO_PI)
          ctx.fill()
        }
      }

      // 3. Fixed central luminous optical needle
      const needleH = 26
      ctx.beginPath()
      ctx.moveTo(cx, rulerY - needleH * 0.52)
      ctx.lineTo(cx, rulerY + needleH * 0.52)
      ctx.strokeStyle = isDark ? '#38bdf8' : '#2563eb'
      ctx.lineWidth = 2.0
      ctx.stroke()

      ctx.fillStyle = isDark ? '#e0f2fe' : '#2563eb'
      ctx.beginPath()
      ctx.arc(cx, rulerY - needleH * 0.52 - 3.2, 2.0, 0, TWO_PI)
      ctx.fill()

      ctx.restore()
    }

    const tick = (ts: number) => {
      if (disposed) return
      rafId = 0
      const dt = lastTs ? Math.min((ts - lastTs) / 1000, 0.05) : 1 / 60
      lastTs = ts

      if (reducedMotion) {
        curRef.current = targetRef.current
        draw(curRef.current)
        return
      }

      const k = draggingRef.current ? 22.0 : 14.0
      curRef.current = lerp(curRef.current, targetRef.current, dampFactor(k, dt))
      const settled = !draggingRef.current && Math.abs(curRef.current - targetRef.current) < step * 0.015
      if (settled) curRef.current = targetRef.current

      draw(curRef.current)

      if (!settled) {
        rafId = requestAnimationFrame(tick)
      } else {
        lastTs = 0
      }
    }

    const wake = () => {
      if (disposed) return
      if (reducedMotion) {
        draw(targetRef.current)
        return
      }
      if (!rafId) {
        lastTs = 0
        rafId = requestAnimationFrame(tick)
      }
    }

    const ro = new ResizeObserver(() => {
      syncSize()
      wake()
    })
    ro.observe(host)
    wakeRef.current = wake
    syncSize()
    wake()

    return () => {
      disposed = true
      wakeRef.current = null
      if (rafId) cancelAnimationFrame(rafId)
      ro.disconnect()
    }
  }, [max, min, mode, reducedMotion, step, unit])

  const commit = (raw: number) => {
    const snapped = clamp(Math.round((raw - min) / step) * step + min, min, max)
    targetRef.current = snapped
    wakeRef.current?.()
    if (snapped !== safeVal) {
      onChangeRef.current?.(snapped)
    }
  }

  const handlePointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (disabled) return
    draggingRef.current = true
    dragStartXRef.current = e.clientX
    dragStartValRef.current = targetRef.current
    e.currentTarget.setPointerCapture(e.pointerId)
    e.currentTarget.focus()
    wakeRef.current?.()
  }

  const handlePointerMove = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (!draggingRef.current || disabled) return
    const dx = e.clientX - dragStartXRef.current
    // Pulling left advances the dial rightward (natural Leica lens ring scrub)
    const stepsMoved = -dx / 9.5
    const nextRaw = clamp(dragStartValRef.current + stepsMoved * step, min, max)
    targetRef.current = nextRaw
    wakeRef.current?.()
    const snapped = clamp(Math.round((nextRaw - min) / step) * step + min, min, max)
    if (snapped !== safeVal) {
      onChangeRef.current?.(snapped)
    }
  }

  const finishDrag = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (!draggingRef.current) return
    draggingRef.current = false
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId)
    }
    commit(targetRef.current)
  }

  const handleKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (disabled) return
    const bigStep = step * 5
    if (e.key === 'ArrowRight' || e.key === 'ArrowUp') {
      e.preventDefault()
      commit(safeVal + step)
    } else if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') {
      e.preventDefault()
      commit(safeVal - step)
    } else if (e.key === 'PageUp') {
      e.preventDefault()
      commit(safeVal + bigStep)
    } else if (e.key === 'PageDown') {
      e.preventDefault()
      commit(safeVal - bigStep)
    } else if (e.key === 'Home') {
      e.preventDefault()
      commit(min)
    } else if (e.key === 'End') {
      e.preventDefault()
      commit(max)
    }
  }

  return (
    <div
      ref={hostRef}
      id={id}
      role="slider"
      tabIndex={disabled ? -1 : 0}
      aria-label={ariaLabel}
      aria-valuemin={min}
      aria-valuemax={max}
      aria-valuenow={safeVal}
      aria-disabled={disabled}
      className={['dinggao-vernier', disabled ? 'is-disabled' : '', className].filter(Boolean).join(' ')}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={finishDrag}
      onPointerCancel={finishDrag}
      onKeyDown={handleKeyDown}
    >
      <canvas ref={canvasRef} className="dinggao-vernier-canvas" aria-hidden="true" data-glass-skip="" />
    </div>
  )
}
