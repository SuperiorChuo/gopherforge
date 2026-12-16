#!/usr/bin/env node
// 分片词典骨架生成 / 孤儿清理 / 分片重排工具（配合 src/i18n/en/*.json）。
// 用法：
//   node scripts/i18n/extract.mjs              # 预览缺失 key、孤儿 key 与分片错位
//   node scripts/i18n/extract.mjs --write      # 将缺失 key 写入对应域分片（空串占位）
//   node scripts/i18n/extract.mjs --prune      # 清理所有孤儿 key
//   node scripts/i18n/extract.mjs --rebalance  # 按消费域将全部词条归一化到最佳分片
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import {
  EN_DIR,
  SHARDS,
  loadEnShards,
  resolveTargetShard,
  scanWorkspace,
} from './shared.mjs'

const WRITE = process.argv.includes('--write')
const PRUNE = process.argv.includes('--prune')
const REBALANCE = process.argv.includes('--rebalance')

const { shards, merged, seenIn } = loadEnShards()
const { tKeys, allReferencedStrings, keyDomains } = scanWorkspace()

const missing = [...tKeys].filter((k) => !(k in merged)).sort()
const orphans = Object.keys(merged).filter((k) => !allReferencedStrings.has(k)).sort()
const misplaced = []
for (const [key, shard] of seenIn.entries()) {
  const domains = keyDomains.get(key)
  if (!domains || domains.size === 0) continue
  const target = resolveTargetShard(domains)
  if (shard !== target) misplaced.push({ key, from: shard, to: target })
}

if (!missing.length && !orphans.length && (!REBALANCE || !misplaced.length)) {
  console.log(`✅ src/i18n/en/*.json 已同步（${Object.keys(merged).length} 条 key，0 缺失，0 孤儿）`)
  process.exit(0)
}

if (missing.length) {
  console.log(`缺失 ${missing.length} 个 t() key:`)
  for (const k of missing) {
    const target = resolveTargetShard(keyDomains.get(k))
    console.log(`  [${target}] ${JSON.stringify(k)}: ""`)
  }
}
if (orphans.length) {
  console.log(`孤儿 ${orphans.length} 个 key:`)
  for (const k of orphans.slice(0, 30)) {
    console.log(`  [${seenIn.get(k)}] ${JSON.stringify(k)}`)
  }
  if (orphans.length > 30) console.log(`  … 其余 ${orphans.length - 30} 个`)
}
if (misplaced.length) {
  console.log(`可重排分片 ${misplaced.length} 个 key`)
}

if (!WRITE && !PRUNE && !REBALANCE) {
  process.exit(0)
}

const nextShards = Object.fromEntries(SHARDS.map((s) => [s, { ...shards[s] }]))

if (WRITE) {
  for (const k of missing) {
    const target = resolveTargetShard(keyDomains.get(k))
    nextShards[target][k] = ''
  }
}

if (PRUNE) {
  for (const k of orphans) {
    for (const s of SHARDS) delete nextShards[s][k]
  }
}

if (REBALANCE) {
  const allEntries = {}
  for (const s of SHARDS) {
    Object.assign(allEntries, nextShards[s])
    nextShards[s] = {}
  }
  for (const [k, v] of Object.entries(allEntries)) {
    const target = resolveTargetShard(keyDomains.get(k))
    nextShards[target][k] = v
  }
}

mkdirSync(EN_DIR, { recursive: true })
let total = 0
for (const s of SHARDS) {
  const sorted = {}
  for (const k of Object.keys(nextShards[s]).sort()) {
    sorted[k] = nextShards[s][k]
  }
  writeFileSync(join(EN_DIR, `${s}.json`), JSON.stringify(sorted, null, 2) + '\n')
  total += Object.keys(sorted).length
}
console.log(`✅ 已更新 ${EN_DIR}/*.json（共 ${total} 条 key）`)
