import { useEffect, useRef } from 'react'
import type { PointerEvent as ReactPointerEvent } from 'react'
import { useThemeMode } from '@/theme/ThemeContext'
import {
  SANS_FONT,
  TWO_PI,
  clamp,
  dampFactor,
  getCappedDpr,
  lerp,
} from './motion-math'
import { usePrefersReducedMotion } from './usePrefersReducedMotion'

export type LiquidPillStatus = 'idle' | 'loading' | 'success'

export interface LiquidActionPillProps {
  /** Idle label (e.g. "保存"). */
  label: string
  /** Label shown during success confirmation morph (e.g. "已保存"). */
  successLabel?: string
  /** Visual state driving the liquid capsule width morph & icon choreography. */
  status?: LiquidPillStatus
  disabled?: boolean
  width?: number
  height?: number
  onClick?: () => void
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

uniform sampler2D u_tex;
uniform vec2 u_res;
uniform vec2 u_center;
uniform vec2 u_halfSize;
uniform vec2 u_lightDir;
uniform float u_lift;
uniform float u_sheen;
uniform float u_scale;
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
  vec2 p = px - u_center;
  float r = min(u_halfSize.x, u_halfSize.y);
  float halfLen = max(0.0, u_halfSize.x - r);
  float d = sdRoundedBox(p, u_halfSize, r);

  // Soft velocity/press-coupled drop shadow
  vec2 shShift = vec2(0.5 * u_scale, -(3.0 + u_lift * 2.5) * u_scale);
  float dSh = sdRoundedBox(p - shShift, u_halfSize * 0.99, r * 0.99);
  float shA = smoothstep(8.0 * u_scale, -1.0 * u_scale, dSh) * (u_dark > 0.5 ? 0.36 : 0.16);
  vec3 shCol = mix(vec3(0.07, 0.16, 0.36), vec3(0.01, 0.02, 0.05), u_dark);

  float mask = smoothstep(1.0, -1.0, d);
  if (mask <= 0.001) {
    fragColor = vec4(shCol * shA, shA);
    return;
  }

  vec2 grad = gradCapsule(p, halfLen);
  float bezelW = max(1.0, r * 0.72);
  float edgeT = clamp(1.0 + d / bezelW, 0.0, 1.0);

  // Convex capsule bezel refraction + restrained RGB dispersion (1.12 / 1.00 / 0.88)
  float rimProfile = pow(edgeT, 2.05);
  vec2 rimRefract = -grad * rimProfile * (7.5 * u_scale) / u_res;
  vec2 coreMag = -p * 0.045 / u_res;
  vec2 baseDisp = rimRefract + coreMag;

  vec2 uvR = clamp(v_uv + baseDisp * 1.12, 0.002, 0.998);
  vec2 uvG = clamp(v_uv + baseDisp * 1.00, 0.002, 0.998);
  vec2 uvB = clamp(v_uv + baseDisp * 0.88, 0.002, 0.998);

  vec4 sR = texture(u_tex, uvR);
  vec4 sG = texture(u_tex, uvG);
  vec4 sB = texture(u_tex, uvB);

  vec3 glassFill = mix(
    vec3(0.95, 0.97, 1.0),
    vec3(0.09, 0.12, 0.22),
    u_dark
  );
  vec3 refracted = vec3(
    mix(glassFill.r, sR.r, sR.a),
    mix(glassFill.g, sG.g, sG.a),
    mix(glassFill.b, sB.b, sB.a)
  );

  // Upper crescent dome highlight
  float topSheen = pow(clamp(p.y / max(r, 1.0), 0.0, 1.0), 2.5) * smoothstep(0.0, 0.6, edgeT);
  vec3 glass = refracted + vec3(0.94, 0.98, 1.0) * topSheen * (u_dark > 0.5 ? 0.16 : 0.24);

  // Dual opposing Fresnel rims tracking pointer light direction
  float rimBand = pow(edgeT, 3.0);
  vec2 dirA = normalize(u_lightDir);
  vec2 dirB = -dirA;
  float fresnelA = pow(max(0.0, dot(grad, dirA)), 1.5) * rimBand;
  float fresnelB = pow(max(0.0, dot(grad, dirB)), 1.85) * rimBand;

  glass = mix(glass, vec3(0.99, 0.995, 1.0), clamp(fresnelA * (0.85 + u_sheen * 0.15), 0.0, 1.0));
  glass += vec3(0.220, 0.741, 0.973) * fresnelB * ((u_dark > 0.5 ? 0.68 : 0.45) + u_sheen * 0.2);

  // Crisp 1px optical contour
  float contour = smoothstep(0.86, 0.99, edgeT);
  glass = mix(glass, mix(vec3(0.15, 0.39, 0.92), vec3(0.73, 0.9, 0.99), u_dark), contour * 0.32);

  vec3 outRgb = mix(shCol, glass, mask);
  float outA = max(shA, mask);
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

function drawPillPath(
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
 * WebGL2 Liquid Glass Morphing Action Pill (ported from Dinggao 11-liquid-pill MIT).
 * Morphs width smoothly between full pill (idle) -> compact orbital spinner orb (loading) ->
 * checkmark confirmation pill (success), with pointer-tracked specular light and Canvas 2D fallback.
 */
export default function LiquidActionPill({
  label,
  successLabel,
  status = 'idle',
  disabled = false,
  width = 148,
  height = 40,
  onClick,
  ariaLabel,
  className,
}: LiquidActionPillProps) {
  const { mode } = useThemeMode()
  const reducedMotion = usePrefersReducedMotion()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const pad = 6
  const canvasW = width + pad * 2
  const canvasH = height + pad * 2

  const statusRef = useRef<LiquidPillStatus>(status)
  const labelRef = useRef(label)
  const successLabelRef = useRef(successLabel ?? label)
  const hoverTargetRef = useRef(0)
  const pressedTargetRef = useRef(0)
  const lightTargetRef = useRef({ x: -0.62, y: 0.78 })
  const checkProgRef = useRef(status === 'success' ? 1 : 0)
  const wakeRef = useRef<(() => void) | null>(null)

  useEffect(() => {
    const prev = statusRef.current
    statusRef.current = status
    labelRef.current = label
    successLabelRef.current = successLabel ?? label
    if (status === 'success' && prev !== 'success') {
      checkProgRef.current = reducedMotion ? 1 : 0
    } else if (status !== 'success') {
      checkProgRef.current = 0
    }
    wakeRef.current?.()
  }, [label, reducedMotion, status, successLabel])

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const isDark = mode === 'dark'
    const dpr = getCappedDpr()
    const pxW = Math.max(1, Math.round(canvasW * dpr))
    const pxH = Math.max(1, Math.round(canvasH * dpr))
    canvas.width = pxW
    canvas.height = pxH

    const offCanvas = document.createElement('canvas')
    offCanvas.width = pxW
    offCanvas.height = pxH
    const offCtx = offCanvas.getContext('2d')
    if (!offCtx) return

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
      ctxGl.texImage2D(ctxGl.TEXTURE_2D, 0, ctxGl.RGBA, ctxGl.RGBA, ctxGl.UNSIGNED_BYTE, offCanvas)
      return true
    }

    const useWebGL = gl ? initWebGL(gl) : false
    const ctx2d = !useWebGL ? canvas.getContext('2d') : null

    const uTex = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_tex') : null
    const uRes = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_res') : null
    const uCenter = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_center') : null
    const uHalfSize = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_halfSize') : null
    const uLightDir = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_lightDir') : null
    const uLift = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_lift') : null
    const uSheen = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_sheen') : null
    const uScale = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_scale') : null
    const uDark = useWebGL && gl && program ? gl.getUniformLocation(program, 'u_dark') : null

    const baseHalfW = width * 0.5
    const baseHalfH = height * 0.5
    const orbHalfW = baseHalfH * 1.06

    let curHalfW = statusRef.current === 'loading' ? orbHalfW : baseHalfW
    let curHover = 0
    let curPress = 0
    let curLX = -0.62
    let curLY = 0.78
    let spinAngle = 0
    let rafId = 0
    let lastTs = 0
    let disposed = false

    const drawContentTexture = (halfW: number, st: LiquidPillStatus, spin: number, chk: number) => {
      offCtx.save()
      offCtx.setTransform(dpr, 0, 0, dpr, 0, 0)
      offCtx.clearRect(0, 0, canvasW, canvasH)

      const cx = canvasW * 0.5
      const cy = canvasH * 0.5

      // Pill body substrate
      drawPillPath(offCtx, cx - halfW, cy - baseHalfH, halfW * 2, baseHalfH * 2, baseHalfH)
      const bgGrad = offCtx.createLinearGradient(cx - halfW, cy - baseHalfH, cx + halfW, cy + baseHalfH)
      if (st === 'success') {
        if (isDark) {
          bgGrad.addColorStop(0, 'rgba(6, 78, 59, 0.92)')
          bgGrad.addColorStop(1, 'rgba(15, 23, 42, 0.95)')
        } else {
          bgGrad.addColorStop(0, '#ecfdf5')
          bgGrad.addColorStop(1, '#d1fae5')
        }
      } else if (isDark) {
        bgGrad.addColorStop(0, 'rgba(55, 48, 163, 0.94)')
        bgGrad.addColorStop(0.55, 'rgba(37, 99, 235, 0.92)')
        bgGrad.addColorStop(1, 'rgba(14, 116, 144, 0.9)')
      } else {
        bgGrad.addColorStop(0, '#2563eb')
        bgGrad.addColorStop(0.6, '#1d4ed8')
        bgGrad.addColorStop(1, '#0284c7')
      }
      offCtx.fillStyle = bgGrad
      offCtx.fill()

      const inkColor = st === 'success' && !isDark ? '#065f46' : '#f8fafc'

      if (st === 'loading') {
        const ringR = baseHalfH * 0.44
        offCtx.strokeStyle = 'rgba(255, 255, 255, 0.22)'
        offCtx.lineWidth = 2.1
        offCtx.beginPath()
        offCtx.arc(cx, cy, ringR, 0, TWO_PI)
        offCtx.stroke()

        offCtx.strokeStyle = '#bae6fd'
        offCtx.lineWidth = 2.3
        offCtx.lineCap = 'round'
        offCtx.beginPath()
        offCtx.arc(cx, cy, ringR, spin, spin + Math.PI * 1.15)
        offCtx.stroke()
      } else if (st === 'success') {
        const text = successLabelRef.current
        offCtx.font = `600 13.5px ${SANS_FONT}`
        const textW = offCtx.measureText(text).width
        const iconW = 16
        const gap = 7
        const groupStart = cx - (iconW + gap + textW) * 0.5
        const ix = groupStart + 8

        offCtx.strokeStyle = isDark ? '#34d399' : '#059669'
        offCtx.lineWidth = 2.2
        offCtx.lineCap = 'round'
        offCtx.lineJoin = 'round'
        offCtx.beginPath()
        const p1 = clamp(chk * 2.0, 0, 1)
        const p2 = clamp(chk * 2.0 - 1.0, 0, 1)
        offCtx.moveTo(ix - 5.2, cy + 0.4)
        offCtx.lineTo(lerp(ix - 5.2, ix - 1.2, p1), lerp(cy + 0.4, cy + 4.4, p1))
        if (p2 > 0) {
          offCtx.lineTo(lerp(ix - 1.2, ix + 6.4, p2), lerp(cy + 4.4, cy - 4.6, p2))
        }
        offCtx.stroke()

        offCtx.fillStyle = inkColor
        offCtx.textAlign = 'left'
        offCtx.textBaseline = 'middle'
        offCtx.fillText(text, groupStart + iconW + gap, cy + 0.5)
      } else {
        const text = labelRef.current
        offCtx.font = `600 13.5px ${SANS_FONT}`
        const textW = offCtx.measureText(text).width
        const dotW = 6
        const gap = 8
        const groupStart = cx - (dotW + gap + textW) * 0.5

        // Subtle luminous indicator dot
        offCtx.fillStyle = '#bae6fd'
        offCtx.beginPath()
        offCtx.arc(groupStart + 3, cy, 2.6, 0, TWO_PI)
        offCtx.fill()

        offCtx.fillStyle = inkColor
        offCtx.textAlign = 'left'
        offCtx.textBaseline = 'middle'
        offCtx.fillText(text, groupStart + dotW + gap, cy + 0.5)
      }

      offCtx.restore()
    }

    const renderFrame = (halfW: number, lift: number, sheen: number) => {
      const st = statusRef.current
      drawContentTexture(halfW, st, spinAngle, checkProgRef.current)

      if (useWebGL && gl && program && tex && !contextLost) {
        gl.viewport(0, 0, pxW, pxH)
        gl.useProgram(program)
        gl.activeTexture(gl.TEXTURE0)
        gl.bindTexture(gl.TEXTURE_2D, tex)
        gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, true)
        gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, gl.RGBA, gl.UNSIGNED_BYTE, offCanvas)

        gl.uniform1i(uTex, 0)
        gl.uniform2f(uRes, pxW, pxH)
        gl.uniform2f(uCenter, canvasW * 0.5 * dpr, canvasH * 0.5 * dpr)
        gl.uniform2f(uHalfSize, halfW * dpr, (baseHalfH * (1 - curPress * 0.045)) * dpr)
        gl.uniform2f(uLightDir, curLX, curLY)
        gl.uniform1f(uLift, lift)
        gl.uniform1f(uSheen, sheen)
        gl.uniform1f(uScale, dpr)
        gl.uniform1f(uDark, isDark ? 1.0 : 0.0)
        gl.drawArrays(gl.TRIANGLES, 0, 3)
        return
      }

      if (ctx2d) {
        ctx2d.save()
        ctx2d.setTransform(dpr, 0, 0, dpr, 0, 0)
        ctx2d.clearRect(0, 0, canvasW, canvasH)
        ctx2d.drawImage(offCanvas, 0, 0, canvasW, canvasH)
        drawPillPath(
          ctx2d,
          canvasW * 0.5 - halfW + 0.5,
          canvasH * 0.5 - baseHalfH + 0.5,
          halfW * 2 - 1,
          baseHalfH * 2 - 1,
          baseHalfH - 0.5,
        )
        ctx2d.strokeStyle = 'rgba(255, 255, 255, 0.35)'
        ctx2d.lineWidth = 1
        ctx2d.stroke()
        ctx2d.restore()
      }
    }

    const tick = (ts: number) => {
      if (disposed) return
      rafId = 0
      const dt = lastTs ? Math.min((ts - lastTs) / 1000, 0.05) : 1 / 60
      lastTs = ts

      const st = statusRef.current
      const targetHalfW = st === 'loading' ? orbHalfW : baseHalfW

      if (reducedMotion) {
        curHalfW = targetHalfW
        curHover = hoverTargetRef.current
        curPress = pressedTargetRef.current
        curLX = -0.62
        curLY = 0.78
        if (st === 'success') checkProgRef.current = 1
        renderFrame(curHalfW, 0, curHover)
        return
      }

      curHalfW = lerp(curHalfW, targetHalfW, dampFactor(11.5, dt))
      curHover = lerp(curHover, hoverTargetRef.current, dampFactor(10.0, dt))
      curPress = lerp(curPress, pressedTargetRef.current, dampFactor(18.0, dt))
      curLX = lerp(curLX, lightTargetRef.current.x, dampFactor(9.0, dt))
      curLY = lerp(curLY, lightTargetRef.current.y, dampFactor(9.0, dt))

      if (st === 'loading') {
        spinAngle = (spinAngle + dt * 5.2) % TWO_PI
      } else if (st === 'success' && checkProgRef.current < 1) {
        checkProgRef.current = Math.min(1, checkProgRef.current + dt * 2.8)
      }

      const settled =
        st !== 'loading' &&
        (st !== 'success' || checkProgRef.current >= 1) &&
        Math.abs(curHalfW - targetHalfW) < 0.15 &&
        Math.abs(curHover - hoverTargetRef.current) < 0.004 &&
        Math.abs(curPress - pressedTargetRef.current) < 0.004 &&
        Math.abs(curLX - lightTargetRef.current.x) < 0.005 &&
        Math.abs(curLY - lightTargetRef.current.y) < 0.005

      if (settled) {
        curHalfW = targetHalfW
        curHover = hoverTargetRef.current
        curPress = pressedTargetRef.current
        curLX = lightTargetRef.current.x
        curLY = lightTargetRef.current.y
      }

      renderFrame(curHalfW, Math.max(0, curHover * 0.45 - curPress * 0.35), curHover)

      if (!settled) {
        rafId = requestAnimationFrame(tick)
      } else {
        lastTs = 0
      }
    }

    const wake = () => {
      if (disposed) return
      if (reducedMotion) {
        renderFrame(statusRef.current === 'loading' ? orbHalfW : baseHalfW, 0, hoverTargetRef.current)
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

    let fontsActive = true
    document.fonts?.ready.then(() => {
      if (fontsActive && !disposed) wake()
    })

    return () => {
      disposed = true
      fontsActive = false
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
  }, [canvasH, canvasW, height, mode, reducedMotion, width])

  const handlePointerMove = (e: ReactPointerEvent<HTMLButtonElement>) => {
    const rect = e.currentTarget.getBoundingClientRect()
    const nx = ((e.clientX - rect.left) / Math.max(1, rect.width)) * 2 - 1
    const ny = 1 - ((e.clientY - rect.top) / Math.max(1, rect.height)) * 2
    const len = Math.hypot(nx, ny)
    if (len > 0.05) {
      lightTargetRef.current = { x: nx / len, y: ny / len }
      wakeRef.current?.()
    }
  }

  return (
    <button
      type="button"
      disabled={disabled || status === 'loading'}
      aria-busy={status === 'loading'}
      aria-label={ariaLabel ?? (status === 'success' ? successLabel ?? label : label)}
      className={['dinggao-liquid-pill-btn', className].filter(Boolean).join(' ')}
      style={{ width: canvasW, height: canvasH }}
      onClick={onClick}
      onPointerMove={handlePointerMove}
      onPointerEnter={() => {
        hoverTargetRef.current = 1
        wakeRef.current?.()
      }}
      onPointerLeave={() => {
        hoverTargetRef.current = 0
        pressedTargetRef.current = 0
        lightTargetRef.current = { x: -0.62, y: 0.78 }
        wakeRef.current?.()
      }}
      onPointerDown={() => {
        pressedTargetRef.current = 1
        wakeRef.current?.()
      }}
      onPointerUp={() => {
        pressedTargetRef.current = 0
        wakeRef.current?.()
      }}
    >
      <canvas ref={canvasRef} className="dinggao-liquid-pill-canvas" aria-hidden="true" data-glass-skip="" />
    </button>
  )
}
