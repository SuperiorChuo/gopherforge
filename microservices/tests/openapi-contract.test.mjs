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
    '/api/v1/cc/calls/{uuid}/recording/pause',
    '/api/v1/cc/calls/{uuid}/recording/resume',
    '/api/v1/cc/calls/{uuid}/voice-stream/start',
    '/api/v1/cc/calls/{uuid}/voice-stream/stop',
    '/api/v1/cc/calls/{uuid}/live-transcript',
    '/api/v1/cc/internal/voice-stream',
    '/api/v1/cc/live-alerts',
    '/api/v1/cc/live-alerts/{id}/ack',
    '/api/v1/cc/reports/quality',
    '/api/v1/cc/acd/queues',
    '/api/v1/cc/acd/queues/{id}',
    '/api/v1/cc/acd/queues/{id}/stats',
    '/api/v1/cc/acd/skills',
    '/api/v1/cc/acd/skills/{id}',
    '/api/v1/cc/acd/agents/skills',
    '/api/v1/cc/acd/agents/{user_id}/skills',
    '/api/v1/cc/acd/agents/capacity',
    '/api/v1/cc/acd/agents/me/state',
    '/api/v1/cc/acd/omnichannel/slot',
    '/api/v1/cc/acd/wallboard',
    '/api/v1/cc/acd/enqueue',
    '/api/v1/cc/caller-ids',
    '/api/v1/cc/caller-ids/{id}',
    '/api/v1/cc/campaigns/{id}/dialer/start',
    '/api/v1/cc/campaigns/{id}/dialer/pause',
    '/api/v1/cc/campaigns/{id}/dialer/stats',
    '/api/v1/cc/cluster/nodes',
    '/api/v1/cc/cluster/nodes/{id}',
    '/api/v1/cc/cluster/nodes/{id}/drain',
    '/api/v1/cc/cluster/topology',
    '/api/v1/cc/cluster/sip-domains',
    '/api/v1/cc/sip-domain',
    '/api/v1/cc/voicebots',
    '/api/v1/cc/voicebots/{id}',
    '/api/v1/cc/calls/{uuid}/voicebot/start',
    '/api/v1/cc/calls/{uuid}/voicebot/stop',
    '/api/v1/cc/calls/{uuid}/voicebot/handoff',
    '/api/v1/cc/calls/{uuid}/voicebot/turn',
    '/api/v1/cc/calls/{uuid}/voicebot/session',
    '/api/v1/cc/voicebot/sessions',
    '/api/v1/cc/voicebot/sessions/{id}',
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

  const voicebotOps = [
    ['get', '/api/v1/cc/voicebots', null, '#/components/schemas/CcVoicebotListResponseEnvelope'],
    ['post', '/api/v1/cc/voicebots', '#/components/schemas/CcVoicebotSaveRequest', '#/components/schemas/CcVoicebotResponseEnvelope'],
    ['put', '/api/v1/cc/voicebots/{id}', '#/components/schemas/CcVoicebotUpdateRequest', '#/components/schemas/CcVoicebotResponseEnvelope'],
    ['delete', '/api/v1/cc/voicebots/{id}', null, '#/components/schemas/DeletedResultEnvelope'],
    ['post', '/api/v1/cc/calls/{uuid}/voicebot/start', '#/components/schemas/CcVoicebotStartRequest', '#/components/schemas/CcVoicebotSessionResponseEnvelope'],
    ['post', '/api/v1/cc/calls/{uuid}/voicebot/stop', '#/components/schemas/CcVoicebotStopRequest', '#/components/schemas/CcVoicebotSessionResponseEnvelope'],
    ['post', '/api/v1/cc/calls/{uuid}/voicebot/handoff', '#/components/schemas/CcVoicebotHandoffRequest', '#/components/schemas/CcVoicebotHandoffResponseEnvelope'],
    ['post', '/api/v1/cc/calls/{uuid}/voicebot/turn', '#/components/schemas/CcVoicebotTurnRequest', '#/components/schemas/CcVoicebotTurnResponseEnvelope'],
    ['get', '/api/v1/cc/calls/{uuid}/voicebot/session', null, '#/components/schemas/CcVoicebotCallSessionResponseEnvelope'],
    ['get', '/api/v1/cc/voicebot/sessions', null, '#/components/schemas/CcVoicebotSessionListResponseEnvelope'],
    ['get', '/api/v1/cc/voicebot/sessions/{id}', null, '#/components/schemas/CcVoicebotSessionResponseEnvelope'],
  ];
  for (const [method, routePath, wantReqRef, wantResRef] of voicebotOps) {
    const op = spec.paths?.[routePath]?.[method];
    assert.ok(op, `missing Phase 4 voicebot operation: ${method.toUpperCase()} ${routePath}`);
    assert.ok(Array.isArray(op.security) && op.security.length > 0, `missing BearerAuth on ${method.toUpperCase()} ${routePath}`);
    assert.equal(op.responses?.['200']?.content?.['application/json']?.schema?.$ref, wantResRef);
    if (wantReqRef) {
      assert.equal(op.requestBody?.content?.['application/json']?.schema?.$ref, wantReqRef);
    } else {
      assert.equal(op.requestBody, undefined);
    }
  }
  assert.deepEqual(schemas.CcVoiceStreamStartRequest?.properties?.mode?.enum, ['live', 'amd', 'bot']);
  assert.deepEqual(schemas.CcVoicebotCallSessionResponse?.properties?.session?.anyOf, [
    { $ref: '#/components/schemas/CcVoicebotSession' },
    { type: 'null' },
  ]);

  const clusterSipDomainOps = [
    ['get', '/api/v1/cc/cluster/nodes', null, false, '#/components/schemas/CcFsNodeListResponseEnvelope'],
    ['post', '/api/v1/cc/cluster/nodes', '#/components/schemas/CcFsNodeSaveRequest', true, '#/components/schemas/CcFsNodeResponseEnvelope'],
    ['put', '/api/v1/cc/cluster/nodes/{id}', '#/components/schemas/CcFsNodeSaveRequest', true, '#/components/schemas/CcFsNodeResponseEnvelope'],
    ['delete', '/api/v1/cc/cluster/nodes/{id}', null, false, '#/components/schemas/DeletedResultEnvelope'],
    ['post', '/api/v1/cc/cluster/nodes/{id}/drain', '#/components/schemas/CcFsNodeDrainRequest', false, '#/components/schemas/CcFsNodeResponseEnvelope'],
    ['get', '/api/v1/cc/cluster/topology', null, false, '#/components/schemas/CcClusterTopologyResponseEnvelope'],
    ['get', '/api/v1/cc/cluster/sip-domains', null, false, '#/components/schemas/CcSipDomainListResponseEnvelope'],
    ['get', '/api/v1/cc/sip-domain', null, false, '#/components/schemas/CcTenantSipDomainResponseEnvelope'],
    ['put', '/api/v1/cc/sip-domain', '#/components/schemas/CcSipDomainSaveRequest', true, '#/components/schemas/CcSipDomainResponseEnvelope'],
  ];
  for (const [method, routePath, wantReqRef, wantReqRequired, wantResRef] of clusterSipDomainOps) {
    const op = spec.paths?.[routePath]?.[method];
    assert.ok(op, `missing Phase 3 cluster/SIP domain operation: ${method.toUpperCase()} ${routePath}`);
    assert.ok(Array.isArray(op.security) && op.security.length > 0, `missing BearerAuth on ${method.toUpperCase()} ${routePath}`);
    assert.equal(op.responses?.['200']?.content?.['application/json']?.schema?.$ref, wantResRef);
    if (wantReqRef) {
      assert.equal(op.requestBody?.content?.['application/json']?.schema?.$ref, wantReqRef);
      assert.equal(Boolean(op.requestBody?.required), wantReqRequired);
    } else {
      assert.equal(op.requestBody, undefined);
    }
  }
  assert.deepEqual(schemas.CcFsNode?.properties?.status?.enum, ['active', 'draining', 'offline']);
  assert.deepEqual(schemas.CcSipDomain?.properties?.rtp_profile?.enum, ['rtpengine', 'direct', 'coturn']);
  assert.deepEqual(schemas.CcTenantSipDomainResponse?.properties?.domain?.anyOf, [
    { $ref: '#/components/schemas/CcSipDomain' },
    { type: 'null' },
  ]);
  assert.equal(schemas.CcTenantSipDomainResponse?.properties?.active_calls?.type, 'integer');
  assert.equal(schemas.CcClusterTopologyResponse?.properties?.topology?.$ref, '#/components/schemas/CcClusterTopology');
  assert.equal(schemas.CcClusterTopology?.properties?.nodes?.items?.$ref, '#/components/schemas/CcFsNode');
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
    'CcICEServer',
    'CcRecordingPrivacyResult',
    'CcVoiceStreamStartRequest',
    'CcVoiceStreamStateResult',
    'CcLiveTranscriptSegment',
    'CcLiveAlert',
    'CcLiveAlertPage',
    'CcCallLiveTranscript',
    'CcLiveAlertAckResult',
    'CcQualitySummary',
    'CcGatewayQualityRow',
    'CcReportQuality',
    'CcCampaign',
    'CcCampaignSaveRequest',
    'CcDialerControlResult',
    'CcDialerPacingStats',
    'CcACDQueue',
    'CcACDQueueList',
    'CcACDQueueCreateRequest',
    'CcACDQueueUpdateRequest',
    'CcACDQueueStats',
    'CcACDSkill',
    'CcACDSkillList',
    'CcACDSkillCreateRequest',
    'CcACDAgentSkill',
    'CcACDAgentSkillList',
    'CcACDAgentSkillInput',
    'CcACDAgentSkillsSetRequest',
    'CcACDAgentSkillsResult',
    'CcACDAgentCapacity',
    'CcACDAgentCapacityList',
    'CcACDAgentStateUpdateRequest',
    'CcACDOmnichannelSlotRequest',
    'CcACDWallboardSummary',
    'CcACDWallboard',
    'CcACDEnqueueRequest',
    'CcACDEnqueueResult',
    'CcCallerID',
    'CcCallerIDList',
    'CcCallerIDCreateRequest',
    'CcCallerIDUpdateRequest',
    'CcFsNode',
    'CcFsNodeSaveRequest',
    'CcFsNodeListResponse',
    'CcFsNodeResponse',
    'CcFsNodeDrainRequest',
    'CcClusterTopology',
    'CcClusterTopologyResponse',
    'CcSipDomain',
    'CcSipDomainListResponse',
    'CcTenantSipDomainResponse',
    'CcSipDomainSaveRequest',
    'CcSipDomainResponse',
    'CcVoicebot',
    'CcVoicebotSaveRequest',
    'CcVoicebotUpdateRequest',
    'CcVoicebotListResponse',
    'CcVoicebotResponse',
    'CcVoicebotToolCall',
    'CcVoicebotTurn',
    'CcVoicebotSession',
    'CcVoicebotSessionResponse',
    'CcVoicebotCallSessionResponse',
    'CcVoicebotSessionListResponse',
    'CcVoicebotStartRequest',
    'CcVoicebotStopRequest',
    'CcVoicebotHandoffRequest',
    'CcVoicebotHandoffResponse',
    'CcVoicebotTurnRequest',
    'CcVoicebotTurnResponse',
    'NotifyMessage',
  ]) {
    assert.ok(types.includes(`${schemaName}:`), `missing generated TS DTO schema: ${schemaName}`);
  }
});
