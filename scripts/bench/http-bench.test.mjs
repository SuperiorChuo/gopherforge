import assert from 'node:assert/strict'
import { execFile } from 'node:child_process'
import http from 'node:http'
import { promisify } from 'node:util'
import { gzipSync } from 'node:zlib'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  evaluateSlo,
  formatMarkdownTable,
  parseArgs,
  parseDurationMs,
  percentile,
  runBenchmarkSuite,
  summarizeLatencies,
} from './http-bench.mjs'

const execFileAsync = promisify(execFile)
const CLI_PATH = fileURLToPath(new URL('./http-bench.mjs', import.meta.url))

function startEphemeralServer(handler) {
  return new Promise((resolve, reject) => {
    const server = http.createServer(handler)
    server.on('error', reject)
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address()
      resolve({
        baseUrl: `http://127.0.0.1:${addr.port}`,
        close: () => new Promise((done) => server.close(() => done())),
      })
    })
  })
}

test('percentile and summarizeLatencies compute deterministic nearest-rank stats', () => {
  assert.equal(percentile([], 95), 0)
  assert.equal(percentile([42], 50), 42)
  assert.equal(percentile([42], 99), 42)

  const samples = Array.from({ length: 100 }, (_, idx) => idx + 1)
  const summary = summarizeLatencies(samples)
  assert.equal(summary.count, 100)
  assert.equal(summary.minMs, 1)
  assert.equal(summary.meanMs, 50.5)
  assert.equal(summary.p50Ms, 50)
  assert.equal(summary.p90Ms, 90)
  assert.equal(summary.p95Ms, 95)
  assert.equal(summary.p99Ms, 99)
  assert.equal(summary.maxMs, 100)
})

test('parseDurationMs and parseArgs validate options accurately', () => {
  assert.equal(parseDurationMs('5'), 5000)
  assert.equal(parseDurationMs('2.5s'), 2500)
  assert.equal(parseDurationMs('250ms'), 250)
  assert.throws(() => parseDurationMs('invalid'))

  const opts = parseArgs([
    '--base-url', 'http://127.0.0.1:18100',
    '--concurrency', '10,20',
    '--duration', '3s',
    '--warmup', '0',
    '--endpoints', '/a,/b',
    '--rps', '80',
    '--header', 'Accept-Encoding: gzip',
    '--p95-slo-ms', '100',
    '--error-rate-max', '0.02',
    '--format', 'json',
  ])
  assert.equal(opts.baseUrl, 'http://127.0.0.1:18100')
  assert.deepEqual(opts.concurrencies, [10, 20])
  assert.equal(opts.durationMs, 3000)
  assert.equal(opts.warmupMs, 0)
  assert.equal(opts.rps, 80)
  assert.deepEqual(opts.endpoints, ['/a', '/b'])
  assert.equal(opts.headers['Accept-Encoding'], 'gzip')
  assert.equal(opts.p95SloMs, 100)
  assert.equal(opts.errorRateMax, 0.02)
  assert.equal(opts.format, 'json')
})

test('evaluateSlo distinguishes pass vs latency and error-rate breaches', () => {
  const healthy = {
    totalRequests: 200,
    errorRate: 0,
    latency: { p95Ms: 42.5, p99Ms: 75.2 },
  }
  assert.deepEqual(evaluateSlo(healthy, { p95SloMs: 100, p99SloMs: 200, errorRateMax: 0.01 }), {
    passed: true,
    violations: [],
  })

  const slowAndErrored = {
    totalRequests: 200,
    errorRate: 0.05,
    latency: { p95Ms: 180.5, p99Ms: 310.0 },
  }
  const verdict = evaluateSlo(slowAndErrored, { p95SloMs: 100, p99SloMs: 200, errorRateMax: 0.01 })
  assert.equal(verdict.passed, false)
  assert.equal(verdict.violations.length, 3)
})

test('runBenchmarkSuite measures fast local HTTP server and gzip headers', async () => {
  const gzipBody = gzipSync(Buffer.from('<html><body>GopherForge static asset</body></html>'))
  const srv = await startEphemeralServer((req, res) => {
    if (req.url === '/health') {
      res.writeHead(200, { 'Content-Type': 'application/json' })
      res.end('{"status":"ok"}')
      return
    }
    if (req.url === '/gzip') {
      res.writeHead(200, { 'Content-Type': 'text/html', 'Content-Encoding': 'gzip' })
      res.end(gzipBody)
      return
    }
    res.writeHead(404)
    res.end('not found')
  })

  try {
    const report = await runBenchmarkSuite({
      baseUrl: srv.baseUrl,
      concurrencies: [4],
      durationMs: 250,
      warmupMs: 50,
      timeoutMs: 2000,
      endpoints: ['/health', '/gzip'],
      headers: { 'Accept-Encoding': 'gzip' },
      p95SloMs: 200,
      p99SloMs: null,
      errorRateMax: 0.01,
    })

    assert.equal(report.passed, true)
    assert.equal(report.results.length, 2)
    for (const r of report.results) {
      assert.ok(r.totalRequests > 10, `expected >10 requests on ${r.endpoint}, got ${r.totalRequests}`)
      assert.equal(r.failedRequests, 0)
      assert.equal(r.statusCodes['200'], r.totalRequests)
      assert.ok(r.qps > 0)
      assert.ok(r.bytesPerSec > 0)
      assert.ok(r.latency.p50Ms <= r.latency.p95Ms)
      assert.ok(r.latency.p95Ms <= r.latency.p99Ms)
      assert.ok(r.latency.p99Ms <= r.latency.maxMs)
    }
    assert.equal(report.results[1].contentEncoding, 'gzip')

    const paced = await runBenchmarkSuite({
      baseUrl: srv.baseUrl,
      concurrencies: [8],
      durationMs: 300,
      warmupMs: 0,
      timeoutMs: 2000,
      rps: 40,
      endpoints: ['/health'],
      headers: {},
      p95SloMs: 200,
      p99SloMs: null,
      errorRateMax: 0.01,
    })
    assert.equal(paced.passed, true)
    assert.ok(paced.results[0].totalRequests >= 6 && paced.results[0].totalRequests <= 20,
      `expected paced request count in [6,20], got ${paced.results[0].totalRequests}`)

    const md = formatMarkdownTable(report)
    assert.match(md, /\| `\/health` \| 4 \|/)
    assert.match(md, /\| `\/gzip` \| 4 \|/)
    assert.match(md, /PASS/)
  } finally {
    await srv.close()
  }
})

test('CLI exits 0 when SLO passes and exits 1 on latency or error-rate breach', async () => {
  const srv = await startEphemeralServer((req, res) => {
    if (req.url === '/ok') {
      res.writeHead(200, { 'Content-Type': 'application/json' })
      res.end('{"ok":true}')
      return
    }
    if (req.url === '/slow') {
      setTimeout(() => {
        res.writeHead(200, { 'Content-Type': 'application/json' })
        res.end('{"slow":true}')
      }, 35)
      return
    }
    res.writeHead(500, { 'Content-Type': 'application/json' })
    res.end('{"error":"boom"}')
  })

  try {
    // 1. Passing SLO -> exit code 0
    const passRun = await execFileAsync(process.execPath, [
      CLI_PATH,
      '--base-url', srv.baseUrl,
      '--concurrency', '4',
      '--duration', '0.2s',
      '--warmup', '0',
      '--endpoints', '/ok',
      '--p95-slo-ms', '200',
      '--error-rate-max', '0.01',
      '--format', 'json',
    ])
    const passJson = JSON.parse(passRun.stdout)
    assert.equal(passJson.passed, true)
    assert.equal(passJson.results[0].failedRequests, 0)

    // 2. Failing P95 latency SLO -> exit code 1
    let latencyErr = null
    try {
      await execFileAsync(process.execPath, [
        CLI_PATH,
        '--base-url', srv.baseUrl,
        '--concurrency', '2',
        '--duration', '0.2s',
        '--warmup', '0',
        '--endpoints', '/slow',
        '--p95-slo-ms', '10',
        '--format', 'json',
      ])
    } catch (err) {
      latencyErr = err
    }
    assert.ok(latencyErr, 'expected non-zero exit on P95 SLO breach')
    assert.equal(latencyErr.code, 1)
    const latencyJson = JSON.parse(latencyErr.stdout)
    assert.equal(latencyJson.passed, false)
    assert.match(latencyJson.results[0].slo.violations.join(' '), /p95/)

    // 3. Failing error-rate SLO -> exit code 1
    let errRateErr = null
    try {
      await execFileAsync(process.execPath, [
        CLI_PATH,
        '--base-url', srv.baseUrl,
        '--concurrency', '2',
        '--duration', '0.2s',
        '--warmup', '0',
        '--endpoints', '/fail',
        '--error-rate-max', '0.01',
        '--format', 'json',
      ])
    } catch (err) {
      errRateErr = err
    }
    assert.ok(errRateErr, 'expected non-zero exit on error-rate SLO breach')
    assert.equal(errRateErr.code, 1)
    const errRateJson = JSON.parse(errRateErr.stdout)
    assert.equal(errRateJson.passed, false)
    assert.match(errRateJson.results[0].slo.violations.join(' '), /error_rate/)
  } finally {
    await srv.close()
  }
})
