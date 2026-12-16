import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { registerHooks } from 'node:module'
import { fileURLToPath } from 'node:url'
import { after, test } from 'node:test'
import { CJK_RE, SHARDS, loadEnShards } from './i18n/shared.mjs'

const loadedJsonShards = []

const hooks = registerHooks({
  load(url, context, nextLoad) {
    if (url.endsWith('.json') && url.includes('/src/i18n/en/')) {
      const shardName = url.split('/').pop().replace(/\.json$/, '')
      loadedJsonShards.push(shardName)
      const jsonText = readFileSync(fileURLToPath(url), 'utf8')
      return {
        format: 'module',
        shortCircuit: true,
        source: `export default ${jsonText};`,
      }
    }
    return nextLoad(url, context)
  },
})

after(() => {
  hooks.deregister()
})

const {
  default: i18n,
  domainsForPath,
  ensureEnShards,
  loadEnDictionary,
  setTargetLocale,
} = await import('../src/i18n/init.ts')

test('domainsForPath maps desktop, mobile, cross-domain, and core-only routes accurately', () => {
  assert.deepEqual(domainsForPath('/login'), [])
  assert.deepEqual(domainsForPath('/dashboard'), [])
  assert.deepEqual(domainsForPath('/profile'), [])
  assert.deepEqual(domainsForPath('/m/login'), [])

  assert.deepEqual(domainsForPath('/system/user'), ['system'])
  assert.deepEqual(domainsForPath('/system/login-log'), ['system', 'ai'])
  assert.deepEqual(domainsForPath('/system/ai-models'), ['ai'])
  assert.deepEqual(domainsForPath('/system/ai-usage'), ['ai'])
  assert.deepEqual(domainsForPath('/system/ai-quotas'), ['ai'])

  assert.deepEqual(domainsForPath('/cc/calls'), ['cc'])
  assert.deepEqual(domainsForPath('/cc/voice'), ['cc'])
  assert.deepEqual(domainsForPath('/cc/workbench'), ['cc', 'ticket'])

  assert.deepEqual(domainsForPath('/monitor/alerts'), ['monitor'])
  assert.deepEqual(domainsForPath('/im/sites'), ['im'])
  assert.deepEqual(domainsForPath('/im/desk'), ['im', 'ticket'])
  assert.deepEqual(domainsForPath('/im/low-ratings'), ['im', 'ticket'])
  assert.deepEqual(domainsForPath('/ai/agents'), ['ai'])
  assert.deepEqual(domainsForPath('/bpm/tasks'), ['bpm'])
  assert.deepEqual(domainsForPath('/ticket'), ['ticket'])

  assert.deepEqual(domainsForPath('/m'), ['mobile'])
  assert.deepEqual(domainsForPath('/m/tasks/42'), ['mobile', 'bpm'])
  assert.deepEqual(domainsForPath('/m/bpm/start'), ['mobile', 'bpm'])
  assert.deepEqual(domainsForPath('/m/tickets/9'), ['mobile', 'ticket'])
  assert.deepEqual(domainsForPath('/m/ops/alerts'), ['mobile', 'monitor'])
  assert.deepEqual(domainsForPath('/m/directory/users'), ['mobile', 'system'])
})

test('zh mode loads zero English shards (0 kB overhead) and passthroughs interpolated Chinese keys', async () => {
  assert.deepEqual(loadedJsonShards, [])
  await ensureEnShards(['system', 'cc', 'monitor'])
  assert.deepEqual(loadedJsonShards, [])
  assert.equal(i18n.hasResourceBundle('en', 'translation'), false)
  assert.equal(i18n.t('我的未结 {{open}}（超时 {{overdue}}）', { open: 3, overdue: 1 }), '我的未结 3（超时 1）')
})

test('en mode loads core + route shards on demand, merges seamlessly, and translates fixed leaks', async () => {
  await loadEnDictionary('/im/desk')
  await i18n.changeLanguage('en')

  assert.deepEqual([...loadedJsonShards].sort(), ['core', 'im', 'ticket'])

  // Core leaks & fixes
  assert.equal(i18n.t('语音通知'), 'Voice Notifications')
  assert.equal(i18n.t('边缘证书'), 'Edge Certificates')
  assert.equal(i18n.t('暂无待处理工单'), 'No pending tickets')
  assert.equal(
    i18n.t('搜索页面、拼音首字母（如 gd/sp）、工单、用户、审批、知识库、会话或快捷指令…'),
    'Search pages, pinyin initials, tickets, users, approvals, knowledge, conversations, or actions…',
  )
  assert.equal(
    i18n.t('我的未结 {{open}}（超时 {{overdue}}）', { open: 5, overdue: 2 }),
    'My Open Tickets: 5 (2 overdue)',
  )

  // IM shard leaks + multiline \n + leading-space keys
  assert.equal(i18n.t('AI 自动质检中心'), 'AI Auto QA Center')
  assert.equal(i18n.t('高意向'), 'High Intent')
  assert.equal(i18n.t('[内部备注]'), '[Internal Note]')
  assert.equal(i18n.t(' · 访客 #{{id}}', { id: 7 }), ' · Visitor #7')
  assert.equal(
    i18n.t('访客评分 {{n}}/5\n评价：{{a}}\n会话摘要：{{b}}\n会话 ID：{{c}}', {
      n: 2,
      a: 'slow',
      b: 'wait',
      c: 'abc',
    }),
    'Visitor rating 2/5\nRating: slow\nConversation summary: wait\nConversation ID: abc',
  )

  // Ticket shard merged alongside IM desk
  assert.equal(i18n.t('财务开票'), 'Billing & Invoicing')
  assert.equal(i18n.t('沟通记录'), 'Communication')

  // Lazy load CC shard without clobbering previously merged bundles
  await ensureEnShards(['cc'])
  assert.deepEqual([...loadedJsonShards].sort(), ['cc', 'core', 'im', 'ticket'])
  assert.equal(i18n.t('暂无语音通知'), 'No voice notifications')
  assert.equal(i18n.t('正常挂断'), 'Normal Hangup')
  assert.equal(i18n.t('语音通知'), 'Voice Notifications')

  // Switching back to zh stops further shard fetches
  setTargetLocale('zh')
  await i18n.changeLanguage('zh')
  const countBefore = loadedJsonShards.length
  await ensureEnShards(['bpm', 'monitor'])
  assert.equal(loadedJsonShards.length, countBefore)
})

test('i18n sharding & check.mjs structural invariants hold', () => {
  const initSrc = readFileSync(new URL('../src/i18n/init.ts', import.meta.url), 'utf8')
  const checkSrc = readFileSync(new URL('./i18n/check.mjs', import.meta.url), 'utf8')

  assert.doesNotMatch(initSrc, /^import\s+.*from\s+['"]\.\/en\//m, 'init.ts must not statically import en shards')
  assert.doesNotMatch(checkSrc, /\bconst\s+MIGRATED\b/, 'MIGRATED allowlist must remain retired')

  const { shards, duplicates } = loadEnShards()
  assert.equal(duplicates.length, 0, 'shards must not contain duplicate keys')

  const coreMinBytes = Buffer.byteLength(JSON.stringify(shards.core))
  assert.ok(coreMinBytes <= 55 * 1024, `en/core.json minified size ${coreMinBytes}B should stay <= 55 KiB`)

  for (const name of SHARDS) {
    for (const [k, v] of Object.entries(shards[name])) {
      assert.equal(typeof v, 'string', `${name}.json[${k}] must be a string`)
      assert.ok(v.trim().length > 0, `${name}.json[${k}] must not be empty`)
      assert.equal(CJK_RE.test(v), false, `${name}.json[${k}] English value must not contain CJK: ${v}`)
    }
  }
})
