import { createHash } from 'node:crypto';
import { createReadStream, existsSync } from 'node:fs';
import { cp, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const metadata = JSON.parse(await readFile(path.join(root, 'web/package.json'), 'utf8'));
const version = (process.argv.find((argument) => /^v?\d+\.\d+\.\d+/.test(argument)) ?? metadata.version).replace(/^v/, '');
if (!/^\d+\.\d+\.\d+(-[a-zA-Z0-9.-]+)?$/.test(version)) throw new Error('Invalid release version');
if (!existsSync(path.join(root, 'web/dist/index.html'))) {
  throw new Error('Frontend build missing at web/dist/index.html; run `npm --prefix web run build` first');
}
const all = process.argv.includes('--all');
const platforms = all ? [['linux', 'amd64'], ['linux', 'arm64'], ['darwin', 'amd64'], ['darwin', 'arm64']] : [[process.platform, process.arch === 'x64' ? 'amd64' : process.arch]];
if (platforms.some(([system, arch]) => !['linux', 'darwin'].includes(system) || !['amd64', 'arm64'].includes(arch))) throw new Error('Supported release targets: Linux/macOS amd64/arm64');
const publicDocs = ['API.md', 'OPERATIONS.md', 'ROADMAP.md'];
const output = path.join(root, 'bin/release');
await mkdir(output, { recursive: true });

function execute(command, arguments_, environment = {}) {
  const result = spawnSync(command, arguments_, { cwd: root, stdio: 'inherit', env: { ...process.env, ...environment } });
  if (result.status !== 0) throw new Error(`${command} failed (${result.status ?? result.error?.message})`);
}

execute(process.execPath, ['scripts/licenses.mjs']);
execute('go', ['run', 'github.com/google/go-licenses/v2@v2.0.1', 'save', './cmd/axiomdam', '--save_path=bin/licenses/go', '--ignore=github.com/axiomdam/axiomdam', '--ignore=github.com/timzifer/cera/internal/stdfont', '--force']);
const ceraModule = spawnSync('go', ['list', '-m', '-f', '{{.Dir}}', 'github.com/timzifer/cera'], { cwd: root, encoding: 'utf8' });
if (ceraModule.status !== 0 || !ceraModule.stdout.trim()) throw new Error('Could not locate the Cera module for its bundled font licenses');
const ceraFontLicenseSource = path.join(ceraModule.stdout.trim(), 'internal/stdfont');
const ceraFontLicenseDestination = path.join(root, 'bin/licenses/go/cera-standard-fonts');
await mkdir(ceraFontLicenseDestination, { recursive: true });
for (const filename of ['LICENSE-DejaVu', 'LICENSE-TeXGyre']) {
  await cp(path.join(ceraFontLicenseSource, filename), path.join(ceraFontLicenseDestination, filename));
}
const checksums = [];
for (const [system, arch] of platforms) {
  const name = `axiomdam_${version}_${system}_${arch}`;
  const stage = await mkdtemp(path.join(tmpdir(), 'axiomdam-release-'));
  try {
    execute('go', ['build', '-trimpath', '-ldflags', `-s -w -X main.version=${version}`, '-o', path.join(stage, 'axiomdam'), './cmd/axiomdam'], { CGO_ENABLED: '0', GOOS: system, GOARCH: arch });
    for (const filename of ['README.md', 'LICENSE', 'TRADEMARK.md', 'THIRD_PARTY_NOTICES.md', 'SECURITY.md', 'CHANGELOG.md', 'compose.yaml', '.env.example']) await cp(path.join(root, filename), path.join(stage, filename));
    await mkdir(path.join(stage, 'docs'), { recursive: true });
    for (const doc of publicDocs) await cp(path.join(root, 'docs', doc), path.join(stage, 'docs', doc));
    await cp(path.join(root, 'docs/images'), path.join(stage, 'docs/images'), { recursive: true });
    await cp(path.join(root, 'bin/licenses'), path.join(stage, 'licenses'), { recursive: true });
    const archive = path.join(output, `${name}.tar.gz`);
    execute('tar', ['-czf', archive, '-C', stage, '.']);
    const digest = createHash('sha256');
    for await (const chunk of createReadStream(archive)) digest.update(chunk);
    checksums.push(`${digest.digest('hex')}  ${path.basename(archive)}`);
    console.log(`Packaged ${name}`);
  } finally { await rm(stage, { recursive: true, force: true }); }
}
await writeFile(path.join(output, 'SHA256SUMS'), checksums.sort().join('\n') + '\n');
console.log(`Release archives and checksums: ${output}`);