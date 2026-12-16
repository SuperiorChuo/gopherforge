import type { InternalAxiosRequestConfig } from 'axios'

export class DemoError {
  code: number
  message: string
  constructor(code: number, message: string) {
    this.code = code
    this.message = message
  }
}

export const unsupported = (what: string): never => {
  throw new DemoError(400, `演示模式不支持${what}，请本地 docker compose 一键启动体验完整功能`)
}

let idSeq = 2000
export const nextID = () => ++idSeq

export const now = () => new Date().toISOString()

export const daysAgo = (n: number, h = 10) => {
  const d = new Date()
  d.setDate(d.getDate() - n)
  d.setHours(h, Math.max(0, 24 - Math.abs(n)), 5, 0)
  return d.toISOString()
}

export const hoursAgo = (h: number) => new Date(Date.now() - h * 3_600_000).toISOString()

export function paged<T>(list: T[], query: URLSearchParams) {
  const page = Math.max(1, Number(query.get('page') || 1))
  const size = Math.max(1, Number(query.get('page_size') || 10))
  return {
    list: list.slice((page - 1) * size, page * size),
    total: list.length,
    page,
    page_size: size,
  }
}

export function makeCsvBlob(headers: string[], rows: Array<Array<string | number | null | undefined>>): Blob {
  const esc = (v: string | number | null | undefined) => {
    const s = String(v ?? '')
    return /[",\n\r]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s
  }
  const lines = [headers.map(esc).join(','), ...rows.map((r) => r.map(esc).join(','))]
  return new Blob(['\uFEFF' + lines.join('\r\n')], { type: 'text/csv;charset=utf-8' })
}

/** 极简静音 WAV Blob，供演示模式录音/语音留言/提示音播放器正常加载 */
export function makeSilentWavBlob(): Blob {
  const sampleRate = 8000
  const numSamples = 4000 // 0.5s
  const buffer = new ArrayBuffer(44 + numSamples)
  const view = new DataView(buffer)
  const writeStr = (offset: number, s: string) => {
    for (let i = 0; i < s.length; i++) view.setUint8(offset + i, s.charCodeAt(i))
  }
  writeStr(0, 'RIFF')
  view.setUint32(4, 36 + numSamples, true)
  writeStr(8, 'WAVE')
  writeStr(12, 'fmt ')
  view.setUint32(16, 16, true)
  view.setUint16(20, 1, true)
  view.setUint16(22, 1, true)
  view.setUint32(24, sampleRate, true)
  view.setUint32(28, sampleRate, true)
  view.setUint16(32, 1, true)
  view.setUint16(34, 8, true)
  writeStr(36, 'data')
  view.setUint32(40, numSamples, true)
  new Uint8Array(buffer, 44).fill(128)
  return new Blob([buffer], { type: 'audio/wav' })
}

export type DemoHandler = (
  m: RegExpMatchArray,
  body: Record<string, unknown>,
  query: URLSearchParams,
  cfg: InternalAxiosRequestConfig,
) => unknown

export type DemoRoute = [method: string, pattern: RegExp, handler: DemoHandler]
