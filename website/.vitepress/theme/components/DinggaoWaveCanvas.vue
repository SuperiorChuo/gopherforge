<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useData } from 'vitepress'

const { isDark } = useData()
const canvasRef = ref<HTMLCanvasElement | null>(null)

const COLS = 24
const ROWS = 12
const TOTAL = COLS * ROWS
const TWO_PI = Math.PI * 2

let cleanup: (() => void) | null = null
let darkFlag = true

function mountCanvas() {
  const canvas = canvasRef.value
  if (!canvas) return
  const host = canvas.parentElement
  if (!host) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return

  darkFlag = isDark.value
  const reducedMq = window.matchMedia('(prefers-reduced-motion: reduce)')
  let reducedMotion = reducedMq.matches
  let w = host.clientWidth
  let h = host.clientHeight
  let dpr = Math.min(window.devicePixelRatio || 1, 2)
  let rafId = 0
  let disposed = false
  let lastTs = 0
  let phase = 0
  let hoverTarget = 0
  let hoverAmt = 0
  let ptrX = 0.5
  let ptrY = 0.5
  let curX = 0.5
  let curY = 0.5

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
    dpr = Math.min(window.devicePixelRatio || 1, 2)
    canvas.width = Math.max(1, Math.round(w * dpr))
    canvas.height = Math.max(1, Math.round(h * dpr))
  }

  const damp = (k: number, dt: number) => 1 - Math.exp(-k * Math.min(dt, 0.05))

  const draw = (loopPhase: number, hover: number) => {
    if (w < 8 || h < 8) return
    ctx.save()
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.clearRect(0, 0, w, h)

    const aLoop = loopPhase * TWO_PI
    const fov = Math.min(w * 0.78, 420)
    const camZ = 4.0
    const pitch = 0.64
    const cosP = Math.cos(pitch)
    const sinP = Math.sin(pitch)
    const yaw = (curX - 0.5) * 0.14 * hover
    const cosY = Math.cos(yaw)
    const sinY = Math.sin(yaw)

    const ptrU = (curX - 0.5) * 2.1
    const ptrV = (curY - 0.5) * 2.0

    for (let r = 0; r < ROWS; r++) {
      const depthNorm = ROWS > 1 ? r / (ROWS - 1) : 1
      const fog = Math.pow(0.16 + 0.84 * depthNorm, 1.45)

      for (let c = 0; c < COLS; c++) {
        const idx = r * COLS + c
        const u = baseU[idx]
        const v = baseV[idx]
        const dist = baseDist[idx]

        const wave =
          Math.sin(dist * 4.4 - aLoop * 2.0) * 0.12 +
          Math.cos(u * 2.8 + v * 2.0 + aLoop) * 0.05
        const md = Math.hypot(u - ptrU, v - ptrV)
        const lift = hover > 0.01 ? Math.exp(-md * md * 2.0) * 0.28 * hover : 0

        const x0 = u * 2.55
        const y0 = wave + lift
        const z0 = v * 1.85

        const x1 = x0 * cosY - z0 * sinY
        const z1 = x0 * sinY + z0 * cosY
        const y2 = y0 * cosP - z1 * sinP
        const z2 = y0 * sinP + z1 * cosP
        const zDepth = camZ - z2
        if (zDepth <= 0.4) continue

        const proj = fov / zDepth
        const sx = w * 0.5 + x1 * proj
        const sy = h * 0.64 - y2 * proj
        if (sx < -4 || sx > w + 4 || sy < -4 || sy > h + 4) continue

        const peak = Math.max(0, Math.min(1, (y0 + 0.14) * 2.1))
        const radius = Math.max(0.7, Math.min(2.1, (0.8 + peak * 0.8 + lift * 1.8) * (proj / 120)))
        const alpha = Math.max(0, Math.min(0.82, fog * (0.2 + peak * 0.48 + lift * 0.85) * (darkFlag ? 0.8 : 0.62)))
        if (alpha < 0.02) continue

        if (darkFlag) {
          const hot = Math.min(1, peak * 0.7 + lift * 1.6)
          const cr = Math.round(56 + (224 - 56) * hot)
          const cg = Math.round(189 + (242 - 189) * hot)
          const cb = Math.round(248 + (255 - 248) * hot)
          ctx.fillStyle = `rgba(${cr}, ${cg}, ${cb}, ${alpha.toFixed(3)})`
        } else {
          const hot = Math.min(1, peak * 0.7 + lift * 1.5)
          const cr = Math.round(37 + (14 - 37) * hot)
          const cg = Math.round(99 + (165 - 99) * hot)
          const cb = Math.round(235 + (233 - 235) * hot)
          ctx.fillStyle = `rgba(${cr}, ${cg}, ${cb}, ${alpha.toFixed(3)})`
        }

        ctx.beginPath()
        ctx.arc(sx, sy, radius, 0, TWO_PI)
        ctx.fill()
      }
    }

    ctx.restore()
  }

  const tick = (ts: number) => {
    if (disposed) return
    const dt = lastTs ? Math.min((ts - lastTs) / 1000, 0.05) : 1 / 60
    lastTs = ts

    if (reducedMotion) {
      draw(0.18, 0)
      return
    }

    phase = (phase + dt / 9.0) % 1
    hoverAmt += (hoverTarget - hoverAmt) * damp(5.5, dt)
    curX += (ptrX - curX) * damp(7.5, dt)
    curY += (ptrY - curY) * damp(7.5, dt)

    draw(phase, hoverAmt)
    rafId = requestAnimationFrame(tick)
  }

  const onMove = (e: PointerEvent) => {
    const rect = host.getBoundingClientRect()
    if (rect.width <= 0 || rect.height <= 0) return
    ptrX = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width))
    ptrY = Math.max(0, Math.min(1, (e.clientY - rect.top) / rect.height))
    hoverTarget = 1
  }
  const onLeave = () => {
    hoverTarget = 0
  }
  const onReducedChange = (e: MediaQueryListEvent) => {
    reducedMotion = e.matches
    if (reducedMotion) {
      if (rafId) {
        cancelAnimationFrame(rafId)
        rafId = 0
      }
      draw(0.18, 0)
    } else if (!rafId) {
      lastTs = 0
      rafId = requestAnimationFrame(tick)
    }
  }

  const ro = new ResizeObserver(() => {
    syncSize()
    if (reducedMotion) draw(0.18, 0)
  })
  ro.observe(host)
  host.addEventListener('pointermove', onMove, { passive: true })
  host.addEventListener('pointerleave', onLeave, { passive: true })
  reducedMq.addEventListener('change', onReducedChange)

  syncSize()
  if (reducedMotion) {
    draw(0.18, 0)
  } else {
    rafId = requestAnimationFrame(tick)
  }

  cleanup = () => {
    disposed = true
    if (rafId) cancelAnimationFrame(rafId)
    ro.disconnect()
    host.removeEventListener('pointermove', onMove)
    host.removeEventListener('pointerleave', onLeave)
    reducedMq.removeEventListener('change', onReducedChange)
  }
}

watch(isDark, (val) => {
  darkFlag = val
})

onMounted(() => {
  mountCanvas()
})

onBeforeUnmount(() => {
  cleanup?.()
  cleanup = null
})
</script>

<template>
  <canvas ref="canvasRef" class="dinggao-hero-wave" aria-hidden="true" />
</template>
