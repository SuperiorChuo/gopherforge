import { useEffect, useRef } from 'react'
import type { PointerEvent as ReactPointerEvent } from 'react'
import { useThemeMode } from '@/theme/ThemeContext'
import { clamp, dampFactor, getCappedDpr, lerp } from './motion-math'
import { usePrefersReducedMotion } from './usePrefersReducedMotion'

export interface FluidToggleProps {
  checked?: boolean
  onChange?: (next: boolean) => void
  disabled?: boolean
  size?: 'sm' | 'md' | 'lg'
  id?: string
  ariaLabel?: string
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

uniform sampler2D u_trackTex;
uniform vec2 u_res;
uniform vec2 u_thumbCenter;
uniform vec2 u_halfSize;
uniform float u_scale;
uniform float u_lift;
uniform float u_hover;
uniform float u_dark;

float sdRoundedBox(vec2 p, vec2 b, float r) {
  vec2 q = abs(p) - b + vec2(r);
  return min(max(q.x, q.y), 0.0) + length(max(q, 0.0)) - r;
}

vec2 gradCapsule(vec2 p, float halfLen) {
  vec2 q = p;
  q.x -= clamp(q.x, -halfLen, halfLen);
  float len = length(q);
  return len > 1e-4 ? (q / len) : vec2(0.0, 1.0);
}

void main() {
  vec2 px = v_uv * u_res;
  vec4 bgSample = texture(u_trackTex, v_uv);

  vec2 p = px - u_thumbCenter;
  float r = min(u_halfSize.x, u_halfSize.y);
  float halfLen = max(0.0, u_halfSize.x - r);
  float d = sdRoundedBox(p, u_halfSize, r);

  // Soft velocity-lifted contact shadow under the glass thumb
  vec2 shadowShift = vec2(0.4 * u_scale, -(2.4 + u_lift * 2.2) * u_scale);
  float dSh = sdRoundedBox(p - shadowShift, u_halfSize * 0.98, r * 0.98);
  float shAlpha = smoothstep(5.5 * u_scale, -1.0 * u_scale, dSh) * (u_dark > 0.5 ? 0.42 : 0.18);
  vec3 shadowCol = mix(vec3(0.08, 0.15, 0.28), vec3(0.01, 0.02, 0.05), u_dark);

  vec3 baseCol = mix(bgSample.rgb, shadowCol, shAlpha * (1.0 - smoothstep(-1.0, 0.5, d)));
  float baseAlpha = max(bgSample.a, shAlpha);

  float mask = smoothstep(1.0, -1.0, d);
  if (mask <= 0.001) {
    fragColor = vec4(baseCol * baseAlpha, baseAlpha);
    return;
  }

  // Analytical convex bezel refraction + restrained RGB dispersion (1.12 / 1.00 / 0.88)
  vec2 grad = gradCapsule(p, halfLen);
  float bezelW = max(1.0, r * 0.74);
  float edgeT = clamp(1.0 + d / bezelW, 0.0, 1.0);

  float rimProfile = pow(edgeT, 2.05);
  vec2 rimRefract = -grad * rimProfile * (9.5 * u_scale) / u_res;
  vec2 coreMag = -p * 0.115 / u_res;
  vec2 baseDisp = rimRefract + coreMag;

  vec2 uvR = clamp(v_uv + baseDisp * 1.12, 0.002, 0.998);
  vec2 uvG = clamp(v_uv + baseDisp * 1.00, 0.002, 0.998);
  vec2 uvB = clamp(v_uv + baseDisp * 0.88, 0.002, 0.998);

  vec4 sR = texture(u_trackTex, uvR);
  vec4 sG = texture(u_trackTex, uvG);
  vec4 sB = texture(u_trackTex, uvB);

  vec3 crystalBase = mix(vec3(0.96, 0.98, 1.0), vec3(0.14, 0.18, 0.28), u_dark);
  vec3 refracted = vec3(
    mix(crystalBase.r, sR.r, sR.a),
    mix(crystalBase.g, sG.g, sG.a),
    mix(crystalBase.b, sB.b, sB.a)
  );

  // Subtle translucent crystal body lift + crisp upper crescent specular sheen
  vec3 glassBody = mix(refracted, mix(vec3(1.0), vec3(0.86, 0.93, 1.0), u_dark), u_dark > 0.5 ? 0.26 : 0.48);
  float topCrescent = pow(clamp(p.y / max(r, 1.0), 0.0, 1.0), 2.4) * smoothstep(0.0, 0.55, edgeT);
  glassBody += vec3(0.95, 0.98, 1.0) * topCrescent * (u_dark > 0.5 ? 0.22 : 0.28);

  // Dual opposing Fresnel rims: warm-white key + cold sky-blue (#38BDF8) bounce
  float rimBand = pow(edgeT, 3.0);
  vec2 dirA = normalize(vec2(-0.62, 0.78));
  vec2 dirB = normalize(vec2(0.62, -0.78));
  float fresnelA = pow(max(0.0, dot(grad, dirA)), 1.45) * rimBand;
  float fresnelB = pow(max(0.0, dot(grad, dirB)), 1.85) * rimBand;

  vec3 glass = mix(glassBody, vec3(0.99, 0.995, 1.0), clamp(fresnelA * (0.92 + u_hover * 0.08), 0.0, 1.0));
  glass += vec3(0.220, 0.741, 0.973) * fresnelB * ((u_dark > 0.5 ? 0.64 : 0.5) + u_hover * 0.18);

  // Lower micro-caustic + crisp 1px contour
  float lowerCaustic = pow(edgeT, 2.35) * max(0.0, -grad.y) * 0.18;
  glass += vec3(0.92, 0.97, 1.0) * lowerCaustic;
  float contour = smoothstep(0.85, 0.99, edgeT);
  glass = mix(glass, mix(vec3(0.76, 0.84, 0.95), vec3(0.9, 0.96, 1.0), u_dark), contour * (0.28 + u_hover * 0.14));

  vec3 outRgb = mix(baseCol, glass, mask);
  float outA = max(baseAlpha, mask);
  fragColor = vec4(outRgb * outA, outA);
}
`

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

function drawRoundedRectPath(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number,
) {
  const rad = Math.min(r, w * 0.5, h * 0.5)
  ctx.beginPath()
  ctx.moveTo(x + rad, y)
  ctx.arcTo(x + w, y, x + w, y + h, rad)
  ctx.arcTo(x + w, y + h, x, y + h, rad)
  ctx.arcTo(x, y + h, x, y, rad)
  ctx.arcTo(x, y, x + w, y, rad)
  ctx.closePath()
}

/**
 * WebGL2 Liquid Glass Fluid Toggle (with automatic Canvas 2D optical fallback).
 * Implements Dinggao motion-fluid-toggle: 13 hairline track ticks, live texSubImage2D
 * streaming, convex SDF glass thumb with RGB dispersion, dual Fresnel rims,
 * velocity-coupled squash-and-stretch, and native semantic button[role="switch"] a11y.
 */
export default function FluidToggle({
  checked = false,
  onChange,
  disabled = false,
  size = 'sm',
  id,
  ariaLabel,
  className,
}: FluidToggleProps) {
  const { mode } = useThemeMode()
  const reducedMotion = usePrefersReducedMotion()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const btnRef = useRef<HTMLButtonElement | null>(null)

  const dims =
    size === 'lg'
      ? { w: 68, h: 36, pad: 4 }
      : size === 'md'
        ? { w: 58, h: 32, pad: 4 }
        : { w: 48, h: 26, pad: 3 }
  const posRef = useRef(checked ? 1 : 0)
  const targetRef = useRef(checked ? 1 : 0)
  const velRef = useRef(0)
  const draggingRef = useRef(false)
  const dragStartXRef = useRef(0)
  const dragMovedRef = useRef(false)
  const suppressClickRef = useRef(false)
  const hoverRef = useRef(0)
  const wakeRef = useRef<(() => void) | null>(null)
  const checkedRef = useRef(checked)
  const onChangeRef = useRef(onChange)

  useEffect(() => {
    checkedRef.current = checked
    onChangeRef.current = onChange
  }, [checked, onChange])

  useEffect(() => {
    targetRef.current = checked ? 1 : 0
    if (reducedMotion) {
      posRef.current = targetRef.current
      velRef.current = 0
    }
    wakeRef.current?.()
  }, [checked, reducedMotion])

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const isDark = mode === 'dark'
    const dpr = getCappedDpr()
    const pxW = Math.max(1, Math.round(dims.w * dpr))
    const pxH = Math.max(1, Math.round(dims.h * dpr))
    canvas.width = pxW
    canvas.height = pxH

    // Offscreen 2x track canvas (13 ticks + active #2563eb -> #38bdf8 fill)
    const trackCanvas = document.createElement('canvas')
    trackCanvas.width = pxW
    trackCanvas.height = pxH
    const tCtx = trackCanvas.getContext('2d')
    if (!tCtx) return

    const drawTrack = (pos: number) => {
      tCtx.save()
      tCtx.setTransform(dpr, 0, 0, dpr, 0, 0)
      tCtx.clearRect(0, 0, dims.w, dims.h)

      const tx = dims.pad
      const ty = dims.pad
      const tw = dims.w - dims.pad * 2
      const th = dims.h - dims.pad * 2
      const tr = th * 0.5

      // Recessed track base with subtle top-to-bottom groove gradient
      drawRoundedRectPath(tCtx, tx, ty, tw, th, tr)
      const groove = tCtx.createLinearGradient(tx, ty, tx, ty + th)
      if (isDark) {
        groove.addColorStop(0, 'rgba(9, 12, 22, 0.94)')
        groove.addColorStop(1, 'rgba(20, 25, 42, 0.9)')
      } else {
        groove.addColorStop(0, 'rgba(216, 224, 236, 0.95)')
        groove.addColorStop(1, 'rgba(236, 241, 248, 0.94)')
      }
      tCtx.fillStyle = groove
      tCtx.fill()

      // Active cold-blue gradient fill clipped inside track
      if (pos > 0.01) {
        tCtx.save()
        drawRoundedRectPath(tCtx, tx, ty, tw, th, tr)
        tCtx.clip()
        const fillW = th * 0.5 + (tw - th * 0.5) * clamp(pos, 0, 1)
        const grad = tCtx.createLinearGradient(tx, ty, tx + tw, ty)
        if (isDark) {
          grad.addColorStop(0, '#2563eb')
          grad.addColorStop(0.55, '#0ea5e9')
          grad.addColorStop(1, '#38bdf8')
        } else {
          grad.addColorStop(0, '#1d4ed8')
          grad.addColorStop(0.6, '#2563eb')
          grad.addColorStop(1, '#38bdf8')
        }
        tCtx.fillStyle = grad
        tCtx.globalAlpha = clamp(0.25 + pos * 0.75, 0, 1)
        tCtx.fillRect(tx, ty, fillW + 2, th)
        tCtx.restore()
      }

      // 13 precision hairline ticks inside the track
      const tickCount = 13
      const innerStart = tx + tr * 0.65
      const innerEnd = tx + tw - tr * 0.65
      tCtx.lineCap = 'round'
      for (let i = 0; i < tickCount; i++) {
        const f = i / (tickCount - 1)
        const x = lerp(innerStart, innerEnd, f)
        const isCenter = i === 6
        const halfH = isCenter ? th * 0.24 : th * 0.16
        const isLit = f <= pos + 0.04
        tCtx.strokeStyle = isLit
          ? isDark
            ? 'rgba(224, 242, 254, 0.62)'
            : 'rgba(255, 255, 255, 0.78)'
          : isDark
            ? 'rgba(148, 163, 184, 0.24)'
            : 'rgba(15, 23, 42, 0.16)'
        tCtx.lineWidth = isCenter ? 1.1 : 0.8
        tCtx.beginPath()
        tCtx.moveTo(x, dims.h * 0.5 - halfH)
        tCtx.lineTo(x, dims.h * 0.5 + halfH)
        tCtx.stroke()
      }

      // Hairline recessed inner rim
      drawRoundedRectPath(tCtx, tx + 0.5, ty + 0.5, tw - 1, th - 1, tr - 0.5)
      tCtx.strokeStyle = isDark
        ? 'rgba(148, 163, 184, 0.22)'
        : 'rgba(15, 23, 42, 0.12)'
      tCtx.lineWidth = 1
      tCtx.stroke()
      tCtx.restore()
    }

    // Attempt WebGL2 pipeline; fallback cleanly to Canvas 2D optical glass if unavailable
    const gl = canvas.getContext('webgl2', {
      antialias: false,
      alpha: true,
      premultipliedAlpha: true,
      preserveDrawingBuffer: false,
    })

    let program: WebGLProgram | null = null
    let vs: WebGLShader | null = null
    let fs: WebGLShader | null = null
    let tex: WebGLTexture | null = null
    let contextLost = false

    const initWebGL = (ctxGl: WebGL2RenderingContext): boolean => {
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
      tex = ctxGl.createTexture()
      if (!tex) return false
      ctxGl.bindTexture(ctxGl.TEXTURE_2D, tex)
      ctxGl.pixelStorei(ctxGl.UNPACK_FLIP_Y_WEBGL, true)
      ctxGl.texParameteri(ctxGl.TEXTURE_2D, ctxGl.TEXTURE_MIN_FILTER, ctxGl.LINEAR)
      ctxGl.texParameteri(ctxGl.TEXTURE_2D, ctxGl.TEXTURE_MAG_FILTER, ctxGl.LINEAR)
      ctxGl.texParameteri(ctxGl.TEXTURE_2D, ctxGl.TEXTURE_WRAP_S, ctxGl.CLAMP_TO_EDGE)
      ctxGl.texParameteri(ctxGl.TEXTURE_2D, ctxGl.TEXTURE_WRAP_T, ctxGl.CLAMP_TO_EDGE)
      drawTrack(posRef.current)
      ctxGl.texImage2D(
        ctxGl.TEXTURE_2D,
        0,
        ctxGl.RGBA,
        ctxGl.RGBA,
        ctxGl.UNSIGNED_BYTE,
        trackCanvas,
      )
      return true
    }

    const useWebGL = gl ? initWebGL(gl) : false
    const ctx2d = !useWebGL ? canvas.getContext('2d') : null

    const uRes = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_res') : null
    const uThumbCenter =
      useWebGL && gl && program ? gl.getUniformLocation(program, 'u_thumbCenter') : null
    const uHalfSize =
      useWebGL && gl && program ? gl.getUniformLocation(program, 'u_halfSize') : null
    const uScale = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_scale') : null
    const uLift = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_lift') : null
    const uHover = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_hover') : null
    const uDark = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_dark') : null
    const uTrackTex =
      useWebGL && gl && program ? gl.getUniformLocation(program, 'u_trackTex') : null

    const renderFrame = (pos: number, absV: number, lift: number, hoverVal: number) => {
      drawTrack(pos)
      const th = dims.h - dims.pad * 2
      const baseR = th * 0.44
      const halfW = baseR * (1.0 + 0.24 * absV)
      const halfH = baseR * (1.0 - 0.04 * absV)
      const travelMin = dims.pad + th * 0.5
      const travelMax = dims.w - dims.pad - th * 0.5
      const thumbX = lerp(travelMin, travelMax, clamp(pos, 0, 1))
      const thumbY = dims.h * 0.5

      if (useWebGL && gl && program && tex && !contextLost) {
        gl.viewport(0, 0, pxW, pxH)
        gl.useProgram(program)
        gl.activeTexture(gl.TEXTURE0)
        gl.bindTexture(gl.TEXTURE_2D, tex)
        gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, true)
        gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, gl.RGBA, gl.UNSIGNED_BYTE, trackCanvas)

        gl.uniform1i(uTrackTex, 0)
        gl.uniform2f(uRes, pxW, pxH)
        gl.uniform2f(uThumbCenter, thumbX * dpr, (dims.h - thumbY) * dpr)
        gl.uniform2f(uHalfSize, halfW * dpr, halfH * dpr)
        gl.uniform1f(uScale, dpr)
        gl.uniform1f(uLift, lift)
        gl.uniform1f(uHover, hoverVal)
        gl.uniform1f(uDark, isDark ? 1.0 : 0.0)
        gl.drawArrays(gl.TRIANGLES, 0, 3)
        return
      }

      if (ctx2d) {
        ctx2d.save()
        ctx2d.setTransform(dpr, 0, 0, dpr, 0, 0)
        ctx2d.clearRect(0, 0, dims.w, dims.h)
        ctx2d.drawImage(trackCanvas, 0, 0, dims.w, dims.h)

        // Fallback Canvas 2D optical glass thumb
        ctx2d.save()
        ctx2d.shadowColor = isDark ? 'rgba(2, 6, 23, 0.55)' : 'rgba(15, 23, 42, 0.2)'
        ctx2d.shadowBlur = 4 + lift * 2
        ctx2d.shadowOffsetY = 1.5 + lift
        drawRoundedRectPath(
          ctx2d,
          thumbX - halfW,
          thumbY - halfH,
          halfW * 2,
          halfH * 2,
          halfH,
        )
        const g = ctx2d.createLinearGradient(
          thumbX - halfW,
          thumbY - halfH,
          thumbX + halfW,
          thumbY + halfH,
        )
        if (isDark) {
          g.addColorStop(0, 'rgba(241, 245, 249, 0.94)')
          g.addColorStop(1, 'rgba(186, 230, 253, 0.85)')
        } else {
          g.addColorStop(0, '#ffffff')
          g.addColorStop(1, '#e0f2fe')
        }
        ctx2d.fillStyle = g
        ctx2d.fill()
        ctx2d.restore()

        drawRoundedRectPath(
          ctx2d,
          thumbX - halfW + 0.5,
          thumbY - halfH + 0.5,
          halfW * 2 - 1,
          halfH * 2 - 1,
          halfH - 0.5,
        )
        ctx2d.strokeStyle = 'rgba(255, 255, 255, 0.85)'
        ctx2d.lineWidth = 1
        ctx2d.stroke()
        ctx2d.restore()
      }
    }

    let rafId = 0
    let lastTs = 0
    let disposed = false
    let liftCur = 0
    let hoverCur = 0

    const tick = (ts: number) => {
      if (disposed) return
      rafId = 0
      const dt = lastTs ? (ts - lastTs) / 1000 : 1 / 60
      lastTs = ts

      if (reducedMotion) {
        posRef.current = targetRef.current
        velRef.current = 0
        liftCur = 0
        hoverCur = hoverRef.current
        renderFrame(posRef.current, 0, 0, hoverCur)
        return
      }

      const prev = posRef.current
      const k = draggingRef.current ? 24.0 : 14.5
      posRef.current = lerp(posRef.current, targetRef.current, dampFactor(k, dt))
      const rawV = dt > 1e-4 ? (posRef.current - prev) / dt : 0
      velRef.current = lerp(velRef.current, clamp(rawV * 0.22, -1, 1), dampFactor(16.0, dt))
      hoverCur = lerp(hoverCur, hoverRef.current, dampFactor(11.0, dt))
      const liftTarget = draggingRef.current ? 1 : Math.min(1, Math.abs(velRef.current) + hoverCur * 0.28)
      liftCur = lerp(liftCur, liftTarget, dampFactor(12.0, dt))

      const settled =
        !draggingRef.current &&
        Math.abs(posRef.current - targetRef.current) < 0.0005 &&
        Math.abs(velRef.current) < 0.002 &&
        Math.abs(hoverCur - hoverRef.current) < 0.003 &&
        Math.abs(liftCur - hoverRef.current * 0.28) < 0.004

      if (settled) {
        posRef.current = targetRef.current
        velRef.current = 0
        hoverCur = hoverRef.current
        liftCur = hoverRef.current * 0.28
      }

      renderFrame(posRef.current, Math.abs(velRef.current), liftCur, hoverCur)

      if (!settled) {
        rafId = requestAnimationFrame(tick)
      } else {
        lastTs = 0
      }
    }

    const wake = () => {
      if (disposed) return
      if (reducedMotion) {
        renderFrame(targetRef.current, 0, 0, hoverRef.current)
        return
      }
      if (!rafId) {
        lastTs = 0
        rafId = requestAnimationFrame(tick)
      }
    }

    const onContextLost = (e: Event) => {
      e.preventDefault()
      contextLost = true
      if (rafId) {
        cancelAnimationFrame(rafId)
        rafId = 0
      }
    }
    const onContextRestored = () => {
      contextLost = false
      if (gl) initWebGL(gl)
      wake()
    }

    canvas.addEventListener('webglcontextlost', onContextLost)
    canvas.addEventListener('webglcontextrestored', onContextRestored)

    wakeRef.current = wake
    wake()

    return () => {
      disposed = true
      wakeRef.current = null
      if (rafId) cancelAnimationFrame(rafId)
      canvas.removeEventListener('webglcontextlost', onContextLost)
      canvas.removeEventListener('webglcontextrestored', onContextRestored)
      if (gl && !contextLost) {
        if (tex) gl.deleteTexture(tex)
        if (program) gl.deleteProgram(program)
        if (vs) gl.deleteShader(vs)
        if (fs) gl.deleteShader(fs)
      }
    }
  }, [dims.h, dims.pad, dims.w, mode, reducedMotion])

  const handlePointerDown = (e: ReactPointerEvent<HTMLButtonElement>) => {
    if (disabled) return
    draggingRef.current = true
    dragMovedRef.current = false
    dragStartXRef.current = e.clientX
    e.currentTarget.setPointerCapture(e.pointerId)
    wakeRef.current?.()
  }

  const handlePointerMove = (e: ReactPointerEvent<HTMLButtonElement>) => {
    if (!draggingRef.current || disabled || !btnRef.current) return
    if (Math.abs(e.clientX - dragStartXRef.current) > 4) {
      dragMovedRef.current = true
    }
    if (!dragMovedRef.current) return
    const rect = btnRef.current.getBoundingClientRect()
    const pad = dims.pad + (dims.h - dims.pad * 2) * 0.5
    const rel = (e.clientX - rect.left - pad) / Math.max(1, rect.width - pad * 2)
    targetRef.current = clamp(rel, 0, 1)
    wakeRef.current?.()
  }

  const finishDrag = (e: ReactPointerEvent<HTMLButtonElement>) => {
    if (!draggingRef.current) return
    draggingRef.current = false
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId)
    }
    if (dragMovedRef.current) {
      suppressClickRef.current = true
      const next = targetRef.current >= 0.5
      targetRef.current = next ? 1 : 0
      if (next !== checkedRef.current) {
        onChangeRef.current?.(next)
      }
    } else {
      targetRef.current = checkedRef.current ? 1 : 0
    }
    wakeRef.current?.()
  }

  const handleClick = () => {
    if (disabled) return
    if (suppressClickRef.current) {
      suppressClickRef.current = false
      return
    }
    onChange?.(!checked)
  }

  return (
    <button
      ref={btnRef}
      id={id}
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel}
      disabled={disabled}
      className={['dinggao-fluid-toggle', className].filter(Boolean).join(' ')}
      style={{ width: dims.w, height: dims.h }}
      onClick={handleClick}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={finishDrag}
      onPointerCancel={finishDrag}
      onPointerEnter={() => {
        hoverRef.current = 1
        wakeRef.current?.()
      }}
      onPointerLeave={() => {
        hoverRef.current = 0
        wakeRef.current?.()
      }}
    >
      <canvas ref={canvasRef} className="dinggao-fluid-toggle-canvas" aria-hidden="true" />
    </button>
  )
}
