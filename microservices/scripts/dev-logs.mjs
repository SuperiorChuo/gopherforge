import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const targetService = process.argv[2] || '';
const tailLines = Number(process.argv[3] || 60);

function tryDockerLogs(service) {
  try {
    const swarmName = service.startsWith('go-admin-kit_') ? service : `go-admin-kit_${service}`;
    const out = execFileSync('docker', ['service', 'logs', '--tail', String(tailLines), swarmName], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    return out;
  } catch {
    // fallback to container logs
  }
  try {
    const containerName = service.startsWith('go-admin-kit-') ? service : `go-admin-kit-${service}`;
    return execFileSync('docker', ['logs', '--tail', String(tailLines), containerName], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    });
  } catch {
    return null;
  }
}

if (targetService) {
  const output = tryDockerLogs(targetService);
  if (output !== null) {
    console.log(`== docker logs (${targetService}) ==\n${output}`);
    process.exit(0);
  }
}

const logCandidates = [
  { label: 'allinone-core', paths: [path.join(repoRoot, 'services', 'logs', 'allinone.log'), path.join(os.tmpdir(), 'go-admin-kit-allinone.log')] },
  { label: 'backend', paths: [path.join(os.tmpdir(), 'go-admin-kit-backend.log'), '/tmp/go-admin-kit-backend.log'] },
  { label: 'frontend', paths: [path.join(os.tmpdir(), 'go-admin-kit-frontend-real.log'), '/tmp/go-admin-kit-frontend-real.log'] },
];

for (const entry of logCandidates) {
  const filePath = entry.paths.find((p) => fs.existsSync(p));
  console.log(`== ${entry.label} ==`);
  if (!filePath) {
    console.log(`No local log file found (checked: ${entry.paths.join(', ')}).`);
    console.log('Tip: pass a service name for Docker logs, e.g. node scripts/dev-logs.mjs allinone-core 80\n');
    continue;
  }
  const content = fs.readFileSync(filePath, 'utf8');
  const lines = content.replace(/\r\n/g, '\n').split('\n');
  console.log(lines.slice(-tailLines).join('\n'));
  console.log('');
}
