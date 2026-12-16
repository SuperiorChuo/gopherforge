#!/usr/bin/env node
// 全量前端 i18n 兜底检查（message-as-key 策略 + 按域分片 en/*.json）。
// 无 MIGRATED 白名单：扫描 src/ 下全部 UI .tsx 文件（仅排除 src/demo、src/i18n、src/api/generated 与测试文件）。
// 检查项（任一失败即 exit 1）：
//   1. 全量 UI .tsx 零展示位中文泄露（裸 JSX 文本、展示属性、message/notification、动态 label/title/description）
//   2. 零 t(`...${...}...`) 模板插值误用
//   3. 零缺失 t() 字面 key & 零缺失后端 menu_seed.go 菜单标题
//   4. 零孤儿 key（词典中不再被任何前端源码或 menu_seed.go 引用的死词条）
//   5. 零跨分片重复 key、零空值、零英文译文含中文字符
//   6. 分片归属正确（core / 跨域共享 key 必须在 core.json，单域 key 必须在对应域分片或 core.json）
//
// 用法：node scripts/i18n/check.mjs [-v]
import {
  CJK_RE,
  SHARDS,
  loadEnShards,
  readBackendMenuTitles,
  resolveTargetShard,
  scanWorkspace,
} from './shared.mjs'

const VERBOSE = process.argv.includes('-v')

// 展示类 JSX 属性（TableToolbar/GlassEmpty/StatusPill 等内部会 t(prop)，故在词典中视为合法；不在词典即漏网）
const DISPLAY_JSX_ATTRS = [
  'title',
  'placeholder',
  'label',
  'aria-label',
  'text',
  'description',
  'content',
  'extra',
  'okText',
  'cancelText',
]
const ATTR_STR_RE = new RegExp(
  `\\b(?:${DISPLAY_JSX_ATTRS.join('|')})="([^"]*[\\u4e00-\\u9fff][^"]*)"`,
  'g',
)
const ATTR_EXPR_RE = new RegExp(
  `\\b(?:${DISPLAY_JSX_ATTRS.join('|')})=\\{([^}]*[\\u4e00-\\u9fff][^}]*)\\}`,
  'g',
)
const EXPR_STR_RE = /['"]([^'"]*[\u4e00-\u9fff][^'"]*)['"]/g
const MSG_CALL_RE =
  /(?:message|notification)\.[a-z]+\(\s*['"`]([^'"`]*[\u4e00-\u9fff][^'"`]*)['"`]/g
const UI_PROP_RE =
  /\b(?:title|label|description|text):\s*(['"])((?:\\.|(?!\1)[^\\\n])*[\u4e00-\u9fff](?:\\.|(?!\1)[^\\\n])*)\1/g

// 极窄技术白名单（非用户界面未译串：外语自称 / JSON Schema 示例值）
const INTENTIONAL_TECHNICAL_LITERALS = new Set([
  'src/pages/im/desk/ComposerBar.tsx::日本語 (JA)',
  'src/pages/ai/agents/tools-panel.tsx::查询参数',
])

// 含有动态 UI 展示标签（由页面 t(meta.label) 消费）的非 .tsx 元数据文件
const UI_METADATA_TS_FILES = new Set([
  'src/api/bpm/metadata.ts',
  'src/api/cc/calls.ts',
  'src/api/ticket/index.ts',
  'src/pages/ai/agents/_shared.ts',
  'src/pages/mobile/nav.ts',
  'src/pages/system/department/org-chart/orgChartMeta.ts',
])

const { shards, merged: en, seenIn, duplicates } = loadEnShards()
const { tKeys, allReferencedStrings, keyDomains, templateTCalls, scannedFiles } = scanWorkspace()

const isAllowedTechnical = (rel, text) =>
  INTENTIONAL_TECHNICAL_LITERALS.has(`${rel}::${text}`)

const inDict = (text) => text in en || text.trim() in en

const leaks = [] // { rel, ln, kind, text }
let tsxCount = 0

for (const { rel, lex } of scannedFiles) {
  const isTsx = rel.endsWith('.tsx')
  const isMetaTs = UI_METADATA_TS_FILES.has(rel)
  if (!isTsx && !isMetaTs) continue
  if (isTsx) tsxCount++

  const lines = lex.codeNoComments.split('\n')
  lines.forEach((line, idx) => {
    const ln = idx + 1

    if (isTsx) {
      // a. 裸 JSX 文本中文（即便在词典里也不应裸写，必须包 t()）
      const jsxText = line.match(/>([^<>{}]*[\u4e00-\u9fff][^<>{}]*)</)
      if (jsxText) {
        const text = jsxText[1].trim()
        if (!isAllowedTechnical(rel, text)) {
          leaks.push({ rel, ln, kind: 'jsx-text', text })
        }
      }

      // b. JSX 展示属性字符串值（attr="中文"）
      ATTR_STR_RE.lastIndex = 0
      let am
      while ((am = ATTR_STR_RE.exec(line))) {
        const text = am[1].trim()
        if (!inDict(text) && !isAllowedTechnical(rel, text)) {
          leaks.push({ rel, ln, kind: 'jsx-attr', text })
        }
      }

      // c. JSX 展示属性表达式中的裸中文串（attr={cond ? '中文A' : '中文B'}）
      ATTR_EXPR_RE.lastIndex = 0
      let em
      while ((em = ATTR_EXPR_RE.exec(line))) {
        const expr = em[1]
        EXPR_STR_RE.lastIndex = 0
        let sm
        while ((sm = EXPR_STR_RE.exec(expr))) {
          const before = expr.slice(0, sm.index)
          if (/(?:^|[^\w.])(?:i18n\.)?t\(\s*$/.test(before)) continue
          const text = sm[1].replace(/\\n/g, '\n')
          if (!inDict(text) && !isAllowedTechnical(rel, text)) {
            leaks.push({ rel, ln, kind: 'jsx-expr', text })
          }
        }
      }

      // d. message.*/notification.* 未包 t() 的字符串参数
      MSG_CALL_RE.lastIndex = 0
      let mm
      while ((mm = MSG_CALL_RE.exec(line))) {
        const text = mm[1].trim()
        leaks.push({ rel, ln, kind: 'feedback', text })
      }
    }

    // e. 动态展示对象属性（title:/label:/description:/text:）不在词典中
    UI_PROP_RE.lastIndex = 0
    let pm
    while ((pm = UI_PROP_RE.exec(line))) {
      const text = pm[2].replace(/\\n/g, '\n').replace(/\\(['"])/g, '$1')
      if (!inDict(text) && !isAllowedTechnical(rel, text)) {
        leaks.push({ rel, ln, kind: 'prop', text })
      }
    }
  })
}

let fail = 0
const err = (msg) => {
  console.error('❌ ' + msg)
  fail = 1
}

const showList = (items, fmt) => {
  const shown = VERBOSE ? items : items.slice(0, 12)
  for (const item of shown) console.error('    ' + fmt(item))
  if (!VERBOSE && items.length > 12) {
    console.error(`    … 其余 ${items.length - 12} 项（加 -v 查看全量）`)
  }
}

// 1. UI CJK leaks
if (leaks.length) {
  err(`全量 UI 扫描发现 ${leaks.length} 处中文泄露（覆盖 ${tsxCount} 个 .tsx + ${UI_METADATA_TS_FILES.size} 个元数据文件）:`)
  showList(leaks, (l) => `[${l.kind}] ${l.rel}:${l.ln}  ${JSON.stringify(l.text.slice(0, 50))}`)
} else {
  console.log(`✅ 全量 UI 扫描（${tsxCount} 个 .tsx + ${UI_METADATA_TS_FILES.size} 个元数据文件）零中文泄露`)
}

// 2. Buggy t(`...${...}...`) template interpolations
if (templateTCalls.length) {
  err(`发现 ${templateTCalls.length} 处 t(\`...\${...}...\`) 模板插值误用（请改为 {{var}} 插值参数）:`)
  showList(templateTCalls, (c) => `${c.rel}:${c.line}  ${c.raw}`)
}

// 3. Missing t() keys
const missing = [...tKeys].filter((k) => !(k in en)).sort()
if (missing.length) {
  err(`en/*.json 缺失 ${missing.length} 个已用 t() key（可跑 node scripts/i18n/extract.mjs --write 补骨架）:`)
  showList(missing, (k) => JSON.stringify(k))
} else {
  console.log(`✅ en/*.json 覆盖全部 ${tKeys.size} 个 t() 字面 key`)
}

// 4. Missing backend menu_seed.go titles
const menuTitles = readBackendMenuTitles()
const missingMenus = menuTitles.filter((k) => !(k in shards.core))
if (missingMenus.length) {
  err(`en/core.json 缺失 ${missingMenus.length} 个后端 menu_seed.go 菜单标题:`)
  showList(missingMenus, (k) => JSON.stringify(k))
} else if (menuTitles.length) {
  console.log(`✅ en/core.json 覆盖全部 ${menuTitles.length} 个后端 menu_seed.go 菜单标题`)
}

// 5. Orphan keys
const orphans = Object.keys(en).filter((k) => !allReferencedStrings.has(k)).sort()
if (orphans.length) {
  err(`en/*.json 存在 ${orphans.length} 个孤儿 key（可跑 node scripts/i18n/extract.mjs --prune 清理）:`)
  showList(orphans, (k) => `[${seenIn.get(k)}] ${JSON.stringify(k)}`)
} else {
  console.log(`✅ en/*.json 零孤儿 key（共 ${Object.keys(en).length} 条有效词条，分布于 ${SHARDS.length} 个分片）`)
}

// 6. Duplicate keys across shards
if (duplicates.length) {
  err(`发现 ${duplicates.length} 个跨分片重复 key:`)
  showList(duplicates, (d) => `${JSON.stringify(d.key)} in [${d.shards.join(', ')}]`)
}

// 7. Empty or CJK-containing English values
const emptyVals = Object.entries(en)
  .filter(([, v]) => typeof v !== 'string' || v.trim() === '')
  .map(([k]) => k)
if (emptyVals.length) {
  err(`en/*.json 存在 ${emptyVals.length} 个空译文条目:`)
  showList(emptyVals, (k) => `[${seenIn.get(k)}] ${JSON.stringify(k)}`)
}
const cjkVals = Object.entries(en)
  .filter(([, v]) => typeof v === 'string' && CJK_RE.test(v))
  .map(([k, v]) => ({ key: k, val: v, shard: seenIn.get(k) }))
if (cjkVals.length) {
  err(`en/*.json 存在 ${cjkVals.length} 个英文译文包含中文字符:`)
  showList(cjkVals, (x) => `[${x.shard}] ${JSON.stringify(x.key)} => ${JSON.stringify(x.val)}`)
}

// 8. Shard placement coverage check
const misplaced = []
for (const [key, shard] of seenIn.entries()) {
  const domains = keyDomains.get(key)
  if (!domains || domains.size === 0) continue
  const required = resolveTargetShard(domains)
  // Allowed: exact canonical shard, or core (always loaded).
  if (shard !== required && shard !== 'core') {
    misplaced.push({ key, actual: shard, required, domains: [...domains].sort() })
  }
}
if (misplaced.length) {
  err(`发现 ${misplaced.length} 个分片归属错位 key（可能导致英文模式路由切页缺失译文，跑 --rebalance 修复）:`)
  showList(
    misplaced,
    (m) => `${JSON.stringify(m.key)} in ${m.actual}.json, expected ${m.required}.json (used by ${m.domains.join(', ')})`,
  )
} else {
  console.log(`✅ 全部分片归属校验通过（${SHARDS.map((s) => `${s}:${Object.keys(shards[s]).length}`).join(' / ')}）`)
}

console.log(fail ? '❌ i18n 检查未通过' : '✅ i18n 检查通过')
process.exit(fail)
