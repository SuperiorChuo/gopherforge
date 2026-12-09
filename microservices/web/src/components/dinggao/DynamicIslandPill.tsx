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
  /** Detaches the satellite orb with Smooth-Min liquid necking when true. */
  active?: boolean
  /** Click handler (e.g. trigger manual telemetry refresh). */
  onClick?: () => void
  ariaLabel?: string
  title?: string
  className?: string
}

const VERT_SRC = `#version 300 es
precision highp float;
out vec2 v_uv;
const vec2 POS[3] = vec2[3](vec2(-1.0, -1.0), vec2(3.0, -1.0), vec2(-1.0, 3.0));
void main() {
  vec2 p = POS[gl_VertexID];
  v_uv = p * 0.5 + 0.5;
  gl_Position = vec4(p, 0.0, 1.0);
}
`

const FRAG_SRC = `#version 300 es
precision highp float;
in vec2 v_uv;
out vec4 fragColor;

uniform vec2 u_res;
uniform vec2 u_mainCenter;
uniform vec2 u_mainHalf;
uniform vec2 u_satCenter;
uniform float u_satRadius;
uniform float u_smoothK;
uniform float u_scale;
uniform float u_dark;
uniform vec3 u_accent;

float sdRoundedBox(vec2 p, vec2 b, float r) {
  vec2 q = abs(p) - b + vec2(r);
  return min(max(q.x, q.y), 0.0) + length(max(q, 0.0)) - r;
}

float smin(float a, float b, float k) {
  float h = max(k - abs(a - b), 0.0) / max(k, 1e-4);
  return min(a, b) - h * h * k * 0.25;
}

float mapScene(vec2 px) {
  float dMain = sdRoundedBox(px - u_mainCenter, u_mainHalf, u_mainHalf.y);
  float dSat = length(px - u_satCenter) - u_satRadius;
  return smin(dMain, dSat, u_smoothK);
}

vec2 calcNormal(vec2 px, float scale) {
  float eps = 0.85 * scale;
  vec2 g = vec2(
    mapScene(px + vec2(eps, 0.0)) - mapScene(px - vec2(eps, 0.0)),
    mapScene(px + vec2(0.0, eps)) - mapScene(px - vec2(0.0, eps))
  );
  return normalize(g + vec2(1e-5));
}

void main() {
  vec2 px = v_uv * u_res;
  float d = mapScene(px);

  // Subtle drop shadow in light mode / contact depth in dark mode
  float dSh = mapScene(px - vec2(0.0, -2.0 * u_scale));
  float shA = smoothstep(5.5 * u_scale, -1.0 * u_scale, dSh) * (u_dark > 0.5 ? 0.28 : 0.12);
  vec3 shCol = mix(vec3(0.1, 0.2, 0.4), vec3(0.01, 0.02, 0.04), u_dark);

  float mask = smoothstep(1.0, -1.0, d);
  if (mask <= 0.001) {
    fragColor = vec4(shCol * shA, shA);
    return;
  }

  vec2 n = calcNormal(px, u_scale);
  float topLight = clamp(dot(n, normalize(vec2(-0.45, 0.89))), 0.0, 1.0);
  float botBounce = clamp(dot(n, normalize(vec2(0.55, -0.84))), 0.0, 1.0);
  float rim = exp(-abs(d + 0.65 * u_scale) / (1.35 * u_scale));

  // Glossy obsidian / crisp porcelain island interior
  float yNorm = clamp((px.y - (u_mainCenter.y - u_mainHalf.y)) / max(2.0 * u_mainHalf.y, 1.0), 0.0, 1.0);
  vec3 darkBody = mix(vec3(0.035, 0.045, 0.075), vec3(0.085, 0.105, 0.165), yNorm);
  vec3 lightBody = mix(vec3(0.93, 0.96, 1.0), vec3(1.0, 1.0, 1.0), yNorm);
  vec3 body = mix(lightBody, darkBody, u_dark);

  // Hairline Fresnel specular rim + subtle tone-matched bounce
  vec3 rimCol = mix(vec3(0.15, 0.39, 0.92), vec3(0.84, 0.93, 1.0), u_dark);
  body += rimCol * rim * (0.26 + topLight * 0.52);
  body += u_accent * rim * (0.14 + botBounce * 0.42);

  vec3 outRgb = mix(shCol, body, mask);
  float outA = max(shA, mask);
  fragColor = vec4(outRgb * outA, outA);
}
`

const TONE_META: Record<
  DynamicIslandTone,
  { badge: string; dot: string; eqTop: string; eqBot: string; accent: [number, number, number] }
> = {
  live: {
    badge: 'LIVE',
    dot: '#34d399',
    eqTop: '#a7f3d0',
    eqBot: '#10b981',
    accent: [0.204, 0.827, 0.6],
  },
  warning: {
    badge: 'WARN',
    dot: '#fbbf24',
    eqTop: '#fde68a',
    eqBot: '#d97706',
    accent: [0.984, 0.749, 0.141],
  },
  error: {
    badge: 'ERR',
    dot: '#f87171',
    eqTop: '#fecaca',
    eqBot: '#dc2626',
    accent: [0.973, 0.443, 0.443],
  },
  loading: {
    badge: 'SYNC',
    dot: '#38bdf8',
    eqTop: '#bae6fd',
    eqBot: '#2563eb',
    accent: [0.22, 0.741, 0.973],
  },
}

const COMP_W = 166
const COMP_H = 38

function compileShader(
  gl: WebGL2RenderingContext,
  type: number,
  source: string,
): WebGLShader | null {
  const sh = gl.createShader(type)
  if (!sh) return null
  gl.shaderSource(sh, source)
  gl.compileShader(sh)
  if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
    gl.deleteShader(sh)
    return null
  }
  return sh
}

/**
 * Dual-Canvas WebGL2 Smooth-Min Dynamic Island Status Pill (ported from Dinggao 06-dynamic-island MIT).
 * Base WebGL2 layer renders organic liquid metaball necking between main island and satellite orb;
 * top Canvas 2D layer renders razor-sharp LIVE/SYNC label, breathing status dot, and 7-band EQ.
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
  const glCanvasRef = useRef<HTMLCanvasElement | null>(null)
  const uiCanvasRef = useRef<HTMLCanvasElement | null>(null)

  const toneRef = useRef<DynamicIslandTone>(tone)
  const activeRef = useRef(active)
  const hoverRef = useRef(false)

  useEffect(() => {
    toneRef.current = tone
    activeRef.current = active
  }, [active, tone])

  useEffect(() => {
    const glCanvas = glCanvasRef.current
    const uiCanvas = uiCanvasRef.current
    if (!glCanvas || !uiCanvas) return
    const uiCtx = uiCanvas.getContext('2d')
    if (!uiCtx) return

    const isDark = mode === 'dark'
    const dpr = getCappedDpr()
    const pxW = Math.round(COMP_W * dpr)
    const pxH = Math.round(COMP_H * dpr)
    glCanvas.width = pxW
    glCanvas.height = pxH
    uiCanvas.width = pxW
    uiCanvas.height = pxH

    const gl = glCanvas.getContext('webgl2', {
      antialias: false,
      alpha: true,
      premultipliedAlpha: true,
      preserveDrawingBuffer: false,
    })

    let program: WebGLProgram | null = null
    let vs: WebGLShader | null = null
    let fs: WebGLShader | null = null
    let contextLost = false

    const initGL = (ctxGl: WebGL2RenderingContext): boolean => {
      vs = compileShader(ctxGl, ctxGl.VERTEX_SHADER, VERT_SRC)
      fs = compileShader(ctxGl, ctxGl.FRAGMENT_SHADER, FRAG_SRC)
      if (!vs || !fs) return false
      program = ctxGl.createProgram()
      if (!program) return false
      ctxGl.attachShader(program, vs)
      ctxGl.attachShader(program, fs)
      ctxGl.linkProgram(program)
      if (!ctxGl.getProgramParameter(program, ctxGl.LINK_STATUS)) {
        ctxGl.deleteProgram(program)
        program = null
        return false
      }
      return true
    }

    const useWebGL = gl ? initGL(gl) : false
    const fallbackCtx = !useWebGL ? glCanvas.getContext('2d') : null

    const uRes = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_res') : null
    const uMainCenter =
      useWebGL && gl && program ? gl.getUniformLocation(program, 'u_mainCenter') : null
    const uMainHalf = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_mainHalf') : null
    const uSatCenter =
      useWebGL && gl && program ? gl.getUniformLocation(program, 'u_satCenter') : null
    const uSatRadius =
      useWebGL && gl && program ? gl.getUniformLocation(program, 'u_satRadius') : null
    const uSmoothK = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_smoothK') : null
    const uScale = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_scale') : null
    const uDark = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_dark') : null
    const uAccent = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_accent') : null

    let rafId = 0
    let disposed = false
    let visible = true
    let lastTs = 0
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
      const smoothK = (9 + 14 * Math.sin(clamp(curSplit, 0, 1) * Math.PI)) * dpr

      // 1. Base WebGL2 Smooth-Min metaball liquid morph (or Canvas 2D fallback)
      if (useWebGL && gl && program && !contextLost) {
        gl.viewport(0, 0, pxW, pxH)
        gl.useProgram(program)
        gl.uniform2f(uRes, pxW, pxH)
        gl.uniform2f(uMainCenter, mainCx * dpr, cy * dpr)
        gl.uniform2f(uMainHalf, mainHalfW * dpr, mainHalfH * dpr)
        gl.uniform2f(uSatCenter, satCx * dpr, cy * dpr)
        gl.uniform1f(uSatRadius, satR * dpr)
        gl.uniform1f(uSmoothK, smoothK)
        gl.uniform1f(uScale, dpr)
        gl.uniform1f(uDark, isDark ? 1.0 : 0.0)
        gl.uniform3f(uAccent, meta.accent[0], meta.accent[1], meta.accent[2])
        gl.drawArrays(gl.TRIANGLES, 0, 3)
      } else if (fallbackCtx) {
        fallbackCtx.save()
        fallbackCtx.setTransform(dpr, 0, 0, dpr, 0, 0)
        fallbackCtx.clearRect(0, 0, COMP_W, COMP_H)
        fallbackCtx.fillStyle = isDark ? '#0b0e17' : '#ffffff'
        fallbackCtx.strokeStyle = isDark ? 'rgba(186, 230, 253, 0.25)' : 'rgba(15, 23, 42, 0.14)'
        fallbackCtx.lineWidth = 1
        fallbackCtx.beginPath()
        fallbackCtx.roundRect(mainCx - mainHalfW, cy - mainHalfH, mainHalfW * 2, mainHalfH * 2, mainHalfH)
        fallbackCtx.fill()
        fallbackCtx.stroke()
        if (curSplit > 0.2) {
          fallbackCtx.beginPath()
          fallbackCtx.arc(satCx, cy, satR, 0, TWO_PI)
          fallbackCtx.fill()
          fallbackCtx.stroke()
        }
        fallbackCtx.restore()
      }

      // 2. Top Canvas 2D crisp vector UI (dot + tracked badge + 7-band EQ + satellite refresh arc)
      uiCtx.save()
      uiCtx.setTransform(dpr, 0, 0, dpr, 0, 0)
      uiCtx.clearRect(0, 0, COMP_W, COMP_H)

      const dotX = mainCx - mainHalfW + 15
      const pulse = reducedMotion ? 1 : 0.65 + 0.35 * Math.sin(loopPhase * TWO_PI * 3.0)
      uiCtx.fillStyle = meta.dot
      uiCtx.globalAlpha = pulse * 0.28
      uiCtx.beginPath()
      uiCtx.arc(dotX, cy, 5.5, 0, TWO_PI)
      uiCtx.fill()
      uiCtx.globalAlpha = 1
      uiCtx.beginPath()
      uiCtx.arc(dotX, cy, 2.7, 0, TWO_PI)
      uiCtx.fill()

      // Tracked micro badge (LIVE / SYNC / WARN / ERR)
      uiCtx.font = `600 10px ${SANS_FONT}`
      uiCtx.textBaseline = 'middle'
      uiCtx.fillStyle = isDark ? 'rgba(241, 245, 249, 0.92)' : '#0f172a'
      drawTrackedText(uiCtx, meta.badge, mainCx - 12, cy + 0.4, 1.2)

      // 7-band symmetrical harmonic EQ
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
        const grad = uiCtx.createLinearGradient(bx, by, bx, by + bh)
        grad.addColorStop(0, meta.eqTop)
        grad.addColorStop(1, meta.eqBot)
        uiCtx.fillStyle = grad
        uiCtx.beginPath()
        uiCtx.roundRect(bx, by, barW, bh, barW * 0.5)
        uiCtx.fill()
      }

      // Satellite orb crisp rotating sync arc when detached
      if (curSplit > 0.35) {
        const satAlpha = clamp((curSplit - 0.35) / 0.5, 0, 1)
        uiCtx.save()
        uiCtx.globalAlpha = satAlpha
        uiCtx.translate(satCx, cy)
        const rot = activeRef.current && !reducedMotion ? loopPhase * TWO_PI * 5.0 : 0.4
        uiCtx.rotate(rot)
        uiCtx.strokeStyle = isDark ? '#bae6fd' : '#2563eb'
        uiCtx.lineWidth = 1.6
        uiCtx.lineCap = 'round'
        uiCtx.beginPath()
        uiCtx.arc(0, 0, 4.8, 0, Math.PI * 1.35)
        uiCtx.stroke()
        uiCtx.restore()
      }

      uiCtx.restore()
    }

    const canRun = () => !disposed && !reducedMotion && !contextLost && visible && !document.hidden

    const schedule = () => {
      if (canRun() && !rafId) {
        lastTs = 0
        rafId = requestAnimationFrame(tick)
      }
    }

    const stopLoop = () => {
      if (rafId) {
        cancelAnimationFrame(rafId)
        rafId = 0
      }
    }

    const tick = (ts: number) => {
      rafId = 0
      if (disposed) return
      const dt = lastTs ? Math.min((ts - lastTs) / 1000, 0.05) : 1 / 60
      lastTs = ts

      const wantSplit = activeRef.current || hoverRef.current ? 1 : 0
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

    const onLost = (e: Event) => {
      e.preventDefault()
      contextLost = true
      stopLoop()
    }
    const onRestored = () => {
      contextLost = false
      if (gl) initGL(gl)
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
    io?.observe(glCanvas)

    glCanvas.addEventListener('webglcontextlost', onLost)
    glCanvas.addEventListener('webglcontextrestored', onRestored)
    document.addEventListener('visibilitychange', onVisibility)

    if (reducedMotion) {
      drawFrame(0, activeRef.current ? 1 : 0)
    } else {
      schedule()
    }

    return () => {
      disposed = true
      stopLoop()
      io?.disconnect()
      glCanvas.removeEventListener('webglcontextlost', onLost)
      glCanvas.removeEventListener('webglcontextrestored', onRestored)
      document.removeEventListener('visibilitychange', onVisibility)
      if (gl && !contextLost) {
        if (program) gl.deleteProgram(program)
        if (vs) gl.deleteShader(vs)
        if (fs) gl.deleteShader(fs)
      }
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
      <canvas ref={glCanvasRef} className="dinggao-island-layer" aria-hidden="true" data-glass-skip="" />
      <canvas ref={uiCanvasRef} className="dinggao-island-layer" aria-hidden="true" data-glass-skip="" />
    </button>
  )
}
