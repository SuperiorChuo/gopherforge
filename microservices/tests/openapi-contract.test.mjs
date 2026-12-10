import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import assert from 'node:assert/strict';

// 契约真源：全平台聚合 OpenAPI 3.1（覆盖 6 核心模块 + 6 横向引擎）。

test('platform OpenAPI aggregates all core and horizontal domains', async () => {
  const raw = await readFile(new URL('../services/monitor/docs/openapi.json', import.meta.url), 'utf8');
  const spec = JSON.parse(raw);

  assert.equal(spec.openapi, '3.1.0');
  const requiredPaths = [
    '/api/v1/health',
    '/api/v1/health/live',
    '/api/v1/health/ready',
    '/api/v1/openapi.json',
    '/api/v1/docs',
    '/api/v1/metrics',
    '/api/v1/monitor/server',
    '/api/v1/monitor/redis',
    '/api/v1/monitor/jobs',
    '/api/v1/auth/login',
    '/api/v1/users',
    '/api/v1/menus',
    '/api/v1/logs/audit',
    '/api/v1/files',
    '/api/v1/ai/models',
    '/api/v1/notify/messages',
    '/api/v1/bpm/definitions',
    '/api/v1/im/agent/conversations',
    '/api/v1/ticket/tickets',
    '/api/v1/cc/calls',
  ];
  for (const p of requiredPaths) {
    assert.ok(spec.paths[p], `missing OpenAPI path: ${p}`);
  }
  assert.ok(Object.keys(spec.paths || {}).length >= 300, 'expected full-platform route count >= 300');
  const tagNames = new Set((spec.tags || []).map((t) => t.name));
  for (const expectedTag of ['common', 'auth', 'identity', 'system', 'audit', 'file', 'monitor', 'ai', 'notify', 'bpm', 'im', 'ticket', 'cc']) {
    assert.ok(tagNames.has(expectedTag), `missing OpenAPI tag: ${expectedTag}`);
  }
});

test('optional web generated types file is schema-shaped when present', async () => {
  let types;
  try {
    types = await readFile(new URL('../web/src/api/generated/schema.d.ts', import.meta.url), 'utf8');
  } catch {
    return;
  }
  assert.ok(types.includes('export interface paths') || types.includes('paths'));
  assert.ok(types.includes('/api/v1/auth/login'));
  assert.ok(types.includes('/api/v1/ticket/tickets'));
});
