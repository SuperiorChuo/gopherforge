/**
 * k6 production load-test suite for go-admin-kit / GopherForge.
 *
 * Scenarios:
 *   1. gateway_readonly      — Gateway health, OIDC discovery, and OpenAPI schema (always enabled)
 *   2. frontend_static_gzip  — Frontend static bundle delivery with gzip compression (always enabled)
 *   3. authenticated_read_mix — Read-only GET mix across Ticket, BPM, IM, CC, Notify, AI (when GAK_TOKEN is set)
 *   4. realtime_ws_sse_smoke — Lightweight WebSocket / SSE handshake concurrency smoke (when GAK_TOKEN is set)
 *
 * Usage:
 *   # Public read-only baseline
 *   k6 run -e GAK_BASE_URL=http://127.0.0.1:18100 -e GAK_WEB_URL=http://127.0.0.1:13100 scripts/bench/k6-suite.js
 *
 *   # Full read-only mix including authenticated horizontal engines + realtime smoke
 *   k6 run -e GAK_BASE_URL=http://127.0.0.1:18100 -e GAK_WEB_URL=http://127.0.0.1:13100 \
 *          -e GAK_TOKEN="<jwt>" -e GAK_TENANT_ID=1 scripts/bench/k6-suite.js
 */

import http from 'k6/http'
import ws from 'k6/ws'
import { check, sleep } from 'k6'
import { Counter, Rate } from 'k6/metrics'

const BASE_URL = (__ENV.GAK_BASE_URL || 'http://127.0.0.1:18100').replace(/\/+$/, '')
const WEB_URL = (__ENV.GAK_WEB_URL || 'http://127.0.0.1:13100').replace(/\/+$/, '')
const TOKEN = (__ENV.GAK_TOKEN || '').trim()
const TENANT_ID = (__ENV.GAK_TENANT_ID || '1').trim()
const VUS = Number.parseInt(__ENV.GAK_VUS || '20', 10)
const DURATION = __ENV.GAK_DURATION || '30s'
const REALTIME_VUS = Number.parseInt(__ENV.GAK_REALTIME_VUS || '5', 10)

const wsConnectOk = new Rate('gak_ws_connect_ok')
const sseConnectOk = new Rate('gak_sse_connect_ok')
const gzipHits = new Counter('gak_frontend_gzip_responses')

const scenarios = {
  gateway_readonly: {
    executor: 'constant-vus',
    exec: 'gatewayReadonly',
    vus: VUS,
    duration: DURATION,
    tags: { suite: 'gateway_readonly' },
  },
  frontend_static_gzip: {
    executor: 'constant-vus',
    exec: 'frontendStaticGzip',
    vus: Math.max(5, Math.floor(VUS / 2)),
    duration: DURATION,
    tags: { suite: 'frontend_static_gzip' },
  },
}

const thresholds = {
  http_req_failed: ['rate<0.01'],
  http_req_duration: ['p(95)<200'],
  'http_req_duration{suite:gateway_readonly}': ['p(95)<150'],
  'http_req_duration{suite:frontend_static_gzip}': ['p(95)<100'],
}

if (TOKEN) {
  scenarios.authenticated_read_mix = {
    executor: 'constant-vus',
    exec: 'authenticatedReadMix',
    vus: Math.max(5, Math.floor(VUS / 2)),
    duration: DURATION,
    tags: { suite: 'authenticated_read_mix' },
  }
  scenarios.realtime_ws_sse_smoke = {
    executor: 'constant-vus',
    exec: 'realtimeWsSseSmoke',
    vus: REALTIME_VUS,
    duration: DURATION,
    tags: { suite: 'realtime_ws_sse_smoke' },
  }
  thresholds['http_req_duration{suite:authenticated_read_mix}'] = ['p(95)<250']
  thresholds.gak_ws_connect_ok = ['rate>0.95']
  thresholds.gak_sse_connect_ok = ['rate>0.95']
}

export const options = {
  scenarios,
  thresholds,
  discardResponseBodies: false,
}

const GATEWAY_READONLY_PATHS = [
  '/api/v1/health/live',
  '/api/v1/health/ready',
  '/.well-known/openid-configuration',
  '/api/v1/openapi.json',
]

export function gatewayReadonly() {
  const path = GATEWAY_READONLY_PATHS[__ITER % GATEWAY_READONLY_PATHS.length]
  const res = http.get(`${BASE_URL}${path}`, {
    tags: { endpoint: path },
    timeout: '5s',
  })
  check(res, {
    'gateway status is 200': (r) => r.status === 200,
    'gateway body non-empty': (r) => Boolean(r.body && r.body.length > 0),
  })
  sleep(0.05)
}

export function frontendStaticGzip() {
  const res = http.get(`${WEB_URL}/`, {
    headers: { 'Accept-Encoding': 'gzip' },
    tags: { endpoint: 'frontend:/' },
    timeout: '5s',
  })
  const encoding = (res.headers['Content-Encoding'] || res.headers['content-encoding'] || '').toLowerCase()
  if (encoding.includes('gzip')) {
    gzipHits.add(1)
  }
  check(res, {
    'frontend status is 200': (r) => r.status === 200,
    'frontend returns html': (r) => (r.headers['Content-Type'] || '').includes('text/html'),
  })
  sleep(0.05)
}

const AUTH_READ_PATHS = [
  '/api/v1/tickets?page=1&page_size=20',
  '/api/v1/bpm/definitions?page=1&page_size=20',
  '/api/v1/im/conversations?page=1&page_size=20',
  '/api/v1/cc/calls?page=1&page_size=20',
  '/api/v1/notify/messages?page=1&page_size=20',
  '/api/v1/ai/agents?page=1&page_size=20',
]

export function authenticatedReadMix() {
  const path = AUTH_READ_PATHS[__ITER % AUTH_READ_PATHS.length]
  const res = http.get(`${BASE_URL}${path}`, {
    headers: {
      Authorization: `Bearer ${TOKEN}`,
      'X-Tenant-ID': TENANT_ID,
    },
    tags: { endpoint: path.split('?')[0] },
    timeout: '5s',
  })
  check(res, {
    'api status is 200': (r) => r.status === 200,
  })
  sleep(0.1)
}

export function realtimeWsSseSmoke() {
  const wsBase = BASE_URL.replace(/^http:/i, 'ws:').replace(/^https:/i, 'wss:')
  const wsPath = __ENV.GAK_WS_PATH || '/api/v1/notify/ws'
  const wsUrl = `${wsBase}${wsPath}?token=${encodeURIComponent(TOKEN)}`

  const wsRes = ws.connect(wsUrl, { tags: { endpoint: wsPath } }, (socket) => {
    socket.on('open', () => {
      socket.setTimeout(() => {
        socket.close()
      }, 250)
    })
  })
  wsConnectOk.add(wsRes && wsRes.status === 101)

  const ssePath = __ENV.GAK_SSE_PATH || '/api/v1/ai/runs?page=1&page_size=1'
  const sseRes = http.get(`${BASE_URL}${ssePath}`, {
    headers: {
      Authorization: `Bearer ${TOKEN}`,
      'X-Tenant-ID': TENANT_ID,
      Accept: 'text/event-stream, application/json',
    },
    tags: { endpoint: ssePath.split('?')[0] },
    timeout: '3s',
  })
  sseConnectOk.add(sseRes.status >= 200 && sseRes.status < 300)
  sleep(0.5)
}
