<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useData } from 'vitepress'

const props = withDefaults(defineProps<{ radius?: number }>(), { radius: 24 })
const { isDark } = useData()
const canvasRef = ref<HTMLCanvasElement | null>(null)

const TRAIL_STEPS = 30
const TRAIL_LEN = 0.2
let darkFlag = true
let cleanup: (() => void) | null = null

const wrapUnit = (u: number) => ((u % 1) + 1) % 1
const shortestDelta = (from: number, to: number) => {
  let d = wrapUnit(to) - wrapUnit(from)
  if (d > 0.5) d -= 1
  if (d < -0.5) d += 1
  return d
}

function samplePerimeter(x: number, y: number, w: number, h: number, r: number, u: number) {
  const rad = Math.max(0, Math.min(r, Math.min(w, h) * 0.5))
  const sw = Math.max(0, w - 2 * rad)
  const sh = Math.max(0, h - 2 * rad)
  const arc = Math.PI * 0.5 * rad
  const perim = 2 * (sw + sh) + 4 * arc
  if (perim <= 1e-4) return { x, y }
  let d = wrapUnit(u) * perim
  if (d <= sw) return { x: x + rad + d, y }
  d -= sw
  if (d <= arc && rad > 0) {
    const a = -Math.PI * 0.5 + (d / arc) * Math.PI * 0.5
    return { x: x + w - rad + Math.cos(a) * rad, y: y + rad + Math.sin(a) * rad }
  }
  d -= arc
  if (d <= sh) return { x: x + w, y: y + rad + d }
  d -= sh
  if (d <= arc && rad > 0) {
    const a = (d / arc) * Math.PI * 0.5
    return { x: x + w - rad + Math.cos(a) * rad, y: y + h - rad + Math.sin(a) * rad }
  }
  d -= arc
  if (d <= sw) return { x: x + w - rad - d, y: y + h }
  d -= sw
  if (d <= arc && rad > 0) {
    const a = Math.PI * 0.5 + (d / arc) * Math.PI * 0.5
    return { x: x + rad + Math.cos(a) * rad, y: y + h - rad + Math.sin(a) * rad }
  }
  d -= arc
  if (d <= sh) return { x, y: y + h - rad - d }
  d -= sh
  if (rad > 0) {
    const a = Math.PI + Math.max(0, Math.min(1, d / arc)) * Math.PI * 0.5
    return { x: x + rad + Math.cos(a) * rad, y: y + rad + Math.sin(a) * rad }
  }
  return { x, y }
}

onMounted(() => {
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
  let phase = 0.08
  let beamU = 0.08

  const syncSize = () => {
    w = host.clientWidth
    h = host.clientHeight
    dpr = Math.min(window.devicePixelRatio || 1, 2)
    canvas.width = Math.max(1, Math.round(w * dpr))
    canvas.height = Math.max(1, Math.round(h * dpr))
  }

  const draw = (uHead: number) => {
    if (w < 8 || h < 8) return
    ctx.save()
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.clearRect(0, 0, w, h)

    const inset = 0.75
    const rw = Math.max(2, w - inset * 2)
    const rh = Math.max(2, h - inset * 2)
    const rad = Math.min(props.radius, rw * 0.5, rh * 0.5)

    ctx.lineCap = 'round'
    for (let i = 0; i < TRAIL_STEPS; i++) {
      const f0 = i / TRAIL_STEPS
      const f1 = (i + 1) / TRAIL_STEPS
      const p0 = samplePerimeter(inset, inset, rw, rh, rad, uHead - f0 * TRAIL_LEN)
      const p1 = samplePerimeter(inset, inset, rw, rh, rad, uHead - f1 * TRAIL_LEN)
      const intensity = Math.pow(1 - f0, 1.85)
      const wm = intensity * intensity
      const rCol = Math.round((darkFlag ? 56 : 37) + (255 - (darkFlag ? 56 : 37)) * wm)
      const gCol = Math.round((darkFlag ? 189 : 99) + (255 - (darkFlag ? 189 : 99)) * wm)
      const bCol = Math.round((darkFlag ? 248 : 235) + (255 - (darkFlag ? 248 : 235)) * wm)
      const alpha = intensity * (darkFlag ? 0.86 : 0.65)
      ctx.strokeStyle = `rgba(${rCol}, ${gCol}, ${bCol}, ${alpha.toFixed(3)})`
      ctx.lineWidth = 1.0 + intensity * 0.75
      ctx.beginPath()
      ctx.moveTo(p0.x, p0.y)
      ctx.lineTo(p1.x, p1.y)
      ctx.stroke()
    }

    ctx.restore()
  }

  const tick = (ts: number) => {
    if (disposed) return
    const dt = lastTs ? Math.min((ts - lastTs) / 1000, 0.05) : 1 / 60
    lastTs = ts
    if (reducedMotion) {
      draw(0.12)
      return
    }
    phase = wrapUnit(phase + dt / 7.5)
    beamU = wrapUnit(beamU + shortestDelta(beamU, phase) * (1 - Math.exp(-9 * dt)))
    draw(beamU)
    rafId = requestAnimationFrame(tick)
  }

  const onReducedChange = (e: MediaQueryListEvent) => {
    reducedMotion = e.matches
    if (reducedMotion) {
      if (rafId) {
        cancelAnimationFrame(rafId)
        rafId = 0
      }
      draw(0.12)
    } else if (!rafId) {
      lastTs = 0
      rafId = requestAnimationFrame(tick)
    }
  }

  const ro = new ResizeObserver(() => {
    syncSize()
    if (reducedMotion) draw(0.12)
  })
  ro.observe(host)
  reducedMq.addEventListener('change', onReducedChange)

  syncSize()
  if (reducedMotion) {
    draw(0.12)
  } else {
    rafId = requestAnimationFrame(tick)
  }

  cleanup = () => {
    disposed = true
    if (rafId) cancelAnimationFrame(rafId)
    ro.disconnect()
    reducedMq.removeEventListener('change', onReducedChange)
  }
})

watch(isDark, (val) => {
  darkFlag = val
})

onBeforeUnmount(() => {
  cleanup?.()
  cleanup = null
})
</script>

<template>
  <canvas ref="canvasRef" class="dinggao-window-rim-canvas" aria-hidden="true" />
</template>
