export const SANS_FONT =
  "'Inter', -apple-system, BlinkMacSystemFont, 'SF Pro Display', 'Segoe UI', Roboto, 'Helvetica Neue', sans-serif"

export const MONO_FONT =
  "'SF Mono', 'JetBrains Mono', ui-monospace, Menlo, Monaco, Consolas, monospace"

export const TWO_PI = Math.PI * 2

export function getCappedDpr(): number {
  if (typeof window === 'undefined') return 1
  return Math.min(window.devicePixelRatio || 1, 2)
}

export function clamp(v: number, lo: number, hi: number): number {
  return v < lo ? lo : v > hi ? hi : v
}

export function lerp(a: number, b: number, t: number): number {
  return a + (b - a) * t
}

/** C2-continuous quintic smoothstep (zero 1st & 2nd derivative at endpoints). */
export function smootherstep(t: number): number {
  const x = clamp(t, 0, 1)
  return x * x * x * (x * (x * 6 - 15) + 10)
}

/** Gentle quintic spring with restrained overshoot (0.055–0.065). */
export function springQuint(t: number, overshoot = 0.06): number {
  const x = clamp(t, 0, 1)
  const s = smootherstep(x)
  const bump = Math.sin(x * Math.PI) * Math.sin(x * Math.PI * 2) * overshoot * (1 - x)
  return s + bump
}

/** Frame-rate-independent exponential damping factor with 50ms dt cap. */
export function dampFactor(k: number, dt: number): number {
  return 1 - Math.exp(-k * Math.min(Math.max(dt, 0), 0.05))
}

/** Wrap a periodic parameter u into [0, 1). */
export function wrapUnit(u: number): number {
  return ((u % 1) + 1) % 1
}

/** Shortest signed delta on the unit circle [0, 1). */
export function shortestUnitDelta(from: number, to: number): number {
  let d = wrapUnit(to) - wrapUnit(from)
  if (d > 0.5) d -= 1
  if (d < -0.5) d += 1
  return d
}

export interface PerimeterPoint {
  x: number
  y: number
}

/**
 * Exact arc-length parameterization of a rounded rectangle perimeter for u in [0, 1).
 * Starts at the top edge moving clockwise.
 */
export function sampleRoundedRectPerimeter(
  x: number,
  y: number,
  w: number,
  h: number,
  r: number,
  u: number,
): PerimeterPoint {
  const rad = clamp(r, 0, Math.min(w, h) * 0.5)
  const sw = Math.max(0, w - 2 * rad)
  const sh = Math.max(0, h - 2 * rad)
  const arc = Math.PI * 0.5 * rad
  const perim = 2 * (sw + sh) + 4 * arc
  if (perim <= 1e-4) return { x, y }

  let d = wrapUnit(u) * perim

  // 1. Top straight
  if (d <= sw) return { x: x + rad + d, y }
  d -= sw

  // 2. Top-right arc (-PI/2 -> 0)
  if (d <= arc && rad > 0) {
    const a = -Math.PI * 0.5 + (d / arc) * Math.PI * 0.5
    return { x: x + w - rad + Math.cos(a) * rad, y: y + rad + Math.sin(a) * rad }
  }
  d -= arc

  // 3. Right straight
  if (d <= sh) return { x: x + w, y: y + rad + d }
  d -= sh

  // 4. Bottom-right arc (0 -> PI/2)
  if (d <= arc && rad > 0) {
    const a = (d / arc) * Math.PI * 0.5
    return { x: x + w - rad + Math.cos(a) * rad, y: y + h - rad + Math.sin(a) * rad }
  }
  d -= arc

  // 5. Bottom straight
  if (d <= sw) return { x: x + w - rad - d, y: y + h }
  d -= sw

  // 6. Bottom-left arc (PI/2 -> PI)
  if (d <= arc && rad > 0) {
    const a = Math.PI * 0.5 + (d / arc) * Math.PI * 0.5
    return { x: x + rad + Math.cos(a) * rad, y: y + h - rad + Math.sin(a) * rad }
  }
  d -= arc

  // 7. Left straight
  if (d <= sh) return { x, y: y + h - rad - d }
  d -= sh

  // 8. Top-left arc (PI -> 3*PI/2)
  if (rad > 0) {
    const a = Math.PI + clamp(d / arc, 0, 1) * Math.PI * 0.5
    return { x: x + rad + Math.cos(a) * rad, y: y + rad + Math.sin(a) * rad }
  }
  return { x, y }
}

/** Map a ray angle (radians from center) to approximate perimeter parameter u in [0, 1). */
export function angleToPerimeterU(
  angleRad: number,
  w: number,
  h: number,
  r: number,
): number {
  const rad = clamp(r, 0, Math.min(w, h) * 0.5)
  const sw = Math.max(0, w - 2 * rad)
  const sh = Math.max(0, h - 2 * rad)
  const arc = Math.PI * 0.5 * rad
  const perim = 2 * (sw + sh) + 4 * arc
  if (perim <= 1e-4) return 0

  const hw = w * 0.5
  const hh = h * 0.5
  const dx = Math.cos(angleRad)
  const dy = Math.sin(angleRad)
  const tx = Math.abs(dx) > 1e-6 ? hw / Math.abs(dx) : Infinity
  const ty = Math.abs(dy) > 1e-6 ? hh / Math.abs(dy) : Infinity
  const t = Math.min(tx, ty)
  const px = dx * t
  const py = dy * t

  // Project onto the nearest edge segment along clockwise perimeter starting at top-left end
  let dist = 0
  if (Math.abs(py + hh) < 1e-2) {
    // Top edge
    dist = clamp(px + hw - rad, 0, sw)
  } else if (Math.abs(px - hw) < 1e-2) {
    // Right edge
    dist = sw + arc + clamp(py + hh - rad, 0, sh)
  } else if (Math.abs(py - hh) < 1e-2) {
    // Bottom edge
    dist = sw + arc + sh + arc + clamp(hw - px - rad, 0, sw)
  } else {
    // Left edge
    dist = 2 * sw + 3 * arc + sh + clamp(hh - py - rad, 0, sh)
  }
  return wrapUnit(dist / perim)
}

/** Draw centered uppercase text with explicit letter-spacing (tracking) on Canvas 2D. */
export function drawTrackedText(
  ctx: CanvasRenderingContext2D,
  text: string,
  cx: number,
  y: number,
  tracking: number,
): void {
  const chars = Array.from(text)
  if (chars.length === 0) return
  const widths = chars.map((ch) => ctx.measureText(ch).width)
  const totalW =
    widths.reduce((sum, w) => sum + w, 0) + tracking * Math.max(0, chars.length - 1)
  let x = cx - totalW * 0.5
  const prevAlign = ctx.textAlign
  ctx.textAlign = 'left'
  for (let i = 0; i < chars.length; i++) {
    ctx.fillText(chars[i], x, y)
    x += widths[i] + tracking
  }
  ctx.textAlign = prevAlign
}
