import { createHash, randomUUID } from 'node:crypto';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const require = createRequire(path.join(root, 'web/package.json'));
const { parse } = require('dotenv');
const configuration = { ...parse(await readFile(path.join(root, '.env'), 'utf8').catch(() => '')), ...process.env };
const sourceURL = configuration.AXIOMDAM_PUBLIC_URL;
if (!sourceURL || !['localhost', '127.0.0.1'].includes(new URL(sourceURL).hostname)) throw new Error('Restore drills require a local Compose installation');
if (!configuration.AXIOMDAM_TOKEN) throw new Error('Access key is required');
const suffix = randomUUID().slice(0, 8);
const project = `axiomdam-drill-${suffix}`;
const environment = { ...configuration, AXIOMDAM_PORT: '0', POSTGRES_PORT: '0' };
const stage = await mkdtemp(path.join(tmpdir(), 'axiomdam-drill-'));
const dump = `/tmp/axiomdam-drill-${suffix}.dump`;
const content = Buffer.from(`AxiomDAM recovery verification ${suffix}\n`);
const digest = createHash('sha256').update(content).digest('hex');
let sourceStopped = false;
let sourceDatabase;
let assetID;
let relatedID;
let collectionID;

function docker(arguments_, extra = {}) {
  const result = spawnSync('docker', arguments_, { cwd: root, encoding: 'utf8', env: { ...process.env, ...extra }, maxBuffer: 8 << 20 });
  if (result.status !== 0) throw new Error(`Docker operation ${arguments_[0]} ${arguments_[1] ?? ''} failed (exit ${result.status}); inspect local container logs`);
  return result.stdout.trim();
}

function target(arguments_) { return docker(['compose', '-p', project, ...arguments_], environment); }

async function request(base, route, options = {}) {
  const response = await fetch(new URL(route, base), { ...options, headers: { Authorization: `Bearer ${configuration.AXIOMDAM_TOKEN}`, ...options.headers } });
  if (!response.ok) throw new Error(`Recovery request failed: ${route} (${response.status})`);
  return response;
}

function json(method, value) {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(value) };
}

try {
  const body = new FormData();
  body.set('file', new File([content], `Recovery-${suffix}.txt`, { type: 'text/plain' }));
  const imported = await (await request(sourceURL, '/api/assets', { method: 'POST', body })).json();
  assetID = imported.asset.id;
  await request(sourceURL, `/api/assets/${assetID}`, json('PATCH', { title: `Recovery ${suffix}`, description: 'Automated restore fixture', tags: ['restore-drill'], fields: { drill: suffix }, favorite: true }));
  const collection = await (await request(sourceURL, '/api/collections', json('POST', { name: `Recovery ${suffix}` }))).json();
  collectionID = collection.id;
  await request(sourceURL, `/api/assets/${assetID}/collections`, json('PUT', { collection_ids: [collectionID] }));
  const projectBody = new FormData();
  projectBody.set('file', new File([`Recovery project ${suffix}\n`], `Project-${suffix}.txt`, { type: 'text/plain' }));
  const projectAsset = await (await request(sourceURL, '/api/assets', { method: 'POST', body: projectBody })).json();
  relatedID = projectAsset.asset.id;
  await request(sourceURL, `/api/assets/${assetID}/relations`, json('POST', { target_id: relatedID, kind: 'used_in' }));
  const shared = await (await request(sourceURL, `/api/assets/${assetID}/shares`, json('POST', { expires_in_hours: 1 }))).json();
  const shareToken = new URL(shared.url).pathname.split('/').at(-1);
  const before = await (await request(sourceURL, '/api/library')).json();

  console.log('Stopping application writes and capturing catalog + Perkeep backup');
  sourceDatabase = docker(['compose', 'ps', '-q', 'db']);
  const sourceApp = docker(['compose', 'ps', '-q', 'app']);
  const sourceMounts = JSON.parse(docker(['inspect', sourceApp]))[0].Mounts;
  const sourceVolume = sourceMounts.find((mount) => mount.Destination === '/data')?.Name;
  if (!sourceVolume) throw new Error('Source app does not use a named /data volume');
  sourceStopped = true;
  docker(['compose', 'stop', 'web', 'app']);
  docker(['exec', sourceDatabase, 'pg_dump', '-U', 'axiomdam', '-d', 'axiomdam', '-Fc', '-f', dump]);
  docker(['cp', `${sourceDatabase}:${dump}`, path.join(stage, 'catalog.dump')]);
  docker(['run', '--rm', '-v', `${sourceVolume}:/source:ro`, '-v', `${stage}:/backup`, 'alpine:3.23', 'tar', '-czf', '/backup/perkeep.tar.gz', '-C', '/source', '.']);
  docker(['compose', 'start', '--wait', 'app', 'web']);
  sourceStopped = false;

  console.log('Restoring into isolated disposable containers and volumes');
  target(['up', '-d', 'db', '--wait']);
  const targetDatabase = target(['ps', '-q', 'db']);
  docker(['cp', path.join(stage, 'catalog.dump'), `${targetDatabase}:/tmp/catalog.dump`]);
  docker(['exec', targetDatabase, 'pg_restore', '-U', 'axiomdam', '-d', 'axiomdam', '--exit-on-error', '/tmp/catalog.dump']);
  target(['create', '--no-build', 'app']);
  const targetApp = target(['ps', '-a', '-q', 'app']);
  const targetVolume = JSON.parse(docker(['inspect', targetApp]))[0].Mounts.find((mount) => mount.Destination === '/data')?.Name;
  if (!targetVolume || targetVolume === sourceVolume) throw new Error('Unsafe target volume');
  docker(['run', '--rm', '-v', `${targetVolume}:/data`, '-v', `${stage}:/backup:ro`, 'alpine:3.23', 'tar', '-xzf', '/backup/perkeep.tar.gz', '-C', '/data']);
  target(['up', '-d', 'web', '--no-build', '--wait']);
  const address = target(['port', 'web', '8080']).split('\n')[0];
  const restoredURL = `http://${address}`;
  const after = await (await request(restoredURL, '/api/library')).json();
  for (const property of ['asset_count', 'version_count', 'favorite_count', 'trash_count', 'shared_count', 'original_bytes']) {
    if (before[property] !== after[property]) throw new Error(`Restored library mismatch: ${property}`);
  }
  const asset = await (await request(restoredURL, `/api/assets/${assetID}`)).json();
  if (asset.fields.drill !== suffix || !asset.tags.includes('restore-drill') || !asset.collections.some((item) => item.id === collectionID)) throw new Error('Restored metadata or relations do not match');
  const relations = await (await request(restoredURL, `/api/assets/${assetID}/relations`)).json();
  if (!relations.some((relation) => relation.source_id === assetID && relation.target_id === relatedID && relation.kind === 'used_in')) throw new Error('Restored asset relationship does not match');
  const original = Buffer.from(await (await request(restoredURL, `/api/assets/${assetID}/file`)).arrayBuffer());
  if (createHash('sha256').update(original).digest('hex') !== digest) throw new Error('Restored original checksum mismatch');
  const resolved = await (await request(restoredURL, `/api/public/shares/${shareToken}`)).json();
  if (resolved.version.sha256 !== digest) throw new Error('Persistent share snapshot was not restored');
  console.log(`Restore drill passed: ${after.asset_count} assets, ${after.version_count} versions; metadata, relations, original SHA-256 and share verified`);
} finally {
  if (sourceStopped) docker(['compose', 'start', '--wait', 'app', 'web']);
  if (assetID) await request(sourceURL, `/api/assets/${assetID}`, { method: 'DELETE' }).catch(() => undefined);
  if (relatedID) await request(sourceURL, `/api/assets/${relatedID}`, { method: 'DELETE' }).catch(() => undefined);
  if (collectionID) await request(sourceURL, `/api/collections/${collectionID}`, { method: 'DELETE' }).catch(() => undefined);
  if (sourceDatabase) {
    try { docker(['exec', sourceDatabase, 'rm', '-f', dump]); }
    catch { console.warn('Temporary database dump cleanup failed; remove only this drill dump manually'); }
  }
  target(['down', '--volumes', '--remove-orphans']);
  await rm(stage, { recursive: true, force: true });
}