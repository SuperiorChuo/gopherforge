import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import {
  extractImMessageText,
  fuzzyMatch,
  pinyinInitials,
  searchCommandEntities,
} from '../src/components/common/commandPaletteSearch.ts'

function srgbChannel(v) {
  const c = v / 255
  return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
}

function luminance([r, g, b]) {
  return 0.2126 * srgbChannel(r) + 0.7152 * srgbChannel(g) + 0.0722 * srgbChannel(b)
}

function contrastRatio(rgb1, rgb2) {
  const l1 = luminance(rgb1)
  const l2 = luminance(rgb2)
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05)
}

function parseColor(raw, bgRgb) {
  const s = raw.trim()
  if (s.startsWith('#')) {
    const hex = s.slice(1)
    const full = hex.length === 3 ? hex.split('').map((c) => c + c).join('') : hex
    const n = Number.parseInt(full, 16)
    return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
  }
  const m = s.match(/^rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)(?:\s*,\s*([\d.]+))?\s*\)$/)
  assert.ok(m, `unexpected color format: ${raw}`)
  const rgb = [Number(m[1]), Number(m[2]), Number(m[3])]
  const a = m[4] === undefined ? 1 : Number(m[4])
  return [
    rgb[0] * a + bgRgb[0] * (1 - a),
    rgb[1] * a + bgRgb[1] * (1 - a),
    rgb[2] * a + bgRgb[2] * (1 - a),
  ]
}

function makeStubFetchers(calls) {
  return {
    listTickets: async (params, config) => {
      calls.push({ fn: 'listTickets', params, config })
      return {
        list: [{ id: 101, ticket_no: 'TK-101', title: '订单发票异常' }],
      }
    },
    getUserList: async (params, config) => {
      calls.push({ fn: 'getUserList', params, config })
      return {
        list: [{ id: 7, username: 'alice', nickname: '爱丽丝' }],
      }
    },
    listTodoTasks: async (params, config) => {
      calls.push({ fn: 'listTodoTasks', params, config })
      return {
        list: [
          { id: 21, instance_id: 301, instance_title: '报销发票审批', node_name: '财务复核' },
          { id: 22, instance_id: 302, instance_title: '休假申请', node_name: '主管审批' },
        ],
      }
    },
    listAllInstances: async (params, config) => {
      calls.push({ fn: 'listAllInstances', params, config })
      return {
        list: [{ id: 301, title: '报销发票审批单', current_node_name: '财务复核', definition_key: 'expense' }],
      }
    },
    listMyInstances: async (params, config) => {
      calls.push({ fn: 'listMyInstances', params, config })
      return {
        list: [
          { id: 301, title: '我的发票报销', current_node_name: '财务复核', definition_key: 'expense' },
          { id: 302, title: '出差申请', current_node_name: '经理审批', definition_key: 'trip' },
        ],
      }
    },
    listAgentDefinitions: async (params, config) => {
      calls.push({ fn: 'listAgentDefinitions', params, config })
      return {
        list: [
          { id: 11, agent_key: 'invoice_bot', name: '发票核验助手', description: '自动识别发票真伪' },
          { id: 12, agent_key: 'hr_bot', name: '人事助手', description: '考勤政策问答' },
        ],
      }
    },
    getKbDocuments: async (params, config) => {
      calls.push({ fn: 'getKbDocuments', params, config })
      return {
        list: [{ id: 41, title: '电子发票报销规范', source_type: 'markdown' }],
      }
    },
    listAgentConversations: async (scope, skillGroupId, config) => {
      calls.push({ fn: 'listAgentConversations', scope, skillGroupId, config })
      return {
        list: [
          {
            id: 1,
            public_id: 'conv-abc12345',
            visitor_id: 88,
            visitor_name: '张三',
            last_message_preview: '请问发票何时开具？',
          },
          {
            id: 2,
            public_id: 'conv-def67890',
            visitor_id: 89,
            visitor_name: '李四',
            last_message_preview: '您好',
          },
        ],
      }
    },
    searchImMessages: async (keyword, limit, config) => {
      calls.push({ fn: 'searchImMessages', keyword, limit, config })
      return {
        list: [
          // Duplicate of conv-abc12345 should be deduped
          { id: 501, conversation_public_id: 'conv-abc12345', content: JSON.stringify({ text: '发票还没收到' }) },
          // New match from message history enriches with visitor name from conv-def67890
          { id: 502, conversation_public_id: 'conv-def67890', content: JSON.stringify({ text: '需要增值税专票发票抬头' }) },
        ],
      }
    },
  }
}

test('CommandPalette entity search queries all 7 entity types with silent+signal, dedupes IM, and formats deep links', async () => {
  const calls = []
  const controller = new AbortController()
  const hits = await searchCommandEntities({
    query: '发票',
    signal: controller.signal,
    permissions: {
      tickets: true,
      users: true,
      bpmTasks: true,
      bpmInstances: true,
      bpmAllInstances: true,
      aiAgents: true,
      aiKb: true,
      imConversations: true,
    },
    fetchers: makeStubFetchers(calls),
    visitorFallbackLabel: '访客',
    pageSize: 5,
  })

  // Every API call carries silent: true (and signal on BPM/AI/IM)
  for (const call of calls) {
    assert.equal(call.config?.silent, true, `${call.fn} must pass silent: true`)
    if (call.fn !== 'listTickets' && call.fn !== 'getUserList') {
      assert.equal(call.config?.signal, controller.signal, `${call.fn} must forward AbortSignal`)
    }
  }
  assert.ok(calls.some((c) => c.fn === 'listAllInstances'), 'platform admin should query listAllInstances')
  assert.ok(!calls.some((c) => c.fn === 'listMyInstances'), 'platform admin should not duplicate listMyInstances')

  const byType = new Map()
  for (const hit of hits) {
    const arr = byType.get(hit.entityType) ?? []
    arr.push(hit)
    byType.set(hit.entityType, arr)
  }

  assert.equal(byType.get('ticket')?.[0]?.path, '/ticket?id=101')
  assert.equal(byType.get('user')?.[0]?.path, '/system/user?keyword=alice')
  assert.equal(byType.get('bpm_task')?.length, 1)
  assert.equal(byType.get('bpm_task')?.[0]?.path, '/bpm/tasks?taskId=21')
  assert.equal(byType.get('bpm_instance')?.[0]?.path, '/bpm/instances?id=301')
  assert.equal(byType.get('ai_agent')?.length, 1)
  assert.equal(byType.get('ai_agent')?.[0]?.path, '/ai/agents')
  assert.equal(byType.get('ai_kb')?.[0]?.path, `/ai/knowledge?keyword=${encodeURIComponent('电子发票报销规范')}`)

  // IM conversations deduped across conversation list + message search
  const imHits = byType.get('im_conversation') ?? []
  assert.equal(imHits.length, 2)
  assert.equal(imHits[0].path, '/im/desk?cid=conv-abc12345')
  assert.equal(imHits[1].path, '/im/desk?cid=conv-def67890')
  assert.equal(imHits[1].label, '李四')
  assert.equal(imHits[1].sublabel, '需要增值税专票发票抬头')
})

test('CommandPalette strictly gates endpoints for non-admin users (zero forbidden calls)', async () => {
  const calls = []
  const hits = await searchCommandEntities({
    query: '发票',
    permissions: {
      tickets: false,
      users: false,
      bpmTasks: true,
      bpmInstances: true,
      bpmAllInstances: false,
      aiAgents: false,
      aiKb: false,
      imConversations: false,
    },
    fetchers: makeStubFetchers(calls),
  })

  const invoked = calls.map((c) => c.fn).sort()
  assert.deepEqual(invoked, ['listMyInstances', 'listTodoTasks'])
  assert.equal(hits.length, 2)
  assert.equal(hits[0].path, '/bpm/tasks?taskId=21')
  assert.equal(hits[1].path, '/bpm/instances?id=301')
})

test('CommandPalette skips short queries, discards aborted searches, and tolerates partial endpoint failures', async () => {
  const calls = []
  const shortHits = await searchCommandEntities({
    query: 'a',
    permissions: {
      tickets: true,
      users: true,
      bpmTasks: true,
      bpmInstances: true,
      bpmAllInstances: true,
      aiAgents: true,
      aiKb: true,
      imConversations: true,
    },
    fetchers: makeStubFetchers(calls),
  })
  assert.deepEqual(shortHits, [])
  assert.equal(calls.length, 0)

  // In-flight abort discards stale results
  const controller = new AbortController()
  const fetchers = makeStubFetchers(calls)
  fetchers.listTickets = async () => {
    controller.abort()
    return { list: [{ id: 1, ticket_no: 'TK-1', title: 'stale' }] }
  }
  const abortedHits = await searchCommandEntities({
    query: 'stale',
    signal: controller.signal,
    permissions: {
      tickets: true,
      users: false,
      bpmTasks: false,
      bpmInstances: false,
      bpmAllInstances: false,
      aiAgents: false,
      aiKb: false,
      imConversations: false,
    },
    fetchers,
  })
  assert.deepEqual(abortedHits, [])

  // Partial failure via Promise.allSettled keeps healthy results
  const resilientFetchers = makeStubFetchers([])
  resilientFetchers.listTickets = async () => Promise.reject(new Error('503'))
  resilientFetchers.searchImMessages = async () => Promise.reject(new Error('503'))
  const partialHits = await searchCommandEntities({
    query: '发票',
    permissions: {
      tickets: true,
      users: false,
      bpmTasks: false,
      bpmInstances: false,
      bpmAllInstances: false,
      aiAgents: true,
      aiKb: true,
      imConversations: true,
    },
    fetchers: resilientFetchers,
  })
  assert.ok(partialHits.some((h) => h.entityType === 'ai_agent'))
  assert.ok(partialHits.some((h) => h.entityType === 'ai_kb'))
  assert.ok(partialHits.some((h) => h.entityType === 'im_conversation'))
})

test('CommandPalette pinyin initials & IM message text extraction helpers work cleanly', () => {
  assert.equal(pinyinInitials('工单中心'), 'gdzx')
  assert.equal(fuzzyMatch('工单中心', pinyinInitials('工单中心'), 'gd'), true)
  assert.equal(extractImMessageText('{"text":"你好世界"}'), '你好世界')
  assert.equal(extractImMessageText('plain text'), 'plain text')
})

test('P2-4 WCAG AA contrast ratios in App.tsx and mobile.css meet >= 4.5:1 across light and dark surfaces', () => {
  const appSrc = readFileSync(new URL('../src/App.tsx', import.meta.url), 'utf8')
  const darkBlock = appSrc.slice(appSrc.indexOf('const darkTheme'), appSrc.indexOf('const lightTheme'))
  const lightBlock = appSrc.slice(appSrc.indexOf('const lightTheme'), appSrc.indexOf('type ThemeViewTransition'))

  const grab = (block, token) => {
    const m = block.match(new RegExp(`${token}:\\s*'([^']+)'`))
    assert.ok(m, `missing token ${token}`)
    return m[1]
  }

  const lightWhite = [255, 255, 255]
  const lightCanvas = parseColor('#edf3fb', lightWhite)
  const lightCard = parseColor('rgba(255, 255, 255, 0.94)', lightCanvas)
  for (const token of ['colorSuccess', 'colorWarning']) {
    const color = grab(lightBlock, token)
    const onWhite = contrastRatio(parseColor(color, lightWhite), lightWhite)
    const onCard = contrastRatio(parseColor(color, lightCard), lightCard)
    assert.ok(onWhite >= 4.5, `Light ${token} (${color}) on #fff = ${onWhite.toFixed(2)} < 4.5`)
    assert.ok(onCard >= 4.5, `Light ${token} (${color}) on card = ${onCard.toFixed(2)} < 4.5`)
  }
  for (const token of ['colorTextSecondary', 'colorTextTertiary']) {
    const color = grab(lightBlock, token)
    const onWhite = contrastRatio(parseColor(color, lightWhite), lightWhite)
    const onCard = contrastRatio(parseColor(color, lightCard), lightCard)
    const onCanvas = contrastRatio(parseColor(color, lightCanvas), lightCanvas)
    assert.ok(onWhite >= 4.5, `Light ${token} (${color}) on #fff = ${onWhite.toFixed(2)} < 4.5`)
    assert.ok(onCard >= 4.5, `Light ${token} (${color}) on card = ${onCard.toFixed(2)} < 4.5`)
    assert.ok(onCanvas >= 4.5, `Light ${token} (${color}) on #edf3fb = ${onCanvas.toFixed(2)} < 4.5`)
  }

  const darkCanvas = parseColor('#0a0b14', [0, 0, 0])
  const darkCard = parseColor('rgba(17, 19, 34, 0.92)', darkCanvas)
  const darkElev = parseColor('rgba(24, 26, 46, 0.9)', darkCanvas)
  const darkTert = grab(darkBlock, 'colorTextTertiary')
  assert.ok(contrastRatio(parseColor(darkTert, darkCanvas), darkCanvas) >= 4.5)
  assert.ok(contrastRatio(parseColor(darkTert, darkCard), darkCard) >= 4.5)
  assert.ok(contrastRatio(parseColor(darkTert, darkElev), darkElev) >= 4.5)

  const mobileCss = readFileSync(new URL('../src/pages/mobile/mobile.css', import.meta.url), 'utf8')
  const lightKickerMatch = mobileCss.match(/html\[data-theme='light'\]\s*\.m-brand-kicker\s*\{[^}]*color:\s*([^;]+);/)
  assert.ok(lightKickerMatch, 'missing light .m-brand-kicker color')
  assert.ok(
    contrastRatio(parseColor(lightKickerMatch[1], lightCanvas), lightCanvas) >= 4.5,
    `Light .m-brand-kicker (${lightKickerMatch[1]}) must be >= 4.5:1 on #edf3fb`,
  )

  const darkMutedMatch = mobileCss.match(/\.m-card-value\.is-muted\s*\{[^}]*color:\s*([^;]+);/)
  assert.ok(darkMutedMatch, 'missing dark .m-card-value.is-muted color')
  const darkMobileCard = parseColor('rgba(16, 18, 34, 0.88)', darkCanvas)
  assert.ok(
    contrastRatio(parseColor(darkMutedMatch[1], darkMobileCard), darkMobileCard) >= 4.5,
    `Dark .m-card-value.is-muted (${darkMutedMatch[1]}) must be >= 4.5:1 on dark .m-card`,
  )
})

test('P2-4 mobile dock avoids CSS backdrop-filter when WebGL2 GlassLens is active, and auth-pages.css deduplicates login-shell backdrop-filter', () => {
  const mobileCss = readFileSync(new URL('../src/pages/mobile/mobile.css', import.meta.url), 'utf8')
  const mobileLayout = readFileSync(new URL('../src/pages/mobile/MobileLayout.tsx', import.meta.url), 'utf8')

  const baseTabbarMatch = mobileCss.match(/(?:^|\n)\.m-tabbar\s*\{([^}]*)\}/)
  assert.ok(baseTabbarMatch, 'missing base .m-tabbar rule')
  assert.doesNotMatch(
    baseTabbarMatch[1],
    /backdrop-filter/,
    'base .m-tabbar must not apply CSS backdrop-filter when WebGL2 GlassLens is active',
  )
  assert.match(mobileCss, /\.m-tabbar:not\(\[data-glass-host\]\),\s*\.m-tabbar\[data-glass-off\]\s*\{[^}]*backdrop-filter:/)
  assert.match(mobileLayout, /data-glass-off=\{glassLensActive \? undefined : ''\}/)
  assert.match(mobileLayout, /getGlassEngine/)

  const authCss = readFileSync(new URL('../src/styles/auth-pages.css', import.meta.url), 'utf8')
  const loginShellBackdropRules = authCss.match(/\.login-shell[^{]*\{[^}]*\bbackdrop-filter:/g) ?? []
  assert.equal(
    loginShellBackdropRules.length,
    1,
    `expected 1 deduplicated .login-shell backdrop-filter rule, found ${loginShellBackdropRules.length}`,
  )
  assert.match(authCss, /--login-shell-backdrop:\s*blur\(20px\)\s*saturate\(1\.4\)/)
  assert.match(authCss, /--login-shell-backdrop:\s*blur\(20px\)\s*saturate\(1\.5\)/)
})

test('AiCodeBlock Fast Refresh split: non-component helpers live in aiPreviewUtils.ts only', () => {
  const codeBlock = readFileSync(new URL('../src/components/common/AiCodeBlock.tsx', import.meta.url), 'utf8')
  const utils = readFileSync(new URL('../src/components/common/aiPreviewUtils.ts', import.meta.url), 'utf8')

  assert.match(utils, /export async function exportSvgAsPng/)
  assert.match(utils, /export function downloadBlob/)
  assert.doesNotMatch(codeBlock, /export\s+(?:async\s+)?(?:function|const|let|var|class)\s+/)
})
