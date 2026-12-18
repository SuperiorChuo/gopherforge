import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, writeFileSync, readFileSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { test } from 'node:test';
import { APP_SERVICES, OWNER, Runtime, assertDaemon, assertNoForeignServices, assertOwned, dockerEnvironment, makePlan, parseArgs, syntheticEnvironment } from '../scripts/ci-swarm.mjs';

const info = { ID: 'isolated-engine', Swarm: { LocalNodeState: 'active', ControlAvailable: true, Nodes: 1 } };
function fixture(root = '/fixture/microservices') {
  const app = { services: {} }, stack = { services: {} }, infra = { services: {} };
  APP_SERVICES.forEach((name, i) => {
    app.services[name] = { build: { context: `${root}/${name === 'frontend' ? 'web' : 'services'}`, dockerfile: name === 'monitor-service' ? 'monitor/Dockerfile' : 'Dockerfile', args: { SERVICE: name.replace('-service', '') } } };
    stack.services[name] = { image: `old-${name}`, environment: { APP_PORT: 8081 + i, DB_SEARCH_PATH: 'owner_svc,public' }, healthcheck: { test: ['CMD-SHELL', 'wget -qO- http://127.0.0.1/'] },
      deploy: { replicas: 1, labels: { 'traefik.http.routers.test.middlewares': 'auth-chain@docker' } },
      networks: { 'go-admin-kit-net': { aliases: [`go-admin-kit-${name.replace('-service', '')}`] } }, ports: [{ published: 13100, target: 80 }] };
  });
  app.services['system-service'].build = { context: root, dockerfile: 'services/system/Dockerfile' };
  app.services.migrate = { build: { context: `${root}/services`, dockerfile: 'migrator/Dockerfile' } };
  stack.services['system-service'].volumes = [{ type: 'bind', source: '/private/developer/certs', target: '/var/lib/go-admin-kit/edgecert' }, { type: 'bind', source: '/private/developer/data', target: '/app/data' }];
  stack.services['system-service'].secrets = [{ source: 'edge_cert_encryption_key', target: 'edge_cert_encryption_key' }];
  stack.services['audit-service'].secrets = [{ source: 'webhook_encryption_key', target: 'webhook_encryption_key' }];
  app.services.gateway = { image: 'traefik:test', command: ['--providers.docker=true', '--providers.swarm=true', '--providers.swarm.network=go-admin-kit-net', '--providers.docker.network=go-admin-kit-net', '--entrypoints.web.http.middlewares=auth-sanitize@docker'],
    labels: { 'traefik.http.middlewares.auth-chain.chain.middlewares': 'auth-sanitize,auth-verify' } };
  app.services.prometheus = { image: 'prom/prometheus:test' };
  for (const name of ['postgres', 'redis', 'nats', 'minio', 'consul']) infra.services[`go-admin-kit-${name}`] = { image: `${name}:test` };
  return { app, stack, infra, root, runId: 'ci-test', env: syntheticEnvironment('ci-test') };
}

// Strict in-memory Docker protocol substitute: unexpected commands fail, never execute Docker.
class FakeDocker {
  constructor(config) { this.config = config; this.calls = []; this.objects = new Map(); this.next = 0; this.info = structuredClone(info); this.migrationExit = 0; }
  add(kind, name, labels = {}, extra = {}) {
    const id = kind === 'volume' ? name : `${kind}-${++this.next}`;
    const item = kind === 'service' ? { ID: id, Spec: { Name: name, Labels: labels } } : { Id: id, Name: name, Labels: labels };
    if (kind === 'container') { item.Config = { Labels: labels }; item.State = { Running: false, ExitCode: 0 }; }
    Object.assign(item, extra); this.objects.set(id, { kind, item }); return id;
  }
  run = (args, options = {}) => {
    this.calls.push({ args, options });
    const [kind, command, ...rest] = args;
    if (kind === 'info') return JSON.stringify(this.info);
    if (kind === 'compose') {
      assert.equal(args[args.indexOf('--env-file') + 1], '.env.example');
      assert.deepEqual(args.slice(-3), ['config', '--format', 'json']);
      assert.equal(options.env.COMPOSE_DISABLE_ENV_FILE, '1');
      assert.equal(options.env.COMPOSE_FILE, undefined);
      assert.notEqual(options.env.POSTGRES_PASSWORD, 'developer-secret');
      const file = args[args.indexOf('-f') + 1];
      return JSON.stringify(this.config[file === 'docker-stack.yml' ? 'stack' : file === 'docker-compose.infra.yml' ? 'infra' : 'app']);
    }
    if (command === 'ls') {
      const filter = args.indexOf('--filter'); const expected = filter < 0 ? null : args[filter + 1].slice('label='.length);
      return [...this.objects.entries()].filter(([, { kind: type, item }]) => type === kind && (!expected || `${OWNER}=${(item.Spec?.Labels || item.Config?.Labels || item.Labels)?.[OWNER]}` === expected)).map(([id]) => id).join('\n');
    }
    if (kind === 'buildx' && command === 'build') {
      const minio = this.config.infra.services['go-admin-kit-minio'];
      assert.deepEqual(rest, ['--load', '--tag', minio.image, minio.build.context]);
      return '';
    }
    if (kind === 'image' && command === 'inspect') return JSON.stringify(rest.map(image => ({ Id: `sha256:${image}`, RepoDigests: [] })));
    if (command === 'inspect') return JSON.stringify(rest.map(id => {
      const entry = this.objects.get(id); assert.ok(entry, `Missing ${kind} ${id}`); assert.equal(entry.kind, kind); return entry.item;
    }));
    if (kind === 'inspect' && command === '--type') return JSON.stringify(rest.slice(1).map(id => ({ Status: { State: 'running', ContainerStatus: { ContainerID: `container-${id}` } } })));
    if (kind === 'stack' && command === 'config') {
      if (this.stackConfigError) throw new Error(this.stackConfigError);
      return readFileSync(args[args.indexOf('--compose-file') + 1], 'utf8');
    }
    if (kind === 'stack' && command === 'deploy') {
      const stack = JSON.parse(readFileSync(args[args.indexOf('--compose-file') + 1], 'utf8')); const runId = args.at(-1);
      for (const [name, spec] of Object.entries(stack.services)) {
        const id = this.add('service', `${runId}_${name}`, spec.deploy.labels); this.objects.get(id).item.taskIDs = [];
        for (let i = 0; i < spec.deploy.replicas; i++) {
          const taskID = `${id}-task-${i}`; this.objects.get(id).item.taskIDs.push(taskID);
          this.objects.set(`container-${taskID}`, { kind: 'container', item: { Id: `container-${taskID}`, Name: `/${taskID}`, Image: `sha256:${spec.image}`,
            Config: { Labels: { ...spec.labels, 'com.docker.swarm.service.id': id } }, State: { Running: true, Health: { Status: 'healthy' } } } });
        }
        if (this.deployFails) throw new Error('injected partial stack failure');
      }
      return '';
    }
    if (kind === 'service' && command === 'ps') return rest.includes('--format') && rest[rest.indexOf('--format') + 1] === '{{json .}}' ? '{}' : this.objects.get(args.at(-1)).item.taskIDs.join('\n');
    if (command === 'create') {
      const labelEntries = args.flatMap((arg, i) => arg === '--label' ? [args[i + 1].split(/=(.*)/s).slice(0, 2)] : []);
      const name = kind === 'container' ? args[args.indexOf('--name') + 1] : kind === 'secret' ? args.at(-2) : args.at(-1);
      const extra = kind === 'volume' ? { Driver: 'local', Scope: 'local', Mountpoint: `/isolated-volumes/${name}`, Options: null } : {};
      if (this.foreignParentMount && name === 'ci-test-edgecert') extra.Options = { type: 'none', o: 'bind', device: '/foreign' };
      return this.add(kind, name, this.volumeRace && kind === 'volume' ? {} : Object.fromEntries(labelEntries), extra);
    }
    if (kind === 'container' && command === 'start') {
      const item = this.objects.get(args.at(-1)).item;
      item.State.Running = !args.includes('--attach'); item.State.ExitCode = item.Name.endsWith('-migrate') ? this.migrationExit : 0;
      return '';
    }
    if (kind === 'exec') {
      if (args.includes('pg_isready')) {
        assert.equal(args[args.indexOf('-h') + 1], '127.0.0.1', 'PG readiness must use TCP, not its bootstrap Unix socket');
        return 'accepting connections';
      }
      if (args.includes('redis-cli')) return 'PONG';
      if (args.some(x => x.includes('/v1/status/leader'))) return '"172.1.1.2:8300"';
      if (args.at(-1).endsWith('/api/v1/targets?state=active')) {
        const targets = [{ labels: { job: 'gateway' }, health: 'up' }];
        for (const [job, spec] of Object.entries(this.config.stack.services)) {
          if (job === 'frontend') continue;
          for (let i = 0; i < spec.deploy.replicas; i++) targets.push({ labels: { job }, health: 'up' });
        }
        this.changeTargets?.(targets);
        return JSON.stringify({ status: 'success', data: { activeTargets: targets } });
      }
      return '{}';
    }
    if (command === 'logs') return 'fixture logs';
    if (kind === 'cp') return '';
    if (command === 'rm') {
      for (const id of rest.filter(x => !x.startsWith('-'))) {
        const entry = this.objects.get(id); assert.ok(entry, `Unexpected remove ${id}`); this.objects.delete(id);
        if (entry.kind === 'service') for (const [key, value] of this.objects) if (value.item.Config?.Labels?.['com.docker.swarm.service.id'] === id) this.objects.delete(key);
      }
      return '';
    }
    throw new Error(`Unexpected Docker call ${args.join(' ')}`);
  };
}
function harness(t) {
  const root = mkdtempSync(resolve(tmpdir(), 'ci-swarm-test-')); t.after(() => rmSync(root, { recursive: true, force: true }));
  const config = fixture(root);
  for (const f of ['docker-compose.yml', 'docker-stack.yml', 'docker-compose.infra.yml', '.env.example']) writeFileSync(resolve(root, f), 'fixture');
  writeFileSync(resolve(root, '.env'), 'POSTGRES_PASSWORD=developer-secret');
  const fake = new FakeDocker(config);
  const runtime = new Runtime(resolve(root, 'state'), { root, runId: 'ci-test', confirmDaemon: info.ID, confirmIsolated: true }, fake.run);
  return { runtime, fake, root };
}

test('requires explicit isolation, daemon identity and single-node manager', () => {
  assertDaemon(info, info.ID, true);
  for (const invalid of [{ ...info, ID: 'development' }, { ...info, Swarm: { ...info.Swarm, Nodes: 2 } }, { ...info, Swarm: { ...info.Swarm, ControlAvailable: false } }]) assert.throws(() => assertDaemon(invalid, info.ID, true));
  assert.throws(() => assertDaemon(info, info.ID, false), /confirm-isolated/);
  assert.throws(() => assertNoForeignServices([{ ID: 'foreign', Spec: { Name: 'development-db', Labels: {} } }], 'ci-test'), /Foreign Swarm/);
});

test('business environment and Compose overrides cannot leak into config parsing', () => {
  assert.deepEqual(dockerEnvironment({ PATH: '/bin', DOCKER_HOST: 'tcp://isolated:2375', POSTGRES_PASSWORD: 'private', COMPOSE_ENV_FILES: '.env', COMPOSE_FILE: 'private.yml', JWT_SECRET: 'private' }), { PATH: '/bin', DOCKER_HOST: 'tcp://isolated:2375' });
  const a = syntheticEnvironment('ci-one'), b = syntheticEnvironment('ci-two');
  assert.notEqual(a.JWT_SECRET, b.JWT_SECRET); assert.notEqual(a.POSTGRES_PASSWORD, b.POSTGRES_PASSWORD); assert.equal(a.ENCRYPTION_KEY.length, 32);
  assert.ok(Number(a.GATEWAY_RATE_AVERAGE) >= 1000 && Number(a.GATEWAY_RATE_BURST) >= 2000, 'CI Swarm must raise gateway ratelimit above product 100/200 defaults for parallel Playwright workers');
});

const monitorAlertSettings = {
  NOTIFY_INTERNAL_BASE_URL: '${NOTIFY_INTERNAL_BASE_URL:-http://go-admin-kit-notify:8095}',
  NOTIFY_INTERNAL_TOKEN: '${NOTIFY_INTERNAL_TOKEN:-}',
  ALERT_WEBHOOK_URL: '${ALERT_WEBHOOK_URL:-}',
  ALERT_WECOM_WEBHOOK_URL: '${ALERT_WECOM_WEBHOOK_URL:-}',
};

for (const file of ['docker-compose.yml', 'docker-stack.yml']) {
  test(`monitor alert wiring in ${file} forwards product settings`, () => {
    const source = readFileSync(new URL(`../${file}`, import.meta.url), 'utf8');
    const service = source.split(/^  monitor-service:\r?\n/m)[1]?.split(/^(?:  [\w-]+:|\S)/m)[0];
    assert.ok(service, `${file} must declare monitor-service`);
    const environment = service.split(/^    environment:\r?\n/m)[1]?.split(/^    \S/m)[0];
    assert.ok(environment, `${file} monitor-service must declare environment`);
    for (const [key, expression] of Object.entries(monitorAlertSettings)) {
      const declarations = [...environment.matchAll(new RegExp(`^      ${key}: (.*)$`, 'gm'))];
      assert.equal(declarations.length, 1, `${file} monitor-service must wire ${key} exactly once`);
      assert.equal(declarations[0][1].trim(), expression, `${file} must forward ${key} with its product default`);
    }
  });
}

test('monitor alert example settings remain empty placeholders', () => {
  const example = readFileSync(new URL('../.env.example', import.meta.url), 'utf8');
  for (const key of Object.keys(monitorAlertSettings)) {
    const declarations = [...example.matchAll(new RegExp(`^${key}=(.*)$`, 'gm'))];
    assert.equal(declarations.length, 1, `.env.example must declare ${key} exactly once`);
    assert.equal(declarations[0][1].trim(), '', `${key} example must not contain credentials or a real destination`);
  }
});

test('monitor alert configuration from parsed stack survives CI planning', () => {
  const config = fixture();
  const supplied = {
    NOTIFY_INTERNAL_BASE_URL: 'http://custom-notify:18095/internal',
    NOTIFY_INTERNAL_TOKEN: 'parsed-stack-test-token',
    ALERT_WEBHOOK_URL: 'https://alerts.example.test/webhook',
    ALERT_WECOM_WEBHOOK_URL: 'https://wecom.example.test/webhook',
  };
  Object.assign(config.stack.services['monitor-service'].environment, supplied);
  assert.notEqual(config.env.NOTIFY_INTERNAL_TOKEN, supplied.NOTIFY_INTERNAL_TOKEN);
  const environment = makePlan(config).stack.services['monitor-service'].environment;
  for (const [key, value] of Object.entries(supplied)) assert.equal(environment[key], value, `CI must preserve parsed ${key}`);
  assert.match(environment.GATEWAY_POLICY_TRUSTED_PROXIES, /(?:^|,)10\.0\.0\.0\/8(?:,|$)/);
});

test('monitor alert empty settings are not synthesized by CI planning', () => {
  const config = fixture();
  const empty = Object.fromEntries(Object.keys(monitorAlertSettings).map(key => [key, '']));
  Object.assign(config.stack.services['monitor-service'].environment, empty);
  const environment = makePlan(config).stack.services['monitor-service'].environment;
  for (const key of Object.keys(empty)) assert.equal(environment[key], '', `CI must not hide empty ${key}`);
});

test('full 13-image plan keeps routing, aliases and schema paths with isolated mounts/secrets', () => {
  const plan = makePlan(fixture());
  assert.equal(Object.keys(plan.bake.target).length, 14); assert.equal(Object.keys(plan.stack.services).length, 13);
  assert.equal(plan.bake.target.migrate.dockerfile, 'migrator/Dockerfile');
  assert.equal(plan.containers.find(c => c.key === 'migrate').image, 'go-admin-kit-migrate:latest');
  assert.equal(plan.stack.services['system-service'].environment.DB_SEARCH_PATH, 'owner_svc,public');
  assert.equal(plan.bake.target['system-service'].context, '/fixture/microservices');
  const init = plan.containers.find(c => c.key === 'init').command.at(-1);
  assert.match(init, /mkdir -p \/edgecert\/traefik-dynamic\/gateway(?:;|\s)/, 'nested gateway mountpoint must exist before its parent volume is mounted read-only');
  assert.match(init, /chown -R 10001:10001 \/edgecert/);
  assert.match(readFileSync(new URL('../services/system/Dockerfile', import.meta.url), 'utf8'), /adduser.*-u 10001/);
  for (const service of Object.values(plan.stack.services)) {
    assert.equal(service.ports, undefined); assert.equal(service.deploy.labels[OWNER], 'ci-test');
    assert.equal(service.deploy.labels['traefik.http.routers.test.middlewares'], 'auth-chain@docker');
    for (const m of service.volumes || []) assert.equal(m.type, 'volume');
  }
  assert.ok(!JSON.stringify(plan.stack).includes('/private/developer'));
  assert.equal(plan.stack.secrets.edge_cert_encryption_key.name, 'ci-test-edge-cert-encryption-key');
  assert.equal(Buffer.from(plan.secretValues.edge_cert_encryption_key, 'base64').length, 32);
  const gateway = plan.containers.find(c => c.key === 'gateway');
  assert.ok(gateway.command.includes('--providers.swarm.network=ci-test-net'));
  assert.ok(gateway.command.includes('--providers.docker.network=ci-test-net'));
  assert.equal(gateway.socket, '/var/run/docker.sock');
  assert.equal(plan.prometheus.scrape_configs.filter(c => c.dns_sd_configs).length, 12);
  assert.equal(plan.prometheus.scrape_configs[0].dns_sd_configs[0].names[0], 'tasks.ci-test_monitor-service');
});

test('monitor writes the actual subdirectory watched by the gateway with no access to its parent volume', async t => {
  const { runtime, fake } = harness(t);
  fake.config.stack.services['monitor-service'].volumes = [{ type: 'bind', source: '/product/certs/traefik-dynamic/gateway', target: '/var/lib/go-admin-kit/gateway' }];
  await runtime.planRun();
  const plan = runtime.plan;
  assert.deepEqual(plan.stack.services['monitor-service'].volumes, [{ type: 'volume', source: 'gateway-policy', target: '/var/lib/go-admin-kit/gateway', read_only: false }]);
  const gateway = plan.containers.find(c => c.key === 'gateway');
  assert.deepEqual(gateway.mounts, [{ source: 'ci-test-edgecert', target: '/var/lib/go-admin-kit/edgecert', readOnly: true }]);
  const init = plan.containers.find(c => c.key === 'init');
  assert.ok(!init.mounts.some(mount => mount.source === 'ci-test-gateway-policy'));
  assert.match(init.command.at(-1), /chown 100:101 \/edgecert\/traefik-dynamic\/gateway/);
  assert.match(init.command.at(-1), /chmod 0700 \/edgecert\/traefik-dynamic\/gateway/);
  await runtime.up();
  const child = fake.calls.find(call => call.args[0] === 'volume' && call.args[1] === 'create' && call.args.at(-1) === 'ci-test-gateway-policy');
  for (const option of ['type=none', 'o=bind', 'device=/isolated-volumes/ci-test-edgecert/traefik-dynamic/gateway']) assert.ok(child.args.includes(option), option);
  await runtime.down();
  const removed = fake.calls.filter(c => c.args[0] === 'volume' && c.args[1] === 'rm').map(c => c.args.at(-1));
  assert.ok(removed.indexOf('ci-test-gateway-policy') < removed.indexOf('ci-test-edgecert'));
});

test('policy directory cannot be derived from a volume backed by an external path', async t => {
  const { runtime, fake } = harness(t);
  fake.foreignParentMount = true;
  await runtime.planRun();
  await assert.rejects(runtime.up(), /local volume/);
  assert.equal(fake.calls.some(c => c.args[0] === 'volume' && c.args[1] === 'create' && c.args.at(-1) === 'ci-test-gateway-policy'), false);
});

test('Prometheus scrapes each backend on its published metrics path', () => {
  const jobs = makePlan(fixture()).prometheus.scrape_configs;
  assert.equal(jobs.find(job => job.job_name === 'monitor-service').metrics_path, '/api/v1/metrics');
  for (const job of jobs.filter(job => job.dns_sd_configs && job.job_name !== 'monitor-service')) {
    assert.equal(job.metrics_path, '/metrics', job.job_name);
  }
});

test('readiness requires a successful scrape of every planned replica and the gateway', async t => {
  for (const [label, changeTargets, expected] of [
    ['monitor returns 404', targets => Object.assign(targets.find(t => t.labels.job === 'monitor-service'), { health: 'down', lastError: 'HTTP 404' }), /monitor-service.*HTTP 404/],
    ['one of two AI replicas is missing', targets => targets.splice(targets.findIndex(t => t.labels.job === 'ai-service'), 1), /ai-service.*2.*1/],
    ['gateway has not been discovered', targets => targets.splice(targets.findIndex(t => t.labels.job === 'gateway'), 1), /gateway.*1.*0/],
  ]) {
    await t.test(label, async t => {
      const { runtime, fake } = harness(t);
      fake.config.stack.services['ai-service'].deploy.replicas = 2;
      fake.changeTargets = changeTargets;
      runtime.waitFor = async (_label, check) => assert.ok(await check());
      await runtime.planRun();
      await assert.rejects(runtime.up(), expected);
      assert.equal(runtime.plan.phase, 'starting');
    });
  }
});

test('Compose numeric CPU quotas remain equivalent strings for the Swarm schema', () => {
  const config = fixture();
  const resources = { limits: { cpus: 0.5, memory: 268435456 }, reservations: { cpus: 0.1, memory: 67108864 } };
  config.stack.services['monitor-service'].deploy.resources = resources;
  config.stack.services.frontend.deploy.resources = { limits: { cpus: '1.25' } };
  const planned = makePlan(config).stack.services;
  assert.deepEqual(planned['monitor-service'].deploy.resources, {
    limits: { cpus: '0.5', memory: 268435456 }, reservations: { cpus: '0.1', memory: 67108864 },
  });
  assert.equal(planned.frontend.deploy.resources.limits.cpus, '1.25');
  assert.equal(resources.limits.cpus, 0.5, 'planning must not mutate the parsed product config');
  assert.equal(planned['auth-service'].deploy.resources, undefined);
});

test('invalid Swarm config is rejected before persisting a usable plan or creating resources', async t => {
  const { runtime, fake, root } = harness(t);
  fake.stackConfigError = 'injected Swarm schema rejection';
  await assert.rejects(runtime.planRun(), /Swarm schema rejection/);
  assert.equal(existsSync(resolve(root, 'state/manifest.json')), false);
  assert.equal(fake.objects.size, 0);
  assert.equal(fake.calls.some(c => c.args[1] === 'create' || c.args[1] === 'deploy'), false);
});

test('rejects incomplete apps, unknown mounts and escaped build contexts', () => {
  const missing = fixture(); delete missing.stack.services['ai-service']; assert.throws(() => makePlan(missing), /exactly 12/);
  const mount = fixture(); mount.stack.services['auth-service'].volumes = [{ target: '/private/config' }]; assert.throws(() => makePlan(mount), /Unmapped application mount/);
  const escaped = fixture(); escaped.app.services.frontend.build.context = '/private'; assert.throws(() => makePlan(escaped), /escapes microservices/);
});

test('DinD ports are explicit, distinct and default to loopback', () => {
  const args = parseArgs(['plan', '--state', '/tmp/test', '--run-id', 'ci-run', '--confirm-isolated', '--confirm-daemon', 'id', '--gateway-port', '18000', '--postgres-port', '15432', '--nats-port', '14222', '--minio-port', '19000', '--bind-address', '0.0.0.0']);
  const plan = makePlan({ ...fixture(), ...args.options });
  assert.deepEqual(plan.containers.find(c => c.key === 'gateway').publish, ['0.0.0.0:18000:80']);
  assert.deepEqual(plan.containers.find(c => c.key === 'nats').publish, ['0.0.0.0:14222:4222']);
  assert.deepEqual(makePlan(fixture()).containers.find(c => c.key === 'gateway').publish, ['127.0.0.1:8000:80']);
  assert.throws(() => makePlan({ ...fixture(), postgresPort: 8000 }), /must differ/);
  assert.throws(() => parseArgs(['up', '--state', '/tmp/test']), /confirm-isolated/);
});

test('plan renders only explicit example config, does not mutate Docker and refuses foreign services', async t => {
  const { runtime, fake } = harness(t);
  await runtime.planRun();
  assert.equal(fake.calls.filter(c => c.args[0] === 'compose').length, 3);
  assert.equal(fake.objects.size, 0);
  const other = harness(t); other.fake.add('service', 'development-app');
  await assert.rejects(other.runtime.planRun(), /already contains services/);
  assert.equal(other.fake.calls.some(c => c.args[0] === 'compose'), false);
});

test('the Swarm builds the local MinIO recipe before starting its storage container', async t => {
  const { runtime, fake, root } = harness(t);
  const storage = fake.config.infra.services['go-admin-kit-minio'];
  storage.build = { context: resolve(root, 'infra/minio'), dockerfile: 'Dockerfile' };
  await runtime.planRun();
  assert.equal(fake.calls.some(c => c.args[0] === 'buildx'), false);
  await runtime.up();
  const build = fake.calls.findIndex(c => c.args[0] === 'buildx');
  const create = fake.calls.findIndex(c => c.args[0] === 'container' && c.args[1] === 'create' && c.args.includes(storage.image));
  assert.ok(build >= 0 && create > build);
  storage.build.context = resolve(root, '../foreign');
  assert.throws(() => makePlan(fake.config), /Unexpected MinIO build/);
});

test('the Prometheus process can read its copied scrape config under a private umask', async t => {
  const { runtime } = harness(t);
  const previous = process.umask(0o077);
  try { await runtime.planRun(); } finally { process.umask(previous); }
  const mode = file => statSync(resolve(runtime.dir, file)).mode & 0o777;
  const config = runtime.plan.containers.find(c => c.key === 'prometheus').copy.file;
  assert.equal(mode(config), 0o644);
  assert.equal(mode('.'), 0o700);
  for (const file of ['manifest.json', 'stack.json', 'bake.json', 'client.env']) assert.equal(mode(file), 0o600, file);
});

test('full lifecycle proves healthy exact images and cleans only this run', async t => {
  const { runtime, fake } = harness(t);
  const foreignID = fake.add('container', 'separate-go-postgres', { other: 'run' });
  await runtime.planRun(); await runtime.up(); assert.equal(runtime.plan.phase, 'ready');
  assert.equal(Object.keys(runtime.plan.images).length, 14); assert.ok(runtime.healthy());
  const foreignService = fake.add('service', 'unrelated-stack', { other: 'run' });
  await runtime.diagnostics(); await runtime.down(); assert.equal(runtime.plan.phase, 'removed');
  assert.deepEqual([...fake.objects.keys()].sort(), [foreignID, foreignService].sort());
  assert.equal(fake.calls.filter(c => c.args[0] === 'compose').every(c => c.args.includes('config')), true);
  assert.equal(fake.calls.some(c => c.args.includes('prune') || (c.args[0] === 'stack' && c.args[1] === 'rm')), false);
});

test('migration failure propagates, diagnostics survive and owned partial resources can be removed', async t => {
  const { runtime, fake } = harness(t); fake.migrationExit = 17;
  await runtime.planRun(); await assert.rejects(runtime.up(), /migrate exited 17/);
  assert.equal(fake.calls.some(c => c.args[0] === 'stack' && c.args[1] === 'deploy'), false);
  await runtime.diagnostics(); await runtime.down(); assert.equal(fake.objects.size, 0);
});

test('partial stack deploy failure is recoverable using labels even before IDs are recorded', async t => {
  const { runtime, fake } = harness(t); fake.deployFails = true;
  await runtime.planRun(); await assert.rejects(runtime.up(), /partial stack failure/);
  await runtime.diagnostics(); await runtime.down(); assert.equal(fake.objects.size, 0);
});

test('up refuses a volume introduced after plan instead of reusing its database', async t => {
  const { runtime, fake } = harness(t); await runtime.planRun();
  fake.add('volume', 'ci-test-postgres', {});
  await assert.rejects(runtime.up(), /Resource already exists/);
  assert.equal(fake.calls.some(c => c.args[1] === 'create'), false);
});

test('volume creation race cannot reuse or remove a foreign database volume', async t => {
  const { runtime, fake } = harness(t); await runtime.planRun(); fake.volumeRace = true;
  await assert.rejects(runtime.up(), /Ownership mismatch/);
  assert.equal(fake.calls.some(c => c.args[0] === 'container' && c.args[1] === 'create'), false);
  await runtime.down();
  assert.deepEqual([...fake.objects.keys()], ['ci-test-postgres']);
});

test('image drift, edited stack and daemon changes cannot be accepted', async t => {
  const { runtime, fake } = harness(t); await runtime.planRun(); await runtime.up();
  const task = [...fake.objects.values()].find(x => x.item.Image); task.item.Image = 'sha256:unexpected';
  assert.throws(() => runtime.healthy(), /Running image differs/);
  fake.info.ID = 'another-engine'; await assert.rejects(runtime.down(), /does not match/);
  const second = harness(t); await second.runtime.planRun();
  writeFileSync(resolve(second.root, 'state/stack.json'), '{}'); await assert.rejects(second.runtime.up(), /differs from the reviewed manifest/);
  assert.equal(second.fake.calls.some(c => c.args[1] === 'create'), false);
});

test('repository stack and CI retain the full Swarm app matrix and real acceptance steps', () => {
  const stack = readFileSync(new URL('../docker-stack.yml', import.meta.url), 'utf8').split(/^networks:/m)[0];
  const declared = [...stack.matchAll(/^  ([a-z][a-z0-9-]*):\s*$/gm)].map(m => m[1]).sort();
  assert.deepEqual(declared, [...APP_SERVICES].sort());
  const ci = readFileSync(new URL('../../.github/workflows/ci.yml', import.meta.url), 'utf8');
  assert.doesNotMatch(ci, /pg_isready\s+-U/, 'CI PostgreSQL readiness must use TCP');
  for (const name of ['integration', 'e2e']) {
    const job = ci.split(`  ${name}:\n`)[1].split(/^  [a-z][a-z0-9-]*:/m)[0];
    const settings = job.split('    steps:\n')[0];
    assert.doesNotMatch(settings, /\$\{\{\s*runner\./, 'GitHub resolves job settings before assigning a runner');
    assert.match(job, /ci-swarm\.mjs plan/); assert.match(job, /ci-swarm\.mjs up/);
    assert.match(job, /ci-swarm\.mjs diagnostics/); assert.match(job, /ci-swarm\.mjs down/);
    assert.match(job, /files:.*ci-swarm\/bake\.json/); assert.match(job, /targets: default/);
    assert.doesNotMatch(job, /docker compose.*(?:up|down|run)/);
    assert.match(job, name === 'integration' ? /npm run smoke:api/ : /npm run test:e2e -- --reporter=list,html/);
  }
});

test('cleanup ownership requires both exact name/label and recorded identity', () => {
  const resource = { kind: 'container', name: 'ci-test-postgres', id: 'old-id' };
  const item = { Id: 'new-id', Name: '/ci-test-postgres', Config: { Labels: { [OWNER]: 'ci-test' } } };
  assert.throws(() => assertOwned(item, resource, 'ci-test'), /ID changed/);
  item.Id = 'old-id'; item.Config.Labels[OWNER] = 'another-run'; assert.throws(() => assertOwned(item, resource, 'ci-test'), /Ownership mismatch/);
});
