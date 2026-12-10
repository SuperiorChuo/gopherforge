import { execFileSync } from 'node:child_process';
import net from 'node:net';

const ports = [
  { port: 18100, label: 'Traefik Gateway' },
  { port: 13100, label: 'Web Frontend (prod/docker)' },
  { port: 5174, label: 'Web Frontend (Vite dev)' },
  { port: 8080, label: 'allinone-core' },
  { port: 8081, label: 'monitor-service' },
  { port: 8082, label: 'auth-service' },
  { port: 8087, label: 'ai-service' },
  { port: 8091, label: 'im-service' },
  { port: 8093, label: 'bpm-service' },
  { port: 8094, label: 'ticket-service' },
  { port: 8095, label: 'notify-service' },
  { port: 8096, label: 'cc-service' },
  { port: 5432, label: 'PostgreSQL' },
  { port: 6379, label: 'Redis' },
  { port: 4222, label: 'NATS' },
];

function dockerStatus() {
  try {
    const swarm = execFileSync(
      'docker',
      ['service', 'ls', '--filter', 'name=go-admin-kit', '--format', 'table {{.Name}}\t{{.Replicas}}\t{{.Ports}}'],
      { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] },
    ).trim();
    if (swarm && swarm.split('\n').length > 1) {
      return `Docker Swarm services:\n${swarm}`;
    }
  } catch {
    // fallback to compose / standalone containers
  }
  try {
    const output = execFileSync(
      'docker',
      ['ps', '--filter', 'name=go-admin-kit', '--format', 'table {{.Names}}\t{{.Status}}\t{{.Ports}}'],
      { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] },
    ).trim();
    return output || 'No go-admin-kit Docker containers are running.';
  } catch {
    return 'Docker status unavailable.';
  }
}

function checkPort({ port, label }) {
  return new Promise((resolve) => {
    const socket = net.createConnection({ host: '127.0.0.1', port });
    const finish = (listening) => {
      socket.removeAllListeners();
      socket.destroy();
      resolve({ port, label, listening });
    };

    socket.setTimeout(400);
    socket.once('connect', () => finish(true));
    socket.once('timeout', () => finish(false));
    socket.once('error', () => finish(false));
  });
}

console.log(dockerStatus());
console.log('');
console.log('Local ports:');

const results = await Promise.all(ports.map(checkPort));
for (const result of results) {
  const icon = result.listening ? 'UP  ' : 'down';
  console.log(`  [${icon}] :${String(result.port).padEnd(5)}  ${result.label}`);
}
