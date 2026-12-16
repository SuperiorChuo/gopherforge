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

test('platform OpenAPI has zero dangling refs and full domain DTO typing', async () => {
  const raw = await readFile(new URL('../services/monitor/docs/openapi.json', import.meta.url), 'utf8');
  const spec = JSON.parse(raw);
  const schemas = spec.components?.schemas || {};
  assert.ok(Object.keys(schemas).length >= 500, 'expected strong per-domain DTO component schemas');

  const prefix = '#/components/schemas/';
  const dangling = [];
  const walk = (node, loc) => {
    if (!node || typeof node !== 'object') return;
    if (typeof node.$ref === 'string') {
      if (!node.$ref.startsWith(prefix) || !Object.prototype.hasOwnProperty.call(schemas, node.$ref.slice(prefix.length))) {
        dangling.push(`${loc}: ${node.$ref}`);
      }
    }
    for (const [k, v] of Object.entries(node)) {
      if (k !== '$ref') walk(v, `${loc}.${k}`);
    }
  };
  walk(spec.paths, 'paths');
  walk(schemas, 'components.schemas');
  assert.deepEqual(dangling, [], `found dangling $ref targets: ${dangling.slice(0, 10).join(', ')}`);

  let totalOps = 0;
  let typedResp = 0;
  let untypedReq = 0;
  for (const [routePath, methods] of Object.entries(spec.paths || {})) {
    for (const [method, op] of Object.entries(methods || {})) {
      totalOps++;
      const respContent = op.responses?.['200']?.content || {};
      const isTypedResp = Object.entries(respContent).some(([ct, mt]) =>
        (mt?.schema?.$ref && mt.schema.$ref !== '#/components/schemas/ApiResponse') ||
        (ct !== 'application/json' && Boolean(mt?.schema?.type)),
      );
      if (isTypedResp) typedResp++;

      if (op.requestBody) {
        const hasRef = Object.values(op.requestBody.content || {}).some((mt) => Boolean(mt?.schema?.$ref));
        if (!hasRef) untypedReq++;
      }
      if (routePath === '/api/v1/login' && method === 'post') {
        assert.equal(op.security, undefined, 'public login route must remain unauthenticated');
      }
    }
  }
  assert.ok(totalOps >= 700, `expected >= 700 total operations, got ${totalOps}`);
  assert.equal(typedResp, totalOps, `expected 100% typed 200 responses, got ${typedResp}/${totalOps}`);
  assert.equal(untypedReq, 0, `expected 0 untyped request bodies, got ${untypedReq}`);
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
  for (const schemaName of [
    'LoginResponse',
    'OAuth2Client',
    'SystemUser',
    'AuditLog',
    'FileRecord',
    'BpmInstance',
    'Ticket',
    'AgentRun',
    'ImConversation',
    'CcCall',
    'NotifyMessage',
  ]) {
    assert.ok(types.includes(`${schemaName}:`), `missing generated TS DTO schema: ${schemaName}`);
  }
});
