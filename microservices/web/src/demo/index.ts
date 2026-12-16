/**
 * 演示模式（VITE_DEMO=1）：给 axios 装自定义 adapter 并为同源 /api/v1/* 的
 * 原生 fetch（如 OpenAPI 文档与在线调试）提供内存应答——不需要后端，专供
 * GitHub Pages 在线演示与离线全路由验收。
 * 正常构建时 main.tsx 的动态 import 会被 Vite 静态消除，零体积影响。
 * 增删改只改内存数组，刷新即重置。
 */
import type { AxiosResponse, InternalAxiosRequestConfig } from 'axios'
import request from '@/utils/request'
import { aiRoutes } from './ai'
import { authRoutes } from './auth'
import { bpmRoutes } from './bpm'
import { ccRoutes } from './cc'
import { fileRoutes } from './files'
import { imRoutes } from './im'
import { monitorRoutes } from './monitor'
import { notifyRoutes } from './notify'
import { demoOpenApiSpec } from './openapi'
import { systemRoutes } from './system'
import { ticketRoutes } from './ticket'
import { DemoError, type DemoRoute } from './types'

export const demoRoutes: DemoRoute[] = [
  ['get', /^\/api\/v1\/openapi\.json$/, () => demoOpenApiSpec],
  ...authRoutes,
  ...systemRoutes,
  ...fileRoutes,
  ...monitorRoutes,
  ...bpmRoutes,
  ...ticketRoutes,
  ...aiRoutes,
  ...imRoutes,
  ...ccRoutes,
  ...notifyRoutes,
]

interface DispatchOutcome {
  raw?: boolean
  code: number
  message: string
  data: unknown
}

function dispatchDemoRequest(
  method: string,
  path: string,
  body: Record<string, unknown>,
  query: URLSearchParams,
  config: InternalAxiosRequestConfig,
): DispatchOutcome {
  if (method === 'get' && path === '/api/v1/openapi.json') {
    return { raw: true, code: 200, message: 'success', data: demoOpenApiSpec }
  }

  for (const [m, re, handler] of demoRoutes) {
    if (m !== method) continue
    const match = path.match(re)
    if (!match) continue
    try {
      const result = handler(match, body, query, config)
      if (typeof Blob !== 'undefined' && result instanceof Blob) {
        return { raw: true, code: 200, message: 'success', data: result }
      }
      return { code: 200, message: 'success', data: result }
    } catch (e) {
      if (e instanceof DemoError) return { code: e.code, message: e.message, data: null }
      throw e
    }
  }

  // 未覆盖的读接口回空列表，写接口礼貌拒绝——保证任何页面都不会挂
  if (method === 'get') return { code: 200, message: 'success', data: { list: [], total: 0 } }
  return { code: 400, message: '演示模式暂不支持该操作', data: null }
}

function parseJsonBody(raw: unknown): Record<string, unknown> {
  if (typeof raw === 'string') {
    try {
      const parsed = JSON.parse(raw)
      return parsed && typeof parsed === 'object' ? (parsed as Record<string, unknown>) : {}
    } catch {
      return {}
    }
  }
  if (raw && typeof raw === 'object' && !(raw instanceof FormData) && !(raw instanceof Blob)) {
    return raw as Record<string, unknown>
  }
  return {}
}

let fetchPatched = false

function installDemoFetchHook() {
  if (fetchPatched || typeof window === 'undefined' || typeof window.fetch !== 'function') return
  fetchPatched = true
  const nativeFetch = window.fetch.bind(window)

  window.fetch = async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const rawUrl = typeof input === 'string'
      ? input
      : input instanceof URL
        ? input.toString()
        : input.url
    let parsed: URL
    try {
      parsed = new URL(rawUrl, window.location.origin)
    } catch {
      return nativeFetch(input, init)
    }

    if (parsed.origin !== window.location.origin || !parsed.pathname.startsWith('/api/v1/')) {
      return nativeFetch(input, init)
    }

    const method = (
      init?.method ||
      (typeof input !== 'string' && !(input instanceof URL) ? input.method : 'GET')
    ).toLowerCase()
    const body = parseJsonBody(init?.body)
    const outcome = dispatchDemoRequest(
      method,
      parsed.pathname,
      body,
      parsed.searchParams,
      { headers: {} } as InternalAxiosRequestConfig,
    )

    if (outcome.raw) {
      if (typeof Blob !== 'undefined' && outcome.data instanceof Blob) {
        return new Response(outcome.data, { status: 200 })
      }
      return new Response(JSON.stringify(outcome.data), {
        status: 200,
        headers: { 'content-type': 'application/json; charset=utf-8' },
      })
    }

    return new Response(
      JSON.stringify({ code: outcome.code, message: outcome.message, data: outcome.data }),
      {
        status: outcome.code === 200 ? 200 : outcome.code,
        headers: { 'content-type': 'application/json; charset=utf-8' },
      },
    )
  }
}

export function installDemoAdapter() {
  installDemoFetchHook()

  request.defaults.adapter = async (config: InternalAxiosRequestConfig): Promise<AxiosResponse> => {
    const raw = config.url || ''
    const [path, qs] = raw.split('?')
    const query = new URLSearchParams(qs || '')
    // axios 会把 params 单独给；合并进 query
    if (config.params) {
      Object.entries(config.params as Record<string, unknown>).forEach(([k, v]) => {
        if (v !== undefined && v !== null && v !== '') query.set(k, String(v))
      })
    }
    const method = (config.method || 'get').toLowerCase()
    const body = parseJsonBody(config.data)

    // 模拟轻量网络延迟，让 loading 态可见且全路由巡检流畅
    await new Promise((r) => setTimeout(r, 25 + Math.random() * 35))

    const outcome = dispatchDemoRequest(method, path, body, query, config)
    if (outcome.raw) {
      return {
        data: outcome.data,
        status: 200,
        statusText: 'OK',
        headers: {},
        config,
      }
    }

    return {
      data: { code: outcome.code, message: outcome.message, data: outcome.data },
      status: 200,
      statusText: 'OK',
      headers: {},
      config,
    }
  }
}
