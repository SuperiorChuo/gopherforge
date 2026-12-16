/**
 * Pure TypeScript parsing & sandbox preview builders for AI Assistant / Agent
 * Markdown outputs (zero DOM/React imports so Node unit tests can import directly).
 */

export interface ConsoleEntry {
  level: 'log' | 'info' | 'warn' | 'error'
  text: string
}

/**
 * Strict Content-Security-Policy injected into sandboxed AI preview iframes.
 * Blocks all outbound network requests (fetch/XHR/WebSocket/images/fonts/scripts/forms/frames)
 * to prevent prompt-injected exfiltration or LAN probing.
 */
export const PREVIEW_HTML_CSP =
  "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; form-action 'none'; frame-src 'none';"

export const PREVIEW_SVG_CSP =
  "default-src 'none'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; form-action 'none'; frame-src 'none';"

const PREVIEW_HTML_CSP_META = `<meta http-equiv="Content-Security-Policy" content="${PREVIEW_HTML_CSP}" />`
const PREVIEW_SVG_CSP_META = `<meta http-equiv="Content-Security-Policy" content="${PREVIEW_SVG_CSP}" />`

/** Generate a cryptographically random token / frame ID for iframe postMessage isolation. */
export function createPreviewBridgeToken(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    const bytes = new Uint8Array(16)
    crypto.getRandomValues(bytes)
    return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  }
  return `preview-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`
}

export function downloadBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  setTimeout(() => URL.revokeObjectURL(url), 2000)
}

export async function exportSvgAsPng(svgCode: string, filename = 'ai-graphic.png'): Promise<void> {
  const svg = normalizeSvgMarkup(svgCode)
  const svgBlob = new Blob([svg], { type: 'image/svg+xml;charset=utf-8' })
  const url = URL.createObjectURL(svgBlob)
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new window.Image()
      el.onload = () => resolve(el)
      el.onerror = () => reject(new Error('svg render failed'))
      el.src = url
    })
    const width = Math.max(img.naturalWidth || 640, 320)
    const height = Math.max(img.naturalHeight || 640, 320)
    const scale = 2
    const canvas = document.createElement('canvas')
    canvas.width = Math.min(width * scale, 4096)
    canvas.height = Math.min(height * scale, 4096)
    const ctx = canvas.getContext('2d')
    if (!ctx) throw new Error('canvas unavailable')
    ctx.scale(canvas.width / width, canvas.height / height)
    ctx.drawImage(img, 0, 0, width, height)
    const pngBlob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/png'))
    if (!pngBlob) throw new Error('png export failed')
    downloadBlob(pngBlob, filename)
  } finally {
    URL.revokeObjectURL(url)
  }
}

export type AiPreviewKind = 'svg' | 'html' | 'js' | 'markdown' | 'csv' | 'image'

export interface AiPreviewArtifact {
  id: string
  kind: AiPreviewKind
  title: string
  lang: string
  code: string
  imageUrl?: string
  alt?: string
}

export interface MarkdownBlock {
  type: 'code' | 'heading' | 'ul' | 'ol' | 'quote' | 'hr' | 'table' | 'image' | 'p'
  lines: string[]
  level?: number
  lang?: string
  closed?: boolean
  header?: string[]
  rows?: string[][]
  imageUrl?: string
  imageAlt?: string
}

const SAFE_AI_IMAGE_PATH_RE = /^\/api\/v1\/ai\/images\/[a-zA-Z0-9_-]{1,64}$/
const SAFE_DATA_IMAGE_RE = /^data:image\/(png|jpeg|jpg|webp|gif);base64,[A-Za-z0-9+/=\s]+$/i

/** Allowlist check for image URLs rendered inside AI Markdown. */
export function isSafeImageSrc(src: string): boolean {
  const trimmed = src.trim()
  if (!trimmed) return false
  if (SAFE_AI_IMAGE_PATH_RE.test(trimmed)) return true
  if (SAFE_DATA_IMAGE_RE.test(trimmed)) return true
  if (/^https?:\/\/[^\s<>"']+$/i.test(trimmed)) return true
  return false
}

/** Detect whether a fenced code block can be live-previewed in the browser. */
export function detectCodePreviewKind(lang?: string, code = ''): Exclude<AiPreviewKind, 'image'> | null {
  const normalizedLang = (lang || '').trim().toLowerCase()
  const trimmed = code.trim()
  const looksLikeSvg = /<svg[\s>]/i.test(trimmed) && !/<body[\s>]/i.test(trimmed) && !/<!doctype\s+html/i.test(trimmed)

  if (normalizedLang === 'svg') return 'svg'
  if ((normalizedLang === 'xml' || normalizedLang === 'html' || normalizedLang === 'htm' || normalizedLang === '') && looksLikeSvg && /^<(?:<\?xml|\s*<!--[\s\S]*?-->|\s*<svg)/i.test(trimmed) || (normalizedLang === 'xml' && /<svg[\s>]/i.test(trimmed))) {
    return 'svg'
  }
  if (/^<svg[\s>]/i.test(trimmed)) return 'svg'
  if (normalizedLang === 'html' || normalizedLang === 'htm') return 'html'
  if (normalizedLang === 'javascript' || normalizedLang === 'js') return 'js'
  if (normalizedLang === 'markdown' || normalizedLang === 'md') return 'markdown'
  if (normalizedLang === 'csv') return 'csv'
  return null
}

/** True when an SVG snippet contains both opening and closing tags (ready to render mid-stream). */
export function isSvgComplete(code: string): boolean {
  return /<svg[\s>]/i.test(code) && /<\/svg>/i.test(code)
}

/** True when an HTML snippet is substantive enough to render cleanly in preview. */
export function isHtmlComplete(code: string, closed = true): boolean {
  const trimmed = code.trim()
  if (trimmed.length < 16) return false
  if (!closed) {
    return /<\/html>/i.test(trimmed) || /<\/body>/i.test(trimmed)
  }
  return /<[a-z][\s\S]*>/i.test(trimmed)
}

/** Suggested download file extension for a code language. */
export function extensionForLanguage(lang?: string, kind?: AiPreviewKind | null): string {
  const l = (lang || '').trim().toLowerCase()
  if (kind === 'svg' || l === 'svg') return 'svg'
  if (kind === 'html' || l === 'html' || l === 'htm') return 'html'
  if (l === 'javascript' || l === 'js') return 'js'
  if (l === 'typescript' || l === 'ts') return 'ts'
  if (l === 'tsx') return 'tsx'
  if (l === 'jsx') return 'jsx'
  if (l === 'css') return 'css'
  if (l === 'json') return 'json'
  if (l === 'go' || l === 'golang') return 'go'
  if (l === 'python' || l === 'py') return 'py'
  if (l === 'sql') return 'sql'
  if (l === 'sh' || l === 'bash' || l === 'shell') return 'sh'
  if (l === 'yaml' || l === 'yml') return 'yaml'
  if (l === 'csv') return 'csv'
  if (l === 'markdown' || l === 'md') return 'md'
  return 'txt'
}

/**
 * Normalize an SVG fragment so it scales cleanly inside a sandboxed preview
 * iframe without clipping or overflowing.
 */
export function normalizeSvgMarkup(raw: string): string {
  const trimmed = raw.trim()
  const start = trimmed.search(/<svg[\s>]/i)
  if (start < 0) return trimmed
  const end = trimmed.toLowerCase().lastIndexOf('</svg>')
  const slice = end >= start ? trimmed.slice(start, end + 6) : trimmed.slice(start)
  if (!/xmlns=/i.test(slice)) {
    return slice.replace(/<svg/i, '<svg xmlns="http://www.w3.org/2000/svg"')
  }
  return slice
}

/**
 * Build a zero-script HTML document for rendering SVG safely inside
 * `<iframe sandbox="">` (no scripts, no same-origin).
 */
export function buildSvgPreviewSrcDoc(svgCode: string, bg: 'checker' | 'light' | 'dark' = 'checker'): string {
  const svg = normalizeSvgMarkup(svgCode)
  const bgStyle =
    bg === 'dark'
      ? 'background:#0b0f1c;'
      : bg === 'light'
        ? 'background:#ffffff;'
        : 'background-color:#f8fafc;background-image:linear-gradient(45deg,#e2e8f0 25%,transparent 25%),linear-gradient(-45deg,#e2e8f0 25%,transparent 25%),linear-gradient(45deg,transparent 75%,#e2e8f0 75%),linear-gradient(-45deg,transparent 75%,#e2e8f0 75%);background-size:16px 16px;background-position:0 0,0 8px,8px -8px,-8px 0;'
  return `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
${PREVIEW_SVG_CSP_META}
<meta name="viewport" content="width=device-width, initial-scale=1" />
<style>
  *, *::before, *::after { box-sizing: border-box; }
  html, body {
    margin: 0;
    padding: 16px;
    width: 100%;
    min-height: 100%;
    display: flex;
    align-items: center;
    justify-content: center;
    ${bgStyle}
    overflow: auto;
  }
  svg {
    max-width: 100%;
    max-height: calc(100vh - 32px);
    height: auto;
    display: block;
    filter: drop-shadow(0 6px 18px rgba(15, 23, 42, 0.08));
  }
</style>
</head>
<body>${svg}</body>
</html>`
}

function buildConsoleBridgeScript(bridgeToken: string): string {
  const safeToken = JSON.stringify(bridgeToken)
  return `<script>
(function() {
  var TOKEN = ${safeToken};
  function serialize(arg) {
    if (typeof arg === 'string') return arg;
    if (arg instanceof Error) return arg.stack || arg.message || String(arg);
    try { return JSON.stringify(arg, null, 2); } catch (_) { return String(arg); }
  }
  function send(level, args) {
    try {
      var text = Array.prototype.slice.call(args).map(serialize).join(' ');
      window.parent.postMessage({ type: 'gf-preview-console', token: TOKEN, level: level, text: text }, '*');
    } catch (_) {}
  }
  ['log', 'info', 'warn', 'error'].forEach(function(lvl) {
    var orig = console[lvl];
    console[lvl] = function() {
      send(lvl, arguments);
      if (orig) try { orig.apply(console, arguments); } catch (_) {}
    };
  });
  window.addEventListener('error', function(ev) {
    send('error', [ev.message || 'Runtime Error', ev.lineno ? '(line ' + ev.lineno + ')' : '']);
  });
  window.addEventListener('unhandledrejection', function(ev) {
    send('error', ['Unhandled Promise Rejection:', ev.reason]);
  });
})();
</script>`
}

/**
 * Build an origin-isolated HTML preview document (used with
 * `<iframe sandbox="allow-scripts">`, deliberately omitting
 * `allow-same-origin`, `allow-forms`, `allow-modals`, and `allow-popups`).
 */
export function buildHtmlPreviewSrcDoc(htmlCode: string, bridgeToken: string): string {
  const bridge = buildConsoleBridgeScript(bridgeToken)
  const headPrefix = `${PREVIEW_HTML_CSP_META}${bridge}`
  const trimmed = htmlCode.trim()
  if (/<!doctype\s+html|<html[\s>]/i.test(trimmed)) {
    if (/<head[\s>]/i.test(trimmed)) {
      return trimmed.replace(/<head([^>]*)>/i, `<head$1>${headPrefix}`)
    }
    if (/<body[\s>]/i.test(trimmed)) {
      return trimmed.replace(/<body([^>]*)>/i, `<head>${headPrefix}</head><body$1>`)
    }
    if (/<html[\s>]/i.test(trimmed)) {
      return trimmed.replace(/<html([^>]*)>/i, `<html$1><head>${headPrefix}</head>`)
    }
    return `<head>${headPrefix}</head>\n${trimmed}`
  }
  return `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
${PREVIEW_HTML_CSP_META}
<meta name="viewport" content="width=device-width, initial-scale=1" />
${bridge}
<style>
  *, *::before, *::after { box-sizing: border-box; }
  body {
    margin: 0;
    padding: 16px;
    font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;
    color: #0f172a;
    background: #ffffff;
    line-height: 1.6;
  }
</style>
</head>
<body>
${trimmed}
</body>
</html>`
}

/**
 * Build a sandboxed JS execution harness capturing console output and #app DOM
 * mutations (runs with `<iframe sandbox="allow-scripts">`, no same-origin).
 */
export function buildJsRunnerSrcDoc(jsCode: string, bridgeToken: string): string {
  const bridge = buildConsoleBridgeScript(bridgeToken)
  // Escape closing script tags safely so code cannot break out of the script element.
  const escapedCode = jsCode.replace(/<\/script/gi, '<\\/script')
  return `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
${PREVIEW_HTML_CSP_META}
<meta name="viewport" content="width=device-width, initial-scale=1" />
${bridge}
<style>
  body {
    margin: 0;
    padding: 14px 16px;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 13px;
    background: #0f172a;
    color: #e2e8f0;
  }
  #app:empty::before {
    content: '已执行脚本（控制台输出显示在下方，或通过 #app 渲染 DOM）';
    color: #94a3b8;
    font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif;
    font-size: 12.5px;
  }
</style>
</head>
<body>
<div id="app"></div>
<script>
try {
${escapedCode}
} catch (err) {
  console.error(err);
}
</script>
</body>
</html>`
}

/** Parse simple CSV text into header + up to 50 preview rows. */
export function parseCsvPreview(csv: string): { header: string[]; rows: string[][] } {
  const lines = csv
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
    .slice(0, 51)
  if (lines.length === 0) return { header: [], rows: [] }
  const parseLine = (line: string): string[] => {
    const cells: string[] = []
    let cur = ''
    let inQuotes = false
    for (let i = 0; i < line.length; i++) {
      const ch = line[i]
      if (ch === '"') {
        if (inQuotes && line[i + 1] === '"') {
          cur += '"'
          i += 1
        } else {
          inQuotes = !inQuotes
        }
      } else if (ch === ',' && !inQuotes) {
        cells.push(cur.trim())
        cur = ''
      } else {
        cur += ch
      }
    }
    cells.push(cur.trim())
    return cells
  }
  const [first, ...rest] = lines
  return {
    header: parseLine(first),
    rows: rest.map(parseLine),
  }
}

function splitTableRow(line: string): string[] {
  let s = line.trim()
  if (s.startsWith('|')) s = s.slice(1)
  if (s.endsWith('|')) s = s.slice(0, -1)
  return s.split('|').map((c) => c.trim())
}

function isTableDelimiter(line: string): boolean {
  if (!line.includes('|')) return false
  const cells = splitTableRow(line)
  return cells.length >= 1 && cells.every((c) => /^:?-{1,}:?$/.test(c))
}

const STANDALONE_IMAGE_RE = /^!\[([^\]]*)\]\(([^)\s]+)\)\s*$/

/**
 * Block-level Markdown parser supporting fenced code blocks (with open/closed
 * tracking), standalone images `![alt](url)`, bare `<svg>...</svg>` blocks,
 * headings, lists, blockquotes, horizontal rules, tables, and paragraphs.
 */
export function parseMarkdownBlocks(md: string): MarkdownBlock[] {
  const lines = md.replace(/\r\n/g, '\n').split('\n')
  const blocks: MarkdownBlock[] = []
  let idx = 0

  while (idx < lines.length) {
    const line = lines[idx]

    // Fenced code block
    const fence = line.match(/^```\s*(.*)$/)
    if (fence) {
      const code: string[] = []
      idx += 1
      let closed = false
      while (idx < lines.length && !/^```/.test(lines[idx])) {
        code.push(lines[idx])
        idx += 1
      }
      if (idx < lines.length && /^```/.test(lines[idx])) {
        closed = true
        idx += 1
      }
      blocks.push({
        type: 'code',
        lines: code,
        lang: fence[1].trim().split(/\s+/)[0] || undefined,
        closed,
      })
      continue
    }

    // Bare raw <svg ...>...</svg> block outside fences
    if (/^\s*<svg[\s>]/i.test(line)) {
      const svgLines: string[] = []
      let closed = false
      while (idx < lines.length) {
        svgLines.push(lines[idx])
        if (/<\/svg>/i.test(lines[idx])) {
          closed = true
          idx += 1
          break
        }
        idx += 1
      }
      blocks.push({
        type: 'code',
        lines: svgLines,
        lang: 'svg',
        closed,
      })
      continue
    }

    // Blank line
    if (!line.trim()) {
      idx += 1
      continue
    }

    // Standalone Markdown image line: ![alt](src)
    const imgMatch = line.trim().match(STANDALONE_IMAGE_RE)
    if (imgMatch && isSafeImageSrc(imgMatch[2])) {
      blocks.push({
        type: 'image',
        lines: [line],
        imageAlt: imgMatch[1].trim(),
        imageUrl: imgMatch[2].trim(),
      })
      idx += 1
      continue
    }

    // Heading
    const heading = line.match(/^(#{1,6})\s+(.*)$/)
    if (heading) {
      blocks.push({ type: 'heading', level: heading[1].length, lines: [heading[2]] })
      idx += 1
      continue
    }

    // Horizontal rule
    if (/^\s*(-{3,}|\*{3,})\s*$/.test(line)) {
      blocks.push({ type: 'hr', lines: [] })
      idx += 1
      continue
    }

    // Blockquote
    if (/^\s*>\s?/.test(line)) {
      const quote: string[] = []
      while (idx < lines.length && /^\s*>\s?/.test(lines[idx])) {
        quote.push(lines[idx].replace(/^\s*>\s?/, ''))
        idx += 1
      }
      blocks.push({ type: 'quote', lines: quote })
      continue
    }

    // Unordered list
    if (/^\s*[-*+]\s+/.test(line)) {
      const items: string[] = []
      while (idx < lines.length && /^\s*[-*+]\s+/.test(lines[idx])) {
        items.push(lines[idx].replace(/^\s*[-*+]\s+/, ''))
        idx += 1
      }
      blocks.push({ type: 'ul', lines: items })
      continue
    }

    // Ordered list
    if (/^\s*\d+[.)]\s+/.test(line)) {
      const items: string[] = []
      while (idx < lines.length && /^\s*\d+[.)]\s+/.test(lines[idx])) {
        items.push(lines[idx].replace(/^\s*\d+[.)]\s+/, ''))
        idx += 1
      }
      blocks.push({ type: 'ol', lines: items })
      continue
    }

    // Table
    if (line.includes('|') && idx + 1 < lines.length && isTableDelimiter(lines[idx + 1])) {
      const header = splitTableRow(line)
      idx += 2
      const rows: string[][] = []
      while (idx < lines.length && lines[idx].trim() && lines[idx].includes('|')) {
        rows.push(splitTableRow(lines[idx]))
        idx += 1
      }
      blocks.push({ type: 'table', lines: [], header, rows })
      continue
    }

    // Paragraph
    const para: string[] = []
    while (
      idx < lines.length &&
      lines[idx].trim() &&
      !/^```/.test(lines[idx]) &&
      !/^\s*<svg[\s>]/i.test(lines[idx]) &&
      !(STANDALONE_IMAGE_RE.test(lines[idx].trim()) && isSafeImageSrc(lines[idx].trim().match(STANDALONE_IMAGE_RE)?.[2] || '')) &&
      !/^(#{1,6})\s+/.test(lines[idx]) &&
      !/^\s*[-*+]\s+/.test(lines[idx]) &&
      !/^\s*\d+[.)]\s+/.test(lines[idx]) &&
      !/^\s*>\s?/.test(lines[idx]) &&
      !/^\s*(-{3,}|\*{3,})\s*$/.test(lines[idx]) &&
      !(lines[idx].includes('|') && idx + 1 < lines.length && isTableDelimiter(lines[idx + 1]))
    ) {
      para.push(lines[idx])
      idx += 1
    }
    if (para.length === 0) {
      para.push(lines[idx])
      idx += 1
    }
    blocks.push({ type: 'p', lines: para })
  }

  return blocks
}
