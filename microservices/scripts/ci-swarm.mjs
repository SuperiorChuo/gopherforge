#!/usr/bin/env node
// Disposable, single-node Swarm acceptance. Compose is used only to render config.
// plan --state /absolute/dir --run-id ci-123 --confirm-isolated --confirm-daemon ID
// up|diagnostics|down --state /absolute/dir --confirm-isolated --confirm-daemon ID
// Initialize the dedicated Swarm first. Never point this at a development daemon.
import { spawnSync } from 'node:child_process';
import { randomBytes, createHash } from 'node:crypto';
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync, renameSync } from 'node:fs';
import { resolve, dirname, isAbsolute } from 'node:path';
import { fileURLToPath } from 'node:url';
import { setTimeout as delay } from 'node:timers/promises';

export const APP_SERVICES = ['monitor', 'auth', 'identity', 'system', 'audit', 'file', 'ai', 'im', 'cc', 'ticket', 'notify', 'bpm'].map(x => `${x}-service`).concat('frontend');
export const OWNER = 'io.go-admin-kit.ci.run';
const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const POLICY_SUBDIRECTORY = 'traefik-dynamic/gateway';
const json = value => `${JSON.stringify(value, null, 2)}\n`;
const sha = value => createHash('sha256').update(value).digest('hex');
const lines = value => value.trim().split(/\r?\n/).filter(Boolean);
function check(condition, message) { if (!condition) throw new Error(message); }
function save(path, value) { writeFileSync(`${path}.tmp`, json(value), { mode: 0o600 }); renameSync(`${path}.tmp`, path); }

// Do not inherit application secrets, COMPOSE_FILE, COMPOSE_ENV_FILES or .env.
export function dockerEnvironment(input = process.env) {
  return Object.fromEntries(['PATH', 'HOME', 'TMPDIR', 'DOCKER_HOST', 'DOCKER_CONTEXT', 'DOCKER_CONFIG', 'DOCKER_TLS_VERIFY', 'DOCKER_CERT_PATH', 'DOCKER_API_VERSION', 'SSH_AUTH_SOCK'].filter(k => input[k] !== undefined).map(k => [k, input[k]]));
}
export function syntheticEnvironment(runId) {
  const token = () => randomBytes(24).toString('hex');
  return {
    APP_ENV: 'development', POSTGRES_USER: 'ci_runner', POSTGRES_DB: `ci_${runId.replaceAll('-', '_')}`,
    POSTGRES_PASSWORD: token(), REDIS_PASSWORD: token(), REDIS_DB: '0', JWT_SECRET: token(),
    ENCRYPTION_KEY: randomBytes(16).toString('hex'), INTERNAL_TOKEN: token(), NOTIFY_INTERNAL_TOKEN: token(),
    SYSTEM_INTERNAL_TOKEN: token(), AI_INTERNAL_TOKEN: token(), BPM_INTERNAL_TOKEN: token(), BPM_CALLBACK_TOKEN: token(),
    MINIO_ROOT_USER: 'ci_storage', MINIO_ROOT_PASSWORD: token(),
    UPLOAD_STORAGE_TYPE: 'minio', UPLOAD_MINIO_ENDPOINT: 'go-admin-kit-minio:9000', UPLOAD_MINIO_BUCKET: 'ci-uploads',
    UPLOAD_MINIO_USE_SSL: 'false', IM_STORAGE_TYPE: 'minio', IM_MINIO_ENDPOINT: 'go-admin-kit-minio:9000', IM_MINIO_BUCKET: 'ci-im',
    IM_MINIO_USE_SSL: 'false', EDGE_CERT_CURRENT_KEY_ID: 'ci', WEBHOOK_KEY_ID: 'ci', EDGE_CERT_WORKER_ENABLED: 'false',
    BPM_ENABLE: 'true', TZ: 'Asia/Shanghai', DEFAULT_ADMIN_FORCE_CHANGE_PASSWORD: 'false',
    // Parallel Playwright workers share one loopback IP with cold uncached contexts and idle route prefetches;
    // keep gateway-ratelimit active but raise CI bucket ceilings so static /assets/*.js chunks do not trip 429.
    GATEWAY_RATE_AVERAGE: '2000', GATEWAY_RATE_BURST: '4000',
  };
}
export function assertDaemon(info, expected, isolated) {
  check(isolated === true, 'Explicit --confirm-isolated is required');
  check(expected && info.ID === expected, 'Docker daemon ID does not match --confirm-daemon');
  check(info.Swarm?.LocalNodeState === 'active' && info.Swarm?.ControlAvailable === true && info.Swarm?.Nodes === 1,
    'A dedicated, active single-node Swarm manager is required');
}
export function assertNoForeignServices(services, runId) {
  for (const service of services) check(service.Spec?.Labels?.[OWNER] === runId, `Foreign Swarm service: ${service.Spec?.Name || service.ID}`);
}
export function assertOwned(item, resource, runId) {
  const labels = item.Spec?.Labels || item.Config?.Labels || item.Labels || {};
  const name = item.Spec?.Name || item.Name?.replace(/^\//, '');
  const id = item.ID || item.Id || item.Name;
  check(labels[OWNER] === runId && name === resource.name, `Ownership mismatch: ${resource.kind} ${resource.name}`);
  check(!resource.id || resource.id === id, `Resource ID changed: ${resource.name}`);
  return id;
}
function normalizeEnvironment(values = {}) { return Object.fromEntries(Object.entries(values).map(([k, v]) => [k, String(v ?? '')])); }

function resolveBuildTarget(serviceSpec, name, image, root) {
  check(serviceSpec?.build, `Missing image build: ${name}`);
  const build = serviceSpec.build;
  check(typeof build.context === 'string', `Unsupported build context: ${name}`);
  const context = resolve(root, build.context);
  check(context === resolve(root) || context.startsWith(`${resolve(root)}/`), `Build context escapes microservices: ${name}`);
  return { context, dockerfile: build.dockerfile || 'Dockerfile', args: build.args || {}, tags: [image] };
}

export function makePlan({ app, stack, infra, runId, root = ROOT, env, imagePrefix = 'go-admin-kit', imageTag = 'latest', port = 8000, postgresPort = 5432, natsPort, minioPort, consulPort, prometheusPort, origin, bindAddress = '127.0.0.1' }) {
  check(/^[a-z][a-z0-9-]{2,35}$/.test(runId), 'run-id must be 3–36 lowercase letters, digits or hyphens, starting with a letter');
  check(/^[a-z0-9][a-z0-9./:_-]*$/.test(imagePrefix) && /^[A-Za-z0-9_][A-Za-z0-9_.-]*$/.test(imageTag), 'Invalid image prefix/tag');
  check(['127.0.0.1', '0.0.0.0'].includes(bindAddress), 'bind-address must be 127.0.0.1 or 0.0.0.0 (inside DinD only)');
  const ports = [port, postgresPort, natsPort, minioPort, consulPort, prometheusPort].filter(p => p !== undefined);
  for (const p of ports) check(Number.isInteger(p) && p > 0 && p < 65536, 'Invalid published port');
  check(new Set(ports).size === ports.length, 'Published ports must differ');
  const baseURL = new URL(origin || `http://127.0.0.1:${port}`);
  check(['http:', 'https:'].includes(baseURL.protocol) && ['127.0.0.1', 'localhost', '[::1]'].includes(baseURL.hostname)
    && !baseURL.username && !baseURL.password && baseURL.pathname === '/' && !baseURL.search && !baseURL.hash, 'origin must be an exact loopback HTTP(S) origin');
  check(JSON.stringify(Object.keys(stack.services).sort()) === JSON.stringify([...APP_SERVICES].sort()), 'Stack must contain exactly 12 backends and frontend');
  const labels = { [OWNER]: runId };
  const resources = [];
  const add = (kind, suffix, attributes = {}) => { const name = `${runId}-${suffix}`; resources.push({ kind, name, ...attributes }); return name; };
  const network = add('network', 'net');
  const volumes = {};
  for (const name of ['postgres', 'redis', 'nats', 'minio', 'consul', 'prometheus', 'uploads', 'im-uploads', 'data', 'edgecert']) volumes[name] = add('volume', name);
  volumes['gateway-policy'] = add('volume', 'gateway-policy', { parentVolume: volumes.edgecert, subpath: POLICY_SUBDIRECTORY });
  const secretValues = { webhook_encryption_key: randomBytes(32).toString('base64'), edge_cert_encryption_key: randomBytes(32).toString('base64') };
  const secrets = Object.fromEntries(Object.keys(secretValues).map(name => [name, { external: true, name: add('secret', name.replaceAll('_', '-')) }]));
  const services = {}, targets = {};
  const volumeMount = (name, target, readOnly = false) => ({ type: 'volume', source: name, target, read_only: readOnly });
  for (const name of APP_SERVICES) {
    const image = `${imagePrefix}-${name}:${imageTag}`;
    targets[name] = resolveBuildTarget(app.services[name], name, image, root);
    const old = stack.services[name];
    check(old.healthcheck?.test?.length, `Missing healthcheck: ${name}`);
    const serviceEnv = normalizeEnvironment(old.environment);
    if (name !== 'frontend') Object.assign(serviceEnv, {
      DB_HOST: 'go-admin-kit-postgres', DB_PORT: '5432', DB_USER: env.POSTGRES_USER, DB_PASSWORD: env.POSTGRES_PASSWORD,
      DB_NAME: env.POSTGRES_DB, DB_SSLMODE: 'disable', REDIS_HOST: 'go-admin-kit-redis', REDIS_PASSWORD: env.REDIS_PASSWORD,
      JWT_SECRET: env.JWT_SECRET, APP_ENV: 'development', CORS_ALLOW_ORIGINS: baseURL.origin,
      // Preserve alias-based gRPC discovery; never read a workstation Consul.
      CONSUL_ADDR: 'go-admin-kit-consul:8500', CONSUL_HTTP_ADDR: 'go-admin-kit-consul:8500',
    });
    // The isolated CI overlay subnet may differ from the product deployment network.
    if (name === 'monitor-service') serviceEnv.GATEWAY_POLICY_TRUSTED_PROXIES = '127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16';
    const aliases = Object.values(old.networks || {}).flatMap(n => n?.aliases || []);
    const deploy = structuredClone(old.deploy || {});
    // Compose renders CPU quotas as numbers; the Swarm v3 schema requires strings.
    for (const quota of [deploy.resources?.limits, deploy.resources?.reservations]) {
      if (quota?.cpus !== undefined) quota.cpus = String(quota.cpus);
    }
    const spec = {
      image, environment: serviceEnv, networks: { ci: { aliases } },
      healthcheck: { ...old.healthcheck, interval: '5s', timeout: '3s', retries: 24, start_period: '30s' },
      logging: old.logging,
      deploy: { ...deploy, labels: { ...deploy.labels, ...labels, 'traefik.swarm.network': network } },
      labels,
    };
    check(Number.isInteger(spec.deploy.replicas) && spec.deploy.replicas > 0, `Invalid replica count: ${name}`);
    // Only these known application mounts are allowed. No source host paths survive.
    const mounts = [];
    for (const mount of old.volumes || []) {
      check(typeof mount === 'object', 'Compose config must normalize volume syntax');
      const target = mount.target;
      if (target === '/app/uploads') mounts.push(volumeMount(name === 'im-service' ? 'im-uploads' : 'uploads', target));
      else if (target === '/app/data') mounts.push(volumeMount('data', target, true));
      else if (target === '/var/lib/go-admin-kit/edgecert') mounts.push(volumeMount('edgecert', target));
      else if (target === '/var/lib/go-admin-kit/gateway') mounts.push(volumeMount('gateway-policy', target));
      else throw new Error(`Unmapped application mount: ${name} ${target}`);
    }
    if (mounts.length) spec.volumes = mounts;
    if (old.secrets) {
      for (const secret of old.secrets) check(secrets[secret.source], `Unmapped secret: ${secret.source}`);
      spec.secrets = old.secrets;
    }
    // Backend traffic and frontend go exclusively through the standalone gateway.
    services[name] = spec;
    resources.push({ kind: 'service', name: `${runId}_${name}` });
  }
  const swarm = { version: '3.8', services, networks: { ci: { external: true, name: network } },
    volumes: Object.fromEntries(Object.entries(volumes).map(([key, name]) => [key, { external: true, name }])), secrets };
  const containers = [];
  const container = (key, image, aliases, command, environment = {}, mounts = [], publish = []) => {
    const spec = { key, name: add('container', key), image, aliases, command, environment, mounts, publish, labels };
    containers.push(spec); return spec;
  };
  const mount = (volume, target, readOnly = false) => ({ source: volumes[volume], target, readOnly });
  const infraImage = suffix => { const image = infra.services[`go-admin-kit-${suffix}`]?.image; check(image, `Missing infra image: ${suffix}`); return image; };
  container('postgres', infraImage('postgres'), ['go-admin-kit-postgres'], ['postgres', '-c', 'shared_preload_libraries=pg_stat_statements', '-c', 'max_connections=300'],
    { POSTGRES_USER: env.POSTGRES_USER, POSTGRES_PASSWORD: env.POSTGRES_PASSWORD, POSTGRES_DB: env.POSTGRES_DB }, [mount('postgres', '/var/lib/postgresql')], [`${bindAddress}:${postgresPort}:5432`]);
  container('redis', infraImage('redis'), ['go-admin-kit-redis'], ['redis-server', '--appendonly', 'yes', '--save', '', '--maxmemory', '256mb', '--maxmemory-policy', 'noeviction', '--requirepass', env.REDIS_PASSWORD], {}, [mount('redis', '/data')]);
  const optionalPublish = (port, target) => port === undefined ? [] : [`${bindAddress}:${port}:${target}`];
  container('nats', infraImage('nats'), ['go-admin-kit-nats'], ['-js', '-sd', '/data', '-m', '8222'], {}, [mount('nats', '/data')], optionalPublish(natsPort, 4222));
  container('consul', infraImage('consul'), ['go-admin-kit-consul'], ['agent', '-dev', '-client=0.0.0.0'], {}, [mount('consul', '/consul/data')], optionalPublish(consulPort, 8500));
  const minio = container('minio', infraImage('minio'), ['go-admin-kit-minio'], ['server', '/data', '--console-address', ':9001'],
    { MINIO_ROOT_USER: env.MINIO_ROOT_USER, MINIO_ROOT_PASSWORD: env.MINIO_ROOT_PASSWORD }, [mount('minio', '/data')], optionalPublish(minioPort, 9000));
  const minioBuild = infra.services['go-admin-kit-minio'].build;
  if (minioBuild) {
    const context = resolve(root, minioBuild.context);
    check(context === resolve(root, 'infra/minio') && (minioBuild.dockerfile || 'Dockerfile') === 'Dockerfile', 'Unexpected MinIO build context or Dockerfile');
    minio.buildContext = context;
  }
  check(app.services.prometheus?.image, 'Missing Prometheus image');
  // Generate task DNS from this run's stack name, including every backend replica.
  const prometheus = { global: { scrape_interval: '5s' }, scrape_configs: APP_SERVICES.filter(n => n !== 'frontend').map(name => ({
    job_name: name, metrics_path: name === 'monitor-service' ? '/api/v1/metrics' : '/metrics',
    dns_sd_configs: [{ names: [`tasks.${runId}_${name}`], type: 'A', port: Number(services[name].environment.APP_PORT) }],
  })).concat({ job_name: 'gateway', static_configs: [{ targets: ['go-admin-kit-gateway:8080'] }] }) };
  const prom = container('prometheus', app.services.prometheus.image, ['go-admin-kit-prometheus'], ['--config.file=/etc/prometheus/prometheus.yml', '--storage.tsdb.path=/prometheus', '--storage.tsdb.retention.time=1h'], {}, [mount('prometheus', '/prometheus')], optionalPublish(prometheusPort, 9090));
  prom.copy = { file: 'prometheus.json', target: '/etc/prometheus/prometheus.yml' };
  // No developer certificates, geolocation database or Docker Desktop socket is copied.
  const policyDir = `/edgecert/${POLICY_SUBDIRECTORY}`;
  container('init', 'alpine:3.20', [], ['sh', '-ec', `mkdir -p ${policyDir}; chown -R 10001:10001 /edgecert; chown 100:101 ${policyDir}; chmod 0700 ${policyDir}; chown -R 100:101 /uploads /im-uploads`], {},
    [mount('edgecert', '/edgecert'), mount('uploads', '/uploads'), mount('im-uploads', '/im-uploads')]);
  const gateway = app.services.gateway;
  check(Array.isArray(gateway?.command) && gateway.labels?.['traefik.http.middlewares.auth-chain.chain.middlewares'], 'Gateway Docker middleware configuration is required');
  const gatewayCommand = gateway.command.map(arg => arg.replace(/^(--providers\.(?:docker|swarm)\.network)=.*$/, `$1=${network}`));
  const gw = container('gateway', gateway.image, ['go-admin-kit-gateway'], gatewayCommand, {},
    [mount('edgecert', '/var/lib/go-admin-kit/edgecert', true)], [`${bindAddress}:${port}:80`]);
  gw.labels = { ...gateway.labels, ...labels, 'traefik.docker.network': network };
  gw.socket = '/var/run/docker.sock'; // This path belongs to the explicitly confirmed daemon.
  const migrateImage = `${imagePrefix}-migrate:${imageTag}`;
  targets.migrate = resolveBuildTarget(app.services.migrate, 'migrate', migrateImage, root);
  container('migrate', migrateImage, [], ['./migrate', '-config', './configs/config.yaml', '-dir', './migrations', 'up'],
    { DB_HOST: 'go-admin-kit-postgres', DB_PORT: '5432', DB_USER: env.POSTGRES_USER, DB_PASSWORD: env.POSTGRES_PASSWORD, DB_NAME: env.POSTGRES_DB, DB_SSLMODE: 'disable', TZ: env.TZ });
  return { schemaVersion: 1, runId, network, root, resources, containers, secretValues, environment: env, stack: swarm,
    bake: { group: { default: { targets: [...APP_SERVICES, 'migrate'] } }, target: targets },
    prometheus, origin: baseURL.origin, bindings: { bindAddress, gateway: port, postgres: postgresPort, nats: natsPort, minio: minioPort, consul: consulPort, prometheus: prometheusPort }, credentials: { username: 'admin', password: 'admin123' } };
}

export class Runtime {
  constructor(stateDir, options = {}, runner) {
    this.dir = resolve(stateDir); this.options = options;
    this.runner = runner || ((args, opts = {}) => {
      const result = spawnSync('docker', args, { encoding: 'utf8', maxBuffer: 32 * 1024 * 1024, timeout: 60000,
        env: dockerEnvironment(), ...opts });
      if (result.error || result.status !== 0) throw new Error(`docker ${args.slice(0, 2).join(' ')} failed: ${result.error?.message || result.stderr || result.stdout}`);
      return result.stdout + (args[1] === 'logs' ? result.stderr : '');
    });
  }
  docker(args, options) { return this.runner(args, options).trim(); }
  inspect(kind, ids) { return ids.length ? JSON.parse(this.docker([kind, 'inspect', ...ids])) : []; }
  inventory(kind, filter) {
    const command = kind === 'container' ? ['container', 'ls', '-aq', '--no-trunc'] : [kind, 'ls', '-q'];
    if (filter) command.push('--filter', filter);
    return this.inspect(kind, lines(this.docker(command)));
  }
  identity() {
    const info = JSON.parse(this.docker(['info', '--format', '{{json .}}']));
    assertDaemon(info, this.options.confirmDaemon, this.options.confirmIsolated);
    if (this.plan) check(info.ID === this.plan.daemonId, 'Manifest belongs to another daemon');
    return info;
  }
  persist() { save(resolve(this.dir, 'manifest.json'), this.plan); }
  load() { this.plan = JSON.parse(readFileSync(resolve(this.dir, 'manifest.json'), 'utf8')); this.identity(); }
  resource(kind, name) { return this.plan.resources.find(r => r.kind === kind && r.name === name); }
  remember(kind, name, id) {
    const resource = this.resource(kind, name);
    const [item] = this.inspect(kind, [id]);
    check(assertOwned(item, resource, this.plan.runId) === id, `Created resource identity mismatch: ${name}`);
    resource.id = id; this.persist();
  }
  async planRun() {
    check(!existsSync(resolve(this.dir, 'manifest.json')), 'State directory already has a manifest; use a new directory');
    const info = this.identity();
    check(this.inventory('service').length === 0, 'Refusing a Swarm that already contains services');
    check(this.inventory('secret').length === 0 && this.inventory('config').length === 0, 'Refusing existing Swarm secrets/configs');
    const root = this.options.root || ROOT;
    const env = syntheticEnvironment(this.options.runId);
    Object.assign(env, { UPLOAD_MINIO_ACCESS_KEY: env.MINIO_ROOT_USER, UPLOAD_MINIO_SECRET_KEY: env.MINIO_ROOT_PASSWORD,
      IM_MINIO_ACCESS_KEY: env.MINIO_ROOT_USER, IM_MINIO_SECRET_KEY: env.MINIO_ROOT_PASSWORD,
      IMAGE_PREFIX: this.options.imagePrefix || 'go-admin-kit', IMAGE_TAG: this.options.imageTag || 'latest' });
    const render = file => JSON.parse(this.docker(['compose', '--env-file', '.env.example', '--profile', '*', '-f', file, 'config', '--format', 'json'],
      { cwd: root, env: { ...dockerEnvironment(), ...env, COMPOSE_DISABLE_ENV_FILE: '1' } }));
    this.plan = makePlan({ ...this.options, root, env, app: render('docker-compose.yml'), stack: render('docker-stack.yml'), infra: render('docker-compose.infra.yml') });
    this.plan.daemonId = info.ID; this.plan.phase = 'planned'; this.plan.createdAt = new Date().toISOString();
    this.plan.inputHashes = Object.fromEntries(['docker-compose.yml', 'docker-stack.yml', 'docker-compose.infra.yml', '.env.example'].map(f => [f, sha(readFileSync(resolve(root, f)))]));
    for (const kind of ['container', 'network', 'volume']) {
      const current = this.inventory(kind);
      for (const r of this.plan.resources.filter(r => r.kind === kind)) check(!current.some(x => (x.Name?.replace(/^\//, '')) === r.name), `Resource already exists: ${r.name}`);
    }
    mkdirSync(this.dir, { recursive: true, mode: 0o700 });
    save(resolve(this.dir, 'stack.json'), this.plan.stack); save(resolve(this.dir, 'bake.json'), this.plan.bake);
    this.docker(['stack', 'config', '--compose-file', resolve(this.dir, 'stack.json')], { env: dockerEnvironment() });
    const scrapeConfig = resolve(this.dir, 'prometheus.json');
    save(scrapeConfig, this.plan.prometheus);
    // docker cp keeps the mode and makes root the owner. Prometheus runs as nobody.
    chmodSync(scrapeConfig, 0o644);
    const clientEnv = { DB_HOST: '127.0.0.1', DB_PORT: String(this.plan.bindings.postgres), DB_USER: env.POSTGRES_USER,
      DB_PASSWORD: env.POSTGRES_PASSWORD, DB_NAME: env.POSTGRES_DB, DB_SSLMODE: 'disable',
      API_BASE_URL: `${this.plan.origin}/api/v1`, E2E_BASE_URL: this.plan.origin,
      SMOKE_USERNAME: this.plan.credentials.username, SMOKE_PASSWORD: this.plan.credentials.password };
    writeFileSync(resolve(this.dir, 'client.env'), Object.entries(clientEnv).map(([k, v]) => `export ${k}='${v}'`).join('\n') + '\n', { mode: 0o600 });
    this.persist();
    console.log(json({ daemonId: info.ID, runId: this.plan.runId, images: Object.keys(this.plan.bake.target).length, resources: this.plan.resources, state: this.dir }));
  }
  async ownedResources() {
    const found = [];
    for (const kind of ['service', 'container', 'secret', 'volume', 'network']) {
      for (const item of this.inventory(kind, `label=${OWNER}=${this.plan.runId}`)) {
        const name = item.Spec?.Name || item.Name?.replace(/^\//, '');
        const resource = this.resource(kind, name);
        // Swarm task containers inherit our label; only explicitly planned containers may be removed directly.
        if (!resource && kind === 'container' && item.Config?.Labels?.['com.docker.swarm.service.id']) continue;
        check(resource, `Unexpected labelled resource: ${kind} ${name}`);
        const id = assertOwned(item, resource, this.plan.runId); found.push({ ...resource, id });
      }
    }
    return found;
  }
  startContainer(spec, attached = false) {
    const args = ['container', 'create', '--name', spec.name, '--network', this.plan.network];
    for (const alias of spec.aliases) args.push('--network-alias', alias);
    for (const [key, value] of Object.entries(spec.labels)) args.push('--label', `${key}=${value}`);
    for (const [key, value] of Object.entries(spec.environment)) args.push('--env', `${key}=${value}`);
    for (const m of spec.mounts) args.push('--mount', `type=volume,src=${m.source},dst=${m.target}${m.readOnly ? ',readonly' : ''}`);
    if (spec.socket) args.push('--mount', `type=bind,src=${spec.socket},dst=/var/run/docker.sock,readonly`);
    for (const publish of spec.publish) args.push('--publish', publish);
    args.push(spec.image, ...spec.command);
    const id = this.docker(args, { timeout: 180000 }); this.remember('container', spec.name, id);
    if (spec.copy) this.docker(['cp', resolve(this.dir, spec.copy.file), `${id}:${spec.copy.target}`]);
    this.docker(['container', 'start', ...(attached ? ['--attach'] : []), id], { timeout: attached ? 300000 : 60000 });
    if (attached) {
      const [result] = this.inspect('container', [id]);
      check(result.State.ExitCode === 0, `${spec.key} exited ${result.State.ExitCode}`);
    }
    return id;
  }
  async waitFor(label, fn, timeout = 300000) {
    const deadline = Date.now() + timeout;
    let last;
    do {
      try { if (await fn()) return; } catch (error) { last = error.message; }
      await delay(2000);
    } while (Date.now() < deadline);
    throw new Error(`Timed out waiting for ${label}${last ? `: ${last}` : ''}`);
  }
  async up() {
    this.load(); check(this.plan.phase === 'planned', 'up only accepts a fresh plan; diagnose/down before starting another run');
    check(this.inventory('service').length === 0, 'Refusing existing Swarm services');
    check(this.inventory('secret').length === 0 && this.inventory('config').length === 0, 'Refusing existing Swarm secrets/configs');
    // Re-check names immediately before creation; volume create otherwise silently reuses a foreign volume.
    for (const kind of ['container', 'network', 'volume']) {
      const current = this.inventory(kind);
      for (const r of this.plan.resources.filter(r => r.kind === kind)) check(!current.some(x => x.Name?.replace(/^\//, '') === r.name), `Resource already exists: ${r.name}`);
    }
    check(sha(readFileSync(resolve(this.dir, 'prometheus.json'))) === sha(json(this.plan.prometheus)), 'Prometheus config differs from the reviewed manifest');
    // Fail before creating infrastructure when any planned image (13 stack services + migrate) is absent.
    const plannedImages = [
      ...APP_SERVICES.map(name => [name, this.plan.stack.services[name].image]),
      ['migrate', this.plan.containers.find(c => c.key === 'migrate').image],
    ];
    this.plan.images = Object.fromEntries(plannedImages.map(([name, ref]) => {
      const [image] = this.inspect('image', [ref]); return [name, { reference: ref, id: image.Id, repoDigests: image.RepoDigests || [] }];
    }));
    check(sha(readFileSync(resolve(this.dir, 'stack.json'))) === sha(json(this.plan.stack)), 'stack.json differs from the reviewed manifest');
    const minio = this.plan.containers.find(c => c.key === 'minio');
    if (minio.buildContext) {
      this.docker(['buildx', 'build', '--load', '--tag', minio.image, minio.buildContext], { timeout: 300000 });
    }
    this.plan.phase = 'starting'; this.persist();
    const label = `${OWNER}=${this.plan.runId}`;
    for (const resource of this.plan.resources.filter(r => r.kind === 'volume')) {
      const args = ['volume', 'create', '--label', label];
      if (resource.parentVolume) {
        // Swarm v3 drops volume.subpath. Bind the policy alias to a child of this run's
        // own local volume so Traefik's parent watcher sees monitor's directory updates.
        const volumes = this.plan.stack.volumes;
        check(resource.name === volumes['gateway-policy'].name && resource.parentVolume === volumes.edgecert.name
          && resource.subpath === POLICY_SUBDIRECTORY, 'Unexpected policy volume layout');
        const parent = this.resource('volume', resource.parentVolume);
        check(parent?.id, 'Policy parent volume has not been created');
        const [volume] = this.inspect('volume', [parent.id]);
        assertOwned(volume, parent, this.plan.runId);
        check(volume.Driver === 'local' && volume.Scope === 'local' && !Object.keys(volume.Options || {}).length
          && typeof volume.Mountpoint === 'string' && isAbsolute(volume.Mountpoint), 'Policy parent must be a plain local volume');
        args.push('--driver', 'local', '--opt', 'type=none', '--opt', 'o=bind', '--opt', `device=${resolve(volume.Mountpoint, POLICY_SUBDIRECTORY)}`);
      }
      this.remember('volume', resource.name, this.docker([...args, resource.name]));
    }
    this.remember('network', this.plan.network, this.docker(['network', 'create', '--driver', 'overlay', '--attachable', '--label', label, this.plan.network]));
    for (const [key, value] of Object.entries(this.plan.secretValues)) {
      const name = this.plan.stack.secrets[key].name;
      this.remember('secret', name, this.docker(['secret', 'create', '--label', label, name, '-'], { input: value }));
    }
    for (const key of ['init', 'postgres', 'redis', 'nats', 'consul', 'minio']) this.startContainer(this.plan.containers.find(c => c.key === key), key === 'init');
    const byKey = key => this.resource('container', this.plan.containers.find(c => c.key === key).name).id;
    const exec = (key, args) => this.docker(['exec', byKey(key), ...args]);
    await this.waitFor('PostgreSQL', () => exec('postgres', ['pg_isready', '-h', '127.0.0.1', '-U', this.plan.environment.POSTGRES_USER, '-d', this.plan.environment.POSTGRES_DB]).includes('accepting connections'));
    await this.waitFor('Redis', () => exec('redis', ['redis-cli', '-a', this.plan.environment.REDIS_PASSWORD, 'ping']) === 'PONG');
    await this.waitFor('JetStream', () => { exec('nats', ['wget', '-qO-', 'http://127.0.0.1:8222/healthz?js-enabled-only=true']); return true; });
    await this.waitFor('Consul leader', () => exec('consul', ['wget', '-qO-', 'http://127.0.0.1:8500/v1/status/leader']).length > 2);
    await this.waitFor('MinIO', () => { exec('minio', ['curl', '-fsS', 'http://127.0.0.1:9000/minio/health/ready']); return true; });
    this.startContainer(this.plan.containers.find(c => c.key === 'migrate'), true);
    this.startContainer(this.plan.containers.find(c => c.key === 'gateway'));
    this.startContainer(this.plan.containers.find(c => c.key === 'prometheus'));
    assertNoForeignServices(this.inventory('service'), this.plan.runId);
    this.docker(['stack', 'deploy', '--resolve-image', 'never', '--compose-file', resolve(this.dir, 'stack.json'), this.plan.runId], { env: dockerEnvironment() });
    await this.waitFor('all 13 Swarm services and healthy tasks', () => this.healthy());
    await this.waitFor('gateway', () => { exec('gateway', ['traefik', 'healthcheck', '--ping']); return true; });
    await this.waitFor('Prometheus scrape targets', () => {
      const response = JSON.parse(exec('prometheus', ['wget', '-qO-', 'http://127.0.0.1:9090/api/v1/targets?state=active']));
      check(response.status === 'success' && Array.isArray(response.data?.activeTargets), 'Invalid Prometheus targets response');
      for (const { job_name: job } of this.plan.prometheus.scrape_configs) {
        const expected = job === 'gateway' ? 1 : this.plan.stack.services[job].deploy.replicas;
        const targets = response.data.activeTargets.filter(target => target.labels.job === job);
        check(targets.length === expected, `${job}: expected ${expected} scrape targets, found ${targets.length}`);
        for (const target of targets) check(target.health === 'up', `${job}: ${target.lastError || target.health}`);
      }
      return true;
    });
    this.plan.phase = 'ready'; this.plan.readyAt = new Date().toISOString(); this.persist();
    console.log(`Ready: ${APP_SERVICES.length} Swarm services; gateway ${this.plan.origin}; daemon ${this.plan.daemonId}`);
  }
  healthy() {
    const services = this.inventory('service'); assertNoForeignServices(services, this.plan.runId);
    if (services.length !== APP_SERVICES.length) return false;
    const receipts = [];
    for (const service of services) {
      const resource = this.resource('service', service.Spec.Name);
      check(resource, `Unexpected service: ${service.Spec.Name}`);
      const id = assertOwned(service, resource, this.plan.runId); this.remember('service', resource.name, id);
      const name = service.Spec.Name.slice(this.plan.runId.length + 1);
      const taskIDs = lines(this.docker(['service', 'ps', '--filter', 'desired-state=running', '--format', '{{.ID}}', '--no-trunc', id]));
      if (taskIDs.length !== this.plan.stack.services[name].deploy.replicas) return false;
      const tasks = JSON.parse(this.docker(['inspect', '--type', 'task', ...taskIDs]));
      for (const task of tasks) {
        if (task.Status.State !== 'running' || !task.Status.ContainerStatus?.ContainerID) return false;
        const [container] = this.inspect('container', [task.Status.ContainerStatus.ContainerID]);
        check(container.Image === this.plan.images[name].id, `Running image differs from planned image: ${name}`);
        if (container.State?.Health?.Status !== 'healthy') return false;
        receipts.push({ service: name, serviceId: id, taskId: task.ID, containerId: container.Id, imageId: container.Image, health: container.State.Health.Status });
      }
    }
    this.plan.healthyTasks = receipts; this.persist();
    return true;
  }
  async diagnostics() {
    this.load(); const resources = await this.ownedResources();
    const dir = resolve(this.dir, 'diagnostics'); mkdirSync(dir, { recursive: true, mode: 0o700 });
    save(resolve(dir, 'resources.json'), { daemonId: this.plan.daemonId, runId: this.plan.runId, phase: this.plan.phase, images: this.plan.images, healthyTasks: this.plan.healthyTasks, resources });
    for (const r of resources.filter(r => ['service', 'container'].includes(r.kind))) {
      try {
        const output = this.docker(r.kind === 'service' ? ['service', 'logs', '--raw', '--tail', '300', r.id] : ['container', 'logs', '--tail', '300', r.id]);
        writeFileSync(resolve(dir, `${r.name}.log`), output, { mode: 0o600 });
        if (r.kind === 'service') writeFileSync(resolve(dir, `${r.name}.tasks.jsonl`), this.docker(['service', 'ps', '--no-trunc', '--format', '{{json .}}', r.id]), { mode: 0o600 });
      } catch (error) { writeFileSync(resolve(dir, `${r.name}.error.txt`), error.message, { mode: 0o600 }); }
    }
    console.log(`Diagnostics saved to ${dir}`);
  }
  async down() {
    this.load(); const resources = await this.ownedResources();
    const services = resources.filter(r => r.kind === 'service');
    if (services.length) this.docker(['service', 'rm', ...services.map(r => r.id)]);
    for (const r of resources.filter(r => r.kind === 'container')) this.docker(['container', 'rm', '--force', r.id]);
    // Swarm removal is asynchronous; do not prune or remove resources by a generic prefix.
    await this.waitFor('owned task containers to stop', () => this.inventory('container', `label=${OWNER}=${this.plan.runId}`).every(c => !c.State?.Running), 90000);
    for (const kind of ['secret', 'network', 'volume']) {
      const group = resources.filter(r => r.kind === kind);
      // Release subdirectory aliases before deleting their backing volume.
      group.sort((a, b) => Number(Boolean(b.parentVolume)) - Number(Boolean(a.parentVolume)));
      for (const resource of group) {
        await this.waitFor(`removal of ${resource.name}`, () => {
          const [item] = this.inspect(kind, [resource.id]); assertOwned(item, resource, this.plan.runId);
          this.docker([kind, 'rm', resource.id]); return true;
        }, 90000);
      }
    }
    this.plan.phase = 'removed'; this.plan.removedAt = new Date().toISOString(); this.persist();
    console.log(`Removed only run ${this.plan.runId} resources on daemon ${this.plan.daemonId}`);
  }
}

export function parseArgs(argv) {
  const [command, ...rest] = argv;
  check(['plan', 'up', 'diagnostics', 'down'].includes(command), 'Usage: ci-swarm.mjs plan|up|diagnostics|down --state DIR --confirm-isolated --confirm-daemon ID [--run-id ID] [--image-prefix PREFIX --image-tag TAG] [--port 8000 --postgres-port 5432 --bind-address 127.0.0.1]');
  const names = { '--state': 'state', '--run-id': 'runId', '--confirm-daemon': 'confirmDaemon', '--image-prefix': 'imagePrefix', '--image-tag': 'imageTag', '--port': 'port', '--gateway-port': 'port', '--postgres-port': 'postgresPort', '--nats-port': 'natsPort', '--minio-port': 'minioPort', '--consul-port': 'consulPort', '--prometheus-port': 'prometheusPort', '--origin': 'origin', '--bind-address': 'bindAddress' };
  const options = {};
  for (let i = 0; i < rest.length; i++) {
    if (rest[i] === '--confirm-isolated') { options.confirmIsolated = true; continue; }
    check(names[rest[i]] && rest[i + 1] && !rest[i + 1].startsWith('--'), `Unknown or incomplete option: ${rest[i]}`);
    const name = names[rest[i]]; options[name] = /port$/i.test(name) ? Number(rest[++i]) : rest[++i];
  }
  check(options.state && isAbsolute(options.state), '--state must be an absolute path');
  check(options.confirmIsolated && options.confirmDaemon, 'Both --confirm-isolated and --confirm-daemon are required');
  if (command === 'plan') check(options.runId, 'plan requires --run-id');
  return { command, options };
}
if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const { command, options } = parseArgs(process.argv.slice(2));
    const runtime = new Runtime(options.state, options);
    await runtime[command === 'plan' ? 'planRun' : command]();
  } catch (error) { console.error(error.message); process.exitCode = 1; }
}
