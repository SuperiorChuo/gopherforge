import test from 'node:test'
import assert from 'node:assert/strict'
import {
  clamp,
  dampFactor,
  smootherstep,
  springQuint,
  shortestUnitDelta,
  sampleRoundedRectPerimeter,
} from '../src/components/dinggao/motion-math.ts'

test('smootherstep endpoints and symmetry', () => {
  assert.equal(smootherstep(-1), 0)
  assert.equal(smootherstep(0), 0)
  assert.equal(smootherstep(0.5), 0.5)
  assert.equal(smootherstep(1), 1)
  assert.equal(smootherstep(2), 1)
})

test('springQuint reaches endpoints with subtle restrained overshoot', () => {
  assert.equal(springQuint(0), 0)
  assert.equal(springQuint(1), 1)
  const mid = springQuint(0.35, 0.06)
  assert.ok(mid > 0 && mid < 1)
})

test('dampFactor is monotonic, bounded, and caps large dt spikes', () => {
  assert.equal(dampFactor(10, 0), 0)
  const d16 = dampFactor(10, 1 / 60)
  const d33 = dampFactor(10, 1 / 30)
  assert.ok(d16 > 0 && d16 < d33 && d33 < 1)
  // Large frame drop (e.g. background tab) is clamped at 50ms
  assert.equal(dampFactor(10, 2.0), dampFactor(10, 0.05))
})

test('shortestUnitDelta wraps smoothly across 0/1 seam', () => {
  assert.ok(Math.abs(shortestUnitDelta(0.95, 0.05) - 0.1) < 1e-9)
  assert.ok(Math.abs(shortestUnitDelta(0.05, 0.95) - -0.1) < 1e-9)
})

test('sampleRoundedRectPerimeter stays strictly on bounds and closes loop', () => {
  const w = 200
  const h = 80
  const r = 16
  const p0 = sampleRoundedRectPerimeter(0, 0, w, h, r, 0)
  const p1 = sampleRoundedRectPerimeter(0, 0, w, h, r, 1)
  assert.ok(Math.abs(p0.x - p1.x) < 1e-6 && Math.abs(p0.y - p1.y) < 1e-6)
  for (let i = 0; i < 40; i++) {
    const p = sampleRoundedRectPerimeter(0, 0, w, h, r, i / 40)
    assert.ok(p.x >= -1e-6 && p.x <= w + 1e-6, `x out of bounds: ${p.x}`)
    assert.ok(p.y >= -1e-6 && p.y <= h + 1e-6, `y out of bounds: ${p.y}`)
  }
  assert.equal(clamp(120, 0, 100), 100)
})
