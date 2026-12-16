#!/usr/bin/env node
/**
 * Zero-dependency Node 20+ high-concurrency read-only HTTP benchmark & SLO gate.
 *
 * Usage:
 *   node scripts/bench/http-bench.mjs \
 *     --base-url http://127.0.0.1:18100 \
 *     --concurrency 20,50,100 \
 *     --duration 5 \
 *     --endpoints /api/v1/health/live,/api/v1/health/ready \
 *     --p95-slo-ms 150 \
 *     --error-rate-max 0.01
 */

import http from 'node:http'
import https from 'node:https'
import { writeFile } from 'node:fs/promises'
import { performance } from 'node:perf_hooks'
import { pathToFileURL } from 'node:url'

const DEFAULT_ENDPOINTS = [
  '/api/v1/health/live',
  '/api/v1/health/ready',
]

/**
 * Nearest-rank percentile over a pre-sorted ascending array of numbers.
 * @param {number[]} sorted
 * @param {number} p Percentile in [0, 100]
 * @returns {number}
 */
export function percentile(sorted, p) {
  if (!Array.isArray(sorted) || sorted.length === 0) return 0
  if (p <= 0) return sorted[0]
  if (p >= 100) return sorted[sorted.length - 1]
  const rank = Math.ceil((p / 100) * sorted.length) - 1
  const idx = Math.max(0, Math.min(sorted.length - 1, rank))
  return sorted[idx]
}

/**
 * Compute latency summary statistics in milliseconds.
 * @param {number[]} samplesMs
 */
export function summarizeLatencies(samplesMs) {
  if (!Array.isArray(samplesMs) || samplesMs.length === 0) {
    return {
      count: 0,
      minMs: 0,
      meanMs: 0,
      p50Ms: 0,
      p90Ms: 0,
      p95Ms: 0,
      p99Ms: 0,
      maxMs: 0,
    }
  }
  const sorted = Float64Array.from(samplesMs).sort()
  let sum = 0
  for (let i = 0; i < sorted.length; i += 1) sum += sorted[i]
  const pick = (p) => {
    const rank = Math.ceil((p / 100) * sorted.length) - 1
    return sorted[Math.max(0, Math.min(sorted.length - 1, rank))]
  }
  return {
    count: sorted.length,
    minMs: round2(sorted[0]),
    meanMs: round2(sum / sorted.length),
    p50Ms: round2(pick(50)),
    p90Ms: round2(pick(90)),
    p95Ms: round2(pick(95)),
    p99Ms: round2(pick(99)),
    maxMs: round2(sorted[sorted.length - 1]),
  }
}

function round2(n) {
  return Math.round(n * 100) / 100
}

/**
 * Evaluate benchmark result against SLO thresholds.
 * @param {object} result
 * @param {{ p95SloMs?: number | null, p99SloMs?: number | null, errorRateMax?: number }} slo
 */
export function evaluateSlo(result, slo = {}) {
  const violations = []
  const errorRateMax = slo.errorRateMax ?? 0.01
  if (result.totalRequests === 0) {
    violations.push('zero completed requests')
  }
  if (result.errorRate > errorRateMax) {
    violations.push(
      `error_rate ${(result.errorRate * 100).toFixed(2)}% > max ${(errorRateMax * 100).toFixed(2)}%`,
    )
  }
  if (slo.p95SloMs != null && result.latency.p95Ms > slo.p95SloMs) {
    violations.push(`p95 ${result.latency.p95Ms.toFixed(2)}ms > slo ${slo.p95SloMs}ms`)
  }
  if (slo.p99SloMs != null && result.latency.p99Ms > slo.p99SloMs) {
    violations.push(`p99 ${result.latency.p99Ms.toFixed(2)}ms > slo ${slo.p99SloMs}ms`)
  }
  return {
    passed: violations.length === 0,
    violations,
  }
}

/**
 * Parse a duration token like "5", "5s", or "500ms" into milliseconds.
 * @param {string | number} value
 * @returns {number}
 */
export function parseDurationMs(value) {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return value * 1000
  }
  const raw = String(value).trim()
  if (/^\d+(\.\d+)?ms$/i.test(raw)) {
    return Number.parseFloat(raw)
  }
  if (/^\d+(\.\d+)?s$/i.test(raw)) {
    return Number.parseFloat(raw) * 1000
  }
  if (/^\d+(\.\d+)?$/.test(raw)) {
    return Number.parseFloat(raw) * 1000
  }
  throw new Error(`Invalid duration: ${value}`)
}

/**
 * Parse CLI arguments into normalized benchmark options.
 * @param {string[]} argv
 */
export function parseArgs(argv) {
  const opts = {
    baseUrl: 'http://127.0.0.1:18100',
    concurrencies: [20],
    durationMs: 5000,
    warmupMs: 500,
    timeoutMs: 5000,
    rps: null,
    endpoints: [...DEFAULT_ENDPOINTS],
    headers: {},
    p95SloMs: null,
    p99SloMs: null,
    errorRateMax: 0.01,
    format: 'both',
    jsonOut: null,
    mdOut: null,
    help: false,
  }

  const nextVal = (i, flag) => {
    if (i + 1 >= argv.length) throw new Error(`Missing value for ${flag}`)
    return argv[i + 1]
  }

  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    switch (arg) {
      case '-h':
      case '--help':
        opts.help = true
        break
      case '--base-url':
        opts.baseUrl = nextVal(i, arg)
        i += 1
        break
      case '--concurrency':
      case '-c': {
        const raw = nextVal(i, arg)
        i += 1
        const parsed = raw
          .split(',')
          .map((s) => Number.parseInt(s.trim(), 10))
          .filter((n) => Number.isInteger(n) && n > 0)
        if (parsed.length === 0) throw new Error(`Invalid concurrency: ${raw}`)
        opts.concurrencies = parsed
        break
      }
      case '--duration':
      case '-d':
        opts.durationMs = parseDurationMs(nextVal(i, arg))
        i += 1
        if (opts.durationMs <= 0) throw new Error('Duration must be > 0')
        break
      case '--warmup':
        opts.warmupMs = parseDurationMs(nextVal(i, arg))
        i += 1
        if (opts.warmupMs < 0) throw new Error('Warmup must be >= 0')
        break
      case '--timeout-ms':
        opts.timeoutMs = Number.parseInt(nextVal(i, arg), 10)
        i += 1
        if (!Number.isFinite(opts.timeoutMs) || opts.timeoutMs <= 0) {
          throw new Error('timeout-ms must be a positive integer')
        }
        break
      case '--rps': {
        const val = Number.parseFloat(nextVal(i, arg))
        i += 1
        if (!Number.isFinite(val) || val <= 0) throw new Error('rps must be > 0')
        opts.rps = val
        break
      }
      case '--endpoints':
      case '-e': {
        const raw = nextVal(i, arg)
        i += 1
        const eps = raw
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean)
        if (eps.length === 0) throw new Error('At least one endpoint is required')
        opts.endpoints = eps
        break
      }
      case '--header':
      case '-H': {
        const raw = nextVal(i, arg)
        i += 1
        const sep = raw.indexOf(':')
        if (sep <= 0) throw new Error(`Invalid header (expected "Name: Value"): ${raw}`)
        const name = raw.slice(0, sep).trim()
        const value = raw.slice(sep + 1).trim()
        opts.headers[name] = value
        break
      }
      case '--p95-slo-ms': {
        const val = Number.parseFloat(nextVal(i, arg))
        i += 1
        if (!Number.isFinite(val) || val <= 0) throw new Error('p95-slo-ms must be > 0')
        opts.p95SloMs = val
        break
      }
      case '--p99-slo-ms': {
        const val = Number.parseFloat(nextVal(i, arg))
        i += 1
        if (!Number.isFinite(val) || val <= 0) throw new Error('p99-slo-ms must be > 0')
        opts.p99SloMs = val
        break
      }
      case '--error-rate-max': {
        const val = Number.parseFloat(nextVal(i, arg))
        i += 1
        if (!Number.isFinite(val) || val < 0 || val > 1) {
          throw new Error('error-rate-max must be between 0 and 1')
        }
        opts.errorRateMax = val
        break
      }
      case '--format': {
        const fmt = nextVal(i, arg)
        i += 1
        if (!['both', 'markdown', 'json'].includes(fmt)) {
          throw new Error(`Invalid format: ${fmt} (expected both|markdown|json)`)
        }
        opts.format = fmt
        break
      }
      case '--json-out':
        opts.jsonOut = nextVal(i, arg)
        i += 1
        break
      case '--md-out':
        opts.mdOut = nextVal(i, arg)
        i += 1
        break
      default:
        throw new Error(`Unknown argument: ${arg}`)
    }
  }
  return opts
}

function sendGetRequest(targetUrl, agent, headers, timeoutMs) {
  return new Promise((resolve) => {
    const start = performance.now()
    const client = targetUrl.protocol === 'https:' ? https : http
    let finished = false

    const done = (result) => {
      if (finished) return
      finished = true
      resolve(result)
    }

    const req = client.request(
      {
        protocol: targetUrl.protocol,
        hostname: targetUrl.hostname,
        port: targetUrl.port || (targetUrl.protocol === 'https:' ? 443 : 80),
        path: `${targetUrl.pathname}${targetUrl.search}`,
        method: 'GET',
        agent,
        headers: {
          'User-Agent': 'go-admin-kit-http-bench/1.0',
          ...headers,
        },
      },
      (res) => {
        let bytes = 0
        res.on('data', (chunk) => {
          bytes += chunk.length
        })
        res.on('end', () => {
          done({
            ok: res.statusCode >= 200 && res.statusCode < 400,
            statusCode: res.statusCode ?? 0,
            latencyMs: performance.now() - start,
            bytes,
            contentEncoding: res.headers['content-encoding'] ?? '',
            error: null,
          })
        })
        res.on('error', (err) => {
          done({
            ok: false,
            statusCode: res.statusCode ?? 0,
            latencyMs: performance.now() - start,
            bytes,
            contentEncoding: '',
            error: err.code || err.message || 'response_error',
          })
        })
      },
    )

    req.setTimeout(timeoutMs, () => {
      req.destroy(Object.assign(new Error('request timeout'), { code: 'ETIMEDOUT' }))
    })

    req.on('error', (err) => {
      done({
        ok: false,
        statusCode: 0,
        latencyMs: performance.now() - start,
        bytes: 0,
        contentEncoding: '',
        error: err.code || err.message || 'request_error',
      })
    })

    req.end()
  })
}

function createRatePacer(rps, deadlineMs) {
  if (!rps || rps <= 0) {
    return async () => performance.now() < deadlineMs
  }
  const intervalMs = 1000 / rps
  let nextSlotMs = performance.now()
  return async () => {
    const now = performance.now()
    const slot = Math.max(now, nextSlotMs)
    if (slot >= deadlineMs) return false
    nextSlotMs = slot + intervalMs
    const waitMs = slot - now
    if (waitMs >= 1) {
      await new Promise((resolve) => setTimeout(resolve, waitMs))
    }
    return performance.now() < deadlineMs
  }
}

/**
 * Run a single read-only GET benchmark against one endpoint at fixed concurrency.
 */
export async function runEndpointBenchmark({
  baseUrl,
  endpoint,
  concurrency,
  durationMs,
  warmupMs = 500,
  timeoutMs = 5000,
  rps = null,
  headers = {},
  slo = {},
}) {
  const targetUrl = new URL(endpoint, baseUrl)
  const AgentCtor = targetUrl.protocol === 'https:' ? https.Agent : http.Agent
  const agent = new AgentCtor({
    keepAlive: true,
    maxSockets: concurrency,
    maxFreeSockets: concurrency,
  })

  try {
    if (warmupMs > 0) {
      const warmupDeadline = performance.now() + warmupMs
      const warmupWorkers = Math.min(concurrency, 8)
      const warmupNext = createRatePacer(rps ? Math.min(rps, 50) : null, warmupDeadline)
      await Promise.all(
        Array.from({ length: warmupWorkers }, async () => {
          while (await warmupNext()) {
            await sendGetRequest(targetUrl, agent, headers, timeoutMs)
          }
        }),
      )
    }

    const latencies = []
    const statusCodes = {}
    const transportErrors = {}
    let totalBytes = 0
    let okRequests = 0
    let failedRequests = 0
    let observedEncoding = ''

    const measureStart = performance.now()
    const deadline = measureStart + durationMs
    const acquireSlot = createRatePacer(rps, deadline)

    await Promise.all(
      Array.from({ length: concurrency }, async () => {
        while (await acquireSlot()) {
          const res = await sendGetRequest(targetUrl, agent, headers, timeoutMs)
          latencies.push(res.latencyMs)
          totalBytes += res.bytes
          if (res.contentEncoding && !observedEncoding) {
            observedEncoding = res.contentEncoding
          }
          if (res.statusCode > 0) {
            const key = String(res.statusCode)
            statusCodes[key] = (statusCodes[key] ?? 0) + 1
          }
          if (res.ok) {
            okRequests += 1
          } else {
            failedRequests += 1
            if (res.error) {
              transportErrors[res.error] = (transportErrors[res.error] ?? 0) + 1
            }
          }
        }
      }),
    )

    const elapsedMs = Math.max(1, performance.now() - measureStart)
    const elapsedSec = elapsedMs / 1000
    const totalRequests = okRequests + failedRequests
    const errorRate = totalRequests > 0 ? failedRequests / totalRequests : 1

    const result = {
      url: targetUrl.toString(),
      endpoint,
      concurrency,
      durationSec: round2(elapsedSec),
      totalRequests,
      okRequests,
      failedRequests,
      errorRate: Math.round(errorRate * 10000) / 10000,
      qps: round2(totalRequests / elapsedSec),
      bytesPerSec: Math.round(totalBytes / elapsedSec),
      avgBytes: totalRequests > 0 ? Math.round(totalBytes / totalRequests) : 0,
      contentEncoding: observedEncoding || 'identity',
      statusCodes,
      transportErrors,
      latency: summarizeLatencies(latencies),
    }
    result.slo = evaluateSlo(result, slo)
    return result
  } finally {
    agent.destroy()
  }
}

/**
 * Run benchmark across all (endpoint, concurrency) pairs.
 */
export async function runBenchmarkSuite(opts) {
  const startedAt = new Date().toISOString()
  const results = []
  const slo = {
    p95SloMs: opts.p95SloMs,
    p99SloMs: opts.p99SloMs,
    errorRateMax: opts.errorRateMax,
  }

  for (const endpoint of opts.endpoints) {
    for (const concurrency of opts.concurrencies) {
      const res = await runEndpointBenchmark({
        baseUrl: opts.baseUrl,
        endpoint,
        concurrency,
        durationMs: opts.durationMs,
        warmupMs: opts.warmupMs,
        timeoutMs: opts.timeoutMs,
        rps: opts.rps,
        headers: opts.headers,
        slo,
      })
      results.push(res)
    }
  }

  const passed = results.every((r) => r.slo.passed)
  return {
    startedAt,
    finishedAt: new Date().toISOString(),
    baseUrl: opts.baseUrl,
    slo,
    passed,
    results,
  }
}

function formatBytesPerSec(bps) {
  if (bps >= 1024 * 1024) return `${(bps / (1024 * 1024)).toFixed(2)} MiB/s`
  if (bps >= 1024) return `${(bps / 1024).toFixed(1)} KiB/s`
  return `${bps} B/s`
}

function formatStatusSummary(statusCodes, transportErrors) {
  const parts = Object.entries(statusCodes)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([code, count]) => `${code}:${count}`)
  for (const [err, count] of Object.entries(transportErrors).sort(([a], [b]) => a.localeCompare(b))) {
    parts.push(`${err}:${count}`)
  }
  return parts.join(', ') || 'none'
}

/**
 * Render a Markdown summary table for benchmark results.
 */
export function formatMarkdownTable(report) {
  const header = [
    '| Endpoint | Conc | QPS | P50 (ms) | P95 (ms) | P99 (ms) | Max (ms) | Throughput | Status | SLO |',
    '|---|---:|---:|---:|---:|---:|---:|---:|---|---|',
  ]
  const rows = report.results.map((r) => {
    const sloBadge = r.slo.passed ? 'PASS' : `FAIL (${r.slo.violations.join('; ')})`
    return [
      `| \`${r.endpoint}\``,
      r.concurrency,
      r.qps.toFixed(1),
      r.latency.p50Ms.toFixed(2),
      r.latency.p95Ms.toFixed(2),
      r.latency.p99Ms.toFixed(2),
      r.latency.maxMs.toFixed(2),
      formatBytesPerSec(r.bytesPerSec),
      formatStatusSummary(r.statusCodes, r.transportErrors),
      `${sloBadge} |`,
    ].join(' | ')
  })
  return [...header, ...rows].join('\n')
}

function usageText() {
  return `Usage: node scripts/bench/http-bench.mjs [options]

Read-only HTTP load runner & SLO gate (zero external dependencies, Node 20+).

Options:
  --base-url <url>          Base URL (default: http://127.0.0.1:18100)
  -c, --concurrency <csv>   Concurrent workers, single int or comma list (default: 20)
  -d, --duration <sec>      Measurement window per endpoint, e.g. 5 or 5s (default: 5)
  --warmup <sec>            Warmup window per endpoint (default: 0.5)
  --timeout-ms <ms>         Per-request timeout in ms (default: 5000)
  --rps <num>               Optional max request rate cap (requests/sec)
  -e, --endpoints <csv>     Comma-separated GET paths (default: /api/v1/health/live,/api/v1/health/ready)
  -H, --header <K: V>       Extra request header (repeatable)
  --p95-slo-ms <ms>         Optional P95 latency SLO threshold in ms
  --p99-slo-ms <ms>         Optional P99 latency SLO threshold in ms
  --error-rate-max <ratio>  Max allowed error rate in [0,1] (default: 0.01)
  --format <mode>           Output format: both | markdown | json (default: both)
  --json-out <path>         Write structured JSON report to file
  --md-out <path>           Write Markdown table to file
  -h, --help                Show this help
`
}

async function main(argv) {
  let opts
  try {
    opts = parseArgs(argv)
  } catch (err) {
    console.error(`Error: ${err.message}\n`)
    console.error(usageText())
    process.exit(2)
  }

  if (opts.help) {
    console.log(usageText())
    process.exit(0)
  }

  const report = await runBenchmarkSuite(opts)
  const markdown = formatMarkdownTable(report)
  const jsonText = JSON.stringify(report, null, 2)

  if (opts.jsonOut) await writeFile(opts.jsonOut, `${jsonText}\n`, 'utf8')
  if (opts.mdOut) await writeFile(opts.mdOut, `${markdown}\n`, 'utf8')

  if (opts.format === 'markdown' || opts.format === 'both') {
    console.log(markdown)
  }
  if (opts.format === 'both') {
    console.log('')
  }
  if (opts.format === 'json' || opts.format === 'both') {
    console.log(jsonText)
  }

  process.exit(report.passed ? 0 : 1)
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main(process.argv.slice(2)).catch((err) => {
    console.error(err)
    process.exit(2)
  })
}
