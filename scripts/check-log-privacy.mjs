import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const require = createRequire(path.join(root, 'web/package.json'));
const { parse } = require('dotenv');
const local = await readFile(path.join(root, '.env'), 'utf8').catch(() => '');
const environment = { ...parse(local), ...process.env };
const origin = environment.AXIOMDAM_TEST_BASE_URL ?? environment.AXIOMDAM_PUBLIC_URL ?? 'http://localhost:8080';
assert(['localhost', '127.0.0.1', '[::1]'].includes(new URL(origin).hostname), 'Use a local test deployment');
const since = new Date().toISOString();
const canary = randomBytes(32).toString('base64url');
const probes = [`/s/${canary}`, `/api/public/shares/${canary}`, `/api/public/shares/${canary}/file`, `/assets/${canary}.js`, `/?token=${canary}`];

for (const route of probes) {
  const response = await fetch(new URL(route, origin), {
    headers: { Referer: `${origin}/s/${canary}`, 'User-Agent': canary, Authorization: `Bearer ${canary}` },
  });
  await response.arrayBuffer();
}

const result = spawnSync('docker', ['compose', 'logs', '--no-color', '--no-log-prefix', '--since', since, 'web'], {
  cwd: root, env: environment, encoding: 'utf8', maxBuffer: 8 << 20,
});
assert.equal(result.status, 0, 'Could not inspect local web logs');
const output = result.stdout + result.stderr;
assert(!output.includes(canary), 'A path, query, or request header leaked into web logs');
const records = output.split('\n').filter((line) => line.startsWith('{')).map((line) => JSON.parse(line));
for (const category of ['share_page', 'public_share', 'static', 'page']) {
  assert(records.some((record) => record.route === category), `Missing observable request category: ${category}`);
}
for (const record of records) {
  assert.deepEqual(Object.keys(record).sort(), ['bytes', 'duration', 'method', 'route', 'status', 'time']);
}
console.log('Log privacy passed: share paths, queries, and headers are absent; request status remains observable');