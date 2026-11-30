import test from 'node:test'
import assert from 'node:assert/strict'
import { dashboardServices, metricAxis, metricNumber, replayMarkers, replayMetric, sampleRuns } from '../src/pages/monitor/gateway/dashboard-data.ts'

test('small positive traffic stays distinct from zero on axes and values', () => {
  assert.notEqual(metricNumber(0.00042), metricNumber(0))
  assert.equal(new Set([0, 0.00021, 0.00042].map(metricAxis)).size, 3)
  assert.equal(metricNumber(null), '—')
  assert.equal(metricNumber(Number.NaN), '—')
})

test('stroke and fill runs end at missing samples, preserving zeros and isolated points', () => {
  assert.deepEqual(sampleRuns([null, 0, 0.0002, null, NaN, 0, null]), [
    [{ index: 1, value: 0 }, { index: 2, value: 0.0002 }],
    [{ index: 5, value: 0 }],
  ])
  assert.deepEqual(sampleRuns([null, null]), [])
})

test('only service 5xx and P99 events open incident replays', () => {
  assert.equal(replayMetric('gateway.service.error_percent'), 'error_percent')
  assert.equal(replayMetric('gateway.service.p99_ms'), 'p99_ms')
  assert.equal(replayMetric('gateway.service.unavailable'), undefined)
  assert.equal(replayMetric('gateway.policy.failed'), undefined)
})

test('markers retain the exact event time and value even between samples', () => {
  const start = Date.parse('2026-11-28T23:30:00Z'), end = start + 3600000
  const firing = { id: 71, created_at: '2026-11-29T00:00:00.125Z', value: 1500, threshold: 1000 }
  const resolved = { id: 73, created_at: '2026-11-29T00:30:00Z', value: 0, threshold: 1000 }
  const [trigger, recovery] = replayMarkers(firing, resolved, start, end)
  assert.equal(trigger.fraction, (1800000 + 125) / 3600000)
  assert.equal(trigger.event, firing)
  assert.equal(recovery.fraction, 1)
  assert.equal(recovery.event, resolved)
  assert.deepEqual(replayMarkers(firing, null, start, end), [trigger])
  const late = { ...resolved, created_at: '2026-11-29T00:30:00.001Z' }
  assert.deepEqual(replayMarkers(firing, late, start, end), [trigger])
})

const route = (fields = {}) => ({ router: 'auth', service: 'auth@swarm', managed: false, status: 'enabled', instances: 2, healthy_instances: 2, ...fields })
test('shared routers count a service once, excluding policy and internal routes', () => {
  const result = dashboardServices([route(), route({ router: 'auth-https' }), route({ managed: true, service: 'policy@swarm' }), route({ service: 'api@internal' })])
  assert.deepEqual(result, [{ name: 'auth@swarm', instances: 2, healthy: 2, state: 'healthy' }])
})
test('no topology is unknown, partial backends are degraded, unavailable services sort first', () => {
  const result = dashboardServices([route(), route({ service: 'empty@swarm', instances: 0, healthy_instances: 0 }), route({ service: 'partial@swarm', healthy_instances: 1 }), route({ service: 'down@swarm', healthy_instances: 0 })])
  assert.deepEqual(result.map((s) => s.state), ['down', 'degraded', 'unknown', 'healthy'])
  assert.deepEqual(dashboardServices([]), [])
})
