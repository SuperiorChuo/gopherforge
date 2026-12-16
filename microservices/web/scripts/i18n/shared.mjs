// Shared i18n scanner, JSX-aware JS/TS lexer, and shard helpers for check.mjs & extract.mjs.
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

export const WEB_ROOT = dirname(dirname(dirname(fileURLToPath(import.meta.url)))) // .../microservices/web
export const SRC_DIR = join(WEB_ROOT, 'src')
export const EN_DIR = join(SRC_DIR, 'i18n/en')
export const MENU_SEED_GO = join(
  WEB_ROOT,
  '../services/system/internal/service/system/menu_seed.go',
)

export const SHARDS = [
  'core',
  'system',
  'cc',
  'monitor',
  'im',
  'ai',
  'bpm',
  'ticket',
  'mobile',
]

export const CJK_RE = /[\u4e00-\u9fff]/

const REGEX_PREV_WORDS = new Set([
  'return',
  'case',
  'throw',
  'in',
  'of',
  'typeof',
  'void',
  'delete',
  'new',
  'else',
  'do',
  'yield',
  'await',
])

function canStartRegex(prevChar, prevWord, rawPrev) {
  if (rawPrev === '<') return false // JSX closing tag </tag>
  if (!prevChar) return true
  if ('([{:;,=!?&|+-*%^~'.includes(prevChar)) return true
  if (REGEX_PREV_WORDS.has(prevWord)) return true
  return false
}

/**
 * JSX-aware JS/TS lexer.
 * Returns:
 *   - strings: Array<{ value: string, line: number, isTCall: boolean, kind: 'str' | 'tpl', before: string }>
 *   - templateTCalls: Array<{ raw: string, line: number }> (buggy `t(\`...\${...}\`)` calls)
 *   - codeNoComments: string (same line count; comments replaced with spaces, strings preserved)
 */
export function lexSource(code) {
  const strings = []
  const templateTCalls = []
  const len = code.length
  const outChars = new Array(len)
  let line = 1

  function copyChar(idx) {
    outChars[idx] = code[idx]
  }
  function blankChar(idx) {
    outChars[idx] = code[idx] === '\n' ? '\n' : ' '
  }

  function scanRange(start, end, stopAtBrace) {
    let i = start
    let braceDepth = 0
    let prevChar = ''
    let prevWord = ''

    while (i < end) {
      const ch = code[i]
      if (ch === '\n') {
        copyChar(i)
        line++
        i++
        continue
      }
      if (ch === ' ' || ch === '\t' || ch === '\r') {
        copyChar(i)
        i++
        continue
      }

      // Line comment
      if (ch === '/' && code[i + 1] === '/') {
        blankChar(i)
        blankChar(i + 1)
        i += 2
        while (i < end && code[i] !== '\n') {
          blankChar(i)
          i++
        }
        continue
      }

      // Block comment
      if (ch === '/' && code[i + 1] === '*') {
        blankChar(i)
        blankChar(i + 1)
        i += 2
        while (i < end && !(code[i] === '*' && code[i + 1] === '/')) {
          if (code[i] === '\n') line++
          blankChar(i)
          i++
        }
        if (i < end) {
          blankChar(i)
          blankChar(i + 1)
          i += 2
        }
        continue
      }

      // Regex literal (never JSX closing </tag> or self-closing />)
      if (ch === '/' && code[i + 1] !== '>' && canStartRegex(prevChar, prevWord, code[i - 1])) {
        let j = i + 1
        let inClass = false
        let found = false
        while (j < end && code[j] !== '\n') {
          if (code[j] === '\\') {
            j += 2
            continue
          }
          if (code[j] === '[') {
            inClass = true
            j++
            continue
          }
          if (code[j] === ']') {
            inClass = false
            j++
            continue
          }
          if (code[j] === '/' && !inClass) {
            found = true
            j++
            break
          }
          j++
        }
        if (found) {
          while (j < end && /[a-z]/i.test(code[j])) j++
          for (let k = i; k < j; k++) copyChar(k)
          i = j
          prevChar = '/'
          prevWord = ''
          continue
        }
      }

      if (stopAtBrace) {
        if (ch === '{') {
          copyChar(i)
          braceDepth++
          prevChar = '{'
          prevWord = ''
          i++
          continue
        }
        if (ch === '}') {
          copyChar(i)
          if (braceDepth === 0) return i + 1
          braceDepth--
          prevChar = '}'
          prevWord = ''
          i++
          continue
        }
      }

      if (ch === "'" || ch === '"') {
        const q = ch
        const sLine = line
        const sPos = i
        copyChar(i)
        i++
        let v = ''
        while (i < end && code[i] !== q) {
          if (code[i] === '\n') {
            copyChar(i)
            line++
            break
          }
          if (code[i] === '\\') {
            copyChar(i)
            if (i + 1 < end) copyChar(i + 1)
            const nx = code[i + 1]
            if (nx === 'n') v += '\n'
            else if (nx === 'r') v += '\r'
            else if (nx === 't') v += '\t'
            else if (nx === 'u' && code[i + 2] === '{') {
              const close = code.indexOf('}', i + 3)
              if (close !== -1) {
                for (let k = i + 2; k <= close; k++) copyChar(k)
                v += String.fromCodePoint(parseInt(code.slice(i + 3, close), 16))
                i = close + 1
                continue
              }
            } else if (nx === 'u' && /^[0-9a-fA-F]{4}$/.test(code.slice(i + 2, i + 6))) {
              for (let k = i + 2; k < i + 6; k++) copyChar(k)
              v += String.fromCharCode(parseInt(code.slice(i + 2, i + 6), 16))
              i += 6
              continue
            } else if (nx !== undefined) v += nx
            i += 2
            continue
          }
          copyChar(i)
          v += code[i++]
        }
        if (i < end) {
          copyChar(i)
          i++
        }
        const before = code.slice(Math.max(0, sPos - 30), sPos)
        const isTCall = /(?:^|[^\w.])(?:i18n\.)?t\(\s*$/.test(before)
        strings.push({ value: v, line: sLine, isTCall, kind: 'str', before })
        prevChar = q
        prevWord = ''
        continue
      }

      if (ch === '`') {
        const sLine = line
        const sPos = i
        copyChar(i)
        i++
        let v = ''
        let hasExpr = false
        while (i < end && code[i] !== '`') {
          if (code[i] === '\n') {
            copyChar(i)
            v += '\n'
            line++
            i++
            continue
          }
          if (code[i] === '\\') {
            copyChar(i)
            if (i + 1 < end) copyChar(i + 1)
            const nx = code[i + 1]
            if (nx === 'n') v += '\n'
            else if (nx === 'r') v += '\r'
            else if (nx === 't') v += '\t'
            else if (nx !== undefined) v += nx
            i += 2
            continue
          }
          if (code[i] === '$' && code[i + 1] === '{') {
            hasExpr = true
            copyChar(i)
            copyChar(i + 1)
            i = scanRange(i + 2, end, true)
            continue
          }
          copyChar(i)
          v += code[i++]
        }
        if (i < end) {
          copyChar(i)
          i++
        }
        const before = code.slice(Math.max(0, sPos - 30), sPos)
        const isTCall = /(?:^|[^\w.])(?:i18n\.)?t\(\s*$/.test(before)
        if (!hasExpr) {
          strings.push({ value: v, line: sLine, isTCall, kind: 'tpl', before })
        } else if (isTCall) {
          templateTCalls.push({ raw: code.slice(sPos, i), line: sLine })
        }
        prevChar = '`'
        prevWord = ''
        continue
      }

      if (/[a-zA-Z0-9_$]/.test(ch)) {
        let w = ''
        while (i < end && /[a-zA-Z0-9_$]/.test(code[i])) {
          copyChar(i)
          w += code[i++]
        }
        prevWord = w
        prevChar = w[w.length - 1]
        continue
      }

      copyChar(i)
      prevChar = ch
      prevWord = ''
      i++
    }
    return i
  }

  scanRange(0, len, false)
  return {
    strings,
    templateTCalls,
    codeNoComments: outChars.join(''),
  }
}

/**
 * Walk src/ collecting all production source files (.ts/.tsx).
 * Excludes non-UI/generated/test directories: src/i18n, src/demo, src/api/generated.
 */
export function listSourceFiles() {
  const files = []
  const walk = (dir) => {
    for (const name of readdirSync(dir)) {
      if (name === 'i18n' || name === 'demo' || name === 'node_modules' || name === '.vite') continue
      const full = join(dir, name)
      const st = statSync(full)
      if (st.isDirectory()) {
        const relDir = 'src/' + relative(SRC_DIR, full).replace(/\\/g, '/')
        if (relDir === 'src/api/generated') continue
        walk(full)
      } else if (/\.(ts|tsx)$/.test(name) && !/\.(test|spec)\.(ts|tsx)$/.test(name)) {
        files.push(full)
      }
    }
  }
  walk(SRC_DIR)
  files.sort()
  return files
}

/** Map a src-relative path (e.g. 'src/pages/cc/calls/index.tsx') to its owning i18n shard. */
export function classifyFile(rel) {
  if (
    rel.startsWith('src/pages/ai/') ||
    rel.startsWith('src/pages/system/ai-models/') ||
    rel.startsWith('src/pages/system/ai-usage/') ||
    rel.startsWith('src/pages/system/ai-quotas/') ||
    rel.startsWith('src/api/ai/') ||
    /^src\/components\/common\/Ai/.test(rel) ||
    rel === 'src/components/common/aiPreviewUtils.ts'
  ) {
    return 'ai'
  }
  if (
    rel.startsWith('src/pages/system/') ||
    rel.startsWith('src/api/system/') ||
    rel.startsWith('src/api/notify/')
  ) {
    return 'system'
  }
  if (rel.startsWith('src/pages/cc/') || rel.startsWith('src/api/cc/')) {
    return 'cc'
  }
  if (
    rel.startsWith('src/pages/monitor/') ||
    rel.startsWith('src/components/monitor/') ||
    rel.startsWith('src/api/monitor/')
  ) {
    return 'monitor'
  }
  if (
    rel.startsWith('src/pages/im/') ||
    rel.startsWith('src/api/im/') ||
    rel === 'src/utils/imContact.ts'
  ) {
    return 'im'
  }
  if (
    rel.startsWith('src/pages/bpm/') ||
    rel.startsWith('src/components/bpm/') ||
    rel.startsWith('src/api/bpm/')
  ) {
    return 'bpm'
  }
  if (
    rel.startsWith('src/pages/ticket/') ||
    rel === 'src/components/ticket/TicketDetailDrawer.tsx' ||
    rel.startsWith('src/api/ticket/')
  ) {
    return 'ticket'
  }
  if (rel.startsWith('src/pages/mobile/')) {
    return 'mobile'
  }
  return 'core'
}

/** Extract all menu titles seeded by Go backend menu_seed.go (rendered via t(menu.title)). */
export function readBackendMenuTitles() {
  if (!existsSync(MENU_SEED_GO)) return []
  const src = readFileSync(MENU_SEED_GO, 'utf8')
  const titles = new Set()
  const re = /Title:\s*"([^"]+)"/g
  let m
  while ((m = re.exec(src))) {
    if (CJK_RE.test(m[1])) titles.add(m[1])
  }
  return [...titles]
}

/**
 * Parse TABLE_TOOLBAR_PRESETS entries `{ title, description }` so each toolbar description
 * is attributed to the domain(s) of the page(s) that render that toolbar title rather than
 * inflating core.json.
 */
function parseTableToolbarPresets(code) {
  const entries = []
  const blockRe =
    /^  (?:'([^']+)'|"([^"]+)"|([\u4e00-\u9fff][\w\u4e00-\u9fff/ -]*?)):\s*\{([\s\S]*?)^  \},/gm
  let m
  while ((m = blockRe.exec(code))) {
    const title = (m[1] || m[2] || m[3] || '').trim()
    const body = m[4]
    const dm = body.match(/description:\s*'([^']+)'|description:\s*"([^"]+)"/)
    const description = dm ? (dm[1] || dm[2] || '') : ''
    if (title) entries.push({ title, description })
  }
  return entries
}

/**
 * Scan the entire frontend source tree + Go menu_seed.go and build:
 *   - tKeys: Set<string> of all CJK literal keys passed to t(...)
 *   - allReferencedStrings: Set<string> of every string literal / unquoted CJK prop key / menu_seed title
 *   - keyDomains: Map<string, Set<string>> mapping every referenced CJK string to its consuming domain(s)
 *   - templateTCalls: Array<{ rel, line, raw }>
 *   - scannedFiles: Array<{ full, rel, domain, code, lex }>
 */
export function scanWorkspace() {
  const files = listSourceFiles()
  const tKeys = new Set()
  const allReferencedStrings = new Set()
  const keyDomains = new Map()
  const templateTCalls = []
  const scannedFiles = []

  const addDomain = (key, domain) => {
    if (!key) return
    allReferencedStrings.add(key)
    let set = keyDomains.get(key)
    if (!set) {
      set = new Set()
      keyDomains.set(key, set)
    }
    set.add(domain)
  }

  let toolbarPresetsCode = ''
  for (const full of files) {
    const rel = 'src/' + relative(SRC_DIR, full).replace(/\\/g, '/')
    const domain = classifyFile(rel)
    const code = readFileSync(full, 'utf8')
    const lex = lexSource(code)
    scannedFiles.push({ full, rel, domain, code, lex })

    for (const tc of lex.templateTCalls) {
      templateTCalls.push({ rel, line: tc.line, raw: tc.raw })
    }

    if (rel === 'src/components/common/tableToolbarPresets.tsx') {
      toolbarPresetsCode = lex.codeNoComments
      continue
    }

    for (const s of lex.strings) {
      if (s.isTCall && CJK_RE.test(s.value)) {
        tKeys.add(s.value)
      }
      if (CJK_RE.test(s.value)) {
        addDomain(s.value, domain)
      }
    }

    // Unquoted CJK object property keys
    const unqRe = /^\s*([\u4e00-\u9fff][\w\u4e00-\u9fff/ -]*?)\s*:/gm
    let um
    while ((um = unqRe.exec(lex.codeNoComments))) {
      addDomain(um[1].trim(), domain)
    }
  }

  // Attribute TABLE_TOOLBAR_PRESETS titles & descriptions to the domains that actually use each title
  if (toolbarPresetsCode) {
    for (const { title, description } of parseTableToolbarPresets(toolbarPresetsCode)) {
      const owners = keyDomains.get(title)
      const targetDomains = owners && owners.size > 0 ? [...owners] : ['core']
      for (const d of targetDomains) {
        if (CJK_RE.test(title)) addDomain(title, d)
        if (description && CJK_RE.test(description)) addDomain(description, d)
      }
    }
  }

  // Backend menu titles always render inside MainLayout -> core
  for (const title of readBackendMenuTitles()) {
    addDomain(title, 'core')
  }

  return { tKeys, allReferencedStrings, keyDomains, templateTCalls, scannedFiles }
}

/** Decide canonical shard for a key based on the set of domains referencing it. */
export function resolveTargetShard(domains) {
  if (!domains || domains.size === 0) return 'core'
  if (domains.has('core') || domains.size > 1) return 'core'
  return [...domains][0]
}

/** Load all shard JSON files from src/i18n/en/*.json. */
export function loadEnShards() {
  const shards = {}
  const merged = {}
  const duplicates = [] // { key, shards: [a, b] }
  const seenIn = new Map()

  for (const name of SHARDS) {
    const file = join(EN_DIR, `${name}.json`)
    const data = existsSync(file) ? JSON.parse(readFileSync(file, 'utf8')) : {}
    shards[name] = data
    for (const [k, v] of Object.entries(data)) {
      if (seenIn.has(k)) {
        duplicates.push({ key: k, shards: [seenIn.get(k), name] })
      } else {
        seenIn.set(k, name)
      }
      merged[k] = v
    }
  }

  return { shards, merged, seenIn, duplicates }
}
